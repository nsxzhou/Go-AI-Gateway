# 项目当前状态与进度看板 (Status)

> **当前阶段**：已完成 **第 1 阶段（Step 1A + Step 1B）**，下一步进入 **第 2 阶段**（Gin + `net/http` 接入层、双协议适配器、SSE 流控与分级优雅停机）。
> 里程碑总览见 [roadmap.md](roadmap.md)，编码约束见 [AGENTS.md](../AGENTS.md)。

---

## 1. 模块落地清单

| 模块 / 目录 | 状态 | 已完成内容 | 当前缺口 / 下一步 |
| :--- | :--- | :--- | :--- |
| `Makefile` & 示例配置 | ✅ 已完成 | `tidy`/`vet`/`test-race`、迁移 CLI、Docker 编排与前端命令；`.env.example` 与 `config.example.yaml` | 后续补充 `build-single`、`bench` 等目标 |
| `backend/internal/config` | ✅ 已完成 | YAML + `GATEWAY_*` 覆盖、32 字节 Hex/Base64 `GATEWAY_MASTER_KEY` Fail-Fast 校验、`Redacted()` 脱敏与单测 | — |
| `backend/internal/domain` | ✅ 已完成 | 纯领域实体（`Tenant`, `VirtualKey`, `Model`, `Channel`, `Route`, `LedgerEntry`, `AdminUser`）、状态枚举与单测 | — |
| `backend/internal/auth` | 🚧 安全原语就绪 | `gw-vk-` `Virtual Key` 生成、SHA-256 + 常量时间比对、`bcrypt` 管理员密码工具与单测 | 第 4 周补齐 Admin JWT 会话与鉴权中间件 |
| `backend/internal/store` | 🚧 加解密与迁移就绪 | `ChannelKeyCipher`（AES-256-GCM + 掩码）、内嵌 `goose/v3` 迁移执行器与单测/PG 集成测试 | 第 2–4 周补齐 PG 仓储 CRUD 与内存/Redis 配置快照缓存 |
| `backend/migrations` & `cmd/migrate` | ✅ 初始版就绪 | `00001_init.sql`（7 张核心表与索引）及迁移 CLI，已在 Docker PG 17 实测幂等可重复执行 | 后续按需求增量追加迁移脚本 |
| `backend/internal/{server,relay,admission,ledger,admin,telemetry}` & `cmd/gateway` | ⏳ 待开始 | 目录规划已在 [architecture.md](architecture.md) 定稿 | 第 2–6 周按路线图分步实现 |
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

- **目标**：第 2 阶段 — 数据面 HTTP/SSE 接入层与双协议适配器：
  - `internal/server`：Gin + `net/http` 路由树、带 `Unwrap() http.ResponseWriter` 的包装链与单元测试、Recovery 对 `http.ErrAbortHandler` 与已写头流的处理、`/healthz` & `/readyz`。
  - `internal/relay`：`CanonicalRequest` / `CanonicalStreamEvent` 模型、`/v1/chat/completions`（自动补 `stream_options.include_usage`）与 `/v1/responses`（严格无状态拒绝 `previous_response_id` / `store: true`）双向适配、`ResponseController` + 心跳流控。
  - `cmd/gateway`：`BaseContext` 只读 `drainCh` 分级优雅停机入口骨架。
