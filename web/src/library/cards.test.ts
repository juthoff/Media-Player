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
 *    `playHref` (the episode's play route), `infoHref` (undefined, for a
 *    listing that names no series) and `progress`.
 * 7. A zero duration is no progress rather than a division by zero: the
 *    item's `progress` (0).
 * 8. An id is percent-encoded into every link: `href`, `infoHref` and
 *    `playHref` for an id holding `/`.
 * 9. A frameless title in progress still gets no image: `imageUrl`.
 * 10. `boundImageUrl` hands out the client's `imageUrl` bound to the client
 *     (#1340), so a card builder can call it detached: the URL it returns
 *     for a client whose `imageUrl` reads `this`.
 * 11. An episode whose listing names its series is the series' card (#54,
 *     ADR 0041): `title` (the series title), `episodeLabel` (`S2:E4`), `href`
 *     and `playHref` (the episode's play route), `infoHref` (the series'
 *     title route), `imageUrl` (the season cover's frame) and `progress`.
 * 12. The episode's own frame stands in for a season cover that is missing,
 *     or that the client refuses (`..`): `imageUrl`, with the fake builder
 *     and with the real client's `imageUrl`.
 * 13. An episode the listing moved on to, at position 0, plays from the
 *     start with an empty bar: `progress` (0), `href` and `playHref` (the
 *     episode's play route, with no start).
 * 14. A movie's card ignores a series id and a season cover should the
 *     listing carry them: `title`, `infoHref` (the movie's title route) and
 *     `imageUrl` (its own frame).
 *
 * A series' portrait picture (#86, `posterImageId`) and the card's shape:
 * 15. A movie's card is the same whatever shape is asked for: per shape
 *     (omitted, `landscape`, `portrait`), `imageUrl` (its `imageId`'s URL),
 *     `shape` (not `portrait`) and `imageAnchor` (undefined).
 * 16. A series with a portrait picture, asked for a portrait card, shows the
 *     picture whole: `imageUrl` (the `posterImageId`'s URL), `shape`
 *     (`portrait`) and `imageAnchor` (undefined).
 * 17. A series with a portrait picture on a landscape card shows the
 *     picture's top: per shape (omitted, `landscape`), `imageUrl` (the
 *     `posterImageId`'s URL), `shape` (not `portrait`) and `imageAnchor`
 *     (`top`).
 * 18. A series without a portrait picture keeps its `imageId`: per
 *     `posterImageId` (missing, null) and shape (`landscape`, `portrait`),
 *     `imageUrl` (the `imageId`'s URL), `shape` (`portrait` exactly when
 *     asked for) and `imageAnchor` (undefined).
 * 19. A portrait picture the client refuses (`..`) counts as none: per shape,
 *     `imageUrl` (the real client's URL of the `imageId`), `shape` (`portrait`
 *     exactly when asked for) and `imageAnchor` (undefined).
 * 20. A title in progress never takes a shape or an anchor: `shape` and
 *     `imageAnchor` of a movie's and an episode's item (undefined).
 * 21. `listShape` is portrait only for a list of series: its answer for an
 *     empty list, one movie, movies, movies and series mixed (`landscape`),
 *     one series and several series (`portrait`).
 *
 * Out of scope: how the card draws these props (`ui/TitleCard.test.tsx`).
 * Every function here is pure, so there are no side effects beyond the
 * calls to `imageUrl` in scenario 3.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it, vi } from "vitest";

import { createApiClient } from "../api/client";
import { routeHash } from "../route";
import { fakeImageUrl } from "../testing/fixtures";
import type { CardShape } from "../ui/TitleCard";
import type { LibraryTitle } from "./buildRows";
import {
  boundImageUrl,
  continueCardItem,
  listShape,
  titleCardItem,
} from "./cards";

/** A movie as `listMovies` lists it. */
type MovieSummary = components["schemas"]["MovieSummary"];

/** A series as `listSeries` lists it. */
type SeriesSummary = components["schemas"]["SeriesSummary"];

/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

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

/** The same series with a portrait picture of its poster (#86). */
const POSTERED_SERIES: SeriesSummary = {
  ...SERIES,
  posterImageId: "img-s-1-poster",
};

/** A second series, so a list can hold more than one. */
const OTHER_SERIES: SeriesSummary = {
  ...SERIES,
  id: "s-2",
  title: "Line of Duty",
};

/** A second movie, so a list can hold more than one. */
const OTHER_MOVIE: MovieSummary = { ...MOVIE, id: "m-2", title: "Zulu" };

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

/** The same episode as the listing names it since #54: its series and its season's cover. */
const SERIES_EPISODE_IN_PROGRESS: ContinueWatchingItem = {
  ...EPISODE_IN_PROGRESS,
  seriesId: "s-1",
  seasonImageId: "img-season-2",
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

  it("shows an episode of a named series as the series, on its season's cover, playing the episode, with More info on the series' detail", () => {
    // Asserts: title, episodeLabel, href, playHref, infoHref, imageUrl, progress.
    const play = routeHash({
      page: "play",
      item: { type: "episode", id: "e-24" },
    });

    const item = continueCardItem(SERIES_EPISODE_IN_PROGRESS, fakeImageUrl);

    expect(item.title).toBe("Inspector Morse");
    expect(item.episodeLabel).toBe("S2:E4");
    expect(item.href).toBe(play);
    expect(item.playHref).toBe(play);
    expect(item.infoHref).toBe(
      routeHash({ page: "title", type: "series", id: "s-1" }),
    );
    expect(item.imageUrl).toBe("/img/img-season-2");
    expect(item.progress).toBe(0.5);
  });

  it("falls back to the episode's own frame when the listing carries no season cover", () => {
    // Asserts: imageUrl.
    const uncovered: ContinueWatchingItem = { ...SERIES_EPISODE_IN_PROGRESS };
    delete uncovered.seasonImageId;

    expect(continueCardItem(uncovered, fakeImageUrl).imageUrl).toBe(
      "/img/img-e-24",
    );
  });

  it("falls back to the episode's own frame when the client refuses the season cover's id", () => {
    // Asserts: imageUrl, built with the real client's imageUrl.
    const client = createApiClient({
      fetch: vi.fn<typeof fetch>(),
      getToken: () => null,
    });

    const item = continueCardItem(
      { ...SERIES_EPISODE_IN_PROGRESS, seasonImageId: ".." },
      client.imageUrl,
    );

    expect(item.imageUrl).toBe(client.imageUrl("img-e-24"));
  });

  it("plays an episode the listing moved on to from the start, with an empty bar", () => {
    // Asserts: progress, href and playHref for an item at position 0.
    const play = routeHash({
      page: "play",
      item: { type: "episode", id: "e-24" },
    });

    const item = continueCardItem(
      { ...SERIES_EPISODE_IN_PROGRESS, positionSeconds: 0 },
      fakeImageUrl,
    );

    expect(item.progress).toBe(0);
    expect(item.href).toBe(play);
    expect(item.playHref).toBe(play);
  });

  it("keeps a movie's own title, frame and detail even when the listing names a series and a cover", () => {
    // Asserts: title, infoHref, imageUrl.
    const item = continueCardItem(
      {
        ...MOVIE_IN_PROGRESS,
        seriesId: "s-1",
        seasonImageId: "img-season-2",
      },
      fakeImageUrl,
    );

    expect(item.title).toBe("The Third Man");
    expect(item.infoHref).toBe(
      routeHash({ page: "title", type: "movie", id: "m-1" }),
    );
    expect(item.imageUrl).toBe("/img/img-m-1");
  });
});

/**
 * Builds a title's card, passing `shape` on only when it is given, so the
 * omitted argument is exercised as the default rather than as `undefined`.
 *
 * @param title - The title.
 * @param imageUrl - The URL builder.
 * @param shape - The shape asked for; omitted when undefined.
 * @returns The row item.
 */
function cardOf(
  title: LibraryTitle,
  imageUrl: (id: string) => string,
  shape: CardShape | undefined,
): ReturnType<typeof titleCardItem> {
  return shape === undefined
    ? titleCardItem(title, imageUrl)
    : titleCardItem(title, imageUrl, shape);
}

/**
 * A series as a server may send it with `posterImageId` null. The contract
 * makes the field optional, never null; the type is widened here alone,
 * since the card builder must read null as absent all the same.
 */
const NULL_POSTER_SERIES = {
  ...SERIES,
  posterImageId: null,
} as unknown as SeriesSummary;

/** A series with no `posterImageId` at all. */
const UNPOSTERED_SERIES: SeriesSummary = { ...POSTERED_SERIES };
delete UNPOSTERED_SERIES.posterImageId;

describe("titleCardItem's shape (#86)", () => {
  it.each<{ shape: CardShape | undefined }>([
    { shape: undefined },
    { shape: "landscape" },
    { shape: "portrait" },
  ])(
    "draws a movie on its own frame, unshaped and unanchored, for shape $shape",
    ({ shape }) => {
      // Asserts: imageUrl (the imageId's), shape (not portrait), imageAnchor (undefined).
      const item = cardOf(
        { type: "movie", summary: MOVIE },
        fakeImageUrl,
        shape,
      );

      expect(item.imageUrl).toBe("/img/img-m-1");
      expect(item.shape).not.toBe("portrait");
      expect(item.imageAnchor).toBeUndefined();
    },
  );

  it("draws a series with a portrait picture whole on a portrait card", () => {
    // Asserts: imageUrl (the posterImageId's), shape (portrait), imageAnchor (undefined).
    const item = titleCardItem(
      { type: "series", summary: POSTERED_SERIES },
      fakeImageUrl,
      "portrait",
    );

    expect(item.imageUrl).toBe("/img/img-s-1-poster");
    expect(item.shape).toBe("portrait");
    expect(item.imageAnchor).toBeUndefined();
  });

  it.each<{ shape: CardShape | undefined }>([
    { shape: undefined },
    { shape: "landscape" },
  ])(
    "draws a series' portrait picture from its top on a landscape card, for shape $shape",
    ({ shape }) => {
      // Asserts: imageUrl (the posterImageId's), shape (not portrait), imageAnchor (top).
      const item = cardOf(
        { type: "series", summary: POSTERED_SERIES },
        fakeImageUrl,
        shape,
      );

      expect(item.imageUrl).toBe("/img/img-s-1-poster");
      expect(item.shape).not.toBe("portrait");
      expect(item.imageAnchor).toBe("top");
    },
  );

  it.each<{ label: string; summary: SeriesSummary; shape: CardShape }>([
    { label: "missing", summary: UNPOSTERED_SERIES, shape: "landscape" },
    { label: "missing", summary: UNPOSTERED_SERIES, shape: "portrait" },
    { label: "null", summary: NULL_POSTER_SERIES, shape: "landscape" },
    { label: "null", summary: NULL_POSTER_SERIES, shape: "portrait" },
  ])(
    "keeps a series' imageId when its posterImageId is $label, on a $shape card",
    ({ summary, shape }) => {
      // Asserts: imageUrl (the imageId's), shape (portrait exactly when asked for), imageAnchor (undefined).
      const item = titleCardItem(
        { type: "series", summary },
        fakeImageUrl,
        shape,
      );

      expect(item.imageUrl).toBe("/img/img-s-1");
      expect(item.shape === "portrait").toBe(shape === "portrait");
      expect(item.imageAnchor).toBeUndefined();
    },
  );

  it.each<{ shape: CardShape }>([
    { shape: "landscape" },
    { shape: "portrait" },
  ])(
    "treats a posterImageId the client refuses as none, on a $shape card",
    ({ shape }) => {
      // Asserts: imageUrl (the real client's URL of the imageId), shape (portrait exactly when asked for), imageAnchor (undefined).
      const client = createApiClient({
        fetch: vi.fn<typeof fetch>(),
        getToken: () => null,
      });

      const item = titleCardItem(
        { type: "series", summary: { ...SERIES, posterImageId: ".." } },
        client.imageUrl,
        shape,
      );

      expect(item.imageUrl).toBe(client.imageUrl("img-s-1"));
      expect(item.shape === "portrait").toBe(shape === "portrait");
      expect(item.imageAnchor).toBeUndefined();
    },
  );

  it("gives a title in progress neither a shape nor an anchor", () => {
    // Asserts: shape and imageAnchor of a movie's and an episode's item (undefined).
    for (const progress of [MOVIE_IN_PROGRESS, SERIES_EPISODE_IN_PROGRESS]) {
      const item = continueCardItem(progress, fakeImageUrl);

      expect(item.shape, progress.itemId).toBeUndefined();
      expect(item.imageAnchor, progress.itemId).toBeUndefined();
    }
  });
});

describe("listShape (#86)", () => {
  it.each<{ label: string; titles: LibraryTitle[]; shape: CardShape }>([
    { label: "an empty list", titles: [], shape: "landscape" },
    {
      label: "one movie",
      titles: [{ type: "movie", summary: MOVIE }],
      shape: "landscape",
    },
    {
      label: "movies",
      titles: [
        { type: "movie", summary: MOVIE },
        { type: "movie", summary: OTHER_MOVIE },
      ],
      shape: "landscape",
    },
    {
      label: "series and a movie",
      titles: [
        { type: "series", summary: POSTERED_SERIES },
        { type: "series", summary: OTHER_SERIES },
        { type: "movie", summary: MOVIE },
      ],
      shape: "landscape",
    },
    {
      label: "one series",
      titles: [{ type: "series", summary: POSTERED_SERIES }],
      shape: "portrait",
    },
    {
      label: "series only",
      titles: [
        { type: "series", summary: POSTERED_SERIES },
        { type: "series", summary: OTHER_SERIES },
      ],
      shape: "portrait",
    },
  ])("answers $shape for $label", ({ titles, shape }) => {
    // Asserts: listShape's answer.
    expect(listShape(titles)).toBe(shape);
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
