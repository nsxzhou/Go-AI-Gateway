# 子系统规范：PostgreSQL 数据模型与全量 API 契约

本规范定义控制面与账本的 PostgreSQL 关系表结构、凭证加密/脱敏规则，以及数据面、管理控制面和运维端点的 HTTP API 契约。

---

## 1. PostgreSQL 逻辑表结构

```mermaid
erDiagram
    tenants ||--o{ virtual_keys : "owns 1:N"
    tenants ||--o{ ledger_entries : "billed to"
    virtual_keys ||--o{ ledger_entries : "invoked by"
    models ||--o{ routes : "dispatched via"
    channels ||--o{ routes : "bound by"
    models ||--o{ ledger_entries : "used"
    channels ||--o{ ledger_entries : "served by"

    tenants {
        uuid id PK
        text name UK
        bigint total_quota_tokens
        bigint tpm_limit
        int max_single_request_tokens
        text status
        timestamptz created_at
        timestamptz updated_at
    }

    virtual_keys {
        uuid id PK
        uuid tenant_id FK
        text name
        text key_prefix
        bytea key_hash UK
        jsonb allowed_models
        int rpm_limit
        text status
        timestamptz expires_at
        timestamptz created_at
    }

    models {
        uuid id PK
        text name UK
        numeric input_price_per_1m
        numeric output_price_per_1m
        boolean enabled
        timestamptz created_at
    }

    channels {
        uuid id PK
        text name UK
        text base_url
        text protocol_mode
        bytea encrypted_api_key
        bytea api_key_nonce
        text api_key_mask
        boolean enabled
        timestamptz created_at
        timestamptz updated_at
    }

    routes {
        uuid id PK
        uuid model_id FK
        uuid channel_id FK
        int priority
        int weight
        text upstream_model
        numeric price_multiplier
        boolean enabled
    }

    ledger_entries {
        uuid id PK
        text request_id UK
        uuid tenant_id FK
        uuid virtual_key_id FK
        uuid model_id FK
        uuid channel_id FK
        text endpoint
        int input_tokens
        int output_tokens
        int total_tokens
        numeric cost_usd
        boolean usage_estimated
        int http_status
        int ttft_ms
        int duration_ms
        text error_code
        timestamptz created_at
    }
```

### 1.1 关键约束与安全列说明
1. **`admin_users` 表**：存储单管理员登录账户（`id`, `username UK`, `password_hash` 采用 bcrypt/argon2id, `created_at`），支持由启动环境变量首次初始化。
2. **`virtual_keys.key_hash`**：
   - 生成时返回一次完整明文密钥（格式如 `gw-vk-<32位随机字符>`）；
   - 数据库仅保存 `SHA-256` 摘要与短展示前缀 `key_prefix`（如 `gw-vk-9f3a...`）；
   - 校验阶段通过 `crypto/subtle.ConstantTimeCompare` 防止计时侧信道攻击。
3. **`channels.encrypted_api_key` & `api_key_nonce`**：
   - 上游真实 API Key 使用启动主密钥环境变量 `GATEWAY_MASTER_KEY`（32 字节 AES-256 密钥）通过 **AES-256-GCM** 加密存储，并附带 `api_key_mask`（如 `sk-...a8c2`）供管理端接口与前端展示；
   - `/admin/v1/channels` 所有读取响应严禁返回解密后的上游明文 Key。
4. **`routes` 唯一性约束**：`UNIQUE (model_id, channel_id)`（或支持同模型同渠道单一优先级绑定），支持配置 `upstream_model`（为空时默认沿用 `models.name`）与 `price_multiplier`（用于渠道折扣定价核算，默认 `1.0`）。
5. **隐私合规列约束**：`ledger_entries` **不包含** `prompt_body` 或 `completion_body` 字段，从表结构层面杜绝默认落盘用户敏感输入输出。
6. **核心查询索引**：
   - `ledger_entries (tenant_id, created_at DESC)`
   - `ledger_entries (virtual_key_id, created_at DESC)`
   - `ledger_entries (created_at DESC)`

---

## 2. 缓存加载与失效协同

- 数据面热路径不直连 PostgreSQL；
- 启动时 `store.CacheReloader` 将 `tenants`、`virtual_keys`、`models`、`channels`、`routes` 全量预热进只读原子快照（`atomic.Pointer`）与 Redis 缓存；
- 任何 `/admin/v1/*` 写操作成功提交事务后，发布变更版本通知（Redis Pub/Sub `gw:config:reload` + 短 TTL 兜底轮询），各网关实例原子切换新配置快照；`Channel` 更新密钥时立即重建对应 HTTP Client 鉴权头并按需重置熔断器。

---

## 3. HTTP API 契约清单

### 3.1 数据面接口（Bearer `<Virtual Key>` 鉴权）
- `POST /v1/chat/completions` — OpenAI Chat Completions 兼容推理接口（流式/非流式）
- `POST /v1/responses` — OpenAI Responses API 无状态推理接口（流式/非流式；拒绝 `previous_response_id` / `store: true`）
- `GET /v1/models` — 查询当前 `Virtual Key` 被授权访问的逻辑 `Model` 列表

**数据面错误信封**（兼容 OpenAI SDK 解析）：
```json
{
  "error": {
    "message": "quota exhausted for tenant",
    "type": "rate_limit_error",
    "param": null,
    "code": "quota_exceeded"
  }
}
```
对应状态码映射：`401 invalid_api_key`、`403 model_not_allowed`、`400 invalid_request_error`（含超单次总配额上限或有状态 Responses 参数）、`429 rate_limit_error`（附 `Retry-After`）、`503 service_unavailable`（全部上游熔断不可用）。

### 3.2 管理控制面接口（`/admin/v1/*`，Admin JWT / HttpOnly Cookie 鉴权）
- **认证**：
  - `POST /admin/v1/auth/login`
  - `POST /admin/v1/auth/logout`
  - `GET /admin/v1/auth/me`
- **监控总览**：
  - `GET /admin/v1/dashboard/summary?window=1h|24h|7d`（返回吞吐、P95/P99、TTFT 分布、总 Token 与费用、各 `Channel` 熔断健康快照）
- **租户与密钥**：
  - `GET /admin/v1/tenants` · `POST /admin/v1/tenants` · `PATCH /admin/v1/tenants/:id`
  - `GET /admin/v1/virtual-keys?tenant_id=...` · `POST /admin/v1/virtual-keys`（响应体仅此一次返回明文 `secret_key`）· `PATCH /admin/v1/virtual-keys/:id` · `DELETE /admin/v1/virtual-keys/:id`
- **模型、渠道与路由**：
  - `GET /admin/v1/models` · `POST /admin/v1/models` · `PATCH /admin/v1/models/:id`
  - `GET /admin/v1/channels` · `POST /admin/v1/channels` · `PATCH /admin/v1/channels/:id` · `POST /admin/v1/channels/:id/circuit/reset`
  - `GET /admin/v1/routes` · `POST /admin/v1/routes` · `PATCH /admin/v1/routes/:id` · `DELETE /admin/v1/routes/:id`
- **消费账本**：
  - `GET /admin/v1/ledger?tenant_id=&virtual_key_id=&model=&status=&from=&to=&page=&page_size=`

**管理面统一响应信封**：
- 成功：`{"data": ...}` 或分页 `{"data": [...], "meta": {"total": 100, "page": 1, "page_size": 20}}`
- 失败：`{"error": {"code": "...", "message": "..."}}`

### 3.3 运维与探针端点（无鉴权 / 内网隔离）
- `GET /healthz` — 进程存活探针（返回 `200 OK`）
- `GET /readyz` — 就绪探针（校验 Postgres/Redis 连通且未处于 `draining` 状态，停机触发后立刻返回 `503`）
- `GET /metrics` — Prometheus 抓取端点（暴露 GenAI 与网关指标）
