import type {
  CircuitState,
  ProtocolMode,
  TenantStatus,
  VirtualKeyStatus,
} from "../api/types";

export const DOMAIN_TERM_LABELS = {
  model: "对外模型",
  primaryRoute: "主用线路",
  backupRoute: "备用线路",
  upstreamModel: "模型重定向",
  virtualKey: "访问密钥",
  ledgerEntry: "调用日志",
  playground: "在线测试",
  channel: "渠道",
  tenant: "租户",
  quota: "配额",
} as const;

export const CIRCUIT_STATE_LABELS: Record<CircuitState, string> = {
  closed: "正常",
  half_open: "半开探测",
  open: "已熔断",
};

export const PROTOCOL_MODE_LABELS: Record<ProtocolMode, string> = {
  dual: "双协议",
  chat_completions_only: "仅 Chat",
  responses_only: "仅 Responses",
};

export const TENANT_STATUS_LABELS: Record<TenantStatus, string> = {
  active: "启用",
  disabled: "停用",
};

export const VIRTUAL_KEY_STATUS_LABELS: Record<VirtualKeyStatus, string> = {
  active: "启用",
  disabled: "停用",
  revoked: "已吊销",
};
