import "./Player.css";

import {
  type ReactElement,
  type SyntheticEvent,
  useEffect,
  useRef,
  useState,
} from "react";

import { replaceRoute, routeHash } from "../route";
import { isTouchDevice } from "./touchDevice";
import { AudioMenu } from "./AudioMenu";
import { isNonEmpty } from "./languageMatch";
import { mediaControls } from "./mediaControls";
import { INITIAL_MEDIA, type MediaState, mediaStateOf } from "./mediaState";
import {
  NEXT_EPISODE_COUNTDOWN_SECONDS,
  NextEpisodeCard,
} from "./NextEpisodeCard";
import type { NextUp } from "./nextEpisode";
import { PlayerOverlay } from "./PlayerOverlay";
import {
  isSelectable,
  type SubtitleTrack,
  subtitleLabel,
} from "./subtitleChoice";
import { SubtitleMenu } from "./SubtitleMenu";
import { type PlayerAudio, useAudioSwitch } from "./useAudioSwitch";
import { useAutoHide } from "./useAutoHide";
import { useFullscreen, type WebkitVideo } from "./useFullscreen";
import type { MediaFailure, PlaybackContext } from "./usePlayback";
import { usePlayerKeys } from "./usePlayerKeys";
import { usePressIntent } from "./usePressIntent";
import type { PlaybackSample } from "./useProgressRecorder";
import { useProgressSampler } from "./useProgressSampler";
import { useStallWatch } from "./useStallWatch";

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

// The audio menu's state is defined beside the hook that switches the
// browser's track on it (`./useAudioSwitch`); re-exported for the player's
// callers, which import the player's prop types from here.
export type { PlayerAudio };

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
   * The overlay's title line and Back route; without it, the title alone
   * and Back to home.
   */
  context?: PlaybackContext;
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
  /**
   * Whether a later metadata load, a renewed URL, starts playing again, as
   * after a renewal mid-playback. The first load always plays (#53).
   */
  resume?: boolean;
  /** The subtitle menu and the loaded track; without it, neither is shown. */
  subtitles?: PlayerSubtitles;
  /**
   * The audio menu's state; without it, the menu is never shown. Even with
   * it, the menu appears only once loaded metadata shows the browser can
   * switch tracks.
   */
  audio?: PlayerAudio;
  /**
   * Receives where playback is, to be recorded (#1309): every
   * `PROGRESS_INTERVAL_MS` while playing, on pause, after a seek, at the end,
   * when the tab is hidden or closed, and when the player is left. Nothing is
   * reported before metadata loads. The stream URL is never part of it.
   */
  onSample?: (sample: PlaybackSample) => void;
  /**
   * The episode after this one (#1310): offered as Next episode in the
   * overlay, and by the Up next card near the end. Without it, neither.
   */
  next?: NextUp | undefined;
  /**
   * Leaves the player for `href`, its Back route: on Back and on the Escape
   * that has nothing else to close. The app goes back through the history
   * when the entry before the player is that route, so the title's detail can
   * close to the page beneath it rather than to the player. Without it, the
   * player's own history entry is replaced by `href`: leaving never pushes.
   */
  onLeave?: ((href: string) => void) | undefined;
  /**
   * Whether the first play in this player enters full screen (#30): on a
   * phone or tablet the in-app view fills the screen anyway, so playback goes
   * straight to full screen, and leaving full screen (the button, Escape or
   * the platform's own control) leaves the player, as Back does.
   * Defaults to {@link isTouchDevice}; tests and stories pass it.
   */
  fullscreenOnPlay?: boolean;
  /**
   * Whether the stream URL is being renewed (#61): the overlay then shows the
   * buffering spinner, as it does while the video waits for data. It is not
   * announced here; the caller says so itself (`PlayerView`).
   */
  reconnecting?: boolean;
}

/**
 * How long, in milliseconds, the video may wait for data before the wait is
 * announced (#61). The spinner shows at once; a screen reader hears of a wait
 * only once it has lasted longer than a moment, so a short rebuffer or a seek
 * stays quiet.
 */
export const BUFFERING_ANNOUNCE_MS = 2000;

/** What the player's polite status says once a wait has lasted (#61). */
const BUFFERING_ANNOUNCEMENT = "Buffering…";

/**
 * How long before the end the Up next card appears, in seconds. A shorter
 * file shows it only at its end.
 */
export const UP_NEXT_LEAD_SECONDS = 20;

/**
 * Plays one library item full-viewport, under the client's own controls
 * (ADR 0036, #1308).
 *
 * The server never transcodes (ADR 0005), so the client hands the signed URL
 * to a `<video>` and lets the browser issue its own range requests. Obtaining
 * and renewing the URL is the caller's job (`usePlayback`); this component
 * makes no network call of its own. A title plays as it opens, from `startAt`,
 * once its metadata loads; a refused autoplay leaves it paused under its
 * controls (#53). It reports the element's errors through `onError` and,
 * given a `startAt` and `resume`, picks up where a failed URL left off.
 *
 * The `<video>` has no native controls: {@link PlayerOverlay} draws Back and
 * the title line, play and the ten-second skips, the scrubber, volume, full
 * screen and the Audio & subtitles panel, which holds the
 * {@link SubtitleMenu} and the {@link AudioMenu}. The overlay fades after
 * three seconds without input while playing, and the keyboard drives
 * everything (`playerKeys`). A mouse click on the video plays or pauses; a
 * touch or pen tap only shows or hides the controls (#1327). On an iPhone, full screen hands the video to
 * Safari's own player, which brings its own controls. On a phone or tablet
 * (`fullscreenOnPlay`), the first play also enters full screen, and full
 * screen ending leaves the player (#30).
 *
 * Given `subtitles`, it mounts the chosen track's already-fetched Blob URL as
 * a `<track>`; choosing and fetching are the caller's (`useSubtitle`). Given
 * `audio`, it switches the browser's `audioTracks` to the chosen position on
 * every metadata load and every new choice, and offers the audio menu only
 * where that list exists and lines up with the server's. Track menus belong
 * here rather than in a caller because the stream URL is the same for every
 * track (ADR 0019).
 *
 * Given `onSample`, it reports where playback is, for `useProgressRecorder`
 * to record; when to sample is decided here, what to send there.
 *
 * Given `next`, the overlay links to the next episode, and the
 * {@link NextEpisodeCard} appears {@link UP_NEXT_LEAD_SECONDS} before the end
 * (or at the end of a shorter file), counting down while the video plays or
 * has ended. The hand-over records this episode as finished, then routes to
 * the next; a dismissed card stays away for this title. While the Audio &
 * subtitles panel is open the card is hidden, its countdown running on.
 * Within that window (the card due, dismissed or hidden alike) the overlay's
 * Next episode hands over the same way; before it, the link only moves on,
 * so a title skipped mid-film keeps its place as in progress (#1335). Either
 * way the next episode replaces this one's history entry rather than pushing
 * one, and leaving goes through `onLeave`, so the entry before the player is
 * still the page Back leads to.
 *
 * Accessibility: every control is a named button, link or slider; actions
 * are announced through one polite status that is always in the page; the
 * title line is an `<h2>`, so the page that hosts the player owns the `<h1>`.
 * A subtitle file that fails to load is announced as a `status`, and playback
 * carries on without it.
 *
 * Seven hooks carry a concern each: `useAudioSwitch` the browser's audio
 * track, `useFullscreen` full screen, `useAutoHide` the idle fade,
 * `usePressIntent` what a click on the video or an empty bar means,
 * `usePlayerKeys` the shortcuts, `useProgressSampler` when to sample,
 * `useStallWatch` a video stuck waiting for data (#56). A hook's
 * effects run at the position of its call, so the order of the calls in the
 * body is the order of the player's effects. The commands on the element
 * (play, seek, volume, mute) are `mediaControls`, and the state mirrored from
 * its events is `mediaStateOf`; neither has an effect. The Up next window
 * stays here (#1553): it is derived from the media state and written by the
 * player's own handlers, so a hook would only take that state in and hand
 * setters back.
 *
 * @example
 * ```tsx
 * <Player title="Night of the Living Dead" context={context} streamUrl={stream.url} onError={renew} />
 * ```
 */
export function Player({
  title,
  context,
  streamUrl,
  onError,
  onLoaded,
  startAt = 0,
  resume = false,
  subtitles,
  audio,
  onSample,
  next,
  onLeave = replaceRoute,
  fullscreenOnPlay,
  reconnecting = false,
}: PlayerProps): ReactElement {
  const stage = useRef<HTMLDivElement>(null);
  const video = useRef<WebkitVideo>(null);
  const [media, setMedia] = useState<MediaState>(INITIAL_MEDIA);
  const [panelOpen, setPanelOpen] = useState(false);
  const [announcement, setAnnouncement] = useState("");
  // The subtitle track last chosen in this player, for C to turn back on.
  const lastSubtitle = useRef<number | null>(null);
  // Whether this player has routed away (Back, Escape, the next episode), so
  // the full-screen exit that follows does not leave again (#30). Set only by
  // `routeAway`, together with the navigation (#42).
  const routedAway = useRef(false);

  // Up next (#1310): the card shows near the end of a long enough file, or at
  // the end of any, until the viewer dismisses it for this title.
  const [ended, setEnded] = useState(false);
  const [upNextDismissed, setUpNextDismissed] = useState(false);
  // Set by the first metadata load: before it, position and length mean nothing.
  const [loaded, setLoaded] = useState(false);
  const nearEnd =
    loaded &&
    media.duration > UP_NEXT_LEAD_SECONDS &&
    media.duration - media.currentTime <= UP_NEXT_LEAD_SECONDS;
  // The Up next window: when the card is due, whether or not it was dismissed
  // or is hidden under the panel. Inside it, the overlay's Next episode hands
  // over as Play now does (#1335); outside it, it only moves on.
  const upNextDue = next !== undefined && (ended || nearEnd);
  const upNextShown = upNextDue && !upNextDismissed;
  // Announced once, as it first appears: adjusted during render, not in an
  // effect, so the announcement lands with the card.
  const [upNextAnnounced, setUpNextAnnounced] = useState(false);
  if (upNextShown && !upNextAnnounced) {
    setUpNextAnnounced(true);
    setAnnouncement(
      `Next episode in ${NEXT_EPISODE_COUNTDOWN_SECONDS} seconds.`,
    );
  }

  // The browser's audio track follows the choice (`useAudioSwitch`): its two
  // effects run here, before every other effect of the player. `aligned` says
  // whether the browser's list lines up with the server's, which is what the
  // audio menu waits for.
  const audioSwitch = useAudioSwitch(audio);
  const { aligned } = audioSwitch;

  // The subtitle choice the props carry is the last one too.
  useEffect(() => {
    if (subtitles?.selected != null) {
      lastSubtitle.current = subtitles.selected;
    }
  }, [subtitles?.selected]);

  // Full screen (`useFullscreen`): its listener effect runs here. On a phone
  // or tablet, full screen ending leaves the player (#30).
  const { fullscreen, canFullscreen, toggleFullscreen, leaveFullscreen } =
    useFullscreen(stage, video, leaveOnFullscreenExit);

  const hasAudioMenu = aligned && (audio?.tracks.length ?? 0) >= 2;
  const hasPanel = (subtitles?.tracks.length ?? 0) > 0 || hasAudioMenu;
  // The panel exists only while the title has something for it; a stale
  // `panelOpen` must not pin the controls on screen.
  const panelShown = panelOpen && hasPanel;
  const { visible, wake, hide } = useAutoHide(media.playing && !panelShown);
  const heading: PlaybackContext = context ?? {
    name: title,
    seriesTitle: null,
    episodeLabel: null,
    backHref: routeHash({ page: "home" }),
  };

  // The commands the controls and the keys give the <video> (`mediaControls`).
  const {
    togglePlay: toggleMediaPlay,
    seekTo,
    skip,
    setVolume,
    nudgeVolume,
    toggleMute,
  } = mediaControls(video, setAnnouncement);

  // Read once: whether this player's first play enters full screen (#30).
  const [enterFullscreenOnPlay] = useState(
    () => fullscreenOnPlay ?? isTouchDevice(),
  );
  // Whether that first play has happened: leaving full screen afterwards is
  // the viewer's choice, never undone by the next play.
  const askedFullscreen = useRef(false);

  /**
   * Plays or pauses, as every control and shortcut does. The first play on a
   * touch device also enters full screen, inside the same press, since a
   * browser grants full screen only to a user gesture; a refusal is ignored.
   * Playback starts first: Safari's `webkitEnterFullscreen` throws while the
   * video has no metadata yet, and that must not stop the play.
   */
  function togglePlay(): void {
    const firstPlay =
      enterFullscreenOnPlay &&
      !askedFullscreen.current &&
      video.current?.paused === true;
    toggleMediaPlay();
    if (firstPlay) {
      askedFullscreen.current = true;
      if (!fullscreen) {
        try {
          toggleFullscreen();
        } catch {
          // Safari's player refused the video; the in-app view plays on.
        }
      }
    }
  }

  /**
   * Passes a menu choice on, remembering it for C.
   *
   * @param position - The chosen track, or null for off.
   */
  function selectSubtitle(position: number | null): void {
    if (position !== null) {
      lastSubtitle.current = position;
    }
    subtitles?.onSelect(position);
  }

  /** Turns subtitles off, or back on to the last choice or the first track that can be shown. */
  function toggleSubtitles(): void {
    if (subtitles === undefined) {
      return;
    }
    if (subtitles.selected !== null) {
      subtitles.onSelect(null);
      setAnnouncement("Subtitles off");
      return;
    }
    const last = lastSubtitle.current;
    const choice =
      last !== null && subtitles.tracks[last] !== undefined
        ? last
        : subtitles.tracks.findIndex(isSelectable);
    if (choice >= 0) {
      subtitles.onSelect(choice);
      setAnnouncement("Subtitles on");
    }
  }

  // What a click on the video or on the empty part of an overlay bar means
  // (#1327, #1389): each handler notes or reads the press before the click,
  // with this render's `visible`, `togglePlay` and `hide`.
  const {
    handleVideoPointerDown,
    forgetVideoPress,
    handleVideoClick,
    handleEmptyBarPointerDown,
    forgetBarPress,
    handleEmptyBarClick,
  } = usePressIntent(visible, togglePlay, hide);

  /** Dismisses the Up next card for this title, stopping its countdown. */
  function dismissUpNext(): void {
    setUpNextDismissed(true);
  }

  /**
   * Escape, one layer per press (#1324): closes the panel (which brings back
   * an Up next card hidden under it), else dismisses a showing Up next card
   * as its own button does, else leaves full screen, else leaves the player.
   * On a phone or tablet, leaving full screen leaves the player as well
   * (`leaveOnFullscreenExit`, #30).
   */
  function escape(): void {
    if (panelShown) {
      setPanelOpen(false);
    } else if (upNextShown) {
      dismissUpNext();
    } else if (!leaveFullscreen()) {
      // Not in full screen, so there was none to leave: leave the player.
      leave();
    }
  }

  /** Leaves the player for its Back route, as Back and the last Escape do. */
  function leave(): void {
    routeAway(heading.backHref, onLeave);
  }

  /**
   * The one way out of the player (#42): marks it as routed away, then
   * navigates, so the late full-screen exit the route change causes never
   * leaves a second time (see {@link leaveOnFullscreenExit}). Every route
   * away from the player goes through here.
   *
   * @param href - Where to go.
   * @param go - How to get there; the replace-route step unless the caller
   *   was given another (`onLeave`).
   *
   * @example
   * ```ts
   * routeAway(next.href); // the next episode, replacing this entry
   * ```
   */
  function routeAway(
    href: string,
    go: (href: string) => void = replaceRoute,
  ): void {
    routedAway.current = true;
    go(href);
  }

  /**
   * On a phone or tablet, full screen ending closes the player (#30), as the
   * first play entered it: the in-app view there is nothing to go back to.
   * Not once the video has ended, since Safari closes its own player then
   * and the Up next card must still show. Not once the player has already
   * routed away either: the route change takes the stage out of full screen,
   * and that late exit must not leave a second time (a second
   * `history.back()`, or away from the next episode).
   */
  function leaveOnFullscreenExit(): void {
    if (
      enterFullscreenOnPlay &&
      !routedAway.current &&
      video.current?.ended !== true
    ) {
      leave();
    }
  }

  // The shortcuts (`usePlayerKeys`): its two keydown effects run here, and
  // its listener always calls this render's handlers and `wake`.
  usePlayerKeys(
    {
      togglePlay,
      skip,
      nudgeVolume,
      toggleFullscreen,
      toggleMute,
      toggleSubtitles,
      escape,
    },
    wake,
  );

  // Progress samples (#1309): the interval while playing and the samples as
  // the tab is hidden or the player is left are `useProgressSampler`'s, whose
  // three effects run here, after every other effect of the player. The
  // handlers below take the samples that follow a media event with
  // `emitSample`; `markLoaded` lets samples through by a ref kept beside `loaded`.
  const { emitSample, markLoaded } = useProgressSampler(
    video,
    media.playing,
    onSample,
  );

  // A video left waiting for data while meant to play (#56), reported as a
  // stall; usePlayback renews on it only once the URL has expired.
  useStallWatch(video, (currentTime) => {
    onError?.(currentTime, { playing: true, stalled: true });
  });

  // A wait for data is announced only once it has lasted (#61); the spinner
  // itself follows `media.waiting` at once. When the wait ends, the text is
  // taken back if it is still what the status says, so the next long wait
  // changes the status again and is heard.
  useEffect(() => {
    if (!media.waiting) {
      return undefined;
    }
    const timer = setTimeout(() => {
      setAnnouncement(BUFFERING_ANNOUNCEMENT);
    }, BUFFERING_ANNOUNCE_MS);
    return () => {
      clearTimeout(timer);
      setAnnouncement((current) =>
        current === BUFFERING_ANNOUNCEMENT ? "" : current,
      );
    };
  }, [media.waiting]);

  /**
   * Mirrors a pause, which ends a wait for data, and records the position.
   *
   * @param event - The element's `pause` event.
   */
  function handlePause(event: SyntheticEvent<HTMLVideoElement>): void {
    sync(event, false);
    emitSample("pause", event.currentTarget);
  }

  /**
   * Mirrors the element running out of data (#61). Only a video meant to
   * play is waiting: a seek while paused may fire the event too, and nothing
   * is held up then.
   *
   * @param event - The element's `waiting` event.
   */
  function handleWaiting(event: SyntheticEvent<HTMLVideoElement>): void {
    sync(event, !event.currentTarget.paused);
  }

  /**
   * Mirrors the end of a wait for data: playback moving again (`playing`) or
   * the source being dropped (`emptied`).
   *
   * @param event - The element's `playing` or `emptied` event.
   */
  function handleWaitOver(event: SyntheticEvent<HTMLVideoElement>): void {
    sync(event, false);
  }

  /**
   * Mirrors the end of the title, which ends a wait for data, and records it
   * as finished.
   *
   * @param event - The element's `ended` event.
   */
  function handleEnded(event: SyntheticEvent<HTMLVideoElement>): void {
    sync(event, false);
    setEnded(true);
    emitSample("ended", event.currentTarget);
  }

  /**
   * Mirrors a play, which leaves the end behind.
   *
   * @param event - The element's `play` event.
   */
  function handlePlay(event: SyntheticEvent<HTMLVideoElement>): void {
    sync(event);
    setEnded(false);
  }

  /**
   * Hands over to the next episode: records this one as finished, then
   * plays the next. The player is keyed by its item, so the route change
   * mounts a fresh one. Called by the Up next card and, within the Up next
   * window only, by the overlay's Next episode.
   */
  function handOver(): void {
    if (next === undefined) {
      return;
    }
    // Sets the recorder's finished mark first, so the `unmount` sample this
    // player sends as the route change replaces it carries `completed` too.
    emitSample("ended", video.current);
    routeAway(next.href);
  }

  /**
   * The overlay's Next episode before the Up next window (#1335): moves on
   * without recording this episode as finished, so it keeps its place as in
   * progress, and, like the hand-over, replaces the player's entry.
   */
  function skipToNext(): void {
    if (next !== undefined) {
      routeAway(next.href);
    }
  }

  /**
   * Mirrors the element's state after one of its events.
   *
   * @param event - A media event.
   * @param waiting - Whether the event leaves the element waiting for data;
   *   without it, as before the event, since most events say nothing of it.
   */
  function sync(
    event: SyntheticEvent<HTMLVideoElement>,
    waiting?: boolean,
  ): void {
    // Read now: React clears `currentTarget` before the updater below runs.
    const element = event.currentTarget;
    setMedia((before) => mediaStateOf(element, waiting ?? before.waiting));
  }

  // The chosen track's metadata, for the <track>'s srclang and label.
  const chosen =
    subtitles?.selected == null
      ? undefined
      : subtitles.tracks[subtitles.selected];

  /**
   * Readies a freshly loaded source, a renewed URL included: reads the
   * browser's now-populated `audioTracks` and re-applies the audio choice
   * (a new `src` resets the list to the file's default), seeks and resumes
   * as asked, then reports the URL as loaded.
   *
   * @param event - The element's `loadedmetadata` event.
   */
  function handleLoadedMetadata(event: SyntheticEvent<HTMLVideoElement>): void {
    const element = event.currentTarget;
    audioSwitch.onLoadedMetadata(element);
    if (startAt > 0) {
      element.currentTime = startAt;
    }
    // The first load plays a title as it opens (#53); a later one, a renewed
    // URL, plays only if the video was playing. Played on the element, not
    // through `togglePlay`, so it never asks for full screen (#30): a browser
    // grants that only to a press.
    if (resume || !loaded) {
      // A refused autoplay leaves the video paused under its controls; the
      // viewer presses play. Nothing to report, and nothing may be logged here.
      // `?.`: older Safari, and jsdom, return no promise, as in `mediaControls`.
      element.play()?.catch(() => undefined);
    }
    markLoaded();
    setLoaded(true);
    sync(event);
    onLoaded?.();
  }

  /**
   * Reports a media error with what the caller needs to decide on a renewal.
   * An error ends a wait for data too (#61): `waiting` then `error` fires no
   * `playing`, and an error that is not renewed would leave the spinner on.
   *
   * @param event - The element's `error` event.
   */
  function handleError(event: SyntheticEvent<HTMLVideoElement>): void {
    const element = event.currentTarget;
    sync(event, false);
    onError?.(element.currentTime, {
      code: element.error?.code,
      playing: !element.paused,
    });
  }

  return (
    <div
      ref={stage}
      className={visible ? "player" : "player player--idle"}
      onPointerMove={wake}
      onPointerDown={wake}
    >
      {/* playsInline keeps iOS Safari from forcing fullscreen on play;
          preload="metadata" fetches duration and dimensions, not the film. */}
      <video
        ref={video}
        className="player__video"
        src={streamUrl}
        playsInline
        preload="metadata"
        onPointerDown={handleVideoPointerDown}
        onPointerCancel={forgetVideoPress}
        onClick={handleVideoClick}
        onError={handleError}
        onLoadedMetadata={handleLoadedMetadata}
        onPlay={handlePlay}
        onPause={handlePause}
        onEnded={handleEnded}
        // INVARIANT: `useStallWatch` listens for the same wait on its own (its
        // ARMING/DISARMING lists); an event that ends a wait belongs in both.
        onWaiting={handleWaiting}
        onPlaying={handleWaitOver}
        onEmptied={handleWaitOver}
        onSeeked={(event) => {
          // Seeking back from the end leaves it: the card must not count on.
          setEnded(event.currentTarget.ended);
          emitSample("seeked", event.currentTarget);
        }}
        onTimeUpdate={sync}
        onDurationChange={sync}
        onProgress={sync}
        onVolumeChange={sync}
      >
        {/* Keyed on the Blob URL so a new choice mounts a fresh <track>: a
            browser does not reliably reload one whose src changes. */}
        {subtitles?.src != null && chosen !== undefined && (
          <track
            key={subtitles.src}
            // Module-level so it runs once per mounted <track>: an inline ref
            // re-runs every render and would re-show captions the viewer hid.
            ref={showTrack}
            kind="subtitles"
            src={subtitles.src}
            srcLang={isNonEmpty(chosen.language) ? chosen.language : undefined}
            label={subtitleLabel(chosen)}
            default
          />
        )}
      </video>
      <PlayerOverlay
        heading={heading}
        playing={media.playing}
        currentTime={media.currentTime}
        duration={media.duration}
        bufferedEnd={media.bufferedEnd}
        volume={media.volume}
        muted={media.muted}
        buffering={media.waiting || reconnecting}
        fullscreen={fullscreen}
        canFullscreen={canFullscreen}
        visible={visible}
        panelOpen={panelShown}
        hasPanel={hasPanel}
        onTogglePlay={togglePlay}
        onSkip={skip}
        onSeek={seekTo}
        onVolume={setVolume}
        onToggleMute={toggleMute}
        onToggleFullscreen={toggleFullscreen}
        onTogglePanel={() => setPanelOpen((open) => !open)}
        panel={
          <>
            {subtitles !== undefined && (
              <SubtitleMenu
                tracks={subtitles.tracks}
                selected={subtitles.selected}
                onSelect={selectSubtitle}
              />
            )}
            {audio !== undefined && (
              <AudioMenu
                tracks={audio.tracks}
                selected={audio.selected}
                onSelect={audio.onSelect}
                supported={aligned}
              />
            )}
          </>
        }
        nextHref={next?.href}
        onNext={
          next === undefined ? undefined : upNextDue ? handOver : skipToNext
        }
        onBack={leave}
        onEmptyBarPointerDown={handleEmptyBarPointerDown}
        onForgetBarPress={forgetBarPress}
        onEmptyBarClick={handleEmptyBarClick}
      />
      {next !== undefined && upNextShown && (
        <NextEpisodeCard
          next={next}
          running={media.playing || ended}
          ended={ended}
          onPlay={handOver}
          onDismiss={dismissUpNext}
          // Both sit above the controls on the right, so the card yields to
          // the open panel (#1336). It stays mounted, so its countdown and the
          // hand-over keep their time, and closing the panel brings it back.
          hidden={panelShown}
        />
      )}
      {/* Always in the page, so a screen reader hears every change to it. */}
      <p className="visually-hidden" role="status">
        {announcement}
      </p>
      {subtitles?.failed === true && (
        <p className="player__notice" role="status">
          Subtitles couldn&apos;t be loaded.
        </p>
      )}
    </div>
  );
}
