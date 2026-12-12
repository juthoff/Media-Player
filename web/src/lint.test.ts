// @vitest-environment node
/**
 * Tests for the repository's lint and format configuration (issue #642): the
 * root `eslint.config.mjs` and `.prettierrc.json`, driven through the ESLint
 * and Prettier Node APIs exactly as `npm run lint` would resolve them.
 *
 * It lives in web/src rather than beside the configs because web/tsconfig.json
 * includes `src`, so the test itself is type-checked by `make test`, and
 * Vitest in this workspace is the runner that picks it up. It runs under the
 * node environment because ESLint and Prettier read the filesystem; the
 * workspace default, jsdom, has no reason to be involved.
 *
 * Scenarios:
 *   1. a hook called inside a condition — checks: a message with ruleId
 *      `react-hooks/rules-of-hooks` at severity 2 (error)
 *   2. a clean, typed, Prettier-formatted component — checks: zero messages,
 *      no fatal parse error (the TypeScript parser is wired for .tsx)
 *   3. the generated API client — checks: `isPathIgnored` is true for
 *      packages/api-client/src/generated/schema.ts
 *   4. Prettier's config resolution — checks: the config file found for
 *      web/src/App.tsx is the root `.prettierrc.json`
 *   5. a useEffect reading a prop with an empty deps array — checks: a message
 *      with ruleId `react-hooks/exhaustive-deps` at severity 2 (error)
 *   6. useMemo given a function reference — checks: a message with ruleId
 *      `react-hooks/use-memo` at severity 2; the resolved config holds
 *      rules-of-hooks, exhaustive-deps, use-memo, set-state-in-effect and refs
 *      at severity 2, and every `react-hooks/` rule at 2 or off, never a
 *      warning (the plugin's v7 `recommended` set, #651)
 *   7. build output — checks: `isPathIgnored` is true for web/dist/assets/x.js
 *   8. Prettier with the root `.prettierignore` passed as the lint scripts
 *      pass it — checks: `getFileInfo(...).ignored` is true for web/README.md
 *      and generated/schema.ts, false for web/src/App.tsx
 *   9. a promise started and dropped — checks: no fatal message, a message
 *      with ruleId `@typescript-eslint/no-floating-promises` at severity 2,
 *      and the same rule at severity 2 in the resolved config for
 *      packages/api-client/src/index.ts (the type-checked set, #652)
 *  10. an app source importing test support — `./testing/dom`, or
 *      `./api/fakeClient` — checks: a message with ruleId
 *      `no-restricted-imports` at severity 2 for each (#1551)
 *  11. a test importing the same — checks: no `no-restricted-imports`
 *      message; and the rule resolves off for a story, a fixture module and
 *      the test-support modules themselves (`calculateConfigForFile`)
 *  12. an import that closes a cycle — the probe linted as web/src/route.ts,
 *      importing `./App`, which already imports `./route` — checks: a
 *      message with ruleId `import-x/no-cycle` at severity 2 (#1552)
 *  13. a type-only import that closes the same cycle — checks: no
 *      `import-x/no-cycle` message, since a type import is erased from the
 *      bundle and cannot order module evaluation
 *  14. loading the config — checks: `SKIP_UNRS_RESOLVER_FALLBACK` is "1" in
 *      the process environment afterwards, so import-x's resolver fails on a
 *      missing native binding rather than downloading one outside the
 *      lockfile (ADR 0030, #1552)
 *
 * Out of scope: the full rule set of each shared config (owned upstream), and
 * the `lint` scripts and Makefile wiring (pinned in server/web_lint_test.go).
 */
import { ESLint } from "eslint";
import * as prettier from "prettier";
import { beforeAll, describe, expect, it } from "vitest";

/**
 * repoRoot is the repository root as a filesystem path without a trailing
 * slash: two levels above this file (web/src → web → root). Derived from
 * `import.meta.url` with the URL API so the test needs no Node type package.
 */
const repoRoot = decodeURIComponent(
  new URL("../../", import.meta.url).pathname,
).replace(/\/$/, "");

/**
 * probePath is the path the probe sources are linted as: a real component of
 * the web workspace, whose text is replaced by the probe's for the lint and
 * never read or written. It must exist and belong to web/tsconfig.json,
 * because the type-aware rules (#652) parse through the TypeScript project
 * service, which refuses a file no project includes. It also picks the
 * config block that applies, the one for web sources.
 */
const probePath = `${repoRoot}/web/src/App.tsx`;

/**
 * newESLint builds an ESLint instance rooted at the repository, so it loads
 * the root flat config the way `npm run lint` in either workspace would.
 */
function newESLint(): ESLint {
  return new ESLint({ cwd: repoRoot });
}

/**
 * lintProbe lints `code` as if it were saved at {@link probePath}, so the web
 * config block (React hooks rules, browser globals) applies to it — or at
 * `filePath`, which must likewise be a real file of a workspace tsconfig.
 *
 * @param code - TSX source to lint; nothing is written to disk.
 * @param filePath - The path the source is linted as.
 * @returns The probe file's messages, fatal parse errors included.
 * @throws Error if ESLint returns no result for the probe.
 */
async function lintProbe(
  code: string,
  filePath: string = probePath,
): Promise<ESLint.LintResult["messages"]> {
  const [result] = await newESLint().lintText(code, { filePath });
  if (result === undefined) {
    throw new Error("lintText returned no result for the probe file");
  }
  return result.messages;
}

/**
 * eslintWarmUpTimeout is how long, in milliseconds, the one-off ESLint warm-up
 * may take. The first lint in a process loads the flat config and its plugins
 * and starts typescript-eslint's project service, which took 7.1 s on a cold
 * CI runner, past Vitest's 5 s test default. Every lint after it reuses that
 * state and takes well under a second.
 */
const eslintWarmUpTimeout = 60_000;

describe("eslint.config.mjs", () => {
  // Pay the cold start once, here, under its own timeout, so whichever
  // scenario happens to run first is timed on its lint alone rather than on
  // loading ESLint.
  beforeAll(async () => {
    await lintProbe("export const warmUp = 1;\n");
  }, eslintWarmUpTimeout);

  /**
   * Scenario 1: react-hooks is wired in at error level, so a conditional hook
   * call fails the lint rather than only warning.
   */
  it("reports a conditional hook call as a rules-of-hooks error", async () => {
    // Attributes checked: message.ruleId, message.severity
    const code = [
      'import { useState } from "react";',
      "",
      "export function Probe({ on }: { on: boolean }) {",
      "  if (on) {",
      "    const [n] = useState(0);",
      "    return <p>{n}</p>;",
      "  }",
      "  return null;",
      "}",
      "",
    ].join("\n");
    const messages = await lintProbe(code);
    expect(messages).toContainEqual(
      expect.objectContaining({
        ruleId: "react-hooks/rules-of-hooks",
        severity: 2,
      }),
    );
  });

  /**
   * Scenario 2: a well-formed typed component lints clean, proving the
   * TypeScript parser handles .tsx and eslint-config-prettier leaves no
   * stylistic rule to trip over formatted code.
   */
  it("passes a clean, typed, formatted component with no messages", async () => {
    // Attributes checked: messages.length, absence of a fatal message
    const code = [
      "/** Props for {@link Greeting}. */",
      "export interface GreetingProps {",
      "  /** Name to greet. */",
      "  name: string;",
      "}",
      "",
      "/** Greets {@link GreetingProps.name}. */",
      "export function Greeting({ name }: GreetingProps) {",
      "  return <p>Hello, {name}</p>;",
      "}",
      "",
    ].join("\n");
    const messages = await lintProbe(code);
    // Fatal messages first, so a parser misconfiguration fails on its own
    // rather than buried among rule messages in the assertion below.
    expect(messages.filter((m) => m.fatal === true)).toEqual([]);
    expect(messages).toEqual([]);
  });

  /**
   * Scenario 3: the openapi-typescript output is never linted — it is
   * regenerated in full by `make generate` and must not be hand-fixed.
   */
  it("ignores the generated API client", async () => {
    // Attributes checked: isPathIgnored(generated/schema.ts)
    const ignored = await newESLint().isPathIgnored(
      `${repoRoot}/packages/api-client/src/generated/schema.ts`,
    );
    expect(ignored).toBe(true);
  });

  /**
   * Scenario 5: exhaustive-deps is raised from the plugin's warning default to
   * an error, so a stale effect dependency fails `make test` instead of
   * scrolling past as a warning.
   */
  it("reports a missing effect dependency as an exhaustive-deps error", async () => {
    // Attributes checked: message.ruleId, message.severity
    const code = [
      'import { useEffect } from "react";',
      "",
      "export function Probe({ title }: { title: string }) {",
      "  useEffect(() => {",
      "    document.title = title;",
      "  }, []);",
      "  return null;",
      "}",
      "",
    ].join("\n");
    const messages = await lintProbe(code);
    expect(messages).toContainEqual(
      expect.objectContaining({
        ruleId: "react-hooks/exhaustive-deps",
        severity: 2,
      }),
    );
  });

  /**
   * Scenario 6: the plugin's v7 `recommended` set is adopted (#651), React
   * Compiler rules included, every one at error level. A non-inline useMemo
   * callback is what `use-memo` flags.
   */
  it("enables the React Compiler rules as errors", async () => {
    // Attributes checked: ruleId and severity of the use-memo message,
    // resolved config severity of the compiler rules and of every
    // react-hooks/ rule
    const code = [
      'import { useMemo } from "react";',
      "",
      "/** Returns a fixed number for the memo probe. */",
      "function compute(): number {",
      "  return 1;",
      "}",
      "",
      "export function Probe() {",
      "  const n = useMemo(compute, []);",
      "  return <p>{n}</p>;",
      "}",
      "",
    ].join("\n");
    const messages = await lintProbe(code);
    expect(messages).toContainEqual(
      expect.objectContaining({ ruleId: "react-hooks/use-memo", severity: 2 }),
    );

    // The resolved config for a web source turns on the compiler rules the
    // issue names, and holds every react-hooks rule at error level: a warning
    // would pass `make test` unnoticed.
    const config = (await newESLint().calculateConfigForFile(probePath)) as {
      rules?: Record<string, unknown>;
    };
    const hooksRules = Object.entries(config.rules ?? {}).filter(([id]) =>
      id.startsWith("react-hooks/"),
    );
    const severity = new Map(
      hooksRules.map(([id, setting]) => [
        id,
        Array.isArray(setting) ? setting[0] : setting,
      ]),
    );
    for (const id of [
      "react-hooks/rules-of-hooks",
      "react-hooks/exhaustive-deps",
      "react-hooks/use-memo",
      "react-hooks/set-state-in-effect",
      "react-hooks/refs",
    ]) {
      expect(severity.get(id), id).toBe(2);
    }
    for (const [id, level] of severity) {
      expect([0, 2], id).toContain(level);
    }
  });

  /**
   * Scenario 9: the type-checked typescript-eslint set is on (#652), so a
   * promise nobody awaits or handles fails the lint, in the web client and in
   * the API client package alike.
   */
  it("reports a floating promise as a no-floating-promises error", async () => {
    // Attributes checked: message.ruleId, message.severity; resolved config
    // severity of the rule for packages/api-client/src/index.ts
    const code = [
      "/** Resolves later, for the floating-promise probe. */",
      "async function later(): Promise<number> {",
      "  return 1;",
      "}",
      "",
      "/** Starts {@link later} and drops its promise. */",
      "export function Probe() {",
      "  later();",
      "  return null;",
      "}",
      "",
    ].join("\n");
    const messages = await lintProbe(code);
    expect(messages.filter((m) => m.fatal === true)).toEqual([]);
    expect(messages).toContainEqual(
      expect.objectContaining({
        ruleId: "@typescript-eslint/no-floating-promises",
        severity: 2,
      }),
    );

    const config = (await newESLint().calculateConfigForFile(
      `${repoRoot}/packages/api-client/src/index.ts`,
    )) as { rules?: Record<string, unknown> };
    const setting = config.rules?.["@typescript-eslint/no-floating-promises"];
    expect(Array.isArray(setting) ? setting[0] : setting).toBe(2);
  });

  /**
   * Scenario 10: the app may not import test support (#1551). `testing/` and
   * `fakeClient` import Vitest or exist only for tests; an app import would
   * pull them into the bundle, so the lint fails on one.
   */
  it.each([
    ["web/src/testing", "./testing/dom"],
    ["the fake client", "./api/fakeClient"],
    ["the fake client by its file name", "./api/fakeClient.ts"],
  ])(
    "reports an app import of %s as a no-restricted-imports error",
    async (_what, from) => {
      // Attributes checked: message.ruleId, message.severity
      const code = [
        `import * as support from "${from}";`,
        "",
        "/** Re-exports the probe's import. */",
        "export const probe = support;",
        "",
      ].join("\n");
      const messages = await lintProbe(code);
      expect(messages).toContainEqual(
        expect.objectContaining({
          ruleId: "no-restricted-imports",
          severity: 2,
        }),
      );
    },
  );

  /**
   * Scenario 11: tests, stories, fixture modules and the test-support modules
   * themselves are where that import belongs, so the rule leaves them alone.
   */
  it("allows test support in tests, stories, fixtures and test support", async () => {
    // Attributes checked: absence of a no-restricted-imports message for a
    // test; the resolved rule setting for the other kinds of file
    const code = [
      'import { itemCount } from "./testing/dom";',
      "",
      "/** Re-exports the probe's import. */",
      "export const probe = itemCount;",
      "",
    ].join("\n");
    const messages = await lintProbe(code, `${repoRoot}/web/src/App.test.tsx`);
    expect(
      messages.filter((m) => m.ruleId === "no-restricted-imports"),
    ).toEqual([]);

    for (const file of [
      "web/src/home/HomePage.stories.tsx",
      "web/src/home/fixtures.ts",
      "web/src/testing/library.ts",
      "web/src/api/fakeClient.ts",
    ]) {
      const config = (await newESLint().calculateConfigForFile(
        `${repoRoot}/${file}`,
      )) as { rules?: Record<string, unknown> };
      const setting = config.rules?.["no-restricted-imports"];
      expect(
        setting === undefined ||
          (Array.isArray(setting) ? setting[0] : setting) === 0,
        file,
      ).toBe(true);
    }
  });

  /**
   * Scenarios 12 and 13: an import cycle between source files fails the lint
   * (#1552), so the route, player and library cycles #1495 broke cannot come
   * back. The probe is linted as route.ts; App.tsx already imports route.ts,
   * so a value import of App from it closes a real cycle on disk without a
   * fixture file `eslint .` would also see.
   */
  it("reports an import that closes a cycle as an import-x/no-cycle error", async () => {
    // Attributes checked: message.ruleId, message.severity
    const code = [
      'import { App } from "./App";',
      "",
      "/** Re-exports the probe's import. */",
      "export const probe = App;",
      "",
    ].join("\n");
    const messages = await lintProbe(code, `${repoRoot}/web/src/route.ts`);
    expect(messages).toContainEqual(
      expect.objectContaining({ ruleId: "import-x/no-cycle", severity: 2 }),
    );
  });

  it("leaves a type-only import that closes a cycle alone", async () => {
    // Attributes checked: absence of an import-x/no-cycle message
    const code = [
      'import type { App } from "./App";',
      "",
      "/** Re-exports the probe's import. */",
      "export type Probe = typeof App;",
      "",
    ].join("\n");
    const messages = await lintProbe(code, `${repoRoot}/web/src/route.ts`);
    expect(messages.filter((m) => m.ruleId === "import-x/no-cycle")).toEqual(
      [],
    );
  });

  /**
   * Scenario 14: unrs-resolver, which import-x loads, fetches a missing
   * platform binding from the registry at run time unless this variable is
   * "1" — code from outside the lockfile, which ADR 0030 rules out. The
   * config sets it before it loads the plugin.
   */
  it("turns off the resolver's run-time binding download", async () => {
    // Attributes checked: process.env.SKIP_UNRS_RESOLVER_FALLBACK
    await newESLint().calculateConfigForFile(probePath);
    // Read through globalThis: the workspace has no Node type package.
    const { process } = globalThis as unknown as {
      process: { env: Record<string, string | undefined> };
    };
    expect(process.env.SKIP_UNRS_RESOLVER_FALLBACK).toBe("1");
  });

  /**
   * Scenario 7: build output under any `dist` directory is never linted.
   */
  it("ignores build output under dist", async () => {
    // Attributes checked: isPathIgnored(web/dist/assets/x.js)
    const ignored = await newESLint().isPathIgnored(
      `${repoRoot}/web/dist/assets/x.js`,
    );
    expect(ignored).toBe(true);
  });
});

describe(".prettierignore", () => {
  /**
   * prettierIgnored reports whether Prettier skips `relPath` (relative to the
   * repository root) when given the root `.prettierignore` explicitly, the
   * way each workspace `lint` script passes it with --ignore-path.
   *
   * @param relPath - Slash-separated path from the repository root.
   * @returns True when `prettier --check` would skip the path.
   */
  async function prettierIgnored(relPath: string): Promise<boolean> {
    const info = await prettier.getFileInfo(`${repoRoot}/${relPath}`, {
      ignorePath: `${repoRoot}/.prettierignore`,
    });
    return info.ignored;
  }

  /**
   * Scenario 8: the root ignore file, passed explicitly, keeps Prettier off
   * Markdown and the generated client while still checking sources.
   */
  it("ignores Markdown and the generated client but not sources", async () => {
    // Attributes checked: getFileInfo(...).ignored for three paths
    expect(await prettierIgnored("web/README.md")).toBe(true);
    expect(
      await prettierIgnored("packages/api-client/src/generated/schema.ts"),
    ).toBe(true);
    expect(await prettierIgnored("web/src/App.tsx")).toBe(false);
  });
});

describe(".prettierrc.json", () => {
  /**
   * Scenario 4: Prettier resolves the single root config for workspace
   * sources, so editors and the CLI format identically.
   */
  it("is the config Prettier resolves for web sources", async () => {
    // Attributes checked: resolveConfigFile(web/src/App.tsx)
    const found = await prettier.resolveConfigFile(
      `${repoRoot}/web/src/App.tsx`,
    );
    expect(found).toBe(`${repoRoot}/.prettierrc.json`);
  });
});
