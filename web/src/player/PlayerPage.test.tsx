/**
 * Tests for `PlayerPage`, which plays one item end to end, and `PlayerView`,
 * the stateless part of it that renders one `PlaybackState`.
 *
 * Scenarios and the attributes each one checks:
 * 1. Loading shows a status and no player: the `status` role's text and the
 *    number of `<video>` elements.
 * 2. Ready shows the player: the level-2 heading's text, the number of
 *    `<video>` elements and the video's `src`.
 * 3. Renewing keeps the player on the old URL and says so: the video's `src`
 *    and the text of one of the `status` roles (the player's announcer is
 *    another).
 * 4. Every error kind shows its fixed message and no player: per kind, the
 *    `alert` role's text and the number of `<video>` elements.
 * 5. Media events reach the callbacks: `onMediaError`'s call count and
 *    argument for an `error` event, `onMediaLoaded`'s call count for
 *    `loadedmetadata`.
 * 6. A ready state that resumes is handed to the player: the video's
 *    `currentTime` and the number of calls to `play` after `loadedmetadata`.
 * 7. The page loads, plays and renews against a client: the `status` text
 *    while loading, the video's `src` once ready, the number of
 *    `createStreamUrl` calls after a media error, and the video's `src` after
 *    renewal.
 * 8. The page shows a refused title's error: the `alert` role's text for an
 *    `ApiError` 409 from `createStreamUrl`.
 * 9. The page leaks no stream URL: every `localStorage` and `sessionStorage`
 *    value (a seeded device token proves values are compared, not lengths),
 *    and the arguments of every `console` call.
 * 10. A renewal keeps the one `<video>` mounted and deaf to the failed URL:
 *     the video node's identity across ready, renewing and ready again, its
 *     `src` at each step, and the number of `onMediaError` calls for an
 *     `error` event fired while renewing.
 * 11. `PlayerView` hands its `subtitles` prop to the player: the combobox
 *     named `Subtitles` and the `src` of the video's one `<track>`.
 * 12. The page plays a title's default subtitle and turns it off: the
 *     combobox named `Subtitles`, `getSubtitle`'s id, the `<track>`'s `src`
 *     (the stubbed Blob URL), then after choosing Off the number of `<track>`
 *     elements and the stored subtitle preference.
 * 13. A renewal keeps the subtitle: the `<track>`'s `src` and the combobox
 *     named `Subtitles` while renewing and once renewed, the number of
 *     `getSubtitle` calls (one) and of `revokeObjectURL` calls (none).
 * 14. The page plays the remembered audio language and remembers a new one:
 *     with `de` stored and English the file's default, after `loadedmetadata`
 *     each browser track's `enabled` and the combobox named `Audio`'s
 *     `value`; after choosing English, the stored audio preference and each
 *     browser track's `enabled`.
 * 15. `PlayerView` heads the player with the state's context and leads back
 *     to its route (#1308): the level-2 heading's text for an episode context
 *     and the `href` of the link named `Back`, ready and renewing.
 * 16. `PlayerView` hands `onSample` to the player while ready and renewing
 *     (#1309): `onSample`'s samples (`reason`, `positionSeconds`,
 *     `durationSeconds`) after a `pause` while ready and a `seeked` while
 *     renewing.
 * 17. The page records progress end to end, through the real client over a
 *     fake `fetch`: ten seconds of fake-timer playback after
 *     `loadedmetadata`, then the number of `PUT` requests, the URL
 *     (`/api/v1/progress/movie/42`), the JSON body (the position clamped to
 *     the element's duration, no `completed`), and that no request's URL or
 *     body holds the stream URL.
 * 18. A failing progress update changes nothing the viewer sees and logs
 *     nothing: with every `PUT` answered 500, the number of `PUT`s after 10 s
 *     and 20 s (the next tick tries again), the absence of an `alert`, the
 *     video's `src`, and the number of calls to every console method.
 * 19. The page passes `start` on: with saved, unfinished progress, the
 *     video's `currentTime` after `loadedmetadata` with no `start` (the saved
 *     position) and with `start` `begin` (0).
 *
 * The next episode (#1310):
 * 20. `PlayerView` hands `next` to the player while ready and renewing: the
 *     `href` of the link named `Next episode` in each state, and its absence
 *     without `next`.
 * 21. The page finds an episode's next one: `getSeries`' call count and
 *     arguments (the episode's series id, an `AbortSignal`), and the `href`
 *     of the link named `Next episode` once loaded.
 * 22. A movie looks nothing up: `getSeries`' call count and the link named
 *     `Next episode` (absent) once playing.
 * 23. A failed series lookup still plays: the video's `src`, the absence of
 *     an `alert` and of the link named `Next episode`, and the calls to every
 *     console method.
 *
 * The probed runtime (#1333):
 * 24. The page clamps the ended update to the title's probed runtime: with
 *     the element reporting a duration past `mediaInfo.durationSeconds`, the
 *     number of `PUT`s after `ended` and the JSON body (`positionSeconds` the
 *     probed runtime, `completed` true).
 *
 * Autoplay when a title opens (#53):
 * 25. The page plays a title as it opens, and not again on a renewal while
 *     paused: the number of calls to `play` after the first URL's
 *     `loadedmetadata` (one), and after a media error while paused, the
 *     renewed URL in the video's `src` and its `loadedmetadata` (still one).
 *
 * Playback that stalls on an expired URL (#56):
 * 26. A video that fires `waiting` while playing on an expired URL, and
 *     stays stalled for `STALL_RENEW_MS` (8 s), gets a renewed URL and plays
 *     again: the video's `src` a moment before and after the grace period,
 *     the number of `createStreamUrl` calls, and after the renewed URL's
 *     `loadedmetadata` its `currentTime` (the stall position) and the number
 *     of calls to `play` (two).
 *
 * A buffering indicator (#61):
 * 27. `PlayerView` shows the player's buffering spinner beside
 *     `Reconnecting…` while renewing, and none while ready: the number of
 *     `.player-overlay__buffering` elements in each state, and the text of one
 *     of the `status` roles while renewing.
 *
 * The error alert lets go of the stream URL at once (#129). Rendered inside a
 * `SharedVideoProvider`, as the app's play route is, the page plays on the
 * provider's element, which stays in the page while the alert shows; the
 * signed URL on it must go as soon as the alert does, not only when the
 * provider unmounts (#121). `load()` and `pause()`, which jsdom does not
 * implement, are stood in by `stubMediaLoad` and `stubMediaPause`
 * (`../testing/media.ts`); the first records each call's element and its
 * `src` at the call, and resets the position to 0 as a browser's load does.
 * A decode error is an `error` event on an element whose `error` is stubbed
 * as `{ code: 3 }` (`MEDIA_ERR_DECODE`), as jsdom has no `MediaError`:
 * 28. A decode error once playback was showing ends in the alert with the
 *     element released: the `alert` role's text, the provider's element's
 *     `src` attribute (none), and each `load()` call's element and `src`
 *     (one, that element, none).
 * 29. A failed renewal ends the same way: after a network error
 *     (`{ code: 2 }`) starts a renewal whose `createStreamUrl` rejects, the
 *     `alert` role's text, `createStreamUrl`'s call count (two), the `src`
 *     attribute (none) and the `load()` calls (one, that element, none).
 * 30. The `unmount` progress sample the error's unmount of the player sends
 *     still records where playback was, before the release resets it: at
 *     123 s of 5400 s, each `upsertProgress` call's `positionSeconds` (one,
 *     123, not 0) and `keepalive` (true), the `load()` calls (one, `src`
 *     none), and the progress call's order against `load()`'s (earlier).
 * 31. A hand-over to the next episode that loads never clears or reloads the
 *     element: with the page keyed by item, as the app does, from episode A
 *     playing to episode B ready, the `load()` calls (none), the element's
 *     `src` (B's URL) and the absence of an `alert`.
 * 32. A hand-over to the next episode that fails releases the previous
 *     episode's URL at once: with B's `createStreamUrl` rejecting, the
 *     `alert` role's text, the element's `src` attribute (none) and the
 *     `load()` calls (one, that element, none).
 *
 * Since the first load plays, every test that fires `loadedmetadata` stubs
 * `play`, which jsdom does not implement.
 *
 * The track menus live in the player's `Audio & subtitles` panel (#1308), so
 * scenarios 11 to 14 open it before looking for a menu.
 *
 * Out of scope: the state machine itself (`usePlayback.test.ts`), real
 * playback (jsdom plays no media), and HTTP (`api/client.test.ts`).
 */
import type { components } from "@media-player/api-client";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { type ApiClient, createApiClient } from "../api/client";
import { DEVICE_TOKEN_KEY } from "../api/deviceToken";
import { fakeClient } from "../api/fakeClient";
import { apiError, jsonResponse, urlOf } from "../testing/fixtures";
import {
  type MediaLoad,
  stubMediaLoad,
  stubMediaPause,
} from "../testing/media";
// Type-only, so this file still loads, and its other tests still run, before
// that module exists.
import type { NextUp } from "./nextEpisode";
import { PlayerPage, PlayerView } from "./PlayerPage";
import { SharedVideoProvider } from "./sharedVideo";
import type {
  PlaybackContext,
  PlaybackErrorKind,
  PlaybackItem,
  PlaybackState,
} from "./usePlayback";
// Type-only, so this file still loads, and its other tests still run, before
// that module exists.
import type { PlaybackSample } from "./useProgressRecorder";
import { STALL_RENEW_MS } from "./useStallWatch";

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];

/** A signed stream URL as `createStreamUrl` answers it. */
type StreamUrl = components["schemas"]["StreamUrl"];

/** The first URL the page is handed. */
const FIRST_URL = "/stream/v1.page-first.sig";

/** The URL a renewal hands the page. */
const SECOND_URL = "/stream/v1.page-second.sig";

/** The item every page test plays. */
const ITEM: PlaybackItem = { type: "movie", id: "42" };

/** The movie `getMovie` answers for {@link ITEM}. */
const MOVIE: Movie = {
  id: "42",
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

/** The heading and back route {@link MOVIE} plays under. */
const MOVIE_CONTEXT: PlaybackContext = {
  name: "The Third Man",
  seriesTitle: null,
  episodeLabel: null,
  backHref: "#/title/movie/42",
};

/** The name of the player's panel button. */
const PANEL = "Audio & subtitles";

/**
 * Opens the player's `Audio & subtitles` panel if its button is shown and the
 * panel is closed.
 */
function openPanel(): void {
  const toggle = screen.queryByRole("button", { name: PANEL });
  if (toggle !== null && toggle.getAttribute("aria-expanded") !== "true") {
    fireEvent.click(toggle);
  }
}

/**
 * The text of every `status` role on the page.
 *
 * @returns Each status's `textContent`.
 */
function statusTexts(): string[] {
  return screen.getAllByRole("status").map((status) => status.textContent);
}

/** The fixed message each error kind shows, as specified for issue #641. */
const ERROR_MESSAGES: Record<PlaybackErrorKind, string> = {
  unpaired: "This browser is not paired with the server yet.",
  "not-found": "This title is no longer in the library.",
  "not-playable": "This title can't be played in this browser.",
  failed: "Couldn't load this title. Try again later.",
};

/** The console methods a stray log of a stream URL could go through. */
const CONSOLE_METHODS = ["log", "info", "warn", "error", "debug"] as const;

/**
 * Any `writtenAt`: a progress body carries its sample's time (#1388), which
 * `useProgressRecorder.test.ts` pins; here only its presence matters.
 */
const ANY_WRITTEN_AT: unknown = expect.any(String);

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
  localStorage.clear();
  sessionStorage.clear();
});

/**
 * Builds a stream URL answer.
 *
 * @param url - The signed URL to answer with.
 * @returns A `StreamUrl` carrying `url`.
 */
function stream(url: string): StreamUrl {
  return { url, expiresAt: "2026-08-14T22:15:00Z" };
}

/**
 * Returns the `src` of the only `<video>` in `container`, or null when there
 * is no video yet.
 *
 * @param container - The element `render` mounted into.
 * @returns The video's `src` attribute, or null.
 */
function videoSrc(container: HTMLElement): string | null {
  return container.querySelector("video")?.getAttribute("src") ?? null;
}

/**
 * Returns the only `<video>` in `container`, failing the test if there is not
 * exactly one.
 *
 * @param container - The element `render` mounted into.
 * @returns The single video element.
 */
function onlyVideo(container: HTMLElement): HTMLVideoElement {
  const videos = container.querySelectorAll("video");
  expect(videos.length).toBe(1);
  const video = videos[0];
  if (video === undefined) {
    throw new Error("expected a <video> element");
  }
  return video;
}

/**
 * Builds a client whose calls resolve at once: the movie, then
 * {@link FIRST_URL}, then {@link SECOND_URL} on the next stream request.
 * Every other operation rejects if called: {@link MOVIE} is no
 * episode and has no subtitle tracks, and the player never pairs.
 *
 * @returns The client and its `createStreamUrl` mock.
 */
function resolvingClient(): {
  client: ApiClient;
  createStreamUrl: ReturnType<typeof vi.fn<ApiClient["createStreamUrl"]>>;
} {
  const createStreamUrl = vi
    .fn<ApiClient["createStreamUrl"]>()
    .mockResolvedValueOnce(stream(FIRST_URL))
    .mockResolvedValueOnce(stream(SECOND_URL));
  const client = fakeClient({
    getMovie: vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE),
    createStreamUrl,
  });
  return { client, createStreamUrl };
}

/**
 * Replaces `play`, which jsdom does not implement, with one that resolves.
 * The player calls it on a title's first `loadedmetadata` (#53).
 *
 * @returns The spy.
 */
function stubPlay() {
  return vi
    .spyOn(HTMLMediaElement.prototype, "play")
    .mockImplementation(() => Promise.resolve());
}

/**
 * Whether one console argument carries either stream URL anywhere inside it.
 * Objects are serialised first so a URL nested in a logged object is found.
 *
 * @param arg - One argument of a console call.
 * @returns True when the argument mentions a stream URL.
 */
function mentionsStreamUrl(arg: unknown): boolean {
  let text: string;
  try {
    text =
      typeof arg === "object" && arg !== null
        ? JSON.stringify(arg)
        : String(arg);
  } catch {
    text = String(arg);
  }
  return text.includes(FIRST_URL) || text.includes(SECOND_URL);
}

/**
 * Every value held in `storage`, read key by key.
 *
 * @param storage - `localStorage` or `sessionStorage`.
 * @returns The stored values.
 */
function storedValues(storage: Storage): string[] {
  const values: string[] = [];
  for (let index = 0; index < storage.length; index += 1) {
    const key = storage.key(index);
    if (key !== null) {
      values.push(storage.getItem(key) ?? "");
    }
  }
  return values;
}

describe("PlayerView", () => {
  it("shows a Loading… status and no video while loading", () => {
    // Asserts: status role text; video count.
    const { container } = render(<PlayerView state={{ status: "loading" }} />);

    expect(screen.getByRole("status").textContent).toBe("Loading…");
    expect(container.querySelectorAll("video").length).toBe(0);
  });

  it("shows the player with the title and the stream URL when ready", () => {
    // Asserts: h2 text; video count and src.
    const { container } = render(
      <PlayerView
        state={{
          status: "ready",
          title: "The Third Man",
          streamUrl: FIRST_URL,
          startAt: 0,
          resume: false,
          subtitleTracks: [],
          audioTracks: [],
          runtimeSeconds: 5460.5,
          context: MOVIE_CONTEXT,
        }}
      />,
    );

    expect(screen.getByRole("heading", { level: 2 }).textContent).toBe(
      "The Third Man",
    );
    expect(onlyVideo(container).getAttribute("src")).toBe(FIRST_URL);
  });

  it("keeps the player on the old URL and shows Reconnecting… while renewing", () => {
    // Asserts: video src; status role text.
    const { container } = render(
      <PlayerView
        state={{
          status: "renewing",
          title: "The Third Man",
          streamUrl: FIRST_URL,
          startAt: 12,
          subtitleTracks: [],
          audioTracks: [],
          runtimeSeconds: 5460.5,
          context: MOVIE_CONTEXT,
        }}
      />,
    );

    expect(onlyVideo(container).getAttribute("src")).toBe(FIRST_URL);
    expect(statusTexts()).toContain("Reconnecting…");
  });

  it("shows the buffering spinner beside Reconnecting… while renewing, and none when ready", () => {
    // Asserts: the number of .player-overlay__buffering elements while renewing (1) and ready (0); a status role's text while renewing.
    const renewing = render(
      <PlayerView
        state={{
          status: "renewing",
          title: "The Third Man",
          streamUrl: FIRST_URL,
          startAt: 12,
          subtitleTracks: [],
          audioTracks: [],
          runtimeSeconds: 5460.5,
          context: MOVIE_CONTEXT,
        }}
      />,
    );
    expect(statusTexts()).toContain("Reconnecting…");
    expect(
      renewing.container.querySelectorAll(".player-overlay__buffering").length,
    ).toBe(1);
    cleanup();

    const { container } = render(
      <PlayerView
        state={{
          status: "ready",
          title: "The Third Man",
          streamUrl: FIRST_URL,
          startAt: 0,
          resume: false,
          subtitleTracks: [],
          audioTracks: [],
          runtimeSeconds: 5460.5,
          context: MOVIE_CONTEXT,
        }}
      />,
    );

    expect(
      container.querySelectorAll(".player-overlay__buffering").length,
    ).toBe(0);
  });

  it.each(Object.entries(ERROR_MESSAGES) as [PlaybackErrorKind, string][])(
    "shows the fixed %s message as an alert and no video",
    (kind, message) => {
      // Asserts: alert role text; video count.
      const { container } = render(
        <PlayerView state={{ status: "error", kind }} />,
      );

      expect(screen.getByRole("alert").textContent).toBe(message);
      expect(container.querySelectorAll("video").length).toBe(0);
    },
  );

  it("passes media errors and loaded metadata to its callbacks", () => {
    // Asserts: onMediaError call count and argument; onMediaLoaded call count.
    stubPlay();
    const onMediaError = vi.fn();
    const onMediaLoaded = vi.fn();
    const { container } = render(
      <PlayerView
        state={{
          status: "ready",
          title: "Film",
          streamUrl: FIRST_URL,
          startAt: 0,
          resume: false,
          subtitleTracks: [],
          audioTracks: [],
          runtimeSeconds: 5460.5,
          context: MOVIE_CONTEXT,
        }}
        onMediaError={onMediaError}
        onMediaLoaded={onMediaLoaded}
      />,
    );
    const video = onlyVideo(container);
    Object.defineProperty(video, "currentTime", {
      value: 7,
      writable: true,
      configurable: true,
    });

    fireEvent.error(video);
    fireEvent.loadedMetadata(video);

    expect(onMediaError).toHaveBeenCalledTimes(1);
    expect(onMediaError).toHaveBeenCalledWith(7, {
      code: undefined,
      playing: false,
    });
    expect(onMediaLoaded).toHaveBeenCalledTimes(1);
  });

  it("hands a resuming ready state's position to the player", () => {
    // Asserts: video.currentTime and play call count after loadedmetadata.
    const play = vi
      .spyOn(HTMLMediaElement.prototype, "play")
      .mockImplementation(() => Promise.resolve());
    const { container } = render(
      <PlayerView
        state={{
          status: "ready",
          title: "Film",
          streamUrl: SECOND_URL,
          startAt: 30,
          resume: true,
          subtitleTracks: [],
          audioTracks: [],
          runtimeSeconds: 5460.5,
          context: MOVIE_CONTEXT,
        }}
      />,
    );
    const video = onlyVideo(container);
    Object.defineProperty(video, "currentTime", {
      value: 0,
      writable: true,
      configurable: true,
    });

    fireEvent.loadedMetadata(video);

    expect(video.currentTime).toBe(30);
    expect(play).toHaveBeenCalledTimes(1);
  });

  it("keeps the same video element through a renewal and drops its errors while renewing", () => {
    // Asserts: video node identity across ready → renewing → ready; src at each step; onMediaError call count.
    const onMediaError = vi.fn();
    const { container, rerender } = render(
      <PlayerView
        state={{
          status: "ready",
          title: "Film",
          streamUrl: FIRST_URL,
          startAt: 0,
          resume: false,
          subtitleTracks: [],
          audioTracks: [],
          runtimeSeconds: 5460.5,
          context: MOVIE_CONTEXT,
        }}
        onMediaError={onMediaError}
      />,
    );
    const firstVideo = onlyVideo(container);

    rerender(
      <PlayerView
        state={{
          status: "renewing",
          title: "Film",
          streamUrl: FIRST_URL,
          startAt: 12,
          subtitleTracks: [],
          audioTracks: [],
          runtimeSeconds: 5460.5,
          context: MOVIE_CONTEXT,
        }}
        onMediaError={onMediaError}
      />,
    );
    const renewingVideo = onlyVideo(container);
    fireEvent.error(renewingVideo);

    expect(renewingVideo).toBe(firstVideo);
    expect(renewingVideo.getAttribute("src")).toBe(FIRST_URL);
    expect(onMediaError).not.toHaveBeenCalled();

    rerender(
      <PlayerView
        state={{
          status: "ready",
          title: "Film",
          streamUrl: SECOND_URL,
          startAt: 12,
          resume: true,
          subtitleTracks: [],
          audioTracks: [],
          runtimeSeconds: 5460.5,
          context: MOVIE_CONTEXT,
        }}
        onMediaError={onMediaError}
      />,
    );
    const renewedVideo = onlyVideo(container);

    expect(renewedVideo).toBe(firstVideo);
    expect(renewedVideo.getAttribute("src")).toBe(SECOND_URL);
  });

  it("heads the player with the state's context and leads back to its route, ready and renewing", () => {
    // Asserts: h2 text and the Back link's href in the ready and the renewing state.
    const context: PlaybackContext = {
      name: "The Wench Is Dead",
      seriesTitle: "Inspector Morse",
      episodeLabel: "S4:E1",
      backHref: "#/title/series/series-1",
    };
    const title = "Inspector Morse: The Wench Is Dead";
    const { rerender } = render(
      <PlayerView
        state={{
          status: "ready",
          title,
          streamUrl: FIRST_URL,
          startAt: 0,
          resume: false,
          subtitleTracks: [],
          audioTracks: [],
          runtimeSeconds: 5460.5,
          context,
        }}
      />,
    );

    expect(screen.getByRole("heading", { level: 2 }).textContent).toBe(
      "Inspector Morse · S4:E1 · The Wench Is Dead",
    );
    expect(
      screen.getByRole("link", { name: "Back" }).getAttribute("href"),
    ).toBe("#/title/series/series-1");

    rerender(
      <PlayerView
        state={{
          status: "renewing",
          title,
          streamUrl: FIRST_URL,
          startAt: 12,
          subtitleTracks: [],
          audioTracks: [],
          runtimeSeconds: 5460.5,
          context,
        }}
      />,
    );

    expect(screen.getByRole("heading", { level: 2 }).textContent).toBe(
      "Inspector Morse · S4:E1 · The Wench Is Dead",
    );
    expect(
      screen.getByRole("link", { name: "Back" }).getAttribute("href"),
    ).toBe("#/title/series/series-1");
  });
});

describe("PlayerPage", () => {
  it("loads, plays the stream URL, and swaps in a renewed URL after a media error", async () => {
    // Asserts: status text while loading; video src; createStreamUrl call count; renewed src.
    vi.spyOn(HTMLMediaElement.prototype, "play").mockImplementation(() =>
      Promise.resolve(),
    );
    const { client, createStreamUrl } = resolvingClient();

    const { container } = render(<PlayerPage client={client} item={ITEM} />);

    expect(screen.getByRole("status").textContent).toBe("Loading…");
    await waitFor(() => expect(videoSrc(container)).toBe(FIRST_URL));

    act(() => {
      fireEvent.error(onlyVideo(container));
    });

    await waitFor(() => expect(videoSrc(container)).toBe(SECOND_URL));
    expect(createStreamUrl).toHaveBeenCalledTimes(2);
  });

  it("shows the not-playable alert when the server refuses the title", async () => {
    // Asserts: alert role text.
    const failure = await apiError(409, "not_playable");
    const client = fakeClient({
      getMovie: vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE),
      createStreamUrl: vi
        .fn<ApiClient["createStreamUrl"]>()
        .mockRejectedValue(failure),
    });

    render(<PlayerPage client={client} item={ITEM} />);

    expect((await screen.findByRole("alert")).textContent).toBe(
      ERROR_MESSAGES["not-playable"],
    );
  });

  it("never writes a stream URL to web storage or the console", async () => {
    // Asserts: every localStorage/sessionStorage value; seeded token still stored; console call args.
    localStorage.setItem(DEVICE_TOKEN_KEY, "device-token-seeded");
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    vi.spyOn(HTMLMediaElement.prototype, "play").mockImplementation(() =>
      Promise.resolve(),
    );
    const { client } = resolvingClient();

    const { container } = render(<PlayerPage client={client} item={ITEM} />);
    await waitFor(() => expect(videoSrc(container)).toBe(FIRST_URL));
    act(() => {
      fireEvent.error(onlyVideo(container));
    });
    await waitFor(() => expect(videoSrc(container)).toBe(SECOND_URL));
    fireEvent.loadedMetadata(onlyVideo(container));

    expect(storedValues(localStorage)).toContain("device-token-seeded");
    const leakingValues = [
      ...storedValues(localStorage),
      ...storedValues(sessionStorage),
    ].filter(
      (value) => value.includes(FIRST_URL) || value.includes(SECOND_URL),
    );
    expect(leakingValues).toEqual([]);
    const leakingCalls = spies
      .flatMap((spy) => spy.mock.calls)
      .filter((args) => args.some((arg) => mentionsStreamUrl(arg)));
    expect(leakingCalls).toEqual([]);
  });

  it("plays a title as it opens, and not again when a renewal follows an error while paused", async () => {
    // Asserts: play call count after the first loadedmetadata, then the renewed src and play call count after its loadedmetadata.
    const play = stubPlay();
    const { client } = resolvingClient();

    const { container } = render(<PlayerPage client={client} item={ITEM} />);
    await waitFor(() => expect(videoSrc(container)).toBe(FIRST_URL));
    const video = onlyVideo(container);
    stubVideo(video, { currentTime: 0, paused: true });

    fireEvent.loadedMetadata(video);
    expect(play).toHaveBeenCalledTimes(1);

    // The autoplay was refused or the viewer paused: the error comes while paused.
    stubVideo(video, { currentTime: 42 });
    act(() => {
      fireEvent.error(video);
    });
    await waitFor(() => expect(videoSrc(container)).toBe(SECOND_URL));
    fireEvent.loadedMetadata(onlyVideo(container));

    expect(play).toHaveBeenCalledTimes(1);
  });
});

describe("PlayerPage stalls (#56)", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  /**
   * Moves the fake clock on and lets the requests it starts settle.
   *
   * @param ms - How far.
   */
  async function advance(ms: number): Promise<void> {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(ms);
    });
  }

  it("renews an expired URL and plays on when the video stays stalled for the grace period", async () => {
    // Asserts: src before and after the grace period; createStreamUrl call
    // count; currentTime and play call count after the renewed loadedmetadata.
    const play = stubPlay();
    const { client, createStreamUrl } = resolvingClient();
    const { container } = render(<PlayerPage client={client} item={ITEM} />);
    await waitFor(() => expect(videoSrc(container)).toBe(FIRST_URL));
    vi.useFakeTimers({
      toFake: [
        "setTimeout",
        "clearTimeout",
        "setInterval",
        "clearInterval",
        "Date",
      ],
    });
    // A minute past the first URL's expiresAt (2026-08-14T22:15:00Z).
    vi.setSystemTime(Date.parse("2026-08-14T22:16:00Z"));
    const video = onlyVideo(container);
    stubVideo(video, { currentTime: 0, duration: 5400, paused: true });
    fireEvent.loadedMetadata(video);
    stubVideo(video, { paused: false });
    fireEvent.play(video);
    fireEvent.playing(video);

    // The server dropped the stream; the next range request meets a 403 and
    // this browser only waits, without an error event.
    stubVideo(video, { currentTime: 1234.5 });
    fireEvent(video, new Event("waiting"));
    await advance(STALL_RENEW_MS - 1);
    expect(videoSrc(container)).toBe(FIRST_URL);
    await advance(1);

    expect(videoSrc(container)).toBe(SECOND_URL);
    expect(createStreamUrl).toHaveBeenCalledTimes(2);
    stubVideo(video, { currentTime: 0 });
    fireEvent.loadedMetadata(onlyVideo(container));
    expect(video.currentTime).toBe(1234.5);
    expect(play).toHaveBeenCalledTimes(2);
  });
});

/** The subtitle tracks of {@link SUBTITLED_MOVIE}: one selectable default English track. */
const SUBTITLE_TRACKS: Movie["mediaInfo"]["subtitleTracks"] = [
  {
    source: "embedded",
    id: "sb_en",
    language: "en",
    default: true,
    forced: false,
    hearingImpaired: false,
  },
];

/** {@link MOVIE} with a default subtitle the page should show on its own. */
const SUBTITLED_MOVIE: Movie = {
  ...MOVIE,
  mediaInfo: { ...MOVIE.mediaInfo, subtitleTracks: SUBTITLE_TRACKS },
};

/**
 * The `localStorage` key the subtitle preference lives under, spelled out
 * rather than imported from `subtitlePreference` so this file still loads,
 * and its other tests still run, before that module exists.
 */
const SUBTITLE_PREFERENCE_KEY = "media-player.subtitle-language";

/** The Blob URL the stubbed `URL.createObjectURL` hands out. */
const BLOB_URL = "blob:fixture/page-subtitle";

describe("PlayerView subtitles", () => {
  it("hands its subtitles prop to the player", () => {
    // Asserts: the combobox named Subtitles; the src of the video's one track.
    const { container } = render(
      <PlayerView
        state={{
          status: "ready",
          title: "Film",
          streamUrl: FIRST_URL,
          startAt: 0,
          resume: false,
          subtitleTracks: SUBTITLE_TRACKS,
          audioTracks: [],
          runtimeSeconds: 5460.5,
          context: MOVIE_CONTEXT,
        }}
        subtitles={{
          tracks: SUBTITLE_TRACKS,
          selected: 0,
          onSelect: vi.fn(),
          src: BLOB_URL,
          failed: false,
        }}
      />,
    );

    openPanel();
    expect(screen.getByRole("combobox", { name: "Subtitles" })).toBeDefined();
    const tracks = onlyVideo(container).querySelectorAll("track");
    expect(tracks.length).toBe(1);
    expect(tracks[0]?.getAttribute("src")).toBe(BLOB_URL);
  });
});

describe("PlayerPage subtitles", () => {
  /** jsdom lacks both; kept so they can be put back. */
  const original = {
    create: URL.createObjectURL,
    revoke: URL.revokeObjectURL,
  };

  afterEach(() => {
    URL.createObjectURL = original.create;
    URL.revokeObjectURL = original.revoke;
  });

  it("shows the default subtitle as a track and removes it when Off is chosen, remembering off", async () => {
    // Asserts: the Subtitles combobox; getSubtitle's id; track src; track count and stored preference after Off.
    URL.createObjectURL = vi.fn<typeof URL.createObjectURL>(() => BLOB_URL);
    URL.revokeObjectURL = vi.fn<typeof URL.revokeObjectURL>();
    const getSubtitle = vi
      .fn<ApiClient["getSubtitle"]>()
      .mockResolvedValue("WEBVTT\n");
    const client = fakeClient({
      getMovie: vi
        .fn<ApiClient["getMovie"]>()
        .mockResolvedValue(SUBTITLED_MOVIE),
      createStreamUrl: vi
        .fn<ApiClient["createStreamUrl"]>()
        .mockResolvedValue(stream(FIRST_URL)),
      getSubtitle,
    });

    const { container } = render(<PlayerPage client={client} item={ITEM} />);

    await waitFor(() =>
      expect(container.querySelector("video track")?.getAttribute("src")).toBe(
        BLOB_URL,
      ),
    );
    expect(getSubtitle).toHaveBeenCalledWith("sb_en", expect.any(AbortSignal));
    openPanel();
    const select = screen.getByRole("combobox", { name: "Subtitles" });

    fireEvent.change(select, { target: { value: "" } });

    await waitFor(() =>
      expect(container.querySelectorAll("track").length).toBe(0),
    );
    expect(localStorage.getItem(SUBTITLE_PREFERENCE_KEY)).toBe("off");
  });

  it("keeps the loaded subtitle through a stream URL renewal without fetching it again", async () => {
    // Asserts: track src and the Subtitles combobox while renewing and once renewed; getSubtitle and revokeObjectURL call counts.
    URL.createObjectURL = vi.fn<typeof URL.createObjectURL>(() => BLOB_URL);
    const revokeObjectURL = vi.fn<typeof URL.revokeObjectURL>();
    URL.revokeObjectURL = revokeObjectURL;
    vi.spyOn(HTMLMediaElement.prototype, "play").mockImplementation(() =>
      Promise.resolve(),
    );
    const getSubtitle = vi
      .fn<ApiClient["getSubtitle"]>()
      .mockResolvedValue("WEBVTT\n");
    /** Settles the renewal's stream request when the test says so. */
    let renew: (value: StreamUrl) => void = () => undefined;
    const client = fakeClient({
      getMovie: vi
        .fn<ApiClient["getMovie"]>()
        .mockResolvedValue(SUBTITLED_MOVIE),
      createStreamUrl: vi
        .fn<ApiClient["createStreamUrl"]>()
        .mockResolvedValueOnce(stream(FIRST_URL))
        .mockImplementationOnce(
          () =>
            new Promise<StreamUrl>((resolve) => {
              renew = resolve;
            }),
        ),
      getSubtitle,
    });
    /** The `src` of the one `<track>`, or null when there is none. */
    const trackSrc = (root: HTMLElement): string | null =>
      root.querySelector("video track")?.getAttribute("src") ?? null;

    const { container } = render(<PlayerPage client={client} item={ITEM} />);
    await waitFor(() => expect(trackSrc(container)).toBe(BLOB_URL));

    act(() => {
      fireEvent.error(onlyVideo(container));
    });
    expect(statusTexts()).toContain("Reconnecting…");
    expect(trackSrc(container)).toBe(BLOB_URL);
    openPanel();
    expect(screen.getByRole("combobox", { name: "Subtitles" })).toBeDefined();

    await act(async () => {
      renew(stream(SECOND_URL));
    });

    expect(videoSrc(container)).toBe(SECOND_URL);
    expect(trackSrc(container)).toBe(BLOB_URL);
    openPanel();
    expect(screen.getByRole("combobox", { name: "Subtitles" })).toBeDefined();
    expect(getSubtitle).toHaveBeenCalledTimes(1);
    expect(revokeObjectURL).not.toHaveBeenCalled();
  });
});

/** The audio tracks of {@link DUBBED_MOVIE}: English (the file's default) and German. */
const AUDIO_TRACKS: Movie["mediaInfo"]["audioTracks"] = [
  { index: 1, language: "en", default: true, forced: false, playable: true },
  { index: 2, language: "de", default: false, forced: false, playable: true },
];

/** {@link MOVIE} with two audio tracks for the page to choose between. */
const DUBBED_MOVIE: Movie = {
  ...MOVIE,
  mediaInfo: { ...MOVIE.mediaInfo, audioTracks: AUDIO_TRACKS },
};

/**
 * The `localStorage` key the audio preference lives under, spelled out rather
 * than imported from `audioPreference` so this file still loads, and its other
 * tests still run, before that module exists.
 */
const AUDIO_PREFERENCE_KEY = "media-player.audio-language";

describe("PlayerPage audio", () => {
  it("plays the remembered audio language once metadata loads and remembers a new choice", async () => {
    // Asserts: each browser track's enabled flag and the Audio combobox's value; the stored preference after choosing English.
    localStorage.setItem(AUDIO_PREFERENCE_KEY, "de");
    stubPlay();
    const client = fakeClient({
      getMovie: vi.fn<ApiClient["getMovie"]>().mockResolvedValue(DUBBED_MOVIE),
      createStreamUrl: vi
        .fn<ApiClient["createStreamUrl"]>()
        .mockResolvedValue(stream(FIRST_URL)),
    });
    const { container } = render(<PlayerPage client={client} item={ITEM} />);
    await waitFor(() => expect(videoSrc(container)).toBe(FIRST_URL));
    const video = onlyVideo(container);
    // Safari's AudioTrackList, starting on the file's default track.
    const browserTracks = [{ enabled: true }, { enabled: false }];
    Object.defineProperty(video, "audioTracks", {
      value: browserTracks,
      configurable: true,
    });

    fireEvent.loadedMetadata(video);

    expect(browserTracks.map((entry) => entry.enabled)).toEqual([false, true]);
    openPanel();
    const select = screen.getByRole<HTMLSelectElement>("combobox", {
      name: "Audio",
    });
    expect(select.value).toBe("1");

    fireEvent.change(select, { target: { value: "0" } });

    expect(localStorage.getItem(AUDIO_PREFERENCE_KEY)).toBe("en");
    await waitFor(() =>
      expect(browserTracks.map((entry) => entry.enabled)).toEqual([
        true,
        false,
      ]),
    );
  });
});

/**
 * Gives `video` writable own media properties. jsdom plays nothing, keeps
 * `duration` NaN and `paused` true; own properties let the test say where
 * playback is.
 *
 * @param video - The element under test.
 * @param values - The properties to set.
 */
function stubVideo(
  video: HTMLVideoElement,
  values: { currentTime?: number; duration?: number; paused?: boolean },
): void {
  for (const [name, value] of Object.entries(values)) {
    Object.defineProperty(video, name, {
      value,
      writable: true,
      configurable: true,
    });
  }
}

describe("PlayerView progress samples", () => {
  it("hands onSample to the player while ready and while renewing", () => {
    // Asserts: onSample's samples after a pause while ready and a seeked while renewing.
    stubPlay();
    const onSample = vi.fn<(sample: PlaybackSample) => void>();
    const ready: PlaybackState = {
      status: "ready",
      title: "Film",
      streamUrl: FIRST_URL,
      startAt: 0,
      resume: false,
      subtitleTracks: [],
      audioTracks: [],
      runtimeSeconds: 5460.5,
      context: MOVIE_CONTEXT,
    };
    const { container, rerender } = render(
      <PlayerView state={ready} onSample={onSample} />,
    );
    const video = onlyVideo(container);
    stubVideo(video, { currentTime: 70, duration: 5400 });
    fireEvent.loadedMetadata(video);

    fireEvent.pause(video);
    rerender(
      <PlayerView
        state={{
          status: "renewing",
          title: "Film",
          streamUrl: FIRST_URL,
          startAt: 70,
          subtitleTracks: [],
          audioTracks: [],
          runtimeSeconds: 5460.5,
          context: MOVIE_CONTEXT,
        }}
        onSample={onSample}
      />,
    );
    stubVideo(video, { currentTime: 95 });
    fireEvent.seeked(video);

    expect(onSample.mock.calls.map(([sample]) => sample)).toEqual([
      { reason: "pause", positionSeconds: 70, durationSeconds: 5400 },
      { reason: "seeked", positionSeconds: 95, durationSeconds: 5400 },
    ]);
  });
});

/** The device token the end-to-end progress tests' client sends. */
const PAGE_TOKEN = "device-token-progress";

/**
 * A stand-in server for {@link ITEM}: its metadata, {@link FIRST_URL}, and
 * every progress `PUT` answered with `putStatus`.
 *
 * @param putStatus - 200 to store each update, or an error status.
 * @returns The fetch mock.
 */
function progressServer(putStatus: number) {
  return vi.fn<typeof fetch>(async (input, init) => {
    const url = urlOf(input);
    if (init?.method === "PUT") {
      return putStatus === 200
        ? jsonResponse(200, {
            itemType: "movie",
            itemId: "42",
            positionSeconds: 5400,
            durationSeconds: 5460.5,
            completed: false,
            updatedAt: "2026-08-14T20:15:00Z",
          })
        : jsonResponse(putStatus, {
            code: "internal",
            message: "server text",
          });
    }
    if (url === "/api/v1/movies/42") {
      return jsonResponse(200, MOVIE);
    }
    if (url === "/api/v1/items/movie/42/stream-url") {
      return jsonResponse(200, stream(FIRST_URL));
    }
    return jsonResponse(404, { code: "not_found", message: "no such route" });
  });
}

/**
 * The `PUT` requests a fetch mock saw.
 *
 * @param fetchMock - The mock.
 * @returns Each `PUT`'s URL and body text.
 */
function putsOf(
  fetchMock: ReturnType<typeof progressServer>,
): { url: string; body: unknown }[] {
  return fetchMock.mock.calls
    .filter(([, init]) => init?.method === "PUT")
    .map(([input, init]) => ({ url: urlOf(input), body: init?.body }));
}

describe("PlayerPage progress", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  /**
   * Renders the page against `fetchMock` through the real client, waits for
   * the video, then switches to fake timers and loads its metadata at
   * `currentTime` with an element `duration` of 5400 s unless given, playing.
   *
   * @param fetchMock - The stand-in server.
   * @param currentTime - Where the element is when sampled.
   * @param duration - The element's own duration, in seconds.
   * @returns The `render` result and the video.
   */
  async function renderPlaying(
    fetchMock: ReturnType<typeof progressServer>,
    currentTime: number,
    duration = 5400,
  ) {
    stubPlay();
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => PAGE_TOKEN,
    });
    const rendered = render(<PlayerPage client={client} item={ITEM} />);
    await waitFor(() => expect(videoSrc(rendered.container)).toBe(FIRST_URL));
    vi.useFakeTimers({
      toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"],
    });
    const video = onlyVideo(rendered.container);
    stubVideo(video, { currentTime, duration, paused: true });
    fireEvent.loadedMetadata(video);
    stubVideo(video, { paused: false });
    fireEvent.play(video);
    return { ...rendered, video };
  }

  /**
   * Moves the fake clock on and lets the requests it starts settle.
   *
   * @param ms - How far.
   */
  async function advance(ms: number): Promise<void> {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(ms);
    });
  }

  it("puts the clamped position to the progress route after ten seconds of playback, never sending the stream URL", async () => {
    // Asserts: PUT count; its URL and JSON body; no request URL or body holds the stream URL.
    const fetchMock = progressServer(200);
    await renderPlaying(fetchMock, 5401.25);

    await advance(10_000);

    const puts = putsOf(fetchMock);
    expect(puts).toHaveLength(1);
    expect(puts[0]?.url).toBe("/api/v1/progress/movie/42");
    expect(typeof puts[0]?.body).toBe("string");
    expect(JSON.parse(puts[0]?.body as string)).toEqual({
      positionSeconds: 5400,
      writtenAt: ANY_WRITTEN_AT,
    });
    const leaking = fetchMock.mock.calls.filter(
      ([input, init]) =>
        urlOf(input).includes(FIRST_URL) ||
        (typeof init?.body === "string" && init.body.includes(FIRST_URL)),
    );
    expect(leaking).toEqual([]);
  });

  it("keeps playing without an alert or a log when the progress update fails, and tries again at the next tick", async () => {
    // Asserts: PUT count after 10 s and 20 s; no alert; video src; console call count.
    const fetchMock = progressServer(500);
    const { container } = await renderPlaying(fetchMock, 120);
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );

    await advance(10_000);
    expect(putsOf(fetchMock)).toHaveLength(1);
    await advance(10_000);
    expect(putsOf(fetchMock)).toHaveLength(2);

    expect(screen.queryByRole("alert")).toBeNull();
    expect(videoSrc(container)).toBe(FIRST_URL);
    expect(spies.flatMap((spy) => spy.mock.calls)).toEqual([]);
  });

  it("clamps the ended update to the probed runtime when the element reports a longer duration", async () => {
    // Asserts: PUT count; its JSON body (positionSeconds the probed runtime, completed true).
    const fetchMock = progressServer(200);
    const { video } = await renderPlaying(fetchMock, 5461.75, 5461.75);

    stubVideo(video, { paused: true });
    fireEvent.ended(video);
    await advance(0);

    const puts = putsOf(fetchMock);
    expect(puts).toHaveLength(1);
    expect(JSON.parse(puts[0]?.body as string)).toEqual({
      positionSeconds: 5460.5,
      completed: true,
      writtenAt: ANY_WRITTEN_AT,
    });
  });
});

/** {@link MOVIE} with saved, unfinished progress half an hour in. */
const STARTED_MOVIE: Movie = {
  ...MOVIE,
  progress: {
    itemType: "movie",
    itemId: "42",
    positionSeconds: 1830.25,
    durationSeconds: 5460.5,
    completed: false,
    updatedAt: "2026-08-14T20:15:00Z",
  },
};

describe("PlayerPage start", () => {
  it.each([
    { label: "no start", start: undefined, currentTime: 1830.25 },
    { label: "start begin", start: "begin", currentTime: 0 },
  ] as const)(
    "seeks to $currentTime on loadedmetadata with $label",
    async ({ start, currentTime }) => {
      // Asserts: the video's currentTime after loadedmetadata.
      stubPlay();
      const client = fakeClient({
        getMovie: vi
          .fn<ApiClient["getMovie"]>()
          .mockResolvedValue(STARTED_MOVIE),
        createStreamUrl: vi
          .fn<ApiClient["createStreamUrl"]>()
          .mockResolvedValue(stream(FIRST_URL)),
      });
      const { container } = render(
        <PlayerPage client={client} item={ITEM} start={start} />,
      );
      await waitFor(() => expect(videoSrc(container)).toBe(FIRST_URL));
      const video = onlyVideo(container);
      stubVideo(video, { currentTime: 0 });

      fireEvent.loadedMetadata(video);

      expect(video.currentTime).toBe(currentTime);
    },
  );
});

/** An episode as `getEpisode` answers it. */
type Episode = components["schemas"]["Episode"];

/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];

/** The episode item the next-episode tests play. */
const EPISODE_ITEM: PlaybackItem = { type: "episode", id: "e-11" };

/** S1:E1 of series `s-7`, as `getEpisode` answers it. */
const EPISODE: Episode = {
  id: "e-11",
  seriesId: "s-7",
  seasonId: "season-1",
  seasonNumber: 1,
  episodeNumber: 1,
  title: "The Dead of Jericho",
  seriesTitle: "Inspector Morse",
  mediaInfo: MOVIE.mediaInfo,
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** Series `s-7`: season 1 holding {@link EPISODE} and then e-12, framed. */
const SERIES: Series = {
  id: "s-7",
  libraryId: "lib-1",
  title: "Inspector Morse",
  seasonCount: 1,
  episodeCount: 2,
  seasons: [
    {
      id: "season-1",
      seriesId: "s-7",
      number: 1,
      numberingMode: "season-relative",
      episodeCount: 2,
      episodes: [
        {
          id: "e-11",
          seriesId: "s-7",
          seasonId: "season-1",
          seasonNumber: 1,
          episodeNumber: 1,
          title: "The Dead of Jericho",
        },
        {
          id: "e-12",
          seriesId: "s-7",
          seasonId: "season-1",
          seasonNumber: 1,
          episodeNumber: 2,
          title: "The Silent World of Nicholas Quinn",
          imageId: "img-e-12",
        },
      ],
    },
  ],
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** The next episode a player is handed in the `PlayerView` test. */
const NEXT: NextUp = {
  id: "e-12",
  title: "The Silent World of Nicholas Quinn",
  episodeLabel: "S1:E2",
  href: "#/play/episode/e-12",
};

/**
 * The `href` of the link named `Next episode`, or null when there is none.
 *
 * @returns The link's `href`.
 */
function nextEpisodeHref(): string | null {
  return (
    screen
      .queryByRole("link", { name: "Next episode" })
      ?.getAttribute("href") ?? null
  );
}

/** Lets pending promise callbacks run, inside `act`. */
async function settle(): Promise<void> {
  await act(async () => {
    await Promise.resolve();
  });
}

describe("PlayerView next episode", () => {
  it("hands next to the player while ready and while renewing", () => {
    // Asserts: the Next episode link's href ready, renewing, and without next.
    const ready: PlaybackState = {
      status: "ready",
      title: "Inspector Morse: The Dead of Jericho",
      streamUrl: FIRST_URL,
      startAt: 0,
      resume: false,
      subtitleTracks: [],
      audioTracks: [],
      runtimeSeconds: 5460.5,
      context: MOVIE_CONTEXT,
    };
    const { rerender } = render(<PlayerView state={ready} next={NEXT} />);
    expect(nextEpisodeHref()).toBe(NEXT.href);

    rerender(
      <PlayerView
        state={{
          status: "renewing",
          title: ready.title,
          streamUrl: FIRST_URL,
          startAt: 12,
          subtitleTracks: [],
          audioTracks: [],
          runtimeSeconds: 5460.5,
          context: MOVIE_CONTEXT,
        }}
        next={NEXT}
      />,
    );
    expect(nextEpisodeHref()).toBe(NEXT.href);

    rerender(<PlayerView state={ready} />);
    expect(nextEpisodeHref()).toBeNull();
  });
});

describe("PlayerPage next episode", () => {
  it("looks up an episode's series and offers the episode after it", async () => {
    // Asserts: getSeries call count and arguments; the Next episode link's href.
    const getSeries = vi.fn<ApiClient["getSeries"]>().mockResolvedValue(SERIES);
    const client = fakeClient({
      getEpisode: vi.fn<ApiClient["getEpisode"]>().mockResolvedValue(EPISODE),
      createStreamUrl: vi
        .fn<ApiClient["createStreamUrl"]>()
        .mockResolvedValue(stream(FIRST_URL)),
      getSeries,
      imageUrl: (id) => `/img/${id}`,
    });

    render(<PlayerPage client={client} item={EPISODE_ITEM} />);

    const link = await screen.findByRole("link", { name: "Next episode" });
    expect(link.getAttribute("href")).toBe("#/play/episode/e-12");
    expect(getSeries).toHaveBeenCalledTimes(1);
    expect(getSeries).toHaveBeenCalledWith("s-7", expect.any(AbortSignal));
  });

  it("looks nothing up for a movie and offers no next episode", async () => {
    // Asserts: getSeries call count; the Next episode link's absence.
    const getSeries = vi.fn<ApiClient["getSeries"]>();
    const client = fakeClient({
      getMovie: vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE),
      createStreamUrl: vi
        .fn<ApiClient["createStreamUrl"]>()
        .mockResolvedValue(stream(FIRST_URL)),
      getSeries,
    });

    const { container } = render(<PlayerPage client={client} item={ITEM} />);
    await waitFor(() => expect(videoSrc(container)).toBe(FIRST_URL));
    await settle();

    expect(getSeries).not.toHaveBeenCalled();
    expect(nextEpisodeHref()).toBeNull();
  });

  it("still plays, quietly and without a next episode, when the series lookup fails", async () => {
    // Asserts: the video's src; no alert; no Next episode link; console call count.
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    const getSeries = vi
      .fn<ApiClient["getSeries"]>()
      .mockRejectedValue(new TypeError("Failed to fetch"));
    const client = fakeClient({
      getEpisode: vi.fn<ApiClient["getEpisode"]>().mockResolvedValue(EPISODE),
      createStreamUrl: vi
        .fn<ApiClient["createStreamUrl"]>()
        .mockResolvedValue(stream(FIRST_URL)),
      getSeries,
    });

    const { container } = render(
      <PlayerPage client={client} item={EPISODE_ITEM} />,
    );
    await waitFor(() => expect(videoSrc(container)).toBe(FIRST_URL));
    await waitFor(() => expect(getSeries).toHaveBeenCalledTimes(1));
    await settle();

    expect(videoSrc(container)).toBe(FIRST_URL);
    expect(screen.queryByRole("alert")).toBeNull();
    expect(nextEpisodeHref()).toBeNull();
    expect(spies.flatMap((spy) => spy.mock.calls)).toEqual([]);
  });
});

/** A progress record as `upsertProgress` answers it. */
type Progress = components["schemas"]["Progress"];

/** S1:E2 of series `s-7`, the episode after {@link EPISODE}. */
const NEXT_EPISODE: Episode = {
  ...EPISODE,
  id: "e-12",
  episodeNumber: 2,
  title: "The Silent World of Nicholas Quinn",
};

/** The item of {@link NEXT_EPISODE}. */
const NEXT_EPISODE_ITEM: PlaybackItem = { type: "episode", id: "e-12" };

/** `MediaError.MEDIA_ERR_NETWORK`: a failed fetch, which a renewal may fix. */
const MEDIA_ERR_NETWORK = 2;

/** `MediaError.MEDIA_ERR_DECODE`: a broken file, which no renewal can fix. */
const MEDIA_ERR_DECODE = 3;

describe("PlayerPage on a shared video (#129)", () => {
  /**
   * The `load()` stand-in: the release under test calls it, and `cleanup()`
   * unmounts the provider, which calls it too (#121), after every assertion.
   */
  let loads: MediaLoad;

  beforeEach(() => {
    loads = stubMediaLoad();
    // The player pauses the provider's element as it leaves (#120).
    stubMediaPause();
  });

  /**
   * Renders the page for `item` under a provider, keyed by the item as the
   * app's play route does.
   *
   * @param client - The API client.
   * @param item - The title to play.
   * @returns The `render` result and a `showItem` that renders the page for
   *   another item under the same provider.
   */
  function renderShared(client: ApiClient, item: PlaybackItem) {
    /**
     * The play route's tree for one item.
     *
     * @param shown - The title to play.
     * @returns The provider around the keyed page.
     */
    const tree = (shown: PlaybackItem) => (
      <SharedVideoProvider>
        <PlayerPage
          key={`${shown.type}/${shown.id}`}
          client={client}
          item={shown}
        />
      </SharedVideoProvider>
    );
    const rendered = render(tree(item));
    /**
     * Hands the play route over to `next`, as Up next does.
     *
     * @param next - The next title.
     */
    const showItem = (next: PlaybackItem): void => {
      rendered.rerender(tree(next));
    };
    return { ...rendered, showItem };
  }

  /**
   * Fails the element with `code`, as a browser does: jsdom has no
   * `MediaError`, so `error` is stubbed as an own property first.
   *
   * @param video - The element.
   * @param code - The `MediaError` code.
   */
  function failMedia(video: HTMLVideoElement, code: number): void {
    Object.defineProperty(video, "error", {
      value: { code },
      configurable: true,
    });
    act(() => {
      fireEvent.error(video);
    });
  }

  it("takes the stream URL off the element at once when a decode error shows the alert", async () => {
    // Asserts: the alert's text; the element's src attribute; each load() call's element and src at the call.
    const { client } = resolvingClient();
    const { container } = renderShared(client, ITEM);
    await waitFor(() => expect(videoSrc(container)).toBe(FIRST_URL));
    const video = onlyVideo(container);
    stubVideo(video, { currentTime: 42 });

    failMedia(video, MEDIA_ERR_DECODE);

    expect(screen.getByRole("alert").textContent).toBe(ERROR_MESSAGES.failed);
    expect(video.hasAttribute("src"), "the src attribute").toBe(false);
    expect(loads.calls).toEqual([{ element: video, src: null }]);
  });

  it("takes the stream URL off the element at once when a renewal fails", async () => {
    // Asserts: the alert's text; createStreamUrl's call count; the element's src attribute; each load() call's element and src.
    const createStreamUrl = vi
      .fn<ApiClient["createStreamUrl"]>()
      .mockResolvedValueOnce(stream(FIRST_URL))
      .mockRejectedValueOnce(new TypeError("Failed to fetch"));
    const client = fakeClient({
      getMovie: vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE),
      createStreamUrl,
    });
    const { container } = renderShared(client, ITEM);
    await waitFor(() => expect(videoSrc(container)).toBe(FIRST_URL));
    const video = onlyVideo(container);
    stubVideo(video, { currentTime: 42 });

    failMedia(video, MEDIA_ERR_NETWORK);

    expect(
      (await screen.findByRole("alert")).textContent,
      "the alert after the failed renewal",
    ).toBe(ERROR_MESSAGES.failed);
    expect(createStreamUrl).toHaveBeenCalledTimes(2);
    expect(video.hasAttribute("src"), "the src attribute").toBe(false);
    expect(loads.calls).toEqual([{ element: video, src: null }]);
  });

  it("records the unmount sample at the real position before the release resets it", async () => {
    // Asserts: each upsertProgress call's positionSeconds and keepalive; each load() call's element and src; the progress call's order against load()'s.
    stubPlay();
    const upsertProgress = vi
      .fn<ApiClient["upsertProgress"]>()
      .mockResolvedValue({
        itemType: "movie",
        itemId: "42",
        positionSeconds: 123,
        durationSeconds: 5460.5,
        completed: false,
        updatedAt: "2026-08-14T20:15:00Z",
      } satisfies Progress);
    const client = fakeClient({
      getMovie: vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE),
      createStreamUrl: vi
        .fn<ApiClient["createStreamUrl"]>()
        .mockResolvedValue(stream(FIRST_URL)),
      upsertProgress,
    });
    const { container } = renderShared(client, ITEM);
    await waitFor(() => expect(videoSrc(container)).toBe(FIRST_URL));
    const video = onlyVideo(container);
    stubVideo(video, { currentTime: 0, duration: 5400 });
    fireEvent.loadedMetadata(video);
    // Writable, so the load() stand-in's reset to 0 lands.
    stubVideo(video, { currentTime: 123 });

    failMedia(video, MEDIA_ERR_DECODE);

    expect(
      upsertProgress.mock.calls.map(([, , update, options]) => ({
        positionSeconds: update.positionSeconds,
        keepalive: options?.keepalive,
      })),
      "the progress updates sent",
    ).toEqual([{ positionSeconds: 123, keepalive: true }]);
    expect(loads.calls).toEqual([{ element: video, src: null }]);
    const putOrder = upsertProgress.mock.invocationCallOrder[0] ?? Infinity;
    const loadOrder = loads.load.mock.invocationCallOrder[0] ?? -Infinity;
    expect(
      putOrder,
      "the unmount sample's call order against load()'s",
    ).toBeLessThan(loadOrder);
  });

  /**
   * A client for a run of two episodes: {@link EPISODE} streams
   * {@link FIRST_URL}, {@link NEXT_EPISODE} {@link SECOND_URL} or, given
   * `failNext`, a rejection.
   *
   * @param failNext - Whether the next episode's stream request rejects.
   * @returns The client.
   */
  function episodesClient(failNext: boolean): ApiClient {
    return fakeClient({
      getEpisode: vi.fn<ApiClient["getEpisode"]>((id) =>
        Promise.resolve(id === NEXT_EPISODE.id ? NEXT_EPISODE : EPISODE),
      ),
      createStreamUrl: vi.fn<ApiClient["createStreamUrl"]>((_type, id) => {
        if (id !== NEXT_EPISODE.id) {
          return Promise.resolve(stream(FIRST_URL));
        }
        return failNext
          ? Promise.reject(new TypeError("Failed to fetch"))
          : Promise.resolve(stream(SECOND_URL));
      }),
      getSeries: vi.fn<ApiClient["getSeries"]>().mockResolvedValue(SERIES),
      imageUrl: (id) => `/img/${id}`,
    });
  }

  it("neither clears nor reloads the element when the hand-over's next episode loads", async () => {
    // Asserts: the load() calls across the hand-over; the element's src once the next episode is ready; no alert.
    const { container, showItem } = renderShared(
      episodesClient(false),
      EPISODE_ITEM,
    );
    await waitFor(() => expect(videoSrc(container)).toBe(FIRST_URL));
    const video = onlyVideo(container);

    showItem(NEXT_EPISODE_ITEM);
    await waitFor(() => expect(videoSrc(container)).toBe(SECOND_URL));
    await settle();

    expect(loads.calls, "load() calls across the hand-over").toEqual([]);
    expect(video.getAttribute("src"), "the src attribute").toBe(SECOND_URL);
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("takes the previous episode's stream URL off the element at once when the hand-over's next episode fails", async () => {
    // Asserts: the alert's text; the element's src attribute; each load() call's element and src.
    const { container, showItem } = renderShared(
      episodesClient(true),
      EPISODE_ITEM,
    );
    await waitFor(() => expect(videoSrc(container)).toBe(FIRST_URL));
    const video = onlyVideo(container);

    showItem(NEXT_EPISODE_ITEM);

    expect(
      (await screen.findByRole("alert")).textContent,
      "the alert for the next episode",
    ).toBe(ERROR_MESSAGES.failed);
    expect(video.hasAttribute("src"), "the src attribute").toBe(false);
    expect(loads.calls).toEqual([{ element: video, src: null }]);
  });
});
