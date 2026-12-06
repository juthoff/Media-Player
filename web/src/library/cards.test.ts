/**
 * Tests for `titleCardItem` and `continueCardItem`, which turn a library
 * title or a title in progress into the props of one card in a `TitleRow`
 * (#1305, ADR 0036).
 *
 * Scenarios and the attributes each one checks:
 * 1. A movie's card opens its detail and plays it: the whole item — `key`
 *    (`movie/<id>`), `title`, `href` and `infoHref` (the title route),
 *    `playHref` (the play route), `placeholderSeed` (the id), `year`,
 *    `durationSeconds`, `genres` and `imageUrl` (`imageUrl(imageId)`), and no
 *    other prop.
 * 2. A series' card opens its detail, and so does its Play (a series plays
 *    from its detail): the whole item — `key` (`series/<id>`), `href`,
 *    `infoHref` and `playHref` (the series' title route), `year`, `genres`,
 *    `imageUrl`, and `durationSeconds` undefined.
 * 3. A title without a frame gets no image URL and `imageUrl` is not asked:
 *    the item's `imageUrl` and the number of calls to the `imageUrl`
 *    function.
 * 4. A frame id the client refuses (`..`) leaves the card without an image
 *    rather than throwing: the item's `imageUrl`, with the real client's
 *    `imageUrl`.
 * 5. A movie in progress resumes on click: `key` (`continue/movie/<id>`),
 *    `title`, `href` and `playHref` (the play route), `infoHref` (the movie's
 *    title route), `progress` (position over duration), `episodeLabel`
 *    (undefined) and `imageUrl`.
 * 6. An episode in progress is shown under its series' name with its
 *    label: `key` (`continue/episode/<id>`), `title` (the series title, or
 *    the episode's own when the series title is missing), `episodeLabel`
 *    (`S2:E4`, or undefined when either number is missing), `href` and
 *    `playHref` (the episode's play route), `infoHref` (undefined) and
 *    `progress`.
 * 7. A zero duration is no progress rather than a division by zero: the
 *    item's `progress` (0).
 * 8. An id is percent-encoded into every link: `href`, `infoHref` and
 *    `playHref` for an id holding `/`.
 * 9. A frameless title in progress still gets no image: `imageUrl`.
 * 10. `boundImageUrl` hands out the client's `imageUrl` bound to the client
 *     (#1340), so a card builder can call it detached: the URL it returns
 *     for a client whose `imageUrl` reads `this`.
 *
 * Out of scope: how the card draws these props (`ui/TitleCard.test.tsx`).
 * Both functions are pure, so they have no side effects beyond the calls to
 * `imageUrl` in scenario 3.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it, vi } from "vitest";

import { createApiClient } from "../api/client";
import { routeHash } from "../route";
import type { LibraryTitle } from "./buildRows";
import { boundImageUrl, continueCardItem, titleCardItem } from "./cards";

/** A movie as `listMovies` lists it. */
type MovieSummary = components["schemas"]["MovieSummary"];

/** A series as `listSeries` lists it. */
type SeriesSummary = components["schemas"]["SeriesSummary"];

/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/**
 * A stand-in for `ApiClient.imageUrl` that shows which id it was given.
 *
 * @param id - The frame's id.
 * @returns A recognisable URL for it.
 */
function fakeImageUrl(id: string): string {
  return `/img/${id}`;
}

/** A framed movie with every optional field set. */
const MOVIE: MovieSummary = {
  id: "m-1",
  libraryId: "lib-1",
  title: "The Third Man",
  year: 1949,
  durationSeconds: 6240,
  imageId: "img-m-1",
  genres: ["Film noir", "Thriller"],
  addedAt: "2026-08-01T09:00:00Z",
};

/** A framed series with every optional field set. */
const SERIES: SeriesSummary = {
  id: "s-1",
  libraryId: "lib-2",
  title: "Inspector Morse",
  year: 1987,
  seasonCount: 8,
  episodeCount: 33,
  imageId: "img-s-1",
  genres: ["Crime"],
  addedAt: "2026-08-01T09:00:00Z",
};

/** A movie in progress, a quarter watched. */
const MOVIE_IN_PROGRESS: ContinueWatchingItem = {
  itemType: "movie",
  itemId: "m-1",
  title: "The Third Man",
  imageId: "img-m-1",
  positionSeconds: 1500,
  durationSeconds: 6000,
  updatedAt: "2026-08-14T20:15:00Z",
};

/** An episode in progress, half watched. */
const EPISODE_IN_PROGRESS: ContinueWatchingItem = {
  itemType: "episode",
  itemId: "e-24",
  title: "The Wench Is Dead",
  seriesTitle: "Inspector Morse",
  seasonNumber: 2,
  episodeNumber: 4,
  imageId: "img-e-24",
  positionSeconds: 3000,
  durationSeconds: 6000,
  updatedAt: "2026-08-14T20:15:00Z",
};

describe("titleCardItem", () => {
  it("links a movie's card to its detail and its Play to the player", () => {
    // Asserts: the whole item — key, title, href, infoHref, playHref, placeholderSeed, year, durationSeconds, genres, imageUrl.
    const title: LibraryTitle = { type: "movie", summary: MOVIE };

    expect(titleCardItem(title, fakeImageUrl)).toEqual({
      key: "movie/m-1",
      title: "The Third Man",
      href: routeHash({ page: "title", type: "movie", id: "m-1" }),
      infoHref: routeHash({ page: "title", type: "movie", id: "m-1" }),
      playHref: routeHash({ page: "play", item: { type: "movie", id: "m-1" } }),
      placeholderSeed: "m-1",
      year: 1949,
      durationSeconds: 6240,
      genres: ["Film noir", "Thriller"],
      imageUrl: "/img/img-m-1",
    });
  });

  it("links a series' card, its More info and its Play to the series' detail", () => {
    // Asserts: the whole item — key, title, href, infoHref, playHref, placeholderSeed, year, genres, imageUrl; durationSeconds undefined.
    const title: LibraryTitle = { type: "series", summary: SERIES };
    const detail = routeHash({ page: "title", type: "series", id: "s-1" });

    const item = titleCardItem(title, fakeImageUrl);

    expect(item).toEqual({
      key: "series/s-1",
      title: "Inspector Morse",
      href: detail,
      infoHref: detail,
      playHref: detail,
      placeholderSeed: "s-1",
      year: 1987,
      genres: ["Crime"],
      imageUrl: "/img/img-s-1",
    });
    expect(item.durationSeconds).toBeUndefined();
  });

  it("gives a title without a frame no image URL and never asks for one", () => {
    // Asserts: imageUrl of the item; the imageUrl function's call count.
    const imageUrl = vi.fn(fakeImageUrl);
    const frameless: MovieSummary = { ...MOVIE };
    delete frameless.imageId;

    const item = titleCardItem({ type: "movie", summary: frameless }, imageUrl);

    expect(item.imageUrl).toBeUndefined();
    expect(imageUrl).not.toHaveBeenCalled();
  });

  it("gives a title whose frame id the client refuses no image URL instead of throwing", () => {
    // Asserts: imageUrl of the item, built with the real client's imageUrl.
    const client = createApiClient({
      fetch: vi.fn<typeof fetch>(),
      getToken: () => null,
    });

    const item = titleCardItem(
      { type: "movie", summary: { ...MOVIE, imageId: ".." } },
      client.imageUrl,
    );

    expect(item.imageUrl).toBeUndefined();
  });

  it("percent-encodes the id into every link", () => {
    // Asserts: href, infoHref and playHref for the id "a/b".
    const item = titleCardItem(
      { type: "movie", summary: { ...MOVIE, id: "a/b" } },
      fakeImageUrl,
    );

    expect(item.href).toBe("#/title/movie/a%2Fb");
    expect(item.infoHref).toBe("#/title/movie/a%2Fb");
    expect(item.playHref).toBe("#/play/movie/a%2Fb");
  });
});

describe("continueCardItem", () => {
  it("resumes a movie in progress on click, with More info on its detail", () => {
    // Asserts: key, title, href, playHref, infoHref, progress, episodeLabel, imageUrl.
    const play = routeHash({
      page: "play",
      item: { type: "movie", id: "m-1" },
    });

    const item = continueCardItem(MOVIE_IN_PROGRESS, fakeImageUrl);

    expect(item.key).toBe("continue/movie/m-1");
    expect(item.title).toBe("The Third Man");
    expect(item.href).toBe(play);
    expect(item.playHref).toBe(play);
    expect(item.infoHref).toBe(
      routeHash({ page: "title", type: "movie", id: "m-1" }),
    );
    expect(item.progress).toBe(0.25);
    expect(item.episodeLabel).toBeUndefined();
    expect(item.imageUrl).toBe("/img/img-m-1");
  });

  it("shows an episode in progress under its series' title with its label, resuming on click and with no More info", () => {
    // Asserts: key, title, episodeLabel, href, playHref, infoHref, progress.
    const play = routeHash({
      page: "play",
      item: { type: "episode", id: "e-24" },
    });

    const item = continueCardItem(EPISODE_IN_PROGRESS, fakeImageUrl);

    expect(item.key).toBe("continue/episode/e-24");
    expect(item.title).toBe("Inspector Morse");
    expect(item.episodeLabel).toBe("S2:E4");
    expect(item.href).toBe(play);
    expect(item.playHref).toBe(play);
    expect(item.infoHref).toBeUndefined();
    expect(item.progress).toBe(0.5);
  });

  it.each([
    { label: "null", seriesTitle: null },
    { label: "missing", seriesTitle: undefined },
  ])(
    "falls back to the episode's own title when its series title is $label",
    ({ seriesTitle }) => {
      // Asserts: title.
      const episode: ContinueWatchingItem = { ...EPISODE_IN_PROGRESS };
      if (seriesTitle === undefined) {
        delete episode.seriesTitle;
      } else {
        episode.seriesTitle = seriesTitle;
      }

      expect(continueCardItem(episode, fakeImageUrl).title).toBe(
        "The Wench Is Dead",
      );
    },
  );

  it.each([
    { label: "season number is null", patch: { seasonNumber: null } },
    { label: "episode number is null", patch: { episodeNumber: null } },
    {
      label: "both numbers are null",
      patch: { seasonNumber: null, episodeNumber: null },
    },
  ])("gives an episode no label when its $label", ({ patch }) => {
    // Asserts: episodeLabel.
    const episode: ContinueWatchingItem = { ...EPISODE_IN_PROGRESS, ...patch };

    expect(
      continueCardItem(episode, fakeImageUrl).episodeLabel,
    ).toBeUndefined();
  });

  it("gives an episode no label when its numbers are missing altogether", () => {
    // Asserts: episodeLabel.
    const episode: ContinueWatchingItem = { ...EPISODE_IN_PROGRESS };
    delete episode.seasonNumber;
    delete episode.episodeNumber;

    expect(
      continueCardItem(episode, fakeImageUrl).episodeLabel,
    ).toBeUndefined();
  });

  it("shows no progress for a zero duration rather than dividing by zero", () => {
    // Asserts: progress.
    const item = continueCardItem(
      { ...MOVIE_IN_PROGRESS, positionSeconds: 30, durationSeconds: 0 },
      fakeImageUrl,
    );

    expect(item.progress).toBe(0);
  });

  it("gives a frameless title in progress no image URL", () => {
    // Asserts: imageUrl.
    const frameless: ContinueWatchingItem = { ...EPISODE_IN_PROGRESS };
    delete frameless.imageId;

    expect(continueCardItem(frameless, fakeImageUrl).imageUrl).toBeUndefined();
  });

  it("percent-encodes the id into every link", () => {
    // Asserts: href, playHref and infoHref for the id "a/b".
    const item = continueCardItem(
      { ...MOVIE_IN_PROGRESS, itemId: "a/b" },
      fakeImageUrl,
    );

    expect(item.href).toBe("#/play/movie/a%2Fb");
    expect(item.playHref).toBe("#/play/movie/a%2Fb");
    expect(item.infoHref).toBe("#/title/movie/a%2Fb");
  });
});

describe("boundImageUrl", () => {
  it("calls the client's imageUrl on the client, even when called detached", () => {
    // Asserts: the URL the detached function returns.
    const client = {
      base: "/media",
      /**
       * Builds a URL from the client's own base, so it fails unbound.
       *
       * @param id - The frame's id.
       * @returns The URL under `base`.
       */
      imageUrl(this: { base: string }, id: string): string {
        return `${this.base}/img/${id}`;
      },
    };

    const imageUrl = boundImageUrl(client);

    expect(imageUrl("img-1")).toBe("/media/img/img-1");
  });
});
