import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { ThemeProvider } from "../ThemeContext";
import { useTheme } from "../useTheme";

function ThemeProbe() {
  const { theme, toggleTheme } = useTheme();
  return (
    <button type="button" onClick={toggleTheme}>
      theme:{theme}
    </button>
  );
}

describe("ThemeContext", () => {
  beforeEach(() => {
    window.localStorage.clear();
    document.documentElement.dataset.theme = "light";
  });

  afterEach(() => {
    window.localStorage.clear();
    document.documentElement.dataset.theme = "light";
  });

  it("toggles between light and dark and persists to localStorage and html[data-theme]", async () => {
    const user = userEvent.setup();
    render(
      <ThemeProvider>
        <ThemeProbe />
      </ThemeProvider>,
    );

    const btn = screen.getByRole("button", { name: "theme:light" });
    await user.click(btn);

    expect(screen.getByRole("button", { name: "theme:dark" })).toBeInTheDocument();
    expect(document.documentElement.dataset.theme).toBe("dark");
    expect(window.localStorage.getItem("gw.console.theme")).toBe("dark");
  });
});
