package platform

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"time"
)

type evalScenario struct {
	id, name, body, expected, truth string
	status                          int
}

var evalScenarios = []evalScenario{
	{"01", "正常健康检查", `{"status":"ok"}`, "ok", "pass", 200},
	{"02", "正常资源查询", `{"id":42}`, "42", "pass", 200},
	{"03", "缺少字段", `{"result":"ok"}`, "orderId", "content", 200},
	{"04", "错误内容", `{"status":"pending"}`, "complete", "content", 200},
	{"05", "身份认证失败", `{"error":"authentication required"}`, "", "auth", 401},
	{"06", "权限拒绝", `{"error":"forbidden"}`, "", "auth", 403},
	{"07", "资源不存在", `{"error":"not found"}`, "", "not_found", 404},
	{"08", "频率限制", `{"error":"rate limit"}`, "", "rate_limit", 429},
	{"09", "服务内部错误", `{"error":"internal"}`, "", "server", 500},
	{"10", "网关超时响应", `{"error":"gateway timeout"}`, "", "server", 504},
}
var evalLabels = []string{"pass", "content", "auth", "not_found", "rate_limit", "server", "timeout", "network", "other"}

type EvalObservation struct {
	ID          string `json:"id"`
	Expected    int    `json:"expected"`
	Actual      int    `json:"actual"`
	Kind        string `json:"kind"`
	ContentType string `json:"contentType"`
	Bytes       int    `json:"bytes"`
	Elapsed     int64  `json:"elapsedMs"`
}
type EvalPrediction struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}
type evalResponse struct {
	Predictions []EvalPrediction `json:"predictions"`
}
type EvalRow struct {
	Observation   EvalObservation `json:"observation"`
	Name          string          `json:"name"`
	Truth         string          `json:"truth"`
	Rule          string          `json:"rule"`
	RuleDiagnosis string          `json:"ruleDiagnosis"`
	Model         string          `json:"model,omitempty"`
}
type EvalMetrics struct {
	Correct          int `json:"correct"`
	DetectionCorrect int `json:"detectionCorrect"`
	TruePositive     int `json:"truePositive"`
	FalsePositive    int `json:"falsePositive"`
	FalseNegative    int `json:"falseNegative"`
	Total            int `json:"total"`
}
type EvalRun struct {
	Workflow     *WorkflowEvaluation `json:"workflow,omitempty"`
	ID           int64               `json:"id"`
	CreatedAt    time.Time           `json:"createdAt"`
	Suite        string              `json:"suite"`
	ModelName    string              `json:"modelName,omitempty"`
	ModelStatus  string              `json:"modelStatus"`
	ModelError   string              `json:"modelError,omitempty"`
	RuleMs       int64               `json:"ruleMs"`
	HTTPMs       int64               `json:"httpMs"`
	ModelMs      *int64              `json:"modelMs,omitempty"`
	RuleMetrics  EvalMetrics         `json:"ruleMetrics"`
	ModelMetrics *EvalMetrics        `json:"modelMetrics,omitempty"`
	Rows         []EvalRow           `json:"rows"`
}

func ruleEval(o EvalObservation) string {
	switch o.Kind {
	case "":
		return "pass"
	case "content", "timeout", "network":
		return o.Kind
	case "status":
		switch {
		case o.Actual == 401 || o.Actual == 403:
			return "auth"
		case o.Actual == 404:
			return "not_found"
		case o.Actual == 429:
			return "rate_limit"
		case o.Actual >= 500:
			return "server"
		}
	}
	return "other"
}
func scoreEval(rows []EvalRow, model bool) EvalMetrics {
	m := EvalMetrics{Total: len(rows)}
	for _, r := range rows {
		p := r.Rule
		if model {
			p = r.Model
		}
		if p == r.Truth {
			m.Correct++
		}
		pred, actual := p != "pass", r.Truth != "pass"
		if pred == actual {
			m.DetectionCorrect++
		}
		if pred && actual {
			m.TruePositive++
		}
		if pred && !actual {
			m.FalsePositive++
		}
		if !pred && actual {
			m.FalseNegative++
		}
	}
	return m
}
func (a *App) evaluationRoutes(m *http.ServeMux) {
	m.Handle("GET /api/agent/evaluation", a.protect("viewer", func(w http.ResponseWriter, r *http.Request) {
		d := a.Store.Snapshot()
		slices.Reverse(d.Evaluations)
		send(w, 200, d.Evaluations)
	}))
	m.Handle("POST /api/agent/evaluation", a.protect("editor", a.runEvaluation))
}
func (a *App) runEvaluation(w http.ResponseWriter, r *http.Request) {
	var p struct {
		UseAI bool `json:"useAI"`
	}
	if decodeJSON(r, &p) != nil {
		fail(w, 400, "无效评测请求")
		return
	}
	if !a.evalMu.TryLock() {
		fail(w, 409, "评测已在运行")
		return
	}
	defer a.evalMu.Unlock()
	run := EvalRun{CreatedAt: now(), Suite: "synthetic-api-v1", ModelStatus: "not_requested"}
	// Only this isolated, read-only loopback fixture can receive evaluation requests.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			w.WriteHeader(405)
			return
		}
		for _, s := range evalScenarios {
			if r.URL.Path == "/"+s.id {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(s.status)
				_, _ = w.Write([]byte(s.body))
				return
			}
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	fixture := &App{AllowTargets: []string{server.URL}}
	observations := []EvalObservation{}
	start := time.Now()
	for _, s := range evalScenarios {
		c := Case{Method: "GET", URL: server.URL + "/" + s.id, ExpectedStatus: 200, ExpectContains: s.expected}
		result := CaseResult{Expected: 200}
		t := time.Now()
		_, k := fixture.requestCase(c, "", &result)
		o := EvalObservation{s.id, 200, result.Actual, k, result.ContentType, result.Bytes, time.Since(t).Microseconds() / 1000}
		observations = append(observations, o)
		run.Rows = append(run.Rows, EvalRow{Observation: o, Name: s.name, Truth: s.truth})
	}
	run.HTTPMs = time.Since(start).Microseconds() / 1000
	start = time.Now()
	for i := range run.Rows {
		o := run.Rows[i].Observation
		run.Rows[i].Rule = ruleEval(o)
		run.Rows[i].RuleDiagnosis = diagnose(o.Kind, o.Actual)
	}
	run.RuleMetrics = scoreEval(run.Rows, false)
	run.RuleMs = time.Since(start).Microseconds() / 1000
	if p.UseAI {
		run.ModelName = a.ai.name()
		if run.ModelName == "" {
			run.ModelStatus = "unavailable"
			run.ModelError = "尚未配置模型服务"
		} else {
			var result evalResponse
			t := time.Now()
			err := a.ai.ask(r.Context(), "Classify each synthetic HTTP observation using exactly one label from "+strings.Join(evalLabels, ",")+". Empty kind means pass; status distinguishes authentication/permission, missing resource, rate limit or server response. Return predictions with each id exactly once. Do not infer root causes.", observations, &result)
			ms := time.Since(t).Microseconds() / 1000
			run.ModelMs = &ms
			if err == nil {
				if len(result.Predictions) != len(run.Rows) {
					err = fmt.Errorf("模型预测条数不匹配")
				} else {
					seen := map[string]bool{}
					for _, v := range result.Predictions {
						i := slices.IndexFunc(run.Rows, func(row EvalRow) bool { return row.Observation.ID == v.ID })
						if i < 0 || seen[v.ID] || !slices.Contains(evalLabels, v.Label) {
							err = fmt.Errorf("模型返回无效或重复 ID / 标签")
							break
						}
						seen[v.ID] = true
						run.Rows[i].Model = v.Label
					}
				}
			}
			if err != nil {
				run.ModelStatus = "failed"
				run.ModelError = err.Error()
				for i := range run.Rows {
					run.Rows[i].Model = ""
				}
			} else {
				run.ModelStatus = "completed"
				m := scoreEval(run.Rows, true)
				run.ModelMetrics = &m
			}
		}
	}
	workflow, err := evaluateWorkflows()
	if err != nil {
		fail(w, 500, "无法运行隔离执行评测")
		return
	}
	run.Workflow = workflow
	if err := a.Store.Update(func(d *Data) error {
		run.ID = d.ID()
		d.Evaluations = append(d.Evaluations, run)
		if len(d.Evaluations) > 30 {
			d.Evaluations = d.Evaluations[len(d.Evaluations)-30:]
		}
		return nil
	}); err != nil {
		fail(w, 500, "无法保存评测")
		return
	}
	send(w, 201, run)
}
