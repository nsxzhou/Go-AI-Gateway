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
