// @vitest-environment node
/**
 * Tests for the component stylesheets beside the components under `web/src`
 * (every `.css` file but `ui/theme.css`, which `ui/theme.test.ts` covers).
 *
 * A component's sheet is imported by its component and bundled by Vite into
 * the same `assets/` stylesheet as the theme, so it is served from `'self'`
 * under the client's `style-src 'self'` policy (#721). It reads the theme
 * through `var(--token)` and never writes a colour of its own (ADR 0036,
 * `ui/README.md`), so the theme stays one file.
 *
 * Scenarios and the attributes each one checks:
 * 1. There are component sheets to check: the number found.
 * 2. No sheet loads anything from elsewhere: per sheet, the presence of
 *    `@import` and `url(` in its comment-free text.
 * 3. No sheet writes a hex colour: per sheet, the hex literals in its
 *    comment-free text.
 * 4. No sheet declares a design token: per sheet, a custom property named
 *    like one of the theme's (`--color-`, `--font-`, `--space-`, `--radius-`,
 *    `--shadow-`, `--duration-`, `--ease-`) being declared.
 */
import { describe, expect, it } from "vitest";

/** The slice of `node:fs` this file calls; typed by hand, as in `ui/theme.test.ts`. */
interface NodeFs {
  /** Reads the file at `path` as text. */
  readFileSync(path: string, encoding: "utf8"): string;
  /** Lists every entry under `path`, relative to it, descending into directories. */
  readdirSync(path: string, options: { recursive: true }): string[];
}

/** The slice of Node's `process` global this file calls. */
interface NodeProcess {
  /** Returns a Node built-in module without an `import` tsc must resolve. */
  getBuiltinModule(id: "node:fs"): NodeFs;
}

/** `node:fs`, reached through `process` as `ui/theme.test.ts` explains. */
const fs = (
  globalThis as unknown as { process: NodeProcess }
).process.getBuiltinModule("node:fs");

/** `web/src` as a filesystem path, with its trailing slash. */
const SRC = decodeURIComponent(new URL("./", import.meta.url).pathname);

/** A hex colour literal: `#` and three to eight hex digits, ending at a word boundary. */
const HEX_COLOR = /#[0-9a-f]{3,8}\b/gi;

/** A declaration of a custom property in one of the theme's token families. */
const TOKEN_DECLARATION =
  /--(?:color|font|space|radius|shadow|duration|ease)-[\w-]*\s*:/;

/**
 * Every component stylesheet under `web/src`, with its comments removed.
 *
 * @returns Pairs of the sheet's path relative to `web/src` and its text.
 */
function componentSheets(): [string, string][] {
  return fs
    .readdirSync(SRC, { recursive: true })
    .filter((path) => path.endsWith(".css") && path !== "ui/theme.css")
    .sort()
    .map((path) => [
      path,
      fs.readFileSync(SRC + path, "utf8").replace(/\/\*[\s\S]*?\*\//g, ""),
    ]);
}

describe("component stylesheets", () => {
  it("finds component stylesheets to check", () => {
    // Asserts: the number of sheets found.
    expect(componentSheets().length).toBeGreaterThan(0);
  });

  it("loads nothing from elsewhere: no @import and no url(", () => {
    // Asserts: per sheet, presence of @import and url(.
    for (const [path, css] of componentSheets()) {
      expect(css, path).not.toMatch(/@import/i);
      expect(css, path).not.toMatch(/url\(/i);
    }
  });

  it("writes no hex colour, reading colours from the theme's tokens", () => {
    // Asserts: per sheet, the hex literals found.
    for (const [path, css] of componentSheets()) {
      expect(css.match(HEX_COLOR) ?? [], path).toEqual([]);
    }
  });

  it("declares no design token of its own", () => {
    // Asserts: per sheet, a token-family custom property being declared.
    for (const [path, css] of componentSheets()) {
      expect(css, path).not.toMatch(TOKEN_DECLARATION);
    }
  });
});
