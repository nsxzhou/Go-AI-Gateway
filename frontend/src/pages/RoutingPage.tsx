import { useMemo, useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRightLeft, Layers, Plus, RotateCcw, Server, Trash2 } from "lucide-react";
import { useSearchParams } from "react-router-dom";
import {
  createChannel,
  createModel,
  createRoute,
  deleteRoute,
  listChannels,
  listModels,
  listRoutes,
  resetChannelCircuit,
  updateChannel,
  updateModel,
  updateRoute,
} from "../api/admin";
import { ApiClientError } from "../api/client";
import type { Channel, Model, ProtocolMode, Route } from "../api/types";
import { Badge, CircuitStateBadge, ProtocolModeBadge } from "../components/ui/Badge";
import { Button } from "../components/ui/Button";
import { EmptyState, ErrorBanner, SkeletonRows } from "../components/ui/Feedback";
import { Field, SelectInput, SwitchToggle, TextInput } from "../components/ui/FormFields";
import { ConfirmDialog } from "../components/ui/Modal";
import { SlideOver } from "../components/ui/SlideOver";

type RoutingTab = "topology" | "channels";

const protocolDescriptions: Record<ProtocolMode, string> = {
  dual: "同时原生支持 /v1/chat/completions 与 /v1/responses（无协议翻译损耗）",
  chat_completions_only:
    "仅原生支持 /v1/chat/completions；收到 /v1/responses 时将自动翻译（不含托管内置工具）",
  responses_only: "仅原生支持 /v1/responses（不接受 /v1/chat/completions）",
};

function formatMutationError(err: unknown, fallback: string): string {
  return err instanceof ApiClientError || err instanceof Error ? err.message : fallback;
}

export function RoutingPage() {
  const queryClient = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();
  const activeTab: RoutingTab = searchParams.get("tab") === "channels" ? "channels" : "topology";

  const setActiveTab = (tab: RoutingTab) => {
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev);
      if (tab === "topology") {
        next.delete("tab");
      } else {
        next.set("tab", tab);
      }
      return next;
    });
  };

  const [selectedModelId, setSelectedModelId] = useState<string | null>(null);

  // Model Drawer state
  const [modelDrawerOpen, setModelDrawerOpen] = useState(false);
  const [editingModel, setEditingModel] = useState<Model | null>(null);
  const [mName, setMName] = useState("");
  const [mEnabled, setMEnabled] = useState(true);
  const [mFormError, setMFormError] = useState<string | null>(null);

  // Route Drawer state
  const [routeDrawerOpen, setRouteDrawerOpen] = useState(false);
  const [editingRoute, setEditingRoute] = useState<Route | null>(null);
  const [rChannelId, setRChannelId] = useState("");
  const [rPriority, setRPriority] = useState("0");
  const [rWeight, setRWeight] = useState("100");
  const [rUpstreamModel, setRUpstreamModel] = useState("");
  const [rEnabled, setREnabled] = useState(true);
  const [rFormError, setRFormError] = useState<string | null>(null);
  const [deletingRoute, setDeletingRoute] = useState<Route | null>(null);
  const [deleteRouteError, setDeleteRouteError] = useState<string | null>(null);

  // Channel Drawer state
  const [channelDrawerOpen, setChannelDrawerOpen] = useState(false);
  const [editingChannel, setEditingChannel] = useState<Channel | null>(null);
  const [cName, setCName] = useState("");
  const [cBaseUrl, setCBaseUrl] = useState("");
  const [cProtocolMode, setCProtocolMode] = useState<ProtocolMode>("dual");
  const [cApiKey, setCApiKey] = useState("");
  const [cEnabled, setCEnabled] = useState(true);
  const [cFormError, setCFormError] = useState<string | null>(null);
  const [resettingChannelId, setResettingChannelId] = useState<string | null>(null);
  const [actionMsg, setActionMsg] = useState<{ tone: "ok" | "err"; text: string } | null>(null);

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

  const activeModel = useMemo(() => {
    if (models.length === 0) return null;
    if (selectedModelId) {
      const found = models.find((m) => m.id === selectedModelId);
      if (found) return found;
    }
    return models[0];
  }, [models, selectedModelId]);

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
      if (!trimmed) throw new Error("请输入逻辑 Model 名称");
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
      setMFormError(err instanceof ApiClientError || err instanceof Error ? err.message : "保存失败");
    },
  });

  const toggleModelMutation = useMutation({
    mutationFn: (m: Model) => updateModel(m.id, { enabled: !m.enabled }),
    onMutate: () => setActionMsg(null),
    onSuccess: invalidateRouting,
    onError: (err) => {
      setActionMsg({ tone: "err", text: formatMutationError(err, "切换模型状态失败") });
    },
  });

  const routeMutation = useMutation({
    mutationFn: async () => {
      if (!activeModel) throw new Error("请先选择逻辑 Model");
      const priority = Number(rPriority);
      const weight = Number(rWeight);
      if (!Number.isInteger(priority) || priority < 0) {
        throw new Error("Priority 必须为非负整数");
      }
      if (!Number.isInteger(weight) || weight <= 0) {
        throw new Error("Weight 必须为正整数");
      }
      if (editingRoute) {
        return updateRoute(editingRoute.id, {
          priority,
          weight,
          upstream_model: rUpstreamModel.trim(),
          enabled: rEnabled,
        });
      }
      if (!rChannelId) {
        throw new Error("请选择要绑定的目标 Channel");
      }
      return createRoute({
        model_id: activeModel.id,
        channel_id: rChannelId,
        priority,
        weight,
        upstream_model: rUpstreamModel.trim(),
        enabled: rEnabled,
      });
    },
    onSuccess: () => {
      setRouteDrawerOpen(false);
      invalidateRouting();
    },
    onError: (err) => {
      setRFormError(err instanceof ApiClientError || err instanceof Error ? err.message : "保存失败");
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
      setDeleteRouteError(formatMutationError(err, "删除 Route 失败"));
    },
  });

  const channelMutation = useMutation({
    mutationFn: async () => {
      const name = cName.trim();
      const baseUrl = cBaseUrl.trim();
      const apiKey = cApiKey.trim();
      if (!name) throw new Error("请输入 Channel 名称");
      if (!baseUrl) throw new Error("请输入 Base URL");
      if (editingChannel) {
        return updateChannel(editingChannel.id, {
          name,
          base_url: baseUrl,
          protocol_mode: cProtocolMode,
          api_key: apiKey || undefined,
          enabled: cEnabled,
        });
      }
      if (!apiKey) throw new Error("创建 Channel 时必须提供上游 API Key");
      return createChannel({
        name,
        base_url: baseUrl,
        protocol_mode: cProtocolMode,
        api_key: apiKey,
        enabled: cEnabled,
      });
    },
    onSuccess: () => {
      setChannelDrawerOpen(false);
      invalidateRouting();
    },
    onError: (err) => {
      setCFormError(err instanceof ApiClientError || err instanceof Error ? err.message : "保存失败");
    },
  });

  const resetCircuitMutation = useMutation({
    mutationFn: (id: string) => resetChannelCircuit(id),
    onMutate: (id) => {
      setActionMsg(null);
      setResettingChannelId(id);
    },
    onSuccess: (updated) => {
      setActionMsg({
        tone: "ok",
        text: `已向集群广播重置 Channel "${updated.name}" 熔断器`,
      });
      invalidateRouting();
    },
    onError: (err) => {
      setActionMsg({ tone: "err", text: formatMutationError(err, "重置熔断失败") });
    },
    onSettled: () => setResettingChannelId(null),
  });

  const willResetCircuitOnChannelEdit = useMemo(() => {
    if (!editingChannel) return false;
    return (
      cBaseUrl.trim() !== editingChannel.base_url ||
      cProtocolMode !== editingChannel.protocol_mode ||
      cApiKey.trim() !== "" ||
      (!editingChannel.enabled && cEnabled)
    );
  }, [editingChannel, cBaseUrl, cProtocolMode, cApiKey, cEnabled]);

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
    setEditingRoute(null);
    setRChannelId(unboundChannels[0]?.id ?? "");
    setRPriority("0");
    setRWeight("100");
    setRUpstreamModel("");
    setREnabled(true);
    setRFormError(null);
    setRouteDrawerOpen(true);
  };

  const openEditRoute = (rt: Route) => {
    setEditingRoute(rt);
    setRChannelId(rt.channel_id);
    setRPriority(String(rt.priority));
    setRWeight(String(rt.weight));
    setRUpstreamModel(rt.upstream_model);
    setREnabled(rt.enabled);
    setRFormError(null);
    setRouteDrawerOpen(true);
  };

  const openCreateChannel = () => {
    setEditingChannel(null);
    setCName("");
    setCBaseUrl("https://api.openai.com/v1");
    setCProtocolMode("dual");
    setCApiKey("");
    setCEnabled(true);
    setCFormError(null);
    setChannelDrawerOpen(true);
  };

  const openEditChannel = (ch: Channel) => {
    setEditingChannel(ch);
    setCName(ch.name);
    setCBaseUrl(ch.base_url);
    setCProtocolMode(ch.protocol_mode);
    setCApiKey("");
    setCEnabled(ch.enabled);
    setCFormError(null);
    setChannelDrawerOpen(true);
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

  const handleChannelSubmit = (e: FormEvent) => {
    e.preventDefault();
    setCFormError(null);
    channelMutation.mutate();
  };

  return (
    <div className="space-y-4">
      {/* Top tab switch */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="inline-flex rounded-lg border border-slate-200 bg-white p-0.5 shadow-xs">
          <button
            type="button"
            onClick={() => setActiveTab("topology")}
            className={`inline-flex items-center gap-1.5 px-3.5 py-1.5 text-xs font-medium rounded-md transition-colors cursor-pointer ${
              activeTab === "topology"
                ? "bg-slate-900 text-white"
                : "text-slate-600 hover:text-slate-900"
            }`}
          >
            <Layers className="h-3.5 w-3.5" />
            模型路由拓扑 (Model → Route)
          </button>
          <button
            type="button"
            onClick={() => setActiveTab("channels")}
            className={`inline-flex items-center gap-1.5 px-3.5 py-1.5 text-xs font-medium rounded-md transition-colors cursor-pointer ${
              activeTab === "channels"
                ? "bg-slate-900 text-white"
                : "text-slate-600 hover:text-slate-900"
            }`}
          >
            <Server className="h-3.5 w-3.5" />
            Channel 基础设施 ({channels.length})
          </button>
        </div>

        {activeTab === "channels" ? (
          <Button
            variant="primary"
            size="sm"
            icon={<Plus className="h-3.5 w-3.5" />}
            onClick={openCreateChannel}
          >
            新建 Channel
          </Button>
        ) : (
          <Button
            variant="secondary"
            size="sm"
            icon={<Plus className="h-3.5 w-3.5" />}
            onClick={openCreateChannel}
          >
            新建 Channel
          </Button>
        )}
      </div>

      {modelsQuery.isError || channelsQuery.isError || routesQuery.isError ? (
        <ErrorBanner
          title="路由配置加载失败"
          message="无法读取 Model / Channel / Route 配置，请确认控制面连接正常。"
          onRetry={invalidateRouting}
        />
      ) : null}

      {actionMsg ? (
        <div
          role={actionMsg.tone === "err" ? "alert" : "status"}
          className={`px-4 py-2.5 rounded-lg border text-xs ${
            actionMsg.tone === "ok"
              ? "bg-emerald-50 border-emerald-200 text-emerald-800"
              : "bg-red-50 border-red-200 text-red-700"
          }`}
        >
          {actionMsg.text}
        </div>
      ) : null}

      {activeTab === "topology" ? (
        <div className="grid grid-cols-1 lg:grid-cols-[320px_1fr] gap-5 items-start">
          {/* Left: Logical Models */}
          <section className="rounded-xl bg-white border border-slate-200 overflow-hidden">
            <div className="px-4 py-3.5 border-b border-slate-200 flex items-center justify-between gap-2">
              <div>
                <h2 className="text-sm font-semibold text-slate-900 m-0">逻辑 Model</h2>
                <p className="text-xs text-slate-500 m-0 mt-0.5">共 {models.length} 个模型</p>
              </div>
              <Button
                variant="primary"
                size="sm"
                icon={<Plus className="h-3.5 w-3.5" />}
                onClick={openCreateModel}
              >
                新建 Model
              </Button>
            </div>

            <div className="p-2.5 space-y-1.5 max-h-[70vh] overflow-y-auto">
              {modelsQuery.isLoading ? (
                <SkeletonRows rows={4} />
              ) : models.length === 0 ? (
                <EmptyState
                  icon={<Layers className="h-8 w-8" />}
                  title="暂无逻辑 Model"
                  description="逻辑 Model 是客户端调用 /v1/* 时传入的统一模型标识。"
                  action={
                    <Button variant="primary" size="sm" onClick={openCreateModel}>
                      创建首个 Model
                    </Button>
                  }
                />
              ) : (
                models.map((m) => {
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
                      className={`p-3 rounded-lg transition-colors cursor-pointer ${
                        isSelected
                          ? "bg-slate-900 text-white"
                          : "hover:bg-slate-50 text-slate-900"
                      }`}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-mono text-xs font-semibold truncate">{m.name}</span>
                        <div className="flex items-center gap-1.5 shrink-0">
                          <span
                            className={`text-[11px] font-medium px-1.5 py-0.5 rounded ${
                              m.enabled
                                ? isSelected
                                  ? "bg-emerald-500/20 text-emerald-200"
                                  : "bg-emerald-50 text-emerald-700"
                                : isSelected
                                  ? "bg-white/10 text-slate-300"
                                  : "bg-slate-100 text-slate-500"
                            }`}
                          >
                            {m.enabled ? "启用" : "禁用"}
                          </span>
                          <button
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation();
                              openEditModel(m);
                            }}
                            className={`text-[11px] px-1.5 py-0.5 rounded cursor-pointer ${
                              isSelected
                                ? "bg-white/15 text-white hover:bg-white/25"
                                : "text-slate-500 hover:bg-slate-200/70"
                            }`}
                          >
                            编辑
                          </button>
                        </div>
                      </div>
                      <div
                        className={`mt-1.5 text-[11px] tabular-nums ${
                          isSelected ? "text-slate-300" : "text-slate-400"
                        }`}
                      >
                        已绑定 {routeCount} 条 Route
                      </div>
                    </div>
                  );
                })
              )}
            </div>
          </section>

          {/* Right: Priority-grouped Routes for selected Model */}
          <section className="rounded-xl bg-white border border-slate-200 overflow-hidden">
            {!activeModel ? (
              <div className="p-8">
                <EmptyState
                  icon={<ArrowRightLeft className="h-8 w-8" />}
                  title="请选择逻辑 Model"
                  description="选中左侧 Model 后可按 Priority 分层配置候选 Channel 与流量权重。"
                />
              </div>
            ) : (
              <>
                <div className="px-5 py-4 border-b border-slate-200 flex flex-wrap items-center justify-between gap-3">
                  <div>
                    <div className="flex items-center gap-2.5">
                      <h2 className="text-base font-semibold font-mono text-slate-900 m-0">
                        {activeModel.name}
                      </h2>
                      <Badge tone={activeModel.enabled ? "success" : "neutral"} dot>
                        {activeModel.enabled ? "Enabled" : "Disabled"}
                      </Badge>
                    </div>
                    <p className="text-xs text-slate-500 m-0 mt-1">
                      调度策略：按 Priority 升序分梯队，同梯队内按 Weight 不放回加权抽样（首字节前故障自动切流）。
                    </p>
                  </div>

                  <div className="flex items-center gap-2">
                    <Button
                      variant="secondary"
                      size="sm"
                      loading={toggleModelMutation.isPending}
                      onClick={() => toggleModelMutation.mutate(activeModel)}
                    >
                      {activeModel.enabled ? "禁用 Model" : "启用 Model"}
                    </Button>
                    <Button
                      variant="primary"
                      size="sm"
                      disabled={channels.length === 0 || unboundChannels.length === 0}
                      icon={<Plus className="h-3.5 w-3.5" />}
                      onClick={openCreateRoute}
                    >
                      新增 Route
                    </Button>
                  </div>
                </div>

                <div className="p-5 space-y-5">
                  {channels.length === 0 ? (
                    <EmptyState
                      icon={<Server className="h-8 w-8" />}
                      title="尚未配置上游 Channel"
                      description="请先创建一个上游 Channel，再为其绑定 Route 规则。"
                      action={
                        <Button variant="primary" size="sm" onClick={openCreateChannel}>
                          新建 Channel
                        </Button>
                      }
                    />
                  ) : priorityTiers.length === 0 ? (
                    <EmptyState
                      icon={<ArrowRightLeft className="h-8 w-8" />}
                      title={`Model "${activeModel.name}" 尚未绑定任何 Route`}
                      description="添加至少一条 Route 指向目标 Channel，外部请求即可路由至上游。"
                      action={
                        <Button variant="primary" size="sm" onClick={openCreateRoute}>
                          新增首条 Route
                        </Button>
                      }
                    />
                  ) : (
                    priorityTiers.map((tier) => (
                      <div key={tier.priority} className="space-y-2.5">
                        <div className="flex items-center justify-between text-xs">
                          <div className="flex items-center gap-2">
                            <span className="font-semibold text-slate-800">
                              Priority {tier.priority}
                            </span>
                            <span className="text-slate-400">
                              {tier.priority === priorityTiers[0].priority
                                ? "主选梯队"
                                : "降级容灾梯队"}
                            </span>
                          </div>
                          <span className="text-slate-500 tabular-nums">
                            启用权重和：{tier.enabledWeightSum}
                          </span>
                        </div>

                        <div className="divide-y divide-slate-100 rounded-xl border border-slate-200 overflow-hidden">
                          {tier.items.map((rt) => {
                            const ch = channelsById.get(rt.channel_id);
                            const sharePct =
                              rt.enabled && tier.enabledWeightSum > 0
                                ? Math.round((rt.weight / tier.enabledWeightSum) * 100)
                                : 0;

                            return (
                              <div
                                key={rt.id}
                                className="p-4 bg-white flex flex-wrap items-center justify-between gap-4 hover:bg-slate-50/50"
                              >
                                <div className="min-w-0 space-y-1.5 flex-1">
                                  <div className="flex flex-wrap items-center gap-2">
                                    <span className="text-sm font-semibold text-slate-900">
                                      {ch?.name ?? rt.channel_id}
                                    </span>
                                    {ch ? (
                                      <>
                                        <ProtocolModeBadge mode={ch.protocol_mode} />
                                        <CircuitStateBadge state={ch.circuit_state} />
                                      </>
                                    ) : null}
                                    {!rt.enabled ? <Badge tone="neutral">Route 已禁用</Badge> : null}
                                  </div>

                                  <div className="flex flex-wrap items-center gap-3 text-xs text-slate-500">
                                    <span>
                                      上游模型映射：
                                      <code className="text-slate-800 ml-1">
                                        {rt.upstream_model.trim() || `${activeModel.name} (沿用逻辑名)`}
                                      </code>
                                    </span>
                                    {ch?.protocol_mode === "chat_completions_only" ? (
                                      <span className="text-blue-700 bg-blue-50 px-2 py-0.5 rounded text-[11px]">
                                        自动翻译 /v1/responses（不含托管内置工具）
                                      </span>
                                    ) : null}
                                  </div>
                                </div>

                                <div className="flex items-center gap-5 shrink-0">
                                  <div className="w-36 space-y-1">
                                    <div className="flex items-center justify-between text-xs tabular-nums">
                                      <span className="text-slate-500">Weight {rt.weight}</span>
                                      <span className="font-semibold text-slate-900">
                                        {sharePct}%
                                      </span>
                                    </div>
                                    <div className="h-1.5 w-full rounded-full bg-slate-100 overflow-hidden">
                                      <div
                                        className="h-full rounded-full bg-slate-800"
                                        style={{ width: `${sharePct}%` }}
                                      />
                                    </div>
                                  </div>

                                  <div className="flex items-center gap-1.5">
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
                                      className="text-red-600 hover:bg-red-50 hover:text-red-700"
                                      icon={<Trash2 className="h-3.5 w-3.5" />}
                                      onClick={() => {
                                        setDeleteRouteError(null);
                                        setDeletingRoute(rt);
                                      }}
                                    >
                                      删除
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
      ) : (
        /* Tab 2: Channel Infrastructure */
        <section className="rounded-xl bg-white border border-slate-200 overflow-hidden">
          <div className="px-5 py-3.5 border-b border-slate-200">
            <h2 className="text-sm font-semibold text-slate-900 m-0">
              Channel 上游接入与熔断控制
            </h2>
            <p className="text-xs text-slate-500 m-0 mt-0.5">
              上游密钥经 AES-256-GCM 加密存库（只展示掩码 api_key_mask）；不支持物理删除，停用或调参时可手动或自动重置熔断。
            </p>
          </div>

          {channelsQuery.isLoading ? (
            <div className="p-5">
              <SkeletonRows rows={4} />
            </div>
          ) : channels.length === 0 ? (
            <div className="p-6">
              <EmptyState
                icon={<Server className="h-8 w-8" />}
                title="暂无 Channel"
                description="添加至少一个指向 OpenAI 兼容端点或本地 Mock 上游的 Channel。"
                action={
                  <Button variant="primary" size="sm" onClick={openCreateChannel}>
                    新建首个 Channel
                  </Button>
                }
              />
            </div>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-left border-collapse text-sm">
                <thead>
                  <tr className="border-b border-slate-200 bg-slate-50/70 text-xs text-slate-500">
                    <th className="py-2.5 px-4 font-medium">Channel 名称 & Base URL</th>
                    <th className="py-2.5 px-4 font-medium">协议能力</th>
                    <th className="py-2.5 px-4 font-medium">密钥掩码</th>
                    <th className="py-2.5 px-4 font-medium">启用状态</th>
                    <th className="py-2.5 px-4 font-medium">熔断器</th>
                    <th className="py-2.5 px-4 font-medium text-right">操作</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100">
                  {channels.map((ch) => (
                    <tr key={ch.id} className="hover:bg-slate-50/60">
                      <td className="py-3 px-4">
                        <div className="font-medium text-slate-900">{ch.name}</div>
                        <div className="text-xs font-mono text-slate-400 truncate max-w-sm">
                          {ch.base_url}
                        </div>
                      </td>
                      <td className="py-3 px-4">
                        <ProtocolModeBadge mode={ch.protocol_mode} />
                      </td>
                      <td className="py-3 px-4 font-mono text-xs text-slate-600">
                        {ch.api_key_mask}
                      </td>
                      <td className="py-3 px-4">
                        <Badge tone={ch.enabled ? "success" : "neutral"} dot>
                          {ch.enabled ? "启用" : "禁用"}
                        </Badge>
                      </td>
                      <td className="py-3 px-4">
                        <div className="flex items-center gap-2">
                          <CircuitStateBadge state={ch.circuit_state} />
                          {ch.consecutive_failures > 0 ? (
                            <span className="text-xs text-amber-700 tabular-nums">
                              失败 {ch.consecutive_failures} 次
                            </span>
                          ) : null}
                        </div>
                      </td>
                      <td className="py-3 px-4 text-right space-x-2 whitespace-nowrap">
                        <Button
                          variant="secondary"
                          size="sm"
                          loading={resettingChannelId === ch.id}
                          icon={<RotateCcw className="h-3 w-3" />}
                          onClick={() => resetCircuitMutation.mutate(ch.id)}
                        >
                          重置熔断
                        </Button>
                        <Button
                          variant="secondary"
                          size="sm"
                          onClick={() => openEditChannel(ch)}
                        >
                          编辑
                        </Button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
      )}

      {/* Model SlideOver */}
      <SlideOver
        open={modelDrawerOpen}
        onOpenChange={setModelDrawerOpen}
        title={editingModel ? `编辑 Model：${editingModel.name}` : "新建逻辑 Model"}
        description="客户端在请求 /v1/chat/completions 或 /v1/responses 时通过 model 字段指定该逻辑名。"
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
              {editingModel ? "保存修改" : "创建 Model"}
            </Button>
          </>
        }
      >
        <form id="model-form" onSubmit={handleModelSubmit} className="space-y-4">
          <Field label="逻辑模型名称" htmlFor="model-name" required>
            <TextInput
              id="model-name"
              value={mName}
              onChange={(e) => setMName(e.target.value)}
              placeholder="例如：gpt-4o-mini"
            />
          </Field>
          <SwitchToggle
            id="model-enabled"
            checked={mEnabled}
            onCheckedChange={setMEnabled}
            label="启用该逻辑 Model"
            description="禁用后数据面将拒绝所有指向该模型的请求。"
          />
          {mFormError ? (
            <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700">
              {mFormError}
            </div>
          ) : null}
        </form>
      </SlideOver>

      {/* Route SlideOver */}
      <SlideOver
        open={routeDrawerOpen}
        onOpenChange={setRouteDrawerOpen}
        title={editingRoute ? "编辑 Route 路由规则" : `为 ${activeModel?.name ?? ""} 新增 Route`}
        description="同一逻辑 Model 与同一 Channel 仅允许存在一条绑定规则 (UNIQUE)。"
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
              {editingRoute ? "保存 Route" : "创建 Route"}
            </Button>
          </>
        }
      >
        <form id="route-form" onSubmit={handleRouteSubmit} className="space-y-4">
          {!editingRoute ? (
            <Field label="目标 Channel" htmlFor="route-channel" required>
              <SelectInput
                id="route-channel"
                value={rChannelId}
                onChange={(e) => setRChannelId(e.target.value)}
              >
                {unboundChannels.map((ch) => (
                  <option key={ch.id} value={ch.id}>
                    {ch.name} ({ch.protocol_mode})
                  </option>
                ))}
              </SelectInput>
            </Field>
          ) : (
            <div className="text-xs text-slate-600 bg-slate-50 border border-slate-200 rounded-lg px-3 py-2">
              目标 Channel：
              <strong className="ml-1 text-slate-900">
                {channelsById.get(editingRoute.channel_id)?.name ?? editingRoute.channel_id}
              </strong>
            </div>
          )}

          <div className="grid grid-cols-2 gap-3">
            <Field label="Priority 梯队" htmlFor="route-priority" hint="0 最高，升序调度" required>
              <TextInput
                id="route-priority"
                type="number"
                min={0}
                value={rPriority}
                onChange={(e) => setRPriority(e.target.value)}
              />
            </Field>
            <Field label="Weight 权重" htmlFor="route-weight" hint="正整数 (> 0)" required>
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
            label="上游实际模型映射 (upstream_model)"
            htmlFor="route-upstream-model"
            hint="留空则沿用逻辑模型名"
          >
            <TextInput
              id="route-upstream-model"
              value={rUpstreamModel}
              onChange={(e) => setRUpstreamModel(e.target.value)}
              placeholder={activeModel?.name ?? "gpt-4o-mini"}
            />
          </Field>

          <SwitchToggle
            id="route-enabled"
            checked={rEnabled}
            onCheckedChange={setREnabled}
            label="启用该 Route"
          />

          {rFormError ? (
            <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700">
              {rFormError}
            </div>
          ) : null}
        </form>
      </SlideOver>

      {/* Channel SlideOver */}
      <SlideOver
        open={channelDrawerOpen}
        onOpenChange={setChannelDrawerOpen}
        title={editingChannel ? `编辑 Channel：${editingChannel.name}` : "新建 Channel"}
        description="上游 API Key 使用 AES-256-GCM 加密存库，绝不明文回传前端。"
        footer={
          <>
            <Button variant="secondary" size="sm" onClick={() => setChannelDrawerOpen(false)}>
              取消
            </Button>
            <Button
              type="submit"
              form="channel-form"
              variant="primary"
              size="sm"
              loading={channelMutation.isPending}
            >
              {editingChannel ? "保存 Channel" : "创建 Channel"}
            </Button>
          </>
        }
      >
        <form id="channel-form" onSubmit={handleChannelSubmit} className="space-y-4">
          <Field label="Channel 名称" htmlFor="channel-name" required>
            <TextInput
              id="channel-name"
              value={cName}
              onChange={(e) => setCName(e.target.value)}
              placeholder="例如：openai-primary"
            />
          </Field>

          <Field label="上游 Base URL" htmlFor="channel-base-url" hint="需包含协议头" required>
            <TextInput
              id="channel-base-url"
              value={cBaseUrl}
              onChange={(e) => setCBaseUrl(e.target.value)}
              placeholder="https://api.openai.com/v1"
            />
          </Field>

          <Field label="协议模式 (protocol_mode)" htmlFor="channel-protocol" required>
            <SelectInput
              id="channel-protocol"
              value={cProtocolMode}
              onChange={(e) => setCProtocolMode(e.target.value as ProtocolMode)}
            >
              <option value="dual">dual（同时原生支持 Chat & Responses）</option>
              <option value="chat_completions_only">
                chat_completions_only（支持 Responses 自动翻译）
              </option>
              <option value="responses_only">responses_only（仅原生 Responses）</option>
            </SelectInput>
            <p className="text-[11px] text-slate-500 mt-1 mb-0">
              {protocolDescriptions[cProtocolMode]}
            </p>
          </Field>

          <Field
            label={editingChannel ? "更新上游 API Key（留空保持不变）" : "上游 API Key"}
            htmlFor="channel-api-key"
            hint={editingChannel ? `当前: ${editingChannel.api_key_mask}` : undefined}
            required={!editingChannel}
          >
            <TextInput
              id="channel-api-key"
              type="password"
              autoComplete="new-password"
              value={cApiKey}
              onChange={(e) => setCApiKey(e.target.value)}
              placeholder={
                editingChannel
                  ? "留空表示保持原有 AES-256-GCM 密文不变"
                  : "sk-..."
              }
            />
          </Field>

          <SwitchToggle
            id="channel-enabled"
            checked={cEnabled}
            onCheckedChange={setCEnabled}
            label="启用该 Channel"
          />

          {willResetCircuitOnChannelEdit ? (
            <div className="rounded-lg border border-blue-200 bg-blue-50 px-3 py-2 text-xs text-blue-800">
              检测到连接地址、协议模式、密钥更新或重新启用操作，保存后将自动通过{" "}
              <code>gw:config:reload</code> 重置该 Channel 熔断器。
            </div>
          ) : null}

          {cFormError ? (
            <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700">
              {cFormError}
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
        title="确认删除该 Route？"
        description={
          deletingRoute
            ? `将移除 Model "${activeModel?.name ?? ""}" 与 Channel "${channelsById.get(deletingRoute.channel_id)?.name ?? ""}" 的路由绑定（历史 Ledger Entry 审计记录不受影响）。`
            : ""
        }
        confirmLabel="确认删除"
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
