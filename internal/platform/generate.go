package platform

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

type draftInput struct {
	Base  string `json:"base"`
	Spec  string `json:"spec"`
	UseAI bool   `json:"useAI"`
}

type draftResponse struct {
	Cases []Case   `json:"cases"`
	Notes []string `json:"notes"`
}

func (a *App) generate(w http.ResponseWriter, r *http.Request) {
	var req draftInput
	if decodeJSON(r, &req) != nil || len(req.Spec) > 128<<10 || strings.TrimSpace(req.Spec) == "" {
		fail(w, 400, "请输入需求或接口定义，最多 128 KiB")
		return
	}
	req.Base = strings.TrimRight(strings.TrimSpace(req.Base), "/")
	u, err := url.Parse(req.Base)
	if err != nil || u.RawQuery != "" || u.Fragment != "" || !a.targetAllowed(req.Base) {
		fail(w, 400, "请使用白名单中的测试地址，不带查询参数")
		return
	}
	var out draftResponse
	if req.UseAI {
		err = a.ai.ask(r.Context(), `根据需求或 OpenAPI 生成 1–12 条可审核的接口测试草稿，可包含正常、异常和边界场景。返回 {"cases":[{"name":"中文名称","method":"GET","url":"/relative/path","priority":"P0","expectedStatus":200,"expectContains":"","body":"","alias":"","bearerRef":"","description":"依据或待确认假设"}],"notes":["待确认项"]}。只用文档给出的路径，url 必须是以 / 开头的相对路径。body 必须是字符串。禁止使用真实秘密。用不同的英文 alias 标记提供 JSON 数据的步骤，后续用 {{alias.data.id}} 引用 ID，bearerRef 可填 {{alias.token}}，不得把凭据放进 URL。优先级 P0/P1/P2。`, req.Spec, &out)
	} else {
		out, err = localDrafts(req.Spec)
	}
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	if len(out.Cases) < 1 || len(out.Cases) > 30 {
		fail(w, 400, "未生成 1–30 条可用草稿，请缩小范围并提供明确的路径和预期状态码")
		return
	}
	for i := range out.Cases {
		c := &out.Cases[i]
		if !strings.HasPrefix(c.URL, "/") || strings.HasPrefix(c.URL, "//") {
			fail(w, 400, "请使用以 / 开头的相对路径")
			return
		}
		c.URL = req.Base + c.URL
		c.Method = strings.ToUpper(c.Method)
		c.ID = 0
		c.Type = "api"
		c.SuiteID = 0
		if c.Priority == "" {
			c.Priority = "P1"
		}
	}
	send(w, 200, out)
}

// The offline generator only uses explicit examples and documented status codes.
func localDrafts(spec string) (draftResponse, error) {
	var out draftResponse
	spec = strings.TrimSpace(spec)
	if !strings.HasPrefix(spec, "{") {
		for i, line := range strings.Split(spec, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			if len(fields) < 3 {
				return out, fmt.Errorf("第 %d 行需填写 方法 /路径 状态码 [响应包含文本]，自由描述需启用模型", i+1)
			}
			code, err := strconv.Atoi(fields[2])
			if err != nil || code < 100 || code > 599 {
				return out, fmt.Errorf("第 %d 行状态码无效", i+1)
			}
			out.Cases = append(out.Cases, Case{Name: strings.Join(fields[:2], " ") + " · " + fields[2], Method: fields[0], URL: fields[1], ExpectedStatus: code, ExpectContains: strings.Join(fields[3:], " "), Priority: "P1"})
		}
		return out, nil
	}
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if json.Unmarshal([]byte(spec), &doc) != nil || len(doc.Paths) == 0 {
		return out, errors.New("请提供含 paths 的 OpenAPI JSON")
	}
	paths := []string{}
	for path := range doc.Paths {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for _, path := range paths {
		for _, method := range []string{"get", "head", "post", "put", "patch", "delete"} {
			raw, ok := doc.Paths[path][method]
			if !ok {
				continue
			}
			var op struct {
				Summary     string
				Responses   map[string]json.RawMessage
				RequestBody struct {
					Content map[string]struct{ Example json.RawMessage }
				}
			}
			if json.Unmarshal(raw, &op) != nil {
				return out, errors.New("操作定义格式错误")
			}
			codes := []int{}
			for key := range op.Responses {
				if n, err := strconv.Atoi(key); err == nil && n >= 200 && n < 300 {
					codes = append(codes, n)
				}
			}
			if len(codes) == 0 {
				out.Notes = append(out.Notes, method+" "+path+" 缺少明确成功状态码，已跳过")
				continue
			}
			if op.Summary == "" {
				op.Summary = strings.ToUpper(method) + " " + path
			}
			c := Case{Name: op.Summary, Method: method, URL: path, ExpectedStatus: slices.Min(codes), Priority: "P0", Body: string(op.RequestBody.Content["application/json"].Example), Description: "按文档最小成功状态码生成，请核对参数与断言。"}
			out.Cases = append(out.Cases, c)
			if _, ok := op.Responses["400"]; ok && c.Body != "" && c.Body != "{}" {
				c.Name += " · 空对象"
				c.Body = "{}"
				c.ExpectedStatus = 400
				c.Priority = "P1"
				c.Description = "待确认：空 JSON 是否应返回 400。"
				out.Cases = append(out.Cases, c)
			}
		}
	}
	out.Notes = append(out.Notes, "请补全路径占位符和请求参数，核对示例、状态码和空对象假设。")
	return out, nil
}
