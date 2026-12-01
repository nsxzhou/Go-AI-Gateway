# Note: 第 1 阶段 Schema 幂等衔接、`goose/v3` 并发与前端工具链踩坑

本备忘记录第 1 阶段（Step 1A + Step 1B）在 PostgreSQL 约束设计、Go 迁移运行器与前端工具链集成时踩中或预埋的底层细节，避免第 2–6 周演进时踩坑。

---

## 1. `tenants.total_quota_tokens IS NULL` 与 `used_quota_tokens` 幂等累加陷阱（衔接第 3 周）

- **无限总额度与零值盲区**：[00001_init.sql](../../backend/migrations/00001_init.sql) 约定 `tenants.total_quota_tokens` 为 `NULL` 时表示“不限长期总额度（仅受 `tpm_limit` 约束）”，而 `0` 表示明确授予零额度。第 3 周实现 `internal/admission` 与 Redis 快照预热时，**严禁**把 Go 指针 `*int64` 为 `nil` 隐式转成整数 `0` 写入 `gw:quota:{tenant_id}`，否则合法租户会被 Lua 判定为额度耗尽并返回 `429`。必须在 Redis 结构或 Lua 参数中显式区分“无长期上限”标记。
- **`used_quota_tokens` 绝不可拆事务累加**：`tenants.used_quota_tokens` 仅由第 3 周 `internal/ledger` 的异步 `Ledger Worker` 维护。写入 `ledger_entries` 时必须采用同一 PostgreSQL 事务内的 Writable CTE：
  ```sql
  WITH inserted AS (
      INSERT INTO ledger_entries (...) VALUES (...)
      ON CONFLICT (request_id) DO NOTHING
      RETURNING tenant_id, total_tokens
  )
  UPDATE tenants t
  SET used_quota_tokens = t.used_quota_tokens + agg.delta,
      updated_at = now()
  FROM (
      SELECT tenant_id, SUM(total_tokens) AS delta
      FROM inserted
      GROUP BY tenant_id
  ) agg
  WHERE t.id = agg.tenant_id;
  ```
  若将“插入账本”与“累加 `used_quota_tokens`”拆成两条独立语句而不依赖 `RETURNING`，重试批处理或重复 `request_id` 投递会造成已用额度被双倍扣除。

---

## 2. `goose/v3` 并发竞态、`Virtual Key` 软吊销与 `webui` `embed.FS` 陷阱

- **禁用 `goose` 包级全局函数**：[migrate.go](../../backend/internal/store/migrate.go) 显式使用 `goose.NewProvider(goose.DialectPostgres, db, migrations.FS)` 实例而非全局 `goose.SetBaseFS` + `goose.Up`。包级全局状态在并行测试与 `go test -race ./...` 下极易产生数据竞争。
- **`Virtual Key` 软吊销与可空外键保护历史账本**：`ledger_entries` 对 `tenants` 与 `virtual_keys` 采用 `ON DELETE RESTRICT` 外键，因此控制面 `DELETE /admin/v1/virtual-keys/:id` 必须执行 `status = 'revoked'` 软吊销而禁止物理 `DELETE`；同时 `ledger_entries.model_id` 与 `channel_id` 允许为 `NULL`，以承接 `403 model_not_allowed` 或 `503` 无可用渠道等路由前置失败流水。
- **单二进制 `embed.FS` 空目录编译失败风险**：在 `frontend/dist` 尚未构建时，若在 `backend/internal/webui` 直接写 `//go:embed dist`，会导致纯后端 `go test ./...` 因找不到非忽略文件而直接编译失败。第 6 周实现 `make build-single` 时，必须使用 `//go:build embed_webui` 与 `//go:build !embed_webui` 双文件隔离。

---

## 3. 前端 TypeScript 6.0 + `typescript-eslint` + Vite 8 工具链踩坑

- **TypeScript 版本上限约束**：虽然 `typescript@7.0` 已发布，但 [package.json](../../frontend/package.json) 所使用的 `typescript-eslint@8.74` 对等依赖明确要求 `typescript >=4.8.4 <6.1.0`，因此前端锁定 `typescript ~6.0.3`（升级 ESLint 工具链前切勿盲目升至 7.x）。
- **TypeScript 6.0 显式 `types` 声明要求**：TypeScript 6.0 默认不再隐式加载所有环境声明，Step 1B 实测触发 `TS2882`（无法识别 `import "./index.css"`）与 `TS2591`（`vite.config.ts` 中 `process` 未定义）。解决基线必须同时保留三处配置：
  1. [vite-env.d.ts](../../frontend/src/vite-env.d.ts) 中保留 `/// <reference types="vite/client" />`；
  2. [tsconfig.app.json](../../frontend/tsconfig.app.json) 中显式声明 `"types": ["vite/client"]`；
  3. [tsconfig.node.json](../../frontend/tsconfig.node.json) 中显式声明 `"types": ["node"]` 并安装开发依赖 `@types/node`。
