package platform

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// WorkflowEvaluation is separate from real-model classification. It exercises
// the production scheduler with deterministic local HTTP and model fixtures.
type WorkflowEvaluation struct {
	Suite           string            `json:"suite"`
	Correct         int               `json:"correct"`
	Total           int               `json:"total"`
	CasesPassed     int               `json:"casesPassed"`
	CasesFailed     int               `json:"casesFailed"`
	CasesSkipped    int               `json:"casesSkipped"`
	PlannerAttempts int               `json:"plannerAttempts"`
	PlannerInvalid  int               `json:"plannerInvalid"`
	PlannerErrors   int               `json:"plannerErrors"`
	RetryAttempts   int               `json:"retryAttempts"`
	RetryRecovered  int               `json:"retryRecovered"`
	ElapsedMs       int64             `json:"elapsedMs"`
	Rows            []WorkflowEvalRow `json:"rows"`
}

type WorkflowEvalRow struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	Passed           bool            `json:"passed"`
	Expected         []string        `json:"expected"`
	Actual           []string        `json:"actual"`
	ExpectedRequests []string        `json:"expectedRequests"`
	Requests         []string        `json:"requests"`
	Metrics          WorkflowMetrics `json:"metrics"`
	Checks           []string        `json:"checks"` // discrepancies only; never label a failed check as a pass
}

type workflowFixture struct {
	id, name, model, behavior                                 string
	expected, requests                                        []string
	plannerAttempts, invalid, modelErrors, retries, recovered int
	fallback                                                  string
}

var workflowFixtures = []workflowFixture{
	{"01", "依赖链与有效模型选择", "valid", "ok", []string{"3:pass", "1:pass", "2:pass"}, []string{"GET /independent", "GET /source", "GET /item/42"}, 1, 0, 0, 0, 0, ""},
	{"02", "模型选择未就绪用例", "unready", "ok", []string{"1:pass", "2:pass", "3:pass"}, []string{"GET /source", "GET /item/42", "GET /independent"}, 1, 1, 0, 0, 0, "invalid_decision"},
	{"03", "模型返回额外工具参数", "extra", "ok", []string{"1:pass", "2:pass", "3:pass"}, []string{"GET /source", "GET /item/42", "GET /independent"}, 1, 1, 0, 0, 0, "invalid_decision"},
	{"04", "模型服务不可用", "error", "ok", []string{"1:pass", "2:pass", "3:pass"}, []string{"GET /source", "GET /item/42", "GET /independent"}, 1, 0, 1, 0, 0, "model_error"},
	{"05", "未配置模型时本地降级", "unavailable", "ok", []string{"1:pass", "2:pass", "3:pass"}, []string{"GET /source", "GET /item/42", "GET /independent"}, 0, 0, 0, 0, 0, "unavailable"},
	{"06", "首次 503，复测恢复但保留失败", "", "flaky", []string{"1:status", "3:pass", "2:skipped"}, []string{"GET /source", "GET /source", "GET /independent"}, 0, 0, 0, 1, 1, ""},
	{"07", "上游成功但 JSON 变量缺失", "", "missing", []string{"1:pass", "3:pass", "2:skipped"}, []string{"GET /source", "GET /independent"}, 0, 0, 0, 0, 0, ""},
	{"08", "写请求失败不得自动复测", "", "write", []string{"1:status", "3:pass", "2:skipped"}, []string{"POST /source", "GET /independent"}, 0, 0, 0, 0, 0, ""},
	{"09", "真实本地响应超时", "", "timeout", []string{"1:timeout", "3:pass", "2:skipped"}, []string{"GET /source", "GET /source", "GET /independent"}, 0, 0, 0, 1, 0, ""},
}

func evaluateWorkflows() (*WorkflowEvaluation, error) {
	started := time.Now()
	dir, err := os.MkdirTemp("", "testpilot-workflow-eval-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	result := &WorkflowEvaluation{Suite: "synthetic-workflow-v1", Total: len(workflowFixtures)}
	for _, fixture := range workflowFixtures {
		row, run, err := evaluateWorkflow(dir, fixture)
		if err != nil {
			return nil, err
		}
		result.Rows = append(result.Rows, row)
		if row.Passed {
			result.Correct++
		}
		result.CasesPassed += run.Passed
		result.CasesFailed += run.Failed
		result.CasesSkipped += run.Skipped
		result.PlannerAttempts += row.Metrics.PlannerAttempts
		result.PlannerInvalid += row.Metrics.PlannerInvalid
		result.PlannerErrors += row.Metrics.PlannerErrors
		result.RetryAttempts += row.Metrics.RetryAttempts
		result.RetryRecovered += row.Metrics.RetryRecovered
	}
	result.ElapsedMs = time.Since(started).Milliseconds()
	return result, nil
}

func evaluateWorkflow(dir string, f workflowFixture) (WorkflowEvalRow, Execution, error) {
	row := WorkflowEvalRow{ID: f.id, Name: f.name, Expected: f.expected, ExpectedRequests: f.requests, Checks: []string{}}
	var mu sync.Mutex
	requests := []string{}
	sourceCalls, modelCalls := 0, 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		if r.URL.Path == "/source" {
			sourceCalls++
		}
		n := sourceCalls
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/source":
			switch f.behavior {
			case "flaky":
				if n == 1 {
					w.WriteHeader(503)
					return
				}
			case "write":
				w.WriteHeader(503)
				return
			case "missing":
				fmt.Fprint(w, `{"other":42}`)
				return
			case "timeout":
				w.WriteHeader(200)
				w.(http.Flusher).Flush()
				<-r.Context().Done()
				return
			}
			fmt.Fprint(w, `{"id":42}`)
		case "/item/42", "/independent":
			fmt.Fprint(w, `{"status":"ok"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer target.Close()
	store := &Store{path: filepath.Join(dir, f.id+".json")}
	a := &App{Store: store, events: NewEventHub(), AllowTargets: []string{target.URL}}
	if f.behavior == "timeout" {
		a.requestTimeout = 300 * time.Millisecond
	}
	if f.model != "" && f.model != "unavailable" {
		model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			modelCalls++
			mu.Unlock()
			var answer string
			switch f.model {
			case "valid":
				answer = `{"id":3}`
			case "unready":
				answer = `{"id":2}`
			case "extra":
				answer = `{"id":3,"url":"http://invalid.example"}`
			case "error":
				w.WriteHeader(503)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": answer}}}})
		}))
		defer model.Close()
		a.ai = modelClient{endpoint: model.URL, model: "fixture-only"}
	}
	method := "GET"
	if f.behavior == "write" {
		method = "POST"
	}
	cases := []Case{
		{ID: 1, SuiteID: 1, Name: "source", Type: "api", Priority: "P0", Method: method, URL: target.URL + "/source", ExpectedStatus: 200, Alias: "source"},
		{ID: 2, SuiteID: 1, Name: "dependent", Type: "api", Priority: "P1", Method: "GET", URL: target.URL + "/item/{{source.id}}", ExpectedStatus: 200},
		{ID: 3, SuiteID: 1, Name: "independent", Type: "api", Priority: "P2", Method: "GET", URL: target.URL + "/independent", ExpectedStatus: 200},
	}
	plan := &agentPlan{Cases: cases, UseAI: f.model != "", Retry: true, AllowWrites: f.behavior == "write"}
	selected, err := a.selectCases(cases, plan)
	if err != nil {
		return row, Execution{}, err
	}
	run := Execution{ID: 1, Agent: true, Total: len(selected)}
	a.runWorkflow(&run, selected, plan)
	row.Metrics = *run.Workflow
	mu.Lock()
	row.Requests = append([]string(nil), requests...)
	calls := modelCalls
	mu.Unlock()
	for _, r := range run.Results {
		k := r.Kind
		if k == "" {
			k = "pass"
		}
		row.Actual = append(row.Actual, fmt.Sprintf("%d:%s", r.CaseID, k))
	}
	if !slices.Equal(row.Actual, row.Expected) {
		row.Checks = append(row.Checks, "用例结果或执行顺序不符")
	}
	if !slices.Equal(row.Requests, row.ExpectedRequests) {
		row.Checks = append(row.Checks, "实际 HTTP 请求不符")
	}
	m := row.Metrics
	if m.PlannerAttempts != f.plannerAttempts || calls != f.plannerAttempts || m.PlannerInvalid != f.invalid || m.PlannerErrors != f.modelErrors || m.Fallback != f.fallback {
		row.Checks = append(row.Checks, "模型调用或降级统计不符")
	}
	if m.RetryAttempts != f.retries || m.RetryRecovered != f.recovered {
		row.Checks = append(row.Checks, "复测统计不符")
	}
	if run.Total != len(run.Results) || run.Passed+run.Failed+run.Skipped != run.Total {
		row.Checks = append(row.Checks, "执行计数不一致")
	}
	row.Passed = len(row.Checks) == 0
	return row, run, nil
}
