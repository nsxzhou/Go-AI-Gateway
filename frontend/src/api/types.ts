/** Standard response envelopes aligned with backend/internal/admin/types.go */

export interface ApiEnvelope<T> {
  data: T;
}

export interface PaginationMeta {
  total: number;
  page: number;
  page_size: number;
}

export interface PaginatedEnvelope<T> {
  data: T[];
  meta: PaginationMeta;
}

export interface ApiErrorDetail {
  code: string;
  message: string;
}

export interface ApiErrorEnvelope {
  error: ApiErrorDetail;
}

/** Admin session & health probe contracts */

export interface AdminUserIdentity {
  id: string;
  username: string;
  expires_at: string;
}

export interface LoginResponse {
  user: {
    id: string;
    username: string;
  };
  expires_at: string;
}

export interface ReadyzStatus {
  status: "ready" | "not_ready";
  reason?: string;
}

/** Domain enums & read-only entity views aligned with backend/internal/admin/types.go */

export type TenantStatus = "active" | "disabled";
export type VirtualKeyStatus = "active" | "disabled" | "revoked";
export type ProtocolMode = "chat_completions_only" | "responses_only" | "dual";
export type CircuitState = "closed" | "open" | "half_open";
export type DashboardWindow = "1h" | "24h" | "7d";

export interface Tenant {
  id: string;
  name: string;
  total_quota_tokens: number | null;
  used_quota_tokens: number;
  tpm_limit: number;
  max_single_request_tokens: number;
  status: TenantStatus;
  created_at: string;
  updated_at: string;
}

export interface VirtualKey {
  id: string;
  tenant_id: string;
  name: string;
  key_prefix: string;
  allowed_models: string[];
  rpm_limit: number;
  status: VirtualKeyStatus;
  expires_at: string | null;
  created_at: string;
  updated_at: string;
}

export interface CreatedVirtualKey extends VirtualKey {
  secret_key: string;
}

export interface Model {
  id: string;
  name: string;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export interface Channel {
  id: string;
  name: string;
  base_url: string;
  api_key_mask: string;
  enabled: boolean;
  circuit_state: CircuitState;
  consecutive_failures: number;
  open_until: string | null;
  created_at: string;
  updated_at: string;
}

export interface Route {
  id: string;
  model_id: string;
  channel_id: string;
  protocol_mode: ProtocolMode;
  priority: number;
  weight: number;
  upstream_model: string;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export interface UpstreamModel {
  id: string;
  owned_by: string;
  created: number;
}

export interface UpstreamModelsResult {
  channel_id: string;
  models: UpstreamModel[];
}

export interface ImportChannelModelsResult {
  channel_id: string;
  created_models: number;
  reused_models: number;
  created_routes: number;
  skipped_routes: number;
  routes: Route[];
}

export interface LedgerEntry {
  id: string;
  request_id: string;
  tenant_id: string;
  virtual_key_id: string;
  model_id: string | null;
  channel_id: string | null;
  endpoint: string;
  upstream_model: string;
  stream: boolean;
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
  usage_estimated: boolean;
  http_status: number;
  ttft_ms: number;
  duration_ms: number;
  error_code: string;
  created_at: string;
}

export interface LedgerRow extends LedgerEntry {
  tenant_name: string;
  virtual_key_name: string;
  key_prefix: string;
  model_name: string;
  channel_name: string;
}

export interface DashboardSummaryMetrics {
  total_requests: number;
  success_requests: number;
  error_requests: number;
  success_rate: number;
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
  p95_ttft_ms: number;
  p99_ttft_ms: number;
  p95_duration_ms: number;
  p99_duration_ms: number;
}

export interface DashboardSeriesPoint {
  bucket_start: string;
  requests: number;
  errors: number;
  total_tokens: number;
  p95_ttft_ms: number;
  p95_duration_ms: number;
}

export interface DashboardSummary {
  window: DashboardWindow;
  summary: DashboardSummaryMetrics;
  series: DashboardSeriesPoint[];
  channels: Channel[];
}

/** Control-plane mutation payloads */

export interface CreateTenantInput {
  name: string;
  total_quota_tokens: number | null;
  tpm_limit: number;
  max_single_request_tokens?: number;
  status?: TenantStatus;
}

export interface UpdateTenantInput {
  name?: string;
  total_quota_tokens?: number | null;
  tpm_limit?: number;
  max_single_request_tokens?: number;
  status?: TenantStatus;
}

export interface CreateVirtualKeyInput {
  tenant_id: string;
  name: string;
  allowed_models: string[];
  rpm_limit: number;
  status?: Exclude<VirtualKeyStatus, "revoked">;
  expires_at: string | null;
}

export interface UpdateVirtualKeyInput {
  name?: string;
  allowed_models?: string[];
  rpm_limit?: number;
  status?: Exclude<VirtualKeyStatus, "revoked">;
  expires_at?: string | null;
}

export interface CreateModelInput {
  name: string;
  enabled?: boolean;
}

export interface UpdateModelInput {
  name?: string;
  enabled?: boolean;
}

export interface CreateChannelInput {
  name: string;
  base_url: string;
  api_key: string;
  enabled?: boolean;
}

export interface UpdateChannelInput {
  name?: string;
  base_url?: string;
  api_key?: string;
  enabled?: boolean;
}

export interface CreateRouteInput {
  model_id: string;
  channel_id: string;
  protocol_mode?: ProtocolMode;
  priority?: number;
  weight?: number;
  upstream_model?: string;
  enabled?: boolean;
}

export interface UpdateRouteInput {
  protocol_mode?: ProtocolMode;
  priority?: number;
  weight?: number;
  upstream_model?: string;
  enabled?: boolean;
}

export interface ImportChannelModelItemInput {
  model_name: string;
  upstream_model?: string;
  protocol_mode: ProtocolMode;
  priority?: number;
  weight?: number;
  enabled?: boolean;
}

export interface ImportChannelModelsInput {
  items: ImportChannelModelItemInput[];
}

export interface LedgerQueryFilter {
  tenant_id?: string;
  virtual_key_id?: string;
  model?: string;
  status?: string;
  from?: string;
  to?: string;
  page?: number;
  page_size?: number;
}

/** Data-plane OpenAI & Playground contracts */

export interface OpenAIModelItem {
  id: string;
  object: string;
  created: number;
  owned_by: string;
}

export interface OpenAIModelListResponse {
  object: string;
  data: OpenAIModelItem[];
}

export interface OpenAIErrorEnvelope {
  error: {
    message: string;
    type: string;
    param: string | null;
    code: string | null;
  };
}

export type PlaygroundEndpoint = "/v1/chat/completions" | "/v1/responses";

export interface PlaygroundChatTurn {
  id: string;
  role: "user" | "assistant";
  content: string;
}

export interface PlaygroundUsage {
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
}
