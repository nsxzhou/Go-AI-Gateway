# AI Gateway

统一管理大语言模型访问凭证、配额准入、上游路由与消费核算的网关核心领域。

## Language

**Tenant**:
配额预算与消费账单的归属主体，持有一组共享的 **Quota** 池并可签发多个 **Virtual Key**。
_Avoid_: Account, Organization, User, Project

**Virtual Key**:
面向外部调用方的访问凭证，归属于单个 **Tenant**，定义了允许访问的 **Model** 白名单与可选速率上限。
_Avoid_: API Key, Token, Secret, App Key

**Quota**:
分配给 **Tenant** 的可用推理 Token 消耗预算边界，包含长期总配额（可空表示不限）、已用消耗及瞬时速率配额两个维度。
_Avoid_: Balance, Credit, Allowance, Limit

**Reservation**:
单次推理请求在进入上游前从 **Tenant** 的 **Quota** 中临时锁定的预期最大消耗额度，具备有限生命周期，未及时结算时自动失效释放（在准入协议与分布式状态中对应短期租约句柄 `Lease`）。
_Avoid_: Quota Lock, Hold, Pre-deduction

**Settlement**:
推理响应完成后依据实际消耗将 **Reservation** 核销并退还多扣 **Quota** 差额的终结动作（在准入协议中对应核销操作 `Commit`），同时产生一条 **Ledger Entry**。
_Avoid_: Reconciliation, Post-deduction, Finalize

**Model**:
调用方请求时指定的逻辑模型标识，通过一组 **Route** 关联到多个候选 **Channel**。
_Avoid_: LLM, Engine, Deployment

**Channel**:
指向单个外部模型提供方入口的上游接入配置，承载其独立凭证、协议能力与健康熔断状态。
_Avoid_: Provider, Upstream, Endpoint, Backend

**Route**:
将 **Model** 绑定至 **Channel** 的路由规则，承载优先级、权重以及上游实际模型映射名。
_Avoid_: Mapping, Binding, Rule

**Ledger Entry**:
记录单次 **Settlement** 结果、Token 细分用量、耗时与状态的不可变消费明细，关联所属 **Tenant**、**Virtual Key**、**Model** 与 **Channel**。
_Avoid_: Audit Log, Billing Record, Usage Log

**Admin User**:
登录管理控制台并操作控制面配置与审计查询的单一运维管理员身份，独立于数据面 **Tenant** 与 **Virtual Key** 体系之外。
_Avoid_: Operator, Superuser, Staff, Root

## Console Display Mapping（控制台中文展示名映射）

管理控制台面对日常运维人员，在不改变代码、API 契约与后端核心模型术语的前提下，将前端界面展示名映射为贴合 AI 网关（中转站）习惯的中文表达：

- **概览 / 渠道管理 (`Channel`) / 模型路由 (`Model` + `Route`)**：前端使用 **对外模型** 指代 **Model**，使用 **主用线路 / 备用线路** 与 **模型重定向** 表达 **Route** 的优先级与 `upstream_model` 映射；状态徽章统一使用中文（`正常`、`半开探测`、`已熔断`、`双协议`、`仅 Chat`、`仅 Responses`）。
- **租户配额 (`Tenant` + `Quota`) / 访问密钥 (`Virtual Key`)**：在前端界面中将 **Virtual Key** 展示为 **访问密钥**（避开“令牌”与推理消耗计量单位 Token 重名产生歧义；操作词使用 **新建密钥 / 停用 / 吊销**）。
- **调用日志 (`Ledger Entry`) / 在线测试 (`Playground`)**：前端使用 **调用日志** 与 **请求详情** 展示不可变的 **Ledger Entry** 消费结算记录，使用 **在线测试** 与 **参数与报文** 呈现数据面双协议流式联调工作区。
