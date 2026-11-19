# TestPilot Go 项目实施与验收报告

> 版本：v0.1.0 · 2026-11-19  
> 交付性质：独立新项目（参考旧测试平台的功能设计，非 Java 项目的源码翻译）  
> 项目状态：**具备可运行的单机基础版；不是生产就绪的企业版**

## 1. 项目目标与范围

以既有测试平台的业务场景为参考，提供一套基于 Go 的测试管理产品，覆盖：项目与任务、用例集、接口用例、人工测试步骤、自动化任务执行、日志记录、报告导入导出、基础权限管理，并提供明显优于传统管理后台的响应式界面。

本次的主要取舍：

- 后端采用 **Go 1.23 标准库**，不依赖 Gin/GORM/Mysql 驱动，便于在无法下载第三方包的环境中真正编译、运行和测试。
- 数据层采用单进程 **JSON 文件 + 写时复制 + 临时文件 fsync/rename**，强调本地可运行与状态保存，不冒充高并发事务数据库。
- 前端采用 **HTML/CSS/JavaScript**，静态资源随 Go 二进制嵌入，不依赖 npm/CDN/在线字体。旧项目的 Vue 3 代码没有直接复用。
- 自动执行部分从旧平台的演示性日志流程升级成**实际 HTTP 请求 + 状态码断言 + 响应内容匹配**，并增加了测试目标白名单。
- 兼容原平台的业务概念，但不承诺数据库、API 字段或身份认证协议与旧平台逐字节一致。

## 2. 功能实现清单

| 模块 | 已实现内容 | 状态 / 验收口径 |
| --- | --- | --- |
| 基础服务 | 单二进制服务、静态文件嵌入、健康检查 | Go build / HTTP 200 |
| 用户与认证 | 管理员初始化、登录退出、随机会话令牌、RBAC | 登录 / 权限端点已测试 |
| 项目管理 | 列表、详情、创建、编辑、删除保护 | API 已实现 |
| 任务管理 | 项目关联、状态、优先级、环境与执行触发 | API 已实现 |
| 用例集 | 项目下用例分组 | API 已实现 |
| 测试用例 | 请求方法、URL、Body、预期状态、响应包含断言 | API 已实现 |
| 测试步骤 | 手工描述与预期结果、关联用例 | API 已实现（不自动执行步骤） |
| 导入 / 导出 | CSV / XLSX 用例导入导出，限制行数和文件大小 | XLSX 往返与 CSV 导入已测试 |
| 执行引擎 | 按项目收集关联用例，顺序 HTTP 测试，统计通过/失败 | 本地 HTTP 端到端测试通过 |
| 实时日志 | 日志持久化、SSE 流、WebSocket 订阅 | SSE 集成于页面；WebSocket 已实现，未单独进行浏览器网络联调 |
| 报告 | HTML、PDF、XLSX 下载，HTML 预览 | 三种格式 HTTP 下载已测试 |
| 工作台 | KPI、执行趋势与最近执行记录 | 浏览器离线渲染测试通过 |
| 交付 | Dockerfile、Compose、GitHub Actions、Makefile、README | 文件齐全；未在本环境运行 Docker（未安装） |

### 与旧平台相比尚未实现或刻意简化的部分

1. **MySQL / MyBatis Plus 数据模型**：当前使用 JSON 文件，不支持原有 MySQL 自动数据迁移。
2. **原有 Vue 3 SPA**：本版本为原生 JS 实现，UI 已重做但未使用 Vue 构建链。
3. **Kubernetes 节点/Pod/Deployment 管理**：未实现，旧平台为可选模块。
4. **真正插件化执行器**：暂不支持 Pytest/JMeter/Jenkins/Docker 执行适配器；当前运行器为顺序 HTTP 检查。
5. **定时调度 / 任务队列**：当前由用户主动触发，未引入 Cron/消息队列/分布式 Worker。
6. **全功能登录系统**：包括重置密码、细粒度资源级 ACL、审计台账、会话持久化等仍需后续完善。
7. **PDF 中文排版**：本版本的 PDF 是 ASCII 英文摘要；中文执行日志请使用 HTML/XLSX 导出。

## 3. 核心架构

```mermaid
flowchart LR
    Browser[响应式管理界面] --> Routes[Go net/http 路由]
    Routes --> Auth[会话与 RBAC]
    Routes --> Store[内存快照 / JSON 原子保存]
    Routes --> Runner[HTTP 用例执行器]
    Runner --> Allowlist[目标 URL 白名单]
    Runner --> Hub[事件总线]
    Hub --> SSE[SSE / WebSocket]
    SSE --> Browser
    Routes --> Export[HTML / PDF / XLSX]
    Export --> ReportDir[受控文件目录]
```

数据组织：

- `Project`：测试项目；`Task`：与项目关联的执行任务。
- `Suite`：项目级用例集合；`Case`：与集合关联的 HTTP 断言配置。
- `Step`：用例关联的手工步骤。独立于 HTTP 断言执行。
- `Execution` 与 `Log`：执行批次、结果以及详细日志。
- `Report`：生成格式、文件名和执行记录的映射。
- `User`：账号、角色、加盐密码哈希。

持久化时先克隆现有快照，在副本中应用变更，成功写入文件后再发布新快照；错误时保留原状态。执行异步进行，客户端通过 SSE 或 WebSocket 接收日志。重复启动同一任务时，单进程运行锁拒绝并发启动；重启后会将未结束的执行状态标为 `interrupted`。

## 4. 安全与工程措施

- **权限**：viewer / editor / admin 三档；所有业务 API 默认需要登录。
- **密码**：随机盐 + PBKDF2-HMAC-SHA256，12 万轮；首次初始化需要显式设置 `ADMIN_PASSWORD`。
- **Cookie**：HttpOnly、SameSite Strict、12 小时过期；HTTPS 部署时配置 `COOKIE_SECURE=true`。
- **HTTP 请求安全**：只允许白名单内目标；禁止跨站点重定向；限制用例响应读取大小、单用例超时；URL 解析禁止非 HTTP/HTTPS scheme。
- **文件处理**：上传上限、Excel/CSV 行数上限、受限的报表根目录，避免依据外部输入读取任意文件。
- **前端**：动态文本统一 HTML 转义，报告 HTML 预览带 CSP sandbox。
- **部署**：Docker 容器中使用非 root 用户，Compose 默认只监听宿主机 `127.0.0.1`。

**限制**：仍需针对真实公网环境补充 Argon2id 等成熟认证组件、网络 egress 策略、请求级审计、速率限制、监控告警和数据库备份。当前不具备多实例共享会话或共享状态能力。

## 5. 测试与验证

### 已执行

```text
$ go test ./...
?  github.com/gandofv/testpilot-go [no test files]
ok github.com/gandofv/testpilot-go/internal/platform

$ go test -race ./...
ok github.com/gandofv/testpilot-go/internal/platform

$ go vet ./...
(no output, passed)

$ node --check web/app.js
(no output, passed)

$ go build .
(success)
```

上述执行涵盖：存储回滚与重启读取、中断执行恢复、密码比对、只读角色权限、HTML 内容转义、Excel 数据结构往返、PDF 基本格式、目标白名单、防止删除有关联数据的项目、HTTP 用例执行、报告生成和下载、用户创建、CSV 导入等。

浏览器端通过 Chromium + Playwright 加载前端文件和模拟 API 数据，验证了工作台渲染、导航与新建测试用例弹窗，无 JavaScript 页面错误。**由于浏览器运行策略阻止访问本地监听地址，尚未完成真实浏览器 ↔ Go 服务器网络联调；Go API 端到端 HTTP 测试则已实际运行。**

### 环境限制

- 当前环境无法访问 GitHub / npm / Go 依赖代理，因此没有使用外部依赖；没有进行 `git clone` 或远端推送。
- 本环境没有 Docker 命令，因此 Dockerfile 与 Compose 是静态审查，并未运行容器构建。
- 不在这里声称系统已通过生产压力测试、真实多用户验收或长期稳定性测试。

## 6. 交付物与使用方法

```text
README.md                        精心排版的中文 GitHub 首页说明
main.go + internal/platform/      可编译 Go 后端
web/                             完整响应式前端
internal/platform/platform_test.go 后端单元 + API 集成测试
Dockerfile / compose.yml         容器化配置
.github/workflows/ci.yml         GitHub Actions
scripts/smoke.sh                 基础冒烟测试
docs/screenshots/                界面设计预览（模拟数据）
```

运行：

```bash
go run .
# 浏览器打开 http://127.0.0.1:8080
# 首次启动前设置 ADMIN_PASSWORD，用户名为 admin
```

上传 GitHub：在新仓库中导入**解压后的文件**；不要提交 `data/`、`.env` 和含用户数据的报告文件，切勿直接暴露带默认密码的实例。

## 7. 结论与下一迭代建议

**总体结论**：本次已交付一个覆盖主要测试管理场景的独立 Go 原型。它具备可运行的前后端、真实 HTTP 用例执行、持久化数据、日志与报告闭环，也拥有可用于 GitHub 展示的界面、文档、工程配置和测试。但由于数据库、并发执行和完整认证等方面尚有较大扩展空间，最合适的定位是**个人作品与小型单机演示项目**，不应直接描述为“企业级分布式测试平台”。

建议优先升级顺序：

1. **数据层**：引入 MySQL/PostgreSQL 与数据库迁移，消除大文件 JSON 写放大问题。
2. **执行层**：增加 Header/鉴权、变量提取、前后置钩子、超时、取消与重试。
3. **运行层**：Worker Pool、任务队列、Cron 调度、Docker 资源隔离和插件化适配。
4. **可观察性**：结构化日志、指标、审计、CI 运行与上传构建报告。
5. **前端工程化**：升级为 Vue 3 + TypeScript，加入组件测试和端到端回归套件。

**维护约束**：请避免将本版本 README 的“HTTP 执行引擎”写成“已接入 Jenkins + Docker 的插件化分布式执行引擎”，因为后者尚未实现。
