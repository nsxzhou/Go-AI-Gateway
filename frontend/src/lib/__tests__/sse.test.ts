import { describe, expect, it } from "vitest";
import { createSSEParser, decodeGatewaySSEFrame } from "../sse";

describe("createSSEParser", () => {
  it("handles arbitrary chunk boundaries, CRLF, keepalive comments, and multiline data", () => {
    const parser = createSSEParser();
    const chunks = [
      ": ping\r\n\r\nevent: response.out",
      "put_text.delta\r\ndata: {\"delta\":\"Hel",
      "lo\"}\r\n\r\ndata: line1\ndata: line2\n\n",
      "data: [DONE]\n\n",
    ];

    const frames = chunks.flatMap((c) => parser.feed(c));
    frames.push(...parser.end());

    expect(frames).toEqual([
      { event: "response.output_text.delta", data: '{"delta":"Hello"}' },
      { event: "", data: "line1\nline2" },
      { event: "", data: "[DONE]" },
    ]);
  });

  it("flushes an unterminated trailing frame on end()", () => {
    const parser = createSSEParser();
    expect(parser.feed('data: {"choices":[{"delta":{"content":"hi"}}]}')).toEqual([]);
    expect(parser.end()).toEqual([
      { event: "", data: '{"choices":[{"delta":{"content":"hi"}}]}' },
    ]);
  });
});

describe("decodeGatewaySSEFrame", () => {
  it("decodes Chat Completions deltas, usage, [DONE], and in-band error envelopes", () => {
    expect(
      decodeGatewaySSEFrame("/v1/chat/completions", {
        event: "",
        data: '{"choices":[{"delta":{"content":"你好"}}]}',
      }),
    ).toMatchObject([{ kind: "delta", text: "你好" }]);

    expect(
      decodeGatewaySSEFrame("/v1/chat/completions", {
        event: "",
        data: '{"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":8,"total_tokens":20}}',
      }),
    ).toMatchObject([
      { kind: "usage", usage: { input_tokens: 12, output_tokens: 8, total_tokens: 20 } },
    ]);

    expect(
      decodeGatewaySSEFrame("/v1/chat/completions", {
        event: "",
        data: '{"error":{"message":"upstream idle timeout","type":"upstream_error","code":"upstream_timeout"}}',
      }),
    ).toMatchObject([
      {
        kind: "in_band_error",
        errorType: "upstream_error",
        errorCode: "upstream_timeout",
        message: "upstream idle timeout",
      },
    ]);

    expect(
      decodeGatewaySSEFrame("/v1/chat/completions", { event: "", data: "[DONE]" }),
    ).toEqual([{ kind: "done" }]);
  });

  it("decodes Responses API deltas, completed usage, and failed events", () => {
    expect(
      decodeGatewaySSEFrame("/v1/responses", {
        event: "response.output_text.delta",
        data: '{"type":"response.output_text.delta","delta":"World"}',
      }),
    ).toMatchObject([{ kind: "delta", text: "World" }]);

    expect(
      decodeGatewaySSEFrame("/v1/responses", {
        event: "response.completed",
        data: '{"type":"response.completed","response":{"id":"resp_1","usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}',
      }),
    ).toMatchObject([
      {
        kind: "completed",
        responseId: "resp_1",
        usage: { input_tokens: 10, output_tokens: 5, total_tokens: 15 },
      },
    ]);

    expect(
      decodeGatewaySSEFrame("/v1/responses", {
        event: "response.failed",
        data: '{"type":"response.failed","response":{"status":"failed","error":{"type":"server_error","code":"server_draining","message":"gateway is shutting down"}}}',
      }),
    ).toMatchObject([
      {
        kind: "in_band_error",
        errorCode: "server_draining",
        message: "gateway is shutting down",
      },
    ]);
  });
});
