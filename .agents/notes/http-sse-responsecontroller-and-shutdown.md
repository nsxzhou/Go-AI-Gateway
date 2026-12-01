# Note: HTTP / SSE ResponseController、Unwrap() 与分级优雅停机踩坑

本备忘记录 Go 标准库 `net/http` + Gin 在长连接 SSE 代理与滚动停机中的隐蔽陷阱，避免编码时按直觉写错。

---

## 1. 为什么不能在 `http.Server` 上配置短全局 `WriteTimeout`

- **常见误区**：以为只要在 SSE Handler 里调用 `http.NewResponseController(w).SetWriteDeadline(time.Time{})` 就能清除写超时。
- **真实机制**：`http.Server.WriteTimeout` 在服务端收到请求头（或读取完请求）瞬间就开始倒计时。如果请求在进入业务 SSE Handler 之前（例如在鉴权、Redis `Reserve` 或上游首字节等待超过阈值）就已经触发全局 `WriteTimeout`，后续进入 Handler 再调 `SetWriteDeadline(time.Time{})` 为时已晚，连接会被标准库强行关闭。
- **正确做法**：
  - `http.Server` 只配置 `ReadHeaderTimeout`（防慢速请求头攻击，如 `5s`）和连接空闲 `IdleTimeout`；
  - 普通非流式 REST / Admin 接口通过 Gin 路由级中间件（`context.WithTimeout` 或超时中间件）控制请求周期；
  - 流式路由进入前在 Handler 内部显式调用 `rc := http.NewResponseController(w)`，执行 `rc.SetWriteDeadline(time.Time{})` 并配合每次分片写入后的 `rc.Flush()`。

---

## 2. 自定义 `ResponseWriter` 包装器忘记实现 `Unwrap()` 的灾难

- **现象**：在 Gin 上挂载了自定义日志、状态码捕获或指标统计中间件后，SSE Handler 内调用 `rc.Flush()` 或 `rc.SetWriteDeadline(...)` 意外返回 `http.ErrNotSupported`，导致流式缓冲积压甚至超时中断。
- **原因**：`http.NewResponseController(w)` 从外到内逐层调用 `Unwrap() http.ResponseWriter` 寻找底层连接实现。虽然 Gin 自身的 `gin.ResponseWriter` 已经实现了 `Unwrap()`，但只要路径上**任意一个**自定义包装器结构漏掉该方法，递归解包链路就会在半路折断。
- **工程强制要求**：所有包装了 `http.ResponseWriter` 的中间件必须实现：
  ```go
  func (w *statusCaptureWriter) Unwrap() http.ResponseWriter {
      return w.ResponseWriter
  }
  ```
  并在 `internal/server` 中编写自动化单测：将请求穿过完整中间件链后断言 `http.NewResponseController(w).Flush()` 不返回 `http.ErrNotSupported`。

---

## 3. Recovery 中间件处理 `http.ErrAbortHandler` 与已写头流

- 标准库 `net/http` 约定，Handler 在写出部分响应体后遇到不可恢复错误时可能 panic `http.ErrAbortHandler` 来中止响应而不记录额外错误日志。自定义 Recovery 中间件不可将其当普通 500 吞掉或尝试回写 JSON 报错，应原样重抛或静默断开。
- 任何流式响应只要已触发写头（`c.Writer.Written()`），Recovery 捕获 panic 时严禁调用 `c.AbortWithStatus(500)`（不仅无效还会污染标准输出警告日志）。

---

## 4. 为什么不用 `signal.NotifyContext` 直接当 `http.Server.BaseContext`

- **常见误区**：直接把 `sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)` 绑到 `http.Server.BaseContext`。
- **隐患**：`SIGTERM` 到达的一微秒内，全服务器所有正在执行的请求 `r.Context()` 都会被瞬间取消——这意味着一个刚进来的管理员修改 `Channel` 或写账本的普通 PostgreSQL 事务会直接因 `context canceled` 半途回滚失败。
- **正确方案**：
  1. 用独立的 `drainCh := make(chan struct{})` 通过 `BaseContext` 注入到 `context.WithValue(ctx, drainKey{}, (<-chan struct{})(drainCh))`；
  2. `SIGTERM` 到达后，先置 `/readyz` 为 `503` 并等待 LB 摘除缓冲（应对 K8s Endpoints 摘除与信号并行的竞态窗口，默认 `3s`，测试可设为 `0`）；
  3. 再 `close(drainCh)`：**只有** SSE 流式 Handler 在其读取循环的 `select` 中监听 `<-drainCh`，感知后立刻向下游吐出收尾/终止帧并结算 `Commit` 退出；
  4. 普通短请求不受 `drainCh` 打断，随 `srv.Shutdown(graceCtx)` 在宽限期内自然执行完成；
  5. 同时启动端口错误接收通道容量必须为 `1`（`errCh := make(chan error, 1)`），防止监听失败或正常 `http.ErrServerClosed` 造成协程永久阻塞。

---

## 5. 第 2 阶段实踩陷阱：`httpClient.Do` 绝不能用随函数返回的 `WithTimeout` + `defer cancel()`

- **致命坑点**：在流式请求发起 `s.httpClient.Do` 前，如果写出：
  ```go
  doCtx, cancel := context.WithTimeout(reqCtx, firstByteTimeout)
  defer cancel()
  resp, err := s.httpClient.Do(req.Clone(doCtx))
  ```
  Go 标准库 `net/http` 会把 `doCtx` 的生命周期**绑定到整个 `resp.Body` 读取过程**。一旦 `doRequestWithPreByteTimeout` 返回响应头、触发 `defer cancel()`，`resp.Body` 会立刻被取消并报错 `context canceled`。
- **正确做法**（见 `backend/internal/relay/service.go`）：
  - 使用贯穿整条流式读写的 `streamCtx, cancelStream := context.WithCancel(reqCtx)`（直到 `streamUpstreamSSE` 结束才 `defer cancelStream()`）；
  - 仅用 `time.AfterFunc(firstByteTimeout, ...)` 配合 `headersDone atomic.Bool` 的 `CompareAndSwap(false, true)` 来限定响应头等待超时——响应头一旦到达并完成原子置位，`AfterFunc` 即使并发触发也绝不会误杀后续 `resp.Body`。

---

## 6. 延迟 SSE 写头、双模路由超时分流与 `drainCh` 首字节前后帧语义

- **延迟写 200 头与 `15s` 心跳起点（见 `ADR-0006`）**：上游返回 `HTTP 200` 后，网关**先等待第一条有效上游 SSE 事件**（自动忽略 `:` 注释心跳行与空行），在 `firstByteReady` 之后才写 `200 OK`、清除写截止时间、首次 `Flush()` 并启动 `15s` `: ping\n\n` 心跳。这样既确保能测出真实 TTFT，也为第 4 阶段首字节前故障转移保留完整窗口。
- **双模接口不能在 Gin 路由层统一挂 `NonStreamTimeoutMiddleware`**：`POST /v1/chat/completions` 与 `POST /v1/responses` 同时承接 `stream: false` 与 `stream: true`。因此仅对纯非流式路由（如 `GET /v1/models` 与后续 `/admin/v1/*`）在路由组挂 `NonStreamTimeoutMiddleware`；推理端点必须在解析请求体 `stream` 字段后再分流——非流式分支施加 `NonStreamTimeout`，流式分支走 `SetWriteDeadline(time.Time{})` + `FirstByteTimeout` / `UpstreamIdleTimeout`。
- **`drainCh` 触发时的明确报错语义**：
  - 尚未写出首字节时收到 `<-drainCh`：直接中止上游并返回 HTTP `503`（`code: "server_draining"`）；
  - 已写出首字节后收到 `<-drainCh`：立即向下游输出带内 `server_draining` 错误帧并 `Flush()`（Chat Completions 发送错误 JSON + `data: [DONE]`；Responses 发送 `event: error` + `event: response.failed`），**绝不伪造 `finish_reason: "stop"`** 误导客户端以为生成完整。

---

## 7. 阻塞式 SSE 读协程与 `sync.Pool` 归还先后铁律

- Go 的 `bufio.Reader.ReadString('\n')` 是同步阻塞调用，无法直接与 `<-drainCh`、`<-idleTimer.C`、`<-hbTicker.C` 放进同一个 `select`。
- `backend/internal/relay/sse.go` 采用单读协程 + 缓冲为 1 的结果通道，退出时严格执行四步顺序：
  1. `cancelUpstream()`；
  2. `_ = upstreamResp.Body.Close()`（强制唤醒阻塞中的 `ReadString`）；
  3. `<-readerDone`（等待读协程彻底退出）；
  4. **最后**才调用 `releaseBufioReader(br)` 归还 `sync.Pool`（并将超过 `64 KiB` 的 `bytes.Buffer` 直接丢弃以防大内存常驻）。
- 若未等待 `<-readerDone` 就提前把 `br` 归还池中，高并发下 `go test -race` 会立即报竞态，甚至造成跨租户缓冲区污染。
