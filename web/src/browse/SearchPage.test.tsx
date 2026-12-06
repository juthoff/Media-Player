/**
 * Tests for `SearchPage`, the search results (#1307, ADR 0036): the titles of
 * the library that match the query in the URL, movies and series together,
 * read from the `LibraryProvider` it is rendered in.
 *
 * Scenarios and the attributes each one checks:
 * 1. The page always has its level-1 heading: the heading's text (`Search`)
 *    while blank, loading, failed, matching and matching nothing.
 * 2. A blank query asks for one, whatever the library's state: for `""` and
 *    spaces only, while loading, ready and failed, the one
 *    `.notice.notice--info`'s `p.notice__title` text (`Search the
 *    library.`), and the number of `list`s, `alert`s and `.skeleton--grid`
 *    elements (zero each).
 * 3. Loading with a query shows a status and the grid's skeleton: the one
 *    `status` role's `textContent` (exactly `Loading the library…`, once a
 *    frame has passed), the
 *    number of `.skeleton--grid` elements (one) and of `list`s (zero).
 * 4. An unpaired browser is told so, with no retry: the `.notice--error`'s
 *    `p.notice__title` text and the number of buttons named `Try again`
 *    (zero).
 * 5. Any other failure offers a retry that loads again: the `.notice--error`'s
 *    `p.notice__title` text, the `Try again` button inside it, then after a
 *    click the number of calls to `listMovies` (two) and the list named
 *    `Results` once loaded.
 * 6. Matches are counted in a status, the query quoted as typed but trimmed,
 *    beside the library's loading status, which stays mounted (#1321): the
 *    number of `status` roles (two), and the `browse__summary` one's tag
 *    (`P`) and `textContent` for four matches
 *    (`4 titles match “heat”.`) and one (`1 title matches “Brief”.`), and the
 *    text of the `bdi` inside it.
 * 7. Matches are a grid of cards, movies and series mixed, prefix matches
 *    first: the list named `Results` (its tag `UL` and `title-grid` class),
 *    the card title text and link `href` of each direct `li`, in order, and
 *    one `article.title-card` per item.
 * 8. A query is shown as text, never as markup: for `<b>x</b>`, the status's
 *    `textContent`, the `bdi`'s text and the number of `b` elements inside
 *    the status (zero).
 * 9. A query nothing matches says so: the one `.notice.notice--info`'s
 *    `p.notice__title` text (`No titles match.`), the text of the `bdi`
 *    inside its `.notice__body` (the query, markup shown literally), the
 *    number of `i` elements in the notice (zero), and the number of lists
 *    named `Results` (zero).
 * 10. A new query searches the listings already loaded: after a rerender with
 *     another query, the status's `textContent`, the card titles of the
 *     `Results` list, and the number of calls to `listMovies` (one).
 *
 * Out of scope: the matching and ordering rules themselves
 * (`library/matchTitle.test.ts`), the card (`ui/TitleCard.test.tsx`) and the
 * notice (`ui/Notice.test.tsx`).
 */
import type { components } from "@media-player/api-client";
import {
  act,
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
import { SearchPage } from "./SearchPage";

/** A movie as `listMovies` lists it. */
type MovieSummary = components["schemas"]["MovieSummary"];

/** A series as `listSeries` lists it. */
type SeriesSummary = components["schemas"]["SeriesSummary"];

/**
 * Builds a movie summary.
 *
 * @param id - The movie's id.
 * @param title - Its title.
 * @returns The summary.
 */
function movie(id: string, title: string): MovieSummary {
  return { id, libraryId: "lib-1", title, genres: [] };
}

/**
 * Builds a series summary.
 *
 * @param id - The series' id.
 * @param title - Its title.
 * @returns The summary.
 */
function series(id: string, title: string): SeriesSummary {
  return {
    id,
    libraryId: "lib-2",
    title,
    genres: [],
    seasonCount: 1,
    episodeCount: 6,
  };
}

/** The movies: two with heat in the title, one without, one with markup in it. */
const MOVIES: MovieSummary[] = [
  movie("m2", "The Heat"),
  movie("m3", "Brief Encounter"),
  movie("m1", "Heat"),
  movie("m4", "<b>x</b> Files"),
];

/** The series: one starting with heat, one with heat inside. */
const SERIES: SeriesSummary[] = [
  series("s2", "Cheaters"),
  series("s1", "Heathers"),
];

/** The status text while the library loads. */
const LOADING = "Loading the library…";

/** The headline of a blank query. */
const BLANK = "Search the library.";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
});

/**
 * Builds a client whose listings answer the fixture library at once and whose
 * frames are `data:` URLs.
 *
 * @returns The client and its `listMovies` mock.
 */
function libraryClient(): {
  client: ApiClient;
  listMovies: ReturnType<typeof vi.fn<ApiClient["listMovies"]>>;
} {
  const listMovies = vi
    .fn<ApiClient["listMovies"]>()
    .mockResolvedValue({ items: MOVIES, total: MOVIES.length });
  const client = fakeClient({
    listMovies,
    listSeries: vi
      .fn<ApiClient["listSeries"]>()
      .mockResolvedValue({ items: SERIES, total: SERIES.length }),
    listContinueWatching: vi
      .fn<ApiClient["listContinueWatching"]>()
      .mockResolvedValue({ items: [], total: 0 }),
    imageUrl: (id) => `data:image/svg+xml,${encodeURIComponent(id)}`,
  });
  return { client, listMovies };
}

/**
 * A client whose listings never answer, holding the page in its loading state.
 *
 * @returns The client.
 */
function pendingClient(): ApiClient {
  const pending = (): Promise<never> => new Promise<never>(() => undefined);
  return fakeClient({
    listMovies: pending,
    listSeries: pending,
    listContinueWatching: pending,
  });
}

/**
 * A client whose movies listing fails with a server error.
 *
 * @returns The client.
 */
function failingClient(): ApiClient {
  const { client, listMovies } = libraryClient();
  listMovies.mockReset();
  listMovies.mockRejectedValue(new ApiError(500, "internal"));
  return client;
}

/**
 * Renders the search page for `query` inside a provider for `client`.
 *
 * @param client - The client the provider loads the library with.
 * @param query - The query, as the route decoded it.
 * @returns The render result.
 */
function renderSearch(
  client: ApiClient,
  query: string,
): ReturnType<typeof render> {
  return render(
    <LibraryProvider client={client}>
      <SearchPage query={query} />
    </LibraryProvider>,
  );
}

/** Lets pending promise callbacks and the renders they cause run. */
async function flush(): Promise<void> {
  await act(async () => {
    await new Promise((settle) => setTimeout(settle, 0));
  });
}

/**
 * The direct items of a grid.
 *
 * @param list - The grid's list element.
 * @returns Its `li` children, in order.
 */
function gridItems(list: HTMLElement): HTMLElement[] {
  return Array.from(list.children).filter(
    (child): child is HTMLElement => child.tagName === "LI",
  );
}

/**
 * Checks the page's level-1 heading: one, reading Search.
 */
function expectSearchHeading(): void {
  expect(screen.getByRole("heading", { level: 1 }).textContent).toBe("Search");
}

/**
 * Finds the status that counts the matches. The library's loading status
 * stays mounted beside it, empty once loaded (#1321), so there are two.
 *
 * @returns The one `status` role with the `browse__summary` class.
 */
function countStatus(): HTMLElement {
  const statuses = screen.getAllByRole("status");
  expect(statuses.length).toBe(2);
  const counts = statuses.filter((status) =>
    status.classList.contains("browse__summary"),
  );
  expect(counts.length).toBe(1);
  return counts[0] as HTMLElement;
}

describe("SearchPage", () => {
  it.each([
    { blank: "empty", state: "loading", query: "", client: pendingClient },
    {
      blank: "empty",
      state: "ready",
      query: "",
      client: () => libraryClient().client,
    },
    { blank: "empty", state: "failed", query: "", client: failingClient },
    { blank: "spaces", state: "loading", query: "   ", client: pendingClient },
    {
      blank: "spaces",
      state: "ready",
      query: "   ",
      client: () => libraryClient().client,
    },
    { blank: "spaces", state: "failed", query: "   ", client: failingClient },
  ])(
    "asks for a query when it is $blank and the library is $state",
    async ({ query, client }) => {
      // Asserts: h1 text; the one .notice--info's p.notice__title text; counts of lists, alerts and .skeleton--grid.
      const { container } = renderSearch(client(), query);
      await flush();

      expectSearchHeading();
      const notices = container.querySelectorAll(".notice.notice--info");
      expect(notices.length).toBe(1);
      expect(notices[0]?.querySelector("p.notice__title")?.textContent).toBe(
        BLANK,
      );
      expect(screen.queryAllByRole("list").length).toBe(0);
      expect(screen.queryAllByRole("alert").length).toBe(0);
      expect(container.querySelectorAll(".skeleton--grid").length).toBe(0);
    },
  );

  it("shows a loading status and the grid's skeleton while the library loads", async () => {
    // Asserts: h1 text; the one status's text; count of .skeleton--grid; count of lists.
    const { container } = renderSearch(pendingClient(), "heat");

    expectSearchHeading();
    expect(screen.getAllByRole("status").length).toBe(1);
    await waitFor(() =>
      expect(screen.getByRole("status").textContent).toBe(LOADING),
    );
    expect(container.querySelectorAll(".skeleton--grid").length).toBe(1);
    expect(screen.queryAllByRole("list").length).toBe(0);
  });

  it("tells an unpaired browser so, with no retry", async () => {
    // Asserts: the .notice--error's p.notice__title text; h1 text; count of Try again buttons.
    const { client, listMovies } = libraryClient();
    listMovies.mockReset();
    listMovies.mockRejectedValue(new ApiError(401, "unauthorized"));

    const { container } = renderSearch(client, "heat");

    await screen.findByRole("alert");
    expect(
      container.querySelector(".notice--error p.notice__title")?.textContent,
    ).toBe("This browser is not paired with the server yet.");
    expectSearchHeading();
    expect(screen.queryAllByRole("button", { name: "Try again" }).length).toBe(
      0,
    );
  });

  it("offers to try again after any other failure, and loads again when asked", async () => {
    // Asserts: the .notice--error's p.notice__title text; the Try again button inside it; listMovies call count; the Results list once loaded.
    const { client, listMovies } = libraryClient();
    listMovies.mockReset();
    listMovies
      .mockRejectedValueOnce(new ApiError(500, "internal"))
      .mockResolvedValue({ items: MOVIES, total: MOVIES.length });

    const { container } = renderSearch(client, "heat");

    const alert = await screen.findByRole("alert");
    const notice = container.querySelector<HTMLElement>(".notice--error");
    expect(notice).toBe(alert);
    expect(notice?.querySelector("p.notice__title")?.textContent).toBe(
      "The library could not be loaded.",
    );
    expectSearchHeading();

    fireEvent.click(within(alert).getByRole("button", { name: "Try again" }));

    await waitFor(() => expect(listMovies).toHaveBeenCalledTimes(2));
    expect(await screen.findByRole("list", { name: "Results" })).not.toBeNull();
  });

  it("counts the matches in a status, quoting the trimmed query", async () => {
    // Asserts: the status's tag and textContent; the text of the bdi inside it; h1 text.
    renderSearch(libraryClient().client, "  heat ");

    await screen.findByRole("list", { name: "Results" });
    const status = countStatus();
    expect(status.tagName).toBe("P");
    expect(status.textContent).toBe("4 titles match “heat”.");
    expect(status.querySelector("bdi")?.textContent).toBe("heat");
    expectSearchHeading();
  });

  it("says one title matches when only one does, quoting the query as typed", async () => {
    // Asserts: the status's textContent; the text of the bdi inside it.
    renderSearch(libraryClient().client, " Brief ");

    await screen.findByRole("list", { name: "Results" });
    const status = countStatus();
    expect(status.textContent).toBe("1 title matches “Brief”.");
    expect(status.querySelector("bdi")?.textContent).toBe("Brief");
  });

  it("shows the matches as cards, movies and series mixed, those starting with the query first", async () => {
    // Asserts: the Results list's tag and class; card title and link href per direct li, in order; article.title-card per li.
    renderSearch(libraryClient().client, "heat");

    const list = await screen.findByRole("list", { name: "Results" });
    expect(list.tagName).toBe("UL");
    expect(list.classList.contains("title-grid")).toBe(true);
    const items = gridItems(list);
    expect(
      items.map(
        (item) => item.querySelector(".title-card__title")?.textContent,
      ),
    ).toEqual(["Heat", "Heathers", "Cheaters", "The Heat"]);
    expect(
      items.map((item) =>
        item.querySelector("a.title-card__frame")?.getAttribute("href"),
      ),
    ).toEqual([
      "#/title/movie/m1",
      "#/title/series/s1",
      "#/title/series/s2",
      "#/title/movie/m2",
    ]);
    for (const item of items) {
      expect(item.querySelectorAll("article.title-card").length).toBe(1);
    }
  });

  it("shows markup in a query as text", async () => {
    // Asserts: the status's textContent; the bdi's text; count of b elements in the status.
    renderSearch(libraryClient().client, "<b>x</b>");

    await screen.findByRole("list", { name: "Results" });
    const status = countStatus();
    expect(status.textContent).toBe("1 title matches “<b>x</b>”.");
    expect(status.querySelector("bdi")?.textContent).toBe("<b>x</b>");
    expect(status.querySelectorAll("b").length).toBe(0);
  });

  it("says no titles match, quoting the query as text", async () => {
    // Asserts: the one .notice--info's p.notice__title text; the bdi text in its .notice__body; count of i elements in it; count of Results lists; h1 text.
    const { container } = renderSearch(libraryClient().client, "<i>zzz</i>");

    await screen.findByText("No titles match.");
    const notices = container.querySelectorAll(".notice.notice--info");
    expect(notices.length).toBe(1);
    const notice = notices[0] as HTMLElement;
    expect(notice.querySelector("p.notice__title")?.textContent).toBe(
      "No titles match.",
    );
    expect(notice.querySelector(".notice__body bdi")?.textContent).toBe(
      "<i>zzz</i>",
    );
    expect(notice.querySelectorAll("i").length).toBe(0);
    expect(screen.queryAllByRole("list", { name: "Results" }).length).toBe(0);
    expectSearchHeading();
  });

  it("searches the loaded listings again for a new query, without a request", async () => {
    // Asserts: the status's textContent; the Results list's card titles; listMovies call count.
    const { client, listMovies } = libraryClient();
    const { rerender } = renderSearch(client, "heat");
    await screen.findByRole("list", { name: "Results" });

    rerender(
      <LibraryProvider client={client}>
        <SearchPage query="brief" />
      </LibraryProvider>,
    );

    expect(countStatus().textContent).toBe("1 title matches “brief”.");
    expect(
      gridItems(screen.getByRole("list", { name: "Results" })).map(
        (item) => item.querySelector(".title-card__title")?.textContent,
      ),
    ).toEqual(["Brief Encounter"]);
    expect(listMovies).toHaveBeenCalledTimes(1);
  });
});
