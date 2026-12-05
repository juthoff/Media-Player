/**
 * Tests for `nextEpisode`, the rule that picks the episode after the one
 * playing (#1310, ADR 0036), and `toNextUp`, which turns that episode into
 * what the player shows and links to.
 *
 * Scenarios and the attributes each one checks:
 * 1. The next episode in the same season: the returned episode, whole.
 * 2. A gap in the numbering is no obstacle (1, 2, 5): the returned `id` after
 *    episode 2.
 * 3. Seasons and episodes are ordered by number, not by array position: the
 *    returned `id` within a season listed out of order, and across seasons
 *    listed out of order (the next season's lowest-numbered episode).
 * 4. The series is never changed: the input series `toEqual` a deep copy taken
 *    before the call, and the order of its `seasons` and `episodes` ids.
 * 5. A season's last episode leads to the first of the next season: the
 *    returned `id`.
 * 6. A season without episodes is skipped: the returned `id` after the last
 *    episode before it, and null when only empty seasons follow.
 * 7. The series' last episode has no next: the return value is null.
 * 8. An id the series does not hold has no next: the return value is null.
 * 9. Specials (season 0) and regular seasons never chain into each other: the
 *    next special within season 0, null after the last special, and a regular
 *    season's last episode leading to the next regular season.
 * 10. A season placed by embedded tags, with no folder and no title (null or
 *     absent), is an ordinary link in the chain: the returned `id` into and
 *     out of it.
 * 11. A series of one episode has no next: the return value is null.
 * 12. `toNextUp` with a frame: the whole `NextUp` (`id`, `title`,
 *     `episodeLabel` `S2:E5`, `href` `#/play/episode/...`, `imageUrl`), and
 *     the id `imageUrl` was called with.
 * 13. `toNextUp` without a frame: no `imageUrl` key at all, and `imageUrl`
 *     never called.
 * 14. `toNextUp` percent-encodes the id in `href` and leaves the untrusted
 *     title as it is: `href` and `title` for an id holding a slash and a
 *     title holding markup.
 * 15. `toNextUp` with a frame id the client refuses (it throws): no throw,
 *     and no `imageUrl` key, so the card falls back to no frame.
 *
 * Out of scope: fetching the series (`useNextEpisode.test.ts`) and drawing the
 * card (`NextEpisodeCard.test.tsx`).
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it, vi } from "vitest";

import { nextEpisode, toNextUp } from "./nextEpisode";

/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];

/** One season inside a series. */
type Season = components["schemas"]["Season"];

/** One episode inside a season. */
type EpisodeSummary = components["schemas"]["EpisodeSummary"];

/** The series every fixture belongs to. */
const SERIES_ID = "s-7";

/**
 * Builds an episode of {@link SERIES_ID}.
 *
 * @param id - Its id.
 * @param seasonNumber - The season it is in.
 * @param episodeNumber - Its number in that season.
 * @param extra - Fields over the defaults.
 * @returns The episode.
 */
function episode(
  id: string,
  seasonNumber: number,
  episodeNumber: number,
  extra: Partial<EpisodeSummary> = {},
): EpisodeSummary {
  return {
    id,
    seriesId: SERIES_ID,
    seasonId: `season-${seasonNumber}`,
    seasonNumber,
    episodeNumber,
    title: `Episode ${id}`,
    ...extra,
  };
}

/**
 * Builds a folder season holding `episodes`, in the order given.
 *
 * @param number - The season number.
 * @param episodes - Its episodes.
 * @param extra - Fields over the defaults, such as a `title`.
 * @returns The season.
 */
function season(
  number: number,
  episodes: EpisodeSummary[],
  extra: Partial<Season> = {},
): Season {
  return {
    id: `season-${number}`,
    seriesId: SERIES_ID,
    number,
    title: `Season ${number}`,
    numberingMode: "season-relative",
    episodeCount: episodes.length,
    episodes,
    ...extra,
  };
}

/**
 * Builds a series of {@link SERIES_ID} holding `seasons`, in the order given.
 *
 * @param seasons - Its seasons.
 * @returns The series.
 */
function series(seasons: Season[]): Series {
  return {
    id: SERIES_ID,
    libraryId: "lib-1",
    title: "Inspector Morse",
    seasonCount: seasons.length,
    episodeCount: seasons.reduce((n, s) => n + s.episodes.length, 0),
    seasons,
    addedAt: "2026-08-01T09:00:00Z",
    updatedAt: "2026-08-01T09:00:00Z",
  };
}

/** Specials, then seasons 1 (two episodes) and 2 (three), all in order. */
const MORSE = series([
  season(0, [episode("e-01", 0, 1), episode("e-02", 0, 2)], {
    title: "Specials",
  }),
  season(1, [episode("e-11", 1, 1), episode("e-12", 1, 2)]),
  season(2, [
    episode("e-21", 2, 1),
    episode("e-22", 2, 2),
    episode("e-23", 2, 3),
  ]),
]);

/**
 * The id of the episode after `id` in `of`, or null.
 *
 * @param of - The series.
 * @param id - The episode playing.
 * @returns The next episode's id, or null when there is none.
 */
function nextId(of: Series, id: string): string | null {
  return nextEpisode(of, id)?.id ?? null;
}

describe("nextEpisode", () => {
  it("returns the next episode in the same season", () => {
    // Asserts: the returned episode, whole.
    expect(nextEpisode(MORSE, "e-21")).toEqual(episode("e-22", 2, 2));
  });

  it("steps over a gap in the numbering", () => {
    // Asserts: the returned id after episode 2 of a season numbered 1, 2, 5.
    const gapped = series([
      season(1, [
        episode("e-1", 1, 1),
        episode("e-2", 1, 2),
        episode("e-5", 1, 5),
      ]),
    ]);

    expect(nextId(gapped, "e-2")).toBe("e-5");
  });

  it("orders seasons and episodes by number, not by their place in the arrays", () => {
    // Asserts: the returned id within an unordered season and across unordered seasons.
    const shuffled = series([
      season(2, [
        episode("e-23", 2, 3),
        episode("e-21", 2, 1),
        episode("e-22", 2, 2),
      ]),
      season(1, [episode("e-12", 1, 2), episode("e-11", 1, 1)]),
    ]);

    expect(nextId(shuffled, "e-11")).toBe("e-12");
    expect(nextId(shuffled, "e-12")).toBe("e-21");
    expect(nextId(shuffled, "e-21")).toBe("e-22");
    expect(nextId(shuffled, "e-23")).toBeNull();
  });

  it("never changes the series it is given", () => {
    // Asserts: the input equals its earlier deep copy; the order of season and episode ids.
    const shuffled = series([
      season(2, [episode("e-22", 2, 2), episode("e-21", 2, 1)]),
      season(1, [episode("e-12", 1, 2), episode("e-11", 1, 1)]),
    ]);
    const before = structuredClone(shuffled);

    nextEpisode(shuffled, "e-11");
    nextEpisode(shuffled, "e-12");

    expect(shuffled).toEqual(before);
    expect(shuffled.seasons.map((s) => s.number)).toEqual([2, 1]);
    expect(shuffled.seasons.map((s) => s.episodes.map((e) => e.id))).toEqual([
      ["e-22", "e-21"],
      ["e-12", "e-11"],
    ]);
  });

  it("leads from a season's last episode to the first of the next season", () => {
    // Asserts: the returned id.
    expect(nextId(MORSE, "e-12")).toBe("e-21");
  });

  it("skips seasons without episodes", () => {
    // Asserts: the returned id across an empty season; null when only empty seasons follow.
    const holed = series([
      season(1, [episode("e-11", 1, 1)]),
      season(2, []),
      season(3, [episode("e-31", 3, 1)]),
      season(4, []),
    ]);

    expect(nextId(holed, "e-11")).toBe("e-31");
    expect(nextId(holed, "e-31")).toBeNull();
  });

  it("returns null after the series' last episode", () => {
    // Asserts: the return value.
    expect(nextEpisode(MORSE, "e-23")).toBeNull();
  });

  it("returns null for an id the series does not hold", () => {
    // Asserts: the return value for an unknown id and an empty one.
    expect(nextEpisode(MORSE, "e-99")).toBeNull();
    expect(nextEpisode(MORSE, "")).toBeNull();
  });

  it("keeps specials and regular seasons apart", () => {
    // Asserts: the next special; null after the last special; a regular season's last episode into the next regular one.
    expect(nextId(MORSE, "e-01")).toBe("e-02");
    expect(nextId(MORSE, "e-02")).toBeNull();
    expect(nextId(MORSE, "e-12")).toBe("e-21");

    // Specials listed between the regular seasons are still skipped.
    const between = series([
      season(1, [episode("e-11", 1, 1)]),
      season(0, [episode("e-01", 0, 1)], { title: "Specials" }),
      season(2, [episode("e-21", 2, 1)]),
    ]);
    expect(nextId(between, "e-11")).toBe("e-21");
    expect(nextId(between, "e-01")).toBeNull();
  });

  it("chains through a season placed by embedded tags, with no folder and no title", () => {
    // Asserts: the returned id into and out of a season whose title is null, and one whose title is absent.
    const tagged = series([
      season(2, [episode("e-21", 2, 1)]),
      season(3, [episode("e-31", 3, 1)], { title: null }),
      season(4, [episode("e-41", 4, 1)]),
    ]);
    const untitled = season(5, [episode("e-51", 5, 1)]);
    delete untitled.title;
    const withAbsentTitle = series([...tagged.seasons, untitled]);

    expect(nextId(tagged, "e-21")).toBe("e-31");
    expect(nextId(tagged, "e-31")).toBe("e-41");
    expect(nextId(withAbsentTitle, "e-41")).toBe("e-51");
  });

  it("returns null for a series of one episode", () => {
    // Asserts: the return value.
    const single = series([season(1, [episode("e-11", 1, 1)])]);

    expect(nextEpisode(single, "e-11")).toBeNull();
  });
});

describe("toNextUp", () => {
  it("builds the label, the play route and the frame's URL", () => {
    // Asserts: the whole NextUp; the id imageUrl was called with.
    const imageUrl = vi.fn((id: string) => `/img/${id}`);

    const next = toNextUp(
      episode("e-25", 2, 5, { title: "Last Seen Wearing", imageId: "img-25" }),
      imageUrl,
    );

    expect(next).toEqual({
      id: "e-25",
      title: "Last Seen Wearing",
      episodeLabel: "S2:E5",
      href: "#/play/episode/e-25",
      imageUrl: "/img/img-25",
    });
    expect(imageUrl.mock.calls).toEqual([["img-25"]]);
  });

  it("leaves imageUrl out for an episode without a frame", () => {
    // Asserts: the imageUrl key's absence; the whole NextUp; imageUrl's call count.
    const imageUrl = vi.fn((id: string) => `/img/${id}`);

    const next = toNextUp(episode("e-11", 1, 1), imageUrl);

    expect("imageUrl" in next).toBe(false);
    expect(next).toEqual({
      id: "e-11",
      title: "Episode e-11",
      episodeLabel: "S1:E1",
      href: "#/play/episode/e-11",
    });
    expect(imageUrl).not.toHaveBeenCalled();
  });

  it("percent-encodes the id in href and keeps an untrusted title as it is", () => {
    // Asserts: href for an id with a slash; title holding markup.
    const next = toNextUp(
      episode("a/b c", 0, 3, { title: "<b>Specials</b>" }),
      (id) => `/img/${id}`,
    );

    expect(next.href).toBe("#/play/episode/a%2Fb%20c");
    expect(next.title).toBe("<b>Specials</b>");
    expect(next.episodeLabel).toBe("S0:E3");
  });

  it("drops a frame the client refuses instead of throwing", () => {
    // Asserts: no throw; the imageUrl key's absence.
    const refuse = (): string => {
      throw new Error("unsafe id");
    };

    const next = toNextUp(episode("e-11", 1, 1, { imageId: ".." }), refuse);

    expect("imageUrl" in next).toBe(false);
  });
});
