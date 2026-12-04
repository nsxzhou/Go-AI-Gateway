# 项目当前状态与进度看板 (Status)

> **当前阶段**：已完成 **v1.0 全 6 阶段交付**（含第 6 阶段收口：`internal/telemetry` 锁定 `semconv/v1.37.0/genaiconv` `/metrics` 与可选 `/debug/pprof/*`、`internal/webui` 双 Build Tag 与 `make build-single`、`bench/` 确定性双协议 Mock 上游 / FastAPI 对照服务 / Go 并发压测与泄漏核验器、`deploy/` 生产容器编排与 Nginx SSE 反代、以及 `.github/workflows/ci.yml` 全量 `-race` CI）。
> 里程碑总览见 [roadmap.md](roadmap.md)，编码约束见 [AGENTS.md](../AGENTS.md)。

---

## 1. 模块落地清单

| 模块 / 目录 | 状态 | 已完成内容 | 当前缺口 / 下一步 |
| :--- | :--- | :--- | :--- |
| `Makefile` & 示例配置 | ✅ 已完成 | `tidy`/`vet`/`test-race`、迁移 CLI、`gateway-run`、Docker 编排、`frontend-*`、`build-single`、`bench`/`bench-down`、`prod-up`/`prod-down`；`.env.example` 与 `config.example.yaml`（含 `telemetry:`） | — |
| `backend/internal/config` | ✅ 已完成 | YAML + `GATEWAY_*` 覆盖、`RelayConfig`、`AdmissionConfig`、`LedgerConfig`、`TelemetryConfig`（`metrics_enabled`/`pprof_enabled`/`metrics_bearer_token`）、`GATEWAY_MASTER_KEY` Fail-Fast、`Redacted()` 与单测 | — |
| `backend/internal/domain` | ✅ 已完成 | 纯领域实体（`Tenant`, `VirtualKey`, `Model`, `Channel`, `Route`, `LedgerEntry`, `AdminUser`）、状态枚举与单测 | — |
| `backend/internal/auth` | ✅ 已完成 | `gw-vk-` 生成、SHA-256 + 常量时间比对、`SnapshotAuthenticator`、`bcrypt` 密码工具、Admin HS256 JWT `AdminSessionManager`（`alg=none` 防护）与单测 | — |
| `backend/internal/store` | ✅ 已完成 | `ChannelKeyCipher`、`goose/v3` 迁移、`SnapshotStore`（只读原子快照 + 后台刷新 + `StartPubSubLoop` `gw:config:reload`）、`AdminRepository` 全量 CRUD / 联表分页账本 / Dashboard 补零分桶聚合与 PG 17 / `miniredis` 集成测试 | — |
| `backend/internal/admission` | ✅ 已完成 | `Reserve -> Commit -> Expire` Redis Lua 脚本（`TIME`、有界 32 条清扫、余数整数桶、`{tenant_id}` Hash Tag、`gw:quota` 防覆盖同步）、`1/N` 本地降级（短超时+冷却+突发保底）、`Stats()` 已接入 `/metrics`、`miniredis` 与真实 Redis 7 `-race` 集成测试 | — |
| `backend/internal/ledger` | ✅ 已完成 | 容量 4096 有界异步通道 `ledgerCh`、忽略已取消请求上下文的非阻塞投递、单事务 CTE 批量入库与幂等累加 `tenants.used_quota_tokens`、坏行隔离、停机受控排空、`Stats()` 已接入 `/metrics`，单测与 PG 17 `-race` 集成测试 | — |
| `backend/internal/relay` | ✅ 已完成 | 混合直通与 `CanonicalRequest`、双向翻译、无状态/托管工具前置过滤、`priority` 分组 + `weight` 不放回调度、本地三态熔断器、`TelemetryRecorder`（TTFT / ITL / Token / 上游耗时 / 活跃流计数）、`ResponseController` + `15s` 心跳、`sync.Pool` 与单测 | — |
| `backend/internal/admin` | ✅ 已完成 | `/admin/v1/*` 全量控制面 Handler（`auth/{login,logout,me}`、`dashboard/summary`、`tenants`、`virtual-keys`、`models`、`channels` + `circuit/reset`、`routes`、`ledger`）、`OptionalNullable` 三态空值与单测 | — |
| `backend/internal/server` | ✅ 已完成 | `ResponseCaptureWriter`（含 `Unwrap()` 穿透测试）、`RequestID`、`HTTPMetricsMiddleware`、`slog` 脱敏日志、`Recovery`、`/healthz` & `/readyz`、`/metrics`、可选 `/debug/pprof/*`、`NoRoute` SPA Fallback 与完整中间件链单测 | — |
| `backend/cmd/gateway` | ✅ 已完成 | 配置加载、PG Fail-Fast + 快照预热、`AdminUser` 引导初始化、Redis 探测、`telemetry.Provider` 与 `webui.Handler()` 装配、`StartPubSubLoop` 刷新与五步分级优雅停机（含 PG 17 + Redis 7 E2E `-race` 验证） | — |
| `backend/migrations` & `cmd/migrate` | ✅ 已完成 | `00001_init.sql`（7 张核心表与索引）及迁移 CLI，已在 Docker PG 17 实测幂等可重复执行 | 后续按 v2.0 需求增量追加迁移 |
| `backend/internal/telemetry` | ✅ 已完成 | 锁定 `semconv/v1.37.0/genaiconv` 导出 4 个 OTel GenAI Histogram（自定义桶边界、`WithoutScopeInfo`/`WithoutTargetInfo`）及 `gateway_*` 无锁 Collector、可选 Bearer 鉴权与 `-race` 单测 | — |
| `backend/internal/webui` | ✅ 已完成 | `embed_webui` / `!embed_webui` 双 Build Tag 隔离、`SPAHandler`（`/assets/*` 强缓存 + `index.html` `no-cache`）与保留 `/v1`/`/admin/v1` JSON 404 路由守卫单测 | — |
| `frontend/` | ✅ 已完成 | `pnpm` + React 19 + TS 6 + Vite 8 + Tailwind CSS v4 + `@tanstack/react-query` + `echarts/core`；`60px` 极窄导轨 + `⌘K` 全局命令跳转 + 暖纸钴蓝/中性炭灰双主题；7 大扁平工作区（总览、渠道、模型与路由、租户与配额、虚拟密钥、消费账本、全宽调试台）、全列表行内开关与 `sessionStorage` 钥匙串；通过 Typecheck/Lint/Vitest（11 文件 25 项单测）/Build 与视觉验收 | — |
| `deploy/` & CI | ✅ 已完成 | 本地 `docker-compose.yml`（PG 17 + Redis 7）+ 生产 `docker-compose.prod.yml`、`Dockerfile.backend`、`Dockerfile.frontend`、`nginx.conf`（`/v1/` 关闭缓冲、屏蔽外部 `/metrics` & `/debug/`）与 `.github/workflows/ci.yml` | — |
| `bench/` | ✅ 已完成 | 独立 `bench/go.mod`、`mock-upstream`（`500ms` TTFT + `20ms` chunk）、`baseline-fastapi`（`uvicorn --workers 2` + 相同 Lua/PG 热路径）、容器化 `runner`（`200/500/1000` 阶梯、双协议、200 路断连归零与 50 租约过期回收 100%）与 `docker-compose.bench.yml` | — |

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

# 6. 单二进制构建、对照压测与生产容器启停
make build-single
make bench
make prod-up
```

---

## 4. 同机实测基准摘要 (`make bench`)

> 环境：`Linux 7.0.14-linuxkit aarch64`（Docker 容器限额 `2 vCPU / 512MiB`），`mock-upstream` 注入固定 `500 ms` TTFT + `20 ms` × `20` chunks。详细 JSON/Markdown 报告见 `bench/results/latest-report.md`（可随时运行 `make bench` 复现）。

| 场景 | Go 网关 P95 / P99 附加延迟 | Go Peak RSS | Go 成功率 | FastAPI 基线 P95 / P99 附加延迟 | FastAPI Peak RSS | FastAPI 成功率 |
| :--- | :--- | ---: | ---: | :--- | ---: | ---: |
| Chat Completions `200` 并发 | `49.32 ms` / `51.31 ms` | `37.1 MiB` | `400/400` | `964.22 ms` / `1041.48 ms` | `146.0 MiB` | `400/400` |
| Chat Completions `500` 并发 | `28.38 ms` / `29.36 ms` | `74.4 MiB` | `1000/1000` | `5632.35 ms` / `5835.07 ms` | `155.4 MiB` | `1000/1000` |
| Chat Completions `1000` 并发 | `39.10 ms` / `48.11 ms` | `142.7 MiB` | `2000/2000` | `11460.85 ms` / `11740.66 ms` | `196.4 MiB` | `1996/2000` |
| Responses `500` 并发（透传 / 跨协议翻译） | `43.35 ms` / `44.88 ms` (P95) | `139.5 MiB` / `111.5 MiB` | `100%` | `6704.17 ms`（透传） / — | — | `100%` |

- **断连 Goroutine 归零**：`200` 并发 SSE 流半途强制断连后，`gateway_active_sse_streams == 0`，`/debug/pprof/goroutine` 从 `140` 回落至 `12`（`0` 个残留 `relay` 协程）；
- **Lua 租约回收**：`lease_ttl=2s` 下注入 `50` 条未结算过期租约，触发限流 `429` 后到期恢复，`gateway_redis_lease_swept_total` 精确增量 `+50`（`100%` 回收）。

---

## 5. 下一步方向（v2.0 演进预留）

- v1.0 已全部收口，后续可扩展方向见 [roadmap.md](roadmap.md) 第 2 节（无状态 MCP 工具控制面、Anthropic / 华为 MaaS 适配器、Exact Hash Cache、自适应 Token 预留上限）。
