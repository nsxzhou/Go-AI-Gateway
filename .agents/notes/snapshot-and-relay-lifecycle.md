# Note: 只读配置快照、启动容错边界与无环包桥接

本备忘记录第 2 阶段引入只读 PostgreSQL 快照、`cmd/gateway` 启动策略与包解耦时锁定的关键决策。

---

## 1. 启动容错策略：PostgreSQL Fail-Fast vs Redis 离线降级

- **PostgreSQL 首次加载必须 Fail-Fast（见 `backend/cmd/gateway/main.go`）**：网关启动时若无法连接 PostgreSQL 或首次 `SnapshotStore.Reload` 失败，进程直接报错退出，避免网关带着空 `Tenant`/`Virtual Key`/`Route` 快照监听端口并全量拒绝合法流量。
- **Redis 启动离线允许启动**：Redis 在数据面定位为“分布式令牌桶与就绪探测依赖”，极端宕机时数据面仍有降级能力。因此启动时若 `redisClient.Ping` 失败，仅打印 `WARN` 日志继续启动，由 `/readyz` 返回 `503`（`reason: "redis_unavailable"`）阻止 LB 切入新流量，同时保持 `/healthz` 返回 `200`。

---

## 2. `Channel` 密钥加载时一次性解密与日志防泄漏

- **一次性解密而非热路径反复 AES-GCM**：`BuildRoutingSnapshot` 在构建或后台刷新（默认 `10s`）只读 `RoutingSnapshot` 时，用 `ChannelKeyCipher` 将启用渠道的 `EncryptedAPIKey` 一次性解密到内存只读结构体 `ResolvedChannel` 的未导出字段 `apiKey` 中。
- **禁用渠道跳过解密**：`ch.Enabled == false` 的渠道在构建快照时跳过解密，防止管理员禁用某个历史旧密钥或轮换异常的渠道后仍导致网关冷启动失败。
- **防误打日志防线**：`ResolvedChannel` 显式实现 `slog.LogValuer` 与 `String()` 掩码输出，严禁明文上游 Key 进入结构化日志或调试输出。

---

## 3. 无环依赖边界与第 3/4 阶段演进挂点

- 为严守 [architecture.md](../../docs/architecture.md) 中的包依赖单向性，`internal/relay` 与 `internal/server` **不直接导入 `internal/store`、PG 或 Redis 驱动**。
- `cmd/gateway/resolver.go` 通过 `snapshotRouteResolver` 将 `*store.SnapshotStore` 适配为 `relay.RouteResolver` 窄接口；第 2 阶段采用 `targets[0]` 单次尝试 + `IsRetryableUpstreamStatus` 分类边界，第 3 阶段只需替换 `NoopAdmissionController`/`NoopLedgerRecorder` 并接通停机 `close(ledgerCh)` + `ledgerWg.Wait()`，第 4 阶段在同一接口下插入加权路由、首字节前退避切流与三态熔断器即可，无需推翻第 2 阶段核心流控代码。
