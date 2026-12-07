# AI Gateway

统一管理大语言模型访问凭证、配额准入、上游路由与消费核算的网关核心领域。

## Language

**Tenant**:
配额预算与消费归属主体，持有一组共享的 **Quota** 池并可签发多个 **Virtual Key**（仅在对照 OpenAI 请求字段 `user` 或 **Admin User** 时注意区分实体边界）。
_Avoid_: Account, Organization, Project

**Virtual Key**:
面向外部调用方的入站访问凭证，归属于单个 **Tenant**，定义了允许访问的 **Model** 白名单与可选瞬时速率上限；切勿与 **Channel** 持有的出站上游 `api_key` 或用量单位 `Token` 混淆。
_Avoid_: App Key

**Quota**:
分配给 **Tenant** 的长期推理 Token 消耗预算池（可不设上限），与用于瞬时节流的 `TPMLimit` / `RPMLimit` 速率上限相互正交。
_Avoid_: Balance, Credit, Allowance

**Reservation**:
单次推理请求进入上游前从 **Tenant** 的 **Quota** 中临时锁定的预期最大消耗额度，具备有限生命周期，未及时结算时自动失效释放（在准入协议与分布式状态中对应短期租约句柄 `Lease`）。
_Avoid_: Quota Lock, Pre-deduction

**Settlement**:
推理响应完成后依据实际消耗核销 **Reservation**、退还多扣 **Quota** 差额并产生一条 **Ledger Entry** 的终结动作（在准入协议中对应核销操作 `Commit`）。
_Avoid_: Reconciliation, Post-deduction

**Model**:
暴露给调用方的逻辑模型标识，通过一组 **Route** 关联到多个候选 **Channel**。
_Avoid_: Deployment

**Channel**:
指向单个外部模型提供方入口的上游接入配置，承载独立的出站 `api_key` 与健康熔断状态（路径术语可使用 `Endpoint`，上游映射字段保留 `UpstreamModel`）。

**Route**:
将 **Model** 绑定至 **Channel** 的调度规则，承载协议支持模式（`ProtocolMode`）、优先级、权重与可选 `UpstreamModel` 映射。

**Ledger Entry**:
记录单次 **Settlement** 结果、Token 细分用量、耗时与状态的不可变消费明细，关联所属 **Tenant**、**Virtual Key**、**Model** 与 **Channel**。
_Avoid_: Audit Log, Billing Record, Usage Log

**Admin User**:
登录管理控制台并操作控制面配置与审计查询的运维管理员身份，独立于数据面 **Tenant** 与 **Virtual Key** 体系之外。
_Avoid_: Operator, Superuser, Staff
