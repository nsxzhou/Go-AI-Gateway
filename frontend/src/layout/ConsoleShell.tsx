import { useState } from "react";
import * as Tooltip from "@radix-ui/react-tooltip";
import { useQuery } from "@tanstack/react-query";
import {
  Activity,
  Cpu,
  KeyRound,
  LogOut,
  Menu,
  Moon,
  ReceiptText,
  Search,
  Server,
  Sun,
  Terminal,
  Users,
  X,
} from "lucide-react";
import { NavLink, Outlet, useLocation } from "react-router-dom";
import { fetchReadyz } from "../api/admin";
import { useAuth } from "../auth/useAuth";
import { CommandPalette } from "../components/CommandPalette";
import { useTheme } from "../theme/useTheme";

const navItems = [
  { to: "/dashboard", label: "总览", icon: Activity },
  { to: "/channels", label: "渠道", icon: Server },
  { to: "/routing", label: "模型与路由", icon: Cpu },
  { to: "/tenants", label: "租户与配额", icon: Users },
  { to: "/keys", label: "虚拟密钥", icon: KeyRound },
  { to: "/ledger", label: "消费账本", icon: ReceiptText },
  { to: "/playground", label: "调试台", icon: Terminal },
] as const;

export function ConsoleShell() {
  const { user, logout } = useAuth();
  const { theme, toggleTheme } = useTheme();
  const location = useLocation();
  const [mobileOpen, setMobileOpen] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);

  const readyzQuery = useQuery({
    queryKey: ["system", "readyz"],
    queryFn: ({ signal }) => fetchReadyz(signal),
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  });

  const activeNav = navItems.find((item) => location.pathname.startsWith(item.to)) ?? navItems[0];
  const readyStatus = readyzQuery.data?.status;
  const readyReason = readyzQuery.data?.reason;

  return (
    <Tooltip.Provider delayDuration={180}>
      <div className="min-h-screen flex bg-[var(--bg-canvas)] text-[var(--text-primary)]">
        {/* Mobile overlay */}
        {mobileOpen ? (
          <div
            className="fixed inset-0 z-30 bg-black/40 lg:hidden"
            onClick={() => setMobileOpen(false)}
          />
        ) : null}

        {/* Slim 60px desktop icon rail + mobile drawer */}
        <aside
          aria-label="主导航栏"
          className={`fixed inset-y-0 left-0 z-40 flex flex-col justify-between bg-[var(--bg-rail)] border-r border-[var(--border-subtle)] transition-transform duration-200 lg:sticky lg:top-0 lg:h-screen lg:w-[60px] lg:translate-x-0 ${
            mobileOpen ? "w-60 translate-x-0" : "w-60 -translate-x-full"
          }`}
        >
          <div className="flex flex-col items-stretch lg:items-center py-3 px-2.5 lg:px-0 gap-4">
            <div className="flex items-center justify-between lg:justify-center px-1.5 lg:px-0">
              <div className="flex items-center gap-2.5">
                <div className="h-[34px] w-[34px] rounded-[7px] bg-[var(--accent-ink)] text-[var(--accent-ink-contrast)] flex items-center justify-center font-mono text-xs font-extrabold shrink-0">
                  GW
                </div>
                <span className="text-sm font-bold tracking-tight lg:hidden">AI Gateway</span>
              </div>
              <button
                type="button"
                onClick={() => setMobileOpen(false)}
                aria-label="关闭导航菜单"
                className="p-1.5 rounded-md text-[var(--text-muted)] hover:text-[var(--text-primary)] lg:hidden cursor-pointer"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <nav className="flex flex-col gap-1.5 lg:items-center w-full">
              {navItems.map((item) => {
                const Icon = item.icon;
                return (
                  <Tooltip.Root key={item.to}>
                    <Tooltip.Trigger asChild>
                      <NavLink
                        to={item.to}
                        onClick={() => setMobileOpen(false)}
                        aria-label={item.label}
                        className={({ isActive }) =>
                          `relative flex items-center gap-3 px-3 py-2.5 lg:px-0 lg:py-0 lg:w-10 lg:h-10 lg:justify-center rounded-[7px] text-sm font-medium transition-colors ${
                            isActive
                              ? "bg-[var(--bg-surface)] text-[var(--accent-brand-text)] shadow-[var(--shadow-surface)] before:content-[''] before:absolute before:left-0 before:top-2 before:bottom-2 before:w-[2px] before:rounded-full before:bg-[var(--accent-brand)]"
                              : "text-[var(--text-secondary)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-muted)]"
                          }`
                        }
                      >
                        <Icon className="h-[18px] w-[18px] shrink-0" />
                        <span className="lg:hidden">{item.label}</span>
                      </NavLink>
                    </Tooltip.Trigger>
                    <Tooltip.Portal>
                      <Tooltip.Content
                        side="right"
                        sideOffset={8}
                        className="hidden lg:block z-50 rounded-md px-2.5 py-1 text-xs font-medium bg-[var(--accent-ink)] text-[var(--accent-ink-contrast)] shadow-md"
                      >
                        {item.label}
                      </Tooltip.Content>
                    </Tooltip.Portal>
                  </Tooltip.Root>
                );
              })}
            </nav>
          </div>

          <div className="flex flex-col lg:items-center gap-2 py-3 px-2.5 lg:px-0 border-t border-[var(--border-subtle)] lg:border-t-0">
            <Tooltip.Root>
              <Tooltip.Trigger asChild>
                <button
                  type="button"
                  onClick={toggleTheme}
                  aria-label={theme === "light" ? "切换深色模式" : "切换浅色模式"}
                  className="flex items-center gap-3 px-3 py-2 lg:px-0 lg:py-0 lg:w-10 lg:h-10 lg:justify-center rounded-[7px] text-sm text-[var(--text-secondary)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-muted)] cursor-pointer"
                >
                  {theme === "light" ? (
                    <Moon className="h-[17px] w-[17px] shrink-0" />
                  ) : (
                    <Sun className="h-[17px] w-[17px] shrink-0" />
                  )}
                  <span className="lg:hidden">
                    {theme === "light" ? "深色模式" : "浅色模式"}
                  </span>
                </button>
              </Tooltip.Trigger>
              <Tooltip.Portal>
                <Tooltip.Content
                  side="right"
                  sideOffset={8}
                  className="hidden lg:block z-50 rounded-md px-2.5 py-1 text-xs font-medium bg-[var(--accent-ink)] text-[var(--accent-ink-contrast)] shadow-md"
                >
                  {theme === "light" ? "切换深色模式" : "切换浅色模式"}
                </Tooltip.Content>
              </Tooltip.Portal>
            </Tooltip.Root>
          </div>
        </aside>

        {/* Main viewport */}
        <div className="flex-1 min-w-0 flex flex-col">
          <header className="sticky top-0 z-20 h-[54px] bg-[var(--bg-surface)] border-b border-[var(--border-subtle)] px-4 lg:px-6 flex items-center justify-between gap-4 shrink-0">
            <div className="flex items-center gap-3.5 min-w-0">
              <button
                type="button"
                onClick={() => setMobileOpen(true)}
                aria-label="打开导航菜单"
                className="p-1.5 rounded-lg border border-[var(--border-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-muted)] lg:hidden cursor-pointer"
              >
                <Menu className="h-4 w-4" />
              </button>

              <h1 className="text-sm font-bold tracking-tight text-[var(--text-primary)] m-0 truncate">
                {activeNav.label}
              </h1>

              <button
                type="button"
                onClick={() => setPaletteOpen(true)}
                aria-label="快速跳转命令面板"
                className="hidden md:flex items-center justify-between gap-4 h-8 w-64 px-2.5 rounded-[7px] border border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-xs text-[var(--text-muted)] hover:border-[var(--border-strong)] hover:text-[var(--text-secondary)] transition-colors cursor-pointer"
              >
                <span className="inline-flex items-center gap-1.5 truncate">
                  <Search className="h-3.5 w-3.5 shrink-0" />
                  <span className="truncate">跳转渠道、模型或密钥...</span>
                </span>
                <kbd className="font-mono text-xs px-1.5 py-0 rounded bg-[var(--bg-surface)] border border-[var(--border-subtle)] text-[var(--text-secondary)]">
                  ⌘K
                </kbd>
              </button>
            </div>

            <div className="flex items-center gap-2.5 shrink-0">
              <div
                className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-xs font-semibold ${
                  readyStatus === "ready"
                    ? "bg-[var(--status-ok-bg)] text-[var(--status-ok)]"
                    : readyStatus === "not_ready"
                      ? "bg-[var(--status-warn-bg)] text-[var(--status-warn)]"
                      : "bg-[var(--bg-muted)] text-[var(--text-secondary)]"
                }`}
                title={
                  readyStatus === "not_ready" && readyReason
                    ? `未就绪: ${readyReason}`
                    : "网关就绪状态"
                }
              >
                <span
                  className={`h-1.5 w-1.5 rounded-full bg-current ${
                    readyStatus === "not_ready" ? "animate-pulse" : ""
                  }`}
                />
                <span>
                  {readyStatus === "ready"
                    ? "运行正常"
                    : readyStatus === "not_ready"
                      ? `状态异常 (${readyReason ?? "not_ready"})`
                      : "探测中"}
                </span>
              </div>

              <button
                type="button"
                onClick={() => setPaletteOpen(true)}
                aria-label="打开命令搜索"
                className="md:hidden p-1.5 rounded-lg border border-[var(--border-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-muted)] cursor-pointer"
              >
                <Search className="h-4 w-4" />
              </button>

              <button
                type="button"
                onClick={toggleTheme}
                aria-label={theme === "light" ? "切换深色" : "切换浅色"}
                className="lg:hidden p-1.5 rounded-lg border border-[var(--border-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-muted)] cursor-pointer"
              >
                {theme === "light" ? <Moon className="h-4 w-4" /> : <Sun className="h-4 w-4" />}
              </button>

              {user ? (
                <div className="hidden sm:flex items-center gap-2 pl-2.5 border-l border-[var(--border-subtle)] text-xs text-[var(--text-secondary)]">
                  <span className="font-medium text-[var(--text-primary)]">{user.username}</span>
                </div>
              ) : null}

              <button
                type="button"
                onClick={() => void logout()}
                className="inline-flex items-center gap-1.5 h-8 px-2.5 rounded-[7px] border border-[var(--border-subtle)] bg-[var(--bg-surface)] text-xs font-medium text-[var(--text-secondary)] hover:bg-[var(--bg-surface-hover)] hover:text-[var(--text-primary)] cursor-pointer"
              >
                <LogOut className="h-3.5 w-3.5" />
                <span className="hidden sm:inline">退出</span>
              </button>
            </div>
          </header>

          <main className="flex-1 px-4 py-5 lg:px-6 max-w-[1440px] w-full mx-auto">
            <Outlet />
          </main>
        </div>

        <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} />
      </div>
    </Tooltip.Provider>
  );
}
