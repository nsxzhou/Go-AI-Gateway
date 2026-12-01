import type { PlaygroundEndpoint, PlaygroundUsage } from "../api/types";

export interface RawSSEFrame {
  event: string;
  data: string;
}

export type DecodedGatewaySSE =
  | { kind: "done" }
  | { kind: "delta"; text: string; frame: RawSSEFrame; responseId?: string }
  | { kind: "usage"; usage: PlaygroundUsage; frame: RawSSEFrame; responseId?: string }
  | { kind: "completed"; text?: string; usage?: PlaygroundUsage; frame: RawSSEFrame; responseId?: string }
  | {
      kind: "in_band_error";
      errorType: string;
      errorCode: string;
      message: string;
      frame: RawSSEFrame;
    }
  | { kind: "event"; frame: RawSSEFrame; responseId?: string };

/**
 * Creates a stateful incremental SSE parser handling arbitrary chunk splits,
 * CRLF/LF newlines, SSE comment keepalives (`: ping`), and multi-line `data:` blocks.
 */
export function createSSEParser() {
  let buffer = "";
  let currentEvent = "";
  let dataLines: string[] = [];

  const flushEvent = (out: RawSSEFrame[]) => {
    if (dataLines.length === 0 && currentEvent === "") {
      return;
    }
    out.push({
      event: currentEvent,
      data: dataLines.join("\n"),
    });
    currentEvent = "";
    dataLines = [];
  };

  const processLine = (rawLine: string, out: RawSSEFrame[]) => {
    const line = rawLine.endsWith("\r") ? rawLine.slice(0, -1) : rawLine;
    if (line === "") {
      flushEvent(out);
      return;
    }
    if (line.startsWith(":")) {
      // Skip SSE heartbeat/comment lines such as `: ping`.
      return;
    }
    if (line.startsWith("event:")) {
      currentEvent = line.slice(6).trim();
      return;
    }
    if (line.startsWith("data:")) {
      const rest = line.slice(5);
      dataLines.push(rest.startsWith(" ") ? rest.slice(1) : rest);
    }
  };

  return {
    feed(chunk: string): RawSSEFrame[] {
      buffer += chunk;
      const frames: RawSSEFrame[] = [];
      let newlineIdx = buffer.indexOf("\n");
      while (newlineIdx !== -1) {
        const line = buffer.slice(0, newlineIdx);
        buffer = buffer.slice(newlineIdx + 1);
        processLine(line, frames);
        newlineIdx = buffer.indexOf("\n");
      }
      return frames;
    },
    end(): RawSSEFrame[] {
      const frames: RawSSEFrame[] = [];
      if (buffer.length > 0) {
        processLine(buffer, frames);
        buffer = "";
      }
      flushEvent(frames);
      return frames;
    },
  };
}

function parseChatUsage(raw: Record<string, unknown>): PlaygroundUsage | undefined {
  const usage = raw.usage as Record<string, unknown> | undefined;
  if (!usage || typeof usage !== "object") {
    return undefined;
  }
  const input = typeof usage.prompt_tokens === "number" ? Math.max(0, usage.prompt_tokens) : 0;
  const output = typeof usage.completion_tokens === "number" ? Math.max(0, usage.completion_tokens) : 0;
  const total =
    typeof usage.total_tokens === "number" && usage.total_tokens > 0
      ? usage.total_tokens
      : input + output;
  return { input_tokens: input, output_tokens: output, total_tokens: total };
}

function parseResponsesUsage(raw: Record<string, unknown>): PlaygroundUsage | undefined {
  const direct = raw.usage as Record<string, unknown> | undefined;
  const nested = (raw.response as Record<string, unknown> | undefined)?.usage as
    | Record<string, unknown>
    | undefined;
  const usage = direct || nested;
  if (!usage || typeof usage !== "object") {
    return undefined;
  }
  const input = typeof usage.input_tokens === "number" ? Math.max(0, usage.input_tokens) : 0;
  const output = typeof usage.output_tokens === "number" ? Math.max(0, usage.output_tokens) : 0;
  const total =
    typeof usage.total_tokens === "number" && usage.total_tokens > 0
      ? usage.total_tokens
      : input + output;
  return { input_tokens: input, output_tokens: output, total_tokens: total };
}

export function extractResponsesOutputText(payload: Record<string, unknown>): string {
  const output = payload.output;
  if (!Array.isArray(output)) {
    return "";
  }
  const parts: string[] = [];
  for (const item of output) {
    if (!item || typeof item !== "object") continue;
    const itemRec = item as Record<string, unknown>;
    if (itemRec.type === "message" && Array.isArray(itemRec.content)) {
      for (const block of itemRec.content) {
        if (!block || typeof block !== "object") continue;
        const b = block as Record<string, unknown>;
        if ((b.type === "output_text" || b.type === "text") && typeof b.text === "string") {
          parts.push(b.text);
        }
      }
    }
  }
  return parts.join("");
}

/** Interprets one parsed SSE frame according to the selected OpenAI endpoint. */
export function decodeGatewaySSEFrame(
  endpoint: PlaygroundEndpoint,
  frame: RawSSEFrame,
): DecodedGatewaySSE[] {
  const trimmed = frame.data.trim();
  if (!trimmed) {
    return [];
  }
  if (trimmed === "[DONE]") {
    return [{ kind: "done" }];
  }

  let parsed: Record<string, unknown>;
  try {
    parsed = JSON.parse(trimmed) as Record<string, unknown>;
  } catch {
    return [{ kind: "event", frame }];
  }

  if (endpoint === "/v1/chat/completions") {
    if (parsed.error && typeof parsed.error === "object") {
      const errObj = parsed.error as Record<string, unknown>;
      return [
        {
          kind: "in_band_error",
          errorType: typeof errObj.type === "string" ? errObj.type : "upstream_error",
          errorCode: typeof errObj.code === "string" ? errObj.code : "stream_error",
          message: typeof errObj.message === "string" ? errObj.message : "流式输出发生错误",
          frame,
        },
      ];
    }

    const results: DecodedGatewaySSE[] = [];
    const choices = parsed.choices;
    if (Array.isArray(choices) && choices.length > 0 && choices[0] && typeof choices[0] === "object") {
      const choice = choices[0] as Record<string, unknown>;
      const delta = choice.delta as Record<string, unknown> | undefined;
      if (delta && typeof delta.content === "string" && delta.content.length > 0) {
        results.push({ kind: "delta", text: delta.content, frame });
      }
    }
    const usage = parseChatUsage(parsed);
    if (usage) {
      results.push({ kind: "usage", usage, frame });
    }
    if (results.length === 0) {
      results.push({ kind: "event", frame });
    }
    return results;
  }

  // /v1/responses semantic events
  const evType = frame.event || (typeof parsed.type === "string" ? parsed.type : "");
  const responseObj = parsed.response as Record<string, unknown> | undefined;
  const responseId =
    responseObj && typeof responseObj.id === "string" ? responseObj.id : undefined;

  if (evType === "error") {
    return [
      {
        kind: "in_band_error",
        errorType: typeof parsed.type === "string" ? parsed.type : "error",
        errorCode: typeof parsed.code === "string" ? parsed.code : "stream_error",
        message: typeof parsed.message === "string" ? parsed.message : "Responses 流发生错误",
        frame,
      },
    ];
  }

  if (evType === "response.failed") {
    const errObj = responseObj?.error as Record<string, unknown> | undefined;
    return [
      {
        kind: "in_band_error",
        errorType: typeof errObj?.type === "string" ? errObj.type : "upstream_error",
        errorCode: typeof errObj?.code === "string" ? errObj.code : "response_failed",
        message: typeof errObj?.message === "string" ? errObj.message : "Responses 流执行失败",
        frame,
      },
    ];
  }

  if (evType === "response.output_text.delta") {
    const deltaText = typeof parsed.delta === "string" ? parsed.delta : "";
    if (deltaText.length > 0) {
      return [{ kind: "delta", text: deltaText, frame, responseId }];
    }
    return [{ kind: "event", frame, responseId }];
  }

  if (evType === "response.completed" || evType === "response.incomplete") {
    const usage = parseResponsesUsage(parsed);
    const fullText = responseObj ? extractResponsesOutputText(responseObj) : undefined;
    return [
      {
        kind: "completed",
        text: fullText || undefined,
        usage,
        frame,
        responseId,
      },
    ];
  }

  const usage = parseResponsesUsage(parsed);
  if (usage) {
    return [{ kind: "usage", usage, frame, responseId }];
  }
  return [{ kind: "event", frame, responseId }];
}
