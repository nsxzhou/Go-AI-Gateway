import { useMemo, useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { KeyRound, Plus, Users } from "lucide-react";
import { Link, useSearchParams } from "react-router-dom";
import { createTenant, listTenants, listVirtualKeys, updateTenant } from "../api/admin";
import { ApiClientError } from "../api/client";
import type { Tenant, TenantStatus } from "../api/types";
import { Badge } from "../components/ui/Badge";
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
import { SlideOver } from "../components/ui/SlideOver";
import { formatCompactTokens, formatNumber } from "../lib/format";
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
  const [statusFilter, setStatusFilter] = useState<TenantFilter>("all");
  const [togglingId, setTogglingId] = useState<string | null>(null);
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
        <div className="px-4 py-3 border-b border-[var(--border-hairline)] flex flex-wrap items-center justify-between gap-3">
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
              options={[
                { value: "all", label: "全部", count: counts.all },
                { value: "active", label: "启用", count: counts.active },
                { value: "disabled", label: "停用", count: counts.disabled },
              ]}
            />
          </div>

          <Button
            variant="primary"
            size="sm"
            icon={<Plus className="h-3.5 w-3.5" />}
            onClick={openCreate}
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
                    <span className="font-semibold text-[var(--text-primary)] truncate">
                      {tenant.name}
                    </span>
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
                    <Link to={`/keys?tenant_id=${encodeURIComponent(tenant.id)}`}>
                      <Badge tone="neutral" className="tabular-nums hover:brightness-95 transition">
                        <KeyRound className="h-3 w-3" />
                        {keyCount} 个密钥 →
                      </Badge>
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
                <tr className="border-b border-[var(--border-hairline)] bg-[var(--bg-well)]/70 text-xs text-[var(--text-muted)]">
                  <th className="py-2.5 px-4 font-semibold">租户</th>
                  <th className="py-2.5 px-4 font-semibold">额度用量</th>
                  <th className="py-2.5 px-4 font-semibold">TPM 上限</th>
                  <th className="py-2.5 px-4 font-semibold">单次上限</th>
                  <th className="py-2.5 px-4 font-semibold">访问密钥</th>
                  <th className="py-2.5 px-4 font-semibold">启用</th>
                  <th className="py-2.5 px-4 font-semibold text-right">操作</th>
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
                        <div className="font-semibold text-[var(--text-primary)]">{tenant.name}</div>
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
                        <Link to={`/keys?tenant_id=${encodeURIComponent(tenant.id)}`}>
                          <Badge tone="neutral" className="tabular-nums hover:brightness-95 transition">
                            <KeyRound className="h-3 w-3" />
                            {keyCount} 个密钥 →
                          </Badge>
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

          <div className="rounded-[var(--radius-sm)] gw-well p-3.5 space-y-3">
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
    </div>
  );
}

export default TenantsPage;
