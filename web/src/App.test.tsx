/**
 * Tests for `App`, the root component of the web client.
 *
 * `fetch` is stubbed globally per test; the URL hash and web storage are reset
 * after each one.
 *
 * Scenarios and the attributes each one checks:
 * 1. It renders without throwing and names the application: the text of the
 *    level-1 heading.
 * 2. Paired, without a hash, it shows the home page, nothing plays, and the
 *    page loads the library (#1302, #1305): the level-1 heading's text, the
 *    number of `<video>` elements, the URLs of the `fetch` calls (exactly
 *    `/api/v1/movies`, `/api/v1/series` and `/api/v1/continue-watching`,
 *    once each, in any order) and the `Authorization` header of each, and
 *    the empty library's text once they answer.
 * 3. A play hash plays the item with the stored device token: the video's
 *    `src`, and the `Authorization` header and URL of every `fetch` call.
 * 4. The server's own 401 (code `unauthorized`) mid-session unpairs this
 *    browser and shows the pairing screen at once, in the same mounted app
 *    with no reload (#1330), on the player and on home alike: the textbox
 *    named `Device name`, the absence of the `navigation` landmark named
 *    `Primary` and of any `<video>`, and the stored value under
 *    `DEVICE_TOKEN_KEY` (gone).
 * 5. A `hashchange` to another play route switches titles: the `status` role's
 *    text, the number of `<video>` elements (one) and whether that is the
 *    first title's (it is, kept in the page while the next loads, #120) right
 *    after the change, then the video's `src` and the level-2 heading's text
 *    once the second movie has loaded.
 * 6. Served under a Home Assistant Ingress prefix, every request and the
 *    stream URL take that prefix (#762, ADR 0032), the identity probe
 *    (#1583) included: that every `fetch` call's URL starts with the prefix,
 *    the set of fetched URLs (the movie, its stream URL and the probe, in
 *    any order), and the video's `src`.
 * 7. Without a stored device token the app shows the pairing screen in place
 *    of the routes, even on a play hash (#1005): the level-1 heading's text,
 *    the textbox named `Device name`, the number of `<video>` elements, and
 *    the number of `fetch` calls.
 * 8. An approved pairing stores its token and opens the routes (#1005): with
 *    `fetch` answering `startPairing` and `claimPairing` and the poll's
 *    one-second wait run on Vitest's fake `setTimeout`, the user code shown
 *    while waiting, the stored value under `DEVICE_TOKEN_KEY`, the absence of
 *    the `Device name` textbox, the video's `src`, and the `Authorization`
 *    header of the pairing calls (none) and of the movie request (the new
 *    token).
 * 9. `#/admin/pairing` shows the operator's pairing screen outside the device
 *    gate (#1007), unpaired and paired alike: the field labelled
 *    `Admin token`, the absence of the button `Pair this device`, the number
 *    of `<video>` elements, and the number of `fetch` calls.
 * 10. A `hashchange` to `#/admin/pairing` on an unpaired browser swaps the
 *     device pairing screen for the admin one: the `Admin token` field and the
 *     absence of `Pair this device`.
 * 11. Issuing a code through the app sends the typed admin token, never the
 *     stored device token: the URL, method, `Authorization` header and JSON
 *     body of the one `fetch` call, the `<code>` element's `textContent`, and
 *     the stored value under `DEVICE_TOKEN_KEY` (unchanged).
 * 12. A 401 on the admin route judges the admin token and does not unpair this
 *     browser: the `alert` role's text and the stored value under
 *     `DEVICE_TOKEN_KEY` (unchanged).
 * 13. Paired, each library hash shows its page under the top bar (#1302, ADR
 *     0036): per hash, the one `navigation` landmark named `Primary`, the
 *     `aria-current` of the matching link, the one `main` landmark, and the
 *     level-1 heading's text; on the search page also the searchbox's
 *     `value`; an unknown hash shows home.
 * 14. The player hides the top bar: the number of `navigation` landmarks
 *     named `Primary`, and the video's `src` once the movie has loaded.
 * 15. A title opens over the last page route: the level-1 heading named
 *     `Movies` after a `hashchange` from `#/movies` to a title, and the
 *     level-1 heading named `Home` when the title is opened directly.
 * 16. Typing in the top bar's search navigates to the search page once the
 *     debounce has run: `window.location.hash` 299 ms and 300 ms after the
 *     keystroke.
 * 17. Unpaired, the library hashes still show the pairing screen and no top
 *     bar: the textbox named `Device name` and the number of `navigation`
 *     landmarks named `Primary`.
 * 18. A title's detail is a modal over the page, which is inert meanwhile
 *     (#1306): the `dialog` named `Night and the City` and its `aria-modal`,
 *     the level-1 heading `Home` (hidden included), and the `.app-shell`
 *     element holding that heading but not the dialog, with an `inert`
 *     attribute.
 * 19. Closing a title opened directly replaces its hash with home's: with
 *     `history.back` stubbed, after a click on Close the `window.location.hash`
 *     (`#/` or empty), `history.length` (unchanged), the number of `back`
 *     calls (zero), the number of dialogs (zero) and the `.app-shell`'s
 *     `inert` attribute (absent).
 * 20. Closing a title opened from a page goes back to it: with `history.back`
 *     stubbed, after a click on Close the number of `back` calls (one) and
 *     `window.location.hash` (still the title's).
 * 21. `#/movies` draws the Movies page's grid from the listings (#1307): the
 *     level-1 heading's text and, once the listings answer, the card title
 *     text of each direct `li` of the list named `Movies`.
 * 22. `#/search?q=heat` draws the search results from the listings (#1307):
 *     the level-1 heading's text and, once the listings answer, the card
 *     title text of each direct `li` of the list named `Results`.
 * 23. A play link resumes a title the household left unfinished (#1309): on
 *     `#/play/movie/42` with saved progress at 1830.25 s, the video's
 *     `currentTime` after `loadedmetadata`.
 * 24. A play link asking to begin starts from the start despite that
 *     progress: on `#/play/movie/42?start=begin`, the video's `currentTime`
 *     after `loadedmetadata` (0).
 * 25. A 401 that is not the server's own (a proxy's, with no `unauthorized`
 *     code, #1331) keeps the app and the token and shows the ordinary
 *     failure: on home, the level-1 heading `Home`, the `alert` role's text
 *     (`The library could not be loaded.`), the button `Try again`, and the
 *     absence of the textbox `Device name`; on the player, the `alert`
 *     role's text (`Couldn't load this title. Try again later.`); in both,
 *     the stored value under `DEVICE_TOKEN_KEY` (unchanged).
 * 26. Paired, the Add to Home Screen banner sits below the top bar on every
 *     library page and nowhere else (#1298): with `suggestHomeScreen` true,
 *     on `#/` and `#/movies`, the `complementary` landmark named `Add to Home
 *     Screen` holding `HOME_SCREEN_HINT`, after the top bar's `<header>` and
 *     before the `main` landmark in document order; on `#/play/movie/42` and
 *     `#/admin/pairing`, its absence; with `suggestHomeScreen` false, its
 *     absence. Left to decide for itself, with a stubbed Safari
 *     `navigator.userAgent`: shown in the browser, absent when a stubbed
 *     `navigator.standalone` or `matchMedia("(display-mode: standalone)")`
 *     says the page runs from the Home Screen. Dismiss hides it, stores `1`
 *     under `media-player.home-screen-hint-dismissed`, and a remount keeps it
 *     hidden; with `Storage.prototype.setItem` refusing, Dismiss still hides
 *     it, nothing is stored under that key, and a remount shows it again.
 * 27. Under the Ingress prefix with no token, a probe answered 200 opens the
 *     routes with no pairing and no token (#1583): the empty library's text,
 *     the level-1 heading `Home`, the one `navigation` landmark named
 *     `Primary`, the absence of the textbox `Device name`, that the probe
 *     URL was fetched, the absence of an `Authorization` header on every
 *     `fetch` call, the `Storage.setItem` calls under `DEVICE_TOKEN_KEY`
 *     (none) and the stored value under it (none). Under `<StrictMode>` the
 *     app still ends there: the level-1 heading `Home`, the empty library's
 *     text and the absence of `Device name`; its effect runs twice, so the
 *     first two `fetch` calls are probes, the first one's `signal` aborted
 *     and the second one's not.
 * 28. Under the prefix with a token left by an earlier version, the routes
 *     show at once and a probe answered 200 forgets the token: the one
 *     `navigation` landmark named `Primary` right after mounting, the stored
 *     value under `DEVICE_TOKEN_KEY` (gone), then, after a `hashchange` to a
 *     play route, the video's `src`, the `Authorization` header of the movie
 *     and stream URL requests (none), and the number of token-less
 *     continue-watching requests (one: the probe is sent once per mount).
 * 29. Under the prefix with no token, a probe the server refuses with its own
 *     401 shows the pairing screen: the textbox `Device name`, the absence of
 *     the `Primary` navigation, the number of `fetch` calls (one), and that
 *     call's URL (the probe) and missing `Authorization` header. An approved
 *     pairing then stores its token and plays the route, with the poll's wait
 *     on Vitest's fake `setTimeout`: the first and only call before pairing
 *     is the probe, the user code shown while waiting, the stored value under
 *     `DEVICE_TOKEN_KEY`, the video's `src`, the movie request's
 *     `Authorization` header (the new token), and the number of probes (one:
 *     pairing does not ask again).
 * 30. In the identity state the server's own 401 on a later request shows
 *     the pairing screen with no reload and asks nothing more: after the
 *     empty library's text and a `hashchange` to a play route whose movie
 *     answers 401 `unauthorized`, the textbox `Device name`, the number of
 *     `<video>` elements, the stored value under `DEVICE_TOKEN_KEY` (none),
 *     the `Storage.setItem` calls under it (none), the number of token-less
 *     continue-watching requests (as before the 401) and of `fetch` calls (as
 *     when the pairing screen appeared).
 * 31. While the probe is pending with no token, the app waits on the auth
 *     card: the `status` role's text (`Loading…`), the level-1 heading
 *     `Media Player`, the absence of the textbox `Device name` and of the
 *     `Primary` navigation, and the fetched URLs (the probe alone). On
 *     `#/admin/pairing` the probe goes out as well and the operator's screen
 *     shows all the same: the field labelled `Admin token`, and the fetched
 *     URLs (the probe alone).
 * 32. A probe that fails (a network error, a 500, a proxy's HTML 401, an HTML
 *     200) is neither an identity nor a refusal of one (#1588): with no
 *     token, the level-2 heading `Could not reach the server` and the button
 *     `Try again`, the level-1 heading `Media Player`, the absence of the
 *     textbox `Device name` and of the `Primary` navigation, that the probe
 *     was the one `fetch` call, and the stored value under `DEVICE_TOKEN_KEY`
 *     and the `Storage.setItem` calls under it (none); with a token, that a
 *     token-less probe was sent, then the level-1 heading `Home`, the one
 *     `Primary` navigation, the absence of `Device name` and of that level-2
 *     heading, and the stored value under `DEVICE_TOKEN_KEY` (unchanged).
 * 33. In the identity state there is no token to lose, so no Add to Home
 *     Screen banner: with `suggestHomeScreen` true, after the empty library's
 *     text, the absence of the `complementary` landmark named `Add to Home
 *     Screen`. With a token held it shows while the probe is pending and is
 *     gone once the probe is answered 200: the landmark before and after, and
 *     the stored value under `DEVICE_TOKEN_KEY` (gone).
 * 34. A probe answered after the app has unmounted changes nothing: with a
 *     token held, unmounted while the probe is pending and the probe then
 *     answered 200, the stored value under `DEVICE_TOKEN_KEY` (unchanged),
 *     the `Storage.setItem` calls under it (none) and the calls to
 *     `console.error` (none).
 * 35. The server's own 401 for a stored token may come before the probe's
 *     200: the textbox `Device name` and the stored value under
 *     `DEVICE_TOKEN_KEY` (gone) after the 401, then, once the probe answers
 *     200, the empty library's text, the one `Primary` navigation, the
 *     absence of `Device name`, the `Storage.setItem` calls under the key
 *     (none) and its stored value (none). If the probe then meets a failure
 *     of scenario 32 instead, pairing stays: the very same textbox, the
 *     absence of the unreachable card's heading, the number of probes (one)
 *     and the stored value (none).
 * 36. Try again on the unreachable card asks once more (#1588): while that
 *     probe is pending, the `status` role's text (`Loading…`), the absence of
 *     the card's heading, and the number of probes (two). Answered 200, the
 *     empty library's text, the one `Primary` navigation, the absence of the
 *     card's heading, and the stored value under `DEVICE_TOKEN_KEY` (none);
 *     answered with the server's own 401, the textbox `Device name` and the
 *     absence of the card's heading; met by each failure of scenario 32, the
 *     card's heading, the absence of `Device name`, and the number of probes
 *     (two, then three once Try again is pressed again).
 * 37. A failed probe leaves the admin screen alone: on `#/admin/pairing`, the
 *     field labelled `Admin token` and the absence of the card's heading;
 *     after a `hashchange` to `#/`, the card's heading and no more probes
 *     (one in all).
 * 38. A probe that fails after the app has unmounted changes nothing: with no
 *     token, per failure of scenario 32, the document's text (empty), the
 *     number of `fetch` calls (one), the stored value under
 *     `DEVICE_TOKEN_KEY` (none) and the calls to `console.error` (none). A
 *     retry's probe is abandoned like the first: its `signal` before
 *     (not aborted) and after (aborted) an unmount. Under `<StrictMode>` the
 *     app outlives its first, abandoned probe: the number of probes (two),
 *     then, once that first one meets each failure while the second is
 *     pending, the `status` role's text (`Loading…`) and the absence of the
 *     card's heading and of `Device name`.
 * 39. `#/approve` shows the approval page outside the device-token gate and
 *     without the top bar (#5), unpaired and paired alike at the root: the
 *     region named `Approve a device`, the textbox named `User code`, the
 *     absence of the button `Pair this device`, the number of `Primary`
 *     navigation landmarks and of `<video>` elements (zero), and the number of
 *     `fetch` calls (zero).
 * 40. Under Ingress with the identity accepted, a code is approved through
 *     the page with no token: after Continue, the text `Pair Bedroom TV?` and
 *     no `Primary` navigation; after Approve, the text `The device will
 *     connect in a few seconds.`; the one `previewPairing` and one
 *     `approvePairing` request, each by URL (prefixed), `Authorization`
 *     header (none) and JSON body (`{ userCode }`, trimmed).
 * 41. The top bar links `Approve a device` to `#/approve` only when the Home
 *     Assistant identity let the app in (#5): the number of such links and
 *     the `href` once the probe is answered 200; zero with a token at the
 *     root; and, under Ingress with a token while the probe is pending, zero,
 *     then one once it is answered 200.
 * 42. `#/admin/scan` shows the rescan screen outside the device-token gate and
 *     without the top bar (#11), unpaired and paired alike: the region named
 *     `Rescan library`, the field labelled `Admin token`, the absence of the
 *     button `Pair this device`, the number of `Primary` navigation landmarks
 *     and of `<video>` elements (zero), and the number of `fetch` calls
 *     (zero).
 * 43. A rescan through the app authorises with the typed admin token, and the
 *     library shows what it added without a reload: with the poll's wait on
 *     Vitest's fake `setTimeout`, the `startScan` request's URL, method and
 *     `Authorization` header and the `getScanStatus` request's `Authorization`
 *     header (the admin token, never the device token), the text
 *     `Scan complete.`; then, after a `hashchange` to `#/`, the number of
 *     `listMovies` and `listSeries` requests (two each: loaded afresh), the
 *     card titles (holding the newly added `Heat`), and the stored value under
 *     `DEVICE_TOKEN_KEY` (unchanged).
 * 44. A 401 on the rescan screen judges the admin token and does not unpair
 *     this browser: the `alert` role's text and the stored value under
 *     `DEVICE_TOKEN_KEY` (unchanged).
 *
 * Leaving the player without a history loop, with `history.back` stubbed:
 * 45. Played from a title's detail, the player's Back goes back to that
 *     detail's entry, and its Close then goes back to home: after the click on
 *     the link named `Back`, the number of `back` calls (one) and
 *     `window.location.hash` (still the play route's); once that back is
 *     played out as a `hashchange` to the title, after a click on Close the
 *     number of `back` calls (two) and the level-1 heading `Home` beneath
 *     the dialog.
 * 46. A play route opened directly has no detail entry to go back to, so Back
 *     replaces the player's entry with the title's: `window.location.hash`
 *     (the title's), `history.length` (unchanged) and the number of `back`
 *     calls (zero).
 * 47. Played straight from home (Continue watching), Back replaces the
 *     player's entry with the title's too: `window.location.hash` (the
 *     title's), `history.length` (unchanged) and the number of `back` calls
 *     (zero).
 * 48. A reload on the player keeps both ways back (#31): played from a
 *     title's detail opened over Movies, then reloaded, Back still goes back
 *     (one `back` call); once that back is played out to the detail's entry
 *     with the state the browser kept for it, the level-1 heading `Movies` is
 *     beneath the dialog, and Close goes back too (two `back` calls).
 * 49. A play entry's state that holds no canonical non-play route hash as
 *     the origin (no route, another spelling of the title's hash, another
 *     play route, a number) is ignored: Back replaces the entry with the
 *     title's (`window.location.hash`) and never goes back (`back` calls).
 * 50. A title entry's state that holds no canonical page hash as the page
 *     beneath (no route, a title's hash, a number) is ignored: Close
 *     replaces the entry with home's (`window.location.hash`) and never goes
 *     back (`back` calls).
 *
 * Leaving full screen with the player (#57): the tap that opens the player
 * on a phone or tablet puts the document element in full screen, which
 * outlasts the route change, so the app ends it as the route leaves the
 * player. Element full screen is stood in by `testing/fullscreen`:
 * 51. A route change from a play route to a title's detail or to home while
 *     something is full screen leaves it once: the number of calls to
 *     `exitFullscreen` (one).
 * 52. A route change from one play route to another, the next episode's
 *     hand-over, stays in full screen: the number of calls to
 *     `exitFullscreen` (none).
 * 53. Leaving the player with nothing full screen asks nothing: the number
 *     of calls to `exitFullscreen` (none).
 * 54. A refused exit is swallowed: no unhandled rejection, and the number of
 *     calls to `exitFullscreen` (one).
 * 55. A browser without `exitFullscreen` still leaves the player: the dialog
 *     named by the title after the route change, and the errors reported to
 *     `window` (none).
 * 56. The player stops being shown without the route leaving play when the
 *     server's own 401 brings the pairing screen up: with the document
 *     element full screen, the number of calls to `exitFullscreen` while the
 *     player's requests are pending (none), then, once they are refused, the
 *     textbox `Device name`, `window.location.hash` (still the play route's)
 *     and the number of calls to `exitFullscreen` (one).
 * 57. Under Ingress, the player the Home Assistant identity let in counts as
 *     shown as well: once the video plays, the number of calls to
 *     `exitFullscreen` (none), and after a route change to the title's detail
 *     (one).
 * 58. An `exitFullscreen` that returns nothing, as an older browser's does,
 *     still leaves the player: the dialog named by the title, the errors
 *     reported to `window` (none) and the number of calls (one).
 *
 * The next episode on the same video (#108): WebKit lets sound play only on
 * an element a user's press has unlocked, element by element, so the Up next
 * hand-over must keep the `<video>` the viewer started. `play()` is stubbed
 * to that policy: it resolves on an element called during a test's press or
 * unlocked by one, and rejects with a `NotAllowedError` everywhere else.
 * Episode A is started by a press on the overlay's `Play`, then moved ten
 * seconds from its end, where the Up next card is due:
 * 59. `Play now` hands over to episode B on the very element A played on,
 *     whose autoplay is let through: once B's metadata loads, whether each of
 *     the `play()` calls that load made was accepted (one, accepted), and
 *     that the page's `<video>` is A's element.
 * 60. The countdown running out does the same, with `setInterval` faked and
 *     `document.visibilityState` `visible`: after the countdown's
 *     `NEXT_EPISODE_COUNTDOWN_SECONDS`, the same two attributes.
 * 61. The hand-over still records A as finished, and B still resumes where it
 *     was left: A's progress `PUT` bodies (one `completed` at A's position)
 *     and B's video `currentTime` after `loadedmetadata` (its saved 600 s).
 * 62. The video lives only as long as a run on the play route: after leaving
 *     it for home (no `<video>` there) and opening the same play route
 *     again, the page's `<video>` is not the first one.
 * 63. Leaving the play route lets go of the signed stream URL (#121): after
 *     the route changes to home, the left `<video>`'s `src` attribute (none)
 *     and each `load()` call's element and `src` at the call (that one, once,
 *     none).
 * 64. So does the pairing screen taking over mid-session (#121, #1330): on
 *     the play route with the video holding its stream URL, loaded and
 *     playing, the `load()` calls (none); once the progress a pause records
 *     is answered with the server's own 401, the textbox `Device name`, the
 *     left `<video>`'s `src` attribute (none) and each `load()` call's
 *     element and `src` at the call (that one, once, none).
 * 65. The element never leaves the page between two episodes (#120): on an
 *     iPhone, Safari's own full-screen player belongs to it and closes when
 *     it is detached. With episode B's stream URL held back, so its page
 *     shows `Loading…`: A's `<video>`'s `isConnected` (true) and
 *     `parentElement` (the one it had while A played) while B is loading and
 *     once B's metadata loads, and that B's `<video>` is A's. Checked at each
 *     step; that no commit takes it out and puts it back is
 *     `player/Player.test.tsx`'s, which watches the document.
 *
 * jsdom implements no `load()`, which the play route's provider calls as it
 * unmounts, and no `pause()`, which its player calls as it leaves (#120), so
 * every test stands them in with `stubMediaLoad` and `stubMediaPause`
 * (`testing/media.ts`); scenarios 63 and 64 read the first's record.
 *
 * At the root (`/`) nothing is probed: scenario 7 pins zero `fetch` calls
 * with no token and scenario 2 exactly the three listings with one.
 *
 * The document path is reset to `/` and real timers restored after each test
 * as well.
 */
import type { components } from "@media-player/api-client";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { type ReactElement, StrictMode } from "react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  type MockInstance,
  onTestFinished,
  vi,
} from "vitest";

import { App } from "./App";
import { HOME_SCREEN_HINT } from "./pairing/standalone";
import { NEXT_EPISODE_COUNTDOWN_SECONDS } from "./player/NextEpisodeCard";
import { deferred, flush, nth } from "./testing/async";
import { byWholeText } from "./testing/dom";
import { jsonResponse, urlOf } from "./testing/fixtures";
import { stubElementFullscreen } from "./testing/fullscreen";
import { type MediaLoad, stubMediaLoad, stubMediaPause } from "./testing/media";

/**
 * The `localStorage` key the device token lives under. Spelled out rather
 * than imported so this file exercises `App` alone; `api/deviceToken.test.ts`
 * pins `DEVICE_TOKEN_KEY` to this same value.
 */
const DEVICE_TOKEN_KEY = "media-player.device-token";

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];

/** An episode as `getEpisode` answers it. */
type Episode = components["schemas"]["Episode"];

/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];

/** A signed stream URL as `createStreamUrl` answers it. */
type StreamUrl = components["schemas"]["StreamUrl"];

/** The device token seeded into `localStorage` before the app mounts. */
const SEEDED_TOKEN = "device-token-app-test";

/** The hash that asks the app to play movie `1`. */
const PLAY_HASH = "#/play/movie/1";

/** The movie the stubbed server answers for id `1`. */
const MOVIE: Movie = {
  id: "1",
  libraryId: "lib-1",
  title: "The Third Man",
  mediaInfo: {
    container: "mp4",
    videoCodec: "h264",
    audioCodec: "aac",
    durationSeconds: 5460.5,
    width: 1920,
    height: 1080,
    playable: true,
    audioTracks: [],
    subtitleTracks: [],
  },
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** The stream URL the stubbed server answers for movie `1`. */
const STREAM: StreamUrl = {
  url: "/stream/v1.app-test.sig",
  expiresAt: "2026-08-14T22:15:00Z",
};

/** The directory Home Assistant Ingress serves the page from, without its trailing slash. */
const INGRESS_PREFIX = "/api/hassio_ingress/abc";

/**
 * The URL of the token-less request the app probes the Home Assistant
 * identity with under {@link INGRESS_PREFIX} (#1583): `listContinueWatching`'s.
 */
const PROBE_URL = `${INGRESS_PREFIX}/api/v1/continue-watching`;

/** The hash that asks the app to play movie `2`. */
const SECOND_PLAY_HASH = "#/play/movie/2";

/** The movie the stubbed server answers for id `2`. */
const SECOND_MOVIE: Movie = { ...MOVIE, id: "2", title: "Brief Encounter" };

/** The stream URL the stubbed server answers for movie `2`. */
const SECOND_STREAM: StreamUrl = {
  url: "/stream/v1.app-test-second.sig",
  expiresAt: "2026-08-14T22:15:00Z",
};

/** The user code the stubbed server's `startPairing` answers. */
const USER_CODE = "KRPD-9F4T";

/** The device token the stubbed server's `claimPairing` issues. */
const ISSUED_TOKEN = "tok-9";

/** The hash of the operator's pairing screen. */
const ADMIN_PAIRING_HASH = "#/admin/pairing";

/** The admin token the operator types in the app tests; a fixture, never a real one. */
const ADMIN_TOKEN = "admin-token-app-test";

/** The made-up device code the stubbed server's `issuePairing` answers. */
const ISSUED_DEVICE_CODE = "FAKEappTestCode0";

/** The hash that opens movie `42`'s detail page. */
const TITLE_HASH = "#/title/movie/42";

/** The movie the stubbed server answers for id `42`. */
const MOVIE_42: Movie = { ...MOVIE, id: "42", title: "Night and the City" };

/** The stream URL the stubbed server answers for movie `42`. */
const STREAM_42: StreamUrl = {
  url: "/stream/v1.app-test-42.sig",
  expiresAt: "2026-08-14T22:15:00Z",
};

/**
 * The `load()` the play route's `SharedVideoProvider` calls as it unmounts
 * (#121), stood in for every test: jsdom implements none, and leaving the
 * play route, the pairing screen taking over and `cleanup()` all unmount it.
 */
let loads: MediaLoad;

beforeEach(() => {
  loads = stubMediaLoad();
  // The player under that provider pauses the element as it leaves (#120).
  stubMediaPause();
});

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works". Unmounting also ends any pairing poll.
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  window.location.hash = "";
  window.history.replaceState(null, "", "/");
  localStorage.clear();
  sessionStorage.clear();
  // Neither exists in jsdom; scenario 26 defines them for one test.
  Reflect.deleteProperty(navigator, "standalone");
  Reflect.deleteProperty(window, "matchMedia");
});

/** The three listings the home page loads, each answered empty by {@link fakeServer}. */
const LIBRARY_LISTINGS = [
  "/api/v1/movies",
  "/api/v1/series",
  "/api/v1/continue-watching",
];

/**
 * A stand-in server for movies `1` and `2`: their metadata, their stream URLs,
 * an empty library for the three listings the home page loads, and a 404 for
 * anything else.
 */
const fakeServer: typeof fetch = async (input) => {
  const url = urlOf(input);
  if (LIBRARY_LISTINGS.some((listing) => url.endsWith(listing))) {
    return jsonResponse(200, { items: [], total: 0 });
  }
  if (url.endsWith("/api/v1/movies/1")) {
    return jsonResponse(200, MOVIE);
  }
  if (url.endsWith("/api/v1/items/movie/1/stream-url")) {
    return jsonResponse(200, STREAM);
  }
  if (url.endsWith("/api/v1/movies/2")) {
    return jsonResponse(200, SECOND_MOVIE);
  }
  if (url.endsWith("/api/v1/items/movie/2/stream-url")) {
    return jsonResponse(200, SECOND_STREAM);
  }
  return jsonResponse(404, { code: "not_found", message: "no such route" });
};

/**
 * {@link fakeServer} that also pairs: `startPairing` opens a ten-minute attempt
 * polled every second, and `claimPairing` approves it at once with
 * {@link ISSUED_TOKEN}.
 */
const pairingServer: typeof fetch = async (input, init) => {
  const url = urlOf(input);
  if (url === "/api/v1/pairing" && init?.method === "POST") {
    return jsonResponse(201, {
      userCode: USER_CODE,
      deviceCode: "dc-app-test",
      expiresAt: new Date(Date.now() + 600_000).toISOString(),
      pollIntervalSeconds: 1,
    });
  }
  if (url === "/api/v1/pairing/claim" && init?.method === "POST") {
    return jsonResponse(200, {
      token: ISSUED_TOKEN,
      device: { id: "device-9", name: "Web browser" },
    });
  }
  return fakeServer(input, init);
};

/** {@link fakeServer} that also answers movie `42` and its stream URL. */
const libraryServer: typeof fetch = async (input, init) => {
  const url = urlOf(input);
  if (url.endsWith("/api/v1/movies/42")) {
    return jsonResponse(200, MOVIE_42);
  }
  if (url.endsWith("/api/v1/items/movie/42/stream-url")) {
    return jsonResponse(200, STREAM_42);
  }
  return fakeServer(input, init);
};

/** The movies {@link catalogServer} lists: one with heat in its title, one without. */
const CATALOG_MOVIES: components["schemas"]["MovieSummary"][] = [
  {
    id: "m-noir",
    libraryId: "lib-1",
    title: "The Third Man",
    genres: [],
    addedAt: "2026-08-01T09:00:00Z",
  },
  {
    id: "m-heat",
    libraryId: "lib-1",
    title: "Heat",
    genres: ["Crime"],
    addedAt: "2026-08-01T09:00:00Z",
  },
];

/** The series {@link catalogServer} lists: one with heat in its title. */
const CATALOG_SERIES: components["schemas"]["SeriesSummary"][] = [
  {
    id: "s-heathers",
    libraryId: "lib-2",
    title: "Heathers",
    genres: [],
    seasonCount: 1,
    episodeCount: 6,
    addedAt: "2026-08-01T09:00:00Z",
  },
];

/** {@link libraryServer} whose movies and series listings answer a small catalog. */
const catalogServer: typeof fetch = async (input, init) => {
  const url = urlOf(input);
  if (url.endsWith("/api/v1/movies")) {
    return jsonResponse(200, {
      items: CATALOG_MOVIES,
      total: CATALOG_MOVIES.length,
    });
  }
  if (url.endsWith("/api/v1/series")) {
    return jsonResponse(200, {
      items: CATALOG_SERIES,
      total: CATALOG_SERIES.length,
    });
  }
  return libraryServer(input, init);
};

/**
 * The card titles of a grid's direct items, in order.
 *
 * @param list - The grid's list element.
 * @returns Each direct `li`'s card title text.
 */
function gridTitles(list: HTMLElement): (string | null | undefined)[] {
  return Array.from(list.children)
    .filter((child) => child.tagName === "LI")
    .map((item) => item.querySelector(".title-card__title")?.textContent);
}

/**
 * Mounts the app as a paired browser on `hash`, with `fetch` answered by
 * {@link libraryServer}, or by `server` when given.
 *
 * @param hash - The URL hash to start on, including its leading `#`.
 * @param server - The stand-in server; {@link libraryServer} by default.
 * @returns The render result.
 */
function renderPaired(
  hash: string,
  server: typeof fetch = libraryServer,
): ReturnType<typeof render> {
  vi.stubGlobal("fetch", vi.fn<typeof fetch>(server));
  localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
  window.location.hash = hash;
  return render(<App />);
}

/**
 * Moves the app to `hash` the way a browser does: set it, then fire
 * `hashchange`.
 *
 * @param hash - The URL hash to move to, including its leading `#`.
 */
function navigate(hash: string): void {
  act(() => {
    window.location.hash = hash;
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
}

/**
 * Whether a `fetch` call is the app's identity probe: {@link PROBE_URL} sent
 * with no `Authorization` header. In the identity state the library's own
 * continue-watching listing looks the same, and the stand-in servers answer
 * both alike.
 *
 * @param input - The first argument the fake `fetch` received.
 * @param init - The second argument, if any.
 * @returns True for a token-less request to the probe URL.
 */
function isProbe(
  input: Parameters<typeof fetch>[0],
  init?: RequestInit,
): boolean {
  return (
    urlOf(input) === PROBE_URL &&
    !new Headers(init?.headers).has("Authorization")
  );
}

/**
 * {@link fakeServer} whose answer to the identity probe is `answer`'s instead
 * of its 200 listing; every other request, a token-carrying listing included,
 * it answers as usual.
 *
 * @param answer - Settles the probe: resolves a response, rejects, or never settles.
 * @returns The stand-in server.
 */
function probeServer(answer: () => Promise<Response>): typeof fetch {
  return async (input, init) =>
    isProbe(input, init) ? answer() : fakeServer(input, init);
}

/**
 * The server's own refusal of a request that carries no usable identity.
 *
 * @returns A 401 whose JSON `code` is `unauthorized`.
 */
function serverRefusal(): Promise<Response> {
  return Promise.resolve(
    jsonResponse(401, { code: "unauthorized", message: "no identity" }),
  );
}

/**
 * The number of identity probes a `fetch` mock saw, by {@link isProbe}. In the
 * identity state the library's own continue-watching listing counts too.
 *
 * @param fetchMock - The mock `renderUnderIngress` returned.
 * @returns How many token-less requests went to {@link PROBE_URL}.
 */
function probeCount(fetchMock: ReturnType<typeof vi.fn<typeof fetch>>): number {
  return fetchMock.mock.calls.filter(([input, init]) => isProbe(input, init))
    .length;
}

/** A stand-in server whose first identity probe waits for the test, from {@link heldProbeServer}. */
interface HeldProbeServer {
  /** The stand-in server to pass to `renderUnderIngress`. */
  server: typeof fetch;
  /** Lets the held probe through to the fallback server, inside `act`. */
  release: () => Promise<void>;
}

/**
 * Holds the first identity probe until the test releases it, then lets the
 * fallback answer it; every other request, later token-less listings
 * included, the fallback answers at once. The answer is built only on
 * release, so a later listing never shares the probe's body.
 *
 * @param fallback - Answers every request; {@link fakeServer}, which answers
 *   the probe 200, by default.
 * @returns The server and the function that releases its probe.
 */
function heldProbeServer(fallback: typeof fetch = fakeServer): HeldProbeServer {
  const gate = deferred<void>();
  let held = false;
  return {
    server: async (input, init) => {
      if (!held && isProbe(input, init)) {
        held = true;
        await gate.promise;
      }
      return fallback(input, init);
    },
    release: () =>
      act(async () => {
        gate.resolve();
      }),
  };
}

/** How {@link renderUnderIngress} mounts the app. */
interface IngressRenderOptions {
  /** The URL hash to start on, including its leading `#`; none by default. */
  hash?: string;
  /** The device token to seed under `DEVICE_TOKEN_KEY`; none by default. */
  token?: string;
  /** What to render; `<App />` by default. */
  ui?: ReactElement;
}

/**
 * Mounts the app served from {@link INGRESS_PREFIX}, the way Home Assistant
 * Ingress serves it, with `fetch` answered by `server`.
 *
 * @param server - The stand-in server.
 * @param options - The hash, a seeded token and the element; see {@link IngressRenderOptions}.
 * @returns The `fetch` mock and the render result.
 */
function renderUnderIngress(
  server: typeof fetch,
  { hash = "", token, ui = <App /> }: IngressRenderOptions = {},
): ReturnType<typeof render> & {
  fetchMock: ReturnType<typeof vi.fn<typeof fetch>>;
} {
  const fetchMock = vi.fn<typeof fetch>(server);
  vi.stubGlobal("fetch", fetchMock);
  if (token !== undefined) {
    localStorage.setItem(DEVICE_TOKEN_KEY, token);
  }
  window.history.replaceState(null, "", `${INGRESS_PREFIX}/${hash}`);
  return { ...render(ui), fetchMock };
}

/**
 * The `Storage.setItem` calls a spy saw under `DEVICE_TOKEN_KEY`.
 *
 * @param setItem - A spy on `Storage.prototype.setItem`.
 * @returns The arguments of each such call.
 */
function tokenWrites(setItem: MockInstance<Storage["setItem"]>): unknown[][] {
  return setItem.mock.calls.filter(([key]) => key === DEVICE_TOKEN_KEY);
}

describe("App", () => {
  it("renders a level-1 heading reading Media Player", () => {
    // Asserts: the level-1 heading's textContent.
    render(<App />);

    const heading = screen.getByRole("heading", { level: 1 });
    expect(heading.textContent).toBe("Media Player");
  });

  it("renders the home page without a hash, with no video, loading the three library listings once each with the token", async () => {
    // Asserts: level-1 heading text; video count; the empty library's text; fetched URLs (sorted); Authorization of each call.
    const fetchMock = vi.fn<typeof fetch>(fakeServer);
    vi.stubGlobal("fetch", fetchMock);
    localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);

    const { container } = render(<App />);

    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe("Home");
    expect(container.querySelectorAll("video").length).toBe(0);
    expect(
      (await screen.findByText("Your library is empty.")).textContent,
    ).toBe("Your library is empty.");
    expect(fetchMock.mock.calls.map(([input]) => urlOf(input)).sort()).toEqual(
      [...LIBRARY_LISTINGS].sort(),
    );
    for (const [, init] of fetchMock.mock.calls) {
      expect(new Headers(init?.headers).get("Authorization")).toBe(
        `Bearer ${SEEDED_TOKEN}`,
      );
    }
  });

  it("plays the item named by the hash, authorising with the stored device token", async () => {
    // Asserts: video src; Authorization header and URL of every fetch call.
    const fetchMock = vi.fn<typeof fetch>(fakeServer);
    vi.stubGlobal("fetch", fetchMock);
    localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
    window.location.hash = PLAY_HASH;

    const { container } = render(<App />);

    await waitFor(() =>
      expect(container.querySelector("video")?.getAttribute("src")).toBe(
        STREAM.url,
      ),
    );
    expect(fetchMock).toHaveBeenCalled();
    for (const [input, init] of fetchMock.mock.calls) {
      expect(new Headers(init?.headers).get("Authorization")).toBe(
        `Bearer ${SEEDED_TOKEN}`,
      );
      expect(urlOf(input)).not.toContain(SEEDED_TOKEN);
    }
  });

  it.each([
    { label: "the player", hash: PLAY_HASH },
    { label: "home", hash: "#/" },
  ])(
    "shows the pairing screen without a reload and forgets the token when the server answers 401 on $label",
    async ({ hash }) => {
      // Asserts: Device name textbox; no nav named Primary; video count; stored value under DEVICE_TOKEN_KEY.
      renderPaired(hash, async () =>
        jsonResponse(401, { code: "unauthorized", message: "bad token" }),
      );

      expect(
        await screen.findByRole("textbox", { name: "Device name" }),
      ).not.toBeNull();
      expect(
        screen.queryAllByRole("navigation", { name: "Primary" }).length,
      ).toBe(0);
      expect(document.querySelectorAll("video").length).toBe(0);
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
    },
  );

  it("switches to the second movie, through Loading…, when the hash changes to its play route", async () => {
    // Asserts: status text, video count and whether it is the first title's right after the hashchange; video src and h2 text once loaded.
    vi.stubGlobal("fetch", vi.fn<typeof fetch>(fakeServer));
    localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
    window.location.hash = PLAY_HASH;
    const { container } = render(<App />);
    await waitFor(() =>
      expect(container.querySelector("video")?.getAttribute("src")).toBe(
        STREAM.url,
      ),
    );
    const first = container.querySelector("video");

    act(() => {
      window.location.hash = SECOND_PLAY_HASH;
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });

    expect(screen.getByRole("status").textContent).toBe("Loading…");
    // The one <video> stays in the page while the next title loads (#120).
    expect(container.querySelectorAll("video").length).toBe(1);
    expect(container.querySelector("video"), "the first title's <video>").toBe(
      first,
    );
    await waitFor(() =>
      expect(container.querySelector("video")?.getAttribute("src")).toBe(
        SECOND_STREAM.url,
      ),
    );
    expect(screen.getByRole("heading", { level: 2 }).textContent).toBe(
      "Brief Encounter",
    );
  });

  it("prefixes every request, the identity probe included, and the stream URL with the Ingress directory the page is served from", async () => {
    // Asserts: every fetched URL starts with the prefix; the set of fetched URLs; video src.
    const fetchMock = vi.fn<typeof fetch>(fakeServer);
    vi.stubGlobal("fetch", fetchMock);
    localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
    window.history.replaceState(null, "", `${INGRESS_PREFIX}/${PLAY_HASH}`);

    const { container } = render(<App />);

    await waitFor(() =>
      expect(container.querySelector("video")?.getAttribute("src")).toBe(
        INGRESS_PREFIX + STREAM.url,
      ),
    );
    const urls = fetchMock.mock.calls.map(([input]) => urlOf(input));
    for (const url of urls) {
      expect(url.startsWith(`${INGRESS_PREFIX}/`)).toBe(true);
    }
    // A set, since the probe runs beside the player and either may go first;
    // fakeServer answers the probe 200, so which requests carry the token is
    // not this scenario's business.
    expect([...new Set(urls)].sort()).toEqual(
      [
        `${INGRESS_PREFIX}/api/v1/movies/1`,
        `${INGRESS_PREFIX}/api/v1/items/movie/1/stream-url`,
        PROBE_URL,
      ].sort(),
    );
  });

  it("shows the pairing screen in place of the player, and sends nothing, when no device token is stored", () => {
    // Asserts: level-1 heading text; textbox named Device name; video count; fetch call count.
    const fetchMock = vi.fn<typeof fetch>(pairingServer);
    vi.stubGlobal("fetch", fetchMock);
    window.location.hash = PLAY_HASH;

    const { container } = render(<App />);

    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
      "Media Player",
    );
    expect(screen.getByRole("textbox", { name: "Device name" })).not.toBeNull();
    expect(container.querySelectorAll("video").length).toBe(0);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("stores the token an approved pairing issues and then plays the route", async () => {
    // Asserts: user code while waiting; stored token; Device name textbox absent; video src; Authorization of the pairing and movie requests.
    // Only the timer pollForToken sleeps on is faked; the clock stays real so the attempt's expiry is ahead of it.
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const fetchMock = vi.fn<typeof fetch>(pairingServer);
    vi.stubGlobal("fetch", fetchMock);
    window.location.hash = PLAY_HASH;
    const { container } = render(<App />);

    fireEvent.click(screen.getByRole("button", { name: "Pair this device" }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(screen.getByText(USER_CODE).textContent).toBe(USER_CODE);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });
    vi.useRealTimers();

    expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(ISSUED_TOKEN);
    await waitFor(() =>
      expect(container.querySelector("video")?.getAttribute("src")).toBe(
        STREAM.url,
      ),
    );
    expect(screen.queryByRole("textbox", { name: "Device name" })).toBeNull();
    const authorizationByUrl = fetchMock.mock.calls.map(([input, init]) => [
      urlOf(input),
      new Headers(init?.headers).get("Authorization"),
    ]);
    expect(authorizationByUrl).toContainEqual(["/api/v1/pairing", null]);
    expect(authorizationByUrl).toContainEqual(["/api/v1/pairing/claim", null]);
    expect(authorizationByUrl).toContainEqual([
      "/api/v1/movies/1",
      `Bearer ${ISSUED_TOKEN}`,
    ]);
  });

  describe("admin pairing route", () => {
    it.each([
      { label: "no device token is stored", seeded: null },
      { label: "a device token is stored", seeded: SEEDED_TOKEN },
    ])(
      "shows the admin pairing screen, and sends nothing, when $label",
      ({ seeded }) => {
        // Asserts: field labelled Admin token; absence of Pair this device; video count; fetch call count.
        const fetchMock = vi.fn<typeof fetch>(fakeServer);
        vi.stubGlobal("fetch", fetchMock);
        if (seeded !== null) {
          localStorage.setItem(DEVICE_TOKEN_KEY, seeded);
        }
        window.location.hash = ADMIN_PAIRING_HASH;

        const { container } = render(<App />);

        expect(screen.getByLabelText("Admin token")).not.toBeNull();
        expect(
          screen.queryByRole("button", { name: "Pair this device" }),
        ).toBeNull();
        expect(container.querySelectorAll("video").length).toBe(0);
        expect(fetchMock).not.toHaveBeenCalled();
      },
    );

    it("swaps the device pairing screen for the admin one when the hash changes to it", () => {
      // Asserts: Pair this device before the change; Admin token field and absence of Pair this device after it.
      vi.stubGlobal("fetch", vi.fn<typeof fetch>(fakeServer));
      render(<App />);
      expect(
        screen.getByRole("button", { name: "Pair this device" }),
      ).not.toBeNull();

      act(() => {
        window.location.hash = ADMIN_PAIRING_HASH;
        window.dispatchEvent(new HashChangeEvent("hashchange"));
      });

      expect(screen.getByLabelText("Admin token")).not.toBeNull();
      expect(
        screen.queryByRole("button", { name: "Pair this device" }),
      ).toBeNull();
    });

    it("issues a code with the typed admin token and never sends the stored device token", async () => {
      // Asserts: URL, method, Authorization and JSON body of the one fetch call; <code> textContent; stored device token.
      const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
        if (
          urlOf(input) === "/api/v1/admin/pairing" &&
          init?.method === "POST"
        ) {
          return jsonResponse(201, {
            deviceCode: ISSUED_DEVICE_CODE,
            expiresAt: new Date(Date.now() + 600_000).toISOString(),
            device: { id: "device-admin-1", name: "Kitchen iPad" },
          });
        }
        return fakeServer(input, init);
      });
      vi.stubGlobal("fetch", fetchMock);
      localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
      window.location.hash = ADMIN_PAIRING_HASH;
      const { container } = render(<App />);

      fireEvent.change(screen.getByLabelText("Admin token"), {
        target: { value: ADMIN_TOKEN },
      });
      fireEvent.change(screen.getByRole("textbox", { name: "Device name" }), {
        target: { value: "Kitchen iPad" },
      });
      fireEvent.click(screen.getByRole("button", { name: "Issue code" }));

      await waitFor(() =>
        expect(container.querySelector("code")?.textContent).toBe(
          "FAKE appT estC ode0",
        ),
      );
      expect(fetchMock).toHaveBeenCalledTimes(1);
      const [input, init] = fetchMock.mock.calls[0] ?? [];
      expect(input === undefined ? "" : urlOf(input)).toBe(
        "/api/v1/admin/pairing",
      );
      expect(init?.method).toBe("POST");
      expect(new Headers(init?.headers).get("Authorization")).toBe(
        `Bearer ${ADMIN_TOKEN}`,
      );
      expect(typeof init?.body).toBe("string");
      expect(JSON.parse(init?.body as string)).toEqual({
        deviceName: "Kitchen iPad",
      });
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(SEEDED_TOKEN);
    });

    it("keeps the stored device token when the admin route answers 401", async () => {
      // Asserts: alert textContent; stored device token.
      vi.stubGlobal(
        "fetch",
        vi.fn<typeof fetch>(async () =>
          jsonResponse(401, { code: "unauthorized", message: "bad token" }),
        ),
      );
      localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
      window.location.hash = ADMIN_PAIRING_HASH;
      render(<App />);

      fireEvent.change(screen.getByLabelText("Admin token"), {
        target: { value: "admin-typo" },
      });
      fireEvent.change(screen.getByRole("textbox", { name: "Device name" }), {
        target: { value: "Kitchen iPad" },
      });
      fireEvent.click(screen.getByRole("button", { name: "Issue code" }));

      expect((await screen.findByRole("alert")).textContent).toBe(
        "The admin token was not accepted.",
      );
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(SEEDED_TOKEN);
    });
  });

  describe("library routes and the top bar (#1302)", () => {
    it.each([
      { hash: "#/", heading: "Home", current: "Home" },
      { hash: "#/movies", heading: "Movies", current: "Movies" },
      { hash: "#/series", heading: "Series", current: "Series" },
      { hash: "#/nonsense", heading: "Home", current: "Home" },
    ])(
      "shows the $heading page under the top bar on $hash",
      ({ hash, heading, current }) => {
        // Asserts: one nav named Primary; aria-current of the matching link; one main; level-1 heading text.
        renderPaired(hash);

        expect(
          screen.getAllByRole("navigation", { name: "Primary" }).length,
        ).toBe(1);
        expect(
          screen
            .getByRole("link", { name: current })
            .getAttribute("aria-current"),
        ).toBe("page");
        expect(screen.getAllByRole("main").length).toBe(1);
        expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
          heading,
        );
      },
    );

    it("shows the search page with its query in the search field on #/search?q=noir", () => {
      // Asserts: one nav named Primary; level-1 heading text; the searchbox's value.
      renderPaired("#/search?q=noir");

      expect(
        screen.getAllByRole("navigation", { name: "Primary" }).length,
      ).toBe(1);
      expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
        "Search",
      );
      expect(
        screen.getByRole<HTMLInputElement>("searchbox", {
          name: "Search titles",
        }).value,
      ).toBe("noir");
    });

    it("hides the top bar on the player page", async () => {
      // Asserts: count of navs named Primary; the video's src once loaded.
      const { container } = renderPaired("#/play/movie/42");

      expect(
        screen.queryAllByRole("navigation", { name: "Primary" }).length,
      ).toBe(0);
      await waitFor(() =>
        expect(container.querySelector("video")?.getAttribute("src")).toBe(
          STREAM_42.url,
        ),
      );
      expect(
        screen.queryAllByRole("navigation", { name: "Primary" }).length,
      ).toBe(0);
    });

    it("keeps the Movies page beneath a title opened from it", () => {
      // Asserts: the level-1 heading named Movies after the hashchange.
      renderPaired("#/movies");

      navigate(TITLE_HASH);

      // hidden: true, so a detail view that marks the page beneath it inert still counts it as rendered.
      expect(
        screen.getByRole("heading", { level: 1, name: "Movies", hidden: true }),
      ).not.toBeNull();
    });

    it("shows the Home page beneath a title opened directly", () => {
      // Asserts: the level-1 heading named Home.
      renderPaired(TITLE_HASH);

      expect(
        screen.getByRole("heading", { level: 1, name: "Home", hidden: true }),
      ).not.toBeNull();
    });

    it("navigates to the search page 300 ms after typing in the top bar", () => {
      // Asserts: window.location.hash 299 ms and 300 ms after the keystroke.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      renderPaired("#/");

      fireEvent.click(screen.getByRole("button", { name: "Search" }));
      fireEvent.change(
        screen.getByRole("searchbox", { name: "Search titles" }),
        { target: { value: "noir" } },
      );
      act(() => {
        vi.advanceTimersByTime(299);
      });
      expect(window.location.hash).toBe("#/");

      act(() => {
        vi.advanceTimersByTime(1);
      });
      expect(window.location.hash).toBe("#/search?q=noir");
    });

    it("draws the Movies grid from the listings on #/movies", async () => {
      // Asserts: level-1 heading text; the card titles of the list named Movies.
      renderPaired("#/movies", catalogServer);

      expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
        "Movies",
      );
      const list = await screen.findByRole("list", { name: "Movies" });
      expect(gridTitles(list)).toEqual(["Heat", "The Third Man"]);
    });

    it("draws the search results from the listings on #/search?q=heat", async () => {
      // Asserts: level-1 heading text; the card titles of the list named Results.
      renderPaired("#/search?q=heat", catalogServer);

      expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
        "Search",
      );
      const list = await screen.findByRole("list", { name: "Results" });
      expect(gridTitles(list)).toEqual(["Heat", "Heathers"]);
    });

    it.each(["#/", "#/movies"])(
      "shows the pairing screen and no top bar on %j when unpaired",
      (hash) => {
        // Asserts: the Device name textbox; count of navs named Primary.
        vi.stubGlobal("fetch", vi.fn<typeof fetch>(pairingServer));
        window.location.hash = hash;

        render(<App />);

        expect(
          screen.getByRole("textbox", { name: "Device name" }),
        ).not.toBeNull();
        expect(
          screen.queryAllByRole("navigation", { name: "Primary" }).length,
        ).toBe(0);
      },
    );
  });

  describe("Add to Home Screen banner (#1298)", () => {
    /** The key the dismissal is kept under; `homeScreenHintDismissal.test.ts` pins it. */
    const DISMISSED_KEY = "media-player.home-screen-hint-dismissed";

    /** An iPhone Safari user agent. */
    const SAFARI_UA =
      "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1";

    /**
     * Mounts the app paired on `hash`, with `suggestHomeScreen` set as given.
     *
     * @param hash - The URL hash to start on.
     * @param suggestHomeScreen - The prop, or undefined to leave it out.
     * @returns The render result.
     */
    function renderWithHint(
      hash: string,
      suggestHomeScreen: boolean | undefined,
    ): ReturnType<typeof render> {
      vi.stubGlobal("fetch", vi.fn<typeof fetch>(libraryServer));
      localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
      window.location.hash = hash;
      return render(
        <App
          {...(suggestHomeScreen === undefined ? {} : { suggestHomeScreen })}
        />,
      );
    }

    /**
     * Returns the banner, or null when it is not shown.
     *
     * @returns The complementary landmark named `Add to Home Screen`.
     */
    function banner(): HTMLElement | null {
      return screen.queryByRole("complementary", {
        name: "Add to Home Screen",
      });
    }

    it.each(["#/", "#/movies"])(
      "shows the banner below the top bar and above the page on %s",
      (hash) => {
        // Asserts: the banner and its hint text; it follows the header and precedes main in document order.
        const { container } = renderWithHint(hash, true);

        const shown = banner();
        expect(shown).not.toBeNull();
        expect(
          within(shown as HTMLElement).getByText(HOME_SCREEN_HINT).textContent,
        ).toBe(HOME_SCREEN_HINT);
        const header = container.querySelector("header") as HTMLElement;
        expect(
          header.compareDocumentPosition(shown as HTMLElement) &
            Node.DOCUMENT_POSITION_FOLLOWING,
        ).not.toBe(0);
        expect(
          (shown as HTMLElement).compareDocumentPosition(
            screen.getByRole("main"),
          ) & Node.DOCUMENT_POSITION_FOLLOWING,
        ).not.toBe(0);
      },
    );

    it.each(["#/play/movie/42", ADMIN_PAIRING_HASH])(
      "shows no banner on %s, which has no top bar",
      (hash) => {
        // Asserts: absence of the banner.
        renderWithHint(hash, true);

        expect(banner()).toBeNull();
      },
    );

    it("shows no banner when told not to suggest the Home Screen", () => {
      // Asserts: absence of the banner.
      renderWithHint("#/", false);

      expect(banner()).toBeNull();
    });

    it("shows the banner by itself in Safari in the browser", () => {
      // Asserts: the banner with a stubbed Safari user agent.
      vi.spyOn(navigator, "userAgent", "get").mockReturnValue(SAFARI_UA);

      renderWithHint("#/", undefined);

      expect(banner()).not.toBeNull();
    });

    it.each([
      {
        label: "navigator.standalone",
        stub: (): void => {
          Object.defineProperty(navigator, "standalone", {
            configurable: true,
            value: true,
          });
        },
      },
      {
        label: "display-mode: standalone",
        stub: (): void => {
          Object.defineProperty(window, "matchMedia", {
            configurable: true,
            value: (query: string) => ({
              matches: query === "(display-mode: standalone)",
            }),
          });
        },
      },
    ])(
      "shows no banner by itself in Safari running from the Home Screen by $label",
      ({ stub }) => {
        // Asserts: absence of the banner with a stubbed Safari user agent and one standalone signal.
        vi.spyOn(navigator, "userAgent", "get").mockReturnValue(SAFARI_UA);
        stub();

        renderWithHint("#/", undefined);

        expect(banner()).toBeNull();
      },
    );

    it("hides the banner on Dismiss and keeps it hidden after a remount", () => {
      // Asserts: absence of the banner after Dismiss; the stored value under the dismissal key; absence after a remount.
      renderWithHint("#/", true);

      fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));

      expect(banner()).toBeNull();
      expect(localStorage.getItem(DISMISSED_KEY)).toBe("1");

      cleanup();
      renderWithHint("#/", true);

      expect(banner()).toBeNull();
    });

    it("hides the banner on Dismiss but shows it again after a remount when storage refuses the dismissal", () => {
      // Asserts: absence of the banner after Dismiss; nothing stored under the dismissal key; the banner after a remount.
      renderWithHint("#/", true);
      const setItem = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(() => {
          throw new DOMException("quota", "QuotaExceededError");
        });

      fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));

      expect(banner()).toBeNull();
      setItem.mockRestore();
      expect(localStorage.getItem(DISMISSED_KEY)).toBeNull();

      cleanup();
      renderWithHint("#/", true);

      expect(banner()).not.toBeNull();
    });
  });

  describe("a title's detail (#1306)", () => {
    it("draws the detail as a modal over home and marks the page beneath inert", async () => {
      // Asserts: dialog named by the title and its aria-modal; the hidden Home h1; .app-shell holds the h1, not the dialog, and is inert.
      renderPaired(TITLE_HASH);

      const dialog = await screen.findByRole("dialog", {
        name: "Night and the City",
      });

      expect(dialog.getAttribute("aria-modal")).toBe("true");
      const heading = screen.getByRole("heading", {
        level: 1,
        name: "Home",
        hidden: true,
      });
      const shell = document.querySelector(".app-shell");
      expect(shell).not.toBeNull();
      expect(shell?.contains(heading)).toBe(true);
      expect(shell?.contains(dialog)).toBe(false);
      expect(shell?.hasAttribute("inert")).toBe(true);
    });

    it("replaces a directly opened title's hash with home's on Close", async () => {
      // Asserts: location.hash; history.length; history.back call count; dialog count; .app-shell's inert attribute.
      const back = vi
        .spyOn(window.history, "back")
        .mockImplementation(() => undefined);
      renderPaired(TITLE_HASH);
      const dialog = await screen.findByRole("dialog", {
        name: "Night and the City",
      });
      const entries = window.history.length;

      fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));

      await waitFor(() => expect(["#/", ""]).toContain(window.location.hash));
      // jsdom may queue its own hashchange; dispatching one more is harmless.
      act(() => {
        window.dispatchEvent(new HashChangeEvent("hashchange"));
      });
      await waitFor(() =>
        expect(screen.queryAllByRole("dialog").length).toBe(0),
      );
      expect(window.history.length).toBe(entries);
      expect(back).not.toHaveBeenCalled();
      expect(document.querySelector(".app-shell")?.hasAttribute("inert")).toBe(
        false,
      );
    });

    it("goes back on Close after the title was opened from a page", async () => {
      // Asserts: history.back call count; location.hash unchanged.
      const back = vi
        .spyOn(window.history, "back")
        .mockImplementation(() => undefined);
      renderPaired("#/movies");
      navigate(TITLE_HASH);
      const dialog = await screen.findByRole("dialog", {
        name: "Night and the City",
      });

      fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));

      await waitFor(() => expect(back).toHaveBeenCalledTimes(1));
      expect(window.location.hash).toBe(TITLE_HASH);
    });
  });

  describe("leaving the player without a history loop", () => {
    /** The hash that plays movie `42`, whose Back route is {@link TITLE_HASH}. */
    const PLAY_42_HASH = "#/play/movie/42";

    it("goes back to the detail from the player's Back, and from the detail's Close back to home", async () => {
      // Asserts: history.back call count and location.hash after Back; after the back is played out and Close is clicked, the back call count and the Home h1 beneath the dialog.
      const back = vi
        .spyOn(window.history, "back")
        .mockImplementation(() => undefined);
      renderPaired("#/");
      navigate(TITLE_HASH);
      await screen.findByRole("dialog", { name: "Night and the City" });
      navigate(PLAY_42_HASH);
      const link = await screen.findByRole("link", { name: "Back" });

      fireEvent.click(link);
      // jsdom follows an unprevented link in a queued task: let it run here.
      await flush();

      expect(back).toHaveBeenCalledTimes(1);
      expect(window.location.hash).toBe(PLAY_42_HASH);

      // The stubbed back, played out as the browser would: to the detail's entry.
      navigate(TITLE_HASH);
      const dialog = await screen.findByRole("dialog", {
        name: "Night and the City",
      });
      fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));

      expect(back).toHaveBeenCalledTimes(2);
      expect(
        screen.getByRole("heading", { level: 1, name: "Home", hidden: true }),
      ).toBeDefined();
    });

    it("replaces a directly opened play route with the title's on Back", async () => {
      // Asserts: location.hash; history.length; history.back call count.
      const back = vi
        .spyOn(window.history, "back")
        .mockImplementation(() => undefined);
      renderPaired(PLAY_42_HASH);
      const link = await screen.findByRole("link", { name: "Back" });
      const entries = window.history.length;

      fireEvent.click(link);
      // jsdom follows an unprevented link in a queued task: let it run here.
      await flush();

      expect(window.location.hash).toBe(TITLE_HASH);
      expect(window.history.length).toBe(entries);
      expect(back).not.toHaveBeenCalled();
    });

    it("replaces a play route opened from home with the title's on Back", async () => {
      // Asserts: location.hash; history.length; history.back call count.
      const back = vi
        .spyOn(window.history, "back")
        .mockImplementation(() => undefined);
      renderPaired("#/");
      navigate(PLAY_42_HASH);
      const link = await screen.findByRole("link", { name: "Back" });
      const entries = window.history.length;

      fireEvent.click(link);
      // jsdom follows an unprevented link in a queued task: let it run here.
      await flush();

      expect(window.location.hash).toBe(TITLE_HASH);
      expect(window.history.length).toBe(entries);
      expect(back).not.toHaveBeenCalled();
    });

    it("still goes back to the detail and then to its page after a reload on the player (#31)", async () => {
      // Asserts: history.back call count after Back; after the back is played out, the Movies h1 beneath the dialog; the back call count after Close.
      const back = vi
        .spyOn(window.history, "back")
        .mockImplementation(() => undefined);
      const { unmount } = renderPaired("#/movies");
      navigate(TITLE_HASH);
      await screen.findByRole("dialog", { name: "Night and the City" });
      // What the browser keeps for the detail's entry, to restore on Back.
      const detailState: unknown = window.history.state;
      navigate(PLAY_42_HASH);
      await screen.findByRole("link", { name: "Back" });

      // A reload on the player: a fresh App over the same entry and its state.
      unmount();
      render(<App />);
      fireEvent.click(await screen.findByRole("link", { name: "Back" }));
      // jsdom follows an unprevented link in a queued task: let it run here.
      await flush();

      expect(back).toHaveBeenCalledTimes(1);

      // The stubbed back, played out as the browser would: to the detail's
      // entry, with the state the browser kept for it.
      act(() => {
        window.location.hash = TITLE_HASH;
        window.history.replaceState(detailState, "");
        window.dispatchEvent(new HashChangeEvent("hashchange"));
      });
      const dialog = await screen.findByRole("dialog", {
        name: "Night and the City",
      });
      expect(
        screen.getByRole("heading", { level: 1, name: "Movies", hidden: true }),
      ).toBeDefined();

      fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));

      expect(back).toHaveBeenCalledTimes(2);
    });

    it.each([
      { label: "a string that names no route", origin: "elsewhere" },
      {
        label: "the title's hash in another spelling",
        origin: "#/title/movie/%34%32",
      },
      { label: "another play route", origin: "#/play/movie/7" },
      { label: "a number", origin: 42 },
    ])(
      "ignores a play entry's state holding $label as the origin (#31)",
      async ({ origin }) => {
        // Asserts: location.hash; history.back call count.
        const back = vi
          .spyOn(window.history, "back")
          .mockImplementation(() => undefined);
        window.location.hash = PLAY_42_HASH;
        window.history.replaceState({ playerOrigin: origin }, "");
        renderPaired(PLAY_42_HASH);

        fireEvent.click(await screen.findByRole("link", { name: "Back" }));
        // jsdom follows an unprevented link in a queued task: let it run here.
        await flush();

        expect(window.location.hash).toBe(TITLE_HASH);
        expect(back).not.toHaveBeenCalled();
      },
    );

    it.each([
      { label: "a string that names no route", beneath: "elsewhere" },
      { label: "a title's hash", beneath: TITLE_HASH },
      { label: "a number", beneath: 7 },
    ])(
      "ignores a title entry's state holding $label as the page beneath (#31)",
      async ({ beneath }) => {
        // Asserts: location.hash after Close; history.back call count.
        const back = vi
          .spyOn(window.history, "back")
          .mockImplementation(() => undefined);
        window.location.hash = TITLE_HASH;
        window.history.replaceState({ pageBeneath: beneath }, "");
        renderPaired(TITLE_HASH);
        const dialog = await screen.findByRole("dialog", {
          name: "Night and the City",
        });

        fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));

        expect(window.location.hash).toBe("#/");
        expect(back).not.toHaveBeenCalled();
      },
    );
  });

  describe("leaving full screen with the player (#57)", () => {
    /** The hash of movie `1`'s detail, the player's Back route. */
    const TITLE_1_HASH = "#/title/movie/1";

    /**
     * Mounts the app paired on {@link PLAY_HASH} and waits for the player's
     * Back link, so the play route is the one shown.
     */
    async function openPlayer(): Promise<void> {
      renderPaired(PLAY_HASH);
      await screen.findByRole("link", { name: "Back" });
    }

    it.each([
      { route: "the title's detail", hash: TITLE_1_HASH },
      { route: "home", hash: "#/" },
    ])(
      "leaves full screen once as the route goes from the player to $route",
      async ({ hash }) => {
        // Asserts: exitFullscreen's call count (one).
        const { exit, setFullscreenElement } = stubElementFullscreen();
        await openPlayer();
        setFullscreenElement(document.documentElement);

        navigate(hash);
        await flush();

        expect(exit).toHaveBeenCalledTimes(1);
      },
    );

    it("stays in full screen from one play route to the next", async () => {
      // Asserts: exitFullscreen's call count (none).
      const { exit, setFullscreenElement } = stubElementFullscreen();
      await openPlayer();
      setFullscreenElement(document.documentElement);

      navigate(SECOND_PLAY_HASH);
      await flush();

      expect(exit).not.toHaveBeenCalled();
    });

    it("asks nothing when the player is left with nothing full screen", async () => {
      // Asserts: exitFullscreen's call count (none).
      const { exit } = stubElementFullscreen();
      await openPlayer();

      navigate(TITLE_1_HASH);
      await flush();

      expect(exit).not.toHaveBeenCalled();
    });

    it("swallows a refused exit", async () => {
      // Asserts: no unhandled rejection; exitFullscreen's call count (one).
      const { exit, setFullscreenElement } = stubElementFullscreen();
      exit.mockImplementation(() =>
        Promise.reject(new TypeError("not in full screen")),
      );
      await openPlayer();
      setFullscreenElement(document.documentElement);

      navigate(TITLE_1_HASH);
      // Lets the rejection's handlers run; a leaked one fails the run.
      await flush();

      expect(exit).toHaveBeenCalledTimes(1);
    });

    it("leaves the player in a browser without exitFullscreen", async () => {
      // Asserts: the dialog named by the title after the route change; the errors reported to window (none).
      const { setFullscreenElement } = stubElementFullscreen();
      Reflect.deleteProperty(document, "exitFullscreen");
      const reported: unknown[] = [];
      /** Records an error thrown outside React's render, as `window` reports it. */
      const onError = (event: ErrorEvent): void => {
        reported.push(event.error);
      };
      window.addEventListener("error", onError);
      onTestFinished(() => window.removeEventListener("error", onError));
      await openPlayer();
      setFullscreenElement(document.documentElement);

      navigate(TITLE_1_HASH);
      const dialog = await screen.findByRole("dialog", {
        name: "The Third Man",
      });

      expect(dialog).toBeDefined();
      expect(reported).toEqual([]);
    });

    it("leaves full screen once when the server's own 401 brings the pairing screen up over the play route", async () => {
      // Asserts: exitFullscreen's call count while pending (none); Device name textbox; location.hash; exitFullscreen's call count after the 401 (one).
      const { exit, setFullscreenElement } = stubElementFullscreen();
      const refusal = deferred<void>();
      renderPaired(PLAY_HASH, async () => {
        await refusal.promise;
        return jsonResponse(401, {
          code: "unauthorized",
          message: "bad token",
        });
      });
      setFullscreenElement(document.documentElement);
      await flush();
      expect(exit).not.toHaveBeenCalled();

      await act(async () => {
        refusal.resolve();
      });

      expect(
        await screen.findByRole("textbox", { name: "Device name" }),
      ).not.toBeNull();
      await flush();
      expect(window.location.hash).toBe(PLAY_HASH);
      expect(exit).toHaveBeenCalledTimes(1);
    });

    it("leaves full screen once as the route leaves a player the Home Assistant identity let in", async () => {
      // Asserts: exitFullscreen's call count once the video plays (none) and after the route change (one).
      const { exit, setFullscreenElement } = stubElementFullscreen();
      const { container } = renderUnderIngress(fakeServer, { hash: PLAY_HASH });
      await waitFor(() =>
        expect(container.querySelector("video")?.getAttribute("src")).toBe(
          INGRESS_PREFIX + STREAM.url,
        ),
      );
      setFullscreenElement(document.documentElement);
      await flush();
      expect(exit).not.toHaveBeenCalled();

      navigate(TITLE_1_HASH);
      await flush();

      expect(exit).toHaveBeenCalledTimes(1);
    });

    it("leaves the player when exitFullscreen returns nothing, as an older browser's does", async () => {
      // Asserts: the dialog named by the title after the route change; the errors reported to window (none); exitFullscreen's call count (one).
      const { exit, setFullscreenElement } = stubElementFullscreen();
      // The lib type promises a Promise; an older browser returns undefined.
      exit.mockReturnValue(undefined as unknown as Promise<void>);
      const reported: unknown[] = [];
      /** Records an error thrown outside React's render, as `window` reports it. */
      const onError = (event: ErrorEvent): void => {
        reported.push(event.error);
      };
      window.addEventListener("error", onError);
      onTestFinished(() => window.removeEventListener("error", onError));
      await openPlayer();
      setFullscreenElement(document.documentElement);

      navigate(TITLE_1_HASH);
      const dialog = await screen.findByRole("dialog", {
        name: "The Third Man",
      });

      expect(dialog).toBeDefined();
      expect(reported).toEqual([]);
      expect(exit).toHaveBeenCalledTimes(1);
    });
  });

  describe("the next episode on the same video (#108)", () => {
    /** The hash that plays episode `e-11`, the run's first episode. */
    const EPISODE_A_HASH = "#/play/episode/e-11";

    /** An episode's probed media: {@link MOVIE}'s, 25 minutes long. */
    const EPISODE_MEDIA: Movie["mediaInfo"] = {
      ...MOVIE.mediaInfo,
      durationSeconds: 1500,
    };

    /** S1:E1 of series `s-7`, as `getEpisode` answers it: never played. */
    const EPISODE_A: Episode = {
      id: "e-11",
      seriesId: "s-7",
      seasonId: "season-1",
      seasonNumber: 1,
      episodeNumber: 1,
      title: "The Dead of Jericho",
      seriesTitle: "Inspector Morse",
      mediaInfo: EPISODE_MEDIA,
      addedAt: "2026-08-01T09:00:00Z",
      updatedAt: "2026-08-01T09:00:00Z",
    };

    /** S1:E2, the episode after {@link EPISODE_A}, left unfinished ten minutes in. */
    const EPISODE_B: Episode = {
      ...EPISODE_A,
      id: "e-12",
      episodeNumber: 2,
      title: "The Silent World of Nicholas Quinn",
      progress: {
        itemType: "episode",
        itemId: "e-12",
        positionSeconds: 600,
        durationSeconds: 1500,
        completed: false,
        updatedAt: "2026-08-14T20:15:00Z",
      },
    };

    /** Series `s-7`: one season holding {@link EPISODE_A} and then {@link EPISODE_B}. */
    const SERIES_S7: Series = {
      id: "s-7",
      libraryId: "lib-1",
      title: "Inspector Morse",
      seasonCount: 1,
      episodeCount: 2,
      seasons: [
        {
          id: "season-1",
          seriesId: "s-7",
          number: 1,
          numberingMode: "season-relative",
          episodeCount: 2,
          episodes: [
            {
              id: "e-11",
              seriesId: "s-7",
              seasonId: "season-1",
              seasonNumber: 1,
              episodeNumber: 1,
              title: EPISODE_A.title,
            },
            {
              id: "e-12",
              seriesId: "s-7",
              seasonId: "season-1",
              seasonNumber: 1,
              episodeNumber: 2,
              title: EPISODE_B.title,
            },
          ],
        },
      ],
      addedAt: "2026-08-01T09:00:00Z",
      updatedAt: "2026-08-01T09:00:00Z",
    };

    /** The stream URL the stubbed server answers for {@link EPISODE_A}. */
    const STREAM_A: StreamUrl = {
      url: "/stream/v1.app-test-e-11.sig",
      expiresAt: "2026-08-14T22:15:00Z",
    };

    /** The stream URL the stubbed server answers for {@link EPISODE_B}. */
    const STREAM_B: StreamUrl = {
      url: "/stream/v1.app-test-e-12.sig",
      expiresAt: "2026-08-14T22:15:00Z",
    };

    /** Where episode A plays when the Up next card is due: ten seconds from its end. */
    const NEAR_END_SECONDS = 1490;

    /**
     * {@link fakeServer} that also answers the two episodes, their series,
     * their stream URLs, and every progress update with a 200.
     */
    const episodeServer: typeof fetch = async (input, init) => {
      const url = urlOf(input);
      if (init?.method === "PUT" && url.includes("/api/v1/progress/")) {
        return jsonResponse(200, {
          itemType: "episode",
          itemId: "e-11",
          positionSeconds: NEAR_END_SECONDS,
          durationSeconds: 1500,
          completed: true,
          updatedAt: "2026-08-14T20:15:00Z",
        });
      }
      if (url.endsWith("/api/v1/episodes/e-11")) {
        return jsonResponse(200, EPISODE_A);
      }
      if (url.endsWith("/api/v1/episodes/e-12")) {
        return jsonResponse(200, EPISODE_B);
      }
      if (url.endsWith("/api/v1/series/s-7")) {
        return jsonResponse(200, SERIES_S7);
      }
      if (url.endsWith("/api/v1/items/episode/e-11/stream-url")) {
        return jsonResponse(200, STREAM_A);
      }
      if (url.endsWith("/api/v1/items/episode/e-12/stream-url")) {
        return jsonResponse(200, STREAM_B);
      }
      return fakeServer(input, init);
    };

    /** One call to `play()` under {@link stubAutoplayPolicy}. */
    interface PlayCall {
      /** The element it was called on. */
      element: HTMLMediaElement;
      /** Whether the element was let play: false when it was refused. */
      accepted: boolean;
    }

    /** What {@link stubAutoplayPolicy} gives the test. */
    interface AutoplayPolicy {
      /** Every call to `play()`, in order. */
      calls: PlayCall[];
      /** Clicks `target` as a user's press, inside which `play()` unlocks its element. */
      press: (target: Element) => void;
    }

    /**
     * Stands in for WebKit's autoplay policy, which lets sound play only on an
     * element a user's press has unlocked: `play()` resolves on an element
     * called during a {@link AutoplayPolicy.press} or unlocked by one before,
     * and rejects with a `NotAllowedError` everywhere else. Unlocking is per
     * element, so a fresh `<video>` mounted after the press starts locked.
     * Also replaces `pause`, which jsdom does not implement.
     *
     * @returns The record of `play()` calls and the press.
     */
    function stubAutoplayPolicy(): AutoplayPolicy {
      const unlocked = new WeakSet<HTMLMediaElement>();
      const calls: PlayCall[] = [];
      let pressing = false;
      vi.spyOn(HTMLMediaElement.prototype, "play").mockImplementation(function (
        this: HTMLMediaElement,
      ) {
        if (pressing) {
          unlocked.add(this);
        }
        const accepted = unlocked.has(this);
        calls.push({ element: this, accepted });
        return accepted
          ? Promise.resolve()
          : Promise.reject(
              new DOMException(
                "play() needs a user gesture on this element",
                "NotAllowedError",
              ),
            );
      });
      vi.spyOn(HTMLMediaElement.prototype, "pause").mockImplementation(
        () => undefined,
      );
      return {
        calls,
        press: (target) => {
          pressing = true;
          try {
            fireEvent.click(target);
          } finally {
            pressing = false;
          }
        },
      };
    }

    /** Media state a test sets on the `<video>`; each becomes a writable own property. */
    interface MediaValues {
      /** The position, in seconds. */
      currentTime?: number;
      /** The length, in seconds. */
      duration?: number;
      /** Whether playback is paused. */
      paused?: boolean;
    }

    /**
     * Gives `video` writable own properties for `values`: jsdom plays nothing,
     * so the test says where playback is.
     *
     * @param video - The element under test.
     * @param values - The properties to set.
     */
    function setMedia(video: HTMLVideoElement, values: MediaValues): void {
      for (const [name, value] of Object.entries(values)) {
        Object.defineProperty(video, name, {
          value,
          writable: true,
          configurable: true,
        });
      }
    }

    /**
     * Waits until the page's `<video>` plays `src`, then returns it.
     *
     * @param src - The stream URL it should carry.
     * @returns The page's one `<video>`.
     */
    async function videoWithSrc(src: string): Promise<HTMLVideoElement> {
      await waitFor(() =>
        expect(document.querySelector("video")?.getAttribute("src")).toBe(src),
      );
      const video = document.querySelector("video");
      if (video === null) {
        throw new Error("expected a <video>");
      }
      return video;
    }

    /**
     * Mounts the app paired on {@link EPISODE_A_HASH} and loads the episode's
     * metadata once its next episode is offered; its autoplay is refused, as
     * nothing has unlocked the element yet.
     *
     * @param server - The stand-in server; {@link episodeServer} by default.
     * @returns Episode A's `<video>`.
     */
    async function openEpisodeA(
      server: typeof fetch = episodeServer,
    ): Promise<HTMLVideoElement> {
      renderPaired(EPISODE_A_HASH, server);
      const video = await videoWithSrc(STREAM_A.url);
      await screen.findByRole("link", { name: "Next episode" });
      setMedia(video, { currentTime: 0, duration: 1500, paused: true });
      fireEvent.loadedMetadata(video);
      // Lets the refused autoplay's rejection be handled.
      await flush();
      return video;
    }

    /**
     * Starts episode A the way a viewer does, by pressing the overlay's Play,
     * which unlocks its element, and mirrors the playback that follows.
     *
     * @param policy - The stubbed autoplay policy.
     * @param video - Episode A's `<video>`.
     */
    async function pressPlay(
      policy: AutoplayPolicy,
      video: HTMLVideoElement,
    ): Promise<void> {
      policy.press(screen.getByRole("button", { name: "Play" }));
      // The press unlocked A's element, or the hand-over has nothing to keep.
      expect(policy.calls.at(-1)).toEqual({ element: video, accepted: true });
      setMedia(video, { paused: false });
      fireEvent.play(video);
      await flush();
    }

    /**
     * Moves episode A into its Up next window, ten seconds from its end.
     *
     * @param video - Episode A's `<video>`.
     */
    function reachUpNext(video: HTMLVideoElement): void {
      setMedia(video, { currentTime: NEAR_END_SECONDS });
      fireEvent.timeUpdate(video);
      expect(screen.getByRole("region", { name: "Up next" })).not.toBeNull();
    }

    /**
     * Waits for episode B's `<video>`, then loads its metadata on a paused
     * element at 0 s, as a fresh source starts.
     *
     * @param policy - The stubbed autoplay policy.
     * @returns Episode B's `<video>` and the `play()` calls its load made.
     */
    async function loadEpisodeB(
      policy: AutoplayPolicy,
    ): Promise<{ video: HTMLVideoElement; plays: PlayCall[] }> {
      const video = await videoWithSrc(STREAM_B.url);
      setMedia(video, { currentTime: 0, duration: 1500, paused: true });
      const before = policy.calls.length;
      fireEvent.loadedMetadata(video);
      // Lets a refused play's rejection be handled.
      await flush();
      return { video, plays: policy.calls.slice(before) };
    }

    /**
     * The JSON bodies of the progress updates sent for one episode, in order.
     *
     * @param id - The episode's id.
     * @returns Each `PUT` body, parsed.
     */
    function progressBodies(id: string): unknown[] {
      return vi
        .mocked(fetch)
        .mock.calls.filter(
          ([input, init]) =>
            init?.method === "PUT" &&
            urlOf(input).endsWith(`/api/v1/progress/episode/${id}`),
        )
        .map(([, init]): unknown => JSON.parse(init?.body as string));
    }

    it("plays the next episode on the same, already unlocked video when Play now is pressed", async () => {
      // Asserts: whether episode B's play() was accepted; that the <video> is episode A's element.
      const policy = stubAutoplayPolicy();
      const first = await openEpisodeA();
      await pressPlay(policy, first);
      reachUpNext(first);

      policy.press(screen.getByRole("link", { name: "Play now" }));
      const { video, plays } = await loadEpisodeB(policy);

      expect(
        plays.map((call) => call.accepted),
        "episode B's autoplay on loadedmetadata",
      ).toEqual([true]);
      expect(video, "episode B's <video> is episode A's").toBe(first);
    });

    it("plays the next episode on the same, already unlocked video when the countdown runs out", async () => {
      // Asserts: whether episode B's play() was accepted; that the <video> is episode A's element.
      Object.defineProperty(document, "visibilityState", {
        value: "visible",
        configurable: true,
      });
      onTestFinished(() => {
        Reflect.deleteProperty(document, "visibilityState");
      });
      const policy = stubAutoplayPolicy();
      const first = await openEpisodeA();
      // The countdown and the progress sampler tick on intervals; faked from
      // before either starts. waitFor still sees the DOM change through its
      // MutationObserver.
      vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
      await pressPlay(policy, first);
      reachUpNext(first);

      act(() => {
        vi.advanceTimersByTime(NEXT_EPISODE_COUNTDOWN_SECONDS * 1000);
      });
      const { video, plays } = await loadEpisodeB(policy);

      expect(
        plays.map((call) => call.accepted),
        "episode B's autoplay on loadedmetadata",
      ).toEqual([true]);
      expect(video, "episode B's <video> is episode A's").toBe(first);
    });

    it("records the episode handed over as finished and resumes the next one where it was left", async () => {
      // Asserts: episode A's progress PUT bodies (one completed at its position); episode B's video currentTime after loadedmetadata.
      const policy = stubAutoplayPolicy();
      const first = await openEpisodeA();
      await pressPlay(policy, first);
      reachUpNext(first);

      policy.press(screen.getByRole("link", { name: "Play now" }));
      const { video } = await loadEpisodeB(policy);

      const anyWrittenAt: unknown = expect.any(String);
      expect(progressBodies("e-11")).toContainEqual({
        positionSeconds: NEAR_END_SECONDS,
        completed: true,
        writtenAt: anyWrittenAt,
      });
      expect(video.currentTime).toBe(600);
    });

    it("keeps the video the viewer started in the page, under the same parent, while the next episode loads and once it plays", async () => {
      // Asserts: episode A's <video>'s isConnected and parentElement while episode B shows Loading… and once B's metadata loads; that B's <video> is A's.
      const policy = stubAutoplayPolicy();
      const streamB = deferred<Response>();
      /** {@link episodeServer}, holding episode B's stream URL back until the test answers it. */
      const server: typeof fetch = (input, init) =>
        urlOf(input).endsWith("/api/v1/items/episode/e-12/stream-url")
          ? streamB.promise
          : episodeServer(input, init);
      const first = await openEpisodeA(server);
      const parent = first.parentElement;
      expect(parent, "the parent of episode A's <video>").not.toBeNull();
      await pressPlay(policy, first);
      reachUpNext(first);

      policy.press(screen.getByRole("link", { name: "Play now" }));
      expect(await screen.findByText("Loading…")).not.toBeNull();

      expect(first.isConnected, "A's <video> while B loads").toBe(true);
      expect(first.parentElement, "its parent while B loads").toBe(parent);

      await act(async () => {
        streamB.resolve(jsonResponse(200, STREAM_B));
      });
      const { video } = await loadEpisodeB(policy);

      expect(video, "episode B's <video> is episode A's").toBe(first);
      expect(first.isConnected, "A's <video> once B plays").toBe(true);
      expect(first.parentElement, "its parent once B plays").toBe(parent);
    });

    it("gives a fresh video to a play route opened again after leaving the player for a page", async () => {
      // Asserts: the number of <video> elements on home (zero); that the video on the play route opened again is not the first one.
      renderPaired(PLAY_HASH);
      const first = await videoWithSrc(STREAM.url);

      navigate("#/");
      await screen.findByRole("heading", { level: 1, name: "Home" });
      expect(document.querySelectorAll("video").length).toBe(0);
      navigate(PLAY_HASH);
      const again = await videoWithSrc(STREAM.url);

      expect(
        again === first,
        "the play route reuses the left player's <video>",
      ).toBe(false);
    });

    it("leaves the left video without its stream URL once the route moves to home", async () => {
      // Asserts: the left <video>'s src attribute on home; each load() call's element and src at the call.
      renderPaired(PLAY_HASH);
      const left = await videoWithSrc(STREAM.url);

      navigate("#/");
      await screen.findByRole("heading", { level: 1, name: "Home" });

      expect(left.hasAttribute("src"), "the left video's src attribute").toBe(
        false,
      );
      expect(loads.calls).toEqual([{ element: left, src: null }]);
    });

    it("leaves the playing video without its stream URL when the server's 401 mid-session brings the pairing screen up", async () => {
      // Asserts: the Device name textbox; the left <video>'s src attribute; each load() call's element and src at the call.
      let refusing = false;
      /** {@link libraryServer} until the test refuses, then the server's own 401 to everything. */
      const server: typeof fetch = async (input, init) =>
        refusing
          ? jsonResponse(401, { code: "unauthorized", message: "bad token" })
          : libraryServer(input, init);
      // The first load plays (#53), and jsdom does not implement play().
      vi.spyOn(HTMLMediaElement.prototype, "play").mockResolvedValue();
      renderPaired(PLAY_HASH, server);
      const playing = await videoWithSrc(STREAM.url);
      setMedia(playing, { currentTime: 30, duration: 5460.5, paused: false });
      fireEvent.loadedMetadata(playing);
      fireEvent.play(playing);
      await flush();
      expect(loads.calls, "load() calls while playing").toEqual([]);

      // The progress the pause records is the request the server refuses.
      refusing = true;
      setMedia(playing, { paused: true });
      fireEvent.pause(playing);

      expect(
        await screen.findByRole("textbox", { name: "Device name" }),
      ).not.toBeNull();
      expect(
        playing.hasAttribute("src"),
        "the left video's src attribute",
      ).toBe(false);
      expect(loads.calls).toEqual([{ element: playing, src: null }]);
    });
  });

  describe("resuming playback (#1309)", () => {
    /** {@link libraryServer} whose movie `42` carries saved, unfinished progress. */
    const resumeServer: typeof fetch = async (input, init) => {
      if (urlOf(input).endsWith("/api/v1/movies/42")) {
        return jsonResponse(200, {
          ...MOVIE_42,
          progress: {
            itemType: "movie",
            itemId: "42",
            positionSeconds: 1830.25,
            durationSeconds: 5460.5,
            completed: false,
            updatedAt: "2026-08-14T20:15:00Z",
          },
        } satisfies Movie);
      }
      return libraryServer(input, init);
    };

    /**
     * Waits for the player to load movie `42`, then fires `loadedmetadata`
     * on a video sitting at 0 s.
     *
     * @param container - The element `render` mounted into.
     * @returns The video's `currentTime` after the player's seek.
     */
    async function positionAfterLoad(container: HTMLElement): Promise<number> {
      await waitFor(() =>
        expect(container.querySelector("video")?.getAttribute("src")).toBe(
          STREAM_42.url,
        ),
      );
      const video = container.querySelector("video");
      if (video === null) {
        throw new Error("expected a <video>");
      }
      Object.defineProperty(video, "currentTime", {
        value: 0,
        writable: true,
        configurable: true,
      });
      // The first load plays (#53), and jsdom does not implement play().
      vi.spyOn(HTMLMediaElement.prototype, "play").mockResolvedValue();
      fireEvent.loadedMetadata(video);
      return video.currentTime;
    }

    it("resumes an unfinished movie at its saved position on a plain play link", async () => {
      // Asserts: the video's currentTime after loadedmetadata.
      const { container } = renderPaired("#/play/movie/42", resumeServer);

      expect(await positionAfterLoad(container)).toBe(1830.25);
    });

    it("starts from the beginning on a play link with start=begin despite saved progress", async () => {
      // Asserts: the video's currentTime after loadedmetadata.
      const { container } = renderPaired(
        "#/play/movie/42?start=begin",
        resumeServer,
      );

      expect(await positionAfterLoad(container)).toBe(0);
    });
  });

  describe("a proxy's 401 (#1331, #1330)", () => {
    /** A server behind a proxy that refuses every request with its own 401 page, carrying no contract code. */
    const proxyRefusal: typeof fetch = async () =>
      new Response("<html><body>401 Unauthorized</body></html>", {
        status: 401,
        headers: { "Content-Type": "text/html" },
      });

    it("keeps home and the token and offers Try again on the library", async () => {
      // Asserts: level-1 heading Home; alert text; Try again button; no Device name textbox; stored token.
      renderPaired("#/", proxyRefusal);

      const alert = await screen.findByRole("alert");
      expect(alert.textContent).toContain("The library could not be loaded.");
      expect(screen.getByRole("button", { name: "Try again" })).not.toBeNull();
      expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
        "Home",
      );
      expect(screen.queryByRole("textbox", { name: "Device name" })).toBeNull();
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(SEEDED_TOKEN);
    });

    it("keeps the player and the token and shows the ordinary failure", async () => {
      // Asserts: alert text; stored token.
      renderPaired(PLAY_HASH, proxyRefusal);

      expect((await screen.findByRole("alert")).textContent).toBe(
        "Couldn't load this title. Try again later.",
      );
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(SEEDED_TOKEN);
    });
  });

  describe("the Home Assistant identity under Ingress (#1583)", () => {
    /** The ways a probe can fail to vouch for the request's identity, each answered in place of a 200. */
    const PROBE_FAILURES = [
      {
        label: "a network failure",
        answer: (): Promise<Response> =>
          Promise.reject(new TypeError("Failed to fetch")),
      },
      {
        label: "a 500",
        answer: (): Promise<Response> =>
          Promise.resolve(
            jsonResponse(500, { code: "internal", message: "boom" }),
          ),
      },
      {
        label: "a proxy's HTML 401",
        answer: (): Promise<Response> =>
          Promise.resolve(
            new Response("<html><body>401 Unauthorized</body></html>", {
              status: 401,
              headers: { "Content-Type": "text/html" },
            }),
          ),
      },
      {
        label: "an HTML 200",
        answer: (): Promise<Response> =>
          Promise.resolve(
            new Response("<html><body>Welcome</body></html>", {
              status: 200,
              headers: { "Content-Type": "text/html" },
            }),
          ),
      },
    ];

    /** The level-2 heading of the card shown when a probe got no usable answer (#1588). */
    const UNREACHABLE_HEADING = "Could not reach the server";

    /**
     * The unreachable card's heading, if the card is showing.
     *
     * @returns The level-2 heading, or null.
     */
    function unreachableHeading(): HTMLElement | null {
      return screen.queryByRole("heading", {
        level: 2,
        name: UNREACHABLE_HEADING,
      });
    }

    /**
     * Waits for the unreachable card to show.
     *
     * @returns Its level-2 heading; rejects, failing the test, if none appears.
     */
    function findUnreachableHeading(): Promise<HTMLElement> {
      return screen.findByRole("heading", {
        level: 2,
        name: UNREACHABLE_HEADING,
      });
    }

    /**
     * The failure a first probe meets in the tests of Try again: a 502 while
     * the add-on restarts.
     *
     * @returns A proxy's HTML 502.
     */
    function badGateway(): Promise<Response> {
      return Promise.resolve(
        new Response("<html><body>502 Bad Gateway</body></html>", {
          status: 502,
          headers: { "Content-Type": "text/html" },
        }),
      );
    }

    /**
     * A {@link probeServer} whose first probe meets {@link badGateway} and
     * every later one is answered by `retryAnswer`.
     *
     * @param retryAnswer - Settles the probes after the first.
     * @returns The stand-in server.
     */
    function retryServer(retryAnswer: () => Promise<Response>): typeof fetch {
      let failed = false;
      return probeServer(() => {
        if (failed) {
          return retryAnswer();
        }
        failed = true;
        return badGateway();
      });
    }

    /** Waits for the unreachable card, then clicks its Try again. */
    async function clickTryAgain(): Promise<void> {
      await findUnreachableHeading();
      fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    }

    /**
     * {@link fakeServer} under the Ingress prefix that refuses the probe with
     * the server's own 401 and pairs like {@link pairingServer}: its pairing
     * requests are handed on with the prefix stripped, since
     * {@link pairingServer} matches root paths exactly.
     */
    const ingressPairingServer: typeof fetch = async (input, init) => {
      if (isProbe(input, init)) {
        return serverRefusal();
      }
      const url = urlOf(input);
      if (url.startsWith(`${INGRESS_PREFIX}/api/v1/pairing`)) {
        return pairingServer(url.slice(INGRESS_PREFIX.length), init);
      }
      return fakeServer(input, init);
    };

    it("opens the routes with no pairing and keeps no token when the probe is answered 200", async () => {
      // Asserts: empty library text; level-1 heading Home; one nav named Primary; no Device name textbox; the probe was fetched; no Authorization on any call; setItem calls and stored value under DEVICE_TOKEN_KEY.
      const setItem = vi.spyOn(Storage.prototype, "setItem");
      const { fetchMock } = renderUnderIngress(fakeServer);

      expect(
        (await screen.findByText("Your library is empty.")).textContent,
      ).toBe("Your library is empty.");
      expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
        "Home",
      );
      expect(
        screen.getAllByRole("navigation", { name: "Primary" }).length,
      ).toBe(1);
      expect(screen.queryByRole("textbox", { name: "Device name" })).toBeNull();
      expect(fetchMock.mock.calls.map(([input]) => urlOf(input))).toContain(
        PROBE_URL,
      );
      for (const [, init] of fetchMock.mock.calls) {
        expect(new Headers(init?.headers).has("Authorization")).toBe(false);
      }
      expect(tokenWrites(setItem)).toEqual([]);
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
    });

    it("still ends on the home page under StrictMode when the probe is answered 200, the first probe aborted", async () => {
      // Asserts: level-1 heading Home; empty library text; no Device name textbox; the first two calls are probes, the first one's signal aborted and the second's not.
      const { fetchMock } = renderUnderIngress(fakeServer, {
        ui: (
          <StrictMode>
            <App />
          </StrictMode>
        ),
      });

      expect(
        await screen.findByRole("heading", { level: 1, name: "Home" }),
      ).not.toBeNull();
      expect(
        (await screen.findByText("Your library is empty.")).textContent,
      ).toBe("Your library is empty.");
      expect(screen.queryByRole("textbox", { name: "Device name" })).toBeNull();
      // StrictMode runs the effect twice: the first run's probe is aborted
      // by its cleanup and only the second one's answer counts.
      const [firstInput, firstInit] = nth(fetchMock.mock.calls, 0);
      const [secondInput, secondInit] = nth(fetchMock.mock.calls, 1);
      expect([urlOf(firstInput), urlOf(secondInput)]).toEqual([
        PROBE_URL,
        PROBE_URL,
      ]);
      expect(firstInit?.signal?.aborted).toBe(true);
      expect(secondInit?.signal?.aborted).toBe(false);
    });

    it("shows the routes at once with a token left by an earlier version, forgets it once the probe is answered 200, and sends none afterwards", async () => {
      // Asserts: one nav named Primary right after mounting; stored value under DEVICE_TOKEN_KEY; video src after a hashchange; Authorization of the movie and stream URL requests.
      const { container, fetchMock } = renderUnderIngress(fakeServer, {
        token: SEEDED_TOKEN,
      });
      expect(
        screen.getAllByRole("navigation", { name: "Primary" }).length,
      ).toBe(1);

      await waitFor(() =>
        expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull(),
      );
      navigate(PLAY_HASH);

      await waitFor(() =>
        expect(container.querySelector("video")?.getAttribute("src")).toBe(
          INGRESS_PREFIX + STREAM.url,
        ),
      );
      const playRequests = fetchMock.mock.calls.filter(([input]) =>
        [
          `${INGRESS_PREFIX}/api/v1/movies/1`,
          `${INGRESS_PREFIX}/api/v1/items/movie/1/stream-url`,
        ].includes(urlOf(input)),
      );
      expect(playRequests.length).toBeGreaterThanOrEqual(2);
      for (const [, init] of playRequests) {
        expect(new Headers(init?.headers).get("Authorization")).toBeNull();
      }
      // The library loaded with the token before the answer, so the one
      // token-less continue-watching request is the probe: sent once only.
      expect(probeCount(fetchMock)).toBe(1);
    });

    it("shows the pairing screen when the server refuses the probe with its own 401, having sent nothing else", async () => {
      // Asserts: Device name textbox; no nav named Primary; fetch call count; the call's URL and missing Authorization.
      const { fetchMock } = renderUnderIngress(probeServer(serverRefusal));

      expect(
        await screen.findByRole("textbox", { name: "Device name" }),
      ).not.toBeNull();
      await flush();

      expect(
        screen.queryAllByRole("navigation", { name: "Primary" }).length,
      ).toBe(0);
      expect(fetchMock).toHaveBeenCalledTimes(1);
      const [input, init] = nth(fetchMock.mock.calls, 0);
      expect(urlOf(input)).toBe(PROBE_URL);
      expect(new Headers(init?.headers).has("Authorization")).toBe(false);
    });

    it("stores the token an approved pairing issues after a refused probe and then plays the route", async () => {
      // Asserts: the one call before pairing is the probe; user code while waiting; stored token; video src; Authorization of the movie request.
      // Only the timer pollForToken sleeps on is faked; the clock stays real so the attempt's expiry is ahead of it.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { container, fetchMock } = renderUnderIngress(
        ingressPairingServer,
        { hash: PLAY_HASH },
      );
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(fetchMock).toHaveBeenCalledTimes(1);
      expect(isProbe(...nth(fetchMock.mock.calls, 0))).toBe(true);

      fireEvent.click(screen.getByRole("button", { name: "Pair this device" }));
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(screen.getByText(USER_CODE).textContent).toBe(USER_CODE);

      await act(async () => {
        await vi.advanceTimersByTimeAsync(1000);
      });
      vi.useRealTimers();

      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(ISSUED_TOKEN);
      await waitFor(() =>
        expect(container.querySelector("video")?.getAttribute("src")).toBe(
          INGRESS_PREFIX + STREAM.url,
        ),
      );
      expect(
        fetchMock.mock.calls.map(([input, init]) => [
          urlOf(input),
          new Headers(init?.headers).get("Authorization"),
        ]),
      ).toContainEqual([
        `${INGRESS_PREFIX}/api/v1/movies/1`,
        `Bearer ${ISSUED_TOKEN}`,
      ]);
      // Pairing does not ask again.
      expect(probeCount(fetchMock)).toBe(1);
    });

    it("shows the pairing screen without a reload when the server refuses a later request with its own 401, and asks nothing more", async () => {
      // Asserts: Device name textbox; video count; stored value under DEVICE_TOKEN_KEY; setItem calls under it; token-less continue-watching count and fetch call count, unchanged after the pairing screen.
      const setItem = vi.spyOn(Storage.prototype, "setItem");
      const { container, fetchMock } = renderUnderIngress(
        async (input, init) =>
          urlOf(input) === `${INGRESS_PREFIX}/api/v1/movies/1`
            ? serverRefusal()
            : fakeServer(input, init),
      );
      await screen.findByText("Your library is empty.");
      const probesBefore = probeCount(fetchMock);

      navigate(PLAY_HASH);

      expect(
        await screen.findByRole("textbox", { name: "Device name" }),
      ).not.toBeNull();
      const callsAtPairing = fetchMock.mock.calls.length;
      await flush();
      expect(container.querySelectorAll("video").length).toBe(0);
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
      expect(tokenWrites(setItem)).toEqual([]);
      // No second probe, and nothing else either, once the pairing screen shows.
      expect(probeCount(fetchMock)).toBe(probesBefore);
      expect(fetchMock.mock.calls.length).toBe(callsAtPairing);
    });

    it("waits on the auth card, showing neither pairing nor the routes, while the probe is pending", () => {
      // Asserts: status text; level-1 heading text; no Device name textbox; no nav named Primary; fetched URLs.
      const { fetchMock } = renderUnderIngress(
        probeServer(() => new Promise<Response>(() => undefined)),
      );

      expect(screen.getByRole("status").textContent).toBe("Loading…");
      expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
        "Media Player",
      );
      expect(screen.queryByRole("textbox", { name: "Device name" })).toBeNull();
      expect(
        screen.queryAllByRole("navigation", { name: "Primary" }).length,
      ).toBe(0);
      expect(fetchMock.mock.calls.map(([input]) => urlOf(input))).toEqual([
        PROBE_URL,
      ]);
    });

    it("shows the admin pairing screen while the probe, sent there too, is pending", () => {
      // Asserts: field labelled Admin token; fetched URLs.
      const { fetchMock } = renderUnderIngress(
        probeServer(() => new Promise<Response>(() => undefined)),
        { hash: ADMIN_PAIRING_HASH },
      );

      expect(screen.getByLabelText("Admin token")).not.toBeNull();
      expect(fetchMock.mock.calls.map(([input]) => urlOf(input))).toEqual([
        PROBE_URL,
      ]);
    });

    it("shows the Add to Home Screen banner with a token while the probe is pending, and drops it once the probe is answered 200", async () => {
      // Asserts: the banner while pending; its absence and the stored value under DEVICE_TOKEN_KEY after the 200.
      const { server, release } = heldProbeServer();
      renderUnderIngress(server, {
        token: SEEDED_TOKEN,
        ui: <App suggestHomeScreen />,
      });
      expect(
        screen.queryByRole("complementary", { name: "Add to Home Screen" }),
      ).not.toBeNull();

      await release();

      await waitFor(() =>
        expect(
          screen.queryByRole("complementary", { name: "Add to Home Screen" }),
        ).toBeNull(),
      );
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
    });

    it("changes nothing and logs nothing when the probe answers 200 after the app has unmounted", async () => {
      // Asserts: stored value under DEVICE_TOKEN_KEY (unchanged); setItem calls under it; console.error calls.
      const { server, release } = heldProbeServer();
      const { unmount } = renderUnderIngress(server, { token: SEEDED_TOKEN });
      const setItem = vi.spyOn(Storage.prototype, "setItem");
      const consoleError = vi
        .spyOn(console, "error")
        .mockImplementation(() => undefined);

      unmount();
      await release();
      await flush();

      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(SEEDED_TOKEN);
      expect(tokenWrites(setItem)).toEqual([]);
      expect(consoleError).not.toHaveBeenCalled();
    });

    it("lets the identity in when the probe answers 200 after the server's own 401 already refused the stored token", async () => {
      // Asserts: Device name textbox and stored value after the 401; then empty library text, one nav named Primary, no Device name textbox, setItem calls and stored value under DEVICE_TOKEN_KEY.
      const { server, release } = heldProbeServer(async (input, init) =>
        new Headers(init?.headers).has("Authorization")
          ? serverRefusal()
          : fakeServer(input, init),
      );
      renderUnderIngress(server, { token: SEEDED_TOKEN });
      const setItem = vi.spyOn(Storage.prototype, "setItem");
      expect(
        await screen.findByRole("textbox", { name: "Device name" }),
      ).not.toBeNull();
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();

      await release();

      expect(
        (await screen.findByText("Your library is empty.")).textContent,
      ).toBe("Your library is empty.");
      expect(
        screen.getAllByRole("navigation", { name: "Primary" }).length,
      ).toBe(1);
      expect(screen.queryByRole("textbox", { name: "Device name" })).toBeNull();
      expect(tokenWrites(setItem)).toEqual([]);
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
    });

    it.each(PROBE_FAILURES)(
      "keeps the pairing screen when the probe meets $label after the server's own 401 already refused the stored token",
      async ({ answer }) => {
        // Asserts: Device name textbox and stored value under DEVICE_TOKEN_KEY after the 401; then, after the probe's failure, the same textbox, no card heading, probe count and stored value.
        const { server, release } = heldProbeServer(async (input, init) =>
          isProbe(input, init) ? answer() : serverRefusal(),
        );
        const { fetchMock } = renderUnderIngress(server, {
          token: SEEDED_TOKEN,
        });
        const deviceName = await screen.findByRole("textbox", {
          name: "Device name",
        });
        expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();

        await release();
        await flush();

        // The same element, so a name being typed survives.
        expect(screen.queryByRole("textbox", { name: "Device name" })).toBe(
          deviceName,
        );
        expect(unreachableHeading()).toBeNull();
        expect(probeCount(fetchMock)).toBe(1);
        expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
      },
    );

    it.each(PROBE_FAILURES)(
      "keeps waiting under StrictMode when the probe it abandoned meets $label while the second is pending",
      async ({ answer }) => {
        // Asserts: probe count; after the abandoned probe's failure, status text, no card heading, no Device name textbox.
        // The second probe reaches the fallback first, as the first is held.
        let secondSent = false;
        const { server, release } = heldProbeServer(
          probeServer(() => {
            if (secondSent) {
              return answer();
            }
            secondSent = true;
            return new Promise<Response>(() => undefined);
          }),
        );
        const { fetchMock } = renderUnderIngress(server, {
          ui: (
            <StrictMode>
              <App />
            </StrictMode>
          ),
        });
        expect(probeCount(fetchMock)).toBe(2);

        await release();
        await flush();

        expect(screen.getByRole("status").textContent).toBe("Loading…");
        expect(unreachableHeading()).toBeNull();
        expect(
          screen.queryByRole("textbox", { name: "Device name" }),
        ).toBeNull();
      },
    );

    it.each(PROBE_FAILURES)(
      "offers a retry, not pairing, when the probe meets $label and no token is held",
      async ({ answer }) => {
        // Asserts: card heading; Try again button; level-1 heading text; no Device name textbox; no nav named Primary; the one fetch call is the probe; stored value and setItem calls under DEVICE_TOKEN_KEY.
        const setItem = vi.spyOn(Storage.prototype, "setItem");
        const { fetchMock } = renderUnderIngress(probeServer(answer));

        expect(await findUnreachableHeading()).not.toBeNull();
        await flush();

        expect(
          screen.getByRole("button", { name: "Try again" }),
        ).not.toBeNull();
        expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
          "Media Player",
        );
        expect(
          screen.queryByRole("textbox", { name: "Device name" }),
        ).toBeNull();
        expect(
          screen.queryAllByRole("navigation", { name: "Primary" }).length,
        ).toBe(0);
        expect(fetchMock).toHaveBeenCalledTimes(1);
        expect(isProbe(...nth(fetchMock.mock.calls, 0))).toBe(true);
        expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
        expect(tokenWrites(setItem)).toEqual([]);
      },
    );

    it("shows Loading… and sends exactly one more probe on Try again", async () => {
      // Asserts: status text; no card heading; probe count and fetch call count while the retry is pending.
      const { fetchMock } = renderUnderIngress(
        retryServer(() => new Promise<Response>(() => undefined)),
      );

      await clickTryAgain();
      await flush();

      expect(screen.getByRole("status").textContent).toBe("Loading…");
      expect(unreachableHeading()).toBeNull();
      expect(probeCount(fetchMock)).toBe(2);
      expect(fetchMock).toHaveBeenCalledTimes(2);
    });

    it("opens the library when the retry is answered 200", async () => {
      // Asserts: empty library text; one nav named Primary; no card heading; stored value under DEVICE_TOKEN_KEY.
      renderUnderIngress(
        retryServer(() =>
          Promise.resolve(jsonResponse(200, { items: [], total: 0 })),
        ),
      );

      await clickTryAgain();

      expect(
        (await screen.findByText("Your library is empty.")).textContent,
      ).toBe("Your library is empty.");
      expect(
        screen.getAllByRole("navigation", { name: "Primary" }).length,
      ).toBe(1);
      expect(unreachableHeading()).toBeNull();
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
    });

    it("shows the pairing screen when the server refuses the retry with its own 401", async () => {
      // Asserts: Device name textbox; no card heading.
      renderUnderIngress(retryServer(serverRefusal));

      await clickTryAgain();

      expect(
        await screen.findByRole("textbox", { name: "Device name" }),
      ).not.toBeNull();
      expect(unreachableHeading()).toBeNull();
    });

    it.each(PROBE_FAILURES)(
      "offers the retry again when it meets $label",
      async ({ answer }) => {
        // Asserts: Loading… while the retry is out; then card heading, no Device name textbox, probe count; probe count after one more Try again.
        const retried = deferred<void>();
        const { fetchMock } = renderUnderIngress(
          retryServer(() => retried.promise.then(answer)),
        );
        await clickTryAgain();
        expect(screen.getByRole("status").textContent).toBe("Loading…");

        await act(async () => retried.resolve());

        expect(await findUnreachableHeading()).not.toBeNull();
        expect(
          screen.queryByRole("textbox", { name: "Device name" }),
        ).toBeNull();
        expect(probeCount(fetchMock)).toBe(2);

        await clickTryAgain();
        await flush();

        expect(probeCount(fetchMock)).toBe(3);
      },
    );

    it("keeps the admin pairing screen after a failed probe, and offers the retry only away from it", async () => {
      // Asserts: field labelled Admin token and no card heading; after a hashchange to home, the card heading and the probe count.
      const { fetchMock } = renderUnderIngress(probeServer(badGateway), {
        hash: ADMIN_PAIRING_HASH,
      });
      await flush();

      expect(screen.getByLabelText("Admin token")).not.toBeNull();
      expect(unreachableHeading()).toBeNull();

      navigate("#/");

      expect(await findUnreachableHeading()).not.toBeNull();
      expect(probeCount(fetchMock)).toBe(1);
    });

    it.each(PROBE_FAILURES)(
      "changes nothing and logs nothing when the probe meets $label after the app has unmounted",
      async ({ answer }) => {
        // Asserts: document text; fetch call count; stored value under DEVICE_TOKEN_KEY; console.error calls.
        const { server, release } = heldProbeServer(probeServer(answer));
        const { fetchMock, unmount } = renderUnderIngress(server);
        const consoleError = vi
          .spyOn(console, "error")
          .mockImplementation(() => undefined);

        unmount();
        await release();
        await flush();

        expect(document.body.textContent).toBe("");
        expect(fetchMock).toHaveBeenCalledTimes(1);
        expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
        expect(consoleError).not.toHaveBeenCalled();
      },
    );

    it("abandons the retry's probe when the app unmounts", async () => {
      // Asserts: the second probe's signal before and after the unmount.
      const { fetchMock, unmount } = renderUnderIngress(
        retryServer(() => new Promise<Response>(() => undefined)),
      );
      await clickTryAgain();
      const [, init] = nth(fetchMock.mock.calls, 1);
      expect(init?.signal?.aborted).toBe(false);

      unmount();

      expect(init?.signal?.aborted).toBe(true);
    });

    it.each(PROBE_FAILURES)(
      "keeps the app and the token when the probe meets $label",
      async ({ answer }) => {
        // Asserts: a token-less probe was sent; level-1 heading Home; one nav named Primary; no Device name textbox; no card heading; stored value under DEVICE_TOKEN_KEY.
        const { fetchMock } = renderUnderIngress(probeServer(answer), {
          token: SEEDED_TOKEN,
        });

        await waitFor(() =>
          expect(
            fetchMock.mock.calls.some(([input, init]) => isProbe(input, init)),
          ).toBe(true),
        );
        await flush();

        expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
          "Home",
        );
        expect(
          screen.getAllByRole("navigation", { name: "Primary" }).length,
        ).toBe(1);
        expect(
          screen.queryByRole("textbox", { name: "Device name" }),
        ).toBeNull();
        expect(unreachableHeading()).toBeNull();
        expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(SEEDED_TOKEN);
      },
    );

    it("shows no Add to Home Screen banner in the identity state", async () => {
      // Asserts: absence of the complementary landmark named Add to Home Screen.
      renderUnderIngress(fakeServer, { ui: <App suggestHomeScreen /> });

      await screen.findByText("Your library is empty.");

      expect(
        screen.queryByRole("complementary", { name: "Add to Home Screen" }),
      ).toBeNull();
    });
  });

  describe("the approval page (#5)", () => {
    /** The user code a household member types on the approval page. */
    const TYPED_USER_CODE = "KRPD-9F4T";

    /** The name the stubbed server's `previewPairing` reports for the waiting device. */
    const WAITING_DEVICE = "Bedroom TV";

    /** The hash of the approval page. */
    const APPROVE_HASH = "#/approve";

    /**
     * {@link fakeServer} that also answers the approval page's two calls under
     * the Ingress prefix: `previewPairing` with {@link WAITING_DEVICE}, and
     * `approvePairing` with that device's record.
     */
    const approvalServer: typeof fetch = async (input, init) => {
      const url = urlOf(input);
      if (url === `${INGRESS_PREFIX}/api/v1/admin/pairing/preview`) {
        return jsonResponse(200, {
          deviceName: WAITING_DEVICE,
          expiresAt: new Date(Date.now() + 600_000).toISOString(),
        });
      }
      if (url === `${INGRESS_PREFIX}/api/v1/admin/pairing/approve`) {
        return jsonResponse(200, {
          id: "device-approved-1",
          name: WAITING_DEVICE,
          pairedAt: null,
        });
      }
      return fakeServer(input, init);
    };

    /**
     * The `fetch` calls a mock saw to one URL, as the URL, the request's
     * `Authorization` header and its JSON-decoded body.
     *
     * @param fetchMock - The mock the app was given.
     * @param url - The URL to keep.
     * @returns One entry per call to `url`.
     */
    function callsTo(
      fetchMock: ReturnType<typeof vi.fn<typeof fetch>>,
      url: string,
    ): { authorization: string | null; body: unknown }[] {
      return fetchMock.mock.calls
        .filter(([input]) => urlOf(input) === url)
        .map(([, init]) => ({
          authorization: new Headers(init?.headers).get("Authorization"),
          body:
            typeof init?.body === "string"
              ? (JSON.parse(init.body) as unknown)
              : undefined,
        }));
    }

    it.each([
      { label: "an unpaired browser", seeded: null },
      { label: "a paired browser", seeded: SEEDED_TOKEN },
    ])(
      "shows the approval page on #/approve for $label, outside the pairing gate and without the top bar",
      ({ seeded }) => {
        // Asserts: region named Approve a device; User code textbox; absence of Pair this device; Primary nav count; video count; fetch call count.
        const fetchMock = vi.fn<typeof fetch>(fakeServer);
        vi.stubGlobal("fetch", fetchMock);
        if (seeded !== null) {
          localStorage.setItem(DEVICE_TOKEN_KEY, seeded);
        }
        window.location.hash = APPROVE_HASH;

        const { container } = render(<App />);

        expect(
          screen.getByRole("region", { name: "Approve a device" }),
        ).not.toBeNull();
        expect(
          screen.getByRole("textbox", { name: "User code" }),
        ).not.toBeNull();
        expect(
          screen.queryByRole("button", { name: "Pair this device" }),
        ).toBeNull();
        expect(
          screen.queryAllByRole("navigation", { name: "Primary" }).length,
        ).toBe(0);
        expect(container.querySelectorAll("video").length).toBe(0);
        expect(fetchMock).not.toHaveBeenCalled();
      },
    );

    it("approves a code through the Home Assistant identity under Ingress, sending no token", async () => {
      // Asserts: Primary nav count; the preview and approve requests' URL, Authorization and body; the Pair question; the approved text.
      const { fetchMock } = renderUnderIngress(approvalServer, {
        hash: APPROVE_HASH,
      });

      fireEvent.change(screen.getByRole("textbox", { name: "User code" }), {
        target: { value: ` ${TYPED_USER_CODE} ` },
      });
      fireEvent.click(screen.getByRole("button", { name: "Continue" }));

      expect(
        await screen.findByText(byWholeText(`Pair ${WAITING_DEVICE}?`)),
      ).not.toBeNull();
      expect(
        screen.queryAllByRole("navigation", { name: "Primary" }).length,
      ).toBe(0);

      fireEvent.click(screen.getByRole("button", { name: "Approve" }));

      expect(
        await screen.findByText(/The device will connect in a few seconds\./),
      ).not.toBeNull();
      expect(
        callsTo(fetchMock, `${INGRESS_PREFIX}/api/v1/admin/pairing/preview`),
      ).toEqual([{ authorization: null, body: { userCode: TYPED_USER_CODE } }]);
      expect(
        callsTo(fetchMock, `${INGRESS_PREFIX}/api/v1/admin/pairing/approve`),
      ).toEqual([{ authorization: null, body: { userCode: TYPED_USER_CODE } }]);
    });

    it("links Approve a device from the top bar when the Home Assistant identity let the app in", async () => {
      // Asserts: the number of links named Approve a device and its href, once the library has loaded.
      renderUnderIngress(fakeServer);

      await screen.findByText("Your library is empty.");

      const links = screen.getAllByRole("link", { name: "Approve a device" });
      expect(links.length).toBe(1);
      expect(links[0]?.getAttribute("href")).toBe(APPROVE_HASH);
    });

    it("offers no Approve a device link in the top bar of a browser paired with a token", async () => {
      // Asserts: the number of links named Approve a device, once the library has loaded.
      vi.stubGlobal("fetch", vi.fn<typeof fetch>(fakeServer));
      localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);

      render(<App />);
      await screen.findByText("Your library is empty.");

      expect(
        screen.queryAllByRole("link", { name: "Approve a device" }).length,
      ).toBe(0);
    });

    it("links Approve a device only once the probe has answered for the identity, not while a token lets the app in", async () => {
      // Asserts: the number of links named Approve a device while the probe is pending (token access) and after it is answered 200.
      const { server, release } = heldProbeServer();
      renderUnderIngress(server, { token: SEEDED_TOKEN });
      expect(
        screen.getAllByRole("navigation", { name: "Primary" }).length,
      ).toBe(1);
      expect(
        screen.queryAllByRole("link", { name: "Approve a device" }).length,
      ).toBe(0);

      await release();

      await waitFor(() =>
        expect(
          screen.queryAllByRole("link", { name: "Approve a device" }).length,
        ).toBe(1),
      );
    });
  });

  describe("the rescan screen (#11)", () => {
    /** The hash of the rescan screen. */
    const ADMIN_SCAN_HASH = "#/admin/scan";

    /** The scan the stubbed server reports as just started. */
    const SCAN_STARTED: components["schemas"]["ScanStatus"] = {
      state: "running",
      startedAt: "2026-12-13T19:00:00Z",
      finishedAt: null,
      filesSeen: 0,
      filesAdded: 0,
      filesUpdated: 0,
      filesRemoved: 0,
      unmatchedCount: 0,
      error: null,
    };

    /** The scan the stubbed server reports as finished, having added one movie. */
    const SCAN_COMPLETED: components["schemas"]["ScanStatus"] = {
      ...SCAN_STARTED,
      state: "completed",
      finishedAt: "2026-12-13T19:00:05Z",
      filesSeen: 1,
      filesAdded: 1,
      report: {
        libraries: [
          {
            libraryId: "lib-1",
            name: "Movies",
            type: "movie",
            filesSeen: 1,
            filesAdded: 1,
            filesUpdated: 0,
            filesRemoved: 0,
          },
        ],
        unmatched: [],
        truncated: false,
      },
    };

    /**
     * A stand-in server whose library is empty until a scan completes, and
     * holds {@link CATALOG_MOVIES}' `Heat` afterwards: `startScan` answers
     * 202, and `getScanStatus` answers the scan completed and adds the movie.
     *
     * @returns The server.
     */
    function scanningServer(): typeof fetch {
      let scanned = false;
      return async (input, init) => {
        const url = urlOf(input);
        if (url === "/api/v1/admin/scan" && init?.method === "POST") {
          return jsonResponse(202, SCAN_STARTED);
        }
        if (url === "/api/v1/admin/scan/status") {
          scanned = true;
          return jsonResponse(200, SCAN_COMPLETED);
        }
        if (url === "/api/v1/movies" && scanned) {
          const added = CATALOG_MOVIES.filter(
            (movie) => movie.title === "Heat",
          );
          return jsonResponse(200, { items: added, total: added.length });
        }
        return fakeServer(input, init);
      };
    }

    /**
     * The `Authorization` header of each `fetch` call to `url`.
     *
     * @param fetchMock - The mock the app was given.
     * @param url - The URL to keep.
     * @returns One header value, or null, per call to `url`.
     */
    function authorizationsTo(
      fetchMock: ReturnType<typeof vi.fn<typeof fetch>>,
      url: string,
    ): (string | null)[] {
      return fetchMock.mock.calls
        .filter(([input]) => urlOf(input) === url)
        .map(([, init]) => new Headers(init?.headers).get("Authorization"));
    }

    it.each([
      { label: "an unpaired browser", seeded: null },
      { label: "a paired browser", seeded: SEEDED_TOKEN },
    ])(
      "shows the rescan screen on #/admin/scan for $label, outside the pairing gate and without the top bar",
      ({ seeded }) => {
        // Asserts: region named Rescan library; Admin token field; absence of Pair this device; Primary nav count; video count; fetch call count.
        const fetchMock = vi.fn<typeof fetch>(fakeServer);
        vi.stubGlobal("fetch", fetchMock);
        if (seeded !== null) {
          localStorage.setItem(DEVICE_TOKEN_KEY, seeded);
        }
        window.location.hash = ADMIN_SCAN_HASH;

        const { container } = render(<App />);

        expect(
          screen.getByRole("region", { name: "Rescan library" }),
        ).not.toBeNull();
        expect(screen.getByLabelText("Admin token")).not.toBeNull();
        expect(
          screen.queryByRole("button", { name: "Pair this device" }),
        ).toBeNull();
        expect(
          screen.queryAllByRole("navigation", { name: "Primary" }).length,
        ).toBe(0);
        expect(container.querySelectorAll("video").length).toBe(0);
        expect(fetchMock).not.toHaveBeenCalled();
      },
    );

    it("rescans with the typed admin token and shows the added title on home afterwards without a reload", async () => {
      // Asserts: startScan URL, method and Authorization; getScanStatus Authorization; Scan complete.; listMovies and listSeries request counts after returning home; card titles; stored device token.
      const fetchMock = vi.fn<typeof fetch>(scanningServer());
      vi.stubGlobal("fetch", fetchMock);
      localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
      render(<App />);
      await screen.findByText("Your library is empty.");

      navigate(ADMIN_SCAN_HASH);
      // Only the poll's timer is faked, from here until the scan completes.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      fireEvent.change(screen.getByLabelText("Admin token"), {
        target: { value: ADMIN_TOKEN },
      });
      fireEvent.click(screen.getByRole("button", { name: "Rescan library" }));
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(1000);
      });
      vi.useRealTimers();

      expect(await screen.findByText("Scan complete.")).not.toBeNull();
      const start = fetchMock.mock.calls.find(
        ([input]) => urlOf(input) === "/api/v1/admin/scan",
      );
      expect(start?.[1]?.method).toBe("POST");
      expect(authorizationsTo(fetchMock, "/api/v1/admin/scan")).toEqual([
        `Bearer ${ADMIN_TOKEN}`,
      ]);
      expect(authorizationsTo(fetchMock, "/api/v1/admin/scan/status")).toEqual([
        `Bearer ${ADMIN_TOKEN}`,
      ]);

      navigate("#/");

      await waitFor(() =>
        expect(
          Array.from(document.querySelectorAll(".title-card__title")).map(
            (title) => title.textContent,
          ),
        ).toContain("Heat"),
      );
      expect(authorizationsTo(fetchMock, "/api/v1/movies").length).toBe(2);
      expect(authorizationsTo(fetchMock, "/api/v1/series").length).toBe(2);
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(SEEDED_TOKEN);
    });

    it("keeps the stored device token when the rescan screen answers 401", async () => {
      // Asserts: alert textContent; stored device token.
      vi.stubGlobal(
        "fetch",
        vi.fn<typeof fetch>(async () =>
          jsonResponse(401, { code: "unauthorized", message: "bad token" }),
        ),
      );
      localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
      window.location.hash = ADMIN_SCAN_HASH;
      render(<App />);

      fireEvent.change(screen.getByLabelText("Admin token"), {
        target: { value: "admin-typo" },
      });
      fireEvent.click(screen.getByRole("button", { name: "Rescan library" }));

      expect((await screen.findByRole("alert")).textContent).toBe(
        "The admin token was not accepted.",
      );
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(SEEDED_TOKEN);
    });
  });
});
