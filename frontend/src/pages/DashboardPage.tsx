import { lazy, Suspense, useCallback, useEffect, useMemo, useState, type CSSProperties } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  Circle,
  Plus,
  RefreshCw,
  RotateCcw,
  Server,
} from "lucide-react";
import { Link, useNavigate } from "react-router-dom";
import type { EChartsCoreOption } from "echarts/core";
import {
  fetchDashboardSummary,
  listModels,
  listVirtualKeys,
  resetChannelCircuit,
  updateChannel,
} from "../api/admin";
import { ApiClientError } from "../api/client";
import type { Channel, DashboardWindow } from "../api/types";
import { CircuitStateBadge } from "../components/ui/Badge";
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
import { useMediaQuery } from "../lib/useMediaQuery";
import { useTheme } from "../theme/useTheme";

const EChartsPanel = lazy(() => import("../components/charts/EChartsPanel"));

const windows: Array<{ value: DashboardWindow; label: string }> = [
  { value: "1h", label: "1h" },
  { value: "24h", label: "24h" },
  { value: "7d", label: "7d" },
];

interface ChartThemePalette {
  bar: string;
  barPeak: string;
  tokens: string;
  err: string;
  errAreaTop: string;
  errAreaBottom: string;
  ttft: string;
  ttftAreaTop: string;
  ttftAreaBottom: string;
  e2e: string;
  e2eAreaTop: string;
  e2eAreaBottom: string;
  axis: string;
  grid: string;
  line: string;
  tooltipBg: string;
  tooltipBorder: string;
  tooltipText: string;
  tooltipShadow: string;
}

const LIGHT_CHART_FALLBACK: ChartThemePalette = {
  bar: "#3f424a",
  barPeak: "#2563eb",
  tokens: "#2563eb",
  err: "#dc2626",
  errAreaTop: "rgba(220, 38, 38, 0.14)",
  errAreaBottom: "rgba(220, 38, 38, 0)",
  ttft: "#2563eb",
  ttftAreaTop: "rgba(37, 99, 235, 0.16)",
  ttftAreaBottom: "rgba(37, 99, 235, 0)",
  e2e: "#b45309",
  e2eAreaTop: "rgba(180, 83, 9, 0.12)",
  e2eAreaBottom: "rgba(180, 83, 9, 0)",
  axis: "#5f616b",
  grid: "rgba(17, 17, 20, 0.055)",
  line: "rgba(17, 17, 20, 0.1)",
  tooltipBg: "rgba(255, 255, 255, 0.96)",
  tooltipBorder: "rgba(17, 17, 20, 0.1)",
  tooltipText: "#111114",
  tooltipShadow: "0 10px 26px rgba(17, 17, 20, 0.12)",
};

const DARK_CHART_FALLBACK: ChartThemePalette = {
  bar: "#64748b",
  barPeak: "#3b82f6",
  tokens: "#3b82f6",
  err: "#f87171",
  errAreaTop: "rgba(248, 113, 113, 0.2)",
  errAreaBottom: "rgba(248, 113, 113, 0)",
  ttft: "#60a5fa",
  ttftAreaTop: "rgba(96, 165, 250, 0.22)",
  ttftAreaBottom: "rgba(96, 165, 250, 0)",
  e2e: "#fbbf24",
  e2eAreaTop: "rgba(251, 191, 36, 0.15)",
  e2eAreaBottom: "rgba(251, 191, 36, 0)",
  axis: "#9197a6",
  grid: "rgba(255, 255, 255, 0.065)",
  line: "rgba(255, 255, 255, 0.11)",
  tooltipBg: "rgba(24, 26, 32, 0.94)",
  tooltipBorder: "rgba(255, 255, 255, 0.13)",
  tooltipText: "#f3f4f6",
  tooltipShadow: "0 12px 28px rgba(0, 0, 0, 0.55)",
};

function readChartTheme(theme: "light" | "dark"): ChartThemePalette {
  const fb = theme === "dark" ? DARK_CHART_FALLBACK : LIGHT_CHART_FALLBACK;
  if (typeof window === "undefined" || typeof document === "undefined") {
    return fb;
  }
  const styles = window.getComputedStyle(document.documentElement);
  const pick = (varName: string, fallback: string) => {
    const value = styles.getPropertyValue(varName).trim();
    return value || fallback;
  };
  return {
    bar: pick("--chart-bar", fb.bar),
    barPeak: pick("--chart-bar-peak", fb.barPeak),
    tokens: pick("--chart-token", fb.tokens),
    err: pick("--chart-line-err", fb.err),
    errAreaTop: pick("--chart-err-top", fb.errAreaTop),
    errAreaBottom: pick("--chart-err-bottom", fb.errAreaBottom),
    ttft: pick("--chart-line-ttft", fb.ttft),
    ttftAreaTop: pick("--chart-ttft-top", fb.ttftAreaTop),
    ttftAreaBottom: pick("--chart-ttft-bottom", fb.ttftAreaBottom),
    e2e: pick("--chart-line-e2e", fb.e2e),
    e2eAreaTop: pick("--chart-e2e-top", fb.e2eAreaTop),
    e2eAreaBottom: pick("--chart-e2e-bottom", fb.e2eAreaBottom),
    axis: pick("--chart-axis", fb.axis),
    grid: pick("--chart-grid", fb.grid),
    line: pick("--chart-line", fb.line),
    tooltipBg: pick("--chart-tooltip-bg", fb.tooltipBg),
    tooltipBorder: pick("--chart-tooltip-border", fb.tooltipBorder),
    tooltipText: pick("--chart-tooltip-text", fb.tooltipText),
    tooltipShadow: fb.tooltipShadow,
  };
}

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

function splitDuration(ms: number): { num: string; unit: string } {
  if (!Number.isFinite(ms) || ms <= 0) return { num: "0", unit: "ms" };
  if (ms >= 1000) return { num: (ms / 1000).toFixed(2), unit: "s" };
  return { num: String(Math.round(ms)), unit: "ms" };
}

function defaultBucketStepMs(windowRange: DashboardWindow): number {
  if (windowRange === "1h") return 60_000;
  if (windowRange === "24h") return 3_600_000;
  return 3_600_000 * 6;
}

export function DashboardPage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const { theme } = useTheme();
  const isMobile = useMediaQuery("(max-width: 767px)");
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

  const virtualKeysQuery = useQuery({
    queryKey: ["virtual-keys", "all"],
    queryFn: () => listVirtualKeys(),
  });

  const channels = useMemo(() => summaryQuery.data?.channels ?? [], [summaryQuery.data?.channels]);
  const models = useMemo(() => modelsQuery.data ?? [], [modelsQuery.data]);
  const virtualKeys = useMemo(() => virtualKeysQuery.data ?? [], [virtualKeysQuery.data]);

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

  const chartTheme = useMemo(() => readChartTheme(theme), [theme]);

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
      extraCssText: `border-radius: 8px; box-shadow: ${chartTheme.tooltipShadow}; backdrop-filter: blur(8px); font-variant-numeric: tabular-nums;`,
    }),
    [chartTheme],
  );

  const series = useMemo(() => summaryQuery.data?.series ?? [], [summaryQuery.data?.series]);
  const labels = useMemo(
    () => series.map((pt) => formatBucketLabel(pt.bucket_start, windowRange)),
    [series, windowRange],
  );

  const handleBucketClick = useCallback(
    (dataIndex: number) => {
      const target = series[dataIndex];
      if (!target) return;
      const startMs = new Date(target.bucket_start).getTime();
      if (!Number.isFinite(startMs)) return;

      let stepMs = defaultBucketStepMs(windowRange);
      if (series.length >= 2) {
        const t0 = new Date(series[0].bucket_start).getTime();
        const t1 = new Date(series[1].bucket_start).getTime();
        if (Number.isFinite(t0) && Number.isFinite(t1) && t1 > t0) {
          stepMs = t1 - t0;
        }
      }
      const nextBucket = series[dataIndex + 1];
      const nextMs = nextBucket ? new Date(nextBucket.bucket_start).getTime() : NaN;
      const endMs = Number.isFinite(nextMs) && nextMs > startMs ? nextMs : startMs + stepMs;

      const params = new URLSearchParams({
        time: "custom",
        from: new Date(startMs).toISOString(),
        to: new Date(endMs).toISOString(),
      });
      navigate(`/ledger?${params.toString()}`);
    },
    [navigate, series, windowRange],
  );

  const trafficOption = useMemo<EChartsCoreOption>(() => {
    let peakIdx = -1;
    let maxScore = 0;
    series.forEach((p, idx) => {
      if (p.errors > 0) {
        if (p.errors > maxScore) {
          maxScore = p.errors;
          peakIdx = idx;
        }
      }
    });
    if (peakIdx === -1) {
      series.forEach((p, idx) => {
        if (p.requests > maxScore) {
          maxScore = p.requests;
          peakIdx = idx;
        }
      });
    }
    return {
      animationDuration: 300,
      animationDurationUpdate: 240,
      animationEasing: "cubicOut",
      tooltip: sharedTooltip,
      legend: {
        data: ["请求数", "异常 (≥400)"],
        bottom: 0,
        itemWidth: 10,
        itemHeight: 8,
        textStyle: { fontSize: 11.5, color: chartTheme.axis },
      },
      grid: { top: 12, left: 40, right: 32, bottom: 38 },
      xAxis: {
        type: "category",
        data: labels,
        axisLabel: { fontSize: 11, color: chartTheme.axis },
        axisLine: { lineStyle: { color: chartTheme.line } },
        axisTick: { show: false },
      },
      yAxis: [
        {
          type: "value",
          minInterval: 1,
          axisLabel: { fontSize: 11, color: chartTheme.axis },
          splitLine: { lineStyle: { color: chartTheme.grid, type: "dashed" } },
        },
        {
          type: "value",
          minInterval: 1,
          axisLabel: { fontSize: 11, color: chartTheme.err },
          splitLine: { show: false },
        },
      ],
      series: [
        {
          name: "请求数",
          type: "bar",
          yAxisIndex: 0,
          barMaxWidth: 12,
          itemStyle: { color: chartTheme.bar, borderRadius: [3, 3, 0, 0] },
          data: series.map((p, idx) =>
            idx === peakIdx
              ? { value: p.requests, itemStyle: { color: chartTheme.barPeak } }
              : p.requests,
          ),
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
    };
  }, [labels, series, chartTheme, sharedTooltip]);

  const tokensOption = useMemo<EChartsCoreOption>(
    () => ({
      animationDuration: 300,
      animationDurationUpdate: 240,
      animationEasing: "cubicOut",
      tooltip: sharedTooltip,
      legend: {
        data: ["Token 用量"],
        bottom: 0,
        itemWidth: 10,
        itemHeight: 8,
        textStyle: { fontSize: 11, color: chartTheme.axis },
      },
      grid: { top: 10, left: 42, right: 10, bottom: 40 },
      xAxis: {
        type: "category",
        data: labels,
        axisLabel: { fontSize: 11, color: chartTheme.axis },
        axisLine: { lineStyle: { color: chartTheme.line } },
        axisTick: { show: false },
      },
      yAxis: {
        type: "value",
        axisLabel: {
          fontSize: 11,
          color: chartTheme.axis,
          formatter: (val: number) => (val >= 1000 ? `${Math.round(val / 1000)}k` : String(val)),
        },
        splitLine: { lineStyle: { color: chartTheme.grid, type: "dashed" } },
      },
      series: [
        {
          name: "Token 用量",
          type: "bar",
          barMaxWidth: 12,
          itemStyle: { color: chartTheme.tokens, borderRadius: [3, 3, 0, 0] },
          data: series.map((p) => p.total_tokens),
        },
      ],
    }),
    [labels, series, chartTheme, sharedTooltip],
  );

  const latencyOption = useMemo<EChartsCoreOption>(
    () => ({
      animationDuration: 300,
      animationDurationUpdate: 240,
      animationEasing: "cubicOut",
      tooltip: sharedTooltip,
      legend: {
        data: ["P95 首字耗时", "P95 总耗时"],
        bottom: 0,
        itemWidth: 10,
        itemHeight: 8,
        textStyle: { fontSize: 11, color: chartTheme.axis },
      },
      grid: { top: 10, left: 48, right: 10, bottom: 40 },
      xAxis: {
        type: "category",
        data: labels,
        axisLabel: { fontSize: 11, color: chartTheme.axis },
        axisLine: { lineStyle: { color: chartTheme.line } },
        axisTick: { show: false },
      },
      yAxis: {
        type: "value",
        axisLabel: { fontSize: 11, color: chartTheme.axis, formatter: "{value}ms" },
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
  const p95Ttft = splitDuration(metrics?.p95_ttft_ms ?? 0);
  const p95E2e = splitDuration(metrics?.p95_duration_ms ?? 0);

  const hasVirtualKeys = virtualKeys.length > 0;
  const isColdStartZeroChannels = !summaryQuery.isLoading && channels.length === 0;
  const showSetupGuide =
    !summaryQuery.isLoading &&
    !modelsQuery.isLoading &&
    !virtualKeysQuery.isLoading &&
    (channels.length === 0 || models.length === 0 || !hasVirtualKeys);

  // Proportion widths for subtle 3px comparison bars inside KPI cells
  const totalReqs = metrics?.total_requests ?? 0;
  const okReqRatio = totalReqs > 0 ? Math.max(0, Math.min(100, ((metrics?.success_requests ?? 0) / totalReqs) * 100)) : 0;
  const totalTokens = metrics?.total_tokens ?? 0;
  const inputTokenRatio = totalTokens > 0 ? Math.max(0, Math.min(100, ((metrics?.input_tokens ?? 0) / totalTokens) * 100)) : 0;
  const ttftShareRatio =
    (metrics?.p95_duration_ms ?? 0) > 0
      ? Math.max(4, Math.min(100, ((metrics?.p95_ttft_ms ?? 0) / (metrics?.p95_duration_ms ?? 1)) * 100))
      : 0;
  const p95ToP99Ratio =
    (metrics?.p99_duration_ms ?? 0) > 0
      ? Math.max(4, Math.min(100, ((metrics?.p95_duration_ms ?? 0) / (metrics?.p99_duration_ms ?? 1)) * 100))
      : 0;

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

        <div className="flex flex-wrap items-center gap-2">
          <div className="flex items-center gap-2 bg-[var(--bg-surface)] shadow-[var(--shadow-control)] rounded-[var(--radius-sm)] px-3 h-[34px]">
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
            size="md"
            loading={summaryQuery.isFetching}
            icon={<RefreshCw className="h-3.5 w-3.5" />}
            onClick={() => void summaryQuery.refetch()}
          >
            刷新
          </Button>
          {isColdStartZeroChannels ? (
            <Button
              variant="primary"
              size="md"
              icon={<Plus className="h-3.5 w-3.5" />}
              onClick={() => navigate("/channels?new=1")}
            >
              新建渠道
            </Button>
          ) : (
            <Button
              variant="secondary"
              size="md"
              icon={<AlertTriangle className="h-3.5 w-3.5 text-[var(--status-warn)]" />}
              onClick={() => navigate("/ledger?status=5xx")}
            >
              异常日志
            </Button>
          )}
        </div>
      </div>

      {/* Cold-start 3-step guide (auto-hides once channels, models & at least 1 key exist) */}
      {showSetupGuide ? (
        <div className="gw-surface rounded-[var(--radius-md)] px-4 py-3 flex flex-wrap items-center justify-between gap-3 gw-notice-in">
          <div className="flex flex-wrap items-center gap-3 sm:gap-4 text-xs">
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
              {hasVirtualKeys ? (
                <CheckCircle2 className="h-3.5 w-3.5 text-[var(--status-ok)]" />
              ) : (
                <Circle className="h-3.5 w-3.5 text-[var(--text-muted)]" />
              )}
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

      {/* Band 1: Precision 4-Cell Metric Strip */}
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
              <div className="h-3 w-28 gw-skeleton rounded-[var(--radius-xs)]" />
            </div>
          ))
        ) : (
          <>
            <div className="p-3.5 sm:px-5 sm:py-4 border-r border-b xl:border-b-0 border-[var(--border-hairline)] hover:bg-[var(--bg-surface-hover)]/65 transition-colors duration-150">
              <div className="flex items-center justify-between text-xs text-[var(--text-muted)] font-medium">
                <span>请求总数</span>
                <span className="font-mono font-medium text-[var(--status-ok)] tabular-nums">
                  {formatPercent(metrics?.success_rate ?? 0)}
                </span>
              </div>
              <div className="mt-2 text-[22px] sm:text-[26px] font-medium font-mono text-[var(--text-primary)] tabular-nums tracking-tight leading-none">
                {formatNumber(metrics?.total_requests ?? 0)}
              </div>
              <div className="mt-2.5 h-[3px] w-full rounded-full bg-[var(--bg-well)] overflow-hidden">
                <div
                  className="h-full rounded-full bg-[var(--status-ok)] transition-all duration-300"
                  style={{ width: `${okReqRatio}%` }}
                />
              </div>
              <div className="mt-1.5 text-xs text-[var(--text-secondary)] tabular-nums">
                成功 {formatNumber(metrics?.success_requests ?? 0)} · 异常{" "}
                <span className={metrics?.error_requests ? "text-[var(--status-err)] font-medium" : ""}>
                  {formatNumber(metrics?.error_requests ?? 0)}
                </span>
              </div>
            </div>

            <div className="p-3.5 sm:px-5 sm:py-4 border-b xl:border-b-0 xl:border-r border-[var(--border-hairline)] hover:bg-[var(--bg-surface-hover)]/65 transition-colors duration-150">
              <div className="flex items-center justify-between text-xs text-[var(--text-muted)] font-medium">
                <span>Token 用量</span>
              </div>
              <div className="mt-2 text-[22px] sm:text-[26px] font-medium font-mono text-[var(--text-primary)] tabular-nums tracking-tight leading-none">
                {formatCompactTokens(metrics?.total_tokens ?? 0)}
              </div>
              <div className="mt-2.5 h-[3px] w-full rounded-full bg-[var(--bg-well)] overflow-hidden">
                <div
                  className="h-full rounded-full bg-[var(--accent-brand)] transition-all duration-300"
                  style={{ width: `${inputTokenRatio}%` }}
                />
              </div>
              <div className="mt-1.5 text-xs text-[var(--text-secondary)] tabular-nums">
                输入 {formatCompactTokens(metrics?.input_tokens ?? 0)} · 输出{" "}
                {formatCompactTokens(metrics?.output_tokens ?? 0)}
              </div>
            </div>

            <div className="p-3.5 sm:px-5 sm:py-4 border-r border-[var(--border-hairline)] hover:bg-[var(--bg-surface-hover)]/65 transition-colors duration-150">
              <div className="flex items-center justify-between text-xs text-[var(--text-muted)] font-medium">
                <span>P95 首字耗时</span>
                <span className="hidden sm:inline text-[11px] font-mono text-[var(--text-muted)]">TTFT</span>
              </div>
              <div className="mt-2 text-[22px] sm:text-[26px] font-medium font-mono text-[var(--text-primary)] tabular-nums tracking-tight leading-none">
                {p95Ttft.num}
                <span className="text-xs font-medium text-[var(--text-muted)] ml-1">
                  {p95Ttft.unit}
                </span>
              </div>
              <div className="mt-2.5 h-[3px] w-full rounded-full bg-[var(--bg-well)] overflow-hidden">
                <div
                  className="h-full rounded-full bg-[var(--chart-line-ttft)] transition-all duration-300"
                  style={{ width: `${ttftShareRatio}%` }}
                />
              </div>
              <div className="mt-1.5 text-xs text-[var(--text-secondary)] tabular-nums">
                P99 {formatMs(metrics?.p99_ttft_ms ?? 0)}
              </div>
            </div>

            <div className="p-3.5 sm:px-5 sm:py-4 hover:bg-[var(--bg-surface-hover)]/65 transition-colors duration-150">
              <div className="flex items-center justify-between text-xs text-[var(--text-muted)] font-medium">
                <span>P95 总耗时</span>
              </div>
              <div className="mt-2 text-[22px] sm:text-[26px] font-medium font-mono text-[var(--text-primary)] tabular-nums tracking-tight leading-none">
                {p95E2e.num}
                <span className="text-xs font-medium text-[var(--text-muted)] ml-1">
                  {p95E2e.unit}
                </span>
              </div>
              <div className="mt-2.5 h-[3px] w-full rounded-full bg-[var(--bg-well)] overflow-hidden">
                <div
                  className="h-full rounded-full bg-[var(--chart-line-e2e)] transition-all duration-300"
                  style={{ width: `${p95ToP99Ratio}%` }}
                />
              </div>
              <div className="mt-1.5 text-xs text-[var(--text-secondary)] tabular-nums">
                P99 {formatMs(metrics?.p99_duration_ms ?? 0)}
              </div>
            </div>
          </>
        )}
      </section>

      {/* Band 2: Asymmetric 7:5 Telemetry + Channel Health Matrix */}
      <div className="grid grid-cols-1 xl:grid-cols-[minmax(0,1.38fr)_minmax(400px,1fr)] gap-4 items-stretch">
        {/* Left: Unified Telemetry Surface */}
        <section
          aria-label="流量与性能趋势"
          style={{ "--stagger-delay": "70ms" } as CSSProperties}
          className="gw-stagger-in gw-surface rounded-[var(--radius-md)] overflow-hidden flex flex-col"
        >
          <div className="px-4 py-3 border-b border-[var(--border-hairline)] flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <h2 className="text-xs font-semibold text-[var(--text-primary)] m-0">请求与异常趋势</h2>
              <span className="text-[11px] font-mono text-[var(--text-muted)]">· {windowRange}</span>
            </div>
          </div>
          <div className="px-4 pt-3 pb-2">
            <Suspense fallback={<SkeletonRows rows={4} />}>
              <EChartsPanel
                option={trafficOption}
                height={215}
                ariaLabel="请求数与异常趋势图"
                onPointClick={handleBucketClick}
              />
            </Suspense>
          </div>

          <div className="border-t border-[var(--border-hairline)] grid grid-cols-1 md:grid-cols-2 md:divide-x divide-y md:divide-y-0 divide-[var(--border-hairline)] bg-[var(--bg-surface-sub)]">
            <div className="px-4 py-3">
              <div className="flex items-center justify-between mb-1">
                <h3 className="text-xs font-semibold text-[var(--text-primary)] m-0">Token 用量分布</h3>
                <span className="text-[11px] font-mono text-[var(--text-muted)]">Tokens</span>
              </div>
              <Suspense fallback={<SkeletonRows rows={3} />}>
                <EChartsPanel
                  option={tokensOption}
                  height={145}
                  ariaLabel="Token 用量分布图"
                  onPointClick={handleBucketClick}
                />
              </Suspense>
            </div>

            <div className="px-4 py-3">
              <div className="flex items-center justify-between mb-1">
                <h3 className="text-xs font-semibold text-[var(--text-primary)] m-0">延迟趋势</h3>
                <span className="text-[11px] font-mono text-[var(--text-muted)]">ms</span>
              </div>
              <Suspense fallback={<SkeletonRows rows={3} />}>
                <EChartsPanel
                  option={latencyOption}
                  height={145}
                  ariaLabel="延迟趋势图"
                  onPointClick={handleBucketClick}
                />
              </Suspense>
            </div>
          </div>
        </section>

        {/* Right: Channel Health Matrix */}
        <section
          aria-label="渠道健康状态"
          style={{ "--stagger-delay": "110ms" } as CSSProperties}
          className="gw-stagger-in gw-surface rounded-[var(--radius-md)] overflow-hidden flex flex-col h-full"
        >
          <div className="px-4 py-3 border-b border-[var(--border-hairline)] flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2 min-w-0">
              <h2 className="text-xs font-semibold text-[var(--text-primary)] m-0">渠道健康</h2>
              <span className="text-[11px] font-mono text-[var(--text-muted)] tabular-nums truncate">
                {channels.length} 渠道 · {models.length} 模型
              </span>
            </div>
            <Link
              to="/channels"
              className="text-xs font-medium text-[var(--accent-brand-text)] hover:underline whitespace-nowrap"
            >
              管理渠道 →
            </Link>
          </div>

          {summaryQuery.isLoading ? (
            <div className="p-4">
              <SkeletonRows rows={4} />
            </div>
          ) : channels.length === 0 ? (
            <div className="p-5">
              <EmptyState
                icon={<Server className="h-6 w-6" />}
                title="暂无上游渠道"
                description="接入首个 OpenAI 兼容或自定义上游节点即可启用流量分发与熔断监控。"
                action={
                  <Button variant="primary" size="sm" onClick={() => navigate("/channels?new=1")}>
                    添加渠道
                  </Button>
                }
              />
            </div>
          ) : isMobile ? (
            <div className="divide-y divide-[var(--border-hairline)]">
              {channels.map((ch) => (
                <div key={ch.id} className="px-4 py-3 space-y-2">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <Link
                        to={`/channels?q=${encodeURIComponent(ch.name)}`}
                        className="text-sm font-medium text-[var(--text-primary)] hover:text-[var(--accent-brand-text)] transition-colors block truncate"
                      >
                        {ch.name}
                      </Link>
                      <div className="font-mono text-[11px] text-[var(--text-muted)] truncate">
                        {ch.base_url}
                      </div>
                    </div>
                    <SwitchToggle
                      size="sm"
                      ariaLabel={`切换渠道 ${ch.name} 启用状态`}
                      checked={ch.enabled}
                      disabled={togglingId === ch.id}
                      onCheckedChange={() => toggleChannelMutation.mutate(ch)}
                    />
                  </div>
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      {!ch.enabled && ch.circuit_state === "closed" ? (
                        <span className="text-xs text-[var(--text-muted)]">已停用</span>
                      ) : (
                        <CircuitStateBadge state={ch.circuit_state} />
                      )}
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
                  </div>
                </div>
              ))}
            </div>
          ) : (
            <div className="overflow-x-auto flex-1">
              <table className="w-full text-left border-collapse text-sm">
                <thead>
                  <tr className="border-b border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] text-[11px] text-[var(--text-muted)]">
                    <th className="py-2 px-4 font-medium">渠道名称</th>
                    <th className="py-2 px-3 font-medium">熔断状态</th>
                    <th className="py-2 px-4 font-medium text-right">控制</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--border-hairline)]">
                  {channels.map((ch) => (
                    <tr
                      key={ch.id}
                      className="hover:bg-[var(--bg-surface-hover)] transition-colors duration-120"
                    >
                      <td className="py-2.5 px-4 max-w-[180px]">
                        <Link
                          to={`/channels?q=${encodeURIComponent(ch.name)}`}
                          className="font-medium text-[var(--text-primary)] hover:text-[var(--accent-brand-text)] transition-colors block truncate"
                        >
                          {ch.name}
                        </Link>
                        <div className="font-mono text-[11px] text-[var(--text-muted)] truncate">
                          {ch.base_url}
                        </div>
                      </td>
                      <td className="py-2.5 px-3 whitespace-nowrap">
                        <div className="flex flex-col items-start gap-0.5">
                          {!ch.enabled && ch.circuit_state === "closed" ? (
                            <span className="text-xs text-[var(--text-muted)]">已停用</span>
                          ) : (
                            <CircuitStateBadge state={ch.circuit_state} />
                          )}
                          {ch.circuit_state === "open" ? (
                            <span className="text-[11px] font-mono text-[var(--status-err)] tabular-nums">
                              {formatRelativeUntil(ch.open_until, nowMs)}
                            </span>
                          ) : ch.consecutive_failures > 0 ? (
                            <span className="text-[11px] text-[var(--status-warn)] tabular-nums">
                              连续失败 {ch.consecutive_failures}
                            </span>
                          ) : null}
                        </div>
                      </td>
                      <td className="py-2.5 px-4 text-right whitespace-nowrap">
                        <div className="inline-flex items-center gap-2">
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

          <div className="mt-auto px-4 py-2.5 border-t border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] flex items-center justify-between text-xs">
            <Link to="/routing" className="text-[var(--text-secondary)] hover:text-[var(--accent-brand-text)] transition-colors">
              查看模型路由
            </Link>
            <Link to="/ledger?status=5xx" className="font-medium text-[var(--accent-brand-text)] hover:underline">
              查看近期异常 →
            </Link>
          </div>
        </section>
      </div>
    </div>
  );
}

export default DashboardPage;
