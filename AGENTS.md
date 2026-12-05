# AGENTS.md

- 后端位于 `backend/`（`github.com/nsxzhou/go-ai-gateway`），前端位于 `frontend/`。
- **按需查阅文档（禁止日常全量通读）**：新增/变更业务概念时查阅 [GLOSSARY.md](GLOSSARY.md)；涉及跨模块或难逆架构取舍时查阅 [docs/adr/](docs/adr/)。
- **需求对齐与防膨胀**：需求边界不清时先用 `/grill-with-docs` 澄清；单次任务 Spec 放在会话 Plan 或本地忽略目录 `specs/`（交付后不入 `docs/`）。可机械检查的约束优先沉淀到 `backend/cmd/gwlint`、`backend/internal/archcheck`、`frontend/eslint.config.js` 或测试，严禁写回散文细则。
- 修改后运行：`make vet`、`make test-race`（若 `.env` 指向未启动的本地 PG/Redis，改跑 `cd backend && env -u GATEWAY_TEST_POSTGRES_DSN -u GATEWAY_TEST_REDIS_ADDR go test -race -count=1 ./...`）、`make frontend-lint`、`make frontend-test`。
