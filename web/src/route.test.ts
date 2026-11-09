/**
 * Tests for `parsePlayRoute`, which reads the item to play out of the URL hash.
 *
 * Scenarios and the attributes each one checks:
 * 1. A play hash names the item: the returned `type` and `id` for a movie and
 *    for an episode whose id is percent-encoded.
 * 2. Anything else is not a play route: the return is `null` for an empty
 *    hash, a bare `#` or `#/`, an unknown item type, a missing or empty id, a
 *    trailing extra segment, a different first segment, and a malformed
 *    percent-encoding.
 * 3. An id that is, or decodes to, a dot segment is refused: the return is
 *    `null` for a literal `..`, a literal `.`, and `%2e%2e` / `%2E`, on both
 *    item types.
 *
 * Out of scope: listening for `hashchange`, which is the caller's job.
 */
import { describe, expect, it } from "vitest";

import { parsePlayRoute } from "./route";

describe("parsePlayRoute", () => {
  it("reads a movie id from #/play/movie/{id}", () => {
    // Asserts: returned type and id.
    expect(parsePlayRoute("#/play/movie/42")).toEqual({
      type: "movie",
      id: "42",
    });
  });

  it("decodes a percent-encoded episode id from #/play/episode/{id}", () => {
    // Asserts: returned type and the decoded id.
    expect(parsePlayRoute("#/play/episode/a%2Fb")).toEqual({
      type: "episode",
      id: "a/b",
    });
  });

  it.each([
    "",
    "#",
    "#/",
    "#/play/series/1",
    "#/play/movie/",
    "#/play/movie",
    "#/play/movie/1/extra",
    "#/other/movie/1",
    "#/play/movie/%E0%A4%A",
  ])("returns null for %j", (hash) => {
    // Asserts: the return is null.
    expect(parsePlayRoute(hash)).toBeNull();
  });

  it.each([
    "#/play/movie/%2e%2e",
    "#/play/movie/%2E",
    "#/play/movie/..",
    "#/play/episode/.",
  ])("returns null for the dot-segment id in %j", (hash) => {
    // Asserts: the return is null.
    expect(parsePlayRoute(hash)).toBeNull();
  });
});
