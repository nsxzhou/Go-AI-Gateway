# Go-AI-Gateway

无状态多租户 OpenAI 兼容 AI 网关（`backend/`：Go + Gin + Redis Lua + PostgreSQL）与全栈管理控制台（`frontend/`：React + TypeScript + Vite）。

## 本地启动与验证

```bash
cp .env.example .env
make infra-up && make migrate-up
make vet && make test-race
make frontend-install && make frontend-lint && make frontend-test
make build-single
```

## 目录与文档约定

- `backend/` — 数据面网关与控制面后端（`cmd/gwlint` 与 `internal/archcheck` 负责静态规则与架构契约守护）
- `frontend/` — 管理控制台前端（`eslint.config.js` 与 `src/lib/domainCopy.ts` 锁定接口与展示映射边界）
- `deploy/` — 容器编排与 Nginx SSE 反代配置
- [bench/README.md](bench/README.md) — 同机配额对照压测指南
- [GLOSSARY.md](GLOSSARY.md) — 领域术语与禁用词（与 `gwlint` 双向校验同步）
- [docs/adr/](docs/adr/) — 重大且难逆的架构决策记录（ADR）
- [AGENTS.md](AGENTS.md) — AI 协作入口与验证命令
