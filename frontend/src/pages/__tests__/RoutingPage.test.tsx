import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as adminApi from "../../api/admin";
import { ApiClientError } from "../../api/client";
import { RoutingPage } from "../RoutingPage";

describe("RoutingPage", () => {
  beforeEach(() => {
    vi.spyOn(adminApi, "listModels").mockResolvedValue([
      {
        id: "m1",
        name: "gpt-4o-mini",
        enabled: true,
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
      },
    ]);
    vi.spyOn(adminApi, "listChannels").mockResolvedValue([
      {
        id: "c1",
        name: "openai-dual",
        base_url: "https://api.openai.com/v1",
        protocol_mode: "dual",
        api_key_mask: "sk-...1111",
        enabled: true,
        circuit_state: "closed",
        consecutive_failures: 0,
        open_until: null,
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
      },
      {
        id: "c2",
        name: "legacy-chat",
        base_url: "https://legacy.example.com/v1",
        protocol_mode: "chat_completions_only",
        api_key_mask: "sk-...2222",
        enabled: true,
        circuit_state: "half_open",
        consecutive_failures: 2,
        open_until: null,
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
      },
    ]);
    vi.spyOn(adminApi, "listRoutes").mockResolvedValue([
      {
        id: "r1",
        model_id: "m1",
        channel_id: "c1",
        priority: 0,
        weight: 75,
        upstream_model: "",
        enabled: true,
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
      },
      {
        id: "r2",
        model_id: "m1",
        channel_id: "c2",
        priority: 0,
        weight: 25,
        upstream_model: "gpt-4o-mini-2024",
        enabled: true,
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
      },
    ]);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("renders priority-grouped routes with computed weight shares and translation hint", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter>
          <RoutingPage />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(await screen.findByText("Priority 0")).toBeInTheDocument();
    expect(screen.getByText("75%")).toBeInTheDocument();
    expect(screen.getByText("25%")).toBeInTheDocument();
    expect(screen.getByText(/自动翻译 \/v1\/responses/)).toBeInTheDocument();
    expect(screen.getByText("Half-Open")).toBeInTheDocument();
  });

  it("shows error feedback for toggle model, delete route, and reset circuit failures", async () => {
    vi.spyOn(adminApi, "updateModel").mockRejectedValue(
      new ApiClientError(500, "internal_error", "更新模型状态失败"),
    );
    vi.spyOn(adminApi, "deleteRoute").mockRejectedValue(
      new ApiClientError(409, "conflict", "删除 Route 被拒绝"),
    );
    vi.spyOn(adminApi, "resetChannelCircuit").mockRejectedValue(
      new ApiClientError(502, "redis_error", "Redis 广播重置失败"),
    );

    const user = userEvent.setup();
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter>
          <RoutingPage />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    await user.click(await screen.findByRole("button", { name: "禁用 Model" }));
    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("更新模型状态失败"));

    const deleteButtons = screen.getAllByRole("button", { name: "删除" });
    await user.click(deleteButtons[0]);
    await user.click(await screen.findByRole("button", { name: "确认删除" }));
    expect(await screen.findByText("删除 Route 被拒绝")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "取消" }));

    await user.click(screen.getByRole("button", { name: /Channel 基础设施/ }));
    const resetButtons = await screen.findAllByRole("button", { name: "重置熔断" });
    await user.click(resetButtons[0]);
    expect(await screen.findByRole("alert")).toHaveTextContent("Redis 广播重置失败");
  });
});
