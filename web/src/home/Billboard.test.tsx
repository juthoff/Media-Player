/**
 * Tests for `Billboard`, the home page's featured title (#1305, ADR 0036):
 * its frame, name, year, genres, description and the Play and More info
 * actions.
 *
 * Scenarios and the attributes each one checks:
 * 1. The billboard is a region named by its title: the region named by the
 *    title, its tag (`SECTION`), and its level-2 heading's text and the
 *    `bdi[dir=auto]` inside it holding the title.
 * 2. A framed title shows its frame: the `src` and `alt` of
 *    `img.billboard__image`, and that it is the region's only `<img>`.
 * 3. A frameless title shows a placeholder: the number of `<img>` elements
 *    (zero) and of `.billboard__placeholder` elements (one).
 * 4. The year and the first three genres show: the region's text containing
 *    the year, and the text of each `listitem` in the region.
 * 5. Play plays a movie and More info opens its detail: the `href` and
 *    `class` of the link named `Play` and the `href` of the link named
 *    `More info`.
 * 6. The description is fetched once for a movie and shown as text: the
 *    number and arguments of `getMovie` calls (id and an `AbortSignal`), the
 *    `textContent` of `.billboard__description`, and the number of `<b>`
 *    elements inside it (zero, so markup is literal).
 * 7. A failed description fetch is silent: the number of
 *    `.billboard__description` elements and of `alert`s, after `getMovie`
 *    rejected.
 * 8. A series fetches its detail once, shows its description, and its Play
 *    leads to its detail until the detail answers, then to its first
 *    episode: the number and arguments of `getSeries` calls, the Play
 *    link's `href` before and after (named `Play S1:E1` once it answered),
 *    the More info link's `href`, and the description's text.
 * 9. A series with no episodes keeps Play on its detail: the Play link's
 *    `href` after `getSeries` answered, for no seasons and for a first
 *    season with no episodes.
 * 10. Unmounting aborts the description fetch: the signal's `aborted` flag
 *     before (false) and after (true).
 * 11. The frame fades in once it has loaded (#1311): the
 *     `billboard__image--loaded` class of `img.billboard__image` before
 *     (absent) and after (present) its `load` event.
 * 12. A new frame fades in afresh: after a rerender with a title framed by
 *     another image, the image's `src` and its `billboard__image--loaded`
 *     class (absent), then present again after that image's `load` event.
 * 13. A series' Play starts the first episode of the first regular season
 *     that has one (`primaryEpisode` with nothing in progress): the `href` of
 *     the Play link named by the episode (`Play S1:E1`, `Play S2:E1`,
 *     `Play S0:E1`) for specials listed first, an empty first regular
 *     season, and specials only.
 * 14. A frame that fails to load gives way to the placeholder: the number of
 *     `<img>` and `.billboard__placeholder` elements after its `error` event.
 * 15. The facts line holds the year and a movie's runtime or a series' season
 *     count, and is left out when there is none: the text of each span in
 *     `.billboard__meta` for a movie with a runtime, a series of one season
 *     and of three, and the number of `.billboard__meta` elements for a movie
 *     with neither year nor runtime.
 * 16. An empty description draws no paragraph: the number of
 *     `.billboard__description` elements once `getMovie` answered `""`.
 * 17. A new title never shows the previous one's description: the
 *     `.billboard__description` count after a rerender with another movie
 *     whose detail is pending, and the Play link's `href`.
 * 18. A series with an episode in progress resumes it, as the detail's Play
 *     does (#1328), whether continue-watching lists it or only the episode's
 *     own `progress` says so: the primary link named `Resume S1:E3`, its
 *     `href` (`start=resume`) and `button--primary` class, and no link named
 *     `Play S1:E1`.
 * 19. A series nothing of which is in progress still plays its first
 *     episode, another title's episode in continue-watching notwithstanding:
 *     the `href` of the link named `Play S1:E1` (no `start`), and no link
 *     named Resume.
 * 20. A movie's Play is unchanged by continue-watching: the link named
 *     `Play`, its `href` (no `start`), and no link named Resume.
 * 21. A movie in progress resumes once its detail answers, as the detail's
 *     button does (#1398): the primary link named `Resume from 31:20`, its
 *     `href` (`start=resume`) and `button--primary` class, no link named
 *     `Play` or `Start over` (Start over stays on the detail), and the More
 *     info link's `href`.
 * 22. A movie with nothing to resume keeps Play once its detail answers: the
 *     `href` of the link named `Play` (no `start`) and the number of links
 *     named Resume or `Start over` (zero), for no progress, a finished movie
 *     and a position of 0.
 * 23. A movie in progress keeps Play while its detail is pending and when
 *     the detail fails: the `href` of the link named `Play` (no `start`) and
 *     the number of links named Resume (zero).
 * 24. The billboard and the detail give the same movie in progress the same
 *     primary button (#1398): the detail's `button--primary` link's
 *     accessible name (`Resume from 31:20`) and `href`, and the billboard's
 *     link of that name, its `href` and `button--primary` class.
 *
 * A link that opens the player asks for full screen in the tap itself on a
 * phone or tablet (#57), with element full screen stood in by
 * `../testing/fullscreen`; each detail is left pending, so the primary
 * button keeps the route it is drawn with:
 * 25. On a touch device, a tap on a movie's Play asks once: the number of
 *     calls to `requestFullscreen` (one), the element called on
 *     (`document.documentElement`) and whether the link still navigates
 *     (`fireEvent.click`'s return value, true).
 * 26. A series' Play while it leads to the series' detail, and More info,
 *     do not: the Play link's `href` (the title's route), the number of
 *     calls to `requestFullscreen` (none) and the link still navigating.
 * 27. On a desktop a movie's Play does not: the number of calls to
 *     `requestFullscreen` (none).
 *
 * Out of scope: the billboard's look (checked by eye in Storybook), how the
 * home page picks the title (`library/pickBillboard.test.ts`), a movie's
 * route and wording on their own (`library/movieAction.test.ts`), and when a
 * link asks for full screen beyond its route and the device
 * (`../openInFullscreen.test.ts`).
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

import type { ApiClient } from "../api/client";
import { fakeClient } from "../api/fakeClient";
import { TitleDetail } from "../detail/TitleDetail";
import type { LibraryTitle } from "../library/buildRows";
import { LibraryProvider } from "../library/LibraryProvider";
import { routeHash } from "../route";
import { deferred, flush } from "../testing/async";
import { fakeImageUrl } from "../testing/fixtures";
import { stubDevice, stubElementFullscreen } from "../testing/fullscreen";
import { Billboard } from "./Billboard";

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];

/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];

/** A series as `listSeries` lists it. */
type SeriesSummary = components["schemas"]["SeriesSummary"];

/** A movie as `listMovies` lists it. */
type MovieSummary = components["schemas"]["MovieSummary"];

/** One season of a series, with its episodes. */
type Season = components["schemas"]["Season"];

/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/** The featured movie's summary, framed, with four genres. */
const MOVIE_SUMMARY: MovieSummary = {
  id: "m-1",
  libraryId: "lib-1",
  title: "The Third Man",
  year: 1949,
  imageId: "img-m-1",
  genres: ["Film noir", "Thriller", "Mystery", "Classic"],
  addedAt: "2026-08-01T09:00:00Z",
};

/** The featured movie. */
const MOVIE_TITLE: LibraryTitle = { type: "movie", summary: MOVIE_SUMMARY };

/** The movie `getMovie` answers for {@link MOVIE_TITLE}, with markup in its description. */
const MOVIE: Movie = {
  id: "m-1",
  libraryId: "lib-1",
  title: "The Third Man",
  year: 1949,
  description: "<b>x</b> Holly Martins arrives in Vienna.",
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

/** The featured series' summary. */
const SERIES_SUMMARY: SeriesSummary = {
  id: "s-1",
  libraryId: "lib-2",
  title: "Inspector Morse",
  year: 1987,
  seasonCount: 1,
  episodeCount: 1,
  imageId: "img-s-1",
  genres: ["Crime"],
  addedAt: "2026-08-01T09:00:00Z",
};

/** The featured series. */
const SERIES_TITLE: LibraryTitle = { type: "series", summary: SERIES_SUMMARY };

/** The featured series' first season, holding one episode. */
const SEASON: Season = {
  id: "season-1",
  seriesId: "s-1",
  number: 1,
  numberingMode: "season-relative",
  episodeCount: 1,
  episodes: [
    {
      id: "e-11",
      seriesId: "s-1",
      seasonId: "season-1",
      seasonNumber: 1,
      episodeNumber: 1,
      title: "The Dead of Jericho",
    },
  ],
};

/** The series `getSeries` answers for {@link SERIES_TITLE}: one season, one episode. */
const SERIES: Series = {
  ...SERIES_SUMMARY,
  description: "An Oxford detective solves murders.",
  seasons: [SEASON],
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** A continue-watching listing with nothing in progress. */
const NONE: readonly ContinueWatchingItem[] = [];

/** The class the frame carries once it has loaded, so it fades in. */
const LOADED = "billboard__image--loaded";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
});

/**
 * Builds a client for a billboard: the fake image URL, and `getMovie` and
 * `getSeries` as given.
 *
 * @param overrides - The detail operations this scenario answers.
 * @returns The client.
 */
function billboardClient(overrides: Partial<ApiClient>): ApiClient {
  return fakeClient({ imageUrl: fakeImageUrl, ...overrides });
}

/**
 * The billboard's region, named by `name`.
 *
 * @param name - The featured title.
 * @returns The region.
 */
function region(name: string): HTMLElement {
  return screen.getByRole("region", { name });
}

describe("Billboard", () => {
  it("is a section named by its h2, which isolates the title", () => {
    // Asserts: region named by the title; its tag; the h2's text; the bdi[dir=auto] in the h2 and its text.
    const getMovie = vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE);

    render(
      <Billboard
        title={MOVIE_TITLE}
        continueWatching={NONE}
        client={billboardClient({ getMovie })}
      />,
    );

    const section = region("The Third Man");
    expect(section.tagName).toBe("SECTION");
    const heading = within(section).getByRole("heading", { level: 2 });
    expect(heading.textContent).toBe("The Third Man");
    expect(heading.querySelector("bdi[dir=auto]")?.textContent).toBe(
      "The Third Man",
    );
  });

  it("shows the title's frame as a decorative image", () => {
    // Asserts: src and alt of img.billboard__image; the region's img count.
    const getMovie = vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE);

    render(
      <Billboard
        title={MOVIE_TITLE}
        continueWatching={NONE}
        client={billboardClient({ getMovie })}
      />,
    );

    const section = region("The Third Man");
    const image = section.querySelector("img.billboard__image");
    expect(image?.getAttribute("src")).toBe("/img/img-m-1");
    expect(image?.getAttribute("alt")).toBe("");
    expect(section.querySelectorAll("img").length).toBe(1);
  });

  it("shows a placeholder for a title without a frame", () => {
    // Asserts: the region's img count; the count of .billboard__placeholder.
    const getMovie = vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE);
    const summary: MovieSummary = { ...MOVIE_SUMMARY };
    delete summary.imageId;
    const frameless: LibraryTitle = { type: "movie", summary };

    render(
      <Billboard
        title={frameless}
        continueWatching={NONE}
        client={billboardClient({ getMovie })}
      />,
    );

    const section = region("The Third Man");
    expect(section.querySelectorAll("img").length).toBe(0);
    expect(section.querySelectorAll(".billboard__placeholder").length).toBe(1);
  });

  it("shows the year and the first three genres", () => {
    // Asserts: the region's text contains the year; the text of each listitem.
    const getMovie = vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE);

    render(
      <Billboard
        title={MOVIE_TITLE}
        continueWatching={NONE}
        client={billboardClient({ getMovie })}
      />,
    );

    const section = region("The Third Man");
    expect(section.textContent).toContain("1949");
    expect(
      within(section)
        .getAllByRole("listitem")
        .map((item) => item.textContent),
    ).toEqual(["Film noir", "Thriller", "Mystery"]);
  });

  it("plays a movie from Play and opens its detail from More info", () => {
    // Asserts: href and class of the Play link; href of the More info link.
    const getMovie = vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE);

    render(
      <Billboard
        title={MOVIE_TITLE}
        continueWatching={NONE}
        client={billboardClient({ getMovie })}
      />,
    );

    const play = screen.getByRole("link", { name: "Play" });
    expect(play.getAttribute("href")).toBe(
      routeHash({ page: "play", item: { type: "movie", id: "m-1" } }),
    );
    expect(play.classList.contains("button--primary")).toBe(true);
    expect(
      screen.getByRole("link", { name: "More info" }).getAttribute("href"),
    ).toBe(routeHash({ page: "title", type: "movie", id: "m-1" }));
  });

  it("fetches a movie's description once and shows it as text", async () => {
    // Asserts: getMovie call count and arguments; .billboard__description text; b elements inside it.
    const getMovie = vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE);
    const { container } = render(
      <Billboard
        title={MOVIE_TITLE}
        continueWatching={NONE}
        client={billboardClient({ getMovie })}
      />,
    );

    await waitFor(() =>
      expect(
        container.querySelector(".billboard__description")?.textContent,
      ).toBe("<b>x</b> Holly Martins arrives in Vienna."),
    );
    expect(getMovie).toHaveBeenCalledTimes(1);
    expect(getMovie.mock.calls[0]?.[0]).toBe("m-1");
    expect(getMovie.mock.calls[0]?.[1]).toBeInstanceOf(AbortSignal);
    expect(container.querySelectorAll(".billboard__description b").length).toBe(
      0,
    );
  });

  it("shows no description and no error when the movie cannot be fetched", async () => {
    // Asserts: count of .billboard__description and of alerts after getMovie rejected.
    const getMovie = vi
      .fn<ApiClient["getMovie"]>()
      .mockRejectedValue(new Error("offline"));
    const { container } = render(
      <Billboard
        title={MOVIE_TITLE}
        continueWatching={NONE}
        client={billboardClient({ getMovie })}
      />,
    );

    await waitFor(() => expect(getMovie).toHaveBeenCalledTimes(1));
    await flush();

    expect(container.querySelectorAll(".billboard__description").length).toBe(
      0,
    );
    expect(screen.queryAllByRole("alert").length).toBe(0);
  });

  it("plays a series' first episode once its detail answers, and its detail until then", async () => {
    // Asserts: getSeries call count and arguments; Play href before and after; More info href; description text.
    const answer = deferred<Series>();
    const getSeries = vi
      .fn<ApiClient["getSeries"]>()
      .mockReturnValue(answer.promise);
    const { container } = render(
      <Billboard
        title={SERIES_TITLE}
        continueWatching={NONE}
        client={billboardClient({ getSeries })}
      />,
    );
    const detail = routeHash({ page: "title", type: "series", id: "s-1" });

    expect(getSeries).toHaveBeenCalledTimes(1);
    expect(getSeries.mock.calls[0]?.[0]).toBe("s-1");
    expect(getSeries.mock.calls[0]?.[1]).toBeInstanceOf(AbortSignal);
    expect(
      screen.getByRole("link", { name: "Play" }).getAttribute("href"),
    ).toBe(detail);
    expect(
      screen.getByRole("link", { name: "More info" }).getAttribute("href"),
    ).toBe(detail);

    await act(async () => {
      answer.resolve(SERIES);
      await answer.promise;
    });

    await waitFor(() =>
      expect(
        screen.getByRole("link", { name: "Play S1:E1" }).getAttribute("href"),
      ).toBe(
        routeHash({ page: "play", item: { type: "episode", id: "e-11" } }),
      ),
    );
    expect(
      container.querySelector(".billboard__description")?.textContent,
    ).toBe("An Oxford detective solves murders.");
    expect(getSeries).toHaveBeenCalledTimes(1);
  });

  it.each<{ label: string; seasons: Season[] }>([
    { label: "no seasons", seasons: [] },
    {
      label: "a first season with no episodes",
      seasons: [{ ...SEASON, episodeCount: 0, episodes: [] }],
    },
  ])(
    "keeps Play on a series' detail when it has $label",
    async ({ seasons }) => {
      // Asserts: the Play link's href after getSeries answered.
      const getSeries = vi
        .fn<ApiClient["getSeries"]>()
        .mockResolvedValue({ ...SERIES, seasons });
      render(
        <Billboard
          title={SERIES_TITLE}
          continueWatching={NONE}
          client={billboardClient({ getSeries })}
        />,
      );

      await waitFor(() => expect(getSeries).toHaveBeenCalledTimes(1));
      await flush();

      expect(
        screen.getByRole("link", { name: "Play" }).getAttribute("href"),
      ).toBe(routeHash({ page: "title", type: "series", id: "s-1" }));
    },
  );

  it("marks the frame loaded only once its load event fires", () => {
    // Asserts: img.billboard__image's billboard__image--loaded class before and after the load event.
    const getMovie = vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE);
    const { container } = render(
      <Billboard
        title={MOVIE_TITLE}
        continueWatching={NONE}
        client={billboardClient({ getMovie })}
      />,
    );
    const image = container.querySelector("img.billboard__image");
    expect(image).not.toBeNull();
    expect(image?.classList.contains(LOADED)).toBe(false);

    fireEvent.load(image as HTMLImageElement);

    expect(
      container
        .querySelector("img.billboard__image")
        ?.classList.contains(LOADED),
    ).toBe(true);
  });

  it("drops the loaded mark for a new frame until that frame loads", () => {
    // Asserts: after a rerender with another frame, the img's src and loaded class; the class after its load event.
    const getMovie = vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE);
    const client = billboardClient({ getMovie });
    const { container, rerender } = render(
      <Billboard title={MOVIE_TITLE} continueWatching={NONE} client={client} />,
    );
    fireEvent.load(
      container.querySelector("img.billboard__image") as HTMLImageElement,
    );
    const reframed: LibraryTitle = {
      type: "movie",
      summary: { ...MOVIE_SUMMARY, imageId: "img-m-1-new" },
    };

    rerender(
      <Billboard title={reframed} continueWatching={NONE} client={client} />,
    );

    const image = container.querySelector("img.billboard__image");
    expect(image?.getAttribute("src")).toBe("/img/img-m-1-new");
    expect(image?.classList.contains(LOADED)).toBe(false);

    fireEvent.load(image as HTMLImageElement);

    expect(
      container
        .querySelector("img.billboard__image")
        ?.classList.contains(LOADED),
    ).toBe(true);
  });

  it("aborts the description fetch when it unmounts", () => {
    // Asserts: the signal's aborted flag before and after unmount.
    const getMovie = vi
      .fn<ApiClient["getMovie"]>()
      .mockReturnValue(new Promise<never>(() => undefined));
    const { unmount } = render(
      <Billboard
        title={MOVIE_TITLE}
        continueWatching={NONE}
        client={billboardClient({ getMovie })}
      />,
    );
    const signal = getMovie.mock.calls[0]?.[1];
    expect(signal).toBeInstanceOf(AbortSignal);
    expect(signal?.aborted).toBe(false);

    unmount();

    expect(signal?.aborted).toBe(true);
  });
});

/**
 * Builds a season of series `s-1` holding the given episode ids.
 *
 * @param number - The season's number; 0 for specials.
 * @param episodeIds - Its episodes' ids, in order.
 * @returns The season.
 */
function season(number: number, episodeIds: string[]): Season {
  return {
    id: `season-${number}`,
    seriesId: "s-1",
    number,
    numberingMode: "season-relative",
    episodeCount: episodeIds.length,
    episodes: episodeIds.map((id, index) => ({
      id,
      seriesId: "s-1",
      seasonId: `season-${number}`,
      seasonNumber: number,
      episodeNumber: index + 1,
      title: `Episode ${id}`,
    })),
  };
}

describe("Billboard edge paths", () => {
  it.each<{
    label: string;
    seasons: Season[];
    episodeId: string;
    name: string;
  }>([
    {
      label: "specials listed first",
      seasons: [season(0, ["e-01"]), season(1, ["e-11", "e-12"])],
      episodeId: "e-11",
      name: "Play S1:E1",
    },
    {
      label: "an empty first regular season",
      seasons: [season(0, ["e-01"]), season(1, []), season(2, ["e-21"])],
      episodeId: "e-21",
      name: "Play S2:E1",
    },
    {
      label: "specials only",
      seasons: [season(0, ["e-01", "e-02"])],
      episodeId: "e-01",
      name: "Play S0:E1",
    },
  ])(
    "plays $episodeId for a series with $label",
    async ({ seasons, episodeId, name }) => {
      // Asserts: the href of the Play link, named by its episode, once getSeries answered.
      const getSeries = vi
        .fn<ApiClient["getSeries"]>()
        .mockResolvedValue({ ...SERIES, seasons });
      render(
        <Billboard
          title={SERIES_TITLE}
          continueWatching={NONE}
          client={billboardClient({ getSeries })}
        />,
      );

      await waitFor(() =>
        expect(screen.getByRole("link", { name }).getAttribute("href")).toBe(
          routeHash({ page: "play", item: { type: "episode", id: episodeId } }),
        ),
      );
    },
  );

  it("shows the placeholder once the frame fails to load", () => {
    // Asserts: img count and .billboard__placeholder count after the error event.
    const getMovie = vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE);
    render(
      <Billboard
        title={MOVIE_TITLE}
        continueWatching={NONE}
        client={billboardClient({ getMovie })}
      />,
    );
    const section = region("The Third Man");

    fireEvent.error(section.querySelector("img") as HTMLImageElement);

    expect(section.querySelectorAll("img").length).toBe(0);
    expect(section.querySelectorAll(".billboard__placeholder").length).toBe(1);
  });

  it.each<{ label: string; title: LibraryTitle; facts: string[] }>([
    {
      label: "a movie with a runtime",
      title: {
        type: "movie",
        summary: { ...MOVIE_SUMMARY, durationSeconds: 6240 },
      },
      facts: ["1949", "1 h 44 min"],
    },
    {
      label: "a series of one season",
      title: SERIES_TITLE,
      facts: ["1987", "1 season"],
    },
    {
      label: "a series of three seasons",
      title: {
        type: "series",
        summary: { ...SERIES_SUMMARY, seasonCount: 3 },
      },
      facts: ["1987", "3 seasons"],
    },
  ])("lists the facts of $label", ({ title, facts }) => {
    // Asserts: the text of each span in .billboard__meta.
    const client = billboardClient({
      getMovie: vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE),
      getSeries: vi.fn<ApiClient["getSeries"]>().mockResolvedValue(SERIES),
    });
    const { container } = render(
      <Billboard title={title} continueWatching={NONE} client={client} />,
    );

    expect(
      Array.from(container.querySelectorAll(".billboard__meta span")).map(
        (span) => span.textContent,
      ),
    ).toEqual(facts);
  });

  it("leaves out the facts line for a movie with neither year nor runtime", () => {
    // Asserts: the count of .billboard__meta.
    const summary: MovieSummary = { ...MOVIE_SUMMARY };
    delete summary.year;
    const getMovie = vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE);
    const { container } = render(
      <Billboard
        title={{ type: "movie", summary }}
        continueWatching={NONE}
        client={billboardClient({ getMovie })}
      />,
    );

    expect(container.querySelectorAll(".billboard__meta").length).toBe(0);
  });

  it("draws no description paragraph for an empty description", async () => {
    // Asserts: the count of .billboard__description after getMovie answered.
    const getMovie = vi
      .fn<ApiClient["getMovie"]>()
      .mockResolvedValue({ ...MOVIE, description: "" });
    const { container } = render(
      <Billboard
        title={MOVIE_TITLE}
        continueWatching={NONE}
        client={billboardClient({ getMovie })}
      />,
    );

    await waitFor(() => expect(getMovie).toHaveBeenCalledTimes(1));
    await flush();

    expect(container.querySelectorAll(".billboard__description").length).toBe(
      0,
    );
  });

  it("never shows the previous title's description for a new one", async () => {
    // Asserts: the .billboard__description count after the rerender; the Play link's href.
    const getMovie = vi
      .fn<ApiClient["getMovie"]>()
      .mockResolvedValueOnce(MOVIE)
      .mockReturnValue(new Promise<never>(() => undefined));
    const client = billboardClient({ getMovie });
    const { container, rerender } = render(
      <Billboard title={MOVIE_TITLE} continueWatching={NONE} client={client} />,
    );
    await waitFor(() =>
      expect(container.querySelectorAll(".billboard__description").length).toBe(
        1,
      ),
    );
    const other: LibraryTitle = {
      type: "movie",
      summary: { ...MOVIE_SUMMARY, id: "m-2", title: "Odd Man Out" },
    };

    rerender(
      <Billboard title={other} continueWatching={NONE} client={client} />,
    );

    expect(container.querySelectorAll(".billboard__description").length).toBe(
      0,
    );
    expect(
      screen.getByRole("link", { name: "Play" }).getAttribute("href"),
    ).toBe(routeHash({ page: "play", item: { type: "movie", id: "m-2" } }));
  });
});

/** Three episodes of series `s-1`, so a resumed one is not the first. */
const THREE_EPISODES = [season(1, ["e-11", "e-12", "e-13"])];

/**
 * A continue-watching entry for an episode of series `s-1`.
 *
 * @param itemId - The episode's id.
 * @param episodeNumber - Its number in season 1.
 * @returns The entry, 10 minutes in.
 */
function watchingEpisode(
  itemId: string,
  episodeNumber: number,
): ContinueWatchingItem {
  return {
    itemType: "episode",
    itemId,
    title: `Episode ${itemId}`,
    seriesTitle: "Inspector Morse",
    seasonNumber: 1,
    episodeNumber,
    positionSeconds: 600,
    durationSeconds: 3000,
    updatedAt: "2026-11-30T21:00:00Z",
  };
}

describe("Billboard resume (#1328)", () => {
  it.each<{
    label: string;
    seasons: Season[];
    continueWatching: readonly ContinueWatchingItem[];
  }>([
    {
      label: "its continue-watching entry",
      seasons: THREE_EPISODES,
      continueWatching: [watchingEpisode("m-9", 1), watchingEpisode("e-13", 3)],
    },
    {
      label: "the episode's own progress",
      seasons: [
        {
          ...season(1, ["e-11", "e-12", "e-13"]),
          episodes: season(1, ["e-11", "e-12", "e-13"]).episodes.map(
            (episode) =>
              episode.id === "e-13"
                ? {
                    ...episode,
                    progress: {
                      itemType: "episode",
                      itemId: "e-13",
                      positionSeconds: 600,
                      durationSeconds: 3000,
                      completed: false,
                      updatedAt: "2026-11-30T21:00:00Z",
                    },
                  }
                : episode,
          ),
        },
      ],
      continueWatching: NONE,
    },
  ])(
    "resumes a series' episode in progress from $label",
    async ({ seasons, continueWatching }) => {
      // Asserts: the name and href (with start=resume) of the primary link once getSeries answered; no link named Play S1:E1.
      const getSeries = vi
        .fn<ApiClient["getSeries"]>()
        .mockResolvedValue({ ...SERIES, seasons });
      render(
        <Billboard
          title={SERIES_TITLE}
          continueWatching={continueWatching}
          client={billboardClient({ getSeries })}
        />,
      );

      const resume = await screen.findByRole("link", { name: "Resume S1:E3" });
      expect(resume.getAttribute("href")).toBe(
        routeHash({
          page: "play",
          item: { type: "episode", id: "e-13" },
          start: "resume",
        }),
      );
      expect(resume.classList.contains("button--primary")).toBe(true);
      expect(screen.queryAllByRole("link", { name: "Play S1:E1" }).length).toBe(
        0,
      );
    },
  );

  it("plays the first episode of a series nothing of which is in progress", async () => {
    // Asserts: the Play S1:E1 link's href (no start) with another title's episode in continue-watching; no Resume link.
    const getSeries = vi
      .fn<ApiClient["getSeries"]>()
      .mockResolvedValue({ ...SERIES, seasons: THREE_EPISODES });
    render(
      <Billboard
        title={SERIES_TITLE}
        continueWatching={[watchingEpisode("other-e-1", 1)]}
        client={billboardClient({ getSeries })}
      />,
    );

    const play = await screen.findByRole("link", { name: "Play S1:E1" });
    expect(play.getAttribute("href")).toBe(
      routeHash({ page: "play", item: { type: "episode", id: "e-11" } }),
    );
    expect(screen.queryAllByRole("link", { name: /Resume/ }).length).toBe(0);
  });

  it("keeps a movie's Play as it was, even with the movie in continue-watching", async () => {
    // Asserts: the Play link's name and href (no start) after getMovie answered; no Resume link.
    const getMovie = vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE);
    const { container } = render(
      <Billboard
        title={MOVIE_TITLE}
        continueWatching={[
          {
            itemType: "movie",
            itemId: "m-1",
            title: "The Third Man",
            positionSeconds: 600,
            durationSeconds: 6240,
            updatedAt: "2026-11-30T21:00:00Z",
          },
        ]}
        client={billboardClient({ getMovie })}
      />,
    );
    await waitFor(() =>
      expect(container.querySelectorAll(".billboard__description").length).toBe(
        1,
      ),
    );

    expect(
      screen.getByRole("link", { name: "Play" }).getAttribute("href"),
    ).toBe(routeHash({ page: "play", item: { type: "movie", id: "m-1" } }));
    expect(screen.queryAllByRole("link", { name: /Resume/ }).length).toBe(0);
  });
});

/** A viewer's position in a title, as a movie carries it. */
type Progress = components["schemas"]["Progress"];

/**
 * Builds the progress of movie `m-1`, of 6240 seconds.
 *
 * @param positionSeconds - Where the viewer stopped.
 * @param completed - Whether they finished it.
 * @returns The progress.
 */
function movieProgress(positionSeconds: number, completed: boolean): Progress {
  return {
    itemType: "movie",
    itemId: "m-1",
    positionSeconds,
    durationSeconds: 6240,
    completed,
    updatedAt: "2026-11-30T21:00:00Z",
  };
}

/** {@link MOVIE} stopped at 31:20, so both the billboard and the detail resume it. */
const MOVIE_IN_PROGRESS: Movie = {
  ...MOVIE,
  progress: movieProgress(1880, false),
};

/** The plain play route of movie `m-1`, which starts it from the beginning. */
const PLAY_M1 = routeHash({ page: "play", item: { type: "movie", id: "m-1" } });

/**
 * The primary button of a billboard or a detail: the one link drawn as the
 * accent.
 *
 * @param scope - The billboard's region or the detail's dialog.
 * @returns The link.
 */
function primaryLink(scope: HTMLElement): HTMLElement {
  const links = within(scope)
    .getAllByRole("link")
    .filter((link) => link.classList.contains("button--primary"));
  expect(links.length).toBe(1);
  return links[0] as HTMLElement;
}

describe("Billboard movie resume (#1398)", () => {
  it("resumes a movie in progress from where it stopped once its detail answers", async () => {
    // Asserts: the primary link's name, href (start=resume) and class; no Play or Start over link; More info href.
    const getMovie = vi
      .fn<ApiClient["getMovie"]>()
      .mockResolvedValue(MOVIE_IN_PROGRESS);
    render(
      <Billboard
        title={MOVIE_TITLE}
        continueWatching={NONE}
        client={billboardClient({ getMovie })}
      />,
    );

    const resume = await screen.findByRole("link", {
      name: "Resume from 31:20",
    });
    expect(resume.getAttribute("href")).toBe("#/play/movie/m-1?start=resume");
    expect(resume.classList.contains("button--primary")).toBe(true);
    expect(screen.queryAllByRole("link", { name: "Play" }).length).toBe(0);
    expect(screen.queryAllByRole("link", { name: "Start over" }).length).toBe(
      0,
    );
    expect(
      screen.getByRole("link", { name: "More info" }).getAttribute("href"),
    ).toBe(routeHash({ page: "title", type: "movie", id: "m-1" }));
  });

  it.each<{ label: string; changes: Partial<Movie> }>([
    { label: "no progress", changes: {} },
    {
      label: "a finished movie",
      changes: { progress: movieProgress(6000, true) },
    },
    {
      label: "a position of 0",
      changes: { progress: movieProgress(0, false) },
    },
  ])(
    "keeps Play from the start for $label once the detail answers",
    async ({ changes }) => {
      // Asserts: the Play link's href (no start) after getMovie answered; no Resume or Start over link.
      const getMovie = vi
        .fn<ApiClient["getMovie"]>()
        .mockResolvedValue({ ...MOVIE, ...changes });
      const { container } = render(
        <Billboard
          title={MOVIE_TITLE}
          continueWatching={NONE}
          client={billboardClient({ getMovie })}
        />,
      );
      // The description shows once getMovie answered, so the button had its chance to change.
      await waitFor(() =>
        expect(
          container.querySelectorAll(".billboard__description").length,
        ).toBe(1),
      );

      expect(
        screen.getByRole("link", { name: "Play" }).getAttribute("href"),
      ).toBe(PLAY_M1);
      expect(screen.queryAllByRole("link", { name: /Resume/ }).length).toBe(0);
      expect(screen.queryAllByRole("link", { name: "Start over" }).length).toBe(
        0,
      );
    },
  );

  it("keeps Play from the start while a movie in progress is still loading", () => {
    // Asserts: the Play link's href (no start) while getMovie is pending; no Resume link.
    const getMovie = vi
      .fn<ApiClient["getMovie"]>()
      .mockReturnValue(new Promise<never>(() => undefined));
    render(
      <Billboard
        title={MOVIE_TITLE}
        continueWatching={NONE}
        client={billboardClient({ getMovie })}
      />,
    );

    expect(getMovie).toHaveBeenCalledTimes(1);
    expect(
      screen.getByRole("link", { name: "Play" }).getAttribute("href"),
    ).toBe(PLAY_M1);
    expect(screen.queryAllByRole("link", { name: /Resume/ }).length).toBe(0);
  });

  it("keeps Play from the start when a movie's detail fails", async () => {
    // Asserts: the Play link's href (no start) after getMovie rejected; no Resume link.
    const getMovie = vi
      .fn<ApiClient["getMovie"]>()
      .mockRejectedValue(new Error("offline"));
    render(
      <Billboard
        title={MOVIE_TITLE}
        continueWatching={NONE}
        client={billboardClient({ getMovie })}
      />,
    );

    await waitFor(() => expect(getMovie).toHaveBeenCalledTimes(1));
    await flush();

    expect(
      screen.getByRole("link", { name: "Play" }).getAttribute("href"),
    ).toBe(PLAY_M1);
    expect(screen.queryAllByRole("link", { name: /Resume/ }).length).toBe(0);
  });

  it("gives a movie in progress the same primary button as its detail", async () => {
    // Asserts: the detail's primary link name (Resume from 31:20) and href; the billboard's link of that name, its href and class.
    const client = billboardClient({
      getMovie: vi
        .fn<ApiClient["getMovie"]>()
        .mockResolvedValue(MOVIE_IN_PROGRESS),
      listMovies: () => Promise.resolve({ items: [], total: 0 }),
      listSeries: () => Promise.resolve({ items: [], total: 0 }),
      listContinueWatching: () => Promise.resolve({ items: [], total: 0 }),
    });

    render(
      <LibraryProvider client={client}>
        <TitleDetail type="movie" id="m-1" onClose={() => undefined} />
      </LibraryProvider>,
    );
    const dialog = await screen.findByRole("dialog", { name: "The Third Man" });
    const inDetail = primaryLink(dialog);
    const name = (inDetail.textContent ?? "").replace(/\s+/g, " ").trim();
    const href = inDetail.getAttribute("href");
    // The fixture really is in progress, so the two cannot agree on a plain Play.
    expect(name).toBe("Resume from 31:20");
    expect(within(dialog).getByRole("link", { name })).toBe(inDetail);
    cleanup();

    render(
      <Billboard title={MOVIE_TITLE} continueWatching={NONE} client={client} />,
    );
    const onBillboard = await within(region("The Third Man")).findByRole(
      "link",
      { name },
    );
    expect(onBillboard.getAttribute("href")).toBe(href);
    expect(onBillboard.classList.contains("button--primary")).toBe(true);
  });
});

/**
 * Renders the billboard for `title` with its detail never answering, so the
 * primary button keeps the route it is drawn with: a movie's Play to the
 * player, a series' Play to the series' detail.
 *
 * @param title - The featured title.
 */
function renderPending(title: LibraryTitle): void {
  const pending = (): Promise<never> => new Promise<never>(() => undefined);
  render(
    <Billboard
      title={title}
      continueWatching={NONE}
      client={billboardClient({ getMovie: pending, getSeries: pending })}
    />,
  );
}

describe("Billboard full screen in the tap (#57)", () => {
  it("asks for the document element's full screen from a movie's Play on a touch device", () => {
    // Asserts: requestFullscreen's call count and the element called on; the click's default not prevented.
    stubDevice("touch");
    const { request } = stubElementFullscreen();
    renderPending(MOVIE_TITLE);

    const navigates = fireEvent.click(
      screen.getByRole("link", { name: "Play" }),
    );

    expect(request).toHaveBeenCalledTimes(1);
    expect(request.mock.contexts[0]).toBe(document.documentElement);
    expect(navigates).toBe(true);
  });

  it("asks nothing from a series' Play to its detail on a touch device", () => {
    // Asserts: the Play link's href (the title's route); requestFullscreen's call count (none); the click's default not prevented.
    stubDevice("touch");
    const { request } = stubElementFullscreen();
    renderPending(SERIES_TITLE);
    const play = screen.getByRole("link", { name: "Play" });
    expect(play.getAttribute("href")).toBe(
      routeHash({ page: "title", type: "series", id: "s-1" }),
    );

    const navigates = fireEvent.click(play);

    expect(request).not.toHaveBeenCalled();
    expect(navigates).toBe(true);
  });

  it("asks nothing from More info on a touch device", () => {
    // Asserts: requestFullscreen's call count (none); the click's default not prevented.
    stubDevice("touch");
    const { request } = stubElementFullscreen();
    renderPending(MOVIE_TITLE);

    const navigates = fireEvent.click(
      screen.getByRole("link", { name: "More info" }),
    );

    expect(request).not.toHaveBeenCalled();
    expect(navigates).toBe(true);
  });

  it("asks nothing from a movie's Play on a desktop", () => {
    // Asserts: requestFullscreen's call count (none).
    stubDevice("desktop");
    const { request } = stubElementFullscreen();
    renderPending(MOVIE_TITLE);

    fireEvent.click(screen.getByRole("link", { name: "Play" }));

    expect(request).not.toHaveBeenCalled();
  });
});
