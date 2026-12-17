import { type RefObject, useEffect, useRef, useSyncExternalStore } from "react";

/** `HTMLVideoElement` with iOS Safari's own full-screen entry point. */
export interface WebkitVideo extends HTMLVideoElement {
  /** Hands the video to Safari's native full-screen player (iPhone). */
  webkitEnterFullscreen?: () => void;
}

/** What {@link useFullscreen} returns. */
export interface Fullscreen {
  /** Whether the document element is the document's full-screen element. */
  fullscreen: boolean;
  /** Whether this browser offers element full screen or the video's own. */
  canFullscreen: boolean;
  /** Enters or leaves full screen; on an iPhone, hands over to Safari's player. */
  toggleFullscreen: () => void;
  /**
   * Leaves full screen if the document is in it, for Escape's layers.
   *
   * @returns Whether there was full screen to leave.
   */
  leaveFullscreen: () => boolean;
}

/**
 * Whether the document element is the document's full-screen element: the
 * player's full screen, whoever asked for it.
 *
 * @returns True while the player's full screen is on.
 */
function isDocumentFullscreen(): boolean {
  return (
    document.fullscreenElement != null &&
    document.fullscreenElement === document.documentElement
  );
}

/**
 * Subscribes to the document's full-screen element changing, for
 * `useSyncExternalStore`.
 *
 * @param onChange - Called on each `fullscreenchange`.
 * @returns The function that removes the listener.
 */
function subscribeToFullscreen(onChange: () => void): () => void {
  document.addEventListener("fullscreenchange", onChange);
  return () => {
    document.removeEventListener("fullscreenchange", onChange);
  };
}

/**
 * The player's full screen (#1308): the document element's full screen where
 * the browser offers it, else (iPhone) Safari's own player for the video,
 * else none. `fullscreen` follows the document's `fullscreenchange`, so
 * leaving by the browser's own means (Escape, a gesture) is seen too. Which
 * of the two a browser offers is read at render; a refused request is
 * ignored.
 *
 * The document element, not the player's stage, is what goes full screen
 * (#57): the tap that opens a title asks for it before the player exists
 * (`openInFullscreen`), and it outlives the hand-over to the next episode,
 * which mounts a new player. The stage is fixed to the viewport, so it fills
 * either. A player that mounts in full screen therefore starts with
 * `fullscreen` true.
 *
 * Given `onExit`, it is told each time full screen ends, whichever kind: the
 * document element stops being the full-screen element, also when it already
 * was at mount, or Safari's player for the video closes
 * (`webkitendfullscreen`). The player leaves on it on a phone or tablet
 * (#30). The latest `onExit` is called, without re-subscribing.
 *
 * @param video - The `<video>`, for Safari's player on an iPhone.
 * @param onExit - Called each time full screen ends.
 * @returns The state and the functions that change it.
 *
 * @example
 * ```tsx
 * const { fullscreen, canFullscreen, toggleFullscreen } = useFullscreen(video, leave);
 * ```
 */
export function useFullscreen(
  video: RefObject<WebkitVideo | null>,
  onExit?: () => void,
): Fullscreen {
  // Read from the document itself, never mirrored into state: a mirror set by
  // a listener misses a change that lands between a render and the listener
  // being added, and the first pressed Play would then leave a full screen it
  // believed was off (#57).
  const fullscreen = useSyncExternalStore(
    subscribeToFullscreen,
    isDocumentFullscreen,
  );
  // The latest callback, read by the listeners below so they never re-subscribe.
  const exitHandler = useRef(onExit);
  useEffect(() => {
    exitHandler.current = onExit;
  });

  // A second listener on the event the store above follows, on purpose: the
  // store gives a render the level; an exit is an edge, reported once, from
  // the event.
  useEffect(() => {
    // Whether the document element was the full-screen element at the last
    // change: only a change out of it is an exit, not one between other
    // elements. Starts from the document, so a player opened in full screen
    // (#57) sees that full screen end.
    let wasFullscreen = isDocumentFullscreen();
    /** Reports the document element leaving full screen. */
    const onChange = (): void => {
      const now = isDocumentFullscreen();
      if (wasFullscreen && !now) {
        exitHandler.current?.();
      }
      wasFullscreen = now;
    };
    /** Reports Safari's player for the video closing (iPhone). */
    const onVideoExit = (): void => exitHandler.current?.();
    // The video mounts with the player and is never swapped, so the listener
    // is added once; captured, so cleanup removes it from the same element.
    const element = video.current;
    document.addEventListener("fullscreenchange", onChange);
    element?.addEventListener("webkitendfullscreen", onVideoExit);
    return () => {
      document.removeEventListener("fullscreenchange", onChange);
      element?.removeEventListener("webkitendfullscreen", onVideoExit);
    };
  }, [video]);

  // Read at render: a browser either offers element full screen, or (iPhone)
  // only the video's own, or neither.
  const canElementFullscreen =
    typeof document.documentElement.requestFullscreen === "function";
  const canVideoFullscreen =
    typeof (HTMLVideoElement.prototype as WebkitVideo).webkitEnterFullscreen ===
    "function";

  /** Asks the document to leave full screen; a refusal is ignored. */
  function exit(): void {
    document.exitFullscreen().catch(() => undefined);
  }

  /** Enters or leaves full screen; on an iPhone, hands over to Safari's player. */
  function toggleFullscreen(): void {
    if (canElementFullscreen) {
      if (document.fullscreenElement != null) {
        exit();
      } else {
        document.documentElement.requestFullscreen().catch(() => undefined);
      }
    } else if (canVideoFullscreen) {
      video.current?.webkitEnterFullscreen?.();
    }
  }

  /**
   * Leaves full screen if the document is in it.
   *
   * @returns Whether there was full screen to leave.
   */
  function leaveFullscreen(): boolean {
    if (document.fullscreenElement == null) {
      return false;
    }
    exit();
    return true;
  }

  return {
    fullscreen,
    canFullscreen: canElementFullscreen || canVideoFullscreen,
    toggleFullscreen,
    leaveFullscreen,
  };
}
