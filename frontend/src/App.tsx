import { lazy, Suspense } from "react";
import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";
import { RequireAuth } from "./auth/RequireAuth";
import { ConsoleShell } from "./layout/ConsoleShell";

const LoginPage = lazy(() => import("./pages/LoginPage"));
const DashboardPage = lazy(() => import("./pages/DashboardPage"));
const ChannelsPage = lazy(() => import("./pages/ChannelsPage"));
const RoutingPage = lazy(() => import("./pages/RoutingPage"));
const TenantsPage = lazy(() => import("./pages/TenantsPage"));
const KeysPage = lazy(() => import("./pages/KeysPage"));
const LedgerPage = lazy(() => import("./pages/LedgerPage"));
const PlaygroundPage = lazy(() => import("./pages/PlaygroundPage"));

function PageFallback() {
  return (
    <div className="space-y-3 py-4">
      <div className="h-8 w-48 rounded-[var(--radius-sm)] gw-skeleton" />
      <div className="h-44 w-full rounded-[var(--radius-md)] gw-surface p-5 space-y-3">
        <div className="h-4 w-1/3 rounded-[var(--radius-xs)] gw-skeleton" />
        <div className="h-10 w-full rounded-[var(--radius-sm)] gw-skeleton" />
        <div className="h-10 w-5/6 rounded-[var(--radius-sm)] gw-skeleton" />
      </div>
    </div>
  );
}

export function App() {
  return (
    <BrowserRouter>
      <Suspense fallback={<PageFallback />}>
        <Routes>
          <Route path="/login" element={<LoginPage />} />
          <Route element={<RequireAuth />}>
            <Route element={<ConsoleShell />}>
              <Route path="/" element={<Navigate to="/dashboard" replace />} />
              <Route path="/dashboard" element={<DashboardPage />} />
              <Route path="/channels" element={<ChannelsPage />} />
              <Route path="/routing" element={<RoutingPage />} />
              <Route path="/tenants" element={<TenantsPage />} />
              <Route path="/keys" element={<KeysPage />} />
              <Route path="/ledger" element={<LedgerPage />} />
              <Route path="/playground" element={<PlaygroundPage />} />
            </Route>
          </Route>
          <Route path="*" element={<Navigate to="/dashboard" replace />} />
        </Routes>
      </Suspense>
    </BrowserRouter>
  );
}
