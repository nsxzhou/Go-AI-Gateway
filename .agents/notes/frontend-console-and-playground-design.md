# Note: 第 5 阶段管理控制台与双协议 Playground 关键设计决策

本备忘记录第 5 阶段（`frontend/` 管理控制台与全栈联调）在设计访谈中锁定的架构边界、技术选型、鉴权隔离、表单三态语义与 SSE 调试台工程防坑点。

---

## 1. 交付边界与技术栈锁定

- **第 5 阶段范围边界**：严格聚焦 `frontend/` 登录页与五大核心业务页面（`/dashboard`、`/tenants`、`/routing`、`/ledger`、`/playground`）及本地全栈联调（Vite `:5173` 反代至 Go `backend :8080` + Docker PostgreSQL 17 / Redis 7）。前后端生产 Dockerfile、Nginx SSE 反代配置及 `make build-single`（`embed.FS`）留待第 6 阶段与 `/metrics`、`bench/` 一并收口。
- **视觉基调与样式栈**：
  - 采用**高精密浅色工程控制台（Precision Light-First Infra Console）**单主题，通过 CSS 变量令牌（Tokens）预留未来主题扩展能力；全站强调 `tabular-nums` 等宽数字、1px 细腻边框与高对比语义色阶（`Closed`/`Half-Open`/`Open`）。
  - 技术底座锁定 **Tailwind CSS v4（`@tailwindcss/vite`）+ `lucide-react` + 轻量可访问 UI 原语（Radix UI Dialog/Select/Tooltip 或等价轻量无头封装）**，与 `React 19.3` + `TypeScript 6.0` + `Vite 8.4` 零 peer-dependency 冲突。
- **图表与状态管理**：
  - 图表采用**按需裁剪的 `echarts/core`**（`BarChart`/`LineChart`/`GridComponent`/`TooltipComponent`/`CanvasRenderer` + `ResizeObserver` React 容器封装），服务于 `1h`（12 桶）/ `24h`（24 桶）/ `7d`（28 桶）零填充时序可视化。
  - 控制面异步状态统一使用 **`@tanstack/react-query`** 管理缓存、分页筛选与写后精准 `invalidateQueries` 刷新；管理员登录态由轻量 Auth Context 持有；数据面 `/v1/*` 独立使用原生 `fetch` + `ReadableStream` + `AbortController`。
- **布局与领域词典一致性**：
  - 升级 `ConsoleShell` 为**左侧可折叠侧边栏 + 顶部轻量状态栏（页面标题、`/readyz` 探针状态徽章、管理员身份与登出）+ 右侧 Slide-over 详情/编辑抽屉**。
  - 界面采用**中文主文案 + 保留 [GLOSSARY.md](../../GLOSSARY.md) 标准英文领域词汇**（`Tenant`、`Virtual Key`、`Quota`、`Model`、`Channel`、`Route`、`Ledger Entry` 等），严禁使用 `_Avoid_` 同义词。

---

## 2. 控制面 / 数据面鉴权与 401 隔离防线

- **401 误登出陷阱**：现有 [client.ts](../../frontend/src/api/client.ts) 对任何 `401` 都会触发 `unauthorizedHandler()`。必须严格隔离三条路径：
  1. `POST /admin/v1/auth/login` 返回 `401` 表示用户名或密码错误，仅在登录表单内报错，**绝不**触发全局重定向；
  2. 受保护路由通过 Auth Guard 启动时调用 `GET /admin/v1/auth/me` 验证 `HttpOnly` Cookie（`gw_admin_token`），未登录跳转 `/login?redirect=...`；仅在**已登录状态下**调用其他 `/admin/v1/*` 接口返回 `401` 时清空会话并跳回登录页；
  3. Playground 调用 `/v1/models`、`/v1/chat/completions`、`/v1/responses` 时使用独立的 Data-Plane `fetch` 客户端（携带 `Authorization: Bearer <Virtual Key>`，不依赖 Admin Cookie），其 `401 invalid_api_key` 仅代表 `Virtual Key` 无效或已吊销，**严禁**触发管理员会话登出。
- **上游 `401`/`403` 与 `502` 区分**：后端已在第 4 阶段将上游渠道凭证错误映射为 `HTTP 502 upstream_error`，Playground 收到 `502` 时应明确提示“上游 `Channel` 凭证或权限异常”，引导管理员前往 `/routing` 检查渠道密钥而非误判为 `Virtual Key` 失效。

---

## 3. 表单 `OptionalNullable`、凭证安全与不可逆语义

- **三态可空字段显式建模**：后端 `UpdateTenant` 与 `UpdateVirtualKey` 通过 `store.OptionalNullable[T]` 区分“省略字段”与“显式 `null`”。
  - `Tenant` 表单中 `total_quota_tokens` 提供“不限长期总额度”开关：开启时发送 `total_quota_tokens: null`，关闭时发送非负整数；`tpm_limit` 明确标注 `0 = 不限速率`。
  - `Virtual Key` 表单中 `expires_at` 提供“永不过期”开关：开启时发送 `expires_at: null`，关闭时发送 RFC3339 时间戳；`allowed_models` 支持 `*` 通配与基于 `/admin/v1/models` 的多选白名单。
- **凭证安全边界**：
  - `POST /admin/v1/virtual-keys` 返回的明文 `secret_key` 仅通过**高对比一次性模态框**展示，提供一键复制与关闭前确认；若用户点击“带入 Playground 测试”，明文 Key **仅写入当前标签页 `sessionStorage`**，绝不持久化到 `localStorage`。
  - `DELETE /admin/v1/virtual-keys/:id` 为不可逆软吊销（`status = 'revoked'`，保留历史 `Ledger Entry` 外键），确认弹窗必须明确警示“吊销后无法通过 `PATCH` 恢复”。
  - `Tenant`、`Model`、`Channel` 后端不提供 `DELETE` 接口，界面统一仅提供 `status` / `enabled` 启停开关；仅 `Route` 提供删除操作。
- **`Channel` 加密密钥与熔断联动提示**：
  - 编辑 `Channel` 时 `api_key` 留空不提交（或提交前忽略空串）以保留后端已有 AES-256-GCM 密文；当修改 `base_url`、`api_key`、`protocol_mode` 或从禁用重新启用时，向管理员明示“保存后将通过 `gw:config:reload` 自动重置该渠道熔断器”。

---

## 4. 五大页面核心交互边界

- **`/dashboard`（监控总览）**：支持 `1h`/`24h`/`7d` 窗口切换、手动刷新与默认开启的 `15s` 自动轮询（通过 `document.visibilityState` 在切后台标签页时自动暂停）；展示 4 张 KPI 卡片、3 张 ECharts 时序图（吞吐/错误、Token 总量、P95 TTFT vs P95 总耗时）及 `Channel` 实时熔断状态表（含行内 `circuit/reset`）。
- **`/tenants`（租户与密钥）**：Master-Detail 主从分栏，左侧 `Tenant` 列表含配额进度条，右侧联动管理所属 `Virtual Key`。
- **`/routing`（模型、渠道与路由）**：双页签结构——「模型路由拓扑」按 `Model` 选中后依 `priority` 升序阶梯分组渲染 `Route` 与组内 `weight` 占比条，并标注 `chat_completions_only` 渠道对 `/v1/responses` 的自动翻译边界（不含托管内置工具）；「`Channel` 基础设施」集中管理上游渠道与手动熔断重置。
- **`/ledger`（消费账本）**：顶部固定隐私边界提示（不落盘 Prompt/响应正文、无计费金额列）；多维筛选严格对齐后端 `GET /admin/v1/ledger` 支持的参数（`tenant_id`、`virtual_key_id`、`model`、`status`、`from`/`to`、`page`/`page_size`），点击行滑出详情抽屉并突出展示 `usage_estimated` 解释；支持 Playground 跳转携带 `?model=...&highlight=<request_id>` 在最新页前端高亮定位（不为此改动第 4 阶段后端查询接口）。
- **`/playground`（双协议 SSE 调试台）**：三段式布局（左请求配置 / 中流式 Markdown 输出 / 右实时遥测面板）。支持通过 `Virtual Key` 调用 `GET /v1/models` 同步可用模型；支持 `POST /v1/chat/completions` 与无状态 `POST /v1/responses` 切换，多轮消息在前端完整组装 `messages[]`/`input[]`（附可选“无状态约束自检”开关以注入 `previous_response_id` 或 `store: true` 验证网关返回 `400`）；流式严格采用原生 `fetch` + `ReadableStream` + `AbortController`，完整捕获首字节后带内错误帧（Chat 错误块或 Responses `error`/`response.failed` 事件）与响应头 `X-Request-Id`。

---

## 5. 验证门禁与阶段测试基准

- **前端自动化测试**：引入 `Vitest` + `@testing-library/react`（`jsdom`），重点覆盖 SSE 逐帧与跨块拆包解析（含 `: ping` 注释心跳过滤、Chat `[DONE]`、Responses 事件名与带内错误帧）、无状态 payload 组装、`OptionalNullable` 表单序列化、401 会话隔离与路由守卫，以及关键交互组件渲染测试；配合 `pnpm lint`、`pnpm typecheck`、`pnpm build`。
- **全栈联调验收**：启动 Docker PostgreSQL 17 + Redis 7 + 本地 Go `cmd/gateway` + Vite Dev Server（`:5173 -> :8080`），配合本地确定性 Mock OpenAI 上游（或真实测试上游）通过真实浏览器跑通：`Admin User` 登录 → 创建 `Channel` / `Model` / `Route` / `Tenant` / 签发 `Virtual Key` → 在 Playground 分别通过 `/v1/chat/completions` 与 `/v1/responses` 发起流式请求（含跨协议翻译与 `AbortController` 中断） → 在 `/ledger` 与 `/dashboard` 验证 Token 结算、TTFT、估算标记与熔断重置。
