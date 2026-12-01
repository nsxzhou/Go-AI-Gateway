# Note: OTel GenAI 规范版本锁定与凭证安全细节

本备忘记录可观测性指标命名精度与双层密钥加解密的关键细节。

---

## 1. OpenTelemetry `semantic-conventions-genai` 命名与单位陷阱

- **易犯错误**：调研资料中常口头简称“采集 TTFT 和 ITL 毫秒指标”，若编码时随意自造指标名（如 `gateway_ttft_ms`）或以毫秒（`ms`）上报标准名，会导致与 Prometheus/OTel 生态看板不兼容。
- **精确规范**：
  - 首字延迟：`gen_ai.server.time_to_first_token`（Histogram，单位 **秒 `s`**）
  - 每输出 Token 间隔延迟：`gen_ai.server.time_per_output_token`（Histogram，单位 **秒 `s`**）
  - Token 用量：`gen_ai.client.token.usage`（Histogram，单位 `token`，标签 `gen_ai.token.type` 为 `input`/`output`）
  - 端到端操作时长：`gen_ai.client.operation.duration`（Histogram，单位 **秒 `s`**）
- 由于 OpenTelemetry GenAI 语义规范仍在持续演进（Development 阶段），项目 `backend/go.mod` 与 `internal/telemetry` 必须显式锁定依赖包版本号（如 `semconv/v1.37.0/genaiconv`），并在注释中注明所对齐的规范版本。
- 注意：`prometheus.WithoutUnits()` 自 OTel Go `v1.38.0` 起已废弃；具体 Prometheus Exporter 单位后缀策略、Histogram 桶边界、ITL 口径与 `TelemetryConfig` 开关详见 [phase6-telemetry-benchmark-and-deploy.md](phase6-telemetry-benchmark-and-deploy.md)。

---

## 2. 为什么 `Virtual Key` 用哈希而 `Channel` 上游密钥必须用 AES-256-GCM

- **`Virtual Key`（入站凭证）**：网关只需**验证**客户端发来的 Key 是否合法，永远不需要再次还原出明文给第三方看。因此严格采用不可逆 **SHA-256 单向哈希** 落库，且比对时使用 `crypto/subtle.ConstantTimeCompare` 防御计时侧信道攻击（明文仅在创建响应瞬间展示给管理员一次）。
- **`Channel` 上游 API Key（出站凭证）**：网关转发推理请求时必须**还原**出上游真实密钥放进 `Authorization: Bearer ...` 请求头。若明文存 PostgreSQL，一旦数据库快照泄漏就会导致上游额度被盗刷。因此强制使用启动环境变量 `GATEWAY_MASTER_KEY`（32 字节）执行 **AES-256-GCM** 认证加密存储（每条记录独立随机 12 字节 Nonce），对外管理 API 永远只吐出 `api_key_mask`（如 `sk-...9a2f`）。

---

## 3. 异步账本与连接池关闭先后顺序

- 若停机时先关闭了 PostgreSQL / Redis 连接池，再关闭 `ledgerCh`，正在排空的最后一批 `Ledger Entry` 会全部写入失败并丢单；
- 正确退出序列必须是：`srv.Shutdown` 彻底返回（所有 HTTP Handler 已退出，不再有任何新投递） → `close(ledgerCh)` → `ledgerWg.Wait()`（确保工作协程把管道里残余消费流水全部提交入库） → 最后 `redisClient.Close()` 与 `pgPool.Close()`。
