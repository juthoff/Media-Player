# Test support

The helpers several test files across `web/src` share: promises settled by hand, readers of the
rendered document, stand-ins for what the server answers and for what jsdom leaves out (full
screen, a media element's `load()` and `pause()`), and a library's listings with the clients that answer them.
Only `*.test.ts(x)` files import them. The app never does, so none of this reaches the bundle.

## What's in here

| Path | |
|---|---|
| `async.ts` | `deferred<T>()`: a promise with its `resolve` and `reject`, typed `Deferred<T>`, for a fake whose answer the test gives at a moment of its choosing. `nth(list, index)`: the entry a fake recorded for one call, failing the test when that call never happened. `flush()`: lets pending promise callbacks and the renders they cause run. |
| `async.test.ts` | A deferred pending until settled, the very value and reason, a second settlement ignored; `nth`'s entry and its failure naming the call; `flush` running a chain of `then`s, a zero-delay timer and the render they cause. |
| `dom.ts` | `gridItems(list)`: a grid's direct `li` children, in order; `itemCount(list)`: how many. `isolatedTexts(container)`: the text of every `<bdi dir="auto">`, the element `../ui/IsolatedText` draws an untrusted string in. `byWholeText(text)`: a text matcher for the innermost element whose whole `textContent`, isolates included, is `text`. `watchSubmits()`: whether each `submit` reaching `document` during the current test had its default prevented. |
| `dom.test.tsx` | Direct items only, the elements themselves in order, and none for an empty list; isolates in document order with markup as text, other `bdi`s skipped; a sentence an isolate splits found whole, its innermost element only, and nothing for a partial match; a prevented and an unprevented submit in order, and nothing recorded once the test has finished. |
| `fixtures.ts` | `deepFreeze(value)`: the value frozen all the way down, so a function that mutates its input throws. `fakeImageUrl(id)`: `/img/<id>`, a stand-in for `ApiClient.imageUrl`. `jsonResponse(status, body)`: a JSON answer as the server gives it. `apiError(status, code)`: the `ApiError` the real client makes of such an answer. `urlOf(input)`: the URL a fake `fetch` was called with, from a string, a `URL` or a `Request`. |
| `fixtures.test.ts` | Every level frozen and a write throwing, primitives untouched; the image URL unencoded; the response's status, `Content-Type` and body, equal to one built by hand; the error's class, status, code and message, and the failure for a status the client accepts; the URL of each `fetch` input form. |
| `fullscreen.ts` | `stubDevice("touch" \| "desktop")`: the browser reports an Android tablet (a coarse pointer, `Linux aarch64`, five touch points) or a Mac (a fine pointer, `MacIntel`, none). `stubElementFullscreen()`: a resolving `requestFullscreen` on every element and `exitFullscreen` on the document, returned as mocks, with `setFullscreenElement(element)`, which sets `document.fullscreenElement` and fires `fullscreenchange` (#57), and `setFullscreenElementQuietly(element)`, which sets it and fires nothing; `{ request: false }` leaves elements without `requestFullscreen`, as on an iPhone. `stubVideoFullscreen()`: a `webkitEnterFullscreen` mock on every `<video>`, Safari's own player (#85). Each stand-in is put back once the test finishes. |
| `fullscreen.test.ts` | Each device's pointer, platform and touch points; full screen offered and out of it to start, the element a request was called on, one `fullscreenchange` per change and none for a quiet one; elements left without `requestFullscreen` on request; Safari's player on every video; every stand-in gone in the next test. |
| `library.ts` | `movieSummary(id, title, genres?, imageId?)` and `seriesSummary(…)`: a title as a listing lists it, in `lib-1` or `lib-2`, added on 1 August 2026, with genres and a frame only when given. `listingClient({ movies, series, continueWatching, getMovie })`: a `fakeClient` whose three listings answer those items at once and whose frames are `data:` URLs, returned with its `listMovies` mock for a test to re-program; `getMovie` answers only when supplied. `pendingClient()`: a `fakeClient` whose three listings never answer. |
| `library.test.ts` | Each summary whole and in key order, genres and frame left out when not given and an empty genre list kept; each listing's items and count, empty when not given; the returned `listMovies` being the client's own and re-programmable; the frame URL encoded; `getMovie` failing unless supplied; the pending listings outlasting a timer, and every other operation failing as `fakeClient`'s. |
| `media.ts` | `stubMediaLoad()`: a `load()` on every media element, which jsdom does not implement and `../player/sharedVideo`'s provider calls as it unmounts (#121), recording each call's element and `src` attribute as a `LoadCall` and resetting the position to 0 as a browser does (a getter-only position left alone); returned as `{ calls, load }`, a `MediaLoad`, and put back once the test finishes. Called, from a `beforeEach` or in the test, by every suite whose provider unmounts, through `cleanup()` too, so the run prints no `Not implemented` notice. `stubMediaPause()`: a `pause()` on every media element that only counts, the element in the returned spy's `mock.contexts`, which a player under that provider calls as it leaves (#120); it leaves `paused` alone and fires no `pause` event, a test's own `vi.spyOn` taken later wins, and it is put back once the test finishes. Called beside `stubMediaLoad` by the same suites. |
| `media.test.ts` | Each call's element and `src` in order, its return value, the spy's count and contexts; the position reset, and a read-only one left without a throw; the stand-in in place when installed from a `beforeEach`, gone in the next test, and harmless after a suite's `vi.restoreAllMocks()`. For `pause`, each call's element in order and its return value, `paused`, the position and the event left alone, a test's own spy winning and restoring to jsdom's, and the stand-in in place from a `beforeEach` and gone in the next test. |

## How it works

```
player/usePlayback.test.ts ──import──► testing/async.ts     deferred, nth
                           └─import──► testing/fixtures.ts  apiError ──► api/createApiClient over a fake fetch
browse/BrowsePage.stories.test.tsx ──► testing/async.ts     flush
                                   └─► testing/dom.ts       itemCount
browse/BrowsePage.test.tsx ──import──► testing/library.ts   movieSummary, seriesSummary
                                                            listingClient, pendingClient ──► api/fakeClient
detail/TitleDetail.test.tsx ─import──► testing/fullscreen.ts stubDevice, stubElementFullscreen
App.test.tsx ────────────────import──► testing/media.ts     stubMediaLoad, stubMediaPause, in a beforeEach
```

Each line shows one importing test as an example; the other tests import the same way. A test
imports a helper by its relative path (`../testing/async`), as it imports the code it covers.
Vitest globals are off ([`../README.md`](../README.md)), so the helpers import what they need
themselves: `flush` takes `act` from Testing Library, `watchSubmits` takes `onTestFinished` from
Vitest to remove its listener, and `stubDevice`, `stubElementFullscreen`, `stubVideoFullscreen`,
`stubMediaLoad` and `stubMediaPause` to put back what they replaced, which is why each must be called while a test
is running (a `beforeEach` counts).

jsdom answers `load()`, `play()` and `pause()` on a media element with a `Not implemented` notice
on the console. `play()` is called only by what a test does, so the tests that need it spy on it
themselves. `load()` is different: the provider around the play route calls it as it unmounts,
which `cleanup()` does after every test, so `App.test.tsx`, `player/Player.test.tsx`'s
shared-video block and `player/sharedVideo.test.tsx` stand it in with `stubMediaLoad`, and a test
that asserts on the reload reads the record it returns. A call to it resets the element's position
as a browser's does, so a player's `unmount` sample taken after the reload would read 0, which is
what `Player.test.tsx` checks against. `pause()` is the same: a player under that provider calls it
as it leaves (#120), so the same suites stand it in with `stubMediaPause` from a `beforeEach`. A
test that counts the pauses either reads the spy it returns or takes its own with `vi.spyOn`, which
hands back that same spy with the test's implementation in place.

`flush` waits for a zero-delay timer inside `act`. It needs real timers: under
`vi.useFakeTimers()` that timer never fires by itself.

The page tests of `../home/` and `../browse/` build their libraries with `movieSummary` and
`seriesSummary` and render inside a `LibraryProvider` for a `listingClient`. A test that needs a
listing to fail or to wait calls `mockReset()` on the returned `listMovies` and programs it again;
the other two listings are not handed back. `listingClient` supplies `getMovie` only when asked,
which the home page's tests do because the billboard reads its title's detail.

## Design

- **Never imported by the app.** Like `../api/fakeClient.ts`, these modules exist for tests. They
  import Vitest and Testing Library, which are devDependencies, and Vite bundles only what
  `main.tsx` reaches, so a module no component imports is left out of `web/dist`. The lint keeps it
  that way (#1551): `no-restricted-imports` in the root `eslint.config.mjs` fails an app file that
  imports this directory or `../api/fakeClient`. Tests, stories, `fixtures.ts` modules and these
  files themselves are exempt, and `../lint.test.ts` proves both sides.
- **One definition per helper.** A helper two test files need lives here rather than in both, so a
  fix reaches every caller. One that a single file needs, or that is built around that file's
  fixtures (`deferredMovie` in `../detail/TitleDetail.test.tsx`), stays in that file.
- **Tested like the code they support.** A helper that is wrong fails, or worse passes, every test
  built on it, so each has its own scenarios beside it.
- **`apiError` runs the real client** over a fake `fetch` rather than calling the `ApiError`
  constructor, so the error a test rejects with has the shape `../api/client.ts` gives it.
- **`jsonResponse(status, body)` wraps `Response.json(body, { status })`.** The status comes
  first, so a call site whose body spans several lines still reads well.
- **The listing clients live here, not beside `fakeClient`.** `listingClient` hands back a
  `vi.fn`, so `library.ts` imports Vitest. `../api/fakeClient.ts` imports nothing but the client's
  type, which is what lets a story import it; the stories' own library is `storyClient` in
  `../home/fixtures.ts`.
- **A summary carries only what the test names.** `movieSummary("m1", "Zulu")` has no `genres`
  key and no `imageId` key: the contract makes both optional, and `../library/browse.test.ts`
  covers a title without a genre list apart from one whose list is empty. A test that wants an
  empty list passes `[]`, as `../browse/SearchPage.test.tsx` does for every title.

## Not covered here

The stand-in `ApiClient` these helpers are used with, and that `listingClient` and `pendingClient`
are built on, is `fakeClient`, in [`../api/README.md`](../api/README.md); it sits beside the client
so that it keeps compiling as the client grows. The made-up library the stories show is in
[`../home/README.md`](../home/README.md). Stand-in video frames for stories are `fixtureFrame`, in
[`../ui/README.md`](../ui/README.md).
