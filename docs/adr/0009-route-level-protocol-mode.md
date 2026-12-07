---
status: accepted
---
# 0009. 将 ProtocolMode 从 Channel 下沉至 Route

协议支持模式（`ProtocolMode`：`dual`、`chat_completions_only`、`responses_only`）从上游 `Channel` 迁移至模型与渠道之间的绑定线路 `Route`。同一上游入口下不同模型支持的接口格式往往并不一致（例如聚合渠道或服务商同时提供双协议新模型与仅支持 Chat Completions 的模型），而同一对外逻辑 `Model` 在不同渠道上也可能需要不同的原生直通或降级策略，因此协议能力属于具体 `(Model, Channel)` 线路而非入口或逻辑模型全局属性。

## Considered Options
- **保留在 `Channel` 上**：迫使管理员为同一上游服务商创建多个重复渠道，且无法支持从单渠道拉取模型后按模型粒度配置协议。
- **挂在全局 `Model` 上**：无法表达同一对外 `Model` 绑定的主备渠道分别支持 `dual` 与 `chat_completions_only` 的混合路由场景。
- **`Channel` 保留默认协议、`Route` 可选覆盖**：在通道层仍留有易混淆的协议字段与标签，且新建渠道前往往尚未确认各模型支持的实际格式。
- **彻底下沉至 `Route`（采用）**：`Channel` 专注地址与出站凭证，`Route` 明确声明该渠道下该模型的协议支持模式。

## Consequences
- 数据库迁移 `00002_route_protocol_mode.sql` 会将存量 `routes` 的 `protocol_mode` 从关联 `channel` 回填继承后移除 `channels.protocol_mode`。
- 控制台「渠道管理」不再配置协议模式，改在「导入上游模型」与「模型路由」绑定/编辑线路时按模型线路设置。
