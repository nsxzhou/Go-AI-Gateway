# Go-AI-Gateway

高并发多租户 AI 网关与全栈管理控制台（前后端分离：`backend/` + `frontend/`）。

> **当前阶段说明**：已完成 **v1.0 全 6 阶段工程交付与实测验收**——包含无状态 OpenAI 双协议数据面网关、三阶段 Redis Lua 准入与异步 PG 账本、多上游调度与三态熔断、管理控制台与双协议 SSE Playground、`internal/telemetry`（锁定 `semconv/v1.37.0/genaiconv` `/metrics`）、`bench/` 同配额容器对照压测（1000 并发 SSE 2000/2000 零失败、Go 附加 P95 `39.10 ms` vs FastAPI `11460.85 ms`）、`deploy/` 生产容器与 Nginx SSE 反代、`make build-single` 单二进制打包以及 `.github/workflows/ci.yml`。实时模块状态与本地启动速查见 [docs/STATUS.md](docs/STATUS.md)。
> 注：仓库与 Go Module 路径已更名为 `Go-AI-Gateway`（原名 `Go-AI-MCP-Gateway`）。**v1.0 聚焦新版/旧版 OpenAI 双协议网关与全栈控制台**，MCP 工具网关演进规划见 [docs/roadmap.md](docs/roadmap.md)。

## 核心定位与特性

- **双版 OpenAI 无状态统一入口**：支持新版 Responses API（`POST /v1/responses`）与旧版 Chat Completions API（`POST /v1/chat/completions`、`GET /v1/models`），支持在仅提供旧版接口的上游渠道上自动完成 `Responses -> Chat Completions` 请求与 SSE 事件的双向翻译。
- **Token 感知三阶段分布式准入**：基于 Redis Lua（`Reserve -> Commit -> Expire`）实现原子化 TPM 令牌桶与长期总配额预扣、有界过期租约清扫（单次最多 32 条），支持 Redis 异常时 Fail-Open + `1/N` 本地降级与异步 PostgreSQL 账本结算。
- **零泄漏 SSE 流控与分级优雅停机**：基于标准库 `net/http` + Gin、`http.ResponseController`、`Unwrap()` 包装链、`sync.Pool` 缓冲复用，以及基于 `http.Server.BaseContext` 注入的只读排水信号实现长短连接无损停机。
- **多上游路由与三态熔断**：支持逻辑 `Model -> []Route -> Channel` 优先级与权重路由、指数退避重试及三态熔断器，严守“首字节前可故障转移、首字节后只发带内错误帧”。
- **高可用前后端分离控制台**：`frontend/` 基于 React + TypeScript + Vite 构建单管理员控制面（极窄图标导轨 + `⌘K` 命令面板 + Light/Dark 双主题，覆盖总览、渠道、模型与路由、租户与配额、虚拟密钥、消费账本及全宽双协议 SSE 调试台），支持分离容器部署或单二进制内嵌演示。
- **标准可观测与可复现基准**：暴露锁定版本的 OpenTelemetry GenAI 标准指标（`/metrics`），在 `bench/` 中提供确定性双协议 SSE Mock 上游与等价 Python FastAPI 异步对照服务。

## 当前仓库结构

```text
Go-AI-Gateway/
├── AGENTS.md                 # AI 编码 Agent 与开发者开工必读规则
├── GLOSSARY.md               # 统一领域语言词典（纯业务语义）
├── Makefile                  # 后端测试/迁移、Docker 基础设施与前端统一命令
├── docs/                     # 系统全景架构、状态看板、子系统运行语义与 ADR
│   ├── STATUS.md             # 项目实时进度看板、模块状态与本地运行速查
│   ├── architecture.md
│   ├── frontend-design.md
│   ├── roadmap.md
│   ├── adr/                  # 重大架构决策记录
│   └── subsystems/           # 准入账本、路由流控、数据模型、可观测与压测规范
├── .agents/notes/            # 代码装不下的工程踩坑与底层细节备忘
├── backend/                  # Go 1.27+ 控制面与数据面后端 (Gin + net/http)
├── frontend/                 # React + TypeScript + Vite 管理控制台（已完成全量页面、单测与生产 Nginx 打包）
├── deploy/                   # 开发与生产 Docker Compose 编排、Dockerfiles 与 Nginx SSE 反代配置
└── bench/                    # 确定性双协议 SSE Mock 上游、FastAPI 基线对照与自动化压测/核验套件
```

## 文档导航

1. **开工必读**：[AGENTS.md](AGENTS.md) · [GLOSSARY.md](GLOSSARY.md) · [项目当前状态 (STATUS.md)](docs/STATUS.md)
2. **系统全景**：[架构全景与模块边界](docs/architecture.md) · [前端设计与 UI 预留区](docs/frontend-design.md) · [演进路线图](docs/roadmap.md)
3. **子系统语义**：
   - [Token 准入控制与异步账本](docs/subsystems/admission-and-ledger.md)
   - [OpenAI 双协议路由、熔断与流式生命周期](docs/subsystems/relay-and-streaming.md)
   - [PostgreSQL 数据模型与完整 API 契约](docs/subsystems/data-model-and-api.md)
   - [GenAI 可观测性与可复现压测规范](docs/subsystems/observability-and-benchmark.md)
4. **架构决策（ADR）**：[docs/adr/](docs/adr/)
5. **工程踩坑备忘**：[.agents/notes/](.agents/notes/)
