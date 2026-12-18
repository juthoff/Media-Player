/**
 * Tests for `TitleDetail`, a movie's or a series' detail drawn as a modal
 * over the page (#1306, ADR 0036), rendered inside a `LibraryProvider` whose
 * listings answer at once.
 *
 * Scenarios and the attributes each one checks:
 * 1. While the title loads, the dialog shows the detail's skeleton: the
 *    `dialog` role's `aria-modal`, its accessible name (`Loading title`), the
 *    `.skeleton--detail` inside it, and the `status` inside it reading
 *    exactly `Loading…` once a frame has passed (see 32).
 * 2. Once loaded, the dialog is named by its title: the dialog found by the
 *    title as its name, and the element its `aria-labelledby` names — an
 *    `H2` whose `bdi[dir=auto]` holds the title.
 * 3. The title is fetched once, by its type, and the fetch is aborted on
 *    unmount: the number and arguments of `getMovie` / `getSeries` calls (id
 *    and an `AbortSignal`), the other operation's call count (zero), and the
 *    signal's `aborted` flag before and after unmount.
 * 4. Close and Escape close it: the `round-button` class of the button named
 *    `Close`, and the number of `onClose` calls after a click on it, after an
 *    Escape `keydown` on the document (one each), and after Enter and `a`
 *    (zero).
 * 5. Focus moves in on mount and back out on unmount: `document.activeElement`
 *    is the Close button after mount and the opener after unmount; unmounting
 *    after the opener was removed does not throw.
 * 6. The page beneath is marked: the `has-modal` class of
 *    `document.documentElement` while mounted and after unmount.
 * 7. A movie shows its backdrop, facts, genres and description: the `src` and
 *    `alt` of `img.detail__backdrop-image` (or, without a frame, no such
 *    image and one `.detail__backdrop-placeholder`); the dialog's text
 *    holding the year and the runtime (`1 h 44 min`); the text of each
 *    `listitem` (all four genres); the text of each `p.detail__paragraph`
 *    (blank lines dropped); and the number of `<b>` elements (zero).
 * 8. An unstarted movie offers Play: for no progress, completed progress and
 *    a zero position, the `href` and `button--primary` class of the link
 *    named `Play`, and the number of links named `Start over` (zero).
 * 9. A started movie offers Resume and Start over: the `href` and class of
 *    the link named `Resume from 31:20`, and of the link named `Start over`;
 *    and its position is set apart in the Resume link: the number of
 *    `span.detail__resume-at` in it (one), that span's text (`from 31:20`)
 *    and the link's whole text (`Resume from 31:20`).
 * 10. A series shows its counts: the dialog's text holding `3 seasons` and
 *     `33 episodes`, or `1 season` and `1 episode` without a plural `s`.
 * 11. The season picker lists every season: the `SELECT` labelled `Season`,
 *     each option's text (`Specials`, `Season 1`, and `Season 2: ` with the
 *     title between U+2068 and U+2069) and value (the season id); a titled
 *     specials season's option text.
 * 12. The season of the primary episode is selected first: the select's
 *     `value` with nothing in progress (`season-1`) and with an episode of
 *     season 2 in progress (`season-2`).
 * 13. The episode list shows the selected season and follows the picker: the
 *     `list` named `Episodes` and the number of its own `listitem`s before
 *     and after a `change` of the select.
 * 14. An episode shows its link, number, runtime, description and frame: the
 *     link whose name starts `E1` and includes the episode title, and its
 *     `href`; the item's text holding `E1` and `1 h 40 min`; the text of
 *     `p.detail__episode-description`; the `src` and `alt` of its `<img>`;
 *     and for a frameless episode no `<img>` and one
 *     `.detail__episode-placeholder`.
 * 15. An absolute-numbered episode shows that number too: the item's text
 *     holding `E3` and the text of its `.detail__absolute` (`#27`); no
 *     `.detail__absolute` in a season-relative season.
 * 16. Only the episode in progress has a progress bar, decorative, with the
 *     percentage in its link's name (#1323): the number of
 *     `.detail__episode-progress` bars in the dialog (one), that it sits in
 *     that episode's item, its `aria-hidden` (`true`) and `role` (absent),
 *     the number of `progressbar` roles in the dialog (zero), that item's
 *     link named `…, 50% watched`, and no other item's link name holding
 *     `watched`.
 * 17. A series resumes its episode in progress, or plays its first regular
 *     episode: the `href` of the link named `Resume S2:E2` and of `Start
 *     over`; or the `href` of the link named `Play S1:E1` and the number of
 *     `Start over` links (zero).
 * 18. A series with no episodes has nothing to play: the number of links
 *     whose name starts with `Play` or `Resume` (zero) and the text `No
 *     episodes yet.`.
 * 19. A title not in the library says so: the dialog's name (`Title not
 *     found`), the `p.notice__title` of the `.notice--info` inside it, and
 *     the Close button inside it.
 * 20. Any other failure offers Try again, which fetches again: the
 *     `p.notice__title` of the `.notice--error`, the `getMovie` call count
 *     after a click on Try again (two), and the dialog named by the title.
 * 21. An unpaired browser is told so with no retry: the `p.notice__title` of
 *     the `.notice--error` and the number of buttons named `Try again` (zero).
 * 22. A series with no seasons, or whose every season is empty, draws no
 *     Episodes section (#1326): the number of `heading`s and `list`s named
 *     `Episodes` and of elements labelled `Season` (zero each), while the
 *     hero still reads `No episodes yet.`.
 * 23. A click on the dimmed page closes, and a held Escape closes once: the
 *     number of `onClose` calls after a click on `.detail__scrim`, and after an
 *     Escape `keydown` with `repeat` set (zero) and one without (one).
 * 24. A season's description shows under the picker unless blank: the text of
 *     `p.detail__season-description` for season 2, and the number of them for
 *     a season whose description is only spaces.
 * 25. The watched bar is capped at the end and absent without a runtime: the
 *     number of `.detail__episode-progress` bars (one), the item holding it,
 *     its fill's `width` (`100%`) and that item's link named
 *     `…, 100% watched`; the other item's link name holding no `watched` —
 *     for one episode watched past its duration and one in progress with a
 *     duration of 0.
 * 26. Frames that fail to load give way to placeholders, and a backdrop that
 *     loads fades in: the `detail__backdrop-image--loaded` class after the
 *     backdrop's `load` event; the number of backdrop images and
 *     `.detail__backdrop-placeholder`s after its `error` event; the number of
 *     `<img>` and `.detail__episode-placeholder`s in an episode's item after
 *     its frame's `error` event.
 * 27. A movie's own `durationSeconds` wins over its `mediaInfo`'s: the dialog's
 *     text holding `1 h 30 min` and not `1 h 44 min`.
 * 28. A season with no episodes is not offered (#1326), so the picker never
 *     lands on an empty list: each option's value with an empty season 1
 *     between the specials and season 2 (`season-0`, `season-2`), the
 *     select's `value` (`season-2`) and the list's own item count (three);
 *     and with only the specials holding episodes, the single option's value
 *     and the select's `value` (`season-0`).
 * 29. Seasons and episodes follow their numbers, not the answer's order
 *     (`orderedSeasons`, #1340), and the season shown first is the first
 *     regular one, not the specials that sort before it: for seasons and
 *     episodes answered shuffled, each option's value (`season-0`,
 *     `season-1`, `season-2`), the select's `value` (`season-1`), and the
 *     text of each episode link's number before and after picking season 2
 *     (`E1`, `E2`; then `E1#25`, `E2#26`, `E3#27`).
 * 30. An episode's own `progress` (#1329) draws its watched bar when
 *     continue-watching does not list it, and a finished one draws it full:
 *     the number of `.detail__episode-progress` bars (two), the item holding
 *     each, each fill's `width` (`100%` for one finished at 95%, `50%`), and
 *     each item's link named `…, 100% watched` and `…, 50% watched`.
 * 31. A series whose last finished episode is season 1's last plays season
 *     2's first (#1329): the `href` of the link named `Play S2:E1`, the
 *     number of `Start over` links (zero), and the select's `value`
 *     (`season-2`).
 *
 * The persistent loading announcement (#1385, after `LibraryGate`'s #1321):
 * a status inserted with its text already in it is often not announced, so
 * the dialog keeps one live region mounted through every state and changes
 * only its text.
 * 32. While the title loads, the dialog's one status is drawn empty and its
 *     text arrives a frame later: the markup of the first render
 *     (`renderToStaticMarkup`, which runs no effects) holding an empty
 *     `p.visually-hidden[role=status]` and no `Loading…`; after a real render,
 *     the number of `status` roles in the dialog (one), its tag (`P`), its
 *     `visually-hidden` class, its `textContent` at once (empty), then the
 *     same node's `textContent` once a frame has passed (exactly `Loading…`).
 * 33. The status outlives loading: once it reads `Loading…` and the title
 *     answers, the dialog's `status` is the very node found while loading,
 *     its `textContent` is empty, and the dialog is named by the title.
 * 34. The status outlives a failure: once it reads `Loading…` and the title
 *     fails — not found (`404`, an info notice) or any other failure (`500`,
 *     an `alert`) — the dialog's `status` is the very node found while
 *     loading and its `textContent` is empty; the notice for the failure is
 *     drawn beside it (`.notice--info` or the `alert` role), not in it.
 *
 * A link that opens the player asks for full screen in the tap itself on a
 * phone or tablet (#57), with element full screen stood in by
 * `../testing/fullscreen`:
 * 35. On a touch device, a tap on a movie's Play, Resume or Start over, a
 *     series' Play, Resume or Start over, or an episode's link in the list
 *     asks once: per link, the number of calls to `requestFullscreen` (one),
 *     the element called on (`document.documentElement`) and whether the
 *     link still navigates (`fireEvent.click`'s return value, true).
 * 36. On a desktop none of them does: per link, the number of calls to
 *     `requestFullscreen` (none).
 *
 * The episode a series moved on to (#54, ADR 0041): continue-watching also
 * lists it, at position 0, which says nothing about how far it got. In 37 and
 * 38 the listing also holds S2:E3 at 20%, a bar only the listing draws, so
 * each check runs once the listing has arrived (`afterListing`):
 * 37. A never-played episode listed at 0 after the one before it was
 *     finished draws no watched bar: the number of `.detail__episode-progress`
 *     bars in its item (zero), its link's name holding no `watched`, and the
 *     finished episode's link named `…, 100% watched`.
 * 38. An episode listed at 0 keeps its own progress, finished or not: its
 *     fill's `width` and its link named `…, N% watched` — `100%` for one
 *     finished at 95%, `40%` for one stopped at 40%.
 * 39. A listed entry with a position still wins over the episode's own
 *     progress: its link named `…, 50% watched` once the listing arrives
 *     (its own is 40%) and its fill's `width` (`50%`).
 *
 * Out of scope: which episode is primary (`library/primaryEpisode.test.ts`),
 * the hash a link builds (`route.test.ts`), the clock and runtime text
 * (`ui/format.test.ts`), the page beneath being inert and how Close leaves
 * the route (`App.test.tsx`), when a link asks for full screen beyond its
 * route and the device (`../openInFullscreen.test.ts`), and the look
 * (checked by eye in Storybook).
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
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it, vi } from "vitest";

import { type ApiClient, ApiError } from "../api/client";
import { fakeClient } from "../api/fakeClient";
import { LibraryProvider } from "../library/LibraryProvider";
import { routeHash } from "../route";
import { fakeImageUrl } from "../testing/fixtures";
import { stubDevice, stubElementFullscreen } from "../testing/fullscreen";
import { TitleDetail } from "./TitleDetail";

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];

/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];

/** One season of a series, with its episodes. */
type Season = components["schemas"]["Season"];

/** An episode as a season lists it. */
type EpisodeSummary = components["schemas"]["EpisodeSummary"];

/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/** A viewer's position in a title, as a movie carries it. */
type Progress = components["schemas"]["Progress"];

/** U+2068 FIRST STRONG ISOLATE, written by code point so no tool re-encodes it. */
const FSI = String.fromCodePoint(0x2068);

/** U+2069 POP DIRECTIONAL ISOLATE, which closes {@link FSI}. */
const PDI = String.fromCodePoint(0x2069);

/** The movie `getMovie` answers: framed, four genres, a description of two paragraphs with markup. */
const MOVIE: Movie = {
  id: "m-42",
  libraryId: "lib-1",
  title: "Night and the City",
  year: 1950,
  imageId: "img-m-42",
  genres: ["Film noir", "Drama", "Thriller", "Crime"],
  description:
    "Harry Fabian runs from his debts.\n\n<b>London</b> closes in.\n",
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

/**
 * Builds the movie's progress.
 *
 * @param positionSeconds - Where the viewer stopped.
 * @param completed - Whether they finished it.
 * @returns The progress.
 */
function movieProgress(positionSeconds: number, completed: boolean): Progress {
  return {
    itemType: "movie",
    itemId: "m-42",
    positionSeconds,
    durationSeconds: 6240,
    completed,
    updatedAt: "2026-08-14T20:15:00Z",
  };
}

/**
 * Builds an episode of series `s-7`.
 *
 * @param fields - The episode's id, season, number and title, and any extras.
 * @returns The episode.
 */
function episode(
  fields: Pick<
    EpisodeSummary,
    "id" | "seasonNumber" | "episodeNumber" | "title"
  > &
    Partial<EpisodeSummary>,
): EpisodeSummary {
  return {
    seriesId: "s-7",
    seasonId: `season-${fields.seasonNumber}`,
    ...fields,
  };
}

/** The specials, listed first, untitled. */
const SPECIALS: Season = {
  id: "season-0",
  seriesId: "s-7",
  number: 0,
  numberingMode: "season-relative",
  episodeCount: 1,
  episodes: [
    episode({
      id: "e-01",
      seasonNumber: 0,
      episodeNumber: 1,
      title: "Morse at Christmas",
    }),
  ],
};

/** Season 1, untitled: a framed episode with runtime and description, and a bare one. */
const SEASON_1: Season = {
  id: "season-1",
  seriesId: "s-7",
  number: 1,
  numberingMode: "season-relative",
  episodeCount: 2,
  episodes: [
    episode({
      id: "e-11",
      seasonNumber: 1,
      episodeNumber: 1,
      title: "The Dead of Jericho",
      description: "Morse meets Anne Staveley.",
      durationSeconds: 6000,
      imageId: "img-e-11",
    }),
    episode({
      id: "e-12",
      seasonNumber: 1,
      episodeNumber: 2,
      title: "The Silent World of Nicholas Quinn",
    }),
  ],
};

/** Season 2, titled and numbered absolutely: three episodes. */
const SEASON_2: Season = {
  id: "season-2",
  seriesId: "s-7",
  number: 2,
  title: "The Return",
  numberingMode: "absolute",
  episodeCount: 3,
  episodes: [
    episode({
      id: "e-21",
      seasonNumber: 2,
      episodeNumber: 1,
      absoluteNumber: 25,
      title: "Last Seen Wearing",
    }),
    episode({
      id: "e-22",
      seasonNumber: 2,
      episodeNumber: 2,
      absoluteNumber: 26,
      title: "Last Bus to Woodstock",
      durationSeconds: 3000,
    }),
    episode({
      id: "e-23",
      seasonNumber: 2,
      episodeNumber: 3,
      absoluteNumber: 27,
      title: "Service of All the Dead",
    }),
  ],
};

/** The series `getSeries` answers: specials, then seasons 1 and 2. */
const SERIES: Series = {
  id: "s-7",
  libraryId: "lib-2",
  title: "Inspector Morse",
  year: 1987,
  seasonCount: 3,
  episodeCount: 33,
  imageId: "img-s-7",
  genres: ["Crime", "Drama"],
  description: "An Oxford detective solves murders.",
  seasons: [SPECIALS, SEASON_1, SEASON_2],
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** Episode e-22 (S2:E2) half watched, behind a movie in the list. */
const CONTINUE_E22: ContinueWatchingItem[] = [
  {
    itemType: "movie",
    itemId: "m-1",
    title: "The Third Man",
    positionSeconds: 100,
    durationSeconds: 6000,
    updatedAt: "2026-08-15T20:15:00Z",
  },
  {
    itemType: "episode",
    itemId: "e-22",
    title: "Last Bus to Woodstock",
    seriesTitle: "Inspector Morse",
    seasonNumber: 2,
    episodeNumber: 2,
    positionSeconds: 1500,
    durationSeconds: 3000,
    updatedAt: "2026-08-14T20:15:00Z",
  },
];

/**
 * Builds an episode's own progress, as `getSeries` carries it (#1329).
 *
 * @param itemId - The episode's id.
 * @param positionSeconds - Where the viewer stopped, of 3000 seconds.
 * @param completed - Whether they finished it.
 * @param updatedAt - When it was written.
 * @returns The progress.
 */
function episodeProgress(
  itemId: string,
  positionSeconds: number,
  completed: boolean,
  updatedAt: string,
): Progress {
  return {
    itemType: "episode",
    itemId,
    positionSeconds,
    durationSeconds: 3000,
    completed,
    updatedAt,
  };
}

/**
 * {@link SERIES} with `progress` set on the episodes the positions name.
 *
 * @param positions - The positions, each set on the episode its `itemId` names.
 * @returns The copy; `SERIES` is left alone.
 */
function seriesWithProgress(positions: Progress[]): Series {
  return {
    ...SERIES,
    seasons: SERIES.seasons.map((each) => ({
      ...each,
      episodes: each.episodes.map((ep) => {
        const found = positions.find((p) => p.itemId === ep.id);
        return found === undefined ? ep : { ...ep, progress: found };
      }),
    })),
  };
}

/**
 * Builds a continue-watching entry for an episode of series `s-7`, of 3000
 * seconds, as `listContinueWatching` lists it.
 *
 * @param itemId - The episode's id.
 * @param title - The episode's title.
 * @param positionSeconds - Where the viewer stopped; 0 for the episode a
 *   series moved on to (#54, ADR 0041).
 * @param updatedAt - When it was written.
 * @returns The entry.
 */
function listedEpisode(
  itemId: string,
  title: string,
  positionSeconds: number,
  updatedAt: string,
): ContinueWatchingItem {
  return {
    itemType: "episode",
    itemId,
    title,
    seriesTitle: "Inspector Morse",
    seriesId: "s-7",
    positionSeconds,
    durationSeconds: 3000,
    updatedAt,
  };
}

/**
 * S2:E3 sampled to 20%, older than every other position in the scenarios
 * that list it: only the listing draws its bar, so seeing it means the
 * listing has arrived and a check of another episode is not made too early.
 */
const SAMPLED_E23 = listedEpisode(
  "e-23",
  "Service of All the Dead",
  600,
  "2026-08-10T20:15:00Z",
);

/**
 * Waits until S2:E3's link reads `, 20% watched` — drawn from
 * {@link SAMPLED_E23} alone — so the continue-watching listing has arrived.
 *
 * @param dialog - The detail's dialog, showing season 2.
 * @returns The Episodes list's own items, in order.
 */
async function afterListing(dialog: HTMLElement): Promise<HTMLElement[]> {
  await waitFor(() =>
    expect(
      within(episodeItems(dialog)[2] as HTMLElement).getByRole("link", {
        name: /, 20% watched$/,
      }),
    ).toBeDefined(),
  );
  return episodeItems(dialog);
}

/**
 * The width of the watched bar's fill in an episode's item.
 *
 * @param item - The episode's list item.
 * @returns The fill's `style.width`, or undefined when it has no bar.
 */
function fillWidth(item: HTMLElement): string | undefined {
  return item.querySelector<HTMLElement>(".detail__episode-progress-fill")
    ?.style.width;
}

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
});

/**
 * Builds a client whose listings answer at once — no movies or series, and
 * `continueWatching` in progress — with the fake image URL and the detail
 * operations given.
 *
 * @param overrides - The detail operations this scenario answers.
 * @param continueWatching - What `listContinueWatching` answers.
 * @returns The client.
 */
function detailClient(
  overrides: Partial<ApiClient>,
  continueWatching: ContinueWatchingItem[] = [],
): ApiClient {
  return fakeClient({
    listMovies: () => Promise.resolve({ items: [], total: 0 }),
    listSeries: () => Promise.resolve({ items: [], total: 0 }),
    listContinueWatching: () =>
      Promise.resolve({
        items: continueWatching,
        total: continueWatching.length,
      }),
    imageUrl: fakeImageUrl,
    ...overrides,
  });
}

/**
 * Renders the detail inside a provider for `client`.
 *
 * @param client - The client the provider and the detail use.
 * @param type - Movie or series.
 * @param id - The title's id.
 * @param onClose - What Close calls; a no-op by default.
 * @returns The render result.
 */
function renderDetail(
  client: ApiClient,
  type: "movie" | "series",
  id: string,
  onClose: () => void = () => undefined,
): ReturnType<typeof render> {
  return render(
    <LibraryProvider client={client}>
      <TitleDetail type={type} id={id} onClose={onClose} />
    </LibraryProvider>,
  );
}

/**
 * Renders movie m-42 answering {@link MOVIE} with `changes` applied, and waits
 * for its dialog.
 *
 * @param changes - Fields of the movie to replace.
 * @returns The dialog named by the movie's title.
 */
async function renderMovie(changes: Partial<Movie> = {}): Promise<HTMLElement> {
  const getMovie = vi
    .fn<ApiClient["getMovie"]>()
    .mockResolvedValue({ ...MOVIE, ...changes });
  renderDetail(detailClient({ getMovie }), "movie", "m-42");
  return screen.findByRole("dialog", { name: "Night and the City" });
}

/**
 * Renders series s-7 answering `series`, with `continueWatching` in progress,
 * and waits for its dialog.
 *
 * @param series - What `getSeries` answers.
 * @param continueWatching - What `listContinueWatching` answers.
 * @returns The dialog named by the series' title.
 */
async function renderSeries(
  series: Series = SERIES,
  continueWatching: ContinueWatchingItem[] = [],
): Promise<HTMLElement> {
  const getSeries = vi.fn<ApiClient["getSeries"]>().mockResolvedValue(series);
  renderDetail(detailClient({ getSeries }, continueWatching), "series", "s-7");
  return screen.findByRole("dialog", { name: series.title });
}

/**
 * The season picker inside a dialog.
 *
 * @param dialog - The detail's dialog.
 * @returns The select labelled Season.
 */
function seasonSelect(dialog: HTMLElement): HTMLSelectElement {
  return within(dialog).getByLabelText<HTMLSelectElement>("Season");
}

/**
 * The episode list's own items, not those of any list nested inside them.
 *
 * @param dialog - The detail's dialog.
 * @returns The list named Episodes' direct list items, in order.
 */
function episodeItems(dialog: HTMLElement): HTMLElement[] {
  const list = within(dialog).getByRole("list", { name: "Episodes" });
  return within(list)
    .getAllByRole("listitem")
    .filter((item) => item.parentElement === list);
}

/**
 * A matcher for an accessible name that starts with `prefix` and includes
 * `title`.
 *
 * @param prefix - What the name must start with, such as `E1`.
 * @param title - What the name must include.
 * @returns The matcher.
 */
function startsWithAndIncludes(
  prefix: string,
  title: string,
): (name: string) => boolean {
  return (name) => name.startsWith(prefix) && name.includes(title);
}

/**
 * Builds a `getMovie` that answers only when the test says so.
 *
 * @returns The mock, and a function that settles the pending fetch with a
 *   movie or rejects it with an error.
 */
function deferredMovie(): {
  getMovie: ReturnType<typeof vi.fn<ApiClient["getMovie"]>>;
  answer: (result: Movie | Error) => void;
} {
  /** Settles the movie fetch currently pending. */
  let settle: (result: Movie | Error) => void = () => undefined;
  const getMovie = vi.fn<ApiClient["getMovie"]>(
    () =>
      new Promise<Movie>((resolve, reject) => {
        settle = (result) => {
          if (result instanceof Error) {
            reject(result);
          } else {
            resolve(result);
          }
        };
      }),
  );
  return {
    getMovie,
    answer: (result) => {
      settle(result);
    },
  };
}

/**
 * Settles the pending movie fetch inside `act` and lets the detail settle.
 *
 * @param answer - The deferred fetch's answer function.
 * @param result - What the fetch answers.
 */
async function settleWith(
  answer: (result: Movie | Error) => void,
  result: Movie | Error,
): Promise<void> {
  await act(async () => {
    answer(result);
    await Promise.resolve();
  });
}

/**
 * Renders movie m-42 with a fetch that has not answered, and waits until the
 * dialog's status reads `Loading…`.
 *
 * @returns The status node found while loading, and the fetch's answer
 *   function.
 */
async function renderLoadingMovie(): Promise<{
  status: HTMLElement;
  answer: (result: Movie | Error) => void;
}> {
  const { getMovie, answer } = deferredMovie();
  renderDetail(detailClient({ getMovie }), "movie", "m-42");
  const dialog = screen.getByRole("dialog", { name: "Loading title" });
  const status = within(dialog).getByRole("status");
  await waitFor(() => expect(status.textContent).toBe("Loading…"));
  return { status, answer };
}

/** A link of the detail that opens the player, found once the detail has loaded. */
interface PlayerLink {
  /** What the test calls the link. */
  link: string;
  /** Renders the detail and resolves to the link. */
  find: () => Promise<HTMLElement>;
}

/**
 * Every link of the detail that opens the player: a movie's Play, Resume and
 * Start over, a series' Play, Resume and Start over, and an episode's link
 * in the list (`EpisodeList`).
 */
const PLAYER_LINKS: PlayerLink[] = [
  {
    link: "a movie's Play",
    find: async () =>
      within(await renderMovie()).getByRole("link", { name: "Play" }),
  },
  {
    link: "a movie's Resume",
    find: async () =>
      within(
        await renderMovie({ progress: movieProgress(1880, false) }),
      ).getByRole("link", { name: "Resume from 31:20" }),
  },
  {
    link: "a movie's Start over",
    find: async () =>
      within(
        await renderMovie({ progress: movieProgress(1880, false) }),
      ).getByRole("link", { name: "Start over" }),
  },
  {
    link: "a series' Play",
    find: async () =>
      within(await renderSeries()).getByRole("link", { name: "Play S1:E1" }),
  },
  {
    link: "a series' Resume",
    find: async () =>
      within(await renderSeries(SERIES, CONTINUE_E22)).findByRole("link", {
        name: "Resume S2:E2",
      }),
  },
  {
    link: "a series' Start over",
    find: async () => {
      const dialog = await renderSeries(SERIES, CONTINUE_E22);
      await within(dialog).findByRole("link", { name: "Resume S2:E2" });
      return within(dialog).getByRole("link", { name: "Start over" });
    },
  },
  {
    link: "an episode's link",
    find: async () => {
      const item = episodeItems(await renderSeries())[0] as HTMLElement;
      return within(item).getByRole("link", {
        name: startsWithAndIncludes("E1", "The Dead of Jericho"),
      });
    },
  },
];

describe("TitleDetail", () => {
  describe("the dialog", () => {
    it("shows the detail's skeleton and a Loading… status in a modal dialog named Loading title", async () => {
      // Asserts: dialog named Loading title; aria-modal; .skeleton--detail inside; status text inside once a frame has passed.
      const getMovie = vi
        .fn<ApiClient["getMovie"]>()
        .mockReturnValue(new Promise<never>(() => undefined));

      renderDetail(detailClient({ getMovie }), "movie", "m-42");

      const dialog = screen.getByRole("dialog", { name: "Loading title" });
      expect(dialog.getAttribute("aria-modal")).toBe("true");
      expect(dialog.querySelectorAll(".skeleton--detail").length).toBe(1);
      // The text arrives a frame after the region (scenario 32), so wait for it.
      await waitFor(() =>
        expect(within(dialog).getByRole("status").textContent).toBe("Loading…"),
      );
    });

    it("is named by its h2, which isolates the title, once loaded", async () => {
      // Asserts: dialog named by the title; aria-modal; the aria-labelledby target's tag and its bdi[dir=auto] text.
      const dialog = await renderMovie();

      expect(dialog.getAttribute("aria-modal")).toBe("true");
      const labelId = dialog.getAttribute("aria-labelledby") ?? "";
      const heading = document.getElementById(labelId);
      expect(heading?.tagName).toBe("H2");
      expect(heading?.querySelector("bdi[dir=auto]")?.textContent).toBe(
        "Night and the City",
      );
    });

    it("fetches a movie once with an abort signal, and aborts on unmount", () => {
      // Asserts: getMovie call count and arguments; getSeries call count; signal.aborted before and after unmount.
      const getMovie = vi
        .fn<ApiClient["getMovie"]>()
        .mockReturnValue(new Promise<never>(() => undefined));
      const getSeries = vi.fn<ApiClient["getSeries"]>();
      const { unmount } = renderDetail(
        detailClient({ getMovie, getSeries }),
        "movie",
        "m-42",
      );

      expect(getMovie).toHaveBeenCalledTimes(1);
      expect(getMovie.mock.calls[0]?.[0]).toBe("m-42");
      const signal = getMovie.mock.calls[0]?.[1];
      expect(signal).toBeInstanceOf(AbortSignal);
      expect(signal?.aborted).toBe(false);
      expect(getSeries).not.toHaveBeenCalled();

      unmount();

      expect(signal?.aborted).toBe(true);
    });

    it("fetches a series once with an abort signal, and aborts on unmount", () => {
      // Asserts: getSeries call count and arguments; getMovie call count; signal.aborted before and after unmount.
      const getSeries = vi
        .fn<ApiClient["getSeries"]>()
        .mockReturnValue(new Promise<never>(() => undefined));
      const getMovie = vi.fn<ApiClient["getMovie"]>();
      const { unmount } = renderDetail(
        detailClient({ getMovie, getSeries }),
        "series",
        "s-7",
      );

      expect(getSeries).toHaveBeenCalledTimes(1);
      expect(getSeries.mock.calls[0]?.[0]).toBe("s-7");
      const signal = getSeries.mock.calls[0]?.[1];
      expect(signal).toBeInstanceOf(AbortSignal);
      expect(signal?.aborted).toBe(false);
      expect(getMovie).not.toHaveBeenCalled();

      unmount();

      expect(signal?.aborted).toBe(true);
    });

    it("calls onClose once from its round Close button", async () => {
      // Asserts: the Close button's round-button class; onClose call count after a click.
      const onClose = vi.fn<() => void>();
      const getMovie = vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE);
      renderDetail(detailClient({ getMovie }), "movie", "m-42", onClose);
      const dialog = await screen.findByRole("dialog", {
        name: "Night and the City",
      });
      const close = within(dialog).getByRole("button", { name: "Close" });
      expect(close.classList.contains("round-button")).toBe(true);

      fireEvent.click(close);

      expect(onClose).toHaveBeenCalledTimes(1);
    });

    it("calls onClose once on Escape, and not on other keys", () => {
      // Asserts: onClose call count after Enter and a (zero), then after Escape (one).
      const onClose = vi.fn<() => void>();
      const getMovie = vi
        .fn<ApiClient["getMovie"]>()
        .mockReturnValue(new Promise<never>(() => undefined));
      renderDetail(detailClient({ getMovie }), "movie", "m-42", onClose);

      fireEvent.keyDown(document, { key: "Enter" });
      fireEvent.keyDown(document, { key: "a" });
      expect(onClose).not.toHaveBeenCalled();

      fireEvent.keyDown(document, { key: "Escape" });
      expect(onClose).toHaveBeenCalledTimes(1);
    });

    it("moves focus to Close on mount and back to the opener on unmount", () => {
      // Asserts: document.activeElement after mount (Close) and after unmount (the opener).
      render(<a href="#x">opener</a>);
      const opener = screen.getByRole("link", { name: "opener" });
      opener.focus();
      const getMovie = vi
        .fn<ApiClient["getMovie"]>()
        .mockReturnValue(new Promise<never>(() => undefined));

      const detail = renderDetail(detailClient({ getMovie }), "movie", "m-42");

      expect(document.activeElement).toBe(
        within(screen.getByRole("dialog")).getByRole("button", {
          name: "Close",
        }),
      );

      detail.unmount();

      expect(document.activeElement).toBe(opener);
    });

    it("unmounts without throwing when the opener has been removed", () => {
      // Asserts: unmount does not throw.
      const page = render(<a href="#x">opener</a>);
      screen.getByRole("link", { name: "opener" }).focus();
      const getMovie = vi
        .fn<ApiClient["getMovie"]>()
        .mockReturnValue(new Promise<never>(() => undefined));
      const detail = renderDetail(detailClient({ getMovie }), "movie", "m-42");
      page.unmount();

      expect(() => detail.unmount()).not.toThrow();
    });

    it("marks the document has-modal while mounted", () => {
      // Asserts: document.documentElement's has-modal class while mounted and after unmount.
      const getMovie = vi
        .fn<ApiClient["getMovie"]>()
        .mockReturnValue(new Promise<never>(() => undefined));
      const { unmount } = renderDetail(
        detailClient({ getMovie }),
        "movie",
        "m-42",
      );

      expect(document.documentElement.classList.contains("has-modal")).toBe(
        true,
      );

      unmount();

      expect(document.documentElement.classList.contains("has-modal")).toBe(
        false,
      );
    });
  });

  describe("a movie", () => {
    it("shows its frame as a decorative backdrop", async () => {
      // Asserts: src and alt of img.detail__backdrop-image; count of .detail__backdrop-placeholder.
      const dialog = await renderMovie();

      const image = dialog.querySelector("img.detail__backdrop-image");
      expect(image?.getAttribute("src")).toBe("/img/img-m-42");
      expect(image?.getAttribute("alt")).toBe("");
      expect(
        dialog.querySelectorAll(".detail__backdrop-placeholder").length,
      ).toBe(0);
    });

    it("shows a placeholder backdrop without a frame", async () => {
      // Asserts: count of img.detail__backdrop-image and of .detail__backdrop-placeholder.
      const frameless: Movie = { ...MOVIE };
      delete frameless.imageId;
      const getMovie = vi
        .fn<ApiClient["getMovie"]>()
        .mockResolvedValue(frameless);
      renderDetail(detailClient({ getMovie }), "movie", "m-42");

      const dialog = await screen.findByRole("dialog", {
        name: "Night and the City",
      });

      expect(dialog.querySelectorAll("img.detail__backdrop-image").length).toBe(
        0,
      );
      expect(
        dialog.querySelectorAll(".detail__backdrop-placeholder").length,
      ).toBe(1);
    });

    it("shows its year, runtime and every genre", async () => {
      // Asserts: the dialog's text holds the year and runtime; the listitems' texts include all four genres.
      const dialog = await renderMovie();

      expect(dialog.textContent).toContain("1950");
      expect(dialog.textContent).toContain("1 h 44 min");
      const items = within(dialog)
        .getAllByRole("listitem")
        .map((item) => item.textContent);
      expect(items).toEqual(
        expect.arrayContaining(["Film noir", "Drama", "Thriller", "Crime"]),
      );
    });

    it("shows each line of its description as a paragraph of text, dropping blank lines", async () => {
      // Asserts: the text of each p.detail__paragraph; the count of b elements.
      const dialog = await renderMovie();

      expect(
        Array.from(dialog.querySelectorAll("p.detail__paragraph")).map(
          (paragraph) => paragraph.textContent,
        ),
      ).toEqual([
        "Harry Fabian runs from his debts.",
        "<b>London</b> closes in.",
      ]);
      expect(dialog.querySelectorAll("b").length).toBe(0);
    });

    it.each<{ label: string; changes: Partial<Movie> }>([
      { label: "no progress", changes: {} },
      {
        label: "completed progress",
        changes: { progress: movieProgress(6000, true) },
      },
      {
        label: "a zero position",
        changes: { progress: movieProgress(0, false) },
      },
    ])("offers Play and no Start over with $label", async ({ changes }) => {
      // Asserts: href and button--primary class of the Play link; count of Start over links.
      const dialog = await renderMovie(changes);

      const play = within(dialog).getByRole("link", { name: "Play" });
      expect(play.getAttribute("href")).toBe(
        routeHash({ page: "play", item: { type: "movie", id: "m-42" } }),
      );
      expect(play.classList.contains("button--primary")).toBe(true);
      expect(
        within(dialog).queryAllByRole("link", { name: "Start over" }).length,
      ).toBe(0);
    });

    it("offers Resume from 31:20 and Start over once started", async () => {
      // Asserts: href and class of the Resume link and of the Start over link; count of links named Play.
      const dialog = await renderMovie({
        progress: movieProgress(1880, false),
      });

      const resume = within(dialog).getByRole("link", {
        name: "Resume from 31:20",
      });
      expect(resume.getAttribute("href")).toBe(
        "#/play/movie/m-42?start=resume",
      );
      expect(resume.classList.contains("button--primary")).toBe(true);
      const startOver = within(dialog).getByRole("link", {
        name: "Start over",
      });
      expect(startOver.getAttribute("href")).toBe(
        "#/play/movie/m-42?start=begin",
      );
      expect(startOver.classList.contains("button--secondary")).toBe(true);
      expect(
        within(dialog).queryAllByRole("link", { name: "Play" }).length,
      ).toBe(0);
    });

    it("sets the position apart in the Resume link, as from 31:20", async () => {
      // Asserts: the count of span.detail__resume-at in the Resume link, its text, and the link's whole text.
      const dialog = await renderMovie({
        progress: movieProgress(1880, false),
      });

      const resume = within(dialog).getByRole("link", {
        name: "Resume from 31:20",
      });
      const spans = resume.querySelectorAll("span.detail__resume-at");
      expect(spans.length).toBe(1);
      expect(spans[0]?.textContent).toBe("from 31:20");
      expect(resume.textContent).toBe("Resume from 31:20");
    });
  });

  describe("a series", () => {
    it("shows its season and episode counts", async () => {
      // Asserts: the dialog's text holds 3 seasons and 33 episodes.
      const dialog = await renderSeries();

      expect(dialog.textContent).toContain("3 seasons");
      expect(dialog.textContent).toContain("33 episodes");
    });

    it("writes one season and one episode in the singular", async () => {
      // Asserts: the dialog's text holds 1 season and 1 episode, and neither plural.
      const dialog = await renderSeries({
        ...SERIES,
        seasonCount: 1,
        episodeCount: 1,
        seasons: [SEASON_1],
      });

      expect(dialog.textContent).toContain("1 season");
      expect(dialog.textContent).toContain("1 episode");
      expect(dialog.textContent).not.toContain("1 seasons");
      expect(dialog.textContent).not.toContain("1 episodes");
    });

    it("lists every season in a select labelled Season, its title isolated", async () => {
      // Asserts: the labelled element's tag; each option's text and value.
      const dialog = await renderSeries();

      const select = seasonSelect(dialog);
      expect(select.tagName).toBe("SELECT");
      expect(Array.from(select.options).map((option) => option.text)).toEqual([
        "Specials",
        "Season 1",
        `Season 2: ${FSI}The Return${PDI}`,
      ]);
      expect(Array.from(select.options).map((option) => option.value)).toEqual([
        "season-0",
        "season-1",
        "season-2",
      ]);
    });

    it("names a titled specials season Specials with its title isolated", async () => {
      // Asserts: the first option's text.
      const dialog = await renderSeries({
        ...SERIES,
        seasons: [{ ...SPECIALS, title: "Christmas" }, SEASON_1],
      });

      expect(seasonSelect(dialog).options[0]?.text).toBe(
        `Specials: ${FSI}Christmas${PDI}`,
      );
    });

    it("selects the first regular season when nothing is in progress", async () => {
      // Asserts: the select's value.
      const dialog = await renderSeries();

      expect(seasonSelect(dialog).value).toBe("season-1");
    });

    it("selects the season of the episode in progress", async () => {
      // Asserts: the select's value.
      const dialog = await renderSeries(SERIES, CONTINUE_E22);

      await waitFor(() => expect(seasonSelect(dialog).value).toBe("season-2"));
    });

    it("lists the selected season's episodes and follows the picker", async () => {
      // Asserts: the count of the Episodes list's own items before and after each change of the select.
      const dialog = await renderSeries();
      expect(episodeItems(dialog).length).toBe(2);

      fireEvent.change(seasonSelect(dialog), { target: { value: "season-2" } });
      expect(episodeItems(dialog).length).toBe(3);

      fireEvent.change(seasonSelect(dialog), { target: { value: "season-0" } });
      expect(episodeItems(dialog).length).toBe(1);
    });

    it("shows an episode's link, number, runtime, description and frame", async () => {
      // Asserts: the E1 link's href; the item's text; p.detail__episode-description text; img src and alt.
      const dialog = await renderSeries();
      const item = episodeItems(dialog)[0] as HTMLElement;

      const link = within(item).getByRole("link", {
        name: startsWithAndIncludes("E1", "The Dead of Jericho"),
      });
      expect(link.getAttribute("href")).toBe(
        routeHash({ page: "play", item: { type: "episode", id: "e-11" } }),
      );
      expect(item.textContent).toContain("E1");
      expect(item.textContent).toContain("1 h 40 min");
      expect(
        item.querySelector("p.detail__episode-description")?.textContent,
      ).toBe("Morse meets Anne Staveley.");
      const image = item.querySelector("img");
      expect(image?.getAttribute("src")).toBe("/img/img-e-11");
      expect(image?.getAttribute("alt")).toBe("");
    });

    it("shows a placeholder for an episode without a frame", async () => {
      // Asserts: the E2 link's href; img count and .detail__episode-placeholder count in its item.
      const dialog = await renderSeries();
      const item = episodeItems(dialog)[1] as HTMLElement;

      expect(
        within(item)
          .getByRole("link", {
            name: startsWithAndIncludes(
              "E2",
              "The Silent World of Nicholas Quinn",
            ),
          })
          .getAttribute("href"),
      ).toBe(
        routeHash({ page: "play", item: { type: "episode", id: "e-12" } }),
      );
      expect(item.querySelectorAll("img").length).toBe(0);
      expect(item.querySelectorAll(".detail__episode-placeholder").length).toBe(
        1,
      );
    });

    it("shows an absolute number beside the season-relative one", async () => {
      // Asserts: count of .detail__absolute in season 1; in season 2 the E3 item's text and its .detail__absolute text.
      const dialog = await renderSeries();
      expect(dialog.querySelectorAll(".detail__absolute").length).toBe(0);

      fireEvent.change(seasonSelect(dialog), { target: { value: "season-2" } });

      const item = episodeItems(dialog)[2] as HTMLElement;
      expect(item.textContent).toContain("E3");
      expect(item.querySelector(".detail__absolute")?.textContent).toBe("#27");
    });

    it("shows a decorative bar and 50% watched in the link's name only on the episode in progress", async () => {
      // Asserts: progress bar count in the dialog; the bar's item, aria-hidden and role; progressbar role count; each item's link name.
      const dialog = await renderSeries(SERIES, CONTINUE_E22);
      await waitFor(() => expect(seasonSelect(dialog).value).toBe("season-2"));

      const bars = await waitFor(() => {
        const found = dialog.querySelectorAll(".detail__episode-progress");
        expect(found.length).toBe(1);
        return found;
      });
      const bar = bars[0] as HTMLElement;
      const items = episodeItems(dialog);
      expect(items[1]?.contains(bar)).toBe(true);
      expect(bar.getAttribute("aria-hidden")).toBe("true");
      expect(bar.hasAttribute("role")).toBe(false);
      expect(within(dialog).queryAllByRole("progressbar").length).toBe(0);
      expect(
        within(items[1] as HTMLElement).getByRole("link", {
          name: /, 50% watched$/,
        }),
      ).toBeDefined();
      for (const item of [items[0], ...items.slice(2)]) {
        expect(
          within(item as HTMLElement).queryAllByRole("link", {
            name: /watched/,
          }).length,
        ).toBe(0);
      }
    });

    it("resumes the episode in progress, with Start over", async () => {
      // Asserts: href of the Resume S2:E2 link and of the Start over link.
      const dialog = await renderSeries(SERIES, CONTINUE_E22);

      const resume = await within(dialog).findByRole("link", {
        name: "Resume S2:E2",
      });
      expect(resume.getAttribute("href")).toBe(
        "#/play/episode/e-22?start=resume",
      );
      expect(
        within(dialog)
          .getByRole("link", { name: "Start over" })
          .getAttribute("href"),
      ).toBe("#/play/episode/e-22?start=begin");
    });

    it("plays the first regular episode when nothing is in progress, with no Start over", async () => {
      // Asserts: href of the Play S1:E1 link; count of Start over links.
      const dialog = await renderSeries();

      expect(
        within(dialog)
          .getByRole("link", { name: "Play S1:E1" })
          .getAttribute("href"),
      ).toBe(
        routeHash({ page: "play", item: { type: "episode", id: "e-11" } }),
      );
      expect(
        within(dialog).queryAllByRole("link", { name: "Start over" }).length,
      ).toBe(0);
    });

    it.each<{ label: string; seasons: Season[] }>([
      { label: "no seasons", seasons: [] },
      {
        label: "only empty seasons",
        seasons: [{ ...SEASON_1, episodeCount: 0, episodes: [] }],
      },
    ])("offers nothing to play with $label", async ({ seasons }) => {
      // Asserts: count of links named Play… or Resume…; the No episodes yet. text.
      const dialog = await renderSeries({
        ...SERIES,
        seasonCount: seasons.length,
        episodeCount: 0,
        seasons,
      });

      expect(
        within(dialog).queryAllByRole("link", { name: /^(Play|Resume)/ })
          .length,
      ).toBe(0);
      expect(within(dialog).getByText("No episodes yet.").textContent).toBe(
        "No episodes yet.",
      );
    });
  });

  describe("failures", () => {
    it("says a title not in the library is not there, in a dialog named Title not found", async () => {
      // Asserts: the dialog's name; the .notice--info title text; the Close button inside the dialog.
      const getMovie = vi
        .fn<ApiClient["getMovie"]>()
        .mockRejectedValue(new ApiError(404, "not_found"));
      renderDetail(detailClient({ getMovie }), "movie", "m-42");

      const dialog = await screen.findByRole("dialog", {
        name: "Title not found",
      });

      expect(
        dialog.querySelector(".notice--info p.notice__title")?.textContent,
      ).toBe("This title is not in the library.");
      expect(
        within(dialog).getByRole("button", { name: "Close" }),
      ).not.toBeNull();
    });

    it("offers Try again after any other failure, and fetches again", async () => {
      // Asserts: the .notice--error title text; getMovie call count after Try again; the dialog named by the title.
      const getMovie = vi
        .fn<ApiClient["getMovie"]>()
        .mockRejectedValueOnce(new ApiError(500, "internal_error"))
        .mockResolvedValue(MOVIE);
      renderDetail(detailClient({ getMovie }), "movie", "m-42");

      const button = await screen.findByRole("button", { name: "Try again" });
      const dialog = screen.getByRole("dialog");
      expect(
        dialog.querySelector(".notice--error p.notice__title")?.textContent,
      ).toBe("The title could not be loaded.");
      expect(dialog.contains(button)).toBe(true);

      fireEvent.click(button);

      await waitFor(() => expect(getMovie).toHaveBeenCalledTimes(2));
      expect(
        await screen.findByRole("dialog", { name: "Night and the City" }),
      ).not.toBeNull();
    });

    it("tells an unpaired browser so, with no Try again", async () => {
      // Asserts: the .notice--error title text; count of Try again buttons.
      const getMovie = vi
        .fn<ApiClient["getMovie"]>()
        .mockRejectedValue(new ApiError(401, "unauthorized"));
      renderDetail(detailClient({ getMovie }), "movie", "m-42");

      await waitFor(() =>
        expect(
          screen
            .getByRole("dialog")
            .querySelector(".notice--error p.notice__title")?.textContent,
        ).toBe("This browser is not paired with the server yet."),
      );
      expect(
        screen.queryAllByRole("button", { name: "Try again" }).length,
      ).toBe(0);
    });
  });

  describe("edge paths", () => {
    it.each<{ label: string; seasons: Season[] }>([
      { label: "no seasons", seasons: [] },
      {
        label: "only empty seasons",
        seasons: [
          { ...SPECIALS, episodeCount: 0, episodes: [] },
          { ...SEASON_1, episodeCount: 0, episodes: [] },
        ],
      },
    ])(
      "draws no Episodes section for a series with $label",
      async ({ seasons }) => {
        // Asserts: the counts of headings and lists named Episodes and of elements labelled Season; the No episodes yet. text.
        const dialog = await renderSeries({
          ...SERIES,
          seasonCount: seasons.length,
          episodeCount: 0,
          seasons,
        });

        expect(
          within(dialog).queryAllByRole("heading", { name: "Episodes" }).length,
        ).toBe(0);
        expect(
          within(dialog).queryAllByRole("list", { name: "Episodes" }).length,
        ).toBe(0);
        expect(within(dialog).queryAllByLabelText("Season").length).toBe(0);
        expect(within(dialog).getByText("No episodes yet.").textContent).toBe(
          "No episodes yet.",
        );
      },
    );

    it("closes on a click on the dimmed page, and once for a held Escape", async () => {
      // Asserts: onClose call count after a scrim click, a repeated Escape and a fresh Escape.
      const onClose = vi.fn<() => void>();
      const getMovie = vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE);
      const { container } = renderDetail(
        detailClient({ getMovie }),
        "movie",
        "m-42",
        onClose,
      );
      await screen.findByRole("dialog", { name: "Night and the City" });

      fireEvent.click(container.querySelector(".detail__scrim") as Element);
      expect(onClose).toHaveBeenCalledTimes(1);

      fireEvent.keyDown(document, { key: "Escape", repeat: true });
      expect(onClose).toHaveBeenCalledTimes(1);

      fireEvent.keyDown(document, { key: "Escape" });
      expect(onClose).toHaveBeenCalledTimes(2);
    });

    it("shows a season's description unless it is blank", async () => {
      // Asserts: p.detail__season-description text for season 2; its count for a blank season 1.
      const dialog = await renderSeries({
        ...SERIES,
        seasons: [
          SPECIALS,
          { ...SEASON_1, description: "   " },
          { ...SEASON_2, description: "Morse returns to Oxford." },
        ],
      });
      expect(
        dialog.querySelectorAll("p.detail__season-description").length,
      ).toBe(0);

      fireEvent.change(seasonSelect(dialog), { target: { value: "season-2" } });

      expect(
        dialog.querySelector("p.detail__season-description")?.textContent,
      ).toBe("Morse returns to Oxford.");
    });

    it("caps the Watched bar at the end and draws none without a runtime", async () => {
      // Asserts: progress bar count; the item holding it; the fill's width; the two items' link names.
      const inProgress: ContinueWatchingItem[] = [
        {
          itemType: "episode",
          itemId: "e-11",
          title: "The Dead of Jericho",
          positionSeconds: 7000,
          durationSeconds: 6000,
          updatedAt: "2026-08-15T20:15:00Z",
        },
        {
          itemType: "episode",
          itemId: "e-12",
          title: "The Silent World of Nicholas Quinn",
          positionSeconds: 30,
          durationSeconds: 0,
          updatedAt: "2026-08-14T20:15:00Z",
        },
      ];
      const dialog = await renderSeries(SERIES, inProgress);

      const bars = await waitFor(() => {
        const found = dialog.querySelectorAll(".detail__episode-progress");
        expect(found.length).toBe(1);
        return found;
      });
      const bar = bars[0] as HTMLElement;
      const items = episodeItems(dialog);
      expect(items[0]?.contains(bar)).toBe(true);
      expect(
        bar.querySelector<HTMLElement>(".detail__episode-progress-fill")?.style
          .width,
      ).toBe("100%");
      expect(
        within(items[0] as HTMLElement).getByRole("link", {
          name: /, 100% watched$/,
        }),
      ).toBeDefined();
      expect(
        within(items[1] as HTMLElement).queryAllByRole("link", {
          name: /watched/,
        }).length,
      ).toBe(0);
    });

    it("fades in a loaded backdrop and swaps failed frames for placeholders", async () => {
      // Asserts: the backdrop's loaded class after load; backdrop img and placeholder counts after error; an episode item's img and placeholder counts after error.
      const dialog = await renderSeries();
      const backdrop = dialog.querySelector(
        "img.detail__backdrop-image",
      ) as HTMLImageElement;

      fireEvent.load(backdrop);
      expect(
        dialog
          .querySelector("img.detail__backdrop-image")
          ?.classList.contains("detail__backdrop-image--loaded"),
      ).toBe(true);

      fireEvent.error(backdrop);
      expect(dialog.querySelectorAll("img.detail__backdrop-image").length).toBe(
        0,
      );
      expect(
        dialog.querySelectorAll(".detail__backdrop-placeholder").length,
      ).toBe(1);

      const item = episodeItems(dialog)[0] as HTMLElement;
      fireEvent.error(item.querySelector("img") as HTMLImageElement);
      expect(item.querySelectorAll("img").length).toBe(0);
      expect(item.querySelectorAll(".detail__episode-placeholder").length).toBe(
        1,
      );
    });

    it("prefers a movie's own runtime to its file's", async () => {
      // Asserts: the dialog's text holds 1 h 30 min and not 1 h 44 min.
      const dialog = await renderMovie({ durationSeconds: 5400 });

      expect(dialog.textContent).toContain("1 h 30 min");
      expect(dialog.textContent).not.toContain("1 h 44 min");
    });

    it("leaves a season with no episodes out of the picker", async () => {
      // Asserts: each option's value; the select's value; the Episodes list's own item count.
      const dialog = await renderSeries({
        ...SERIES,
        seasons: [
          SPECIALS,
          { ...SEASON_1, episodeCount: 0, episodes: [] },
          SEASON_2,
        ],
      });

      const select = seasonSelect(dialog);
      expect(Array.from(select.options).map((option) => option.value)).toEqual([
        "season-0",
        "season-2",
      ]);
      expect(select.value).toBe("season-2");
      expect(episodeItems(dialog).length).toBe(3);
    });

    it("opens on the specials when they are the only season with episodes", async () => {
      // Asserts: each option's value; the select's value.
      const dialog = await renderSeries({
        ...SERIES,
        seasons: [{ ...SEASON_1, episodeCount: 0, episodes: [] }, SPECIALS],
      });

      const select = seasonSelect(dialog);
      expect(Array.from(select.options).map((option) => option.value)).toEqual([
        "season-0",
      ]);
      expect(select.value).toBe("season-0");
    });

    it("orders seasons and episodes by number and opens on the first regular season", async () => {
      // Asserts: each option's value; the select's value; each episode's number text before and after picking season 2.
      const dialog = await renderSeries({
        ...SERIES,
        seasons: [
          { ...SEASON_2, episodes: [...SEASON_2.episodes].reverse() },
          SPECIALS,
          { ...SEASON_1, episodes: [...SEASON_1.episodes].reverse() },
        ],
      });

      /**
       * The number shown on each of the list's episodes, in order.
       *
       * @returns Each item's `.detail__episode-number` text.
       */
      const numbers = (): (string | null | undefined)[] =>
        episodeItems(dialog).map(
          (item) => item.querySelector(".detail__episode-number")?.textContent,
        );
      const select = seasonSelect(dialog);
      expect(Array.from(select.options).map((option) => option.value)).toEqual([
        "season-0",
        "season-1",
        "season-2",
      ]);
      expect(select.value).toBe("season-1");
      expect(numbers()).toEqual(["E1", "E2"]);

      fireEvent.change(select, { target: { value: "season-2" } });

      expect(numbers()).toEqual(["E1#25", "E2#26", "E3#27"]);
    });

    it("draws the watched bar from an episode's own progress, full for a finished one", async () => {
      // Asserts: progress bar count; each bar's item and fill width; each item's link name.
      const dialog = await renderSeries(
        seriesWithProgress([
          // 95% of the way, but finished: the bar is full, not 95%.
          episodeProgress("e-11", 2850, true, "2026-08-14T20:15:00Z"),
          episodeProgress("e-12", 1500, false, "2026-08-13T20:15:00Z"),
        ]),
      );
      await waitFor(() => expect(seasonSelect(dialog).value).toBe("season-1"));

      const items = episodeItems(dialog);
      const bars = dialog.querySelectorAll(".detail__episode-progress");
      expect(bars.length).toBe(2);
      expect(items[0]?.contains(bars[0] as HTMLElement)).toBe(true);
      expect(items[1]?.contains(bars[1] as HTMLElement)).toBe(true);
      const widths = Array.from(bars).map(
        (bar) =>
          bar.querySelector<HTMLElement>(".detail__episode-progress-fill")
            ?.style.width,
      );
      expect(widths).toEqual(["100%", "50%"]);
      expect(
        within(items[0] as HTMLElement).getByRole("link", {
          name: /, 100% watched$/,
        }),
      ).toBeDefined();
      expect(
        within(items[1] as HTMLElement).getByRole("link", {
          name: /, 50% watched$/,
        }),
      ).toBeDefined();
    });

    it("plays the episode after the last one finished", async () => {
      // Asserts: href of the Play S2:E1 link; count of Start over links; the select's value.
      const dialog = await renderSeries(
        seriesWithProgress([
          episodeProgress("e-11", 2990, true, "2026-08-13T20:15:00Z"),
          episodeProgress("e-12", 2990, true, "2026-08-14T20:15:00Z"),
        ]),
      );

      expect(
        within(dialog)
          .getByRole("link", { name: "Play S2:E1" })
          .getAttribute("href"),
      ).toBe(
        routeHash({ page: "play", item: { type: "episode", id: "e-21" } }),
      );
      expect(
        within(dialog).queryAllByRole("link", { name: "Start over" }).length,
      ).toBe(0);
      expect(seasonSelect(dialog).value).toBe("season-2");
    });
  });

  describe("the loading announcement", () => {
    it("draws the dialog's status empty first, so its text arrives as a change", () => {
      // Asserts: the first render's markup holds an empty hidden status and no Loading… text.
      const { getMovie } = deferredMovie();

      const markup = renderToStaticMarkup(
        <LibraryProvider client={detailClient({ getMovie })}>
          <TitleDetail type="movie" id="m-42" onClose={() => undefined} />
        </LibraryProvider>,
      );

      expect(markup).toContain('<p class="visually-hidden" role="status"></p>');
      expect(markup).not.toContain("Loading…");
    });

    it("announces loading through one hidden status, empty at once and Loading… a frame later", async () => {
      // Asserts: status count in the dialog; its tag and class; its text at once, then after a frame; the same node afterwards.
      const { getMovie } = deferredMovie();
      renderDetail(detailClient({ getMovie }), "movie", "m-42");

      const dialog = screen.getByRole("dialog", { name: "Loading title" });
      const statuses = within(dialog).getAllByRole("status");
      expect(statuses.length).toBe(1);
      const status = statuses[0] as HTMLElement;
      expect(status.tagName).toBe("P");
      expect(status.classList.contains("visually-hidden")).toBe(true);
      expect(status.textContent).toBe("");
      await waitFor(() => expect(status.textContent).toBe("Loading…"));
      expect(within(dialog).getByRole("status")).toBe(status);
    });

    it("keeps the very same status, emptied, once the title arrives", async () => {
      // Asserts: the status node's identity; its text; the dialog named by the title.
      const { status, answer } = await renderLoadingMovie();

      await settleWith(answer, MOVIE);

      const dialog = await screen.findByRole("dialog", {
        name: "Night and the City",
      });
      expect(within(dialog).getByRole("status")).toBe(status);
      expect(status.textContent).toBe("");
    });

    it("keeps the very same status, emptied, beside a not-found notice", async () => {
      // Asserts: the status node's identity; its text; the .notice--info beside it, not inside it.
      const { status, answer } = await renderLoadingMovie();

      await settleWith(answer, new ApiError(404, "not_found"));

      const dialog = await screen.findByRole("dialog", {
        name: "Title not found",
      });
      expect(within(dialog).getByRole("status")).toBe(status);
      expect(status.textContent).toBe("");
      const notice = dialog.querySelector(".notice--info");
      expect(notice).not.toBeNull();
      expect(status.contains(notice)).toBe(false);
    });

    it("keeps the very same status, emptied, beside a failure's alert", async () => {
      // Asserts: the status node's identity; its text; the alert beside it, not inside it.
      const { status, answer } = await renderLoadingMovie();

      await settleWith(answer, new ApiError(500, "internal_error"));

      const alert = await screen.findByRole("alert");
      const dialog = screen.getByRole("dialog", { name: "Title details" });
      expect(within(dialog).getByRole("status")).toBe(status);
      expect(status.textContent).toBe("");
      expect(status.contains(alert)).toBe(false);
    });
  });

  describe("full screen in the tap (#57)", () => {
    it.each(PLAYER_LINKS)(
      "asks for the document element's full screen from $link on a touch device",
      async ({ find }) => {
        // Asserts: requestFullscreen's call count and the element called on; the click's default not prevented.
        stubDevice("touch");
        const { request } = stubElementFullscreen();
        const link = await find();

        const navigates = fireEvent.click(link);

        expect(request).toHaveBeenCalledTimes(1);
        expect(request.mock.contexts[0]).toBe(document.documentElement);
        expect(navigates).toBe(true);
      },
    );

    it.each(PLAYER_LINKS)(
      "asks nothing from $link on a desktop",
      async ({ find }) => {
        // Asserts: requestFullscreen's call count (none).
        stubDevice("desktop");
        const { request } = stubElementFullscreen();
        const link = await find();

        fireEvent.click(link);

        expect(request).not.toHaveBeenCalled();
      },
    );
  });

  describe("the episode a series moved on to (#54)", () => {
    it("draws no watched bar for a never-played episode listed at 0 after the one before was finished", async () => {
      // Asserts: E2's progress bar count and link name; E1's link name.
      const dialog = await renderSeries(
        seriesWithProgress([
          episodeProgress("e-21", 2990, true, "2026-08-14T20:15:00Z"),
        ]),
        [
          listedEpisode(
            "e-22",
            "Last Bus to Woodstock",
            0,
            "2026-08-14T20:15:00Z",
          ),
          SAMPLED_E23,
        ],
      );
      expect(seasonSelect(dialog).value).toBe("season-2");

      const items = await afterListing(dialog);
      const moved = items[1] as HTMLElement;
      expect(moved.querySelectorAll(".detail__episode-progress").length).toBe(
        0,
      );
      expect(
        within(moved).queryAllByRole("link", { name: /watched/ }).length,
      ).toBe(0);
      expect(
        within(items[0] as HTMLElement).getByRole("link", {
          name: /, 100% watched$/,
        }),
      ).toBeDefined();
    });

    it.each<{ label: string; own: Progress; percent: string }>([
      {
        label: "a finished one",
        own: episodeProgress("e-22", 2850, true, "2026-08-14T20:15:00Z"),
        percent: "100%",
      },
      {
        label: "one 40% of the way",
        own: episodeProgress("e-22", 1200, false, "2026-08-14T20:15:00Z"),
        percent: "40%",
      },
    ])(
      "keeps the own progress of $label listed at 0",
      async ({ own, percent }) => {
        // Asserts: E2's fill width and link name.
        const dialog = await renderSeries(seriesWithProgress([own]), [
          listedEpisode(
            "e-22",
            "Last Bus to Woodstock",
            0,
            "2026-08-15T20:15:00Z",
          ),
          SAMPLED_E23,
        ]);
        expect(seasonSelect(dialog).value).toBe("season-2");

        const moved = (await afterListing(dialog))[1] as HTMLElement;
        expect(fillWidth(moved)).toBe(percent);
        expect(
          within(moved).getByRole("link", {
            name: new RegExp(`, ${percent} watched$`),
          }),
        ).toBeDefined();
      },
    );

    it("still draws a listed position over the episode's own progress", async () => {
      // Asserts: E2's fill width and link name.
      const dialog = await renderSeries(
        seriesWithProgress([
          episodeProgress("e-22", 1200, false, "2026-08-13T20:15:00Z"),
        ]),
        [
          listedEpisode(
            "e-22",
            "Last Bus to Woodstock",
            1500,
            "2026-08-15T20:15:00Z",
          ),
        ],
      );
      expect(seasonSelect(dialog).value).toBe("season-2");

      // Its own 40% is drawn until the listing arrives; then the entry's 50%.
      const moved = await waitFor(() => {
        const item = episodeItems(dialog)[1] as HTMLElement;
        expect(
          within(item).getByRole("link", { name: /, 50% watched$/ }),
        ).toBeDefined();
        return item;
      });
      expect(fillWidth(moved)).toBe("50%");
    });
  });
});
