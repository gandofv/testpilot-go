package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type mockGroqTransport func(*http.Request) (*http.Response, error)

func (f mockGroqTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGroqConfiguration(t *testing.T) {
	for _, k := range []string{"AI_CHAT_URL", "AI_MODEL", "AI_API_KEY", "GROQ_API_KEY"} {
		t.Setenv(k, "")
	}
	if configuredModel().name() != "" {
		t.Fatal("unexpected model")
	}
	t.Setenv("GROQ_API_KEY", " fixture-key ")
	if configuredModel() != (modelClient{groqEndpoint, "fixture-key", groqModel}) {
		t.Fatal("missing preset")
	}
	t.Setenv("AI_CHAT_URL", "https://custom.invalid/chat")
	t.Setenv("AI_MODEL", "custom")
	if configuredModel().key != "" {
		t.Fatal("leaked Groq key to custom endpoint")
	}
	t.Setenv("AI_API_KEY", "custom-key")
	if configuredModel().key != "custom-key" {
		t.Fatal("lost custom key")
	}
}

func TestGroqStructuredAPI(t *testing.T) {
	a := agentApp(t, "http://localhost:8080")
	a.ai = modelClient{groqEndpoint, "fixture", groqModel}
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	calls := 0
	http.DefaultTransport = mockGroqTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != groqEndpoint || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Fatal("unexpected Groq request")
		}
		raw, _ := io.ReadAll(r.Body)
		r.Body.Close()
		var p struct {
			Model  string
			Format struct {
				Type   string
				Config struct {
					Name   string
					Strict bool
					Schema struct {
						Required   []string
						Properties map[string]any
					}
				} `json:"json_schema"`
			} `json:"response_format"`
		}
		if json.Unmarshal(raw, &p) != nil || p.Model != groqModel || p.Format.Type != "json_schema" || !p.Format.Config.Strict {
			t.Fatal("missing strict response format")
		}
		schema := p.Format.Config.Schema
		if len(schema.Properties) == 0 || len(schema.Required) != len(schema.Properties) {
			t.Fatal("schema fields must be required")
		}
		var answer string
		switch p.Format.Config.Name {
		case "connection_test":
			if bytes.Contains(raw, []byte("Commerce")) || bytes.Contains(raw, []byte("fixture")) {
				t.Fatal("probe included private data")
			}
			answer = `{"status":"ok"}`
		case "test_cases":
			answer = `{"cases":[{"name":"health","url":"/api/health","expectedStatus":200,"priority":"P0","method":"GET","description":"","body":"","expectContains":"ok","alias":"","bearerRef":""}],"notes":[]}`
		case "next_test":
			answer = `{"id":10}`
		case "failure_analysis":
			answer = `{"summary":"检查接口路由"}`
		default:
			t.Fatal("unknown contract")
		}
		body := fmt.Sprintf(`{"choices":[{"message":{"content":%q},"finish_reason":"stop"}]}`, answer)
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	var result connectionCheck
	agentAPI(t, a, "POST", "/api/agent/check", map[string]any{}, &result, 200)
	if result.Status != "ok" {
		t.Fatal("no check response")
	}
	var drafts draftResponse
	agentAPI(t, a, "POST", "/api/agent/generate", draftInput{Base: "http://localhost:8080", Spec: "health", UseAI: true}, &drafts, 200)
	if len(drafts.Cases) != 1 || drafts.Cases[0].URL != "http://localhost:8080/api/health" {
		t.Fatal(drafts)
	}
	choice, err := a.ai.choose(context.Background(), "smoke", a.Store.Snapshot().Cases, nil)
	if err != nil || choice.ID != 10 {
		t.Fatal(choice, err)
	}
	summary, err := a.ai.analyze([]CaseResult{{CaseID: 10, Actual: 404}})
	if err != nil || summary != "检查接口路由" || calls != 4 {
		t.Fatal("analysis failed")
	}
	req := httptest.NewRequest("GET", "/api/agent", nil)
	req.Header.Set("Authorization", "Bearer test-session")
	w := httptest.NewRecorder()
	a.Route().ServeHTTP(w, req)
	if w.Code != 200 || strings.Contains(w.Body.String(), "fixture") {
		t.Fatal("invalid public model metadata")
	}
}

func TestGroqFailureHandling(t *testing.T) {
	for _, tc := range []struct {
		status int
		hint   string
	}{{401, "鉴权"}, {403, "鉴权"}, {429, "12 秒"}, {413, "拆分"}, {503, "503"}, {200, "超长"}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "12")
			w.WriteHeader(tc.status)
			fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":"sensitive-error"}}]}`)
		}))
		m := modelClient{srv.URL, "test", "demo"}
		var out connectionCheck
		err := m.ask(context.Background(), "test", "ping", &out)
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), tc.hint) || strings.Contains(err.Error(), "sensitive-error") {
			t.Fatal(tc, err)
		}
	}
	a := agentApp(t, "http://localhost:8080")
	agentAPI(t, a, "POST", "/api/agent/check", nil, nil, 400)
	if err := a.Store.Update(func(d *Data) error { d.Users[0].Role = "viewer"; return nil }); err != nil {
		t.Fatal(err)
	}
	agentAPI(t, a, "POST", "/api/agent/check", nil, nil, 403)
}

func TestGroqRateLimitStopsMoreAICalls(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/model" {
			calls.Add(1)
			w.WriteHeader(429)
			return
		}
		w.WriteHeader(404)
	}))
	defer srv.Close()
	a := agentApp(t, srv.URL)
	a.ai = modelClient{srv.URL + "/model", "test", "demo"}
	run := Execution{ID: 31, TaskID: 4}
	cases := a.Store.Snapshot().Cases[:2]
	for i := range cases {
		cases[i].URL = srv.URL + "/test"
	}
	a.runWorkflow(&run, cases, &agentPlan{UseAI: true})
	if calls.Load() != 1 || run.Failed != 1 || run.Passed != 1 || run.Summary != "" {
		t.Fatalf("calls %d, run %+v", calls.Load(), run)
	}
}
