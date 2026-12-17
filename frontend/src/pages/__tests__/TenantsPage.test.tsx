import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as adminApi from "../../api/admin";
import type { Tenant } from "../../api/types";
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
    vi.spyOn(adminApi, "listVirtualKeys").mockResolvedValue([
      {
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
      },
    ]);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("supports quota presets and submits explicit null when toggling unlimited quota", async () => {
    const updateSpy = vi.spyOn(adminApi, "updateTenant").mockResolvedValue({
      ...sampleTenant,
      total_quota_tokens: null,
    });
    const user = userEvent.setup();

    renderTenantsPage();

    expect(await screen.findByRole("link", { name: /1 个密钥/ })).toHaveAttribute(
      "href",
      `/keys?tenant_id=${sampleTenant.id}`,
    );

    await user.click(screen.getByRole("button", { name: "编辑配额" }));

    await user.click(await screen.findByRole("button", { name: "1M" }));
    expect(screen.getByLabelText(/总 Token 配额/)).toHaveValue(1000000);

    const unlimitedSwitch = screen.getByRole("switch", { name: "不限总配额" });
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

  it("toggles tenant status inline via row SwitchToggle", async () => {
    const updateSpy = vi.spyOn(adminApi, "updateTenant").mockResolvedValue({
      ...sampleTenant,
      status: "disabled",
    });
    const user = userEvent.setup();

    renderTenantsPage();

    const rowSwitch = await screen.findByRole("switch", { name: "启用租户 acme-prod" });
    await user.click(rowSwitch);

    await waitFor(() =>
      expect(updateSpy).toHaveBeenCalledWith(sampleTenant.id, { status: "disabled" }),
    );
  });

  it("displays canonical 配额用量 column and opens cross-entity drill-down drawer for tenant keys", async () => {
    const user = userEvent.setup();
    renderTenantsPage();

    expect(await screen.findByText("配额用量")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "acme-prod" }));

    expect(await screen.findByText("名下访问密钥 (1)")).toBeInTheDocument();
    expect(screen.getByText("dev-key")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /\+ 签发新密钥/ })).toHaveAttribute(
      "href",
      `/keys?tenant_id=${sampleTenant.id}&new=1`,
    );
  });
});
