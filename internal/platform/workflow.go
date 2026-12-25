package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

var variable = regexp.MustCompile(`\{\{([A-Za-z][A-Za-z0-9_]{0,31})\.([A-Za-z0-9_.-]+)\}\}`)
var aliasID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,31}$`)
var scalarID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,200}$`)

func references(c Case) [][]string {
	return variable.FindAllStringSubmatch(c.URL+"\n"+c.Body+"\n"+c.BearerRef, -1)
}

func (a *App) checkCase(c Case) error {
	if err := validateCase(c); err != nil {
		return err
	}
	if c.Method == "" || c.Method != strings.ToUpper(c.Method) || len(c.Body) > 16384 || len(c.URL) > 2048 || len(c.ExpectContains) > 1024 || len(c.Description) > 2000 || !slices.Contains([]string{"P0", "P1", "P2"}, c.Priority) {
		return errors.New("请检查请求方法、优先级及字段长度")
	}
	if c.Alias != "" && !aliasID.MatchString(c.Alias) {
		return errors.New("别名需为字母开头的 1–32 位英文、数字或下划线")
	}
	if c.BearerRef != "" && variable.FindString(c.BearerRef) != c.BearerRef {
		return errors.New("Bearer 只能引用上一步的 JSON 字段")
	}
	clean := variable.ReplaceAllString(c.URL, "sample")
	u, err := url.Parse(c.URL)
	if err != nil || strings.Contains(u.Host, "{") || strings.ContainsAny(clean, "{}#") || !a.targetAllowed(clean) {
		return fmt.Errorf("%s：请检查完整 URL、路径变量与测试白名单", c.Name)
	}
	if strings.Contains(variable.ReplaceAllString(c.Body, ""), "{{") {
		return errors.New("请求体变量格式不正确")
	}
	return nil
}

func sameTarget(x, y string) bool {
	a, err := url.Parse(x)
	if err != nil {
		return false
	}
	b, err := url.Parse(y)
	return err == nil && a.Scheme == b.Scheme && strings.EqualFold(a.Host, b.Host)
}

func validateDependencies(cases []Case) error {
	sources := map[string]Case{}
	for _, c := range cases {
		if c.Alias == "" {
			continue
		}
		if _, ok := sources[c.Alias]; ok {
			return errors.New("同一执行中输出别名不能重复")
		}
		sources[c.Alias] = c
	}
	for _, c := range cases {
		for _, ref := range references(c) {
			s, ok := sources[ref[1]]
			if !ok || !sameTarget(s.URL, c.URL) {
				return fmt.Errorf("缺少同源依赖 %s，请一并选择上游用例", ref[1])
			}
		}
	}
	// Reject cycles before any write or read is issued. Missing runtime fields
	// are handled separately as skipped dependents, not as graph cycles.
	visited := map[int64]uint8{}
	var visit func(Case) bool
	visit = func(c Case) bool {
		if visited[c.ID] == 1 {
			return false
		}
		if visited[c.ID] == 2 {
			return true
		}
		visited[c.ID] = 1
		for _, ref := range references(c) {
			if !visit(sources[ref[1]]) {
				return false
			}
		}
		visited[c.ID] = 2
		return true
	}
	for _, c := range cases {
		if !visit(c) {
			return errors.New("检测到循环依赖，请先修正用例")
		}
	}
	return nil
}

type output struct {
	origin string
	data   any
}
type variables map[string]output

// Output values never leave this run. Only opaque IDs are substituted in URLs
// and bodies. Credential fields can be selected separately as a Bearer header.
func (v variables) resolve(c Case) (Case, string, bool) {
	if c.BearerRef != "" && variable.FindString(c.BearerRef) != c.BearerRef {
		return c, "", false
	}
	token := ""
	for _, ref := range references(c) {
		src, ok := v[ref[1]]
		if !ok || !sameTarget(src.origin, c.URL) {
			return c, "", false
		}
		x := src.data
		for _, key := range strings.Split(ref[2], ".") {
			obj, ok := x.(map[string]any)
			if !ok {
				return c, "", false
			}
			x = obj[key]
		}
		var value string
		switch raw := x.(type) {
		case string:
			value = raw
		case json.Number:
			value = raw.String()
		default:
			return c, "", false
		}
		if c.BearerRef == ref[0] {
			if value == "" || len(value) > 4096 || strings.ContainsAny(value, "\r\n ") || strings.Contains(c.Body+c.URL, ref[0]) {
				return c, "", false
			}
			token = value
			continue
		}
		if !scalarID.MatchString(value) {
			return c, "", false
		}
		c.URL = strings.ReplaceAll(c.URL, ref[0], value)
		c.Body = strings.ReplaceAll(c.Body, ref[0], value)
	}
	return c, token, true
}

func (a *App) runWorkflow(run *Execution, pending []Case, p *agentPlan) {
	history := a.Store.Snapshot()
	vars := variables{}

	ai := p != nil && p.UseAI
	startWorkflow := time.Now()
	metrics := &WorkflowMetrics{}
	if p != nil {
		run.Workflow = metrics
		defer func() { metrics.ElapsedMs = time.Since(startWorkflow).Milliseconds() }()
	}
	log := func(level, msg string) { a.writeLog(run.ID, level, msg) }
	if ai && a.ai.name() == "" {
		metrics.Fallback = "unavailable"
		log("WARN", "模型未配置，本轮按本地依赖顺序继续")
		ai = false
	}
	if p != nil {
		slices.SortStableFunc(pending, func(x, y Case) int { return strings.Compare(x.Priority, y.Priority) })
		log("INFO", fmt.Sprintf("Agent 已锁定 %d 条用例，按依赖和优先级调度", len(pending)))
	}
	for len(pending) > 0 {
		ready := []Case{}
		for _, c := range pending {
			if _, _, ok := vars.resolve(c); ok {
				ready = append(ready, c)
			}
			if p == nil && len(ready) > 0 {
				break
			}
		}
		if len(ready) == 0 {
			for _, c := range pending {
				run.Skipped++
				run.Results = append(run.Results, CaseResult{CaseID: c.ID, Name: c.Name, Method: c.Method, Expected: c.ExpectedStatus, Kind: "skipped", Diagnosis: diagnose("skipped", 0)})
				log("WARN", "SKIP · "+c.Name+" · "+diagnose("skipped", 0))
			}
			break
		}
		chosen := ready[0]
		if ai && len(ready) > 1 && metrics.PlannerAttempts < 4 {
			metrics.PlannerAttempts++
			// The HTTP client has a bounded timeout; no automatic model retries.
			next, err := a.ai.choose(context.Background(), p.Goal, ready, run.Results)
			if err != nil {
				if errors.Is(err, errInvalidDecision) || errors.Is(err, errInvalidModelOutput) {
					metrics.PlannerInvalid++
					metrics.Fallback = "invalid_decision"
				} else {
					metrics.PlannerErrors++
					metrics.Fallback = "model_error"
				}
				log("WARN", "模型调度已暂停，本轮按本地依赖顺序继续 · "+err.Error())
				ai = false
			} else {
				chosen = next
				log("INFO", fmt.Sprintf("模型选择已审核用例 #%d", chosen.ID))
			}
		}
		i := slices.IndexFunc(pending, func(c Case) bool { return c.ID == chosen.ID })
		pending = slices.Delete(pending, i, i+1)
		c, token, _ := vars.resolve(chosen)
		log("INFO", fmt.Sprintf("[%s] %s %s", c.Priority, c.Method, c.Name))
		r := CaseResult{CaseID: c.ID, Name: c.Name, Method: c.Method, Expected: c.ExpectedStatus}
		start := time.Now()
		body, k := a.requestCase(c, token, &r)
		r.Kind = k
		r.Elapsed = time.Since(start).Milliseconds()
		r.Diagnosis = diagnose(k, r.Actual)
		if k == "content" && r.ContentType == "text/html" {
			r.Diagnosis += " 返回格式为 HTML，请确认是否命中了网页或网关错误页。"
		}
		if k != "" {
			run.Failed++
			r.History = compareHistory(history, *run, r)
			log("ERROR", fmt.Sprintf("FAIL · %s · HTTP %d → %d · %s", c.Name, r.Expected, r.Actual, r.Diagnosis))
			if p != nil && p.Retry && metrics.RetryAttempts < 3 && readonly(c) && (k == "timeout" || k == "network" || r.Actual >= 500) {
				metrics.RetryAttempts++
				time.Sleep(200 * time.Millisecond)
				var probe CaseResult
				_, again := a.requestCase(c, token, &probe)
				r.Retry = fmt.Sprintf("复测仍失败（%s，HTTP %d）", again, probe.Actual)
				if again == "" {
					metrics.RetryRecovered++
					r.Retry = "复测通过，首次失败仍保留，建议排查间歇性异常。"
				}
				log("INFO", r.Retry)
			}
		} else {
			run.Passed++
			log("SUCCESS", "PASS · "+c.Name)
			if c.Alias != "" {

				dec := json.NewDecoder(bytes.NewReader(body))
				dec.UseNumber()
				var data any
				if dec.Decode(&data) == nil {
					vars[c.Alias] = output{c.URL, data}
				}

			}
		}
		run.Results = append(run.Results, r)
	}
	if ai && run.Failed > 0 {
		log("INFO", "正在分析失败类别与历史结果")
		summary, err := a.ai.analyze(run.Results)
		if err != nil {
			if metrics.Fallback == "" {
				metrics.Fallback = "diagnosis_error"
			}
			log("WARN", "模型诊断不可用，已保留本地逐条分析")
		} else {
			run.Summary = summary
		}
	}
}
