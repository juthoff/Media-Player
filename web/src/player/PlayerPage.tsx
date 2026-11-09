import type { ReactElement } from "react";

import type { ApiClient } from "../api/client";
import { Player } from "./Player";
import {
  type MediaFailure,
  type PlaybackErrorKind,
  type PlaybackItem,
  type PlaybackState,
  usePlayback,
} from "./usePlayback";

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
}: PlayerViewProps): ReactElement {
  switch (state.status) {
    case "loading":
      return <p role="status">Loading…</p>;
    case "error":
      return <p role="alert">{ERROR_MESSAGES[state.kind]}</p>;
    case "ready":
    case "renewing": {
      const ready = state.status === "ready";
      // One tree for both states, so React keeps the same <video> across a
      // renewal instead of remounting it and re-requesting the expired URL.
      return (
        <>
          <Player
            title={state.title}
            streamUrl={state.streamUrl}
            startAt={ready ? state.startAt : undefined}
            resume={ready ? state.resume : undefined}
            onError={ready ? onMediaError : undefined}
            onLoaded={ready ? onMediaLoaded : undefined}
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
}

/**
 * Plays one title end to end: loads its metadata and a signed stream URL
 * through `client`, plays it, and renews the URL when playback hits an
 * expired one (see `usePlayback`). Needs no provider. A new `item` aborts the
 * old title's requests and starts over from `loading`. Rendering and
 * accessibility are {@link PlayerView}'s.
 *
 * @example
 * ```tsx
 * <PlayerPage client={client} item={{ type: "movie", id: "42" }} />
 * ```
 */
export function PlayerPage({ client, item }: PlayerPageProps): ReactElement {
  const { state, onMediaError, onMediaLoaded } = usePlayback(client, item);
  return (
    <PlayerView
      state={state}
      onMediaError={onMediaError}
      onMediaLoaded={onMediaLoaded}
    />
  );
}
