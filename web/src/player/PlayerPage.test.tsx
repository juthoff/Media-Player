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
import { afterEach, describe, expect, it, vi } from "vitest";

import { type ApiClient, ApiError, createApiClient } from "../api/client";
import { DEVICE_TOKEN_KEY } from "../api/deviceToken";
import { fakeClient } from "../api/fakeClient";
import { PlayerPage, PlayerView } from "./PlayerPage";
import type {
  PlaybackContext,
  PlaybackErrorKind,
  PlaybackItem,
} from "./usePlayback";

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
 * The fake clients' pairing calls: the player never pairs,
 * so a call fails the test.
 *
 * @returns A rejection naming the unexpected call.
 */
function playerNeverPairs(): Promise<never> {
  return Promise.reject(new Error("the player must not pair"));
}

/**
 * Builds a client whose calls resolve at once: the movie, then
 * {@link FIRST_URL}, then {@link SECOND_URL} on the next stream request.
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
  const client: ApiClient = {
    ...fakeClient(),
    getMovie: vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE),
    getEpisode: vi
      .fn<ApiClient["getEpisode"]>()
      .mockRejectedValue(new Error("not an episode test")),
    createStreamUrl,
    getSubtitle: vi
      .fn<ApiClient["getSubtitle"]>()
      .mockRejectedValue(new Error("MOVIE has no subtitle tracks")),
    claimPairing: playerNeverPairs,
    startPairing: playerNeverPairs,
    issuePairing: playerNeverPairs,
  };
  return { client, createStreamUrl };
}

/**
 * Produces a real `ApiError` with the given status by running the real client
 * against a fake `fetch`, so the test does not depend on the error's
 * constructor.
 *
 * @param status - The HTTP status the fake server answers.
 * @param code - The error code in the body.
 * @returns The `ApiError` the client rejected with.
 */
async function apiError(status: number, code: string): Promise<ApiError> {
  const client = createApiClient({
    fetch: async () =>
      new Response(JSON.stringify({ code, message: "server text" }), {
        status,
        headers: { "Content-Type": "application/json" },
      }),
    getToken: () => "test-token",
  });
  try {
    await client.getMovie("x");
  } catch (error) {
    if (error instanceof ApiError) {
      return error;
    }
    throw error;
  }
  throw new Error(`expected an ApiError for status ${status}`);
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
          context: MOVIE_CONTEXT,
        }}
      />,
    );

    expect(onlyVideo(container).getAttribute("src")).toBe(FIRST_URL);
    expect(statusTexts()).toContain("Reconnecting…");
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
    const client: ApiClient = {
      ...fakeClient(),
      getMovie: vi.fn<ApiClient["getMovie"]>().mockResolvedValue(MOVIE),
      getEpisode: vi
        .fn<ApiClient["getEpisode"]>()
        .mockRejectedValue(new Error("not an episode test")),
      createStreamUrl: vi
        .fn<ApiClient["createStreamUrl"]>()
        .mockRejectedValue(failure),
      getSubtitle: vi
        .fn<ApiClient["getSubtitle"]>()
        .mockRejectedValue(new Error("MOVIE has no subtitle tracks")),
      claimPairing: playerNeverPairs,
      startPairing: playerNeverPairs,
      issuePairing: playerNeverPairs,
    };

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
    const client: ApiClient = {
      ...fakeClient(),
      getMovie: vi
        .fn<ApiClient["getMovie"]>()
        .mockResolvedValue(SUBTITLED_MOVIE),
      getEpisode: vi
        .fn<ApiClient["getEpisode"]>()
        .mockRejectedValue(new Error("not an episode test")),
      createStreamUrl: vi
        .fn<ApiClient["createStreamUrl"]>()
        .mockResolvedValue(stream(FIRST_URL)),
      getSubtitle,
      claimPairing: playerNeverPairs,
      startPairing: playerNeverPairs,
      issuePairing: playerNeverPairs,
    };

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
    const client: ApiClient = {
      ...fakeClient(),
      getMovie: vi
        .fn<ApiClient["getMovie"]>()
        .mockResolvedValue(SUBTITLED_MOVIE),
      getEpisode: vi
        .fn<ApiClient["getEpisode"]>()
        .mockRejectedValue(new Error("not an episode test")),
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
      claimPairing: playerNeverPairs,
      startPairing: playerNeverPairs,
      issuePairing: playerNeverPairs,
    };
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
    const client: ApiClient = {
      ...fakeClient(),
      getMovie: vi.fn<ApiClient["getMovie"]>().mockResolvedValue(DUBBED_MOVIE),
      getEpisode: vi
        .fn<ApiClient["getEpisode"]>()
        .mockRejectedValue(new Error("not an episode test")),
      createStreamUrl: vi
        .fn<ApiClient["createStreamUrl"]>()
        .mockResolvedValue(stream(FIRST_URL)),
      getSubtitle: vi
        .fn<ApiClient["getSubtitle"]>()
        .mockRejectedValue(new Error("DUBBED_MOVIE has no subtitle tracks")),
      claimPairing: playerNeverPairs,
      startPairing: playerNeverPairs,
      issuePairing: playerNeverPairs,
    };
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
