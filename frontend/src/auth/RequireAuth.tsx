import { Navigate, Outlet, useLocation } from "react-router-dom";
import { useAuth } from "./useAuth";

export function RequireAuth() {
  const { status } = useAuth();
  const location = useLocation();

  if (status === "loading") {
    return (
      <div className="min-h-screen flex items-center justify-center bg-[var(--bg-canvas)] text-[var(--text-secondary)] text-sm">
        <div className="gw-surface flex items-center gap-2.5 px-4 py-2.5 rounded-[var(--radius-md)]">
          <span className="h-2 w-2 rounded-full bg-[var(--accent-brand)] animate-pulse" />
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
