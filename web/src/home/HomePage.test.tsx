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
import { fakeClient } from "../api/fakeClient";
import { LibraryProvider } from "../library/LibraryProvider";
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
 * Builds a movie summary.
 *
 * @param id - The movie's id.
 * @param title - Its title.
 * @param genres - Its genres.
 * @param imageId - Its frame's id; omitted when undefined.
 * @returns The summary.
 */
function movie(
  id: string,
  title: string,
  genres: string[],
  imageId?: string,
): MovieSummary {
  const base = {
    id,
    libraryId: "lib-1",
    title,
    genres,
    addedAt: "2026-08-01T09:00:00Z",
  };
  return imageId === undefined ? base : { ...base, imageId };
}

/**
 * Builds a series summary.
 *
 * @param id - The series' id.
 * @param title - Its title.
 * @param genres - Its genres.
 * @param imageId - Its frame's id; omitted when undefined.
 * @returns The summary.
 */
function series(
  id: string,
  title: string,
  genres: string[],
  imageId?: string,
): SeriesSummary {
  const base = {
    id,
    libraryId: "lib-2",
    title,
    genres,
    seasonCount: 1,
    episodeCount: 6,
    addedAt: "2026-08-01T09:00:00Z",
  };
  return imageId === undefined ? base : { ...base, imageId };
}

/**
 * The movies: the first has no frame, so the billboard with seed 0 features
 * the second. Drama is on all three, Film noir on two (too few for a row).
 */
const MOVIES: MovieSummary[] = [
  movie("m1", "Brief Encounter", ["Drama", "Romance"]),
  movie("m2", "The Third Man", ["Drama", "Film noir"], "img-m2"),
  movie("m3", "Night and the City", ["Drama", "Film noir"], "img-m3"),
];

/** The series: Drama on one (four titles in all), Crime on three. */
const SERIES: SeriesSummary[] = [
  series("s1", "Inspector Morse", ["Drama", "Crime"], "img-s1"),
  series("s2", "Line of Duty", ["Crime"], "img-s2"),
  series("s3", "Prime Suspect", ["Crime"]),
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
 * Builds a client whose listings answer the given items at once, whose
 * details answer for the billboard, and whose frames are `data:` URLs.
 *
 * @param listings - The items each listing answers; empty by default.
 * @returns The client and its `listMovies` mock.
 */
function libraryClient(listings: {
  movies?: MovieSummary[];
  series?: SeriesSummary[];
  continueWatching?: ContinueWatchingItem[];
}): {
  client: ApiClient;
  listMovies: ReturnType<typeof vi.fn<ApiClient["listMovies"]>>;
} {
  const movies = listings.movies ?? [];
  const shows = listings.series ?? [];
  const continueWatching = listings.continueWatching ?? [];
  const listMovies = vi
    .fn<ApiClient["listMovies"]>()
    .mockResolvedValue({ items: movies, total: movies.length });
  const client = fakeClient({
    listMovies,
    listSeries: vi
      .fn<ApiClient["listSeries"]>()
      .mockResolvedValue({ items: shows, total: shows.length }),
    listContinueWatching: vi
      .fn<ApiClient["listContinueWatching"]>()
      .mockResolvedValue({
        items: continueWatching,
        total: continueWatching.length,
      }),
    getMovie: vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE_DETAIL),
    imageUrl: (id) => `data:image/svg+xml,${encodeURIComponent(id)}`,
  });
  return { client, listMovies };
}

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
    const pending = (): Promise<never> => new Promise<never>(() => undefined);
    const client = fakeClient({
      listMovies: pending,
      listSeries: pending,
      listContinueWatching: pending,
    });

    renderHome(client);

    expectHiddenHomeHeading();
    await waitFor(() =>
      expect(screen.getByRole("status").textContent).toBe(LOADING),
    );
    expect(screen.queryAllByRole("region").length).toBe(0);
  });

  it("draws the billboard's and the rows' skeletons while the library loads", async () => {
    // Asserts: count of .skeleton--billboard and of .skeleton--row; the one status's text.
    const pending = (): Promise<never> => new Promise<never>(() => undefined);
    const client = fakeClient({
      listMovies: pending,
      listSeries: pending,
      listContinueWatching: pending,
    });

    const { container } = renderHome(client);

    expect(container.querySelectorAll(".skeleton--billboard").length).toBe(1);
    expect(
      container.querySelectorAll(".skeleton--row").length,
    ).toBeGreaterThanOrEqual(2);
    expect(screen.getAllByRole("status").length).toBe(1);
    await waitFor(() =>
      expect(screen.getByRole("status").textContent).toBe(LOADING),
    );
  });

  it("keeps its loading status mounted, emptied, once the library arrives", async () => {
    // Asserts: the status's text while loading; the status found once loaded is the same node; its text then.
    const { client, listMovies } = libraryClient({
      movies: MOVIES,
      series: SERIES,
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
    const { client } = libraryClient({
      movies: MOVIES,
      series: SERIES,
      continueWatching: CONTINUE,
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
    const { client } = libraryClient({
      movies: MOVIES,
      series: SERIES,
      continueWatching: CONTINUE,
    });

    renderHome(client);

    const row = await screen.findByRole("region", {
      name: "Continue watching",
    });
    expect(
      within(row).getAllByRole("link", { name: /, [0-9]+% watched$/ }).length,
    ).toBe(2);
  });

  it("isolates a genre row's heading", async () => {
    // Asserts: the bdi[dir=auto] in the Drama row's h2, and its text.
    const { client } = libraryClient({ movies: MOVIES, series: SERIES });

    renderHome(client);

    const row = await screen.findByRole("region", { name: "Drama" });
    const heading = within(row).getByRole("heading", { level: 2 });
    expect(heading.querySelector("bdi[dir=auto]")?.textContent).toBe("Drama");
  });

  it("says the library is empty and how to fill it, with no billboard or rows", async () => {
    // Asserts: the two texts; h1 text and class; region count.
    const { client } = libraryClient({});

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
    const { client } = libraryClient({});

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
    const { client, listMovies } = libraryClient({ series: SERIES });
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
    const { client, listMovies } = libraryClient({
      movies: MOVIES,
      series: SERIES,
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
