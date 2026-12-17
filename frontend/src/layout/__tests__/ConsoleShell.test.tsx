import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as adminApi from "../../api/admin";
import { AuthContext, type AuthContextValue } from "../../auth/authContextStore";
import { ThemeProvider } from "../../theme/ThemeContext";
import { ConsoleShell } from "../ConsoleShell";

function renderConsoleShell() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const authCtx: AuthContextValue = {
    status: "authenticated",
    user: { id: "u1", username: "admin", expires_at: "2027-01-01T00:00:00Z" },
    login: vi.fn(),
    logout: vi.fn(),
    refreshSession: vi.fn(),
  };

  return render(
    <QueryClientProvider client={qc}>
      <ThemeProvider>
        <AuthContext.Provider value={authCtx}>
          <MemoryRouter initialEntries={["/dashboard"]}>
            <Routes>
              <Route element={<ConsoleShell />}>
                <Route path="/dashboard" element={<div>DASHBOARD_BODY</div>} />
              </Route>
            </Routes>
          </MemoryRouter>
        </AuthContext.Provider>
      </ThemeProvider>
    </QueryClientProvider>,
  );
}

describe("ConsoleShell collapsible sidebar", () => {
  beforeEach(() => {
    window.localStorage.clear();
    vi.spyOn(adminApi, "fetchReadyz").mockResolvedValue({ status: "ready" });
    vi.spyOn(adminApi, "listChannels").mockResolvedValue([]);
  });

  afterEach(() => {
    window.localStorage.clear();
    vi.restoreAllMocks();
  });

  it("expands by default, toggles collapsed state, and persists preference in localStorage", async () => {
    const user = userEvent.setup();
    renderConsoleShell();

    const sidebar = await screen.findByLabelText("主导航栏");
    expect(sidebar.className).toContain("lg:w-[216px]");
    const toggleButton = screen.getByRole("button", { name: "收起侧边栏" });
    const themeButton = screen.getByRole("button", { name: "切换深色模式" });
    expect(toggleButton.parentElement).toBe(themeButton.parentElement);
    expect(
      toggleButton.compareDocumentPosition(themeButton) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBe(Node.DOCUMENT_POSITION_FOLLOWING);

    const activeLink = screen.getByRole("link", { name: "概览" });
    const inactiveLink = screen.getByRole("link", { name: "渠道管理" });
    expect(activeLink.className).toContain("bg-[var(--bg-surface)]");
    expect(inactiveLink.className).not.toContain("bg-[var(--bg-surface)]");
    expect(inactiveLink.className).not.toContain("isActive");

    await user.click(toggleButton);

    expect(sidebar.className).toContain("lg:w-[60px]");
    expect(window.localStorage.getItem("gw.console.sidebar_collapsed")).toBe("1");
    expect(screen.getByRole("button", { name: "展开侧边栏" })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "展开侧边栏" }));

    expect(sidebar.className).toContain("lg:w-[216px]");
    expect(window.localStorage.getItem("gw.console.sidebar_collapsed")).toBe("0");
  });
});
