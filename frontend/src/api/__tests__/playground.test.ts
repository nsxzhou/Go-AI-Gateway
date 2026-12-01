import { afterEach, describe, expect, it, vi } from "vitest";
import { setUnauthorizedHandler } from "../client";
import {
  buildPlaygroundPayload,
  PlaygroundApiError,
  runPlaygroundInference,
} from "../playground";

describe("buildPlaygroundPayload", () => {
  it("builds stateless Responses API input[] with instructions and max_output_tokens", () => {
    const payload = buildPlaygroundPayload({
      endpoint: "/v1/responses",
      model: "gpt-4o-mini",
      stream: true,
      instructions: "Be concise.",
      history: [
        { id: "1", role: "user", content: "Hi" },
        { id: "2", role: "assistant", content: "Hello" },
      ],
      userInput: "Next question",
      maxOutputTokens: 512,
      temperature: 0.2,
      injectStatelessTest: "none",
    });

    expect(payload).toEqual({
      model: "gpt-4o-mini",
      instructions: "Be concise.",
      input: [
        { role: "user", content: "Hi" },
        { role: "assistant", content: "Hello" },
        { role: "user", content: "Next question" },
      ],
      stream: true,
      max_output_tokens: 512,
      temperature: 0.2,
    });
    expect("previous_response_id" in payload).toBe(false);
    expect("store" in payload).toBe(false);
  });

  it("supports injecting previous_response_id or store:true for stateless rejection testing", () => {
    const withPrev = buildPlaygroundPayload({
      endpoint: "/v1/responses",
      model: "gpt-4o-mini",
      stream: false,
      instructions: "",
      history: [],
      userInput: "test",
      injectStatelessTest: "previous_response_id",
    });
    expect(withPrev.previous_response_id).toBe("resp_stateless_check_demo");

    const withStore = buildPlaygroundPayload({
      endpoint: "/v1/responses",
      model: "gpt-4o-mini",
      stream: false,
      instructions: "",
      history: [],
      userInput: "test",
      injectStatelessTest: "store_true",
    });
    expect(withStore.store).toBe(true);
  });
});

describe("runPlaygroundInference", () => {
  afterEach(() => {
    setUnauthorizedHandler(null);
    vi.restoreAllMocks();
  });

  it("streams ReadableStream SSE chunks, extracts X-Request-Id, usage, and ignores : ping", async () => {
    const encoder = new TextEncoder();
    const stream = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(encoder.encode(": ping\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"Hel"));
        controller.enqueue(encoder.encode('lo "}}]}\n\n'));
        controller.enqueue(
          encoder.encode(
            'data: {"choices":[{"delta":{"content":"Gateway"}}]}\n\ndata: {"choices":[],"usage":{"prompt_tokens":8,"completion_tokens":4,"total_tokens":12}}\n\ndata: [DONE]\n\n',
          ),
        );
        controller.close();
      },
    });

    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(stream, {
        status: 200,
        headers: {
          "Content-Type": "text/event-stream",
          "X-Request-Id": "req-abc-123",
        },
      }),
    );

    const deltas: string[] = [];
    const controller = new AbortController();
    const res = await runPlaygroundInference({
      endpoint: "/v1/chat/completions",
      virtualKey: "gw-vk-test",
      payload: { model: "gpt-4o-mini", messages: [{ role: "user", content: "hi" }], stream: true },
      stream: true,
      signal: controller.signal,
      onTextDelta: (d) => deltas.push(d),
    });

    expect(res.requestId).toBe("req-abc-123");
    expect(res.text).toBe("Hello Gateway");
    expect(deltas).toEqual(["Hello ", "Gateway"]);
    expect(res.usage).toEqual({ input_tokens: 8, output_tokens: 4, total_tokens: 12 });
    expect(res.aborted).toBe(false);
  });

  it("never triggers admin unauthorizedHandler when /v1 returns 401", async () => {
    const adminLogoutSpy = vi.fn();
    setUnauthorizedHandler(adminLogoutSpy);

    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(
        JSON.stringify({
          error: {
            message: "invalid or inactive virtual key",
            type: "authentication_error",
            param: null,
            code: "invalid_api_key",
          },
        }),
        {
          status: 401,
          headers: { "Content-Type": "application/json", "X-Request-Id": "req-401" },
        },
      ),
    );

    const controller = new AbortController();
    await expect(
      runPlaygroundInference({
        endpoint: "/v1/responses",
        virtualKey: "gw-vk-bad",
        payload: { model: "gpt-4o-mini", input: [] },
        stream: false,
        signal: controller.signal,
      }),
    ).rejects.toBeInstanceOf(PlaygroundApiError);

    expect(adminLogoutSpy).not.toHaveBeenCalled();
  });

  it("returns aborted:true without throwing when aborted before fetch resolves", async () => {
    const controller = new AbortController();
    vi.spyOn(globalThis, "fetch").mockImplementation((_input, init) => {
      return new Promise<Response>((_resolve, reject) => {
        init?.signal?.addEventListener("abort", () => {
          reject(new DOMException("The operation was aborted.", "AbortError"));
        });
      });
    });

    const pending = runPlaygroundInference({
      endpoint: "/v1/responses",
      virtualKey: "gw-vk-test",
      payload: { model: "gpt-4o-mini", input: "wait", stream: true },
      stream: true,
      signal: controller.signal,
    });
    controller.abort();

    const res = await pending;
    expect(res.aborted).toBe(true);
    expect(res.status).toBe(0);
    expect(res.text).toBe("");
  });
});
