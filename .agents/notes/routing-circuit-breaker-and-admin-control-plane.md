# Note: 多候选切流、本地三态熔断与控制面刷新协同边界

本备忘记录第 4 阶段（`internal/relay` 多候选权重调度与三态熔断、`internal/store` / `internal/auth` / `internal/admin` 控制面及 `gw:config:reload` 配置协同）中锁定的关键架构决策与工程防坑点。

---

## 1. 共享首字节总预算与组内不放回加权抽样

- **防止串联超时翻倍**：当 `relay.max_attempts = 3` 且默认 `first_byte_timeout = 30s` 时，若每次尝试都重置独立的 `30s` 首字节定时器，三次失败串联会让客户端在无任何响应的情况下挂起 `90s`。
  - **锁定实现**：流式请求在进入候选循环前计算单一共享截止时刻 `preByteDeadline := started.Add(relayCfg.FirstByteTimeout)`；无论是退避等待还是后续每次候选的响应头/首条 SSE 等待，均只允许使用 `time.Until(preByteDeadline)` 的剩余时间预算。非流式请求同理共享 `server.non_stream_timeout` 上下文截止时间。
- **同优先级不放回加权抽样 + 单候选最多 1 次**：`Route` 按 `priority` 升序分组，同组内按 `weight` 执行不放回加权随机抽样，组内耗尽后降级至下一 `priority` 组；同一条候选 `Route/Channel` 在单次入站请求中最多尝试 1 次，切换间隔采用 Full Jitter 指数退避（`100ms` 起步、上限 `1s`），退避期间同时监听 `reqCtx.Done()`、`drainCh` 与 `preByteDeadline`。

---

## 2. 确定性 `4xx`、上游 `401`/`403` 映射与托管工具前置过滤

- **上游 `401`/`403` 零重试并改写为 `502`**：上游返回 `400`/`401`/`403`/`404`/`422` 时绝不重试、也不触发熔断。但上游 `401`/`403` 代表的是管理员配置的 `Channel` 凭证失效或权限不足，若直接向客户端透传 `401`，下游 OpenAI SDK 或控制台 Playground 会误判为调用方 `Virtual Key` 或管理员会话失效。因此网关将上游 `401`/`403` 对外映射为 `HTTP 502 Bad Gateway`（`code: "upstream_error"`，且绝不透出上游明文密钥），而将 `400`/`404`/`422` 原样透传。
- **托管工具前置路由过滤**：`/v1/responses` 请求若携带 Chat Completions 无法翻译的托管内置工具（如 `web_search`、`file_search`、`code_interpreter`、`computer_use`、`mcp`）或不支持的 `input` 项，在调用 `admission.Reserve` 之前先用 `BuildUpstreamPayload` 预筛选兼容候选，自动跳过 `chat_completions_only` 渠道而路由至同模型的 `dual`/`responses_only` 渠道；仅当没有任何兼容候选时才返回 `400 unsupported_tool_type`（避免无谓扣减/回退 Redis 配额）。

---

## 3. 本地内存三态熔断器的精确计数与探针名额归还

- **每实例本地内存维护（见 [ADR-0008](../../docs/adr/0008-local-in-memory-circuit-breaker.md)）**：熔断器不走热路径 Redis 同步，每个渠道持有一把细粒度互斥锁与固定精度环形时间窗（30 个 1 秒桶），满足「连续失败 `>= 5` 次」**或**「30s 窗口样本 `>= 10` 且失败率 `>= 50%`」即跳闸为 `Open`（默认冷却 `30s`）。
- **失败口径与首字节后信号**：上游 `5xx`、`429`、拨号/首字节超时、非流式 JSON 异常，以及**首字节写出后**上游异常断流或空闲超时（`upstream_idle_timeout`），均计为渠道失败（首字节后严禁重试，仅发带内错误帧）；上游确定性 `4xx`、客户端取消（`499`）与 `server_draining`（`503`）均为中性结果，绝不计入失败。
- **`Half-Open` 非阻塞跳过与中性归还**：进入 `Half-Open` 后最多允许 `2` 个并发探针（`half_open_max_probes = 2`）；当在途探针已满时，新请求的选路直接跳过该渠道（转投其他健康候选，全跳过则返回 `503 service_unavailable` 且不调用 `Reserve`），绝不阻塞排队。探针句柄通过 `sync.Once` 保障精确释放；若探针遇到 `400`/`401`/`403`/`404`/`422`、`499` 或 `server_draining` 等中性结果，仅归还占坑名额而不递增成功或失败计数。

---

## 4. 多候选切流下的单租约与单终态账本契约

- `ledger_entries.request_id` 具备 `UNIQUE` 约束，因此多候选切流严格保持**单次入站请求 = 1 笔 `Reservation` + 1 条终态 `Ledger Entry`**：
  - `admission.Reserve` 在“兼容候选存在且非全 `Open`”之后仅调用 1 次；
  - 切流成功或首字节后终止时，按实际/估算 Token 执行 1 次 `Commit(actual)`，账本记录最终命中的 `channel_id` 与 `upstream_model`；
  - 首字节前全部候选失败时，执行 `Commit(0)` 退还全额预留，账本记录最后一次尝试的 `channel_id`/`upstream_model`（若全 `Open` 秒返 `503` 未发起过上游调用，则 `channel_id` 为 `NULL`），`duration_ms` 覆盖整条重试链路的总耗时。

---

## 5. 控制面 `PATCH` 三态空值、`gw:config:reload` 与管理员会话边界

- **三态可空更新（`OptionalNullable[T]`）**：Go 中普通 `*int64` / `*time.Time` 无法在 JSON `PATCH` 中区分“字段被省略（保持原值）”与“显式传入 `null`（清空为无限额度/永不过期）”。因此 `tenants.total_quota_tokens` 与 `virtual_keys.expires_at` 在更新 DTO 中显式使用自定义 `UnmarshalJSON` 追踪 `Set` 与 `Valid` 双标志。
- **写后立即可见（Read-Your-Writes）与 Pub/Sub 容错**：每次 `/admin/v1/*` 写操作在 PG 提交成功后，**当前实例先同步调用 `snapStore.Reload(ctx)`** 刷新本地原子快照，再 best-effort 向 Redis Pub/Sub `gw:config:reload` 广播变更（若更新了 `Channel` 的 `base_url`/`api_key`/`protocol_mode`、`enabled: true` 或触发 `circuit/reset`，消息中携带 `channel_id` 通知各节点同步重置该渠道熔断器）。Redis Pub/Sub 不可达时仅记 `WARN` 日志，绝不回滚或失败已提交的 PG 响应，其余节点由 `10s` 轮询兜底追平。
- **凭证与软吊销防线**：`PATCH /admin/v1/channels/:id` 中 `api_key` 省略或为空白时保留原密文；`DELETE /admin/v1/virtual-keys/:id` 置 `status = 'revoked'` 且禁止 `PATCH` 逆向恢复；`POST /admin/v1/auth/login` 仅通过 `HttpOnly; SameSite=Lax` Cookie 下发 JWT（仅在 TLS / `X-Forwarded-Proto: https` 下置 `Secure`，保障本地 HTTP Vite 代理可用），鉴权中间件同时兼容 `Cookie` 与 `Authorization: Bearer`。
