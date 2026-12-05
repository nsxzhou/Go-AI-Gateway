---
status: accepted
---
# 0001. 数据面采用标准库 net/http + Gin 而非 fasthttp

全链路 HTTP 服务层采用 Go 标准库 `net/http` 配合 `Gin`，而不采用 `fasthttp`。

## Considered Options
- **`net/http` + `Gin`**（采用）：原生兼容 `http.ResponseController`、标准 `http.Server.BaseContext` 排水信号及生态中间件。
- **`fasthttp`**：纯本地合成压测吞吐略高，但请求/响应类型与 `net/http` 割裂，丢失 `ResponseController` 与标准测试工具兼容性。

## Consequences
- 在大模型百毫秒至数秒级 TTFT 预算下，标准库调度开销不会成为瓶颈，换取可靠的流式超时隔离与可控优雅停机；所有自定义 `ResponseWriter` 包装器必须实现 `Unwrap() http.ResponseWriter`（由 `gwlint` 强制校验）。
