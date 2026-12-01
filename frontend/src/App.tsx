import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";
import { ConsoleShell } from "./layout/ConsoleShell";
import { PlaceholderPage } from "./pages/PlaceholderPage";

export function App() {
  return (
    <BrowserRouter>
      <Routes>
        <Route
          path="/login"
          element={
            <div style={{ maxWidth: "420px", margin: "80px auto", padding: "0 16px" }}>
              <PlaceholderPage
                title="Admin Login"
                endpointHint="POST /admin/v1/auth/login"
                description="Step 1B 路由骨架占位页；完整登录表单与界面设计将在第 5 周接入控制面后落地。"
              />
            </div>
          }
        />
        <Route element={<ConsoleShell />}>
          <Route path="/" element={<Navigate to="/dashboard" replace />} />
          <Route
            path="/dashboard"
            element={
              <PlaceholderPage
                title="Dashboard"
                endpointHint="GET /admin/v1/dashboard/summary"
                description="展示请求吞吐、TTFT/P95/P99 延迟、Token 细分统计与 Channel 熔断状态。"
              />
            }
          />
          <Route
            path="/tenants"
            element={
              <PlaceholderPage
                title="Tenants & Virtual Keys"
                endpointHint="/admin/v1/tenants · /admin/v1/virtual-keys"
                description="管理 Tenant Token 配额池及 Virtual Key 签发、白名单与软吊销。"
              />
            }
          />
          <Route
            path="/routing"
            element={
              <PlaceholderPage
                title="Models, Channels & Routes"
                endpointHint="/admin/v1/models · /admin/v1/channels · /admin/v1/routes"
                description="管理逻辑 Model、上游 Channel 加密配置、三值 protocol_mode 与优先级权重路由。"
              />
            }
          />
          <Route
            path="/ledger"
            element={
              <PlaceholderPage
                title="Ledger"
                endpointHint="GET /admin/v1/ledger"
                description="多维检索 Token 细分消耗、TTFT、总耗时、估算标记与错误明细（不存 Prompt 原文）。"
              />
            }
          />
          <Route
            path="/playground"
            element={
              <PlaceholderPage
                title="Dual-Protocol SSE Playground"
                endpointHint="POST /v1/chat/completions · POST /v1/responses"
                description="基于原生 fetch + ReadableStream 与 AbortController 的双协议流式调试台。"
              />
            }
          />
        </Route>
        <Route path="*" element={<Navigate to="/dashboard" replace />} />
      </Routes>
    </BrowserRouter>
  );
}
