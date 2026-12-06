/**
 * Tests for `usePlayback`, the hook that turns an item to play into the title
 * and signed stream URL the player needs, and renews the URL when the media
 * element gives up on it.
 *
 * The client is a fake whose every call returns a promise the test settles by
 * hand, so ordering and in-flight states are observable.
 *
 * Scenarios and the attributes each one checks:
 * 1. Metadata and stream URL are requested together: `state.status` before
 *    anything settles, the number of calls to `getMovie` and `createStreamUrl`
 *    before either resolves, their arguments including an `AbortSignal`, and
 *    the number of calls to `getEpisode`.
 * 2. Both answers make the state ready: `state` equals `ready` with the
 *    movie's title, the stream `url`, `startAt` 0 and `resume` false.
 * 3. An episode is read with `getEpisode`, whichever answer comes first: the
 *    calls to `getEpisode` / `getMovie`, `createStreamUrl`'s arguments, and
 *    `state.status`, `state.streamUrl` and that `state.title` holds the
 *    episode title.
 * 4. A media error renews the URL from where playback stopped: `state` while
 *    renewing (old URL, `startAt`), the number of `createStreamUrl` calls, and
 *    `state` once renewed (new URL, `startAt`, `resume` true).
 * 5. A second media error before the renewed URL loaded gives up: `state`
 *    equals `error` / `failed`, and `createStreamUrl` is not called a third time.
 * 6. `onMediaLoaded` resets that cap: after it, another media error makes the
 *    state `renewing` and a third `createStreamUrl` call, then `ready`.
 * 7. Failures of the first load map to a kind: `state` for an `ApiError` 401,
 *    404, 409 and 500 from `createStreamUrl`, a 404 from `getMovie`, and a
 *    non-`ApiError` rejection.
 * 8. Failures of a renewal map the same way: `state` for an `ApiError` 401 and
 *    409 from the renewing `createStreamUrl`.
 * 9. Unmounting mid-request cancels it quietly: the `aborted` flag of both
 *    signals, and the number of `console.error` calls after the requests
 *    settle late.
 * 10. A new item replaces the old one: `state.status` right after the change,
 *     the ids the new calls carry, and `state` after the old item's answers
 *     arrive late.
 * 11. A decode error is not renewed: `state` equals `error` / `failed` and the
 *     number of `createStreamUrl` calls stays 1.
 * 12. An aborted fetch (`MEDIA_ERR_ABORTED`) is ignored: `state` is still the
 *     same `ready` and the number of `createStreamUrl` calls stays 1.
 * 13. An error within a second of the previous renewal's position gives up,
 *     even after `onMediaLoaded`: `state` equals `error` / `failed` and the
 *     number of `createStreamUrl` calls stays 2.
 * 14. A renewal resumes only if the element was playing: the renewed `state`'s
 *     `resume` for `playing: false` and `playing: true`.
 * 15. An answer without a usable `url` fails: `state` equals `error` /
 *     `failed` for a missing and an empty `url`, on the first load and on a
 *     renewal.
 * 16. A failed metadata request aborts the pending stream request: the
 *     `aborted` flag of `createStreamUrl`'s signal, and `state` equals
 *     `error` / `not-found`.
 * 17. A new item forgets the previous item's renewal position: `state` and the
 *     number of `createStreamUrl` calls after an error at that same position on
 *     the new item.
 * 18. The ready state carries the title's subtitle tracks: `state.subtitleTracks`
 *     is the very array of the movie's and of the episode's
 *     `mediaInfo.subtitleTracks`.
 * 19. A renewal keeps the same subtitle tracks: `state.subtitleTracks` while
 *     renewing and once renewed is the identical array.
 * 20. The ready state carries the title's audio tracks: `state.audioTracks`
 *     is the very array of the movie's and of the episode's
 *     `mediaInfo.audioTracks`.
 * 21. A renewal keeps the same audio tracks: `state.audioTracks` while
 *     renewing and once renewed is the identical array.
 * 22. A movie plays under its own name and leads back to its detail (#1308):
 *     `state.context` equals `name` the movie's title, `seriesTitle` and
 *     `episodeLabel` null, `backHref` `#/title/movie/42`.
 * 23. An episode plays under its series, label and name and leads back to its
 *     series: `state.context` equals `name` the episode's title,
 *     `seriesTitle`, `episodeLabel` `S4:E1`, `backHref`
 *     `#/title/series/series-1` and `seriesId` `series-1` (#1310);
 *     `state.title` is unchanged.
 * 24. The back route percent-encodes the id: `state.context.backHref` for a
 *     movie id and a series id holding a slash.
 * 25. A renewal carries the context unchanged: `state.context` while renewing
 *     and once renewed.
 * 26. The first load starts where the household left off (#1309): the ready
 *     `state.startAt` per `start` (absent, `resume`, `begin`) and per answer
 *     (a movie and an episode with unfinished progress, completed progress,
 *     no progress), and `state.resume` (false).
 * 27. A renewal still resumes from the element's position, not the saved one:
 *     the first ready `startAt` (the saved position), then `startAt` while
 *     renewing and once renewed (the error's `currentTime`).
 * 28. Changing only `start` for the same item does not reload: the number of
 *     `getMovie` and `createStreamUrl` calls and `state.status` after a
 *     rerender from `resume` to `begin`.
 * 29. The context carries what the next episode is looked up by (#1310):
 *     `state.context.seriesId`, raw and unencoded, for an episode whose
 *     series id holds a slash, and no `seriesId` key at all for a movie.
 * 30. `start` is read when the load lands: the ready `state.startAt` after a
 *     rerender from `resume` to `begin` while both requests were pending, and
 *     the number of `getMovie` calls.
 * 31. A saved position that is not a finite number, or is below zero, starts
 *     over: the ready `state.startAt` and `resume` for Infinity, NaN and -5.
 *
 * 32. The ready state carries the title's probed runtime (#1333):
 *     `state.runtimeSeconds` equals the movie's and the episode's
 *     `mediaInfo.durationSeconds`.
 * 33. A renewal carries the probed runtime unchanged: `state.runtimeSeconds`
 *     while renewing and once renewed.
 * 34. A 401 that is not the server's own (a proxy's, whose body carries no
 *     `unauthorized` code, #1331) is an ordinary failure, not an unpairing:
 *     `state` equals `error` / `failed` for such a 401 from the first stream
 *     URL request and from a renewal.
 *
 * Every full-state `toEqual` above also expects `audioTracks: []`, the
 * fixtures' empty list, `runtimeSeconds` 5460.5, the fixtures' probed
 * runtime, and the movie's `context`.
 *
 * Out of scope: rendering (see `PlayerPage.test.tsx`), and the HTTP mapping of
 * errors, which `api/client.test.ts` covers; the `ApiError`s here are produced
 * by the real client over a fake `fetch` so their shape stays the client's.
 */
import type { components } from "@media-player/api-client";
import { act, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { type ApiClient, ApiError, createApiClient } from "../api/client";
import { fakeClient as unexpectedClient } from "../api/fakeClient";
import type { PlayStart } from "../route";
import {
  type PlaybackContext,
  type PlaybackItem,
  usePlayback,
} from "./usePlayback";

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];

/** An episode as `getEpisode` answers it. */
type Episode = components["schemas"]["Episode"];

/** A signed stream URL as `createStreamUrl` answers it. */
type StreamUrl = components["schemas"]["StreamUrl"];

/** A promise together with the functions that settle it. */
interface Deferred<T> {
  /** The pending promise handed to the hook. */
  promise: Promise<T>;
  /** Fulfils {@link Deferred.promise} with a value. */
  resolve: (value: T) => void;
  /** Rejects {@link Deferred.promise} with a reason. */
  reject: (reason: unknown) => void;
}

/**
 * Creates a promise the test settles by hand.
 *
 * @returns The promise and its resolve and reject functions.
 */
function deferred<T>(): Deferred<T> {
  let resolve: (value: T) => void = () => undefined;
  let reject: (reason: unknown) => void = () => undefined;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

/** The probed media details both fixture titles share. */
const MEDIA_INFO: Movie["mediaInfo"] = {
  container: "mp4",
  videoCodec: "h264",
  audioCodec: "aac",
  durationSeconds: 5460.5,
  width: 1920,
  height: 1080,
  playable: true,
  audioTracks: [],
  subtitleTracks: [],
};

/** The movie item the hook is asked to play. */
const MOVIE_ITEM: PlaybackItem = { type: "movie", id: "42" };

/** The movie `getMovie` answers for {@link MOVIE_ITEM}. */
const MOVIE: Movie = {
  id: "42",
  libraryId: "lib-1",
  title: "The Third Man",
  mediaInfo: MEDIA_INFO,
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** The subtitle tracks of {@link SUBTITLED_MOVIE} and {@link SUBTITLED_EPISODE}. */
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

/** {@link MOVIE} with one subtitle track, so the state can be seen carrying it. */
const SUBTITLED_MOVIE: Movie = {
  id: "42",
  libraryId: "lib-1",
  title: "The Third Man",
  mediaInfo: { ...MEDIA_INFO, subtitleTracks: SUBTITLE_TRACKS },
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** The audio tracks of {@link DUBBED_MOVIE} and {@link DUBBED_EPISODE}. */
const AUDIO_TRACKS: Movie["mediaInfo"]["audioTracks"] = [
  {
    index: 1,
    language: "en",
    default: true,
    forced: false,
    playable: true,
  },
  {
    index: 2,
    language: "de",
    default: false,
    forced: false,
    playable: true,
  },
];

/** {@link MOVIE} with two audio tracks, so the state can be seen carrying them. */
const DUBBED_MOVIE: Movie = {
  ...MOVIE,
  mediaInfo: { ...MEDIA_INFO, audioTracks: AUDIO_TRACKS },
};

/** A second movie, the item a rerender switches to. */
const OTHER_MOVIE: Movie = { ...MOVIE, id: "43", title: "Brief Encounter" };

/** The heading and back route {@link MOVIE} plays under. */
const MOVIE_CONTEXT: PlaybackContext = {
  name: "The Third Man",
  seriesTitle: null,
  episodeLabel: null,
  backHref: "#/title/movie/42",
};

/** The heading and back route {@link OTHER_MOVIE} plays under. */
const OTHER_MOVIE_CONTEXT: PlaybackContext = {
  name: "Brief Encounter",
  seriesTitle: null,
  episodeLabel: null,
  backHref: "#/title/movie/43",
};

/** The episode `getEpisode` answers. */
const EPISODE: Episode = {
  id: "7",
  seriesId: "series-1",
  seasonId: "season-4",
  seasonNumber: 4,
  episodeNumber: 1,
  title: "The Wench Is Dead",
  seriesTitle: "Inspector Morse",
  mediaInfo: MEDIA_INFO,
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** {@link EPISODE} with one subtitle track, so the state can be seen carrying it. */
const SUBTITLED_EPISODE: Episode = {
  ...EPISODE,
  mediaInfo: { ...MEDIA_INFO, subtitleTracks: SUBTITLE_TRACKS },
};

/** {@link EPISODE} with two audio tracks, so the state can be seen carrying them. */
const DUBBED_EPISODE: Episode = {
  ...EPISODE,
  mediaInfo: { ...MEDIA_INFO, audioTracks: AUDIO_TRACKS },
};

/**
 * Builds a stream URL answer.
 *
 * @param url - The signed URL to answer with.
 * @returns A `StreamUrl` carrying `url`.
 */
function stream(url: string): StreamUrl {
  return { url, expiresAt: "2026-08-14T22:15:00Z" };
}

/** The first URL a load answers with. */
const FIRST_URL = "/stream/v1.first.sig";

/** The URL the first renewal answers with. */
const SECOND_URL = "/stream/v1.second.sig";

/** The URL the second renewal answers with. */
const THIRD_URL = "/stream/v1.third.sig";

/** A fake client whose calls return promises the test settles. */
interface FakeClient {
  /** The client handed to the hook. */
  client: ApiClient;
  /** The `getMovie` mock. */
  getMovie: ReturnType<typeof vi.fn<ApiClient["getMovie"]>>;
  /** The `getEpisode` mock. */
  getEpisode: ReturnType<typeof vi.fn<ApiClient["getEpisode"]>>;
  /** The `createStreamUrl` mock. */
  createStreamUrl: ReturnType<typeof vi.fn<ApiClient["createStreamUrl"]>>;
  /** One deferred per `getMovie` / `getEpisode` call, in call order. */
  metadata: Deferred<Movie | Episode>[];
  /** One deferred per `createStreamUrl` call, in call order. */
  streams: Deferred<StreamUrl>[];
}

/**
 * Builds a {@link FakeClient}. Each call records a fresh deferred and returns
 * its promise.
 *
 * @returns The fake and its recorded deferreds.
 */
function fakeClient(): FakeClient {
  const metadata: Deferred<Movie | Episode>[] = [];
  const streams: Deferred<StreamUrl>[] = [];
  const getMovie = vi.fn<ApiClient["getMovie"]>(() => {
    const next = deferred<Movie | Episode>();
    metadata.push(next);
    return next.promise as Promise<Movie>;
  });
  const getEpisode = vi.fn<ApiClient["getEpisode"]>(() => {
    const next = deferred<Movie | Episode>();
    metadata.push(next);
    return next.promise as Promise<Episode>;
  });
  const createStreamUrl = vi.fn<ApiClient["createStreamUrl"]>(() => {
    const next = deferred<StreamUrl>();
    streams.push(next);
    return next.promise;
  });
  // usePlayback never fetches a subtitle; useSubtitle does.
  const getSubtitle = vi.fn<ApiClient["getSubtitle"]>(() =>
    Promise.reject(new Error("usePlayback must not call getSubtitle")),
  );
  return {
    client: {
      // Anything not listed below fails the scenario if called.
      ...unexpectedClient(),
      getMovie,
      getEpisode,
      createStreamUrl,
      getSubtitle,
      // Neither does it pair.
      claimPairing: () =>
        Promise.reject(new Error("usePlayback must not call claimPairing")),
      startPairing: () =>
        Promise.reject(new Error("usePlayback must not call startPairing")),
      issuePairing: () =>
        Promise.reject(new Error("usePlayback must not call issuePairing")),
    },
    getMovie,
    getEpisode,
    createStreamUrl,
    metadata,
    streams,
  };
}

/**
 * Returns the `index`th recorded deferred, failing the test if that call never
 * happened.
 *
 * @param list - The recorded deferreds.
 * @param index - Which call, zero-based.
 * @returns The deferred of that call.
 */
function nth<T>(list: Deferred<T>[], index: number): Deferred<T> {
  const entry = list[index];
  if (entry === undefined) {
    throw new Error(`expected call #${index} to have been made`);
  }
  return entry;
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
 * Renders the hook for `item` and settles the first load with {@link MOVIE}
 * and {@link FIRST_URL}.
 *
 * @param fake - The fake client to render against.
 * @returns The `renderHook` result, in state `ready`.
 */
async function renderReady(
  fake: FakeClient,
): Promise<ReturnType<typeof renderPlayback>> {
  const rendered = renderPlayback(fake, MOVIE_ITEM);
  await act(async () => {
    nth(fake.metadata, 0).resolve(MOVIE);
    nth(fake.streams, 0).resolve(stream(FIRST_URL));
  });
  return rendered;
}

/**
 * Renders `usePlayback` with `item` as a prop, so a rerender can change it.
 *
 * @param fake - The fake client to render against.
 * @param item - The first item to play.
 * @returns The `renderHook` result.
 */
function renderPlayback(fake: FakeClient, item: PlaybackItem) {
  return renderHook(
    ({ current }: { current: PlaybackItem }) =>
      usePlayback(fake.client, current),
    {
      initialProps: { current: item },
    },
  );
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("usePlayback", () => {
  it("starts loading and asks for the movie and its stream URL in parallel, each with a signal", () => {
    // Asserts: state.status; getMovie/createStreamUrl call counts and args before settling; getEpisode count.
    const fake = fakeClient();

    const { result } = renderPlayback(fake, MOVIE_ITEM);

    expect(result.current.state).toEqual({ status: "loading" });
    expect(fake.getMovie).toHaveBeenCalledTimes(1);
    expect(fake.createStreamUrl).toHaveBeenCalledTimes(1);
    expect(fake.getMovie).toHaveBeenCalledWith("42", expect.any(AbortSignal));
    expect(fake.createStreamUrl).toHaveBeenCalledWith(
      "movie",
      "42",
      expect.any(AbortSignal),
    );
    expect(fake.getEpisode).not.toHaveBeenCalled();
  });

  it("becomes ready with the movie's title and the stream URL, from the start, not resuming", async () => {
    // Asserts: state equals ready with title, streamUrl, startAt 0, resume false.
    const fake = fakeClient();

    const { result } = await renderReady(fake);

    expect(result.current.state).toEqual({
      status: "ready",
      title: "The Third Man",
      streamUrl: FIRST_URL,
      startAt: 0,
      resume: false,
      subtitleTracks: [],
      audioTracks: [],
      runtimeSeconds: 5460.5,
      context: MOVIE_CONTEXT,
    });
  });

  it("reads an episode with getEpisode and becomes ready even when the URL answers first", async () => {
    // Asserts: getEpisode/getMovie calls, createStreamUrl args, state.status, streamUrl, title.
    const fake = fakeClient();

    const { result } = renderPlayback(fake, { type: "episode", id: "7" });
    await act(async () => {
      nth(fake.streams, 0).resolve(stream(FIRST_URL));
    });
    expect(result.current.state.status).toBe("loading");
    await act(async () => {
      nth(fake.metadata, 0).resolve(EPISODE);
    });

    expect(fake.getEpisode).toHaveBeenCalledWith("7", expect.any(AbortSignal));
    expect(fake.getMovie).not.toHaveBeenCalled();
    expect(fake.createStreamUrl).toHaveBeenCalledWith(
      "episode",
      "7",
      expect.any(AbortSignal),
    );
    const { state } = result.current;
    expect(state.status).toBe("ready");
    if (state.status !== "ready") {
      throw new Error("unreachable");
    }
    expect(state.streamUrl).toBe(FIRST_URL);
    expect(state.title).toContain("The Wench Is Dead");
  });

  it("renews the stream URL after a media error and resumes from where playback stopped", async () => {
    // Asserts: state while renewing; createStreamUrl call count; state once renewed.
    const fake = fakeClient();
    const { result } = await renderReady(fake);

    act(() => {
      result.current.onMediaError(12.5);
    });

    expect(result.current.state).toEqual({
      status: "renewing",
      title: "The Third Man",
      streamUrl: FIRST_URL,
      startAt: 12.5,
      subtitleTracks: [],
      audioTracks: [],
      runtimeSeconds: 5460.5,
      context: MOVIE_CONTEXT,
    });
    expect(fake.createStreamUrl).toHaveBeenCalledTimes(2);
    expect(fake.createStreamUrl).toHaveBeenLastCalledWith(
      "movie",
      "42",
      expect.any(AbortSignal),
    );

    await act(async () => {
      nth(fake.streams, 1).resolve(stream(SECOND_URL));
    });

    expect(result.current.state).toEqual({
      status: "ready",
      title: "The Third Man",
      streamUrl: SECOND_URL,
      startAt: 12.5,
      resume: true,
      subtitleTracks: [],
      audioTracks: [],
      runtimeSeconds: 5460.5,
      context: MOVIE_CONTEXT,
    });
  });

  it("gives up as failed on a second media error before the renewed URL loaded", async () => {
    // Asserts: state equals error/failed; createStreamUrl call count stays 2.
    const fake = fakeClient();
    const { result } = await renderReady(fake);
    act(() => {
      result.current.onMediaError(12.5);
    });
    await act(async () => {
      nth(fake.streams, 1).resolve(stream(SECOND_URL));
    });

    act(() => {
      result.current.onMediaError(13);
    });

    expect(result.current.state).toEqual({ status: "error", kind: "failed" });
    expect(fake.createStreamUrl).toHaveBeenCalledTimes(2);
  });

  it("renews again after onMediaLoaded confirmed the renewed URL played", async () => {
    // Asserts: state renewing then ready; createStreamUrl call count reaches 3.
    const fake = fakeClient();
    const { result } = await renderReady(fake);
    act(() => {
      result.current.onMediaError(12.5);
    });
    await act(async () => {
      nth(fake.streams, 1).resolve(stream(SECOND_URL));
    });

    act(() => {
      result.current.onMediaLoaded();
    });
    act(() => {
      result.current.onMediaError(600);
    });

    expect(result.current.state).toEqual({
      status: "renewing",
      title: "The Third Man",
      streamUrl: SECOND_URL,
      startAt: 600,
      subtitleTracks: [],
      audioTracks: [],
      runtimeSeconds: 5460.5,
      context: MOVIE_CONTEXT,
    });
    expect(fake.createStreamUrl).toHaveBeenCalledTimes(3);

    await act(async () => {
      nth(fake.streams, 2).resolve(stream(THIRD_URL));
    });

    expect(result.current.state).toEqual({
      status: "ready",
      title: "The Third Man",
      streamUrl: THIRD_URL,
      startAt: 600,
      resume: true,
      subtitleTracks: [],
      audioTracks: [],
      runtimeSeconds: 5460.5,
      context: MOVIE_CONTEXT,
    });
  });

  it.each([
    { status: 401, code: "unauthorized", kind: "unpaired" },
    { status: 404, code: "not_found", kind: "not-found" },
    { status: 409, code: "not_playable", kind: "not-playable" },
    { status: 500, code: "internal_error", kind: "failed" },
  ])(
    "maps an ApiError $status from the first stream URL request to the $kind error",
    async ({ status, code, kind }) => {
      // Asserts: state equals error with the mapped kind.
      const fake = fakeClient();
      const failure = await apiError(status, code);

      const { result } = renderPlayback(fake, MOVIE_ITEM);
      await act(async () => {
        nth(fake.metadata, 0).resolve(MOVIE);
        nth(fake.streams, 0).reject(failure);
      });

      expect(result.current.state).toEqual({ status: "error", kind });
    },
  );

  it("maps an ApiError 404 from the metadata request to the not-found error", async () => {
    // Asserts: state equals error/not-found.
    const fake = fakeClient();
    const failure = await apiError(404, "not_found");

    const { result } = renderPlayback(fake, MOVIE_ITEM);
    await act(async () => {
      nth(fake.metadata, 0).reject(failure);
      nth(fake.streams, 0).resolve(stream(FIRST_URL));
    });

    expect(result.current.state).toEqual({
      status: "error",
      kind: "not-found",
    });
  });

  it("maps a rejection that is not an ApiError to the failed error", async () => {
    // Asserts: state equals error/failed.
    const fake = fakeClient();

    const { result } = renderPlayback(fake, MOVIE_ITEM);
    await act(async () => {
      nth(fake.metadata, 0).resolve(MOVIE);
      nth(fake.streams, 0).reject(new TypeError("Failed to fetch"));
    });

    expect(result.current.state).toEqual({ status: "error", kind: "failed" });
  });

  it.each([
    { status: 401, code: "unauthorized", kind: "unpaired" },
    { status: 409, code: "not_playable", kind: "not-playable" },
  ])(
    "maps an ApiError $status from a renewal to the $kind error",
    async ({ status, code, kind }) => {
      // Asserts: state equals error with the mapped kind after the renewal fails.
      const fake = fakeClient();
      const failure = await apiError(status, code);
      const { result } = await renderReady(fake);
      act(() => {
        result.current.onMediaError(5);
      });

      await act(async () => {
        nth(fake.streams, 1).reject(failure);
      });

      expect(result.current.state).toEqual({ status: "error", kind });
    },
  );

  it("maps a proxy's 401 from the first stream URL request to the failed error", async () => {
    // Asserts: state equals error/failed.
    const fake = fakeClient();
    const failure = await apiError(401, "session_expired");

    const { result } = renderPlayback(fake, MOVIE_ITEM);
    await act(async () => {
      nth(fake.metadata, 0).resolve(MOVIE);
      nth(fake.streams, 0).reject(failure);
    });

    expect(result.current.state).toEqual({ status: "error", kind: "failed" });
  });

  it("maps a proxy's 401 from a renewal to the failed error", async () => {
    // Asserts: state equals error/failed after the renewal fails.
    const fake = fakeClient();
    const failure = await apiError(401, "session_expired");
    const { result } = await renderReady(fake);
    act(() => {
      result.current.onMediaError(5);
    });

    await act(async () => {
      nth(fake.streams, 1).reject(failure);
    });

    expect(result.current.state).toEqual({ status: "error", kind: "failed" });
  });

  it("aborts both requests on unmount and stays quiet when they settle late", async () => {
    // Asserts: aborted flag of both signals; console.error call count after late settling.
    const consoleError = vi
      .spyOn(console, "error")
      .mockImplementation(() => undefined);
    const fake = fakeClient();
    const { unmount } = renderPlayback(fake, MOVIE_ITEM);
    const metadataSignal = fake.getMovie.mock.calls[0]?.[1];
    const streamSignal = fake.createStreamUrl.mock.calls[0]?.[2];

    unmount();
    await act(async () => {
      nth(fake.metadata, 0).resolve(MOVIE);
      nth(fake.streams, 0).resolve(stream(FIRST_URL));
    });

    expect(metadataSignal?.aborted).toBe(true);
    expect(streamSignal?.aborted).toBe(true);
    expect(consoleError).not.toHaveBeenCalled();
  });

  it("loads the new item on an item change and ignores the old item's late answers", async () => {
    // Asserts: state.status after the change; new call ids; state after the old answers arrive.
    const fake = fakeClient();
    const { result, rerender } = renderPlayback(fake, MOVIE_ITEM);

    rerender({ current: { type: "movie", id: "43" } });

    expect(result.current.state).toEqual({ status: "loading" });
    expect(fake.getMovie).toHaveBeenLastCalledWith(
      "43",
      expect.any(AbortSignal),
    );
    expect(fake.createStreamUrl).toHaveBeenLastCalledWith(
      "movie",
      "43",
      expect.any(AbortSignal),
    );

    await act(async () => {
      nth(fake.metadata, 1).resolve(OTHER_MOVIE);
      nth(fake.streams, 1).resolve(stream(SECOND_URL));
    });
    await act(async () => {
      nth(fake.metadata, 0).resolve(MOVIE);
      nth(fake.streams, 0).resolve(stream(FIRST_URL));
    });

    expect(result.current.state).toEqual({
      status: "ready",
      title: "Brief Encounter",
      streamUrl: SECOND_URL,
      startAt: 0,
      resume: false,
      subtitleTracks: [],
      audioTracks: [],
      runtimeSeconds: 5460.5,
      context: OTHER_MOVIE_CONTEXT,
    });
  });

  it("fails without renewing on a decode error", async () => {
    // Asserts: state equals error/failed; createStreamUrl call count stays 1.
    const fake = fakeClient();
    const { result } = await renderReady(fake);

    act(() => {
      result.current.onMediaError(12.5, { code: 3 });
    });

    expect(result.current.state).toEqual({ status: "error", kind: "failed" });
    expect(fake.createStreamUrl).toHaveBeenCalledTimes(1);
  });

  it("ignores an aborted-fetch media error and stays ready", async () => {
    // Asserts: state equals the unchanged ready state; createStreamUrl call count stays 1.
    const fake = fakeClient();
    const { result } = await renderReady(fake);

    act(() => {
      result.current.onMediaError(12.5, { code: 1 });
    });

    expect(result.current.state).toEqual({
      status: "ready",
      title: "The Third Man",
      streamUrl: FIRST_URL,
      startAt: 0,
      resume: false,
      subtitleTracks: [],
      audioTracks: [],
      runtimeSeconds: 5460.5,
      context: MOVIE_CONTEXT,
    });
    expect(fake.createStreamUrl).toHaveBeenCalledTimes(1);
  });

  it("fails when the renewed URL errors again within a second of the previous renewal's position", async () => {
    // Asserts: state equals error/failed; createStreamUrl call count stays 2.
    const fake = fakeClient();
    const { result } = await renderReady(fake);
    act(() => {
      result.current.onMediaError(12.5);
    });
    await act(async () => {
      nth(fake.streams, 1).resolve(stream(SECOND_URL));
    });
    act(() => {
      result.current.onMediaLoaded();
    });

    act(() => {
      result.current.onMediaError(12.9);
    });

    expect(result.current.state).toEqual({ status: "error", kind: "failed" });
    expect(fake.createStreamUrl).toHaveBeenCalledTimes(2);
  });

  it.each([
    { playing: false, resume: false },
    { playing: true, resume: true },
  ])(
    "renews with resume $resume when the element was playing: $playing",
    async ({ playing, resume }) => {
      // Asserts: the renewed ready state's resume flag.
      const fake = fakeClient();
      const { result } = await renderReady(fake);
      act(() => {
        result.current.onMediaError(12.5, { playing });
      });

      await act(async () => {
        nth(fake.streams, 1).resolve(stream(SECOND_URL));
      });

      expect(result.current.state).toEqual({
        status: "ready",
        title: "The Third Man",
        streamUrl: SECOND_URL,
        startAt: 12.5,
        resume,
        subtitleTracks: [],
        audioTracks: [],
        runtimeSeconds: 5460.5,
        context: MOVIE_CONTEXT,
      });
    },
  );

  it.each([
    {
      label: "a missing url",
      answer: { expiresAt: "2026-08-14T22:15:00Z" } as unknown as StreamUrl,
    },
    { label: "an empty url", answer: stream("") },
  ])(
    "fails the first load on a stream answer with $label",
    async ({ answer }) => {
      // Asserts: state equals error/failed.
      const fake = fakeClient();

      const { result } = renderPlayback(fake, MOVIE_ITEM);
      await act(async () => {
        nth(fake.metadata, 0).resolve(MOVIE);
        nth(fake.streams, 0).resolve(answer);
      });

      expect(result.current.state).toEqual({ status: "error", kind: "failed" });
    },
  );

  it.each([
    {
      label: "a missing url",
      answer: { expiresAt: "2026-08-14T22:15:00Z" } as unknown as StreamUrl,
    },
    { label: "an empty url", answer: stream("") },
  ])("fails a renewal on a stream answer with $label", async ({ answer }) => {
    // Asserts: state equals error/failed.
    const fake = fakeClient();
    const { result } = await renderReady(fake);
    act(() => {
      result.current.onMediaError(12.5);
    });

    await act(async () => {
      nth(fake.streams, 1).resolve(answer);
    });

    expect(result.current.state).toEqual({ status: "error", kind: "failed" });
  });

  it("aborts the pending stream request when the metadata request fails", async () => {
    // Asserts: aborted flag of createStreamUrl's signal; state equals error/not-found.
    const fake = fakeClient();
    const failure = await apiError(404, "not_found");
    const { result } = renderPlayback(fake, MOVIE_ITEM);
    const streamSignal = fake.createStreamUrl.mock.calls[0]?.[2];
    expect(streamSignal?.aborted).toBe(false);

    await act(async () => {
      nth(fake.metadata, 0).reject(failure);
    });

    expect(streamSignal?.aborted).toBe(true);
    expect(result.current.state).toEqual({
      status: "error",
      kind: "not-found",
    });
  });

  it("forgets the previous item's renewal position when the item changes", async () => {
    // Asserts: state renewing at the same position on the new item; createStreamUrl call count reaches 4.
    const fake = fakeClient();
    const { result, rerender } = await renderReady(fake);
    act(() => {
      result.current.onMediaError(12.5);
    });
    await act(async () => {
      nth(fake.streams, 1).resolve(stream(SECOND_URL));
    });
    // Confirm the renewed URL so only the position guard could still refuse.
    act(() => {
      result.current.onMediaLoaded();
    });

    rerender({ current: { type: "movie", id: "43" } });
    await act(async () => {
      nth(fake.metadata, 1).resolve(OTHER_MOVIE);
      nth(fake.streams, 2).resolve(stream(THIRD_URL));
    });
    act(() => {
      result.current.onMediaError(12.5);
    });

    expect(result.current.state).toEqual({
      status: "renewing",
      title: "Brief Encounter",
      streamUrl: THIRD_URL,
      startAt: 12.5,
      subtitleTracks: [],
      audioTracks: [],
      runtimeSeconds: 5460.5,
      context: OTHER_MOVIE_CONTEXT,
    });
    expect(fake.createStreamUrl).toHaveBeenCalledTimes(4);
    expect(fake.createStreamUrl).toHaveBeenLastCalledWith(
      "movie",
      "43",
      expect.any(AbortSignal),
    );
  });

  it.each([
    { label: "movie", item: MOVIE_ITEM, answer: SUBTITLED_MOVIE },
    {
      label: "episode",
      item: { type: "episode", id: "7" } satisfies PlaybackItem,
      answer: SUBTITLED_EPISODE,
    },
  ])(
    "carries the $label's own subtitle tracks in the ready state",
    async ({ item, answer }) => {
      // Asserts: state.status; state.subtitleTracks is the answer's mediaInfo.subtitleTracks array.
      const fake = fakeClient();

      const { result } = renderPlayback(fake, item);
      await act(async () => {
        nth(fake.metadata, 0).resolve(answer);
        nth(fake.streams, 0).resolve(stream(FIRST_URL));
      });

      const { state } = result.current;
      expect(state.status).toBe("ready");
      if (state.status !== "ready") {
        throw new Error("unreachable");
      }
      expect(state.subtitleTracks).toBe(SUBTITLE_TRACKS);
    },
  );

  it("keeps the same subtitle tracks while renewing and once renewed", async () => {
    // Asserts: state.subtitleTracks identity while renewing and after renewal.
    const fake = fakeClient();
    const { result } = renderPlayback(fake, MOVIE_ITEM);
    await act(async () => {
      nth(fake.metadata, 0).resolve(SUBTITLED_MOVIE);
      nth(fake.streams, 0).resolve(stream(FIRST_URL));
    });

    act(() => {
      result.current.onMediaError(12.5);
    });
    const renewing = result.current.state;
    expect(renewing.status).toBe("renewing");
    expect(
      renewing.status === "renewing" ? renewing.subtitleTracks : undefined,
    ).toBe(SUBTITLE_TRACKS);

    await act(async () => {
      nth(fake.streams, 1).resolve(stream(SECOND_URL));
    });
    const renewed = result.current.state;
    expect(renewed.status).toBe("ready");
    expect(
      renewed.status === "ready" ? renewed.subtitleTracks : undefined,
    ).toBe(SUBTITLE_TRACKS);
  });

  it.each([
    { label: "movie", item: MOVIE_ITEM, answer: DUBBED_MOVIE },
    {
      label: "episode",
      item: { type: "episode", id: "7" } satisfies PlaybackItem,
      answer: DUBBED_EPISODE,
    },
  ])(
    "carries the $label's own audio tracks in the ready state",
    async ({ item, answer }) => {
      // Asserts: state.status; state.audioTracks is the answer's mediaInfo.audioTracks array.
      const fake = fakeClient();

      const { result } = renderPlayback(fake, item);
      await act(async () => {
        nth(fake.metadata, 0).resolve(answer);
        nth(fake.streams, 0).resolve(stream(FIRST_URL));
      });

      const { state } = result.current;
      expect(state.status).toBe("ready");
      expect(state.status === "ready" ? state.audioTracks : undefined).toBe(
        AUDIO_TRACKS,
      );
    },
  );

  it("keeps the same audio tracks while renewing and once renewed", async () => {
    // Asserts: state.audioTracks identity while renewing and after renewal.
    const fake = fakeClient();
    const { result } = renderPlayback(fake, MOVIE_ITEM);
    await act(async () => {
      nth(fake.metadata, 0).resolve(DUBBED_MOVIE);
      nth(fake.streams, 0).resolve(stream(FIRST_URL));
    });

    act(() => {
      result.current.onMediaError(12.5);
    });
    const renewing = result.current.state;
    expect(renewing.status).toBe("renewing");
    expect(
      renewing.status === "renewing" ? renewing.audioTracks : undefined,
    ).toBe(AUDIO_TRACKS);

    await act(async () => {
      nth(fake.streams, 1).resolve(stream(SECOND_URL));
    });
    const renewed = result.current.state;
    expect(renewed.status).toBe("ready");
    expect(renewed.status === "ready" ? renewed.audioTracks : undefined).toBe(
      AUDIO_TRACKS,
    );
  });

  it.each([
    {
      label: "movie",
      item: MOVIE_ITEM,
      answer: {
        ...MOVIE,
        mediaInfo: { ...MEDIA_INFO, durationSeconds: 5400.25 },
      },
    },
    {
      label: "episode",
      item: { type: "episode", id: "7" } satisfies PlaybackItem,
      answer: {
        ...EPISODE,
        mediaInfo: { ...MEDIA_INFO, durationSeconds: 5400.25 },
      },
    },
  ])(
    "carries the $label's probed runtime in the ready state",
    async ({ item, answer }) => {
      // Asserts: state.status; state.runtimeSeconds equals the answer's mediaInfo.durationSeconds.
      const fake = fakeClient();

      const { result } = renderPlayback(fake, item);
      await act(async () => {
        nth(fake.metadata, 0).resolve(answer);
        nth(fake.streams, 0).resolve(stream(FIRST_URL));
      });

      const { state } = result.current;
      expect(state.status).toBe("ready");
      expect(state.status === "ready" ? state.runtimeSeconds : undefined).toBe(
        5400.25,
      );
    },
  );

  it("keeps the probed runtime while renewing and once renewed", async () => {
    // Asserts: state.runtimeSeconds while renewing and after renewal.
    const fake = fakeClient();
    const { result } = await renderReady(fake);

    act(() => {
      result.current.onMediaError(12.5);
    });
    const renewing = result.current.state;
    expect(renewing.status).toBe("renewing");
    expect(
      renewing.status === "renewing" ? renewing.runtimeSeconds : undefined,
    ).toBe(5460.5);

    await act(async () => {
      nth(fake.streams, 1).resolve(stream(SECOND_URL));
    });
    const renewed = result.current.state;
    expect(renewed.status).toBe("ready");
    expect(
      renewed.status === "ready" ? renewed.runtimeSeconds : undefined,
    ).toBe(5460.5);
  });
});

/**
 * Renders the hook for `item`, settles the first load with `answer`, and
 * returns the ready state's `context`, failing the test if it is not ready.
 *
 * @param item - The item to play.
 * @param answer - What `getMovie` or `getEpisode` answers.
 * @returns The ready state's context.
 */
async function readyContext(
  item: PlaybackItem,
  answer: Movie | Episode,
): Promise<PlaybackContext> {
  const fake = fakeClient();
  const { result } = renderPlayback(fake, item);
  await act(async () => {
    nth(fake.metadata, 0).resolve(answer);
    nth(fake.streams, 0).resolve(stream(FIRST_URL));
  });
  const { state } = result.current;
  if (state.status !== "ready") {
    throw new Error(`expected ready, got ${state.status}`);
  }
  return state.context;
}

describe("usePlayback context", () => {
  it("plays a movie under its own name and leads back to its detail", async () => {
    // Asserts: state.context equals the movie's name, null series and label, #/title/movie/42.
    expect(await readyContext(MOVIE_ITEM, MOVIE)).toEqual(MOVIE_CONTEXT);
  });

  it("plays an episode under its series, label and name and leads back to its series", async () => {
    // Asserts: state.context equals name, seriesTitle, episodeLabel S4:E1, backHref #/title/series/series-1; state.title unchanged.
    const fake = fakeClient();
    const { result } = renderPlayback(fake, { type: "episode", id: "7" });
    await act(async () => {
      nth(fake.metadata, 0).resolve(EPISODE);
      nth(fake.streams, 0).resolve(stream(FIRST_URL));
    });

    const { state } = result.current;
    if (state.status !== "ready") {
      throw new Error(`expected ready, got ${state.status}`);
    }
    expect(state.context).toEqual({
      name: "The Wench Is Dead",
      seriesTitle: "Inspector Morse",
      episodeLabel: "S4:E1",
      backHref: "#/title/series/series-1",
      seriesId: "series-1",
    });
    expect(state.title).toBe("Inspector Morse: The Wench Is Dead");
  });

  it("carries the episode's raw series id, and no seriesId key for a movie", async () => {
    // Asserts: state.context.seriesId for an episode whose series id holds a slash; the seriesId key's absence for a movie.
    const episodeContext = await readyContext(
      { type: "episode", id: "7" },
      { ...EPISODE, seriesId: "s/1 x" },
    );
    expect(episodeContext.seriesId).toBe("s/1 x");

    const movieContext = await readyContext(MOVIE_ITEM, MOVIE);
    expect(Object.keys(movieContext)).not.toContain("seriesId");
  });

  it.each([
    {
      label: "movie",
      item: { type: "movie", id: "a/b" } satisfies PlaybackItem,
      answer: { ...MOVIE, id: "a/b" },
      backHref: "#/title/movie/a%2Fb",
    },
    {
      label: "series",
      item: { type: "episode", id: "7" } satisfies PlaybackItem,
      answer: { ...EPISODE, seriesId: "s/1 x" },
      backHref: "#/title/series/s%2F1%20x",
    },
  ])(
    "percent-encodes the $label id in the back route",
    async ({ item, answer, backHref }) => {
      // Asserts: state.context.backHref.
      expect((await readyContext(item, answer)).backHref).toBe(backHref);
    },
  );

  it("carries the context unchanged through a renewal", async () => {
    // Asserts: state.context while renewing and once renewed.
    const fake = fakeClient();
    const { result } = await renderReady(fake);

    act(() => {
      result.current.onMediaError(12.5);
    });
    const renewing = result.current.state;
    expect(renewing.status).toBe("renewing");
    expect(
      renewing.status === "renewing" ? renewing.context : undefined,
    ).toEqual(MOVIE_CONTEXT);

    await act(async () => {
      nth(fake.streams, 1).resolve(stream(SECOND_URL));
    });
    const renewed = result.current.state;
    expect(renewed.status).toBe("ready");
    expect(renewed.status === "ready" ? renewed.context : undefined).toEqual(
      MOVIE_CONTEXT,
    );
  });
});

/** A saved position as a movie's or an episode's `progress` carries it. */
type Progress = components["schemas"]["Progress"];

/** Where the household stopped in {@link MOVIE}, half an hour in and unfinished. */
const SAVED: Progress = {
  itemType: "movie",
  itemId: "42",
  positionSeconds: 1830.25,
  durationSeconds: 5460.5,
  completed: false,
  updatedAt: "2026-08-14T20:15:00Z",
};

/** {@link MOVIE} with {@link SAVED} progress. */
const STARTED_MOVIE: Movie = { ...MOVIE, progress: SAVED };

/** {@link MOVIE} watched to the end. */
const FINISHED_MOVIE: Movie = {
  ...MOVIE,
  progress: { ...SAVED, positionSeconds: 5400, completed: true },
};

/** {@link EPISODE} with unfinished progress of its own. */
const STARTED_EPISODE: Episode = {
  ...EPISODE,
  progress: {
    ...SAVED,
    itemType: "episode",
    itemId: "7",
    positionSeconds: 612.5,
  },
};

/**
 * Renders `usePlayback` with `item` and `start` as props, so a rerender can
 * change either.
 *
 * @param fake - The fake client to render against.
 * @param item - The item to play.
 * @param start - Where the route asks playback to start, if it says.
 * @returns The `renderHook` result.
 */
function renderWithStart(
  fake: FakeClient,
  item: PlaybackItem,
  start: PlayStart | undefined,
) {
  return renderHook(
    (props: { current: PlaybackItem; start: PlayStart | undefined }) =>
      usePlayback(fake.client, props.current, props.start),
    { initialProps: { current: item, start } },
  );
}

/**
 * The ready state's `startAt` and `resume`, failing the test if the state is
 * not ready.
 *
 * @param state - The hook's state.
 * @returns The two fields.
 */
function startOf(state: ReturnType<typeof usePlayback>["state"]): {
  startAt: number;
  resume: boolean;
} {
  if (state.status !== "ready") {
    throw new Error(`expected ready, got ${state.status}`);
  }
  return { startAt: state.startAt, resume: state.resume };
}

describe("usePlayback start position", () => {
  it.each([
    {
      label: "an unfinished movie with no start",
      item: MOVIE_ITEM,
      answer: STARTED_MOVIE,
      start: undefined,
      startAt: 1830.25,
    },
    {
      label: "an unfinished movie with start resume",
      item: MOVIE_ITEM,
      answer: STARTED_MOVIE,
      start: "resume",
      startAt: 1830.25,
    },
    {
      label: "an unfinished episode with no start",
      item: { type: "episode", id: "7" },
      answer: STARTED_EPISODE,
      start: undefined,
      startAt: 612.5,
    },
    {
      label: "an unfinished movie with start begin",
      item: MOVIE_ITEM,
      answer: STARTED_MOVIE,
      start: "begin",
      startAt: 0,
    },
    {
      label: "a finished movie with start resume",
      item: MOVIE_ITEM,
      answer: FINISHED_MOVIE,
      start: "resume",
      startAt: 0,
    },
    {
      label: "a movie without progress with no start",
      item: MOVIE_ITEM,
      answer: MOVIE,
      start: undefined,
      startAt: 0,
    },
  ] satisfies {
    label: string;
    item: PlaybackItem;
    answer: Movie | Episode;
    start: PlayStart | undefined;
    startAt: number;
  }[])(
    "starts $label at $startAt without resuming",
    async ({ item, answer, start, startAt }) => {
      // Asserts: the ready state's startAt and resume.
      const fake = fakeClient();

      const { result } = renderWithStart(fake, item, start);
      await act(async () => {
        nth(fake.metadata, 0).resolve(answer);
        nth(fake.streams, 0).resolve(stream(FIRST_URL));
      });

      expect(startOf(result.current.state)).toEqual({ startAt, resume: false });
    },
  );

  it("renews from the element's position, not the saved one", async () => {
    // Asserts: first ready startAt; startAt while renewing and once renewed.
    const fake = fakeClient();
    const { result } = renderWithStart(fake, MOVIE_ITEM, "resume");
    await act(async () => {
      nth(fake.metadata, 0).resolve(STARTED_MOVIE);
      nth(fake.streams, 0).resolve(stream(FIRST_URL));
    });
    expect(startOf(result.current.state).startAt).toBe(1830.25);

    act(() => {
      result.current.onMediaError(1900);
    });
    const renewing = result.current.state;
    expect(renewing.status === "renewing" ? renewing.startAt : undefined).toBe(
      1900,
    );

    await act(async () => {
      nth(fake.streams, 1).resolve(stream(SECOND_URL));
    });
    expect(startOf(result.current.state).startAt).toBe(1900);
  });

  it("does not reload when only start changes for the same item", async () => {
    // Asserts: getMovie and createStreamUrl call counts; state.status after the rerender.
    const fake = fakeClient();
    const { result, rerender } = renderWithStart(fake, MOVIE_ITEM, "resume");
    await act(async () => {
      nth(fake.metadata, 0).resolve(STARTED_MOVIE);
      nth(fake.streams, 0).resolve(stream(FIRST_URL));
    });

    rerender({ current: MOVIE_ITEM, start: "begin" });

    expect(fake.getMovie).toHaveBeenCalledTimes(1);
    expect(fake.createStreamUrl).toHaveBeenCalledTimes(1);
    expect(result.current.state.status).toBe("ready");
  });

  it("reads a start that changed while the load was pending", async () => {
    // Asserts: the ready state's startAt; getMovie call count.
    const fake = fakeClient();
    const { result, rerender } = renderWithStart(fake, MOVIE_ITEM, "resume");

    rerender({ current: MOVIE_ITEM, start: "begin" });
    await act(async () => {
      nth(fake.metadata, 0).resolve(STARTED_MOVIE);
      nth(fake.streams, 0).resolve(stream(FIRST_URL));
    });

    expect(startOf(result.current.state).startAt).toBe(0);
    expect(fake.getMovie).toHaveBeenCalledTimes(1);
  });

  it.each([
    { label: "Infinity", positionSeconds: Number.POSITIVE_INFINITY },
    { label: "NaN", positionSeconds: Number.NaN },
    { label: "-5", positionSeconds: -5 },
  ])(
    "starts over from a saved position of $label",
    async ({ positionSeconds }) => {
      // Asserts: the ready state's startAt and resume.
      const fake = fakeClient();
      const { result } = renderWithStart(fake, MOVIE_ITEM, "resume");

      await act(async () => {
        nth(fake.metadata, 0).resolve({
          ...MOVIE,
          progress: { ...SAVED, positionSeconds },
        });
        nth(fake.streams, 0).resolve(stream(FIRST_URL));
      });

      expect(startOf(result.current.state)).toEqual({
        startAt: 0,
        resume: false,
      });
    },
  );
});
