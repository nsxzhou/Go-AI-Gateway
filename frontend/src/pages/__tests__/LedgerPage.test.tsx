import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as adminApi from "../../api/admin";
import { LedgerPage } from "../LedgerPage";

describe("LedgerPage", () => {
  beforeEach(() => {
    vi.spyOn(adminApi, "listTenants").mockResolvedValue([
      {
        id: "t1",
        name: "acme-prod",
        status: "active",
        total_quota_tokens: 1000000,
        used_quota_tokens: 2000,
        tpm_limit: 50000,
        max_single_request_tokens: 4096,
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
      },
    ]);
    vi.spyOn(adminApi, "listVirtualKeys").mockResolvedValue([]);
    vi.spyOn(adminApi, "listLedger").mockResolvedValue({
      data: [
        {
          id: "l1",
          request_id: "req-present-1",
          tenant_id: "t1",
          virtual_key_id: "vk1",
          model_id: "m1",
          channel_id: "c1",
          endpoint: "/v1/responses",
          upstream_model: "gpt-4o-mini-2024",
          stream: true,
          input_tokens: 120,
          output_tokens: 45,
          total_tokens: 165,
          usage_estimated: true,
          http_status: 200,
          ttft_ms: 210,
          duration_ms: 820,
          error_code: "",
          created_at: "2026-12-01T10:00:00Z",
          tenant_name: "acme-prod",
          virtual_key_name: "prod-key",
          key_prefix: "gw_live_ab",
          model_name: "gpt-4o-mini",
          channel_name: "openai-dual",
        },
      ],
      meta: { total: 1, page: 1, page_size: 20 },
    });
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("renders full endpoint and estimated token breakdown, and warns when highlight request is missing", async () => {
    const user = userEvent.setup();
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={["/ledger?highlight=req-missing-999"]}>
          <LedgerPage />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(await screen.findByText("未在当前页定位到请求")).toBeInTheDocument();
    expect(screen.getByText("req-missing-999")).toBeInTheDocument();
    expect(screen.getByText(/\/v1\/responses/)).toBeInTheDocument();
    expect(screen.getByText("估算")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "查看全部记录" }));
    await waitFor(() =>
      expect(screen.queryByText("未在当前页定位到请求")).not.toBeInTheDocument(),
    );
  });

  it("initializes filters from URL query params and navigates to Playground replay from detail drawer", async () => {
    const user = userEvent.setup();
    const listLedgerSpy = vi.spyOn(adminApi, "listLedger");
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });

    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={["/ledger?status=5xx&model=gpt-4o-mini"]}>
          <Routes>
            <Route path="/ledger" element={<LedgerPage />} />
            <Route path="/playground" element={<div>PLAYGROUND_REPLAY_TARGET</div>} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    await waitFor(() =>
      expect(listLedgerSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          status: "5xx",
          model: "gpt-4o-mini",
          page: 1,
          page_size: 20,
        }),
      ),
    );

    await user.click(await screen.findByText("req-present-1"));
    expect(await screen.findByText(/耗时分段/)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /在 Playground 重放/ }));
    expect(await screen.findByText("PLAYGROUND_REPLAY_TARGET")).toBeInTheDocument();
  });
});
