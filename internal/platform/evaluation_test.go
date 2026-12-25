package platform

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEvaluationOffline(t *testing.T) {
	a := agentApp(t, "http://example.invalid")
	var run EvalRun
	agentAPI(t, a, "POST", "/api/agent/evaluation", map[string]bool{"useAI": true}, &run, 201)
	if len(run.Rows) != 10 || run.RuleMetrics.Total != 10 || run.RuleMetrics.Correct != 10 || run.RuleMetrics.TruePositive != 8 || run.ModelStatus != "unavailable" || run.ModelMetrics != nil {
		t.Fatalf("unexpected run %+v", run)
	}
	var history []EvalRun
	agentAPI(t, a, "GET", "/api/agent/evaluation", nil, &history, 200)
	if len(history) != 1 || history[0].ID != run.ID || history[0].Workflow == nil || history[0].Workflow.Correct != 9 {
		t.Fatalf("history %+v", history)
	}
	state := a.Store.Snapshot()
	if len(state.Executions) != 0 || len(state.Bugs) != 0 || len(state.Logs) != 0 {
		t.Fatal("evaluation must not write real execution history, logs or tickets")
	}
}
func TestEvaluationModelAndInvalid(t *testing.T) {
	a := agentApp(t, "http://example.invalid")
	bad := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p map[string]any
		if json.NewDecoder(r.Body).Decode(&p) != nil {
			t.Error("invalid payload")
		}
		msg := p["messages"].([]any)[1].(map[string]any)["content"].(string)
		var obs []EvalObservation
		if json.Unmarshal([]byte(msg), &obs) != nil || len(obs) != 10 {
			t.Error("observations missing")
		}
		predictions := []EvalPrediction{}
		for _, o := range obs {
			predictions = append(predictions, EvalPrediction{o.ID, ruleEval(o)})
		}
		predictions[1].Label = "server"
		if bad {
			predictions[1].ID = predictions[0].ID
		}
		result, _ := json.Marshal(evalResponse{predictions})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(result)}}}})
	}))
	defer server.Close()
	a.ai = modelClient{endpoint: server.URL, model: "mock"}
	var run EvalRun
	agentAPI(t, a, "POST", "/api/agent/evaluation", map[string]bool{"useAI": true}, &run, 201)
	if run.ModelStatus != "completed" || run.ModelMetrics == nil || run.ModelMetrics.Correct != 9 || run.ModelMetrics.FalsePositive != 1 {
		t.Fatalf("unexpected score %+v", run)
	}
	bad = true
	agentAPI(t, a, "POST", "/api/agent/evaluation", map[string]bool{"useAI": true}, &run, 201)
	// Decode into reused object may retain omitted fields; read persisted run instead.
	rows := a.Store.Snapshot().Evaluations
	if rows[1].ModelStatus != "failed" || rows[1].ModelMetrics != nil {
		t.Fatalf("invalid model accepted %+v", rows[1])
	}
}
