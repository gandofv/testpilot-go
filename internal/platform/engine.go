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
	a.runsMu.Lock()
	if a.active[id] {
		a.runsMu.Unlock()
		fail(w, 409, "任务正在执行")
		return
	}
	a.active[id] = true
	a.runsMu.Unlock()
	var run Execution
	err = a.Store.Update(func(d *Data) error {
		for i, t := range d.Tasks {
			if t.ID != id {
				continue
			}
			if t.Status == "running" {
				return errors.New("任务正在执行")
			}
			count := 0
			for _, c := range d.Cases {
				for _, s := range d.Suites {
					if s.ID == c.SuiteID && s.ProjectID == t.ProjectID {
						count++
						break
					}
				}
			}
			if count == 0 {
				return errors.New("所属项目还没有测试用例")
			}
			run = Execution{ID: d.ID(), TaskID: id, TaskName: t.Name, Status: "running", Total: count, StartedAt: now()}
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
	go a.execute(run)
	send(w, 202, run)
}
func (a *App) execute(run Execution) {
	defer func() { a.runsMu.Lock(); delete(a.active, run.TaskID); a.runsMu.Unlock() }()
	a.writeLog(run.ID, "INFO", "执行开始 · "+run.TaskName)
	snapshot := a.Store.Snapshot()
	var projectID int64
	for _, t := range snapshot.Tasks {
		if t.ID == run.TaskID {
			projectID = t.ProjectID
		}
	}
	suites := map[int64]bool{}
	for _, s := range snapshot.Suites {
		if s.ProjectID == projectID {
			suites[s.ID] = true
		}
	}
	pass, failed := 0, 0
	for _, c := range snapshot.Cases {
		if !suites[c.SuiteID] {
			continue
		}
		a.writeLog(run.ID, "INFO", fmt.Sprintf("[%s] %s %s", c.Priority, c.Method, c.Name))
		err := a.runCase(c)
		if err != nil {
			failed++
			a.writeLog(run.ID, "ERROR", fmt.Sprintf("FAIL · %s · %v", c.Name, err))
		} else {
			pass++
			a.writeLog(run.ID, "SUCCESS", "PASS · "+c.Name)
		}
	}
	status := "passed"
	if failed > 0 {
		status = "failed"
	}
	finished := now()
	if err := a.Store.Update(func(d *Data) error {
		for i := range d.Executions {
			if d.Executions[i].ID == run.ID {
				d.Executions[i].Status = status
				d.Executions[i].Passed = pass
				d.Executions[i].Failed = failed
				d.Executions[i].FinishedAt = &finished
				break
			}
		}
		for i := range d.Tasks {
			if d.Tasks[i].ID == run.TaskID {
				d.Tasks[i].Status = status
				break
			}
		}
		return nil
	}); err != nil {
		a.writeLog(run.ID, "ERROR", "持久化运行结果失败: "+err.Error())
	}
	a.writeLog(run.ID, "INFO", fmt.Sprintf("执行完成 · %d 通过 / %d 失败", pass, failed))
}
func (a *App) targetAllowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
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
func (a *App) runCase(c Case) error {
	if !a.targetAllowed(c.URL) {
		return fmt.Errorf("目标地址未在 TEST_TARGET_ALLOWLIST 中: %s", c.URL)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, c.Method, c.URL, strings.NewReader(c.Body))
	if err != nil {
		return err
	}
	if c.Body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }, Transport: &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext, MaxIdleConnsPerHost: 2}}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1024*1024))
	if err != nil {
		return err
	}
	if res.StatusCode != c.ExpectedStatus {
		return fmt.Errorf("期望 HTTP %d，实际 HTTP %d", c.ExpectedStatus, res.StatusCode)
	}
	if c.ExpectContains != "" && !strings.Contains(string(body), c.ExpectContains) {
		return fmt.Errorf("响应未包含预期内容 %q", c.ExpectContains)
	}
	return nil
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
