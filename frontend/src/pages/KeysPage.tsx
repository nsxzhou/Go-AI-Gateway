import { useMemo, useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { KeyRound, Plus, ShieldAlert, Terminal } from "lucide-react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import {
  createVirtualKey,
  listModels,
  listTenants,
  listVirtualKeys,
  revokeVirtualKey,
  updateVirtualKey,
} from "../api/admin";
import { ApiClientError } from "../api/client";
import type { CreatedVirtualKey, VirtualKey, VirtualKeyStatus } from "../api/types";
import { Badge } from "../components/ui/Badge";
import { Button } from "../components/ui/Button";
import {
  ActionNotice,
  CopyButton,
  EmptyState,
  ErrorBanner,
  SkeletonRows,
} from "../components/ui/Feedback";
import {
  Field,
  SearchInput,
  SegmentedControl,
  SelectInput,
  SwitchToggle,
  TextInput,
} from "../components/ui/FormFields";
import { ConfirmDialog, Modal } from "../components/ui/Modal";
import { SlideOver } from "../components/ui/SlideOver";
import { formatDateTime, formatNumber } from "../lib/format";
import { upsertPlaygroundKey } from "../lib/playgroundSession";
import { useMediaQuery } from "../lib/useMediaQuery";

type KeyFilter = "all" | "active" | "disabled" | "revoked";

function toDateTimeLocalValue(iso: string | null): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function formatErr(err: unknown, fallback: string): string {
  return err instanceof ApiClientError || err instanceof Error ? err.message : fallback;
}

export function KeysPage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const isMobile = useMediaQuery("(max-width: 767px)");

  const searchQuery = searchParams.get("q") ?? "";
  const tenantFilter = searchParams.get("tenant_id") ?? "";
  const setSearchQuery = (nextVal: string) => {
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev);
      if (nextVal) next.set("q", nextVal);
      else next.delete("q");
      return next;
    }, { replace: true });
  };
  const setTenantFilter = (nextVal: string) => {
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev);
      if (nextVal) next.set("tenant_id", nextVal);
      else next.delete("tenant_id");
      return next;
    }, { replace: true });
  };
  const rawStatus = searchParams.get("status");
  const statusFilter: KeyFilter =
    rawStatus === "active" || rawStatus === "disabled" || rawStatus === "revoked"
      ? rawStatus
      : "all";
  const setStatusFilter = (nextStatus: KeyFilter) => {
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev);
      if (nextStatus === "all") next.delete("status");
      else next.set("status", nextStatus);
      return next;
    }, { replace: true });
  };
  const isNewParam = searchParams.get("new") === "1";
  const [togglingId, setTogglingId] = useState<string | null>(null);
  const [actionMsg, setActionMsg] = useState<{ tone: "ok" | "err"; text: string } | null>(null);

  // SlideOver state
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [editingVK, setEditingVK] = useState<VirtualKey | null>(null);
  const [vkTenantId, setVkTenantId] = useState("");
  const [vkName, setVkName] = useState("");
  const [vkAllowAll, setVkAllowAll] = useState(true);
  const [vkModelFilter, setVkModelFilter] = useState("");
  const [vkSelectedModels, setVkSelectedModels] = useState<string[]>([]);
  const [vkCustomModels, setVkCustomModels] = useState("");
  const [vkRpmLimit, setVkRpmLimit] = useState("0");
  const [vkNeverExpires, setVkNeverExpires] = useState(true);
  const [vkExpiresAt, setVkExpiresAt] = useState("");
  const [vkStatus, setVkStatus] = useState<Exclude<VirtualKeyStatus, "revoked">>("active");
  const [vkFormError, setVkFormError] = useState<string | null>(null);

  // One-time secret reveal & revoke confirm
  const [revealedKey, setRevealedKey] = useState<CreatedVirtualKey | null>(null);
  const [secretCopied, setSecretCopied] = useState(false);
  const [revokingTarget, setRevokingTarget] = useState<VirtualKey | null>(null);
  const [revokeError, setRevokeError] = useState<string | null>(null);

  const tenantsQuery = useQuery({ queryKey: ["tenants"], queryFn: listTenants });
  const modelsQuery = useQuery({ queryKey: ["models"], queryFn: listModels });
  const keysQuery = useQuery({
    queryKey: ["virtual-keys", "all"],
    queryFn: () => listVirtualKeys(),
  });

  const tenants = useMemo(() => tenantsQuery.data ?? [], [tenantsQuery.data]);
  const availableModels = useMemo(() => modelsQuery.data ?? [], [modelsQuery.data]);
  const allKeys = useMemo(() => keysQuery.data ?? [], [keysQuery.data]);

  const tenantsById = useMemo(
    () => new Map(tenants.map((t) => [t.id, t])),
    [tenants],
  );

  const invalidateKeys = () => {
    void queryClient.invalidateQueries({ queryKey: ["virtual-keys"] });
  };

  const vkMutation = useMutation({
    mutationFn: async () => {
      const trimmedName = vkName.trim();
      if (!trimmedName) throw new Error("请输入密钥名称");

      const rpm = Number(vkRpmLimit);
      if (!Number.isInteger(rpm) || rpm < 0) {
        throw new Error("RPM 限流必须为非负整数（0 表示不限）");
      }

      let expiresAt: string | null = null;
      if (!vkNeverExpires) {
        if (!vkExpiresAt) throw new Error("请选择过期时间或开启永不过期");
        const parsed = new Date(vkExpiresAt);
        if (Number.isNaN(parsed.getTime())) throw new Error("过期时间格式无效");
        expiresAt = parsed.toISOString();
      }

      const customList = vkCustomModels
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean);
      const allowedModels = vkAllowAll
        ? ["*"]
        : Array.from(new Set([...vkSelectedModels, ...customList]));

      if (editingVK) {
        const updated = await updateVirtualKey(editingVK.id, {
          name: trimmedName,
          allowed_models: allowedModels,
          rpm_limit: rpm,
          status: vkStatus,
          expires_at: expiresAt,
        });
        return { kind: "updated" as const, data: updated };
      }

      const resolvedTenantId = vkTenantId || tenantFilter || tenants[0]?.id || "";
      if (!resolvedTenantId) throw new Error("请选择归属租户");
      const created = await createVirtualKey({
        tenant_id: resolvedTenantId,
        name: trimmedName,
        allowed_models: allowedModels,
        rpm_limit: rpm,
        status: vkStatus,
        expires_at: expiresAt,
      });
      return { kind: "created" as const, data: created };
    },
    onSuccess: (res) => {
      handleDrawerOpenChange(false);
      invalidateKeys();
      if (res.kind === "created") {
        setSecretCopied(false);
        setRevealedKey(res.data);
      } else {
        setActionMsg({ tone: "ok", text: `密钥 "${res.data.name}" 已更新` });
      }
    },
    onError: (err) => {
      setVkFormError(formatErr(err, "保存失败"));
    },
  });

  const toggleMutation = useMutation({
    mutationFn: (vk: VirtualKey) =>
      updateVirtualKey(vk.id, { status: vk.status === "active" ? "disabled" : "active" }),
    onMutate: (vk) => {
      setTogglingId(vk.id);
      setActionMsg(null);
    },
    onSuccess: invalidateKeys,
    onError: (err) => {
      setActionMsg({ tone: "err", text: formatErr(err, "切换密钥状态失败") });
    },
    onSettled: () => setTogglingId(null),
  });

  const revokeMutation = useMutation({
    mutationFn: (id: string) => revokeVirtualKey(id),
    onMutate: () => setRevokeError(null),
    onSuccess: (revoked) => {
      setRevokeError(null);
      setRevokingTarget(null);
      setActionMsg({ tone: "ok", text: `密钥 "${revoked.name}" 已吊销` });
      invalidateKeys();
    },
    onError: (err) => {
      setRevokeError(formatErr(err, "吊销失败"));
    },
  });

  const effectiveDrawerOpen = drawerOpen || (isNewParam && !editingVK && tenants.length > 0);

  const handleDrawerOpenChange = (open: boolean) => {
    setDrawerOpen(open);
    if (!open && isNewParam) {
      setSearchParams((prev) => {
        const next = new URLSearchParams(prev);
        next.delete("new");
        return next;
      }, { replace: true });
    }
  };

  const openCreate = () => {
    setEditingVK(null);
    setVkTenantId(tenantFilter || tenants[0]?.id || "");
    setVkName("");
    setVkAllowAll(true);
    setVkModelFilter("");
    setVkSelectedModels([]);
    setVkCustomModels("");
    setVkRpmLimit("0");
    setVkNeverExpires(true);
    setVkExpiresAt("");
    setVkStatus("active");
    setVkFormError(null);
    setDrawerOpen(true);
  };

  const openEdit = (vk: VirtualKey) => {
    setEditingVK(vk);
    setVkTenantId(vk.tenant_id);
    setVkName(vk.name);
    setVkAllowAll(vk.allowed_models.includes("*"));
    setVkModelFilter("");
    const known = new Set(availableModels.map((m) => m.name));
    setVkSelectedModels(vk.allowed_models.filter((m) => m !== "*" && known.has(m)));
    setVkCustomModels(vk.allowed_models.filter((m) => m !== "*" && !known.has(m)).join(", "));
    setVkRpmLimit(String(vk.rpm_limit));
    setVkNeverExpires(vk.expires_at === null);
    setVkExpiresAt(toDateTimeLocalValue(vk.expires_at));
    setVkStatus(vk.status === "disabled" ? "disabled" : "active");
    setVkFormError(null);
    setDrawerOpen(true);
  };

  const toggleModelSelection = (modelName: string) => {
    setVkSelectedModels((prev) =>
      prev.includes(modelName) ? prev.filter((x) => x !== modelName) : [...prev, modelName],
    );
  };

  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    setVkFormError(null);
    vkMutation.mutate();
  };

  const counts = useMemo(() => {
    let active = 0;
    let disabled = 0;
    let revoked = 0;
    const base = tenantFilter ? allKeys.filter((k) => k.tenant_id === tenantFilter) : allKeys;
    for (const k of base) {
      if (k.status === "active") active++;
      else if (k.status === "disabled") disabled++;
      else revoked++;
    }
    return { all: base.length, active, disabled, revoked };
  }, [allKeys, tenantFilter]);

  const filteredKeys = useMemo(() => {
    const kw = searchQuery.trim().toLowerCase();
    return allKeys.filter((vk) => {
      if (tenantFilter && vk.tenant_id !== tenantFilter) return false;
      if (statusFilter !== "all" && vk.status !== statusFilter) return false;
      if (kw) {
        const tenantName = tenantsById.get(vk.tenant_id)?.name ?? "";
        return (
          vk.name.toLowerCase().includes(kw) ||
          vk.key_prefix.toLowerCase().includes(kw) ||
          tenantName.toLowerCase().includes(kw) ||
          vk.allowed_models.some((m) => m.toLowerCase().includes(kw))
        );
      }
      return true;
    });
  }, [allKeys, tenantFilter, statusFilter, searchQuery, tenantsById]);

  const filteredDrawerModels = useMemo(() => {
    const kw = vkModelFilter.trim().toLowerCase();
    if (!kw) return availableModels;
    return availableModels.filter((m) => m.name.toLowerCase().includes(kw));
  }, [availableModels, vkModelFilter]);

  return (
    <div className="space-y-4">
      {keysQuery.isError ? (
        <ErrorBanner
          title="访问密钥列表加载失败"
          message={formatErr(keysQuery.error, "无法读取密钥列表")}
          onRetry={() => void keysQuery.refetch()}
        />
      ) : null}

      {actionMsg ? <ActionNotice tone={actionMsg.tone} text={actionMsg.text} /> : null}

      <section className="gw-stagger-in gw-surface rounded-[var(--radius-md)] overflow-hidden">
        <div className="px-4 py-3 border-b border-[var(--border-hairline)] flex flex-col sm:flex-row sm:flex-wrap sm:items-center sm:justify-between gap-2.5">
          <div className="flex flex-wrap items-center gap-2.5 flex-1 min-w-0">
            <SearchInput
              value={searchQuery}
              onChange={setSearchQuery}
              placeholder="搜索密钥名称、前缀或模型..."
              ariaLabel="搜索访问密钥"
              className="w-full sm:w-60"
            />
            <SelectInput
              aria-label="按租户筛选"
              value={tenantFilter}
              onChange={(e) => setTenantFilter(e.target.value)}
              className="w-full sm:w-40 text-xs"
            >
              <option value="">全部租户</option>
              {tenants.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
            </SelectInput>
            <SegmentedControl
              ariaLabel="按状态筛选密钥"
              value={statusFilter}
              onChange={setStatusFilter}
              className="max-w-full overflow-x-auto"
              options={[
                { value: "all", label: "全部", count: counts.all },
                { value: "active", label: "启用", count: counts.active },
                { value: "disabled", label: "停用", count: counts.disabled },
                { value: "revoked", label: "已吊销", count: counts.revoked },
              ]}
            />
          </div>

          <Button
            variant="primary"
            size="md"
            disabled={tenants.length === 0}
            icon={<Plus className="h-3.5 w-3.5" />}
            onClick={openCreate}
            className="w-full sm:w-auto shrink-0"
          >
            新建密钥
          </Button>
        </div>

        {keysQuery.isLoading ? (
          <div className="p-5">
            <SkeletonRows rows={5} />
          </div>
        ) : filteredKeys.length === 0 ? (
          <EmptyState
            icon={<KeyRound className="h-6 w-6" />}
            title={allKeys.length === 0 ? "尚未创建访问密钥" : "没有匹配的访问密钥"}
            action={
              tenants.length === 0 ? (
                <Button variant="primary" size="sm" onClick={() => navigate("/tenants")}>
                  先创建租户
                </Button>
              ) : allKeys.length === 0 ? (
                <Button variant="primary" size="sm" onClick={openCreate}>
                  创建首个密钥
                </Button>
              ) : (
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => {
                    setSearchQuery("");
                    setTenantFilter("");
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
            {filteredKeys.map((vk) => {
              const isRevoked = vk.status === "revoked";
              const tenant = tenantsById.get(vk.tenant_id);
              return (
                <div key={vk.id} className="p-4 space-y-2.5">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="font-semibold text-[var(--text-primary)] truncate">
                        {vk.name}
                      </div>
                      <div className="text-xs font-mono text-[var(--text-muted)]">
                        {vk.key_prefix}•••
                      </div>
                    </div>
                    {isRevoked ? (
                      <Badge tone="danger" dot>
                        已吊销
                      </Badge>
                    ) : (
                      <SwitchToggle
                        size="sm"
                        ariaLabel={`启用密钥 ${vk.name}`}
                        checked={vk.status === "active"}
                        disabled={togglingId === vk.id}
                        onCheckedChange={() => toggleMutation.mutate(vk)}
                      />
                    )}
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5">
                    <button
                      type="button"
                      onClick={() => setTenantFilter(vk.tenant_id)}
                      className="text-xs font-medium text-[var(--accent-brand-text)] hover:underline cursor-pointer"
                    >
                      {tenant?.name ?? vk.tenant_id.slice(0, 8)}
                    </button>
                    {vk.allowed_models.length === 0 ? (
                      <Badge tone="warning">未授权模型</Badge>
                    ) : (
                      vk.allowed_models.map((m) => (
                        <Badge key={m} tone={m === "*" ? "info" : "neutral"} className="font-mono">
                          {m}
                        </Badge>
                      ))
                    )}
                  </div>

                  <div className="flex items-center justify-between pt-1 text-xs text-[var(--text-muted)]">
                    <span className="tabular-nums font-mono">
                      RPM {vk.rpm_limit === 0 ? "不限" : `${formatNumber(vk.rpm_limit)}/m`} ·{" "}
                      {vk.expires_at ? formatDateTime(vk.expires_at) : "永不过期"}
                    </span>
                    <div className="flex items-center gap-1.5 shrink-0">
                      <Link
                        to={`/ledger?virtual_key_id=${encodeURIComponent(vk.id)}`}
                        className="text-xs font-medium text-[var(--accent-brand-text)] hover:underline mr-1"
                      >
                        查日志 →
                      </Link>
                      <Button
                        variant="secondary"
                        size="sm"
                        disabled={isRevoked}
                        onClick={() => openEdit(vk)}
                      >
                        编辑
                      </Button>
                      <Button
                        variant={isRevoked ? "ghost" : "ghost-danger"}
                        size="sm"
                        disabled={isRevoked}
                        onClick={() => {
                          setRevokeError(null);
                          setRevokingTarget(vk);
                        }}
                      >
                        {isRevoked ? "已吊销" : "吊销"}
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
                <tr className="border-b border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] text-[11px] font-medium text-[var(--text-muted)]">
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">密钥名称</th>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">所属租户</th>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">可用模型</th>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">RPM</th>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">过期时间</th>
                  <th className="py-2.5 px-4 font-medium whitespace-nowrap">启用</th>
                  <th className="py-2.5 px-4 font-medium text-right whitespace-nowrap">操作</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--border-hairline)]">
                {filteredKeys.map((vk) => {
                  const isRevoked = vk.status === "revoked";
                  const tenant = tenantsById.get(vk.tenant_id);
                  return (
                    <tr
                      key={vk.id}
                      className="hover:bg-[var(--bg-surface-hover)] transition-colors duration-120"
                    >
                      <td className="py-3 px-4">
                        <div className="font-semibold text-[var(--text-primary)]">{vk.name}</div>
                        <div className="text-xs font-mono text-[var(--text-muted)]">
                          {vk.key_prefix}•••
                        </div>
                      </td>
                      <td className="py-3 px-4">
                        <button
                          type="button"
                          onClick={() => setTenantFilter(vk.tenant_id)}
                          className="text-xs font-medium text-[var(--accent-brand-text)] hover:underline text-left cursor-pointer"
                        >
                          {tenant?.name ?? vk.tenant_id.slice(0, 8)}
                        </button>
                      </td>
                      <td className="py-3 px-4">
                        {vk.allowed_models.length === 0 ? (
                          <Badge tone="warning">未授权模型</Badge>
                        ) : (
                          <div className="flex flex-wrap gap-1 max-w-xs">
                            {vk.allowed_models.map((m) => (
                              <Badge
                                key={m}
                                tone={m === "*" ? "info" : "neutral"}
                                className="font-mono"
                              >
                                {m}
                              </Badge>
                            ))}
                          </div>
                        )}
                      </td>
                      <td className="py-3 px-4 tabular-nums font-mono text-xs text-[var(--text-secondary)]">
                        {vk.rpm_limit === 0 ? "不限" : `${formatNumber(vk.rpm_limit)}/m`}
                      </td>
                      <td className="py-3 px-4 tabular-nums text-xs text-[var(--text-secondary)] whitespace-nowrap">
                        {vk.expires_at ? formatDateTime(vk.expires_at) : "永不过期"}
                      </td>
                      <td className="py-3 px-4">
                        {isRevoked ? (
                          <Badge tone="danger" dot>
                            已吊销
                          </Badge>
                        ) : (
                          <SwitchToggle
                            size="sm"
                            ariaLabel={`启用密钥 ${vk.name}`}
                            checked={vk.status === "active"}
                            disabled={togglingId === vk.id}
                            onCheckedChange={() => toggleMutation.mutate(vk)}
                          />
                        )}
                      </td>
                      <td className="py-3 px-4 text-right whitespace-nowrap space-x-2">
                        <Link
                          to={`/ledger?virtual_key_id=${encodeURIComponent(vk.id)}`}
                          className="inline-block text-xs font-medium text-[var(--accent-brand-text)] hover:underline mr-1"
                        >
                          查日志 →
                        </Link>
                        <Button
                          variant="secondary"
                          size="sm"
                          disabled={isRevoked}
                          onClick={() => openEdit(vk)}
                        >
                          编辑
                        </Button>
                        <Button
                          variant={isRevoked ? "ghost" : "ghost-danger"}
                          size="sm"
                          disabled={isRevoked}
                          onClick={() => {
                            setRevokeError(null);
                            setRevokingTarget(vk);
                          }}
                        >
                          {isRevoked ? "已吊销" : "吊销"}
                        </Button>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {/* Issue / Edit SlideOver */}
      <SlideOver
        open={effectiveDrawerOpen}
        onOpenChange={handleDrawerOpenChange}
        title={editingVK ? `编辑访问密钥：${editingVK.name}` : "创建访问密钥"}
        footer={
          <>
            <Button
              variant="secondary"
              size="sm"
              onClick={() => handleDrawerOpenChange(false)}
              disabled={vkMutation.isPending}
            >
              取消
            </Button>
            <Button
              type="submit"
              form="vk-form"
              variant="primary"
              size="sm"
              loading={vkMutation.isPending}
            >
              {editingVK ? "保存修改" : "确认创建"}
            </Button>
          </>
        }
      >
        <form id="vk-form" onSubmit={handleSubmit} className="space-y-4">
          {!editingVK ? (
            <Field label="所属租户" htmlFor="vk-tenant" required>
              <SelectInput
                id="vk-tenant"
                value={vkTenantId || tenantFilter || tenants[0]?.id || ""}
                onChange={(e) => setVkTenantId(e.target.value)}
              >
                {tenants.map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.name}
                  </option>
                ))}
              </SelectInput>
            </Field>
          ) : (
            <div className="text-xs text-[var(--text-secondary)] rounded-[var(--radius-sm)] border border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] px-3 py-2.5">
              所属租户：
              <strong className="ml-1 text-[var(--text-primary)]">
                {tenantsById.get(editingVK.tenant_id)?.name ?? editingVK.tenant_id}
              </strong>
            </div>
          )}

          <Field label="密钥名称" htmlFor="vk-name" required>
            <TextInput
              id="vk-name"
              value={vkName}
              onChange={(e) => setVkName(e.target.value)}
              placeholder="dev-gateway-key"
            />
          </Field>

          <div className="rounded-[var(--radius-sm)] border border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] p-3.5 space-y-3">
            <SwitchToggle
              id="vk-allow-all"
              checked={vkAllowAll}
              onCheckedChange={setVkAllowAll}
              label="允许全部模型 (*)"
            />

            {!vkAllowAll ? (
              <div className="space-y-2.5 pt-1">
                {availableModels.length > 0 ? (
                  <>
                    <SearchInput
                      value={vkModelFilter}
                      onChange={setVkModelFilter}
                      placeholder="过滤可用模型..."
                      ariaLabel="过滤可用模型"
                    />
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-1.5 max-h-40 overflow-y-auto">
                      {filteredDrawerModels.map((m) => {
                        const checked = vkSelectedModels.includes(m.name);
                        return (
                          <label
                            key={m.id}
                            className={`flex items-center gap-2 px-2.5 py-1.5 rounded-[var(--radius-xs)] text-xs cursor-pointer transition-[background-color,box-shadow,color] duration-120 ${
                              checked
                                ? "bg-[var(--accent-brand-soft)] ring-1 ring-inset ring-[var(--accent-brand)] text-[var(--accent-brand-text)]"
                                : "bg-[var(--bg-surface)] shadow-[var(--shadow-control)] text-[var(--text-primary)]"
                            }`}
                          >
                            <input
                              type="checkbox"
                              checked={checked}
                              onChange={() => toggleModelSelection(m.name)}
                            />
                            <span className="font-mono truncate">{m.name}</span>
                          </label>
                        );
                      })}
                    </div>
                  </>
                ) : null}

                <Field label="附加模型名（逗号分隔）" htmlFor="vk-custom-models">
                  <TextInput
                    id="vk-custom-models"
                    value={vkCustomModels}
                    onChange={(e) => setVkCustomModels(e.target.value)}
                    placeholder="gpt-4o-mini, gpt-4.1"
                  />
                </Field>
              </div>
            ) : null}
          </div>

          <Field label="RPM 速率上限 (请求 / 分钟)" htmlFor="vk-rpm" hint="0 表示不限">
            <TextInput
              id="vk-rpm"
              type="number"
              min={0}
              value={vkRpmLimit}
              onChange={(e) => setVkRpmLimit(e.target.value)}
            />
          </Field>

          <div className="rounded-[var(--radius-sm)] border border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] p-3.5 space-y-3">
            <SwitchToggle
              id="vk-never-expires"
              checked={vkNeverExpires}
              onCheckedChange={setVkNeverExpires}
              label="永不过期"
            />
            {!vkNeverExpires ? (
              <Field label="过期时间" htmlFor="vk-expires-at" required>
                <TextInput
                  id="vk-expires-at"
                  type="datetime-local"
                  value={vkExpiresAt}
                  onChange={(e) => setVkExpiresAt(e.target.value)}
                />
              </Field>
            ) : null}
          </div>

          <Field label="状态" htmlFor="vk-status">
            <SelectInput
              id="vk-status"
              value={vkStatus}
              onChange={(e) => setVkStatus(e.target.value as Exclude<VirtualKeyStatus, "revoked">)}
            >
              <option value="active">启用</option>
              <option value="disabled">停用</option>
            </SelectInput>
          </Field>

          {vkFormError ? (
            <div
              role="alert"
              className="gw-notice-in rounded-[var(--radius-sm)] border border-[var(--status-err-border)] bg-[var(--status-err-bg)] px-3 py-2 text-xs text-[var(--status-err)]"
            >
              {vkFormError}
            </div>
          ) : null}
        </form>
      </SlideOver>

      {/* One-Time Plaintext Secret Reveal Modal */}
      <Modal
        open={revealedKey !== null}
        onOpenChange={(open) => {
          if (!open) setRevealedKey(null);
        }}
        preventOutsideClose
        maxWidthClass="max-w-lg"
        title="访问密钥已创建"
        footer={
          <div className="w-full flex items-center justify-between gap-2">
            <Button
              variant="secondary"
              size="sm"
              icon={<Terminal className="h-3.5 w-3.5" />}
              onClick={() => {
                if (!revealedKey) return;
                upsertPlaygroundKey({
                  label: revealedKey.name,
                  keyPrefix: revealedKey.key_prefix,
                  secretKey: revealedKey.secret_key,
                });
                setRevealedKey(null);
                navigate("/playground");
              }}
            >
              前往测试
            </Button>
            <Button variant="primary" size="sm" onClick={() => setRevealedKey(null)}>
              {secretCopied ? "我已保存，关闭" : "关闭"}
            </Button>
          </div>
        }
      >
        {revealedKey ? (
          <div className="space-y-3">
            <div className="flex items-start gap-2.5 rounded-[var(--radius-sm)] border border-[var(--status-warn-border)] bg-[var(--status-warn-bg)] px-3.5 py-2.5 text-xs leading-relaxed text-[var(--status-warn)]">
              <ShieldAlert className="h-4 w-4 shrink-0 mt-0.5" />
              <span>完整明文仅在此时展示一次，关闭窗口后无法再次查看，请立即复制保存。</span>
            </div>

            <div className="flex items-center justify-between gap-2 rounded-[var(--radius-sm)] bg-[var(--bg-code-block)] border border-[var(--border-subtle)] shadow-[var(--shadow-inset-well)] px-3.5 py-2.5 text-[#e5e7eb]">
              <code className="text-xs break-all select-all">{revealedKey.secret_key}</code>
              <CopyButton
                value={revealedKey.secret_key}
                label="复制"
                onCopied={() => setSecretCopied(true)}
              />
            </div>

            <div className="text-xs text-[var(--text-secondary)]">
              名称：<strong className="text-[var(--text-primary)]">{revealedKey.name}</strong> ·
              前缀：<code className="font-mono">{revealedKey.key_prefix}</code>
            </div>
          </div>
        ) : null}
      </Modal>

      {/* Irreversible Soft-Revoke Confirm */}
      <ConfirmDialog
        open={revokingTarget !== null}
        onOpenChange={(open) => {
          if (!open) {
            setRevokeError(null);
            setRevokingTarget(null);
          }
        }}
        title="确认吊销访问密钥？"
        description={
          revokingTarget
            ? `吊销后 "${revokingTarget.name}" (${revokingTarget.key_prefix}•••) 将永久失效且无法恢复，历史调用日志将保留。`
            : ""
        }
        confirmLabel="确认吊销"
        variant="danger"
        loading={revokeMutation.isPending}
        error={revokeError}
        onConfirm={() => {
          if (revokingTarget) revokeMutation.mutate(revokingTarget.id);
        }}
      />
    </div>
  );
}

export default KeysPage;
