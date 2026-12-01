const PLAYGROUND_VK_SESSION_KEY = "gw.playground.virtual_key";
const SIDEBAR_COLLAPSED_STORAGE_KEY = "gw.console.sidebar_collapsed";

/**
 * Holds a newly issued Virtual Key plaintext in sessionStorage ONLY for the active browser tab,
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
