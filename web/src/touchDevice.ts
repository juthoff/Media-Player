/** The platform an iPad reports in desktop mode, which a Mac reports too. */
const IPAD_AS_MAC_PLATFORM = "MacIntel";

/**
 * The platforms an iPhone or iPad reports under its own name: an iPad asked
 * for mobile sites, or a browser other than Safari on one. Enough by itself:
 * such a device may still have a trackpad as its primary pointer.
 */
const IOS_PLATFORM = /^iP(?:ad|hone|od)/;

/**
 * The platforms an Android device reports whatever its browser mode: Linux
 * on an ARM processor (`Linux armv8l`, `Linux aarch64`), which a laptop's
 * `Linux x86_64` is not.
 */
const ANDROID_PLATFORM = /^Linux (?:arm|aarch64)/;

/**
 * Whether this is a phone or tablet rather than a desktop or laptop. The
 * player starts in full screen on such a device (#30, #57), where its in-app
 * view already fills the small screen. Any one of these signs counts:
 *
 * - the primary pointer is coarse, a finger: every phone, and a tablet used
 *   by touch;
 * - an iPad whose primary pointer is fine (a trackpad or mouse) or that asks
 *   for desktop sites: it reports a Mac's platform, but a Mac has no touch
 *   points and an iPad has five; or its own platform name, where it asks for
 *   mobile sites or the browser is not Safari;
 * - an Android tablet in desktop mode or with a mouse: touch points on an ARM
 *   Linux platform.
 *
 * A touch-screen Windows or x86 Linux laptop is none of these and stays a
 * desktop. The user agent is never read: iPadOS sends a Mac's.
 *
 * @returns True on a phone or tablet; false where the browser (or jsdom)
 *   offers none of the signs.
 *
 * @example
 * ```ts
 * const startsInFullscreen = fullscreenOnPlay ?? isTouchDevice();
 * ```
 */
export function isTouchDevice(): boolean {
  if (
    typeof window.matchMedia === "function" &&
    window.matchMedia("(pointer: coarse)").matches
  ) {
    return true;
  }
  const { platform, maxTouchPoints } = navigator;
  // More than one touch point for the iPad, the usual way to tell it from a
  // Mac, whose platform it shares: a margin against a Mac ever reporting one.
  // Any touch point is enough on ARM Linux, a platform no laptop here shares.
  return (
    IOS_PLATFORM.test(platform) ||
    (platform === IPAD_AS_MAC_PLATFORM && maxTouchPoints > 1) ||
    (ANDROID_PLATFORM.test(platform) && maxTouchPoints > 0)
  );
}
