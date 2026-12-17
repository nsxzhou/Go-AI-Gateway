import { useMemo, useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ExternalLink, KeyRound, Plus, Users } from "lucide-react";
import { Link, useSearchParams } from "react-router-dom";
import {
  createTenant,
  listTenants,
  listVirtualKeys,
  revokeVirtualKey,
  updateTenant,
  updateVirtualKey,
} from "../api/admin";
import { ApiClientError } from "../api/client";
import type { Tenant, TenantStatus, VirtualKey } from "../api/types";
import { TenantStatusBadge, VirtualKeyStatusBadge } from "../components/ui/Badge";
import { Button } from "../components/ui/Button";
import { ActionNotice, EmptyState, ErrorBanner, SkeletonRows } from "../components/ui/Feedback";
import {
  Field,
  SearchInput,
  SegmentedControl,
  SelectInput,
  SwitchToggle,
  TextInput,
} from "../components/ui/FormFields";
import { ConfirmDialog } from "../components/ui/Modal";
import { SlideOver } from "../components/ui/SlideOver";
import { formatCompactTokens, formatDateTime, formatNumber } from "../lib/format";
import { useMediaQuery } from "../lib/useMediaQuery";

type TenantFilter = "all" | "active" | "disabled";

const quotaPresets = [
  { label: "100K", value: "100000" },
  { label: "500K", value: "500000" },
  { label: "1M", value: "1000000" },
  { label: "10M", value: "10000000" },
];

function formatErr(err: unknown, fallback: string): string {
  return err instanceof ApiClientError || err instanceof Error ? err.message : fallback;
}

export function TenantsPage() {
  const queryClient = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();
  const isMobile = useMediaQuery("(max-width: 767px)");

  const searchQuery = searchParams.get("q") ?? "";
  const setSearchQuery = (nextVal: string) => {
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev);
      if (nextVal) next.set("q", nextVal);
      else next.delete("q");
      return next;
    }, { replace: true });
  };
  const rawStatus = searchParams.get("status");
  const statusFilter: TenantFilter =
    rawStatus === "active" || rawStatus === "disabled" ? rawStatus : "all";
  const setStatusFilter = (nextStatus: TenantFilter) => {
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev);
      if (nextStatus === "all") next.delete("status");
      else next.set("status", nextStatus);
      return next;
    }, { replace: true });
  };

  const [togglingId, setTogglingId] = useState<string | null>(null);
  const [togglingKeyId, setTogglingKeyId] = useState<string | null>(null);
  const [revokingKey, setRevokingKey] = useState<VirtualKey | null>(null);
  const [revokeKeyError, setRevokeKeyError] = useState<string | null>(null);
  const [detailTenantId, setDetailTenantId] = useState<string | null>(null);
  const [actionMsg, setActionMsg] = useState<{ tone: "ok" | "err"; text: string } | null>(null);

  const [drawerOpen, setDrawerOpen] = useState(false);
  const [editingTenant, setEditingTenant] = useState<Tenant | null>(null);
  const [tName, setTName] = useState("");
  const [tUnlimited, setTUnlimited] = useState(true);
  const [tTotalQuota, setTTotalQuota] = useState("1000000");
  const [tTpmLimit, setTTpmLimit] = useState("100000");
  const [tMaxSingle, setTMaxSingle] = useState("8192");
  const [tStatus, setTStatus] = useState<TenantStatus>("active");
  const [tFormError, setTFormError] = useState<string | null>(null);

  const tenantsQuery = useQuery({ queryKey: ["tenants"], queryFn: listTenants });
  const keysQuery = useQuery({
    queryKey: ["virtual-keys", "all"],
    queryFn: () => listVirtualKeys(),
  });

  const tenants = useMemo(() => tenantsQuery.data ?? [], [tenantsQuery.data]);
  const allKeys = useMemo(() => keysQuery.data ?? [], [keysQuery.data]);

  const detailTenant = useMemo(
    () => (detailTenantId ? tenants.find((t) => t.id === detailTenantId) ?? null : null),
    [tenants, detailTenantId],
  );

  const detailTenantKeys = useMemo(() => {
    if (!detailTenant) return [];
    return allKeys.filter((vk) => vk.tenant_id === detailTenant.id);
  }, [allKeys, detailTenant]);

  const keyCountByTenant = useMemo(() => {
    const map = new Map<string, number>();
    for (const vk of allKeys) {
      if (vk.status !== "revoked") {
        map.set(vk.tenant_id, (map.get(vk.tenant_id) ?? 0) + 1);
      }
    }
    return map;
  }, [allKeys]);

  const invalidateAll = () => {
    void queryClient.invalidateQueries({ queryKey: ["tenants"] });
    void queryClient.invalidateQueries({ queryKey: ["virtual-keys"] });
  };

  const tenantMutation = useMutation({
    mutationFn: async () => {
      const trimmedName = tName.trim();
      if (!trimmedName) throw new Error("请输入租户名称");
      const totalQuota = tUnlimited ? null : Number(tTotalQuota);
      if (!tUnlimited && (!Number.isInteger(totalQuota) || (totalQuota ?? -1) < 0)) {
        throw new Error("总 Token 配额必须为非负整数");
      }
      const tpm = Number(tTpmLimit);
      if (!Number.isInteger(tpm) || tpm < 0) {
        throw new Error("TPM 上限必须为非负整数（0 表示不限）");
      }
      const maxSingle = Number(tMaxSingle);
      if (!Number.isInteger(maxSingle) || maxSingle <= 0) {
        throw new Error("单次最大 Token 必须大于 0");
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
      setDrawerOpen(false);
      setActionMsg({
        tone: "ok",
        text: editingTenant ? `租户 "${saved.name}" 已更新` : `租户 "${saved.name}" 已创建`,
      });
      invalidateAll();
    },
    onError: (err) => {
      setTFormError(formatErr(err, "保存失败"));
    },
  });

  const toggleStatusMutation = useMutation({
    mutationFn: (t: Tenant) =>
      updateTenant(t.id, { status: t.status === "active" ? "disabled" : "active" }),
    onMutate: (t) => {
      setTogglingId(t.id);
      setActionMsg(null);
    },
    onSuccess: invalidateAll,
    onError: (err) => {
      setActionMsg({ tone: "err", text: formatErr(err, "更新租户状态失败") });
    },
    onSettled: () => setTogglingId(null),
  });

  const toggleKeyMutation = useMutation({
    mutationFn: (vk: VirtualKey) =>
      updateVirtualKey(vk.id, { status: vk.status === "active" ? "disabled" : "active" }),
    onMutate: (vk) => {
      setTogglingKeyId(vk.id);
      setActionMsg(null);
    },
    onSuccess: invalidateAll,
    onError: (err) => {
      setActionMsg({ tone: "err", text: formatErr(err, "更新密钥状态失败") });
    },
    onSettled: () => setTogglingKeyId(null),
  });

  const revokeKeyMutation = useMutation({
    mutationFn: (vk: VirtualKey) => revokeVirtualKey(vk.id),
    onSuccess: (revoked) => {
      setRevokingKey(null);
      setRevokeKeyError(null);
      setActionMsg({ tone: "ok", text: `已吊销访问密钥 "${revoked.name}"` });
      invalidateAll();
    },
    onError: (err) => {
      setRevokeKeyError(formatErr(err, "吊销失败"));
    },
  });

  const openCreate = () => {
    setEditingTenant(null);
    setTName("");
    setTUnlimited(true);
    setTTotalQuota("1000000");
    setTTpmLimit("100000");
    setTMaxSingle("8192");
    setTStatus("active");
    setTFormError(null);
    setDrawerOpen(true);
  };

  const openEdit = (t: Tenant) => {
    setEditingTenant(t);
    setTName(t.name);
    setTUnlimited(t.total_quota_tokens === null);
    setTTotalQuota(t.total_quota_tokens !== null ? String(t.total_quota_tokens) : "1000000");
    setTTpmLimit(String(t.tpm_limit));
    setTMaxSingle(String(t.max_single_request_tokens));
    setTStatus(t.status);
    setTFormError(null);
    setDrawerOpen(true);
  };

  const counts = useMemo(() => {
    let active = 0;
    let disabled = 0;
    for (const t of tenants) {
      if (t.status === "active") active++;
      else disabled++;
    }
    return { all: tenants.length, active, disabled };
  }, [tenants]);

  const filteredTenants = useMemo(() => {
    const kw = searchQuery.trim().toLowerCase();
    return tenants.filter((t) => {
      if (statusFilter !== "all" && t.status !== statusFilter) return false;
      if (kw) {
        return t.name.toLowerCase().includes(kw) || t.id.toLowerCase().includes(kw);
      }
      return true;
    });
  }, [tenants, statusFilter, searchQuery]);

  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    setTFormError(null);
    tenantMutation.mutate();
  };

  return (
    <div className="space-y-4">
      {tenantsQuery.isError ? (
        <ErrorBanner
          title="租户列表加载失败"
          message={formatErr(tenantsQuery.error, "无法获取租户数据")}
          onRetry={() => void tenantsQuery.refetch()}
        />
      ) : null}

      {actionMsg ? <ActionNotice tone={actionMsg.tone} text={actionMsg.text} /> : null}

      <section className="gw-stagger-in gw-surface rounded-[var(--radius-md)] overflow-hidden">
        <div className="px-4 py-3 border-b border-[var(--border-hairline)] flex flex-col sm:flex-row sm:flex-wrap sm:items-center sm:justify-between gap-2.5">
          <div className="flex flex-wrap items-center gap-2.5 flex-1 min-w-0">
            <SearchInput
              value={searchQuery}
              onChange={setSearchQuery}
              placeholder="搜索租户名称..."
              ariaLabel="搜索租户"
              className="w-full sm:w-64"
            />
            <SegmentedControl
              ariaLabel="按状态筛选租户"
              value={statusFilter}
              onChange={setStatusFilter}
              className="max-w-full overflow-x-auto"
              options={[
                { value: "all", label: "全部", count: counts.all },
                { value: "active", label: "启用", count: counts.active },
                { value: "disabled", label: "停用", count: counts.disabled },
              ]}
            />
          </div>

          <Button
            variant="primary"
            size="md"
            icon={<Plus className="h-3.5 w-3.5" />}
            onClick={openCreate}
            className="w-full sm:w-auto shrink-0"
          >
            新建租户
          </Button>
        </div>

        {tenantsQuery.isLoading ? (
          <div className="p-5">
            <SkeletonRows rows={4} />
          </div>
        ) : filteredTenants.length === 0 ? (
          <EmptyState
            icon={<Users className="h-6 w-6" />}
            title={tenants.length === 0 ? "暂无租户" : "没有匹配的租户"}
            action={
              tenants.length === 0 ? (
                <Button variant="primary" size="sm" onClick={openCreate}>
                  新建首个租户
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
            {filteredTenants.map((tenant) => {
              const quotaTotal = tenant.total_quota_tokens;
              const pct =
                quotaTotal && quotaTotal > 0
                  ? Math.min(100, Math.round((tenant.used_quota_tokens / quotaTotal) * 100))
                  : 0;
              const keyCount = keyCountByTenant.get(tenant.id) ?? 0;
              return (
                <div key={tenant.id} className="p-4 space-y-2.5">
                  <div className="flex items-center justify-between gap-2">
                    <button
                      type="button"
                      onClick={() => setDetailTenantId(tenant.id)}
                      className="font-semibold text-[var(--text-primary)] hover:text-[var(--accent-brand-text)] transition-colors truncate text-left cursor-pointer"
                    >
                      {tenant.name}
                    </button>
                    <SwitchToggle
                      size="sm"
                      ariaLabel={`启用租户 ${tenant.name}`}
                      checked={tenant.status === "active"}
                      disabled={togglingId === tenant.id}
                      onCheckedChange={() => toggleStatusMutation.mutate(tenant)}
                    />
                  </div>
                  <div className="space-y-1">
                    <div className="flex items-center justify-between text-xs tabular-nums">
                      <span className="text-[var(--text-secondary)]">
                        已用 {formatCompactTokens(tenant.used_quota_tokens)}
                      </span>
                      <span className="text-[var(--text-muted)]">
                        {quotaTotal === null ? "不限总配额" : `上限 ${formatCompactTokens(quotaTotal)}`}
                      </span>
                    </div>
                    {quotaTotal !== null ? (
                      <div className="h-1.5 w-full rounded-full bg-[var(--bg-well)] shadow-[var(--shadow-inset-well)] overflow-hidden">
                        <div
                          className={`h-full rounded-full transition-[width] duration-300 ease-[var(--ease-out)] ${
                            pct >= 90 ? "bg-[var(--status-err)]" : "bg-[var(--accent-brand)]"
                          }`}
                          style={{ width: `${pct}%` }}
                        />
                      </div>
                    ) : null}
                  </div>
                  <div className="flex items-center justify-between text-xs text-[var(--text-muted)] tabular-nums">
                    <span>
                      TPM {tenant.tpm_limit === 0 ? "不限" : formatNumber(tenant.tpm_limit)} · 单次{" "}
                      {formatNumber(tenant.max_single_request_tokens)}
                    </span>
                  </div>
                  <div className="flex items-center justify-between pt-1">
                    <Link
                      to={`/keys?tenant_id=${encodeURIComponent(tenant.id)}`}
                      className="inline-flex items-center gap-1.5 text-xs font-medium font-mono tabular-nums text-[var(--accent-brand-text)] hover:underline"
                    >
                      <KeyRound className="h-3 w-3" />
                      {keyCount} 个密钥 →
                    </Link>
                    <Button variant="secondary" size="sm" onClick={() => openEdit(tenant)}>
                      编辑配额
                    </Button>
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
                  <th className="py-2.5 px-4 font-medium">租户</th>
                  <th className="py-2.5 px-4 font-medium">配额用量</th>
                  <th className="py-2.5 px-4 font-medium">TPM 上限</th>
                  <th className="py-2.5 px-4 font-medium">单次上限</th>
                  <th className="py-2.5 px-4 font-medium">访问密钥</th>
                  <th className="py-2.5 px-4 font-medium">启用</th>
                  <th className="py-2.5 px-4 font-medium text-right">操作</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--border-hairline)]">
                {filteredTenants.map((tenant) => {
                  const quotaTotal = tenant.total_quota_tokens;
                  const pct =
                    quotaTotal && quotaTotal > 0
                      ? Math.min(100, Math.round((tenant.used_quota_tokens / quotaTotal) * 100))
                      : 0;
                  const keyCount = keyCountByTenant.get(tenant.id) ?? 0;

                  return (
                    <tr
                      key={tenant.id}
                      className="hover:bg-[var(--bg-surface-hover)] transition-colors duration-120"
                    >
                      <td className="py-3 px-4">
                        <button
                          type="button"
                          onClick={() => setDetailTenantId(tenant.id)}
                          className="font-semibold text-[var(--text-primary)] hover:text-[var(--accent-brand-text)] transition-colors text-left cursor-pointer"
                        >
                          {tenant.name}
                        </button>
                      </td>
                      <td className="py-3 px-4 min-w-[200px]">
                        <div className="flex items-center justify-between text-xs tabular-nums">
                          <span className="font-medium text-[var(--text-primary)]">
                            {formatCompactTokens(tenant.used_quota_tokens)}
                          </span>
                          <span className="text-[var(--text-muted)]">
                            {quotaTotal === null ? "不限" : `/ ${formatCompactTokens(quotaTotal)}`}
                          </span>
                        </div>
                        {quotaTotal !== null ? (
                          <div className="mt-1.5 h-1.5 w-full rounded-full bg-[var(--bg-well)] shadow-[var(--shadow-inset-well)] overflow-hidden">
                            <div
                              className={`h-full rounded-full transition-[width] duration-300 ease-[var(--ease-out)] ${
                                pct >= 90 ? "bg-[var(--status-err)]" : "bg-[var(--accent-brand)]"
                              }`}
                              style={{ width: `${pct}%` }}
                            />
                          </div>
                        ) : null}
                      </td>
                      <td className="py-3 px-4 text-xs tabular-nums font-mono text-[var(--text-secondary)]">
                        {tenant.tpm_limit === 0 ? "不限" : formatNumber(tenant.tpm_limit)}
                      </td>
                      <td className="py-3 px-4 text-xs tabular-nums font-mono text-[var(--text-secondary)]">
                        {formatNumber(tenant.max_single_request_tokens)}
                      </td>
                      <td className="py-3 px-4">
                        <Link
                          to={`/keys?tenant_id=${encodeURIComponent(tenant.id)}`}
                          className="inline-flex items-center gap-1.5 text-xs font-medium font-mono tabular-nums text-[var(--accent-brand-text)] hover:underline"
                        >
                          <KeyRound className="h-3 w-3" />
                          {keyCount} 个密钥 →
                        </Link>
                      </td>
                      <td className="py-3 px-4">
                        <SwitchToggle
                          size="sm"
                          ariaLabel={`启用租户 ${tenant.name}`}
                          checked={tenant.status === "active"}
                          disabled={togglingId === tenant.id}
                          onCheckedChange={() => toggleStatusMutation.mutate(tenant)}
                        />
                      </td>
                      <td className="py-3 px-4 text-right">
                        <Button variant="secondary" size="sm" onClick={() => openEdit(tenant)}>
                          编辑配额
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

      {/* Tenant Create/Edit SlideOver */}
      <SlideOver
        open={drawerOpen}
        onOpenChange={setDrawerOpen}
        title={editingTenant ? `编辑租户：${editingTenant.name}` : "新建租户"}
        footer={
          <>
            <Button
              variant="secondary"
              size="sm"
              onClick={() => setDrawerOpen(false)}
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
              {editingTenant ? "保存修改" : "创建"}
            </Button>
          </>
        }
      >
        <form id="tenant-form" onSubmit={handleSubmit} className="space-y-4">
          <Field label="租户名称" htmlFor="tenant-name" required>
            <TextInput
              id="tenant-name"
              value={tName}
              onChange={(e) => setTName(e.target.value)}
              placeholder="acme-prod"
            />
          </Field>

          <div className="rounded-[var(--radius-sm)] border border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] p-3.5 space-y-3">
            <SwitchToggle
              id="tenant-unlimited-quota"
              checked={tUnlimited}
              onCheckedChange={setTUnlimited}
              label="不限总配额"
            />
            {!tUnlimited ? (
              <div className="space-y-2.5 pt-1">
                <Field label="总 Token 配额" htmlFor="tenant-total-quota" required>
                  <TextInput
                    id="tenant-total-quota"
                    type="number"
                    min={0}
                    value={tTotalQuota}
                    onChange={(e) => setTTotalQuota(e.target.value)}
                  />
                </Field>
                <div className="flex flex-wrap gap-1.5">
                  {quotaPresets.map((preset) => (
                    <button
                      key={preset.value}
                      type="button"
                      onClick={() => setTTotalQuota(preset.value)}
                      className={`px-2.5 py-1 rounded-[var(--radius-xs)] text-xs font-mono cursor-pointer transition-[background-color,box-shadow,transform,color] duration-150 active:scale-[0.97] ${
                        tTotalQuota === preset.value
                          ? "bg-[var(--accent-brand-soft)] ring-1 ring-inset ring-[var(--accent-brand)] text-[var(--accent-brand-text)] font-semibold"
                          : "gw-control-surface text-[var(--text-secondary)] hover:text-[var(--text-primary)]"
                      }`}
                    >
                      {preset.label}
                    </button>
                  ))}
                </div>
              </div>
            ) : null}
          </div>

          <Field label="每分钟 Token 上限 (TPM)" htmlFor="tenant-tpm" hint="0 表示不限" required>
            <TextInput
              id="tenant-tpm"
              type="number"
              min={0}
              value={tTpmLimit}
              onChange={(e) => setTTpmLimit(e.target.value)}
            />
          </Field>

          <Field label="单次最大 Token" htmlFor="tenant-max-single" required>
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
              <option value="active">启用</option>
              <option value="disabled">停用</option>
            </SelectInput>
          </Field>

          {tFormError ? (
            <div
              role="alert"
              className="gw-notice-in rounded-[var(--radius-sm)] border border-[var(--status-err-border)] bg-[var(--status-err-bg)] px-3 py-2 text-xs text-[var(--status-err)]"
            >
              {tFormError}
            </div>
          ) : null}
        </form>
      </SlideOver>

      {/* Tenant Cross-Entity Drill-Down Drawer */}
      <SlideOver
        open={detailTenant !== null}
        onOpenChange={(open) => {
          if (!open) setDetailTenantId(null);
        }}
        widthClass="max-w-xl"
        title={detailTenant ? detailTenant.name : "租户详情"}
        description={detailTenant ? `Tenant ID: ${detailTenant.id}` : undefined}
        footer={
          detailTenant ? (
            <>
              <Button variant="secondary" size="sm" onClick={() => setDetailTenantId(null)}>
                关闭
              </Button>
              <Button
                variant="primary"
                size="sm"
                onClick={() => {
                  const t = detailTenant;
                  setDetailTenantId(null);
                  openEdit(t);
                }}
              >
                编辑配额
              </Button>
            </>
          ) : undefined
        }
      >
        {detailTenant ? (
          <div className="space-y-5">
            {/* Quota & Status Summary Card */}
            <div className="rounded-[var(--radius-sm)] border border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] p-4 space-y-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <TenantStatusBadge status={detailTenant.status} />
                  <span className="text-xs font-mono text-[var(--text-muted)] tabular-nums">
                    TPM {detailTenant.tpm_limit === 0 ? "不限" : formatNumber(detailTenant.tpm_limit)} · 单次{" "}
                    {formatNumber(detailTenant.max_single_request_tokens)}
                  </span>
                </div>
                <SwitchToggle
                  size="sm"
                  ariaLabel={`详情切换租户 ${detailTenant.name} 状态`}
                  checked={detailTenant.status === "active"}
                  disabled={togglingId === detailTenant.id}
                  onCheckedChange={() => toggleStatusMutation.mutate(detailTenant)}
                />
              </div>

              <div className="space-y-1.5">
                <div className="flex items-center justify-between text-xs tabular-nums">
                  <span className="text-[var(--text-secondary)] font-medium">配额用量</span>
                  <span className="font-mono text-[var(--text-primary)]">
                    {formatCompactTokens(detailTenant.used_quota_tokens)}{" "}
                    <span className="text-[var(--text-muted)]">
                      {detailTenant.total_quota_tokens === null
                        ? "/ 不限"
                        : `/ ${formatCompactTokens(detailTenant.total_quota_tokens)}`}
                    </span>
                  </span>
                </div>
                {detailTenant.total_quota_tokens !== null && detailTenant.total_quota_tokens > 0 ? (
                  <div className="h-1.5 w-full rounded-full bg-[var(--bg-well)] shadow-[var(--shadow-inset-well)] overflow-hidden">
                    <div
                      className={`h-full rounded-full transition-[width] duration-300 ease-[var(--ease-out)] ${
                        detailTenant.used_quota_tokens / detailTenant.total_quota_tokens >= 0.9
                          ? "bg-[var(--status-err)]"
                          : "bg-[var(--accent-brand)]"
                      }`}
                      style={{
                        width: `${Math.min(
                          100,
                          Math.round(
                            (detailTenant.used_quota_tokens / detailTenant.total_quota_tokens) * 100,
                          ),
                        )}%`,
                      }}
                    />
                  </div>
                ) : null}
              </div>

              <div className="flex items-center justify-end pt-0.5">
                <Link
                  to={`/ledger?tenant_id=${encodeURIComponent(detailTenant.id)}`}
                  className="text-xs font-medium text-[var(--accent-brand-text)] hover:underline inline-flex items-center gap-1"
                >
                  <span>查看租户请求日志</span>
                  <ExternalLink className="h-3 w-3" />
                </Link>
              </div>
            </div>

            {/* Tenant Virtual Keys */}
            <section className="space-y-2.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h3 className="text-xs font-semibold text-[var(--text-primary)] m-0">
                  名下访问密钥 ({detailTenantKeys.length})
                </h3>
                <div className="flex items-center gap-3 text-xs">
                  <Link
                    to={`/keys?tenant_id=${encodeURIComponent(detailTenant.id)}`}
                    className="text-[var(--text-secondary)] hover:text-[var(--accent-brand-text)] transition-colors"
                  >
                    管理密钥
                  </Link>
                  <Link
                    to={`/keys?tenant_id=${encodeURIComponent(detailTenant.id)}&new=1`}
                    className="font-medium text-[var(--accent-brand-text)] hover:underline"
                  >
                    + 签发新密钥
                  </Link>
                </div>
              </div>

              {detailTenantKeys.length === 0 ? (
                <div className="rounded-[var(--radius-sm)] border border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] px-4 py-5 text-xs text-[var(--text-muted)] text-center space-y-2">
                  <div>该租户暂未签发任何访问密钥。</div>
                  <Link
                    to={`/keys?tenant_id=${encodeURIComponent(detailTenant.id)}&new=1`}
                    className="inline-block font-medium text-[var(--accent-brand-text)] hover:underline"
                  >
                    立即签发密钥 →
                  </Link>
                </div>
              ) : (
                <div className="rounded-[var(--radius-sm)] border border-[var(--border-hairline)] divide-y divide-[var(--border-hairline)] overflow-hidden">
                  {detailTenantKeys.map((vk) => {
                    const isRevoked = vk.status === "revoked";
                    return (
                      <div
                        key={vk.id}
                        className="px-3.5 py-2.5 flex flex-wrap items-center justify-between gap-3 bg-[var(--bg-surface)]"
                      >
                        <div className="min-w-0 space-y-1 flex-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="font-semibold text-xs text-[var(--text-primary)] truncate">
                              {vk.name}
                            </span>
                            <span className="font-mono text-[11px] text-[var(--text-muted)]">
                              {vk.key_prefix}•••
                            </span>
                            <VirtualKeyStatusBadge status={vk.status} />
                          </div>
                          <div className="text-[11px] text-[var(--text-muted)] font-mono tabular-nums truncate">
                            模型:{" "}
                            {vk.allowed_models.length === 0
                              ? "未授权"
                              : vk.allowed_models.join(", ")}{" "}
                            · RPM {vk.rpm_limit === 0 ? "不限" : `${vk.rpm_limit}/m`} ·{" "}
                            {vk.expires_at ? formatDateTime(vk.expires_at) : "永不过期"}
                          </div>
                        </div>

                        <div className="flex items-center gap-2 shrink-0">
                          <Link
                            to={`/ledger?virtual_key_id=${encodeURIComponent(vk.id)}`}
                            className="text-xs text-[var(--accent-brand-text)] hover:underline"
                          >
                            日志
                          </Link>
                          {!isRevoked ? (
                            <>
                              <SwitchToggle
                                size="sm"
                                ariaLabel={`详情切换密钥 ${vk.name} 状态`}
                                checked={vk.status === "active"}
                                disabled={togglingKeyId === vk.id}
                                onCheckedChange={() => toggleKeyMutation.mutate(vk)}
                              />
                              <Button
                                variant="ghost-danger"
                                size="sm"
                                onClick={() => {
                                  setRevokeKeyError(null);
                                  setRevokingKey(vk);
                                }}
                              >
                                吊销
                              </Button>
                            </>
                          ) : null}
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </section>
          </div>
        ) : null}
      </SlideOver>

      <ConfirmDialog
        open={revokingKey !== null}
        onOpenChange={(open) => {
          if (!open) {
            setRevokeKeyError(null);
            setRevokingKey(null);
          }
        }}
        title="确认吊销该访问密钥？"
        description={
          revokingKey
            ? `吊销 "${revokingKey.name}" (${revokingKey.key_prefix}•••) 后不可恢复。`
            : ""
        }
        confirmLabel="确认吊销"
        variant="danger"
        loading={revokeKeyMutation.isPending}
        error={revokeKeyError}
        onConfirm={() => {
          if (revokingKey) revokeKeyMutation.mutate(revokingKey);
        }}
      />
    </div>
  );
}

export default TenantsPage;
