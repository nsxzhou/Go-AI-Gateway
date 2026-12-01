# 子系统规范：可观测性与可复现压测基准

本规范定义 `internal/telemetry` 的指标与日志标准，以及 `bench/` 目录的确定性对照压测方案。

---

## 1. OpenTelemetry GenAI 指标规范（`/metrics`）

项目显式锁定 OpenTelemetry `semantic-conventions-genai` 规范版本（开发态当前演进分支需在 `go.mod` 与注释中锁定精确版本号），避免指标名与单位随意漂移。所有延迟类 Histogram 指标严格统一以 **秒（`s`）** 为上报单位：

| 指标名 | 类型 | 单位 | 关键属性 (Labels) | 采集时机 |
| :--- | :--- | :--- | :--- | :--- |
| `gen_ai.server.time_to_first_token` | Histogram | `s` | `gen_ai.request.model`, `gen_ai.response.model`, `channel` | 流式请求发出上游至向客户端写出首片有效内容的耗时 |
| `gen_ai.server.time_per_output_token` | Histogram | `s` | `gen_ai.request.model`, `channel` | 首字之后平均每输出 Token 的间隔延迟（ITL） |
| `gen_ai.client.token.usage` | Histogram | `token` | `gen_ai.token.type` (`input`/`output`), `gen_ai.request.model`, `channel` | 请求结算（`Settlement`）时分别记录输入与输出 Token 数 |
| `gen_ai.client.operation.duration` | Histogram | `s` | `gen_ai.request.model`, `channel`, `http.response.status_code` | 单次上游模型调用端到端总耗时 |

### 1.1 网关补充运维指标
- `gateway_http_requests_total`（按 `endpoint`、状态码统计）
- `gateway_admission_decisions_total`（按 `decision`: `allowed` | `rejected_quota` | `rejected_rate` | `rejected_400` | `degraded_local` 统计）
- `gateway_redis_lease_swept_total`（每次 `Reserve` 清扫的过期租约累计条数）
- `gateway_channel_circuit_state`（Gauge：`0=closed`、`1=open`、`2=half_open`）
- `gateway_ledger_dropped_total` & `gateway_ledger_queue_depth`（监控异步账本背压）
- `gateway_active_sse_streams`（配合停机与断连后 Goroutine 归零验证）

> 注：OTel Prometheus Exporter 导出文本格式时会将上述 OTel GenAI 指标名自动附带单位后缀（如 `_seconds`、`_tokens`），这是锁定版本 `semconv/v1.37.0/genaiconv` 导出器的标准行为。

---

## 2. 结构化日志与隐私脱敏规则

使用 Go 标准库 `log/slog` 输出结构化 JSON 日志，单条请求日志核心字段：
- `request_id`、`tenant_id`、`virtual_key_id`、`endpoint`、`model`、`channel_id`、`status`、`ttft_ms`、`duration_ms`、`admission_mode`（`redis_lua` | `local_fallback`）、`usage_estimated`、`error_code`。

**隐私红线**：
- 请求体中的 `messages` / `input`、工具参数以及上游返回的文本内容**默认禁止写入日志、禁止入库**；
- `Virtual Key` 明文与 `Channel` 上游真实密钥严禁出现在任何日志或错误堆栈中。

---

## 3. 可复现对比压测规范 (`bench/`)

本项目**绝不引用任何第三方厂商自测报告的数值作为自身性能声明**。所有可对外（及简历）展示的性能数据，均通过仓库内 `bench/` 工具链在同机 Docker Compose 环境下实测得出。

### 3.1 `bench/` 组件构成
1. **Go 确定性双协议 SSE Mock 上游 (`bench/mock-upstream/`)**：
   - 同时实现 `/v1/chat/completions` 与 `/v1/responses` 的流式/非流式 Mock；
   - 可精确配置固定首字延迟（默认 `500ms` TTFT）、固定分片间隔（如 `20ms` 输出一片）与固定分片数量，消除外部公网与 GPU 波动对网关自身开销测量的干扰。
2. **等价 Python FastAPI 异步对照网关 (`bench/baseline-fastapi/`)**：
   - 复现同款鉴权、限流/预扣请求与 SSE 代理逻辑（`httpx` / `uvicorn` + `redis.asyncio`），用于在完全相同的宿主机与 Docker 资源配额下运行相同压测脚本进行横向对比。
3. **自动化压测与泄漏检测脚本 (`bench/scripts/`)**：
   - 覆盖多并发阶梯（例如 `200` / `500` / `1000` 并发长连接 SSE 流）；
   - 断连与取消场景测试：客户端输出半途强制断开连接，验证 `Reservation` 在 `lease_ttl` 到期后配额回收准确率。

### 3.2 四项必测验收指标（压测报告统一模板）
每次通过 `make bench` 产出记录必须如实填写以下四个维度的同机对比数据与硬件口径：
1. **网关自身 P95 / P99 转发附加延迟**：（实测总 TTFT 减去 Mock 上游注入的固定 500ms TTFT，单独衡量网关调度、Lua 准入与编解码延迟）；
2. **进程峰值内存 (`Peak RSS`)**：压测全程通过容器/操作系统指标采样记录 Go 网关 vs FastAPI 基线的内存占用；
3. **断连后活跃 Goroutine 归零验证**：在大量并发 SSE 流被主动关闭或取消后等待宽限期，检查 `pprof/goroutine` 与 `gateway_active_sse_streams` 是否严格回落至基线（零连接与协程泄漏）；
4. **Lua 过期租约回收准确率**：随机注入半途断开与未 `Commit` 的压力流量，核验过期清扫后的 `Tenant` 余额是否 100% 精准归位。
