import js from "@eslint/js";
import tseslint from "typescript-eslint";
import reactHooks from "eslint-plugin-react-hooks";
import globals from "globals";

export default tseslint.config(
  { ignores: ["node_modules", "playwright-report", "test-results", ".stale-check", "../internal/ui/dist"] },
  js.configs.recommended,
  ...tseslint.configs.strict,
  {
    files: ["**/*.{ts,tsx,js,mjs}"],
    languageOptions: { globals: { ...globals.browser, ...globals.node } },
    plugins: { "react-hooks": reactHooks },
    rules: {
      ...reactHooks.configs.recommended.rules,
      // useStore's selector is checked like useMemo's: every prop or local it
      // reads must be in its deps, or it shows a stale value.
      "react-hooks/exhaustive-deps": ["error", { additionalHooks: "^useStore$" }],
      // `any` needs a comment saying why: disable this rule on that line.
      "@typescript-eslint/no-explicit-any": "error",
      "@typescript-eslint/no-non-null-assertion": "off",
      "@typescript-eslint/no-unused-vars": ["error", { argsIgnorePattern: "^_" }],
      eqeqeq: ["error", "always"],
      "no-console": ["error", { allow: ["warn", "error"] }],
    },
  },
  {
    files: ["scripts/**", "e2e/**", "playwright.config.ts"],
    rules: {
      "no-console": "off",
      // Playwright fixtures are `async ({}, use) => …`: the empty pattern is
      // its API, and `use` there is not React's.
      "no-empty-pattern": "off",
      "react-hooks/rules-of-hooks": "off",
    },
  },
);
