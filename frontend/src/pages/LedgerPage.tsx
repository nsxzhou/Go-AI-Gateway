import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ChevronLeft, ChevronRight, Lock, ReceiptText, RefreshCw, Sparkles } from "lucide-react";
import { useSearchParams } from "react-router-dom";
import { listLedger, listTenants, listVirtualKeys } from "../api/admin";
import type { LedgerQueryFilter, LedgerRow } from "../api/types";
import { Badge, HttpStatusBadge } from "../components/ui/Badge";
import { Button } from "../components/ui/Button";
import { CopyButton, EmptyState, ErrorBanner, SkeletonRows } from "../components/ui/Feedback";
import { SelectInput, TextInput } from "../components/ui/FormFields";
import { SlideOver } from "../components/ui/SlideOver";
import { formatDateTime, formatMs, formatNumber } from "../lib/format";

type TimePreset = "all" | "15m" | "1h" | "24h" | "7d" | "custom";
type StatusPreset = "" | "2xx" | "4xx" | "5xx" | "custom";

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
  const [searchParams, setSearchParams] = useSearchParams();
  const initialModel = searchParams.get("model") ?? "";
  const highlightRequestId = searchParams.get("highlight") ?? "";

  const [tenantId, setTenantId] = useState("");
  const [virtualKeyId, setVirtualKeyId] = useState("");
  const [modelQuery, setModelQuery] = useState(initialModel);
  const [statusPreset, setStatusPreset] = useState<StatusPreset>("");
  const [customStatus, setCustomStatus] = useState("");
  const [timePreset, setTimePreset] = useState<TimePreset>("all");
  const [customFrom, setCustomFrom] = useState("");
  const [customTo, setCustomTo] = useState("");
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [manualSelectedRow, setManualSelectedRow] = useState<LedgerRow | null>(null);
  const [dismissedHighlight, setDismissedHighlight] = useState("");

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
      if (customFrom) {
        const d = new Date(customFrom);
        if (!Number.isNaN(d.getTime())) f.from = d.toISOString();
      }
      if (customTo) {
        const d = new Date(customTo);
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
    customFrom,
    customTo,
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

  const resetFilters = () => {
    setTenantId("");
    setVirtualKeyId("");
    setModelQuery("");
    setStatusPreset("");
    setCustomStatus("");
    setTimePreset("all");
    setCustomFrom("");
    setCustomTo("");
    setPage(1);
    if (searchParams.has("model") || searchParams.has("highlight")) {
      setSearchParams({});
    }
  };

  return (
    <div className="space-y-4">
      {/* Privacy boundary banner */}
      <div className="flex items-center justify-between gap-3 px-4 py-2.5 rounded-xl border border-slate-200 bg-white text-xs text-slate-600">
        <div className="flex items-center gap-2">
          <Lock className="h-3.5 w-3.5 text-slate-500 shrink-0" />
          <span>
            隐私与审计边界：网关默认不落盘 Prompt 原文与响应正文，不涉及计费金额列，仅保留请求元数据、Token 细分用量与毫秒耗时。
          </span>
        </div>
        <Button
          variant="secondary"
          size="sm"
          loading={ledgerQuery.isFetching}
          icon={<RefreshCw className="h-3.5 w-3.5" />}
          onClick={() => void ledgerQuery.refetch()}
        >
          刷新账本
        </Button>
      </div>

      {/* Filter Bar */}
      <section className="rounded-xl bg-white border border-slate-200 p-4 space-y-3">
        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-5 gap-3">
          <SelectInput
            aria-label="按 Tenant 筛选"
            value={tenantId}
            onChange={(e) => {
              setTenantId(e.target.value);
              setVirtualKeyId("");
              setPage(1);
            }}
          >
            <option value="">全部 Tenant</option>
            {(tenantsQuery.data ?? []).map((t) => (
              <option key={t.id} value={t.id}>
                {t.name}
              </option>
            ))}
          </SelectInput>

          <SelectInput
            aria-label="按 Virtual Key 筛选"
            value={virtualKeyId}
            onChange={(e) => {
              setVirtualKeyId(e.target.value);
              setPage(1);
            }}
          >
            <option value="">全部 Virtual Key</option>
            {(vkeysQuery.data ?? []).map((vk) => (
              <option key={vk.id} value={vk.id}>
                {vk.name} ({vk.key_prefix})
              </option>
            ))}
          </SelectInput>

          <TextInput
            aria-label="按 Model 或上游模型筛选"
            value={modelQuery}
            onChange={(e) => {
              setModelQuery(e.target.value);
              setPage(1);
            }}
            placeholder="Model / 上游模型名"
          />

          <div className="flex items-center gap-2">
            <SelectInput
              aria-label="按 HTTP 状态筛选"
              value={statusPreset}
              onChange={(e) => {
                setStatusPreset(e.target.value as StatusPreset);
                setPage(1);
              }}
            >
              <option value="">全部状态码</option>
              <option value="2xx">2xx 成功</option>
              <option value="4xx">4xx 客户端/准入拦截</option>
              <option value="5xx">5xx 上游/网关异常</option>
              <option value="custom">自定义精确状态码</option>
            </SelectInput>
            {statusPreset === "custom" ? (
              <TextInput
                aria-label="三位 HTTP 状态码"
                className="w-24 font-mono"
                value={customStatus}
                maxLength={3}
                onChange={(e) => {
                  setCustomStatus(e.target.value);
                  setPage(1);
                }}
                placeholder="429"
              />
            ) : null}
          </div>

          <div className="flex items-center gap-2">
            <SelectInput
              aria-label="时间范围预设"
              value={timePreset}
              onChange={(e) => {
                setTimePreset(e.target.value as TimePreset);
                setPage(1);
              }}
            >
              <option value="all">全部时间</option>
              <option value="15m">最近 15 分钟</option>
              <option value="1h">最近 1 小时</option>
              <option value="24h">最近 24 小时</option>
              <option value="7d">最近 7 天</option>
              <option value="custom">自定义区间</option>
            </SelectInput>
            <Button variant="ghost" size="sm" onClick={resetFilters}>
              清空
            </Button>
          </div>
        </div>

        {timePreset === "custom" ? (
          <div className="flex flex-wrap items-center gap-3 pt-1 text-xs text-slate-600">
            <span>起始时间：</span>
            <TextInput
              type="datetime-local"
              className="w-52"
              value={customFrom}
              onChange={(e) => {
                setCustomFrom(e.target.value);
                setPage(1);
              }}
            />
            <span>结束时间：</span>
            <TextInput
              type="datetime-local"
              className="w-52"
              value={customTo}
              onChange={(e) => {
                setCustomTo(e.target.value);
                setPage(1);
              }}
            />
          </div>
        ) : null}
      </section>

      {ledgerQuery.isError ? (
        <ErrorBanner
          title="账本查询失败"
          message={ledgerQuery.error instanceof Error ? ledgerQuery.error.message : "请求异常"}
          onRetry={() => void ledgerQuery.refetch()}
        />
      ) : null}

      {/* Ledger Table */}
      <section className="rounded-xl bg-white border border-slate-200 overflow-hidden">
        {ledgerQuery.isLoading ? (
          <div className="p-5">
            <SkeletonRows rows={6} />
          </div>
        ) : rows.length === 0 ? (
          <div className="p-6">
            <EmptyState
              icon={<ReceiptText className="h-8 w-8" />}
              title="暂无匹配的 Ledger Entry 记录"
              description="尝试放宽筛选条件，或前往双协议 Playground 发起一次推理请求（异步账本将在约 500ms 批量刷新后入库）。"
            />
          </div>
        ) : (
          <>
            <div className="overflow-x-auto">
              <table className="w-full text-left border-collapse text-sm">
                <thead>
                  <tr className="border-b border-slate-200 bg-slate-50/70 text-xs text-slate-500">
                    <th className="py-2.5 px-4 font-medium">时间 & Request ID</th>
                    <th className="py-2.5 px-4 font-medium">Tenant / Key</th>
                    <th className="py-2.5 px-4 font-medium">接口与 Model</th>
                    <th className="py-2.5 px-4 font-medium">Channel</th>
                    <th className="py-2.5 px-4 font-medium">Token 结算</th>
                    <th className="py-2.5 px-4 font-medium">TTFT / 耗时</th>
                    <th className="py-2.5 px-4 font-medium">状态</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100">
                  {rows.map((row) => {
                    const isHighlighted =
                      highlightRequestId !== "" && row.request_id === highlightRequestId;
                    return (
                      <tr
                        key={row.id}
                        onClick={() => setManualSelectedRow(row)}
                        className={`cursor-pointer transition-colors ${
                          isHighlighted
                            ? "bg-blue-50/80 hover:bg-blue-50"
                            : "hover:bg-slate-50/70"
                        }`}
                      >
                        <td className="py-3 px-4 whitespace-nowrap">
                          <div className="text-xs text-slate-800 tabular-nums">
                            {formatDateTime(row.created_at)}
                          </div>
                          <div className="text-[11px] font-mono text-slate-400 truncate max-w-[170px]">
                            {row.request_id}
                          </div>
                        </td>
                        <td className="py-3 px-4">
                          <div className="text-xs font-medium text-slate-900">
                            {row.tenant_name || row.tenant_id}
                          </div>
                          <div className="text-[11px] text-slate-500 font-mono">
                            {row.virtual_key_name} ({row.key_prefix})
                          </div>
                        </td>
                        <td className="py-3 px-4">
                          <div className="flex items-center gap-1.5">
                            <span className="font-mono text-xs font-medium text-slate-900">
                              {row.model_name || "未解析模型"}
                            </span>
                            <Badge tone="neutral">{row.stream ? "SSE" : "Sync"}</Badge>
                          </div>
                          <div className="text-[11px] font-mono text-slate-400 truncate max-w-[200px]">
                            {row.endpoint}
                            {row.upstream_model ? ` → ${row.upstream_model}` : ""}
                          </div>
                        </td>
                        <td className="py-3 px-4 text-xs text-slate-700">
                          {row.channel_name || <span className="text-slate-400">— (前置拦截)</span>}
                        </td>
                        <td className="py-3 px-4 tabular-nums">
                          <div className="flex items-center gap-1.5">
                            <span className="text-xs font-semibold text-slate-900">
                              {formatNumber(row.total_tokens)}
                            </span>
                            {row.usage_estimated ? (
                              <Badge tone="warning" className="text-[10px]">
                                <Sparkles className="h-2.5 w-2.5" />
                                估算
                              </Badge>
                            ) : null}
                          </div>
                          <div className="text-[11px] text-slate-400">
                            {formatNumber(row.input_tokens)} in / {formatNumber(row.output_tokens)} out
                          </div>
                        </td>
                        <td className="py-3 px-4 tabular-nums text-xs text-slate-700 whitespace-nowrap">
                          <div>{row.stream ? `TTFT ${formatMs(row.ttft_ms)}` : "TTFT —"}</div>
                          <div className="text-[11px] text-slate-400">
                            总 {formatMs(row.duration_ms)}
                          </div>
                        </td>
                        <td className="py-3 px-4 whitespace-nowrap">
                          <div className="flex items-center gap-1.5">
                            <HttpStatusBadge status={row.http_status} />
                          </div>
                          {row.error_code ? (
                            <div className="text-[11px] font-mono text-red-600 mt-0.5 truncate max-w-[140px]">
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
            <div className="px-4 py-3 border-t border-slate-200 bg-slate-50/60 flex flex-wrap items-center justify-between gap-3 text-xs text-slate-600">
              <div className="tabular-nums">
                共 <strong>{formatNumber(meta.total)}</strong> 条记录 · 第 {meta.page} / {totalPages} 页
              </div>

              <div className="flex items-center gap-2">
                <span>每页</span>
                <SelectInput
                  aria-label="每页条数"
                  className="w-20 h-8 text-xs"
                  value={pageSize}
                  onChange={(e) => {
                    setPageSize(Number(e.target.value));
                    setPage(1);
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
                  onClick={() => setPage((p) => Math.max(1, p - 1))}
                >
                  上一页
                </Button>
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={meta.page >= totalPages}
                  icon={<ChevronRight className="h-3.5 w-3.5" />}
                  onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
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
        title="Ledger Entry 审计详情"
        description={selectedRow ? `记录于 ${formatDateTime(selectedRow.created_at)}` : undefined}
      >
        {selectedRow ? (
          <div className="space-y-4 text-xs">
            <div className="rounded-lg border border-slate-200 bg-slate-50 p-3 flex items-center justify-between gap-2">
              <div className="min-w-0">
                <div className="text-[11px] text-slate-400">Request ID</div>
                <div className="font-mono text-slate-900 break-all">{selectedRow.request_id}</div>
              </div>
              <CopyButton value={selectedRow.request_id} />
            </div>

            {selectedRow.usage_estimated ? (
              <div className="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2.5 text-amber-900 leading-relaxed">
                <strong>usage_estimated = true</strong>：上游未返回结构化{" "}
                <code>usage</code>（或流式途中异常中断），网关按输入字节与输出字符启发性估算结算，并已同步核销 Tenant 配额。
              </div>
            ) : null}

            <dl className="grid grid-cols-2 gap-x-4 gap-y-3 m-0">
              <div>
                <dt className="text-slate-400">Tenant</dt>
                <dd className="mt-0.5 font-medium text-slate-900 m-0">
                  {selectedRow.tenant_name || selectedRow.tenant_id}
                </dd>
              </div>
              <div>
                <dt className="text-slate-400">Virtual Key</dt>
                <dd className="mt-0.5 font-mono text-slate-900 m-0">
                  {selectedRow.virtual_key_name} ({selectedRow.key_prefix})
                </dd>
              </div>
              <div>
                <dt className="text-slate-400">逻辑 Model</dt>
                <dd className="mt-0.5 font-mono text-slate-900 m-0">
                  {selectedRow.model_name || "— (未解析)"}
                </dd>
              </div>
              <div>
                <dt className="text-slate-400">命中 Channel</dt>
                <dd className="mt-0.5 text-slate-900 m-0">
                  {selectedRow.channel_name || "— (路由前置失败)"}
                </dd>
              </div>
              <div>
                <dt className="text-slate-400">入站接口</dt>
                <dd className="mt-0.5 font-mono text-slate-900 m-0">
                  {selectedRow.endpoint} ({selectedRow.stream ? "SSE" : "非流式"})
                </dd>
              </div>
              <div>
                <dt className="text-slate-400">上游模型</dt>
                <dd className="mt-0.5 font-mono text-slate-900 m-0">
                  {selectedRow.upstream_model || "—"}
                </dd>
              </div>
              <div>
                <dt className="text-slate-400">Input / Output / Total</dt>
                <dd className="mt-0.5 font-semibold tabular-nums text-slate-900 m-0">
                  {formatNumber(selectedRow.input_tokens)} /{" "}
                  {formatNumber(selectedRow.output_tokens)} /{" "}
                  {formatNumber(selectedRow.total_tokens)}
                </dd>
              </div>
              <div>
                <dt className="text-slate-400">TTFT / 总耗时</dt>
                <dd className="mt-0.5 tabular-nums text-slate-900 m-0">
                  {selectedRow.stream ? formatMs(selectedRow.ttft_ms) : "—"} /{" "}
                  {formatMs(selectedRow.duration_ms)}
                </dd>
              </div>
              <div>
                <dt className="text-slate-400">HTTP 状态码</dt>
                <dd className="mt-0.5 m-0">
                  <HttpStatusBadge status={selectedRow.http_status} />
                </dd>
              </div>
              <div>
                <dt className="text-slate-400">错误码</dt>
                <dd className="mt-0.5 font-mono text-red-700 m-0">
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
