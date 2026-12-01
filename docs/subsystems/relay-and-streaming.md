# 子系统规范：OpenAI 双协议路由、熔断与流式生命周期

本规范定义 `internal/relay` 与 `internal/server` 的协议入口语义、多上游故障转移、三态熔断器、SSE 流控及分级优雅停机协议。

---

## 1. 数据面协议支持边界

v1.0 数据面对外暴露且仅暴露 OpenAI 兼容协议族：

| 端点 | 协议定位 | 流式支持 | 关键约束 |
| :--- | :--- | :--- | :--- |
| `POST /v1/chat/completions` | 旧版 Chat Completions API | `stream: true` | 转发流式请求时自动补全 `stream_options.include_usage = true` |
| `POST /v1/responses` | 新版 Responses API | `stream: true` | **严格无状态模式**：若传入 `previous_response_id` 或 `store: true`，直接返回 HTTP `400` |
| `GET /v1/models` | 可用模型列表查询 | 否 | 仅返回当前 `Virtual Key` 授权白名单内的逻辑 `Model` 集合 |

### 1.1 为什么 `/v1/responses` 强制拒绝有状态字段
`previous_response_id` 与 `store: true` 依赖单家上游服务端持久化会话历史，会从根本上破坏多 `Channel` 无状态故障转移（详见 [ADR-0003](../adr/0003-stateless-responses-api-over-session-pinning.md)）。网关在解析请求体后立即校验这两项字段，命中即在 `Reserve` 前返回 OpenAI 格式 `400 invalid_request_error`。

### 1.2 内部统一抽象与跨协议适配
网关在 `internal/relay` 中定义统一的 `CanonicalRequest` 与 `CanonicalStreamEvent` 模型，并在各 `Channel` 上配置协议能力标识（`protocol_mode`: `chat_completions_only` | `responses_only` | `dual`；`responses_only` 渠道不承接 `/v1/chat/completions`）：

- **同协议混合直通**：如客户端请求 `/v1/chat/completions` 且目标 `Channel` 支持 Chat Completions（`chat_completions_only` 或 `dual`），或请求 `/v1/responses` 且 `Channel` 支持 Responses（`responses_only` 或 `dual`），仅校验/改写控制字段（替换 `model` 为 `route.upstream_model`、按需注入 `stream_options.include_usage` 并校验无状态约束），其余合法扩展字段原样透传（详见 [ADR-0006](../adr/0006-hybrid-passthrough-and-deferred-sse-headers.md)）。
- **新版转旧版双向适配（请求去程 + 响应/SSE 回程）**：当客户端请求 `/v1/responses` 而选中的健康 `Channel` 仅支持 `chat_completions_only` 时，网关自动完成：
  1. 请求映射：将 `instructions`、`input`（文本或 `message`/`function_call`/`function_call_output` 项数组）、`tools`（`function`）、`tool_choice`、`text.format`、`max_output_tokens`、`temperature`、`top_p`、`stop` 映射为 Chat Completions 标准消息体；对于 Chat Completions 无法执行的托管内置工具（`web_search*`、`file_search`、`code_interpreter`、`computer_use`、`mcp`）直接返回 HTTP `400`；
  2. 响应与流式事件翻译：非流式分支将 Chat Completions JSON 合成为标准 Responses JSON 对象；流式分支将上游 Chat Completions SSE Chunk（`choices[0].delta`、`finish_reason`、`usage`）实时翻译为 Responses API 语义事件流（`event: response.created` → `response.in_progress` → `response.output_item.added` → `response.output_text.delta` / `response.function_call_arguments.delta` → `response.completed` 含 `usage.input_tokens` / `usage.output_tokens`）。
- **旧版流式 `usage` 补全与估算兜底**：向兼容上游转发流式 `/v1/chat/completions` 时，网关自动注入 `stream_options: {"include_usage": true}`；若极少数第三方兼容上游仍不返回 `usage`，则在流结束时按字符/Token 启发式公式估算并在 `Ledger Entry` 标记 `usage_estimated = true`。

---

## 2. 路由选择、三态熔断与切流边界

### 2.1 `Model -> []Route -> Channel` 调度顺序
1. 校验 `Virtual Key` 允许访问请求的逻辑 `Model`（不在白名单则返回 HTTP `403`）。
2. 从内存缓存读取该 `Model` 绑定的所有已启用 `Route`，按 `priority`（数字越小越优先）分组；同优先级内按 `weight` 做加权选择。
3. 跳过当前熔断器处于 `Open` 状态且未到探测冷却期的 `Channel`；若所有候选 `Channel` 均不可用，返回 HTTP `503`。

### 2.2 三态熔断器 (`Closed` / `Open` / `Half-Open`)
每个 `Channel` 维护独立内存态熔断器（关键状态变更实时暴露至管理面与 Prometheus 指标）：
- **`Closed`（正常）**：统计滑动窗口内上游 `5xx`、`429` 或传输连接失败率/连续失败次数；达到阈值立即切换至 `Open`；
- **`Open`（熔断）**：在冷却期（默认 `30s`）内快速拒绝新流量转向该 `Channel`，直至冷却到期；
- **`Half-Open`（半开探测）**：允许少量并发探针（如 `1`~`3` 个请求）尝试访问；若连续成功达到阈值则恢复为 `Closed`，任一探针再失败立即退回 `Open`。
- 管理面支持手动将指定 `Channel` 熔断器重置为 `Closed` 或手动拉出隔离。

### 2.3 重试与故障切流铁律（首字节前 vs 首字节后）
- **绝不重试状态码**：上游返回 HTTP `400`、`401`、`403`、`404`、`422` 等确定性客户端或凭证配置错误时，**零重试**（但可按配置告警渠道凭证异常；详见各错误语义）。
- **仅限首字节前故障转移（Pre-First-Byte Failover）**：
  - 上游返回 `429`、`5xx` 或拨号/读响应头超时时，在网关**尚未向客户端写出任何响应字节前**，执行指数退避 + 随机抖动后切换至下一条健康 `Route` / `Channel`（单次请求受总尝试预算 `max_attempts` 限制）。
- **首字节后带内报错（Post-First-Byte In-Band Error）**：
  - 一旦调用 `Flush()` 向客户端写出首个 SSE 字节，网关**严禁重连或切换 `Channel`**，避免产生上下文割裂的拼接输出；
  - 若上游流中途异常断开或超时，网关向客户端输出对应协议的带内错误帧（Chat Completions 输出 `data: {"error":...}\n\n` + `data: [DONE]\n\n`；Responses API 输出 `event: error` / `event: response.failed`）并立即执行 `Commit` 结算已输出消耗。

---

## 3. SSE 流控、`Unwrap()` 链路与 `sync.Pool`

1. **服务端超时隔离**：
   - `http.Server` 只设 `ReadHeaderTimeout`（默认 `5s`）与 `IdleTimeout`，**绝不设置全局短 `WriteTimeout`**；
   - 纯非流式路由在 Gin 路由级中间件附加 `non_stream_timeout`；双模数据面入口（`POST /v1/chat/completions`、`POST /v1/responses`）先解析 `stream` 标志再分流：非流式施加 `non_stream_timeout`，流式分支通过 `rc := http.NewResponseController(w)` 调用 `rc.SetWriteDeadline(time.Time{})` 清除写截止时间；
   - 流式转发阶段先以 `first_byte_timeout`（默认 `30s`）等待上游返回 `200 OK` 与首条有效 SSE 事件，之后再写入客户端响应头并 `Flush()` 首帧；首帧后按 `upstream_idle_timeout`（默认 `60s`）监控上游读取空闲。
2. **`Unwrap()` 渗透链强制规范**：
   - 所有自定义日志、指标统计、状态捕获的 `http.ResponseWriter` 包装器**必须**实现 `Unwrap() http.ResponseWriter`，确保 `ResponseController` 能够穿透至底层 Gin/标准库连接（禁止返回 `http.ErrNotSupported`）。
3. **响应头与心跳保活**：
   - SSE 响应强制写入 `Content-Type: text/event-stream; charset=utf-8`、`Cache-Control: no-cache`、`X-Accel-Buffering: no`；
   - 首帧写出前通过缓冲区读取上游首片确定 TTFT（详见 [ADR-0006](../adr/0006-hybrid-passthrough-and-deferred-sse-headers.md)）；**首帧写出之后**若上游空闲超过 `15s` 无数据到达，发送 `: ping\n\n` 注释心跳防止反向代理超时切断。
4. **`sync.Pool` 内存复用**：
   - 复用 SSE 行扫描读取缓冲（`bufio.Reader` / `[]byte` 切片）及流式分片累计器对象，归还前彻底 `Reset()` 清理切片引用防止租户数据残留与内存滞留。

---

## 4. 分级优雅停机序列 (`SIGTERM` / `SIGINT`)

网关通过 `http.Server.BaseContext` 注入独立只读排水通道 `drainCh`（**不使用 `signal.NotifyContext` 直接作为全服 `BaseContext`**，避免普通正在写库的管理请求上下文被瞬间取消）。停机严格按以下五步推进：

```mermaid
sequenceDiagram
    participant OS as OS Signal (SIGTERM)
    participant Ready as /readyz 探针
    participant Drain as BaseContext drainCh
    participant SSE as 在途 SSE Handler
    participant HTTP as http.Server.Shutdown
    participant Ledger as 异步账本 Worker

    OS->>Ready: 1. 置为 503 Not Ready
    Note over Ready: 2. 等待 LB 摘除缓冲期 (默认 3s)
    Ready->>Drain: 3. close(drainCh) 广播排水信号
    Drain-->>SSE: 仅 SSE 流在 select 中感知退出信号
    SSE->>SSE: 未写首字节返回 503；已写首字节发 server_draining 带内帧并结算 Commit
    Drain->>HTTP: 4. 调用 srv.Shutdown(graceCtx)
    Note over HTTP: 普通短请求/管理写事务不受打扰正常收尾
    HTTP-->>Ledger: 5. 关闭 ledgerCh 并 ledgerWg.Wait()
    Ledger->>Ledger: 刷尽余量后关闭 Redis & PostgreSQL 连接池
```

- 当 `<-drainCh` 关闭时，尚未写出首字节的 SSE 请求立即中止上游并返回 HTTP `503`（`code: "server_draining"`）；已写出首字节的流立即向下游输出协议匹配的带内中断错误帧（Chat Completions 发送 `server_draining` 错误 JSON + `data: [DONE]\n\n`，Responses 发送 `event: error` + `event: response.failed`）并 `Flush()` 退出（不伪造 `finish_reason: "stop"`）。
- 启动错误通道容量必须设为 `1`（`errCh := make(chan error, 1)`），并忽略预期内的 `http.ErrServerClosed`。
- Recovery 中间件需识别并放行（或静默重抛）标准库的 `http.ErrAbortHandler`，且在 `c.Writer.Written()` 为真时禁止调用 `AbortWithStatus(500)`。
