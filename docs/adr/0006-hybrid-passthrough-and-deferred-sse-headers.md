---
status: accepted
---
# 0006. 同协议混合直通与延迟 SSE 响应头刷新

我们决定在第 2 阶段协议层与流式引擎中确立两项边界约束：
1. **同协议混合直通，跨协议才走规范化重构**：`POST /v1/chat/completions` 与 `POST /v1/responses` 命中支持同协议的上游 `Channel` 时，采用“核心控制字段校验 + JSON Map 增量改写”保留所有扩展字段；仅当 `/v1/responses` 降级路由到 `chat_completions_only` 渠道时，才经由 `CanonicalRequest` 完成语义重编码。
2. **延迟至首条有效上游事件后再写出 SSE 响应头**：收到上游 `HTTP 200` 响应头后，先在 `first_byte_timeout` 内读出首条有效上游 SSE 事件，再向客户端写入 `200 OK` 头并 `Flush()` 首帧、记录 TTFT；`15s` `: ping\n\n` 空闲心跳仅在首帧写出之后启用。

## Considered Options
- **全请求一律经由强类型 Go 结构体全量重序列化**：内部结构统一，但上游或 SDK 新增的扩展参数（如 `reasoning_effort`、`seed`、`service_tier`、`metadata`）一旦未在结构体中显式建模就会被静默丢弃。
- **上游返回 `200 OK` 响应头后立即写头并提前发送 `: ping\n\n` 等待首片**：可保护超长首字等待，但会在读取到首个内容分片前就向客户端写入字节，提前关闭 [ADR-0005](0005-pre-first-byte-failover-only.md) 所依赖的首字节前故障转移窗口。

## Consequences
- 同协议直通天然前向兼容 OpenAI 新参数，同时仍能拦截有状态字段（`previous_response_id`、`store: true`）并自动补全 `stream_options.include_usage`。
- 只要上游在首条有效 SSE 事件到达前断连、返回空流或触发 `first_byte_timeout`，客户端尚未收到任何响应字节，第 4 阶段的多路由故障转移可安全重选下一候选 `Channel`；而在首字等待时间极长（超过 `first_byte_timeout`）的模型场景下，需通过配置调大 `relay.first_byte_timeout`。
