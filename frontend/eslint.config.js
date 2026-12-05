import js from "@eslint/js";
import globals from "globals";
import reactHooks from "eslint-plugin-react-hooks";
import reactRefresh from "eslint-plugin-react-refresh";
import tseslint from "typescript-eslint";

export default tseslint.config(
  { ignores: ["dist"] },
  {
    extends: [js.configs.recommended, ...tseslint.configs.recommended],
    files: ["**/*.{ts,tsx}"],
    languageOptions: {
      ecmaVersion: 2022,
      globals: globals.browser,
    },
    plugins: {
      "react-hooks": reactHooks,
      "react-refresh": reactRefresh,
    },
    rules: {
      ...reactHooks.configs.recommended.rules,
      "react-refresh/only-export-components": ["warn", { allowConstantExport: true }],
      "no-restricted-globals": [
        "error",
        {
          name: "EventSource",
          message: "Use native fetch + ReadableStream with AbortController instead of EventSource (POST + Authorization headers required).",
        },
      ],
      "no-restricted-syntax": [
        "error",
        {
          selector: "NewExpression[callee.name='EventSource']",
          message: "Use native fetch + ReadableStream instead of EventSource.",
        },
        {
          selector:
            "CallExpression[callee.object.name='localStorage'][callee.property.name=/^(setItem|getItem)$/] Literal[value=/key|secret|token|playground/i]",
          message: "Do not store or read Virtual Keys / secrets in localStorage; use sessionStorage only.",
        },
      ],
    },
  },
  {
    files: ["src/api/**/*.{ts,tsx}", "src/lib/**/*.{ts,tsx}"],
    rules: {
      "@typescript-eslint/no-explicit-any": "error",
    },
  },
);
