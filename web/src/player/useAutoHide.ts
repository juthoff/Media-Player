import { useCallback, useEffect, useState } from "react";

/** How long the player's controls stay without input while playing, in ms. */
export const AUTO_HIDE_MS = 3000;

/** What {@link useAutoHide} returns. */
export interface AutoHide {
  /** Whether the controls are shown. */
  visible: boolean;
  /** Shows the controls and restarts the countdown; call on any input. */
  wake: () => void;
  /**
   * Hides the controls at once, as the countdown would, until the next wake
   * (#1327). Does nothing while inactive, where the controls always show.
   */
  hide: () => void;
}

/**
 * The hook's state: how many wakes there have been, and the wake the controls
 * were last hidden after (null while shown). One object, so `hide` can read
 * the current wake count inside its own state update.
 */
interface WakeState {
  /** Wakes so far. */
  wakes: number;
  /** The wake the controls were last hidden after; null while shown. */
  hiddenAfter: number | null;
}

/**
 * Hides the player's controls after `delayMs` without input (#1308), but only
 * while `active` — playing with no panel open. While inactive they stay
 * shown; becoming inactive shows them at once, and becoming active starts the
 * countdown afresh. `hide` hides them before the countdown runs out, as a
 * touch tap on the video does (#1327); the next wake shows them again.
 *
 * The countdown is an effect keyed on a wake counter, so each `wake` replaces
 * the pending timer and none outlives the component.
 *
 * @param active - Whether the controls may hide.
 * @param delayMs - How long without input before they do.
 * @returns Whether they are shown, and the functions that wake and hide them.
 *
 * @example
 * ```ts
 * const { visible, wake, hide } = useAutoHide(playing && !panelOpen);
 * ```
 */
export function useAutoHide(
  active: boolean,
  delayMs: number = AUTO_HIDE_MS,
): AutoHide {
  // Hidden is remembered per wake, so a new wake shows them without an effect.
  const [state, setState] = useState<WakeState>({
    wakes: 0,
    hiddenAfter: null,
  });
  const { wakes, hiddenAfter } = state;
  // Shown while inactive, so a later activation (a media key resumes without
  // any wake) counts down afresh instead of hiding at once on the old marker.
  // This also undoes a `hide` made while inactive, in the same render.
  if (!active && hiddenAfter !== null) {
    setState({ wakes, hiddenAfter: null });
  }

  useEffect(() => {
    if (!active) {
      return undefined;
    }
    const timer = setTimeout(
      () => setState((current) => ({ ...current, hiddenAfter: wakes })),
      delayMs,
    );
    return () => clearTimeout(timer);
  }, [active, delayMs, wakes]);

  const wake = useCallback(
    () => setState((current) => ({ ...current, wakes: current.wakes + 1 })),
    [],
  );
  const hide = useCallback(
    () => setState((current) => ({ ...current, hiddenAfter: current.wakes })),
    [],
  );
  return { visible: !active || hiddenAfter !== wakes, wake, hide };
}
