import { useEffect, useRef } from "react";

import { playerKeyAction, type PlayerKeyAction } from "./playerKeys";

/** What the player does for each shortcut {@link usePlayerKeys} carries out. */
export interface PlayerKeyHandlers {
  /** Plays when paused, pauses when playing (Space, K). */
  togglePlay: () => void;
  /** Moves the position by `by` seconds, negative to go back (←, →). */
  skip: (by: number) => void;
  /** Moves the volume by `by`, negative to lower it (↑, ↓). */
  nudgeVolume: (by: number) => void;
  /** Enters or leaves full screen (F). */
  toggleFullscreen: () => void;
  /** Mutes or unmutes (M). */
  toggleMute: () => void;
  /** Turns subtitles off, or back on (C). */
  toggleSubtitles: () => void;
  /** Steps out one layer (Escape). */
  escape: () => void;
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
 * Carries out a shortcut.
 *
 * @param action - What the key asks for.
 * @param handlers - What the player does for it.
 */
function perform(action: PlayerKeyAction, handlers: PlayerKeyHandlers): void {
  switch (action.type) {
    case "toggle-play":
      handlers.togglePlay();
      return;
    case "seek":
      handlers.skip(action.by);
      return;
    case "volume":
      handlers.nudgeVolume(action.by);
      return;
    case "fullscreen":
      handlers.toggleFullscreen();
      return;
    case "mute":
      handlers.toggleMute();
      return;
    case "subtitles":
      handlers.toggleSubtitles();
      return;
    case "escape":
      handlers.escape();
      return;
  }
}

/**
 * The player's keyboard shortcuts (#1308): one `keydown` listener on the
 * document for the player's life, which wakes the controls on any key and
 * carries out what `playerKeyAction` maps the key to. A field keeps its keys
 * (all but Escape), Space is left to a focused button, and a held key repeats
 * seeking and volume but not a toggle. A key it acts on has its default
 * prevented.
 *
 * The listener calls the handlers and `wake` of the latest render, kept in a
 * ref by an effect that runs after every render, so it never acts on stale
 * props or state. The hook has two effects, in that order.
 *
 * @param handlers - What each shortcut does.
 * @param wake - Shows the controls; called on every keydown.
 *
 * @example
 * ```tsx
 * usePlayerKeys({ togglePlay, skip, nudgeVolume, toggleFullscreen, toggleMute, toggleSubtitles, escape }, wake);
 * ```
 */
export function usePlayerKeys(
  handlers: PlayerKeyHandlers,
  wake: () => void,
): void {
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
      perform(action, handlers);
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
}
