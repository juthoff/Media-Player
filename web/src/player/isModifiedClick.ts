import type { MouseEvent } from "react";

/**
 * Whether a link click carries a modifier key, which asks the browser for a
 * new tab or window, so a handler that takes over the link's navigation must
 * leave it to the browser instead. A middle-click needs no check: it fires
 * `auxclick`, never `click`.
 *
 * @param event - The link's click.
 * @returns True for a Cmd, Ctrl, Shift or Alt click.
 *
 * @example
 * ```tsx
 * function handleBack(event: MouseEvent<HTMLAnchorElement>): void {
 *   if (!isModifiedClick(event)) {
 *     event.preventDefault();
 *     onBack();
 *   }
 * }
 * ```
 */
export function isModifiedClick(event: MouseEvent<HTMLAnchorElement>): boolean {
  return event.metaKey || event.ctrlKey || event.shiftKey || event.altKey;
}
