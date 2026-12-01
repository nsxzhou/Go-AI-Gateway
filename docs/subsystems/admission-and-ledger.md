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
- **HTTP `400 Bad Request`**：当 `reserved_tokens` 超过该 `Tenant` 的配置总配额上限（若非无限）、单次请求最大允许上限（`max_single_request_tokens`），或在配置了非零 `tpm_limit` 时超过单桶上限 `tpm_limit`（即使满桶也永远无法通过）时直接拒绝，重试无意义。
- **HTTP `429 Too Many Requests`**：当请求本身合法，但 `Tenant` 瞬时 TPM 令牌桶不足（`rate_limit_exceeded`）、当前可用剩余总 `Quota` 低于 `reserved_tokens`（`quota_exceeded`），或 `Virtual Key` 单密钥速率受限（`rate_limit_exceeded`）时拒绝，并在响应头附带计算后的整数 `Retry-After`（秒，最小 `1` 秒）：
  - **TPM / RPM 速率不足**：分别按 `ceil((reserved_tokens - available_tpm) * 60 / tpm_limit)` 与 `ceil(60 / rpm_limit)` 计算；
  - **长期总配额不足**：若存在未结算在途租约，按最早过期租约时间戳计算 `ceil((earliest_exp_ms - now_ms) / 1000)`（夹紧至 `[1, lease_ttl_sec]`）；若无在途租约则返回固定兜底 `60` 秒。
- **零值速率语义**：`tpm_limit == 0` 与 `rpm_limit == 0` 均表示不限速率（跳过对应令牌桶检查）。

---

## 2. Redis Key 布局与 Lua 脚本不变量

### 2.1 核心 Key 设计（统一 `{tenant_id}` Hash Tag）
为兼顾单机 Redis 7 与 Redis Cluster 多键原子脚本执行，单个请求涉及的所有 Key 强制共享 `{tenant_id}` Hash Tag：
- `gw:quota:{tenant_id}` (Hash)：存储 `remaining`（当前剩余总配额整数 Token）、`total_cap`（配置总配额上限，`-1` 表示 `NULL` 无限）与 `active_reserved`（当前在途已锁定未结算的预留总额）。
- `gw:tpm:{tenant_id}` (Hash)：整数余数令牌桶状态（`tokens`、`last_refill_ms`、`rem`）。
- `gw:vkey_rl:{tenant_id}:{vkey_id}` (Hash，可选)：单 `Virtual Key` 请求速率（RPM）整数余数令牌桶状态（`tokens`、`last_refill_ms`、`rem`）。
- `gw:leases:exp:{tenant_id}` (ZSET)：按 `expire_at_ms` 排序的活跃 `Reservation` 索引（member 为独立随机 UUID `lease_id`）。
- `gw:lease:{tenant_id}:{lease_id}` (Hash)：单笔 `Reservation` 明细（`reserved_tokens`、`expire_at_ms`）。

### 2.2 `Reserve` Lua 脚本执行步骤
1. **获取统一时钟**：调用 `redis.call('TIME')` 计算当前毫秒时间戳 `now_ms`，彻底消除多网关节点与宿主机时钟漂移。
2. **有界过期租约清扫**：从 `gw:leases:exp:{tenant_id}` 中查询 `score <= now_ms` 的记录，**单次严格限制 `LIMIT 0 32`**（最多 32 条）；将清扫出的过期租约全额退回 `gw:quota:{tenant_id}`（若存在，增加 `remaining` 并扣减 `active_reserved`；**不回补**至已跨多个周期的当前分钟 `gw:tpm:{tenant_id}`），并移除 ZSET 与 `gw:lease:{tenant_id}:{lease_id}`。
   - **安全红线**：严禁无界遍历，确保单次 Lua 脚本执行保持亚毫秒级，避开 Redis 5 秒 `lua-time-limit` 触发 `UNKILLABLE` 风险（详见 [.agents/notes/redis-lua-and-miniredis-gotchas.md](../../.agents/notes/redis-lua-and-miniredis-gotchas.md)）。
3. **冷缺失懒初始化与 `total_cap` 同步**：仅当 `gw:quota:{tenant_id}` 不存在时，才使用内存快照计算的 `max(0, total - used)` 初始化 `remaining`；正常请求期间绝不用滞后的 PG `used_quota_tokens` 覆盖 Redis 在途实时余额。仅当管理员调整了 `total_quota_tokens` 导致快照 `total_cap` 与 Redis 已存 `total_cap` 不一致时，按差额增量调整或结合 `active_reserved` 重算（含 `NULL` 无限与有限额度互切）。
4. **TPM 桶与可选 `Virtual Key` RPM 桶整数余数回充**：将 `elapsed_ms` 夹紧在 `[0, 60000]` 避免溢出，按 `num = elapsed_ms * limit + rem`、`added = floor(num / 60000)`、`rem = num % 60000` 进行纯整数回充，上限不超过 `capacity`。
5. **原子校验与扣减**：同时满足 `remaining_quota >= reserved_tokens`（有限配额时）、`tpm_tokens >= reserved_tokens`（`tpm_limit > 0` 时）且 `Virtual Key` RPM 放行（`rpm_limit > 0` 时）时，扣减配额与速率桶（RPM 仅 `Reserve` 扣 `1` 次，`Commit` 不退），并写入有效期为 `lease_ttl = 180s` 的 `Reservation`（独立 UUID `lease_id`，避免复用客户端 `X-Request-Id` 碰撞），返回 `{ok: 1, lease_id, reserved_tokens}`；否则不扣减任何配额并返回拒绝原因及计算后的 `retry_after_sec`。

### 2.3 `Commit` Lua 脚本执行步骤
- 推理完成、流式结束或首字节前失败/取消时调用 `Commit(lease_id, tenant_id, actual_total_tokens)`：
  1. 检索 `gw:lease:{tenant_id}:{lease_id}`；若已被清扫过期（例如超长请求超过 180s 后才结束）或为本地降级伪租约，按幂等无操作处理并记录告警指标，不破坏当前余额一致性；
  2. 若租约仍有效，计算差额 `delta = reserved_tokens - actual_total_tokens`，并从 `gw:quota:{tenant_id}.active_reserved` 扣减 `reserved_tokens`：
     - 若 `delta > 0`（含首字节前失败 `actual_total_tokens = 0`），将多预扣的 Token 退还给 `gw:quota:{tenant_id}.remaining`（若有限额）与 `gw:tpm:{tenant_id}`（不超过 `capacity`）；
     - 若 `delta < 0`（极少数启发式低估情形），从 `gw:quota:{tenant_id}.remaining`（若有限额）与 `gw:tpm:{tenant_id}` 补扣差额（均夹紧最低至 `0`），确保账实趋近一致；
  3. 删除租约记录与 ZSET 成员。

---

## 3. 异常与故障降级语义

| 故障场景 | 系统降级行为 | 数据一致性保证 |
| :--- | :--- | :--- |
| **`Reserve` 时 Redis 不可达/超时** | 单次准入施加短 `redis_timeout`（默认 `150ms`）并触发短冷却退避窗口（默认 `3s`），自动切换为 **Fail-Open + 单节点 `1/N` 本地令牌桶**（`N` 为配置集群实例数；突发容量按 `min(TPMLimit, max(TPMLimit/N, MaxSingleRequestTokens))` 保底，确保高 `N` 下默认 `4096` 预留不被误杀） | 防止 Redis 故障导致全站 API 延迟雪崩；本节点仍按 `1/N` 速率保护上游；不写入假租约 |
| **本地降级期间请求结束** | 跳过 Redis `Commit`，直接投递 `Ledger Entry` | 异步账本照常落库，Redis 恢复或重建后可从 PG 核对恢复 |
| **`Reserve` 成功但 `Commit` 时 Redis 闪断** | 使用独立短超时上下文执行，失败仅记录告警指标与日志，**不阻塞、不重试失败响应给客户端** | 已锁定的 `Reservation` 将在 `lease_ttl (180s)` 到期后由后续清扫自动释放；真实消费已入账本 |
| **客户端中途主动断开或服务 `drain` 中断** | 若已写出首字节则按已接收字节与估算输出执行 `Commit`；若首字节前取消则以 `actual = 0` 执行 `Commit` 退还全部预留并写入 `http_status = 499` 的审计 `Ledger Entry` | 最长 180s 内释放全部未消费预扣额度，审计全链路闭环 |

---

## 4. 异步账本 (`internal/ledger`) 与配额同步

1. **有界异步队列**：数据面在响应终结（或首字节前彻底失败需记录错误审计时）通过非阻塞 `select` 将 `Ledger Entry` 投入有界通道 `ledgerCh`（默认容量 `4096`）。若队列极端打满，优先丢弃/降级并递增 `gateway_ledger_dropped_total` 指标，绝不反向阻塞 Goroutine 释放。
2. **事务内配额累计同步**：
   - `Ledger Worker` 批量落盘 `ledger_entries` 时通过 `INSERT ... ON CONFLICT (request_id) DO NOTHING RETURNING tenant_id, total_tokens` 获取本次实际新插入明细，并在**同一 PostgreSQL 事务内**幂等累加 `tenants.used_quota_tokens`（不额外引入定时扫表任务，也不在热路径阻塞写库）；
   - 当网关冷启动或 Redis 重启恢复时，可按 `total_quota_tokens - used_quota_tokens` 在 O(1) 时间内精准重建各 `Tenant` 的剩余配额。
3. **真实与估算标记**：当上游正常返回 `usage` 时 `usage_estimated = false`；当走完兜底估算分支时置 `usage_estimated = true`。
4. **优雅退出排空**：`ledger.Worker` 持有全局 `sync.WaitGroup`，在网关收到停机信号且 HTTP 连接排空后，关闭 `ledgerCh` 并等待 `ledgerWg.Wait()` 将内存队列中剩余 `Ledger Entry` 全部批量刷入 PostgreSQL。
