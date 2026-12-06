/**
 * Tests for `format`, the pure helpers a title card uses to turn a title's
 * metadata into the short strings it shows (#1303, ADR 0036).
 *
 * Scenarios and the attributes each one checks:
 * 1. `formatRuntime` has nothing to show for a missing or meaningless
 *    duration: the return is `null` for `null`, `undefined`, `NaN`, a negative
 *    number and `0`.
 * 2. `formatRuntime` shows minutes under an hour: the returned string for
 *    2700 s (`45 min`), 89 s (`1 min`) and 90 s (`2 min`).
 * 3. `formatRuntime` shows hours and minutes, rounding to the nearest minute:
 *    the returned string for 5460.5 s (`1 h 31 min`) and 5400 s
 *    (`1 h 30 min`).
 * 4. `formatRuntime` drops a zero minute part: the returned string for
 *    3600 s and 7200 s, and for 3599 s, which rounds up to a whole hour.
 * 5. `formatRuntime` never shows `0 min` for a positive duration: the
 *    returned string for 59 s, 29 s and 1 s is `1 min`.
 * 6. `episodeLabel` writes season and episode as `S{season}:E{episode}`: the
 *    returned string for (2, 4) and (10, 12).
 * 7. `initials` takes the first letter of the first two words, upper-cased:
 *    the returned string for `The Third Man`, `the third man`, `noir`, a title
 *    with leading, trailing and doubled whitespace, and words split by a tab.
 * 8. `initials` of a blank title is empty: the returned string for `""` and
 *    two spaces.
 * 9. `initials` upper-cases accented letters and keeps a letter outside the
 *    BMP whole: the returned string for `élan vital` and for a title starting
 *    with U+1D538 MATHEMATICAL DOUBLE-STRUCK CAPITAL A.
 * 10. `placeholderVariant` is deterministic: the return for the same seed,
 *     called twice, is equal.
 * 11. `placeholderVariant` stays in range: for 50 seeds, the empty seed and a
 *     non-ASCII seed, the return is an integer in [0, 6).
 * 12. `placeholderVariant` spreads seeds over its variants: the number of
 *     distinct returns over the seeds `a` to `z` is at least 3.
 * 13. `formatClock` writes a position as a clock, minutes and seconds under
 *     an hour (#1306): the returned string for 0 (`0:00`), 5 (`0:05`), 75
 *     (`1:15`) and 3599.9 (`59:59`, the fraction dropped).
 * 14. `formatClock` adds hours from one hour on, padding the minutes: the
 *     returned string for 3723 (`1:02:03`) and 36000 (`10:00:00`).
 * 15. `formatClock` shows `0:00` for a meaningless position: the returned
 *     string for a negative number, `NaN`, `Infinity` and `-Infinity`.
 * 16. `countLabel` writes a count before the singular for one and the plural
 *     otherwise (#1340): the returned string for 1, 0, 2 and 12 seasons, and
 *     for a phrase whose verb agrees (`1 title matches`, `3 titles match`).
 * 17. `watchedPercent` rounds a watched fraction to a whole percentage
 *     (#1340): the return for 0, 0.25, 0.333 and 1.
 * 18. `watchedPercent` clamps to 0..100: the return for -0.5 and 1.7.
 * 19. `watchedPercent` has nothing to show for no fraction: the return is
 *     null for `undefined` and `NaN`.
 * 20. `initials` takes whole graphemes (#1334): a letter followed by a
 *     combining accent is one initial, upper-cased with its accent kept.
 * 21. `initials` skips what draws nothing before a word's first letter
 *     (#1334): the returned string for words led by a bidi isolate, a
 *     zero-width joiner, a byte order mark and a lone combining mark.
 * 22. `initials` counts only words with a letter or digit (#1334): a word of
 *     a joiner or of punctuation is passed over for the next; `(500)` gives
 *     `5`.
 * 23. `initials` of a title of format characters only is empty (#1334).
 *
 * Out of scope: a Turkish-locale `i` in `initials` (the result follows the
 * runtime's locale through `toLocaleUpperCase`), and which variant a given
 * seed maps to (only the range and spread are specified).
 */
import { describe, expect, it } from "vitest";

import {
  countLabel,
  episodeLabel,
  formatClock,
  formatRuntime,
  initials,
  placeholderVariant,
  watchedPercent,
} from "./format";

/** The number of placeholder variants `placeholderVariant` chooses between. */
const VARIANT_COUNT = 6;

/** U+00E9 LATIN SMALL LETTER E WITH ACUTE, written by code point so no tool re-encodes it. */
const E_ACUTE = String.fromCodePoint(0x00e9);

/** U+00C9 LATIN CAPITAL LETTER E WITH ACUTE, the upper case of {@link E_ACUTE}. */
const CAPITAL_E_ACUTE = String.fromCodePoint(0x00c9);

/** U+1D538 MATHEMATICAL DOUBLE-STRUCK CAPITAL A, one code point held as a surrogate pair. */
const DOUBLE_STRUCK_A = String.fromCodePoint(0x1d538);

/** U+0301 COMBINING ACUTE ACCENT. */
const COMBINING_ACUTE = String.fromCodePoint(0x0301);

/** U+2067 RIGHT-TO-LEFT ISOLATE, a format character that draws nothing. */
const RIGHT_TO_LEFT_ISOLATE = String.fromCodePoint(0x2067);

/** U+2069 POP DIRECTIONAL ISOLATE. */
const POP_ISOLATE = String.fromCodePoint(0x2069);

/** U+200D ZERO WIDTH JOINER. */
const ZERO_WIDTH_JOINER = String.fromCodePoint(0x200d);

/** U+FEFF ZERO WIDTH NO-BREAK SPACE (byte order mark), not whitespace to `\s`. */
const BYTE_ORDER_MARK = String.fromCodePoint(0xfeff);

describe("formatRuntime", () => {
  it.each([
    { label: "null", seconds: null },
    { label: "undefined", seconds: undefined },
    { label: "NaN", seconds: Number.NaN },
    { label: "a negative duration", seconds: -60 },
    { label: "zero", seconds: 0 },
  ])("returns null for $label", ({ seconds }) => {
    // Asserts: the return is null.
    expect(formatRuntime(seconds)).toBeNull();
  });

  it.each([
    { seconds: 2700, text: "45 min" },
    { seconds: 89, text: "1 min" },
    { seconds: 90, text: "2 min" },
  ])("shows $seconds s as $text", ({ seconds, text }) => {
    // Asserts: the returned string.
    expect(formatRuntime(seconds)).toBe(text);
  });

  it.each([
    { seconds: 5460.5, text: "1 h 31 min" },
    { seconds: 5400, text: "1 h 30 min" },
  ])(
    "shows $seconds s as $text, rounded to the nearest minute",
    ({ seconds, text }) => {
      // Asserts: the returned string.
      expect(formatRuntime(seconds)).toBe(text);
    },
  );

  it.each([
    { seconds: 3600, text: "1 h" },
    { seconds: 7200, text: "2 h" },
    { seconds: 3599, text: "1 h" },
  ])(
    "shows $seconds s as $text with no zero minute part",
    ({ seconds, text }) => {
      // Asserts: the returned string.
      expect(formatRuntime(seconds)).toBe(text);
    },
  );

  it.each([{ seconds: 59 }, { seconds: 29 }, { seconds: 1 }])(
    "shows a positive $seconds s as 1 min, never 0 min",
    ({ seconds }) => {
      // Asserts: the returned string.
      expect(formatRuntime(seconds)).toBe("1 min");
    },
  );
});

describe("episodeLabel", () => {
  it.each([
    { season: 2, episode: 4, text: "S2:E4" },
    { season: 10, episode: 12, text: "S10:E12" },
  ])(
    "labels season $season episode $episode as $text",
    ({ season, episode, text }) => {
      // Asserts: the returned string.
      expect(episodeLabel(season, episode)).toBe(text);
    },
  );
});

describe("initials", () => {
  it.each([
    { title: "The Third Man", text: "TT" },
    { title: "the third man", text: "TT" },
    { title: "noir", text: "N" },
    { title: "  Night   and the City ", text: "NA" },
    { title: "Kiss\tMe Deadly", text: "KM" },
  ])("takes $text from $title", ({ title, text }) => {
    // Asserts: the returned string.
    expect(initials(title)).toBe(text);
  });

  it.each([{ title: "" }, { title: "  " }])(
    "returns an empty string for the blank title $title",
    ({ title }) => {
      // Asserts: the returned string is empty.
      expect(initials(title)).toBe("");
    },
  );

  it("upper-cases an accented first letter", () => {
    // Asserts: the returned string.
    expect(initials(`${E_ACUTE}lan vital`)).toBe(`${CAPITAL_E_ACUTE}V`);
  });

  it("keeps a first letter outside the BMP whole rather than splitting its surrogate pair", () => {
    // Asserts: the returned string.
    expect(initials(`${DOUBLE_STRUCK_A}lpha Beta`)).toBe(`${DOUBLE_STRUCK_A}B`);
  });

  it("takes a letter with its combining accent as one initial", () => {
    // Asserts: the returned string keeps the decomposed accent on its letter.
    expect(initials(`e${COMBINING_ACUTE}lan vital`)).toBe(
      `E${COMBINING_ACUTE}V`,
    );
  });

  it.each([
    { label: "a bidi isolate", prefix: RIGHT_TO_LEFT_ISOLATE },
    { label: "a zero-width joiner", prefix: ZERO_WIDTH_JOINER },
    { label: "a byte order mark", prefix: BYTE_ORDER_MARK },
    { label: "a lone combining mark", prefix: COMBINING_ACUTE },
  ])("skips $label before a word's first letter", ({ prefix }) => {
    // Asserts: the returned string has no invisible or mark-only initial.
    expect(initials(`${prefix}Noir ${prefix}City`)).toBe("NC");
  });

  it("skips a word that holds no letter or digit and takes the next", () => {
    // Asserts: the returned string for a title with an invisible word and a punctuation word.
    expect(initials(`${ZERO_WIDTH_JOINER} Noir - City`)).toBe("NC");
    expect(initials("(500) Days of Summer")).toBe("5D");
  });

  it("is empty for a title of invisible characters only", () => {
    // Asserts: the returned string.
    expect(initials(`${RIGHT_TO_LEFT_ISOLATE}${POP_ISOLATE}`)).toBe("");
  });
});

describe("placeholderVariant", () => {
  it("returns the same variant for the same seed", () => {
    // Asserts: two returns for one seed are equal.
    expect(placeholderVariant("movie-42")).toBe(placeholderVariant("movie-42"));
  });

  it("returns an integer from 0 to 5 for every seed", () => {
    // Asserts: per seed, Number.isInteger of the return and its range.
    const seeds = [
      ...Array.from({ length: 50 }, (_, index) => `seed-${index}`),
      "",
      `${E_ACUTE}${DOUBLE_STRUCK_A}`,
    ];

    for (const seed of seeds) {
      const variant = placeholderVariant(seed);
      expect(Number.isInteger(variant), seed).toBe(true);
      expect(variant, seed).toBeGreaterThanOrEqual(0);
      expect(variant, seed).toBeLessThan(VARIANT_COUNT);
    }
  });

  it("spreads the seeds a to z over at least three variants", () => {
    // Asserts: the number of distinct returns.
    const letters = Array.from({ length: 26 }, (_, index) =>
      String.fromCharCode(0x61 + index),
    );

    expect(
      new Set(letters.map(placeholderVariant)).size,
    ).toBeGreaterThanOrEqual(3);
  });
});

describe("formatClock", () => {
  it.each([
    { seconds: 0, text: "0:00" },
    { seconds: 5, text: "0:05" },
    { seconds: 75, text: "1:15" },
    { seconds: 3599.9, text: "59:59" },
  ])("shows $seconds s as $text", ({ seconds, text }) => {
    // Asserts: the returned string.
    expect(formatClock(seconds)).toBe(text);
  });

  it.each([
    { seconds: 3723, text: "1:02:03" },
    { seconds: 36000, text: "10:00:00" },
  ])("shows $seconds s as $text, with hours", ({ seconds, text }) => {
    // Asserts: the returned string.
    expect(formatClock(seconds)).toBe(text);
  });

  it.each([
    { label: "a negative position", seconds: -5 },
    { label: "NaN", seconds: Number.NaN },
    { label: "Infinity", seconds: Number.POSITIVE_INFINITY },
    { label: "-Infinity", seconds: Number.NEGATIVE_INFINITY },
  ])("shows 0:00 for $label", ({ seconds }) => {
    // Asserts: the returned string.
    expect(formatClock(seconds)).toBe("0:00");
  });
});

describe("countLabel", () => {
  it.each([
    { count: 1, text: "1 season" },
    { count: 0, text: "0 seasons" },
    { count: 2, text: "2 seasons" },
    { count: 12, text: "12 seasons" },
  ])("labels $count as $text", ({ count, text }) => {
    // Asserts: the returned string.
    expect(countLabel(count, "season", "seasons")).toBe(text);
  });

  it.each([
    { count: 1, text: "1 title matches" },
    { count: 3, text: "3 titles match" },
  ])("labels $count with an agreeing verb as $text", ({ count, text }) => {
    // Asserts: the returned string.
    expect(countLabel(count, "title matches", "titles match")).toBe(text);
  });
});

describe("watchedPercent", () => {
  it.each([
    { fraction: 0, percent: 0 },
    { fraction: 0.25, percent: 25 },
    { fraction: 0.333, percent: 33 },
    { fraction: 1, percent: 100 },
  ])("rounds $fraction to $percent", ({ fraction, percent }) => {
    // Asserts: the return.
    expect(watchedPercent(fraction)).toBe(percent);
  });

  it.each([
    { fraction: -0.5, percent: 0 },
    { fraction: 1.7, percent: 100 },
  ])("clamps $fraction to $percent", ({ fraction, percent }) => {
    // Asserts: the return.
    expect(watchedPercent(fraction)).toBe(percent);
  });

  it.each([
    { label: "undefined", fraction: undefined },
    { label: "NaN", fraction: Number.NaN },
  ])("returns null for $label", ({ fraction }) => {
    // Asserts: the return is null.
    expect(watchedPercent(fraction)).toBeNull();
  });
});
