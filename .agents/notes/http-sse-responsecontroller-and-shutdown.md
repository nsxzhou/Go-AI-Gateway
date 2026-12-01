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
