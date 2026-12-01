import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as adminApi from "../../api/admin";
import { ApiClientError } from "../../api/client";
import type { CreatedVirtualKey, Tenant } from "../../api/types";
import { TenantsPage } from "../TenantsPage";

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

function renderTenantsPage() {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <TenantsPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("TenantsPage", () => {
  beforeEach(() => {
    window.sessionStorage.clear();
    window.localStorage.clear();
    vi.spyOn(adminApi, "listTenants").mockResolvedValue([sampleTenant]);
    vi.spyOn(adminApi, "listVirtualKeys").mockResolvedValue([]);
    vi.spyOn(adminApi, "listModels").mockResolvedValue([
      {
        id: "22222222-2222-2222-2222-222222222222",
        name: "gpt-4o-mini",
        enabled: true,
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
      },
    ]);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("submits explicit null when toggling Tenant unlimited quota in PATCH update", async () => {
    const updateSpy = vi.spyOn(adminApi, "updateTenant").mockResolvedValue({
      ...sampleTenant,
      total_quota_tokens: null,
    });
    const user = userEvent.setup();

    renderTenantsPage();

    await screen.findByRole("button", { name: "配置 Tenant 配额" });
    await user.click(screen.getByRole("button", { name: "配置 Tenant 配额" }));

    const unlimitedSwitch = await screen.findByRole("switch", {
      name: /不限长期总额度/,
    });
    expect(unlimitedSwitch).toHaveAttribute("aria-checked", "false");

    await user.click(unlimitedSwitch);
    expect(unlimitedSwitch).toHaveAttribute("aria-checked", "true");

    await user.click(screen.getByRole("button", { name: "保存修改" }));

    await waitFor(() => expect(updateSpy).toHaveBeenCalledTimes(1));
    expect(updateSpy).toHaveBeenCalledWith(sampleTenant.id, {
      name: "acme-prod",
      total_quota_tokens: null,
      tpm_limit: 60000,
      max_single_request_tokens: 4096,
      status: "active",
    });
  });

  it("reveals one-time secret_key once and stores Playground handoff only in sessionStorage", async () => {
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

    renderTenantsPage();

    await screen.findByRole("button", { name: "签发 Virtual Key" });
    await user.click(screen.getByRole("button", { name: "签发 Virtual Key" }));

    await user.type(await screen.findByLabelText(/密钥名称/), "dev-key");
    await user.click(screen.getByRole("button", { name: "确认签发" }));

    expect(
      await screen.findByText("gw-vk-secret-one-time-plaintext"),
    ).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /带入 Playground 测试/ }));

    expect(window.sessionStorage.getItem("gw.playground.virtual_key")).toBe(
      "gw-vk-secret-one-time-plaintext",
    );
    expect(window.localStorage.getItem("gw.playground.virtual_key")).toBeNull();
  });

  it("displays backend error inside ConfirmDialog when revoking Virtual Key fails", async () => {
    vi.spyOn(adminApi, "listVirtualKeys").mockResolvedValue([
      {
        id: "33333333-3333-3333-3333-333333333333",
        tenant_id: sampleTenant.id,
        name: "prod-key",
        key_prefix: "gw-vk-prod",
        allowed_models: ["*"],
        rpm_limit: 0,
        status: "active",
        expires_at: null,
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
      },
    ]);
    vi.spyOn(adminApi, "revokeVirtualKey").mockRejectedValue(
      new ApiClientError(500, "internal_error", "数据库吊销操作超时"),
    );
    const user = userEvent.setup();

    renderTenantsPage();

    await user.click(await screen.findByRole("button", { name: "吊销" }));
    await user.click(await screen.findByRole("button", { name: "确认吊销" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("数据库吊销操作超时");
  });
});
