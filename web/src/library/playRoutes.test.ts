/**
 * Tests for `playRoutes`, the play route and Start over route of a title's
 * primary button, shared by a movie's actions and a series' pick (#1397).
 *
 * Scenarios and the attributes each one checks:
 * 1. A title not resuming plays from the start: the returned `href` (the play
 *    route with no query) and `startOverHref` (null), for a movie and for an
 *    episode.
 * 2. A title resuming offers Start over: the returned `href` (the play route
 *    with `?start=resume`) and `startOverHref` (the play route with
 *    `?start=begin`), for a movie and for an episode.
 * 3. An id holding a slash is percent-encoded in both routes: `href` and
 *    `startOverHref` carry `a%2Fb`.
 * 4. Every route round-trips through `parseRoute`: the parsed route's `page`,
 *    `item` (type and decoded id) and `start` (absent, `resume` or `begin`).
 *
 * Out of scope: how the buttons are drawn and labelled
 * (`detail/TitleDetail.test.tsx`, `pickAction.test.ts`) and how a hash is
 * parsed in general (`route.test.ts`). The function is pure.
 */
import { describe, expect, it } from "vitest";

import type { PlaybackItem } from "../player/usePlayback";
import { parseRoute } from "../route";
import { playRoutes } from "./playRoutes";

/** A movie with a plain id. */
const MOVIE: PlaybackItem = { type: "movie", id: "42" };

/** An episode with a plain id. */
const EPISODE: PlaybackItem = { type: "episode", id: "e-7" };

/** A movie whose id needs percent-encoding. */
const SLASHED: PlaybackItem = { type: "movie", id: "a/b" };

describe("playRoutes", () => {
  it.each([
    { label: "a movie", item: MOVIE, href: "#/play/movie/42" },
    { label: "an episode", item: EPISODE, href: "#/play/episode/e-7" },
  ])("plays $label from the start when not resuming", ({ item, href }) => {
    // Asserts: href and startOverHref.
    expect(playRoutes(item, false)).toEqual({ href, startOverHref: null });
  });

  it.each([
    { label: "a movie", item: MOVIE, path: "#/play/movie/42" },
    { label: "an episode", item: EPISODE, path: "#/play/episode/e-7" },
  ])("resumes $label with a Start over route", ({ item, path }) => {
    // Asserts: href and startOverHref.
    expect(playRoutes(item, true)).toEqual({
      href: `${path}?start=resume`,
      startOverHref: `${path}?start=begin`,
    });
  });

  it("percent-encodes an id holding a slash in both routes", () => {
    // Asserts: href when not resuming; href and startOverHref when resuming.
    expect(playRoutes(SLASHED, false).href).toBe("#/play/movie/a%2Fb");
    expect(playRoutes(SLASHED, true)).toEqual({
      href: "#/play/movie/a%2Fb?start=resume",
      startOverHref: "#/play/movie/a%2Fb?start=begin",
    });
  });

  it.each([
    { label: "a movie", item: MOVIE },
    { label: "an episode", item: EPISODE },
    { label: "an id needing encoding", item: SLASHED },
  ])("returns routes that parse back to $label", ({ item }) => {
    // Asserts: the parsed page, item and start of each returned route.
    const plain = playRoutes(item, false);
    const resuming = playRoutes(item, true);

    expect(parseRoute(plain.href)).toEqual({ page: "play", item });
    expect(parseRoute(resuming.href)).toEqual({
      page: "play",
      item,
      start: "resume",
    });
    expect(parseRoute(resuming.startOverHref ?? "")).toEqual({
      page: "play",
      item,
      start: "begin",
    });
  });
});
