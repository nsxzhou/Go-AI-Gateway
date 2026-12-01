# Note: 第 6 阶段可观测性、确定性压测与生产交付关键决策

本备忘记录第 6 阶段（`internal/telemetry`、`/metrics`、`bench/` 对照压测、`deploy/` 容器编排、`make build-single` 与 CI）在设计访谈中锁定的技术选型、指标口径与工程防坑细节。

---

## 1. `internal/telemetry` 选型与 Prometheus 单位/标签语义

- **采集底座锁定**：采用官方 **OpenTelemetry Go Metric SDK（`go.opentelemetry.io/otel/sdk/metric`）+ `exporters/prometheus` + 显式锁定版本的 `semconv`（如 `semconv/v1.37.0/genaiconv`）** 注册 GenAI 标准 Histogram，并与 `prometheus/client_golang` 统一挂载于 `promhttp.HandlerFor` 暴露 `/metrics`（`admission`/`ledger`/`relay` 运维状态通过自定义 `prometheus.Collector` 无锁读取 `Stats()` 与快照实时导出）。
- **`WithoutUnits` 废弃替代陷阱**：`prometheus.WithoutUnits()` 自 OpenTelemetry Go `v1.38.0` 起已废弃（改由 `WithTranslationStrategy` 控制）。本仓库选择**保留 Prometheus 标准单位转换后缀**（例如 `gen_ai.server.time_to_first_token` 导出为 `gen_ai_server_time_to_first_token_seconds`，`gen_ai.client.token.usage` 导出为 `gen_ai_client_token_usage_tokens`），并显式传入 `prometheus.WithoutScopeInfo()` 与 `prometheus.WithoutTargetInfo()` 裁剪 `otel_scope_*` / `target_info` 冗余序列，保持与 Prometheus 生态一致且输出精简。
- **GenAI Histogram 显式分桶（OTel `View`）**：
  - `gen_ai.server.time_to_first_token` 与 `gen_ai.client.operation.duration`（单位 `s`）：`[0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 10, 30, 60]`
  - `gen_ai.server.time_per_output_token`（单位 `s`）：`[0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5]`
  - `gen_ai.client.token.usage`（单位 `token`）：`[1, 16, 64, 256, 1024, 4096, 16384, 65536]`
- **核心指标采集口径锁定**：
  1. **`gen_ai.server.time_to_first_token`**：仅针对流式请求（`meta.Stream == true`），自进入 `HandleInference` 起算至向客户端写出首片有效 SSE 内容，与 `ledger_entries.ttft_ms` 口径严格一致。
  2. **`gen_ai.server.time_per_output_token`（ITL）**：为避免千并发下每个 SSE chunk 都写入 Histogram 产生锁竞争，且兼容 `usage` 仅在流末尾返回或启发式估算的场景，在单次流结束且 `output_tokens >= 2` 时按 `(stream_duration - ttft) / (output_tokens - 1)` 计算并记录 1 次。
  3. **`gen_ai.client.operation.duration`**：按**单次上游 `Channel` 尝试**（`httpClient.Do` 发出至响应完成或失败）记录并附带 `http.response.status_code`，准确反映首字节前故障切流时每次上游尝试的耗时。
  4. **`channel` 标签与熔断全量枚举**：业务指标 `channel` 标签采用 `Channel.Name`；`gateway_channel_circuit_state` 在 `/metrics` 被抓取时从当前 `RoutingSnapshot` 全量枚举已配置 `Channel`（未经历流量的渠道默认补齐 `0=closed`）。
  5. **准入与 HTTP 标签基数保护**：`gateway_admission_decisions_total` 保留 `allowed`、`rejected_quota`、`rejected_rate`、`rejected_400`、`degraded_local` 区分；`gateway_http_requests_total` 使用 Gin `c.FullPath()`（未匹配 404 归并为 `"unmatched"`），杜绝高基数路径标签爆炸。

---

## 2. `TelemetryConfig`、`/metrics` 与 `/debug/pprof/*` 安全边界

- **单端口开关治理**：复用 `:8080` 主服务端口以免破坏现有 [vite.config.ts](../../frontend/vite.config.ts) 与容器端口编排，在 `internal/config` 新增 `TelemetryConfig`：
  - `metrics_enabled`（`GATEWAY_TELEMETRY_METRICS_ENABLED`，默认 `true`）
  - `pprof_enabled`（`GATEWAY_TELEMETRY_PPROF_ENABLED`，默认 `false`，仅在本地调试或压测环境按需开启）
  - `metrics_bearer_token`（`GATEWAY_TELEMETRY_METRICS_BEARER_TOKEN`，默认空；非空时 `/metrics` 强制执行常量时间 Bearer Token 校验，并在 `Config.Redacted()` 中脱敏）
- **公网反代隔离**：生产 `deploy/nginx.conf` 对外部请求的 `/metrics` 与 `/debug/` 路径直接返回 `404`，仅允许容器内网 Prometheus 直连 `gateway:8080/metrics` 抓取。

---

## 3. `bench/` 确定性压测与 FastAPI 对照口径

- **模块物理隔离**：`bench/` 使用独立 `bench/go.mod`（仅依赖 Go 标准库实现 `bench/mock-upstream` 与 `bench/runner`），绝不污染 `backend/go.mod` 生产依赖；`bench/baseline-fastapi/` 使用 `pyproject.toml` 独立管理 Python 依赖。
- **Go 负载端容器化与同配额容器对照**：采用独立 `deploy/docker-compose.bench.yml`，在同一 Docker 桥接网络中为 `go-gateway` 与 `fastapi-baseline` 分配完全一致的 CPU 与内存限额（`2 vCPU` / `512MiB`）；将 `bench/runner` 容器化运行于同一 Linux 桥接网络，避开 macOS 宿主机默认 `kern.ipc.somaxconn=128` 与 Docker Desktop `gvproxy` NAT 端口转发在 500–1000 突发建连时的假性 `connection reset by peer`。
- **FastAPI 基线连接池与对接细节**：`bench/baseline-fastapi/` 使用 `redis.asyncio.BlockingConnectionPool(max_connections=128)` 防止高并发突发把 Redis 连接打爆，对网络/池超时统一收敛为 `502`/`503`；主对照以 `uvicorn --workers 2` 运行并通过 `/var/run/docker.sock` 调用 Docker Stats API **`?stream=false&one-shot=true`**（实测约 `15ms`，避免默认 1s CPU 差值采样窗口导致 Go 1 秒内跑完突发阶段时漏采）采集 `memory_stats.stats.anon` 匿名内存峰值作为 `Peak RSS`。
- **`make build-single` Subshell 清理陷阱**：`Makefile` 执行 `go build -tags embed_webui` 时必须把 `cd $(BACKEND_DIR)` 放进子 shell `(cd ...)` 或在 `trap` 中使用绝对路径 `"$(CURDIR)/$(BACKEND_DIR)/internal/webui/dist"`，否则主 shell 切目录后会导致退出清理钩子找不到 `dist` 目录。
- **FastAPI 基线对齐范围**：`bench/baseline-fastapi/` 仅实现等价的数据面热路径（内存定期刷新 `Virtual Key` 快照 + SHA-256 常量时间校验、完全一致的 Redis Lua `Reserve`/`Commit` 脚本、`httpx.AsyncClient` 流式代理 `/v1/chat/completions` 与 `/v1/responses`、以及 `asyncio.Queue` 异步批量写入 `ledger_entries`），跳过控制面 CRUD UI 与跨协议翻译；主对照按容器 CPU 核数启动多 worker（如 `--workers 2`）并汇总全部 worker 所属容器 cgroup `Peak RSS`（可附单 worker 参考项）。
- **`make bench` 3 组确定性场景**（`mock-upstream` 默认固定 `500ms` TTFT、`20ms` 间隔、`20` chunks）：
  1. `/v1/chat/completions` 在 `200` / `500` / `1000` 并发阶梯下对比 `go-gateway` vs `fastapi-baseline` 的剥离 TTFT 附加 P95/P99 延迟与 `Peak RSS`；
  2. `/v1/responses` 原生透传（Go vs FastAPI）及 Go `Responses -> Chat Completions` 跨协议翻译在 `200` / `500` 并发下的对比；
  3. 在 `lease_ttl=2s` 压测配置下向 `go-gateway` 并发发起 `200` 条 SSE 流并在收到前 3 片后主动断连，等待 `lease_ttl + 2s` 宽限期后核验 `gateway_active_sse_streams == 0`、`/debug/pprof/goroutine` 回落基线以及受限 `Tenant` 的 `Quota` 100% 精确回收。结果导出至 `bench/results/`（已被 `.gitignore` 忽略）。

---

## 4. `deploy/` 生产容器、`nginx.conf` 与 `make build-single` 收口

- **开发与生产 Compose 分离**：保留 [deploy/docker-compose.yml](../../deploy/docker-compose.yml) 专注本地开发基础设施（`make infra-up` 仅起 PG 17 + Redis 7）；新增 `deploy/docker-compose.prod.yml`、`deploy/Dockerfile.backend`（同时打包 `gateway` 与 `migrate` 二进制）、`deploy/Dockerfile.frontend` 与 `deploy/nginx.conf`。
- **生产部署与安全约束**：
  - 数据库迁移通过一次性 `migrate` 容器（`condition: service_completed_successfully`）执行，`cmd/gateway` 启动过程保持不自动执行 DDL 迁移（保障多实例安全启动）；
  - `deploy/docker-compose.prod.yml` 使用 `${VAR:?...}` 强制要求外部 `.env` 注入 `GATEWAY_MASTER_KEY`、`GATEWAY_JWT_SECRET`、`GATEWAY_ADMIN_PASSWORD` 与 `POSTGRES_PASSWORD`；
  - `deploy/nginx.conf` 设置 `client_max_body_size 8m;`（大于网关 `4 MiB` 限制，保证超限请求由网关返回标准 OpenAI JSON 错误而非 Nginx HTML 413），并为 `/v1/` 关闭 `proxy_buffering` / `proxy_cache` 且设置长 `proxy_read_timeout 600s`。
- **`make build-single` 构建卫生**：遵循 [phase1-schema-goose-and-toolchain-gotchas.md](phase1-schema-goose-and-toolchain-gotchas.md) 的 `embed_webui` / `!embed_webui` 双 Build Tag 方案；`make build-single` 构建 `backend/bin/gateway-single` 后**自动清理**临时拷贝的 `backend/internal/webui/dist`，运行时通过 Gin `NoRoute` 提供 SPA Fallback（保留 `/v1/*` 与 `/admin/v1/*` 的 JSON 404 响应），`/assets/*` 附带长缓存而 `index.html` 显式 `Cache-Control: no-cache`。
