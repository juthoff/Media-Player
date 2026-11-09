/**
 * ESLint flat config for every npm workspace (web/ and packages/).
 *
 * One root file rather than one per workspace: ESLint 10 looks the config up
 * from each linted file's directory upwards, so `eslint .` run inside a
 * workspace (its `lint` script) still lands here, and both workspaces are held
 * to one rule set. Stylistic rules are left to Prettier — eslint-config-prettier
 * comes last and switches off anything that would fight it.
 *
 * @example
 * ```sh
 * npm run lint --workspaces --if-present   # what `make lint-web` runs
 * npx eslint web/src/App.tsx               # one file, from the repo root
 * ```
 */
import js from "@eslint/js";
import { defineConfig } from "eslint/config";
import prettier from "eslint-config-prettier";
import reactHooks from "eslint-plugin-react-hooks";
import globals from "globals";
import tseslint from "typescript-eslint";

/**
 * The config array, applied in order: ignores, the language-level recommended
 * sets, the React hooks rules for the PWA, and Prettier's opt-outs last.
 */
export default defineConfig(
  {
    // Build output and the tree `make generate` rewrites in full: neither is
    // hand-written, so neither is linted.
    ignores: [
      "**/dist/",
      "**/storybook-static/",
      "packages/api-client/src/generated/",
    ],
  },
  js.configs.recommended,
  tseslint.configs.recommended,
  {
    files: ["web/**/*.{ts,tsx}"],
    plugins: { "react-hooks": reactHooks },
    languageOptions: { globals: globals.browser },
    // The two classic hooks rules only, both as errors so the gate fails on
    // them (a warning would pass `make test` unnoticed). The plugin's own
    // `recommended` set in v7 also turns on the React Compiler rules
    // (set-state-in-effect, use-memo, …), which flag existing code in ways
    // that need a behaviour change, not a lint fix — adopting them is its own
    // issue.
    rules: {
      "react-hooks/rules-of-hooks": "error",
      "react-hooks/exhaustive-deps": "error",
    },
  },
  prettier,
);
