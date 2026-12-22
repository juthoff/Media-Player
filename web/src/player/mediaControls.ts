import { seconds } from "./mediaSeconds";

/** What {@link mediaControls} returns: the commands the controls and keys give the video. */
export interface MediaControls {
  /** Plays when paused, pauses when playing, announcing which. */
  togglePlay: () => void;
  /** Moves the position to `to` seconds, clamped to the video's length. */
  seekTo: (to: number) => void;
  /** Moves the position by `by` seconds, negative to go back. */
  skip: (by: number) => void;
  /** Sets the volume, clamped to 0–1, unmuting for any audible level, and announces it. */
  setVolume: (value: number) => void;
  /**
   * Moves the volume by `by`, from 0 while muted, as the slider shows it: ↑
   * unmutes one step up.
   */
  nudgeVolume: (by: number) => void;
  /** Mutes or unmutes, announcing which. */
  toggleMute: () => void;
}

/**
 * The commands the player's controls and shortcuts give its `<video>`
 * (#1308). Each acts on `element`; what the viewer should hear goes to
 * `announce`. The element's own events then report the change, which is what
 * the overlay draws. No state and no effect: the player builds them each
 * render.
 *
 * @param element - The player's `<video>`.
 * @param announce - The player's polite status.
 * @returns The commands.
 *
 * @example
 * ```ts
 * const { togglePlay, skip } = mediaControls(element, setAnnouncement);
 * skip(-10);
 * ```
 */
export function mediaControls(
  element: HTMLVideoElement,
  announce: (text: string) => void,
): MediaControls {
  /** Plays when paused, pauses when playing. */
  function togglePlay(): void {
    if (element.paused) {
      announce("Playing");
      // A refused play (autoplay rules) leaves it paused; nothing to report.
      element.play()?.catch(() => undefined);
    } else {
      announce("Paused");
      element.pause();
    }
  }

  /**
   * Moves the position to `to`, clamped to the video's length.
   *
   * @param to - The new position, in seconds.
   */
  function seekTo(to: number): void {
    const length = seconds(element.duration);
    element.currentTime = Math.min(Math.max(0, to), length);
  }

  /**
   * Moves the position by `by` seconds.
   *
   * @param by - Seconds, negative to go back.
   */
  function skip(by: number): void {
    seekTo(element.currentTime + by);
  }

  /**
   * Sets the volume, clamped to 0–1, unmuting for any audible level.
   *
   * @param value - The new volume.
   */
  function setVolume(value: number): void {
    const volume = Math.min(1, Math.max(0, value));
    element.volume = volume;
    if (volume > 0) {
      element.muted = false;
    }
    announce(`Volume ${Math.round(volume * 100)}%`);
  }

  /**
   * Moves the volume by `by`, from 0 while muted.
   *
   * @param by - The step, negative to lower it.
   */
  function nudgeVolume(by: number): void {
    setVolume((element.muted ? 0 : element.volume) + by);
  }

  /** Mutes or unmutes. */
  function toggleMute(): void {
    element.muted = !element.muted;
    announce(element.muted ? "Muted" : "Unmuted");
  }

  return { togglePlay, seekTo, skip, setVolume, nudgeVolume, toggleMute };
}
