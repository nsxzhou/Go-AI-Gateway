---
status: accepted
---
# 0002. v1.0 聚焦无状态 OpenAI 双协议网关，暂不引入 MCP 工具网关

v1.0 范围严格聚焦无状态 OpenAI 双协议（Chat Completions 与 Responses API）网关、分布式配额准入及全栈管理控制台，不纳入 MCP（Model Context Protocol）工具注册、代理或对应权限模型（仓库名已由早期 `Go-AI-MCP-Gateway` 更名为 `Go-AI-Gateway`）。

## Considered Options
- **v1.0 同步建设 AI + MCP 双网关**：会引入 MCP SDK、头校验与工具级授权复杂度，分散双协议适配器、流式压测与控制面质量精力。
- **v1.0 聚焦纯 OpenAI 网关与控制台，MCP 留待未来独立扩展**（采用）：保持核心数据模型（`Virtual Key`、`Route`）与热点链路高度收敛。
