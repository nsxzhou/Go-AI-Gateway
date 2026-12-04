import { lazy, Suspense, useEffect, useMemo, useState } from "react";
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
      setActionMsg({ tone: "ok", text: `已重置渠道 "${updated.name}" 熔断器` });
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
            barPeak: "#3b82f6",
            err: "#f87171",
            ttft: "#60a5fa",
            e2e: "#fbbf24",
            tokens: "#3b82f6",
            axis: "#8b8b96",
            grid: "rgba(255,255,255,0.06)",
            line: "rgba(255,255,255,0.12)",
          }
        : {
            bar: "#141413",
            barPeak: "#2563eb",
            err: "#dc2626",
            ttft: "#2563eb",
            e2e: "#b45309",
            tokens: "#2563eb",
            axis: "#666560",
            grid: "#f3f1eb",
            line: "#e6e3dc",
          },
    [theme],
  );

  const series = useMemo(() => summaryQuery.data?.series ?? [], [summaryQuery.data?.series]);
  const labels = useMemo(
    () => series.map((pt) => formatBucketLabel(pt.bucket_start, windowRange)),
    [series, windowRange],
  );

  const trafficOption = useMemo<EChartsCoreOption>(
    () => ({
      animationDuration: 150,
      tooltip: { trigger: "axis" },
      legend: {
        data: ["请求量", "异常 (≥400)"],
        bottom: 0,
        textStyle: { fontSize: 12, color: chartTheme.axis },
      },
      grid: { top: 16, left: 44, right: 36, bottom: 44 },
      xAxis: {
        type: "category",
        data: labels,
        axisLabel: { fontSize: 12, color: chartTheme.axis },
        axisLine: { lineStyle: { color: chartTheme.line } },
      },
      yAxis: [
        {
          type: "value",
          minInterval: 1,
          axisLabel: { fontSize: 12, color: chartTheme.axis },
          splitLine: { lineStyle: { color: chartTheme.grid } },
        },
        {
          type: "value",
          minInterval: 1,
          axisLabel: { fontSize: 12, color: chartTheme.err },
          splitLine: { show: false },
        },
      ],
      series: [
        {
          name: "请求量",
          type: "bar",
          yAxisIndex: 0,
          barMaxWidth: 22,
          itemStyle: { color: chartTheme.bar, borderRadius: [3, 3, 0, 0] },
          data: series.map((p) => p.requests),
        },
        {
          name: "异常 (≥400)",
          type: "line",
          yAxisIndex: 1,
          smooth: true,
          symbolSize: 5,
          itemStyle: { color: chartTheme.err },
          lineStyle: { width: 2, color: chartTheme.err },
          data: series.map((p) => p.errors),
        },
      ],
    }),
    [labels, series, chartTheme],
  );

  const tokensOption = useMemo<EChartsCoreOption>(
    () => ({
      animationDuration: 150,
      tooltip: { trigger: "axis" },
      grid: { top: 12, left: 48, right: 12, bottom: 26 },
      xAxis: {
        type: "category",
        data: labels,
        axisLabel: { fontSize: 12, color: chartTheme.axis },
        axisLine: { lineStyle: { color: chartTheme.line } },
      },
      yAxis: {
        type: "value",
        axisLabel: { fontSize: 12, color: chartTheme.axis },
        splitLine: { lineStyle: { color: chartTheme.grid } },
      },
      series: [
        {
          name: "Tokens",
          type: "bar",
          barMaxWidth: 18,
          itemStyle: { color: chartTheme.tokens, borderRadius: [3, 3, 0, 0] },
          data: series.map((p) => p.total_tokens),
        },
      ],
    }),
    [labels, series, chartTheme],
  );

  const latencyOption = useMemo<EChartsCoreOption>(
    () => ({
      animationDuration: 150,
      tooltip: { trigger: "axis" },
      legend: {
        data: ["P95 TTFT", "P95 总耗时"],
        bottom: 0,
        textStyle: { fontSize: 12, color: chartTheme.axis },
      },
      grid: { top: 12, left: 52, right: 12, bottom: 48 },
      xAxis: {
        type: "category",
        data: labels,
        axisLabel: { fontSize: 12, color: chartTheme.axis, margin: 10 },
        axisLine: { lineStyle: { color: chartTheme.line } },
      },
      yAxis: {
        type: "value",
        axisLabel: { fontSize: 12, color: chartTheme.axis, formatter: "{value}ms" },
        splitLine: { lineStyle: { color: chartTheme.grid } },
      },
      series: [
        {
          name: "P95 TTFT",
          type: "line",
          smooth: true,
          symbolSize: 4,
          itemStyle: { color: chartTheme.ttft },
          lineStyle: { width: 2, color: chartTheme.ttft },
          data: series.map((p) => Math.round(p.p95_ttft_ms)),
        },
        {
          name: "P95 总耗时",
          type: "line",
          smooth: true,
          symbolSize: 4,
          itemStyle: { color: chartTheme.e2e },
          lineStyle: { width: 2, color: chartTheme.e2e },
          data: series.map((p) => Math.round(p.p95_duration_ms)),
        },
      ],
    }),
    [labels, series, chartTheme],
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
          <div className="flex items-center gap-2 gw-surface rounded-[7px] px-3 h-8">
            <SwitchToggle
              id="dashboard-auto-refresh"
              size="sm"
              checked={autoRefresh}
              onCheckedChange={setAutoRefresh}
              label={autoRefresh ? (isVisible ? "15s 轮询" : "后台暂停") : "手动刷新"}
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
        <div className="gw-surface rounded-[10px] px-4 py-3 flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-4 text-xs">
            <span className="font-semibold text-[var(--text-primary)]">初始化向导</span>
            <Link
              to="/channels?new=1"
              className="inline-flex items-center gap-1.5 text-[var(--text-secondary)] hover:text-[var(--accent-brand-text)]"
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
              className="inline-flex items-center gap-1.5 text-[var(--text-secondary)] hover:text-[var(--accent-brand-text)]"
            >
              {models.length > 0 ? (
                <CheckCircle2 className="h-3.5 w-3.5 text-[var(--status-ok)]" />
              ) : (
                <Circle className="h-3.5 w-3.5 text-[var(--text-muted)]" />
              )}
              <span>2. 配置模型路由</span>
            </Link>
            <ArrowRight className="h-3 w-3 text-[var(--text-muted)]" />
            <Link
              to="/keys"
              className="inline-flex items-center gap-1.5 text-[var(--text-secondary)] hover:text-[var(--accent-brand-text)]"
            >
              <Circle className="h-3.5 w-3.5 text-[var(--text-muted)]" />
              <span>3. 签发密钥并调试</span>
            </Link>
          </div>
          <Link
            to="/playground"
            className="text-xs font-semibold text-[var(--accent-brand-text)] hover:underline"
          >
            前往调试台 →
          </Link>
        </div>
      ) : null}

      {summaryQuery.isError ? (
        <ErrorBanner
          title="监控总览加载失败"
          message={
            summaryQuery.error instanceof Error
              ? summaryQuery.error.message
              : "无法读取监控汇总数据"
          }
          onRetry={() => void summaryQuery.refetch()}
        />
      ) : null}

      {actionMsg ? <ActionNotice tone={actionMsg.tone} text={actionMsg.text} /> : null}

      {/* Unified 4-Cell Metric Strip (2x2 compact on mobile, 4x1 on xl) */}
      <section
        aria-label="核心指标总览"
        className="gw-surface rounded-[10px] grid grid-cols-2 xl:grid-cols-4 [&>*]:border-[var(--border-subtle)] [&>*]:border-b [&>*:nth-child(n+3)]:border-b-0 [&>*:nth-child(odd)]:border-r xl:[&>*]:border-b-0 xl:[&>*]:border-r xl:[&>*:last-child]:border-r-0"
      >
        {summaryQuery.isLoading ? (
          Array.from({ length: 4 }).map((_, i) => (
            <div key={i} className="p-3.5 sm:p-4 lg:p-5 animate-pulse space-y-2">
              <div className="h-3.5 w-20 bg-[var(--bg-muted)] rounded" />
              <div className="h-7 w-24 bg-[var(--bg-muted)] rounded" />
              <div className="h-3.5 w-28 bg-[var(--bg-muted)] rounded" />
            </div>
          ))
        ) : (
          <>
            <div className="p-3.5 sm:px-5 sm:py-4">
              <div className="flex items-center justify-between text-xs text-[var(--text-muted)] font-medium">
                <span>请求吞吐</span>
                <span className="font-mono font-semibold text-[var(--status-ok)] tabular-nums">
                  {formatPercent(metrics?.success_rate ?? 0)}
                </span>
              </div>
              <div className="mt-1 text-xl sm:text-2xl font-bold font-mono text-[var(--text-primary)] tabular-nums tracking-tight">
                {formatNumber(metrics?.total_requests ?? 0)}
              </div>
              <div className="mt-0.5 text-xs text-[var(--text-secondary)] tabular-nums">
                成功 {formatNumber(metrics?.success_requests ?? 0)} · 异常{" "}
                <span className={metrics?.error_requests ? "text-[var(--status-err)] font-semibold" : ""}>
                  {formatNumber(metrics?.error_requests ?? 0)}
                </span>
              </div>
            </div>

            <div className="p-3.5 sm:px-5 sm:py-4">
              <div className="flex items-center justify-between text-xs text-[var(--text-muted)] font-medium">
                <span>Token 消耗</span>
                <span className="hidden sm:inline font-mono">Total</span>
              </div>
              <div className="mt-1 text-xl sm:text-2xl font-bold font-mono text-[var(--text-primary)] tabular-nums tracking-tight">
                {formatCompactTokens(metrics?.total_tokens ?? 0)}
              </div>
              <div className="mt-0.5 text-xs text-[var(--text-secondary)] tabular-nums">
                入 {formatCompactTokens(metrics?.input_tokens ?? 0)} · 出{" "}
                {formatCompactTokens(metrics?.output_tokens ?? 0)}
              </div>
            </div>

            <div className="p-3.5 sm:px-5 sm:py-4">
              <div className="flex items-center justify-between text-xs text-[var(--text-muted)] font-medium">
                <span>P95 首字延迟</span>
                <span className="hidden sm:inline font-mono">TTFT</span>
              </div>
              <div className="mt-1 text-xl sm:text-2xl font-bold font-mono text-[var(--text-primary)] tabular-nums tracking-tight">
                {p95Ttft.num}
                <span className="text-xs sm:text-sm font-medium text-[var(--text-secondary)] ml-0.5">
                  {p95Ttft.unit}
                </span>
              </div>
              <div className="mt-0.5 text-xs text-[var(--text-secondary)] tabular-nums">
                P99 {formatMs(metrics?.p99_ttft_ms ?? 0)}
              </div>
            </div>

            <div className="p-3.5 sm:px-5 sm:py-4">
              <div className="flex items-center justify-between text-xs text-[var(--text-muted)] font-medium">
                <span>P95 端到端</span>
                <span className="hidden sm:inline font-mono">E2E</span>
              </div>
              <div className="mt-1 text-xl sm:text-2xl font-bold font-mono text-[var(--text-primary)] tabular-nums tracking-tight">
                {p95E2e.num}
                <span className="text-xs sm:text-sm font-medium text-[var(--text-secondary)] ml-0.5">
                  {p95E2e.unit}
                </span>
              </div>
              <div className="mt-0.5 text-xs text-[var(--text-secondary)] tabular-nums">
                P99 {formatMs(metrics?.p99_duration_ms ?? 0)}
              </div>
            </div>
          </>
        )}
      </section>

      {/* 7:5 Precision Matrix Grid */}
      <section className="grid grid-cols-1 xl:grid-cols-[7fr_5fr] gap-4 items-start">
        {/* Left: Telemetry Charts Panel */}
        <div className="gw-surface rounded-[10px] overflow-hidden">
          <div className="px-5 py-3 border-b border-[var(--border-subtle)] flex items-center justify-between">
            <h2 className="text-xs font-bold text-[var(--text-primary)] m-0">流量与延迟序列</h2>
            <span className="text-xs font-mono text-[var(--text-muted)]">{windowRange}</span>
          </div>

          <div className="p-4 space-y-4">
            <Suspense fallback={<SkeletonRows rows={4} />}>
              <EChartsPanel option={trafficOption} height={210} ariaLabel="请求吞吐与异常趋势图" />
            </Suspense>

            <div className="pt-4 border-t border-[var(--border-subtle)] grid grid-cols-1 md:grid-cols-2 gap-4">
              <div>
                <div className="flex items-center justify-between mb-1.5 text-xs">
                  <span className="font-semibold text-[var(--text-secondary)]">Token 分桶</span>
                  <span className="font-mono text-[var(--text-muted)]">Tokens</span>
                </div>
                <Suspense fallback={<SkeletonRows rows={3} />}>
                  <EChartsPanel option={tokensOption} height={150} ariaLabel="Token 消耗分布图" />
                </Suspense>
              </div>
              <div>
                <div className="flex items-center justify-between mb-1.5 text-xs">
                  <span className="font-semibold text-[var(--text-secondary)]">延迟趋势对比</span>
                  <span className="font-mono text-[var(--text-muted)]">ms</span>
                </div>
                <Suspense fallback={<SkeletonRows rows={3} />}>
                  <EChartsPanel option={latencyOption} height={150} ariaLabel="延迟趋势图" />
                </Suspense>
              </div>
            </div>
          </div>
        </div>

        {/* Right: Upstream Channel Circuit Matrix */}
        <div className="gw-surface rounded-[10px] overflow-hidden">
          <div className="px-5 py-3 border-b border-[var(--border-subtle)] flex items-center justify-between">
            <h2 className="text-xs font-bold text-[var(--text-primary)] m-0">上游渠道熔断矩阵</h2>
            <span className="text-xs font-mono text-[var(--text-muted)] tabular-nums">
              {channels.length} 渠道
            </span>
          </div>

          {summaryQuery.isLoading ? (
            <div className="p-4">
              <SkeletonRows rows={4} />
            </div>
          ) : channels.length === 0 ? (
            <div className="p-4">
              <EmptyState
                icon={<Server className="h-7 w-7" />}
                title="暂无渠道"
                action={
                  <Button variant="primary" size="sm" onClick={() => navigate("/channels?new=1")}>
                    添加渠道
                  </Button>
                }
              />
            </div>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-left border-collapse text-xs">
                <thead>
                  <tr className="border-b border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[var(--text-muted)]">
                    <th className="py-2.5 px-4 font-semibold">渠道</th>
                    <th className="py-2.5 px-3 font-semibold">协议</th>
                    <th className="py-2.5 px-3 font-semibold">熔断</th>
                    <th className="py-2.5 px-4 font-semibold text-right">控制</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--border-subtle)]">
                  {channels.map((ch) => (
                    <tr key={ch.id} className="hover:bg-[var(--bg-surface-hover)]">
                      <td className="py-3 px-4">
                        <div className="font-semibold text-[var(--text-primary)] text-sm">
                          {ch.name}
                        </div>
                        <div className="font-mono text-xs text-[var(--text-muted)] truncate max-w-[180px]">
                          {ch.circuit_state === "open"
                            ? formatRelativeUntil(ch.open_until, nowMs)
                            : ch.consecutive_failures > 0
                              ? `连续失败 ${ch.consecutive_failures}`
                              : ch.api_key_mask}
                        </div>
                      </td>
                      <td className="py-3 px-3">
                        <ProtocolModeBadge mode={ch.protocol_mode} />
                      </td>
                      <td className="py-3 px-3">
                        <CircuitStateBadge state={ch.circuit_state} />
                      </td>
                      <td className="py-3 px-4 text-right whitespace-nowrap">
                        <div className="inline-flex items-center gap-2">
                          {ch.circuit_state !== "closed" || ch.consecutive_failures > 0 ? (
                            <Button
                              variant="danger-soft"
                              size="sm"
                              loading={resettingId === ch.id}
                              icon={<RotateCcw className="h-3 w-3" />}
                              onClick={() => resetMutation.mutate(ch)}
                            >
                              重置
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

          <div className="px-4 py-3 border-t border-[var(--border-subtle)] bg-[var(--bg-canvas)] flex items-center justify-between text-xs text-[var(--text-secondary)]">
            <span className="tabular-nums">逻辑模型 {models.length} 个</span>
            <div className="flex items-center gap-3 font-semibold">
              <Link to="/channels" className="text-[var(--accent-brand-text)] hover:underline">
                管理渠道
              </Link>
              <Link to="/routing" className="text-[var(--accent-brand-text)] hover:underline">
                查看路由 →
              </Link>
            </div>
          </div>
        </div>
      </section>
    </div>
  );
}

export default DashboardPage;
