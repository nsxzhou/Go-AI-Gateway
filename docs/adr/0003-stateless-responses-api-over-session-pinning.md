---
status: accepted
---
# 0003. Responses API 强制运行于无状态模式并拒绝服务端会话绑定

在支持新版 OpenAI Responses API（`POST /v1/responses`）时，我们决定强制采用无状态代理语义：一旦请求携带 `previous_response_id` 或 `store: true`，网关直接返回 HTTP `400` 拒绝，而不做跨请求的有状态渠道粘性绑定。

## Considered Options
- **允许 `previous_response_id` 并引入渠道会话粘性路由**：需在网关存储 `response_id -> channel_id` 映射；一旦原渠道熔断或限流，整条对话彻底不可故障转移，且当上游仅支持 Chat Completions 时无法复原远端会话上下文。
- **强制无状态模式并支持到 Chat Completions 的透明降级**（采用）：保持网关和所有上游 `Channel` 完全无状态，使 `/v1/responses` 与 `/v1/chat/completions` 享有同等的多渠道故障转移和水平扩展能力。

## Consequences
- 调用方使用 `/v1/responses` 时必须在 `input` 中自行携带完整对话上下文。
- 网关可安全地将 `/v1/responses` 请求自动适配至仅支持 Chat Completions 的兼容上游，并实时翻译响应语义 SSE 事件流。
