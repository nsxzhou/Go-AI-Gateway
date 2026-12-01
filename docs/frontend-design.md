# 前端架构与 UI 设计预留规范

本规范定义 `frontend/` 管理控制台的工程集成方案、信息架构、接口消费契约，以及供作者后续专项打磨精致 UI 的设计预留区。

---

## 1. 工程结构与交付模式

- **技术栈底座**：`React` + `TypeScript` + `Vite`（独立 `frontend/package.json`，不混入 Go 模块目录）。
- **双模式运行支持**：
  1. **前后端分离开发与部署（主模式）**：
     - 开发态：Vite Dev Server 运行于 `:5173`，将 `/v1/*`、`/admin/v1/*`、`/metrics`、`/healthz`、`/readyz` 反向代理至 Go `backend`（`:8080`，支持 `VITE_API_TARGET` 覆盖）；
     - 容器生产态：`deploy/docker-compose.yml` 通过 Nginx 容器托管前端静态构建产物并反代 API 流量（`/v1/` 路由特别开启 `proxy_buffering off` 与长读超时以保护 SSE 流）。
  2. **可选单二进制演示模式 (`make build-single`)**：
     - 构建脚本先执行 `frontend` 静态编译，将产物临时拷贝到 `backend/internal/webui/dist`（已被 `.gitignore` 忽略），借助 Go `embed.FS` 打入单一二进制，并在非 API 路径提供 SPA History Fallback。

---

## 2. 鉴权流与前后端契约

1. **单管理员会话**：
   - 未登录访问受保护页面时跳转至 `/login`，调用 `POST /admin/v1/auth/login` 获取 Admin JWT（优先 `HttpOnly` Cookie 或配合安全 Header 校验）；
   - 应用初始化调用 `GET /admin/v1/auth/me` 校验登录态；`/admin/v1/*` 返回 `401` 时统一清空会话并引导重新登录。
2. **双协议 SSE Playground 消费规范**：
   - 前端调试台直接携带由管理员签发（或临时填写）的 **`Virtual Key`** 调用数据面 `POST /v1/chat/completions` 与 `POST /v1/responses`；
   - 必须使用原生 `fetch` + `ReadableStream`（支持 `POST` 自定义 `Authorization: Bearer <vk>` 头）逐行解析 SSE 帧，严禁使用不支持自定义 Header 与 POST 方法的浏览器原生 `EventSource`；
   - 客户端主动点击“停止生成”时通过 `AbortController.abort()` 取消连接，便于现场演示租约超时释放与零连接泄漏。

---

## 3. 五大核心页面与信息架构

| 路由路径 | 页面模块 | 核心数据来源 | 关键交互与状态要求 |
| :--- | :--- | :--- | :--- |
| `/dashboard` | **监控总览** | `GET /admin/v1/dashboard/summary` | 展示时间窗切换（`1h`/`24h`/`7d`）、请求吞吐与成功率、TTFT / P95 / P99 延迟曲线、Token 细分用量汇总、各 `Channel` 实时熔断状态灯 |
| `/tenants` | **租户与密钥管理** | `/admin/v1/tenants` & `/admin/v1/virtual-keys` | 创建/编辑 `Tenant` 配额池（总额度、TPM 上限、单次上限）；签发/禁用/吊销 `Virtual Key`，绑定允许的模型白名单与单 Key 限流；**明文密钥仅在创建弹窗展示一次并附带一键复制与安全提示** |
| `/routing` | **模型与渠道路由** | `/admin/v1/models`、`/admin/v1/channels`、`/admin/v1/routes` | 管理逻辑 `Model` 启用状态；增删改 `Channel`（上游地址、`protocol_mode`、AES 加密掩码密钥显示）；配置 `Model -> []Route -> Channel` 优先级、权重与 `upstream_model` 映射；提供熔断器“手动重置”操作按钮 |
| `/ledger` | **消费账本与审计** | `GET /admin/v1/ledger` | 按 `Tenant`、`Virtual Key`、`Model`、状态码、时间范围多维分页筛选；突出展示 `usage_estimated` 估算标识、Token 细分用量、TTFT、总耗时与错误码明细；明确提示不存储 Prompt 原文 |
| `/playground` | **双协议 SSE 调试台** | `POST /v1/chat/completions` & `POST /v1/responses` | 顶部支持切换 `Chat Completions` vs `Responses API`、选择逻辑 `Model`、输入 `Virtual Key`、配置 `max_tokens`/`max_output_tokens` 与 `stream` 开关；实时流式展示响应内容、TTFT、Token 结算明细及带内 Error 帧捕获 |

---

## 4. UI 设计预留区（待作者后续专项设计）

> **设计备忘**：v1.0 目标是交付**精致且完整的前后端项目**。当前仅锁定技术底座与信息架构，前端的视觉语言、组件选型与细节交互将在编码前或第 5 周由作者专门细化并回填本节。

### 4.1 待作者敲定的视觉与组件决策
- **审美风格与主题基调**：[待设计 — e.g. 亮/暗色专业基建控制台风格、排版字体体系、主色与语义色阶（成功/降级/熔断告警）]
- **UI 组件与图表库选型**：[待设计 — e.g. Tailwind CSS + shadcn/ui 或 Ant Design + ECharts / Recharts]
- **全局布局骨架**：[待设计 — e.g. 左侧收起式导航栏 + 顶部面包屑与时间窗/环境状态条 + 右侧抽屉详情面板]

### 4.2 精致感兜底交互清单（后续 UI 设计需覆盖）
1. **完备的状态反馈**：每个数据列表与图表必须具备骨架屏加载态（Skeleton）、无数据空状态引导（Empty State，如首次引导配置 `Channel`）、接口报错重试条，以及异步按钮防连击锁定态；
2. **密钥安全 UX**：创建 `Virtual Key` 后的“仅此一次明文展示”高对比提醒卡片；编辑 `Channel` 时“留空表示保持原有加密密钥不变”的表单语义；
3. **Playground 流式质感**：Markdown 代码块渲染、思考/流式增量平滑滚动、右侧固定遥测抽屉（实时跳动 TTFT、收到事件数、结算后实际 Token 细分），以及切换 `Responses API` 时自动提示“当前网关为无状态模式，不支持 `previous_response_id`”的微提示。
