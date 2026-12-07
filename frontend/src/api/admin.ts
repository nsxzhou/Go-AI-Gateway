import { apiRequest } from "./client";
import type {
  AdminUserIdentity,
  ApiEnvelope,
  Channel,
  CreateChannelInput,
  CreatedVirtualKey,
  CreateModelInput,
  CreateRouteInput,
  CreateTenantInput,
  CreateVirtualKeyInput,
  DashboardSummary,
  DashboardWindow,
  ImportChannelModelsInput,
  ImportChannelModelsResult,
  LedgerQueryFilter,
  LedgerRow,
  LoginResponse,
  Model,
  PaginatedEnvelope,
  ReadyzStatus,
  Route,
  Tenant,
  UpdateChannelInput,
  UpdateModelInput,
  UpdateRouteInput,
  UpdateTenantInput,
  UpdateVirtualKeyInput,
  UpstreamModelsResult,
  VirtualKey,
} from "./types";

export async function loginAdmin(username: string, password: string): Promise<LoginResponse> {
  const res = await apiRequest<ApiEnvelope<LoginResponse>>("/admin/v1/auth/login", {
    method: "POST",
    body: { username, password },
    suppressUnauthorized: true,
  });
  return res.data;
}

export async function logoutAdmin(): Promise<void> {
  await apiRequest<ApiEnvelope<{ logged_out: boolean }>>("/admin/v1/auth/logout", {
    method: "POST",
    suppressUnauthorized: true,
  });
}

export async function fetchAdminMe(): Promise<AdminUserIdentity> {
  const res = await apiRequest<ApiEnvelope<AdminUserIdentity>>("/admin/v1/auth/me", {
    suppressUnauthorized: true,
  });
  return res.data;
}

export async function fetchReadyz(signal?: AbortSignal): Promise<ReadyzStatus> {
  try {
    const res = await fetch("/readyz", { signal, cache: "no-store" });
    const data = (await res.json()) as Partial<ReadyzStatus>;
    if (data.status === "ready" || data.status === "not_ready") {
      return { status: data.status, reason: data.reason };
    }
    return { status: res.ok ? "ready" : "not_ready", reason: `http_${res.status}` };
  } catch (err) {
    if (err instanceof DOMException && err.name === "AbortError") {
      throw err;
    }
    return { status: "not_ready", reason: "unreachable" };
  }
}

export async function fetchDashboardSummary(window: DashboardWindow): Promise<DashboardSummary> {
  const res = await apiRequest<ApiEnvelope<DashboardSummary>>("/admin/v1/dashboard/summary", {
    query: { window },
  });
  return res.data;
}

export async function listTenants(): Promise<Tenant[]> {
  const res = await apiRequest<ApiEnvelope<Tenant[]>>("/admin/v1/tenants");
  return res.data;
}

export async function createTenant(input: CreateTenantInput): Promise<Tenant> {
  const res = await apiRequest<ApiEnvelope<Tenant>>("/admin/v1/tenants", {
    method: "POST",
    body: input,
  });
  return res.data;
}

export async function updateTenant(id: string, input: UpdateTenantInput): Promise<Tenant> {
  const res = await apiRequest<ApiEnvelope<Tenant>>(`/admin/v1/tenants/${id}`, {
    method: "PATCH",
    body: input,
  });
  return res.data;
}

export async function listVirtualKeys(tenantId?: string): Promise<VirtualKey[]> {
  const res = await apiRequest<ApiEnvelope<VirtualKey[]>>("/admin/v1/virtual-keys", {
    query: tenantId ? { tenant_id: tenantId } : undefined,
  });
  return res.data;
}

export async function createVirtualKey(input: CreateVirtualKeyInput): Promise<CreatedVirtualKey> {
  const res = await apiRequest<ApiEnvelope<CreatedVirtualKey>>("/admin/v1/virtual-keys", {
    method: "POST",
    body: input,
  });
  return res.data;
}

export async function updateVirtualKey(id: string, input: UpdateVirtualKeyInput): Promise<VirtualKey> {
  const res = await apiRequest<ApiEnvelope<VirtualKey>>(`/admin/v1/virtual-keys/${id}`, {
    method: "PATCH",
    body: input,
  });
  return res.data;
}

export async function revokeVirtualKey(id: string): Promise<VirtualKey> {
  const res = await apiRequest<ApiEnvelope<VirtualKey>>(`/admin/v1/virtual-keys/${id}`, {
    method: "DELETE",
  });
  return res.data;
}

export async function listModels(): Promise<Model[]> {
  const res = await apiRequest<ApiEnvelope<Model[]>>("/admin/v1/models");
  return res.data;
}

export async function createModel(input: CreateModelInput): Promise<Model> {
  const res = await apiRequest<ApiEnvelope<Model>>("/admin/v1/models", {
    method: "POST",
    body: input,
  });
  return res.data;
}

export async function updateModel(id: string, input: UpdateModelInput): Promise<Model> {
  const res = await apiRequest<ApiEnvelope<Model>>(`/admin/v1/models/${id}`, {
    method: "PATCH",
    body: input,
  });
  return res.data;
}

export async function listChannels(): Promise<Channel[]> {
  const res = await apiRequest<ApiEnvelope<Channel[]>>("/admin/v1/channels");
  return res.data;
}

export async function createChannel(input: CreateChannelInput): Promise<Channel> {
  const res = await apiRequest<ApiEnvelope<Channel>>("/admin/v1/channels", {
    method: "POST",
    body: input,
  });
  return res.data;
}

export async function updateChannel(id: string, input: UpdateChannelInput): Promise<Channel> {
  const payload: UpdateChannelInput = { ...input };
  if (payload.api_key !== undefined && payload.api_key.trim() === "") {
    delete payload.api_key;
  }
  const res = await apiRequest<ApiEnvelope<Channel>>(`/admin/v1/channels/${id}`, {
    method: "PATCH",
    body: payload,
  });
  return res.data;
}

export async function resetChannelCircuit(id: string): Promise<Channel> {
  const res = await apiRequest<ApiEnvelope<Channel>>(`/admin/v1/channels/${id}/circuit/reset`, {
    method: "POST",
  });
  return res.data;
}

export async function fetchChannelUpstreamModels(
  id: string,
  signal?: AbortSignal,
): Promise<UpstreamModelsResult> {
  const res = await apiRequest<ApiEnvelope<UpstreamModelsResult>>(
    `/admin/v1/channels/${id}/upstream-models`,
    { signal },
  );
  return res.data;
}

export async function importChannelModels(
  id: string,
  input: ImportChannelModelsInput,
): Promise<ImportChannelModelsResult> {
  const res = await apiRequest<ApiEnvelope<ImportChannelModelsResult>>(
    `/admin/v1/channels/${id}/models/import`,
    {
      method: "POST",
      body: input,
    },
  );
  return res.data;
}

export async function listRoutes(modelId?: string): Promise<Route[]> {
  const res = await apiRequest<ApiEnvelope<Route[]>>("/admin/v1/routes", {
    query: modelId ? { model_id: modelId } : undefined,
  });
  return res.data;
}

export async function createRoute(input: CreateRouteInput): Promise<Route> {
  const res = await apiRequest<ApiEnvelope<Route>>("/admin/v1/routes", {
    method: "POST",
    body: input,
  });
  return res.data;
}

export async function updateRoute(id: string, input: UpdateRouteInput): Promise<Route> {
  const res = await apiRequest<ApiEnvelope<Route>>(`/admin/v1/routes/${id}`, {
    method: "PATCH",
    body: input,
  });
  return res.data;
}

export async function deleteRoute(id: string): Promise<void> {
  await apiRequest<ApiEnvelope<{ deleted: boolean; id: string }>>(`/admin/v1/routes/${id}`, {
    method: "DELETE",
  });
}

export async function listLedger(filter: LedgerQueryFilter): Promise<PaginatedEnvelope<LedgerRow>> {
  return apiRequest<PaginatedEnvelope<LedgerRow>>("/admin/v1/ledger", {
    query: {
      tenant_id: filter.tenant_id,
      virtual_key_id: filter.virtual_key_id,
      model: filter.model,
      status: filter.status,
      from: filter.from,
      to: filter.to,
      page: filter.page,
      page_size: filter.page_size,
    },
  });
}
