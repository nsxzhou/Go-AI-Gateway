import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { upsertPlaygroundKey } from "../../lib/playgroundSession";
import { PlaygroundPage } from "../PlaygroundPage";

describe("PlaygroundPage", () => {
  afterEach(() => {
    window.sessionStorage.clear();
    vi.restoreAllMocks();
  });

  it("switches to aborted state without showing network_error when stopped while waiting for first byte", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation((input, init) => {
      if (String(input) === "/v1/models") {
        return Promise.resolve(
          new Response(JSON.stringify({ object: "list", data: [] }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }
      return new Promise<Response>((_resolve, reject) => {
        init?.signal?.addEventListener("abort", () => {
          reject(new DOMException("The operation was aborted.", "AbortError"));
        });
      });
    });

    const user = userEvent.setup();
    render(
      <MemoryRouter>
        <PlaygroundPage />
      </MemoryRouter>,
    );

    await user.type(screen.getByLabelText("Virtual Key"), "gw-vk-test-12345");
    await user.type(screen.getByLabelText("Prompt 输入框"), "hello abort");
    await user.click(screen.getByRole("button", { name: "发送请求" }));

    const stopBtn = await screen.findByRole("button", { name: /停止生成/ });
    await user.click(stopBtn);

    expect(await screen.findByText("已中止")).toBeInTheDocument();
    expect(screen.queryByText(/network_error/)).toBeNull();
    expect(screen.getByLabelText("Prompt 输入框")).toHaveValue("hello abort");
  });

  it("loads session keyring, auto-fetches models, and toggles the collapsible inspector drawer", async () => {
    upsertPlaygroundKey({
      label: "dev-key",
      keyPrefix: "gw-vk-1111",
      secretKey: "gw-vk-1111-secret",
    });

    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(
        JSON.stringify({
          object: "list",
          data: [{ id: "gpt-4.1-mini", object: "model", created: 0, owned_by: "gateway" }],
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      ),
    );

    const user = userEvent.setup();
    render(
      <MemoryRouter>
        <PlaygroundPage />
      </MemoryRouter>,
    );

    expect(screen.getByLabelText("选择访问密钥")).toBeInTheDocument();
    expect(screen.queryByLabelText("System / Instructions")).toBeNull();

    await waitFor(
      () => expect(screen.getByRole("option", { name: "gpt-4.1-mini" })).toBeInTheDocument(),
      { timeout: 2000 },
    );

    await user.click(screen.getByRole("button", { name: /参数与报文/ }));
    expect(await screen.findByLabelText("System / Instructions")).toBeInTheDocument();
  });

  it("hydrates model/endpoint from query params and removes saved keys from sessionStorage keyring", async () => {
    upsertPlaygroundKey({
      label: "staging-key",
      keyPrefix: "gw-vk-2222",
      secretKey: "gw-vk-2222-secret",
    });

    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify({ object: "list", data: [] }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );

    const user = userEvent.setup();
    render(
      <MemoryRouter initialEntries={["/playground?model=claude-3-7-sonnet&endpoint=%2Fv1%2Fresponses"]}>
        <PlaygroundPage />
      </MemoryRouter>,
    );

    expect(screen.getByLabelText("对外模型")).toHaveValue("claude-3-7-sonnet");
    expect(screen.getByText("POST /v1/responses")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "从会话钥匙串移除当前密钥" }));
    expect(screen.queryByLabelText("选择访问密钥")).toBeNull();
    expect(screen.getByLabelText("Virtual Key")).toHaveValue("");
  });
});
