package platform

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type App struct {
	ai             modelClient
	requestTimeout time.Duration // zero uses the production default; isolated fixtures can shorten it
	evalMu         sync.Mutex
	Store          *Store
	ReportsDir     string
	AllowTargets   []string
	SecureCookie   bool
	sessionsMu     sync.Mutex
	sessions       map[string]session
	events         *EventHub
	runsMu         sync.Mutex
	active         map[int64]bool
}
type session struct {
	UserID int64
	Expiry time.Time
}
type contextKey string

const userContext contextKey = "user"

type response struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
	Total   *int   `json:"total,omitempty"`
}

func send(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(response{Code: status, Message: http.StatusText(status), Data: data})
}
func fail(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(response{Code: status, Message: msg})
}
func decodeJSON(r *http.Request, v any) error {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return errors.New("Content-Type must be application/json")
	}
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.Decode(new(any)) == nil {
		return errors.New("expected one JSON object")
	}
	return nil
}
func idParam(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid ID")
	}
	return id, nil
}
func now() time.Time { return time.Now().UTC() }
func NewApp(s *Store, reportDir string, allowTargets []string) *App {
	return &App{ai: configuredModel(), Store: s, ReportsDir: reportDir, AllowTargets: allowTargets, sessions: map[string]session{}, events: NewEventHub(), active: map[int64]bool{}}
}
func (a *App) Route() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		send(w, 200, map[string]any{"status": "ok", "service": "TestPilot Go", "time": now()})
	})
	m.HandleFunc("POST /api/auth/login", a.login)
	m.Handle("GET /api/auth/me", a.protect("viewer", a.me))
	m.Handle("POST /api/auth/logout", a.protect("viewer", a.logout))
	m.Handle("GET /api/dashboard", a.protect("viewer", a.dashboard))
	m.Handle("GET /api/projects", a.protect("viewer", a.projectsList))
	m.Handle("POST /api/projects", a.protect("editor", a.projectsCreate))
	m.Handle("GET /api/projects/{id}", a.protect("viewer", a.projectGet))
	m.Handle("PUT /api/projects/{id}", a.protect("editor", a.projectPut))
	m.Handle("DELETE /api/projects/{id}", a.protect("admin", a.projectDelete))
	m.Handle("GET /api/tasks", a.protect("viewer", a.tasksList))
	m.Handle("POST /api/tasks", a.protect("editor", a.tasksCreate))
	m.Handle("PUT /api/tasks/{id}", a.protect("editor", a.taskPut))
	m.Handle("DELETE /api/tasks/{id}", a.protect("admin", a.taskDelete))
	m.Handle("POST /api/tasks/{id}/run", a.protect("editor", a.startRun))
	m.Handle("GET /api/suites", a.protect("viewer", a.suitesList))
	m.Handle("POST /api/suites", a.protect("editor", a.suitesCreate))
	m.Handle("PUT /api/suites/{id}", a.protect("editor", a.suitePut))
	m.Handle("DELETE /api/suites/{id}", a.protect("admin", a.suiteDelete))
	m.Handle("GET /api/steps", a.protect("viewer", a.stepsList))
	m.Handle("POST /api/steps", a.protect("editor", a.stepsCreate))
	m.Handle("PUT /api/steps/{id}", a.protect("editor", a.stepPut))
	m.Handle("DELETE /api/steps/{id}", a.protect("admin", a.stepDelete))
	m.Handle("GET /api/cases", a.protect("viewer", a.casesList))
	m.Handle("POST /api/cases", a.protect("editor", a.casesCreate))
	m.Handle("PUT /api/cases/{id}", a.protect("editor", a.casePut))
	m.Handle("DELETE /api/cases/{id}", a.protect("admin", a.caseDelete))
	m.Handle("GET /api/cases/export", a.protect("viewer", a.casesExport))
	m.Handle("POST /api/cases/import", a.protect("editor", a.casesImport))
	m.Handle("GET /api/executions", a.protect("viewer", a.executionsList))
	m.Handle("GET /api/executions/{id}", a.protect("viewer", a.executionGet))
	m.Handle("GET /api/executions/{id}/logs", a.protect("viewer", a.executionLogs))
	m.Handle("GET /api/executions/{id}/stream", a.protect("viewer", a.executionStream))
	m.Handle("GET /api/ws/logs", a.protect("viewer", a.websocketLogs))
	m.Handle("GET /api/reports", a.protect("viewer", a.reportsList))
	m.Handle("POST /api/reports", a.protect("editor", a.reportsCreate))
	m.Handle("GET /api/reports/{id}/download", a.protect("viewer", a.reportDownload))
	m.Handle("GET /api/reports/{id}/preview", a.protect("viewer", a.reportPreview))
	m.Handle("GET /api/users", a.protect("admin", a.usersList))
	m.Handle("POST /api/users", a.protect("admin", a.usersCreate))
	a.agentRoutes(m)
	a.evaluationRoutes(m)
	return a.audit(m)
}
func (a *App) audit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS" {
			origin := r.Header.Get("Origin")
			if origin != "" && !sameOrigin(origin, r) {
				fail(w, 403, "cross-origin request forbidden")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
func sameOrigin(origin string, r *http.Request) bool {
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return origin == scheme+"://"+r.Host
}
func (a *App) currentUser(r *http.Request) (User, bool) {
	tok := ""
	if c, err := r.Cookie("testpilot_session"); err == nil {
		tok = c.Value
	}
	if tok == "" && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		tok = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	if tok == "" {
		return User{}, false
	}
	a.sessionsMu.Lock()
	sess, ok := a.sessions[tok]
	if ok && now().After(sess.Expiry) {
		delete(a.sessions, tok)
		ok = false
	}
	a.sessionsMu.Unlock()
	if !ok {
		return User{}, false
	}
	for _, u := range a.Store.Snapshot().Users {
		if u.ID == sess.UserID {
			return u, true
		}
	}
	return User{}, false
}
func privilege(role string) int {
	switch role {
	case "admin":
		return 3
	case "editor":
		return 2
	case "viewer":
		return 1
	}
	return 0
}
func (a *App) protect(role string, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.currentUser(r)
		if !ok {
			fail(w, 401, "请先登录")
			return
		}
		if privilege(u.Role) < privilege(role) {
			fail(w, 403, "无权限执行该操作")
			return
		}
		h(w, r)
	})
}
func (a *App) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		fail(w, 400, err.Error())
		return
	}
	var u *User
	for _, item := range a.Store.Snapshot().Users {
		if strings.EqualFold(item.Username, strings.TrimSpace(req.Username)) {
			x := item
			u = &x
			break
		}
	}
	// Hash a dummy password on unknown user to reduce username timing leakage.
	if u == nil {
		_, _, _ = HashPassword("not-a-real-password")
		fail(w, 401, "用户名或密码错误")
		return
	}
	if !VerifyPassword(req.Password, *u) {
		fail(w, 401, "用户名或密码错误")
		return
	}
	token, err := randomString(32)
	if err != nil {
		fail(w, 500, "cannot create session")
		return
	}
	a.sessionsMu.Lock()
	a.sessions[token] = session{u.ID, now().Add(12 * time.Hour)}
	a.sessionsMu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "testpilot_session", Value: token, Path: "/", HttpOnly: true, Secure: a.SecureCookie, SameSite: http.SameSiteStrictMode, MaxAge: 43200})
	send(w, 200, u.Public())
}
func (a *App) me(w http.ResponseWriter, r *http.Request) {
	u, _ := a.currentUser(r)
	send(w, 200, u.Public())
}
func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("testpilot_session"); err == nil {
		a.sessionsMu.Lock()
		delete(a.sessions, c.Value)
		a.sessionsMu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: "testpilot_session", Value: "", Path: "/", HttpOnly: true, Secure: a.SecureCookie, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	send(w, 200, map[string]bool{"loggedOut": true})
}
func (a *App) dashboard(w http.ResponseWriter, r *http.Request) {
	d := a.Store.Snapshot()
	pass, failCount := 0, 0
	for _, e := range d.Executions {
		pass += e.Passed
		failCount += e.Failed
	}
	recent := d.Executions
	if len(recent) > 6 {
		recent = recent[len(recent)-6:]
	}
	slices.Reverse(recent)
	send(w, 200, map[string]any{"projects": len(d.Projects), "tasks": len(d.Tasks), "cases": len(d.Cases), "runs": len(d.Executions), "passed": pass, "failed": failCount, "recent": recent, "reports": len(d.Reports)})
}
func (a *App) projectsList(w http.ResponseWriter, r *http.Request) {
	d := a.Store.Snapshot()
	send(w, 200, d.Projects)
}
func validateProject(p Project) error {
	if len(strings.TrimSpace(p.Name)) < 2 || len(p.Name) > 100 {
		return errors.New("项目名称需要 2-100 个字符")
	}
	if len(strings.TrimSpace(p.Code)) < 2 || len(p.Code) > 40 {
		return errors.New("项目编码需要 2-40 个字符")
	}
	if p.Status == "" {
		p.Status = "active"
	}
	if !slices.Contains([]string{"active", "paused", "done"}, p.Status) {
		return errors.New("invalid project status")
	}
	return nil
}
func (a *App) projectsCreate(w http.ResponseWriter, r *http.Request) {
	var p Project
	if err := decodeJSON(r, &p); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if p.Status == "" {
		p.Status = "active"
	}
	if err := validateProject(p); err != nil {
		fail(w, 400, err.Error())
		return
	}
	err := a.Store.Update(func(d *Data) error {
		for _, x := range d.Projects {
			if strings.EqualFold(x.Code, p.Code) {
				return errors.New("项目编码已存在")
			}
		}
		p.ID = d.ID()
		p.CreatedAt = now()
		d.Projects = append(d.Projects, p)
		return nil
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 201, p)
}
func (a *App) projectGet(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	for _, p := range a.Store.Snapshot().Projects {
		if p.ID == id {
			send(w, 200, p)
			return
		}
	}
	fail(w, 404, "项目不存在")
}
func (a *App) projectPut(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	var p Project
	if err := decodeJSON(r, &p); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if p.Status == "" {
		p.Status = "active"
	}
	if err := validateProject(p); err != nil {
		fail(w, 400, err.Error())
		return
	}
	err = a.Store.Update(func(d *Data) error {
		for _, x := range d.Projects {
			if x.ID != id && strings.EqualFold(x.Code, p.Code) {
				return errors.New("项目编码已存在")
			}
		}
		for i := range d.Projects {
			if d.Projects[i].ID == id {
				p.ID = id
				p.CreatedAt = d.Projects[i].CreatedAt
				d.Projects[i] = p
				return nil
			}
		}
		return errors.New("项目不存在")
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 200, p)
}
func (a *App) projectDelete(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	err = a.Store.Update(func(d *Data) error {
		for _, t := range d.Tasks {
			if t.ProjectID == id {
				return errors.New("请先删除该项目下的任务")
			}
		}
		for _, s := range d.Suites {
			if s.ProjectID == id {
				return errors.New("请先删除该项目下的用例集")
			}
		}
		for i, p := range d.Projects {
			if p.ID == id {
				d.Projects = append(d.Projects[:i], d.Projects[i+1:]...)
				return nil
			}
		}
		return errors.New("项目不存在")
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 200, map[string]bool{"deleted": true})
}
func containsProject(d *Data, id int64) bool {
	for _, x := range d.Projects {
		if x.ID == id {
			return true
		}
	}
	return false
}
func containsSuite(d *Data, id int64) bool {
	for _, x := range d.Suites {
		if x.ID == id {
			return true
		}
	}
	return false
}
func (a *App) tasksList(w http.ResponseWriter, r *http.Request) {
	d := a.Store.Snapshot()
	send(w, 200, d.Tasks)
}
func validateTask(t Task) error {
	if strings.TrimSpace(t.Name) == "" || len(t.Name) > 120 {
		return errors.New("任务名不能为空且不得超过 120 字符")
	}
	if t.ProjectID < 1 {
		return errors.New("请选择所属项目")
	}
	if t.Status == "" {
		t.Status = "ready"
	}
	if !slices.Contains([]string{"ready", "running", "passed", "failed"}, t.Status) {
		return errors.New("invalid task status")
	}
	return nil
}
func (a *App) tasksCreate(w http.ResponseWriter, r *http.Request) {
	var t Task
	if err := decodeJSON(r, &t); err != nil {
		fail(w, 400, err.Error())
		return
	}
	t.Status = "ready"
	if t.Priority == "" {
		t.Priority = "medium"
	}
	if err := validateTask(t); err != nil {
		fail(w, 400, err.Error())
		return
	}
	err := a.Store.Update(func(d *Data) error {
		if !containsProject(d, t.ProjectID) {
			return errors.New("项目不存在")
		}
		t.ID = d.ID()
		t.CreatedAt = now()
		d.Tasks = append(d.Tasks, t)
		return nil
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 201, t)
}
func (a *App) taskPut(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	var t Task
	if err := decodeJSON(r, &t); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if t.Status == "" {
		t.Status = "ready"
	}
	if err := validateTask(t); err != nil {
		fail(w, 400, err.Error())
		return
	}
	err = a.Store.Update(func(d *Data) error {
		if !containsProject(d, t.ProjectID) {
			return errors.New("项目不存在")
		}
		for i := range d.Tasks {
			if d.Tasks[i].ID == id {
				if d.Tasks[i].Status == "running" {
					return errors.New("运行中的任务不能修改")
				}
				t.ID = id
				t.CreatedAt = d.Tasks[i].CreatedAt
				d.Tasks[i] = t
				return nil
			}
		}
		return errors.New("任务不存在")
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 200, t)
}
func (a *App) taskDelete(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	err = a.Store.Update(func(d *Data) error {
		for i, t := range d.Tasks {
			if t.ID == id {
				if t.Status == "running" {
					return errors.New("不能删除运行中的任务")
				}
				d.Tasks = append(d.Tasks[:i], d.Tasks[i+1:]...)
				return nil
			}
		}
		return errors.New("任务不存在")
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 200, map[string]bool{"deleted": true})
}
func (a *App) suitesList(w http.ResponseWriter, r *http.Request) {
	send(w, 200, a.Store.Snapshot().Suites)
}
func validateSuite(s Suite) error {
	if strings.TrimSpace(s.Name) == "" || len(s.Name) > 100 {
		return errors.New("用例集名称不能为空")
	}
	if s.ProjectID <= 0 {
		return errors.New("请选择项目")
	}
	return nil
}
func (a *App) suitesCreate(w http.ResponseWriter, r *http.Request) {
	var s Suite
	if err := decodeJSON(r, &s); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if err := validateSuite(s); err != nil {
		fail(w, 400, err.Error())
		return
	}
	err := a.Store.Update(func(d *Data) error {
		if !containsProject(d, s.ProjectID) {
			return errors.New("项目不存在")
		}
		s.ID = d.ID()
		s.CreatedAt = now()
		d.Suites = append(d.Suites, s)
		return nil
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 201, s)
}
func (a *App) suitePut(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	var s Suite
	if err := decodeJSON(r, &s); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if err := validateSuite(s); err != nil {
		fail(w, 400, err.Error())
		return
	}
	err = a.Store.Update(func(d *Data) error {
		if !containsProject(d, s.ProjectID) {
			return errors.New("项目不存在")
		}
		for i, x := range d.Suites {
			if x.ID == id {
				s.ID = id
				s.CreatedAt = x.CreatedAt
				d.Suites[i] = s
				return nil
			}
		}
		return errors.New("用例集不存在")
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 200, s)
}
func (a *App) suiteDelete(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	err = a.Store.Update(func(d *Data) error {
		for _, c := range d.Cases {
			if c.SuiteID == id {
				return errors.New("请先删除用例集下的用例")
			}
		}
		for i, x := range d.Suites {
			if x.ID == id {
				d.Suites = append(d.Suites[:i], d.Suites[i+1:]...)
				return nil
			}
		}
		return errors.New("用例集不存在")
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 200, map[string]bool{"deleted": true})
}
func (a *App) casesList(w http.ResponseWriter, r *http.Request) {
	d := a.Store.Snapshot()
	cases := make([]Case, 0, len(d.Cases))
	query := strings.ToLower(r.URL.Query().Get("q"))
	suiteID, _ := strconv.ParseInt(r.URL.Query().Get("suiteId"), 10, 64)
	for _, c := range d.Cases {
		if suiteID > 0 && c.SuiteID != suiteID {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(c.Name), query) {
			continue
		}
		cases = append(cases, c)
	}
	send(w, 200, cases)
}
func validateCase(c Case) error {
	if c.SuiteID < 1 {
		return errors.New("请选择用例集")
	}
	if strings.TrimSpace(c.Name) == "" || len(c.Name) > 200 {
		return errors.New("用例名称不能为空")
	}
	if c.Method == "" {
		c.Method = "GET"
	}
	if !slices.Contains([]string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD"}, strings.ToUpper(c.Method)) {
		return errors.New("不支持的 HTTP 方法")
	}
	if c.ExpectedStatus < 100 || c.ExpectedStatus > 599 {
		return errors.New("expectedStatus 必须为 100-599")
	}
	return nil
}
func (a *App) casesCreate(w http.ResponseWriter, r *http.Request) {
	var c Case
	if err := decodeJSON(r, &c); err != nil {
		fail(w, 400, err.Error())
		return
	}
	c.Method = strings.ToUpper(c.Method)
	if c.Method == "" {
		c.Method = "GET"
	}
	if c.ExpectedStatus == 0 {
		c.ExpectedStatus = 200
	}
	if c.Priority == "" {
		c.Priority = "P1"
	}
	if c.Type == "" {
		c.Type = "api"
	}
	if err := validateCase(c); err != nil {
		fail(w, 400, err.Error())
		return
	}
	err := a.Store.Update(func(d *Data) error {
		if !containsSuite(d, c.SuiteID) {
			return errors.New("用例集不存在")
		}
		c.ID = d.ID()
		c.CreatedAt = now()
		d.Cases = append(d.Cases, c)
		return nil
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 201, c)
}
func (a *App) casePut(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	var c Case
	if err := decodeJSON(r, &c); err != nil {
		fail(w, 400, err.Error())
		return
	}
	c.Method = strings.ToUpper(c.Method)
	if c.Method == "" {
		c.Method = "GET"
	}
	if c.ExpectedStatus == 0 {
		c.ExpectedStatus = 200
	}
	if err := validateCase(c); err != nil {
		fail(w, 400, err.Error())
		return
	}
	err = a.Store.Update(func(d *Data) error {
		if !containsSuite(d, c.SuiteID) {
			return errors.New("用例集不存在")
		}
		for i, x := range d.Cases {
			if x.ID == id {
				c.ID = id
				c.CreatedAt = x.CreatedAt
				d.Cases[i] = c
				return nil
			}
		}
		return errors.New("用例不存在")
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 200, c)
}
func (a *App) caseDelete(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	err = a.Store.Update(func(d *Data) error {
		for i, x := range d.Cases {
			if x.ID == id {
				d.Cases = append(d.Cases[:i], d.Cases[i+1:]...)
				kept := d.Steps[:0]
				for _, step := range d.Steps {
					if step.CaseID != id {
						kept = append(kept, step)
					}
				}
				d.Steps = kept
				return nil
			}
		}
		return errors.New("用例不存在")
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 200, map[string]bool{"deleted": true})
}
func (a *App) executionsList(w http.ResponseWriter, r *http.Request) {
	d := a.Store.Snapshot()
	slices.Reverse(d.Executions)
	send(w, 200, d.Executions)
}
func (a *App) executionGet(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	for _, x := range a.Store.Snapshot().Executions {
		if x.ID == id {
			send(w, 200, x)
			return
		}
	}
	fail(w, 404, "执行记录不存在")
}
func (a *App) executionLogs(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	logs := []Log{}
	for _, x := range a.Store.Snapshot().Logs {
		if x.ExecutionID == id {
			logs = append(logs, x)
		}
	}
	send(w, 200, logs)
}
func (a *App) usersList(w http.ResponseWriter, r *http.Request) {
	users := []PublicUser{}
	for _, u := range a.Store.Snapshot().Users {
		users = append(users, u.Public())
	}
	send(w, 200, users)
}
func (a *App) usersCreate(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
		Password    string `json:"password"`
		Role        string `json:"role"`
	}
	if err := decodeJSON(r, &v); err != nil {
		fail(w, 400, err.Error())
		return
	}
	v.Username = strings.TrimSpace(v.Username)
	if len(v.Username) < 3 || len(v.Username) > 30 || !slices.Contains([]string{"admin", "editor", "viewer"}, v.Role) {
		fail(w, 400, "用户名或角色无效")
		return
	}
	salt, hash, err := HashPassword(v.Password)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	var u User
	err = a.Store.Update(func(d *Data) error {
		for _, x := range d.Users {
			if strings.EqualFold(x.Username, v.Username) {
				return errors.New("用户名已存在")
			}
		}
		u = User{ID: d.ID(), Username: v.Username, DisplayName: v.DisplayName, Role: v.Role, Salt: salt, PasswordHash: hash, CreatedAt: now()}
		d.Users = append(d.Users, u)
		return nil
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 201, u.Public())
}
func ParseAllowlist(raw string) []string {
	parts := strings.Split(raw, ",")
	res := []string{}
	for _, s := range parts {
		if v := strings.TrimSpace(s); v != "" {
			res = append(res, v)
		}
	}
	return res
}
func EnsureReportPath(p string) error {
	if err := os.MkdirAll(p, 0700); err != nil {
		return err
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return err
	}
	log.Printf("reports directory: %s", abs)
	return nil
}
func checkName(s string) error {
	if strings.TrimSpace(s) == "" {
		return fmt.Errorf("name cannot be empty")
	}
	return nil
}

var _ = subtle.ConstantTimeCompare
