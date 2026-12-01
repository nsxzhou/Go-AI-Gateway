# 系统架构全景

本文描述 **Go-AI-MCP-Gateway (v1.0)** 的整体架构拓扑、模块依赖边界、控制面与数据面分离策略以及前后端分离目录蓝图。所有领域概念以 [GLOSSARY.md](../GLOSSARY.md) 为准。

---

## 1. 架构分层与流量全景

系统划分为两条正交链路：**低延迟数据面（Data Plane）** 与 **高可靠控制面/账本旁路（Control Plane & Async Ledger）**。数据面热路径严禁同步查询或写入 PostgreSQL。

```mermaid
flowchart LR
    Client["外部调用方 / SDK"] -->|"POST /v1/chat/completions\nPOST /v1/responses"| Edge["Gin + net/http 接入层\n(RequestID / Auth / Telemetry)"]
    AdminUser["管理员浏览器"] -->|"SPA + /admin/v1/*"| Edge

    subgraph DataPlane["数据面热路径 (Zero DB Blocking)"]
        Edge --> Auth["Virtual Key 校验\n(内存 / Redis 缓存)"]
        Auth --> Admission["三阶段 Token 准入器\n(Redis Lua / 1/N 本地降级)"]
        Admission --> Router["Model -> Route -> Channel\n路由与三态熔断"]
        Router --> Adaptor["OpenAI 双协议适配与流式代理\n(ResponseController + sync.Pool)"]
    end

    Adaptor -->|"上游请求"| Upstream["OpenAI 兼容上游 Channel"]
    Adaptor -->|"异步非阻塞投递"| LedgerQ["有界异步队列 (ledgerCh)"]
    LedgerQ --> Worker["Ledger Worker\n(账本落盘与配额累加)"]

    subgraph Stores["存储与可观测基础设施"]
        Redis[("Redis 7\nLua 令牌桶与租约 / 读缓存")]
        PG[("PostgreSQL\n控制面权威库 & Ledger Entry")]
        Prom["Prometheus /metrics\n(OTel GenAI 标准指标)"]
    end

    Admission <--> Redis
    Auth -.->|"缓存未命中回源"| PG
    Edge --> AdminSvc["Admin Service\n(/admin/v1/* CRUD)"] --> PG
    AdminSvc -.->|"失效广播"| Redis
    Worker -->|"批量写入"| PG
    Edge --> Prom
```

### 关键架构不变量
1. **热路径零 DB 同步阻塞**：数据面通过内存快照 + Redis 缓存读取 `Tenant`、`Virtual Key`、`Model`、`Route` 与 `Channel` 配置；账本写入通过有界 channel 异步批处理落入 PostgreSQL。
2. **标准库 HTTP 穿透能力**：全栈使用 `net/http` + Gin，保证 `http.ResponseController` 与 `BaseContext` 排水信号能够无损抵达每一个流式 Handler。
3. **无状态水平扩展**：网关进程不在本地磁盘或内存中保存跨请求的会话状态，支持多实例部署（各节点按 `1/N` 份额持有故障降级本地桶）。

---

## 2. 前后端分离仓库蓝图

项目采用主流前后端分离目录布局，源码物理边界清晰，同时支持分离容器部署与单二进制打包演示：

```text
Go-AI-MCP-Gateway/
├── AGENTS.md                         # 编码 Agent 开工必读铁律
├── GLOSSARY.md                       # 统一领域词典
├── README.md                         # 仓库概览与导航
├── Makefile                          # 统一构建、测试 (-race)、单二进制打包与压测指令
├── docs/                             # 架构全景、子系统运行语义与 ADR
│   ├── architecture.md
│   ├── frontend-design.md            # 前端架构与 UI 设计预留区
│   ├── roadmap.md                    # v1.0 里程碑与 v2.0 规划
│   ├── adr/                          # 重大架构决策记录 (0001+)
│   └── subsystems/                   # 准入账本 / 协议流控 / 数据模型 / 压测观测
├── .agents/notes/                    # 代码装不下的工程踩坑细节
├── backend/                          # Go 1.27+ 后端独立模块
│   ├── go.mod                        # module github.com/nsxzhou/go-ai-mcp-gateway
│   ├── cmd/gateway/main.go           # 配置加载、依赖装配与分级优雅停机编排
│   ├── migrations/                   # PostgreSQL SQL 增量迁移脚本
│   └── internal/
│       ├── config/                   # YAML + Env 静态基础设施配置解析
│       ├── domain/                   # 纯领域模型（Tenant, VirtualKey, Model, Channel, Route, LedgerEntry）
│       ├── store/                    # PostgreSQL 仓储、AES-256-GCM 加解密与缓存刷新器
│       ├── auth/                     # Virtual Key SHA-256 校验 & Admin JWT 会话鉴权
│       ├── admission/                # Redis Lua 三阶段准入器、有界清扫与 1/N 本地降级令牌桶
│       ├── relay/                    # 双协议转换 (Responses <-> Chat Completions)、熔断器与 SSE 代理
│       ├── ledger/                   # 有界异步账本通道、配额累加与停机排水
│       ├── admin/                    # /admin/v1/* 控制面 HTTP Handler
│       ├── telemetry/                # OTel GenAI 指标注册、Prometheus 暴露与 slog 脱敏封装
│       ├── server/                   # Gin 路由树、ResponseWriter Unwrap 链、Recovery 与 SPA 托管钩子
│       └── webui/                    # 可选单二进制构建时的前端静态产物 embed 挂载点
├── frontend/                         # React + TypeScript + Vite 控制台独立工程
│   ├── package.json
│   ├── vite.config.ts                # 本地开发 Proxy 至 backend (:8080)
│   └── src/
│       ├── api/                      # 强类型 /admin/v1 与 /v1 SSE 客户端
│       ├── stores/                   # 鉴权与全局状态
│       ├── pages/                    # Dashboard / Tenants&Keys / Models&Channels / Ledger / Playground
│       └── components/               # 通用与业务 UI 组件（视觉细节待后续专项设计）
├── deploy/                           # docker-compose.yml (分离编排) 与 nginx.conf
└── bench/                            # Go 确定性双协议 SSE Mock、Python FastAPI 对照脚本与压测脚本
```

---

## 3. 后端包依赖方向（禁止循环依赖）

```text
cmd/gateway
  ├── internal/config
  ├── internal/telemetry   ──▶ internal/config
  ├── internal/webui
  ├── internal/store       ──▶ internal/config, internal/domain
  ├── internal/auth        ──▶ internal/domain, internal/store
  ├── internal/admission   ──▶ internal/config, internal/domain
  ├── internal/ledger      ──▶ internal/config, internal/domain
  ├── internal/relay       ──▶ internal/config, internal/domain
  ├── internal/admin       ──▶ internal/auth, internal/domain, internal/relay (熔断状态读写), internal/store
  └── internal/server      ──▶ internal/admin, internal/auth, internal/config, internal/domain, internal/relay, internal/webui
```

- `internal/domain` 不得依赖任何外部存储驱动或 HTTP 框架，保持纯粹的实体定义与状态不变量。
- `internal/relay` 只通过窄接口向 `internal/admission` 请求 `Reserve`/`Commit`、向 `internal/ledger` 投递消费记录，不直接操作 Redis 或 PostgreSQL 客户端。

---

## 4. 配置双源管理策略

| 配置类别 | 权威存储位置 | 加载与刷新机制 | 典型配置项 |
| :--- | :--- | :--- | :--- |
| **基础设施配置** | `config.yaml` + 环境变量覆盖 | 启动时解析并严格校验（Fail-Fast） | 监听端口、PG/Redis DSN、`GATEWAY_MASTER_KEY`、Admin 初始凭证、`ReadHeaderTimeout`、集群节点估算数 `N`（用于 `1/N` 降级）、`default_max_output_tokens`、`lease_ttl` |
| **控制面业务配置** | PostgreSQL | 启动全量预热至内存/Redis 缓存；`/admin/v1` 变更后触发版本戳/PubSub 刷新 + 短 TTL 兜底 | `Tenant` 总额度与 TPM、`Virtual Key` 哈希与模型白名单、`Model` 标识与启停、`Channel` 入口与加密凭证、`Route` 优先级权重及上游模型映射 |

---

## 5. 相关文档跳转

- 领域术语定义：[GLOSSARY.md](../GLOSSARY.md)
- 准入与账本语义：[docs/subsystems/admission-and-ledger.md](subsystems/admission-and-ledger.md)
- 双协议路由、熔断与流式停机：[docs/subsystems/relay-and-streaming.md](subsystems/relay-and-streaming.md)
- 数据库表设计与全量接口：[docs/subsystems/data-model-and-api.md](subsystems/data-model-and-api.md)
- 可观测性与基准测试口径：[docs/subsystems/observability-and-benchmark.md](subsystems/observability-and-benchmark.md)
- 前端架构与 UI 预留规范：[docs/frontend-design.md](frontend-design.md)
