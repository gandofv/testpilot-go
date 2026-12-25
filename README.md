<div align="center">

# ⚡ TestPilot

**让测试管理更轻盈，让每一次执行都有迹可循。**

一个基于 **Go** 开发的轻量级测试管理与接口自动化平台。提供现代化管理界面、HTTP 测试引擎、实时执行日志、结构化用例和多格式报告。

![Go](https://img.shields.io/badge/Go-1.23-00ADD8?logo=go&logoColor=white) ![Backend](https://img.shields.io/badge/Backend-Standard_Library-304663) ![Frontend](https://img.shields.io/badge/Frontend-Responsive_JS-7159ee) ![License](https://img.shields.io/badge/License-MIT-brightgreen)

**[快速开始](#-快速开始) · [功能介绍](#-功能介绍) · [架构设计](#-架构设计) · [API 说明](#-api-说明) · [实施报告](docs/IMPLEMENTATION_REPORT.md)**

</div>

---

## 测试 Agent 与 Bug 工单

[快速试跑与配置指南](docs/AGENT.md) · 兼容原有本地数据，模型服务可选。使用 Groq 时，保留 AI_CHAT_URL 为空，只需在服务端设置 GROQ_API_KEY 即可启用 GPT-OSS 120B 预设。在「测试 Agent」点「测试连接」验证后，勾选「使用模型服务」。

- **生成用例**　输入 OpenAPI JSON 或简写定义，配置模型后可直接描述测试需求。在导入前审核并修改草稿。
- **自主执行**　勾选用例后，按 JSON 依赖、优先级和模型建议选择下一步，支持动态 ID 和 Bearer 引用。
- **失败诊断**　查看预期与实际响应状态、耗时、历史失败次数和受控复测结果。启用模型后可获得综合分析。
- **站内工单**　自动记录复现信息、合并同类重复失败并追踪处理进度。执行详情支持补建。

## ✨ 项目预览

![TestPilot dashboard — preview using example data](docs/screenshots/dashboard-preview.png)

> 注：上图为**界面设计预览，使用示例数据**，不代表真实运行结果。项目首次启动会初始化示例项目、任务与 API 用例；实际统计始终由后端实时返回。

<details>
<summary>查看测试用例编辑器预览</summary>

![Case editor design preview](docs/screenshots/case-editor-preview.png)

</details>

## 🎯 为什么做 TestPilot

很多测试团队需要同时管理测试项目、接口用例、执行日志和质量报告，但搭建完整测试平台往往引入较重的运行环境。TestPilot 希望提供一个**容易看懂、容易启动、可以逐步扩展**的工程化样板：

- **Go 后端**：单个可执行文件，依赖 Go 标准库，无需额外安装 Web 框架或 ORM。
- **现代管理界面**：暗色导航栏、项目卡片、趋势图、状态标签、实时控制台，支持移动端布局。
- **真实执行**：按所属项目收集 API 用例，发起实际 HTTP 请求，验证状态码与响应内容，而不是仅播放模拟日志。
- **完整闭环**：用例设计 → 任务执行 → 日志追踪 → 导出质量报告。
- **本地优先**：使用原子写入的 JSON 文件存储，适合学习、演示与小型单机部署。

## 🧩 功能介绍

| 模块 | 功能 | 状态 |
| --- | --- | --- |
| 工作台 | 项目 / 任务 / 用例数量、通过率、最近 7 天执行趋势 | ✅ |
| 项目管理 | 新建、查询、修改、删除项目，维护状态与负责人 | ✅ |
| 测试任务 | 关联项目、优先级、执行环境、启动自动化执行 | ✅ |
| 用例集 | 按项目管理测试套件 | ✅ |
| 测试用例 | HTTP 方法、URL、请求 Body、预期状态码、响应文本断言 | ✅ |
| 测试步骤 | 维护人工步骤及预期结果；删除用例时级联清理步骤 | ✅ |
| 用例导入导出 | CSV / XLSX 导入与导出，单次最多导入 2,000 条 | ✅ |
| 执行引擎 | 对关联 HTTP 用例执行真实请求，10 秒/用例超时 | ✅ |
| 实时日志 | SSE 日志流、WebSocket 订阅、日志历史 | ✅ |
| 测试报告 | HTML 详细报告、PDF 英文摘要、XLSX 日志表格 | ✅ |
| 用户与权限 | 登录、退出、管理员创建用户、三档角色授权 | ✅ |
| 本地存储 | JSON 状态文件，互斥锁 + 原子写入，重启保留记录 | ✅ |
| 交付 | Dockerfile、Compose、GitHub Actions、Go 测试 | ✅ |
| K8s 管控 / Jenkins 插件 / Docker 隔离执行 | 计划中的扩展，并非本版本的功能 | ⏳ |

### 现有平台与本版本的区别

这不是对原 Java 项目的逐文件迁移，而是**参考原平台的功能，重新实现的一套独立 Go 项目**。本版本保留核心测试管理和报告闭环，但**不直接依赖原 MySQL 数据库**、**不兼容所有旧 API / 字段**，也没有完整复刻原项目的可选 Kubernetes 管理与复杂任务调度。前端使用无构建依赖的原生 HTML / CSS / JavaScript，而非旧项目的 Vue。这样可以直接运行与测试，后续迁移到 Vue 3 也更方便。

## 🚀 快速开始

### 方式一：本地直接运行（最简）

环境要求：**Go 1.23 或更高**。不需要 npm、Java、MySQL。

首次启动时，在 Bash 中输入至少 8 位的管理员密码：

```bash
cd testpilot-go
read -rs -p 'Admin password: ' ADMIN_PASSWORD
export ADMIN_PASSWORD
go run .
```

打开 **http://127.0.0.1:8080**，使用 `admin` 和刚设置的密码登录。已有状态文件会沿用原账号密码。

项目默认使用 `./data/state.json` 保存状态、`./data/reports/` 保存报告。`data/` 已加入 `.gitignore`。

### 方式二：Docker Compose

先创建 `.env` 文件并设置强密码：

```bash
cp .env.example .env
# 手动编辑 ADMIN_PASSWORD，不要提交 .env

docker compose up -d --build
```

默认将服务映射到宿主机的 `127.0.0.1:8080`，并使用 Docker volume 保留数据。部署到公网需要增加 HTTPS 反向代理、限制网络访问及监控/备份策略。

### 方式三：编译单个 Go 二进制文件

```bash
make build
./bin/testpilot
```

不使用 `make` 时可直接运行 `go build -o testpilot .`。

## 🧪 从零跑通第一条自动化测试

1. 用管理员账号登录，在工作台查看初始化示例数据。
2. 进入 **测试用例**，检查示例用例的 URL（默认指向 `http://localhost:8080/api/health`）。
3. 进入 **测试任务**，在“订单服务回归”一行点击 **执行**。
4. 平台按所属项目匹配用例集与用例，逐条发起 HTTP 请求并校验预期结果。
5. 在 **执行记录** 查看通过 / 失败数量和实时日志。
6. 在 **测试报告** 选择执行记录，生成 HTML、PDF 或 Excel 文件。

其中一条示例用例为：

```text
Name:           健康接口返回 200
Method:         GET
URL:            http://localhost:8080/api/health
ExpectedStatus: 200
Contains:       ok
```

运行任务时，服务端只允许连接 `TEST_TARGET_ALLOWLIST` 中声明的目标地址，默认只允许同机 `http://localhost:8080`。如果你改变了监听端口，或要测试其它业务服务，需要**同时更新白名单和用例 URL**。

```bash
# 示例：允许调用本机平台及另一个测试环境
TEST_TARGET_ALLOWLIST='http://localhost:8080,http://127.0.0.1:9000' \
  go run .
```

引擎支持状态码、响应子串断言、同源 JSON 输出引用及动态 Bearer。复杂鉴权、自定义前后置脚本、性能压测和插件化执行器尚未实现。界面中的人工“测试步骤”只用于记录操作说明，不会自动转为脚本执行。

## 🏗 架构设计

```mermaid
flowchart TD
    UI[响应式 Web UI\nHTML / CSS / JavaScript] --> API[Go HTTP API\nnet/http]
    API --> Auth[会话认证 / RBAC]
    API --> Store[Copy-on-write JSON Store]
    API --> Agent[Test Agent]
    Agent --> Model[Optional model service]
    Agent --> Runner
    Agent --> Store
    API --> Runner[HTTP Case Runner]
    Runner --> Targets[允许列表内的测试服务]
    Runner --> Events[SSE / WebSocket Event Hub]
    API --> Reports[HTML / PDF / XLSX Generator]
    Reports --> Files[受控报告目录]
    Events --> UI
```

### 目录结构

```text
testpilot-go/
├── main.go                     # 服务入口，嵌入前端静态资源
├── internal/platform/
│   ├── app.go                  # 路由 / 授权 / 管理模块
│   ├── models.go               # 数据模型
│   ├── store.go                # JSON 原子持久化与密码校验
│   ├── steps.go                # 测试步骤管理
│   ├── engine.go               # HTTP 执行引擎 / SSE
│   ├── websocket.go            # WebSocket 日志订阅
│   ├── reports.go              # 报告生成 / 用例导入导出
│   └── platform_test.go        # 后端测试与集成测试
├── web/
│   ├── index.html
│   ├── app.css
│   └── app.js
├── docs/
│   ├── IMPLEMENTATION_REPORT.md
│   └── screenshots/
├── scripts/smoke.sh
├── .github/workflows/ci.yml
├── Dockerfile / compose.yml
└── README.md
```

## 🔌 API 说明

所有业务接口位于 `/api`，使用 JSON 数据格式，响应一般是：

```json
{
  "code": 200,
  "message": "OK",
  "data": { "id": 1, "name": "Commerce API" }
}
```

登录后通过带 `HttpOnly` 属性的 Cookie 访问服务端 API。也支持在内部工具中通过 `Authorization: Bearer <session-token>` 使用会话令牌，但默认 Web 界面不向 JavaScript 暴露该 Cookie。可使用浏览器开发者工具或 Postman 调试接口。

| 功能 | 方法与路径 | 权限 |
| --- | --- | --- |
| 健康检查 | `GET /api/health` | 公开 |
| 登录 / 当前用户 / 退出 | `POST /api/auth/login`、`GET /api/auth/me`、`POST /api/auth/logout` | 登录接口公开 |
| 工作台统计 | `GET /api/dashboard` | viewer+ |
| 项目管理 | `GET/POST /api/projects`，`GET/PUT/DELETE /api/projects/{id}` | 写入 editor+，删除 admin |
| 任务管理 | `GET/POST /api/tasks`，`PUT/DELETE /api/tasks/{id}` | 写入 editor+，删除 admin |
| 执行任务 | `POST /api/tasks/{id}/run` | editor+ |
| 用例集 / 用例 / 步骤 | `GET/POST /api/suites`、`/api/cases`、`/api/steps`，`PUT/DELETE .../{id}` | 写入 editor+，删除 admin |
| 执行历史 / 日志 | `GET /api/executions`、`/api/executions/{id}`、`/api/executions/{id}/logs` | viewer+ |
| 实时日志 SSE | `GET /api/executions/{id}/stream` | viewer+ |
| WebSocket 订阅 | `GET /api/ws/logs` | viewer+ |
| 用例导入 / 导出 | `POST /api/cases/import`、`GET /api/cases/export?format=xlsx` | 导入 editor+ |
| 报告管理 | `GET/POST /api/reports`，`GET /api/reports/{id}/download`、`.../preview` | 生成 editor+ |
| 用户管理 | `GET/POST /api/users` | admin |

更多字段与边界规则请查看源码中的 `models.go` 与 `app.go`。`reports/create` 示例：

```json
{
  "executionId": 101,
  "name": "Release Regression",
  "format": "html"
}
```

Excel/CSV 导入的字段依次为：`Name, SuiteID, Priority, Type, Method, URL, ExpectedStatus, Contains, Body, Description, Alias, BearerRef`。优先从平台导出文件作为模板。

## 🔐 安全设计与使用边界

- 密码：带随机盐的 PBKDF2-HMAC-SHA256（120,000 轮）。这是轻量示例方案；高安全场景应优先采用成熟 Argon2id 库和密码升级机制。
- 会话：随机令牌，HttpOnly + SameSite=Strict Cookie，12 小时有效；会话存储在进程内，重启需要重新登录。
- 权限：`viewer` 只读、`editor` 可修改、`admin` 可删除资源并管理成员。
- 目标地址：只允许用户显式配置的 HTTP/HTTPS origin（可附路径前缀），禁止重定向，限制 1MB 响应读取和 10 秒超时。**白名单不等于完整的出站网络隔离**，生产环境仍需网络策略限制。
- 导入：限制上传总大小 10MB、最多 2000 行 XLSX/CSV。
- 报告：仅从受控目录读取，HTML 预览受 CSP sandbox 限制。
- 数据：默认单进程 JSON 文件存储，不能替代具备并发事务、备份与审计能力的生产数据库。

本项目定位为**可运行的学习 / 作品展示 / 小团队单机基础版**，不是直接暴露到公网即可投入生产的企业级测试平台。

## ✅ 测试与 CI

```bash
go fmt ./...
go vet ./...
go test ./...
go test -race ./...
./scripts/smoke.sh   # 需先启动本地服务器
```

CI 在 GitHub Actions 中运行格式检查、静态分析、race detector 测试和构建。

已覆盖的测试包括：JSON 持久化及回滚、密码验证、Excel 往返解析、PDF 文件结构、目标白名单、登录/接口权限、HTTP 用例执行、三种报告下载、用户创建与 CSV 导入。

## 🛣 后续 Roadmap

- [ ] 数据访问层改为 MySQL / PostgreSQL，支持迁移与备份
- [ ] Vue 3 + TypeScript 前端升级和组件级测试
- [ ] HTTP 用例支持任意自定义 Headers、数组路径和复杂断言
- [ ] 真正的定时调度、并发 Worker Pool、任务取消与重试
- [ ] Docker 隔离执行及 Pytest / JMeter 插件
- [ ] Jenkins / GitHub Actions 执行触发和外部报告收集
- [ ] 审计日志、密码重置、细粒度资源级权限
- [ ] 完整中文版 PDF 排版（当前 PDF 仅输出 ASCII 摘要；Unicode 日志请用 HTML / XLSX）

## 📋 项目实施报告

基础版本的设计与测试记录见 **[docs/IMPLEMENTATION_REPORT.md](docs/IMPLEMENTATION_REPORT.md)**。

---

<div align="center">

**Built with Go · Focused on quality, clarity and practical engineering.**

MIT License

</div>

## Agent Evaluation Center（评测中心）

侧边栏 → Agent 评测中心。固定套件 synthetic-api-v1 含 10 个隔离的合成 HTTP 场景（8 个故障、2 个正常）。实际请求只访问本次评测创建的回环服务，不接触项目数据或客户接口。基线按现有本地诊断分支给出结构化分类；可选择已配置服务的模型分类。两者接收相同 HTTP 观测，按独立固定标签计算检测、分类准确率、误报及漏报。HTTP 采集时间与分类时间分开。模型不可用/失败不会产生虚假的 AI 分数；暂不采集成本和 token。最近 30 次保存于现有本地状态文件。该 MVP 衡量已给定断言下的故障分类，不衡量自主发现未知缺陷、规划能力或后台真实流量；504 为确定性 HTTP 网关超时响应，不是实际网络超时。

### 2026-12-25 · Agent 执行可靠性

评测中心原有 10 个分类场景及真实模型可选对照保持不变。每次评测额外运行 **synthetic-workflow-v1** 的 9 个本地隔离执行场景，复用生产用例验证、调度、HTTP 发送、依赖解析及受控复测代码；不访问业务接口、不写入真实执行历史或 Bug 工单，不使用真实模型密钥。

- 逐条对照预设用例顺序、状态和实际 HTTP 请求，包括正常依赖链、未就绪用例选择、额外无效工具参数、模型服务 503、未配置模型、间歇性 503、缺失上游字段、写请求失败和实际本地响应超时。
- 记录场景通过率、用例通过/失败/跳过、模型调度尝试/无效选择/服务错误、复测恢复次数及套件实际耗时。故意失败的测试用例与评测场景失败不同。模型响应由本地 fixture 注入，**不能作为真实 LLM 的准确率或真实接口 SLA**。
- 循环依赖在发送请求前拒绝（包括导入及常规执行）；模型选择必须是已审核并就绪的 ID，不接受额外参数。调度模型不可用时安全降级，受控复测仅 GET/HEAD，恢复不覆盖首轮失败或解锁其下游。响应体读取超时归类为 timeout。
- 已完成的实际 Agent 执行详情增加结构化调度、降级和复测计数；原有执行/评测历史兼容，旧条目没有新指标。
- 执行可靠性指标独立于原有分类评分。运行 `go test -run 'TestWorkflowEvaluation|TestCycleRejectedBeforeHTTP|TestAgentUnavailableFallbackAPI' -v ./internal/platform` 复现；新评测不需要模型配置。
