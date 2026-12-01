import { lazy, Suspense } from "react";
import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";
import { RequireAuth } from "./auth/RequireAuth";
import { ConsoleShell } from "./layout/ConsoleShell";

const LoginPage = lazy(() => import("./pages/LoginPage"));
const DashboardPage = lazy(() => import("./pages/DashboardPage"));
const TenantsPage = lazy(() => import("./pages/TenantsPage"));
const RoutingPage = lazy(() => import("./pages/RoutingPage"));
const LedgerPage = lazy(() => import("./pages/LedgerPage"));
const PlaygroundPage = lazy(() => import("./pages/PlaygroundPage"));

function PageFallback() {
  return (
    <div className="space-y-3 py-4">
      <div className="h-8 w-48 rounded-lg bg-slate-200/70 animate-pulse" />
      <div className="h-44 w-full rounded-xl bg-white border border-slate-200 animate-pulse" />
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
              <Route path="/tenants" element={<TenantsPage />} />
              <Route path="/routing" element={<RoutingPage />} />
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
