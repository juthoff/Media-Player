import type { ReactElement, SyntheticEvent } from "react";

import {
  isNonEmpty,
  type SubtitleTrack,
  subtitleLabel,
} from "./subtitleChoice";
import { SubtitleMenu } from "./SubtitleMenu";
import type { MediaFailure } from "./usePlayback";

/**
 * The subtitle menu's state and the chosen track's loaded file, as
 * `useSubtitle` and the title's `mediaInfo` together provide them.
 */
export interface PlayerSubtitles {
  /** The title's `mediaInfo.subtitleTracks`. */
  tracks: readonly SubtitleTrack[];
  /** The chosen track's position in `tracks`, or null for off. */
  selected: number | null;
  /** Receives the viewer's choice from the menu. */
  onSelect: (position: number | null) => void;
  /** The Blob URL of the chosen track's WebVTT; null while off or loading. */
  src: string | null;
  /** Whether loading the chosen track failed. */
  failed: boolean;
}

/**
 * Shows a newly mounted subtitle `<track>`. Its `default` attribute counts only
 * in the browser's automatic selection while the media loads, and Safari's
 * "Automatic" caption setting may overrule it, so a track the viewer chooses
 * mid-film is switched on explicitly. The menu is the viewer's own choice, so
 * it wins over the browser's preference.
 *
 * @param element - The `<track>` element, or null when it unmounts.
 */
function showTrack(element: HTMLTrackElement | null): void {
  // jsdom implements no TextTrack; a browser always has one.
  if (element?.track !== undefined && element.track !== null) {
    element.track.mode = "showing";
  }
}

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
  /** The subtitle menu and the loaded track; without it, neither is shown. */
  subtitles?: PlayerSubtitles;
}

/**
 * Plays one library item with the browser's own `<video>` element.
 *
 * The server never transcodes (ADR 0005), so the client hands the signed URL
 * to the element and lets the browser issue its own range requests. Obtaining
 * and renewing the URL is the caller's job (`usePlayback`); this component
 * makes no network call of its own. It reports the element's errors through
 * `onError` and, when given a `startAt` and `resume`, picks up where a failed
 * URL left off. Given `subtitles`, it renders the {@link SubtitleMenu} below
 * the video and mounts the chosen track's already-fetched Blob URL as a
 * `<track>`. Choosing and fetching are the caller's (`useSubtitle`). Track
 * menus belong here rather than in a caller because the stream URL is the same
 * for every track (ADR 0019).
 *
 * Accessibility: playback uses the browser's native `controls`, so keyboard
 * and screen-reader operation are the browser's own; the title is an `<h2>`,
 * so the page that hosts the player owns the `<h1>`. A subtitle file that
 * fails to load is announced as a `status`, and playback carries on without it.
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
  subtitles,
}: PlayerProps): ReactElement {
  // The chosen track's metadata, for the <track>'s srclang and label.
  const chosen =
    subtitles?.selected == null
      ? undefined
      : subtitles.tracks[subtitles.selected];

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
      >
        {/* Keyed on the Blob URL so a new choice mounts a fresh <track>: a
            browser does not reliably reload one whose src changes. */}
        {subtitles?.src != null && chosen !== undefined && (
          <track
            key={subtitles.src}
            // Module-level so it runs once per mounted <track>: an inline ref re-runs
            // every render and would re-show captions the viewer hid in the native controls.
            ref={showTrack}
            kind="subtitles"
            src={subtitles.src}
            srcLang={isNonEmpty(chosen.language) ? chosen.language : undefined}
            label={subtitleLabel(chosen)}
            default
          />
        )}
      </video>
      {subtitles !== undefined && (
        <SubtitleMenu
          tracks={subtitles.tracks}
          selected={subtitles.selected}
          onSelect={subtitles.onSelect}
        />
      )}
      {subtitles?.failed === true && (
        <p role="status">Subtitles couldn&apos;t be loaded.</p>
      )}
    </section>
  );
}
