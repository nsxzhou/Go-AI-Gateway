---
status: accepted
---
# 0004. 采用 Redis Lua 整数 Token 有界清扫准入与异步 PostgreSQL 账本

数据面热路径采用单一 Redis Lua 脚本完成整数 Token 三阶段准入（`Reserve -> Commit -> Expire`）与有界过期租约清扫，并将 **Ledger Entry** 持久化与配额累加剥离至异步 PostgreSQL 账本 Worker。

## Considered Options
- **请求热路径同步读写 PostgreSQL 扣额**：将数据库磁盘锁竞争直接暴露给高并发流式热路径，严重恶化 P99 延迟。
- **在 Lua 内处理多币种计费或无界清扫过期租约**：前者耦合多余计费逻辑，后者可能阻塞 Redis 单线程；有界异步模型兼顾亚毫秒热路径与故障兜底。

## Consequences
- 缺省输出上限时按受控估算上限预留并事后 `Commit` 多退少补；当 Redis 不可用时按受控策略 Fail-Open 并以本地限流兜底，短窗口内的微小误差完整落盘于异步账本。
