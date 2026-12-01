# Note: OpenAI 双协议转换、usage 缺失与预留估算陷阱

本备忘记录 `/v1/chat/completions` 与 `/v1/responses` 双协议适配与 Token 精确计量时的实战细节。

---

## 1. 流式 Chat Completions 遗漏 `stream_options.include_usage` 陷阱

- **问题现象**：OpenAI 及多数兼容厂商在 `POST /v1/chat/completions` 开启 `"stream": true` 时，默认**不会**在末尾块返回 `usage`（只发 `finish_reason` 与 `[DONE]`），除非请求体显式包含：
  ```json
  "stream_options": {"include_usage": true}
  ```
- **网关处理策略**：
  1. 转发流式 Chat Completions 请求至上游前，若请求体未设置或未开启 `stream_options.include_usage`，由网关自动补全为 `true`；
  2. 记录客户端原始请求是否原本就请求了 `include_usage`——无论客户端是否需要，网关旁路累加器（Accumulator）都会截取最后携带 `usage` 的统计分片用于 `Settlement`；若客户端未要求且需保持绝对一致，可按兼容策略透传或裁剪末片，默认允许透传包含 `usage` 的标准兼容分片；
  3. 极少数老旧第三方兼容接口即便传入 `include_usage: true` 仍不返回 `usage`：此时网关必须在流结束时回退至文本长度启发式 Token 估算，并在异步 `Ledger Entry` 中把 `usage_estimated` 置为 `true`（切忌假装这是上游准确计量）。

---

## 2. `/v1/responses` 转 `Chat Completions` 的流式事件语义对齐

当客户端访问新版 `POST /v1/responses` 而选中的健康 `Channel` 仅支持 `chat_completions_only` 时，适配器需按正确顺序产出 Responses 语义事件，避免 SDK 流式解析器报错：
1. **建立流状态机**：首次收到上游响应头或首个有效 chunk 时，先发出 `event: response.created` 与 `event: response.in_progress`；
2. **输出项生命周期**：首次收到文本增量前补发 `event: response.output_item.added`（`type: "message"`）与 `event: response.content_part.added`；工具调用增量前补发 `type: "function_call"` 对应添加事件；
3. **增量映射**：文本分片映射到 `event: response.output_text.delta`，工具参数分片映射到 `event: response.function_call_arguments.delta`；
4. **正常收尾与异常报错**：
   - 上游正常结束时依次关闭 part/item，最终发射 `event: response.completed`，并将 `prompt_tokens`/`completion_tokens` 映射为 Responses 规范的 `usage.input_tokens` / `usage.output_tokens` / `usage.total_tokens`；
   - 首字节后上游中断时发射 `event: error` 与 `event: response.failed`，**不得**输出 Chat Completions 风格的 `data: [DONE]` 混淆客户端。

---

## 3. 缺省 `max_tokens` 时的预留上界坑

- 绝大多数聊天客户端调用时根本不传 `max_tokens`（或 `max_output_tokens`）。如果 `Reserve` 按模型上下文窗口上限（例如 `128000`）预扣，一个余额 20 万 Token 的租户在并发 2 个请求时就会直接被误杀 `429`。
- 因此必须坚持在 `Reserve` 前回退到配置的 `default_max_output_tokens = 4096`，既能防止小额账户被恶意单请求穿仓，又不会卡死正常多并发。

---

## 4. 不对称跨协议适配方向、混合直通与 `BaseURL` 拼接规范

- **“双向适配”的精确边界（第 2 阶段对齐结论）**：第 2 阶段仅支持同协议直通与 `POST /v1/responses` → `chat_completions_only` 渠道的**请求去程 + 响应/SSE 回程双向翻译**；`domain.Channel.CanServeEndpoint` 明确禁止 `/v1/chat/completions` 路由到 `responses_only` 渠道。
- **同协议混合直通（`ADR-0006`）**：同协议直通采用 `map[string]json.RawMessage` 仅校验/改写关键控制字段（替换 `model` 为 `route.upstream_model`、校验 `previous_response_id`/`store`、流式 Chat Completions 注入 `stream_options.include_usage: true`），完整保留 `reasoning_effort`、`seed`、`metadata`、`service_tier` 等扩展字段，避免强类型结构体静默吞参。
- **`BaseURL` 尾部 `/v1` 兼容**：不同兼容提供方习惯配置 `https://api.openai.com/v1` 或 `http://127.0.0.1:18089`（不带 `/v1`）。`buildUpstreamURL` 统一按 `strings.HasSuffix(trimmed, "/v1")` 决定是否剥离目标端点前缀 `/v1`，避免拼出 `/v1/v1/chat/completions`。

---

## 5. Responses → Chat Completions 降级翻译细节

- **严格拒绝无法映射的托管能力**：当 `/v1/responses` 降级到 `chat_completions_only` 渠道时，遇到非函数型内置托管工具（`web_search*`、`file_search`、`code_interpreter`、`computer_use`、`mcp` 等）或服务端状态引用项（`item_reference`），网关直接返回 HTTP `400`（`unsupported_tool_type` / `invalid_request`），不静默吞掉工具定义；而历史消息中客户端回传的 `reasoning` 回显项安全跳过。
- **多轮工具调用折叠与文本规范化**：`input` 中连续出现的多个 `function_call` 项会自动合并进同一条 `assistant` 消息的 `tool_calls` 数组中；纯文本数组（`input_text`/`output_text`）自动折叠为字符串以兼容第三方 Chat Completions 实现，含 `input_image` 时保留多模态数组。
- **状态机序列号与非流式兜底**：流式 `responsesStreamTranslator` 为每个事件递增生成 `sequence_number` 与 `type` 字段以兼容官方 SDK 解析器；非流式分支同样通过 `TranslateChatResponseToResponses` 合成为完整 `object: "response"` JSON（`length` 截断映射为 `status: "incomplete"`），缺失 `usage` 时统一触发启发式估算并置 `usage_estimated = true`。
- **客户端 `include_usage` 末片策略**：第 2 阶段确认默认**透传**上游返回的 `usage` 末片给客户端（同时旁路提取用于计量），不再额外剥离末片。
