import type { MouseEvent } from "react";

import { parseRoute } from "./route";
import { isTouchDevice } from "./touchDevice";
import { isModifiedClick } from "./ui/isModifiedClick";

/**
 * A play link's `onClick`: on a phone or tablet, asks for full screen inside
 * the tap that opens the title (#57). A title plays by itself as it opens
 * (#53), so the video's first play has no press of its own, and a browser
 * grants full screen only to a user gesture; the tap on the link is the one
 * there is.
 *
 * The document element is what goes full screen: it exists before the player
 * does, and the player's stage fills it (`useFullscreen` follows the same
 * element). Nothing is asked for unless the link leads to a play route, the
 * click is a plain one (a modified click opens a new tab), the device is a
 * phone or tablet (`isTouchDevice`), the browser offers element full screen
 * (an iPhone does not; there the first pressed Play hands over to Safari's
 * player) and nothing is in full screen already. The navigation is never
 * prevented, and a refused request is ignored: the title then plays in the
 * in-app view.
 *
 * @param event - The link's click.
 *
 * @example
 * ```tsx
 * <a href={playHref} onClick={openInFullscreen}>Play</a>
 * ```
 */
export function openInFullscreen(event: MouseEvent<HTMLAnchorElement>): void {
  // The attribute as written, not `.href`: `parseRoute` reads a bare hash,
  // and `.href` is the resolved absolute URL, which it would read as home.
  const href = event.currentTarget.getAttribute("href");
  if (
    href === null ||
    isModifiedClick(event) ||
    parseRoute(href).page !== "play" ||
    !isTouchDevice()
  ) {
    return;
  }
  const root = document.documentElement;
  if (
    typeof root.requestFullscreen !== "function" ||
    document.fullscreenElement != null
  ) {
    return;
  }
  // `?.`: an older browser returns no promise.
  (root.requestFullscreen() as Promise<void> | undefined)?.catch(
    () => undefined,
  );
}
