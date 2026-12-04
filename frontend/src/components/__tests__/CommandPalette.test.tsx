import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as adminApi from "../../api/admin";
import { CommandPalette } from "../CommandPalette";

describe("CommandPalette", () => {
  beforeEach(() => {
    vi.spyOn(adminApi, "listChannels").mockResolvedValue([
      {
        id: "c1",
        name: "openai-east-01",
        base_url: "https://api.openai.com/v1",
        protocol_mode: "dual",
        api_key_mask: "sk-...9a2f",
        enabled: true,
        circuit_state: "closed",
        consecutive_failures: 0,
        open_until: null,
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
      },
    ]);
    vi.spyOn(adminApi, "listModels").mockResolvedValue([]);
    vi.spyOn(adminApi, "listTenants").mockResolvedValue([]);
    vi.spyOn(adminApi, "listVirtualKeys").mockResolvedValue([]);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("filters dynamic channels and navigates on selection", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const onOpenChange = vi.fn();
    const user = userEvent.setup();

    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={["/dashboard"]}>
          <Routes>
            <Route path="/dashboard" element={<div>DASHBOARD</div>} />
            <Route path="/channels" element={<div>CHANNELS_TARGET</div>} />
          </Routes>
          <CommandPalette open onOpenChange={onOpenChange} />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    const input = screen.getByPlaceholderText(/搜索页面/);
    await user.type(input, "openai-east");
    await user.click(await screen.findByText("openai-east-01"));

    expect(onOpenChange).toHaveBeenCalledWith(false);
    expect(await screen.findByText("CHANNELS_TARGET")).toBeInTheDocument();
  });
});
