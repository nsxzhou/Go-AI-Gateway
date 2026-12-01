# Note: `1/N` 本地降级容量陷阱与异步账本落盘细节

本备忘记录第 3 阶段（`internal/admission` 故障降级与 `internal/ledger` 异步对账）中容易按直觉写错的工程边界。

---

## 1. Redis 降级不能阻塞热路径：短超时、冷却窗口与 `1/N` 突发容量保底

- **延迟雪崩陷阱**：若 Redis 宕机时每次 `Reserve` 都等待 `go-redis` 默认数秒级的拨号/读写超时再降级，网关 P99 会瞬间恶化到超时阈值。
  - **强制措施**：对单次准入 Redis 调用施加独立短超时（`admission.redis_timeout`，默认 `150ms`），一旦发生连接/超时错误即开启短暂冷却退避窗口（`admission.fallback_cooldown`，默认 `3s`），冷却期内直接走本地降级，到期后放行探测恢复。
- **高 `N` 下默认 `4096` 预留误杀陷阱**：假设租户 `TPMLimit = 10000`、集群节点数 `ClusterNodes = 4`，按 `1/N` 切分后单节点速率为 `2500` tokens/min。若直接将本地令牌桶 `capacity` 也锁定为 `2500`，则所有缺省 `max_tokens`（自动回退到 `default_max_output_tokens = 4096`）的正常请求在降级期间会 100% 被本地拦截为 `429`。
  - **正确做法**：本地桶仍严格按 `max(1, TPMLimit / N)` 速率恢复，但突发容量按 `min(TPMLimit, max(max(1, TPMLimit / N), max_single_request_tokens))` 保底，既允许单次合法请求在降级态下顺利通过，又将持续吞吐牢牢限制在 `1/N`。

---

## 2. 独立随机 `lease_id` vs `ledger_entries.request_id` 幂等键分离

- **踩坑场景**：网关支持透传调用方传入的 `X-Request-Id` 作为 `RequestID`，同时 PostgreSQL `ledger_entries.request_id` 设有 `UNIQUE` 约束并使用 `ON CONFLICT (request_id) DO NOTHING`。
- **隐患**：如果 Redis `Reservation` 也直接拿客户端可重复传入的 `RequestID` 作为 `lease_id`，当调用方用相同 `X-Request-Id` 并发发起两次请求时，第二笔请求会覆盖或错乱释放第一笔请求的 Redis `Reservation`。
- **正确边界**：`admission.Reserve` 每次必须由网关服务端独立生成随机 UUID 作为 `lease_id`；`ledger_entries.request_id` 则保留 HTTP `RequestID` 用于数据库写入幂等。

---

## 3. `LedgerRecorder.Record` 严禁因请求 `r.Context()` 取消而丢弃记录

- **现象**：客户端在首字节后主动断开或触发 `drain` 退流时，HTTP 请求的 `r.Context()` 往往已经处于 `Canceled` 状态。若 `Record(ctx, entry)` 的 `select` 分支监听了 `<-ctx.Done()`，会导致刚完成 `Commit` 结算的真实 Token 消费在最后一步丢失账本记录。
- **强制措施**：`Record` 内部仅执行非阻塞 `select { case w.ch <- entry: ... default: dropped++ }`（配合防关闭竞态的只读保护），绝不因传入 `ctx` 已取消而放弃入队。

---

## 4. 单事务 CTE 批量累加与 Stage 5 停机受控排空

- **零额外扫表同步**：`Ledger Worker` 在单条 PostgreSQL CTE 内组合 `INSERT INTO ledger_entries ... SELECT * FROM UNNEST(...) ON CONFLICT (request_id) DO NOTHING RETURNING tenant_id, total_tokens` 与 `UPDATE tenants SET used_quota_tokens = used_quota_tokens + agg.delta`，在同一个数据库事务里完成流水落盘与 `Tenant` 已用配额累加。
- **批处理故障隔离与停机超时**：遇到瞬时数据库抖动先执行短暂重试；若极端情况下遇到单行永久性约束错误（避免污染整批上百条合法记录），退化为逐条写入隔离坏行。停机第 5 阶段执行 `close(ledgerCh)` 后，必须以 `ShutdownTimeout` 约束 `ledgerWg.Wait()`，既保障正常停机零丢单，也防止数据库不可达时进程无限挂死。
