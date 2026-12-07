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
        api_key_mask: "sk-...2222",
        enabled: true,
        circuit_state: "half_open",
        consecutive_failures: 2,
        open_until: null,
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
      },
      {
        id: "c3",
        name: "backup-relay",
        base_url: "https://backup.example.com/v1",
        api_key_mask: "sk-...3333",
        enabled: true,
        circuit_state: "closed",
        consecutive_failures: 0,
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
        protocol_mode: "dual",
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
        protocol_mode: "chat_completions_only",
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

  it("renders priority-grouped routes with weight shares, adaptation badge, and supports batch channel binding", async () => {
    const createRouteSpy = vi.spyOn(adminApi, "createRoute").mockResolvedValue({
      id: "r3",
      model_id: "m1",
      channel_id: "c3",
      protocol_mode: "chat_completions_only",
      priority: 0,
      weight: 100,
      upstream_model: "",
      enabled: true,
      created_at: "2026-12-01T00:00:00Z",
      updated_at: "2026-12-01T00:00:00Z",
    });

    const user = userEvent.setup();
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter>
          <RoutingPage />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(await screen.findByText("优先级 0")).toBeInTheDocument();
    expect(screen.getByText("75%")).toBeInTheDocument();
    expect(screen.getByText("25%")).toBeInTheDocument();
    expect(screen.getByText("自动转换 Responses")).toBeInTheDocument();
    expect(screen.getByText("半开探测")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "绑定渠道" }));
    await user.selectOptions(await screen.findByLabelText(/支持协议/), "chat_completions_only");
    await user.click(screen.getByRole("button", { name: /确认绑定 \(1\)/ }));

    await waitFor(() =>
      expect(createRouteSpy).toHaveBeenCalledWith({
        model_id: "m1",
        channel_id: "c3",
        protocol_mode: "chat_completions_only",
        priority: 0,
        weight: 100,
        upstream_model: "",
        enabled: true,
      }),
    );
  });

  it("shows error feedback for inline model toggle and route deletion failures", async () => {
    vi.spyOn(adminApi, "updateModel").mockRejectedValue(
      new ApiClientError(500, "internal_error", "更新模型状态失败"),
    );
    vi.spyOn(adminApi, "deleteRoute").mockRejectedValue(
      new ApiClientError(409, "conflict", "删除 Route 被拒绝"),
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

    await user.click(await screen.findByRole("switch", { name: "启用模型 gpt-4o-mini" }));
    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("更新模型状态失败"));

    const deleteButtons = screen.getAllByRole("button", { name: "移除" });
    await user.click(deleteButtons[0]);
    await user.click(await screen.findByRole("button", { name: "确认移除" }));
    expect(await screen.findByText("删除 Route 被拒绝")).toBeInTheDocument();
  });

  it("shows channel-specific empty state when channel_id filter has no bound models and quick-binds on click", async () => {
    const createRouteSpy = vi.spyOn(adminApi, "createRoute").mockResolvedValue({
      id: "r3",
      model_id: "m1",
      channel_id: "c3",
      protocol_mode: "dual",
      priority: 0,
      weight: 100,
      upstream_model: "",
      enabled: true,
      created_at: "2026-12-01T00:00:00Z",
      updated_at: "2026-12-01T00:00:00Z",
    });

    const user = userEvent.setup();
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={["/routing?channel_id=c3"]}>
          <RoutingPage />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(await screen.findByText('渠道 "backup-relay" 尚未关联模型')).toBeInTheDocument();
    expect(screen.queryByText("优先级 0")).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "绑定到 gpt-4o-mini" }));
    await user.click(await screen.findByRole("button", { name: /确认绑定 \(1\)/ }));

    await waitFor(() =>
      expect(createRouteSpy).toHaveBeenCalledWith({
        model_id: "m1",
        channel_id: "c3",
        protocol_mode: "dual",
        priority: 0,
        weight: 100,
        upstream_model: "",
        enabled: true,
      }),
    );
  });
});
