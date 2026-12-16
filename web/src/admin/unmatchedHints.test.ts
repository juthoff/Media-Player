// @vitest-environment node
/**
 * Tests for `unmatchedHints`, the client-side "How to fix" advice the rescan
 * page shows under each unmatched file, keyed on the server's exact reason
 * text.
 *
 * The reason texts are read from the Go sources that define them,
 * `server/internal/naming/reasons.go` and `server/internal/scanner/reasons.go`,
 * so a reason added or reworded on the server fails here until it has a hint.
 * Nothing here renders, so the file runs under the node environment: under
 * the workspace default, jsdom, `import.meta.url` is resolved against the
 * page's origin and names no file on disk to read the sources from (see
 * `ui/theme.test.ts`).
 *
 * Scenarios and the attributes each one checks:
 * 1. Every reason constant in the two Go files has a hint: per constant, the
 *    return of `unmatchedHint(text)` is a string with non-whitespace content.
 * 2. An `…Indexed` reason, the copy the library plays, has its own hint: its
 *    text is its base reason's text plus `INDEXED_SUFFIX`; its hint differs
 *    from the base's hint and matches `/keep/i`; the base's hint does not.
 * 3. An ffprobe refusal has a hint whatever ffprobe said, even cut short: the
 *    return for `ffprobe rejected the file: Invalid data found when
 *    processing input` is non-empty, and the return for `ffprobe rejected the
 *    file: Inva` is the same string, as is the return for `FFPROBE_PREFIX`
 *    alone (an empty message).
 * 4. A text the server never sends has no hint: the return is `undefined` for
 *    an unknown sentence, `""`, `NO SEASON FOLDER ABOVE THE FILE`,
 *    ` no season folder above the file` (leading space), `something` plus
 *    `INDEXED_SUFFIX` (an unknown base), `INDEXED_SUFFIX` alone, and
 *    `no season folder above the file; ffprobe rejected the file: Invalid
 *    data` (the prefix inside, not at the start).
 * 5. Drift guard: the extraction found at least 30 constants, one per
 *    `Reason… =` line, none holding a backslash escape; `INDEXED_SUFFIX` and
 *    `FFPROBE_PREFIX` are the texts the server appends and prefixes, and
 *    `server/internal/media/errors.go` holds `"ffprobe rejected the file: "`.
 * 6. The hint for `no season folder above the file` names the fix: it holds
 *    `Season`, `Staffel` and `season_number`.
 *
 * Out of scope: how the page draws a hint (`AdminScanView.test.tsx`), and
 * whether a hint's advice is good beyond the words checked here.
 */
import { describe, expect, it } from "vitest";

import {
  FFPROBE_PREFIX,
  INDEXED_SUFFIX,
  unmatchedHint,
} from "./unmatchedHints";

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

/** One `Reason<Name> = "<text>"` constant read out of a Go source. */
interface ReasonConstant {
  /** The constant's name without its `Reason` prefix, e.g. `NoSeasonFolder`. */
  name: string;
  /** The string literal's text, as the server persists and serves it. */
  text: string;
}

/**
 * readRepoFile returns a file of the repository as text. The path is derived
 * from `import.meta.url` with the URL API, as theme.test.ts derives its path,
 * and `node:fs` is reached through `process.getBuiltinModule` so tsc needs no
 * Node types.
 *
 * @param fromRoot - The path relative to the repository root.
 * @returns The file's text.
 * @throws Error (ENOENT) when the file does not exist.
 */
function readRepoFile(fromRoot: string): string {
  const { process } = globalThis as unknown as { process: NodeProcess };
  const path = decodeURIComponent(
    new URL(`../../../${fromRoot}`, import.meta.url).pathname,
  );
  return process.getBuiltinModule("node:fs").readFileSync(path, "utf8");
}

/** The Go sources whose `Reason…` constants are the texts a scan reports. */
const REASON_SOURCES = [
  "server/internal/naming/reasons.go",
  "server/internal/scanner/reasons.go",
];

/** A line declaring a `Reason…` constant, whatever its value's form. */
const DECLARATION = /^\s*Reason\w+\s*=/gm;

/**
 * A `Reason<Name> = "<text>"` declaration with a plain double-quoted value.
 * The text stops at the first `"`, so an escaped quote would leave a trailing
 * backslash that {@link REASONS}' check reports.
 */
const STRING_DECLARATION = /^\s*Reason(\w+)\s*=\s*"([^"\n]*)"/gm;

/** The text of each of {@link REASON_SOURCES}, in the same order. */
const SOURCES = REASON_SOURCES.map((path) => readRepoFile(path));

/** Every reason constant in {@link REASON_SOURCES}, in source order. */
const REASONS: ReasonConstant[] = SOURCES.flatMap((source) =>
  Array.from(source.matchAll(STRING_DECLARATION), (match) => ({
    name: match[1] ?? "",
    text: match[2] ?? "",
  })),
);

/** {@link REASONS} by name, to find an `…Indexed` constant's base. */
const BY_NAME = new Map(REASONS.map((reason) => [reason.name, reason.text]));

/** The `…Indexed` constants: a base reason for the copy the library plays. */
const INDEXED = REASONS.filter((reason) => reason.name.endsWith("Indexed"));

/** The server's text for a file below a series with no season folder. */
const NO_SEASON_FOLDER = "no season folder above the file";

describe("unmatchedHint", () => {
  it.each(REASONS)("gives Reason$name a non-empty hint", ({ text }) => {
    // Asserts: the hint's type and that it holds non-whitespace text.
    const hint = unmatchedHint(text);

    expect(typeof hint).toBe("string");
    expect(hint?.trim()).not.toBe("");
  });

  it.each(INDEXED)(
    "gives Reason$name, the copy the library plays, its own hint saying to keep it",
    ({ name, text }) => {
      // Asserts: the text is the base's plus INDEXED_SUFFIX; the hint differs from the base's; /keep/i in this hint and not in the base's.
      const base = BY_NAME.get(name.slice(0, -"Indexed".length));

      expect(base, `base of Reason${name}`).toBeDefined();
      expect(text).toBe(`${base ?? ""}${INDEXED_SUFFIX}`);
      const hint = unmatchedHint(text);
      const baseHint = unmatchedHint(base ?? "");
      expect(hint).toBeDefined();
      expect(hint).not.toBe(baseHint);
      expect(hint).toMatch(/keep/i);
      expect(baseHint).not.toMatch(/keep/i);
    },
  );

  it("gives an ffprobe refusal one hint, whether ffprobe's message is whole or cut short", () => {
    // Asserts: the hint for a whole message is non-empty; the hint for a cut one equals it.
    const whole = unmatchedHint(
      "ffprobe rejected the file: Invalid data found when processing input",
    );

    expect(whole?.trim()).toBeTruthy();
    expect(unmatchedHint("ffprobe rejected the file: Inva")).toBe(whole);
  });

  it("gives the bare ffprobe prefix, with no message after it, the ffprobe hint", () => {
    // Asserts: the hint for FFPROBE_PREFIX alone equals the hint for a whole ffprobe message.
    expect(unmatchedHint(FFPROBE_PREFIX)).toBe(
      unmatchedHint(
        "ffprobe rejected the file: Invalid data found when processing input",
      ),
    );
  });

  it.each([
    { label: "an unknown sentence", text: "not a recognised title" },
    { label: "the empty string", text: "" },
    { label: "a known text in capitals", text: NO_SEASON_FOLDER.toUpperCase() },
    { label: "a known text after a space", text: ` ${NO_SEASON_FOLDER}` },
    {
      label: "an unknown sentence with the Indexed suffix",
      text: `something${INDEXED_SUFFIX}`,
    },
    { label: "the Indexed suffix alone", text: INDEXED_SUFFIX },
    {
      label: "a known text with the ffprobe prefix inside it, not at the start",
      text: `${NO_SEASON_FOLDER}; ${FFPROBE_PREFIX}Invalid data`,
    },
  ])("gives no hint for $label", ({ text }) => {
    // Asserts: the return is undefined.
    expect(unmatchedHint(text)).toBeUndefined();
  });

  it("names the Season and Staffel folders and the season_number tag for a file with no season folder", () => {
    // Asserts: the hint holds Season, Staffel and season_number.
    const hint = unmatchedHint(NO_SEASON_FOLDER);

    expect(hint).toContain("Season");
    expect(hint).toContain("Staffel");
    expect(hint).toContain("season_number");
  });
});

describe("unmatchedHint drift guard", () => {
  it("reads every Reason constant of the server as a plain double-quoted string, at least 30 of them", () => {
    // Asserts: the count of extracted constants (>= 30, equal to the Reason… = lines); no text holds a backslash.
    const declarations = SOURCES.reduce(
      (count, source) => count + (source.match(DECLARATION)?.length ?? 0),
      0,
    );

    expect(REASONS.length).toBeGreaterThanOrEqual(30);
    expect(REASONS.length).toBe(declarations);
    expect(REASONS.filter((reason) => reason.text.includes("\\"))).toEqual([]);
  });

  it("finds at least one Indexed variant to check", () => {
    // Asserts: the count of …Indexed constants.
    expect(INDEXED.length).toBeGreaterThan(0);
  });

  it("matches the suffix and the prefix the server writes", () => {
    // Asserts: INDEXED_SUFFIX and FFPROBE_PREFIX values; errors.go holds the quoted prefix.
    expect(INDEXED_SUFFIX).toBe(
      "; this file is one the library currently plays",
    );
    expect(FFPROBE_PREFIX).toBe("ffprobe rejected the file: ");
    expect(readRepoFile("server/internal/media/errors.go")).toContain(
      '"ffprobe rejected the file: "',
    );
  });
});
