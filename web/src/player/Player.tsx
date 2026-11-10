import {
  type ReactElement,
  type SyntheticEvent,
  useEffect,
  useState,
} from "react";

import {
  type AudioTrack,
  type BrowserAudioTrackList,
  browserAudioTracks,
  enableAudioTrack,
  enabledAudioTrack,
} from "./audioChoice";
import { AudioMenu } from "./AudioMenu";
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

/** The audio menu's state, as `useAudio` and the title's `mediaInfo` together provide it. */
export interface PlayerAudio {
  /** The title's `mediaInfo.audioTracks`. */
  tracks: readonly AudioTrack[];
  /** The chosen track's position in `tracks`, or null when none plays. */
  selected: number | null;
  /** Receives the viewer's choice from the menu. */
  onSelect: (position: number) => void;
}

/**
 * Switches the browser's list to the chosen audio track, if it can be done
 * safely.
 *
 * Tracks are matched by position, so a browser list whose length differs from
 * the server's cannot be trusted to line up and is left alone, as is a browser
 * without `audioTracks` (`list` undefined).
 *
 * @param list - The element's `audioTracks`, read after its metadata loaded.
 * @param tracks - The title's `mediaInfo.audioTracks`.
 * @param selected - The chosen track's position, or null to leave the browser's own.
 * @returns Whether the browser's list lines up with `tracks`, so the menu may
 *   be shown.
 */
function applyAudio(
  list: BrowserAudioTrackList | undefined,
  tracks: readonly AudioTrack[],
  selected: number | null,
): list is BrowserAudioTrackList {
  if (list === undefined || list.length !== tracks.length) {
    return false;
  }
  if (selected !== null) {
    enableAudioTrack(list, selected);
  }
  return true;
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
  /**
   * Called once the element has loaded `streamUrl`'s metadata, after the audio
   * choice is applied and any seek and resume.
   */
  onLoaded?: () => void;
  /** Seconds to seek to once metadata loads; 0 (the default) plays from the start. */
  startAt?: number;
  /** Whether to start playing once metadata loads, as after a renewal mid-playback. */
  resume?: boolean;
  /** The subtitle menu and the loaded track; without it, neither is shown. */
  subtitles?: PlayerSubtitles;
  /**
   * The audio menu's state; without it, the menu is never shown. Even with
   * it, the menu appears only once loaded metadata shows the browser can
   * switch tracks.
   */
  audio?: PlayerAudio;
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
 * `<track>`. Choosing and fetching are the caller's (`useSubtitle`). Given
 * `audio`, it switches the browser's `audioTracks` to the chosen position on
 * every metadata load and on every new choice, and shows the {@link AudioMenu}
 * only where that list exists and lines up with the server's. Track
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
  audio,
}: PlayerProps): ReactElement {
  // The browser's audio list once metadata showed it lines up with the
  // server's; null before that, or where it is missing or does not line up.
  // Non-null is what shows the menu.
  const [audioList, setAudioList] = useState<BrowserAudioTrackList | null>(
    null,
  );

  // Unpacked so the effects key on the tracks and choice, not on the `audio`
  // object PlayerPage rebuilds every render.
  const audioTracks = audio?.tracks;
  const audioSelected = audio?.selected ?? null;
  const onAudioSelect = audio?.onSelect;

  // A choice made in the menu is applied at once; one made before metadata
  // loaded waits for handleLoadedMetadata. A list that stopped lining up hides
  // the menu rather than leaving it to switch nothing.
  useEffect(() => {
    if (
      audioList !== null &&
      !applyAudio(audioList, audioTracks ?? [], audioSelected)
    ) {
      setAudioList(null);
    }
  }, [audioList, audioTracks, audioSelected]);

  // Safari's native controls carry their own audio picker. A switch made
  // there is reported back as the viewer's choice, so the menu and the
  // remembered language follow it and the next load does not undo it.
  useEffect(() => {
    if (audioList === null || onAudioSelect === undefined) {
      return undefined;
    }
    /** Reports a track switched outside the menu. */
    const handleChange = (): void => {
      const playing = enabledAudioTrack(audioList);
      if (playing !== null && playing !== audioSelected) {
        onAudioSelect(playing);
      }
    };
    audioList.addEventListener?.("change", handleChange);
    return () => audioList.removeEventListener?.("change", handleChange);
  }, [audioList, audioSelected, onAudioSelect]);

  // The chosen track's metadata, for the <track>'s srclang and label.
  const chosen =
    subtitles?.selected == null
      ? undefined
      : subtitles.tracks[subtitles.selected];

  /**
   * Readies a freshly loaded source, a renewed URL included: re-applies the
   * audio choice and decides from the browser's now-populated `audioTracks`
   * whether the audio menu may show (never, without `audio`), seeks and
   * resumes as asked, then reports the URL as loaded. Runs on every load
   * because a new `src` resets the browser's track list to the file's default.
   *
   * @param event - The element's `loadedmetadata` event.
   */
  function handleLoadedMetadata(event: SyntheticEvent<HTMLVideoElement>): void {
    const video = event.currentTarget;
    const list = browserAudioTracks(video);
    setAudioList(
      audioTracks !== undefined && applyAudio(list, audioTracks, audioSelected)
        ? list
        : null,
    );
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
      {audio !== undefined && (
        <AudioMenu
          tracks={audio.tracks}
          selected={audio.selected}
          onSelect={audio.onSelect}
          supported={audioList !== null}
        />
      )}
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
