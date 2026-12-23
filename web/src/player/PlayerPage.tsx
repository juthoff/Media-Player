import type { ReactElement } from "react";

import type { ApiClient } from "../api/client";
import type { PlayStart } from "../route";
import type { AudioTrack } from "./audioChoice";
import type { NextUp } from "./nextEpisode";
import { Player, type PlayerAudio, type PlayerSubtitles } from "./Player";
import { useReleaseSharedVideo } from "./sharedVideo";
import type { SubtitleTrack } from "./subtitleChoice";
import { useAudio } from "./useAudio";
import { useNextEpisode } from "./useNextEpisode";
import { useSubtitle } from "./useSubtitle";
import {
  type MediaFailure,
  type PlaybackErrorKind,
  type PlaybackItem,
  type PlaybackState,
  usePlayback,
} from "./usePlayback";
import {
  type PlaybackSample,
  useProgressRecorder,
} from "./useProgressRecorder";

/**
 * The fixed text each error kind shows. The server's own error message is
 * meant for logs and never reaches the viewer.
 */
const ERROR_MESSAGES: Record<PlaybackErrorKind, string> = {
  unpaired: "This browser is not paired with the server yet.",
  "not-found": "This title is no longer in the library.",
  "not-playable": "This title can't be played in this browser.",
  failed: "Couldn't load this title. Try again later.",
};

/**
 * The track list while no title is loaded. One shared array, so `useSubtitle`
 * sees the same identity on every loading render and does not choose again.
 */
const NO_TRACKS: readonly SubtitleTrack[] = [];

/** The audio track list while no title is loaded; one shared array, as {@link NO_TRACKS}. */
const NO_AUDIO_TRACKS: readonly AudioTrack[] = [];

/** Props for {@link PlaybackAlert}. */
interface PlaybackAlertProps {
  /** Why playback stopped; selects the fixed text. */
  kind: PlaybackErrorKind;
}

/**
 * The alert a title that cannot be played ends in. Showing it takes the
 * signed stream URL off the shared `<video>` (#129): no player is mounted any
 * more, so nothing needs the URL, whether it was this title's or, after a
 * hand-over that failed, the previous episode's.
 *
 * @param props - See {@link PlaybackAlertProps}.
 * @returns The alert.
 */
function PlaybackAlert({ kind }: PlaybackAlertProps): ReactElement {
  useReleaseSharedVideo();
  return <p role="alert">{ERROR_MESSAGES[kind]}</p>;
}

/** Props for {@link PlayerView}. */
export interface PlayerViewProps {
  /** The playback state to render. */
  state: PlaybackState;
  /**
   * Receives the `<video>` `error` event's `currentTime` and failure details.
   * Wired only in the `ready` state: while `renewing`, the failed URL's further
   * errors are dropped.
   */
  onMediaError?: (currentTime: number, failure: MediaFailure) => void;
  /** Receives the `<video>` `loadedmetadata` event; wired only in the `ready` state. */
  onMediaLoaded?: () => void;
  /** The subtitle menu and loaded track, passed to the player while it is shown. */
  subtitles?: PlayerSubtitles;
  /** The audio menu's state, passed to the player while it is shown. */
  audio?: PlayerAudio;
  /** Receives the player's progress samples, while ready or renewing. */
  onSample?: (sample: PlaybackSample) => void;
  /** The episode after this one, offered by the player while it is shown. */
  next?: NextUp | undefined;
  /** Leaves the player for its Back route; passed to the player while it is shown. */
  onLeave?: ((href: string) => void) | undefined;
}

/**
 * Renders one {@link PlaybackState}: no state of its own and no network, so
 * Storybook can show every state from fixture data.
 *
 * Accessibility: loading and reconnecting are announced as a `status`, a
 * failure as an `alert`; the player's title is an `<h2>` under the app's `<h1>`.
 *
 * @example
 * ```tsx
 * <PlayerView state={{ status: "error", kind: "not-playable" }} />
 * ```
 */
export function PlayerView({
  state,
  onMediaError,
  onMediaLoaded,
  subtitles,
  audio,
  onSample,
  next,
  onLeave,
}: PlayerViewProps): ReactElement {
  switch (state.status) {
    case "loading":
      return <p role="status">Loading…</p>;
    case "error":
      return <PlaybackAlert kind={state.kind} />;
    case "ready":
    case "renewing": {
      const ready = state.status === "ready";
      // One tree for both states, so React keeps the same <video> across a
      // renewal instead of remounting it and re-requesting the expired URL.
      return (
        <>
          <Player
            title={state.title}
            context={state.context}
            streamUrl={state.streamUrl}
            startAt={ready ? state.startAt : undefined}
            resume={ready ? state.resume : undefined}
            onError={ready ? onMediaError : undefined}
            onLoaded={ready ? onMediaLoaded : undefined}
            subtitles={subtitles}
            audio={audio}
            onSample={onSample}
            next={next}
            onLeave={onLeave}
            // The same spinner as a wait for data (#61); the status below
            // is what a screen reader hears.
            reconnecting={!ready}
          />
          {!ready && <p role="status">Reconnecting…</p>}
        </>
      );
    }
  }
}

/** Props for {@link PlayerPage}. */
export interface PlayerPageProps {
  /** The API client; keep it stable across renders, or the load restarts. */
  client: ApiClient;
  /** The title to play. */
  item: PlaybackItem;
  /** `begin` to start over; `resume` or nothing to resume where the viewer left off. */
  start?: PlayStart | undefined;
  /**
   * Leaves the player for its Back route (the title's detail); without it the
   * player replaces its own history entry with that route.
   */
  onLeave?: ((href: string) => void) | undefined;
}

/**
 * Plays one title end to end: loads its metadata and a signed stream URL
 * through `client`, plays it, and renews the URL when playback hits an
 * expired one (see `usePlayback`). It also chooses and loads the title's
 * subtitle (see `useSubtitle`) and its audio track (see `useAudio`), records
 * progress (see `useProgressRecorder`) and, for an episode, offers the next
 * one (see `useNextEpisode`). Each first
 * choice follows the viewer's remembered preference in `localStorage`, and a
 * choice in either menu updates that preference for the next title. Needs no
 * provider. A new `item` aborts the old title's requests (subtitle fetch
 * included) and starts over from `loading`. Rendering and accessibility are
 * {@link PlayerView}'s.
 *
 * @example
 * ```tsx
 * <PlayerPage client={client} item={{ type: "movie", id: "42" }} />
 * ```
 */
export function PlayerPage({
  client,
  item,
  start,
  onLeave,
}: PlayerPageProps): ReactElement {
  const { state, onMediaError, onMediaLoaded } = usePlayback(
    client,
    item,
    start,
  );
  // Renewing must keep the title's tracks: falling back to NO_TRACKS there would
  // reset the choice and revoke the loaded subtitle mid-film.
  const shown = state.status === "ready" || state.status === "renewing";
  // The probed runtime caps every recorded position, as the server does (#1333).
  const record = useProgressRecorder(
    client,
    item,
    shown ? state.runtimeSeconds : undefined,
  );
  const tracks = shown ? state.subtitleTracks : NO_TRACKS;
  const audioTracks = shown ? state.audioTracks : NO_AUDIO_TRACKS;
  const { selected, select, src, failed } = useSubtitle(client, tracks);
  const audio = useAudio(audioTracks);
  const next = useNextEpisode(
    client,
    item.type === "episode" ? item.id : null,
    shown ? state.context.seriesId : undefined,
  );
  return (
    <PlayerView
      state={state}
      onMediaError={onMediaError}
      onMediaLoaded={onMediaLoaded}
      subtitles={{ tracks, selected, onSelect: select, src, failed }}
      audio={{
        tracks: audioTracks,
        selected: audio.selected,
        onSelect: audio.select,
      }}
      onSample={record}
      next={next ?? undefined}
      onLeave={onLeave}
    />
  );
}
