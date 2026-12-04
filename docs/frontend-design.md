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

## 3. 七大核心工作区与信息架构

| 路由路径 | 页面模块 | 核心数据来源 | 关键交互与状态要求 |
| :--- | :--- | :--- | :--- |
| `/dashboard` | **总览** | `GET /admin/v1/dashboard/summary`、`GET /admin/v1/models` | 展示时间窗切换（`1h`/`24h`/`7d`）、冷启动 3 步向导（已配置后自动隐藏）、一体化四格指标条、流量/延迟趋势图及 `Channel` 实时熔断矩阵（含行内启停开关与重置按钮） |
| `/channels` | **渠道** | `/admin/v1/channels`、`/admin/v1/routes` | 独立管理上游渠道：支持名称/URL 搜索、状态分层筛选、行内启停 `Switch`、密钥掩码、绑定路由计数跳转 `/routing?channel_id=...` 与手动重置熔断 |
| `/routing` | **模型与路由** | `/admin/v1/models`、`/admin/v1/channels`、`/admin/v1/routes` | 左侧可搜索逻辑 `Model` 列表与行内启停开关；右侧按 `Priority` 升序阶梯展示 `Route` 与权重占比条，支持多 `Channel` 批量绑定及行内启停/移除（兼容旧 `/routing?tab=channels` 重定向至 `/channels`） |
| `/tenants` | **租户与配额** | `/admin/v1/tenants`、`/admin/v1/virtual-keys` | 独立管理 `Tenant` 配额池：搜索与状态筛选、用量进度条、行内启停开关、额度快捷预设与显式不限开关（`total_quota_tokens: null`），支持跳转 `/keys?tenant_id=...` |
| `/keys` | **虚拟密钥** | `/admin/v1/virtual-keys`、`/admin/v1/tenants`、`/admin/v1/models` | 全局视角管理所有 `Virtual Key`：按名称/前缀/租户/状态多维筛选、行内启停、模型白名单搜索勾选、不可逆软吊销确认、签发后一次性明文展示并写入标签页级 `sessionStorage` 钥匙串 |
| `/ledger` | **消费账本** | `GET /admin/v1/ledger` | 按租户、虚拟密钥、模型、HTTP 状态与时间范围分页筛选；点击行滑出详情抽屉，保留 `usage_estimated` 估算标识、TTFT/总耗时与 `Request ID` 一键复制 |
| `/playground` | **调试台** | `POST /v1/chat/completions` & `POST /v1/responses` & `GET /v1/models` | 顶部紧凑控制条（`sessionStorage` 多密钥切换、输入 Key 防抖自动同步 `/v1/models`、协议与流式开关）；全宽对话工作区附单行遥测条与 `AbortController` 实时中断；参数与原始 SSE 帧检查器按需折叠展开 |

---

## 4. UI 视觉系统与交互落地（已升级定稿）

### 4.1 视觉与组件体系
- **空间布局骨架（Slim-Rail Precision Layout）**：桌面端采用 `60px` 极窄左侧图标导轨（Radix Tooltip 悬停标签，移动端自动切换抽屉菜单）+ `54px` 吸顶顶栏（含页面标题、`⌘K` / `Ctrl+K` 全局命令跳转面板、`/readyz` 运行状态胶囊、主题切换与退出登录）。
- **双主题配色令牌**：基于 CSS 变量支持 **Light / Dark 一键切换**（持久化于 `localStorage("gw.console.theme")`，默认浅色）：
  - **Light（暖纸钴蓝 `02-A`）**：暖浅纸底（`#FAF9F6`）、导轨（`#F4F2EC`）、纯白工作面（`#FFFFFF`）、墨黑文字（`#141413`）与钴蓝主强调（`#2563EB`）；
  - **Dark（中性炭灰 `02-C`）**：中性炭灰底（`#131316`）、导轨（`#18181B`）、抬升面板（`#1B1B1F`）、高对比灰白文字（`#F4F4F5`）与系统蓝强调（`#2563EB` / `#60A5FA`）。
- **去解释化与领域一致性**：界面剔除所有底层技术原理说明段落，保持首屏即核心工作区；采用精炼中文主标签并严格遵守 [GLOSSARY.md](../GLOSSARY.md) 领域语义边界（禁止混用 `_Avoid_` 同义词）。
- **技术栈与表单防缩放**：`React 19` + `TypeScript` + `Vite` + `Tailwind CSS v4` + `lucide-react` + `@radix-ui/react-dialog` / `tooltip` + `@tanstack/react-query` + 按需 `echarts/core` + `react-markdown`；移动端输入控件采用 `16px` 基准字号防止 iOS 聚焦自动缩放，全站保持 `tabular-nums` 等宽数字与 WCAG AA 对比度。

### 4.2 交互与安全边界清单
1. **完备状态反馈**：全列表支持骨架屏（`SkeletonRows`）、空状态引导（`EmptyState`）、错误重试条（`ErrorBanner`）、操作结果提示条（`ActionNotice`）及异步提交锁定态；
2. **控制面与数据面 401 隔离**：`POST /admin/v1/auth/login`、`GET /admin/v1/auth/me` 与 `/v1/*` Playground 请求与管理员全局 401 登出拦截器完全隔离；
3. **密钥与三态空值安全**：`Virtual Key` 明文仅在签发弹窗展示一次，Playground 多密钥钥匙串严格限定存储在标签页 `sessionStorage`（`gw.playground.keys.v1`），绝不落盘 `localStorage`；`Tenant.total_quota_tokens` 与 `VirtualKey.expires_at` 显式区分 `null`；编辑 `Channel` 时 `api_key` 留空不提交以保留密文。
