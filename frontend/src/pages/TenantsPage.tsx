import { useMemo, useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { KeyRound, Plus, ShieldAlert, Terminal, Users } from "lucide-react";
import { useNavigate } from "react-router-dom";
import {
  createTenant,
  createVirtualKey,
  listModels,
  listTenants,
  listVirtualKeys,
  revokeVirtualKey,
  updateTenant,
  updateVirtualKey,
} from "../api/admin";
import { ApiClientError } from "../api/client";
import type {
  CreatedVirtualKey,
  Tenant,
  TenantStatus,
  VirtualKey,
  VirtualKeyStatus,
} from "../api/types";
import { Badge, TenantStatusBadge, VirtualKeyStatusBadge } from "../components/ui/Badge";
import { Button } from "../components/ui/Button";
import { CopyButton, EmptyState, ErrorBanner, SkeletonRows } from "../components/ui/Feedback";
import { Field, SelectInput, SwitchToggle, TextInput } from "../components/ui/FormFields";
import { ConfirmDialog, Modal } from "../components/ui/Modal";
import { SlideOver } from "../components/ui/SlideOver";
import { formatDateTime, formatNumber } from "../lib/format";
import { saveSessionPlaygroundKey } from "../lib/playgroundSession";

function toDateTimeLocalValue(iso: string | null): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function TenantsPage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();

  const [selectedTenantId, setSelectedTenantId] = useState<string | null>(null);

  // Tenant drawer state
  const [tenantDrawerOpen, setTenantDrawerOpen] = useState(false);
  const [editingTenant, setEditingTenant] = useState<Tenant | null>(null);
  const [tName, setTName] = useState("");
  const [tUnlimited, setTUnlimited] = useState(true);
  const [tTotalQuota, setTTotalQuota] = useState("1000000");
  const [tTpmLimit, setTTpmLimit] = useState("100000");
  const [tMaxSingle, setTMaxSingle] = useState("8192");
  const [tStatus, setTStatus] = useState<TenantStatus>("active");
  const [tFormError, setTFormError] = useState<string | null>(null);

  // Virtual Key drawer state
  const [vkDrawerOpen, setVkDrawerOpen] = useState(false);
  const [editingVK, setEditingVK] = useState<VirtualKey | null>(null);
  const [vkName, setVkName] = useState("");
  const [vkAllowAll, setVkAllowAll] = useState(true);
  const [vkSelectedModels, setVkSelectedModels] = useState<string[]>([]);
  const [vkCustomModels, setVkCustomModels] = useState("");
  const [vkRpmLimit, setVkRpmLimit] = useState("0");
  const [vkNeverExpires, setVkNeverExpires] = useState(true);
  const [vkExpiresAt, setVkExpiresAt] = useState("");
  const [vkStatus, setVkStatus] = useState<Exclude<VirtualKeyStatus, "revoked">>("active");
  const [vkFormError, setVkFormError] = useState<string | null>(null);

  // One-time secret key reveal & revoke confirm
  const [revealedKey, setRevealedKey] = useState<CreatedVirtualKey | null>(null);
  const [secretCopied, setSecretCopied] = useState(false);
  const [revokingTarget, setRevokingTarget] = useState<VirtualKey | null>(null);
  const [revokeError, setRevokeError] = useState<string | null>(null);

  const tenantsQuery = useQuery({
    queryKey: ["tenants"],
    queryFn: listTenants,
  });

  const modelsQuery = useQuery({
    queryKey: ["models"],
    queryFn: listModels,
  });

  const tenants = useMemo(() => tenantsQuery.data ?? [], [tenantsQuery.data]);

  const activeTenant = useMemo(() => {
    if (tenants.length === 0) return null;
    if (selectedTenantId) {
      const found = tenants.find((t) => t.id === selectedTenantId);
      if (found) return found;
    }
    return tenants[0];
  }, [tenants, selectedTenantId]);

  const vkeysQuery = useQuery({
    queryKey: ["virtual-keys", activeTenant?.id ?? "none"],
    queryFn: () => listVirtualKeys(activeTenant?.id),
    enabled: Boolean(activeTenant?.id),
  });

  const tenantMutation = useMutation({
    mutationFn: async () => {
      const trimmedName = tName.trim();
      if (!trimmedName) {
        throw new Error("请输入 Tenant 名称");
      }
      const totalQuota = tUnlimited ? null : Number(tTotalQuota);
      if (!tUnlimited && (!Number.isInteger(totalQuota) || (totalQuota ?? -1) < 0)) {
        throw new Error("长期总额度必须为非负整数");
      }
      const tpm = Number(tTpmLimit);
      if (!Number.isInteger(tpm) || tpm < 0) {
        throw new Error("TPM 上限必须为非负整数（0 表示不限）");
      }
      const maxSingle = Number(tMaxSingle);
      if (!Number.isInteger(maxSingle) || maxSingle <= 0) {
        throw new Error("单次请求 Token 上限必须大于 0");
      }

      if (editingTenant) {
        return updateTenant(editingTenant.id, {
          name: trimmedName,
          total_quota_tokens: totalQuota,
          tpm_limit: tpm,
          max_single_request_tokens: maxSingle,
          status: tStatus,
        });
      }
      return createTenant({
        name: trimmedName,
        total_quota_tokens: totalQuota,
        tpm_limit: tpm,
        max_single_request_tokens: maxSingle,
        status: tStatus,
      });
    },
    onSuccess: (saved) => {
      setSelectedTenantId(saved.id);
      setTenantDrawerOpen(false);
      void queryClient.invalidateQueries({ queryKey: ["tenants"] });
    },
    onError: (err) => {
      setTFormError(err instanceof ApiClientError || err instanceof Error ? err.message : "保存失败");
    },
  });

  const vkMutation = useMutation({
    mutationFn: async () => {
      if (!activeTenant) {
        throw new Error("请先选择 Tenant");
      }
      const trimmedName = vkName.trim();
      if (!trimmedName) {
        throw new Error("请输入 Virtual Key 名称");
      }
      const rpm = Number(vkRpmLimit);
      if (!Number.isInteger(rpm) || rpm < 0) {
        throw new Error("RPM 限流必须为非负整数（0 表示不限）");
      }

      let expiresAt: string | null = null;
      if (!vkNeverExpires) {
        if (!vkExpiresAt) {
          throw new Error("请选择过期时间或开启“永不过期”");
        }
        const parsed = new Date(vkExpiresAt);
        if (Number.isNaN(parsed.getTime())) {
          throw new Error("过期时间格式无效");
        }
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

      const created = await createVirtualKey({
        tenant_id: activeTenant.id,
        name: trimmedName,
        allowed_models: allowedModels,
        rpm_limit: rpm,
        status: vkStatus,
        expires_at: expiresAt,
      });
      return { kind: "created" as const, data: created };
    },
    onSuccess: (res) => {
      setVkDrawerOpen(false);
      void queryClient.invalidateQueries({ queryKey: ["virtual-keys", activeTenant?.id] });
      if (res.kind === "created") {
        setSecretCopied(false);
        setRevealedKey(res.data);
      }
    },
    onError: (err) => {
      setVkFormError(err instanceof ApiClientError || err instanceof Error ? err.message : "保存失败");
    },
  });

  const revokeMutation = useMutation({
    mutationFn: (id: string) => revokeVirtualKey(id),
    onMutate: () => setRevokeError(null),
    onSuccess: () => {
      setRevokeError(null);
      setRevokingTarget(null);
      void queryClient.invalidateQueries({ queryKey: ["virtual-keys", activeTenant?.id] });
    },
    onError: (err) => {
      setRevokeError(err instanceof ApiClientError || err instanceof Error ? err.message : "吊销失败");
    },
  });

  const openCreateTenant = () => {
    setEditingTenant(null);
    setTName("");
    setTUnlimited(true);
    setTTotalQuota("1000000");
    setTTpmLimit("100000");
    setTMaxSingle("8192");
    setTStatus("active");
    setTFormError(null);
    setTenantDrawerOpen(true);
  };

  const openEditTenant = (tenant: Tenant) => {
    setEditingTenant(tenant);
    setTName(tenant.name);
    setTUnlimited(tenant.total_quota_tokens === null);
    setTTotalQuota(
      tenant.total_quota_tokens !== null ? String(tenant.total_quota_tokens) : "1000000",
    );
    setTTpmLimit(String(tenant.tpm_limit));
    setTMaxSingle(String(tenant.max_single_request_tokens));
    setTStatus(tenant.status);
    setTFormError(null);
    setTenantDrawerOpen(true);
  };

  const openCreateVK = () => {
    setEditingVK(null);
    setVkName("");
    setVkAllowAll(true);
    setVkSelectedModels([]);
    setVkCustomModels("");
    setVkRpmLimit("0");
    setVkNeverExpires(true);
    setVkExpiresAt("");
    setVkStatus("active");
    setVkFormError(null);
    setVkDrawerOpen(true);
  };

  const openEditVK = (vk: VirtualKey) => {
    setEditingVK(vk);
    setVkName(vk.name);
    const hasStar = vk.allowed_models.includes("*");
    setVkAllowAll(hasStar);
    const knownModelNames = new Set((modelsQuery.data ?? []).map((m) => m.name));
    setVkSelectedModels(
      vk.allowed_models.filter((m) => m !== "*" && knownModelNames.has(m)),
    );
    setVkCustomModels(
      vk.allowed_models.filter((m) => m !== "*" && !knownModelNames.has(m)).join(", "),
    );
    setVkRpmLimit(String(vk.rpm_limit));
    setVkNeverExpires(vk.expires_at === null);
    setVkExpiresAt(toDateTimeLocalValue(vk.expires_at));
    setVkStatus(vk.status === "disabled" ? "disabled" : "active");
    setVkFormError(null);
    setVkDrawerOpen(true);
  };

  const toggleModelSelection = (modelName: string) => {
    setVkSelectedModels((prev) =>
      prev.includes(modelName) ? prev.filter((x) => x !== modelName) : [...prev, modelName],
    );
  };

  const handleTenantSubmit = (e: FormEvent) => {
    e.preventDefault();
    setTFormError(null);
    tenantMutation.mutate();
  };

  const handleVKSubmit = (e: FormEvent) => {
    e.preventDefault();
    setVkFormError(null);
    vkMutation.mutate();
  };

  const virtualKeys = vkeysQuery.data ?? [];
  const availableModels = modelsQuery.data ?? [];

  return (
    <div className="space-y-4">
      {tenantsQuery.isError ? (
        <ErrorBanner
          title="Tenant 列表加载失败"
          message={
            tenantsQuery.error instanceof Error ? tenantsQuery.error.message : "请求异常"
          }
          onRetry={() => void tenantsQuery.refetch()}
        />
      ) : null}

      <div className="grid grid-cols-1 lg:grid-cols-[360px_1fr] gap-5 items-start">
        {/* Left Master Pane: Tenants */}
        <section className="rounded-xl bg-white border border-slate-200 overflow-hidden">
          <div className="px-4 py-3.5 border-b border-slate-200 flex items-center justify-between gap-2">
            <div>
              <h2 className="text-sm font-semibold text-slate-900 m-0">
                Tenant 配额池
              </h2>
              <p className="text-xs text-slate-500 m-0 mt-0.5">共 {tenants.length} 个租户</p>
            </div>
            <Button
              variant="primary"
              size="sm"
              icon={<Plus className="h-3.5 w-3.5" />}
              onClick={openCreateTenant}
            >
              新建 Tenant
            </Button>
          </div>

          <div className="p-2.5 space-y-2 max-h-[70vh] overflow-y-auto">
            {tenantsQuery.isLoading ? (
              <SkeletonRows rows={4} />
            ) : tenants.length === 0 ? (
              <EmptyState
                icon={<Users className="h-8 w-8" />}
                title="暂无 Tenant"
                description="Tenant 持有 Token 总额度与 TPM 配额池，是签发 Virtual Key 的前提。"
                action={
                  <Button variant="primary" size="sm" onClick={openCreateTenant}>
                    创建首个 Tenant
                  </Button>
                }
              />
            ) : (
              tenants.map((tenant) => {
                const isSelected = activeTenant?.id === tenant.id;
                const quotaTotal = tenant.total_quota_tokens;
                const pct =
                  quotaTotal && quotaTotal > 0
                    ? Math.min(100, Math.round((tenant.used_quota_tokens / quotaTotal) * 100))
                    : 0;

                return (
                  <div
                    key={tenant.id}
                    role="button"
                    tabIndex={0}
                    onClick={() => setSelectedTenantId(tenant.id)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" || e.key === " ") {
                        e.preventDefault();
                        setSelectedTenantId(tenant.id);
                      }
                    }}
                    className={`w-full text-left p-3.5 rounded-lg transition-colors cursor-pointer ${
                      isSelected
                        ? "bg-slate-900 text-white"
                        : "hover:bg-slate-50 text-slate-900"
                    }`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-sm font-semibold truncate">{tenant.name}</span>
                      <div className="flex items-center gap-1.5 shrink-0">
                        <TenantStatusBadge status={tenant.status} />
                        <button
                          type="button"
                          onClick={(e) => {
                            e.stopPropagation();
                            openEditTenant(tenant);
                          }}
                          className={`text-xs px-2 py-0.5 rounded cursor-pointer ${
                            isSelected
                              ? "bg-white/15 text-white hover:bg-white/25"
                              : "text-slate-500 hover:bg-slate-200/70 hover:text-slate-900"
                          }`}
                        >
                          编辑
                        </button>
                      </div>
                    </div>

                    <div className="mt-2.5">
                      <div
                        className={`flex items-center justify-between text-[11px] tabular-nums ${
                          isSelected ? "text-slate-300" : "text-slate-500"
                        }`}
                      >
                        <span>已用 {formatNumber(tenant.used_quota_tokens)}</span>
                        <span>
                          {quotaTotal === null ? "不限总额度" : `上限 ${formatNumber(quotaTotal)}`}
                        </span>
                      </div>
                      {quotaTotal !== null ? (
                        <div
                          className={`mt-1 h-1.5 w-full rounded-full overflow-hidden ${
                            isSelected ? "bg-white/20" : "bg-slate-100"
                          }`}
                        >
                          <div
                            className={`h-full rounded-full ${
                              pct >= 90
                                ? "bg-red-500"
                                : isSelected
                                  ? "bg-blue-400"
                                  : "bg-slate-800"
                            }`}
                            style={{ width: `${pct}%` }}
                          />
                        </div>
                      ) : null}
                    </div>

                    <div
                      className={`mt-2 text-[11px] tabular-nums ${
                        isSelected ? "text-slate-300" : "text-slate-400"
                      }`}
                    >
                      TPM {tenant.tpm_limit === 0 ? "不限" : formatNumber(tenant.tpm_limit)} · 单次上限{" "}
                      {formatNumber(tenant.max_single_request_tokens)}
                    </div>
                  </div>
                );
              })
            )}
          </div>
        </section>

        {/* Right Detail Pane: Selected Tenant's Virtual Keys */}
        <section className="rounded-xl bg-white border border-slate-200 overflow-hidden">
          {!activeTenant ? (
            <div className="p-8">
              <EmptyState
                icon={<KeyRound className="h-8 w-8" />}
                title="请选择或创建 Tenant"
                description="选中左侧 Tenant 后即可在此查看与签发归属于它的 Virtual Key。"
              />
            </div>
          ) : (
            <>
              <div className="px-5 py-4 border-b border-slate-200 flex flex-wrap items-center justify-between gap-3">
                <div className="min-w-0">
                  <div className="flex items-center gap-2.5">
                    <h2 className="text-base font-semibold text-slate-900 m-0 truncate">
                      {activeTenant.name}
                    </h2>
                    <TenantStatusBadge status={activeTenant.status} />
                  </div>
                  <div className="mt-1 flex flex-wrap items-center gap-3 text-xs text-slate-500 tabular-nums">
                    <span className="font-mono text-[11px] text-slate-400">
                      ID: {activeTenant.id}
                    </span>
                    <span>
                      额度：
                      {activeTenant.total_quota_tokens === null
                        ? `${formatNumber(activeTenant.used_quota_tokens)} / ∞`
                        : `${formatNumber(activeTenant.used_quota_tokens)} / ${formatNumber(activeTenant.total_quota_tokens)}`}
                    </span>
                    <span>
                      TPM：{activeTenant.tpm_limit === 0 ? "不限" : formatNumber(activeTenant.tpm_limit)}
                    </span>
                  </div>
                </div>

                <div className="flex items-center gap-2">
                  <Button variant="secondary" size="sm" onClick={() => openEditTenant(activeTenant)}>
                    配置 Tenant 配额
                  </Button>
                  <Button
                    variant="primary"
                    size="sm"
                    icon={<Plus className="h-3.5 w-3.5" />}
                    onClick={openCreateVK}
                  >
                    签发 Virtual Key
                  </Button>
                </div>
              </div>

              {vkeysQuery.isError ? (
                <div className="p-4">
                  <ErrorBanner
                    title="Virtual Key 列表加载失败"
                    message={
                      vkeysQuery.error instanceof Error ? vkeysQuery.error.message : "请求失败"
                    }
                    onRetry={() => void vkeysQuery.refetch()}
                  />
                </div>
              ) : vkeysQuery.isLoading ? (
                <div className="p-5">
                  <SkeletonRows rows={4} />
                </div>
              ) : virtualKeys.length === 0 ? (
                <div className="p-6">
                  <EmptyState
                    icon={<KeyRound className="h-8 w-8" />}
                    title="当前 Tenant 尚未签发 Virtual Key"
                    description="签发 Virtual Key 后可在响应弹窗获取唯一一次明文密钥，用于调用 /v1/chat/completions 与 /v1/responses。"
                    action={
                      <Button variant="primary" size="sm" onClick={openCreateVK}>
                        立即签发 Virtual Key
                      </Button>
                    }
                  />
                </div>
              ) : (
                <div className="overflow-x-auto">
                  <table className="w-full text-left border-collapse text-sm">
                    <thead>
                      <tr className="border-b border-slate-200 bg-slate-50/70 text-xs text-slate-500">
                        <th className="py-2.5 px-4 font-medium">名称与前缀</th>
                        <th className="py-2.5 px-4 font-medium">Model 白名单</th>
                        <th className="py-2.5 px-4 font-medium">RPM 上限</th>
                        <th className="py-2.5 px-4 font-medium">状态</th>
                        <th className="py-2.5 px-4 font-medium">过期时间</th>
                        <th className="py-2.5 px-4 font-medium text-right">操作</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100">
                      {virtualKeys.map((vk) => {
                        const isRevoked = vk.status === "revoked";
                        return (
                          <tr key={vk.id} className="hover:bg-slate-50/60">
                            <td className="py-3 px-4">
                              <div className="font-medium text-slate-900">{vk.name}</div>
                              <div className="text-xs font-mono text-slate-400">
                                {vk.key_prefix}•••
                              </div>
                            </td>
                            <td className="py-3 px-4">
                              {vk.allowed_models.length === 0 ? (
                                <span className="text-xs text-amber-700">空白名单 (拒绝所有)</span>
                              ) : (
                                <div className="flex flex-wrap gap-1">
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
                            <td className="py-3 px-4 tabular-nums text-xs text-slate-700">
                              {vk.rpm_limit === 0 ? "不限" : `${formatNumber(vk.rpm_limit)}/min`}
                            </td>
                            <td className="py-3 px-4">
                              <VirtualKeyStatusBadge status={vk.status} />
                            </td>
                            <td className="py-3 px-4 tabular-nums text-xs text-slate-600">
                              {vk.expires_at ? formatDateTime(vk.expires_at) : "永不过期"}
                            </td>
                            <td className="py-3 px-4 text-right space-x-2 whitespace-nowrap">
                              <Button
                                variant="secondary"
                                size="sm"
                                disabled={isRevoked}
                                onClick={() => openEditVK(vk)}
                              >
                                编辑
                              </Button>
                              <Button
                                variant="ghost"
                                size="sm"
                                disabled={isRevoked}
                                className={
                                  isRevoked ? "" : "text-red-600 hover:bg-red-50 hover:text-red-700"
                                }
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
            </>
          )}
        </section>
      </div>

      {/* Tenant Create/Edit SlideOver */}
      <SlideOver
        open={tenantDrawerOpen}
        onOpenChange={setTenantDrawerOpen}
        title={editingTenant ? `编辑 Tenant：${editingTenant.name}` : "新建 Tenant"}
        description="配额修改提交后会同步刷新本地快照并广播 Redis gw:config:reload。"
        footer={
          <>
            <Button
              variant="secondary"
              size="sm"
              onClick={() => setTenantDrawerOpen(false)}
              disabled={tenantMutation.isPending}
            >
              取消
            </Button>
            <Button
              type="submit"
              form="tenant-form"
              variant="primary"
              size="sm"
              loading={tenantMutation.isPending}
            >
              {editingTenant ? "保存修改" : "创建 Tenant"}
            </Button>
          </>
        }
      >
        <form id="tenant-form" onSubmit={handleTenantSubmit} className="space-y-4">
          <Field label="Tenant 名称" htmlFor="tenant-name" required>
            <TextInput
              id="tenant-name"
              value={tName}
              onChange={(e) => setTName(e.target.value)}
              placeholder="例如：acme-prod"
            />
          </Field>

          <div className="rounded-lg border border-slate-200 p-3.5 space-y-3">
            <SwitchToggle
              id="tenant-unlimited-quota"
              checked={tUnlimited}
              onCheckedChange={setTUnlimited}
              label="不限长期总额度 (total_quota_tokens: null)"
              description="开启后将向后端提交显式 null，仅保留 TPM 瞬时速率限制。"
            />
            {!tUnlimited ? (
              <Field label="长期总配额 (Tokens)" htmlFor="tenant-total-quota" required>
                <TextInput
                  id="tenant-total-quota"
                  type="number"
                  min={0}
                  value={tTotalQuota}
                  onChange={(e) => setTTotalQuota(e.target.value)}
                />
              </Field>
            ) : null}
          </div>

          <Field
            label="TPM 速率上限 (Tokens / 分钟)"
            htmlFor="tenant-tpm"
            hint="0 = 不限速率"
            required
          >
            <TextInput
              id="tenant-tpm"
              type="number"
              min={0}
              value={tTpmLimit}
              onChange={(e) => setTTpmLimit(e.target.value)}
            />
          </Field>

          <Field
            label="单次请求最大预留上限 (Tokens)"
            htmlFor="tenant-max-single"
            hint="默认 4096"
            required
          >
            <TextInput
              id="tenant-max-single"
              type="number"
              min={1}
              value={tMaxSingle}
              onChange={(e) => setTMaxSingle(e.target.value)}
            />
          </Field>

          <Field label="状态" htmlFor="tenant-status">
            <SelectInput
              id="tenant-status"
              value={tStatus}
              onChange={(e) => setTStatus(e.target.value as TenantStatus)}
            >
              <option value="active">active（启用）</option>
              <option value="disabled">disabled（禁用，阻断名下所有 Virtual Key）</option>
            </SelectInput>
          </Field>

          {tFormError ? (
            <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700">
              {tFormError}
            </div>
          ) : null}
        </form>
      </SlideOver>

      {/* Virtual Key Create/Edit SlideOver */}
      <SlideOver
        open={vkDrawerOpen}
        onOpenChange={setVkDrawerOpen}
        title={editingVK ? `编辑 Virtual Key：${editingVK.name}` : "签发 Virtual Key"}
        description={
          editingVK
            ? "可调整模型白名单、RPM 限流与过期时间；若需更换密钥请吊销后重新签发。"
            : `将为 Tenant "${activeTenant?.name ?? ""}" 生成不可逆 SHA-256 哈希凭证。`
        }
        footer={
          <>
            <Button
              variant="secondary"
              size="sm"
              onClick={() => setVkDrawerOpen(false)}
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
              {editingVK ? "保存修改" : "确认签发"}
            </Button>
          </>
        }
      >
        <form id="vk-form" onSubmit={handleVKSubmit} className="space-y-4">
          <Field label="密钥名称" htmlFor="vk-name" required>
            <TextInput
              id="vk-name"
              value={vkName}
              onChange={(e) => setVkName(e.target.value)}
              placeholder="例如：playground-dev-key"
            />
          </Field>

          <div className="rounded-lg border border-slate-200 p-3.5 space-y-3">
            <SwitchToggle
              id="vk-allow-all"
              checked={vkAllowAll}
              onCheckedChange={setVkAllowAll}
              label="允许访问全部逻辑 Model (*)"
              description="关闭后可按已注册逻辑 Model 精确勾选白名单。"
            />

            {!vkAllowAll ? (
              <div className="space-y-2.5 pt-1">
                {availableModels.length > 0 ? (
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-1.5 max-h-40 overflow-y-auto">
                    {availableModels.map((m) => (
                      <label
                        key={m.id}
                        className="flex items-center gap-2 px-2.5 py-1.5 rounded-md border border-slate-200 text-xs cursor-pointer hover:bg-slate-50"
                      >
                        <input
                          type="checkbox"
                          checked={vkSelectedModels.includes(m.name)}
                          onChange={() => toggleModelSelection(m.name)}
                        />
                        <span className="font-mono truncate">{m.name}</span>
                      </label>
                    ))}
                  </div>
                ) : (
                  <p className="text-xs text-slate-500 m-0">
                    暂无已创建的逻辑 Model，可直接在下方手动填写模型名。
                  </p>
                )}

                <Field
                  label="附加模型名（逗号分隔，可选）"
                  htmlFor="vk-custom-models"
                  hint="如 gpt-4o-mini, gpt-4.1"
                >
                  <TextInput
                    id="vk-custom-models"
                    value={vkCustomModels}
                    onChange={(e) => setVkCustomModels(e.target.value)}
                    placeholder="gpt-4o-mini"
                  />
                </Field>
              </div>
            ) : null}
          </div>

          <Field label="RPM 速率上限 (请求 / 分钟)" htmlFor="vk-rpm" hint="0 = 不限">
            <TextInput
              id="vk-rpm"
              type="number"
              min={0}
              value={vkRpmLimit}
              onChange={(e) => setVkRpmLimit(e.target.value)}
            />
          </Field>

          <div className="rounded-lg border border-slate-200 p-3.5 space-y-3">
            <SwitchToggle
              id="vk-never-expires"
              checked={vkNeverExpires}
              onCheckedChange={setVkNeverExpires}
              label="永不过期 (expires_at: null)"
              description="开启后向后端提交显式 null。"
            />
            {!vkNeverExpires ? (
              <Field label="过期时间 (本地时区)" htmlFor="vk-expires-at" required>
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
              onChange={(e) =>
                setVkStatus(e.target.value as Exclude<VirtualKeyStatus, "revoked">)
              }
            >
              <option value="active">active（启用）</option>
              <option value="disabled">disabled（临时禁用，可恢复）</option>
            </SelectInput>
          </Field>

          {vkFormError ? (
            <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700">
              {vkFormError}
            </div>
          ) : null}
        </form>
      </SlideOver>

      {/* One-Time Plaintext Secret Key Modal */}
      <Modal
        open={revealedKey !== null}
        onOpenChange={(open) => {
          if (!open) setRevealedKey(null);
        }}
        preventOutsideClose
        maxWidthClass="max-w-lg"
        title="Virtual Key 已签发（仅此一次明文展示）"
        description="网关仅以 SHA-256 哈希落库，关闭本窗口后将无法再次查看完整明文。"
        footer={
          <div className="w-full flex items-center justify-between gap-2">
            <Button
              variant="secondary"
              size="sm"
              icon={<Terminal className="h-3.5 w-3.5" />}
              onClick={() => {
                if (!revealedKey) return;
                saveSessionPlaygroundKey(revealedKey.secret_key);
                setRevealedKey(null);
                navigate("/playground");
              }}
            >
              带入 Playground 测试
            </Button>
            <Button
              variant="primary"
              size="sm"
              onClick={() => setRevealedKey(null)}
            >
              {secretCopied ? "我已保存，关闭" : "确认关闭"}
            </Button>
          </div>
        }
      >
        {revealedKey ? (
          <div className="space-y-3">
            <div className="flex items-start gap-2.5 rounded-lg border border-amber-200 bg-amber-50 px-3.5 py-2.5 text-xs text-amber-900">
              <ShieldAlert className="h-4 w-4 text-amber-600 shrink-0 mt-0.5" />
              <span>
                请立即复制并妥善保存以下 <code className="font-semibold">secret_key</code>。“带入 Playground 测试”仅在当前浏览器标签页 <code className="font-semibold">sessionStorage</code> 暂存，绝不写入持久存储。
              </span>
            </div>

            <div className="flex items-center justify-between gap-2 rounded-lg border border-slate-200 bg-slate-900 px-3.5 py-2.5 text-slate-100">
              <code className="text-xs break-all select-all">{revealedKey.secret_key}</code>
              <CopyButton
                value={revealedKey.secret_key}
                label="复制密钥"
                onCopied={() => setSecretCopied(true)}
              />
            </div>

            <div className="text-xs text-slate-500">
              名称：<span className="text-slate-800 font-medium">{revealedKey.name}</span> · 前缀：
              <code className="text-slate-700">{revealedKey.key_prefix}</code>
            </div>
          </div>
        ) : null}
      </Modal>

      {/* Irreversible Soft-Revoke Confirmation */}
      <ConfirmDialog
        open={revokingTarget !== null}
        onOpenChange={(open) => {
          if (!open) {
            setRevokeError(null);
            setRevokingTarget(null);
          }
        }}
        title="确认不可逆软吊销 Virtual Key？"
        description={
          revokingTarget
            ? `吊销后 "${revokingTarget.name}" (${revokingTarget.key_prefix}•••) 将永久进入 revoked 状态，无法通过编辑恢复启用；历史 Ledger Entry 审计记录将完整保留。`
            : ""
        }
        confirmLabel="确认吊销"
        variant="danger"
        loading={revokeMutation.isPending}
        error={revokeError}
        onConfirm={() => {
          if (revokingTarget) {
            revokeMutation.mutate(revokingTarget.id);
          }
        }}
      />
    </div>
  );
}

export default TenantsPage;
