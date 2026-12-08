import { type RefObject, useEffect, useState } from "react";

/** `HTMLVideoElement` with iOS Safari's own full-screen entry point. */
export interface WebkitVideo extends HTMLVideoElement {
  /** Hands the video to Safari's native full-screen player (iPhone). */
  webkitEnterFullscreen?: () => void;
}

/** What {@link useFullscreen} returns. */
export interface Fullscreen {
  /** Whether the stage is the document's full-screen element. */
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
 * The player's full screen (#1308): the stage's element full screen where the
 * browser offers it, else (iPhone) Safari's own player for the video, else
 * none. `fullscreen` follows the document's `fullscreenchange`, so leaving by
 * the browser's own means (Escape, a gesture) is seen too. Which of the two a
 * browser offers is read at render; a refused request is ignored.
 *
 * @param stage - The element to make full screen: the player's stage.
 * @param video - The `<video>`, for Safari's player on an iPhone.
 * @returns The state and the functions that change it.
 *
 * @example
 * ```tsx
 * const { fullscreen, canFullscreen, toggleFullscreen } = useFullscreen(stage, video);
 * ```
 */
export function useFullscreen(
  stage: RefObject<HTMLElement | null>,
  video: RefObject<WebkitVideo | null>,
): Fullscreen {
  const [fullscreen, setFullscreen] = useState(false);

  useEffect(() => {
    /** Follows the document's full-screen element. */
    const onChange = (): void =>
      setFullscreen(
        document.fullscreenElement != null &&
          document.fullscreenElement === stage.current,
      );
    document.addEventListener("fullscreenchange", onChange);
    return () => document.removeEventListener("fullscreenchange", onChange);
  }, [stage]);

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
        stage.current?.requestFullscreen().catch(() => undefined);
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
