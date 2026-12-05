import { lazy, Suspense, useEffect, useMemo, useState, type CSSProperties } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, CheckCircle2, Circle, Plus, RefreshCw, RotateCcw, Server } from "lucide-react";
import { Link, useNavigate } from "react-router-dom";
import type { EChartsCoreOption } from "echarts/core";
import {
  fetchDashboardSummary,
  listModels,
  resetChannelCircuit,
  updateChannel,
} from "../api/admin";
import { ApiClientError } from "../api/client";
import type { Channel, DashboardWindow } from "../api/types";
import { CircuitStateBadge, ProtocolModeBadge } from "../components/ui/Badge";
import { Button } from "../components/ui/Button";
import { ActionNotice, EmptyState, ErrorBanner, SkeletonRows } from "../components/ui/Feedback";
import { SegmentedControl, SwitchToggle } from "../components/ui/FormFields";
import {
  formatBucketLabel,
  formatCompactTokens,
  formatMs,
  formatNumber,
  formatPercent,
  formatRelativeUntil,
} from "../lib/format";
import { useTheme } from "../theme/useTheme";

const EChartsPanel = lazy(() => import("../components/charts/EChartsPanel"));

const windows: Array<{ value: DashboardWindow; label: string }> = [
  { value: "1h", label: "1h" },
  { value: "24h", label: "24h" },
  { value: "7d", label: "7d" },
];

function usePageVisible(): boolean {
  const [visible, setVisible] = useState<boolean>(
    typeof document === "undefined" ? true : document.visibilityState !== "hidden",
  );
  useEffect(() => {
    const onChange = () => setVisible(document.visibilityState !== "hidden");
    document.addEventListener("visibilitychange", onChange);
    return () => document.removeEventListener("visibilitychange", onChange);
  }, []);
  return visible;
}

export function DashboardPage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const { theme } = useTheme();
  const [windowRange, setWindowRange] = useState<DashboardWindow>("1h");
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [resettingId, setResettingId] = useState<string | null>(null);
  const [togglingId, setTogglingId] = useState<string | null>(null);
  const [actionMsg, setActionMsg] = useState<{ tone: "ok" | "err"; text: string } | null>(null);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const isVisible = usePageVisible();

  const summaryQuery = useQuery({
    queryKey: ["dashboard", "summary", windowRange],
    queryFn: () => fetchDashboardSummary(windowRange),
    refetchInterval: autoRefresh && isVisible ? 15_000 : false,
  });

  const modelsQuery = useQuery({
    queryKey: ["models"],
    queryFn: listModels,
  });

  const channels = useMemo(() => summaryQuery.data?.channels ?? [], [summaryQuery.data?.channels]);
  const models = useMemo(() => modelsQuery.data ?? [], [modelsQuery.data]);

  const hasOpenCircuit = useMemo(
    () => channels.some((c) => c.circuit_state === "open"),
    [channels],
  );

  useEffect(() => {
    if (!hasOpenCircuit) return;
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [hasOpenCircuit]);

  const resetMutation = useMutation({
    mutationFn: (channel: Channel) => resetChannelCircuit(channel.id),
    onMutate: (channel) => {
      setResettingId(channel.id);
      setActionMsg(null);
    },
    onSuccess: (updated) => {
      setActionMsg({ tone: "ok", text: `已恢复渠道 "${updated.name}" 熔断状态` });
      void queryClient.invalidateQueries({ queryKey: ["dashboard"] });
      void queryClient.invalidateQueries({ queryKey: ["channels"] });
    },
    onError: (err) => {
      setActionMsg({
        tone: "err",
        text: err instanceof ApiClientError ? err.message : "重置熔断失败",
      });
    },
    onSettled: () => setResettingId(null),
  });

  const toggleChannelMutation = useMutation({
    mutationFn: (channel: Channel) => updateChannel(channel.id, { enabled: !channel.enabled }),
    onMutate: (channel) => {
      setTogglingId(channel.id);
      setActionMsg(null);
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["dashboard"] });
      void queryClient.invalidateQueries({ queryKey: ["channels"] });
    },
    onError: (err) => {
      setActionMsg({
        tone: "err",
        text: err instanceof ApiClientError ? err.message : "切换渠道状态失败",
      });
    },
    onSettled: () => setTogglingId(null),
  });

  const chartTheme = useMemo(
    () =>
      theme === "dark"
        ? {
            bar: "#71717a",
            err: "#f87171",
            errAreaTop: "rgba(248, 113, 113, 0.22)",
            errAreaBottom: "rgba(248, 113, 113, 0.0)",
            ttft: "#60a5fa",
            ttftAreaTop: "rgba(96, 165, 250, 0.24)",
            ttftAreaBottom: "rgba(96, 165, 250, 0.0)",
            e2e: "#fbbf24",
            e2eAreaTop: "rgba(251, 191, 36, 0.18)",
            e2eAreaBottom: "rgba(251, 191, 36, 0.0)",
            tokens: "#3b82f6",
            axis: "#8b8b96",
            grid: "rgba(255,255,255,0.065)",
            line: "rgba(255,255,255,0.12)",
            tooltipBg: "rgba(27, 27, 31, 0.92)",
            tooltipBorder: "rgba(255, 255, 255, 0.14)",
            tooltipText: "#f4f4f5",
            tooltipShadow: "0 12px 28px rgba(0, 0, 0, 0.55)",
          }
        : {
            bar: "#27272a",
            err: "#dc2626",
            errAreaTop: "rgba(220, 38, 38, 0.14)",
            errAreaBottom: "rgba(220, 38, 38, 0.0)",
            ttft: "#2563eb",
            ttftAreaTop: "rgba(37, 99, 235, 0.18)",
            ttftAreaBottom: "rgba(37, 99, 235, 0.0)",
            e2e: "#b45309",
            e2eAreaTop: "rgba(180, 83, 9, 0.14)",
            e2eAreaBottom: "rgba(180, 83, 9, 0.0)",
            tokens: "#2563eb",
            axis: "#666560",
            grid: "rgba(20,20,19,0.065)",
            line: "rgba(20,20,19,0.12)",
            tooltipBg: "rgba(255, 255, 255, 0.95)",
            tooltipBorder: "rgba(20, 20, 19, 0.12)",
            tooltipText: "#141413",
            tooltipShadow: "0 10px 26px rgba(20, 20, 19, 0.12)",
          },
    [theme],
  );

  const sharedTooltip = useMemo(
    () => ({
      trigger: "axis" as const,
      backgroundColor: chartTheme.tooltipBg,
      borderColor: chartTheme.tooltipBorder,
      borderWidth: 1,
      padding: [8, 12],
      textStyle: {
        color: chartTheme.tooltipText,
        fontSize: 12,
        fontFamily: '"Inter Variable", "Inter", sans-serif',
      },
      extraCssText: `border-radius: 10px; box-shadow: ${chartTheme.tooltipShadow}; backdrop-filter: blur(8px); font-variant-numeric: tabular-nums;`,
    }),
    [chartTheme],
  );

  const series = useMemo(() => summaryQuery.data?.series ?? [], [summaryQuery.data?.series]);
  const labels = useMemo(
    () => series.map((pt) => formatBucketLabel(pt.bucket_start, windowRange)),
    [series, windowRange],
  );

  const trafficOption = useMemo<EChartsCoreOption>(
    () => ({
      animationDuration: 320,
      animationDurationUpdate: 260,
      animationEasing: "cubicOut",
      tooltip: sharedTooltip,
      legend: {
        data: ["请求数", "异常 (≥400)"],
        bottom: 0,
        itemWidth: 12,
        itemHeight: 8,
        textStyle: { fontSize: 12, color: chartTheme.axis },
      },
      grid: { top: 14, left: 42, right: 34, bottom: 44 },
      xAxis: {
        type: "category",
        data: labels,
        axisLabel: { fontSize: 11.5, color: chartTheme.axis },
        axisLine: { lineStyle: { color: chartTheme.line } },
        axisTick: { show: false },
      },
      yAxis: [
        {
          type: "value",
          minInterval: 1,
          axisLabel: { fontSize: 11.5, color: chartTheme.axis },
          splitLine: { lineStyle: { color: chartTheme.grid, type: "dashed" } },
        },
        {
          type: "value",
          minInterval: 1,
          axisLabel: { fontSize: 11.5, color: chartTheme.err },
          splitLine: { show: false },
        },
      ],
      series: [
        {
          name: "请求数",
          type: "bar",
          yAxisIndex: 0,
          barMaxWidth: 16,
          itemStyle: { color: chartTheme.bar, borderRadius: [4, 4, 0, 0] },
          data: series.map((p) => p.requests),
        },
        {
          name: "异常 (≥400)",
          type: "line",
          yAxisIndex: 1,
          smooth: true,
          symbol: "circle",
          symbolSize: 5,
          showSymbol: false,
          itemStyle: { color: chartTheme.err },
          lineStyle: { width: 2, color: chartTheme.err },
          areaStyle: {
            color: {
              type: "linear",
              x: 0,
              y: 0,
              x2: 0,
              y2: 1,
              colorStops: [
                { offset: 0, color: chartTheme.errAreaTop },
                { offset: 1, color: chartTheme.errAreaBottom },
              ],
            },
          },
          data: series.map((p) => p.errors),
        },
      ],
    }),
    [labels, series, chartTheme, sharedTooltip],
  );

  const tokensOption = useMemo<EChartsCoreOption>(
    () => ({
      animationDuration: 320,
      animationDurationUpdate: 260,
      animationEasing: "cubicOut",
      tooltip: sharedTooltip,
      legend: {
        data: ["Token 用量"],
        bottom: 0,
        itemWidth: 12,
        itemHeight: 8,
        textStyle: { fontSize: 12, color: chartTheme.axis },
      },
      grid: { top: 14, left: 48, right: 14, bottom: 44 },
      xAxis: {
        type: "category",
        data: labels,
        axisLabel: { fontSize: 11.5, color: chartTheme.axis },
        axisLine: { lineStyle: { color: chartTheme.line } },
        axisTick: { show: false },
      },
      yAxis: {
        type: "value",
        axisLabel: {
          fontSize: 11.5,
          color: chartTheme.axis,
          formatter: (val: number) => (val >= 1000 ? `${Math.round(val / 1000)}k` : String(val)),
        },
        splitLine: { lineStyle: { color: chartTheme.grid, type: "dashed" } },
      },
      series: [
        {
          name: "Token 用量",
          type: "bar",
          barMaxWidth: 16,
          itemStyle: { color: chartTheme.tokens, borderRadius: [4, 4, 0, 0] },
          data: series.map((p) => p.total_tokens),
        },
      ],
    }),
    [labels, series, chartTheme, sharedTooltip],
  );

  const latencyOption = useMemo<EChartsCoreOption>(
    () => ({
      animationDuration: 320,
      animationDurationUpdate: 260,
      animationEasing: "cubicOut",
      tooltip: sharedTooltip,
      legend: {
        data: ["P95 首字耗时", "P95 总耗时"],
        bottom: 0,
        itemWidth: 12,
        itemHeight: 8,
        textStyle: { fontSize: 12, color: chartTheme.axis },
      },
      grid: { top: 14, left: 52, right: 14, bottom: 44 },
      xAxis: {
        type: "category",
        data: labels,
        axisLabel: { fontSize: 11.5, color: chartTheme.axis },
        axisLine: { lineStyle: { color: chartTheme.line } },
        axisTick: { show: false },
      },
      yAxis: {
        type: "value",
        axisLabel: { fontSize: 11.5, color: chartTheme.axis, formatter: "{value}ms" },
        splitLine: { lineStyle: { color: chartTheme.grid, type: "dashed" } },
      },
      series: [
        {
          name: "P95 首字耗时",
          type: "line",
          smooth: true,
          symbol: "circle",
          symbolSize: 4,
          showSymbol: false,
          itemStyle: { color: chartTheme.ttft },
          lineStyle: { width: 2, color: chartTheme.ttft },
          areaStyle: {
            color: {
              type: "linear",
              x: 0,
              y: 0,
              x2: 0,
              y2: 1,
              colorStops: [
                { offset: 0, color: chartTheme.ttftAreaTop },
                { offset: 1, color: chartTheme.ttftAreaBottom },
              ],
            },
          },
          data: series.map((p) => Math.round(p.p95_ttft_ms)),
        },
        {
          name: "P95 总耗时",
          type: "line",
          smooth: true,
          symbol: "circle",
          symbolSize: 4,
          showSymbol: false,
          itemStyle: { color: chartTheme.e2e },
          lineStyle: { width: 2, color: chartTheme.e2e },
          areaStyle: {
            color: {
              type: "linear",
              x: 0,
              y: 0,
              x2: 0,
              y2: 1,
              colorStops: [
                { offset: 0, color: chartTheme.e2eAreaTop },
                { offset: 1, color: chartTheme.e2eAreaBottom },
              ],
            },
          },
          data: series.map((p) => Math.round(p.p95_duration_ms)),
        },
      ],
    }),
    [labels, series, chartTheme, sharedTooltip],
  );

  const metrics = summaryQuery.data?.summary;
  const splitDuration = (ms: number): { num: string; unit: string } => {
    if (!Number.isFinite(ms) || ms <= 0) return { num: "0", unit: "ms" };
    if (ms >= 1000) return { num: (ms / 1000).toFixed(2), unit: "s" };
    return { num: String(Math.round(ms)), unit: "ms" };
  };
  const p95Ttft = splitDuration(metrics?.p95_ttft_ms ?? 0);
  const p95E2e = splitDuration(metrics?.p95_duration_ms ?? 0);
  const showSetupGuide =
    !summaryQuery.isLoading &&
    !modelsQuery.isLoading &&
    (channels.length === 0 || models.length === 0);

  return (
    <div className="space-y-4">
      {/* Top control strip */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <SegmentedControl
          ariaLabel="统计时间窗口"
          options={windows}
          value={windowRange}
          onChange={setWindowRange}
        />

        <div className="flex flex-wrap items-center gap-2.5">
          <div className="flex items-center gap-2 gw-well ring-1 ring-inset ring-[var(--border-hairline)] rounded-[var(--radius-sm)] px-3 h-8">
            <SwitchToggle
              id="dashboard-auto-refresh"
              size="sm"
              checked={autoRefresh}
              onCheckedChange={setAutoRefresh}
              label={autoRefresh ? (isVisible ? "自动刷新 (15s)" : "后台暂停") : "手动刷新"}
            />
          </div>
          <Button
            variant="secondary"
            size="sm"
            loading={summaryQuery.isFetching}
            icon={<RefreshCw className="h-3.5 w-3.5" />}
            onClick={() => void summaryQuery.refetch()}
          >
            刷新
          </Button>
          <Button
            variant="primary"
            size="sm"
            icon={<Plus className="h-3.5 w-3.5" />}
            onClick={() => navigate("/channels?new=1")}
          >
            新建渠道
          </Button>
        </div>
      </div>

      {/* Cold-start 3-step guide (auto-hides once channels & models are configured) */}
      {showSetupGuide ? (
        <div className="gw-surface rounded-[var(--radius-md)] px-4 py-3 flex flex-wrap items-center justify-between gap-3 gw-notice-in">
          <div className="flex flex-wrap items-center gap-4 text-xs">
            <span className="font-semibold text-[var(--text-primary)]">快速上手</span>
            <Link
              to="/channels?new=1"
              className="inline-flex items-center gap-1.5 text-[var(--text-secondary)] hover:text-[var(--accent-brand-text)] transition-colors"
            >
              {channels.length > 0 ? (
                <CheckCircle2 className="h-3.5 w-3.5 text-[var(--status-ok)]" />
              ) : (
                <Circle className="h-3.5 w-3.5 text-[var(--text-muted)]" />
              )}
              <span>1. 添加渠道</span>
            </Link>
            <ArrowRight className="h-3 w-3 text-[var(--text-muted)]" />
            <Link
              to="/routing"
              className="inline-flex items-center gap-1.5 text-[var(--text-secondary)] hover:text-[var(--accent-brand-text)] transition-colors"
            >
              {models.length > 0 ? (
                <CheckCircle2 className="h-3.5 w-3.5 text-[var(--status-ok)]" />
              ) : (
                <Circle className="h-3.5 w-3.5 text-[var(--text-muted)]" />
              )}
              <span>2. 绑定模型路由</span>
            </Link>
            <ArrowRight className="h-3 w-3 text-[var(--text-muted)]" />
            <Link
              to="/keys"
              className="inline-flex items-center gap-1.5 text-[var(--text-secondary)] hover:text-[var(--accent-brand-text)] transition-colors"
            >
              <Circle className="h-3.5 w-3.5 text-[var(--text-muted)]" />
              <span>3. 创建密钥并测试</span>
            </Link>
          </div>
          <Link
            to="/playground"
            className="text-xs font-semibold text-[var(--accent-brand-text)] hover:underline"
          >
            前往在线测试 →
          </Link>
        </div>
      ) : null}

      {summaryQuery.isError ? (
        <ErrorBanner
          title="概览数据加载失败"
          message={
            summaryQuery.error instanceof Error
              ? summaryQuery.error.message
              : "无法读取监控汇总数据"
          }
          onRetry={() => void summaryQuery.refetch()}
        />
      ) : null}

      {actionMsg ? <ActionNotice tone={actionMsg.tone} text={actionMsg.text} /> : null}

      {/* Band 1: Unified 4-Cell Metric Strip */}
      <section
        aria-label="核心指标总览"
        style={{ "--stagger-delay": "30ms" } as CSSProperties}
        className="gw-stagger-in gw-surface rounded-[var(--radius-md)] overflow-hidden grid grid-cols-2 xl:grid-cols-4"
      >
        {summaryQuery.isLoading ? (
          Array.from({ length: 4 }).map((_, i) => (
            <div
              key={i}
              className={`p-3.5 sm:p-4 lg:p-5 space-y-2.5 ${
                i < 2 ? "border-b xl:border-b-0 border-[var(--border-hairline)]" : ""
              } ${i % 2 === 0 ? "border-r border-[var(--border-hairline)]" : i === 1 ? "xl:border-r border-[var(--border-hairline)]" : ""}`}
            >
              <div className="h-3.5 w-20 gw-skeleton rounded-[var(--radius-xs)]" />
              <div className="h-7 w-24 gw-skeleton rounded-[var(--radius-xs)]" />
              <div className="h-3.5 w-28 gw-skeleton rounded-[var(--radius-xs)]" />
            </div>
          ))
        ) : (
          <>
            <div className="p-3.5 sm:px-5 sm:py-4 border-r border-b xl:border-b-0 border-[var(--border-hairline)] hover:bg-[var(--bg-surface-hover)]/65 transition-colors duration-150">
              <div className="flex items-center justify-between text-xs text-[var(--text-muted)] font-medium">
                <span>请求总数</span>
                <span className="font-mono font-semibold text-[var(--status-ok)] tabular-nums">
                  {formatPercent(metrics?.success_rate ?? 0)}
                </span>
              </div>
              <div className="mt-1.5 text-xl sm:text-2xl font-bold font-mono text-[var(--text-primary)] tabular-nums tracking-tight">
                {formatNumber(metrics?.total_requests ?? 0)}
              </div>
              <div className="mt-1 text-xs text-[var(--text-secondary)] tabular-nums">
                成功 {formatNumber(metrics?.success_requests ?? 0)} · 异常{" "}
                <span className={metrics?.error_requests ? "text-[var(--status-err)] font-semibold" : ""}>
                  {formatNumber(metrics?.error_requests ?? 0)}
                </span>
              </div>
            </div>

            <div className="p-3.5 sm:px-5 sm:py-4 border-b xl:border-b-0 xl:border-r border-[var(--border-hairline)] hover:bg-[var(--bg-surface-hover)]/65 transition-colors duration-150">
              <div className="flex items-center justify-between text-xs text-[var(--text-muted)] font-medium">
                <span>Token 用量</span>
                <span className="hidden sm:inline font-mono">Total</span>
              </div>
              <div className="mt-1.5 text-xl sm:text-2xl font-bold font-mono text-[var(--text-primary)] tabular-nums tracking-tight">
                {formatCompactTokens(metrics?.total_tokens ?? 0)}
              </div>
              <div className="mt-1 text-xs text-[var(--text-secondary)] tabular-nums">
                输入 {formatCompactTokens(metrics?.input_tokens ?? 0)} · 输出{" "}
                {formatCompactTokens(metrics?.output_tokens ?? 0)}
              </div>
            </div>

            <div className="p-3.5 sm:px-5 sm:py-4 border-r border-[var(--border-hairline)] hover:bg-[var(--bg-surface-hover)]/65 transition-colors duration-150">
              <div className="flex items-center justify-between text-xs text-[var(--text-muted)] font-medium">
                <span>P95 首字耗时</span>
                <span className="hidden sm:inline font-mono">TTFT</span>
              </div>
              <div className="mt-1.5 text-xl sm:text-2xl font-bold font-mono text-[var(--text-primary)] tabular-nums tracking-tight">
                {p95Ttft.num}
                <span className="text-xs sm:text-sm font-medium text-[var(--text-secondary)] ml-0.5">
                  {p95Ttft.unit}
                </span>
              </div>
              <div className="mt-1 text-xs text-[var(--text-secondary)] tabular-nums">
                P99 {formatMs(metrics?.p99_ttft_ms ?? 0)}
              </div>
            </div>

            <div className="p-3.5 sm:px-5 sm:py-4 hover:bg-[var(--bg-surface-hover)]/65 transition-colors duration-150">
              <div className="flex items-center justify-between text-xs text-[var(--text-muted)] font-medium">
                <span>P95 总耗时</span>
                <span className="hidden sm:inline font-mono">Total</span>
              </div>
              <div className="mt-1.5 text-xl sm:text-2xl font-bold font-mono text-[var(--text-primary)] tabular-nums tracking-tight">
                {p95E2e.num}
                <span className="text-xs sm:text-sm font-medium text-[var(--text-secondary)] ml-0.5">
                  {p95E2e.unit}
                </span>
              </div>
              <div className="mt-1 text-xs text-[var(--text-secondary)] tabular-nums">
                P99 {formatMs(metrics?.p99_duration_ms ?? 0)}
              </div>
            </div>
          </>
        )}
      </section>

      {/* Band 2: Symmetrical 3-Column Telemetry Row */}
      <section
        aria-label="流量与性能趋势"
        className="grid grid-cols-1 lg:grid-cols-3 gap-4 items-stretch"
      >
        <div
          style={{ "--stagger-delay": "70ms" } as CSSProperties}
          className="gw-stagger-in gw-surface rounded-[var(--radius-md)] overflow-hidden flex flex-col"
        >
          <div className="px-4 py-3 border-b border-[var(--border-hairline)] flex items-center justify-between">
            <h2 className="text-xs font-bold text-[var(--text-primary)] m-0">请求与异常趋势</h2>
            <span className="text-xs font-mono text-[var(--text-muted)]">{windowRange}</span>
          </div>
          <div className="p-4 flex-1">
            <Suspense fallback={<SkeletonRows rows={4} />}>
              <EChartsPanel option={trafficOption} height={210} ariaLabel="请求数与异常趋势图" />
            </Suspense>
          </div>
        </div>

        <div
          style={{ "--stagger-delay": "100ms" } as CSSProperties}
          className="gw-stagger-in gw-surface rounded-[var(--radius-md)] overflow-hidden flex flex-col"
        >
          <div className="px-4 py-3 border-b border-[var(--border-hairline)] flex items-center justify-between">
            <h2 className="text-xs font-bold text-[var(--text-primary)] m-0">Token 用量分布</h2>
            <span className="text-xs font-mono text-[var(--text-muted)]">Tokens</span>
          </div>
          <div className="p-4 flex-1">
            <Suspense fallback={<SkeletonRows rows={4} />}>
              <EChartsPanel option={tokensOption} height={210} ariaLabel="Token 用量分布图" />
            </Suspense>
          </div>
        </div>

        <div
          style={{ "--stagger-delay": "130ms" } as CSSProperties}
          className="gw-stagger-in gw-surface rounded-[var(--radius-md)] overflow-hidden flex flex-col"
        >
          <div className="px-4 py-3 border-b border-[var(--border-hairline)] flex items-center justify-between">
            <h2 className="text-xs font-bold text-[var(--text-primary)] m-0">延迟趋势</h2>
            <span className="text-xs font-mono text-[var(--text-muted)]">ms</span>
          </div>
          <div className="p-4 flex-1">
            <Suspense fallback={<SkeletonRows rows={4} />}>
              <EChartsPanel option={latencyOption} height={210} ariaLabel="延迟趋势图" />
            </Suspense>
          </div>
        </div>
      </section>

      {/* Band 3: Full-Width Upstream Channel Health Matrix */}
      <section
        style={{ "--stagger-delay": "160ms" } as CSSProperties}
        className="gw-stagger-in gw-surface rounded-[var(--radius-md)] overflow-hidden"
      >
        <div className="px-5 py-3 border-b border-[var(--border-hairline)] flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2.5">
            <h2 className="text-xs font-bold text-[var(--text-primary)] m-0">渠道健康状态</h2>
            <span className="text-xs font-mono text-[var(--text-muted)] tabular-nums">
              {channels.length} 个渠道 · 对外模型 {models.length} 个
            </span>
          </div>
          <div className="flex items-center gap-3 text-xs font-semibold">
            <Link to="/channels" className="text-[var(--accent-brand-text)] hover:underline">
              管理渠道
            </Link>
            <Link to="/routing" className="text-[var(--accent-brand-text)] hover:underline">
              模型路由 →
            </Link>
          </div>
        </div>

        {summaryQuery.isLoading ? (
          <div className="p-4">
            <SkeletonRows rows={4} />
          </div>
        ) : channels.length === 0 ? (
          <div className="p-4">
            <EmptyState
              icon={<Server className="h-6 w-6" />}
              title="暂无上游渠道"
              action={
                <Button variant="primary" size="sm" onClick={() => navigate("/channels?new=1")}>
                  添加渠道
                </Button>
              }
            />
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left border-collapse text-sm">
              <thead>
                <tr className="border-b border-[var(--border-hairline)] bg-[var(--bg-well)]/70 text-xs text-[var(--text-muted)]">
                  <th className="py-2.5 px-5 font-semibold">渠道名称 / 接口地址</th>
                  <th className="py-2.5 px-4 font-semibold">接入密钥</th>
                  <th className="py-2.5 px-4 font-semibold">协议</th>
                  <th className="py-2.5 px-4 font-semibold">健康状态</th>
                  <th className="py-2.5 px-5 font-semibold text-right">控制</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--border-hairline)]">
                {channels.map((ch) => (
                  <tr
                    key={ch.id}
                    className="hover:bg-[var(--bg-surface-hover)] transition-colors duration-120"
                  >
                    <td className="py-3 px-5">
                      <div className="font-semibold text-[var(--text-primary)]">{ch.name}</div>
                      <div className="font-mono text-xs text-[var(--text-muted)] truncate max-w-md">
                        {ch.base_url}
                      </div>
                    </td>
                    <td className="py-3 px-4 font-mono text-xs text-[var(--text-secondary)] whitespace-nowrap">
                      {ch.api_key_mask}
                    </td>
                    <td className="py-3 px-4 whitespace-nowrap">
                      <ProtocolModeBadge mode={ch.protocol_mode} />
                    </td>
                    <td className="py-3 px-4 whitespace-nowrap">
                      <div className="flex items-center gap-2">
                        <CircuitStateBadge state={ch.circuit_state} />
                        {ch.circuit_state === "open" ? (
                          <span className="text-xs font-mono text-[var(--status-err)] tabular-nums">
                            {formatRelativeUntil(ch.open_until, nowMs)}
                          </span>
                        ) : ch.consecutive_failures > 0 ? (
                          <span className="text-xs text-[var(--status-warn)] tabular-nums">
                            连续失败 {ch.consecutive_failures}
                          </span>
                        ) : null}
                      </div>
                    </td>
                    <td className="py-3 px-5 text-right whitespace-nowrap">
                      <div className="inline-flex items-center gap-2.5">
                        {ch.circuit_state !== "closed" || ch.consecutive_failures > 0 ? (
                          <Button
                            variant="danger-soft"
                            size="sm"
                            loading={resettingId === ch.id}
                            icon={<RotateCcw className="h-3 w-3" />}
                            onClick={() => resetMutation.mutate(ch)}
                          >
                            重置熔断
                          </Button>
                        ) : null}
                        <SwitchToggle
                          size="sm"
                          ariaLabel={`切换渠道 ${ch.name} 启用状态`}
                          checked={ch.enabled}
                          disabled={togglingId === ch.id}
                          onCheckedChange={() => toggleChannelMutation.mutate(ch)}
                        />
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  );
}

export default DashboardPage;
