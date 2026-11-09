import type { ReactElement, SyntheticEvent } from "react";

import type { MediaFailure } from "./usePlayback";

/**
 * Props for {@link Player}.
 */
export interface PlayerProps {
  /** The item's display title. Derived from a filename, so untrusted: rendered as text only. */
  title: string;
  /**
   * The signed stream URL from `createStreamUrl`, e.g. `/stream/<token>`.
   * It is a short-lived credential: it goes into the `<video>` `src` and
   * nowhere else — never logged, never persisted.
   */
  streamUrl: string;
  /**
   * Called on the element's `error` event with the position playback reached,
   * the element's `MediaError.code` and whether it was playing. An expired
   * URL's 403 surfaces only this way; the caller decides whether to renew.
   */
  onError?: (currentTime: number, failure: MediaFailure) => void;
  /** Called once the element has loaded `streamUrl`'s metadata, after any seek and resume. */
  onLoaded?: () => void;
  /** Seconds to seek to once metadata loads; 0 (the default) plays from the start. */
  startAt?: number;
  /** Whether to start playing once metadata loads, as after a renewal mid-playback. */
  resume?: boolean;
}

/**
 * Plays one library item with the browser's own `<video>` element.
 *
 * The server never transcodes (ADR 0005), so the client hands the signed URL
 * to the element and lets the browser issue its own range requests. Obtaining
 * and renewing the URL is the caller's job (`usePlayback`); this component
 * makes no network call of its own. It reports the element's errors through
 * `onError` and, when given a `startAt` and `resume`, picks up where a failed
 * URL left off. The subtitle and audio-language menus (#610) belong here, not
 * in a caller: track selection is the player's alone, since the stream URL is
 * the same for every track (ADR 0019).
 *
 * Accessibility: playback uses the browser's native `controls`, so keyboard
 * and screen-reader operation are the browser's own; the title is an `<h2>`,
 * so the page that hosts the player owns the `<h1>`.
 *
 * @example
 * ```tsx
 * <Player title="Night of the Living Dead" streamUrl={stream.url} onError={renew} />
 * ```
 */
export function Player({
  title,
  streamUrl,
  onError,
  onLoaded,
  startAt = 0,
  resume = false,
}: PlayerProps): ReactElement {
  /**
   * Seeks and resumes as asked, then reports the URL as loaded.
   *
   * @param event - The element's `loadedmetadata` event.
   */
  function handleLoadedMetadata(event: SyntheticEvent<HTMLVideoElement>): void {
    const video = event.currentTarget;
    if (startAt > 0) {
      video.currentTime = startAt;
    }
    if (resume) {
      // A refused autoplay leaves the video paused on its controls; the viewer
      // presses play. Nothing to report, and nothing may be logged here.
      video.play().catch(() => undefined);
    }
    onLoaded?.();
  }

  /**
   * Reports a media error with what the caller needs to decide on a renewal.
   *
   * @param event - The element's `error` event.
   */
  function handleError(event: SyntheticEvent<HTMLVideoElement>): void {
    const video = event.currentTarget;
    onError?.(video.currentTime, {
      code: video.error?.code,
      playing: !video.paused,
    });
  }

  return (
    <section>
      <h2>{title}</h2>
      {/* playsInline keeps iOS Safari from forcing fullscreen on play;
          preload="metadata" fetches duration and dimensions, not the film. */}
      <video
        src={streamUrl}
        controls
        playsInline
        preload="metadata"
        onError={handleError}
        onLoadedMetadata={handleLoadedMetadata}
      />
    </section>
  );
}
