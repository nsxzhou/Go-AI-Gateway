import { describe, expect, it } from "vitest";
import {
  CIRCUIT_STATE_LABELS,
  DOMAIN_TERM_LABELS,
  PROTOCOL_MODE_LABELS,
  TENANT_STATUS_LABELS,
  VIRTUAL_KEY_STATUS_LABELS,
} from "../domainCopy";

describe("domainCopy canonical Chinese console mapping", () => {
  it("maps every CircuitState, ProtocolMode, TenantStatus, and VirtualKeyStatus", () => {
    expect(CIRCUIT_STATE_LABELS).toEqual({
      closed: "正常",
      half_open: "半开探测",
      open: "已熔断",
    });
    expect(PROTOCOL_MODE_LABELS).toEqual({
      dual: "双协议",
      chat_completions_only: "仅 Chat",
      responses_only: "仅 Responses",
    });
    expect(TENANT_STATUS_LABELS).toEqual({
      active: "启用",
      disabled: "停用",
    });
    expect(VIRTUAL_KEY_STATUS_LABELS).toEqual({
      active: "启用",
      disabled: "停用",
      revoked: "已吊销",
    });
  });

  it("avoids ambiguous token/key translations in console domain labels", () => {
    expect(DOMAIN_TERM_LABELS.virtualKey).toBe("访问密钥");
    expect(DOMAIN_TERM_LABELS.model).toBe("对外模型");
    expect(DOMAIN_TERM_LABELS.ledgerEntry).toBe("调用日志");
    expect(DOMAIN_TERM_LABELS.playground).toBe("在线测试");
    expect(Object.values(DOMAIN_TERM_LABELS).every((v) => v.length > 0)).toBe(true);
  });
});
