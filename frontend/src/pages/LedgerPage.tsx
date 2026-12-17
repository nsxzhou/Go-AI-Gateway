import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ChevronLeft, ChevronRight, Play, ReceiptText, RefreshCw } from "lucide-react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { listLedger, listTenants, listVirtualKeys } from "../api/admin";
import type { LedgerQueryFilter, LedgerRow } from "../api/types";
import { Badge, HttpStatusBadge } from "../components/ui/Badge";
import { Button } from "../components/ui/Button";
import { CopyButton, EmptyState, ErrorBanner, SkeletonRows } from "../components/ui/Feedback";
import { SearchInput, SelectInput, TextInput } from "../components/ui/FormFields";
import { SlideOver } from "../components/ui/SlideOver";
import { formatDateTime, formatMs, formatNumber } from "../lib/format";
import { useMediaQuery } from "../lib/useMediaQuery";

type TimePreset = "all" | "15m" | "1h" | "24h" | "7d" | "custom";
type StatusPreset = "" | "2xx" | "4xx" | "5xx" | "custom";

function formatIsoToLocalInput(raw: string): string {
  if (!raw) return "";
  if (/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(raw)) return raw;
  const d = new Date(raw);
  if (Number.isNaN(d.getTime())) return raw;
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function computePresetRange(preset: Exclude<TimePreset, "all" | "custom">): { from: string } {
  const now = Date.now();
  const offsets: Record<Exclude<TimePreset, "all" | "custom">, number> = {
    "15m": 15 * 60 * 1000,
    "1h": 60 * 60 * 1000,
    "24h": 24 * 60 * 60 * 1000,
    "7d": 7 * 24 * 60 * 60 * 1000,
  };
  return { from: new Date(now - offsets[preset]).toISOString() };
}

export function LedgerPage() {
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const isMobile = useMediaQuery("(max-width: 767px)");
  const highlightRequestId = searchParams.get("highlight") ?? "";

  const tenantId = searchParams.get("tenant_id") ?? "";
  const virtualKeyId = searchParams.get("virtual_key_id") ?? "";
  const modelQuery = searchParams.get("model") ?? "";

  const rawStatus = searchParams.get("status") ?? "";
  const isDirectThreeDigit = /^\d{3}$/.test(rawStatus);
  const statusPreset: StatusPreset =
    rawStatus === "2xx" || rawStatus === "4xx" || rawStatus === "5xx" || rawStatus === "custom"
      ? rawStatus
      : isDirectThreeDigit
        ? "custom"
        : "";
  const customStatus = searchParams.get("custom_status") ?? (isDirectThreeDigit ? rawStatus : "");

  const rawTime = searchParams.get("time") ?? "";
  const rawFrom = searchParams.get("from") ?? "";
  const rawTo = searchParams.get("to") ?? "";
  const timePreset: TimePreset =
    rawTime === "15m" || rawTime === "1h" || rawTime === "24h" || rawTime === "7d" || rawTime === "custom"
      ? rawTime
      : rawFrom || rawTo
        ? "custom"
        : "all";
  const customFrom = formatIsoToLocalInput(rawFrom);
  const customTo = formatIsoToLocalInput(rawTo);

  const rawPage = Number(searchParams.get("page") ?? "1");
  const page = Number.isInteger(rawPage) && rawPage > 0 ? rawPage : 1;
  const rawPageSize = Number(searchParams.get("page_size") ?? "20");
  const pageSize = rawPageSize === 50 || rawPageSize === 100 ? rawPageSize : 20;

  const [manualSelectedRow, setManualSelectedRow] = useState<LedgerRow | null>(null);
  const [dismissedHighlight, setDismissedHighlight] = useState("");

  const patchParams = (updates: Record<string, string | null>, resetPage = true) => {
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev);
      for (const [k, v] of Object.entries(updates)) {
        if (v === null || v === "") next.delete(k);
        else next.set(k, v);
      }
      if (resetPage && !("page" in updates)) {
        next.delete("page");
      }
      return next;
    }, { replace: true });
  };

  const tenantsQuery = useQuery({ queryKey: ["tenants"], queryFn: listTenants });
  const vkeysQuery = useQuery({
    queryKey: ["virtual-keys", tenantId || "all"],
    queryFn: () => listVirtualKeys(tenantId || undefined),
  });

  const filter = useMemo<LedgerQueryFilter>(() => {
    const f: LedgerQueryFilter = {
      tenant_id: tenantId || undefined,
      virtual_key_id: virtualKeyId || undefined,
      model: modelQuery.trim() || undefined,
      page,
      page_size: pageSize,
    };

    if (statusPreset === "custom") {
      if (/^\d{3}$/.test(customStatus.trim())) {
        f.status = customStatus.trim();
      }
    } else if (statusPreset) {
      f.status = statusPreset;
    }

    if (timePreset === "custom") {
      if (rawFrom) {
        const d = new Date(rawFrom);
        if (!Number.isNaN(d.getTime())) f.from = d.toISOString();
      }
      if (rawTo) {
        const d = new Date(rawTo);
        if (!Number.isNaN(d.getTime())) f.to = d.toISOString();
      }
    } else if (timePreset !== "all") {
      f.from = computePresetRange(timePreset).from;
    }

    return f;
  }, [
    tenantId,
    virtualKeyId,
    modelQuery,
    statusPreset,
    customStatus,
    timePreset,
    rawFrom,
    rawTo,
    page,
    pageSize,
  ]);

  const ledgerQuery = useQuery({
    queryKey: ["ledger", filter],
    queryFn: () => listLedger(filter),
  });

  const rows = useMemo(() => ledgerQuery.data?.data ?? [], [ledgerQuery.data?.data]);
  const meta = ledgerQuery.data?.meta ?? { total: 0, page: 1, page_size: pageSize };
  const totalPages = Math.max(1, Math.ceil(meta.total / meta.page_size));

  const selectedRow = useMemo(() => {
    if (manualSelectedRow) return manualSelectedRow;
    if (highlightRequestId && dismissedHighlight !== highlightRequestId) {
      return rows.find((r) => r.request_id === highlightRequestId) ?? null;
    }
    return null;
  }, [manualSelectedRow, highlightRequestId, dismissedHighlight, rows]);

  const highlightMissing = Boolean(
    highlightRequestId &&
      dismissedHighlight !== highlightRequestId &&
      ledgerQuery.isSuccess &&
      !rows.some((r) => r.request_id === highlightRequestId),
  );

  const resetFilters = () => {
    setSearchParams({}, { replace: true });
    setManualSelectedRow(null);
    setDismissedHighlight("");
  };

  return (
    <div className="space-y-4">
      {ledgerQuery.isError ? (
        <ErrorBanner
          title="日志查询失败"
          message={ledgerQuery.error instanceof Error ? ledgerQuery.error.message : "请求异常"}
          onRetry={() => void ledgerQuery.refetch()}
        />
      ) : null}

      {highlightMissing ? (
        <div className="gw-notice-in gw-surface rounded-[var(--radius-md)] px-4 py-2.5 flex flex-wrap items-center justify-between gap-3 text-xs">
          <span className="text-[var(--text-secondary)]">
            未在当前页定位到请求{" "}
            <code className="font-mono text-[var(--text-primary)]">{highlightRequestId}</code>
          </span>
          <div className="flex items-center gap-2">
            <Button
              variant="secondary"
              size="sm"
              loading={ledgerQuery.isFetching}
              onClick={() => void ledgerQuery.refetch()}
            >
              刷新重试
            </Button>
            <Button variant="ghost" size="sm" onClick={resetFilters}>
              查看全部记录
            </Button>
          </div>
        </div>
      ) : null}

      <section className="gw-stagger-in gw-surface rounded-[var(--radius-md)] overflow-hidden">
        {/* Compact Filter Bar */}
        <div className="p-4 border-b border-[var(--border-hairline)] space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2.5">
            <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-5 gap-2.5 flex-1">
              <SelectInput
                aria-label="按租户筛选"
                className="text-xs"
                value={tenantId}
                onChange={(e) => {
                  patchParams({ tenant_id: e.target.value, virtual_key_id: null });
                }}
              >
                <option value="">全部租户</option>
                {(tenantsQuery.data ?? []).map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.name}
                  </option>
                ))}
              </SelectInput>

              <SelectInput
                aria-label="按访问密钥筛选"
                className="text-xs"
                value={virtualKeyId}
                onChange={(e) => {
                  patchParams({ virtual_key_id: e.target.value });
                }}
              >
                <option value="">全部密钥</option>
                {(vkeysQuery.data ?? []).map((vk) => (
                  <option key={vk.id} value={vk.id}>
                    {vk.name} ({vk.key_prefix})
                  </option>
                ))}
              </SelectInput>

              <SearchInput
                ariaLabel="按模型筛选"
                value={modelQuery}
                onChange={(next) => {
                  patchParams({ model: next });
                }}
                placeholder="对外模型 / 重定向模型"
              />

              <div className="flex items-center gap-2">
                <SelectInput
                  aria-label="按 HTTP 状态筛选"
                  className="text-xs"
                  value={statusPreset}
                  onChange={(e) => {
                    const nextStatus = e.target.value as StatusPreset;
                    patchParams({
                      status: nextStatus || null,
                      custom_status: nextStatus === "custom" ? customStatus : null,
                    });
                  }}
                >
                  <option value="">全部状态码</option>
                  <option value="2xx">2xx 成功</option>
                  <option value="4xx">4xx 请求异常</option>
                  <option value="5xx">5xx 上游/网关异常</option>
                  <option value="custom">自定义状态码</option>
                </SelectInput>
                {statusPreset === "custom" ? (
                  <TextInput
                    aria-label="三位 HTTP 状态码"
                    className="w-20 font-mono text-xs"
                    value={customStatus}
                    maxLength={3}
                    onChange={(e) => {
                      patchParams({ status: "custom", custom_status: e.target.value });
                    }}
                    placeholder="429"
                  />
                ) : null}
              </div>

              <SelectInput
                aria-label="时间范围预设"
                className="text-xs"
                value={timePreset}
                onChange={(e) => {
                  const nextTime = e.target.value as TimePreset;
                  patchParams({
                    time: nextTime === "all" ? null : nextTime,
                    from: nextTime === "custom" ? rawFrom || null : null,
                    to: nextTime === "custom" ? rawTo || null : null,
                  });
                }}
              >
                <option value="all">全部时间</option>
                <option value="15m">最近 15 分钟</option>
                <option value="1h">最近 1 小时</option>
                <option value="24h">最近 24 小时</option>
                <option value="7d">最近 7 天</option>
                <option value="custom">自定义区间</option>
              </SelectInput>
            </div>

            <div className="flex items-center gap-2 shrink-0">
              <Button variant="ghost" size="md" onClick={resetFilters}>
                重置
              </Button>
              <Button
                variant="secondary"
                size="md"
                loading={ledgerQuery.isFetching}
                icon={<RefreshCw className="h-3.5 w-3.5" />}
                onClick={() => void ledgerQuery.refetch()}
              >
                刷新
              </Button>
            </div>
          </div>

          {timePreset === "custom" ? (
            <div className="flex flex-wrap items-center gap-3 pt-1 text-xs text-[var(--text-secondary)]">
              <span>起：</span>
              <TextInput
                type="datetime-local"
                className="w-52 text-xs"
                value={customFrom}
                onChange={(e) => {
                  patchParams({ time: "custom", from: e.target.value || null });
                }}
              />
              <span>止：</span>
              <TextInput
                type="datetime-local"
                className="w-52 text-xs"
                value={customTo}
                onChange={(e) => {
                  patchParams({ time: "custom", to: e.target.value || null });
                }}
              />
            </div>
          ) : null}
        </div>

        {/* Table Body */}
        {ledgerQuery.isLoading ? (
          <div className="p-5">
            <SkeletonRows rows={6} />
          </div>
        ) : rows.length === 0 ? (
          <EmptyState
            icon={<ReceiptText className="h-6 w-6" />}
            title="暂无匹配的调用日志"
            action={
              (tenantId || virtualKeyId || modelQuery || statusPreset || timePreset !== "all") ? (
                <Button variant="secondary" size="sm" onClick={resetFilters}>
                  清空筛选条件
                </Button>
              ) : undefined
            }
          />
        ) : isMobile ? (
          <>
            <div className="divide-y divide-[var(--border-hairline)]">
              {rows.map((row) => (
                <div
                  key={row.id}
                  onClick={() => setManualSelectedRow(row)}
                  className="p-4 space-y-2 cursor-pointer hover:bg-[var(--bg-surface-hover)] transition-colors duration-120"
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5 min-w-0">
                      <span className="font-mono text-xs font-semibold text-[var(--text-primary)] truncate">
                        {row.model_name || "—"}
                      </span>
                      <Badge tone="neutral">{row.stream ? "流式" : "非流式"}</Badge>
                    </div>
                    <HttpStatusBadge status={row.http_status} />
                  </div>
                  <div className="text-xs font-mono text-[var(--text-muted)] break-all">
                    {row.endpoint}
                    {row.upstream_model ? ` → ${row.upstream_model}` : ""}
                  </div>
                  <div className="flex items-center justify-between text-xs text-[var(--text-secondary)] tabular-nums">
                    <span>
                      {row.tenant_name || row.tenant_id} · {row.channel_name || "—"}
                    </span>
                    <span className="font-mono font-semibold text-[var(--text-primary)]">
                      {formatNumber(row.total_tokens)} tok
                    </span>
                  </div>
                  <div className="flex items-center justify-between text-xs text-[var(--text-muted)] tabular-nums">
                    <span>{formatDateTime(row.created_at)}</span>
                    <span className="font-mono">
                      {row.stream ? `${formatMs(row.ttft_ms)} / ` : ""}
                      {formatMs(row.duration_ms)}
                    </span>
                  </div>
                </div>
              ))}
            </div>
            <div className="px-4 py-3 border-t border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] flex flex-wrap items-center justify-between gap-3 text-xs text-[var(--text-secondary)]">
              <div className="tabular-nums">
                共 <strong>{formatNumber(meta.total)}</strong> 条 · 第 {meta.page} / {totalPages} 页
              </div>
              <div className="flex items-center gap-2">
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={meta.page <= 1}
                  icon={<ChevronLeft className="h-3.5 w-3.5" />}
                  onClick={() =>
                    patchParams({ page: page > 2 ? String(page - 1) : null }, false)
                  }
                >
                  上一页
                </Button>
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={meta.page >= totalPages}
                  icon={<ChevronRight className="h-3.5 w-3.5" />}
                  onClick={() => patchParams({ page: String(Math.min(totalPages, page + 1)) }, false)}
                >
                  下一页
                </Button>
              </div>
            </div>
          </>
        ) : (
          <>
            <div className="overflow-x-auto">
              <table className="w-full text-left border-collapse text-sm">
                <thead>
                  <tr className="border-b border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] text-[11px] font-medium text-[var(--text-muted)]">
                    <th className="py-2.5 px-4 font-medium whitespace-nowrap">请求时间 / Request ID</th>
                    <th className="py-2.5 px-4 font-medium whitespace-nowrap">租户 / 密钥</th>
                    <th className="py-2.5 px-4 font-medium whitespace-nowrap">接口与模型</th>
                    <th className="py-2.5 px-4 font-medium whitespace-nowrap">路由渠道</th>
                    <th className="py-2.5 px-4 font-medium whitespace-nowrap">Token 用量</th>
                    <th className="py-2.5 px-4 font-medium whitespace-nowrap">首字 / 总耗时</th>
                    <th className="py-2.5 px-4 font-medium whitespace-nowrap">状态</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--border-hairline)]">
                  {rows.map((row) => {
                    const isHighlighted =
                      highlightRequestId !== "" && row.request_id === highlightRequestId;
                    return (
                      <tr
                        key={row.id}
                        onClick={() => setManualSelectedRow(row)}
                        className={`cursor-pointer transition-colors duration-120 ${
                          isHighlighted
                            ? "bg-[var(--accent-brand-soft)] shadow-[inset_3px_0_0_var(--accent-brand)]"
                            : "hover:bg-[var(--bg-surface-hover)]"
                        }`}
                      >
                        <td className="py-3 px-4 whitespace-nowrap">
                          <div className="text-xs text-[var(--text-primary)] tabular-nums">
                            {formatDateTime(row.created_at)}
                          </div>
                          <div className="text-xs font-mono text-[var(--text-muted)] truncate max-w-[170px]">
                            {row.request_id}
                          </div>
                        </td>
                        <td className="py-3 px-4">
                          <div className="text-xs font-semibold text-[var(--text-primary)]">
                            {row.tenant_name || row.tenant_id}
                          </div>
                          <div className="text-xs text-[var(--text-muted)] font-mono">
                            {row.virtual_key_name} ({row.key_prefix})
                          </div>
                        </td>
                        <td className="py-3 px-4">
                          <div className="flex items-center gap-1.5">
                            <span className="font-mono text-xs font-semibold text-[var(--text-primary)]">
                              {row.model_name || "—"}
                            </span>
                            <Badge tone="neutral">{row.stream ? "流式" : "非流式"}</Badge>
                          </div>
                          <div className="text-xs font-mono text-[var(--text-muted)] break-all">
                            {row.endpoint}
                            {row.upstream_model ? ` → ${row.upstream_model}` : ""}
                          </div>
                        </td>
                        <td className="py-3 px-4 text-xs text-[var(--text-secondary)]">
                          {row.channel_name || <span className="text-[var(--text-muted)]">—</span>}
                        </td>
                        <td className="py-3 px-4 tabular-nums">
                          <div className="flex items-center gap-1.5">
                            <span className="text-xs font-semibold font-mono text-[var(--text-primary)]">
                              {formatNumber(row.total_tokens)}
                            </span>
                            {row.usage_estimated ? <Badge tone="warning">估算</Badge> : null}
                          </div>
                          <div className="text-xs text-[var(--text-muted)] whitespace-nowrap">
                            输入 {formatNumber(row.input_tokens)} · 输出{" "}
                            {formatNumber(row.output_tokens)}
                          </div>
                        </td>
                        <td className="py-3 px-4 tabular-nums text-xs text-[var(--text-secondary)] whitespace-nowrap font-mono">
                          <div>{row.stream ? formatMs(row.ttft_ms) : "—"}</div>
                          <div className="text-[var(--text-muted)]">{formatMs(row.duration_ms)}</div>
                        </td>
                        <td className="py-3 px-4 whitespace-nowrap">
                          <HttpStatusBadge status={row.http_status} />
                          {row.error_code ? (
                            <div className="text-xs font-mono text-[var(--status-err)] mt-0.5 truncate max-w-[140px]">
                              {row.error_code}
                            </div>
                          ) : null}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>

            {/* Pagination footer */}
            <div className="px-4 py-3 border-t border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] flex flex-wrap items-center justify-between gap-3 text-xs text-[var(--text-secondary)]">
              <div className="tabular-nums">
                共 <strong>{formatNumber(meta.total)}</strong> 条 · 第 {meta.page} / {totalPages} 页
              </div>

              <div className="flex items-center gap-2 whitespace-nowrap">
                <span>每页</span>
                <SelectInput
                  aria-label="每页条数"
                  className="w-20 text-xs"
                  value={pageSize}
                  onChange={(e) => {
                    const nextSize = Number(e.target.value);
                    patchParams({ page_size: nextSize === 20 ? null : String(nextSize) });
                  }}
                >
                  <option value={20}>20</option>
                  <option value={50}>50</option>
                  <option value={100}>100</option>
                </SelectInput>

                <Button
                  variant="secondary"
                  size="sm"
                  disabled={meta.page <= 1}
                  icon={<ChevronLeft className="h-3.5 w-3.5" />}
                  onClick={() =>
                    patchParams({ page: page > 2 ? String(page - 1) : null }, false)
                  }
                >
                  上一页
                </Button>
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={meta.page >= totalPages}
                  icon={<ChevronRight className="h-3.5 w-3.5" />}
                  onClick={() => patchParams({ page: String(Math.min(totalPages, page + 1)) }, false)}
                >
                  下一页
                </Button>
              </div>
            </div>
          </>
        )}
      </section>

      {/* SlideOver Detail Drawer */}
      <SlideOver
        open={selectedRow !== null}
        onOpenChange={(open) => {
          if (!open) {
            setManualSelectedRow(null);
            if (highlightRequestId) {
              setDismissedHighlight(highlightRequestId);
            }
          }
        }}
        title="请求详情"
        description={selectedRow ? formatDateTime(selectedRow.created_at) : undefined}
        footer={
          selectedRow ? (
            <>
              <Button
                variant="secondary"
                size="sm"
                onClick={() => {
                  setManualSelectedRow(null);
                  if (highlightRequestId) setDismissedHighlight(highlightRequestId);
                }}
              >
                关闭
              </Button>
              <Button
                variant="primary"
                size="sm"
                icon={<Play className="h-3.5 w-3.5" />}
                onClick={() => {
                  const replayModel = selectedRow.model_name || selectedRow.upstream_model || "";
                  const replayEndpoint =
                    selectedRow.endpoint === "/v1/responses"
                      ? "/v1/responses"
                      : "/v1/chat/completions";
                  const params = new URLSearchParams({ endpoint: replayEndpoint });
                  if (replayModel) params.set("model", replayModel);
                  navigate(`/playground?${params.toString()}`);
                }}
              >
                在 Playground 重放
              </Button>
            </>
          ) : undefined
        }
      >
        {selectedRow ? (
          <div className="space-y-4 text-xs">
            <div className="rounded-[var(--radius-sm)] border border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] p-3 flex items-center justify-between gap-2">
              <div className="min-w-0">
                <div className="text-[var(--text-muted)]">Request ID</div>
                <div className="font-mono text-[var(--text-primary)] break-all mt-0.5">
                  {selectedRow.request_id}
                </div>
              </div>
              <CopyButton value={selectedRow.request_id} />
            </div>

            {selectedRow.duration_ms > 0 ? (
              <div className="rounded-[var(--radius-sm)] border border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] p-3 space-y-2">
                <div className="flex items-center justify-between text-[11px] text-[var(--text-muted)]">
                  <span>耗时分段（总计 {formatMs(selectedRow.duration_ms)}）</span>
                  <span className="font-mono tabular-nums text-[var(--text-secondary)]">
                    {selectedRow.stream
                      ? `首字 ${formatMs(selectedRow.ttft_ms)} · 生成 ${formatMs(Math.max(0, selectedRow.duration_ms - selectedRow.ttft_ms))}`
                      : `阻塞响应 ${formatMs(selectedRow.duration_ms)}`}
                  </span>
                </div>
                <div className="h-2 w-full rounded-full bg-[var(--bg-well)] overflow-hidden flex">
                  {selectedRow.stream && selectedRow.ttft_ms > 0 ? (
                    <div
                      className="h-full bg-[var(--chart-line-ttft)] transition-all duration-300"
                      style={{
                        width: `${Math.min(
                          100,
                          Math.round((selectedRow.ttft_ms / selectedRow.duration_ms) * 100),
                        )}%`,
                      }}
                    />
                  ) : null}
                  <div
                    className="h-full bg-[var(--accent-brand)]/75 flex-1 transition-all duration-300"
                  />
                </div>
              </div>
            ) : null}

            {selectedRow.usage_estimated ? (
              <div className="rounded-[var(--radius-sm)] border border-[var(--status-warn-border)] bg-[var(--status-warn-bg)] px-3 py-2 text-[var(--status-warn)]">
                本次 Token 数为上游未返回用量时的估算值。
              </div>
            ) : null}

            <dl className="grid grid-cols-2 gap-x-4 gap-y-3.5 m-0 pt-1">
              <div>
                <dt className="text-[var(--text-muted)]">租户</dt>
                <dd className="mt-0.5 font-medium text-[var(--text-primary)] m-0">
                  {selectedRow.tenant_name || selectedRow.tenant_id}
                </dd>
              </div>
              <div>
                <dt className="text-[var(--text-muted)]">访问密钥</dt>
                <dd className="mt-0.5 font-mono text-[var(--text-primary)] m-0">
                  {selectedRow.virtual_key_name} ({selectedRow.key_prefix})
                </dd>
              </div>
              <div>
                <dt className="text-[var(--text-muted)]">对外模型</dt>
                <dd className="mt-0.5 font-mono text-[var(--text-primary)] m-0">
                  {selectedRow.model_name || "—"}
                </dd>
              </div>
              <div>
                <dt className="text-[var(--text-muted)]">路由渠道</dt>
                <dd className="mt-0.5 text-[var(--text-primary)] m-0">
                  {selectedRow.channel_name || "—"}
                </dd>
              </div>
              <div>
                <dt className="text-[var(--text-muted)]">调用接口</dt>
                <dd className="mt-0.5 font-mono text-[var(--text-primary)] m-0">
                  {selectedRow.endpoint} ({selectedRow.stream ? "流式" : "非流式"})
                </dd>
              </div>
              <div>
                <dt className="text-[var(--text-muted)]">重定向模型</dt>
                <dd className="mt-0.5 font-mono text-[var(--text-primary)] m-0">
                  {selectedRow.upstream_model || "—"}
                </dd>
              </div>
              <div>
                <dt className="text-[var(--text-muted)]">输入 / 输出 / 总计</dt>
                <dd className="mt-0.5 font-semibold font-mono tabular-nums text-[var(--text-primary)] m-0">
                  {formatNumber(selectedRow.input_tokens)} /{" "}
                  {formatNumber(selectedRow.output_tokens)} /{" "}
                  {formatNumber(selectedRow.total_tokens)}
                </dd>
              </div>
              <div>
                <dt className="text-[var(--text-muted)]">首字 / 总耗时</dt>
                <dd className="mt-0.5 font-mono tabular-nums text-[var(--text-primary)] m-0">
                  {selectedRow.stream ? formatMs(selectedRow.ttft_ms) : "—"} /{" "}
                  {formatMs(selectedRow.duration_ms)}
                </dd>
              </div>
              <div>
                <dt className="text-[var(--text-muted)]">HTTP 状态</dt>
                <dd className="mt-0.5 m-0">
                  <HttpStatusBadge status={selectedRow.http_status} />
                </dd>
              </div>
              <div>
                <dt className="text-[var(--text-muted)]">错误码</dt>
                <dd
                  className={`mt-0.5 font-mono m-0 ${
                    selectedRow.error_code
                      ? "text-[var(--status-err)]"
                      : "text-[var(--text-muted)]"
                  }`}
                >
                  {selectedRow.error_code || "—"}
                </dd>
              </div>
            </dl>
          </div>
        ) : null}
      </SlideOver>
    </div>
  );
}

export default LedgerPage;
