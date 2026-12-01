import type { ApiErrorEnvelope } from "./types";

export class ApiClientError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = "ApiClientError";
    this.status = status;
    this.code = code;
  }
}

export interface RequestOptions extends Omit<RequestInit, "body"> {
  body?: unknown;
  query?: Record<string, string | number | boolean | undefined | null>;
  /**
   * When true, HTTP 401 does not fire the global admin unauthorized handler.
   * Used for login attempts and initial /auth/me session probes.
   */
  suppressUnauthorized?: boolean;
}

let unauthorizedHandler: (() => void) | null = null;

/** Registers a global callback invoked whenever a guarded control-plane API call returns HTTP 401. */
export function setUnauthorizedHandler(handler: (() => void) | null): void {
  unauthorizedHandler = handler;
}

export function buildUrl(path: string, query?: RequestOptions["query"]): string {
  if (!query) {
    return path;
  }
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value !== undefined && value !== null && value !== "") {
      params.set(key, String(value));
    }
  }
  const qs = params.toString();
  return qs ? `${path}?${qs}` : path;
}

async function parseError(response: Response): Promise<ApiClientError> {
  try {
    const payload = (await response.json()) as Partial<ApiErrorEnvelope>;
    if (payload.error?.message) {
      return new ApiClientError(
        response.status,
        payload.error.code || "api_error",
        payload.error.message,
      );
    }
  } catch {
    // Fall back to HTTP status text when body is not JSON.
  }
  return new ApiClientError(
    response.status,
    `http_${response.status}`,
    response.statusText || "Request failed",
  );
}

/** Sends a JSON request using native fetch with HttpOnly cookie credentials enabled. */
export async function apiRequest<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const { body, query, headers, suppressUnauthorized = false, ...init } = options;
  const finalHeaders = new Headers(headers);

  let serializedBody: BodyInit | undefined;
  if (body !== undefined) {
    if (!finalHeaders.has("Content-Type")) {
      finalHeaders.set("Content-Type", "application/json");
    }
    serializedBody = JSON.stringify(body);
  }

  const response = await fetch(buildUrl(path, query), {
    ...init,
    credentials: "include",
    headers: finalHeaders,
    body: serializedBody,
  });

  if (response.status === 401 && !suppressUnauthorized && unauthorizedHandler) {
    unauthorizedHandler();
  }

  if (!response.ok) {
    throw await parseError(response);
  }

  if (response.status === 204) {
    return undefined as T;
  }

  return (await response.json()) as T;
}
