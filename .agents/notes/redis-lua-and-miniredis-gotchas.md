# Note: Redis Lua 脚本超时风险与 miniredis 冻结时钟盲区

本备忘记录 Redis Lua 分布式准入开发与测试中最容易踩中的两个陷阱。

---

## 1. 为什么 Lua 脚本内清扫过期租约必须硬编码上限 (`LIMIT 0 32`)

- **底层坑点**：Redis 默认 `lua-time-limit` 为 5 秒。在单线程模型下，Lua 执行超时后 Redis 会向客户端返回 `BUSY`；如果该脚本**尚未执行任何写命令**，运维可以通过 `SCRIPT KILL` 安全中断；但只要该脚本**已经执行过一次写操作**（例如 `DECRBY`、`HSET`、`ZREM`），Redis 为保证原子性将拒绝 `SCRIPT KILL`（直接报错 `UNKILLABLE`），极端情况下只能通过会丢数据的 `SHUTDOWN NOSAVE` 强杀重启。
- **强制措施**：
  - 将过期租约索引维护在按过期毫秒时间戳排序的 `ZSET`（`gw:leases:exp:{tenant_id}`）；
  - 每次 `Reserve` 调用 `ZRANGEBYSCORE key -inf now_ms LIMIT 0 32`，每趟严格最多清扫 32 条，将清扫成本均摊到每次准入请求中，把单次 Lua 执行稳稳锁在亚毫秒级；
  - 脚本内时间一律来自 `redis.call('TIME')`（返回 `{seconds, microseconds}`），绝不从 Go 进程侧传入宿主机毫秒时间，消除多节点时钟漂移造成的并发竞态。

---

## 2. `alicebob/miniredis` 单元测试的冻结时钟盲区

- **踩坑现象**：用纯 Go 内存模拟库 `alicebob/miniredis` 编写 `Reserve -> Expire` 单元测试时，调用 `time.Sleep(200 * time.Millisecond)` 等待短租约过期，结果 `redis.call('TIME')` 返回的时间完全没前进，测试一直失败或误以为过期清扫有 Bug。
- **真实原因**：`miniredis` 虽然实现了 Redis `TIME` 命令并修复了早期并行脚本竞态锁问题，但它的内部时钟默认是**冻结（Frozen）**的，不会跟随系统真实时钟 `time.Sleep` 自动推进。
- **正确测试写法**：
  1. 单元测试中必须显式调用 `m.SetTime(baseTime)` 初始化基准时间；推进虚拟时间时必须**调用 `m.SetTime(newTime)`**（可配合 `m.FastForward(delta)` 同步推进键 TTL，或启用 `m.ClockTTL()`），而**不能只调用 `m.FastForward`**（在 `miniredis/v2` 中 `FastForward` 只递减键 TTL，不会推进 `redis.call('TIME')` 返回的 `m.now`）；
  2. 由于 `miniredis` 与真实 Redis 7 在少数边缘命令和持久化/脚本缓存行为上仍有细节差异，`internal/admission` 除 `miniredis` 并发测试（配合 `go test -race`）外，**必须**额外保留一组基于 Docker 真实 Redis 7 的集成测试（通过 `GATEWAY_TEST_REDIS_ADDR` 环境变量控制跑通）。

---

## 3. Lua 整数令牌桶的截断丢令牌与 `2^53` 精度陷阱

- **常见误区**：Lua 内只做整数运算时，如果直接写 `added = math.floor((now_ms - last_refill_ms) * limit / 60000)` 并将 `last_refill_ms = now_ms`，在高并发下每隔 `5ms` 来一次请求且 `limit = 6000`（每毫秒 `0.1` 个 Token）时，每次 `added` 都是 `0`，但 `last_refill_ms` 被推进了，结果桶里的令牌会**永久丢失、永远无法回充**。
- **正确解法（余数 `rem` 累积 + `elapsed_ms` 夹紧）**：
  - 在 TPM / RPM 桶 Hash 中额外维护整数字段 `rem`（范围 `[0, 59999]`）：
    ```lua
    local elapsed_ms = math.min(60000, math.max(0, now_ms - last_refill_ms))
    local num = elapsed_ms * limit + rem
    local added = math.floor(num / 60000)
    local new_rem = num % 60000
    ```
  - 夹紧 `elapsed_ms <= 60000` 既可保证满 1 分钟已完全饱和，又能防止服务空闲多天后 `elapsed_ms * limit` 接近或超出 Lua 5.1 IEEE-754 双精度浮点的 `2^53`（约 `9e15`）精确整数边界。

---

## 4. `gw:quota` 防覆盖不变量与 `total_cap` / `active_reserved` 同步

- **严禁快照周期覆盖 Redis 余额**：`SnapshotStore` 每 `10s` 从 PostgreSQL 刷新的 `used_quota_tokens` 是**异步账本滞后读视图**，不能体现 Redis 里尚未 `Commit` 的在途 `Reservation` 和尚在 `ledgerCh` 中未落盘的消费。如果每次快照刷新都拿 `total - used` 覆盖 Redis `gw:quota:{tenant_id}`，会直接导致并发超发。
- **正确同步契约**：
  - `gw:quota:{tenant_id}` 维护 `remaining`、`total_cap`（`-1` 表示无限 `NULL`）与 `active_reserved`；
  - 仅当 Redis Key **不存在**时（如冷启动或 Redis 重启），由 `Reserve` Lua 按快照的 `max(0, total - used)` 执行一次原子懒初始化；
  - 仅当快照中的 `total_cap` 相对 Redis 已记录的 `total_cap` 发生变化时（管理员扩容/缩容或切换 `NULL <-> 有限额度`），才在 Lua 内按差额增量修正 `remaining`，或在从无限切到有限时按 `max(0, new_cap - snapshot_used - active_reserved)` 重建余额。

---

## 5. `{tenant_id}` Hash Tag 约束与过期租约不回补 TPM

- **全部准入 Key 共享 `{tenant_id}` Hash Tag**：即使单机 Redis 7 不强制 Slot 路由，也统一将单次 `Reserve`/`Commit` 触及的所有 Key（含 `gw:vkey_rl:{tenant_id}:{vkey_id}` 与 `gw:lease:{tenant_id}:{lease_id}`）绑定到 `{tenant_id}` Hash Tag，避免后续迁移至 Redis Cluster 时触发 `CROSSSLOT` 错误。
- **180s 过期租约清扫只退还 `gw:quota`，不退还 `gw:tpm`**：清扫发生在超过 `lease_ttl`（默认 `180s`）之后，早已跨越多个 1 分钟 TPM 周期；向当前分钟的 `gw:tpm` 回补 3 分钟前过期的预留额度会在瞬间凭空放大突发流量，因此过期清扫只应恢复长期总配额 `remaining` 与 `active_reserved`。
