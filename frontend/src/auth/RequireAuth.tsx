import { Navigate, Outlet, useLocation } from "react-router-dom";
import { useAuth } from "./useAuth";

export function RequireAuth() {
  const { status } = useAuth();
  const location = useLocation();

  if (status === "loading") {
    return (
      <div className="min-h-screen flex items-center justify-center bg-slate-50 text-slate-600 text-sm">
        <div className="flex items-center gap-2.5 px-4 py-2.5 rounded-lg bg-white border border-slate-200 shadow-xs">
          <span className="h-2.5 w-2.5 rounded-full bg-blue-600 animate-pulse" />
          <span>正在校验管理员会话...</span>
        </div>
      </div>
    );
  }

  if (status === "unauthenticated") {
    const target = `${location.pathname}${location.search}`;
    const redirectParam =
      target && target !== "/login" ? `?redirect=${encodeURIComponent(target)}` : "";
    return <Navigate to={`/login${redirectParam}`} replace />;
  }

  return <Outlet />;
}
