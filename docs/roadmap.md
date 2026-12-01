# 项目演进路线图 (Roadmap)

本文档规划 **Go-AI-MCP-Gateway** 的 v1.0 交付里程碑与 v2.0 扩展方向。各模块实时完成度与本地运行速查请直接查看 [STATUS.md](STATUS.md)。

---

## 1. v1.0 交付范围与六周排期

v1.0 严格聚焦于 **高并发无状态 OpenAI 双协议 AI 网关 + 前后端分离控制台 + 可复现压测对比**，以下排期对应从文档冻结到完整上线的六周工程节奏：

| 周次 | 状态 | 核心交付目标 | 阶段验收标准 |
| :--- | :--- | :--- | :--- |
| **第 1 周** | ✅ 已完成 | **Step 1A**：初始化 `Makefile`、`backend/`（Go 1.27+）骨架、`config`、`domain`、PostgreSQL 迁移脚本及 AES-256-GCM / SHA-256 / bcrypt 安全底座；**Step 1B**：初始化 `frontend/`（React + TS + Vite）骨架与 `deploy/` Compose 环境 | 数据库迁移可重复执行；`Virtual Key` 哈希比对与 `Channel` 密文加解密单测全绿 |
| **第 2 周** | ✅ 已完成 | 实现 Gin + `net/http` 接入层、`Unwrap()` 包装链路、`/v1/chat/completions` 与 `/v1/responses` 协议解析与适配（含 Responses ↔ Chat Completions 双向请求/事件翻译）、SSE 流控、只读 PG 快照鉴权及 `BaseContext` 分级优雅停机 | `curl -N` 稳定流式输出（含 `Unwrap()` 穿透测试、PG 17 集成与 `SIGTERM` 排水实测）与 `go test -race ./...` 全绿 |
| **第 3 周** | ✅ 已完成 | 编写 Redis Lua 三阶段准入脚本（`Reserve -> Commit -> Expire`）、有界 32 条过期清扫、`1/N` 本地令牌桶降级及有界异步 `ledger` 通道 | `miniredis`（`SetTime`/`FastForward`）与真实 Redis 7 / PG 17 集成测试全部通过 `go test -race ./...`；断连租约到期配额全额回退 |
| **第 4 周** | ✅ 已完成 | 补全 `Model -> []Route -> Channel` 优先级/权重调度、三态熔断器（`429`/`5xx` 退避切换、`400`/`401` 零重试）、`/admin/v1/*` 控制面 API、Redis Pub/Sub 配置刷新与管理员 JWT 登录 | 首字节前自动切流与三态熔断验证通过；首字节后模拟上游断流准确发出带内 Error 帧且无二次拼接；Admin API 完整鉴权与 PG 17/Redis 7 E2E 通过 `-race` |
| **第 5 周** | ✅ 已完成 | 构建 `frontend/` 五大控制台页面（Dashboard / Tenants&Keys / Models&Channels / Ledger / 双协议 Playground）并完成精细 UI 视觉落地与前后端联调 | 管理员可从零配置 `Channel` → 签发 `Virtual Key` → 在 Playground 发起两种协议的流式对话并在 Ledger 查看 Token 与耗时明细 |
| **第 6 周** | ✅ 已完成 | 实现 `/metrics`（OTel GenAI 指标）、`bench/` 确定性双协议 SSE Mock 与 Python FastAPI 对照脚本；完成 Docker Compose 分离部署、`make build-single` 与 CI 流水线 | 产出可复现同机对比报告（P95/P99 附加延迟、Peak RSS、Goroutine 归零、租约过期准确率）；GitHub Actions CI 工作流就绪 |

---

## 2. v2.0 演进预留（v1.0 明确裁剪项）

为保障 v1.0 核心链路质量和交付确定性，以下能力在架构中仅保留接口扩展点，不纳入 v1.0 实现范围：

1. **无状态 MCP 工具控制面（v2.0 核心扩展）**
   - 引入官方 `modelcontextprotocol/go-sdk`（`StreamableHTTPOptions{Stateless: true}`），将单个 `Virtual Key` 能力扩展至“模型预算 + MCP 工具白名单”联合管控；
   - 实现 SEP-2243 请求头（`Mcp-Method`/`Mcp-Name`）差异化限流与头体一致性校验（HTTP 400 / `-32020`），以及出站拨号层解析后 IP 拦截（防内网与 `169.254.169.254` SSRF）；
   - 按需引入 OAuth 2.1 Resource Server（`/.well-known/oauth-protected-resource` 与 `RequireBearerToken` 校验 `aud`/`scope`）及 SEP-414 `params._meta.traceparent` 传播。
2. **多厂商跨协议适配器扩展**
   - 在 `internal/relay` 中新增 `/anthropic/v1/messages` 原生透传路由（保留 `thinking` 与 `cache_control` 缓存字段）以及华为 MaaS / DeepSeek 专属原生适配扩展。
3. **旁路精确缓存（Exact Hash Cache）**
   - 对 `temperature = 0` 且非流式或确定性请求，按 `Tenant` + `Model` + 请求规范化 SHA-256 键做旁路缓存（严格隔离租户命名空间，绝不做重型向量语义检索）。
4. **自适应 Token 预留算法**
   - 基于租户历史实际输出分布动态收敛 `Reservation` 上界，替代 v1.0 固定的 `default_max_output_tokens = 4096` 预留，进一步提升高并发突发准入吞吐。
