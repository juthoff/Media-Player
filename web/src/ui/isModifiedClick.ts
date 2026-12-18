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
 * A link that takes over its click uses {@link takeOverClick}, which asks
 * this; call it directly only where that does not fit.
 *
 * @example
 * ```ts
 * isModifiedClick(event); // true for a Cmd-click
 * ```
 */
export function isModifiedClick(event: MouseEvent<HTMLAnchorElement>): boolean {
  return event.metaKey || event.ctrlKey || event.shiftKey || event.altKey;
}

/**
 * Takes a link's click over: a plain click runs `handler` in place of the
 * link's own navigation, and a Cmd, Ctrl, Shift or Alt click is left to the
 * browser ({@link isModifiedClick}), so every link that takes over its click
 * keeps the modifier check (#32).
 *
 * Called from inside the click handler rather than returning one, so a
 * handler that reads a ref is only ever run from the event, never built
 * during render, which `react-hooks/refs` refuses.
 *
 * @param event - The link's click.
 * @param handler - What a plain click does instead of navigating.
 *
 * @example
 * ```tsx
 * <a href={backHref} onClick={(event) => takeOverClick(event, onBack)}>Back</a>
 * ```
 */
export function takeOverClick(
  event: MouseEvent<HTMLAnchorElement>,
  handler: () => void,
): void {
  if (!isModifiedClick(event)) {
    event.preventDefault();
    handler();
  }
}
