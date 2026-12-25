package platform

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestWorkflowEvaluation(t *testing.T) {
	w, err := evaluateWorkflows()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range w.Rows {
		if !row.Passed {
			t.Errorf("%s: %+v", row.Name, row)
		}
	}
	if w.Total != 9 || w.Correct != 9 || w.CasesPassed != 20 || w.CasesFailed != 3 || w.CasesSkipped != 4 ||
		w.PlannerAttempts != 4 || w.PlannerInvalid != 2 || w.PlannerErrors != 1 || w.RetryAttempts != 2 || w.RetryRecovered != 1 {
		t.Fatalf("unexpected totals: %+v", w)
	}
}
func TestCycleRejectedBeforeHTTP(t *testing.T) {
	var requests atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, `{"id":42}`)
	}))
	defer target.Close()
	a := agentApp(t, target.URL)
	c := []Case{
		{ID: 101, SuiteID: 7, Name: "A", Alias: "a", URL: target.URL + "/{{b.id}}", Priority: "P0", Method: "GET", Type: "api", ExpectedStatus: 200},
		{ID: 102, SuiteID: 7, Name: "B", Alias: "b", URL: target.URL + "/{{a.id}}", Priority: "P0", Method: "GET", Type: "api", ExpectedStatus: 200},
	}
	if err := a.Store.Update(func(d *Data) error { d.Cases = append(d.Cases, c...); return nil }); err != nil {
		t.Fatal(err)
	}
	agentAPI(t, a, "POST", "/api/agent/run/4", agentPlan{Cases: c}, nil, 400)
	agentAPI(t, a, "POST", "/api/tasks/4/run", nil, nil, 400)
	if len(a.Store.Snapshot().Executions) != 0 || requests.Load() != 0 {
		t.Fatal("cyclic plan started")
	}
	agentAPI(t, a, "POST", "/api/agent/import", map[string]any{"suiteId": 7, "cases": c}, nil, 400)
	if len(a.Store.Snapshot().Cases) != 6 {
		t.Fatal("partial cyclic import")
	}
}
func TestAgentUnavailableFallbackAPI(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"id":42}`) }))
	defer target.Close()
	a := agentApp(t, target.URL)
	cs := []Case{{SuiteID: 7, Name: "local", Priority: "P0", Method: "GET", URL: target.URL, ExpectedStatus: 200, Type: "api"}}
	var saved []Case
	agentAPI(t, a, "POST", "/api/agent/import", map[string]any{"suiteId": 7, "cases": cs}, &saved, 201)
	var started Execution
	agentAPI(t, a, "POST", "/api/agent/run/4", agentPlan{Cases: saved, UseAI: true}, &started, 202)
	run := finish(t, a, started.ID)
	if run.Status != "passed" || run.Workflow == nil || run.Workflow.Fallback != "unavailable" || run.Workflow.PlannerAttempts != 0 {
		t.Fatalf("unexpected run %+v", run)
	}
}

func TestStrictPlannerDecision(t *testing.T) {
	for _, payload := range []string{`{"id":1,"id":2}`, `{"ID":1}`, `{"id":1,"url":"http://invalid.example"}`, `{"id":1.5}`, `{"id":0}`, `{}`, `null`, `[]`} {
		var d decision
		if json.Unmarshal([]byte(payload), &d) == nil {
			t.Errorf("accepted ambiguous model output: %s", payload)
		}
	}
	var d decision
	if err := json.Unmarshal([]byte(`{"id":1}`), &d); err != nil || d.ID != 1 {
		t.Fatal(d, err)
	}
}
