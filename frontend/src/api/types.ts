/** Standard response envelopes matching docs/subsystems/data-model-and-api.md */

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

/** Domain enums & read-only entity views aligned with backend/internal/domain */

export type TenantStatus = "active" | "disabled";
export type VirtualKeyStatus = "active" | "disabled" | "revoked";
export type ProtocolMode = "chat_completions_only" | "responses_only" | "dual";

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
  protocol_mode: ProtocolMode;
  api_key_mask: string;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export interface Route {
  id: string;
  model_id: string;
  channel_id: string;
  priority: number;
  weight: number;
  upstream_model: string;
  enabled: boolean;
  created_at: string;
  updated_at: string;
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
