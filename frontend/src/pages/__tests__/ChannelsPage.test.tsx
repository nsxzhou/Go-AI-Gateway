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
    vi.spyOn(adminApi, "listModels").mockResolvedValue([]);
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

  it("creates a channel and seamlessly discovers and batch-imports upstream models with per-route protocol overrides", async () => {
    const createdChannel: Channel = {
      id: "c3",
      name: "aggregator-01",
      base_url: "https://relay.example.com/v1",
      api_key_mask: "sk-...9999",
      enabled: true,
      circuit_state: "closed",
      consecutive_failures: 0,
      open_until: null,
      created_at: "2026-12-07T00:00:00Z",
      updated_at: "2026-12-07T00:00:00Z",
    };

    const createSpy = vi.spyOn(adminApi, "createChannel").mockResolvedValue(createdChannel);
    const fetchUpstreamSpy = vi.spyOn(adminApi, "fetchChannelUpstreamModels").mockResolvedValue({
      channel_id: "c3",
      models: [
        { id: "deepseek-chat", owned_by: "deepseek", created: 1700000000 },
        { id: "gpt-4o", owned_by: "openai", created: 1700000100 },
      ],
    });
    const importSpy = vi.spyOn(adminApi, "importChannelModels").mockResolvedValue({
      channel_id: "c3",
      created_models: 2,
      reused_models: 0,
      created_routes: 2,
      skipped_routes: 0,
      routes: [],
    });

    const user = userEvent.setup();
    renderChannelsPage();

    await screen.findByText("openai-east-01");
    await user.click(screen.getByRole("button", { name: "新建渠道" }));

    await user.type(screen.getByLabelText(/渠道名称/), "aggregator-01");
    const urlInput = screen.getByLabelText(/接口地址/);
    await user.clear(urlInput);
    await user.type(urlInput, "https://relay.example.com/v1");
    await user.type(screen.getByLabelText(/上游接入密钥/), "sk-relay-9999");

    await user.click(screen.getByRole("button", { name: "创建并获取模型" }));

    await waitFor(() =>
      expect(createSpy).toHaveBeenCalledWith({
        name: "aggregator-01",
        base_url: "https://relay.example.com/v1",
        api_key: "sk-relay-9999",
        enabled: true,
      }),
    );

    expect(await screen.findByText("deepseek-chat")).toBeInTheDocument();
    expect(fetchUpstreamSpy).toHaveBeenCalledWith("c3", expect.any(AbortSignal));

    // Apply uniform prefix, customize one model protocol to chat_completions_only, select all, and import.
    await user.type(screen.getByLabelText("统一前缀"), "agg/");
    await user.selectOptions(screen.getByLabelText("协议模式 deepseek-chat"), "chat_completions_only");
    await user.click(screen.getByRole("button", { name: "全选未绑定" }));

    await user.click(screen.getByRole("button", { name: "导入所选模型 (2)" }));

    await waitFor(() =>
      expect(importSpy).toHaveBeenCalledWith("c3", {
        items: [
          {
            model_name: "agg/deepseek-chat",
            upstream_model: "deepseek-chat",
            protocol_mode: "chat_completions_only",
            priority: 0,
            weight: 100,
            enabled: true,
          },
          {
            model_name: "agg/gpt-4o",
            upstream_model: "gpt-4o",
            protocol_mode: "dual",
            priority: 0,
            weight: 100,
            enabled: true,
          },
        ],
      }),
    );
    expect(await screen.findByText(/已导入 2 条线路/)).toBeInTheDocument();
  });

  it("allows retrying or skipping when upstream model discovery fails on an existing channel", async () => {
    vi.spyOn(adminApi, "fetchChannelUpstreamModels")
      .mockRejectedValueOnce(new ApiClientError(502, "upstream_models_unsupported", "上游不支持 /models"))
      .mockResolvedValueOnce({
        channel_id: "c1",
        models: [{ id: "gpt-4o", owned_by: "openai", created: 1700000100 }],
      });

    const user = userEvent.setup();
    renderChannelsPage();

    await screen.findByText("openai-east-01");
    const importButtons = screen.getAllByRole("button", { name: "导入模型" });
    await user.click(importButtons[0]);

    expect(await screen.findByRole("alert")).toHaveTextContent("上游不支持 /models");
    await user.click(screen.getByRole("button", { name: "重试拉取" }));
    expect(await screen.findByText("gpt-4o")).toBeInTheDocument();
  });

  it("opens channel cross-entity drill-down drawer with bound routes and sampled ledger history", async () => {
    vi.spyOn(adminApi, "listRoutes").mockResolvedValue([
      {
        id: "r1",
        model_id: "m1",
        channel_id: "c1",
        protocol_mode: "dual",
        priority: 0,
        weight: 100,
        upstream_model: "",
        enabled: true,
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
      },
    ]);
    vi.spyOn(adminApi, "listModels").mockResolvedValue([
      {
        id: "m1",
        name: "gpt-4o-mini",
        enabled: true,
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
      },
    ]);
    vi.spyOn(adminApi, "listLedger").mockResolvedValue({
      data: [],
      meta: { total: 0, page: 1, page_size: 100 },
    });

    const user = userEvent.setup();
    renderChannelsPage();

    await user.click(await screen.findByRole("button", { name: "openai-east-01" }));

    expect(await screen.findByText("已绑定线路 (1)")).toBeInTheDocument();
    expect(screen.getByText("仅采样最近 100 条日志")).toBeInTheDocument();
    expect(screen.getByText("gpt-4o-mini")).toBeInTheDocument();
  });
});
