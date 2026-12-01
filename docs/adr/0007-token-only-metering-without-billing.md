---
status: accepted
---
# 0007. 非商业化纯审计计量（移除美元定价与计费字段）

我们决定将本项目的计量体系收敛为**非商业化纯 Token 与请求审计模型**：彻底移除 `Model` 单价（`input_price_per_1m`/`output_price_per_1m`）、`Route` 价格倍率（`price_multiplier`）与 `Ledger Entry` 金额字段（`cost_usd`），仅保留精确的请求元数据、Token 细分用量（`input_tokens`/`output_tokens`/`total_tokens`/`usage_estimated`）、路由目标（`upstream_model`/`stream`）、延迟指标（`ttft_ms`/`duration_ms`）与错误状态。同时调整 [ADR-0004](0004-redis-lua-bounded-sweep-and-async-ledger.md) 中原提及的“动态定价核算”范围，后续 `Ledger Worker` 只负责流水落盘与在同事务内累加 `tenants.used_quota_tokens`。

## Considered Options
- **保留商业平台式多维定价与微美元/小数金额核算**：需要持续维护每模型的输入/输出/缓存命中价目表、渠道折扣倍率及微美元定点数换算，并在控制台与账本中渲染多字段计费逻辑；但本项目定位于自用/基建级 AI 网关而非对外计费 SaaS，引入商业计费表结构属于纯粹冗余复杂度。
- **彻底剥离金额定价字段，专注 Token 配额与可观测审计明细**（采用）：大幅简化 `models`、`routes` 与 `ledger_entries` 表结构及前后端接口模型，保留完整排障与性能分析所需的明细字段，聚焦网关高并发准入、双协议适配与熔断等核心工程能力。

## Consequences
- 控制面模型/路由配置更轻量，异步账本无需维护价格版本号或汇率换算逻辑。
- [GLOSSARY.md](../../GLOSSARY.md)、[data-model-and-api.md](../subsystems/data-model-and-api.md) 与 [admission-and-ledger.md](../subsystems/admission-and-ledger.md) 统一去除价格字段；若未来确有对外商业化计费需求，可通过增量数据库迁移回补价格表而不影响现有主键与流水结构。
