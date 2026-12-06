/**
 * Tests for `App`, the root component of the web client.
 *
 * `fetch` is stubbed globally per test; the URL hash and web storage are reset
 * after each one.
 *
 * Scenarios and the attributes each one checks:
 * 1. It renders without throwing and names the application: the text of the
 *    level-1 heading.
 * 2. Paired, without a hash, it shows the home page, nothing plays, and the
 *    page loads the library (#1302, #1305): the level-1 heading's text, the
 *    number of `<video>` elements, the URLs of the `fetch` calls (exactly
 *    `/api/v1/movies`, `/api/v1/series` and `/api/v1/continue-watching`,
 *    once each, in any order) and the `Authorization` header of each, and
 *    the empty library's text once they answer.
 * 3. A play hash plays the item with the stored device token: the video's
 *    `src`, and the `Authorization` header and URL of every `fetch` call.
 * 4. The server's own 401 (code `unauthorized`) mid-session unpairs this
 *    browser and shows the pairing screen at once, in the same mounted app
 *    with no reload (#1330), on the player and on home alike: the textbox
 *    named `Device name`, the absence of the `navigation` landmark named
 *    `Primary` and of any `<video>`, and the stored value under
 *    `DEVICE_TOKEN_KEY` (gone).
 * 5. A `hashchange` to another play route switches titles: the `status` role's
 *    text and the number of `<video>` elements right after the change, then
 *    the video's `src` and the level-2 heading's text once the second movie
 *    has loaded.
 * 6. Served under a Home Assistant Ingress prefix, every request and the
 *    stream URL take that prefix (#762, ADR 0032): the URL of every `fetch`
 *    call and the video's `src`.
 * 7. Without a stored device token the app shows the pairing screen in place
 *    of the routes, even on a play hash (#1005): the level-1 heading's text,
 *    the textbox named `Device name`, the number of `<video>` elements, and
 *    the number of `fetch` calls.
 * 8. An approved pairing stores its token and opens the routes (#1005): with
 *    `fetch` answering `startPairing` and `claimPairing` and the poll's
 *    one-second wait run on Vitest's fake `setTimeout`, the user code shown
 *    while waiting, the stored value under `DEVICE_TOKEN_KEY`, the absence of
 *    the `Device name` textbox, the video's `src`, and the `Authorization`
 *    header of the pairing calls (none) and of the movie request (the new
 *    token).
 * 9. `#/admin/pairing` shows the operator's pairing screen outside the device
 *    gate (#1007), unpaired and paired alike: the field labelled
 *    `Admin token`, the absence of the button `Pair this device`, the number
 *    of `<video>` elements, and the number of `fetch` calls.
 * 10. A `hashchange` to `#/admin/pairing` on an unpaired browser swaps the
 *     device pairing screen for the admin one: the `Admin token` field and the
 *     absence of `Pair this device`.
 * 11. Issuing a code through the app sends the typed admin token, never the
 *     stored device token: the URL, method, `Authorization` header and JSON
 *     body of the one `fetch` call, the `<code>` element's `textContent`, and
 *     the stored value under `DEVICE_TOKEN_KEY` (unchanged).
 * 12. A 401 on the admin route judges the admin token and does not unpair this
 *     browser: the `alert` role's text and the stored value under
 *     `DEVICE_TOKEN_KEY` (unchanged).
 * 13. Paired, each library hash shows its page under the top bar (#1302, ADR
 *     0036): per hash, the one `navigation` landmark named `Primary`, the
 *     `aria-current` of the matching link, the one `main` landmark, and the
 *     level-1 heading's text; on the search page also the searchbox's
 *     `value`; an unknown hash shows home.
 * 14. The player hides the top bar: the number of `navigation` landmarks
 *     named `Primary`, and the video's `src` once the movie has loaded.
 * 15. A title opens over the last page route: the level-1 heading named
 *     `Movies` after a `hashchange` from `#/movies` to a title, and the
 *     level-1 heading named `Home` when the title is opened directly.
 * 16. Typing in the top bar's search navigates to the search page once the
 *     debounce has run: `window.location.hash` 299 ms and 300 ms after the
 *     keystroke.
 * 17. Unpaired, the library hashes still show the pairing screen and no top
 *     bar: the textbox named `Device name` and the number of `navigation`
 *     landmarks named `Primary`.
 * 18. A title's detail is a modal over the page, which is inert meanwhile
 *     (#1306): the `dialog` named `Night and the City` and its `aria-modal`,
 *     the level-1 heading `Home` (hidden included), and the `.app-shell`
 *     element holding that heading but not the dialog, with an `inert`
 *     attribute.
 * 19. Closing a title opened directly replaces its hash with home's: with
 *     `history.back` stubbed, after a click on Close the `window.location.hash`
 *     (`#/` or empty), `history.length` (unchanged), the number of `back`
 *     calls (zero), the number of dialogs (zero) and the `.app-shell`'s
 *     `inert` attribute (absent).
 * 20. Closing a title opened from a page goes back to it: with `history.back`
 *     stubbed, after a click on Close the number of `back` calls (one) and
 *     `window.location.hash` (still the title's).
 * 21. `#/movies` draws the Movies page's grid from the listings (#1307): the
 *     level-1 heading's text and, once the listings answer, the card title
 *     text of each direct `li` of the list named `Movies`.
 * 22. `#/search?q=heat` draws the search results from the listings (#1307):
 *     the level-1 heading's text and, once the listings answer, the card
 *     title text of each direct `li` of the list named `Results`.
 * 23. A play link resumes a title the household left unfinished (#1309): on
 *     `#/play/movie/42` with saved progress at 1830.25 s, the video's
 *     `currentTime` after `loadedmetadata`.
 * 24. A play link asking to begin starts from the start despite that
 *     progress: on `#/play/movie/42?start=begin`, the video's `currentTime`
 *     after `loadedmetadata` (0).
 * 25. A 401 that is not the server's own (a proxy's, with no `unauthorized`
 *     code, #1331) keeps the app and the token and shows the ordinary
 *     failure: on home, the level-1 heading `Home`, the `alert` role's text
 *     (`The library could not be loaded.`), the button `Try again`, and the
 *     absence of the textbox `Device name`; on the player, the `alert`
 *     role's text (`Couldn't load this title. Try again later.`); in both,
 *     the stored value under `DEVICE_TOKEN_KEY` (unchanged).
 * 26. Paired, the Add to Home Screen banner sits below the top bar on every
 *     library page and nowhere else (#1298): with `suggestHomeScreen` true,
 *     on `#/` and `#/movies`, the `complementary` landmark named `Add to Home
 *     Screen` holding `HOME_SCREEN_HINT`, after the top bar's `<header>` and
 *     before the `main` landmark in document order; on `#/play/movie/42` and
 *     `#/admin/pairing`, its absence; with `suggestHomeScreen` false, its
 *     absence. Left to decide for itself, with a stubbed Safari
 *     `navigator.userAgent`: shown in the browser, absent when a stubbed
 *     `navigator.standalone` or `matchMedia("(display-mode: standalone)")`
 *     says the page runs from the Home Screen. Dismiss hides it, stores `1`
 *     under `media-player.home-screen-hint-dismissed`, and a remount keeps it
 *     hidden; with `Storage.prototype.setItem` refusing, Dismiss still hides
 *     it, nothing is stored under that key, and a remount shows it again.
 *
 * The document path is reset to `/` and real timers restored after each test
 * as well.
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

import { App } from "./App";
import { HOME_SCREEN_HINT } from "./pairing/standalone";

/**
 * The `localStorage` key the device token lives under. Spelled out rather
 * than imported so this file exercises `App` alone; `api/deviceToken.test.ts`
 * pins `DEVICE_TOKEN_KEY` to this same value.
 */
const DEVICE_TOKEN_KEY = "media-player.device-token";

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];

/** A signed stream URL as `createStreamUrl` answers it. */
type StreamUrl = components["schemas"]["StreamUrl"];

/** The device token seeded into `localStorage` before the app mounts. */
const SEEDED_TOKEN = "device-token-app-test";

/** The hash that asks the app to play movie `1`. */
const PLAY_HASH = "#/play/movie/1";

/** The movie the stubbed server answers for id `1`. */
const MOVIE: Movie = {
  id: "1",
  libraryId: "lib-1",
  title: "The Third Man",
  mediaInfo: {
    container: "mp4",
    videoCodec: "h264",
    audioCodec: "aac",
    durationSeconds: 5460.5,
    width: 1920,
    height: 1080,
    playable: true,
    audioTracks: [],
    subtitleTracks: [],
  },
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** The stream URL the stubbed server answers for movie `1`. */
const STREAM: StreamUrl = {
  url: "/stream/v1.app-test.sig",
  expiresAt: "2026-08-14T22:15:00Z",
};

/** The directory Home Assistant Ingress serves the page from, without its trailing slash. */
const INGRESS_PREFIX = "/api/hassio_ingress/abc";

/** The hash that asks the app to play movie `2`. */
const SECOND_PLAY_HASH = "#/play/movie/2";

/** The movie the stubbed server answers for id `2`. */
const SECOND_MOVIE: Movie = { ...MOVIE, id: "2", title: "Brief Encounter" };

/** The stream URL the stubbed server answers for movie `2`. */
const SECOND_STREAM: StreamUrl = {
  url: "/stream/v1.app-test-second.sig",
  expiresAt: "2026-08-14T22:15:00Z",
};

/** The user code the stubbed server's `startPairing` answers. */
const USER_CODE = "KRPD-9F4T";

/** The device token the stubbed server's `claimPairing` issues. */
const ISSUED_TOKEN = "tok-9";

/** The hash of the operator's pairing screen. */
const ADMIN_PAIRING_HASH = "#/admin/pairing";

/** The admin token the operator types in the app tests; a fixture, never a real one. */
const ADMIN_TOKEN = "admin-token-app-test";

/** The made-up device code the stubbed server's `issuePairing` answers. */
const ISSUED_DEVICE_CODE = "FAKEappTestCode0";

/** The hash that opens movie `42`'s detail page. */
const TITLE_HASH = "#/title/movie/42";

/** The movie the stubbed server answers for id `42`. */
const MOVIE_42: Movie = { ...MOVIE, id: "42", title: "Night and the City" };

/** The stream URL the stubbed server answers for movie `42`. */
const STREAM_42: StreamUrl = {
  url: "/stream/v1.app-test-42.sig",
  expiresAt: "2026-08-14T22:15:00Z",
};

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works". Unmounting also ends any pairing poll.
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  window.location.hash = "";
  window.history.replaceState(null, "", "/");
  localStorage.clear();
  sessionStorage.clear();
  // Neither exists in jsdom; scenario 26 defines them for one test.
  Reflect.deleteProperty(navigator, "standalone");
  Reflect.deleteProperty(window, "matchMedia");
});

/**
 * Builds a response with a JSON body, the way the server answers.
 *
 * @param status - The HTTP status.
 * @param body - The value to serialise as the body.
 * @returns The response.
 */
function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

/**
 * The URL a fetch call was made with, whatever form it was passed in.
 *
 * @param input - The first argument of the fetch call.
 * @returns The URL as a string.
 */
function urlOf(input: Parameters<typeof fetch>[0]): string {
  return typeof input === "string"
    ? input
    : input instanceof URL
      ? input.href
      : input.url;
}

/** The three listings the home page loads, each answered empty by {@link fakeServer}. */
const LIBRARY_LISTINGS = [
  "/api/v1/movies",
  "/api/v1/series",
  "/api/v1/continue-watching",
];

/**
 * A stand-in server for movies `1` and `2`: their metadata, their stream URLs,
 * an empty library for the three listings the home page loads, and a 404 for
 * anything else.
 */
const fakeServer: typeof fetch = async (input) => {
  const url = urlOf(input);
  if (LIBRARY_LISTINGS.some((listing) => url.endsWith(listing))) {
    return jsonResponse(200, { items: [], total: 0 });
  }
  if (url.endsWith("/api/v1/movies/1")) {
    return jsonResponse(200, MOVIE);
  }
  if (url.endsWith("/api/v1/items/movie/1/stream-url")) {
    return jsonResponse(200, STREAM);
  }
  if (url.endsWith("/api/v1/movies/2")) {
    return jsonResponse(200, SECOND_MOVIE);
  }
  if (url.endsWith("/api/v1/items/movie/2/stream-url")) {
    return jsonResponse(200, SECOND_STREAM);
  }
  return jsonResponse(404, { code: "not_found", message: "no such route" });
};

/**
 * {@link fakeServer} that also pairs: `startPairing` opens a ten-minute attempt
 * polled every second, and `claimPairing` approves it at once with
 * {@link ISSUED_TOKEN}.
 */
const pairingServer: typeof fetch = async (input, init) => {
  const url = urlOf(input);
  if (url === "/api/v1/pairing" && init?.method === "POST") {
    return jsonResponse(201, {
      userCode: USER_CODE,
      deviceCode: "dc-app-test",
      expiresAt: new Date(Date.now() + 600_000).toISOString(),
      pollIntervalSeconds: 1,
    });
  }
  if (url === "/api/v1/pairing/claim" && init?.method === "POST") {
    return jsonResponse(200, {
      token: ISSUED_TOKEN,
      device: { id: "device-9", name: "Web browser" },
    });
  }
  return fakeServer(input, init);
};

/** {@link fakeServer} that also answers movie `42` and its stream URL. */
const libraryServer: typeof fetch = async (input, init) => {
  const url = urlOf(input);
  if (url.endsWith("/api/v1/movies/42")) {
    return jsonResponse(200, MOVIE_42);
  }
  if (url.endsWith("/api/v1/items/movie/42/stream-url")) {
    return jsonResponse(200, STREAM_42);
  }
  return fakeServer(input, init);
};

/** The movies {@link catalogServer} lists: one with heat in its title, one without. */
const CATALOG_MOVIES: components["schemas"]["MovieSummary"][] = [
  {
    id: "m-noir",
    libraryId: "lib-1",
    title: "The Third Man",
    genres: [],
    addedAt: "2026-08-01T09:00:00Z",
  },
  {
    id: "m-heat",
    libraryId: "lib-1",
    title: "Heat",
    genres: ["Crime"],
    addedAt: "2026-08-01T09:00:00Z",
  },
];

/** The series {@link catalogServer} lists: one with heat in its title. */
const CATALOG_SERIES: components["schemas"]["SeriesSummary"][] = [
  {
    id: "s-heathers",
    libraryId: "lib-2",
    title: "Heathers",
    genres: [],
    seasonCount: 1,
    episodeCount: 6,
    addedAt: "2026-08-01T09:00:00Z",
  },
];

/** {@link libraryServer} whose movies and series listings answer a small catalog. */
const catalogServer: typeof fetch = async (input, init) => {
  const url = urlOf(input);
  if (url.endsWith("/api/v1/movies")) {
    return jsonResponse(200, {
      items: CATALOG_MOVIES,
      total: CATALOG_MOVIES.length,
    });
  }
  if (url.endsWith("/api/v1/series")) {
    return jsonResponse(200, {
      items: CATALOG_SERIES,
      total: CATALOG_SERIES.length,
    });
  }
  return libraryServer(input, init);
};

/**
 * The card titles of a grid's direct items, in order.
 *
 * @param list - The grid's list element.
 * @returns Each direct `li`'s card title text.
 */
function gridTitles(list: HTMLElement): (string | null | undefined)[] {
  return Array.from(list.children)
    .filter((child) => child.tagName === "LI")
    .map((item) => item.querySelector(".title-card__title")?.textContent);
}

/**
 * Mounts the app as a paired browser on `hash`, with `fetch` answered by
 * {@link libraryServer}, or by `server` when given.
 *
 * @param hash - The URL hash to start on, including its leading `#`.
 * @param server - The stand-in server; {@link libraryServer} by default.
 * @returns The render result.
 */
function renderPaired(
  hash: string,
  server: typeof fetch = libraryServer,
): ReturnType<typeof render> {
  vi.stubGlobal("fetch", vi.fn<typeof fetch>(server));
  localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
  window.location.hash = hash;
  return render(<App />);
}

/**
 * Moves the app to `hash` the way a browser does: set it, then fire
 * `hashchange`.
 *
 * @param hash - The URL hash to move to, including its leading `#`.
 */
function navigate(hash: string): void {
  act(() => {
    window.location.hash = hash;
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
}

describe("App", () => {
  it("renders a level-1 heading reading Media Player", () => {
    // Asserts: the level-1 heading's textContent.
    render(<App />);

    const heading = screen.getByRole("heading", { level: 1 });
    expect(heading.textContent).toBe("Media Player");
  });

  it("renders the home page without a hash, with no video, loading the three library listings once each with the token", async () => {
    // Asserts: level-1 heading text; video count; the empty library's text; fetched URLs (sorted); Authorization of each call.
    const fetchMock = vi.fn<typeof fetch>(fakeServer);
    vi.stubGlobal("fetch", fetchMock);
    localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);

    const { container } = render(<App />);

    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe("Home");
    expect(container.querySelectorAll("video").length).toBe(0);
    expect(
      (await screen.findByText("Your library is empty.")).textContent,
    ).toBe("Your library is empty.");
    expect(fetchMock.mock.calls.map(([input]) => urlOf(input)).sort()).toEqual(
      [...LIBRARY_LISTINGS].sort(),
    );
    for (const [, init] of fetchMock.mock.calls) {
      expect(new Headers(init?.headers).get("Authorization")).toBe(
        `Bearer ${SEEDED_TOKEN}`,
      );
    }
  });

  it("plays the item named by the hash, authorising with the stored device token", async () => {
    // Asserts: video src; Authorization header and URL of every fetch call.
    const fetchMock = vi.fn<typeof fetch>(fakeServer);
    vi.stubGlobal("fetch", fetchMock);
    localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
    window.location.hash = PLAY_HASH;

    const { container } = render(<App />);

    await waitFor(() =>
      expect(container.querySelector("video")?.getAttribute("src")).toBe(
        STREAM.url,
      ),
    );
    expect(fetchMock).toHaveBeenCalled();
    for (const [input, init] of fetchMock.mock.calls) {
      expect(new Headers(init?.headers).get("Authorization")).toBe(
        `Bearer ${SEEDED_TOKEN}`,
      );
      expect(urlOf(input)).not.toContain(SEEDED_TOKEN);
    }
  });

  it.each([
    { label: "the player", hash: PLAY_HASH },
    { label: "home", hash: "#/" },
  ])(
    "shows the pairing screen without a reload and forgets the token when the server answers 401 on $label",
    async ({ hash }) => {
      // Asserts: Device name textbox; no nav named Primary; video count; stored value under DEVICE_TOKEN_KEY.
      renderPaired(hash, async () =>
        jsonResponse(401, { code: "unauthorized", message: "bad token" }),
      );

      expect(
        await screen.findByRole("textbox", { name: "Device name" }),
      ).not.toBeNull();
      expect(
        screen.queryAllByRole("navigation", { name: "Primary" }).length,
      ).toBe(0);
      expect(document.querySelectorAll("video").length).toBe(0);
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
    },
  );

  it("switches to the second movie, through Loading…, when the hash changes to its play route", async () => {
    // Asserts: status text and video count right after the hashchange; video src and h2 text once loaded.
    vi.stubGlobal("fetch", vi.fn<typeof fetch>(fakeServer));
    localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
    window.location.hash = PLAY_HASH;
    const { container } = render(<App />);
    await waitFor(() =>
      expect(container.querySelector("video")?.getAttribute("src")).toBe(
        STREAM.url,
      ),
    );

    act(() => {
      window.location.hash = SECOND_PLAY_HASH;
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });

    expect(screen.getByRole("status").textContent).toBe("Loading…");
    expect(container.querySelectorAll("video").length).toBe(0);
    await waitFor(() =>
      expect(container.querySelector("video")?.getAttribute("src")).toBe(
        SECOND_STREAM.url,
      ),
    );
    expect(screen.getByRole("heading", { level: 2 }).textContent).toBe(
      "Brief Encounter",
    );
  });

  it("prefixes every request and the stream URL with the Ingress directory the page is served from", async () => {
    // Asserts: URL of every fetch call; video src.
    const fetchMock = vi.fn<typeof fetch>(fakeServer);
    vi.stubGlobal("fetch", fetchMock);
    localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
    window.history.replaceState(null, "", `${INGRESS_PREFIX}/${PLAY_HASH}`);

    const { container } = render(<App />);

    await waitFor(() =>
      expect(container.querySelector("video")?.getAttribute("src")).toBe(
        INGRESS_PREFIX + STREAM.url,
      ),
    );
    expect(fetchMock.mock.calls.map(([input]) => urlOf(input))).toEqual([
      `${INGRESS_PREFIX}/api/v1/movies/1`,
      `${INGRESS_PREFIX}/api/v1/items/movie/1/stream-url`,
    ]);
  });

  it("shows the pairing screen in place of the player, and sends nothing, when no device token is stored", () => {
    // Asserts: level-1 heading text; textbox named Device name; video count; fetch call count.
    const fetchMock = vi.fn<typeof fetch>(pairingServer);
    vi.stubGlobal("fetch", fetchMock);
    window.location.hash = PLAY_HASH;

    const { container } = render(<App />);

    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
      "Media Player",
    );
    expect(screen.getByRole("textbox", { name: "Device name" })).not.toBeNull();
    expect(container.querySelectorAll("video").length).toBe(0);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("stores the token an approved pairing issues and then plays the route", async () => {
    // Asserts: user code while waiting; stored token; Device name textbox absent; video src; Authorization of the pairing and movie requests.
    // Only the timer pollForToken sleeps on is faked; the clock stays real so the attempt's expiry is ahead of it.
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const fetchMock = vi.fn<typeof fetch>(pairingServer);
    vi.stubGlobal("fetch", fetchMock);
    window.location.hash = PLAY_HASH;
    const { container } = render(<App />);

    fireEvent.click(screen.getByRole("button", { name: "Pair this device" }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(screen.getByText(USER_CODE).textContent).toBe(USER_CODE);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });
    vi.useRealTimers();

    expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(ISSUED_TOKEN);
    await waitFor(() =>
      expect(container.querySelector("video")?.getAttribute("src")).toBe(
        STREAM.url,
      ),
    );
    expect(screen.queryByRole("textbox", { name: "Device name" })).toBeNull();
    const authorizationByUrl = fetchMock.mock.calls.map(([input, init]) => [
      urlOf(input),
      new Headers(init?.headers).get("Authorization"),
    ]);
    expect(authorizationByUrl).toContainEqual(["/api/v1/pairing", null]);
    expect(authorizationByUrl).toContainEqual(["/api/v1/pairing/claim", null]);
    expect(authorizationByUrl).toContainEqual([
      "/api/v1/movies/1",
      `Bearer ${ISSUED_TOKEN}`,
    ]);
  });

  describe("admin pairing route", () => {
    it.each([
      { label: "no device token is stored", seeded: null },
      { label: "a device token is stored", seeded: SEEDED_TOKEN },
    ])(
      "shows the admin pairing screen, and sends nothing, when $label",
      ({ seeded }) => {
        // Asserts: field labelled Admin token; absence of Pair this device; video count; fetch call count.
        const fetchMock = vi.fn<typeof fetch>(fakeServer);
        vi.stubGlobal("fetch", fetchMock);
        if (seeded !== null) {
          localStorage.setItem(DEVICE_TOKEN_KEY, seeded);
        }
        window.location.hash = ADMIN_PAIRING_HASH;

        const { container } = render(<App />);

        expect(screen.getByLabelText("Admin token")).not.toBeNull();
        expect(
          screen.queryByRole("button", { name: "Pair this device" }),
        ).toBeNull();
        expect(container.querySelectorAll("video").length).toBe(0);
        expect(fetchMock).not.toHaveBeenCalled();
      },
    );

    it("swaps the device pairing screen for the admin one when the hash changes to it", () => {
      // Asserts: Pair this device before the change; Admin token field and absence of Pair this device after it.
      vi.stubGlobal("fetch", vi.fn<typeof fetch>(fakeServer));
      render(<App />);
      expect(
        screen.getByRole("button", { name: "Pair this device" }),
      ).not.toBeNull();

      act(() => {
        window.location.hash = ADMIN_PAIRING_HASH;
        window.dispatchEvent(new HashChangeEvent("hashchange"));
      });

      expect(screen.getByLabelText("Admin token")).not.toBeNull();
      expect(
        screen.queryByRole("button", { name: "Pair this device" }),
      ).toBeNull();
    });

    it("issues a code with the typed admin token and never sends the stored device token", async () => {
      // Asserts: URL, method, Authorization and JSON body of the one fetch call; <code> textContent; stored device token.
      const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
        if (
          urlOf(input) === "/api/v1/admin/pairing" &&
          init?.method === "POST"
        ) {
          return jsonResponse(201, {
            deviceCode: ISSUED_DEVICE_CODE,
            expiresAt: new Date(Date.now() + 600_000).toISOString(),
            device: { id: "device-admin-1", name: "Kitchen iPad" },
          });
        }
        return fakeServer(input, init);
      });
      vi.stubGlobal("fetch", fetchMock);
      localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
      window.location.hash = ADMIN_PAIRING_HASH;
      const { container } = render(<App />);

      fireEvent.change(screen.getByLabelText("Admin token"), {
        target: { value: ADMIN_TOKEN },
      });
      fireEvent.change(screen.getByRole("textbox", { name: "Device name" }), {
        target: { value: "Kitchen iPad" },
      });
      fireEvent.click(screen.getByRole("button", { name: "Issue code" }));

      await waitFor(() =>
        expect(container.querySelector("code")?.textContent).toBe(
          "FAKE appT estC ode0",
        ),
      );
      expect(fetchMock).toHaveBeenCalledTimes(1);
      const [input, init] = fetchMock.mock.calls[0] ?? [];
      expect(input === undefined ? "" : urlOf(input)).toBe(
        "/api/v1/admin/pairing",
      );
      expect(init?.method).toBe("POST");
      expect(new Headers(init?.headers).get("Authorization")).toBe(
        `Bearer ${ADMIN_TOKEN}`,
      );
      expect(typeof init?.body).toBe("string");
      expect(JSON.parse(init?.body as string)).toEqual({
        deviceName: "Kitchen iPad",
      });
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(SEEDED_TOKEN);
    });

    it("keeps the stored device token when the admin route answers 401", async () => {
      // Asserts: alert textContent; stored device token.
      vi.stubGlobal(
        "fetch",
        vi.fn<typeof fetch>(async () =>
          jsonResponse(401, { code: "unauthorized", message: "bad token" }),
        ),
      );
      localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
      window.location.hash = ADMIN_PAIRING_HASH;
      render(<App />);

      fireEvent.change(screen.getByLabelText("Admin token"), {
        target: { value: "admin-typo" },
      });
      fireEvent.change(screen.getByRole("textbox", { name: "Device name" }), {
        target: { value: "Kitchen iPad" },
      });
      fireEvent.click(screen.getByRole("button", { name: "Issue code" }));

      expect((await screen.findByRole("alert")).textContent).toBe(
        "The admin token was not accepted.",
      );
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(SEEDED_TOKEN);
    });
  });

  describe("library routes and the top bar (#1302)", () => {
    it.each([
      { hash: "#/", heading: "Home", current: "Home" },
      { hash: "#/movies", heading: "Movies", current: "Movies" },
      { hash: "#/series", heading: "Series", current: "Series" },
      { hash: "#/nonsense", heading: "Home", current: "Home" },
    ])(
      "shows the $heading page under the top bar on $hash",
      ({ hash, heading, current }) => {
        // Asserts: one nav named Primary; aria-current of the matching link; one main; level-1 heading text.
        renderPaired(hash);

        expect(
          screen.getAllByRole("navigation", { name: "Primary" }).length,
        ).toBe(1);
        expect(
          screen
            .getByRole("link", { name: current })
            .getAttribute("aria-current"),
        ).toBe("page");
        expect(screen.getAllByRole("main").length).toBe(1);
        expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
          heading,
        );
      },
    );

    it("shows the search page with its query in the search field on #/search?q=noir", () => {
      // Asserts: one nav named Primary; level-1 heading text; the searchbox's value.
      renderPaired("#/search?q=noir");

      expect(
        screen.getAllByRole("navigation", { name: "Primary" }).length,
      ).toBe(1);
      expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
        "Search",
      );
      expect(
        screen.getByRole<HTMLInputElement>("searchbox", {
          name: "Search titles",
        }).value,
      ).toBe("noir");
    });

    it("hides the top bar on the player page", async () => {
      // Asserts: count of navs named Primary; the video's src once loaded.
      const { container } = renderPaired("#/play/movie/42");

      expect(
        screen.queryAllByRole("navigation", { name: "Primary" }).length,
      ).toBe(0);
      await waitFor(() =>
        expect(container.querySelector("video")?.getAttribute("src")).toBe(
          STREAM_42.url,
        ),
      );
      expect(
        screen.queryAllByRole("navigation", { name: "Primary" }).length,
      ).toBe(0);
    });

    it("keeps the Movies page beneath a title opened from it", () => {
      // Asserts: the level-1 heading named Movies after the hashchange.
      renderPaired("#/movies");

      navigate(TITLE_HASH);

      // hidden: true, so a detail view that marks the page beneath it inert still counts it as rendered.
      expect(
        screen.getByRole("heading", { level: 1, name: "Movies", hidden: true }),
      ).not.toBeNull();
    });

    it("shows the Home page beneath a title opened directly", () => {
      // Asserts: the level-1 heading named Home.
      renderPaired(TITLE_HASH);

      expect(
        screen.getByRole("heading", { level: 1, name: "Home", hidden: true }),
      ).not.toBeNull();
    });

    it("navigates to the search page 300 ms after typing in the top bar", () => {
      // Asserts: window.location.hash 299 ms and 300 ms after the keystroke.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      renderPaired("#/");

      fireEvent.click(screen.getByRole("button", { name: "Search" }));
      fireEvent.change(
        screen.getByRole("searchbox", { name: "Search titles" }),
        { target: { value: "noir" } },
      );
      act(() => {
        vi.advanceTimersByTime(299);
      });
      expect(window.location.hash).toBe("#/");

      act(() => {
        vi.advanceTimersByTime(1);
      });
      expect(window.location.hash).toBe("#/search?q=noir");
    });

    it("draws the Movies grid from the listings on #/movies", async () => {
      // Asserts: level-1 heading text; the card titles of the list named Movies.
      renderPaired("#/movies", catalogServer);

      expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
        "Movies",
      );
      const list = await screen.findByRole("list", { name: "Movies" });
      expect(gridTitles(list)).toEqual(["Heat", "The Third Man"]);
    });

    it("draws the search results from the listings on #/search?q=heat", async () => {
      // Asserts: level-1 heading text; the card titles of the list named Results.
      renderPaired("#/search?q=heat", catalogServer);

      expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
        "Search",
      );
      const list = await screen.findByRole("list", { name: "Results" });
      expect(gridTitles(list)).toEqual(["Heat", "Heathers"]);
    });

    it.each(["#/", "#/movies"])(
      "shows the pairing screen and no top bar on %j when unpaired",
      (hash) => {
        // Asserts: the Device name textbox; count of navs named Primary.
        vi.stubGlobal("fetch", vi.fn<typeof fetch>(pairingServer));
        window.location.hash = hash;

        render(<App />);

        expect(
          screen.getByRole("textbox", { name: "Device name" }),
        ).not.toBeNull();
        expect(
          screen.queryAllByRole("navigation", { name: "Primary" }).length,
        ).toBe(0);
      },
    );
  });

  describe("Add to Home Screen banner (#1298)", () => {
    /** The key the dismissal is kept under; `homeScreenHintDismissal.test.ts` pins it. */
    const DISMISSED_KEY = "media-player.home-screen-hint-dismissed";

    /** An iPhone Safari user agent. */
    const SAFARI_UA =
      "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1";

    /**
     * Mounts the app paired on `hash`, with `suggestHomeScreen` set as given.
     *
     * @param hash - The URL hash to start on.
     * @param suggestHomeScreen - The prop, or undefined to leave it out.
     * @returns The render result.
     */
    function renderWithHint(
      hash: string,
      suggestHomeScreen: boolean | undefined,
    ): ReturnType<typeof render> {
      vi.stubGlobal("fetch", vi.fn<typeof fetch>(libraryServer));
      localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
      window.location.hash = hash;
      return render(
        <App
          {...(suggestHomeScreen === undefined ? {} : { suggestHomeScreen })}
        />,
      );
    }

    /**
     * Returns the banner, or null when it is not shown.
     *
     * @returns The complementary landmark named `Add to Home Screen`.
     */
    function banner(): HTMLElement | null {
      return screen.queryByRole("complementary", {
        name: "Add to Home Screen",
      });
    }

    it.each(["#/", "#/movies"])(
      "shows the banner below the top bar and above the page on %s",
      (hash) => {
        // Asserts: the banner and its hint text; it follows the header and precedes main in document order.
        const { container } = renderWithHint(hash, true);

        const shown = banner();
        expect(shown).not.toBeNull();
        expect(
          within(shown as HTMLElement).getByText(HOME_SCREEN_HINT).textContent,
        ).toBe(HOME_SCREEN_HINT);
        const header = container.querySelector("header") as HTMLElement;
        expect(
          header.compareDocumentPosition(shown as HTMLElement) &
            Node.DOCUMENT_POSITION_FOLLOWING,
        ).not.toBe(0);
        expect(
          (shown as HTMLElement).compareDocumentPosition(
            screen.getByRole("main"),
          ) & Node.DOCUMENT_POSITION_FOLLOWING,
        ).not.toBe(0);
      },
    );

    it.each(["#/play/movie/42", ADMIN_PAIRING_HASH])(
      "shows no banner on %s, which has no top bar",
      (hash) => {
        // Asserts: absence of the banner.
        renderWithHint(hash, true);

        expect(banner()).toBeNull();
      },
    );

    it("shows no banner when told not to suggest the Home Screen", () => {
      // Asserts: absence of the banner.
      renderWithHint("#/", false);

      expect(banner()).toBeNull();
    });

    it("shows the banner by itself in Safari in the browser", () => {
      // Asserts: the banner with a stubbed Safari user agent.
      vi.spyOn(navigator, "userAgent", "get").mockReturnValue(SAFARI_UA);

      renderWithHint("#/", undefined);

      expect(banner()).not.toBeNull();
    });

    it.each([
      {
        label: "navigator.standalone",
        stub: (): void => {
          Object.defineProperty(navigator, "standalone", {
            configurable: true,
            value: true,
          });
        },
      },
      {
        label: "display-mode: standalone",
        stub: (): void => {
          Object.defineProperty(window, "matchMedia", {
            configurable: true,
            value: (query: string) => ({
              matches: query === "(display-mode: standalone)",
            }),
          });
        },
      },
    ])(
      "shows no banner by itself in Safari running from the Home Screen by $label",
      ({ stub }) => {
        // Asserts: absence of the banner with a stubbed Safari user agent and one standalone signal.
        vi.spyOn(navigator, "userAgent", "get").mockReturnValue(SAFARI_UA);
        stub();

        renderWithHint("#/", undefined);

        expect(banner()).toBeNull();
      },
    );

    it("hides the banner on Dismiss and keeps it hidden after a remount", () => {
      // Asserts: absence of the banner after Dismiss; the stored value under the dismissal key; absence after a remount.
      renderWithHint("#/", true);

      fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));

      expect(banner()).toBeNull();
      expect(localStorage.getItem(DISMISSED_KEY)).toBe("1");

      cleanup();
      renderWithHint("#/", true);

      expect(banner()).toBeNull();
    });

    it("hides the banner on Dismiss but shows it again after a remount when storage refuses the dismissal", () => {
      // Asserts: absence of the banner after Dismiss; nothing stored under the dismissal key; the banner after a remount.
      renderWithHint("#/", true);
      const setItem = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(() => {
          throw new DOMException("quota", "QuotaExceededError");
        });

      fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));

      expect(banner()).toBeNull();
      setItem.mockRestore();
      expect(localStorage.getItem(DISMISSED_KEY)).toBeNull();

      cleanup();
      renderWithHint("#/", true);

      expect(banner()).not.toBeNull();
    });
  });

  describe("a title's detail (#1306)", () => {
    it("draws the detail as a modal over home and marks the page beneath inert", async () => {
      // Asserts: dialog named by the title and its aria-modal; the hidden Home h1; .app-shell holds the h1, not the dialog, and is inert.
      renderPaired(TITLE_HASH);

      const dialog = await screen.findByRole("dialog", {
        name: "Night and the City",
      });

      expect(dialog.getAttribute("aria-modal")).toBe("true");
      const heading = screen.getByRole("heading", {
        level: 1,
        name: "Home",
        hidden: true,
      });
      const shell = document.querySelector(".app-shell");
      expect(shell).not.toBeNull();
      expect(shell?.contains(heading)).toBe(true);
      expect(shell?.contains(dialog)).toBe(false);
      expect(shell?.hasAttribute("inert")).toBe(true);
    });

    it("replaces a directly opened title's hash with home's on Close", async () => {
      // Asserts: location.hash; history.length; history.back call count; dialog count; .app-shell's inert attribute.
      const back = vi
        .spyOn(window.history, "back")
        .mockImplementation(() => undefined);
      renderPaired(TITLE_HASH);
      const dialog = await screen.findByRole("dialog", {
        name: "Night and the City",
      });
      const entries = window.history.length;

      fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));

      await waitFor(() => expect(["#/", ""]).toContain(window.location.hash));
      // jsdom may queue its own hashchange; dispatching one more is harmless.
      act(() => {
        window.dispatchEvent(new HashChangeEvent("hashchange"));
      });
      await waitFor(() =>
        expect(screen.queryAllByRole("dialog").length).toBe(0),
      );
      expect(window.history.length).toBe(entries);
      expect(back).not.toHaveBeenCalled();
      expect(document.querySelector(".app-shell")?.hasAttribute("inert")).toBe(
        false,
      );
    });

    it("goes back on Close after the title was opened from a page", async () => {
      // Asserts: history.back call count; location.hash unchanged.
      const back = vi
        .spyOn(window.history, "back")
        .mockImplementation(() => undefined);
      renderPaired("#/movies");
      navigate(TITLE_HASH);
      const dialog = await screen.findByRole("dialog", {
        name: "Night and the City",
      });

      fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));

      await waitFor(() => expect(back).toHaveBeenCalledTimes(1));
      expect(window.location.hash).toBe(TITLE_HASH);
    });
  });

  describe("resuming playback (#1309)", () => {
    /** {@link libraryServer} whose movie `42` carries saved, unfinished progress. */
    const resumeServer: typeof fetch = async (input, init) => {
      if (urlOf(input).endsWith("/api/v1/movies/42")) {
        return jsonResponse(200, {
          ...MOVIE_42,
          progress: {
            itemType: "movie",
            itemId: "42",
            positionSeconds: 1830.25,
            durationSeconds: 5460.5,
            completed: false,
            updatedAt: "2026-08-14T20:15:00Z",
          },
        } satisfies Movie);
      }
      return libraryServer(input, init);
    };

    /**
     * Waits for the player to load movie `42`, then fires `loadedmetadata`
     * on a video sitting at 0 s.
     *
     * @param container - The element `render` mounted into.
     * @returns The video's `currentTime` after the player's seek.
     */
    async function positionAfterLoad(container: HTMLElement): Promise<number> {
      await waitFor(() =>
        expect(container.querySelector("video")?.getAttribute("src")).toBe(
          STREAM_42.url,
        ),
      );
      const video = container.querySelector("video");
      if (video === null) {
        throw new Error("expected a <video>");
      }
      Object.defineProperty(video, "currentTime", {
        value: 0,
        writable: true,
        configurable: true,
      });
      fireEvent.loadedMetadata(video);
      return video.currentTime;
    }

    it("resumes an unfinished movie at its saved position on a plain play link", async () => {
      // Asserts: the video's currentTime after loadedmetadata.
      const { container } = renderPaired("#/play/movie/42", resumeServer);

      expect(await positionAfterLoad(container)).toBe(1830.25);
    });

    it("starts from the beginning on a play link with start=begin despite saved progress", async () => {
      // Asserts: the video's currentTime after loadedmetadata.
      const { container } = renderPaired(
        "#/play/movie/42?start=begin",
        resumeServer,
      );

      expect(await positionAfterLoad(container)).toBe(0);
    });
  });

  describe("a proxy's 401 (#1331, #1330)", () => {
    /** A server behind a proxy that refuses every request with its own 401 page, carrying no contract code. */
    const proxyRefusal: typeof fetch = async () =>
      new Response("<html><body>401 Unauthorized</body></html>", {
        status: 401,
        headers: { "Content-Type": "text/html" },
      });

    it("keeps home and the token and offers Try again on the library", async () => {
      // Asserts: level-1 heading Home; alert text; Try again button; no Device name textbox; stored token.
      renderPaired("#/", proxyRefusal);

      const alert = await screen.findByRole("alert");
      expect(alert.textContent).toContain("The library could not be loaded.");
      expect(screen.getByRole("button", { name: "Try again" })).not.toBeNull();
      expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
        "Home",
      );
      expect(screen.queryByRole("textbox", { name: "Device name" })).toBeNull();
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(SEEDED_TOKEN);
    });

    it("keeps the player and the token and shows the ordinary failure", async () => {
      // Asserts: alert text; stored token.
      renderPaired(PLAY_HASH, proxyRefusal);

      expect((await screen.findByRole("alert")).textContent).toBe(
        "Couldn't load this title. Try again later.",
      );
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(SEEDED_TOKEN);
    });
  });
});
