# 项目当前状态与进度看板 (Status)

> **当前阶段**：已完成 **第 5 阶段**（`frontend/` 管理控制台全量实现与端到端联调——含基于 Tailwind CSS v4 + `@tanstack/react-query` + `echarts/core` 的可折叠导航骨架、`/readyz` 探针条、`/login` 与 401 会话隔离、`Dashboard` 监控总览、`Tenants & Virtual Keys` 三态空值与一次性密钥安全弹窗、`Models & Channels & Routes` 阶梯权重拓扑、`Ledger` 多维分页与详情抽屉、以及基于原生 `fetch` + `ReadableStream` + `AbortController` 的双协议 SSE `Playground`，已通过 Vitest 14 项单测与真实 PG 17 / Redis 7 / Go 网关 / Chromium 浏览器全流程实测），下一步进入 **第 6 阶段**（`/metrics` OTel GenAI 指标、`bench/` 确定性对照压测、生产容器编排、`make build-single` 与 CI）。
> 里程碑总览见 [roadmap.md](roadmap.md)，编码约束见 [AGENTS.md](../AGENTS.md)。

---

## 1. 模块落地清单

| 模块 / 目录 | 状态 | 已完成内容 | 当前缺口 / 下一步 |
| :--- | :--- | :--- | :--- |
| `Makefile` & 示例配置 | ✅ 已完成 | `tidy`/`vet`/`test-race`、迁移 CLI、`gateway-run`、Docker 编排与前端命令（含 `frontend-test`）；`.env.example` 与 `config.example.yaml`（含 `relay:`/`admission:`/`ledger:`） | 第 6 周补充 `build-single`、`bench` 等目标 |
| `backend/internal/config` | ✅ 已完成 | YAML + `GATEWAY_*` 覆盖、`RelayConfig`（含重试与 `CircuitBreakerConfig`）、`AdmissionConfig`（含 `redis_timeout`/`fallback_cooldown`）、`LedgerConfig`、`GATEWAY_MASTER_KEY` Fail-Fast、`Redacted()` 与单测 | — |
| `backend/internal/domain` | ✅ 已完成 | 纯领域实体（`Tenant`, `VirtualKey`, `Model`, `Channel`, `Route`, `LedgerEntry`, `AdminUser`）、状态枚举与单测 | — |
| `backend/internal/auth` | ✅ 已完成 | `gw-vk-` 生成、SHA-256 + 常量时间比对、`SnapshotAuthenticator`、`bcrypt` 密码工具、Admin HS256 JWT `AdminSessionManager`（`alg=none` 防护）与单测 | — |
| `backend/internal/store` | ✅ 已完成 | `ChannelKeyCipher`、`goose/v3` 迁移、`SnapshotStore`（只读原子快照 + 后台刷新 + `StartPubSubLoop` `gw:config:reload`）、`AdminRepository` 全量 CRUD / 联表分页账本 / Dashboard 补零分桶聚合与 PG 17 / `miniredis` 集成测试 | — |
| `backend/internal/admission` | ✅ 已完成（第 3 阶段） | `Reserve -> Commit -> Expire` Redis Lua 脚本（`TIME`、有界 32 条清扫、余数整数桶、`{tenant_id}` Hash Tag、`gw:quota` 防覆盖同步）、`1/N` 本地降级（短超时+冷却+突发保底）、`miniredis` 与真实 Redis 7 `-race` 集成测试 | 第 6 周将 `Stats()` 接入 `/metrics` |
| `backend/internal/ledger` | ✅ 已完成（第 3 阶段） | 容量 4096 有界异步通道 `ledgerCh`、忽略已取消请求上下文的非阻塞投递、单事务 CTE 批量入库与幂等累加 `tenants.used_quota_tokens`、坏行隔离与停机受控排空、单测与 PG 17 `-race` 集成测试 | 第 6 周将 `Stats()` 接入 `/metrics` |
| `backend/internal/relay` | ✅ 已完成 | 混合直通与 `CanonicalRequest`、双向翻译、无状态/托管工具前置过滤、`priority` 分组 + `weight` 不放回调度、本地三态熔断器（`Closed`/`Open`/`Half-Open`）、共享首字节前总预算退避切流、上游 `401`/`403`→`502` 映射、`ResponseController` + `15s` 心跳、`sync.Pool` 与单测 | 第 6 周接入 `/metrics` 指标 |
| `backend/internal/admin` | ✅ 已完成 | `/admin/v1/*` 全量控制面 Handler（`auth/{login,logout,me}`、`dashboard/summary`、`tenants`、`virtual-keys`、`models`、`channels` + `circuit/reset`、`routes`、`ledger`）、`OptionalNullable` 三态空值与单测 | — |
| `backend/internal/server` | ✅ 已完成（第 2–4 阶段） | `ResponseCaptureWriter`（含 `Unwrap()` 穿透测试）、`RequestID`、`slog` 脱敏日志、`Recovery`、`/healthz` & `/readyz`、`DrainCoordinator`、`/v1/*` 数据面与 `AdminAuthMiddleware`（Cookie + Bearer）+ `/admin/v1/*` 控制面路由 | 第 6 周挂载 `/metrics` |
| `backend/cmd/gateway` | ✅ 已完成（第 2–4 阶段） | 配置加载、PG Fail-Fast + 快照预热、`AdminUser` 首次引导初始化、Redis 探测、`admissionAdapter`/`ledgerWorker`/`clusterConfigSyncer` 挂载、`StartPubSubLoop` 集群配置刷新与五步分级优雅停机（含 PG 17 + Redis 7 E2E `-race` 验证） | 第 6 周挂载 `/metrics` 导出 |
| `backend/migrations` & `cmd/migrate` | ✅ 初始版就绪 | `00001_init.sql`（7 张核心表与索引）及迁移 CLI，已在 Docker PG 17 实测幂等可重复执行 | 后续按需求增量追加迁移脚本 |
| `backend/internal/telemetry` | ⏳ 待开始 | 目录规划与窄接口契约已定稿 | 第 6 周实现 `telemetry`（`/metrics`） |
| `frontend/` | ✅ 已完成（第 5 阶段） | `pnpm` + React 19 + TS 6 + Vite 8 + Tailwind CSS v4 + `@tanstack/react-query` + `echarts/core`；`/login`、五大业务页面、增量 SSE 解析与 Vitest 14 项单测；通过 Lint/TSC/Test/Build 与真实浏览器全栈联调 | 第 6 周补齐生产 Nginx SSE 反代与可选 `embed.FS` 单二进制打包 |
| `deploy/` | 🚧 本地容器就绪 | `deploy/docker-compose.yml`（`postgres:17-alpine` `:5432` + `redis:7-alpine` `:6379` + 健康检查）与 `init.sql` | 第 6 周补齐前后端 Dockerfile 与生产 Nginx SSE 反代配置 |
| `bench/` | ⏳ 待开始 | 规范已在 [observability-and-benchmark.md](subsystems/observability-and-benchmark.md) 定稿 | 第 6 周实现 Mock 上游、FastAPI 基线与压测脚本 |

---

## 2. 已锁定的设计边界备忘

- **非商业化纯审计计量**：移除美元定价与金额列（`models` 无单价、`routes` 无倍率、`ledger_entries` 无 `cost_usd`），保留完整请求/Token 细分（`input_tokens`/`output_tokens`/`total_tokens`/`usage_estimated`）、`upstream_model`、`stream`、延迟与错误码明细（仍严格禁存 Prompt 与响应正文）。
- **`Tenant` 配额恢复语义**：`total_quota_tokens` 可空（`NULL` = 不限长期总额度）；`used_quota_tokens` 由异步 `Ledger Worker` 在批量写入 `ledger_entries` 的同一 PostgreSQL 事务内幂等累加，不新开扫描任务、不阻塞热路径。
- **`Virtual Key` 软吊销与可空外键**：`DELETE /admin/v1/virtual-keys/:id` 执行 `status = 'revoked'` 软吊销；`ledger_entries.model_id` 与 `channel_id` 允许为 `NULL` 以记录路由前置失败审计。
- **`Channel.protocol_mode` 枚举**：锁定为 `chat_completions_only`、`responses_only`、`dual` 三值。

---

## 3. 本地开发与验证速查

```bash
# 1. 初始化本地环境变量（默认对接 Docker PG 17 :5432 与 Redis 7 :6379）
cp .env.example .env

# 2. 拉起 PostgreSQL 17 + Redis 7（需确保本机 Docker Desktop 运行，且未启动占 5432 的本地 PG）
make infra-up
make infra-ps

# 3. 执行并核对数据库迁移
make migrate-up
make migrate-status

# 4. 后端并发竞态测试（含迁移幂等测试）与静态检查
make test-race
make vet

# 5. 前端依赖安装、Lint/类型校验、单测、构建与本地启动 (:5173)
make frontend-install
make frontend-lint
make frontend-test
make frontend-build
make frontend-dev
```

---

## 4. 下一步行动（Next Up）

- **目标**：第 6 阶段 — 可观测性、可复现基准压测与生产部署收口：
  - `backend/internal/telemetry`：暴露锁定版本 OpenTelemetry GenAI 标准指标（`/metrics`），并接入 `admission`/`ledger`/`relay` 统计计数器；
  - `bench/`：实现确定性双协议 SSE Mock 上游、等价 Python FastAPI 异步对照服务与同机压测脚本；
  - `deploy/` & `Makefile`：补齐前后端生产 Dockerfile、Nginx SSE 反代配置、`make build-single`（`embed.FS`）与 GitHub Actions CI。
