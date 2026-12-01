# 子系统规范：Token 准入控制与异步账本

本规范定义 `internal/admission` 与 `internal/ledger` 的运行语义、Redis Lua 原子脚本契约、降级策略及 PostgreSQL 异步对账机制。术语定义见 [GLOSSARY.md](../../GLOSSARY.md)。

---

## 1. 三阶段准入控制 (`Reserve -> Commit -> Expire`)

由于大语言模型流式响应在请求发送前无法确知最终输出 Token 数量，系统在数据面入口实行**整数 Token 预扣 + 流后结算**机制，所有热路径原子操作均在单一 Redis Lua 脚本内完成。

```mermaid
stateDiagram-v2
    [*] --> Reserved: "Reserve(tenant, vkey, est_tokens)"
    Reserved --> Committed: "Commit(lease_id, actual_tokens)\n退还 max(0, reserved - actual)"
    Reserved --> Expired: "超过 lease_ttl (180s)\n由后续 Reserve 顺带清扫并全额退还"
    Committed --> LedgerQueued: "异步投递 Ledger Entry"
    Expired --> [*]: "配额释放完成"
    LedgerQueued --> [*]: "Worker 批量落盘 PostgreSQL"
```

### 1.1 预留额度估算规则
1. **输入估算**：在进入 `Reserve` 前根据请求消息文本、工具定义及 JSON 结构估算输入 Token 数 `est_input`（快速估算器，避免热路径重型分词阻塞）。
2. **输出上界**：
   - 若客户端传入 `max_tokens`、`max_completion_tokens`（Chat Completions）或 `max_output_tokens`（Responses），取其显式值作为 `max_output`；
   - 若客户端**省略**输出上限，统一回退到基础设施配置 `default_max_output_tokens`（默认 `4096`），严禁按模型上下文窗（如 128k）预扣导致突发并发枯竭。
3. **预留总量**：`reserved_tokens = est_input + max_output`。

### 1.2 `400` 与 `429` 语义严格区分
- **HTTP `400 Bad Request`**：当 `reserved_tokens` 超过该 `Tenant` 的配置总配额上限或单次请求最大允许上限（`max_single_request_tokens`）时直接拒绝，重试无意义。
- **HTTP `429 Too Many Requests`**：当请求本身合法，但 `Tenant` 瞬时 TPM 令牌桶不足、当前可用剩余总 `Quota` 低于 `reserved_tokens`，或 `Virtual Key` 单密钥速率受限时拒绝，并在响应头附带计算后的 `Retry-After`（秒）。

---

## 2. Redis Key 布局与 Lua 脚本不变量

### 2.1 核心 Key 设计
- `gw:quota:{tenant_id}` (Hash / String)：`Tenant` 当前剩余总配额余额（整数 Token）与总容量元数据。
- `gw:tpm:{tenant_id}` (Hash)：令牌桶状态（`tokens`、`last_refill_ms`、`rate_per_ms`、`capacity`）。
- `gw:vkey_rl:{vkey_id}` (Hash，可选)：单 `Virtual Key` 速率令牌桶或滑动计数。
- `gw:leases:exp:{tenant_id}` (ZSET)：按 `expire_at_ms` 排序的活跃 `Reservation` 索引（member 为 `lease_id`）。
- `gw:lease:{lease_id}` (Hash/String)：单笔 `Reservation` 明细（`tenant_id`、`reserved_tokens`、`expire_at_ms`）。

### 2.2 `Reserve` Lua 脚本执行步骤
1. **获取统一时钟**：调用 `redis.call('TIME')` 计算当前毫秒时间戳 `now_ms`，彻底消除多网关节点与宿主机时钟漂移。
2. **有界过期租约清扫**：从 `gw:leases:exp:{tenant_id}` 中查询 `score <= now_ms` 的记录，**单次严格限制 `LIMIT 0 32`**（最多 32 条）；将清扫出的过期租约全额退回 `gw:quota:{tenant_id}`，并移除 ZSET 与 `gw:lease:{lease_id}`。
   - **安全红线**：严禁无界遍历，确保单次 Lua 脚本执行保持亚毫秒级，避开 Redis 5 秒 `lua-time-limit` 触发 `UNKILLABLE` 风险（详见 [.agents/notes/redis-lua-and-miniredis-gotchas.md](../../.agents/notes/redis-lua-and-miniredis-gotchas.md)）。
3. **TPM 桶平滑填充与可选 `Virtual Key` 限流**：按 `(now_ms - last_refill_ms) * rate_per_ms` 增量填充至 `capacity` 上限。
4. **原子校验与扣减**：同时满足 `remaining_quota >= reserved_tokens`、`tpm_tokens >= reserved_tokens` 且 `Virtual Key` 限流放行时，扣减配额并写入有效期为 `lease_ttl = 180s` 的 `Reservation`，返回 `{ok: 1, lease_id, reserved_tokens}`；否则不修改任何配额并返回拒绝原因及估算 `retry_after_sec`。

### 2.3 `Commit` Lua 脚本执行步骤
- 推理完成或流式结束时调用 `Commit(lease_id, actual_total_tokens)`：
  1. 检索 `gw:lease:{lease_id}`；若已被清扫过期（例如超长请求超过 180s 后才结束），按幂等无操作处理并记录告警指标，不破坏当前余额一致性；
  2. 若租约仍有效，计算差额 `delta = reserved_tokens - actual_total_tokens`：
     - 若 `delta > 0`，将多预扣的 Token 退还给 `gw:quota:{tenant_id}` 与 `gw:tpm:{tenant_id}`（TPM 不超出 `capacity`）；
     - 若 `delta < 0`（极少数启发式低估情形），从 `gw:quota:{tenant_id}` 补扣差额（最低扣至 `0` 并在账本标记超额），确保账实趋近一致；
  3. 删除租约记录与 ZSET 成员。

---

## 3. 异常与故障降级语义

| 故障场景 | 系统降级行为 | 数据一致性保证 |
| :--- | :--- | :--- |
| **`Reserve` 时 Redis 不可达/超时** | 自动切换为 **Fail-Open + 单节点 `1/N` 本地令牌桶**（`N` 为配置集群实例数） | 防止 Redis 故障导致全站 API 不可用；本节点仍按 `1/N` 速率保护上游不雪崩；不写入假租约 |
| **本地降级期间请求结束** | 跳过 Redis `Commit`，直接投递 `Ledger Entry` | 异步账本照常落库，Redis 恢复后可通过管理面核对余额 |
| **`Reserve` 成功但 `Commit` 时 Redis 闪断** | 记录告警指标与日志，**不阻塞、不重试失败响应给客户端** | 已锁定的 `Reservation` 将在 `lease_ttl (180s)` 到期后由后续清扫自动释放；真实消费已入账本 |
| **客户端中途主动断开或服务 `drain` 中断** | 若处于取消前且已有部分输出，按已接收字节与估算输出执行 `Commit`；若未能结算则等租约自动 `Expire` | 最长 180s 内释放全部未消费预扣额度 |

---

## 4. 异步账本 (`internal/ledger`) 与配额同步

1. **有界异步队列**：数据面在响应终结（或首字节前彻底失败需记录错误审计时）通过非阻塞 `select` 将 `Ledger Entry` 投入有界通道 `ledgerCh`（默认容量 `4096`）。若队列极端打满，优先丢弃/降级并递增 `gateway_ledger_dropped_total` 指标，绝不反向阻塞 Goroutine 释放。
2. **事务内配额累计同步**：
   - `Ledger Worker` 批量落盘 `ledger_entries` 时通过 `INSERT ... ON CONFLICT (request_id) DO NOTHING RETURNING tenant_id, total_tokens` 获取本次实际新插入明细，并在**同一 PostgreSQL 事务内**幂等累加 `tenants.used_quota_tokens`（不额外引入定时扫表任务，也不在热路径阻塞写库）；
   - 当网关冷启动或 Redis 重启恢复时，可按 `total_quota_tokens - used_quota_tokens` 在 O(1) 时间内精准重建各 `Tenant` 的剩余配额。
3. **真实与估算标记**：当上游正常返回 `usage` 时 `usage_estimated = false`；当走完兜底估算分支时置 `usage_estimated = true`。
4. **优雅退出排空**：`ledger.Worker` 持有全局 `sync.WaitGroup`，在网关收到停机信号且 HTTP 连接排空后，关闭 `ledgerCh` 并等待 `ledgerWg.Wait()` 将内存队列中剩余 `Ledger Entry` 全部批量刷入 PostgreSQL。
