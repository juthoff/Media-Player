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
import process from "node:process";

// unrs-resolver, which eslint-plugin-import-x loads, falls back to fetching a
// missing platform binding from the registry at run time (napi-postinstall)
// unless this is "1": native code from outside the lockfile, which ADR 0030
// rules out. With it set, a missing binding fails the lint instead. Static
// imports are evaluated before this module's body, so the plugin is loaded
// by a dynamic import after the variable is set (#1552).
process.env.SKIP_UNRS_RESOLVER_FALLBACK = "1";
const { createNodeResolver, importX } = await import("eslint-plugin-import-x");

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
 * The file extensions import-x resolves and walks for `no-cycle` (#1552):
 * TypeScript's first, so an extensionless `./App` finds App.tsx.
 */
const sourceExtensions = [".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"];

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
    // No import cycles between web sources (#1552), so the route, player and
    // library cycles #1495 broke stay broken. A cycle makes evaluation order
    // depend on which module is reached first, and a binding read before its
    // module has run is undefined. `import type` and `export type` are
    // skipped: TypeScript erases them, so they order nothing. So is an import
    // whose every specifier is inline `type` (`import { type A } from "./m"`),
    // though under verbatimModuleSyntax that one survives as a bare
    // `import "./m"` — a known gap, accepted. The plugin's own node resolver
    // (unrs-resolver, a dependency of the plugin) follows the extensionless
    // relative imports once both settings name TypeScript's extensions;
    // without them `./App` resolves to nothing and no cycle is ever seen.
    // ignoreExternal stops the walk at node_modules, which never imports back.
    files: ["web/**/*.{ts,tsx}"],
    plugins: { "import-x": importX },
    settings: {
      "import-x/extensions": sourceExtensions,
      "import-x/resolver-next": [
        createNodeResolver({ extensions: sourceExtensions }),
      ],
    },
    rules: {
      "import-x/no-cycle": ["error", { ignoreExternal: true }],
    },
  },
  {
    // The app may not import test support (#1551): web/src/testing/ imports
    // Vitest and Testing Library, and api/fakeClient.ts answers nothing real,
    // so an app import would pull either into web/dist. Vite bundles only what
    // main.tsx reaches, which keeps them out today; this rule is what keeps it
    // so. Tests, stories, fixture modules and the test-support modules
    // themselves are where these imports belong, so they are left out.
    files: ["web/src/**/*.{ts,tsx}"],
    ignores: [
      "web/src/**/*.test.{ts,tsx}",
      "web/src/**/*.stories.{ts,tsx}",
      "web/src/**/fixtures.ts",
      "web/src/testing/**",
      "web/src/api/fakeClient.ts",
    ],
    rules: {
      "no-restricted-imports": [
        "error",
        {
          patterns: [
            {
              regex: "(^|/)testing(/|$)",
              message:
                "web/src/testing is test support; the app must not import it (#1551).",
            },
            {
              regex: "(^|/)fakeClient(\\.[cm]?[jt]sx?)?$",
              message:
                "fakeClient is a test stand-in; the app must not import it (#1551).",
            },
          ],
        },
      ],
    },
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
  prettier,
);
