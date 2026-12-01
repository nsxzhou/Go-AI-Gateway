# AGENTS.md

本文件是 AI 编码 Agent 与开发者开工前的强制规则清单。每条规则必须严格遵守，完整设计语义见对应跳转文档。

## 1. 项目定位与目录边界
- **v1.0 只聚焦无状态 OpenAI 双协议 AI 网关与前后端控制台**：不实现 MCP 工具网关、Anthropic/华为 MaaS 适配、精确 Hash 缓存或 OAuth 2.1 RS（见 [docs/roadmap.md](docs/roadmap.md) 与 [ADR-0002](docs/adr/0002-defer-mcp-to-v2-focus-openai-gateway.md)）。
- **保持 `backend/` 与 `frontend/` 前后端源码物理分离**：Go 代码全部位于 `backend/`（`go.mod` 模块路径 `github.com/nsxzhou/go-ai-mcp-gateway`），React + TS + Vite 代码全部位于 `frontend/`（见 [docs/architecture.md](docs/architecture.md) 与 [docs/frontend-design.md](docs/frontend-design.md)）。

## 2. 领域语言一致性
- **严格使用标准领域词汇**：代码命名、接口字段、注释与文档必须遵循 [GLOSSARY.md](GLOSSARY.md)，禁止混用 `Tenant` / `Virtual Key` / `Quota` / `Reservation` / `Settlement` / `Model` / `Channel` / `Route` / `Ledger Entry` 及各自 `_Avoid_` 同义词。
- **修改领域概念先更新词典与 ADR**：若新增业务术语或改变跨子系统边界，必须同步更新 [GLOSSARY.md](GLOSSARY.md)，并在满足不可逆权衡条件时追加 `docs/adr/` 记录。

## 3. HTTP / SSE 与并发控制
- **数据面统一基于 `net/http` + Gin**：禁止引入 `fasthttp`，所有流量经过标准接口以便兼容 `http.ResponseController` 与标准测试工具（见 [ADR-0001](docs/adr/0001-net-http-gin-over-fasthttp.md)）。
- **禁止给 `http.Server` 设置短全局 `WriteTimeout`**：仅配置 `ReadHeaderTimeout`，非流式超时在路由中间件控制，SSE Handler 内使用 `http.ResponseController` 清除写截止时间并 `Flush()`（见 [docs/subsystems/relay-and-streaming.md](docs/subsystems/relay-and-streaming.md) 与 [.agents/notes/http-sse-responsecontroller-and-shutdown.md](.agents/notes/http-sse-responsecontroller-and-shutdown.md)）。
- **所有自定义 `http.ResponseWriter` 包装器必须实现 `Unwrap() http.ResponseWriter`**：否则 `ResponseController` 会返回 `http.ErrNotSupported` 导致断流或超时失控，必须配单元测试断言穿透链（见 [.agents/notes/http-sse-responsecontroller-and-shutdown.md](.agents/notes/http-sse-responsecontroller-and-shutdown.md)）。
- **Recovery 中间件必须特殊处理 `http.ErrAbortHandler` 与已写头响应**：流式写入一旦开始（`c.Writer.Written()`），捕获 panic 后禁止重写 HTTP 500 状态码（见 [.agents/notes/http-sse-responsecontroller-and-shutdown.md](.agents/notes/http-sse-responsecontroller-and-shutdown.md)）。

## 4. 协议路由与故障切流
- **只支持 `/v1/chat/completions`、`/v1/responses` 与 `/v1/models`**：`/v1/responses` 严格无状态运行，收到 `previous_response_id` 或 `store: true` 时直接返回 HTTP 400（见 [ADR-0003](docs/adr/0003-stateless-responses-api-over-session-pinning.md) 与 [docs/subsystems/relay-and-streaming.md](docs/subsystems/relay-and-streaming.md)）。
- **仅允许在向客户端写出 SSE 首字节前重试或跨 `Channel` 切流**：`400`/`401` 绝不重试；首字节发出后上游故障只能发送协议匹配的带内 Error 帧并终止流，严禁二次拼接重试（见 [ADR-0005](docs/adr/0005-pre-first-byte-failover-only.md)）。
- **转发流式 Chat Completions 必须自动注入 `stream_options.include_usage = true`**：上游仍缺失 `usage` 时才启用启发式估算兜底并标记 `usage_estimated = true`（见 [.agents/notes/openai-responses-and-usage-gotchas.md](.agents/notes/openai-responses-and-usage-gotchas.md)）。

## 5. 配额准入与账本落盘
- **Redis Lua 准入只做整数 Token 运算且严禁无界遍历**：`Reserve` 必须使用 `redis.call('TIME')` 计算时间，单次顺带清扫过期 `Reservation` 上限严格锁定为 32 条（见 [ADR-0004](docs/adr/0004-redis-lua-bounded-sweep-and-async-ledger.md) 与 [.agents/notes/redis-lua-and-miniredis-gotchas.md](.agents/notes/redis-lua-and-miniredis-gotchas.md)）。
- **客户端缺省 `max_tokens` 时回退到配置的默认预留上限（4096）**：区分 `400`（超单次/总配额上限）与 `429`（瞬时余额或 TPM 不足，需附 `Retry-After`）（见 [docs/subsystems/admission-and-ledger.md](docs/subsystems/admission-and-ledger.md)）。
- **Redis 异常不可拖垮数据面**：Redis 不可达时自动降级为 Fail-Open + 单节点 `1/N` 本地令牌桶；流结束 `Commit` 闪断时不阻塞响应，依靠 `lease_ttl` 到期自愈与异步账本兜底（见 [docs/subsystems/admission-and-ledger.md](docs/subsystems/admission-and-ledger.md)）。
- **数据面热路径禁止同步阻塞写 PostgreSQL**：`Ledger Entry` 通过有界异步通道投递，停机时通过 `ledgerWg.Wait()` 确保全量落盘后再关连接池（见 [docs/subsystems/admission-and-ledger.md](docs/subsystems/admission-and-ledger.md)）。

## 6. 优雅停机、安全与可观测性
- **分级停机禁止用 `signal.NotifyContext` 直接取消全服 `r.Context()`**：必须通过 `http.Server.BaseContext` 注入独立只读 `drainCh`，按 `/readyz` 503 缓冲 → `drainCh` 通知 SSE 收尾 → `srv.Shutdown` → `ledgerWg.Wait()` 顺序退出（见 [docs/subsystems/relay-and-streaming.md](docs/subsystems/relay-and-streaming.md) 与 [.agents/notes/http-sse-responsecontroller-and-shutdown.md](.agents/notes/http-sse-responsecontroller-and-shutdown.md)）。
- **凭证存储与隐私保护铁律**：`Virtual Key` 只存 SHA-256 哈希并用常量时间比对；`Channel` 上游密钥以 AES-256-GCM 加密存库；Prompt 原文与响应正文默认不写日志、不落数据库（见 [docs/subsystems/data-model-and-api.md](docs/subsystems/data-model-and-api.md) 与 [.agents/notes/otel-genai-conventions-and-security.md](.agents/notes/otel-genai-conventions-and-security.md)）。
- **OpenTelemetry GenAI 指标命名与单位以秒（`s`）为准**：严格遵循锁定版本的 `gen_ai.server.time_to_first_token` 等标准名称，严禁混用毫秒单位上报（见 [docs/subsystems/observability-and-benchmark.md](docs/subsystems/observability-and-benchmark.md) 与 [.agents/notes/otel-genai-conventions-and-security.md](.agents/notes/otel-genai-conventions-and-security.md)）。

## 7. 测试、文档同步与验证门禁
- **所有 Go 测试必须通过并发竞态检测**：提交或验收前运行 `go test -race ./...`；`miniredis` 单测必须使用 `SetTime` / `FastForward` 验证租约过期，并辅以真实 Redis 7 集成验证（见 [.agents/notes/redis-lua-and-miniredis-gotchas.md](.agents/notes/redis-lua-and-miniredis-gotchas.md)）。
- **性能宣称必须出自同机可复现基线**：所有延迟与内存数据均需通过 `bench/` 确定性 Mock 与对照脚本实测得出，严禁引用他厂自测数字充当本项目基准（见 [docs/subsystems/observability-and-benchmark.md](docs/subsystems/observability-and-benchmark.md)）。
- **阶段收尾同步更新项目进度文档**：每完成一个阶段（Step）或变更模块完成状态时，必须同步刷新 [docs/STATUS.md](docs/STATUS.md)、[docs/roadmap.md](docs/roadmap.md) 状态列与 [README.md](README.md) 当前阶段说明，确保新开会话无需仅靠 Git 历史反推现状。
