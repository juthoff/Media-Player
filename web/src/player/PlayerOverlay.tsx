import "../ui/buttons.css";
import "./PlayerOverlay.css";

import {
  type MouseEvent,
  type PointerEvent,
  type ReactElement,
  type ReactNode,
  useId,
} from "react";

import { formatClock } from "../ui/format";
import {
  ArrowLeftIcon,
  ExitFullscreenIcon,
  FullscreenIcon,
  MutedIcon,
  NextEpisodeIcon,
  PauseIcon,
  PlayIcon,
  SkipBackIcon,
  SkipForwardIcon,
  SubtitlesIcon,
  VolumeIcon,
} from "../ui/icons";
import { IsolatedText } from "../ui/IsolatedText";
import { takeOverClick } from "../ui/isModifiedClick";
import { SEEK_STEP_SECONDS } from "./playerKeys";
import type { PlaybackContext } from "./usePlayback";

/** Props for {@link PlayerOverlay}. */
export interface PlayerOverlayProps {
  /** The title line and the Back route. */
  heading: PlaybackContext;
  /** Whether the video is playing. */
  playing: boolean;
  /** The playback position, in seconds. */
  currentTime: number;
  /** The video's length in seconds; 0 while unknown. */
  duration: number;
  /** Where the buffered range around the position ends, in seconds. */
  bufferedEnd: number;
  /** The volume, 0 to 1. */
  volume: number;
  /** Whether the sound is muted. */
  muted: boolean;
  /**
   * Whether the video is held up, waiting for data or for a renewed stream
   * URL (#61): draws the spinner, whether or not the controls are shown.
   */
  buffering: boolean;
  /** Whether the player fills the screen. */
  fullscreen: boolean;
  /** Whether this browser can make it fill the screen. */
  canFullscreen: boolean;
  /** Whether the controls are shown; hidden ones stay in the DOM. */
  visible: boolean;
  /** Whether the Audio & subtitles panel is open. */
  panelOpen: boolean;
  /** Whether the title has anything for that panel. */
  hasPanel: boolean;
  /** Plays or pauses. */
  onTogglePlay: () => void;
  /** Moves the position by `by` seconds. */
  onSkip: (by: number) => void;
  /** Moves the position to `to` seconds. */
  onSeek: (to: number) => void;
  /** Sets the volume, 0 to 1. */
  onVolume: (value: number) => void;
  /** Mutes or unmutes. */
  onToggleMute: () => void;
  /** Enters or leaves full screen. */
  onToggleFullscreen: () => void;
  /** Opens or closes the panel. */
  onTogglePanel: () => void;
  /** The panel's content: the audio and subtitle menus. */
  panel?: ReactNode;
  /** The route of the episode after this one; without it, no Next episode link. */
  nextHref?: string | undefined;
  /**
   * Takes over a click on Next episode instead of the link's own navigation,
   * as the Up next card's Play now does; without it the link navigates as any
   * link does. The `href` stays either way, for a middle-click or a new tab.
   */
  onNext?: (() => void) | undefined;
  /**
   * Takes over a click on Back instead of the link's own navigation, which
   * would push the title's detail on top of the player's history entry; without
   * it the link navigates as any link does. The `href` stays either way.
   */
  onBack?: (() => void) | undefined;
  /**
   * A press on the empty part of the top or bottom bar (#1389): the bar's
   * own gradient or a wrapper around its controls. `Player` notes it for the
   * click that follows.
   */
  onEmptyBarPointerDown?:
    ((event: PointerEvent<HTMLDivElement>) => void) | undefined;
  /**
   * A noted press that no click on a bar's empty part will follow: the
   * browser cancelled it, or a press or click landed on a control, the title
   * or the panel instead, which own theirs.
   */
  onForgetBarPress?: (() => void) | undefined;
  /** A click on the empty part of the top or bottom bar (#1389). */
  onEmptyBarClick?: ((event: MouseEvent<HTMLDivElement>) => void) | undefined;
}

/**
 * What on an overlay bar is not its empty part: the controls, the title and
 * the Audio & subtitles panel, each of which owns its own presses (#1389).
 * It sits beside the bars' markup below, which it has to match (#1396).
 */
const BAR_CONTENT =
  "a, button, input, select, textarea, label, h2, [role=group]";

/**
 * Whether a press on an overlay bar landed on its empty part: the bar's own
 * gradient or a wrapper around its controls, not a control, the title or the
 * panel (#1389).
 *
 * @param target - The press's target.
 * @param bar - The bar the press landed on; the search stops there, so what
 *   the player happens to be mounted inside never counts.
 * @returns True for the bar's empty part.
 */
function isEmptyBarTarget(target: EventTarget, bar: Element): boolean {
  if (!(target instanceof Element)) {
    return false;
  }
  const content = target.closest(BAR_CONTENT);
  return content === null || !bar.contains(content);
}

/**
 * A ratio as a CSS percentage, clamped to 0–100 and 0 for an unknown whole.
 *
 * @param part - The part.
 * @param whole - The whole.
 * @returns E.g. `25%`.
 */
function percent(part: number, whole: number): string {
  if (!(whole > 0)) {
    return "0%";
  }
  return `${Math.min(100, Math.max(0, (part / whole) * 100))}%`;
}

/**
 * The player's own controls (ADR 0036, #1308), drawn over the video: Back and
 * the title line at the top, play or pause with ten-second skips in the
 * middle, and along the bottom the scrubber with its buffered range, the
 * elapsed and remaining time, mute and volume, Next episode (given
 * `nextHref`; a click goes to `onNext` instead, given one), the Audio &
 * subtitles panel and full screen. While `buffering`, a spinner ring turns
 * in the centre, around the play button when the controls are shown and
 * alone when they have faded (#61).
 *
 * Stateless: `Player` owns the media state, the auto-hide timer and the
 * keyboard. Hidden controls only fade out and stay in the DOM and the tab
 * order, so a keyboard user who tabs to one wakes them rather than losing it.
 *
 * Accessibility: every control is a named button, link or range input; the
 * scrubber's value is read as time (`1:05 of 1:30:00`) and the volume's as a
 * percentage. The title line is the player's `<h2>`, its server text isolated.
 * The spinner is decorative and hidden from assistive technology; `Player`
 * announces a wait that lasts through its status.
 *
 * @param props - The media state and the callbacks.
 * @returns The overlay.
 *
 * @example
 * ```tsx
 * <PlayerOverlay heading={context} playing currentTime={65} duration={5400} … />
 * ```
 */
export function PlayerOverlay({
  heading,
  playing,
  currentTime,
  duration,
  bufferedEnd,
  volume,
  muted,
  buffering,
  fullscreen,
  canFullscreen,
  visible,
  panelOpen,
  hasPanel,
  onTogglePlay,
  onSkip,
  onSeek,
  onVolume,
  onToggleMute,
  onToggleFullscreen,
  onTogglePanel,
  panel,
  nextHref,
  onNext,
  onBack,
  onEmptyBarPointerDown,
  onForgetBarPress,
  onEmptyBarClick,
}: PlayerOverlayProps): ReactElement {
  const panelId = useId();
  /**
   * A bar's handler for one kind of event (#1424): the one place the
   * empty-or-content rule is applied. An event on the bar's empty part goes
   * to `onEmpty`; one on its content is a press to forget, since the
   * control, title or panel it landed on owns it.
   *
   * @param onEmpty - What takes the event when it landed on the empty part.
   * @returns The handler to put on the bar.
   */
  const dispatchBarEvent =
    <E extends MouseEvent<HTMLDivElement>>(
      onEmpty: ((event: E) => void) | undefined,
    ) =>
    (event: E): void => {
      if (isEmptyBarTarget(event.target, event.currentTarget)) {
        // E keeps each callback's own event type: React's PointerEvent extends MouseEvent, and
        // `Player` reads `pointerType` off the press, so widening both to MouseEvent would lose it.
        onEmpty?.(event);
      } else {
        onForgetBarPress?.();
      }
    };
  /**
   * What each bar hands to `Player` (#1389, #1396): a press or click on its
   * empty part as such, and one on its content, or a cancelled press, as a
   * press to forget.
   */
  const barHandlers = {
    onPointerDown: dispatchBarEvent(onEmptyBarPointerDown),
    // No empty-or-content check: a cancelled press is forgotten wherever on the bar it began.
    onPointerCancel: onForgetBarPress,
    onClick: dispatchBarEvent(onEmptyBarClick),
  };

  /**
   * Hands a Next episode click to `onNext`, given one, in place of the
   * link's navigation; without it the click is left to the browser.
   *
   * @param event - The link's click.
   */
  function handleNext(event: MouseEvent<HTMLAnchorElement>): void {
    if (onNext !== undefined) {
      takeOverClick(event, onNext);
    }
  }

  /**
   * Hands a Back click to `onBack`, given one, in place of the link's
   * navigation; without it the click is left to the browser.
   *
   * @param event - The link's click.
   */
  function handleBack(event: MouseEvent<HTMLAnchorElement>): void {
    if (onBack !== undefined) {
      takeOverClick(event, onBack);
    }
  }

  const length = duration > 0 ? duration : 0;
  const shownVolume = muted ? 0 : volume;
  return (
    <>
      {/* Beside the controls, not among them: they fade when idle, and a
          viewer who touches nothing must still see that the video is held up.
          Decorative; `Player` announces a wait that lasts. With no role or
          name, its class name is how the tests here and of `Player` and
          `PlayerPage` find it: a rename goes through them too. */}
      {buffering && (
        <div className="player-overlay__buffering" aria-hidden="true" />
      )}
      <div
        className={
          visible ? "player-overlay" : "player-overlay player-overlay--hidden"
        }
      >
        {/* A new kind of interactive child in either bar must match
          BAR_CONTENT above, or a touch tap on it hides the controls. */}
        <div className="player-overlay__top" {...barHandlers}>
          <a
            className="player-overlay__back round-button"
            href={heading.backHref}
            onClick={handleBack}
            aria-label="Back"
          >
            <ArrowLeftIcon />
          </a>
          <h2 className="player-overlay__title">
            {heading.seriesTitle !== null && (
              <>
                <IsolatedText text={heading.seriesTitle} />
                {" · "}
              </>
            )}
            {heading.episodeLabel !== null && (
              <>
                <span className="player-overlay__label">
                  {heading.episodeLabel}
                </span>
                {" · "}
              </>
            )}
            <IsolatedText text={heading.name} />
          </h2>
        </div>

        <div className="player-overlay__centre">
          <button
            type="button"
            className="player-overlay__skip"
            aria-label={`Back ${SEEK_STEP_SECONDS} seconds`}
            onClick={() => onSkip(-SEEK_STEP_SECONDS)}
          >
            <SkipBackIcon />
          </button>
          <button
            type="button"
            className="player-overlay__play"
            aria-label={playing ? "Pause" : "Play"}
            onClick={onTogglePlay}
          >
            {playing ? <PauseIcon /> : <PlayIcon />}
          </button>
          <button
            type="button"
            className="player-overlay__skip"
            aria-label={`Forward ${SEEK_STEP_SECONDS} seconds`}
            onClick={() => onSkip(SEEK_STEP_SECONDS)}
          >
            <SkipForwardIcon />
          </button>
        </div>

        <div className="player-overlay__bottom" {...barHandlers}>
          {panelOpen && hasPanel && (
            <div
              id={panelId}
              className="player-overlay__panel"
              role="group"
              aria-label="Audio & subtitles"
            >
              {panel}
            </div>
          )}
          <div className="player-overlay__timeline">
            <span className="player-overlay__elapsed">
              {formatClock(currentTime)}
            </span>
            <div className="player-overlay__scrubber">
              <div className="player-overlay__track" aria-hidden="true">
                <div
                  className="player-overlay__buffered"
                  // Widths, not colours: the CSSOM style prop the CSP admits.
                  style={{ width: percent(bufferedEnd, length) }}
                />
                <div
                  className="player-overlay__played"
                  style={{ width: percent(currentTime, length) }}
                />
              </div>
              <input
                type="range"
                className="player-overlay__seek"
                aria-label="Seek"
                min={0}
                max={length}
                step="any"
                value={Math.min(currentTime, length)}
                aria-valuetext={`${formatClock(currentTime)} of ${formatClock(length)}`}
                onChange={(event) => onSeek(Number(event.target.value))}
              />
            </div>
            <span className="player-overlay__remaining">
              -{formatClock(Math.max(0, length - currentTime))}
            </span>
          </div>
          <div className="player-overlay__controls">
            <div className="player-overlay__volume">
              <button
                type="button"
                className="player-overlay__icon-button"
                aria-label={muted ? "Unmute" : "Mute"}
                onClick={onToggleMute}
              >
                {muted || volume === 0 ? <MutedIcon /> : <VolumeIcon />}
              </button>
              <input
                type="range"
                className="player-overlay__volume-slider"
                aria-label="Volume"
                min={0}
                max={1}
                step={0.05}
                value={shownVolume}
                aria-valuetext={`${Math.round(shownVolume * 100)}%`}
                onChange={(event) => onVolume(Number(event.target.value))}
              />
            </div>
            <div className="player-overlay__end">
              {nextHref !== undefined && (
                <a
                  className="player-overlay__icon-button"
                  href={nextHref}
                  aria-label="Next episode"
                  onClick={handleNext}
                >
                  <NextEpisodeIcon />
                </a>
              )}
              {hasPanel && (
                <button
                  type="button"
                  className="player-overlay__icon-button"
                  aria-label="Audio & subtitles"
                  aria-expanded={panelOpen}
                  aria-controls={panelOpen ? panelId : undefined}
                  onClick={onTogglePanel}
                >
                  <SubtitlesIcon />
                </button>
              )}
              {canFullscreen && (
                <button
                  type="button"
                  className="player-overlay__icon-button"
                  aria-label={fullscreen ? "Exit full screen" : "Full screen"}
                  onClick={onToggleFullscreen}
                >
                  {fullscreen ? <ExitFullscreenIcon /> : <FullscreenIcon />}
                </button>
              )}
            </div>
          </div>
        </div>
      </div>
    </>
  );
}
