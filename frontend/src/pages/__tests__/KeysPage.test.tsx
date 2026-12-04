import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as adminApi from "../../api/admin";
import { ApiClientError } from "../../api/client";
import type { CreatedVirtualKey, Tenant } from "../../api/types";
import { KeysPage } from "../KeysPage";

const sampleTenant: Tenant = {
  id: "11111111-1111-1111-1111-111111111111",
  name: "acme-prod",
  total_quota_tokens: 500000,
  used_quota_tokens: 125000,
  tpm_limit: 60000,
  max_single_request_tokens: 4096,
  status: "active",
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-01T00:00:00Z",
};

function renderKeysPage(initialEntry = "/keys") {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[initialEntry]}>
        <KeysPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("KeysPage", () => {
  beforeEach(() => {
    window.sessionStorage.clear();
    window.localStorage.clear();
    vi.spyOn(adminApi, "listTenants").mockResolvedValue([sampleTenant]);
    vi.spyOn(adminApi, "listModels").mockResolvedValue([
      {
        id: "22222222-2222-2222-2222-222222222222",
        name: "gpt-4o-mini",
        enabled: true,
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
      },
    ]);
    vi.spyOn(adminApi, "listVirtualKeys").mockResolvedValue([]);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("reveals one-time secret_key and persists Playground keyring only in sessionStorage", async () => {
    const createdVK: CreatedVirtualKey = {
      id: "33333333-3333-3333-3333-333333333333",
      tenant_id: sampleTenant.id,
      name: "dev-key",
      key_prefix: "gw-vk-ab12",
      allowed_models: ["*"],
      rpm_limit: 0,
      status: "active",
      expires_at: null,
      created_at: "2026-12-01T00:00:00Z",
      updated_at: "2026-12-01T00:00:00Z",
      secret_key: "gw-vk-secret-one-time-plaintext",
    };
    vi.spyOn(adminApi, "createVirtualKey").mockResolvedValue(createdVK);
    const user = userEvent.setup();

    renderKeysPage();

    await user.click(await screen.findByRole("button", { name: "签发密钥" }));
    await user.type(await screen.findByLabelText(/密钥名称/), "dev-key");
    await user.click(screen.getByRole("button", { name: "确认签发" }));

    expect(await screen.findByText("gw-vk-secret-one-time-plaintext")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /带入调试台/ }));

    expect(window.sessionStorage.getItem("gw.playground.virtual_key")).toBe(
      "gw-vk-secret-one-time-plaintext",
    );
    expect(window.sessionStorage.getItem("gw.playground.keys.v1")).toContain(
      "gw-vk-secret-one-time-plaintext",
    );
    expect(window.localStorage.getItem("gw.playground.virtual_key")).toBeNull();
    expect(window.localStorage.getItem("gw.playground.keys.v1")).toBeNull();
  });

  it("toggles key status inline and displays backend error inside ConfirmDialog on revoke failure", async () => {
    const activeKey = {
      id: "33333333-3333-3333-3333-333333333333",
      tenant_id: sampleTenant.id,
      name: "prod-key",
      key_prefix: "gw-vk-prod",
      allowed_models: ["*"],
      rpm_limit: 0,
      status: "active" as const,
      expires_at: null,
      created_at: "2026-12-01T00:00:00Z",
      updated_at: "2026-12-01T00:00:00Z",
    };
    vi.spyOn(adminApi, "listVirtualKeys").mockResolvedValue([activeKey]);
    const updateSpy = vi.spyOn(adminApi, "updateVirtualKey").mockResolvedValue({
      ...activeKey,
      status: "disabled",
    });
    vi.spyOn(adminApi, "revokeVirtualKey").mockRejectedValue(
      new ApiClientError(500, "internal_error", "数据库吊销操作超时"),
    );
    const user = userEvent.setup();

    renderKeysPage();

    await user.click(await screen.findByRole("switch", { name: "启用密钥 prod-key" }));
    await waitFor(() =>
      expect(updateSpy).toHaveBeenCalledWith(activeKey.id, { status: "disabled" }),
    );

    await user.click(screen.getByRole("button", { name: "吊销" }));
    await user.click(await screen.findByRole("button", { name: "确认吊销" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("数据库吊销操作超时");
  });
});
