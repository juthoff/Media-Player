// @vitest-environment node
/**
 * Tests for the dark theme (issue #1301): the design tokens and global rules
 * in `theme.css`, and the three places that load the sheet or announce the
 * scheme — `main.tsx`, the Storybook preview and `index.html`.
 *
 * The sheet is parsed as text with the small brace-aware helpers below, not
 * through jsdom's CSSOM, which may drop custom properties and does not
 * evaluate `@media` blocks the way a browser would. Nothing here renders, so
 * the file runs under the node environment: under the workspace default,
 * jsdom, `import.meta.url` is resolved against the page's origin and names
 * no file on disk to read the sheet from.
 *
 * Scenarios:
 *   1. the top-level `:root` rule — checks: the names of the custom properties
 *      it declares hold every colour, font, type-scale, spacing, radius,
 *      shadow, duration and easing token, each with a non-empty value
 *   2. the colour tokens — checks: each `--color-*` value is a six-digit hex
 *      `#rrggbb`
 *   3. the accent — checks: `--color-accent` is `#a78bfa` (case-insensitive)
 *   4. the scheme — checks: `:root`'s `color-scheme` is `dark`
 *   5. the page — checks: the `body` rule's `background`/`background-color`
 *      uses `var(--color-bg)`, `color` uses `var(--color-text)` and
 *      `font-family` uses `var(--font-family)`
 *   6. keyboard focus — checks: a rule whose selector holds `:focus-visible`
 *      sets `outline` to a value using `var(--color-accent)`
 *   7. reduced motion — checks: inside `@media (prefers-reduced-motion:
 *      reduce)`, `:root` sets `--duration-fast`, `--duration-base` and
 *      `--duration-slow` to `0ms`, and rules set `animation-duration` and
 *      `transition-duration` with `!important` to at most 1ms
 *   8. contrast — checks: the WCAG 2.x contrast ratio of each foreground and
 *      background token pair is at least 4.5:1 (text, muted text, danger,
 *      accent, on-accent) or 3:1 (accent on the raised surface)
 *   9. nothing loads from elsewhere — checks: the sheet, comments aside,
 *      holds no `@import` and no `url(`
 *  10. the app entry — checks: `main.tsx` holds the side-effect import
 *      `import "./ui/theme.css"`
 *  11. the workshop — checks: `.storybook/preview.ts` holds the side-effect
 *      import `import "../src/ui/theme.css"`
 *  12. the document — checks: `index.html` holds
 *      `<meta name="color-scheme" content="dark"`
 *  13. cards across a row — checks: `:root`'s `--row-visible` is `2.3`, and
 *      inside each `@media (min-width: …)` block `:root` sets it to `3.2`,
 *      `4`, `5` and `6` at 37.5, 56, 80 and 112rem (#1340)
 *
 * Out of scope: how a browser renders the tokens (checked by eye in the
 * workshop and a dev serve), the components that will consume them, and
 * whether a token's value is a good design choice beyond the contrast floor.
 */
import { describe, expect, it } from "vitest";

import previewSource from "../../.storybook/preview.ts?raw";
import indexHtml from "../../index.html?raw";
import mainSource from "../main.tsx?raw";

/** The colour tokens, each of which must be a six-digit hex value. */
const COLOR_TOKENS = [
  "--color-bg",
  "--color-surface",
  "--color-surface-raised",
  "--color-border",
  "--color-text",
  "--color-text-muted",
  "--color-accent",
  "--color-on-accent",
  "--color-danger",
] as const;

/** The three motion tokens reduced motion zeroes. */
const DURATION_TOKENS = [
  "--duration-fast",
  "--duration-base",
  "--duration-slow",
] as const;

/** Every custom property the top-level `:root` rule must declare. */
const TOKENS = [
  ...COLOR_TOKENS,
  "--font-family",
  "--font-family-mono",
  "--font-size-xs",
  "--font-size-sm",
  "--font-size-md",
  "--font-size-lg",
  "--font-size-xl",
  "--font-size-2xl",
  "--space-1",
  "--space-2",
  "--space-3",
  "--space-4",
  "--space-5",
  "--space-6",
  "--space-7",
  "--space-8",
  "--page-gutter",
  "--topbar-height",
  "--row-visible",
  "--radius-sm",
  "--radius-md",
  "--radius-lg",
  "--radius-pill",
  "--shadow-1",
  "--shadow-2",
  "--scrim",
  ...DURATION_TOKENS,
  "--ease-standard",
] as const;

/** A six-digit hex colour, `#rrggbb`, in either case. */
const HEX_COLOR = /^#[0-9a-f]{6}$/i;

/**
 * A foreground and background colour token pair and the WCAG contrast ratio
 * the pair must reach.
 */
interface ContrastPair {
  /** The token drawn on top: text, an icon or a focus ring. */
  fg: (typeof COLOR_TOKENS)[number];
  /** The token it is drawn on. */
  bg: (typeof COLOR_TOKENS)[number];
  /** The minimum ratio: 4.5 for text, 3 for a non-text indicator. */
  min: number;
}

/**
 * The pairs the theme draws together. Text and muted text sit on every
 * surface; danger and accent text sit on the page; on-accent is the label
 * of an accent button; accent on the raised surface is a focus ring or
 * selection indicator, held to the 3:1 non-text floor.
 */
const CONTRAST_PAIRS: ContrastPair[] = [
  { fg: "--color-text", bg: "--color-bg", min: 4.5 },
  { fg: "--color-text", bg: "--color-surface", min: 4.5 },
  { fg: "--color-text", bg: "--color-surface-raised", min: 4.5 },
  { fg: "--color-text-muted", bg: "--color-bg", min: 4.5 },
  { fg: "--color-text-muted", bg: "--color-surface", min: 4.5 },
  { fg: "--color-text-muted", bg: "--color-surface-raised", min: 4.5 },
  { fg: "--color-danger", bg: "--color-bg", min: 4.5 },
  { fg: "--color-accent", bg: "--color-bg", min: 4.5 },
  { fg: "--color-on-accent", bg: "--color-accent", min: 4.5 },
  { fg: "--color-accent", bg: "--color-surface-raised", min: 3 },
];

/**
 * The slice of `node:fs` this file calls. The workspace carries no Node type
 * package (see lint.test.ts), so it is typed here by hand.
 */
interface NodeFs {
  /** Reads the file at the filesystem path `path` as text. */
  readFileSync(path: string, encoding: "utf8"): string;
}

/** The slice of Node's `process` global this file calls. */
interface NodeProcess {
  /** Returns a Node built-in module without an `import` tsc must resolve. */
  getBuiltinModule(id: "node:fs"): NodeFs;
}

/** One `prelude { body }` block of a stylesheet, at a single nesting level. */
interface CssBlock {
  /** The text before the brace: a selector list or an at-rule such as `@media (…)`. */
  prelude: string;
  /** The text between the braces, nested blocks included, unparsed. */
  body: string;
}

/**
 * readThemeCss returns `theme.css` with its comments removed, read from disk
 * on every call so that a missing sheet fails each test on its own instead of
 * failing the whole file at import.
 *
 * The sheet is not a `?raw` import like the other sources: Vitest's
 * `vitest:css-disable` plugin blanks every module id that ends in `.css` or
 * holds `.css?` — `?raw` included — unless `test.css` opts the file in, so
 * `theme.css?raw` would arrive as an empty string under this workspace's
 * config. `process.getBuiltinModule` reaches `node:fs` without an import that
 * tsc would need Node's types to resolve. The path is a string derived from
 * `import.meta.url` with the URL API, as lint.test.ts derives its paths.
 *
 * @returns The sheet's text, comments stripped.
 * @throws Error (ENOENT) while `theme.css` does not exist.
 */
function readThemeCss(): string {
  const { process } = globalThis as unknown as { process: NodeProcess };
  const path = decodeURIComponent(
    new URL("./theme.css", import.meta.url).pathname,
  );
  const text = process.getBuiltinModule("node:fs").readFileSync(path, "utf8");
  return text.replace(/\/\*[\s\S]*?\*\//g, "");
}

/**
 * splitBlocks splits CSS text into the blocks at its outermost level,
 * matching braces so an `@media` block's body keeps its inner rules intact.
 * A statement with no block (such as `@import …;`) is skipped. Braces inside
 * strings are not special-cased; the theme has none.
 *
 * @param css - Comment-free CSS text, a whole sheet or an at-rule's body.
 * @returns The outermost blocks in source order.
 */
function splitBlocks(css: string): CssBlock[] {
  const blocks: CssBlock[] = [];
  let depth = 0;
  let preludeStart = 0;
  let bodyStart = 0;
  let prelude = "";
  for (let i = 0; i < css.length; i++) {
    const ch = css[i];
    if (ch === "{") {
      if (depth === 0) {
        prelude = css.slice(preludeStart, i).trim();
        bodyStart = i + 1;
      }
      depth++;
    } else if (ch === "}") {
      depth--;
      if (depth === 0) {
        blocks.push({ prelude, body: css.slice(bodyStart, i) });
        preludeStart = i + 1;
      }
    } else if (ch === ";" && depth === 0) {
      preludeStart = i + 1;
    }
  }
  return blocks;
}

/**
 * declarationsOf reads a plain rule's body into property/value pairs. A
 * later declaration of the same property replaces an earlier one, as the
 * cascade would.
 *
 * @param body - The text between a rule's braces.
 * @returns Lower-cased property names mapped to their trimmed values,
 *   `!important` included.
 */
function declarationsOf(body: string): Map<string, string> {
  const declarations = new Map<string, string>();
  for (const part of body.split(";")) {
    const colon = part.indexOf(":");
    if (colon === -1) continue;
    const property = part.slice(0, colon).trim().toLowerCase();
    if (property === "") continue;
    declarations.set(property, part.slice(colon + 1).trim());
  }
  return declarations;
}

/**
 * declarationsFor merges the declarations of every block whose selector list
 * names `selector` exactly, in source order.
 *
 * @param blocks - Blocks at one nesting level, from {@link splitBlocks}.
 * @param selector - A selector such as `:root` or `body`.
 * @returns The merged declarations; empty when no block names the selector.
 */
function declarationsFor(
  blocks: CssBlock[],
  selector: string,
): Map<string, string> {
  const merged = new Map<string, string>();
  for (const block of blocks) {
    const selectors = block.prelude.split(",").map((s) => s.trim());
    if (!selectors.includes(selector)) continue;
    for (const [property, value] of declarationsOf(block.body)) {
      merged.set(property, value);
    }
  }
  return merged;
}

/**
 * rootTokens returns the declarations of the sheet's top-level `:root`
 * rules, the ones not inside any `@media` block.
 *
 * @param css - The comment-free sheet.
 * @returns Property names, custom properties included, mapped to values.
 */
function rootTokens(css: string): Map<string, string> {
  return declarationsFor(splitBlocks(css), ":root");
}

/**
 * varRef matches a CSS value that reads the custom property `name` through
 * `var()`, with or without a fallback. `var(--font-family-mono)` does not
 * match `--font-family`. Token names hold no regex metacharacters, so `name`
 * goes into the pattern as is.
 *
 * @param name - A custom property name such as `--color-bg`.
 * @returns A pattern matching `var(name)` or `var(name, …)`.
 */
function varRef(name: string): RegExp {
  return new RegExp(`var\\(\\s*${name}\\s*[,)]`);
}

/**
 * hexToken returns a colour token's value from the top-level `:root`,
 * failing the test when it is not a six-digit hex colour.
 *
 * @param tokens - The `:root` declarations, from {@link rootTokens}.
 * @param name - A colour token name.
 * @returns The lower-cased `#rrggbb` value.
 * @throws Error when the token is missing or not `#rrggbb`.
 */
function hexToken(tokens: Map<string, string>, name: string): string {
  const value = tokens.get(name);
  if (value === undefined || !HEX_COLOR.test(value)) {
    throw new Error(`${name} is ${String(value)}, not a #rrggbb colour`);
  }
  return value.toLowerCase();
}

/**
 * relativeLuminance computes a colour's relative luminance by the WCAG 2.x
 * definition: each sRGB channel linearised, then weighted 0.2126 R, 0.7152 G
 * and 0.0722 B.
 *
 * @param hex - A `#rrggbb` colour.
 * @returns A luminance from 0 (black) to 1 (white).
 */
function relativeLuminance(hex: string): number {
  // 1, 3, 5: where rr, gg and bb start in "#rrggbb".
  const [r, g, b] = [1, 3, 5].map((offset) => {
    const channel = parseInt(hex.slice(offset, offset + 2), 16) / 255;
    // sRGB's 0.04045; WCAG 2.x prints 0.03928, which splits 8-bit values
    // (10/255 below, 11/255 above) the same way.
    return channel <= 0.04045
      ? channel / 12.92
      : ((channel + 0.055) / 1.055) ** 2.4;
  }) as [number, number, number];
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

/**
 * contrastRatio computes the WCAG 2.x contrast ratio of two colours, lighter
 * over darker, so the order of the arguments does not matter.
 *
 * @param a - A `#rrggbb` colour.
 * @param b - Another `#rrggbb` colour.
 * @returns A ratio from 1 (identical) to 21 (black on white).
 */
function contrastRatio(a: string, b: string): number {
  const [la, lb] = [relativeLuminance(a), relativeLuminance(b)];
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

/**
 * durationMs reads a CSS time value, ignoring an `!important` flag.
 *
 * @param value - A value such as `0.01ms !important` or `0s`.
 * @returns The duration in milliseconds, or NaN when the value is not a
 *   single time.
 */
function durationMs(value: string): number {
  const time = value.replace(/!\s*important/i, "").trim();
  const match = /^(\d*\.?\d+)(ms|s)$/i.exec(time);
  if (match === null) return Number.NaN;
  const amount = Number(match[1]);
  return match[2]?.toLowerCase() === "s" ? amount * 1000 : amount;
}

/**
 * reducedMotionBlocks returns the rules inside every top-level
 * `@media (prefers-reduced-motion: reduce)` block of the sheet.
 *
 * @param css - The comment-free sheet.
 * @returns The inner blocks of all such media blocks, in source order.
 */
function reducedMotionBlocks(css: string): CssBlock[] {
  return splitBlocks(css)
    .filter((block) =>
      /^@media\s*\(\s*prefers-reduced-motion\s*:\s*reduce\s*\)$/i.test(
        block.prelude,
      ),
    )
    .flatMap((block) => splitBlocks(block.body));
}

describe("theme.css tokens", () => {
  /**
   * Scenario 1: every token the components will read is declared once, on
   * the top-level `:root`, so a `var()` never silently falls back to the
   * browser default.
   */
  it("declares every design token on :root", () => {
    // Attributes checked: names of the custom properties on top-level :root,
    // and that each value is non-empty
    const tokens = rootTokens(readThemeCss());
    const missing = TOKENS.filter((name) => (tokens.get(name) ?? "") === "");
    expect(missing).toEqual([]);
  });

  /**
   * Scenario 2: colours are plain six-digit hex, which is what the contrast
   * scenario can compute from and what the design hands over.
   */
  it("declares every colour token as a #rrggbb hex value", () => {
    // Attributes checked: the value of each --color-* token on :root
    const tokens = rootTokens(readThemeCss());
    const notHex = COLOR_TOKENS.filter(
      (name) => !HEX_COLOR.test(tokens.get(name) ?? ""),
    ).map((name) => `${name}: ${String(tokens.get(name))}`);
    expect(notHex).toEqual([]);
  });

  /**
   * Scenario 3: the accent is the violet the user chose, so a later edit
   * cannot swap it (for a red, say) without this test saying so.
   */
  it("pins the accent to the chosen violet #a78bfa", () => {
    // Attributes checked: the value of --color-accent on :root
    const tokens = rootTokens(readThemeCss());
    expect(tokens.get("--color-accent")?.toLowerCase()).toBe("#a78bfa");
  });
});

describe("theme.css global rules", () => {
  /**
   * Scenario 4: the root opts into the dark scheme, so form controls,
   * scrollbars and the canvas the browser draws itself are dark as well.
   */
  it("sets color-scheme: dark on :root", () => {
    // Attributes checked: the color-scheme declaration on top-level :root
    const tokens = rootTokens(readThemeCss());
    expect(tokens.get("color-scheme")).toBe("dark");
  });

  /**
   * Scenario 5: the page itself is painted from the tokens, so every screen
   * starts on the theme's background, text colour and typeface.
   */
  it("paints body with the background, text and font tokens", () => {
    // Attributes checked: the body rule's background or background-color,
    // color and font-family values
    const body = declarationsFor(splitBlocks(readThemeCss()), "body");
    const background = body.get("background-color") ?? body.get("background");
    expect(background, "background").toMatch(varRef("--color-bg"));
    expect(body.get("color"), "color").toMatch(varRef("--color-text"));
    expect(body.get("font-family"), "font-family").toMatch(
      varRef("--font-family"),
    );
  });

  /**
   * Scenario 6: keyboard focus is drawn in the accent, so it stays visible on
   * every surface the theme paints.
   */
  it("outlines :focus-visible in the accent colour", () => {
    // Attributes checked: the outline value of rules whose selector holds
    // :focus-visible, at the top level or one block deep (such as in @media)
    const top = splitBlocks(readThemeCss());
    const blocks = [...top, ...top.flatMap((b) => splitBlocks(b.body))];
    const outlines = blocks
      .filter((block) => block.prelude.includes(":focus-visible"))
      .map((block) => declarationsOf(block.body).get("outline"));
    expect(
      outlines.some((value) => varRef("--color-accent").test(value ?? "")),
      `outlines on :focus-visible rules: ${JSON.stringify(outlines)}`,
    ).toBe(true);
  });

  /**
   * Scenario 7: a viewer who asks for reduced motion gets none: the duration
   * tokens drop to zero and any animation or transition that does not read
   * them is cut short by an `!important` override.
   */
  it("stops motion under prefers-reduced-motion: reduce", () => {
    // Attributes checked: inside the media block, :root's three --duration-*
    // values; the animation-duration and transition-duration values, their
    // !important flag and their length in ms
    const inner = reducedMotionBlocks(readThemeCss());
    const root = declarationsFor(inner, ":root");
    expect(
      Object.fromEntries(DURATION_TOKENS.map((name) => [name, root.get(name)])),
    ).toEqual({
      "--duration-fast": "0ms",
      "--duration-base": "0ms",
      "--duration-slow": "0ms",
    });

    for (const property of ["animation-duration", "transition-duration"]) {
      const values = inner
        .map((block) => declarationsOf(block.body).get(property))
        .filter((value) => value !== undefined);
      const nearZeroImportant = values.filter(
        (value) => /!\s*important/i.test(value) && durationMs(value) <= 1,
      );
      expect(
        nearZeroImportant.length,
        `${property} values in the media block: ${JSON.stringify(values)}`,
      ).toBeGreaterThan(0);
    }
  });

  /**
   * Scenario 9: the client's policy is `style-src 'self'` with no web fonts,
   * so the sheet must not pull anything in from another file or origin.
   */
  it("loads nothing from elsewhere: no @import and no url(", () => {
    // Attributes checked: presence of @import and url( in the comment-free
    // sheet text
    const css = readThemeCss();
    expect(css).not.toMatch(/@import/i);
    expect(css).not.toMatch(/url\(/i);
  });
});

describe("theme.css contrast", () => {
  /**
   * Scenario 8: every pair the theme draws together is readable by the WCAG
   * 2.x AA floor, computed from the declared hex values rather than judged
   * by eye.
   */
  it.each(CONTRAST_PAIRS)(
    "keeps $fg on $bg at a contrast of at least $min:1",
    ({ fg, bg, min }) => {
      // Attributes checked: the WCAG contrast ratio of the two :root values
      const tokens = rootTokens(readThemeCss());
      const ratio = contrastRatio(hexToken(tokens, fg), hexToken(tokens, bg));
      expect(ratio).toBeGreaterThanOrEqual(min);
    },
  );
});

describe("theme.css loading", () => {
  /**
   * Scenario 10: the app entry loads the sheet once, globally, before any
   * screen renders.
   */
  it("is imported for its side effect by main.tsx", () => {
    // Attributes checked: a side-effect import line in main.tsx's source
    expect(mainSource).toMatch(/^import\s+["']\.\/ui\/theme\.css["'];?\s*$/m);
  });

  /**
   * Scenario 11: the Storybook workshop loads the same sheet, so stories are
   * judged against the theme the app ships.
   */
  it("is imported for its side effect by the Storybook preview", () => {
    // Attributes checked: a side-effect import line in .storybook/preview.ts
    expect(previewSource).toMatch(
      /^import\s+["']\.\.\/src\/ui\/theme\.css["'];?\s*$/m,
    );
  });

  /**
   * Scenario 12: the document declares the dark scheme before any CSS
   * loads, so the browser's first paint is dark rather than a white flash.
   */
  it("is announced by a color-scheme meta tag in index.html", () => {
    // Attributes checked: a <meta name="color-scheme" content="dark"> tag
    expect(indexHtml).toMatch(/<meta\s+name="color-scheme"\s+content="dark"/);
  });
});

describe("theme.css layout", () => {
  /**
   * Scenario 13: how many cards a row shows across is one token, widened at
   * each breakpoint, so `TitleRow` and its skeleton cannot drift apart.
   */
  it("widens --row-visible at each breakpoint", () => {
    // Attributes checked: the top-level :root value of --row-visible, and
    // its value on :root inside each @media (min-width: …) block
    const blocks = splitBlocks(readThemeCss());
    const widths = Object.fromEntries(
      blocks
        .filter((block) => /^@media\s*\(\s*min-width\s*:/i.test(block.prelude))
        .map((block) => [
          block.prelude.replace(/\s+/g, " "),
          declarationsFor(splitBlocks(block.body), ":root").get(
            "--row-visible",
          ),
        ]),
    );
    expect(rootTokens(readThemeCss()).get("--row-visible")).toBe("2.3");
    expect(widths).toEqual({
      "@media (min-width: 37.5rem)": "3.2",
      "@media (min-width: 56rem)": "4",
      "@media (min-width: 80rem)": "5",
      "@media (min-width: 112rem)": "6",
    });
  });
});
