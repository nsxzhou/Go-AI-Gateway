import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { AuthContext, type AuthContextValue } from "../../auth/authContextStore";
import { ThemeProvider } from "../../theme/ThemeContext";
import { LoginPage } from "../LoginPage";

function renderLoginPage(overrides: Partial<AuthContextValue> = {}) {
  const ctx: AuthContextValue = {
    status: "unauthenticated",
    user: null,
    login: vi.fn().mockResolvedValue(undefined),
    logout: vi.fn().mockResolvedValue(undefined),
    refreshSession: vi.fn().mockResolvedValue(undefined),
    ...overrides,
  };
  return {
    ctx,
    ...render(
      <ThemeProvider>
        <AuthContext.Provider value={ctx}>
          <MemoryRouter initialEntries={["/login"]}>
            <Routes>
              <Route path="/login" element={<LoginPage />} />
              <Route path="/dashboard" element={<div>DASHBOARD_HOME</div>} />
            </Routes>
          </MemoryRouter>
        </AuthContext.Provider>
      </ThemeProvider>,
    ),
  };
}

describe("LoginPage", () => {
  it("renders architectural portal layout, toggles password visibility, and submits credentials", async () => {
    const loginMock = vi.fn().mockResolvedValue(undefined);
    const user = userEvent.setup();
    renderLoginPage({ login: loginMock });

    expect(screen.getByText("双协议无状态中继")).toBeInTheDocument();
    expect(screen.getByText("纯 Token 配额审计")).toBeInTheDocument();

    const pwdInput = screen.getByPlaceholderText("请输入密码") as HTMLInputElement;
    expect(pwdInput.type).toBe("password");

    await user.click(screen.getByRole("button", { name: "显示密码" }));
    expect(pwdInput.type).toBe("text");
    expect(screen.getByRole("button", { name: "隐藏密码" })).toBeInTheDocument();

    await user.type(pwdInput, "s3cr3t-pass");
    await user.click(screen.getByRole("button", { name: "登录控制台" }));

    expect(loginMock).toHaveBeenCalledWith("admin", "s3cr3t-pass");
  });
});
