import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { PlaygroundPage } from "../PlaygroundPage";

describe("PlaygroundPage", () => {
  afterEach(() => {
    window.sessionStorage.clear();
    vi.restoreAllMocks();
  });

  it("switches to aborted state without showing network_error when stopped while waiting for first byte", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation((_input, init) => {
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

    await user.type(screen.getByLabelText("Virtual Key"), "gw-vk-test");
    await user.type(screen.getByLabelText("Prompt 输入框"), "hello abort");
    await user.click(screen.getByRole("button", { name: "发送请求" }));

    const stopBtn = await screen.findByRole("button", { name: /停止生成/ });
    await user.click(stopBtn);

    expect(await screen.findByText("已中止")).toBeInTheDocument();
    expect(screen.queryByText(/network_error/)).toBeNull();
    expect(screen.getByLabelText("Prompt 输入框")).toHaveValue("hello abort");
  });
});
