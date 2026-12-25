# Agent 执行可靠性：验证记录

2026-12-25，本地 Go 1.23.12；基于 d0750f319007df6b2b32867c3fbebabcd798a6b8。

## 已验证

- `go vet ./...`、`go test -race -count=1 ./...`、`CGO_ENABLED=0 go build`、Go 格式检查、JS 语法检查均通过。
- 启动实际 Go 二进制，使用独立临时状态文件登录，POST /api/agent/evaluation，GET /api/agent/evaluation 读取历史，确认真实业务执行记录、工单仍为空。
- 使用真实 API JSON 调用现有前端渲染函数，验证新增评测结果、9 条可展开证据、旧历史兼容、实际 Agent 执行统计的渲染。独立浏览器运行环境缺少 Chromium 可执行文件且下载被拒，未进行真实浏览器点击测试。

## 一次实际本地评测结果

| 指标 | 实测结果 |
|---|---:|
| 原分类基线 | 10/10 |
| 执行可靠性场景 | 9/9 |
| 固定场景中的用例状态 | 20 通过 / 3 失败 / 4 跳过 |
| 模拟调度调用 | 4 |
| 拒绝无效选择 | 2/4（预设注入） |
| 模型服务错误 | 1/4（预设注入） |
| 受控复测 | 1 恢复 / 2 次 |
| 完整执行套件耗时 | 1,035 ms（单次运行，非 SLA） |

故障/跳过由固定场景设计，场景通过表示实际行为和独立预期一致。这里不衡量真实 LLM 的能力，也不声称真实 API 的故障率；模型分类未请求真实提供方。

## 复现

```sh
go test -run 'TestWorkflowEvaluation|TestCycleRejectedBeforeHTTP|TestAgentUnavailableFallbackAPI|TestStrictPlannerDecision' -v ./internal/platform
go test -race -count=1 ./...
```

启动平台后登录，在原 Agent 评测中心运行规则评测，即可看到实时结果及每条实际 HTTP 请求、依赖状态、降级和复测指标。旧历史不含新指标，重新运行即可。
