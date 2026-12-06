import "./Player.css";

import {
  type PointerEvent,
  type ReactElement,
  type SyntheticEvent,
  useEffect,
  useRef,
  useState,
} from "react";

import { routeHash } from "../route";
import {
  type AudioTrack,
  type BrowserAudioTrackList,
  browserAudioTracks,
  enableAudioTrack,
  enabledAudioTrack,
} from "./audioChoice";
import { AudioMenu } from "./AudioMenu";
import { playerKeyAction, type PlayerKeyAction } from "./playerKeys";
import {
  NEXT_EPISODE_COUNTDOWN_SECONDS,
  NextEpisodeCard,
} from "./NextEpisodeCard";
import type { NextUp } from "./nextEpisode";
import { PlayerOverlay } from "./PlayerOverlay";
import {
  isNonEmpty,
  isSelectable,
  type SubtitleTrack,
  subtitleLabel,
} from "./subtitleChoice";
import { SubtitleMenu } from "./SubtitleMenu";
import { useAutoHide } from "./useAutoHide";
import type { MediaFailure, PlaybackContext } from "./usePlayback";
import {
  type PlaybackSample,
  PROGRESS_INTERVAL_MS,
  type SampleReason,
} from "./useProgressRecorder";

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

/** The `<video>` state the overlay draws, mirrored from the element's events. */
interface MediaState {
  /** Whether it is playing. */
  playing: boolean;
  /** The position, in seconds. */
  currentTime: number;
  /** The length in seconds; 0 while unknown. */
  duration: number;
  /** Where the buffered range around the position ends. */
  bufferedEnd: number;
  /** The volume, 0 to 1. */
  volume: number;
  /** Whether it is muted. */
  muted: boolean;
}

/**
 * What on an overlay bar is not its empty part: the controls, the title and
 * the Audio & subtitles panel, each of which owns its own presses (#1389).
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

/** A press on the video, kept for the click that follows it (#1327). */
interface VideoPress {
  /** The press's `pointerType`: `mouse`, `touch` or `pen`. */
  pointerType: string;
  /** Whether the controls were shown before the press woke them. */
  controlsShown: boolean;
}

/** The media state before the element has reported anything. */
const INITIAL_MEDIA: MediaState = {
  playing: false,
  currentTime: 0,
  duration: 0,
  bufferedEnd: 0,
  volume: 1,
  muted: false,
};

/** `HTMLVideoElement` with iOS Safari's own full-screen entry point. */
interface WebkitVideo extends HTMLVideoElement {
  /** Hands the video to Safari's native full-screen player (iPhone). */
  webkitEnterFullscreen?: () => void;
}

/**
 * A finite, non-negative number of seconds, or 0.
 *
 * @param value - A media element's `duration` or `currentTime`.
 * @returns The value, or 0 for NaN or Infinity.
 */
function seconds(value: number): number {
  return Number.isFinite(value) && value > 0 ? value : 0;
}

/**
 * Where the buffered range holding the position ends: the range around
 * `currentTime`, else the last one.
 *
 * @param video - The element.
 * @returns The end, in seconds; 0 when nothing is buffered.
 */
function bufferedEnd(video: HTMLVideoElement): number {
  const { buffered, currentTime } = video;
  if (buffered === undefined || buffered.length === 0) {
    return 0;
  }
  for (let i = 0; i < buffered.length; i += 1) {
    if (buffered.start(i) <= currentTime && currentTime <= buffered.end(i)) {
      return buffered.end(i);
    }
  }
  return buffered.end(buffered.length - 1);
}

/**
 * Whether a keydown came from a field that owns its keys: a text box, a
 * range slider or a select, where arrows and letters mean something already.
 *
 * @param target - The event's target.
 * @returns True for an input, select or textarea.
 */
function isField(target: EventTarget | null): boolean {
  return (
    target instanceof HTMLInputElement ||
    target instanceof HTMLSelectElement ||
    target instanceof HTMLTextAreaElement
  );
}

/**
 * Whether a keydown came from a button, which Space already activates. A link
 * is not one: Space does not follow a link but scrolls the page, so on a
 * focused link, as on anything else that is not a field, Space toggles play.
 *
 * @param target - The event's target.
 * @returns True for a button.
 */
function isActivatable(target: EventTarget | null): boolean {
  return target instanceof HTMLButtonElement;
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
}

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
 * makes no network call of its own. It reports the element's errors through
 * `onError` and, given a `startAt` and `resume`, picks up where a failed URL
 * left off.
 *
 * The `<video>` has no native controls: {@link PlayerOverlay} draws Back and
 * the title line, play and the ten-second skips, the scrubber, volume, full
 * screen and the Audio & subtitles panel, which holds the
 * {@link SubtitleMenu} and the {@link AudioMenu}. The overlay fades after
 * three seconds without input while playing, and the keyboard drives
 * everything (`playerKeys`). A mouse click on the video plays or pauses; a
 * touch or pen tap only shows or hides the controls (#1327). On an iPhone, full screen hands the video to
 * Safari's own player, which brings its own controls.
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
 * Next episode hands over the same way; before it, the link only navigates,
 * so a title skipped mid-film keeps its place as in progress (#1335).
 *
 * Accessibility: every control is a named button, link or slider; actions
 * are announced through one polite status that is always in the page; the
 * title line is an `<h2>`, so the page that hosts the player owns the `<h1>`.
 * A subtitle file that fails to load is announced as a `status`, and playback
 * carries on without it.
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
}: PlayerProps): ReactElement {
  const stage = useRef<HTMLDivElement>(null);
  const video = useRef<WebkitVideo>(null);
  const [media, setMedia] = useState<MediaState>(INITIAL_MEDIA);
  const [fullscreen, setFullscreen] = useState(false);
  const [panelOpen, setPanelOpen] = useState(false);
  const [announcement, setAnnouncement] = useState("");
  // The subtitle track last chosen in this player, for C to turn back on.
  const lastSubtitle = useRef<number | null>(null);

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
  // over as Play now does (#1335); outside it, the link only navigates.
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

  // The browser's audio list as the last metadata load found it; null before
  // a load, where the browser has none, or without `audio`.
  const [audioList, setAudioList] = useState<BrowserAudioTrackList | null>(
    null,
  );
  // Without `audio` the list is forgotten, so giving `audio` back waits for
  // the next load to show the menu. Adjusted during render, not in an effect.
  if (audio === undefined && audioList !== null) {
    setAudioList(null);
  }
  const audioTracks = audio?.tracks;
  const audioSelected = audio?.selected ?? null;
  const onAudioSelect = audio?.onSelect;
  // Tracks are matched by position, so only a list as long as the server's
  // lines up. Derived in render: whether the menu shows is not effect state
  // (#1272).
  const aligned =
    audioList !== null &&
    audioTracks !== undefined &&
    audioList.length === audioTracks.length;

  // A choice made in the menu is switched at once; one made before metadata
  // loaded waits for handleLoadedMetadata.
  useEffect(() => {
    if (aligned && audioSelected !== null) {
      enableAudioTrack(audioList, audioSelected);
    }
  }, [aligned, audioList, audioSelected]);

  // Safari's native full-screen player (iPhone) carries its own audio picker.
  // A switch made there is reported back as the viewer's choice, so the menu
  // and the remembered language follow it and the next load does not undo it.
  useEffect(() => {
    if (!aligned || onAudioSelect === undefined) {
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
  }, [aligned, audioList, audioSelected, onAudioSelect]);

  // The subtitle choice the props carry is the last one too.
  useEffect(() => {
    if (subtitles?.selected != null) {
      lastSubtitle.current = subtitles.selected;
    }
  }, [subtitles?.selected]);

  useEffect(() => {
    /** Follows the document's full-screen element. */
    const onChange = (): void =>
      setFullscreen(
        document.fullscreenElement != null &&
          document.fullscreenElement === stage.current,
      );
    document.addEventListener("fullscreenchange", onChange);
    return () => document.removeEventListener("fullscreenchange", onChange);
  }, []);

  const hasAudioMenu = aligned && audioTracks.length >= 2;
  const hasPanel = (subtitles?.tracks.length ?? 0) > 0 || hasAudioMenu;
  // The panel exists only while the title has something for it; a stale
  // `panelOpen` must not pin the controls on screen.
  const panelShown = panelOpen && hasPanel;
  const { visible, wake, hide } = useAutoHide(media.playing && !panelShown);
  // The press a click on the video follows (#1327): its pointer type, and
  // whether the controls showed before it woke them. Cleared by that click,
  // or by a `pointercancel` when no click will come (#1390).
  const press = useRef<VideoPress | null>(null);
  // The same for a press on an overlay bar's empty part (#1389), kept apart
  // so a bar press never reaches a later click on the video.
  const barPress = useRef<VideoPress | null>(null);
  // Read at render: a browser either offers element full screen, or (iPhone)
  // only the video's own, or neither.
  const canElementFullscreen =
    typeof document.documentElement.requestFullscreen === "function";
  const canVideoFullscreen =
    typeof (HTMLVideoElement.prototype as WebkitVideo).webkitEnterFullscreen ===
    "function";
  const heading: PlaybackContext = context ?? {
    name: title,
    seriesTitle: null,
    episodeLabel: null,
    backHref: routeHash({ page: "home" }),
  };

  /** Plays when paused, pauses when playing. */
  function togglePlay(): void {
    const element = video.current;
    if (element === null) {
      return;
    }
    if (element.paused) {
      setAnnouncement("Playing");
      // A refused play (autoplay rules) leaves it paused; nothing to report.
      element.play()?.catch(() => undefined);
    } else {
      setAnnouncement("Paused");
      element.pause();
    }
  }

  /**
   * Moves the position to `to`, clamped to the video's length.
   *
   * @param to - The new position, in seconds.
   */
  function seekTo(to: number): void {
    const element = video.current;
    if (element === null) {
      return;
    }
    const length = seconds(element.duration);
    element.currentTime = Math.min(Math.max(0, to), length);
  }

  /**
   * Moves the position by `by` seconds.
   *
   * @param by - Seconds, negative to go back.
   */
  function skip(by: number): void {
    const element = video.current;
    if (element !== null) {
      seekTo(element.currentTime + by);
    }
  }

  /**
   * Sets the volume, clamped to 0–1, unmuting for any audible level.
   *
   * @param value - The new volume.
   */
  function setVolume(value: number): void {
    const element = video.current;
    if (element === null) {
      return;
    }
    const volume = Math.min(1, Math.max(0, value));
    element.volume = volume;
    if (volume > 0) {
      element.muted = false;
    }
    setAnnouncement(`Volume ${Math.round(volume * 100)}%`);
  }

  /** Mutes or unmutes. */
  function toggleMute(): void {
    const element = video.current;
    if (element === null) {
      return;
    }
    element.muted = !element.muted;
    setAnnouncement(element.muted ? "Muted" : "Unmuted");
  }

  /** Enters or leaves full screen; on an iPhone, hands over to Safari's player. */
  function toggleFullscreen(): void {
    if (canElementFullscreen) {
      if (document.fullscreenElement != null) {
        document.exitFullscreen().catch(() => undefined);
      } else {
        stage.current?.requestFullscreen().catch(() => undefined);
      }
    } else if (canVideoFullscreen) {
      video.current?.webkitEnterFullscreen?.();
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

  /**
   * Notes a press on the video before the stage's own `pointerdown` wakes the
   * controls, so the click after it knows the pointer type and whether they
   * were shown.
   *
   * @param event - The video's `pointerdown`.
   */
  function handleVideoPointerDown(event: PointerEvent<HTMLVideoElement>): void {
    press.current = { pointerType: event.pointerType, controlsShown: visible };
  }

  /**
   * Forgets a press the browser cancelled, as it does when a touch turns into
   * a pan or drag (#1390): no click follows it, so a press left behind would
   * make the next click without a press of its own (assistive technology)
   * read as a touch and toggle the controls instead of play.
   */
  function forgetVideoPress(): void {
    press.current = null;
  }

  /**
   * A click on the video (#1327, ADR 0036): a mouse click plays or pauses; a
   * touch or pen tap only reveals the controls (the stage's `pointerdown`
   * already woke them) or, when they were shown, hides them. A click with no
   * press before it, as assistive technology may send, counts as a mouse
   * click. The overlay's controls and the Up next card are the video's
   * siblings, so a click on them never reaches here.
   */
  function handleVideoClick(): void {
    const last = press.current;
    press.current = null;
    if (last === null || last.pointerType === "mouse") {
      togglePlay();
    } else if (last.controlsShown) {
      hide();
    }
  }

  /**
   * Notes a press on one of the overlay's bars, as the video's own press is
   * noted: its pointer type and whether the controls showed before the
   * stage's `pointerdown` woke them (#1389). Only a press on the bar's empty
   * part counts; one on a control or the title is that element's own.
   *
   * @param event - The bar's `pointerdown`.
   */
  function handleBarPointerDown(event: PointerEvent<HTMLDivElement>): void {
    barPress.current = isEmptyBarTarget(event.target, event.currentTarget)
      ? { pointerType: event.pointerType, controlsShown: visible }
      : null;
  }

  /** Forgets a bar press the browser cancelled: no click follows it. */
  function forgetBarPress(): void {
    barPress.current = null;
  }

  /**
   * A click on an overlay bar (#1389): a touch or pen tap on its empty part
   * hides controls that were shown, as a tap on the video does. A mouse click
   * there does nothing, and a click on a control is left to it.
   */
  function handleBarClick(): void {
    const last = barPress.current;
    barPress.current = null;
    if (last !== null && last.pointerType !== "mouse" && last.controlsShown) {
      hide();
    }
  }

  /** Dismisses the Up next card for this title, stopping its countdown. */
  function dismissUpNext(): void {
    setUpNextDismissed(true);
  }

  /**
   * Escape, one layer per press (#1324): closes the panel (which brings back
   * an Up next card hidden under it), else dismisses a showing Up next card
   * as its own button does, else leaves full screen, else leaves the player.
   */
  function escape(): void {
    if (panelShown) {
      setPanelOpen(false);
    } else if (upNextShown) {
      dismissUpNext();
    } else if (document.fullscreenElement != null) {
      document.exitFullscreen().catch(() => undefined);
    } else {
      window.location.hash = heading.backHref;
    }
  }

  /**
   * Carries out a shortcut.
   *
   * @param action - What the key asks for.
   */
  function perform(action: PlayerKeyAction): void {
    switch (action.type) {
      case "toggle-play":
        togglePlay();
        return;
      case "seek":
        skip(action.by);
        return;
      case "volume": {
        const element = video.current;
        if (element !== null) {
          // Muted counts as 0, as the slider shows it: ↑ unmutes one step up.
          setVolume((element.muted ? 0 : element.volume) + action.by);
        }
        return;
      }
      case "fullscreen":
        toggleFullscreen();
        return;
      case "mute":
        toggleMute();
        return;
      case "subtitles":
        toggleSubtitles();
        return;
      case "escape":
        escape();
        return;
    }
  }

  // The latest `perform` and `wake`, so the one document listener below
  // always acts on the current props and state.
  const onKeyDown = useRef<(event: KeyboardEvent) => void>(() => undefined);
  useEffect(() => {
    onKeyDown.current = (event: KeyboardEvent): void => {
      wake();
      const action = playerKeyAction(event);
      if (action === null) {
        return;
      }
      // A field owns its keys, and Space already activates a button.
      if (action.type !== "escape" && isField(event.target)) {
        return;
      }
      if (
        action.type === "toggle-play" &&
        event.key === " " &&
        isActivatable(event.target)
      ) {
        return;
      }
      event.preventDefault();
      // A held key repeats keydown: seeking and volume should follow, a toggle
      // should not flicker.
      if (event.repeat && action.type !== "seek" && action.type !== "volume") {
        return;
      }
      perform(action);
    };
  });
  useEffect(() => {
    /**
     * Hands a keydown to the latest handler.
     *
     * @param event - Any keydown in the document.
     */
    const listener = (event: KeyboardEvent): void => onKeyDown.current(event);
    document.addEventListener("keydown", listener);
    return () => document.removeEventListener("keydown", listener);
  }, []);

  // Progress samples (#1309). `onSample` is read through a ref, so the
  // timers and listeners below never restart because a parent re-rendered.
  const onSampleRef = useRef(onSample);
  useEffect(() => {
    onSampleRef.current = onSample;
  });
  // Whether this element has loaded metadata: before that, its position and
  // length are nothing worth recording. A ref beside `loaded`, because
  // emitSample is built once and must read the current value when called.
  const metadataLoaded = useRef(false);

  /**
   * Reports where playback is, once metadata has loaded.
   *
   * @param reason - Why the sample is taken.
   * @param element - The `<video>` to read; null reports nothing.
   */
  const emitSample = useRef(
    (reason: SampleReason, element: HTMLVideoElement | null): void => {
      const report = onSampleRef.current;
      if (report === undefined || element === null || !metadataLoaded.current) {
        return;
      }
      report({
        reason,
        positionSeconds: element.currentTime,
        durationSeconds: seconds(element.duration),
      });
    },
    // Kept from the first render: one identity, so the effects below never
    // restart; everything it reads comes through refs.
  ).current;

  // Every PROGRESS_INTERVAL_MS while playing; restarted by every play.
  useEffect(() => {
    if (!media.playing) {
      return undefined;
    }
    const timer = setInterval(
      () => emitSample("interval", video.current),
      PROGRESS_INTERVAL_MS,
    );
    return () => clearInterval(timer);
  }, [media.playing, emitSample]);

  // As the tab is hidden or closed, and as the player is left: the samples
  // the recorder sends with keepalive.
  useEffect(() => {
    // Kept for the cleanup: the ref is detached before it runs.
    const element = video.current;
    /** Samples when the tab goes into the background. */
    const onVisibility = (): void => {
      if (document.visibilityState === "hidden") {
        emitSample("hidden", element);
      }
    };
    /** Samples as the page is unloaded or put in the back-forward cache. */
    const onPageHide = (): void => emitSample("hidden", element);
    document.addEventListener("visibilitychange", onVisibility);
    window.addEventListener("pagehide", onPageHide);
    return () => {
      document.removeEventListener("visibilitychange", onVisibility);
      window.removeEventListener("pagehide", onPageHide);
      emitSample("unmount", element);
    };
  }, [emitSample]);

  /**
   * Mirrors a pause and records the position.
   *
   * @param event - The element's `pause` event.
   */
  function handlePause(event: SyntheticEvent<HTMLVideoElement>): void {
    sync(event);
    emitSample("pause", event.currentTarget);
  }

  /**
   * Mirrors the end of the title and records it as finished.
   *
   * @param event - The element's `ended` event.
   */
  function handleEnded(event: SyntheticEvent<HTMLVideoElement>): void {
    sync(event);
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
    window.location.hash = next.href;
  }

  /**
   * Mirrors the element's state after one of its events.
   *
   * @param event - A media event.
   */
  function sync(event: SyntheticEvent<HTMLVideoElement>): void {
    const element = event.currentTarget;
    setMedia({
      playing: !element.paused,
      currentTime: seconds(element.currentTime),
      duration: seconds(element.duration),
      bufferedEnd: bufferedEnd(element),
      volume: element.volume,
      muted: element.muted,
    });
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
    const list =
      audioTracks === undefined ? undefined : browserAudioTracks(element);
    setAudioList(list ?? null);
    if (
      list !== undefined &&
      audioTracks !== undefined &&
      list.length === audioTracks.length &&
      audioSelected !== null
    ) {
      enableAudioTrack(list, audioSelected);
    }
    if (startAt > 0) {
      element.currentTime = startAt;
    }
    if (resume) {
      // A refused autoplay leaves the video paused under its controls; the
      // viewer presses play. Nothing to report, and nothing may be logged here.
      element.play().catch(() => undefined);
    }
    metadataLoaded.current = true;
    setLoaded(true);
    sync(event);
    onLoaded?.();
  }

  /**
   * Reports a media error with what the caller needs to decide on a renewal.
   *
   * @param event - The element's `error` event.
   */
  function handleError(event: SyntheticEvent<HTMLVideoElement>): void {
    const element = event.currentTarget;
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
        fullscreen={fullscreen}
        canFullscreen={canElementFullscreen || canVideoFullscreen}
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
        onNext={upNextDue ? handOver : undefined}
        onBarPointerDown={handleBarPointerDown}
        onBarPointerCancel={forgetBarPress}
        onBarClick={handleBarClick}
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
