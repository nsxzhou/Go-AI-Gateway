import { lazy, Suspense, useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Activity, AlertTriangle, ArrowRight, RefreshCw, RotateCcw } from "lucide-react";
import { Link } from "react-router-dom";
import type { EChartsCoreOption } from "echarts/core";
import { fetchDashboardSummary, resetChannelCircuit } from "../api/admin";
import { ApiClientError } from "../api/client";
import type { Channel, DashboardWindow } from "../api/types";
import { CircuitStateBadge, ProtocolModeBadge } from "../components/ui/Badge";
import { Button } from "../components/ui/Button";
import { EmptyState, ErrorBanner, SkeletonRows } from "../components/ui/Feedback";
import { SwitchToggle } from "../components/ui/FormFields";
import {
  formatBucketLabel,
  formatCompactTokens,
  formatMs,
  formatNumber,
  formatPercent,
  formatRelativeUntil,
} from "../lib/format";

const EChartsPanel = lazy(() => import("../components/charts/EChartsPanel"));

const windows: Array<{ value: DashboardWindow; label: string }> = [
  { value: "1h", label: "最近 1h" },
  { value: "24h", label: "最近 24h" },
  { value: "7d", label: "最近 7d" },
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
  const [windowRange, setWindowRange] = useState<DashboardWindow>("1h");
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [resettingId, setResettingId] = useState<string | null>(null);
  const [actionMsg, setActionMsg] = useState<{ tone: "ok" | "err"; text: string } | null>(null);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const isVisible = usePageVisible();

  const summaryQuery = useQuery({
    queryKey: ["dashboard", "summary", windowRange],
    queryFn: () => fetchDashboardSummary(windowRange),
    refetchInterval: autoRefresh && isVisible ? 15_000 : false,
  });

  const hasOpenCircuit = useMemo(
    () => summaryQuery.data?.channels.some((c) => c.circuit_state === "open") ?? false,
    [summaryQuery.data?.channels],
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
      setActionMsg({
        tone: "ok",
        text: `已向集群广播重置 Channel "${updated.name}" 熔断器`,
      });
      void queryClient.invalidateQueries({ queryKey: ["dashboard"] });
      void queryClient.invalidateQueries({ queryKey: ["channels"] });
    },
    onError: (err) => {
      const msg = err instanceof ApiClientError ? err.message : "重置熔断失败";
      setActionMsg({ tone: "err", text: msg });
    },
    onSettled: () => setResettingId(null),
  });

  const series = useMemo(() => summaryQuery.data?.series ?? [], [summaryQuery.data?.series]);
  const labels = useMemo(
    () => series.map((pt) => formatBucketLabel(pt.bucket_start, windowRange)),
    [series, windowRange],
  );

  const trafficOption = useMemo<EChartsCoreOption>(
    () => ({
      tooltip: { trigger: "axis" },
      legend: { data: ["总请求", "异常请求 (≥400)"], bottom: 2, textStyle: { fontSize: 11 } },
      grid: { top: 18, left: 42, right: 16, bottom: 48 },
      xAxis: {
        type: "category",
        data: labels,
        axisLabel: { fontSize: 11, color: "#64748b" },
        axisLine: { lineStyle: { color: "#e2e8f0" } },
      },
      yAxis: {
        type: "value",
        minInterval: 1,
        axisLabel: { fontSize: 11, color: "#64748b" },
        splitLine: { lineStyle: { color: "#f1f5f9" } },
      },
      series: [
        {
          name: "总请求",
          type: "bar",
          barMaxWidth: 20,
          itemStyle: { color: "#0f172a", borderRadius: [3, 3, 0, 0] },
          data: series.map((p) => p.requests),
        },
        {
          name: "异常请求 (≥400)",
          type: "line",
          smooth: true,
          symbolSize: 5,
          itemStyle: { color: "#dc2626" },
          lineStyle: { width: 2, color: "#dc2626" },
          data: series.map((p) => p.errors),
        },
      ],
    }),
    [labels, series],
  );

  const tokensOption = useMemo<EChartsCoreOption>(
    () => ({
      tooltip: { trigger: "axis" },
      grid: { top: 18, left: 50, right: 16, bottom: 26 },
      xAxis: {
        type: "category",
        data: labels,
        axisLabel: { fontSize: 11, color: "#64748b" },
        axisLine: { lineStyle: { color: "#e2e8f0" } },
      },
      yAxis: {
        type: "value",
        axisLabel: { fontSize: 11, color: "#64748b" },
        splitLine: { lineStyle: { color: "#f1f5f9" } },
      },
      series: [
        {
          name: "Total Tokens",
          type: "bar",
          barMaxWidth: 22,
          itemStyle: { color: "#2563eb", borderRadius: [3, 3, 0, 0] },
          data: series.map((p) => p.total_tokens),
        },
      ],
    }),
    [labels, series],
  );

  const latencyOption = useMemo<EChartsCoreOption>(
    () => ({
      tooltip: { trigger: "axis" },
      legend: { data: ["P95 TTFT (ms)", "P95 总耗时 (ms)"], bottom: 2, textStyle: { fontSize: 11 } },
      grid: { top: 18, left: 50, right: 16, bottom: 48 },
      xAxis: {
        type: "category",
        data: labels,
        axisLabel: { fontSize: 11, color: "#64748b" },
        axisLine: { lineStyle: { color: "#e2e8f0" } },
      },
      yAxis: {
        type: "value",
        axisLabel: { fontSize: 11, color: "#64748b", formatter: "{value} ms" },
        splitLine: { lineStyle: { color: "#f1f5f9" } },
      },
      series: [
        {
          name: "P95 TTFT (ms)",
          type: "line",
          smooth: true,
          symbolSize: 5,
          itemStyle: { color: "#059669" },
          lineStyle: { width: 2, color: "#059669" },
          data: series.map((p) => Math.round(p.p95_ttft_ms)),
        },
        {
          name: "P95 总耗时 (ms)",
          type: "line",
          smooth: true,
          symbolSize: 5,
          itemStyle: { color: "#d97706" },
          lineStyle: { width: 2, color: "#d97706" },
          data: series.map((p) => Math.round(p.p95_duration_ms)),
        },
      ],
    }),
    [labels, series],
  );

  const metrics = summaryQuery.data?.summary;
  const channels = summaryQuery.data?.channels ?? [];

  return (
    <div className="space-y-5">
      {/* Top control bar */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="inline-flex rounded-lg border border-slate-200 bg-white p-0.5 shadow-xs">
          {windows.map((w) => (
            <button
              key={w.value}
              type="button"
              onClick={() => setWindowRange(w.value)}
              className={`px-3 py-1.5 text-xs font-medium rounded-md transition-colors cursor-pointer ${
                windowRange === w.value
                  ? "bg-slate-900 text-white"
                  : "text-slate-600 hover:text-slate-900"
              }`}
            >
              {w.label}
            </button>
          ))}
        </div>

        <div className="flex flex-wrap items-center gap-4">
          <div className="flex items-center gap-2 bg-white border border-slate-200 rounded-lg px-3 py-1.5">
            <SwitchToggle
              id="dashboard-auto-refresh"
              checked={autoRefresh}
              onCheckedChange={setAutoRefresh}
              label={
                autoRefresh
                  ? isVisible
                    ? "15s 自动刷新"
                    : "后台已暂停"
                  : "手动刷新模式"
              }
            />
          </div>
          <Button
            variant="secondary"
            size="sm"
            loading={summaryQuery.isFetching}
            icon={<RefreshCw className="h-3.5 w-3.5" />}
            onClick={() => void summaryQuery.refetch()}
          >
            立即刷新
          </Button>
        </div>
      </div>

      {summaryQuery.isError ? (
        <ErrorBanner
          title="监控总览加载失败"
          message={
            summaryQuery.error instanceof Error
              ? summaryQuery.error.message
              : "无法读取 /admin/v1/dashboard/summary"
          }
          onRetry={() => void summaryQuery.refetch()}
        />
      ) : null}

      {actionMsg ? (
        <div
          className={`px-4 py-2.5 rounded-lg border text-xs ${
            actionMsg.tone === "ok"
              ? "bg-emerald-50 border-emerald-200 text-emerald-800"
              : "bg-red-50 border-red-200 text-red-700"
          }`}
        >
          {actionMsg.text}
        </div>
      ) : null}

      {/* KPI Cards */}
      <section aria-label="核心指标总览" className="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-4">
        {summaryQuery.isLoading ? (
          Array.from({ length: 4 }).map((_, i) => (
            <div key={i} className="h-28 rounded-xl bg-white border border-slate-200 p-4 animate-pulse">
              <div className="h-3 w-24 bg-slate-100 rounded mb-4" />
              <div className="h-7 w-32 bg-slate-100 rounded mb-2" />
              <div className="h-3 w-40 bg-slate-100 rounded" />
            </div>
          ))
        ) : (
          <>
            <div className="rounded-xl bg-white border border-slate-200 p-4">
              <div className="flex items-center justify-between text-xs text-slate-500">
                <span>请求总量与成功率</span>
                <span className="font-mono text-emerald-700 font-semibold tabular-nums">
                  {formatPercent(metrics?.success_rate ?? 0)}
                </span>
              </div>
              <div className="mt-2 text-2xl font-semibold text-slate-900 tabular-nums">
                {formatNumber(metrics?.total_requests ?? 0)}
              </div>
              <div className="mt-1.5 text-xs text-slate-500 tabular-nums">
                成功 {formatNumber(metrics?.success_requests ?? 0)} · 异常{" "}
                <span className={metrics?.error_requests ? "text-red-600 font-medium" : ""}>
                  {formatNumber(metrics?.error_requests ?? 0)}
                </span>
              </div>
            </div>

            <div className="rounded-xl bg-white border border-slate-200 p-4">
              <div className="text-xs text-slate-500">Token 累计消耗</div>
              <div className="mt-2 text-2xl font-semibold text-slate-900 tabular-nums">
                {formatCompactTokens(metrics?.total_tokens ?? 0)}
              </div>
              <div className="mt-1.5 text-xs text-slate-500 tabular-nums">
                Input {formatCompactTokens(metrics?.input_tokens ?? 0)} · Output{" "}
                {formatCompactTokens(metrics?.output_tokens ?? 0)}
              </div>
            </div>

            <div className="rounded-xl bg-white border border-slate-200 p-4">
              <div className="text-xs text-slate-500">P95 首字节延迟 (TTFT)</div>
              <div className="mt-2 text-2xl font-semibold text-slate-900 tabular-nums">
                {formatMs(metrics?.p95_ttft_ms ?? 0)}
              </div>
              <div className="mt-1.5 text-xs text-slate-500 tabular-nums">
                P99 TTFT {formatMs(metrics?.p99_ttft_ms ?? 0)}（仅流式有效样本）
              </div>
            </div>

            <div className="rounded-xl bg-white border border-slate-200 p-4">
              <div className="text-xs text-slate-500">P95 端到端总耗时</div>
              <div className="mt-2 text-2xl font-semibold text-slate-900 tabular-nums">
                {formatMs(metrics?.p95_duration_ms ?? 0)}
              </div>
              <div className="mt-1.5 text-xs text-slate-500 tabular-nums">
                P99 总耗时 {formatMs(metrics?.p99_duration_ms ?? 0)}
              </div>
            </div>
          </>
        )}
      </section>

      {metrics && metrics.total_requests === 0 ? (
        <div className="flex items-center justify-between gap-3 px-4 py-2.5 rounded-xl border border-slate-200 bg-white text-xs text-slate-600">
          <span>当前 {windowRange} 时间窗暂无推理记录，可在配置 Channel 与 Virtual Key 后前往调试台发起请求。</span>
          <Link
            to="/playground"
            className="inline-flex items-center gap-1 font-medium text-blue-600 hover:text-blue-700 shrink-0"
          >
            前往 Playground <ArrowRight className="h-3.5 w-3.5" />
          </Link>
        </div>
      ) : null}

      {/* ECharts time-series */}
      <section className="grid grid-cols-1 lg:grid-cols-3 gap-4">
        <div className="rounded-xl bg-white border border-slate-200 p-4">
          <div className="flex items-center justify-between mb-2">
            <h2 className="text-sm font-semibold text-slate-900 m-0">请求吞吐与异常</h2>
            <span className="text-[11px] text-slate-400 font-mono">{windowRange}</span>
          </div>
          <Suspense fallback={<SkeletonRows rows={4} />}>
            <EChartsPanel option={trafficOption} height={220} ariaLabel="请求吞吐与异常趋势图" />
          </Suspense>
        </div>

        <div className="rounded-xl bg-white border border-slate-200 p-4">
          <div className="flex items-center justify-between mb-2">
            <h2 className="text-sm font-semibold text-slate-900 m-0">Token 消耗分布</h2>
            <span className="text-[11px] text-slate-400 font-mono">Tokens</span>
          </div>
          <Suspense fallback={<SkeletonRows rows={4} />}>
            <EChartsPanel option={tokensOption} height={220} ariaLabel="Token 消耗分布图" />
          </Suspense>
        </div>

        <div className="rounded-xl bg-white border border-slate-200 p-4">
          <div className="flex items-center justify-between mb-2">
            <h2 className="text-sm font-semibold text-slate-900 m-0">P95 延迟对比</h2>
            <span className="text-[11px] text-slate-400 font-mono">ms</span>
          </div>
          <Suspense fallback={<SkeletonRows rows={4} />}>
            <EChartsPanel option={latencyOption} height={220} ariaLabel="P95 TTFT 与总耗时折线图" />
          </Suspense>
        </div>
      </section>

      {/* Channel Live Circuit Breakers */}
      <section className="rounded-xl bg-white border border-slate-200 overflow-hidden">
        <div className="px-5 py-3.5 border-b border-slate-200 flex items-center justify-between gap-3">
          <div>
            <h2 className="text-sm font-semibold text-slate-900 m-0">
              Channel 实时熔断健康状态
            </h2>
            <p className="text-xs text-slate-500 m-0 mt-0.5">
              反映当前网关实例内存中的三态熔断器（Closed / Half-Open / Open），手动重置将通过 Redis Pub/Sub 广播集群节点。
            </p>
          </div>
          <Link
            to="/routing?tab=channels"
            className="text-xs font-medium text-blue-600 hover:text-blue-700 shrink-0"
          >
            管理 Channel →
          </Link>
        </div>

        {summaryQuery.isLoading ? (
          <div className="p-5">
            <SkeletonRows rows={3} />
          </div>
        ) : channels.length === 0 ? (
          <div className="p-5">
            <EmptyState
              icon={<Activity className="h-8 w-8" />}
              title="尚未配置上游 Channel"
              description="先创建一个 OpenAI 兼容上游 Channel 并绑定逻辑 Model，即可在此实时监控其熔断状态。"
              action={
                <Link
                  to="/routing?tab=channels"
                  className="inline-flex items-center gap-1.5 h-8 px-3 rounded-lg bg-slate-900 text-white text-xs font-medium hover:bg-slate-800"
                >
                  前往配置 Channel
                </Link>
              }
            />
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left border-collapse text-sm">
              <thead>
                <tr className="border-b border-slate-200 bg-slate-50/70 text-xs text-slate-500">
                  <th className="py-2.5 px-4 font-medium">Channel</th>
                  <th className="py-2.5 px-4 font-medium">协议模式</th>
                  <th className="py-2.5 px-4 font-medium">启用状态</th>
                  <th className="py-2.5 px-4 font-medium">熔断状态</th>
                  <th className="py-2.5 px-4 font-medium">连续失败</th>
                  <th className="py-2.5 px-4 font-medium">冷却恢复</th>
                  <th className="py-2.5 px-4 font-medium text-right">操作</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100">
                {channels.map((ch) => (
                  <tr key={ch.id} className="hover:bg-slate-50/60">
                    <td className="py-3 px-4">
                      <div className="font-medium text-slate-900">{ch.name}</div>
                      <div className="text-xs text-slate-400 font-mono truncate max-w-xs">
                        {ch.base_url}
                      </div>
                    </td>
                    <td className="py-3 px-4">
                      <ProtocolModeBadge mode={ch.protocol_mode} />
                    </td>
                    <td className="py-3 px-4">
                      <span
                        className={`text-xs font-medium ${
                          ch.enabled ? "text-emerald-700" : "text-slate-400"
                        }`}
                      >
                        {ch.enabled ? "启用" : "已禁用"}
                      </span>
                    </td>
                    <td className="py-3 px-4">
                      <CircuitStateBadge state={ch.circuit_state} />
                    </td>
                    <td className="py-3 px-4 tabular-nums font-mono text-xs">
                      {ch.consecutive_failures > 0 ? (
                        <span className="inline-flex items-center gap-1 text-amber-700 font-medium">
                          <AlertTriangle className="h-3 w-3" />
                          {ch.consecutive_failures}
                        </span>
                      ) : (
                        <span className="text-slate-500">0</span>
                      )}
                    </td>
                    <td className="py-3 px-4 tabular-nums text-xs text-slate-600">
                      {ch.circuit_state === "open"
                        ? formatRelativeUntil(ch.open_until, nowMs)
                        : "—"}
                    </td>
                    <td className="py-3 px-4 text-right">
                      <Button
                        variant="secondary"
                        size="sm"
                        loading={resettingId === ch.id}
                        icon={<RotateCcw className="h-3 w-3" />}
                        onClick={() => resetMutation.mutate(ch)}
                      >
                        重置熔断
                      </Button>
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
