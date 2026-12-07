import { useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertCircle, CheckSquare, Cpu, RefreshCw, Square } from "lucide-react";
import {
  fetchChannelUpstreamModels,
  importChannelModels,
  listModels,
  listRoutes,
} from "../api/admin";
import { ApiClientError } from "../api/client";
import type {
  Channel,
  ImportChannelModelItemInput,
  ImportChannelModelsResult,
  Model,
  ProtocolMode,
} from "../api/types";
import { Badge } from "./ui/Badge";
import { Button } from "./ui/Button";
import { EmptyState, SkeletonRows } from "./ui/Feedback";
import {
  Field,
  SearchInput,
  SegmentedControl,
  SelectInput,
  SwitchToggle,
  TextInput,
} from "./ui/FormFields";
import { SlideOver } from "./ui/SlideOver";

type BindFilter = "all" | "unbound";

interface RowEditState {
  checked: boolean;
  logicalName?: string;
  protocolMode?: ProtocolMode;
}

function formatErr(err: unknown, fallback: string): string {
  return err instanceof ApiClientError || err instanceof Error ? err.message : fallback;
}

export interface ChannelModelsImportPanelProps {
  channel: Channel;
  isCreateWizard?: boolean;
  onCancelOrSkip: () => void;
  onImported: (result: ImportChannelModelsResult) => void;
}

export function ChannelModelsImportPanel({
  channel,
  isCreateWizard = false,
  onCancelOrSkip,
  onImported,
}: ChannelModelsImportPanelProps) {
  const queryClient = useQueryClient();

  const [search, setSearch] = useState("");
  const [bindFilter, setBindFilter] = useState<BindFilter>("all");
  const [ownerFilter, setOwnerFilter] = useState<string>("all");
  const [prefix, setPrefix] = useState("");
  const [batchProtocolMode, setBatchProtocolMode] = useState<ProtocolMode>("dual");
  const [batchPriority, setBatchPriority] = useState("0");
  const [batchWeight, setBatchWeight] = useState("100");
  const [batchEnabled, setBatchEnabled] = useState(true);
  const [rowEdits, setRowEdits] = useState<Record<string, RowEditState>>({});
  const [submitError, setSubmitError] = useState<string | null>(null);

  const upstreamQuery = useQuery({
    queryKey: ["channel-upstream-models", channel.id],
    queryFn: ({ signal }) => fetchChannelUpstreamModels(channel.id, signal),
    retry: false,
    staleTime: 0,
    gcTime: 0,
  });
  const modelsQuery = useQuery({ queryKey: ["models"], queryFn: listModels });
  const routesQuery = useQuery({ queryKey: ["routes"], queryFn: () => listRoutes() });

  const upstreamModels = useMemo(
    () => upstreamQuery.data?.models ?? [],
    [upstreamQuery.data],
  );
  const models = useMemo(() => modelsQuery.data ?? [], [modelsQuery.data]);
  const routes = useMemo(() => routesQuery.data ?? [], [routesQuery.data]);

  const channelId = channel.id;
  const {
    existingModelsByName,
    boundLogicalModelNames,
    boundUpstreamIds,
  } = useMemo(() => {
    const byId = new Map<string, Model>();
    const byName = new Map<string, Model>();
    for (const m of models) {
      byId.set(m.id, m);
      byName.set(m.name, m);
    }
    const logicalSet = new Set<string>();
    const upstreamSet = new Set<string>();
    for (const rt of routes) {
      if (rt.channel_id !== channelId) continue;
      const m = byId.get(rt.model_id);
      if (m) {
        logicalSet.add(m.name);
      }
      const effUpstream = rt.upstream_model.trim() || m?.name || "";
      if (effUpstream) {
        upstreamSet.add(effUpstream);
      }
    }
    return {
      existingModelsByName: byName,
      boundLogicalModelNames: logicalSet,
      boundUpstreamIds: upstreamSet,
    };
  }, [models, routes, channelId]);

  const distinctOwners = useMemo(() => {
    const set = new Set<string>();
    for (const m of upstreamModels) {
      if (m.owned_by) set.add(m.owned_by);
    }
    return Array.from(set).sort((a, b) => a.localeCompare(b));
  }, [upstreamModels]);

  const counts = useMemo(() => {
    let unbound = 0;
    for (const m of upstreamModels) {
      if (!boundUpstreamIds.has(m.id)) unbound++;
    }
    return { all: upstreamModels.length, unbound };
  }, [upstreamModels, boundUpstreamIds]);

  const rows = useMemo(() => {
    const trimmedPrefix = prefix.trim();
    return upstreamModels.map((um) => {
      const edit = rowEdits[um.id];
      const alreadyBound = boundUpstreamIds.has(um.id);
      const checked = !alreadyBound && (edit?.checked ?? false);
      const logicalName = edit?.logicalName !== undefined ? edit.logicalName : `${trimmedPrefix}${um.id}`;
      const trimmedLogicalName = logicalName.trim();
      const protocolMode = edit?.protocolMode ?? batchProtocolMode;
      const isAliased = trimmedLogicalName !== "" && trimmedLogicalName !== um.id;
      const targetBoundConflict =
        !alreadyBound &&
        trimmedLogicalName !== "" &&
        boundLogicalModelNames.has(trimmedLogicalName);
      const willReuseModel =
        !alreadyBound &&
        !targetBoundConflict &&
        trimmedLogicalName !== "" &&
        existingModelsByName.has(trimmedLogicalName);

      return {
        um,
        alreadyBound,
        checked,
        logicalName,
        trimmedLogicalName,
        protocolMode,
        isAliased,
        targetBoundConflict,
        willReuseModel,
      };
    });
  }, [
    upstreamModels,
    rowEdits,
    boundUpstreamIds,
    prefix,
    batchProtocolMode,
    boundLogicalModelNames,
    existingModelsByName,
  ]);

  const filteredRows = useMemo(() => {
    const kw = search.trim().toLowerCase();
    return rows.filter((row) => {
      if (bindFilter === "unbound" && row.alreadyBound) return false;
      if (ownerFilter !== "all" && row.um.owned_by !== ownerFilter) return false;
      if (kw) {
        return (
          row.um.id.toLowerCase().includes(kw) ||
          row.logicalName.toLowerCase().includes(kw) ||
          row.um.owned_by.toLowerCase().includes(kw)
        );
      }
      return true;
    });
  }, [rows, bindFilter, ownerFilter, search]);

  const selectedRows = useMemo(() => rows.filter((r) => r.checked), [rows]);

  const selectionBreakdown = useMemo(() => {
    let reuseCount = 0;
    for (const r of selectedRows) {
      if (r.willReuseModel) reuseCount++;
    }
    return {
      total: selectedRows.length,
      reuse: reuseCount,
      create: selectedRows.length - reuseCount,
    };
  }, [selectedRows]);

  const validationError = useMemo(() => {
    const priority = Number(batchPriority);
    const weight = Number(batchWeight);
    if (!Number.isInteger(priority) || priority < 0) {
      return "优先级必须为非负整数";
    }
    if (!Number.isInteger(weight) || weight <= 0) {
      return "权重必须为正整数";
    }
    if (selectedRows.length === 0) return null;

    const seen = new Set<string>();
    for (const row of selectedRows) {
      if (!row.trimmedLogicalName) {
        return `上游模型 "${row.um.id}" 的对外模型名称不能为空`;
      }
      if (seen.has(row.trimmedLogicalName)) {
        return `勾选列表中存在重复的对外模型名称 "${row.trimmedLogicalName}"`;
      }
      seen.add(row.trimmedLogicalName);
      if (row.targetBoundConflict) {
        return `对外模型 "${row.trimmedLogicalName}" 已绑定当前渠道，请修改名称或取消勾选`;
      }
    }
    return null;
  }, [batchPriority, batchWeight, selectedRows]);

  const toggleRow = (id: string) => {
    setSubmitError(null);
    setRowEdits((prev) => {
      const cur = prev[id] ?? { checked: false };
      return { ...prev, [id]: { ...cur, checked: !cur.checked } };
    });
  };

  const setRowLogicalName = (id: string, value: string) => {
    setSubmitError(null);
    setRowEdits((prev) => {
      const cur = prev[id] ?? { checked: true };
      return { ...prev, [id]: { ...cur, logicalName: value } };
    });
  };

  const setRowProtocolMode = (id: string, mode: ProtocolMode) => {
    setSubmitError(null);
    setRowEdits((prev) => {
      const cur = prev[id] ?? { checked: false };
      return { ...prev, [id]: { ...cur, protocolMode: mode } };
    });
  };

  const selectAllVisibleUnbound = () => {
    setSubmitError(null);
    setRowEdits((prev) => {
      const next = { ...prev };
      for (const r of filteredRows) {
        if (r.alreadyBound) continue;
        const cur = next[r.um.id] ?? { checked: false };
        next[r.um.id] = { ...cur, checked: true };
      }
      return next;
    });
  };

  const clearSelection = () => {
    setSubmitError(null);
    setRowEdits((prev) => {
      const next: Record<string, RowEditState> = {};
      for (const [id, st] of Object.entries(prev)) {
        if (st.logicalName !== undefined || st.protocolMode !== undefined) {
          next[id] = { ...st, checked: false };
        }
      }
      return next;
    });
  };

  const importMutation = useMutation({
    mutationFn: async () => {
      if (validationError) {
        throw new Error(validationError);
      }
      if (selectedRows.length === 0) {
        throw new Error("请至少选择一个要导入的模型");
      }
      const priority = Number(batchPriority);
      const weight = Number(batchWeight);
      const items: ImportChannelModelItemInput[] = selectedRows.map((row) => ({
        model_name: row.trimmedLogicalName,
        upstream_model: row.um.id,
        protocol_mode: row.protocolMode,
        priority,
        weight,
        enabled: batchEnabled,
      }));
      return importChannelModels(channel.id, { items });
    },
    onSuccess: (res) => {
      void queryClient.invalidateQueries({ queryKey: ["channels"] });
      void queryClient.invalidateQueries({ queryKey: ["models"] });
      void queryClient.invalidateQueries({ queryKey: ["routes"] });
      void queryClient.invalidateQueries({ queryKey: ["dashboard"] });
      onImported(res);
    },
    onError: (err) => {
      setSubmitError(formatErr(err, "批量导入模型失败"));
    },
  });

  const visibleUnboundCount = filteredRows.filter((r) => !r.alreadyBound).length;

  return (
    <div className="flex-1 min-h-0 flex flex-col">
      {/* Scrollable Body */}
      <div className="flex-1 overflow-y-auto px-6 py-5 space-y-4">
        {/* Channel Summary Strip */}
        <div className="rounded-[var(--radius-sm)] gw-well px-3.5 py-2.5 flex flex-wrap items-center justify-between gap-2.5 text-xs">
          <div className="min-w-0 flex flex-wrap items-center gap-2">
            <span className="font-semibold text-[var(--text-primary)]">{channel.name}</span>
            <span className="font-mono text-[var(--text-muted)] truncate max-w-sm">
              {channel.base_url}
            </span>
            <span className="font-mono text-[var(--text-secondary)] bg-[var(--bg-surface)] px-1.5 py-0.5 rounded-[var(--radius-xs)] border border-[var(--border-hairline)]">
              {channel.api_key_mask}
            </span>
          </div>
          <Button
            type="button"
            variant="secondary"
            size="sm"
            loading={upstreamQuery.isFetching}
            icon={<RefreshCw className="h-3.5 w-3.5" />}
            onClick={() => {
              setSubmitError(null);
              void upstreamQuery.refetch();
            }}
          >
            刷新列表
          </Button>
        </div>

        {upstreamQuery.isLoading ? (
          <div className="space-y-3 py-2">
            <div className="text-xs text-[var(--text-muted)]">
              正在探测上游 /v1/models 接口...
            </div>
            <SkeletonRows rows={5} />
          </div>
        ) : upstreamQuery.isError ? (
          <div
            role="alert"
            className="gw-notice-in rounded-[var(--radius-md)] border border-[var(--status-err-border)] bg-[var(--status-err-bg)] p-4 space-y-2.5"
          >
            <div className="flex items-start gap-2.5">
              <AlertCircle className="h-4 w-4 text-[var(--status-err)] shrink-0 mt-0.5" />
              <div className="min-w-0 space-y-1">
                <div className="text-xs font-semibold text-[var(--status-err)]">
                  获取上游模型列表失败
                </div>
                <div className="text-xs text-[var(--text-secondary)] break-words">
                  {formatErr(upstreamQuery.error, "无法从上游获取模型列表")}
                </div>
                <div className="text-xs text-[var(--text-muted)]">
                  {isCreateWizard
                    ? "渠道已保存，可点击「重试拉取」检查配置，或先「跳过，完成」后前往「模型路由」手动添加。"
                    : "若上游不支持标准 /v1/models 接口，请取消后在「模型路由」页面手动添加对外模型与线路。"}
                </div>
              </div>
            </div>
            <div className="flex items-center gap-2 pl-6">
              <Button
                type="button"
                variant="secondary"
                size="sm"
                loading={upstreamQuery.isFetching}
                onClick={() => void upstreamQuery.refetch()}
              >
                重试拉取
              </Button>
            </div>
          </div>
        ) : upstreamModels.length === 0 ? (
          <EmptyState
            icon={<Cpu className="h-6 w-6" />}
            title="上游未返回任何模型"
            description="上游 /models 接口返回为空列表，可点击上方刷新或跳过后在「模型路由」手动添加。"
          />
        ) : (
          <>
            {/* Search & Quick Filter Bar */}
            <div className="flex flex-wrap items-center justify-between gap-2.5">
              <div className="flex flex-wrap items-center gap-2 flex-1 min-w-0">
                <SearchInput
                  value={search}
                  onChange={setSearch}
                  placeholder="搜索上游模型 ID 或归属方..."
                  ariaLabel="搜索上游模型"
                  className="w-full sm:w-56"
                />
                <SegmentedControl
                  ariaLabel="按绑定状态筛选上游模型"
                  value={bindFilter}
                  onChange={setBindFilter}
                  options={[
                    { value: "all", label: "全部", count: counts.all },
                    { value: "unbound", label: "未绑定", count: counts.unbound },
                  ]}
                />
                {distinctOwners.length >= 2 ? (
                  <SelectInput
                    aria-label="按归属方筛选"
                    value={ownerFilter}
                    onChange={(e) => setOwnerFilter(e.target.value)}
                    className="w-36 !h-8 text-xs"
                  >
                    <option value="all">全部归属 ({distinctOwners.length})</option>
                    {distinctOwners.map((owner) => (
                      <option key={owner} value={owner}>
                        {owner}
                      </option>
                    ))}
                  </SelectInput>
                ) : null}
              </div>

              <div className="flex items-center gap-1.5 shrink-0">
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  disabled={visibleUnboundCount === 0}
                  icon={<CheckSquare className="h-3.5 w-3.5" />}
                  onClick={selectAllVisibleUnbound}
                >
                  全选未绑定
                </Button>
                {selectedRows.length > 0 ? (
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    icon={<Square className="h-3.5 w-3.5" />}
                    onClick={clearSelection}
                  >
                    清空 ({selectedRows.length})
                  </Button>
                ) : null}
              </div>
            </div>

            {/* Batch Default Settings Bar */}
            <div className="rounded-[var(--radius-sm)] border border-[var(--border-hairline)] bg-[var(--bg-canvas)]/70 p-3 space-y-2.5">
              <div className="flex items-center justify-between gap-2">
                <span className="text-xs font-semibold text-[var(--text-primary)]">
                  批次默认参数
                </span>
                <SwitchToggle
                  id="import-batch-enabled"
                  size="sm"
                  checked={batchEnabled}
                  onCheckedChange={setBatchEnabled}
                  label="默认启用"
                />
              </div>
              <div className="grid grid-cols-1 sm:grid-cols-4 gap-2.5">
                <Field label="统一前缀" htmlFor="import-prefix">
                  <TextInput
                    id="import-prefix"
                    value={prefix}
                    onChange={(e) => {
                      setSubmitError(null);
                      setPrefix(e.target.value);
                    }}
                    placeholder="如 openai/"
                    className="h-8 text-xs font-mono"
                  />
                </Field>
                <Field label="默认协议" htmlFor="import-batch-protocol">
                  <SelectInput
                    id="import-batch-protocol"
                    value={batchProtocolMode}
                    onChange={(e) => {
                      setSubmitError(null);
                      setBatchProtocolMode(e.target.value as ProtocolMode);
                    }}
                    className="h-8 text-xs"
                  >
                    <option value="dual">双协议（Chat & Responses）</option>
                    <option value="chat_completions_only">仅 Chat（自动转换）</option>
                    <option value="responses_only">仅 Responses</option>
                  </SelectInput>
                </Field>
                <Field label="优先级" htmlFor="import-batch-priority">
                  <TextInput
                    id="import-batch-priority"
                    type="number"
                    min={0}
                    value={batchPriority}
                    onChange={(e) => setBatchPriority(e.target.value)}
                    className="h-8 text-xs tabular-nums"
                  />
                </Field>
                <Field label="权重" htmlFor="import-batch-weight">
                  <TextInput
                    id="import-batch-weight"
                    type="number"
                    min={1}
                    value={batchWeight}
                    onChange={(e) => setBatchWeight(e.target.value)}
                    className="h-8 text-xs tabular-nums"
                  />
                </Field>
              </div>
            </div>

            {/* Model List */}
            {filteredRows.length === 0 ? (
              <EmptyState
                icon={<Cpu className="h-5 w-5" />}
                title="没有匹配筛选条件的模型"
                action={
                  <Button
                    type="button"
                    variant="secondary"
                    size="sm"
                    onClick={() => {
                      setSearch("");
                      setBindFilter("all");
                      setOwnerFilter("all");
                    }}
                  >
                    重置筛选
                  </Button>
                }
              />
            ) : (
              <div className="rounded-[var(--radius-sm)] border border-[var(--border-subtle)] divide-y divide-[var(--border-hairline)] overflow-hidden">
                <div className="hidden sm:grid sm:grid-cols-[24px_minmax(0,1.2fr)_minmax(0,1.1fr)_144px] gap-3 px-3.5 py-2 bg-[var(--bg-well)]/75 text-xs font-semibold text-[var(--text-muted)]">
                  <span />
                  <span>上游模型 ID</span>
                  <span>对外模型名</span>
                  <span>支持协议</span>
                </div>

                {filteredRows.map((row) => (
                  <div
                    key={row.um.id}
                    className={`px-3.5 py-2.5 grid grid-cols-1 sm:grid-cols-[24px_minmax(0,1.2fr)_minmax(0,1.1fr)_144px] items-center gap-2.5 sm:gap-3 transition-colors duration-120 ${
                      row.alreadyBound
                        ? "bg-[var(--bg-muted)]/45 opacity-70"
                        : row.checked
                          ? "bg-[var(--accent-brand-soft)]/50"
                          : "bg-[var(--bg-surface)] hover:bg-[var(--bg-surface-hover)]"
                    }`}
                  >
                    <div className="flex items-center">
                      <input
                        type="checkbox"
                        aria-label={`选择模型 ${row.um.id}`}
                        checked={row.checked}
                        disabled={row.alreadyBound}
                        onChange={() => toggleRow(row.um.id)}
                        className="h-4 w-4 rounded border-[var(--border-strong)] accent-[var(--accent-brand)] cursor-pointer disabled:cursor-not-allowed"
                      />
                    </div>

                    <div className="min-w-0 space-y-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="font-mono text-xs font-semibold text-[var(--text-primary)] truncate">
                          {row.um.id}
                        </span>
                        {row.um.owned_by ? (
                          <span className="text-[11px] px-1.5 py-0.5 rounded bg-[var(--bg-well)] text-[var(--text-muted)] font-mono">
                            {row.um.owned_by}
                          </span>
                        ) : null}
                      </div>
                      <div className="flex flex-wrap items-center gap-1">
                        {row.alreadyBound ? (
                          <Badge tone="success">已绑定</Badge>
                        ) : row.targetBoundConflict ? (
                          <Badge tone="warning">目标模型已绑定</Badge>
                        ) : row.willReuseModel ? (
                          <Badge tone="info">将复用已有模型</Badge>
                        ) : null}
                        {row.isAliased && !row.alreadyBound ? (
                          <Badge tone="neutral">重定向</Badge>
                        ) : null}
                      </div>
                    </div>

                    <div className="min-w-0">
                      <TextInput
                        aria-label={`对外模型名 ${row.um.id}`}
                        value={row.logicalName}
                        disabled={row.alreadyBound}
                        onChange={(e) => setRowLogicalName(row.um.id, e.target.value)}
                        placeholder={row.um.id}
                        className="h-8 text-xs font-mono"
                      />
                    </div>

                    <div>
                      <SelectInput
                        aria-label={`协议模式 ${row.um.id}`}
                        value={row.protocolMode}
                        disabled={row.alreadyBound}
                        onChange={(e) =>
                          setRowProtocolMode(row.um.id, e.target.value as ProtocolMode)
                        }
                        className="h-8 text-xs"
                      >
                        <option value="dual">双协议</option>
                        <option value="chat_completions_only">仅 Chat</option>
                        <option value="responses_only">仅 Responses</option>
                      </SelectInput>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </>
        )}

        {validationError || submitError ? (
          <div
            role="alert"
            className="gw-notice-in rounded-[var(--radius-sm)] border border-[var(--status-err-border)] bg-[var(--status-err-bg)] px-3 py-2 text-xs text-[var(--status-err)]"
          >
            {submitError ?? validationError}
          </div>
        ) : null}
      </div>

      {/* Sticky Footer */}
      <div className="px-6 py-4 border-t border-[var(--border-hairline)] bg-[var(--bg-rail)]/65 flex flex-wrap items-center justify-between gap-3 shrink-0">
        <div className="text-xs text-[var(--text-secondary)] tabular-nums">
          {selectionBreakdown.total > 0 ? (
            <>
              已选 <strong className="text-[var(--text-primary)]">{selectionBreakdown.total}</strong> 个
              {selectionBreakdown.reuse > 0 ? (
                <span className="text-[var(--text-muted)]">
                  （新建 {selectionBreakdown.create} · 复用 {selectionBreakdown.reuse}）
                </span>
              ) : null}
            </>
          ) : (
            <span>
              共 {counts.all} 个上游模型 · {counts.unbound} 个未绑定
            </span>
          )}
        </div>

        <div className="flex items-center gap-2.5">
          <Button
            type="button"
            variant="secondary"
            size="sm"
            onClick={onCancelOrSkip}
            disabled={importMutation.isPending}
          >
            {isCreateWizard ? "跳过，完成" : "取消"}
          </Button>
          <Button
            type="button"
            variant="primary"
            size="sm"
            loading={importMutation.isPending}
            disabled={
              upstreamQuery.isLoading ||
              upstreamQuery.isError ||
              selectionBreakdown.total === 0 ||
              Boolean(validationError)
            }
            onClick={() => {
              setSubmitError(null);
              importMutation.mutate();
            }}
          >
            导入所选模型 ({selectionBreakdown.total})
          </Button>
        </div>
      </div>
    </div>
  );
}

export function ChannelModelsImportDrawer({
  channel,
  open,
  sessionKey = 0,
  onOpenChange,
  onImported,
}: {
  channel: Channel | null;
  open: boolean;
  sessionKey?: number;
  onOpenChange: (open: boolean) => void;
  onImported: (result: ImportChannelModelsResult) => void;
}) {
  return (
    <SlideOver
      open={open && channel !== null}
      onOpenChange={onOpenChange}
      title={channel ? `从上游导入模型：${channel.name}` : "从上游导入模型"}
      description="从上游 /v1/models 拉取可用模型，确认对外模型名与每条线路的协议支持后批量创建。"
      widthClass="max-w-3xl"
      customBodyLayout
    >
      {channel ? (
        <ChannelModelsImportPanel
          key={`${channel.id}-${sessionKey}`}
          channel={channel}
          onCancelOrSkip={() => onOpenChange(false)}
          onImported={(res) => {
            onOpenChange(false);
            onImported(res);
          }}
        />
      ) : null}
    </SlideOver>
  );
}
