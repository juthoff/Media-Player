/**
 * Tests for `BrowsePage`, the Movies and Series pages (#1307, ADR 0036): a
 * grid of every title of one kind, narrowed by a Genre filter, read from the
 * `LibraryProvider` it is rendered in.
 *
 * Scenarios and the attributes each one checks:
 * 1. The page always has its level-1 heading: the heading's text (`Movies`
 *    or `Series`) and `page-title` class while loading, ready, empty and
 *    failed.
 * 2. Loading shows a status and the grid's skeleton: the one `status` role's
 *    `textContent` (exactly `Loading the library…`, once a frame has
 *    passed), the number of
 *    `.skeleton--grid` elements (one) and of `list`s (zero).
 * 3. An unpaired browser is told so, with no retry: the `.notice--error`'s
 *    `p.notice__title` text and the number of buttons named `Try again`
 *    (zero).
 * 4. Any other failure offers a retry that loads again: the `.notice--error`'s
 *    `p.notice__title` text, the `Try again` button inside it, then after a
 *    click the number of calls to `listMovies` (two) and the list named
 *    `Movies` once loaded.
 * 5. A library with none of the page's kind says so: the one
 *    `.notice.notice--info`'s `p.notice__title` text (`No movies yet.` or
 *    `No series yet.`), and the number of `list`s, `combobox`es and `alert`s
 *    (zero each).
 * 6. A library shows a grid of that kind's titles in reading order: the list
 *    named `Movies` or `Series` (its tag `UL` and `title-grid` class), the
 *    title text of each direct `li`'s card in order (collation order,
 *    numbers as numbers), each card's link `href` (`#/title/movie/{id}` or
 *    `#/title/series/{id}`), one `article.title-card` per item, and the
 *    absence of the other kind's titles.
 * 7. The Genre filter offers `All genres`, then each genre of that kind's
 *    titles: the `value` and `text` of every option of the combobox named
 *    `Genre`, its `value` (`""`), and the absence of the other kind's
 *    genres.
 * 8. No filter when no title of the kind has a genre: the number of
 *    comboboxes named `Genre` (zero) while the other kind has genres.
 * 9. Choosing a genre narrows the grid, and `All genres` restores it: the
 *    grid's card titles after each change.
 * 10. `initialGenre` preselects its genre, and an unknown one shows every
 *     title: the combobox's `value` and the grid's card titles.
 *
 * Every title is a portrait cover (#110, ADR 0047):
 * 11. Both pages are portrait grids, each card on its title's portrait
 *     picture where it has one: per kind, the list's `title-grid--portrait`
 *     class (present) and, per card in order, its `title-card--portrait`
 *     class (present); the `src` of the `<img>` of Inspector Morse's card on
 *     the Series page and of The Third Man's on the Movies page (each one's
 *     `posterImageId` URL).
 * 12. While loading, both pages' skeletons are portrait: per kind, the one
 *     `.skeleton--grid`'s `skeleton--portrait` class (present).
 *
 * Out of scope: the order and grouping rules themselves
 * (`library/browse.test.ts`), the card (`ui/TitleCard.test.tsx`) and the
 * notice (`ui/Notice.test.tsx`).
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
import { gridItems } from "../testing/dom";
import {
  listingClient,
  movieSummary,
  pendingClient,
  seriesSummary,
} from "../testing/library";
import { BrowsePage } from "./BrowsePage";

/** A movie as `listMovies` lists it. */
type MovieSummary = components["schemas"]["MovieSummary"];

/** A series as `listSeries` lists it. */
type SeriesSummary = components["schemas"]["SeriesSummary"];

/** Which listing a browse page shows. */
type Kind = "movies" | "series";

/**
 * The movies, listed out of reading order. Their genres, each spelled one
 * way: Drama, Film noir (once padded), Romance, Sci-fi; one has none.
 */
const MOVIES: MovieSummary[] = [
  movieSummary("m1", "The Third Man", ["Drama", "Film noir"], "img-m1"),
  movieSummary("m2", "Brief Encounter", ["Drama", "Romance"]),
  movieSummary("m3", "Night and the City", [" Film noir "]),
  movieSummary("m4", "Alien 10", []),
  movieSummary("m5", "Alien 2", ["Sci-fi"]),
];

/** The movies' titles in reading order. */
const MOVIE_TITLES = [
  "Alien 2",
  "Alien 10",
  "Brief Encounter",
  "Night and the City",
  "The Third Man",
];

/** The series, listed out of reading order: Crime and Drama, one with none. */
const SERIES: SeriesSummary[] = [
  seriesSummary("s1", "Inspector Morse", ["Crime", "Drama"], "img-s1"),
  seriesSummary("s2", "Bergerac", ["Crime"]),
  seriesSummary("s3", "Line of Duty", []),
];

/** The series' titles in reading order. */
const SERIES_TITLES = ["Bergerac", "Inspector Morse", "Line of Duty"];

/** The series again, Inspector Morse with a portrait picture of its poster (#86). */
const POSTERED_SERIES: SeriesSummary[] = [
  { ...(SERIES[0] as SeriesSummary), posterImageId: "img-s1-poster" },
  SERIES[1] as SeriesSummary,
  SERIES[2] as SeriesSummary,
];

/** The movies again, The Third Man with a portrait picture of its poster (#110). */
const POSTERED_MOVIES: MovieSummary[] = [
  { ...(MOVIES[0] as MovieSummary), posterImageId: "img-m1-poster" },
  ...MOVIES.slice(1),
];

/** The status text while the library loads. */
const LOADING = "Loading the library…";

/** Each kind's page heading and list name. */
const NAMES: Record<Kind, string> = { movies: "Movies", series: "Series" };

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
});

/**
 * Renders a browse page inside a provider for `client`.
 *
 * @param client - The client the provider loads the library with.
 * @param kind - Which listing the page shows.
 * @param initialGenre - The genre key to preselect, if any.
 * @returns The render result.
 */
function renderBrowse(
  client: ApiClient,
  kind: Kind,
  initialGenre?: string,
): ReturnType<typeof render> {
  return render(
    <LibraryProvider client={client}>
      {initialGenre === undefined ? (
        <BrowsePage kind={kind} />
      ) : (
        <BrowsePage kind={kind} initialGenre={initialGenre} />
      )}
    </LibraryProvider>,
  );
}

/**
 * The title each card of a grid shows, in order.
 *
 * @param list - The grid's list element.
 * @returns Each direct item's card title text.
 */
function gridTitles(list: HTMLElement): (string | null | undefined)[] {
  return gridItems(list).map(
    (item) => item.querySelector(".title-card__title")?.textContent,
  );
}

/**
 * Checks the page's level-1 heading: one, reading `text`, a page title.
 *
 * @param text - The heading's expected text.
 */
function expectPageHeading(text: string): void {
  const heading = screen.getByRole("heading", { level: 1 });
  expect(heading.textContent).toBe(text);
  expect(heading.classList.contains("page-title")).toBe(true);
}

describe("BrowsePage", () => {
  it.each<Kind>(["movies", "series"])(
    "shows its heading, a loading status and the grid's skeleton while the %s load",
    async (kind) => {
      // Asserts: h1 text and class; the one status's text; count of .skeleton--grid; count of lists.
      const { container } = renderBrowse(pendingClient(), kind);

      expectPageHeading(NAMES[kind]);
      expect(screen.getAllByRole("status").length).toBe(1);
      await waitFor(() =>
        expect(screen.getByRole("status").textContent).toBe(LOADING),
      );
      expect(container.querySelectorAll(".skeleton--grid").length).toBe(1);
      expect(screen.queryAllByRole("list").length).toBe(0);
    },
  );

  it("tells an unpaired browser so, with no retry", async () => {
    // Asserts: the .notice--error's p.notice__title text; h1 text and class; count of Try again buttons.
    const { client, listMovies } = listingClient({ series: SERIES });
    listMovies.mockReset();
    listMovies.mockRejectedValue(new ApiError(401, "unauthorized"));

    const { container } = renderBrowse(client, "movies");

    await screen.findByRole("alert");
    expect(
      container.querySelector(".notice--error p.notice__title")?.textContent,
    ).toBe("This browser is not paired with the server yet.");
    expectPageHeading("Movies");
    expect(screen.queryAllByRole("button", { name: "Try again" }).length).toBe(
      0,
    );
  });

  it("offers to try again after any other failure, and loads again when asked", async () => {
    // Asserts: the .notice--error's p.notice__title text; the Try again button inside it; listMovies call count; the Movies list once loaded.
    const { client, listMovies } = listingClient({
      movies: MOVIES,
      series: SERIES,
    });
    listMovies.mockReset();
    listMovies
      .mockRejectedValueOnce(new ApiError(500, "internal"))
      .mockResolvedValue({ items: MOVIES, total: MOVIES.length });

    const { container } = renderBrowse(client, "movies");

    const alert = await screen.findByRole("alert");
    const notice = container.querySelector<HTMLElement>(".notice--error");
    expect(notice).toBe(alert);
    expect(notice?.querySelector("p.notice__title")?.textContent).toBe(
      "The library could not be loaded.",
    );
    expectPageHeading("Movies");

    fireEvent.click(within(alert).getByRole("button", { name: "Try again" }));

    await waitFor(() => expect(listMovies).toHaveBeenCalledTimes(2));
    expect(await screen.findByRole("list", { name: "Movies" })).not.toBeNull();
  });

  it.each([
    {
      kind: "movies" as const,
      text: "No movies yet.",
      listings: { series: SERIES },
    },
    {
      kind: "series" as const,
      text: "No series yet.",
      listings: { movies: MOVIES },
    },
  ])(
    "says $text when the library has none of that kind",
    async ({ kind, text, listings }) => {
      // Asserts: the one .notice--info's p.notice__title text; h1 text and class; counts of lists, comboboxes and alerts.
      const { client } = listingClient(listings);

      const { container } = renderBrowse(client, kind);

      await screen.findByText(text);
      const notices = container.querySelectorAll(".notice.notice--info");
      expect(notices.length).toBe(1);
      expect(notices[0]?.querySelector("p.notice__title")?.textContent).toBe(
        text,
      );
      expectPageHeading(NAMES[kind]);
      expect(screen.queryAllByRole("list").length).toBe(0);
      expect(screen.queryAllByRole("combobox").length).toBe(0);
      expect(screen.queryAllByRole("alert").length).toBe(0);
    },
  );

  it.each([
    {
      kind: "movies" as const,
      titles: MOVIE_TITLES,
      hrefs: [
        "#/title/movie/m5",
        "#/title/movie/m4",
        "#/title/movie/m2",
        "#/title/movie/m3",
        "#/title/movie/m1",
      ],
      absent: SERIES_TITLES,
    },
    {
      kind: "series" as const,
      titles: SERIES_TITLES,
      hrefs: ["#/title/series/s2", "#/title/series/s1", "#/title/series/s3"],
      absent: MOVIE_TITLES,
    },
  ])(
    "shows every one of the $kind as a card in a grid, in reading order",
    async ({ kind, titles, hrefs, absent }) => {
      // Asserts: the named list's tag and class; card titles and link hrefs per direct li; article.title-card per li; the other kind's titles absent; h1.
      const { client } = listingClient({ movies: MOVIES, series: SERIES });

      renderBrowse(client, kind);

      const list = await screen.findByRole("list", { name: NAMES[kind] });
      expect(list.tagName).toBe("UL");
      expect(list.classList.contains("title-grid")).toBe(true);
      expect(gridTitles(list)).toEqual(titles);
      expect(
        gridItems(list).map((item) =>
          item.querySelector("a.title-card__frame")?.getAttribute("href"),
        ),
      ).toEqual(hrefs);
      for (const item of gridItems(list)) {
        expect(item.querySelectorAll("article.title-card").length).toBe(1);
      }
      for (const title of absent) {
        expect(screen.queryByText(title), title).toBeNull();
      }
      expectPageHeading(NAMES[kind]);
    },
  );

  it.each([
    {
      kind: "movies" as const,
      options: [
        ["", "All genres"],
        ["drama", "Drama"],
        ["film noir", "Film noir"],
        ["romance", "Romance"],
        ["sci-fi", "Sci-fi"],
      ],
    },
    {
      kind: "series" as const,
      options: [
        ["", "All genres"],
        ["crime", "Crime"],
        ["drama", "Drama"],
      ],
    },
  ])(
    "offers All genres, then each genre of the $kind, in the Genre filter",
    async ({ kind, options }) => {
      // Asserts: the Genre combobox's tag, value, and every option's value and text.
      const { client } = listingClient({ movies: MOVIES, series: SERIES });

      renderBrowse(client, kind);

      const select = await screen.findByRole<HTMLSelectElement>("combobox", {
        name: "Genre",
      });
      expect(select.tagName).toBe("SELECT");
      expect(select.value).toBe("");
      expect(
        Array.from(select.options).map((option) => [option.value, option.text]),
      ).toEqual(options);
    },
  );

  it("has no Genre filter when none of the kind's titles has a genre", async () => {
    // Asserts: the Movies list; count of comboboxes named Genre.
    const { client } = listingClient({
      movies: [movieSummary("m1", "Alien", []), movieSummary("m2", "Zulu", [])],
      series: SERIES,
    });

    renderBrowse(client, "movies");

    await screen.findByRole("list", { name: "Movies" });
    expect(screen.queryAllByRole("combobox", { name: "Genre" }).length).toBe(0);
  });

  it("narrows the grid to the chosen genre, and shows every title again for All genres", async () => {
    // Asserts: the grid's card titles after choosing Film noir, then All genres.
    const { client } = listingClient({ movies: MOVIES, series: SERIES });
    renderBrowse(client, "movies");
    const select = await screen.findByRole<HTMLSelectElement>("combobox", {
      name: "Genre",
    });

    fireEvent.change(select, { target: { value: "film noir" } });

    expect(gridTitles(screen.getByRole("list", { name: "Movies" }))).toEqual([
      "Night and the City",
      "The Third Man",
    ]);

    fireEvent.change(select, { target: { value: "" } });

    expect(gridTitles(screen.getByRole("list", { name: "Movies" }))).toEqual(
      MOVIE_TITLES,
    );
  });

  it("preselects the initial genre and shows only its titles", async () => {
    // Asserts: the Genre combobox's value; the grid's card titles.
    const { client } = listingClient({ movies: MOVIES, series: SERIES });

    renderBrowse(client, "movies", "drama");

    const select = await screen.findByRole<HTMLSelectElement>("combobox", {
      name: "Genre",
    });
    expect(select.value).toBe("drama");
    expect(gridTitles(screen.getByRole("list", { name: "Movies" }))).toEqual([
      "Brief Encounter",
      "The Third Man",
    ]);
  });

  it.each([
    { kind: "movies" as const, cards: MOVIE_TITLES.length },
    { kind: "series" as const, cards: SERIES_TITLES.length },
  ])("lays the $kind out as portrait cards", async ({ kind, cards }) => {
    // Asserts: the list's title-grid--portrait class; per card, its title-card--portrait class.
    const { client } = listingClient({
      movies: POSTERED_MOVIES,
      series: POSTERED_SERIES,
    });

    renderBrowse(client, kind);

    const list = await screen.findByRole("list", { name: NAMES[kind] });
    expect(list.classList.contains("title-grid--portrait")).toBe(true);
    expect(
      gridItems(list).map((item) =>
        item
          .querySelector("article.title-card")
          ?.classList.contains("title-card--portrait"),
      ),
    ).toEqual(Array.from({ length: cards }, () => true));
  });

  it.each([
    {
      kind: "movies" as const,
      title: "The Third Man",
      poster: "img-m1-poster",
    },
    {
      kind: "series" as const,
      title: "Inspector Morse",
      poster: "img-s1-poster",
    },
  ])(
    "shows $title's portrait picture on the $kind page",
    async ({ kind, title, poster }) => {
      // Asserts: the img src of the titled card.
      const { client } = listingClient({
        movies: POSTERED_MOVIES,
        series: POSTERED_SERIES,
      });

      renderBrowse(client, kind);

      const list = await screen.findByRole("list", { name: NAMES[kind] });
      const card = gridItems(list).find(
        (item) =>
          item.querySelector(".title-card__title")?.textContent === title,
      );
      expect(card?.querySelector("img")?.getAttribute("src")).toBe(
        `data:image/svg+xml,${encodeURIComponent(poster)}`,
      );
    },
  );

  it.each<Kind>(["movies", "series"])(
    "draws the %s page's loading grid portrait",
    (kind) => {
      // Asserts: the count of .skeleton--grid; its skeleton--portrait class.
      const { container } = renderBrowse(pendingClient(), kind);

      const skeletons = container.querySelectorAll(".skeleton--grid");
      expect(skeletons.length).toBe(1);
      expect(skeletons[0]?.classList.contains("skeleton--portrait")).toBe(true);
    },
  );

  it("shows every title, with All genres selected, for an unknown initial genre", async () => {
    // Asserts: the Genre combobox's value; the grid's card titles.
    const { client } = listingClient({ movies: MOVIES, series: SERIES });

    renderBrowse(client, "series", "western");

    const select = await screen.findByRole<HTMLSelectElement>("combobox", {
      name: "Genre",
    });
    expect(select.value).toBe("");
    expect(gridTitles(screen.getByRole("list", { name: "Series" }))).toEqual(
      SERIES_TITLES,
    );
  });
});
