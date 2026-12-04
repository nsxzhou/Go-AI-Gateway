import { useMemo, useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRightLeft, Cpu, Pencil, Plus, Server, Trash2, X } from "lucide-react";
import { Navigate, useNavigate, useSearchParams } from "react-router-dom";
import {
  createModel,
  createRoute,
  deleteRoute,
  listChannels,
  listModels,
  listRoutes,
  updateModel,
  updateRoute,
} from "../api/admin";
import { ApiClientError } from "../api/client";
import type { Model, Route } from "../api/types";
import { Badge, CircuitStateBadge, ProtocolModeBadge } from "../components/ui/Badge";
import { Button } from "../components/ui/Button";
import { ActionNotice, EmptyState, ErrorBanner, SkeletonRows } from "../components/ui/Feedback";
import { Field, SearchInput, SwitchToggle, TextInput } from "../components/ui/FormFields";
import { ConfirmDialog } from "../components/ui/Modal";
import { SlideOver } from "../components/ui/SlideOver";

function formatErr(err: unknown, fallback: string): string {
  return err instanceof ApiClientError || err instanceof Error ? err.message : fallback;
}

export function RoutingPage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();

  const tabParam = searchParams.get("tab");
  const modelParam = searchParams.get("model");
  const channelFilterId = searchParams.get("channel_id") ?? "";

  const setSelectedModelId = (modelId: string) => {
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev);
      next.set("model", modelId);
      return next;
    }, { replace: true });
  };

  const [modelSearch, setModelSearch] = useState("");
  const [actionMsg, setActionMsg] = useState<{ tone: "ok" | "err"; text: string } | null>(null);
  const [togglingModelId, setTogglingModelId] = useState<string | null>(null);
  const [togglingRouteId, setTogglingRouteId] = useState<string | null>(null);

  // Model Drawer state
  const [modelDrawerOpen, setModelDrawerOpen] = useState(false);
  const [editingModel, setEditingModel] = useState<Model | null>(null);
  const [mName, setMName] = useState("");
  const [mEnabled, setMEnabled] = useState(true);
  const [mFormError, setMFormError] = useState<string | null>(null);

  // Route Drawer state (supports single edit or multi-channel batch create)
  const [routeDrawerOpen, setRouteDrawerOpen] = useState(false);
  const [routeTargetModel, setRouteTargetModel] = useState<Model | null>(null);
  const [editingRoute, setEditingRoute] = useState<Route | null>(null);
  const [rSelectedChannels, setRSelectedChannels] = useState<string[]>([]);
  const [rPriority, setRPriority] = useState("0");
  const [rWeight, setRWeight] = useState("100");
  const [rUpstreamModel, setRUpstreamModel] = useState("");
  const [rEnabled, setREnabled] = useState(true);
  const [rFormError, setRFormError] = useState<string | null>(null);
  const [deletingRoute, setDeletingRoute] = useState<Route | null>(null);
  const [deleteRouteError, setDeleteRouteError] = useState<string | null>(null);

  const modelsQuery = useQuery({ queryKey: ["models"], queryFn: listModels });
  const channelsQuery = useQuery({ queryKey: ["channels"], queryFn: listChannels });
  const routesQuery = useQuery({ queryKey: ["routes"], queryFn: () => listRoutes() });

  const models = useMemo(() => modelsQuery.data ?? [], [modelsQuery.data]);
  const channels = useMemo(() => channelsQuery.data ?? [], [channelsQuery.data]);
  const routes = useMemo(() => routesQuery.data ?? [], [routesQuery.data]);

  const channelsById = useMemo(
    () => new Map(channels.map((ch) => [ch.id, ch])),
    [channels],
  );

  const filterChannel = channelFilterId ? channelsById.get(channelFilterId) ?? null : null;

  const filteredModels = useMemo(() => {
    const kw = modelSearch.trim().toLowerCase();
    return models.filter((m) => {
      if (channelFilterId) {
        const hasChannel = routes.some(
          (r) => r.model_id === m.id && r.channel_id === channelFilterId,
        );
        if (!hasChannel) return false;
      }
      if (kw) {
        return m.name.toLowerCase().includes(kw);
      }
      return true;
    });
  }, [models, routes, channelFilterId, modelSearch]);

  const activeModel = useMemo(() => {
    if (channelFilterId && filteredModels.length === 0) {
      return null;
    }
    const pool = filteredModels.length > 0 ? filteredModels : models;
    if (pool.length === 0) return null;
    if (modelParam) {
      const found = pool.find((m) => m.id === modelParam);
      if (found) return found;
    }
    return pool[0];
  }, [channelFilterId, filteredModels, models, modelParam]);

  const activeModelRoutes = useMemo(() => {
    if (!activeModel) return [];
    return routes.filter((rt) => rt.model_id === activeModel.id);
  }, [routes, activeModel]);

  const priorityTiers = useMemo(() => {
    const groups = new Map<number, Route[]>();
    for (const rt of activeModelRoutes) {
      const list = groups.get(rt.priority) ?? [];
      list.push(rt);
      groups.set(rt.priority, list);
    }
    return Array.from(groups.entries())
      .sort(([a], [b]) => a - b)
      .map(([priority, items]) => {
        const enabledWeightSum = items.reduce(
          (acc, item) => (item.enabled ? acc + item.weight : acc),
          0,
        );
        return { priority, items, enabledWeightSum };
      });
  }, [activeModelRoutes]);

  const effectiveRouteModel = routeTargetModel ?? activeModel;

  const drawerUnboundChannels = useMemo(() => {
    if (!effectiveRouteModel) return [];
    const modelRoutes = routes.filter((rt) => rt.model_id === effectiveRouteModel.id);
    const bound = new Set(modelRoutes.map((r) => r.channel_id));
    return channels.filter((ch) => !bound.has(ch.id));
  }, [channels, routes, effectiveRouteModel]);

  const unboundChannels = useMemo(() => {
    const bound = new Set(activeModelRoutes.map((r) => r.channel_id));
    return channels.filter((ch) => !bound.has(ch.id));
  }, [channels, activeModelRoutes]);

  const invalidateRouting = () => {
    void queryClient.invalidateQueries({ queryKey: ["models"] });
    void queryClient.invalidateQueries({ queryKey: ["channels"] });
    void queryClient.invalidateQueries({ queryKey: ["routes"] });
    void queryClient.invalidateQueries({ queryKey: ["dashboard"] });
  };

  const modelMutation = useMutation({
    mutationFn: async () => {
      const trimmed = mName.trim();
      if (!trimmed) throw new Error("请输入逻辑模型名称");
      if (editingModel) {
        return updateModel(editingModel.id, { name: trimmed, enabled: mEnabled });
      }
      return createModel({ name: trimmed, enabled: mEnabled });
    },
    onSuccess: (saved) => {
      setSelectedModelId(saved.id);
      setModelDrawerOpen(false);
      invalidateRouting();
    },
    onError: (err) => {
      setMFormError(formatErr(err, "保存失败"));
    },
  });

  const toggleModelMutation = useMutation({
    mutationFn: (m: Model) => updateModel(m.id, { enabled: !m.enabled }),
    onMutate: (m) => {
      setTogglingModelId(m.id);
      setActionMsg(null);
    },
    onSuccess: invalidateRouting,
    onError: (err) => {
      setActionMsg({ tone: "err", text: formatErr(err, "更新模型状态失败") });
    },
    onSettled: () => setTogglingModelId(null),
  });

  const toggleRouteMutation = useMutation({
    mutationFn: (rt: Route) => updateRoute(rt.id, { enabled: !rt.enabled }),
    onMutate: (rt) => {
      setTogglingRouteId(rt.id);
      setActionMsg(null);
    },
    onSuccess: invalidateRouting,
    onError: (err) => {
      setActionMsg({ tone: "err", text: formatErr(err, "切换路由状态失败") });
    },
    onSettled: () => setTogglingRouteId(null),
  });

  const routeMutation = useMutation({
    mutationFn: async () => {
      if (!effectiveRouteModel) throw new Error("请先选择逻辑模型");
      const priority = Number(rPriority);
      const weight = Number(rWeight);
      if (!Number.isInteger(priority) || priority < 0) {
        throw new Error("优先级必须为非负整数");
      }
      if (!Number.isInteger(weight) || weight <= 0) {
        throw new Error("权重必须为正整数");
      }
      if (editingRoute) {
        return updateRoute(editingRoute.id, {
          priority,
          weight,
          upstream_model: rUpstreamModel.trim(),
          enabled: rEnabled,
        });
      }
      if (rSelectedChannels.length === 0) {
        throw new Error("请至少选择一个目标渠道");
      }
      const created: Route[] = [];
      for (const chId of rSelectedChannels) {
        const res = await createRoute({
          model_id: effectiveRouteModel.id,
          channel_id: chId,
          priority,
          weight,
          upstream_model: rUpstreamModel.trim(),
          enabled: rEnabled,
        });
        created.push(res);
      }
      return created;
    },
    onSuccess: () => {
      setRouteDrawerOpen(false);
      setRouteTargetModel(null);
      invalidateRouting();
    },
    onError: (err) => {
      invalidateRouting();
      setRFormError(formatErr(err, "保存路由失败"));
    },
  });

  const deleteRouteMutation = useMutation({
    mutationFn: (id: string) => deleteRoute(id),
    onMutate: () => setDeleteRouteError(null),
    onSuccess: () => {
      setDeleteRouteError(null);
      setDeletingRoute(null);
      invalidateRouting();
    },
    onError: (err) => {
      setDeleteRouteError(formatErr(err, "删除路由失败"));
    },
  });

  if (tabParam === "channels") {
    return <Navigate to="/channels" replace />;
  }

  const openCreateModel = () => {
    setEditingModel(null);
    setMName("");
    setMEnabled(true);
    setMFormError(null);
    setModelDrawerOpen(true);
  };

  const openEditModel = (m: Model) => {
    setEditingModel(m);
    setMName(m.name);
    setMEnabled(m.enabled);
    setMFormError(null);
    setModelDrawerOpen(true);
  };

  const openCreateRoute = () => {
    setRouteTargetModel(activeModel);
    setEditingRoute(null);
    setRSelectedChannels(unboundChannels[0] ? [unboundChannels[0].id] : []);
    setRPriority("0");
    setRWeight("100");
    setRUpstreamModel("");
    setREnabled(true);
    setRFormError(null);
    setRouteDrawerOpen(true);
  };

  const openCreateRouteForModel = (m: Model) => {
    setSelectedModelId(m.id);
    setRouteTargetModel(m);
    const existingRoutes = routes.filter((rt) => rt.model_id === m.id);
    const bound = new Set(existingRoutes.map((r) => r.channel_id));
    const available = channels.filter((ch) => !bound.has(ch.id));
    setEditingRoute(null);
    if (channelFilterId && available.some((ch) => ch.id === channelFilterId)) {
      setRSelectedChannels([channelFilterId]);
    } else {
      setRSelectedChannels(available[0] ? [available[0].id] : []);
    }
    setRPriority("0");
    setRWeight("100");
    setRUpstreamModel("");
    setREnabled(true);
    setRFormError(null);
    setRouteDrawerOpen(true);
  };

  const openEditRoute = (rt: Route) => {
    setRouteTargetModel(activeModel);
    setEditingRoute(rt);
    setRSelectedChannels([rt.channel_id]);
    setRPriority(String(rt.priority));
    setRWeight(String(rt.weight));
    setRUpstreamModel(rt.upstream_model);
    setREnabled(rt.enabled);
    setRFormError(null);
    setRouteDrawerOpen(true);
  };

  const toggleChannelSelection = (chId: string) => {
    setRSelectedChannels((prev) =>
      prev.includes(chId) ? prev.filter((id) => id !== chId) : [...prev, chId],
    );
  };

  const handleModelSubmit = (e: FormEvent) => {
    e.preventDefault();
    setMFormError(null);
    modelMutation.mutate();
  };

  const handleRouteSubmit = (e: FormEvent) => {
    e.preventDefault();
    setRFormError(null);
    routeMutation.mutate();
  };

  const clearChannelFilter = () => {
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev);
      next.delete("channel_id");
      return next;
    });
  };

  return (
    <div className="space-y-4">
      {filterChannel ? (
        <div className="gw-surface rounded-[9px] px-4 py-2.5 flex items-center justify-between gap-3 text-xs">
          <div className="flex items-center gap-2">
            <span className="text-[var(--text-secondary)]">按渠道筛选关联模型：</span>
            <Badge tone="info">{filterChannel.name}</Badge>
          </div>
          <button
            type="button"
            onClick={clearChannelFilter}
            className="inline-flex items-center gap-1 text-xs font-medium text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            <X className="h-3.5 w-3.5" />
            清除筛选
          </button>
        </div>
      ) : null}

      {modelsQuery.isError || channelsQuery.isError || routesQuery.isError ? (
        <ErrorBanner
          title="模型与路由配置加载失败"
          message="无法读取逻辑模型或路由数据"
          onRetry={invalidateRouting}
        />
      ) : null}

      {actionMsg ? <ActionNotice tone={actionMsg.tone} text={actionMsg.text} /> : null}

      <div className="grid grid-cols-1 lg:grid-cols-[310px_1fr] gap-4 items-start">
        {/* Left: Logical Models */}
        <section className="gw-surface rounded-[10px] overflow-hidden">
          <div className="px-4 py-3 border-b border-[var(--border-subtle)] flex items-center justify-between gap-2">
            <h2 className="text-xs font-bold text-[var(--text-primary)] m-0">
              逻辑模型 ({filteredModels.length})
            </h2>
            <Button
              variant="primary"
              size="sm"
              icon={<Plus className="h-3.5 w-3.5" />}
              onClick={openCreateModel}
            >
              新建模型
            </Button>
          </div>

          <div className="p-2.5 border-b border-[var(--border-subtle)]">
            <SearchInput
              value={modelSearch}
              onChange={setModelSearch}
              placeholder="搜索逻辑模型..."
              ariaLabel="搜索逻辑模型"
            />
          </div>

          <div className="divide-y divide-[var(--border-subtle)] max-h-[66vh] overflow-y-auto">
            {modelsQuery.isLoading ? (
              <div className="p-3">
                <SkeletonRows rows={4} />
              </div>
            ) : filteredModels.length === 0 ? (
              <EmptyState
                icon={<Cpu className="h-7 w-7" />}
                title={models.length === 0 ? "暂无逻辑模型" : "无匹配模型"}
                action={
                  models.length === 0 ? (
                    <Button variant="primary" size="sm" onClick={openCreateModel}>
                      创建首个模型
                    </Button>
                  ) : undefined
                }
              />
            ) : (
              filteredModels.map((m) => {
                const isSelected = activeModel?.id === m.id;
                const routeCount = routes.filter((r) => r.model_id === m.id).length;
                return (
                  <div
                    key={m.id}
                    role="button"
                    tabIndex={0}
                    onClick={() => setSelectedModelId(m.id)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" || e.key === " ") {
                        e.preventDefault();
                        setSelectedModelId(m.id);
                      }
                    }}
                    className={`px-3.5 py-3 flex items-center justify-between gap-2 transition-colors cursor-pointer ${
                      isSelected
                        ? "bg-[var(--accent-brand-soft)] shadow-[inset_2px_0_0_var(--accent-brand)]"
                        : "hover:bg-[var(--bg-surface-hover)]"
                    }`}
                  >
                    <div className="min-w-0">
                      <div
                        className={`font-mono text-xs font-semibold truncate ${
                          isSelected ? "text-[var(--accent-brand-text)]" : "text-[var(--text-primary)]"
                        }`}
                      >
                        {m.name}
                      </div>
                      <div className="text-xs text-[var(--text-muted)] tabular-nums mt-0.5">
                        {routeCount} 条路由
                      </div>
                    </div>

                    <div
                      className="flex items-center gap-2 shrink-0"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <button
                        type="button"
                        aria-label={`编辑模型 ${m.name}`}
                        onClick={() => openEditModel(m)}
                        className="p-1 rounded text-[var(--text-muted)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-muted)] cursor-pointer"
                      >
                        <Pencil className="h-3.5 w-3.5" />
                      </button>
                      <SwitchToggle
                        size="sm"
                        ariaLabel={`启用模型 ${m.name}`}
                        checked={m.enabled}
                        disabled={togglingModelId === m.id}
                        onCheckedChange={() => toggleModelMutation.mutate(m)}
                      />
                    </div>
                  </div>
                );
              })
            )}
          </div>
        </section>

        {/* Right: Priority-grouped Routes for selected Model */}
        <section className="gw-surface rounded-[10px] overflow-hidden">
          {!activeModel && filterChannel ? (
            <EmptyState
              icon={<ArrowRightLeft className="h-7 w-7" />}
              title={`渠道 "${filterChannel.name}" 尚未关联逻辑模型`}
              description="选择下方任意逻辑模型快速绑定此渠道，或清除筛选查看全部路由。"
              action={
                <div className="flex flex-wrap items-center justify-center gap-2">
                  {models.slice(0, 6).map((m) => (
                    <Button
                      key={m.id}
                      variant="secondary"
                      size="sm"
                      onClick={() => openCreateRouteForModel(m)}
                    >
                      绑定到 {m.name}
                    </Button>
                  ))}
                  <Button variant="primary" size="sm" onClick={clearChannelFilter}>
                    查看全部模型
                  </Button>
                </div>
              }
            />
          ) : !activeModel ? (
            <EmptyState
              icon={<ArrowRightLeft className="h-7 w-7" />}
              title="选择或创建逻辑模型"
              action={
                <Button variant="primary" size="sm" onClick={openCreateModel}>
                  新建模型
                </Button>
              }
            />
          ) : (
            <>
              <div className="px-5 py-3.5 border-b border-[var(--border-subtle)] flex flex-wrap items-center justify-between gap-3">
                <div className="flex items-center gap-2.5 min-w-0">
                  <h2 className="text-base font-bold font-mono text-[var(--text-primary)] m-0 truncate">
                    {activeModel.name}
                  </h2>
                  <Badge tone={activeModel.enabled ? "success" : "neutral"} dot>
                    {activeModel.enabled ? "启用" : "禁用"}
                  </Badge>
                </div>

                <div className="flex items-center gap-2">
                  <Button
                    variant="secondary"
                    size="sm"
                    onClick={() => navigate("/channels")}
                  >
                    管理渠道
                  </Button>
                  <Button
                    variant="primary"
                    size="sm"
                    disabled={channels.length === 0 || unboundChannels.length === 0}
                    icon={<Plus className="h-3.5 w-3.5" />}
                    onClick={openCreateRoute}
                  >
                    绑定渠道
                  </Button>
                </div>
              </div>

              <div className="p-5 space-y-5">
                {channels.length === 0 ? (
                  <EmptyState
                    icon={<Server className="h-7 w-7" />}
                    title="尚未配置上游渠道"
                    action={
                      <Button variant="primary" size="sm" onClick={() => navigate("/channels?new=1")}>
                        新建渠道
                      </Button>
                    }
                  />
                ) : priorityTiers.length === 0 ? (
                  <EmptyState
                    icon={<ArrowRightLeft className="h-7 w-7" />}
                    title={`"${activeModel.name}" 尚未绑定路由`}
                    action={
                      <Button variant="primary" size="sm" onClick={openCreateRoute}>
                        绑定渠道
                      </Button>
                    }
                  />
                ) : (
                  priorityTiers.map((tier) => (
                    <div key={tier.priority} className="space-y-2">
                      <div className="flex items-center justify-between text-xs">
                        <div className="flex items-center gap-2">
                          <span className="font-semibold text-[var(--text-primary)] font-mono">
                            Priority {tier.priority}
                          </span>
                          <Badge tone={tier.priority === priorityTiers[0].priority ? "info" : "neutral"}>
                            {tier.priority === priorityTiers[0].priority ? "主选梯队" : "备选梯队"}
                          </Badge>
                        </div>
                        <span className="text-[var(--text-muted)] tabular-nums font-mono">
                          有效权重和 {tier.enabledWeightSum}
                        </span>
                      </div>

                      <div className="rounded-[9px] bg-[var(--bg-canvas)] divide-y divide-[var(--border-subtle)] overflow-hidden">
                        {tier.items.map((rt) => {
                          const ch = channelsById.get(rt.channel_id);
                          const sharePct =
                            rt.enabled && tier.enabledWeightSum > 0
                              ? Math.round((rt.weight / tier.enabledWeightSum) * 100)
                              : 0;

                          return (
                            <div
                              key={rt.id}
                              className="px-4 py-3.5 flex flex-wrap items-center justify-between gap-4 hover:bg-[var(--bg-surface-hover)]"
                            >
                              <div className="min-w-0 space-y-1 flex-1">
                                <div className="flex flex-wrap items-center gap-2">
                                  <span className="text-sm font-semibold text-[var(--text-primary)]">
                                    {ch?.name ?? rt.channel_id}
                                  </span>
                                  {ch ? (
                                    <>
                                      <ProtocolModeBadge mode={ch.protocol_mode} />
                                      <CircuitStateBadge state={ch.circuit_state} />
                                    </>
                                  ) : null}
                                  {ch?.protocol_mode === "chat_completions_only" ? (
                                    <Badge tone="info">自动适配 Responses</Badge>
                                  ) : null}
                                </div>

                                <div className="text-xs text-[var(--text-muted)]">
                                  上游模型：
                                  <code className="text-[var(--text-secondary)]">
                                    {rt.upstream_model.trim() || `${activeModel.name}（沿用逻辑名）`}
                                  </code>
                                </div>
                              </div>

                              <div className="flex items-center gap-4 shrink-0">
                                <div className="w-32 space-y-1">
                                  <div className="flex items-center justify-between text-xs tabular-nums">
                                    <span className="text-[var(--text-muted)] font-mono">
                                      W {rt.weight}
                                    </span>
                                    <span className="font-semibold text-[var(--text-primary)] font-mono">
                                      {sharePct}%
                                    </span>
                                  </div>
                                  <div className="h-1.5 w-full rounded-full bg-[var(--bg-muted)] overflow-hidden">
                                    <div
                                      className="h-full rounded-full bg-[var(--accent-brand)]"
                                      style={{ width: `${sharePct}%` }}
                                    />
                                  </div>
                                </div>

                                <SwitchToggle
                                  size="sm"
                                  ariaLabel={`启用路由 ${ch?.name ?? rt.id}`}
                                  checked={rt.enabled}
                                  disabled={togglingRouteId === rt.id}
                                  onCheckedChange={() => toggleRouteMutation.mutate(rt)}
                                />

                                <div className="flex items-center gap-1">
                                  <Button
                                    variant="secondary"
                                    size="sm"
                                    onClick={() => openEditRoute(rt)}
                                  >
                                    编辑
                                  </Button>
                                  <Button
                                    variant="ghost"
                                    size="sm"
                                    className="text-[var(--status-err)] hover:bg-[var(--status-err-bg)]"
                                    icon={<Trash2 className="h-3.5 w-3.5" />}
                                    onClick={() => {
                                      setDeleteRouteError(null);
                                      setDeletingRoute(rt);
                                    }}
                                  >
                                    移除
                                  </Button>
                                </div>
                              </div>
                            </div>
                          );
                        })}
                      </div>
                    </div>
                  ))
                )}
              </div>
            </>
          )}
        </section>
      </div>

      {/* Model SlideOver */}
      <SlideOver
        open={modelDrawerOpen}
        onOpenChange={setModelDrawerOpen}
        title={editingModel ? `编辑模型：${editingModel.name}` : "新建逻辑模型"}
        footer={
          <>
            <Button variant="secondary" size="sm" onClick={() => setModelDrawerOpen(false)}>
              取消
            </Button>
            <Button
              type="submit"
              form="model-form"
              variant="primary"
              size="sm"
              loading={modelMutation.isPending}
            >
              {editingModel ? "保存" : "创建"}
            </Button>
          </>
        }
      >
        <form id="model-form" onSubmit={handleModelSubmit} className="space-y-4">
          <Field label="模型名称" htmlFor="model-name" required>
            <TextInput
              id="model-name"
              value={mName}
              onChange={(e) => setMName(e.target.value)}
              placeholder="gpt-4o-mini"
            />
          </Field>
          <SwitchToggle
            id="model-enabled"
            checked={mEnabled}
            onCheckedChange={setMEnabled}
            label="启用该模型"
          />
          {mFormError ? (
            <div
              role="alert"
              className="rounded-lg border border-[var(--status-err-border)] bg-[var(--status-err-bg)] px-3 py-2 text-xs text-[var(--status-err)]"
            >
              {mFormError}
            </div>
          ) : null}
        </form>
      </SlideOver>

      {/* Route SlideOver (supports multi-channel batch bind) */}
      <SlideOver
        open={routeDrawerOpen}
        onOpenChange={(open) => {
          setRouteDrawerOpen(open);
          if (!open) setRouteTargetModel(null);
        }}
        title={editingRoute ? "编辑路由规则" : `为 ${effectiveRouteModel?.name ?? ""} 绑定渠道`}
        footer={
          <>
            <Button variant="secondary" size="sm" onClick={() => setRouteDrawerOpen(false)}>
              取消
            </Button>
            <Button
              type="submit"
              form="route-form"
              variant="primary"
              size="sm"
              loading={routeMutation.isPending}
            >
              {editingRoute ? "保存" : `确认绑定 (${rSelectedChannels.length})`}
            </Button>
          </>
        }
      >
        <form id="route-form" onSubmit={handleRouteSubmit} className="space-y-4">
          {!editingRoute ? (
            <Field
              label="选择渠道（可多选）"
              hint={`可选 ${drawerUnboundChannels.length} 个`}
              required
            >
              <div className="space-y-1.5 max-h-48 overflow-y-auto rounded-lg border border-[var(--border-subtle)] p-2 bg-[var(--bg-canvas)]">
                {drawerUnboundChannels.map((ch) => {
                  const checked = rSelectedChannels.includes(ch.id);
                  return (
                    <label
                      key={ch.id}
                      className={`flex items-center justify-between gap-2 px-2.5 py-2 rounded-md text-xs cursor-pointer transition-colors ${
                        checked
                          ? "bg-[var(--accent-brand-soft)] text-[var(--accent-brand-text)]"
                          : "hover:bg-[var(--bg-surface)] text-[var(--text-primary)]"
                      }`}
                    >
                      <span className="flex items-center gap-2 min-w-0">
                        <input
                          type="checkbox"
                          checked={checked}
                          onChange={() => toggleChannelSelection(ch.id)}
                        />
                        <span className="font-semibold truncate">{ch.name}</span>
                      </span>
                      <ProtocolModeBadge mode={ch.protocol_mode} />
                    </label>
                  );
                })}
              </div>
            </Field>
          ) : (
            <div className="text-xs text-[var(--text-secondary)] bg-[var(--bg-canvas)] border border-[var(--border-subtle)] rounded-lg px-3 py-2">
              目标渠道：
              <strong className="ml-1 text-[var(--text-primary)]">
                {channelsById.get(editingRoute.channel_id)?.name ?? editingRoute.channel_id}
              </strong>
            </div>
          )}

          <div className="grid grid-cols-2 gap-3">
            <Field label="优先级 (Priority)" htmlFor="route-priority" hint="0 最高" required>
              <TextInput
                id="route-priority"
                type="number"
                min={0}
                value={rPriority}
                onChange={(e) => setRPriority(e.target.value)}
              />
            </Field>
            <Field label="权重 (Weight)" htmlFor="route-weight" hint="正整数" required>
              <TextInput
                id="route-weight"
                type="number"
                min={1}
                value={rWeight}
                onChange={(e) => setRWeight(e.target.value)}
              />
            </Field>
          </div>

          <Field
            label="上游模型映射"
            htmlFor="route-upstream-model"
            hint="留空沿用逻辑模型名"
          >
            <TextInput
              id="route-upstream-model"
              value={rUpstreamModel}
              onChange={(e) => setRUpstreamModel(e.target.value)}
              placeholder={effectiveRouteModel?.name ?? "gpt-4o-mini"}
            />
          </Field>

          <SwitchToggle
            id="route-enabled"
            checked={rEnabled}
            onCheckedChange={setREnabled}
            label="启用路由"
          />

          {rFormError ? (
            <div
              role="alert"
              className="rounded-lg border border-[var(--status-err-border)] bg-[var(--status-err-bg)] px-3 py-2 text-xs text-[var(--status-err)]"
            >
              {rFormError}
            </div>
          ) : null}
        </form>
      </SlideOver>

      {/* Delete Route Confirm */}
      <ConfirmDialog
        open={deletingRoute !== null}
        onOpenChange={(open) => {
          if (!open) {
            setDeleteRouteError(null);
            setDeletingRoute(null);
          }
        }}
        title="确认移除该路由？"
        description={
          deletingRoute
            ? `将解除模型 "${activeModel?.name ?? ""}" 与渠道 "${channelsById.get(deletingRoute.channel_id)?.name ?? ""}" 的绑定。`
            : ""
        }
        confirmLabel="确认移除"
        variant="danger"
        loading={deleteRouteMutation.isPending}
        error={deleteRouteError}
        onConfirm={() => {
          if (deletingRoute) deleteRouteMutation.mutate(deletingRoute.id);
        }}
      />
    </div>
  );
}

export default RoutingPage;
