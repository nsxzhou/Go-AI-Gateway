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

| 路由路径 | 导航名称 | 核心数据来源 | 关键交互与状态要求 |
| :--- | :--- | :--- | :--- |
| `/dashboard` | **概览** | `GET /admin/v1/dashboard/summary`、`GET /admin/v1/models` | 三段对称架构：时间窗切换（`1h`/`24h`/`7d`）+ 快速上手 3 步引导 + 四格指标条；中段三栏等高趋势图（请求与异常、Token 用量、延迟）；底部全宽渠道健康状态表（含行内启停开关与重置按钮） |
| `/channels` | **渠道管理** | `/admin/v1/channels`、`/admin/v1/routes` | 独立管理上游渠道：支持名称/接口地址搜索、状态分层筛选、行内启停 `Switch`、密钥掩码、关联线路计数跳转 `/routing?channel_id=...` 与手动重置熔断 |
| `/routing` | **模型路由** | `/admin/v1/models`、`/admin/v1/channels`、`/admin/v1/routes` | 一体化等高分栏工作台：共享对齐顶栏，左侧可搜索对外模型列表与行内启停开关；右侧按优先级分组展示主用/备用线路与权重占比条，支持多渠道批量绑定及行内启停/移除（兼容旧 `/routing?tab=channels` 重定向至 `/channels`） |
| `/tenants` | **租户配额** | `/admin/v1/tenants`、`/admin/v1/virtual-keys` | 独立管理 `Tenant` 配额池：搜索与状态筛选、用量进度条、行内启停开关、额度快捷预设与显式不限开关（`total_quota_tokens: null`），支持跳转 `/keys?tenant_id=...` |
| `/keys` | **访问密钥** | `/admin/v1/virtual-keys`、`/admin/v1/tenants`、`/admin/v1/models` | 全局视角管理所有 `Virtual Key`：按名称/前缀/租户/状态多维筛选、行内启停、可用模型搜索勾选、不可逆软吊销确认、创建后一次性明文展示并写入标签页级 `sessionStorage` 钥匙串 |
| `/ledger` | **调用日志** | `GET /admin/v1/ledger` | 按租户、访问密钥、模型、HTTP 状态与时间范围分页筛选；点击行滑出请求详情抽屉，保留估算标识、首字/总耗时与 `Request ID` 一键复制 |
| `/playground` | **在线测试** | `POST /v1/chat/completions` & `POST /v1/responses` & `GET /v1/models` | 顶部紧凑控制条（`sessionStorage` 多密钥切换、输入 Key 防抖自动同步 `/v1/models`、协议与流式输出开关）；全宽对话工作区附单行耗时遥测条与 `AbortController` 实时中断；参数与流式报文检查器按需折叠展开 |

---

## 4. UI 视觉系统与交互落地（精修定稿）

### 4.1 视觉质感、层次与动效体系
- **空间布局骨架（Slim-Rail Precision Layout）**：桌面端采用 `60px` 极窄左侧图标导轨（Radix Tooltip 悬停标签 + 共享垂直滑移激活指示条，移动端自动切换平滑抽屉菜单）+ `54px` 吸顶毛玻璃顶栏（`--bg-header-glass` + `backdrop-blur-md`，含页面标题、`⌘K` / `Ctrl+K` 全局命令跳转面板、`/readyz` 服务健康胶囊、主题切换与退出登录）。
- **四级表面层次与精准光影**：保留 **Light 暖纸钴蓝**（`#FAF9F6` / `#F4F2EC` / `#FFFFFF` / `#2563EB`）与 **Dark 中性炭灰**（`#131316` / `#18181B` / `#1B1B1F` / `#2563EB` / `#60A5FA`）双主题（持久化于 `localStorage("gw.console.theme")`，默认浅色），并确立四级表面梯度：
  - **L0 画布底**（`--bg-canvas`）→ **L1 导轨与内嵌凹槽井**（`--bg-rail` / `--bg-well`，用于抽屉内分组与线路容器以彻底消除“框里套框”）→ **L2 主工作面**（`.gw-surface`，Light 采用暖墨贴边环 + 双层接触/环境投影，Dark 采用细描边 + 顶边 `1px` 反光高光 Specular Rim + 深影）→ **L3 悬浮面板**（`.gw-panel-elevated`，三层梯度阴影）；
  - **四档统一圆角**：`6px`（徽章/kbd）/ `8px`（按钮/输入框/分段器/导轨项）/ `12px`（主工作面板/聊天气泡）/ `14px`（模态框/命令面板/登录主卡）。
- **离线字体与无重型依赖动效系统**：
  - 通过 `@fontsource-variable/inter` 与 `@fontsource-variable/jetbrains-mono` 本地打包可变字体，保障 `make build-single` 单二进制部署完全离线可读；
  - 动效采用“**咔嗒吸合 + 气压滑入**”物理手感（CSS `linear()` 弹簧曲线与阻尼进退场关键帧）：借助轻量 `useAnimatedPresence` 保留 `Modal` / `SlideOver` / `CommandPalette` 退场动画，`SegmentedControl` 与左侧导轨启用实时测量平滑滑块，骨架屏升级为斜向微光扫过（Shimmer），全站遵循 `prefers-reduced-motion` 无障碍降级；
  - 界面文案严格对齐 [GLOSSARY.md](../GLOSSARY.md) 控制台展示名映射，全中文统一状态徽章并清理生硬技术黑话。
- **技术栈与表单防缩放**：`React 19` + `TypeScript` + `Vite` + `Tailwind CSS v4` + `lucide-react` + `@radix-ui/react-dialog` / `tooltip` + `@tanstack/react-query` + 按需 `echarts/core`（定制玻璃浮层 Tooltip 与面积渐变曲线）+ `react-markdown`；移动端输入控件采用 `16px` 基准字号防止 iOS 聚焦自动缩放，全站保持 `tabular-nums` 等宽数字与 WCAG AA 对比度。

### 4.2 交互与安全边界清单
1. **完备状态反馈**：全列表支持骨架屏（`SkeletonRows`）、空状态引导（`EmptyState`）、错误重试条（`ErrorBanner`）、操作结果提示条（`ActionNotice`）及异步提交锁定态；
2. **控制面与数据面 401 隔离**：`POST /admin/v1/auth/login`、`GET /admin/v1/auth/me` 与 `/v1/*` Playground 请求与管理员全局 401 登出拦截器完全隔离；
3. **密钥与三态空值安全**：`Virtual Key` 明文仅在签发弹窗展示一次，Playground 多密钥钥匙串严格限定存储在标签页 `sessionStorage`（`gw.playground.keys.v1`），绝不落盘 `localStorage`；`Tenant.total_quota_tokens` 与 `VirtualKey.expires_at` 显式区分 `null`；编辑 `Channel` 时 `api_key` 留空不提交以保留密文。
