package platform

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

type agentPlan struct {
	Cases       []Case `json:"cases"`
	Goal        string `json:"goal"`
	UseAI       bool   `json:"useAI"`
	AllowWrites bool   `json:"allowWrites"`
	AutoBug     bool   `json:"autoBug"`
	Retry       bool   `json:"retry"`
}

type CaseResult struct {
	Bytes       int    `json:"bytes"`
	ContentType string `json:"contentType,omitempty"`
	CaseID      int64  `json:"caseId"`
	Name        string `json:"name"`
	Method      string `json:"method"`
	Expected    int    `json:"expected"`
	Actual      int    `json:"actual"`
	Elapsed     int64  `json:"elapsedMs"`
	Kind        string `json:"kind"`
	Diagnosis   string `json:"diagnosis"`
	History     string `json:"history,omitempty"`
	Retry       string `json:"retry,omitempty"`
}

type Bug struct {
	ID          int64     `json:"id"`
	TaskID      int64     `json:"taskId"`
	RunID       int64     `json:"runId"`
	CaseID      int64     `json:"caseId"`
	Title       string    `json:"title"`
	Evidence    string    `json:"evidence"`
	Advice      string    `json:"advice"`
	Status      string    `json:"status"`
	Fingerprint string    `json:"fingerprint"`
	Count       int       `json:"count"`
	Updated     time.Time `json:"updated"`
}

func (a *App) agentRoutes(m *http.ServeMux) {
	m.Handle("GET /api/agent", a.protect("viewer", func(w http.ResponseWriter, r *http.Request) {
		d := a.Store.Snapshot()
		slices.Reverse(d.Bugs)
		send(w, 200, map[string]any{"model": a.ai.name(), "bugs": d.Bugs, "targets": a.AllowTargets})
	}))
	m.Handle("POST /api/agent/check", a.protect("editor", a.checkModel))
	m.Handle("POST /api/agent/generate", a.protect("editor", a.generate))
	m.Handle("POST /api/agent/import", a.protect("editor", a.importDrafts))
	m.Handle("POST /api/agent/run/{id}", a.protect("editor", func(w http.ResponseWriter, r *http.Request) {
		id, err := idParam(r)
		var p agentPlan
		if err != nil || decodeJSON(r, &p) != nil || len(p.Goal) > 2000 || len(p.Cases) < 1 || len(p.Cases) > 30 {
			fail(w, 400, "请提交 1–30 条已审核用例，目标不超过 2000 字节")
			return
		}
		if p.UseAI && a.ai.name() == "" {
			fail(w, 400, "尚未配置模型服务")
			return
		}
		a.beginRun(w, id, &p)
	}))
	m.Handle("POST /api/agent/bugs/{id}", a.protect("editor", a.createBugs))
	m.Handle("PUT /api/agent/bugs/{id}", a.protect("editor", a.changeBug))
}

func readonly(c Case) bool { return c.Method == "GET" || c.Method == "HEAD" }

func (a *App) selectCases(all []Case, p *agentPlan) ([]Case, error) {
	selected := make([]Case, 0, len(p.Cases))
	seen := map[int64]bool{}
	for _, c := range p.Cases {
		// Match the exact reviewed snapshot, including assertions and request body.
		i := slices.IndexFunc(all, func(x Case) bool { return x.ID == c.ID })
		if i < 0 || seen[c.ID] {
			return nil, errors.New("用例重复或不属于当前任务项目")
		}
		original := all[i]
		c.CreatedAt = original.CreatedAt
		if c != original {
			return nil, errors.New("用例已变更，请刷新后重新审核")
		}
		if !readonly(c) && !p.AllowWrites {
			return nil, errors.New("涉及写操作，请先确认测试环境和请求内容")
		}
		if err := a.checkCase(c); err != nil {
			return nil, err
		}
		seen[c.ID] = true
		selected = append(selected, c)
	}
	return selected, validateDependencies(selected)
}

func (a *App) importDrafts(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SuiteID int64  `json:"suiteId"`
		Cases   []Case `json:"cases"`
	}
	if decodeJSON(r, &req) != nil || len(req.Cases) == 0 || len(req.Cases) > 30 {
		fail(w, 400, "请选择 1–30 条用例")
		return
	}
	err := a.Store.Update(func(d *Data) error {
		if !containsSuite(d, req.SuiteID) {
			return errors.New("用例集不存在")
		}
		for i := range req.Cases {
			c := &req.Cases[i]
			c.SuiteID = req.SuiteID
			c.ID = d.ID()
			c.CreatedAt = now()
			c.Type = "api"
			if err := a.checkCase(*c); err != nil {
				return err
			}
			d.Cases = append(d.Cases, *c)
		}
		return validateDependencies(req.Cases)
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 201, req.Cases)
}

func diagnose(k string, actual int) string {
	switch k {
	case "":
		return "通过"
	case "skipped":
		return "依赖未通过、变量缺失或循环依赖，未发送请求。"
	case "blocked":
		return "目标未通过白名单检查，请核对测试环境。"
	case "timeout":
		return "请求超时，请检查服务延迟和网络。"
	case "network":
		return "连接失败，请检查服务可用性、证书或端口。"
	case "request":
		return "请求构造失败，请检查 URL 和方法。"
	case "read":
		return "读取响应失败，请检查连接中断。"
	case "content":
		return "状态码符合预期，响应缺少预期文本。请对照接口契约核实字段和测试数据。"
	}
	switch {
	case actual == 401 || actual == 403:
		return "疑似身份或权限问题，请核对测试凭据、会话和角色。"
	case actual == 404:
		return "资源未找到，请核对路由、版本和数据是否存在。"
	case actual == 429:
		return "请求受限，请核对频率和配额。"
	case actual >= 500:
		return "服务端返回错误，请对照请求时间排查服务及其依赖日志。"
	case actual >= 400:
		return "请求被拒绝，请检查参数、前置数据和业务约束。"
	default:
		return "状态码不符，请核对接口契约和断言。"
	}
}

func compareHistory(d Data, run Execution, r CaseResult) string {
	n, failed := 0, 0
	for i := len(d.Executions) - 1; i >= 0 && n < 5; i-- {
		e := d.Executions[i]
		if e.TaskID != run.TaskID || e.ID >= run.ID {
			continue
		}
		for _, prev := range e.Results {
			if prev.CaseID == r.CaseID && prev.Kind != "skipped" && prev.Expected == r.Expected && prev.Method == r.Method {
				n++
				if prev.Kind != "" {
					failed++
				}
				break
			}
		}
	}
	if n == 0 {
		return "暂无同任务历史"
	}
	return fmt.Sprintf("该用例此前 %d 次中失败 %d 次", n, failed)
}

func fileFailures(d *Data, e Execution) int {
	n := 0
	for _, r := range e.Results {
		if r.Kind == "" || r.Kind == "skipped" || r.Kind == "blocked" || r.Kind == "request" {
			continue
		}
		key := fmt.Sprintf("%d/%d/%s/%s/%d/%d", e.TaskID, r.CaseID, r.Method, r.Kind, r.Expected, r.Actual)
		at := slices.IndexFunc(d.Bugs, func(b Bug) bool { return b.Fingerprint == key })
		if at < 0 {
			d.Bugs = append(d.Bugs, Bug{ID: d.ID(), TaskID: e.TaskID, CaseID: r.CaseID, Fingerprint: key})
			at = len(d.Bugs) - 1
		}
		b := &d.Bugs[at]
		if b.RunID >= e.ID {
			continue
		}
		b.RunID = e.ID
		b.Count++
		b.Updated = now()
		if b.Status != "investigating" {
			b.Status = "open"
		}
		b.Title = fmt.Sprintf("%s · %s", r.Name, map[string]string{"status": "状态码不符", "content": "内容断言失败", "network": "连接失败", "timeout": "请求超时", "read": "响应读取失败"}[r.Kind])
		actual := "未收到响应"
		if r.Actual > 0 {
			actual = fmt.Sprintf("HTTP %d", r.Actual)
		}
		b.Evidence = fmt.Sprintf("任务 #%d，按原配置运行 #%d %s。预期 HTTP %d，实际 %s，耗时 %d ms。%s %s", e.TaskID, r.CaseID, r.Method, r.Expected, actual, r.Elapsed, r.History, r.Retry)
		if r.ContentType != "" {
			b.Evidence += fmt.Sprintf(" 响应 %s，已读 %d B。", r.ContentType, r.Bytes)
		}
		b.Advice = strings.TrimSpace(r.Diagnosis + " " + e.Summary)
		n++
	}
	return n
}

func (a *App) createBugs(w http.ResponseWriter, r *http.Request) {
	id, _ := idParam(r)
	n := 0
	err := a.Store.Update(func(d *Data) error {
		for _, e := range d.Executions {
			if e.ID == id && len(e.Results) > 0 {
				n = fileFailures(d, e)
				return nil
			}
		}
		return errors.New("此执行没有可用的结构化结果")
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 200, map[string]int{"updated": n})
}

func (a *App) changeBug(w http.ResponseWriter, r *http.Request) {
	id, _ := idParam(r)
	var input struct {
		Status string `json:"status"`
	}
	if decodeJSON(r, &input) != nil || !slices.Contains([]string{"open", "investigating", "closed"}, input.Status) {
		fail(w, 400, "工单状态无效")
		return
	}
	err := a.Store.Update(func(d *Data) error {
		for i, b := range d.Bugs {
			if b.ID == id {
				d.Bugs[i].Status = input.Status
				d.Bugs[i].Updated = now()
				return nil
			}
		}
		return errors.New("工单不存在")
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 200, input)
}
