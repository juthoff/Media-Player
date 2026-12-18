/**
 * The document's full screen (#76): the one place that asks for it, leaves it
 * and tests it. The player's full screen is the document element's (#57), a
 * contract `openInFullscreen`, `useFullscreen` and `App` share through this
 * module rather than by convention.
 *
 * Asking and leaving never throw and never leave a rejection unhandled: a
 * browser without the function is passed by, one that returns no promise (an
 * older WebKit) is tolerated, and a refusal is ignored. Neither looks at what
 * is in full screen first; that is the caller's question, answered by
 * `isAnythingFullscreen` or `isDocumentFullscreen`.
 */

/**
 * Ignores what a full-screen call answered: a promise's rejection is
 * swallowed, and no promise at all (an older browser) is fine.
 *
 * @param answer - What `requestFullscreen` or `exitFullscreen` returned:
 *   typed wider than the DOM's `Promise<void>`, because an older browser
 *   answers undefined.
 */
function ignoreRefusal(answer: Promise<void> | undefined): void {
  answer?.catch(() => undefined);
}

/**
 * Whether this browser offers element full screen for the document element.
 * An iPhone does not; there only the video's own player goes full screen.
 *
 * @returns True where `requestDocumentFullscreen` can do anything.
 *
 * @example
 * ```ts
 * if (canRequestDocumentFullscreen()) requestDocumentFullscreen();
 * ```
 */
export function canRequestDocumentFullscreen(): boolean {
  return typeof document.documentElement.requestFullscreen === "function";
}

/**
 * Asks for the document element's full screen. Does nothing in a browser
 * without element full screen; a refusal is ignored. A browser grants it only
 * inside a user gesture.
 *
 * @example
 * ```ts
 * if (!isAnythingFullscreen()) requestDocumentFullscreen();
 * ```
 */
export function requestDocumentFullscreen(): void {
  if (!canRequestDocumentFullscreen()) {
    return;
  }
  ignoreRefusal(document.documentElement.requestFullscreen());
}

/**
 * Asks the document to leave full screen, whichever element holds it. Does
 * nothing in a browser without `exitFullscreen`; a refusal is ignored.
 *
 * @example
 * ```ts
 * if (isAnythingFullscreen()) exitDocumentFullscreen();
 * ```
 */
export function exitDocumentFullscreen(): void {
  if (typeof document.exitFullscreen !== "function") {
    return;
  }
  ignoreRefusal(document.exitFullscreen());
}

/**
 * Whether the document element is the document's full-screen element: the
 * player's full screen, whoever asked for it.
 *
 * @returns True while the player's full screen is on; false while another
 *   element holds full screen, or none does.
 *
 * @example
 * ```ts
 * const fullscreen = useSyncExternalStore(subscribe, isDocumentFullscreen);
 * ```
 */
export function isDocumentFullscreen(): boolean {
  return (
    isAnythingFullscreen() &&
    document.fullscreenElement === document.documentElement
  );
}

/**
 * Whether anything is in full screen, the document element or another
 * element: what decides that there is a full screen to leave, or none to ask
 * for a second time.
 *
 * @returns True while the document has a full-screen element.
 *
 * @example
 * ```ts
 * if (isAnythingFullscreen()) exitDocumentFullscreen();
 * ```
 */
export function isAnythingFullscreen(): boolean {
  // `!=`: a browser without the property answers undefined, not null.
  return document.fullscreenElement != null;
}
