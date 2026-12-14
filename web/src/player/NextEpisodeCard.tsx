import "../ui/buttons.css";
import "./NextEpisodeCard.css";

import {
  type MouseEvent,
  type ReactElement,
  useEffect,
  useRef,
  useState,
} from "react";

import { PlayIcon } from "../ui/icons";
import { IsolatedText } from "../ui/IsolatedText";
import { isModifiedClick } from "./isModifiedClick";
import type { NextUp } from "./nextEpisode";

/** How long the card counts down before it plays the next episode, in seconds. */
export const NEXT_EPISODE_COUNTDOWN_SECONDS = 10;

/** One step of the countdown, in ms. */
const TICK_MS = 1000;

/** Props for {@link NextEpisodeCard}. */
export interface NextEpisodeCardProps {
  /** The episode it offers. */
  next: NextUp;
  /** Whether the countdown runs: while the episode plays or has ended, not while paused. */
  running: boolean;
  /** Whether the episode has ended, which names the dismiss button Cancel. */
  ended: boolean;
  /** Plays the next episode: at the end of the countdown, or on Play now. */
  onPlay: () => void;
  /** Hides the card, to watch the credits or stay. */
  onDismiss: () => void;
  /**
   * Keeps the card mounted but out of sight, and out of the accessibility
   * tree, while something else holds its corner (#1336); the countdown is
   * unaffected. False by default.
   */
  hidden?: boolean;
}

/**
 * Whether the page is in front of the viewer, kept up to date: the countdown
 * holds while the tab is hidden, so nobody misses the hand-over.
 *
 * @returns True while `document.visibilityState` is `visible`.
 */
function usePageVisible(): boolean {
  const [visible, setVisible] = useState(
    () => document.visibilityState === "visible",
  );
  useEffect(() => {
    /** Mirrors the page's visibility. */
    const update = (): void =>
      setVisible(document.visibilityState === "visible");
    document.addEventListener("visibilitychange", update);
    return () => document.removeEventListener("visibilitychange", update);
  }, []);
  return visible;
}

/**
 * The "Up next" card the player shows near an episode's end (ADR 0036,
 * #1310): the next episode's frame, label and title, and a countdown that
 * plays it when it runs out.
 *
 * The countdown steps once a second while `running` and the tab is visible,
 * and holds otherwise; it calls `onPlay` once. Play now plays at once (its
 * `href` stays for a middle click, but a plain click goes through `onPlay`,
 * so the hand-over is recorded first). Watch credits, or Cancel once the
 * episode has ended, calls `onDismiss`. With `hidden`, the card stays mounted
 * but is not drawn, so its countdown carries on and it comes back where it
 * left off.
 *
 * Accessibility: a region named "Up next"; the title is isolated text; the
 * changing number is not a live region, since the player announces the
 * card once when it appears. A `hidden` card is out of the accessibility
 * tree and the tab order.
 *
 * @param props - The offer, the countdown's state and the two actions.
 * @returns The card.
 *
 * @example
 * ```tsx
 * <NextEpisodeCard next={next} running={playing || ended} ended={ended} onPlay={handOver} onDismiss={dismiss} />
 * ```
 */
export function NextEpisodeCard({
  next,
  running,
  ended,
  onPlay,
  onDismiss,
  hidden = false,
}: NextEpisodeCardProps): ReactElement {
  const [remaining, setRemaining] = useState(NEXT_EPISODE_COUNTDOWN_SECONDS);
  const visible = usePageVisible();
  const counting = running && visible && remaining > 0;
  // Read through a ref, so a parent's new callback never restarts a step.
  const onPlayRef = useRef(onPlay);
  useEffect(() => {
    onPlayRef.current = onPlay;
  });
  const played = useRef(false);

  // Restarted whenever counting resumes, so a resumed countdown waits a full
  // second; it stops itself at zero, where `counting` turns false.
  useEffect(() => {
    if (!counting) {
      return undefined;
    }
    const timer = setInterval(
      () => setRemaining((left) => Math.max(0, left - 1)),
      TICK_MS,
    );
    return () => clearInterval(timer);
  }, [counting]);

  useEffect(() => {
    if (remaining <= 0 && !played.current) {
      played.current = true;
      onPlayRef.current();
    }
  }, [remaining]);

  /**
   * Plays at once, through `onPlay` rather than the link's own navigation;
   * a Cmd, Ctrl, Shift or Alt click is left to the browser, for a new tab.
   *
   * @param event - The link's click.
   */
  function playNow(event: MouseEvent<HTMLAnchorElement>): void {
    if (isModifiedClick(event)) {
      return;
    }
    event.preventDefault();
    if (!played.current) {
      played.current = true;
      onPlay();
    }
  }

  return (
    <section className="next-episode" aria-label="Up next" hidden={hidden}>
      <div className="next-episode__frame">
        {next.imageUrl !== undefined && (
          <img
            className="next-episode__image"
            src={next.imageUrl}
            alt=""
            decoding="async"
          />
        )}
        <div
          className="next-episode__progress"
          aria-hidden="true"
          // A width, not a colour: the CSSOM style prop the CSP admits.
          style={{
            width: `${(remaining / NEXT_EPISODE_COUNTDOWN_SECONDS) * 100}%`,
          }}
        />
      </div>
      <div className="next-episode__body">
        <p className="next-episode__eyebrow">Up next</p>
        <p className="next-episode__label">{next.episodeLabel}</p>
        <p className="next-episode__title">
          <IsolatedText text={next.title} />
        </p>
        <p className="next-episode__countdown">Playing in {remaining}s</p>
        <div className="next-episode__actions">
          <a
            className="button button--primary"
            href={next.href}
            onClick={playNow}
          >
            <PlayIcon />
            Play now
          </a>
          <button
            type="button"
            className="button button--quiet"
            onClick={onDismiss}
          >
            {ended ? "Cancel" : "Watch credits"}
          </button>
        </div>
      </div>
    </section>
  );
}
