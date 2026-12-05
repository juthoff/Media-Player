import { useCallback, useEffect, useState } from "react";

/** How long the player's controls stay without input while playing, in ms. */
export const AUTO_HIDE_MS = 3000;

/** What {@link useAutoHide} returns. */
export interface AutoHide {
  /** Whether the controls are shown. */
  visible: boolean;
  /** Shows the controls and restarts the countdown; call on any input. */
  wake: () => void;
}

/**
 * Hides the player's controls after `delayMs` without input (#1308), but only
 * while `active` — playing with no panel open. While inactive they stay
 * shown; becoming inactive shows them at once, and becoming active starts the
 * countdown afresh.
 *
 * The countdown is an effect keyed on a wake counter, so each `wake` replaces
 * the pending timer and none outlives the component.
 *
 * @param active - Whether the controls may hide.
 * @param delayMs - How long without input before they do.
 * @returns Whether they are shown, and the function that wakes them.
 *
 * @example
 * ```ts
 * const { visible, wake } = useAutoHide(playing && !panelOpen);
 * ```
 */
export function useAutoHide(
  active: boolean,
  delayMs: number = AUTO_HIDE_MS,
): AutoHide {
  // The wake the controls were last hidden after; null while shown. Hidden
  // is remembered per wake, so a new wake shows them without an effect.
  const [hiddenAfter, setHiddenAfter] = useState<number | null>(null);
  const [wakes, setWakes] = useState(0);
  // Shown while inactive, so a later activation (a media key resumes without
  // any wake) counts down afresh instead of hiding at once on the old marker.
  if (!active && hiddenAfter !== null) {
    setHiddenAfter(null);
  }

  useEffect(() => {
    if (!active) {
      return undefined;
    }
    const timer = setTimeout(() => setHiddenAfter(wakes), delayMs);
    return () => clearTimeout(timer);
  }, [active, delayMs, wakes]);

  const wake = useCallback(() => setWakes((count) => count + 1), []);
  return { visible: !active || hiddenAfter !== wakes, wake };
}
