import {
  createSSEParser,
  decodeGatewaySSEFrame,
  extractResponsesOutputText,
  type RawSSEFrame,
} from "../lib/sse";
import type {
  OpenAIErrorEnvelope,
  OpenAIModelItem,
  OpenAIModelListResponse,
  PlaygroundChatTurn,
  PlaygroundEndpoint,
  PlaygroundUsage,
} from "./types";

export class PlaygroundApiError extends Error {
  readonly status: number;
  readonly errorType: string;
  readonly errorCode: string;
  readonly param: string | null;
  readonly requestId: string | null;
  readonly retryAfter: string | null;

  constructor(params: {
    status: number;
    message: string;
    errorType?: string;
    errorCode?: string;
    param?: string | null;
    requestId?: string | null;
    retryAfter?: string | null;
  }) {
    super(params.message);
    this.name = "PlaygroundApiError";
    this.status = params.status;
    this.errorType = params.errorType || "api_error";
    this.errorCode = params.errorCode || `http_${params.status}`;
    this.param = params.param ?? null;
    this.requestId = params.requestId ?? null;
    this.retryAfter = params.retryAfter ?? null;
  }
}

export interface BuildPayloadOptions {
  endpoint: PlaygroundEndpoint;
  model: string;
  stream: boolean;
  instructions: string;
  history: PlaygroundChatTurn[];
  userInput: string;
  maxOutputTokens?: number | null;
  temperature?: number | null;
  injectStatelessTest?: "none" | "previous_response_id" | "store_true";
}

/**
 * Builds a stateless OpenAI Chat Completions or Responses API JSON payload.
 * Multi-turn history is always assembled locally without relying on server-side response storage.
 */
export function buildPlaygroundPayload(opts: BuildPayloadOptions): Record<string, unknown> {
  const trimmedInstructions = opts.instructions.trim();
  const trimmedInput = opts.userInput.trim();
  const turns = opts.history.filter((t) => t.content.trim() !== "");

  if (opts.endpoint === "/v1/chat/completions") {
    const messages: Array<{ role: "system" | "user" | "assistant"; content: string }> = [];
    if (trimmedInstructions) {
      messages.push({ role: "system", content: trimmedInstructions });
    }
    for (const turn of turns) {
      messages.push({ role: turn.role, content: turn.content });
    }
    if (trimmedInput) {
      messages.push({ role: "user", content: trimmedInput });
    }

    const body: Record<string, unknown> = {
      model: opts.model,
      messages,
      stream: opts.stream,
    };
    if (opts.maxOutputTokens && opts.maxOutputTokens > 0) {
      body.max_tokens = opts.maxOutputTokens;
    }
    if (opts.temperature !== undefined && opts.temperature !== null && !Number.isNaN(opts.temperature)) {
      body.temperature = opts.temperature;
    }
    return body;
  }

  // /v1/responses (strictly stateless unless explicitly toggling the self-check rejection test)
  const inputItems = [
    ...turns.map((turn) => ({
      role: turn.role,
      content: turn.content,
    })),
    ...(trimmedInput ? [{ role: "user" as const, content: trimmedInput }] : []),
  ];

  const body: Record<string, unknown> = {
    model: opts.model,
    input: inputItems,
    stream: opts.stream,
  };
  if (trimmedInstructions) {
    body.instructions = trimmedInstructions;
  }
  if (opts.maxOutputTokens && opts.maxOutputTokens > 0) {
    body.max_output_tokens = opts.maxOutputTokens;
  }
  if (opts.temperature !== undefined && opts.temperature !== null && !Number.isNaN(opts.temperature)) {
    body.temperature = opts.temperature;
  }
  if (opts.injectStatelessTest === "previous_response_id") {
    body.previous_response_id = "resp_stateless_check_demo";
  } else if (opts.injectStatelessTest === "store_true") {
    body.store = true;
  }
  return body;
}

async function parseOpenAIErrorResponse(response: Response): Promise<PlaygroundApiError> {
  const requestId = response.headers.get("x-request-id");
  const retryAfter = response.headers.get("retry-after");
  try {
    const raw = (await response.json()) as Partial<OpenAIErrorEnvelope>;
    if (raw.error?.message) {
      return new PlaygroundApiError({
        status: response.status,
        message: raw.error.message,
        errorType: raw.error.type,
        errorCode: raw.error.code ?? `http_${response.status}`,
        param: raw.error.param ?? null,
        requestId,
        retryAfter,
      });
    }
  } catch {
    // Ignore non-JSON body.
  }
  return new PlaygroundApiError({
    status: response.status,
    message: response.statusText || `HTTP ${response.status}`,
    requestId,
    retryAfter,
  });
}

/**
 * Fetches models authorized for the provided Virtual Key using an isolated data-plane request
 * (never fires the control-plane 401 admin session logout handler).
 */
export async function fetchVirtualKeyModels(
  virtualKey: string,
  signal?: AbortSignal,
): Promise<OpenAIModelItem[]> {
  const response = await fetch("/v1/models", {
    method: "GET",
    headers: {
      Authorization: `Bearer ${virtualKey.trim()}`,
    },
    signal,
  });
  if (!response.ok) {
    throw await parseOpenAIErrorResponse(response);
  }
  const payload = (await response.json()) as OpenAIModelListResponse;
  return Array.isArray(payload.data) ? payload.data : [];
}

export interface RunInferenceOptions {
  endpoint: PlaygroundEndpoint;
  virtualKey: string;
  payload: Record<string, unknown>;
  stream: boolean;
  signal: AbortSignal;
  onResponseMeta?: (meta: { requestId: string | null; status: number }) => void;
  onFirstToken?: (ttftMs: number) => void;
  onTextDelta?: (delta: string) => void;
  onFullText?: (text: string) => void;
  onFrame?: (frame: RawSSEFrame) => void;
  onUsage?: (usage: PlaygroundUsage) => void;
  onInBandError?: (err: { errorType: string; errorCode: string; message: string }) => void;
}

export interface RunInferenceResult {
  aborted: boolean;
  requestId: string | null;
  status: number;
  text: string;
  ttftMs: number | null;
  durationMs: number;
  eventCount: number;
  usage: PlaygroundUsage | null;
  inBandError: { errorType: string; errorCode: string; message: string } | null;
}

export function isAbortError(err: unknown, signal?: AbortSignal): boolean {
  return (
    Boolean(signal?.aborted) ||
    (err instanceof DOMException && err.name === "AbortError") ||
    (err instanceof Error && err.name === "AbortError")
  );
}

/**
 * Executes a data-plane inference request via native fetch + ReadableStream + AbortController.
 * Never uses EventSource and never triggers control-plane admin auth redirects on 401.
 */
export async function runPlaygroundInference(opts: RunInferenceOptions): Promise<RunInferenceResult> {
  const startedAt = performance.now();
  let response: Response;
  let requestId: string | null = null;
  let status = 0;

  try {
    response = await fetch(opts.endpoint, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Authorization: `Bearer ${opts.virtualKey.trim()}`,
        Accept: opts.stream ? "text/event-stream" : "application/json",
      },
      body: JSON.stringify(opts.payload),
      signal: opts.signal,
    });

    status = response.status;
    requestId = response.headers.get("x-request-id");
    opts.onResponseMeta?.({ requestId, status });

    if (!response.ok) {
      throw await parseOpenAIErrorResponse(response);
    }

    if (!opts.stream) {
      const raw = (await response.json()) as Record<string, unknown>;
      let text = "";
      let usage: PlaygroundUsage | null = null;

      if (opts.endpoint === "/v1/chat/completions") {
        const choices = raw.choices;
        if (Array.isArray(choices) && choices.length > 0 && choices[0] && typeof choices[0] === "object") {
          const msg = (choices[0] as Record<string, unknown>).message as
            | Record<string, unknown>
            | undefined;
          if (msg && typeof msg.content === "string") {
            text = msg.content;
          }
        }
        const u = raw.usage as Record<string, unknown> | undefined;
        if (u && typeof u === "object") {
          const input = typeof u.prompt_tokens === "number" ? u.prompt_tokens : 0;
          const output = typeof u.completion_tokens === "number" ? u.completion_tokens : 0;
          const total = typeof u.total_tokens === "number" ? u.total_tokens : input + output;
          usage = { input_tokens: input, output_tokens: output, total_tokens: total };
        }
      } else {
        text = extractResponsesOutputText(raw);
        const u = raw.usage as Record<string, unknown> | undefined;
        if (u && typeof u === "object") {
          const input = typeof u.input_tokens === "number" ? u.input_tokens : 0;
          const output = typeof u.output_tokens === "number" ? u.output_tokens : 0;
          const total = typeof u.total_tokens === "number" ? u.total_tokens : input + output;
          usage = { input_tokens: input, output_tokens: output, total_tokens: total };
        }
      }

      const durationMs = Math.max(1, Math.round(performance.now() - startedAt));
      if (text) opts.onFullText?.(text);
      if (usage) opts.onUsage?.(usage);

      return {
        aborted: false,
        requestId,
        status,
        text,
        ttftMs: null,
        durationMs,
        eventCount: 1,
        usage,
        inBandError: null,
      };
    }
  } catch (err) {
    if (isAbortError(err, opts.signal)) {
      return {
        aborted: true,
        requestId,
        status,
        text: "",
        ttftMs: null,
        durationMs: Math.max(1, Math.round(performance.now() - startedAt)),
        eventCount: 0,
        usage: null,
        inBandError: null,
      };
    }
    throw err;
  }

  if (!response.body) {
    throw new PlaygroundApiError({
      status: response.status,
      message: "服务端未返回可读流响应体",
      requestId,
    });
  }

  const reader = response.body.getReader();
  const decoder = new TextDecoder("utf-8");
  const parser = createSSEParser();

  let fullText = "";
  let ttftMs: number | null = null;
  let eventCount = 0;
  let usage: PlaygroundUsage | null = null;
  let inBandError: { errorType: string; errorCode: string; message: string } | null = null;
  let aborted = false;

  const handleFrames = (frames: RawSSEFrame[]) => {
    for (const frame of frames) {
      eventCount++;
      opts.onFrame?.(frame);
      const events = decodeGatewaySSEFrame(opts.endpoint, frame);
      for (const ev of events) {
        if (ev.kind === "delta") {
          if (ttftMs === null) {
            ttftMs = Math.max(1, Math.round(performance.now() - startedAt));
            opts.onFirstToken?.(ttftMs);
          }
          fullText += ev.text;
          opts.onTextDelta?.(ev.text);
        } else if (ev.kind === "usage") {
          usage = ev.usage;
          opts.onUsage?.(ev.usage);
        } else if (ev.kind === "completed") {
          if (ttftMs === null && ev.text) {
            ttftMs = Math.max(1, Math.round(performance.now() - startedAt));
            opts.onFirstToken?.(ttftMs);
          }
          if (!fullText && ev.text) {
            fullText = ev.text;
            opts.onFullText?.(ev.text);
          }
          if (ev.usage) {
            usage = ev.usage;
            opts.onUsage?.(ev.usage);
          }
        } else if (ev.kind === "in_band_error") {
          inBandError = {
            errorType: ev.errorType,
            errorCode: ev.errorCode,
            message: ev.message,
          };
          opts.onInBandError?.(inBandError);
        }
      }
    }
  };

  try {
    while (true) {
      const { value, done } = await reader.read();
      if (done) {
        break;
      }
      if (value) {
        const chunkText = decoder.decode(value, { stream: true });
        handleFrames(parser.feed(chunkText));
      }
    }
    const tail = decoder.decode();
    if (tail) {
      handleFrames(parser.feed(tail));
    }
    handleFrames(parser.end());
  } catch (err) {
    if (isAbortError(err, opts.signal)) {
      aborted = true;
    } else {
      throw err;
    }
  } finally {
    try {
      await reader.cancel();
    } catch {
      // Ignore cancel cleanup errors on already-closed streams.
    }
  }

  return {
    aborted,
    requestId,
    status: response.status,
    text: fullText,
    ttftMs,
    durationMs: Math.max(1, Math.round(performance.now() - startedAt)),
    eventCount,
    usage,
    inBandError,
  };
}
