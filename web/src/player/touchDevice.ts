/**
 * Whether the primary pointer is coarse: a finger on a phone or tablet,
 * rather than a mouse or trackpad. The player enters full screen as playback
 * starts on such a device (#30), where its in-app view already fills the
 * small screen.
 *
 * @returns True when `(pointer: coarse)` matches; false where the browser
 *   (or jsdom) has no `matchMedia`.
 *
 * @example
 * ```ts
 * isTouchDevice(); // true on an iPhone, false on a laptop
 * ```
 */
export function isTouchDevice(): boolean {
  return (
    typeof window.matchMedia === "function" &&
    window.matchMedia("(pointer: coarse)").matches
  );
}
