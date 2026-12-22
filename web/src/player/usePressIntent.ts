import { type PointerEvent, useRef } from "react";

/** A press on the video, kept for the click that follows it (#1327). */
interface VideoPress {
  /** The press's `pointerType`: `mouse`, `touch` or `pen`. */
  pointerType: string;
  /** Whether the controls were shown before the press woke them. */
  controlsShown: boolean;
}

/** What {@link usePressIntent} returns: the handlers of the video and of the overlay's bars. */
export interface PressIntent {
  /**
   * Notes a press on the video before the stage's own `pointerdown` wakes the
   * controls; the `onPointerDown` of the video or of the element holding it.
   */
  handleVideoPointerDown: (event: PointerEvent<HTMLElement>) => void;
  /** Forgets a press on the video the browser cancelled; its `onPointerCancel`. */
  forgetVideoPress: () => void;
  /**
   * Decides a click on the video: play or pause for a mouse or a click with
   * no press before it, show or hide the controls for touch and pen; the
   * video's `onClick`.
   */
  handleVideoClick: () => void;
  /**
   * Notes a press on the empty part of an overlay bar; the overlay's
   * `onEmptyBarPointerDown`.
   */
  handleEmptyBarPointerDown: (event: PointerEvent<HTMLDivElement>) => void;
  /** Forgets a bar press no click on the bar's empty part follows; the overlay's `onForgetBarPress`. */
  forgetBarPress: () => void;
  /**
   * Decides a click on the empty part of an overlay bar: hide shown controls
   * for touch and pen, nothing for a mouse; the overlay's `onEmptyBarClick`.
   */
  handleEmptyBarClick: () => void;
}

/**
 * Decides what a click on the video, or on the empty part of one of the
 * overlay's bars, means (#1327, #1389, ADR 0036). A mouse click on the video
 * plays or pauses; a touch or pen tap never does: it leaves the controls the
 * stage's `pointerdown` just woke, or hides them when they were already
 * shown. On a bar's empty part a touch or pen tap hides shown controls as a
 * tap on the video does, and a mouse click does nothing.
 *
 * In Safari a click does not reliably carry its pointer type, so each
 * `pointerdown` notes its type, and whether the controls showed before it
 * woke them, for the click that follows. A press is used by one click and
 * forgotten when the browser cancels it (#1390). The video's press and a
 * bar's are kept apart, so neither reaches the other's click.
 *
 * The presses live in refs, so noting or forgetting one renders nothing. The
 * handlers are new functions on every render: a pointer-down handler notes
 * the `visible` of its render, a click handler calls the `togglePlay` and
 * `hide` of its render. The hook has no effect.
 *
 * @param visible - Whether the controls are shown, as `useAutoHide` says.
 * @param togglePlay - Plays when paused, pauses when playing.
 * @param hide - Hides the controls at once; `useAutoHide`'s `hide`.
 * @returns The six handlers.
 *
 * @example
 * ```tsx
 * const { visible, hide } = useAutoHide(playing);
 * const press = usePressIntent(visible, togglePlay, hide);
 * return (
 *   <video
 *     onPointerDown={press.handleVideoPointerDown}
 *     onPointerCancel={press.forgetVideoPress}
 *     onClick={press.handleVideoClick}
 *   />
 * );
 * ```
 */
export function usePressIntent(
  visible: boolean,
  togglePlay: () => void,
  hide: () => void,
): PressIntent {
  // The press a click on the video follows (#1327): its pointer type, and
  // whether the controls showed before it woke them. Cleared by that click,
  // or by a `pointercancel` when no click will come (#1390).
  const press = useRef<VideoPress | null>(null);
  // The same for a press on an overlay bar's empty part (#1389), kept apart
  // so a bar press never reaches a later click on the video.
  const barPress = useRef<VideoPress | null>(null);

  /**
   * Notes a press on the video before the stage's own `pointerdown` wakes the
   * controls, so the click after it knows the pointer type and whether they
   * were shown.
   *
   * @param event - The video's `pointerdown`, here or on the element holding it.
   */
  function handleVideoPointerDown(event: PointerEvent<HTMLElement>): void {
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
   * Notes a press on the empty part of one of the overlay's bars, as the
   * video's own press is noted: its pointer type and whether the controls
   * showed before the stage's `pointerdown` woke them (#1389). The overlay
   * decides what a bar's empty part is (#1396).
   *
   * @param event - The bar's `pointerdown`.
   */
  function handleEmptyBarPointerDown(
    event: PointerEvent<HTMLDivElement>,
  ): void {
    barPress.current = {
      pointerType: event.pointerType,
      controlsShown: visible,
    };
  }

  /**
   * Forgets a bar press no click on the bar's empty part follows: the
   * browser cancelled it, or a control, the title or the panel was pressed
   * or clicked instead.
   */
  function forgetBarPress(): void {
    barPress.current = null;
  }

  /**
   * A click on the empty part of an overlay bar (#1389): a touch or pen tap
   * there hides controls that were shown, as a tap on the video does. A
   * mouse click there does nothing.
   */
  function handleEmptyBarClick(): void {
    const last = barPress.current;
    barPress.current = null;
    if (last !== null && last.pointerType !== "mouse" && last.controlsShown) {
      hide();
    }
  }

  return {
    handleVideoPointerDown,
    forgetVideoPress,
    handleVideoClick,
    handleEmptyBarPointerDown,
    forgetBarPress,
    handleEmptyBarClick,
  };
}
