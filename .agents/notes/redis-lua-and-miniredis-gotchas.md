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
  1. 单元测试中必须显式调用 `m.SetTime(baseTime)` 初始化基准时间，并在断言过期回收前调用 `m.FastForward(181 * time.Second)` 快进 `miniredis` 内部时钟；
  2. 由于 `miniredis` 与真实 Redis 7 在少数边缘命令和持久化/脚本缓存行为上仍有细节差异，`internal/admission` 除 `miniredis` 并发测试（配合 `go test -race`）外，**必须**额外保留一组基于 Docker 真实 Redis 7 的集成测试（可用 build tag 或环境变量控制跑通）。
