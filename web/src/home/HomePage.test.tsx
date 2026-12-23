/**
 * Tests for `HomePage`, the library's front page (#1305, ADR 0036): a
 * billboard over Continue watching, Recently added (#1313), the common
 * genres, and every movie and series, read from the `LibraryProvider` it is
 * rendered in.
 *
 * Scenarios and the attributes each one checks:
 * 1. The page always has its visually hidden level-1 heading: the heading's
 *    text (`Home`) and `visually-hidden` class while loading, ready, empty
 *    and failed.
 * 2. Loading shows a status and the page's skeleton (#1311): the one
 *    `status` role's `textContent` (exactly `Loading the library…`, once a
 *    frame has passed), the
 *    number of `region`s (zero), of `.skeleton--billboard` elements (one) and
 *    of `.skeleton--row` elements (at least two).
 * 3. A library shows the billboard, then one row per built row, in order:
 *    the level-2 heading text of every `region` in document order — the
 *    billboard's title (the first framed title, movies before series, with
 *    `Math.random` stubbed to 0), `Continue watching`, `Recently added`, the
 *    genres, `Movies`, `Series` — and each region found by that name.
 * 4. The continue-watching cards show how much is watched: the number of
 *    links in that region whose accessible name ends `, <n>% watched` (#1323).
 * 5. A genre's heading is isolated text: the `bdi[dir=auto]` inside the
 *    genre row's level-2 heading and its text.
 * 6. An empty library says so and how to fill it, as an info notice
 *    (#1311): the number of `region`s (zero) and of `alert`s (zero), the one
 *    `.notice.notice--info`, its `p.notice__title`'s text `Your library is
 *    empty.`, and the paragraph `Add videos to a library folder and run a
 *    scan.` inside its `.notice__body`.
 * 7. An unpaired browser is told so, with no retry: the `alert` role's
 *    `p.notice__title` text and the number of buttons named `Try again`
 *    (zero).
 * 8. Any other failure offers a retry that loads again, as an error notice
 *    (#1311): the `alert` role's `notice--error` class and its
 *    `p.notice__title` text, the `Try again` button inside it, then after a
 *    click on it the number of calls to `listMovies` (two) and the `Movies`
 *    region once loaded.
 * 9. The loading status is one persistent live region (#1321): its
 *    `textContent` while the movies listing is held back (`Loading the
 *    library…`, a frame after the render), and once it answers and the
 *    `Movies` region is drawn, the `status` found is the very same node with
 *    empty `textContent`.
 * 10. Continue watching shows a series once, at the newer of two episodes in
 *     progress (#54, ADR 0041): in the `Continue watching` region, the text
 *     of the links whose name ends `% watched` (the series card,
 *     `S1:E2 Inspector Morse`, then the movie), the `href` of the one link
 *     named `Play Inspector Morse` (the newer episode's play route), and the
 *     `href` of the link named `More info about Inspector Morse` (the series'
 *     title route).
 *
 * Every library row is a row of portrait covers (#110, ADR 0047), with a
 * movie and two series carrying a `posterImageId`:
 * 11. The Series and Movies rows are portrait rows, each card on its
 *     portrait picture where it has one: the `Series` region's
 *     `title-row--portrait` class (present), every card in it carrying
 *     `title-card--portrait`, the `src` of the `<img>` in the cards of
 *     Inspector Morse and Line of Duty (each one's `posterImageId` URL); the
 *     `Movies` region's `title-row--portrait` class (present), every card in
 *     it carrying `title-card--portrait`, and the `<img>` `src` of The Third
 *     Man's card (its `posterImageId` URL) and of Night and the City's (its
 *     `imageId` URL, having no poster).
 * 12. A Recently added row mixing movies and series is portrait: the
 *     region's `title-row--portrait` class (present), every card in it
 *     carrying `title-card--portrait`, and the `<img>` `src` of Inspector
 *     Morse's and The Third Man's cards (each one's `posterImageId` URL).
 * 13. Continue watching keeps its own cards: the `Continue watching`
 *     region's `title-row--portrait` class (absent) and its number of
 *     `.title-card--portrait` (zero).
 * 14. The rows' skeletons take the portrait shape of the library rows they
 *     stand for (#117): while the library loads, the number of
 *     `.skeleton--row` elements (exactly two) and each one's
 *     `skeleton--portrait` class (present).
 *
 * Out of scope: how rows are built (`library/buildRows.test.ts`), the
 * billboard itself (`Billboard.test.tsx`), the cards' props
 * (`library/cards.test.ts`) and the row's scrolling (`ui/TitleRow.test.tsx`).
 */
import type { components } from "@media-player/api-client";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { type ApiClient, ApiError } from "../api/client";
import { LibraryProvider } from "../library/LibraryProvider";
import { routeHash } from "../route";
import {
  listingClient,
  movieSummary,
  pendingClient,
  seriesSummary,
} from "../testing/library";
import { HomePage } from "./HomePage";

/** A movie as `listMovies` lists it. */
type MovieSummary = components["schemas"]["MovieSummary"];

/** A series as `listSeries` lists it. */
type SeriesSummary = components["schemas"]["SeriesSummary"];

/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];

/**
 * The movies: the first has no frame, so the billboard with seed 0 features
 * the second. Drama is on all three, Film noir on two (too few for a row).
 */
const MOVIES: MovieSummary[] = [
  movieSummary("m1", "Brief Encounter", ["Drama", "Romance"]),
  movieSummary("m2", "The Third Man", ["Drama", "Film noir"], "img-m2"),
  movieSummary("m3", "Night and the City", ["Drama", "Film noir"], "img-m3"),
];

/** The series: Drama on one (four titles in all), Crime on three. */
const SERIES: SeriesSummary[] = [
  seriesSummary("s1", "Inspector Morse", ["Drama", "Crime"], "img-s1"),
  seriesSummary("s2", "Line of Duty", ["Crime"], "img-s2"),
  seriesSummary("s3", "Prime Suspect", ["Crime"]),
];

/**
 * The series again, two of them with a portrait picture of their poster
 * (#86) and the third with no picture at all.
 */
const POSTERED_SERIES: SeriesSummary[] = [
  { ...(SERIES[0] as SeriesSummary), posterImageId: "img-s1-poster" },
  { ...(SERIES[1] as SeriesSummary), posterImageId: "img-s2-poster" },
  SERIES[2] as SeriesSummary,
];

/**
 * The movies again, The Third Man with a portrait picture of its poster
 * (#110) and the others with none.
 */
const POSTERED_MOVIES: MovieSummary[] = [
  MOVIES[0] as MovieSummary,
  { ...(MOVIES[1] as MovieSummary), posterImageId: "img-m2-poster" },
  MOVIES[2] as MovieSummary,
];

/** Two titles in progress: a movie and an episode. */
const CONTINUE: ContinueWatchingItem[] = [
  {
    itemType: "movie",
    itemId: "m2",
    title: "The Third Man",
    imageId: "img-m2",
    positionSeconds: 1000,
    durationSeconds: 4000,
    updatedAt: "2026-08-14T20:15:00Z",
  },
  {
    itemType: "episode",
    itemId: "e-11",
    title: "The Dead of Jericho",
    seriesTitle: "Inspector Morse",
    seasonNumber: 1,
    episodeNumber: 1,
    positionSeconds: 300,
    durationSeconds: 6000,
    updatedAt: "2026-08-13T20:15:00Z",
  },
];

/**
 * Two episodes of Inspector Morse in progress, the newer first, with a movie
 * between them: the listing names each episode's series and season cover.
 */
const SERIES_CONTINUE: ContinueWatchingItem[] = [
  {
    itemType: "episode",
    itemId: "e-12",
    title: "The Silent World of Nicholas Quinn",
    seriesTitle: "Inspector Morse",
    seriesId: "s1",
    seasonNumber: 1,
    episodeNumber: 2,
    imageId: "img-e-12",
    seasonImageId: "img-s1-season-1",
    positionSeconds: 1500,
    durationSeconds: 6000,
    updatedAt: "2026-08-15T20:15:00Z",
  },
  {
    itemType: "movie",
    itemId: "m2",
    title: "The Third Man",
    imageId: "img-m2",
    positionSeconds: 1000,
    durationSeconds: 4000,
    updatedAt: "2026-08-14T20:15:00Z",
  },
  {
    itemType: "episode",
    itemId: "e-11",
    title: "The Dead of Jericho",
    seriesTitle: "Inspector Morse",
    seriesId: "s1",
    seasonNumber: 1,
    episodeNumber: 1,
    imageId: "img-e-11",
    seasonImageId: "img-s1-season-1",
    positionSeconds: 300,
    durationSeconds: 6000,
    updatedAt: "2026-08-13T20:15:00Z",
  },
];

/** What the movies' detail answers, so the billboard can show a description. */
const MOVIE_DETAIL: Movie = {
  id: "m2",
  libraryId: "lib-1",
  title: "The Third Man",
  description: "Holly Martins arrives in Vienna.",
  mediaInfo: {
    container: "mp4",
    videoCodec: "h264",
    audioCodec: "aac",
    durationSeconds: 6240,
    width: 1920,
    height: 1080,
    playable: true,
    audioTracks: [],
    subtitleTracks: [],
  },
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** The status text while the library loads. */
const LOADING = "Loading the library…";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
});

/**
 * The `getMovie` every listing client here is given: any movie's detail is
 * {@link MOVIE_DETAIL}, which the billboard reads.
 *
 * @returns The detail.
 */
const getMovie: ApiClient["getMovie"] = () => Promise.resolve(MOVIE_DETAIL);

/**
 * Renders the home page inside a provider for `client`.
 *
 * @param client - The client the provider loads the library with.
 * @returns The render result.
 */
function renderHome(client: ApiClient): ReturnType<typeof render> {
  return render(
    <LibraryProvider client={client}>
      <HomePage />
    </LibraryProvider>,
  );
}

/**
 * The URL `listingClient`'s `imageUrl` builds for a frame.
 *
 * @param id - The frame's id.
 * @returns Its `data:` URL.
 */
function frameSrc(id: string): string {
  return `data:image/svg+xml,${encodeURIComponent(id)}`;
}

/**
 * Finds the card of the title named `title` in `row`, by its Play link.
 *
 * @param row - The row's region.
 * @param title - The title the card shows.
 * @returns The card's `article`.
 */
function cardIn(row: HTMLElement, title: string): HTMLElement {
  const card = within(row)
    .getByRole("link", { name: `Play ${title}` })
    .closest("article");
  expect(card, title).not.toBeNull();
  return card as HTMLElement;
}

/**
 * Reports, per card of `row` in order, whether it is a portrait card.
 *
 * @param row - The row's region.
 * @returns Each `article.title-card`'s `title-card--portrait` class presence.
 */
function portraitCards(row: HTMLElement): boolean[] {
  return Array.from(row.querySelectorAll("article.title-card")).map((card) =>
    card.classList.contains("title-card--portrait"),
  );
}

/**
 * Checks the page's level-1 heading: one, reading Home, visually hidden.
 */
function expectHiddenHomeHeading(): void {
  const heading = screen.getByRole("heading", { level: 1 });
  expect(heading.textContent).toBe("Home");
  expect(heading.classList.contains("visually-hidden")).toBe(true);
}

describe("HomePage", () => {
  it("shows a loading status, and its hidden heading, while the library loads", async () => {
    // Asserts: h1 text and class; status text; region count.
    renderHome(pendingClient());

    expectHiddenHomeHeading();
    await waitFor(() =>
      expect(screen.getByRole("status").textContent).toBe(LOADING),
    );
    expect(screen.queryAllByRole("region").length).toBe(0);
  });

  it("draws the billboard's and the rows' skeletons while the library loads", async () => {
    // Asserts: count of .skeleton--billboard and of .skeleton--row; the one status's text.
    const { container } = renderHome(pendingClient());

    expect(container.querySelectorAll(".skeleton--billboard").length).toBe(1);
    expect(
      container.querySelectorAll(".skeleton--row").length,
    ).toBeGreaterThanOrEqual(2);
    expect(screen.getAllByRole("status").length).toBe(1);
    await waitFor(() =>
      expect(screen.getByRole("status").textContent).toBe(LOADING),
    );
  });

  it("draws exactly two row skeletons while the library loads, both portrait", () => {
    // Asserts: count of .skeleton--row; each one's skeleton--portrait class.
    const { container } = renderHome(pendingClient());

    const rows = Array.from(container.querySelectorAll(".skeleton--row"));
    expect(rows.length).toBe(2);
    expect(
      rows.map((row) => row.classList.contains("skeleton--portrait")),
    ).toEqual([true, true]);
  });

  it("keeps its loading status mounted, emptied, once the library arrives", async () => {
    // Asserts: the status's text while loading; the status found once loaded is the same node; its text then.
    const { client, listMovies } = listingClient({
      movies: MOVIES,
      series: SERIES,
      getMovie,
    });
    /** Answers the movies listing, held back until the status has spoken. */
    let answerMovies: () => void = () => undefined;
    listMovies.mockReset();
    listMovies.mockReturnValue(
      new Promise((resolve) => {
        answerMovies = () => {
          resolve({ items: MOVIES, total: MOVIES.length });
        };
      }),
    );

    renderHome(client);
    const loading = screen.getByRole("status");
    await waitFor(() => expect(loading.textContent).toBe(LOADING));

    answerMovies();
    await screen.findByRole("region", { name: "Movies" });
    expect(screen.getByRole("status")).toBe(loading);
    expect(loading.textContent).toBe("");
  });

  it("shows the billboard, then continue watching, recently added, the genres, movies and series, in order", async () => {
    // Asserts: h1 text and class; the h2 text of every region in order; each region found by that name.
    vi.spyOn(Math, "random").mockReturnValue(0);
    const { client } = listingClient({
      movies: MOVIES,
      series: SERIES,
      continueWatching: CONTINUE,
      getMovie,
    });

    renderHome(client);

    await screen.findByRole("region", { name: "Movies" });
    expectHiddenHomeHeading();
    const names = screen
      .getAllByRole("region")
      .map((region) => region.querySelector("h2")?.textContent);
    expect(names).toEqual([
      "The Third Man",
      "Continue watching",
      "Recently added",
      "Drama",
      "Crime",
      "Movies",
      "Series",
    ]);
    for (const name of names) {
      expect(
        screen.getByRole("region", { name: String(name) }),
        String(name),
      ).not.toBeNull();
    }
  });

  it("shows how much of each title in progress is watched", async () => {
    // Asserts: the count of links named "…% watched" in the Continue watching region.
    const { client } = listingClient({
      movies: MOVIES,
      series: SERIES,
      continueWatching: CONTINUE,
      getMovie,
    });

    renderHome(client);

    const row = await screen.findByRole("region", {
      name: "Continue watching",
    });
    expect(
      within(row).getAllByRole("link", { name: /, [0-9]+% watched$/ }).length,
    ).toBe(2);
  });

  it("shows a series in progress once, at its newer episode, with More info on the series", async () => {
    // Asserts: in the Continue watching region, the text of the links named "…% watched"; the href of Play Inspector Morse; the href of More info about Inspector Morse.
    const { client } = listingClient({
      movies: MOVIES,
      series: SERIES,
      continueWatching: SERIES_CONTINUE,
      getMovie,
    });

    renderHome(client);

    const row = await screen.findByRole("region", {
      name: "Continue watching",
    });
    expect(
      within(row)
        .getAllByRole("link", { name: /% watched$/ })
        .map((link) => link.textContent),
    ).toEqual([
      "S1:E2 Inspector Morse, 25% watched",
      "The Third Man, 25% watched",
    ]);
    expect(
      within(row)
        .getByRole("link", { name: "Play Inspector Morse" })
        .getAttribute("href"),
    ).toBe(routeHash({ page: "play", item: { type: "episode", id: "e-12" } }));
    expect(
      within(row)
        .getByRole("link", { name: "More info about Inspector Morse" })
        .getAttribute("href"),
    ).toBe(routeHash({ page: "title", type: "series", id: "s1" }));
  });

  it("draws the Series and Movies rows as portrait cards, each on its portrait picture where it has one", async () => {
    // Asserts: per region (Series, Movies), its title-row--portrait class and its cards' title-card--portrait; the img src of Inspector Morse's, Line of Duty's, The Third Man's and Night and the City's cards.
    const { client } = listingClient({
      movies: POSTERED_MOVIES,
      series: POSTERED_SERIES,
      getMovie,
    });

    renderHome(client);

    const series = await screen.findByRole("region", { name: "Series" });
    expect(series.classList.contains("title-row--portrait")).toBe(true);
    expect(portraitCards(series)).toEqual([true, true, true]);
    expect(
      cardIn(series, "Inspector Morse")
        .querySelector("img")
        ?.getAttribute("src"),
    ).toBe(frameSrc("img-s1-poster"));
    expect(
      cardIn(series, "Line of Duty").querySelector("img")?.getAttribute("src"),
    ).toBe(frameSrc("img-s2-poster"));
    const movies = screen.getByRole("region", { name: "Movies" });
    expect(movies.classList.contains("title-row--portrait")).toBe(true);
    expect(portraitCards(movies)).toEqual([true, true, true]);
    expect(
      cardIn(movies, "The Third Man").querySelector("img")?.getAttribute("src"),
    ).toBe(frameSrc("img-m2-poster"));
    expect(
      cardIn(movies, "Night and the City")
        .querySelector("img")
        ?.getAttribute("src"),
    ).toBe(frameSrc("img-m3"));
  });

  it("draws a Recently added row of movies and series as portrait cards", async () => {
    // Asserts: the Recently added region's title-row--portrait class, its cards' title-card--portrait; Inspector Morse's and The Third Man's img src.
    const { client } = listingClient({
      movies: POSTERED_MOVIES,
      series: POSTERED_SERIES,
      getMovie,
    });

    renderHome(client);

    const recent = await screen.findByRole("region", {
      name: "Recently added",
    });
    expect(recent.classList.contains("title-row--portrait")).toBe(true);
    expect(portraitCards(recent)).toEqual([true, true, true, true, true, true]);
    expect(
      cardIn(recent, "Inspector Morse")
        .querySelector("img")
        ?.getAttribute("src"),
    ).toBe(frameSrc("img-s1-poster"));
    expect(
      cardIn(recent, "The Third Man").querySelector("img")?.getAttribute("src"),
    ).toBe(frameSrc("img-m2-poster"));
  });

  it("keeps Continue watching out of the portrait covers", async () => {
    // Asserts: the Continue watching region's title-row--portrait class and its count of .title-card--portrait.
    const { client } = listingClient({
      movies: POSTERED_MOVIES,
      series: POSTERED_SERIES,
      continueWatching: SERIES_CONTINUE,
      getMovie,
    });

    renderHome(client);

    const row = await screen.findByRole("region", {
      name: "Continue watching",
    });
    expect(row.classList.contains("title-row--portrait")).toBe(false);
    expect(row.querySelectorAll(".title-card--portrait").length).toBe(0);
  });

  it("isolates a genre row's heading", async () => {
    // Asserts: the bdi[dir=auto] in the Drama row's h2, and its text.
    const { client } = listingClient({
      movies: MOVIES,
      series: SERIES,
      getMovie,
    });

    renderHome(client);

    const row = await screen.findByRole("region", { name: "Drama" });
    const heading = within(row).getByRole("heading", { level: 2 });
    expect(heading.querySelector("bdi[dir=auto]")?.textContent).toBe("Drama");
  });

  it("says the library is empty and how to fill it, with no billboard or rows", async () => {
    // Asserts: the two texts; h1 text and class; region count.
    const { client } = listingClient({ getMovie });

    renderHome(client);

    expect(
      (await screen.findByText("Your library is empty.")).textContent,
    ).toBe("Your library is empty.");
    expect(
      screen.getByText("Add videos to a library folder and run a scan.")
        .tagName,
    ).toBe("P");
    expectHiddenHomeHeading();
    expect(screen.queryAllByRole("region").length).toBe(0);
  });

  it("says the library is empty in an info notice, with no alert", async () => {
    // Asserts: the one .notice.notice--info; its p.notice__title text; the sentence's paragraph inside its .notice__body; alert count.
    const { client } = listingClient({ getMovie });

    const { container } = renderHome(client);

    await screen.findByText("Your library is empty.");
    const notices = container.querySelectorAll(".notice.notice--info");
    expect(notices.length).toBe(1);
    const notice = notices[0] as HTMLElement;
    expect(notice.querySelector("p.notice__title")?.textContent).toBe(
      "Your library is empty.",
    );
    const sentence = screen.getByText(
      "Add videos to a library folder and run a scan.",
    );
    expect(sentence.tagName).toBe("P");
    expect(notice.querySelector(".notice__body")?.contains(sentence)).toBe(
      true,
    );
    expect(screen.queryAllByRole("alert").length).toBe(0);
  });

  it("tells an unpaired browser so, with no retry", async () => {
    // Asserts: alert text and p.notice__title text; h1 text and class; count of Try again buttons.
    const { client, listMovies } = listingClient({ series: SERIES, getMovie });
    listMovies.mockReset();
    listMovies.mockRejectedValue(new ApiError(401, "unauthorized"));

    renderHome(client);

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain(
      "This browser is not paired with the server yet.",
    );
    expect(alert.querySelector("p.notice__title")?.textContent).toBe(
      "This browser is not paired with the server yet.",
    );
    expectHiddenHomeHeading();
    expect(screen.queryAllByRole("button", { name: "Try again" }).length).toBe(
      0,
    );
  });

  it("offers to try again after any other failure, and loads again when asked", async () => {
    // Asserts: alert text, notice--error class and p.notice__title text; the Try again button inside it; listMovies call count after Try again; the Movies region once loaded.
    const { client, listMovies } = listingClient({
      movies: MOVIES,
      series: SERIES,
      getMovie,
    });
    listMovies.mockReset();
    listMovies
      .mockRejectedValueOnce(new ApiError(500, "internal"))
      .mockResolvedValue({ items: MOVIES, total: MOVIES.length });

    renderHome(client);

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("The library could not be loaded.");
    expect(alert.classList.contains("notice--error")).toBe(true);
    expect(alert.querySelector("p.notice__title")?.textContent).toBe(
      "The library could not be loaded.",
    );
    expectHiddenHomeHeading();

    fireEvent.click(within(alert).getByRole("button", { name: "Try again" }));

    await waitFor(() => expect(listMovies).toHaveBeenCalledTimes(2));
    expect(
      await screen.findByRole("region", { name: "Movies" }),
    ).not.toBeNull();
  });
});
