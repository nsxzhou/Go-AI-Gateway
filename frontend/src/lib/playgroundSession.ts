import type { PlaygroundChatTurn, PlaygroundEndpoint } from "../api/types";

const PLAYGROUND_VK_SESSION_KEY = "gw.playground.virtual_key";
const PLAYGROUND_KEYRING_SESSION_KEY = "gw.playground.keys.v1";
const PLAYGROUND_STATE_SESSION_KEY = "gw.playground.state.v1";
const SIDEBAR_COLLAPSED_STORAGE_KEY = "gw.console.sidebar_collapsed";

export interface PlaygroundSessionKey {
  label: string;
  keyPrefix: string;
  secretKey: string;
  savedAt: number;
}

export interface PlaygroundSessionState {
  endpoint?: PlaygroundEndpoint;
  model?: string;
  stream?: boolean;
  maxTokens?: string;
  temperature?: string;
  instructions?: string;
  history?: PlaygroundChatTurn[];
}

/**
 * Holds newly issued or manually tested Virtual Keys in sessionStorage ONLY for the active browser tab,
 * never persisting secret keys to localStorage.
 */
export function saveSessionPlaygroundKey(secretKey: string): void {
  try {
    window.sessionStorage.setItem(PLAYGROUND_VK_SESSION_KEY, secretKey);
  } catch {
    // Ignore storage unavailability in restricted contexts.
  }
}

export function loadSessionPlaygroundKey(): string {
  try {
    return window.sessionStorage.getItem(PLAYGROUND_VK_SESSION_KEY) ?? "";
  } catch {
    return "";
  }
}

export function clearSessionPlaygroundKey(): void {
  try {
    window.sessionStorage.removeItem(PLAYGROUND_VK_SESSION_KEY);
  } catch {
    // Ignore storage errors.
  }
}

export function loadPlaygroundKeyring(): PlaygroundSessionKey[] {
  try {
    const raw = window.sessionStorage.getItem(PLAYGROUND_KEYRING_SESSION_KEY);
    const parsed = raw ? (JSON.parse(raw) as unknown) : null;
    const list: PlaygroundSessionKey[] = Array.isArray(parsed)
      ? parsed.filter(
          (item): item is PlaygroundSessionKey =>
            Boolean(item) &&
            typeof item === "object" &&
            typeof (item as PlaygroundSessionKey).secretKey === "string" &&
            (item as PlaygroundSessionKey).secretKey.trim() !== "",
        )
      : [];

    const legacy = loadSessionPlaygroundKey().trim();
    if (legacy && !list.some((item) => item.secretKey === legacy)) {
      list.unshift({
        label: "当前会话密钥",
        keyPrefix: legacy.slice(0, 12),
        secretKey: legacy,
        savedAt: 0,
      });
    }
    return list;
  } catch {
    const legacy = loadSessionPlaygroundKey().trim();
    return legacy
      ? [{ label: "当前会话密钥", keyPrefix: legacy.slice(0, 12), secretKey: legacy, savedAt: 0 }]
      : [];
  }
}

export function upsertPlaygroundKey(entry: {
  label?: string;
  keyPrefix?: string;
  secretKey: string;
}): PlaygroundSessionKey[] {
  const secretKey = entry.secretKey.trim();
  if (!secretKey) return loadPlaygroundKeyring();

  saveSessionPlaygroundKey(secretKey);

  const current = loadPlaygroundKeyring().filter((k) => k.secretKey !== secretKey);
  const nextItem: PlaygroundSessionKey = {
    label: entry.label?.trim() || "临时密钥",
    keyPrefix: entry.keyPrefix?.trim() || secretKey.slice(0, 12),
    secretKey,
    savedAt: Date.now(),
  };
  const next = [nextItem, ...current].slice(0, 10);
  try {
    window.sessionStorage.setItem(PLAYGROUND_KEYRING_SESSION_KEY, JSON.stringify(next));
  } catch {
    // Ignore storage errors.
  }
  return next;
}

export function removePlaygroundKey(secretKey: string): PlaygroundSessionKey[] {
  const next = loadPlaygroundKeyring().filter((k) => k.secretKey !== secretKey);
  try {
    window.sessionStorage.setItem(PLAYGROUND_KEYRING_SESSION_KEY, JSON.stringify(next));
  } catch {
    // Ignore storage errors.
  }
  if (loadSessionPlaygroundKey() === secretKey) {
    if (next[0]) {
      saveSessionPlaygroundKey(next[0].secretKey);
    } else {
      clearSessionPlaygroundKey();
    }
  }
  return next;
}

export function loadPlaygroundSessionState(): PlaygroundSessionState {
  try {
    const raw = window.sessionStorage.getItem(PLAYGROUND_STATE_SESSION_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== "object") return {};
    const candidate = parsed as Record<string, unknown>;
    const endpoint =
      candidate.endpoint === "/v1/responses" || candidate.endpoint === "/v1/chat/completions"
        ? candidate.endpoint
        : undefined;
    const history = Array.isArray(candidate.history)
      ? candidate.history.filter(
          (t): t is PlaygroundChatTurn =>
            Boolean(t) &&
            typeof t === "object" &&
            typeof (t as PlaygroundChatTurn).id === "string" &&
            ((t as PlaygroundChatTurn).role === "user" ||
              (t as PlaygroundChatTurn).role === "assistant") &&
            typeof (t as PlaygroundChatTurn).content === "string",
        )
      : undefined;
    return {
      endpoint,
      model: typeof candidate.model === "string" ? candidate.model : undefined,
      stream: typeof candidate.stream === "boolean" ? candidate.stream : undefined,
      maxTokens: typeof candidate.maxTokens === "string" ? candidate.maxTokens : undefined,
      temperature: typeof candidate.temperature === "string" ? candidate.temperature : undefined,
      instructions:
        typeof candidate.instructions === "string" ? candidate.instructions : undefined,
      history,
    };
  } catch {
    return {};
  }
}

export function savePlaygroundSessionState(state: PlaygroundSessionState): void {
  try {
    window.sessionStorage.setItem(PLAYGROUND_STATE_SESSION_KEY, JSON.stringify(state));
  } catch {
    // Ignore storage unavailability in restricted contexts.
  }
}

export function loadSidebarCollapsed(): boolean {
  try {
    return window.localStorage.getItem(SIDEBAR_COLLAPSED_STORAGE_KEY) === "1";
  } catch {
    return false;
  }
}

export function saveSidebarCollapsed(collapsed: boolean): void {
  try {
    window.localStorage.setItem(SIDEBAR_COLLAPSED_STORAGE_KEY, collapsed ? "1" : "0");
  } catch {
    // Ignore storage errors.
  }
}
