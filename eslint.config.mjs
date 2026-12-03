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
 * The react-hooks plugin's v7 `recommended` rules (#651): the two classic
 * hooks rules and the React Compiler rules (use-memo, set-state-in-effect,
 * refs, …). Every rule the preset sets to `warn` is raised to `error`, so the
 * gate fails on it: a warning would pass `make test` unnoticed. Rules the
 * preset turns off stay off.
 */
const reactHooksRules = Object.fromEntries(
  Object.entries(reactHooks.configs.flat.recommended.rules).map(
    ([id, level]) => [id, level === "warn" || level === 1 ? "error" : level],
  ),
);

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
    // The type-aware rules on top (#652): no-floating-promises,
    // no-misused-promises and the no-unsafe-* family catch async and `any`
    // bugs the syntax-only set cannot see. They need type information, which
    // `projectService` reads from each workspace's own tsconfig.json; every
    // TypeScript file in both workspaces is in one. Slower than the
    // syntax-only set, which is the price #652 accepted.
    files: ["web/**/*.{ts,tsx}", "packages/api-client/**/*.ts"],
    extends: [tseslint.configs.recommendedTypeCheckedOnly],
    languageOptions: {
      parserOptions: {
        projectService: true,
        tsconfigRootDir: import.meta.dirname,
      },
    },
  },
  {
    files: ["web/**/*.{ts,tsx}"],
    plugins: reactHooks.configs.flat.recommended.plugins,
    languageOptions: { globals: globals.browser },
    rules: reactHooksRules,
  },
  {
    // Two type-aware rules misread patterns the tests use on purpose (#652):
    // - require-await: `await act(async () => { deferred.resolve(…) })` has
    //   no await inside, but the async callback is what makes act flush the
    //   microtasks the resolution queues before the test reads the DOM;
    // - unbound-method: tests save globals such as URL.createObjectURL by
    //   reference to restore them, and pass mock methods to expect(); binding
    //   would restore a different function.
    // Production code keeps both.
    files: ["web/**/*.test.{ts,tsx}"],
    rules: {
      "@typescript-eslint/require-await": "off",
      "@typescript-eslint/unbound-method": "off",
    },
  },
  {
    // Player hides its audio menu when applying the viewer's choice to the
    // browser's audioTracks shows the list no longer lines up, so the state
    // change follows from the effect's own result: fixing it is a behaviour
    // change, tracked in #1272. Off for this one file until then; remove this
    // block with that fix.
    files: ["web/src/player/Player.tsx"],
    rules: { "react-hooks/set-state-in-effect": "off" },
  },
  prettier,
);
