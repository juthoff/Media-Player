import type { components } from "@media-player/api-client";
import { useCallback, useEffect, useRef, useState } from "react";

import { type ApiClient, ApiError, UNAUTHORIZED_CODE } from "../api/client";
import { resumePosition } from "../library/resumePosition";
import { type PlayStart, routeHash } from "../route";
import { episodeLabel } from "../ui/format";
import type { AudioTrack } from "./audioChoice";
import type { SubtitleTrack } from "./subtitleChoice";

/**
 * What the player's overlay says about the title and where its Back leads
 * (#1308).
 */
export interface PlaybackContext {
  /** The movie's title, or the episode's own; untrusted text. */
  name: string;
  /** The episode's series' title; null for a movie. Untrusted text. */
  seriesTitle: string | null;
  /** The episode's `S2:E4`; null for a movie. */
  episodeLabel: string | null;
  /** Where Back leads: the movie's detail, or the episode's series'. */
  backHref: string;
  /** The episode's series, to look up the next episode (#1310); absent for a movie. */
  seriesId?: string;
}

/** What the player needs from a loaded movie or episode. */
interface LoadedTitle {
  /** The display title; untrusted text. */
  title: string;
  /** The overlay's heading and Back route. */
  context: PlaybackContext;
  /** Where the viewer left off, in seconds; 0 when not in progress. */
  resumeAt: number;
  /** The answer's `mediaInfo.audioTracks`, passed on by reference like `subtitleTracks`. */
  audioTracks: AudioTrack[];
  /**
   * The answer's `mediaInfo.subtitleTracks`, passed on by reference and never
   * copied, so `useSubtitle` sees one array identity for the title's life.
   */
  subtitleTracks: SubtitleTrack[];
  /** The answer's `mediaInfo.durationSeconds`: the runtime the server holds progress against. */
  runtimeSeconds: number;
}

/** `MediaError.MEDIA_ERR_ABORTED`: the fetch was aborted, as when `src` changes. */
const MEDIA_ERR_ABORTED = 1;

/** `MediaError.MEDIA_ERR_DECODE`: the file itself is broken; a fresh URL cannot help. */
const MEDIA_ERR_DECODE = 3;

/**
 * How close, in seconds, a renewal's position may come to the previous
 * renewal's before the two count as the same failure point.
 */
const SAME_POSITION_SECONDS = 1;

/** The title to play: the contract's item type and its id. */
export interface PlaybackItem {
  /** Whether `id` names a movie or an episode. */
  type: components["schemas"]["ItemType"];
  /** The item's id, as the API returns it. */
  id: string;
}

/**
 * Why a title cannot be played, as the page tells the viewer:
 * - `unpaired` — the server itself answered 401 with the code `unauthorized`,
 *   or this browser holds no device token; a proxy's 401 is `failed` (#1331);
 * - `not-found` — 404, the title left the library;
 * - `not-playable` — 409, the browser cannot direct-play the file (ADR 0005);
 * - `failed` — anything else, including a renewed URL that failed again at once.
 */
export type PlaybackErrorKind =
  "unpaired" | "not-found" | "not-playable" | "failed";

/**
 * What the player page shows. `streamUrl` is a short-lived credential: it is
 * held here only to be handed to the `<video>` `src`, never logged or persisted.
 *
 * - `loading` — metadata or the first stream URL is still on its way;
 * - `ready` — both arrived; play `streamUrl`;
 * - `renewing` — the element gave up on `streamUrl` and a fresh one is being fetched;
 * - `error` — playback cannot go on; `kind` says why.
 *
 * @example
 * ```ts
 * switch (state.status) {
 *   case "loading": return "Loading…";
 *   case "ready": return state.streamUrl;
 *   case "renewing": return "Reconnecting…";
 *   case "error": return state.kind;
 * }
 * ```
 */
export type PlaybackState =
  | { status: "loading" }
  | {
      status: "ready";
      /** The display title; untrusted text. */
      title: string;
      /** The overlay's heading and Back route. */
      context: PlaybackContext;
      /** The signed URL to play. */
      streamUrl: string;
      /** Seconds to seek to once metadata loads; 0 plays from the start. */
      startAt: number;
      /** Whether to start playing on load: true after a renewal interrupted running playback. */
      resume: boolean;
      /** The title's `mediaInfo.subtitleTracks`; the same array for the title's whole life. */
      subtitleTracks: SubtitleTrack[];
      /** The title's `mediaInfo.audioTracks`; the same array for the title's whole life. */
      audioTracks: AudioTrack[];
      /**
       * The title's probed `mediaInfo.durationSeconds`, which the server
       * checks a progress position against (#1333); may differ slightly from
       * the element's own duration.
       */
      runtimeSeconds: number;
    }
  | {
      status: "renewing";
      /** The display title; untrusted text. */
      title: string;
      /** The overlay's heading and Back route, carried unchanged. */
      context: PlaybackContext;
      /** The title's subtitle tracks, carried unchanged through the renewal. */
      subtitleTracks: SubtitleTrack[];
      /** The title's audio tracks, carried unchanged through the renewal. */
      audioTracks: AudioTrack[];
      /** The title's probed runtime, carried unchanged through the renewal. */
      runtimeSeconds: number;
      /** The URL that just failed, kept so the player stays mounted. */
      streamUrl: string;
      /** Where playback stopped, carried to the renewed URL. */
      startAt: number;
    }
  | {
      status: "error";
      /** Why playback stopped; selects the fixed text the viewer sees. */
      kind: PlaybackErrorKind;
    };

/** What the `<video>` element said when it failed, beyond its position. */
export interface MediaFailure {
  /** `MediaError.code`, or undefined when the element exposed none. */
  code?: number | undefined;
  /** Whether the element was playing (not paused) when it failed; defaults to true. */
  playing?: boolean | undefined;
}

/** What {@link usePlayback} returns. */
export interface Playback {
  /** The state to render. */
  state: PlaybackState;
  /** Hand the `<video>` element's `error` event here, with its `currentTime`, error code and paused state. */
  onMediaError: (currentTime: number, failure?: MediaFailure) => void;
  /** Hand the `<video>` element's `loadedmetadata` event here. */
  onMediaLoaded: () => void;
}

/**
 * Maps a failed request to what the viewer is told. The server's error
 * message is never shown.
 *
 * @param error - What the client rejected with.
 * @returns The error kind.
 */
function errorKind(error: unknown): PlaybackErrorKind {
  if (!(error instanceof ApiError)) {
    return "failed";
  }
  switch (error.status) {
    case 401:
      // Only the server's own 401 unpairs; a proxy's (#1331) keeps the token.
      return error.code === UNAUTHORIZED_CODE ? "unpaired" : "failed";
    case 404:
      return "not-found";
    case 409:
      return "not-playable";
    default:
      return "failed";
  }
}

/**
 * The heading an episode plays under: its series, then its own title.
 *
 * @param episode - The episode `getEpisode` answered.
 * @returns E.g. `Inspector Morse: The Wench Is Dead`.
 */
function episodeTitle(episode: components["schemas"]["Episode"]): string {
  return `${episode.seriesTitle}: ${episode.title}`;
}

/**
 * Takes the URL out of a `createStreamUrl` answer, refusing one that is not a
 * non-empty string, so an off-contract answer ends in `failed` rather than a
 * `<video src>` of `undefined`.
 *
 * @param stream - The decoded answer.
 * @returns The signed URL.
 * @throws {TypeError} When the answer carries no usable `url`.
 */
function playableUrl(stream: components["schemas"]["StreamUrl"]): string {
  const { url }: { url: unknown } = stream;
  if (typeof url !== "string" || url === "") {
    throw new TypeError("createStreamUrl answered without a url");
  }
  return url;
}

/**
 * Loads a title's metadata and a signed stream URL, and renews the URL when
 * the media element gives up on it.
 *
 * Renewal is driven by the element's `error` event, not by a timer on
 * `expiresAt`: playback already under way outlives the URL's expiry, and only
 * a later range request (a seek, a stall) meets the 403 — which reaches the
 * page only as a media error. A renewal resumes from where playback stopped,
 * and starts playing again only if the element was playing when it failed.
 *
 * A broken file cannot loop on fresh URLs. Three guards end in `failed`
 * instead of renewing:
 * - a decode error, which no URL can fix;
 * - a second error before `loadedmetadata` confirms the renewed URL;
 * - an error at the same position as the previous renewal.
 *
 * Requests are aborted on unmount and when `item` changes; late answers are
 * dropped. When one of the first two requests fails, the other is aborted.
 * Pass a stable `client` (or memoise it): a new one restarts the load.
 *
 * Needs no provider. `onMediaLoaded` keeps one identity for the hook's life;
 * `onMediaError` changes identity only when `client`, `item.type` or `item.id`
 * does, so a fresh `item` object with the same values does not reload.
 *
 * Playback starts where the viewer left off — the title's `progress`, unless
 * it is finished — or from the beginning when `start` is `begin` (#1309).
 * `start` is read when the load lands, so changing it alone never reloads.
 *
 * @param client - The API client.
 * @param item - The title to play.
 * @param start - `begin` to start over; `resume` or nothing to resume.
 * @returns The state and the two media-event handlers.
 *
 * @example
 * ```tsx
 * const { state, onMediaError, onMediaLoaded } = usePlayback(client, { type: "movie", id });
 * return <PlayerView state={state} onMediaError={onMediaError} onMediaLoaded={onMediaLoaded} />;
 * ```
 */
export function usePlayback(
  client: ApiClient,
  item: PlaybackItem,
  start?: PlayStart,
): Playback {
  const { type, id } = item;
  // Where to start, read by the load effect: not one of its dependencies.
  const startRef = useRef(start);
  useEffect(() => {
    startRef.current = start;
  }, [start]);
  // The item the stored state belongs to. A state stored for another item is
  // stale, so the hook answers `loading` for the new one until its load
  // stores something: derived in render, never set from the load effect.
  const key = `${type}/${id}`;
  const [stored, setStored] = useState<{ key: string; state: PlaybackState }>(
    () => ({ key, state: { status: "loading" } }),
  );
  const state: PlaybackState =
    stored.key === key ? stored.state : { status: "loading" };
  // The handlers read the state through a ref so they keep a stable identity.
  const stateRef = useRef<PlaybackState>(state);
  // True from a renewal until the renewed URL's metadata loads: the loop guard.
  const renewedSinceLoad = useRef(false);
  // The position the last renewal resumed at, so a failure that recurs there stops.
  const lastRenewalAt = useRef<number | null>(null);
  // The current item's controller; a renewal shares it, so both die together.
  const controllerRef = useRef<AbortController | null>(null);

  /**
   * Sets the state, for the current item, and its ref together.
   *
   * @param next - The new state.
   */
  const update = useCallback(
    (next: PlaybackState): void => {
      stateRef.current = next;
      setStored({ key, state: next });
    },
    [key],
  );

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    controllerRef.current = controller;
    renewedSinceLoad.current = false;
    lastRenewalAt.current = null;
    // The rendered state is already `loading` for a new item (derived above);
    // only the handlers' ref still holds the previous item's.
    stateRef.current = { status: "loading" };

    const loaded: Promise<LoadedTitle> =
      type === "movie"
        ? client.getMovie(id, signal).then((movie) => ({
            title: movie.title,
            context: {
              name: movie.title,
              seriesTitle: null,
              episodeLabel: null,
              backHref: routeHash({ page: "title", type: "movie", id }),
            },
            resumeAt: resumePosition(movie.progress),
            subtitleTracks: movie.mediaInfo.subtitleTracks,
            audioTracks: movie.mediaInfo.audioTracks,
            runtimeSeconds: movie.mediaInfo.durationSeconds,
          }))
        : client.getEpisode(id, signal).then((episode) => ({
            title: episodeTitle(episode),
            context: {
              name: episode.title,
              seriesTitle: episode.seriesTitle,
              episodeLabel: episodeLabel(
                episode.seasonNumber,
                episode.episodeNumber,
              ),
              backHref: routeHash({
                page: "title",
                type: "series",
                id: episode.seriesId,
              }),
              seriesId: episode.seriesId,
            },
            resumeAt: resumePosition(episode.progress),
            subtitleTracks: episode.mediaInfo.subtitleTracks,
            audioTracks: episode.mediaInfo.audioTracks,
            runtimeSeconds: episode.mediaInfo.durationSeconds,
          }));
    Promise.all([
      loaded,
      client.createStreamUrl(type, id, signal).then(playableUrl),
    ]).then(
      ([
        {
          title,
          context,
          resumeAt,
          subtitleTracks,
          audioTracks,
          runtimeSeconds,
        },
        streamUrl,
      ]) => {
        if (!signal.aborted) {
          update({
            status: "ready",
            title,
            context,
            streamUrl,
            // Read when the load lands, so a `start` that changes meanwhile
            // still counts, and changing it never reloads the title.
            startAt: startRef.current === "begin" ? 0 : resumeAt,
            resume: false,
            subtitleTracks,
            audioTracks,
            runtimeSeconds,
          });
        }
      },
      (error: unknown) => {
        if (!signal.aborted) {
          update({ status: "error", kind: errorKind(error) });
          // The sibling request is now useless; a stream URL nobody plays need not be minted.
          controller.abort();
        }
      },
    );
    return () => controller.abort();
  }, [client, type, id, update]);

  /**
   * Starts one renewal from `ready`, resuming at `currentTime`, or ends in
   * `failed` when a guard (see {@link usePlayback}) says a fresh URL cannot
   * help. Ignored in any other state, and for an aborted fetch. The renewal
   * shares the item's controller, so changing item or unmounting aborts it.
   */
  const onMediaError = useCallback(
    (currentTime: number, failure: MediaFailure = {}): void => {
      const current = stateRef.current;
      const controller = controllerRef.current;
      // Errors while loading, renewing or already failed carry nothing new.
      if (
        current.status !== "ready" ||
        controller === null ||
        failure.code === MEDIA_ERR_ABORTED
      ) {
        return;
      }
      const previous = lastRenewalAt.current;
      const samePosition =
        previous !== null &&
        Math.abs(currentTime - previous) < SAME_POSITION_SECONDS;
      if (
        renewedSinceLoad.current ||
        failure.code === MEDIA_ERR_DECODE ||
        samePosition
      ) {
        update({ status: "error", kind: "failed" });
        return;
      }
      renewedSinceLoad.current = true;
      lastRenewalAt.current = currentTime;
      const resume = failure.playing ?? true;
      const {
        title,
        context,
        streamUrl,
        subtitleTracks,
        audioTracks,
        runtimeSeconds,
      } = current;
      const { signal } = controller;
      update({
        status: "renewing",
        title,
        context,
        streamUrl,
        startAt: currentTime,
        subtitleTracks,
        audioTracks,
        runtimeSeconds,
      });
      client
        .createStreamUrl(type, id, signal)
        .then(playableUrl)
        .then(
          (renewedUrl) => {
            if (!signal.aborted) {
              update({
                status: "ready",
                title,
                context,
                streamUrl: renewedUrl,
                startAt: currentTime,
                resume,
                subtitleTracks,
                audioTracks,
                runtimeSeconds,
              });
            }
          },
          (error: unknown) => {
            if (!signal.aborted) {
              update({ status: "error", kind: errorKind(error) });
            }
          },
        );
    },
    [client, type, id, update],
  );

  /** Marks the current URL as confirmed, re-arming the one renewal it is allowed. */
  const onMediaLoaded = useCallback((): void => {
    renewedSinceLoad.current = false;
  }, []);

  return { state, onMediaError, onMediaLoaded };
}
