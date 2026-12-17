import { useEffect, useMemo, useState, type KeyboardEvent } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Activity,
  ArrowRight,
  Cpu,
  KeyRound,
  Moon,
  Plus,
  ReceiptText,
  RotateCcw,
  Search,
  Server,
  Sun,
  Terminal,
  Users,
} from "lucide-react";
import { useNavigate } from "react-router-dom";
import {
  listChannels,
  listModels,
  listTenants,
  listVirtualKeys,
  resetChannelCircuit,
} from "../api/admin";
import type { LedgerRow, PaginatedEnvelope } from "../api/types";
import { useAnimatedPresence } from "../lib/useAnimatedPresence";
import { useTheme } from "../theme/useTheme";

interface PaletteItem {
  id: string;
  group: string;
  title: string;
  subtitle?: string;
  to?: string;
  action?: () => void | Promise<void>;
  icon: typeof Activity;
}

const pageItems: PaletteItem[] = [
  { id: "nav-dashboard", group: "页面", title: "概览", subtitle: "实时请求、耗时与渠道健康", to: "/dashboard", icon: Activity },
  { id: "nav-channels", group: "页面", title: "渠道管理", subtitle: "上游接口地址与熔断控制", to: "/channels", icon: Server },
  { id: "nav-routing", group: "页面", title: "模型路由", subtitle: "对外模型与权重线路", to: "/routing", icon: Cpu },
  { id: "nav-tenants", group: "页面", title: "租户配额", subtitle: "配额池与 TPM 速率上限", to: "/tenants", icon: Users },
  { id: "nav-keys", group: "页面", title: "访问密钥", subtitle: "密钥管理与可用模型授权", to: "/keys", icon: KeyRound },
  { id: "nav-ledger", group: "页面", title: "调用日志", subtitle: "请求明细与 Token 用量查询", to: "/ledger", icon: ReceiptText },
  { id: "nav-playground", group: "页面", title: "在线测试", subtitle: "双协议对话测试与报文检查", to: "/playground", icon: Terminal },
];

export function CommandPalette({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { theme, toggleTheme } = useTheme();
  const [query, setQuery] = useState("");
  const [activeIndex, setActiveIndex] = useState(0);
  const { isMounted, dataState } = useAnimatedPresence(open, 130);

  const channelsQuery = useQuery({
    queryKey: ["channels"],
    queryFn: listChannels,
    enabled: open,
  });
  const modelsQuery = useQuery({
    queryKey: ["models"],
    queryFn: listModels,
    enabled: open,
  });
  const tenantsQuery = useQuery({
    queryKey: ["tenants"],
    queryFn: listTenants,
    enabled: open,
  });
  const keysQuery = useQuery({
    queryKey: ["virtual-keys", "all"],
    queryFn: () => listVirtualKeys(),
    enabled: open,
  });

  const resetCircuitMutation = useMutation({
    mutationFn: (channelId: string) => resetChannelCircuit(channelId),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["channels"] });
      void queryClient.invalidateQueries({ queryKey: ["dashboard"] });
    },
  });

  useEffect(() => {
    const onKeyDown = (e: globalThis.KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        onOpenChange(!open);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [open, onOpenChange]);

  const cachedLedgerRows = useMemo(() => {
    if (!open) return [];
    const entries = queryClient.getQueriesData<PaginatedEnvelope<LedgerRow>>({
      queryKey: ["ledger"],
    });
    const seen = new Set<string>();
    const rows: LedgerRow[] = [];
    for (const [, data] of entries) {
      for (const row of data?.data ?? []) {
        if (!seen.has(row.request_id)) {
          seen.add(row.request_id);
          rows.push(row);
        }
      }
    }
    return rows;
  }, [open, queryClient]);

  const quickActions = useMemo<PaletteItem[]>(() => {
    const actions: PaletteItem[] = [
      {
        id: "act-theme",
        group: "快捷操作",
        title: theme === "light" ? "切换深色模式" : "切换浅色模式",
        subtitle: "立即切换控制台主题色板",
        action: () => toggleTheme(),
        icon: theme === "light" ? Moon : Sun,
      },
      {
        id: "act-new-channel",
        group: "快捷操作",
        title: "新建上游渠道",
        subtitle: "创建上游渠道并导入模型",
        to: "/channels?new=1",
        icon: Plus,
      },
      {
        id: "act-errors-ledger",
        group: "快捷操作",
        title: "排查异常调用日志 (5xx)",
        subtitle: "跳转到 5xx 状态筛选视图",
        to: "/ledger?status=5xx",
        icon: ReceiptText,
      },
    ];

    for (const ch of channelsQuery.data ?? []) {
      if (ch.circuit_state !== "closed") {
        actions.unshift({
          id: `act-reset-${ch.id}`,
          group: "快捷操作",
          title: `重置渠道熔断：${ch.name}`,
          subtitle:
            ch.circuit_state === "open"
              ? "当前已熔断 · 点击立即恢复"
              : `当前半开探测 · 连续失败 ${ch.consecutive_failures}`,
          action: async () => {
            await resetCircuitMutation.mutateAsync(ch.id);
          },
          icon: RotateCcw,
        });
      }
    }
    return actions;
  }, [channelsQuery.data, resetCircuitMutation, theme, toggleTheme]);

  const allItems = useMemo<PaletteItem[]>(() => {
    const dynamic: PaletteItem[] = [];
    for (const ch of channelsQuery.data ?? []) {
      dynamic.push({
        id: `ch-${ch.id}`,
        group: "渠道",
        title: ch.name,
        subtitle: ch.base_url,
        to: `/channels?q=${encodeURIComponent(ch.name)}`,
        icon: Server,
      });
    }
    for (const m of modelsQuery.data ?? []) {
      dynamic.push({
        id: `m-${m.id}`,
        group: "对外模型",
        title: m.name,
        subtitle: m.enabled ? "已启用" : "已停用",
        to: `/routing?model=${encodeURIComponent(m.id)}`,
        icon: Cpu,
      });
    }
    for (const t of tenantsQuery.data ?? []) {
      dynamic.push({
        id: `t-${t.id}`,
        group: "租户",
        title: t.name,
        subtitle: t.status === "active" ? "启用" : "停用",
        to: `/tenants?q=${encodeURIComponent(t.name)}`,
        icon: Users,
      });
    }
    for (const vk of keysQuery.data ?? []) {
      dynamic.push({
        id: `vk-${vk.id}`,
        group: "访问密钥",
        title: vk.name,
        subtitle: vk.key_prefix,
        to: `/keys?q=${encodeURIComponent(vk.key_prefix)}`,
        icon: KeyRound,
      });
    }
    for (const row of cachedLedgerRows) {
      dynamic.push({
        id: `req-${row.request_id}`,
        group: "最近请求",
        title: row.request_id,
        subtitle: `${row.model_name} · HTTP ${row.http_status}`,
        to: `/ledger?highlight=${encodeURIComponent(row.request_id)}`,
        icon: ReceiptText,
      });
    }
    return [...pageItems, ...quickActions, ...dynamic];
  }, [
    cachedLedgerRows,
    channelsQuery.data,
    keysQuery.data,
    modelsQuery.data,
    quickActions,
    tenantsQuery.data,
  ]);

  const filtered = useMemo(() => {
    const trimmed = query.trim();
    const kw = trimmed.toLowerCase();
    if (!kw) {
      const abnormalActions = quickActions.filter((a) => a.id.startsWith("act-reset-"));
      return [...abnormalActions, ...pageItems, ...quickActions.filter((a) => !a.id.startsWith("act-reset-"))];
    }

    const matches = allItems.filter(
      (item) =>
        item.title.toLowerCase().includes(kw) ||
        (item.subtitle?.toLowerCase().includes(kw) ?? false) ||
        item.group.toLowerCase().includes(kw),
    );

    const looksLikeRequestId =
      !/\s/.test(trimmed) &&
      (kw.startsWith("req") || trimmed.length >= 10) &&
      !matches.some((m) => m.id === `req-${trimmed}`);

    if (looksLikeRequestId) {
      matches.unshift({
        id: `jump-req-${trimmed}`,
        group: "Request ID 定位",
        title: `在调用日志中定位：${trimmed}`,
        subtitle: "跳转 /ledger 并尝试高亮请求详情",
        to: `/ledger?highlight=${encodeURIComponent(trimmed)}`,
        icon: ReceiptText,
      });
    }

    return matches.slice(0, 14);
  }, [allItems, query, quickActions]);

  const handleOpenChange = (next: boolean) => {
    if (!next) {
      setQuery("");
      setActiveIndex(0);
    }
    onOpenChange(next);
  };

  const selectItem = (item: PaletteItem) => {
    handleOpenChange(false);
    if (item.action) {
      void item.action();
    } else if (item.to) {
      navigate(item.to);
    }
  };

  const safeActiveIndex =
    filtered.length === 0 ? 0 : Math.min(activeIndex, filtered.length - 1);

  const onInputKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      if (filtered.length > 0) {
        setActiveIndex((i) => (i + 1) % filtered.length);
      }
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      if (filtered.length > 0) {
        setActiveIndex((i) => (i - 1 + filtered.length) % filtered.length);
      }
    } else if (e.key === "Enter" && filtered[safeActiveIndex]) {
      e.preventDefault();
      selectItem(filtered[safeActiveIndex]);
    }
  };

  return (
    <Dialog.Root open={open} onOpenChange={handleOpenChange}>
      {isMounted ? (
        <Dialog.Portal forceMount>
          <Dialog.Overlay
            forceMount
            data-state={dataState}
            className={`gw-overlay fixed inset-0 z-50 bg-black/45 backdrop-blur-[2px] ${
              dataState === "closed" ? "pointer-events-none" : ""
            }`}
          />
          <Dialog.Content
            forceMount
            data-state={dataState}
            aria-label="全局命令跳转"
            className={`gw-palette gw-panel-elevated fixed left-1/2 top-[16vh] z-50 w-[calc(100%-2rem)] max-w-lg rounded-[var(--radius-lg)] overflow-hidden focus:outline-none ${
              dataState === "closed" ? "pointer-events-none" : ""
            }`}
          >
            <Dialog.Title className="sr-only">快速跳转与运维指令</Dialog.Title>
            <Dialog.Description className="sr-only">
              搜索页面、渠道、模型、租户、访问密钥、request_id 或执行快捷运维操作
            </Dialog.Description>
            <div className="flex items-center gap-2.5 px-4 h-12 border-b border-[var(--border-hairline)]">
              <Search className="h-4 w-4 text-[var(--text-muted)] shrink-0" />
              <input
                autoFocus
                type="text"
                value={query}
                onChange={(e) => {
                  setQuery(e.target.value);
                  setActiveIndex(0);
                }}
                onKeyDown={onInputKeyDown}
                placeholder="搜索页面、渠道、模型、request_id 或快捷操作..."
                className="w-full bg-transparent text-base sm:text-sm text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus:outline-none"
              />
              <kbd className="hidden sm:inline-flex items-center px-1.5 py-0.5 text-xs font-mono rounded-[var(--radius-xs)] bg-[var(--bg-well)] text-[var(--text-secondary)]">
                ESC
              </kbd>
            </div>

            <div className="max-h-[440px] overflow-y-auto p-2 space-y-0.5">
              {filtered.length === 0 ? (
                <div className="py-8 text-center text-xs text-[var(--text-muted)]">
                  未找到匹配项
                </div>
              ) : (
                filtered.map((item, idx) => {
                  const Icon = item.icon;
                  const isActive = idx === safeActiveIndex;
                  return (
                    <button
                      key={item.id}
                      type="button"
                      onMouseEnter={() => setActiveIndex(idx)}
                      onClick={() => selectItem(item)}
                      className={`w-full flex items-center justify-between gap-3 px-3 py-2 rounded-[var(--radius-sm)] text-left transition-colors duration-100 cursor-pointer ${
                        isActive
                          ? "bg-[var(--accent-brand-soft)] text-[var(--accent-brand-text)] shadow-[inset_2px_0_0_var(--accent-brand)]"
                          : "text-[var(--text-primary)] hover:bg-[var(--bg-surface-hover)]"
                      }`}
                    >
                      <div className="flex items-center gap-3 min-w-0">
                        <Icon className="h-4 w-4 shrink-0 opacity-85" />
                        <div className="min-w-0">
                          <div className="text-sm font-medium truncate">{item.title}</div>
                          {item.subtitle ? (
                            <div
                              className={`text-xs font-mono truncate ${
                                isActive
                                  ? "text-[var(--text-primary)] opacity-85"
                                  : "text-[var(--text-muted)]"
                              }`}
                            >
                              {item.subtitle}
                            </div>
                          ) : null}
                        </div>
                      </div>
                      <div className="flex items-center gap-2 shrink-0">
                        <span
                          className={`text-xs ${
                            isActive
                              ? "text-[var(--text-primary)] opacity-85"
                              : "text-[var(--text-muted)]"
                          }`}
                        >
                          {item.group}
                        </span>
                        <ArrowRight className="h-3.5 w-3.5 opacity-60" />
                      </div>
                    </button>
                  );
                })
              )}
            </div>
          </Dialog.Content>
        </Dialog.Portal>
      ) : null}
    </Dialog.Root>
  );
}
