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
  PanelLeftClose,
  PanelLeftOpen,
  ReceiptText,
  Search,
  Server,
  Sun,
  Terminal,
  Users,
  X,
} from "lucide-react";
import { NavLink, Outlet, useLocation } from "react-router-dom";
import { fetchReadyz, listChannels } from "../api/admin";
import { useAuth } from "../auth/useAuth";
import { CommandPalette } from "../components/CommandPalette";
import { GatewayMark } from "../components/ui/GatewayMark";
import { loadSidebarCollapsed, saveSidebarCollapsed } from "../lib/playgroundSession";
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

function isNavActive(pathname: string, to: string) {
  return pathname === to || pathname.startsWith(`${to}/`);
}

export function ConsoleShell() {
  const { user, logout } = useAuth();
  const { theme, toggleTheme } = useTheme();
  const location = useLocation();
  const [collapsed, setCollapsed] = useState<boolean>(() => loadSidebarCollapsed());
  const [mobileOpen, setMobileOpen] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const mobileOverlay = useAnimatedPresence(mobileOpen, 160);

  const toggleCollapsed = () => {
    setCollapsed((prev) => {
      const next = !prev;
      saveSidebarCollapsed(next);
      return next;
    });
  };

  const navLinkRefs = useRef<Map<string, HTMLAnchorElement>>(new Map());
  const railIndicatorRef = useRef<HTMLSpanElement | null>(null);
  const hasRailPositionedRef = useRef(false);

  const readyzQuery = useQuery({
    queryKey: ["system", "readyz"],
    queryFn: ({ signal }) => fetchReadyz(signal),
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  });

  const channelsQuery = useQuery({
    queryKey: ["channels"],
    queryFn: listChannels,
    staleTime: 30_000,
    retry: false,
  });

  const hasChannelAnomaly = (channelsQuery.data ?? []).some(
    (ch) => ch.circuit_state !== "closed",
  );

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

      const top = activeEl.offsetTop + 9;
      const barHeight = Math.max(12, height - 18);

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

        {/* Collapsible desktop sidebar + mobile drawer */}
        <aside
          aria-label="主导航栏"
          className={`fixed inset-y-0 left-0 z-40 flex flex-col justify-between bg-[var(--bg-rail)] border-r border-[var(--border-hairline)] overflow-x-hidden transition-[width,transform] duration-220 ease-[var(--ease-out)] lg:sticky lg:top-0 lg:h-screen lg:translate-x-0 lg:shadow-none ${
            collapsed ? "lg:w-[60px]" : "lg:w-[216px]"
          } ${
            mobileOpen
              ? "w-60 translate-x-0 shadow-[var(--shadow-elevated)]"
              : "w-60 -translate-x-full"
          }`}
        >
          <div className="flex flex-col items-stretch">
            <div className="h-[52px] flex items-center justify-between px-[14px] border-b border-[var(--border-hairline)] shrink-0">
              <div className="flex items-center gap-2.5 min-w-0">
                <GatewayMark />
                <span
                  className={`text-[13px] font-semibold tracking-tight text-[var(--text-primary)] whitespace-nowrap transition-opacity duration-150 ${
                    collapsed ? "lg:hidden" : ""
                  }`}
                >
                  AI Gateway
                </span>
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

            <nav className="relative flex flex-col gap-1 py-3 px-[11px] w-full">
              <span
                ref={railIndicatorRef}
                aria-hidden="true"
                style={{ opacity: 0 }}
                className="hidden lg:block pointer-events-none absolute left-0 top-0 w-[3px] rounded-r-full bg-[var(--accent-brand)] transition-[transform,height,opacity] duration-220 ease-[var(--ease-spring)]"
              />
              {navItems.map((item) => {
                const Icon = item.icon;
                const showAlertDot = item.to === "/channels" && hasChannelAnomaly;
                const isActive = isNavActive(location.pathname, item.to);
                return (
                  <Tooltip.Root key={item.to} open={collapsed ? undefined : false}>
                    <Tooltip.Trigger asChild>
                      <NavLink
                        ref={(el) => {
                          if (el) navLinkRefs.current.set(item.to, el);
                          else navLinkRefs.current.delete(item.to);
                        }}
                        to={item.to}
                        onClick={() => setMobileOpen(false)}
                        aria-label={item.label}
                        className={`relative flex items-center gap-2.5 h-[38px] px-[10px] rounded-[var(--radius-sm)] text-[13px] font-medium transition-[background-color,color,box-shadow,transform] duration-150 ease-[var(--ease-snap)] active:scale-[0.98] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent-brand-ring)] whitespace-nowrap ${
                          isActive
                            ? "bg-[var(--bg-surface)] text-[var(--accent-brand-text)] shadow-[var(--shadow-control)] font-semibold"
                            : "text-[var(--text-secondary)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-muted)]"
                        }`}
                      >
                        <Icon className="h-[18px] w-[18px] shrink-0" />
                        <span className={collapsed ? "lg:hidden" : ""}>{item.label}</span>
                        {showAlertDot ? (
                          <span
                            aria-hidden="true"
                            className={`h-1.5 w-1.5 rounded-full bg-[var(--status-err)] shrink-0 ${
                              collapsed
                                ? "ml-auto lg:ml-0 lg:absolute lg:top-1.5 lg:right-1.5 lg:ring-2 lg:ring-[var(--bg-rail)]"
                                : "ml-auto"
                            }`}
                          />
                        ) : null}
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

          <div className="flex flex-col gap-1 py-3 px-[11px] border-t border-[var(--border-hairline)]">
            <Tooltip.Root open={collapsed ? undefined : false}>
              <Tooltip.Trigger asChild>
                <button
                  type="button"
                  onClick={toggleCollapsed}
                  aria-label={collapsed ? "展开侧边栏" : "收起侧边栏"}
                  title={collapsed ? "展开侧边栏" : "收起侧边栏"}
                  className={`hidden lg:flex w-full items-center gap-2.5 h-[38px] rounded-[var(--radius-sm)] text-[13px] text-[var(--text-secondary)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-muted)] transition-[background-color,color,transform] duration-150 active:scale-[0.98] cursor-pointer whitespace-nowrap focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent-brand-ring)] ${
                    collapsed ? "justify-center px-0" : "px-[10px]"
                  }`}
                >
                  {collapsed ? (
                    <PanelLeftOpen className="h-[18px] w-[18px] shrink-0" />
                  ) : (
                    <PanelLeftClose className="h-[18px] w-[18px] shrink-0" />
                  )}
                  <span className={collapsed ? "lg:hidden" : ""}>
                    {collapsed ? "展开侧边栏" : "收起侧边栏"}
                  </span>
                </button>
              </Tooltip.Trigger>
              <Tooltip.Portal>
                <Tooltip.Content
                  side="right"
                  sideOffset={10}
                  className="gw-tooltip hidden lg:block z-50 rounded-[var(--radius-xs)] px-2.5 py-1 text-xs font-medium bg-[var(--accent-ink)] text-[var(--accent-ink-contrast)] shadow-[var(--shadow-elevated)]"
                >
                  {collapsed ? "展开侧边栏" : "收起侧边栏"}
                </Tooltip.Content>
              </Tooltip.Portal>
            </Tooltip.Root>

            <Tooltip.Root open={collapsed ? undefined : false}>
              <Tooltip.Trigger asChild>
                <button
                  type="button"
                  onClick={toggleTheme}
                  aria-label={theme === "light" ? "切换深色模式" : "切换浅色模式"}
                  className={`flex w-full items-center gap-2.5 h-[38px] rounded-[var(--radius-sm)] text-[13px] text-[var(--text-secondary)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-muted)] transition-[background-color,color,transform] duration-150 active:scale-[0.98] cursor-pointer whitespace-nowrap focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent-brand-ring)] ${
                    collapsed ? "lg:justify-center lg:px-0 px-[10px]" : "px-[10px]"
                  }`}
                >
                  {theme === "light" ? (
                    <Moon className="h-[18px] w-[18px] shrink-0" />
                  ) : (
                    <Sun className="h-[18px] w-[18px] shrink-0" />
                  )}
                  <span className={collapsed ? "lg:hidden" : ""}>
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
          <header className="sticky top-0 z-20 h-[52px] bg-[var(--bg-header-glass)] backdrop-blur-md border-b border-[var(--border-hairline)] px-4 lg:px-7 flex items-center justify-between gap-4 shrink-0">
            <div className="flex items-center gap-3 min-w-0">
              <button
                type="button"
                onClick={() => setMobileOpen(true)}
                aria-label="打开导航菜单"
                className="p-1.5 rounded-[var(--radius-sm)] gw-control-surface text-[var(--text-secondary)] transition-[background-color,box-shadow,transform] duration-150 active:scale-[0.96] lg:hidden cursor-pointer"
              >
                <Menu className="h-4 w-4" />
              </button>

              <h1 className="text-sm font-semibold tracking-tight text-[var(--text-primary)] m-0 truncate">
                {activeNav.label}
              </h1>

              <button
                type="button"
                onClick={() => setPaletteOpen(true)}
                aria-label="快速跳转命令面板"
                className="hidden md:flex items-center justify-between gap-3 h-8 w-[300px] px-2.5 rounded-[var(--radius-sm)] gw-well text-xs text-[var(--text-muted)] hover:text-[var(--text-secondary)] transition-[color,box-shadow,transform] duration-150 active:scale-[0.99] cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent-brand-ring)]"
              >
                <span className="inline-flex items-center gap-1.5 truncate">
                  <Search className="h-3.5 w-3.5 shrink-0" />
                  <span className="truncate">搜索渠道、模型、密钥或 request_id...</span>
                </span>
                <kbd className="font-mono text-[11px] px-1.5 py-0.5 rounded-[5px] bg-[var(--bg-surface)] shadow-[0_1px_0_rgba(17,17,20,0.12),0_0_0_1px_rgba(17,17,20,0.06)] dark:shadow-[0_1px_0_rgba(0,0,0,0.5),0_0_0_1px_rgba(255,255,255,0.1)] text-[var(--text-secondary)] shrink-0">
                  ⌘K
                </kbd>
              </button>
            </div>

            <div className="flex items-center gap-2.5 shrink-0">
              <div
                className={`inline-flex items-center gap-1.5 h-[26px] px-2.5 rounded-full text-xs font-medium ${
                  readyStatus === "ready"
                    ? "bg-[var(--status-ok-bg)] text-[var(--status-ok)]"
                    : readyStatus === "not_ready"
                      ? "bg-[var(--status-warn-bg)] text-[var(--status-warn)]"
                      : "bg-[var(--bg-well)] text-[var(--text-secondary)]"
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
                aria-label="退出"
                onClick={() => void logout()}
                className="inline-flex items-center gap-1.5 h-8 px-2.5 rounded-[var(--radius-sm)] gw-control-surface text-xs font-medium text-[var(--text-secondary)] hover:text-[var(--text-primary)] transition-[background-color,box-shadow,transform,color] duration-150 active:scale-[0.98] cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent-brand-ring)]"
              >
                <LogOut className="h-3.5 w-3.5" />
                <span className="hidden sm:inline">退出</span>
              </button>
            </div>
          </header>

          <main className="flex-1 px-4 py-5 lg:px-7 max-w-[1440px] w-full mx-auto">
            <Outlet />
          </main>
        </div>

        <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} />
      </div>
    </Tooltip.Provider>
  );
}
