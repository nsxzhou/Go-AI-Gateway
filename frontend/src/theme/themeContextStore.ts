import { createContext } from "react";

export type ConsoleTheme = "light" | "dark";

export interface ThemeContextValue {
  theme: ConsoleTheme;
  setTheme: (next: ConsoleTheme) => void;
  toggleTheme: () => void;
}

export const ThemeContext = createContext<ThemeContextValue | null>(null);
