package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type EventHub struct {
	mu          sync.RWMutex
	subscribers map[chan Log]struct{}
}

func NewEventHub() *EventHub { return &EventHub{subscribers: map[chan Log]struct{}{}} }
func (h *EventHub) Subscribe() chan Log {
	c := make(chan Log, 64)
	h.mu.Lock()
	h.subscribers[c] = struct{}{}
	h.mu.Unlock()
	return c
}
func (h *EventHub) Unsubscribe(c chan Log) { h.mu.Lock(); delete(h.subscribers, c); h.mu.Unlock() }
func (h *EventHub) Publish(log Log) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.subscribers {
		select {
		case ch <- log:
		default:
		}
	}
}
func (a *App) writeLog(runID int64, level, message string) {
	var line Log
	err := a.Store.Update(func(d *Data) error {
		line = Log{ID: d.ID(), ExecutionID: runID, Level: level, Message: message, Time: now()}
		d.Logs = append(d.Logs, line)
		return nil
	})
	if err == nil {
		a.events.Publish(line)
	}
}
func (a *App) startRun(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	a.beginRun(w, id, nil)
}
func (a *App) beginRun(w http.ResponseWriter, id int64, plan *agentPlan) {
	var cases []Case
	a.runsMu.Lock()
	if a.active[id] {
		a.runsMu.Unlock()
		fail(w, 409, "任务正在执行")
		return
	}
	a.active[id] = true
	a.runsMu.Unlock()
	var run Execution
	err := a.Store.Update(func(d *Data) error {
		for i, t := range d.Tasks {
			if t.ID != id {
				continue
			}
			if t.Status == "running" {
				return errors.New("任务正在执行")
			}
			for _, c := range d.Cases {
				for _, suite := range d.Suites {
					if suite.ID == c.SuiteID && suite.ProjectID == t.ProjectID {
						cases = append(cases, c)
						break
					}
				}
			}
			if plan != nil {
				var err error
				cases, err = a.selectCases(cases, plan)
				if err != nil {
					return err
				}
			}
			if plan == nil {
				if err := validateDependencies(cases); err != nil {
					return err
				}
			}
			if len(cases) == 0 {
				return errors.New("所属项目还没有测试用例")
			}
			run = Execution{ID: d.ID(), TaskID: id, TaskName: t.Name, Status: "running", Total: len(cases), StartedAt: now(), Agent: plan != nil}
			d.Executions = append(d.Executions, run)
			d.Tasks[i].Status = "running"
			return nil
		}
		return errors.New("任务不存在")
	})
	if err != nil {
		a.runsMu.Lock()
		delete(a.active, id)
		a.runsMu.Unlock()
		fail(w, 400, err.Error())
		return
	}
	go a.execute(run, cases, plan)
	send(w, 202, run)
}
func (a *App) execute(run Execution, cases []Case, plan *agentPlan) {
	defer func() { a.runsMu.Lock(); delete(a.active, run.TaskID); a.runsMu.Unlock() }()
	a.writeLog(run.ID, "INFO", "执行开始 · "+run.TaskName)
	a.runWorkflow(&run, cases, plan)
	run.Status = "passed"
	if run.Failed+run.Skipped > 0 {
		run.Status = "failed"
	}
	finished := now()
	if err := a.Store.Update(func(d *Data) error {
		for i := range d.Executions {
			if d.Executions[i].ID == run.ID {
				d.Executions[i] = run
				d.Executions[i].FinishedAt = &finished
				break
			}
		}
		for i := range d.Tasks {
			if d.Tasks[i].ID == run.TaskID {
				d.Tasks[i].Status = run.Status
				break
			}
		}
		if plan != nil && plan.AutoBug {
			fileFailures(d, run)
		}
		return nil
	}); err != nil {
		a.writeLog(run.ID, "ERROR", "持久化运行结果失败: "+err.Error())
	}
	a.writeLog(run.ID, "INFO", fmt.Sprintf("执行完成 · %d 通过 / %d 失败 / %d 跳过", run.Passed, run.Failed, run.Skipped))
}
func (a *App) targetAllowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	if strings.ContainsAny(u.Path, "\\%") || strings.Contains(strings.ToLower(u.RawPath), "%2f") || strings.Contains(u.Path, "//") {
		return false
	}
	if clean := strings.TrimSuffix(u.Path, "/"); clean != "" && path.Clean(clean) != clean {
		return false
	}
	for _, prefix := range a.AllowTargets {
		base, err := url.Parse(prefix)
		if err != nil {
			continue
		}
		if u.Scheme == base.Scheme && strings.EqualFold(u.Host, base.Host) && (base.EscapedPath() == "" || base.EscapedPath() == "/" || u.EscapedPath() == base.EscapedPath() || strings.HasPrefix(u.EscapedPath(), strings.TrimRight(base.EscapedPath(), "/")+"/")) {
			return true
		}
	}
	return false
}
func (a *App) requestCase(c Case, bearer string, result *CaseResult) ([]byte, string) {
	if !a.targetAllowed(c.URL) {
		return nil, "blocked"
	}
	timeout := a.requestTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, c.Method, c.URL, strings.NewReader(c.Body))
	if err != nil {
		return nil, "request"
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if c.Body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: &http.Transport{DisableKeepAlives: true, Proxy: nil, DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext}}
	res, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, "timeout"
		}
		return nil, "network"
	}
	defer res.Body.Close()
	result.Actual = res.StatusCode
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, "timeout"
		}
		return nil, "read"
	}
	result.Bytes = len(body)
	result.ContentType = strings.SplitN(res.Header.Get("Content-Type"), ";", 2)[0]
	switch result.ContentType {
	case "application/json", "text/html", "text/plain", "application/xml", "application/problem+json", "":
	default:
		result.ContentType = "other"
	}
	if res.StatusCode != c.ExpectedStatus {
		return nil, "status"
	}
	if c.ExpectContains != "" && !strings.Contains(string(body), c.ExpectContains) {
		return nil, "content"
	}
	return body, ""
}
func (a *App) executionStream(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	exist := false
	for _, x := range a.Store.Snapshot().Executions {
		if x.ID == id {
			exist = true
		}
	}
	if !exist {
		fail(w, 404, "执行记录不存在")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Connection", "keep-alive")
	flusher, ok := w.(http.Flusher)
	if !ok {
		fail(w, 500, "streaming unavailable")
		return
	}
	ch := a.events.Subscribe()
	defer a.events.Unsubscribe(ch)
	// Existing history is sent first, then new events; clients deduplicate by id.
	snapshot := a.Store.Snapshot()
	for _, l := range snapshot.Logs {
		if l.ExecutionID == id {
			writeSSE(w, l)
		}
	}
	flusher.Flush()
	ticker := time.NewTicker(12 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case l := <-ch:
			if l.ExecutionID == id {
				writeSSE(w, l)
				flusher.Flush()
			}
		case <-ticker.C:
			_, _ = io.WriteString(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}
func writeSSE(w io.Writer, log Log) {
	b, _ := json.Marshal(log)
	_, _ = fmt.Fprintf(w, "id: %d\nevent: log\ndata: %s\n\n", log.ID, b)
}
func (a *App) executionsForTask(id int64) []Execution {
	d := a.Store.Snapshot()
	res := []Execution{}
	for _, e := range d.Executions {
		if e.TaskID == id {
			res = append(res, e)
		}
	}
	slices.Reverse(res)
	return res
}

var _ = strconv.Itoa
