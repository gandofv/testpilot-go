# TestPilot 测试 Agent

## 三分钟本地试跑

启动服务并以 admin 登录 http://127.0.0.1:8080 。新安装的默认测试地址是 http://localhost:8080 。测试请求由 Go 服务发出，浏览器只负责操作平台。

1. 在「测试 Agent」选择「订单服务回归」，保持本地规则模式。首次使用请选择示例项目，避免向业务服务发送示例请求。
2. 在「生成用例」点「填入示例」，然后点「生成草稿」。本地模式也可以读取 .json、.txt 或 .md 文本文件，输入上限 128 KiB。
3. 为演示失败诊断，展开第二条草稿，把 `/api/not-found` 的预期 HTTP 从 404 改成 200。此处故意设置错误预期。
4. 点击「导入勾选项并查看计划」。确认 URL、请求体、断言和选中的用例，保留「失败后自动创建或更新站内 Bug 工单」，点击「运行所选用例」。
5. 预期一条通过、一条失败。执行详情会显示实际 404、耗时、响应类型及排查建议。打开「Bug 工单」，将新建工单改为「已关闭」。回到「自主执行」再次运行同一批用例，原工单会重开且次数变为 2。
6. 演示结束后，在「测试用例」把导入的第二条用例改回 404，或删除两条演示用例。演示工单可手动关闭。常规任务会执行项目下全部用例，包括新导入的用例。

## 使用 Groq 的 GPT-OSS 120B

1. 在 [Groq 控制台](https://console.groq.com/keys) 创建专用 API Key。若只希望使用免费额度，请先确认组织使用 Free Plan，并在[额度页](https://console.groq.com/settings/limits)核对上限。应用无法判断账户的计费方式，不会自动升级或切换付费服务。
2. Mac 运行包可双击 start-mac.command，在终端的 Groq 提示处粘贴密钥并按回车，输入不会显示。该脚本不会把密钥写入文件。直接回车使用本地模式。使用 Docker Compose 可在本机 .env 里配置 GROQ_API_KEY，避免上传 .env。源码在 Bash 中可按下方命令启动。
3. 登录后在「测试 Agent」点「测试连接」。每次发送一个固定的 ping 请求，不包含项目数据。验证成功后勾选「使用模型服务」，再点「填入示例」和「生成草稿」。先用合成数据验证。仅在本地 Go 应用中可用，在线演示仍使用模拟数据。

```bash
read -rs -p 'Groq API Key: ' GROQ_API_KEY
export GROQ_API_KEY
# 新安装时还需设置 ADMIN_PASSWORD
read -rs -p 'Admin password: ' ADMIN_PASSWORD
export ADMIN_PASSWORD
go run .
```

Groq 预设使用 https://api.groq.com/openai/v1/chat/completions 和 openai/gpt-oss-120b。无需填写 AI_MODEL、AI_API_KEY 或 AI_CHAT_URL。显式设置 AI_CHAT_URL 时优先使用自定义模型配置，Groq 专用密钥不会发给自定义端点。

每次生成耗费 1 次模型请求。每轮执行最多 4 次模型调度和 1 次失败分析。如调度阶段调用失败，本轮停止后续模型请求，并按依赖和优先级继续执行。遇到 429 请稍后重试，或取消勾选模型。出现输出超长时先缩小测试范围。请求数量和 token 数分别受限，具体以 [Groq 的限制说明](https://console.groq.com/docs/rate-limits) 和个人账户为准。

## 使用其他兼容模型

默认关闭。模型接口需要兼容非流式 Chat Completions，返回 choices[0].message.content 中的 JSON 文本。仅服务器读取以下环境变量。Docker Compose 可在本地 .env 中设置，直接运行二进制或 go run 时需在启动前 export。不要把密钥写入仓库。

```bash
export AI_CHAT_URL='https://your-service.example/v1/chat/completions'
export AI_MODEL='your-model-id'
read -rs -p 'Model key: ' AI_API_KEY
export AI_API_KEY
```

上述为 Bash 示例，域名与模型名需替换。仅允许 HTTPS 或回环地址的 HTTP，禁止模型服务跳转。支持无需密钥的本地兼容服务。重启后在「测试 Agent」勾选「使用模型服务」。显示名称表示已配置，实际连通性以生成结果为准。模型调用可能产生费用。

可用自然语言测试生成，例如「GET /api/health 预期 200 且含 ok。GET /api/not-found 预期 404。生成独立检查，不写入数据」。审核模型生成的预期值和路径。用例名、文档和请求体均请使用合成测试数据。文档内容会发往指定服务。调度发送目标、候选用例 ID、名称、优先级、方法与运行摘要。诊断只发送去除用例名称的结构化执行结果。不会自动上传原始响应、动态令牌或请求体。不要在接口定义和名称中写入真实凭据。模型输出是建议，平台不会自动改写断言。

## 输入与依赖

本地规则支持 OpenAPI JSON 的 paths、操作 summary、responses 及 application/json 的 example。提取最小明确 2xx 状态码。文档同时有 JSON 示例和 400 定义时，增加一条要求确认的空对象草稿。路径参数、外部引用、复杂 schema 和 YAML 需手动处理。本地简写为每行「方法 相对路径 状态码 可选响应子串」。

```text
GET /api/health 200 ok
GET /api/not-found 404
```

跨用例引用示例需在自己的测试服务上配置。把测试地址加入 TEST_TARGET_ALLOWLIST，使用同一个源，不能混用 localhost 与 127.0.0.1。

| 步骤 | 请求 | 输出别名 | Bearer 引用 |
| --- | --- | --- | --- |
| 获取测试会话 | POST /session | session | 留空 |
| 创建测试订单 | POST /orders | order | {{session.token}} |
| 查询订单 | GET /orders/{{order.data.id}} | 留空 | {{session.token}} |

假设前两步返回 `{"token":"..."}` 和 `{"data":{"id":123}}`。在草稿中补全实际 URL 和合成请求体。输出别名在同一批次内必须唯一。引用仅支持嵌套 JSON 对象中的字符串或数字，不支持数组下标。URL 和 Body 的变量值限 1–200 位字母、数字、下划线和连字符。凭据只通过 Bearer 引用传递。响应值仅在本次执行进程内使用。用例本身（包括手工填写的 Body）和执行摘要会存入原有 JSON 状态文件，工作区内 viewer 可查看用例，请勿填入真实密码。

## 执行规则与限制

- Agent 每批 1–30 条。服务端复核所选用例是否属于任务项目且与审核内容一致。写请求需要确认。HTTP 每条超时 10 秒，读取前 1 MiB，禁用自动重定向。只在允许访问的测试系统使用，排查失败前先核对数据和环境。没有事务回滚或自动清理。
- 调度器先筛选依赖已满足的用例。多个可选项时，模型可根据目标与历史步骤选择下一条，最多决策 4 次，其余按优先级执行。无法解析的选择自动回退。没有可执行的依赖时将剩余项标为跳过，不计作通过。
- 只读复测默认关闭。开启后仅对 GET / HEAD 中的超时、连接失败与 5xx 尝试一次复测，每轮最多三次。首次失败保留，复测不会推进依赖步骤。
- 逐条诊断对照同一任务、用例 ID、方法与预期状态最近五次未跳过的历史。即使 URL 或内容断言修改，旧记录也可能包含在内。AI 模式有失败时追加一次综合诊断。每次模型调用超时 35 秒，模型生成失败时提示错误，运行中分析失败则保留本地证据。只有升级后执行的任务才有结构化结果。
- 自动建单在 Agent 页面默认开启，工单仅保存在本站。相同任务、用例 ID、方法、错误类型及预期和实际状态码组合更新同一工单。跳过、目标拦截和请求构造错误不建单。常规任务可在执行详情补建。工单表示待核实异常，不代表已经确认服务缺陷。
- 现有 JSON 存储适合单机和小团队。先备份原 data 目录，勿用多个进程同时写同一文件。旧执行记录仅保留原日志。

## 新增 API

| 路径 | 权限 | 用途 |
| --- | --- | --- |
| GET /api/agent | viewer | 模型名称、白名单、工单列表 |
| POST /api/agent/check | editor | 发送固定探测消息并验证模型返回格式 |
| POST /api/agent/generate | editor | base、spec、useAI 生成草稿 |
| POST /api/agent/import | editor | suiteId、cases 原子批量导入 |
| POST /api/agent/run/{taskId} | editor | cases 为已保存的完整用例快照，可传 goal、useAI、allowWrites、retry、autoBug |
| POST /api/agent/bugs/{executionId} | editor | 按执行结果补建工单 |
| PUT /api/agent/bugs/{bugId} | editor | status 可选 open、investigating、closed |

管理员包含编辑权限。沿用原执行详情 API、SSE、WebSocket 与报告导出。

## 验证

执行 `go test -race -count=1 ./...`、`go vet ./...` 和 `go build .`。agent_test.go 使用本地 HTTP 服务验证动态 ID 和 Bearer、受控重试、工单去重、权限、导入回滚及模型协议。模拟模型只验证集成路径，无法评估实际模型质量。

### 执行可靠性与降级

Agent 调度模型只能返回一个就绪用例 ID，附带额外请求参数或选择未就绪用例会被拒绝，并在本轮停止模型调度，继续本地顺序。未设置模型却请求模型运行时也会降级；用例生成仍要求模型配置。循环依赖会在导入/运行前被拒绝，运行时上游失败或缺少 JSON 字段则跳过相关下游，其他独立用例照常发送。诊断性复测恢复保留首轮失败及下游跳过。执行详情的调度请求数、无效选择数、服务异常数、降级原因和复测统计不包含模型生成用例或诊断请求；耗时包含整体工作流阶段（包括本地日志和模型诊断），不包含最终结果持久化。

Agent 评测中心每次额外执行 9 条固定 synthetic-workflow-v1 隔离场景，通过独立预期核对真实 HTTP 请求顺序、结果、模型降级及复测次数。模拟模型服务只接收固定场景的合成输入，与可选线上模型分类对照分开计量；不把模拟结果当成真实模型能力。
