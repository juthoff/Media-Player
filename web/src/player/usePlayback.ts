import type { components } from "@media-player/api-client";
import { useCallback, useEffect, useRef, useState } from "react";

import { type ApiClient, ApiError, isUnpaired } from "../api/client";
import { resumePosition } from "../library/resumePosition";
import { type PlaybackItem, type PlayStart, routeHash } from "../route";
import { episodeLabel } from "../ui/format";
import { isPast } from "../ui/isPast";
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

/**
 * How long, in milliseconds by this device's clock, must pass since the last
 * renewal before an expired URL may renew again at that renewal's position
 * (#56). Elapsed local time does not depend on how far the device's clock is
 * off the server's, so a skewed clock, which makes every URL look expired,
 * still renews a file that fails at one spot at most once a minute.
 */
const EXPIRED_RENEWAL_GAP_MS = 60_000;

/**
 * The expiry held while no stream URL has answered yet: unparseable, which
 * `isPast` counts as past. A fail-safe default only: a failure is judged in
 * `ready` alone, and every way into `ready` stores the URL's own expiry first.
 */
const UNKNOWN_EXPIRY = "";

// The title to play is defined beside the play route that carries it
// (`../route`); re-exported for the player's modules, which import their
// playback types from here.
export type { PlaybackItem };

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
  /**
   * True when this is no `error` event but a stall: the element waited for
   * data for `STALL_RENEW_MS` while meant to play (#56). Renews only an
   * expired URL.
   */
  stalled?: boolean | undefined;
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
      return isUnpaired(error) ? "unpaired" : "failed";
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

/** A signed stream URL and the moment it stops being accepted. */
interface SignedStream {
  /** The signed URL to play. */
  url: string;
  /** The answer's RFC 3339 `expiresAt`, as given; `isPast` judges it. */
  expiresAt: string;
}

/**
 * Takes the URL and its expiry out of a `createStreamUrl` answer, refusing a
 * URL that is not a non-empty string, so an off-contract answer ends in
 * `failed` rather than a `<video src>` of `undefined`.
 *
 * @param stream - The decoded answer.
 * @returns The signed URL and its expiry, unparsed.
 * @throws {TypeError} When the answer carries no usable `url`.
 */
function playableStream(
  stream: components["schemas"]["StreamUrl"],
): SignedStream {
  const { url }: { url: unknown } = stream;
  if (typeof url !== "string" || url === "") {
    throw new TypeError("createStreamUrl answered without a url");
  }
  // Unlike url, expiresAt goes unchecked: an off-contract one (missing,
  // malformed) reads as past in isPast, the side on which a stall still renews.
  return { url, expiresAt: stream.expiresAt };
}

/**
 * Loads a title's metadata and a signed stream URL, and renews the URL when
 * the media element gives up on it.
 *
 * Renewal is driven by the element, not by a timer on `expiresAt`: playback
 * already under way outlives the URL's expiry, and only a later range request
 * (a seek, a reconnect after the server dropped an idle stream) meets the 403.
 * That reaches the page as a media error or, in some browsers, only as a
 * stall (#56): `onMediaError` with `stalled`, which renews only once the URL
 * is past its `expiresAt` by this device's clock. A renewal resumes from
 * where playback stopped, and starts playing again only if the element was
 * playing when it failed.
 *
 * A broken file cannot loop on fresh URLs. Three guards end in `failed`
 * instead of renewing:
 * - a decode error, which no URL can fix;
 * - a second error before `loadedmetadata` confirms the renewed URL;
 * - an error at the same position as the previous renewal, unless the URL
 *   has expired and a minute has passed on this device's clock since that
 *   renewal (an expired URL explains its failure; the minute bounds a loop
 *   when a skewed device clock makes every URL look expired).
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
  // When, by this device's clock, the last renewal started (#56).
  const lastRenewalTime = useRef(0);
  // The current item's controller; a renewal shares it, so both die together.
  const controllerRef = useRef<AbortController | null>(null);
  // The `expiresAt` of the URL in the ready state, as the server gave it (#56).
  const expiresAtRef = useRef(UNKNOWN_EXPIRY);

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
    // lastRenewalTime needs no reset: with no previous position the guard it relaxes cannot fire.
    expiresAtRef.current = UNKNOWN_EXPIRY;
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
      client.createStreamUrl(type, id, signal).then(playableStream),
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
        { url: streamUrl, expiresAt },
      ]) => {
        if (!signal.aborted) {
          expiresAtRef.current = expiresAt;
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
      // One clock reading judges both the expiry and the gap below.
      const now = Date.now();
      const expired = isPast(expiresAtRef.current, now);
      // A stall on a URL the server still accepts is a slow network, which a
      // fresh URL cannot speed up; on an expired one it is the 403 (#56).
      if (failure.stalled === true && !expired) {
        return;
      }
      const previous = lastRenewalAt.current;
      // The same-position guard yields to an expired URL, but at most once per
      // EXPIRED_RENEWAL_GAP_MS, so a skewed clock cannot loop a broken spot.
      const excusedByExpiry =
        expired && now - lastRenewalTime.current >= EXPIRED_RENEWAL_GAP_MS;
      const samePosition =
        !excusedByExpiry &&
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
      lastRenewalTime.current = now;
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
        .then(playableStream)
        .then(
          ({ url: renewedUrl, expiresAt }) => {
            if (!signal.aborted) {
              expiresAtRef.current = expiresAt;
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
