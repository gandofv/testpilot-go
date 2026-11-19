package platform

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	s, err := NewStore(filepath.Join(t.TempDir(), "state.json"), "correct-horse-battery")
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func TestStorePersistenceAndRollback(t *testing.T) {
	s := testStore(t)
	old := s.Snapshot()
	if len(old.Projects) != 3 || len(old.Users) != 1 {
		t.Fatalf("unexpected initial fixtures: %+v", old)
	}
	err := s.Update(func(d *Data) error { d.Projects = nil; return fmt.Errorf("abort") })
	if err == nil {
		t.Fatal("expected abort")
	}
	if len(s.Snapshot().Projects) != 3 {
		t.Fatal("rollback failed")
	}
	if err := s.Update(func(d *Data) error { d.Projects = append(d.Projects, Project{ID: d.ID(), Name: "new"}); return nil }); err != nil {
		t.Fatal(err)
	}
	loaded, err := NewStore(s.path, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Snapshot().Projects) != 4 {
		t.Fatal("state did not persist")
	}
}
func TestPassword(t *testing.T) {
	salt, hash, err := HashPassword("some-secure-pass")
	if err != nil {
		t.Fatal(err)
	}
	u := User{Salt: salt, PasswordHash: hash}
	if !VerifyPassword("some-secure-pass", u) || VerifyPassword("other-password", u) {
		t.Fatal("password verification failed")
	}
}
func TestXLSXRoundtrip(t *testing.T) {
	headers := [][]string{{"Name", "SuiteID", "Priority", "Type", "Method", "URL", "ExpectedStatus", "Contains", "Body", "Description"}}
	records := [][]string{{"一条用例", "7", "P0", "api", "GET", "http://localhost:8080/api/health", "200", "ok", "", "中文说明"}}
	output, err := generateXLSX(headers, records)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(output, []byte("PK")) {
		t.Fatal("not an xlsx archive")
	}
	parsed, err := readXLSX(output)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed) != 2 || parsed[1][0] != "一条用例" || parsed[1][9] != "中文说明" {
		t.Fatalf("roundtrip mismatch %+v", parsed)
	}
}
func TestPDFStructure(t *testing.T) {
	report := generatePDF(Execution{ID: 1, TaskName: "Health", Status: "passed", Passed: 2}, nil, "Test report")
	if !bytes.HasPrefix(report, []byte("%PDF-1.4")) || !bytes.Contains(report, []byte("%%EOF")) {
		t.Fatal("invalid pdf")
	}
	if err := os.WriteFile(filepath.Join(t.TempDir(), "r.pdf"), report, 0600); err != nil {
		t.Fatal(err)
	}
}
func TestTargetAllowlist(t *testing.T) {
	app := NewApp(testStore(t), t.TempDir(), []string{"http://localhost:8080/api"})
	for _, item := range []struct {
		url string
		ok  bool
	}{{"http://localhost:8080/api/health", true}, {"http://localhost:8080/admin", false}, {"http://localhost:8081/api", false}, {"http://localhost:8080.evil.test/api", false}, {"file:///etc/passwd", false}, {"http://localhost:8080/api@evil.test/", false}} {
		if app.targetAllowed(item.url) != item.ok {
			t.Fatalf("wrong allowlist decision: %s", item.url)
		}
	}
}
func TestAPIEndToEnd(t *testing.T) {
	s := testStore(t)
	app := NewApp(s, t.TempDir(), nil)
	server := httptest.NewServer(app.Route())
	defer server.Close()
	app.AllowTargets = []string{server.URL}
	err := s.Update(func(d *Data) error {
		for i := range d.Cases {
			d.Cases[i].URL = server.URL + "/api/health"
			d.Cases[i].ExpectedStatus = 200
			d.Cases[i].ExpectContains = "ok"
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	request := func(method, path string, body any) (int, []byte) {
		t.Helper()
		var stream io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			stream = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, server.URL+path, stream)
		if err != nil {
			t.Fatal(err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	status, _ := request("GET", "/api/dashboard", nil)
	if status != 401 {
		t.Fatalf("unauthenticated status %d", status)
	}
	status, b := request("POST", "/api/auth/login", map[string]any{"username": "admin", "password": "correct-horse-battery"})
	if status != 200 {
		t.Fatalf("login response %d %s", status, b)
	}
	status, b = request("POST", "/api/tasks/4/run", map[string]any{})
	if status != 202 {
		t.Fatalf("run response %d %s", status, b)
	}
	var started struct {
		Data Execution `json:"data"`
	}
	_ = json.Unmarshal(b, &started)
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, b = request("GET", fmt.Sprintf("/api/executions/%d", started.Data.ID), nil)
		if status != 200 {
			t.Fatal(string(b))
		}
		var run struct {
			Data Execution `json:"data"`
		}
		_ = json.Unmarshal(b, &run)
		if run.Data.Status != "running" {
			if run.Data.Status != "passed" || run.Data.Passed != 2 {
				t.Fatalf("unexpected execution: %+v", run.Data)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("execution timed out")
		}
		time.Sleep(30 * time.Millisecond)
	}
	for _, format := range []string{"html", "pdf", "xlsx"} {
		status, b = request("POST", "/api/reports", map[string]any{"executionId": started.Data.ID, "format": format, "name": "CI Report"})
		if status != 201 {
			t.Fatalf("create %s %d %s", format, status, b)
		}
		var v struct {
			Data Report `json:"data"`
		}
		_ = json.Unmarshal(b, &v)
		status, b = request("GET", fmt.Sprintf("/api/reports/%d/download", v.Data.ID), nil)
		if status != 200 || len(b) < 20 {
			t.Fatalf("download %s %d", format, status)
		}
	}
	status, b = request("GET", "/api/cases/export?format=xlsx", nil)
	if status != 200 || !bytes.HasPrefix(b, []byte("PK")) {
		t.Fatalf("export xlsx %d", status)
	}
	status, b = request("POST", "/api/users", map[string]any{"username": "analyst", "displayName": "QA Analyst", "password": "secure-pass-123", "role": "viewer"})
	if status != 201 || !bytes.Contains(b, []byte("analyst")) {
		t.Fatalf("create user %d %s", status, b)
	}
	status, b = request("DELETE", "/api/projects/1", nil)
	if status != 400 || !strings.Contains(string(b), "任务") {
		t.Fatalf("delete protection failure %d %s", status, b)
	}
	status, b = request("GET", "/api/dashboard", nil)
	if status != 200 || !bytes.Contains(b, []byte(`"passed":2`)) {
		t.Fatalf("dashboard %d %s", status, b)
	}
}
func TestImportCSV(t *testing.T) {
	s := testStore(t)
	app := NewApp(s, t.TempDir(), nil)
	server := httptest.NewServer(app.Route())
	defer server.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	b, _ := json.Marshal(map[string]any{"username": "admin", "password": "correct-horse-battery"})
	req, _ := http.NewRequest("POST", server.URL+"/api/auth/login", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, _ := writer.CreateFormFile("file", "test.csv")
	_, _ = io.WriteString(part, "Name,SuiteID,Priority,Type,Method,URL,ExpectedStatus,Contains,Body,Description\nImported,7,P1,api,GET,http://localhost:8080/api/health,200,ok,,test\n")
	writer.Close()
	req, _ = http.NewRequest("POST", server.URL+"/api/cases/import", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 201 {
		errText, _ := io.ReadAll(res.Body)
		t.Fatalf("csv import: %d %s", res.StatusCode, errText)
	}
	if len(s.Snapshot().Cases) != 5 {
		t.Fatal("csv import did not persist")
	}
}

func TestRoleAccess(t *testing.T) {
	s := testStore(t)
	salt, hash, err := HashPassword("viewer-pass-2026")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(d *Data) error {
		d.Users = append(d.Users, User{ID: d.ID(), Username: "viewer", DisplayName: "Read Only", Role: "viewer", Salt: salt, PasswordHash: hash})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(NewApp(s, t.TempDir(), nil).Route())
	defer server.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	body, _ := json.Marshal(map[string]string{"username": "viewer", "password": "viewer-pass-2026"})
	req, _ := http.NewRequest("POST", server.URL+"/api/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal("viewer login failed")
	}
	res, err = client.Get(server.URL + "/api/projects")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal("viewer unable to read projects")
	}
	req, _ = http.NewRequest("DELETE", server.URL+"/api/projects/3", nil)
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("viewer could delete a project: %d", res.StatusCode)
	}
}
func TestHTMLReportEscaping(t *testing.T) {
	b := generateHTML(Execution{ID: 7, TaskName: "<script>alert(1)</script>"}, []Log{{Level: "INFO", Message: "<img src=x onerror=alert(1)>"}}, "unsafe")
	if bytes.Contains(b, []byte("<script>alert")) || bytes.Contains(b, []byte("<img src=x")) {
		t.Fatal("HTML report contains unescaped content")
	}
}
func TestInterruptedRunRecovered(t *testing.T) {
	s := testStore(t)
	err := s.Update(func(d *Data) error {
		d.Tasks[0].Status = "running"
		d.Executions = append(d.Executions, Execution{ID: d.ID(), TaskID: 4, Status: "running"})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := NewStore(s.path, "")
	if err != nil {
		t.Fatal(err)
	}
	snap := loaded.Snapshot()
	if snap.Executions[0].Status != "interrupted" || snap.Tasks[0].Status != "failed" {
		t.Fatalf("bad recovery %+v %+v", snap.Executions[0], snap.Tasks[0])
	}
}
