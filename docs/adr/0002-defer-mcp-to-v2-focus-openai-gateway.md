---
status: accepted
---
# 0002. v1.0 裁剪 MCP 工具网关并聚焦 OpenAI 双协议与全栈控制台

尽管仓库保留 `Go-AI-MCP-Gateway` 目录名，我们决定在 v1.0 中将 MCP（Model Context Protocol）相关功能延后至 v2.0 演进路线，v1.0 专注打磨无状态 OpenAI 双协议（Chat Completions 与 Responses API）网关、分布式准入控制及前后端分离管理控制台。

## Considered Options
- **v1.0 同步实现完整 AI + MCP 网关 + 精致控制台**：功能覆盖广，但个人 6 周研发周期内叠加 `modelcontextprotocol/go-sdk`、SEP-2243 头验证、拨号层 SSRF 防护与精致 React 前端会导致精力分散，核心压测与工程细节易打折扣。
- **v1.0 聚焦纯 AI 网关 + 精致控制台，MCP 延后至 v2.0**（采用）：精准对齐通用 Go 后端与基础架构演进叙事（从既有模型聚合与鉴权统计经验自然演化），确保双协议、Redis Lua、优雅停机、同机压测和前后端体验均达到生产级完成度。

## Consequences
- v1.0 数据模型（`Virtual Key`、`Route`）暂不引入 `allowed_mcp_tools` 与 MCP 注册表，待 v2.0 按 [docs/roadmap.md](../roadmap.md) 增量扩展。
- 仓库与 Go Module 路径沿用 `Go-AI-MCP-Gateway` 以便未来平滑合入 v2.0 能力，无需迁移仓库或另起目录。

## 后续变更

- 2026-12-04：仓库与 Go Module 路径更名为 `Go-AI-Gateway`（去掉 MCP），上文提到的 `Go-AI-MCP-Gateway` 均指改名前的仓库。ADR 的结论（v1.0 不做 MCP 工具网关）不变。
