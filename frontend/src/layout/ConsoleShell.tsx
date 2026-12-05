import { useCallback, useLayoutEffect, useRef, useState } from "react";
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
import { useAnimatedPresence } from "../lib/useAnimatedPresence";
import { useTheme } from "../theme/useTheme";

const navItems = [
  { to: "/dashboard", label: "概览", icon: Activity },
  { to: "/channels", label: "渠道管理", icon: Server },
  { to: "/routing", label: "模型路由", icon: Cpu },
  { to: "/tenants", label: "租户配额", icon: Users },
  { to: "/keys", label: "访问密钥", icon: KeyRound },
  { to: "/ledger", label: "调用日志", icon: ReceiptText },
  { to: "/playground", label: "在线测试", icon: Terminal },
] as const;

export function ConsoleShell() {
  const { user, logout } = useAuth();
  const { theme, toggleTheme } = useTheme();
  const location = useLocation();
  const [mobileOpen, setMobileOpen] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const mobileOverlay = useAnimatedPresence(mobileOpen, 160);

  const navLinkRefs = useRef<Map<string, HTMLAnchorElement>>(new Map());
  const railIndicatorRef = useRef<HTMLSpanElement | null>(null);
  const hasRailPositionedRef = useRef(false);

  const readyzQuery = useQuery({
    queryKey: ["system", "readyz"],
    queryFn: ({ signal }) => fetchReadyz(signal),
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  });

  const activeNav = navItems.find((item) => location.pathname.startsWith(item.to)) ?? navItems[0];
  const readyStatus = readyzQuery.data?.status;
  const readyReason = readyzQuery.data?.reason;

  const positionRailIndicator = useCallback(
    (animate: boolean) => {
      const indicator = railIndicatorRef.current;
      const activeEl = navLinkRefs.current.get(activeNav.to);
      if (!indicator || !activeEl) return;

      const height = activeEl.offsetHeight;
      if (height <= 0) {
        indicator.style.opacity = "0";
        return;
      }

      const top = activeEl.offsetTop + 8;
      const barHeight = Math.max(12, height - 16);

      if (!animate) {
        indicator.style.transition = "none";
      } else {
        indicator.style.transition = "";
      }

      indicator.style.height = `${barHeight}px`;
      indicator.style.transform = `translate3d(0, ${top}px, 0)`;
      indicator.style.opacity = "1";

      if (!animate) {
        void indicator.offsetHeight;
        indicator.style.transition = "";
      }
    },
    [activeNav.to],
  );

  useLayoutEffect(() => {
    const animate = hasRailPositionedRef.current;
    positionRailIndicator(animate);
    hasRailPositionedRef.current = true;
  }, [positionRailIndicator]);

  return (
    <Tooltip.Provider delayDuration={180}>
      <div className="min-h-screen flex bg-[var(--bg-canvas)] text-[var(--text-primary)]">
        {/* Mobile overlay */}
        {mobileOverlay.isMounted ? (
          <div
            data-state={mobileOverlay.dataState}
            className={`gw-overlay fixed inset-0 z-30 bg-black/45 backdrop-blur-[2px] lg:hidden ${
              mobileOverlay.dataState === "closed" ? "pointer-events-none" : ""
            }`}
            onClick={() => setMobileOpen(false)}
          />
        ) : null}

        {/* Slim 60px desktop icon rail + mobile drawer */}
        <aside
          aria-label="主导航栏"
          className={`fixed inset-y-0 left-0 z-40 flex flex-col justify-between bg-[var(--bg-rail)] border-r border-[var(--border-hairline)] transition-transform duration-240 ease-[var(--ease-out)] lg:sticky lg:top-0 lg:h-screen lg:w-[60px] lg:translate-x-0 lg:shadow-none ${
            mobileOpen
              ? "w-60 translate-x-0 shadow-[var(--shadow-elevated)]"
              : "w-60 -translate-x-full"
          }`}
        >
          <div className="flex flex-col items-stretch lg:items-center py-3 px-2.5 lg:px-0 gap-4">
            <div className="flex items-center justify-between lg:justify-center px-1.5 lg:px-0">
              <div className="flex items-center gap-2.5">
                <div className="h-[34px] w-[34px] rounded-[var(--radius-sm)] bg-[var(--accent-ink)] text-[var(--accent-ink-contrast)] shadow-[0_1px_2px_rgba(0,0,0,0.2),inset_0_1px_0_rgba(255,255,255,0.16)] flex items-center justify-center font-mono text-xs font-extrabold tracking-tight shrink-0">
                  GW
                </div>
                <span className="text-sm font-bold tracking-tight lg:hidden">AI Gateway</span>
              </div>
              <button
                type="button"
                onClick={() => setMobileOpen(false)}
                aria-label="关闭导航菜单"
                className="p-1.5 rounded-[var(--radius-xs)] text-[var(--text-muted)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-muted)] transition-colors lg:hidden cursor-pointer"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <nav className="relative flex flex-col gap-1.5 lg:items-center w-full">
              <span
                ref={railIndicatorRef}
                aria-hidden="true"
                style={{ opacity: 0 }}
                className="hidden lg:block pointer-events-none absolute left-0 top-0 w-[3px] rounded-r-full bg-[var(--accent-brand)] transition-[transform,height,opacity] duration-220 ease-[var(--ease-spring)]"
              />
              {navItems.map((item) => {
                const Icon = item.icon;
                return (
                  <Tooltip.Root key={item.to}>
                    <Tooltip.Trigger asChild>
                      <NavLink
                        ref={(el) => {
                          if (el) navLinkRefs.current.set(item.to, el);
                          else navLinkRefs.current.delete(item.to);
                        }}
                        to={item.to}
                        onClick={() => setMobileOpen(false)}
                        aria-label={item.label}
                        className={({ isActive }) =>
                          `relative flex items-center gap-3 px-3 py-2.5 lg:px-0 lg:py-0 lg:w-10 lg:h-10 lg:justify-center rounded-[var(--radius-sm)] text-sm font-medium transition-[background-color,color,box-shadow,transform] duration-150 ease-[var(--ease-snap)] active:scale-[0.95] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent-brand-ring)] ${
                            isActive
                              ? "bg-[var(--bg-surface)] text-[var(--accent-brand-text)] shadow-[var(--shadow-control)] font-semibold"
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
                        sideOffset={10}
                        className="gw-tooltip hidden lg:block z-50 rounded-[var(--radius-xs)] px-2.5 py-1 text-xs font-medium bg-[var(--accent-ink)] text-[var(--accent-ink-contrast)] shadow-[var(--shadow-elevated)]"
                      >
                        {item.label}
                      </Tooltip.Content>
                    </Tooltip.Portal>
                  </Tooltip.Root>
                );
              })}
            </nav>
          </div>

          <div className="flex flex-col lg:items-center gap-2 py-3 px-2.5 lg:px-0 border-t border-[var(--border-hairline)] lg:border-t-0">
            <Tooltip.Root>
              <Tooltip.Trigger asChild>
                <button
                  type="button"
                  onClick={toggleTheme}
                  aria-label={theme === "light" ? "切换深色模式" : "切换浅色模式"}
                  className="flex items-center gap-3 px-3 py-2 lg:px-0 lg:py-0 lg:w-10 lg:h-10 lg:justify-center rounded-[var(--radius-sm)] text-sm text-[var(--text-secondary)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-muted)] transition-[background-color,color,transform] duration-150 active:scale-[0.95] cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent-brand-ring)]"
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
                  sideOffset={10}
                  className="gw-tooltip hidden lg:block z-50 rounded-[var(--radius-xs)] px-2.5 py-1 text-xs font-medium bg-[var(--accent-ink)] text-[var(--accent-ink-contrast)] shadow-[var(--shadow-elevated)]"
                >
                  {theme === "light" ? "切换深色模式" : "切换浅色模式"}
                </Tooltip.Content>
              </Tooltip.Portal>
            </Tooltip.Root>
          </div>
        </aside>

        {/* Main viewport */}
        <div className="flex-1 min-w-0 flex flex-col">
          <header className="sticky top-0 z-20 h-[54px] bg-[var(--bg-header-glass)] backdrop-blur-md border-b border-[var(--border-hairline)] px-4 lg:px-6 flex items-center justify-between gap-4 shrink-0">
            <div className="flex items-center gap-3.5 min-w-0">
              <button
                type="button"
                onClick={() => setMobileOpen(true)}
                aria-label="打开导航菜单"
                className="p-1.5 rounded-[var(--radius-sm)] gw-control-surface text-[var(--text-secondary)] transition-[background-color,box-shadow,transform] duration-150 active:scale-[0.96] lg:hidden cursor-pointer"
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
                className="hidden md:flex items-center justify-between gap-4 h-8 w-64 px-2.5 rounded-[var(--radius-sm)] gw-well ring-1 ring-inset ring-[var(--border-hairline)] hover:ring-[var(--border-strong)] text-xs text-[var(--text-muted)] hover:text-[var(--text-secondary)] transition-[color,box-shadow,transform] duration-150 active:scale-[0.99] cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent-brand-ring)]"
              >
                <span className="inline-flex items-center gap-1.5 truncate">
                  <Search className="h-3.5 w-3.5 shrink-0" />
                  <span className="truncate">搜索渠道、模型或密钥...</span>
                </span>
                <kbd className="font-mono text-xs px-1.5 py-0 rounded-[var(--radius-xs)] bg-[var(--bg-surface)] shadow-[var(--shadow-control)] text-[var(--text-secondary)]">
                  ⌘K
                </kbd>
              </button>
            </div>

            <div className="flex items-center gap-2.5 shrink-0">
              <div
                className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-xs font-medium ring-1 ring-inset ${
                  readyStatus === "ready"
                    ? "bg-[var(--status-ok-bg)] text-[var(--status-ok)] ring-[var(--status-ok-border)]"
                    : readyStatus === "not_ready"
                      ? "bg-[var(--status-warn-bg)] text-[var(--status-warn)] ring-[var(--status-warn-border)]"
                      : "bg-[var(--bg-muted)] text-[var(--text-secondary)] ring-[var(--border-hairline)]"
                }`}
                title={
                  readyStatus === "not_ready" && readyReason
                    ? `服务异常: ${readyReason}`
                    : "网关服务健康状态"
                }
              >
                <span
                  className={`h-1.5 w-1.5 rounded-full bg-current ${
                    readyStatus === "not_ready" ? "animate-pulse" : ""
                  }`}
                />
                <span>
                  {readyStatus === "ready"
                    ? "服务正常"
                    : readyStatus === "not_ready"
                      ? `服务异常 (${readyReason ?? "not_ready"})`
                      : "检查中"}
                </span>
              </div>

              <button
                type="button"
                onClick={() => setPaletteOpen(true)}
                aria-label="打开命令搜索"
                className="md:hidden p-1.5 rounded-[var(--radius-sm)] gw-control-surface text-[var(--text-secondary)] transition-[background-color,box-shadow,transform] duration-150 active:scale-[0.96] cursor-pointer"
              >
                <Search className="h-4 w-4" />
              </button>

              <button
                type="button"
                onClick={toggleTheme}
                aria-label={theme === "light" ? "切换深色" : "切换浅色"}
                className="lg:hidden p-1.5 rounded-[var(--radius-sm)] gw-control-surface text-[var(--text-secondary)] transition-[background-color,box-shadow,transform] duration-150 active:scale-[0.96] cursor-pointer"
              >
                {theme === "light" ? <Moon className="h-4 w-4" /> : <Sun className="h-4 w-4" />}
              </button>

              {user ? (
                <div className="hidden sm:flex items-center gap-2 pl-2.5 border-l border-[var(--border-hairline)] text-xs text-[var(--text-secondary)]">
                  <span className="font-medium text-[var(--text-primary)]">{user.username}</span>
                </div>
              ) : null}

              <button
                type="button"
                onClick={() => void logout()}
                className="inline-flex items-center gap-1.5 h-8 px-2.5 rounded-[var(--radius-sm)] gw-control-surface text-xs font-medium text-[var(--text-secondary)] hover:text-[var(--text-primary)] transition-[background-color,box-shadow,transform,color] duration-150 active:scale-[0.98] cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent-brand-ring)]"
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
