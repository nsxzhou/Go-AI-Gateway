# 项目当前状态与进度看板 (Status)

> **当前阶段**：已完成 **第 3 阶段**（`internal/admission` Redis Lua 三阶段准入与 `1/N` 本地降级、`internal/ledger` 有界异步账本落盘与 `tenants.used_quota_tokens` 单事务累加、以及 `relay`/`server`/`cmd/gateway` 接线与停机排空），下一步进入 **第 4 阶段**（多候选优先级/权重切流、三态熔断器与 `/admin/v1/*` 控制面 CRUD + JWT 鉴权）。
> 里程碑总览见 [roadmap.md](roadmap.md)，编码约束见 [AGENTS.md](../AGENTS.md)。

---

## 1. 模块落地清单

| 模块 / 目录 | 状态 | 已完成内容 | 当前缺口 / 下一步 |
| :--- | :--- | :--- | :--- |
| `Makefile` & 示例配置 | ✅ 已完成 | `tidy`/`vet`/`test-race`、迁移 CLI、`gateway-run`、Docker 编排与前端命令；`.env.example` 与 `config.example.yaml`（含 `relay:`/`admission:`/`ledger:`） | 后续补充 `build-single`、`bench` 等目标 |
| `backend/internal/config` | ✅ 已完成 | YAML + `GATEWAY_*` 覆盖、`RelayConfig`、`AdmissionConfig`（含 `redis_timeout`/`fallback_cooldown`）、`LedgerConfig`、`GATEWAY_MASTER_KEY` Fail-Fast、`Redacted()` 与单测 | — |
| `backend/internal/domain` | ✅ 已完成 | 纯领域实体（`Tenant`, `VirtualKey`, `Model`, `Channel`, `Route`, `LedgerEntry`, `AdminUser`）、状态枚举与单测 | — |
| `backend/internal/auth` | ✅ 已完成（数据面） | `gw-vk-` 生成、SHA-256 + 常量时间比对、`SnapshotAuthenticator`（含租户启用与过期校验）、`bcrypt` 密码工具与单测 | 第 4 周补齐 Admin JWT 会话与鉴权中间件 |
| `backend/internal/store` | 🚧 快照与加解密就绪 | `ChannelKeyCipher`、内嵌 `goose/v3` 迁移执行器、`NewPostgresPool`、`SnapshotStore`（只读快照 + 加载时一次性解密 + 后台刷新）与 PG 集成测试 | 第 4 周补齐控制面 PG CRUD 与 Redis Pub/Sub 刷新 |
| `backend/internal/admission` | ✅ 已完成（第 3 阶段） | `Reserve -> Commit -> Expire` Redis Lua 脚本（`TIME`、有界 32 条清扫、余数整数桶、`{tenant_id}` Hash Tag、`gw:quota` 防覆盖同步）、`1/N` 本地降级（短超时+冷却+突发保底）、`miniredis` 与真实 Redis 7 `-race` 集成测试 | 第 6 周将 `Stats()` 接入 `/metrics` |
| `backend/internal/ledger` | ✅ 已完成（第 3 阶段） | 容量 4096 有界异步通道 `ledgerCh`、忽略已取消请求上下文的非阻塞投递、单事务 CTE 批量入库与幂等累加 `tenants.used_quota_tokens`、坏行隔离与停机受控排空、单测与 PG 17 `-race` 集成测试 | 第 6 周将 `Stats()` 接入 `/metrics` |
| `backend/internal/relay` | ✅ 已完成（第 2–3 阶段） | 混合直通与 `CanonicalRequest`、`Responses -> Chat Completions` 流式/非流式双向翻译、无状态/托管工具 `400` 校验、`ResponseController` + `15s` 心跳、`sync.Pool`、启发式 `usage` 估算、`429 Retry-After`、错误/499 账本补全与单测 | 第 4 周插件化多候选切流与三态熔断 |
| `backend/internal/server` | ✅ 已完成（第 2–3 阶段） | `ResponseCaptureWriter`（含 `Unwrap()` 穿透测试）、`RequestID`、`slog` 隐私脱敏日志（含 `admission_mode`）、`Recovery`（`ErrAbortHandler` + 已写头守卫）、`/healthz` & `/readyz`、`DrainCoordinator` 与 `/v1/*` 路由 | 第 4 周挂载 `/admin/v1/*` 控制面路由；第 6 周挂载 `/metrics` |
| `backend/cmd/gateway` | ✅ 已完成（第 2–3 阶段） | 配置加载、PG Fail-Fast + 快照预热、Redis 探测、`admissionAdapter` 与 `ledgerWorker` 真实挂载、`BaseContext` 只读 `drainCh` 五步分级优雅停机（含 `ledgerWg.Wait()`）与适配器/路由单测 | 第 4 周接入 Admin Service 与路由刷新 Pub/Sub |
| `backend/migrations` & `cmd/migrate` | ✅ 初始版就绪 | `00001_init.sql`（7 张核心表与索引）及迁移 CLI，已在 Docker PG 17 实测幂等可重复执行 | 后续按需求增量追加迁移脚本 |
| `backend/internal/{admin,telemetry}` | ⏳ 待开始 | 目录规划与窄接口契约已定稿 | 第 4 周实现 `admin`；第 6 周实现 `telemetry` |
| `frontend/` | 🚧 基础骨架就绪 | `pnpm` + React 19 + TS 6 + Vite 8、6 路由占位壳、5 路由 Dev Proxy、`src/api/` 类型与 `fetch` 底座；通过 Lint/TSC/Build | 第 5 周选定 UI/图表库并完成五大业务页面与 Playground |
| `deploy/` | 🚧 本地容器就绪 | `deploy/docker-compose.yml`（`postgres:17-alpine` `:5432` + `redis:7-alpine` `:6379` + 健康检查）与 `init.sql` | 第 5–6 周补齐前后端 Dockerfile 与生产 Nginx SSE 反代配置 |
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

# 5. 前端依赖安装、Lint/类型校验、构建与本地启动 (:5173)
make frontend-install
make frontend-lint
make frontend-build
make frontend-dev
```

---

## 4. 下一步行动（Next Up）

- **目标**：第 4 阶段 — 多上游权重路由调度、三态熔断器与控制面 API：
  - `internal/relay`：补全 `Model -> []Route -> Channel` 按 `priority` 分组 + `weight` 加权候选调度、三态熔断器（`Closed` / `Open` / `Half-Open`，`429`/`5xx` 首字节前指数退避切流，`400`/`401` 零重试；首字节后仅发带内错误帧）。
  - `internal/store` & `internal/auth` & `internal/admin`：补齐管理面 PG CRUD、`AdminUser` `bcrypt` 登录签发与校验 JWT / HttpOnly Cookie 中间件、`/admin/v1/*` 全量控制面 API（含 `dashboard/summary`、`virtual-keys` 软吊销、`channels` 密钥脱敏更新与熔断重置、`ledger` 分页查询）及 Redis Pub/Sub `gw:config:reload` 配置刷新广播。
