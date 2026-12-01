import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Activity,
  ChevronLeft,
  ChevronRight,
  KeyRound,
  LogOut,
  Menu,
  Network,
  ReceiptText,
  Terminal,
  X,
} from "lucide-react";
import { NavLink, Outlet, useLocation } from "react-router-dom";
import { fetchReadyz } from "../api/admin";
import { useAuth } from "../auth/useAuth";
import { loadSidebarCollapsed, saveSidebarCollapsed } from "../lib/playgroundSession";

const navItems = [
  { to: "/dashboard", label: "监控总览", subLabel: "Dashboard", icon: Activity },
  { to: "/tenants", label: "租户与密钥", subLabel: "Tenants & Keys", icon: KeyRound },
  { to: "/routing", label: "模型与路由", subLabel: "Routing", icon: Network },
  { to: "/ledger", label: "消费账本", subLabel: "Ledger", icon: ReceiptText },
  { to: "/playground", label: "双协议调试台", subLabel: "Playground", icon: Terminal },
] as const;

export function ConsoleShell() {
  const { user, logout } = useAuth();
  const location = useLocation();
  const [collapsed, setCollapsed] = useState<boolean>(() => loadSidebarCollapsed());
  const [mobileOpen, setMobileOpen] = useState(false);

  const readyzQuery = useQuery({
    queryKey: ["system", "readyz"],
    queryFn: ({ signal }) => fetchReadyz(signal),
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  });

  const activeNav = navItems.find((item) => location.pathname.startsWith(item.to)) ?? navItems[0];

  const toggleCollapsed = () => {
    setCollapsed((prev) => {
      const next = !prev;
      saveSidebarCollapsed(next);
      return next;
    });
  };

  const readyStatus = readyzQuery.data?.status;
  const readyReason = readyzQuery.data?.reason;

  return (
    <div className="min-h-screen flex bg-slate-50 text-slate-900">
      {/* Mobile overlay */}
      {mobileOpen ? (
        <div
          className="fixed inset-0 z-30 bg-slate-900/30 lg:hidden"
          onClick={() => setMobileOpen(false)}
        />
      ) : null}

      {/* Left collapsible sidebar */}
      <aside
        aria-label="主导航栏"
        className={`fixed inset-y-0 left-0 z-40 flex flex-col bg-white border-r border-slate-200 transition-all duration-200 lg:static ${
          collapsed ? "lg:w-[68px]" : "lg:w-[236px]"
        } ${mobileOpen ? "w-[236px] translate-x-0" : "-translate-x-full lg:translate-x-0"}`}
      >
        <div className="h-14 flex items-center justify-between px-3.5 border-b border-slate-200 shrink-0">
          <div className="flex items-center gap-2.5 min-w-0">
            <div className="h-7 w-7 rounded-lg bg-slate-900 text-white flex items-center justify-center font-mono text-xs font-bold shrink-0">
              GW
            </div>
            {!collapsed ? (
              <div className="min-w-0">
                <div className="text-sm font-semibold tracking-tight text-slate-900 truncate">
                  AI Gateway
                </div>
                <div className="text-[11px] text-slate-400 truncate">Control Console</div>
              </div>
            ) : null}
          </div>
          <button
            type="button"
            onClick={() => setMobileOpen(false)}
            aria-label="关闭导航菜单"
            className="p-1 rounded-md text-slate-400 hover:text-slate-700 lg:hidden cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <nav className="flex-1 p-2.5 space-y-1 overflow-y-auto">
          {navItems.map((item) => {
            const Icon = item.icon;
            return (
              <NavLink
                key={item.to}
                to={item.to}
                onClick={() => setMobileOpen(false)}
                title={collapsed ? `${item.label} (${item.subLabel})` : undefined}
                className={({ isActive }) =>
                  `flex items-center gap-3 px-2.5 py-2 rounded-lg text-sm transition-colors ${
                    isActive
                      ? "bg-slate-900 text-white font-medium shadow-xs"
                      : "text-slate-600 hover:bg-slate-100 hover:text-slate-900"
                  } ${collapsed ? "lg:justify-center lg:px-0" : ""}`
                }
              >
                <Icon className="h-4 w-4 shrink-0" />
                {!collapsed ? (
                  <span className="truncate flex-1">{item.label}</span>
                ) : null}
              </NavLink>
            );
          })}
        </nav>

        <div className="hidden lg:flex p-2.5 border-t border-slate-200 justify-end">
          <button
            type="button"
            onClick={toggleCollapsed}
            aria-label={collapsed ? "展开侧边栏" : "收起侧边栏"}
            className="w-full flex items-center justify-center gap-1.5 h-8 rounded-lg text-xs text-slate-500 hover:bg-slate-100 hover:text-slate-800 cursor-pointer"
          >
            {collapsed ? (
              <ChevronRight className="h-4 w-4" />
            ) : (
              <>
                <ChevronLeft className="h-4 w-4" />
                <span>收起导航</span>
              </>
            )}
          </button>
        </div>
      </aside>

      {/* Main viewport */}
      <div className="flex-1 min-w-0 flex flex-col">
        <header className="h-14 bg-white border-b border-slate-200 px-4 lg:px-6 flex items-center justify-between gap-4 shrink-0">
          <div className="flex items-center gap-3 min-w-0">
            <button
              type="button"
              onClick={() => setMobileOpen(true)}
              aria-label="打开导航菜单"
              className="p-1.5 rounded-lg border border-slate-200 text-slate-600 hover:bg-slate-100 lg:hidden cursor-pointer"
            >
              <Menu className="h-4 w-4" />
            </button>
            <div className="flex items-baseline gap-2 min-w-0">
              <h1 className="text-sm font-semibold text-slate-900 m-0 truncate">
                {activeNav.label}
              </h1>
              <span className="hidden sm:inline text-xs text-slate-400 font-mono">
                {activeNav.subLabel}
              </span>
            </div>
          </div>

          <div className="flex items-center gap-3 shrink-0">
            <div
              className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-xs font-medium border ${
                readyStatus === "ready"
                  ? "bg-emerald-50 text-emerald-700 border-emerald-200"
                  : readyStatus === "not_ready"
                    ? "bg-amber-50 text-amber-800 border-amber-200"
                    : "bg-slate-100 text-slate-600 border-slate-200"
              }`}
              title={
                readyStatus === "not_ready" && readyReason
                  ? `网关未就绪: ${readyReason}`
                  : "GET /readyz 实时探针"
              }
            >
              <span
                className={`h-1.5 w-1.5 rounded-full ${
                  readyStatus === "ready"
                    ? "bg-emerald-500"
                    : readyStatus === "not_ready"
                      ? "bg-amber-500 animate-pulse"
                      : "bg-slate-400"
                }`}
              />
              <span>
                {readyStatus === "ready"
                  ? "Gateway Ready"
                  : readyStatus === "not_ready"
                    ? `Degraded (${readyReason ?? "not_ready"})`
                    : "Probing..."}
              </span>
            </div>

            {user ? (
              <div className="hidden sm:flex items-center gap-2 pl-3 border-l border-slate-200 text-xs text-slate-600">
                <span className="font-medium text-slate-800">{user.username}</span>
                <span className="text-slate-400">Admin User</span>
              </div>
            ) : null}

            <button
              type="button"
              onClick={() => void logout()}
              className="inline-flex items-center gap-1.5 h-8 px-2.5 rounded-lg border border-slate-200 bg-white text-xs font-medium text-slate-700 hover:bg-slate-50 cursor-pointer"
            >
              <LogOut className="h-3.5 w-3.5" />
              <span className="hidden sm:inline">退出登录</span>
            </button>
          </div>
        </header>

        <main className="flex-1 p-4 lg:p-6 max-w-[1440px] w-full mx-auto">
          <Outlet />
        </main>
      </div>
    </div>
  );
}
