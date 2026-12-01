---
status: accepted
---
# 0001. 数据面采用标准库 net/http + Gin 而非 fasthttp

我们决定全链路 HTTP 服务层采用 Go 标准库 `net/http` 配合 `Gin`，而不选用开源网关 `Bifrost` 所使用的 `fasthttp`。

## Considered Options
- **`net/http` + `Gin`**（采用）：原生兼容 Go 1.20+ `http.ResponseController`、标准 `http.Server.BaseContext` 排水信号以及生态标准中间件，且 Gin 已内置 `sync.Pool` 复用 `Context` 并实现了 `Unwrap() http.ResponseWriter`。
- **`fasthttp`**：在纯合成本地非流式 Micro-benchmark 中极限吞吐更高、内存分配略少，但请求/响应类型与标准库 `net/http` 彻底割裂，丢失标准 `ResponseController` 与官方生态扩展兼容性。

## Consequences
- 在真实大模型 500ms–5s 的首字延迟（TTFT）预算下，标准库毫秒级转发开销不会构成系统瓶颈，却换来了标准化的长连接超时隔离、更安全的异步停机生命周期与更清晰的工程面试叙事。
- 所有自定义 `ResponseWriter` 包装中间件必须强制实现 `Unwrap() http.ResponseWriter` 并配备单元测试，防止 `ResponseController` 穿透失败。
