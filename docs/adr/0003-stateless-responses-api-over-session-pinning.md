---
status: accepted
---
# 0003. Responses API 强制运行于无状态模式并拒绝服务端会话绑定

支持 `POST /v1/responses` 时强制采用无状态语义：拒绝携带服务端会话绑定字段（`previous_response_id`、`store: true`）的请求，不做跨请求的有状态 `Channel` 粘性路由。

## Considered Options
- **维护 `response_id -> channel_id` 会话粘性**：一旦原 `Channel` 熔断或限流，整条多轮对话将无法故障转移，且无法翻译到仅支持 Chat Completions 的上游。
- **强制无状态并透明适配旧协议上游**（采用）：客户端自行在请求中携带上下文，`Responses` 与 `Chat Completions` 享有同等的多渠道故障转移和水平扩展能力。
