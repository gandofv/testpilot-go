package platform

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func agentAPI(t *testing.T, a *App, method, path string, input, out any, want int) {
	t.Helper()
	raw, _ := json.Marshal(input)
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test-session")
	w := httptest.NewRecorder()
	a.Route().ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("%s got %d: %s", path, w.Code, w.Body)
	}
	if out != nil {
		var result struct{ Data json.RawMessage }
		if json.Unmarshal(w.Body.Bytes(), &result) != nil || json.Unmarshal(result.Data, out) != nil {
			t.Fatal(w.Body.String())
		}
	}
}
func agentApp(t *testing.T, target string) *App {
	a := NewApp(testStore(t), t.TempDir(), []string{target})
	a.ai = modelClient{}
	a.sessions["test-session"] = session{14, now().Add(time.Hour)}
	return a
}
func finish(t *testing.T, a *App, id int64) Execution {
	t.Helper()
	for i := 0; i < 500; i++ {
		a.runsMu.Lock()
		busy := a.active[4]
		a.runsMu.Unlock()
		if !busy {
			for _, e := range a.Store.Snapshot().Executions {
				if e.ID == id {
					return e
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("run did not finish")
	return Execution{}
}

func TestAgentChainAndTickets(t *testing.T) {
	var reads, writes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/create":
			writes.Add(1)
			fmt.Fprint(w, `{"item":{"id":123},"token":"sensitive-value"}`)
		case "/items/123":
			if r.Header.Get("Authorization") != "Bearer sensitive-value" {
				t.Error("missing dynamic token")
			}
			if reads.Add(1)%2 == 1 {
				w.WriteHeader(503)
			}
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	a := agentApp(t, srv.URL)
	var drafts draftResponse
	agentAPI(t, a, "POST", "/api/agent/generate", draftInput{Base: srv.URL, Spec: "GET /items/{{new.item.id}} 200\nPOST /create 200\nGET /skip/{{lookup.id}} 200"}, &drafts, 200)
	drafts.Cases[0].BearerRef = "{{new.token}}"
	drafts.Cases[0].Alias = "lookup"
	drafts.Cases[1].Alias = "new"
	var saved []Case
	agentAPI(t, a, "POST", "/api/agent/import", map[string]any{"suiteId": 7, "cases": drafts.Cases}, &saved, 201)
	plan := agentPlan{Cases: saved, AutoBug: true, Retry: true}
	agentAPI(t, a, "POST", "/api/agent/run/4", plan, nil, 400)
	plan.AllowWrites = true
	agentAPI(t, a, "POST", "/api/agent/run/5", plan, nil, 400)
	saved[0].ExpectedStatus = 503
	agentAPI(t, a, "POST", "/api/agent/run/4", plan, nil, 400)
	saved[0].ExpectedStatus = 200
	for i := 1; i <= 2; i++ {
		var e Execution
		agentAPI(t, a, "POST", "/api/agent/run/4", plan, &e, 202)
		run := finish(t, a, e.ID)
		if run.Passed != 1 || run.Failed != 1 || run.Skipped != 1 || run.Results[0].Name != saved[1].Name || !strings.Contains(run.Results[1].Retry, "复测通过") {
			t.Fatalf("%+v", run)
		}
		agentAPI(t, a, "POST", fmt.Sprintf("/api/agent/bugs/%d", e.ID), nil, nil, 200)
		bugs := a.Store.Snapshot().Bugs
		if len(bugs) != 1 || bugs[0].Count != i || bugs[0].Status != "open" {
			t.Fatal(bugs)
		}
		agentAPI(t, a, "PUT", fmt.Sprintf("/api/agent/bugs/%d", bugs[0].ID), map[string]string{"status": "closed"}, nil, 200)
	}
	if reads.Load() != 4 || writes.Load() != 2 {
		t.Fatal("wrong request counts")
	}
	data, _ := os.ReadFile(a.Store.path)
	if bytes.Contains(data, []byte("sensitive-value")) {
		t.Fatal("persisted response secret")
	}
	restored, err := NewStore(a.Store.path, "")
	if err != nil || restored.Snapshot().Bugs[0].Status != "closed" {
		t.Fatal("lost ticket")
	}
}

func TestAgentModelIntegration(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/b" {
			w.WriteHeader(401)
		}
		fmt.Fprint(w, "private-response")
	}))
	defer target.Close()
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("Authorization") != "Bearer fixture-key" || bytes.Contains(body, []byte("private-response")) || bytes.Contains(body, []byte(target.URL)) {
			t.Error("incorrect model request")
		}
		answer := `{"summary":"#102 疑似凭据失效，核对角色。"}`
		if bytes.Contains(body, []byte("OpenAPI")) {
			answer = `{"cases":[{"url":"/a","name":"A","method":"GET","expectedStatus":200},{"url":"/b","name":"B","method":"GET","expectedStatus":200}]}`
		}
		if bytes.Contains(body, []byte("Select one")) {
			answer = `{"id":102}`
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, answer)
	}))
	defer model.Close()
	a := agentApp(t, target.URL)
	a.ai = modelClient{model.URL, "fixture-key", "fixture-model"}
	var drafts draftResponse
	agentAPI(t, a, "POST", "/api/agent/generate", draftInput{Base: target.URL, UseAI: true, Spec: "生成两条用例"}, &drafts, 200)
	var cases []Case
	agentAPI(t, a, "POST", "/api/agent/import", map[string]any{"suiteId": 7, "cases": drafts.Cases}, &cases, 201)
	var e Execution
	agentAPI(t, a, "POST", "/api/agent/run/4", agentPlan{UseAI: true, Cases: cases, AutoBug: true}, &e, 202)
	run := finish(t, a, e.ID)
	if run.Results[0].CaseID != 102 || run.Failed != 1 || run.Passed != 1 || !strings.Contains(run.Summary, "凭据") || calls.Load() != 3 {
		t.Fatalf("%+v", run)
	}
	if !strings.Contains(a.Store.Snapshot().Bugs[0].Advice, run.Summary) {
		t.Fatal("missing AI analysis")
	}
}

func TestAgentOfflineAndValidation(t *testing.T) {
	spec := `{"paths":{"/items":{"post":{"requestBody":{"content":{"application/json":{"example":{"qty":1}}}},"responses":{"201":{},"400":{}}}}}}`
	drafts, err := localDrafts(spec)
	if err != nil || len(drafts.Cases) != 2 || drafts.Cases[0].Body != `{"qty":1}` || drafts.Cases[1].ExpectedStatus != 400 {
		t.Fatal(drafts, err)
	}
	a := agentApp(t, "http://localhost:8080/api")
	for _, target := range []string{"http://localhost:8080/api/../outside", "http://localhost:8080/api/%2e%2e/other", "http://example.com"} {
		if a.targetAllowed(target) {
			t.Error(target)
		}
	}
	draft := a.Store.Snapshot().Cases[0]
	invalid := draft
	invalid.URL = "http://example.com"
	agentAPI(t, a, "POST", "/api/agent/import", map[string]any{"suiteId": 7, "cases": []Case{draft, invalid}}, nil, 400)
	if len(a.Store.Snapshot().Cases) != 4 {
		t.Error("partial import")
	}
	agentAPI(t, a, "POST", "/api/agent/generate", draftInput{Base: "http://localhost:8080/api", UseAI: true, Spec: "test"}, nil, 400)
	if err := a.Store.Update(func(d *Data) error { d.Users[0].Role = "viewer"; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"generate", "import", "run/4", "bugs/1"} {
		agentAPI(t, a, "POST", "/api/agent/"+p, nil, nil, 403)
	}
	agentAPI(t, a, "PUT", "/api/agent/bugs/1", nil, nil, 403)
}
