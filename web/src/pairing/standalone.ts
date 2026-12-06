/**
 * The Add to Home Screen hint (#1298): why, then what to do. Safari clears a
 * tab's script-writable storage, the device token included, after seven days
 * of use without a visit; a Home Screen web app keeps its own (ADR 0026). One
 * text for both places that show it: the pairing card and the paired app's
 * banner below the top bar.
 *
 * @example
 * ```tsx
 * <p className="auth-card__hint">{HOME_SCREEN_HINT}</p>
 * ```
 */
export const HOME_SCREEN_HINT =
  "Safari forgets this pairing after a week without a visit. On iPhone or iPad, add Media Player to your Home Screen so this device stays paired.";

/**
 * What the Add to Home Screen hint is decided from (#1298): the browser's user
 * agent and the two signals that the page runs as a Home Screen web app. Kept
 * as plain data so a test, or a story, passes one in instead of stubbing
 * globals.
 */
export interface BrowserEnvironment {
  /** `navigator.userAgent`. */
  userAgent: string;
  /**
   * `navigator.standalone`: Safari on iOS and iPadOS sets it to true in a web
   * app opened from the Home Screen and false in a tab; other browsers lack
   * it, which reads as undefined.
   */
  navigatorStandalone: boolean | undefined;
  /**
   * Whether `matchMedia("(display-mode: standalone)")` matches: the standard
   * signal, which also covers a Mac web app added to the Dock. False in a
   * browser without `matchMedia`.
   */
  displayModeStandalone: boolean;
}

/**
 * Browsers whose user agent also carries Safari's own marks (`Version/` and
 * `Safari/`) but are not Safari: Edge, Chrome, Firefox and Opera on iOS, and
 * every Android browser (the old stock browser says `Version/` too).
 */
const NOT_SAFARI = /CriOS\/|FxiOS\/|EdgiOS\/|OPiOS\/|Chrome\/|Android/;

/**
 * Whether the page runs as a Home Screen (or Dock) web app rather than in a
 * browser tab, by either signal.
 *
 * @param env - The two standalone signals.
 * @returns True when either says the page is standalone.
 *
 * @example
 * ```ts
 * isStandalone({ navigatorStandalone: true, displayModeStandalone: false }); // true
 * ```
 */
export function isStandalone(
  env: Pick<
    BrowserEnvironment,
    "navigatorStandalone" | "displayModeStandalone"
  >,
): boolean {
  return env.navigatorStandalone === true || env.displayModeStandalone;
}

/**
 * Whether the user agent is Safari itself, on an iPhone, an iPad or a Mac.
 *
 * Deliberately narrow: Safari is the browser whose seven-day cleanup of
 * script-writable storage the hint is about (ADR 0026), and the one whose
 * Share menu offers Add to Home Screen. Safari says `Version/` and `Safari/`;
 * the other iOS browsers say `Safari/` but name themselves (`CriOS/`,
 * `FxiOS/`, `EdgiOS/`, `OPiOS/`), and Edge on iOS says `Version/` too, so
 * those marks rule a browser out. An in-app web view says neither `Safari/`
 * nor `Version/` and is not Safari either. iPadOS in its default desktop mode
 * sends the Mac's user agent, which is Safari as well.
 *
 * @param userAgent - `navigator.userAgent`.
 * @returns True for Safari only.
 *
 * @example
 * ```ts
 * isSafari(navigator.userAgent); // true in Safari on an iPhone
 * ```
 */
export function isSafari(userAgent: string): boolean {
  return (
    userAgent.includes("Version/") &&
    userAgent.includes("Safari/") &&
    !NOT_SAFARI.test(userAgent)
  );
}

/**
 * Whether the pairing screen should suggest adding Media Player to the Home
 * Screen (#1298): in Safari, and only in a browser tab. A Home Screen web app
 * keeps its own storage, so the device token survives there; a tab's storage
 * is cleared after seven days of Safari use without a visit (ADR 0026).
 *
 * @param env - The user agent and the standalone signals.
 * @returns True when the hint should show.
 *
 * @example
 * ```ts
 * shouldSuggestHomeScreen(readBrowserEnvironment());
 * ```
 */
export function shouldSuggestHomeScreen(env: BrowserEnvironment): boolean {
  return isSafari(env.userAgent) && !isStandalone(env);
}

/**
 * Decides once whether a page shows the Home Screen hint: an explicit choice
 * wins (stories and tests pass one), otherwise the running browser decides
 * through {@link shouldSuggestHomeScreen}. The one fallback `App` and
 * `PairingPage` share (#1393); neither the browser nor its display mode
 * changes under a page, so callers keep the answer for the page's life.
 *
 * @param suggest - The caller's explicit choice; undefined to read the browser.
 * @returns True when the hint should show.
 *
 * @example
 * ```ts
 * const [hint] = useState(() => decideHomeScreenHint(suggestHomeScreen));
 * ```
 */
export function decideHomeScreenHint(suggest: boolean | undefined): boolean {
  return suggest ?? shouldSuggestHomeScreen(readBrowserEnvironment());
}

/**
 * Reads the {@link BrowserEnvironment} from the running browser. The one place
 * that touches the globals; a browser that lacks `navigator.standalone` or
 * `matchMedia` (jsdom lacks both) reads as not standalone.
 *
 * @returns The user agent and the two standalone signals.
 *
 * @example
 * ```ts
 * const suggest = shouldSuggestHomeScreen(readBrowserEnvironment());
 * ```
 */
export function readBrowserEnvironment(): BrowserEnvironment {
  // Only WebKit declares it, so the standard DOM types do not.
  const { standalone } = navigator as Navigator & { standalone?: unknown };
  return {
    userAgent: navigator.userAgent,
    navigatorStandalone:
      typeof standalone === "boolean" ? standalone : undefined,
    displayModeStandalone:
      typeof window.matchMedia === "function" &&
      window.matchMedia("(display-mode: standalone)").matches,
  };
}
