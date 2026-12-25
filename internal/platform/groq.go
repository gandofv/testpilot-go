package platform

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
)

const groqEndpoint = "https://api.groq.com/openai/v1/chat/completions"
const groqModel = "openai/gpt-oss-120b"

type connectionCheck struct {
	Status string `json:"status"`
}
type decision struct {
	ID int64 `json:"id"`
}

// A planner can choose an existing ID only, never supply a URL or request.
func (d *decision) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	opening, err := dec.Token()
	if err != nil || opening != json.Delim('{') || !dec.More() {
		return errInvalidDecision
	}
	key, err := dec.Token()
	if err != nil || key != "id" {
		return errInvalidDecision
	}
	var id int64
	if err := dec.Decode(&id); err != nil || id <= 0 || dec.More() {
		return errInvalidDecision
	}
	closing, err := dec.Token()
	if err != nil || closing != json.Delim('}') {
		return errInvalidDecision
	}
	d.ID = id
	return nil
}

type analysisReport struct {
	Summary string `json:"summary"`
}

// Require every property and reject extra keys at every object level.
func strictObject(properties map[string]any) map[string]any {
	keys := make([]string, 0, len(properties))
	for k := range properties {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return map[string]any{"type": "object", "properties": properties, "required": keys, "additionalProperties": false}
}

func groqOptions(payload map[string]any, out any) error {
	text := map[string]string{"type": "string"}
	var name string
	var maxTokens int
	var fields map[string]any
	switch out.(type) {
	case *draftResponse:
		name, maxTokens = "test_cases", 3400
		item := strictObject(map[string]any{
			"name": text, "url": text, "body": text, "description": text, "alias": text, "bearerRef": text, "expectContains": text,
			"priority":       map[string]any{"type": "string", "enum": []string{"P0", "P1", "P2"}},
			"method":         map[string]any{"type": "string", "enum": []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD"}},
			"expectedStatus": map[string]string{"type": "integer"},
		})
		fields = map[string]any{"cases": map[string]any{"type": "array", "items": item}, "notes": map[string]any{"type": "array", "items": text}}
	case *decision:
		name, maxTokens = "next_test", 512
		fields = map[string]any{"id": map[string]string{"type": "integer"}}
	case *analysisReport:
		name, maxTokens = "failure_analysis", 1400
		fields = map[string]any{"summary": text}
	case *evalResponse:
		name, maxTokens = "evaluation_predictions", 1800
		item := strictObject(map[string]any{"id": text, "label": map[string]any{"type": "string", "enum": evalLabels}})
		fields = map[string]any{"predictions": map[string]any{"type": "array", "items": item}}
	case *connectionCheck:
		name, maxTokens = "connection_test", 256
		fields = map[string]any{"status": text}
	default:
		return errors.New("不支持的模型输出类型")
	}
	payload["response_format"] = map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": name, "strict": true, "schema": strictObject(fields)}}
	payload["max_completion_tokens"] = maxTokens
	payload["reasoning_effort"] = "low"
	payload["include_reasoning"] = false
	return nil
}

func modelFailure(resp *http.Response) error {
	switch resp.StatusCode {
	case 401, 403:
		return errors.New("模型鉴权失败，请核对 API Key 和模型访问权限")
	case 413:
		return errors.New("请求过大，请缩短文档或拆分测试批次")
	case 429:
		if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds > 0 {
			return fmt.Errorf("模型限流，请至少等待 %d 秒后再试，或切换本地规则模式", seconds)
		}
		return errors.New("模型限流或额度不足，请检查用量，或切换本地规则模式")
	default:
		return fmt.Errorf("模型服务返回 HTTP %d，请检查服务状态、地址和模型名", resp.StatusCode)
	}
}

// A fixed probe does not send any project, user or execution data.
func (a *App) checkModel(w http.ResponseWriter, r *http.Request) {
	if a.ai.name() == "" {
		fail(w, 400, "未配置模型，请先在服务端设置 GROQ_API_KEY 或自定义模型")
		return
	}
	var result connectionCheck
	if err := a.ai.ask(r.Context(), `Return exactly {"status":"ok"}.`, "ping", &result); err != nil {
		fail(w, 502, err.Error())
		return
	}
	if result.Status != "ok" {
		fail(w, 502, "模型未返回预期的连接测试结果")
		return
	}
	send(w, 200, map[string]string{"model": a.ai.name(), "status": "ok"})
}
