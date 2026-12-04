import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as adminApi from "../../api/admin";
import { ApiClientError } from "../../api/client";
import type { Channel } from "../../api/types";
import { ChannelsPage } from "../ChannelsPage";

const channelsFixture: Channel[] = [
  {
    id: "c1",
    name: "openai-east-01",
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
    name: "deepseek-relay",
    base_url: "https://api.deepseek.com/v1",
    protocol_mode: "chat_completions_only",
    api_key_mask: "sk-...2222",
    enabled: true,
    circuit_state: "open",
    consecutive_failures: 5,
    open_until: "2099-01-01T00:00:00Z",
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-01T00:00:00Z",
  },
];

function renderChannelsPage() {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <ChannelsPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("ChannelsPage", () => {
  beforeEach(() => {
    vi.spyOn(adminApi, "listChannels").mockResolvedValue(channelsFixture);
    vi.spyOn(adminApi, "listRoutes").mockResolvedValue([]);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("filters tripped channels, toggles status inline, and surfaces circuit reset errors", async () => {
    const updateSpy = vi.spyOn(adminApi, "updateChannel").mockResolvedValue({
      ...channelsFixture[0],
      enabled: false,
    });
    vi.spyOn(adminApi, "resetChannelCircuit").mockRejectedValue(
      new ApiClientError(502, "redis_error", "Redis 广播重置失败"),
    );

    const user = userEvent.setup();
    renderChannelsPage();

    expect(await screen.findByText("openai-east-01")).toBeInTheDocument();
    expect(screen.getByText("deepseek-relay")).toBeInTheDocument();

    await user.click(screen.getByRole("switch", { name: "启用渠道 openai-east-01" }));
    await waitFor(() => expect(updateSpy).toHaveBeenCalledWith("c1", { enabled: false }));

    await user.click(screen.getByRole("tab", { name: /熔断/ }));
    expect(screen.queryByText("openai-east-01")).toBeNull();
    expect(screen.getByText("deepseek-relay")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "重置熔断" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Redis 广播重置失败");
  });
});
