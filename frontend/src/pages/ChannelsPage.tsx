import { useEffect, useMemo, useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, Plus, RotateCcw, Server } from "lucide-react";
import { Link, useSearchParams } from "react-router-dom";
import {
  createChannel,
  listChannels,
  listRoutes,
  resetChannelCircuit,
  updateChannel,
} from "../api/admin";
import { ApiClientError } from "../api/client";
import type { Channel } from "../api/types";
import { ChannelModelsImportPanel } from "../components/ChannelModelsImportPanel";
import { Badge, CircuitStateBadge } from "../components/ui/Badge";
import { Button } from "../components/ui/Button";
import { ActionNotice, EmptyState, ErrorBanner, SkeletonRows } from "../components/ui/Feedback";
import {
  Field,
  SearchInput,
  SegmentedControl,
  SwitchToggle,
  TextInput,
} from "../components/ui/FormFields";
import { SlideOver } from "../components/ui/SlideOver";
import { formatRelativeUntil } from "../lib/format";
import { useMediaQuery } from "../lib/useMediaQuery";

type ChannelStatusFilter = "all" | "healthy" | "tripped" | "disabled";
type ChannelDrawerStep = "form" | "import";
type SubmitNextMode = "close" | "import";

function formatErr(err: unknown, fallback: string): string {
  return err instanceof ApiClientError || err instanceof Error ? err.message : fallback;
}

export function ChannelsPage() {
  const queryClient = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();
  const isMobile = useMediaQuery("(max-width: 767px)");

  const [statusFilter, setStatusFilter] = useState<ChannelStatusFilter>("all");
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [drawerStep, setDrawerStep] = useState<ChannelDrawerStep>("form");
  const [wizardChannel, setWizardChannel] = useState<Channel | null>(null);
  const [wizardIsCreate, setWizardIsCreate] = useState(false);
  const [importSession, setImportSession] = useState(0);
  const [pendingSubmitMode, setPendingSubmitMode] = useState<SubmitNextMode | null>(null);
  const [editingChannel, setEditingChannel] = useState<Channel | null>(null);
  const [cName, setCName] = useState("");
  const [cBaseUrl, setCBaseUrl] = useState("https://api.openai.com/v1");
  const [cApiKey, setCApiKey] = useState("");
  const [cEnabled, setCEnabled] = useState(true);
  const [cFormError, setCFormError] = useState<string | null>(null);

  const [togglingId, setTogglingId] = useState<string | null>(null);
  const [resettingId, setResettingId] = useState<string | null>(null);
  const [actionMsg, setActionMsg] = useState<{
    tone: "ok" | "err";
    text: string;
    routeLinkChannelId?: string;
  } | null>(null);
  const [nowMs, setNowMs] = useState(() => Date.now());

  const searchQuery = searchParams.get("q") ?? "";
  const isNewParam = searchParams.get("new") === "1";
  const effectiveDrawerOpen = drawerOpen || isNewParam;

  const setSearchQuery = (nextVal: string) => {
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev);
      if (nextVal) next.set("q", nextVal);
      else next.delete("q");
      return next;
    }, { replace: true });
  };

  const handleDrawerOpenChange = (open: boolean) => {
    setDrawerOpen(open);
    if (!open) {
      setDrawerStep("form");
      setWizardChannel(null);
      setWizardIsCreate(false);
      setPendingSubmitMode(null);
      if (isNewParam) {
        setSearchParams((prev) => {
          const next = new URLSearchParams(prev);
          next.delete("new");
          return next;
        }, { replace: true });
      }
    }
  };

  const channelsQuery = useQuery({ queryKey: ["channels"], queryFn: listChannels });
  const routesQuery = useQuery({ queryKey: ["routes"], queryFn: () => listRoutes() });

  const channels = useMemo(() => channelsQuery.data ?? [], [channelsQuery.data]);
  const routes = useMemo(() => routesQuery.data ?? [], [routesQuery.data]);

  const routeCountByChannel = useMemo(() => {
    const map = new Map<string, number>();
    for (const rt of routes) {
      map.set(rt.channel_id, (map.get(rt.channel_id) ?? 0) + 1);
    }
    return map;
  }, [routes]);

  const hasOpenCircuit = useMemo(
    () => channels.some((c) => c.circuit_state === "open"),
    [channels],
  );

  useEffect(() => {
    if (!hasOpenCircuit) return;
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [hasOpenCircuit]);

  const invalidateAll = () => {
    void queryClient.invalidateQueries({ queryKey: ["channels"] });
    void queryClient.invalidateQueries({ queryKey: ["routes"] });
    void queryClient.invalidateQueries({ queryKey: ["dashboard"] });
  };

  const channelMutation = useMutation({
    mutationFn: async (nextMode: SubmitNextMode) => {
      const name = cName.trim();
      const baseUrl = cBaseUrl.trim();
      const apiKey = cApiKey.trim();
      if (!name) throw new Error("请输入渠道名称");
      if (!baseUrl) throw new Error("请输入接口地址");
      if (editingChannel) {
        const saved = await updateChannel(editingChannel.id, {
          name,
          base_url: baseUrl,
          api_key: apiKey || undefined,
          enabled: cEnabled,
        });
        return { saved, nextMode, wasEdit: true };
      }
      if (!apiKey) throw new Error("请填写上游接入密钥");
      const saved = await createChannel({
        name,
        base_url: baseUrl,
        api_key: apiKey,
        enabled: cEnabled,
      });
      return { saved, nextMode, wasEdit: false };
    },
    onMutate: (nextMode) => {
      setPendingSubmitMode(nextMode);
    },
    onSuccess: ({ saved, nextMode, wasEdit }) => {
      invalidateAll();
      if (nextMode === "import") {
        setDrawerOpen(true);
        if (isNewParam) {
          setSearchParams((prev) => {
            const next = new URLSearchParams(prev);
            next.delete("new");
            return next;
          }, { replace: true });
        }
        setEditingChannel(null);
        setWizardChannel(saved);
        setWizardIsCreate(!wasEdit);
        setImportSession((n) => n + 1);
        setDrawerStep("import");
        setActionMsg({
          tone: "ok",
          text: wasEdit ? `渠道 "${saved.name}" 已更新` : `渠道 "${saved.name}" 已创建`,
        });
        return;
      }
      handleDrawerOpenChange(false);
      setActionMsg({
        tone: "ok",
        text: wasEdit ? `渠道 "${saved.name}" 已更新` : `渠道 "${saved.name}" 已创建`,
      });
    },
    onError: (err) => {
      setCFormError(formatErr(err, "保存失败"));
    },
    onSettled: () => {
      setPendingSubmitMode(null);
    },
  });

  const toggleMutation = useMutation({
    mutationFn: (ch: Channel) => updateChannel(ch.id, { enabled: !ch.enabled }),
    onMutate: (ch) => {
      setTogglingId(ch.id);
      setActionMsg(null);
    },
    onSuccess: invalidateAll,
    onError: (err) => {
      setActionMsg({ tone: "err", text: formatErr(err, "切换渠道状态失败") });
    },
    onSettled: () => setTogglingId(null),
  });

  const resetMutation = useMutation({
    mutationFn: (ch: Channel) => resetChannelCircuit(ch.id),
    onMutate: (ch) => {
      setResettingId(ch.id);
      setActionMsg(null);
    },
    onSuccess: (updated) => {
      setActionMsg({ tone: "ok", text: `已重置渠道 "${updated.name}" 熔断状态` });
      invalidateAll();
    },
    onError: (err) => {
      setActionMsg({ tone: "err", text: formatErr(err, "重置熔断失败") });
    },
    onSettled: () => setResettingId(null),
  });

  const openCreate = () => {
    setEditingChannel(null);
    setWizardChannel(null);
    setWizardIsCreate(false);
    setDrawerStep("form");
    setCName("");
    setCBaseUrl("https://api.openai.com/v1");
    setCApiKey("");
    setCEnabled(true);
    setCFormError(null);
    setDrawerOpen(true);
  };

  const openEdit = (ch: Channel) => {
    setEditingChannel(ch);
    setWizardChannel(null);
    setWizardIsCreate(false);
    setDrawerStep("form");
    setCName(ch.name);
    setCBaseUrl(ch.base_url);
    setCApiKey("");
    setCEnabled(ch.enabled);
    setCFormError(null);
    setDrawerOpen(true);
  };

  const openImportForChannel = (ch: Channel) => {
    setEditingChannel(null);
    setWizardChannel(ch);
    setWizardIsCreate(false);
    setImportSession((n) => n + 1);
    setDrawerStep("import");
    setCFormError(null);
    setDrawerOpen(true);
  };

  const submitWithMode = (mode: SubmitNextMode) => {
    setCFormError(null);
    channelMutation.mutate(mode);
  };

  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    submitWithMode(editingChannel ? "close" : "import");
  };

  const isEditEndpointDirty =
    editingChannel !== null &&
    (cBaseUrl.trim() !== editingChannel.base_url || cApiKey.trim() !== "");

  const counts = useMemo(() => {
    let healthy = 0;
    let tripped = 0;
    let disabled = 0;
    for (const ch of channels) {
      if (!ch.enabled) disabled++;
      if (ch.circuit_state !== "closed") tripped++;
      if (ch.enabled && ch.circuit_state === "closed") healthy++;
    }
    return { all: channels.length, healthy, tripped, disabled };
  }, [channels]);

  const filteredChannels = useMemo(() => {
    const kw = searchQuery.trim().toLowerCase();
    return channels.filter((ch) => {
      if (statusFilter === "healthy" && (!ch.enabled || ch.circuit_state !== "closed")) return false;
      if (statusFilter === "tripped" && ch.circuit_state === "closed") return false;
      if (statusFilter === "disabled" && ch.enabled) return false;
      if (kw) {
        return (
          ch.name.toLowerCase().includes(kw) ||
          ch.base_url.toLowerCase().includes(kw) ||
          ch.api_key_mask.toLowerCase().includes(kw)
        );
      }
      return true;
    });
  }, [channels, statusFilter, searchQuery]);

  return (
    <div className="space-y-4">
      {channelsQuery.isError ? (
        <ErrorBanner
          title="渠道列表加载失败"
          message={formatErr(channelsQuery.error, "无法获取渠道列表")}
          onRetry={() => void channelsQuery.refetch()}
        />
      ) : null}

      {actionMsg ? (
        <ActionNotice
          tone={actionMsg.tone}
          text={actionMsg.text}
          action={
            actionMsg.routeLinkChannelId ? (
              <Link
                to={`/routing?channel_id=${encodeURIComponent(actionMsg.routeLinkChannelId)}`}
                className="underline underline-offset-2 hover:opacity-80"
              >
                前往模型路由查看 →
              </Link>
            ) : undefined
          }
        />
      ) : null}

      {/* Main Operations Sheet */}
      <section className="gw-stagger-in gw-surface rounded-[var(--radius-md)] overflow-hidden">
        <div className="px-4 py-3 border-b border-[var(--border-hairline)] flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2.5 flex-1 min-w-0">
            <SearchInput
              value={searchQuery}
              onChange={setSearchQuery}
              placeholder="搜索渠道名称或接口地址..."
              ariaLabel="搜索渠道"
              className="w-full sm:w-64"
            />
            <SegmentedControl
              ariaLabel="按状态筛选渠道"
              value={statusFilter}
              onChange={setStatusFilter}
              options={[
                { value: "all", label: "全部", count: counts.all },
                { value: "healthy", label: "正常", count: counts.healthy },
                { value: "tripped", label: "熔断", count: counts.tripped },
                { value: "disabled", label: "已停用", count: counts.disabled },
              ]}
            />
          </div>

          <Button
            variant="primary"
            size="sm"
            icon={<Plus className="h-3.5 w-3.5" />}
            onClick={openCreate}
          >
            新建渠道
          </Button>
        </div>

        {channelsQuery.isLoading ? (
          <div className="p-5">
            <SkeletonRows rows={4} />
          </div>
        ) : filteredChannels.length === 0 ? (
          <EmptyState
            icon={<Server className="h-6 w-6" />}
            title={channels.length === 0 ? "尚未添加上游渠道" : "没有匹配的渠道"}
            action={
              channels.length === 0 ? (
                <Button variant="primary" size="sm" onClick={openCreate}>
                  添加首个渠道
                </Button>
              ) : (
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => {
                    setSearchQuery("");
                    setStatusFilter("all");
                  }}
                >
                  清空筛选
                </Button>
              )
            }
          />
        ) : isMobile ? (
          <div className="divide-y divide-[var(--border-hairline)]">
            {filteredChannels.map((ch) => {
              const routeCount = routeCountByChannel.get(ch.id) ?? 0;
              return (
                <div key={ch.id} className="p-4 space-y-2.5">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="font-semibold text-[var(--text-primary)] truncate">
                        {ch.name}
                      </div>
                      <div className="text-xs font-mono text-[var(--text-muted)] truncate">
                        {ch.base_url}
                      </div>
                    </div>
                    <SwitchToggle
                      size="sm"
                      ariaLabel={`启用渠道 ${ch.name}`}
                      checked={ch.enabled}
                      disabled={togglingId === ch.id}
                      onCheckedChange={() => toggleMutation.mutate(ch)}
                    />
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5">
                    <CircuitStateBadge state={ch.circuit_state} />
                    <Link to={`/routing?channel_id=${encodeURIComponent(ch.id)}`}>
                      <Badge tone="neutral" className="tabular-nums hover:brightness-95 transition">
                        {routeCount} 条线路 →
                      </Badge>
                    </Link>
                    {ch.circuit_state === "open" ? (
                      <span className="text-xs font-mono text-[var(--status-err)]">
                        {formatRelativeUntil(ch.open_until, nowMs)}
                      </span>
                    ) : null}
                  </div>

                  <div className="flex items-center justify-between pt-1">
                    <span className="font-mono text-xs text-[var(--text-muted)]">
                      {ch.api_key_mask}
                    </span>
                    <div className="flex items-center gap-2">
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
                      <Button
                        variant="secondary"
                        size="sm"
                        icon={<Download className="h-3 w-3" />}
                        onClick={() => openImportForChannel(ch)}
                      >
                        导入模型
                      </Button>
                      <Button variant="secondary" size="sm" onClick={() => openEdit(ch)}>
                        编辑
                      </Button>
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left border-collapse text-sm">
              <thead>
                <tr className="border-b border-[var(--border-hairline)] bg-[var(--bg-well)]/70 text-xs text-[var(--text-muted)]">
                  <th className="py-2.5 px-4 font-semibold">渠道名称 / 接口地址</th>
                  <th className="py-2.5 px-4 font-semibold">接入密钥</th>
                  <th className="py-2.5 px-4 font-semibold">关联模型</th>
                  <th className="py-2.5 px-4 font-semibold">健康状态</th>
                  <th className="py-2.5 px-4 font-semibold">启用</th>
                  <th className="py-2.5 px-4 font-semibold text-right">操作</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--border-hairline)]">
                {filteredChannels.map((ch) => {
                  const routeCount = routeCountByChannel.get(ch.id) ?? 0;
                  return (
                    <tr
                      key={ch.id}
                      className="hover:bg-[var(--bg-surface-hover)] transition-colors duration-120"
                    >
                      <td className="py-3 px-4">
                        <div className="font-semibold text-[var(--text-primary)]">{ch.name}</div>
                        <div className="text-xs font-mono text-[var(--text-muted)] truncate max-w-xs">
                          {ch.base_url}
                        </div>
                      </td>
                      <td className="py-3 px-4 font-mono text-xs text-[var(--text-secondary)]">
                        {ch.api_key_mask}
                      </td>
                      <td className="py-3 px-4">
                        <Link
                          to={`/routing?channel_id=${encodeURIComponent(ch.id)}`}
                          className="inline-flex items-center"
                        >
                          <Badge tone="neutral" className="tabular-nums hover:brightness-95 transition">
                            {routeCount} 条线路 →
                          </Badge>
                        </Link>
                      </td>
                      <td className="py-3 px-4">
                        <div className="flex items-center gap-2">
                          <CircuitStateBadge state={ch.circuit_state} />
                          {ch.circuit_state === "open" ? (
                            <span className="text-xs font-mono text-[var(--status-err)] tabular-nums">
                              {formatRelativeUntil(ch.open_until, nowMs)}
                            </span>
                          ) : ch.consecutive_failures > 0 ? (
                            <span className="text-xs text-[var(--status-warn)] tabular-nums">
                              失败 {ch.consecutive_failures}
                            </span>
                          ) : null}
                        </div>
                      </td>
                      <td className="py-3 px-4">
                        <SwitchToggle
                          size="sm"
                          ariaLabel={`启用渠道 ${ch.name}`}
                          checked={ch.enabled}
                          disabled={togglingId === ch.id}
                          onCheckedChange={() => toggleMutation.mutate(ch)}
                        />
                      </td>
                      <td className="py-3 px-4 text-right whitespace-nowrap">
                        <div className="inline-flex items-center justify-end gap-2">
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
                          <Button
                            variant="secondary"
                            size="sm"
                            icon={<Download className="h-3 w-3" />}
                            onClick={() => openImportForChannel(ch)}
                          >
                            导入模型
                          </Button>
                          <Button variant="secondary" size="sm" onClick={() => openEdit(ch)}>
                            编辑
                          </Button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {/* Channel Create/Edit + Upstream Model Import SlideOver */}
      <SlideOver
        open={effectiveDrawerOpen}
        onOpenChange={handleDrawerOpenChange}
        widthClass={drawerStep === "import" ? "max-w-3xl" : "max-w-lg"}
        customBodyLayout={drawerStep === "import"}
        title={
          drawerStep === "import" && wizardChannel
            ? wizardIsCreate
              ? `新建渠道 · 导入上游模型：${wizardChannel.name}`
              : `从上游导入模型：${wizardChannel.name}`
            : editingChannel
              ? `编辑渠道：${editingChannel.name}`
              : "新建渠道"
        }
        description={
          drawerStep === "import"
            ? wizardIsCreate
              ? "步骤 2 / 2：从上游拉取可用模型，确认对外模型名与每条线路协议支持。"
              : "从上游 /v1/models 拉取可用模型，确认对外模型名与每条线路的协议支持后批量创建。"
            : editingChannel
              ? undefined
              : "步骤 1 / 2：配置上游接口地址与出站密钥，创建后可立即拉取上游支持的模型。"
        }
        footer={
          drawerStep === "import" ? undefined : editingChannel ? (
            <>
              <Button variant="secondary" size="sm" onClick={() => handleDrawerOpenChange(false)}>
                取消
              </Button>
              {isEditEndpointDirty ? (
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  icon={<Download className="h-3.5 w-3.5" />}
                  loading={channelMutation.isPending && pendingSubmitMode === "import"}
                  disabled={channelMutation.isPending && pendingSubmitMode !== "import"}
                  onClick={() => submitWithMode("import")}
                >
                  保存并导入模型
                </Button>
              ) : (
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  icon={<Download className="h-3.5 w-3.5" />}
                  disabled={channelMutation.isPending}
                  onClick={() => openImportForChannel(editingChannel)}
                >
                  导入模型
                </Button>
              )}
              <Button
                type="submit"
                form="channel-form"
                variant="primary"
                size="sm"
                loading={channelMutation.isPending && pendingSubmitMode === "close"}
                disabled={channelMutation.isPending && pendingSubmitMode !== "close"}
              >
                保存
              </Button>
            </>
          ) : (
            <>
              <Button variant="secondary" size="sm" onClick={() => handleDrawerOpenChange(false)}>
                取消
              </Button>
              <Button
                type="button"
                variant="secondary"
                size="sm"
                loading={channelMutation.isPending && pendingSubmitMode === "close"}
                disabled={channelMutation.isPending && pendingSubmitMode !== "close"}
                onClick={() => submitWithMode("close")}
              >
                仅创建渠道
              </Button>
              <Button
                type="submit"
                form="channel-form"
                variant="primary"
                size="sm"
                loading={channelMutation.isPending && pendingSubmitMode === "import"}
                disabled={channelMutation.isPending && pendingSubmitMode !== "import"}
              >
                创建并获取模型
              </Button>
            </>
          )
        }
      >
        {drawerStep === "import" && wizardChannel ? (
          <ChannelModelsImportPanel
            key={`${wizardChannel.id}-${importSession}`}
            channel={wizardChannel}
            isCreateWizard={wizardIsCreate}
            onCancelOrSkip={() => handleDrawerOpenChange(false)}
            onImported={(res) => {
              handleDrawerOpenChange(false);
              setActionMsg({
                tone: "ok",
                text: `渠道 "${wizardChannel.name}" 已导入 ${res.created_routes} 条线路（新建 ${res.created_models} 个模型，复用 ${res.reused_models} 个已有模型${res.skipped_routes > 0 ? `，跳过 ${res.skipped_routes} 条已绑定线路` : ""}）`,
                routeLinkChannelId: wizardChannel.id,
              });
            }}
          />
        ) : (
          <form id="channel-form" onSubmit={handleSubmit} className="space-y-4">
            <Field label="渠道名称" htmlFor="channel-name" required>
              <TextInput
                id="channel-name"
                value={cName}
                onChange={(e) => setCName(e.target.value)}
                placeholder="openai-east-01"
              />
            </Field>

            <Field label="接口地址 (Base URL)" htmlFor="channel-base-url" required>
              <TextInput
                id="channel-base-url"
                value={cBaseUrl}
                onChange={(e) => setCBaseUrl(e.target.value)}
                placeholder="https://api.openai.com/v1"
              />
            </Field>

            <Field
              label={editingChannel ? "上游接入密钥（留空保持不变）" : "上游接入密钥"}
              htmlFor="channel-api-key"
              hint={editingChannel ? editingChannel.api_key_mask : undefined}
              required={!editingChannel}
            >
              <TextInput
                id="channel-api-key"
                type="password"
                autoComplete="new-password"
                value={cApiKey}
                onChange={(e) => setCApiKey(e.target.value)}
                placeholder={editingChannel ? "留空维持原密钥" : "sk-..."}
              />
            </Field>

            <div className="pt-1">
              <SwitchToggle
                id="channel-enabled"
                checked={cEnabled}
                onCheckedChange={setCEnabled}
                label="启用该渠道"
              />
            </div>

            {cFormError ? (
              <div
                role="alert"
                className="gw-notice-in rounded-[var(--radius-sm)] border border-[var(--status-err-border)] bg-[var(--status-err-bg)] px-3 py-2 text-xs text-[var(--status-err)]"
              >
                {cFormError}
              </div>
            ) : null}
          </form>
        )}
      </SlideOver>
    </div>
  );
}

export default ChannelsPage;
