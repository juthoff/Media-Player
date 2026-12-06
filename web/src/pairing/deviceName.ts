/**
 * The longest device name the contract's `PairingRequest.deviceName` accepts,
 * measured after the server's stripping: the one limit both the pairing form
 * and the admin's issuing form stop their name field at (#1393).
 *
 * @example
 * ```tsx
 * <input maxLength={MAX_DEVICE_NAME_LENGTH} />
 * ```
 */
export const MAX_DEVICE_NAME_LENGTH = 64;

/**
 * Browsers to recognise, in the order they are tested: Edge and Chrome on iOS
 * both claim `Safari/` too, and Edge claims `Chrome/`, so the more specific
 * marks come first.
 */
const BROWSERS: readonly (readonly [mark: RegExp, name: string])[] = [
  [/Edg(e|A|iOS)?\//, "Edge"],
  [/Firefox\/|FxiOS\//, "Firefox"],
  [/Chrome\/|CriOS\//, "Chrome"],
  [/Safari\//, "Safari"],
];

/**
 * Platforms to recognise, in the order they are tested: iOS user agents say
 * `like Mac OS X` and Android ones say `Linux`, so those come before Mac and
 * Linux.
 */
const PLATFORMS: readonly (readonly [mark: RegExp, name: string])[] = [
  [/iPhone/, "iPhone"],
  [/iPad/, "iPad"],
  [/Android/, "Android"],
  [/Macintosh/, "Mac"],
  [/Windows/, "Windows"],
  [/Linux/, "Linux"],
];

/**
 * The first name in `table` whose mark `userAgent` carries.
 *
 * @param table - Marks and names, most specific first.
 * @param userAgent - The string to search.
 * @returns The name, or undefined when no mark matches.
 */
function firstMatch(
  table: readonly (readonly [RegExp, string])[],
  userAgent: string,
): string | undefined {
  return table.find(([mark]) => mark.test(userAgent))?.[1];
}

/**
 * Guesses a name for this browser that an approver can recognise, such as
 * "Safari on iPhone", to prefill the pairing screen's name field. The user can
 * change it; it is only a starting point, so a wrong guess costs nothing.
 *
 * iPadOS Safari presents itself as a Mac by default, so an iPad may be guessed
 * as "Safari on Mac". Every result is far below the contract's 64-character
 * limit, since it is built only from the fixed names above.
 *
 * @param userAgent - `navigator.userAgent`.
 * @returns `<browser> on <platform>`, `Browser on <platform>` for an unknown
 *   browser, the browser alone for an unknown platform, or `Web browser`.
 *
 * @example
 * ```ts
 * guessDeviceName(navigator.userAgent); // "Chrome on Android"
 * ```
 */
export function guessDeviceName(userAgent: string): string {
  const browser = firstMatch(BROWSERS, userAgent);
  const platform = firstMatch(PLATFORMS, userAgent);
  if (platform !== undefined) {
    return `${browser ?? "Browser"} on ${platform}`;
  }
  return browser ?? "Web browser";
}
