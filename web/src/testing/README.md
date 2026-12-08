# Test support

The helpers several test files across `web/src` share: promises settled by hand, readers of the
rendered document, and stand-ins for what the server answers. Only `*.test.ts(x)` files import
them. The app never does, so none of this reaches the bundle.

## What's in here

| Path | |
|---|---|
| `async.ts` | `deferred<T>()`: a promise with its `resolve` and `reject`, typed `Deferred<T>`, for a fake whose answer the test gives at a moment of its choosing. `nth(list, index)`: the entry a fake recorded for one call, failing the test when that call never happened. `flush()`: lets pending promise callbacks and the renders they cause run. |
| `async.test.ts` | A deferred pending until settled, the very value and reason, a second settlement ignored; `nth`'s entry and its failure naming the call; `flush` running a chain of `then`s, a zero-delay timer and the render they cause. |
| `dom.ts` | `itemCount(list)`: a grid's direct `li` children. `isolatedTexts(container)`: the text of every `<bdi dir="auto">`, the element `../ui/IsolatedText` draws an untrusted string in. `watchSubmits()`: whether each `submit` reaching `document` during the current test had its default prevented. |
| `dom.test.tsx` | Direct items only and none for an empty list; isolates in document order with markup as text, other `bdi`s skipped; a prevented and an unprevented submit in order, and nothing recorded once the test has finished. |
| `fixtures.ts` | `deepFreeze(value)`: the value frozen all the way down, so a function that mutates its input throws. `fakeImageUrl(id)`: `/img/<id>`, a stand-in for `ApiClient.imageUrl`. `jsonResponse(status, body)`: a JSON answer as the server gives it. `apiError(status, code)`: the `ApiError` the real client makes of such an answer. |
| `fixtures.test.ts` | Every level frozen and a write throwing, primitives untouched; the image URL unencoded; the response's status, `Content-Type` and body, equal to one built by hand; the error's class, status, code and message, and the failure for a status the client accepts. |

## How it works

```
player/usePlayback.test.ts ──import──► testing/async.ts     deferred, nth
                           └─import──► testing/fixtures.ts  apiError ──► api/createApiClient over a fake fetch
browse/BrowsePage.stories.test.tsx ──► testing/async.ts     flush
                                   └─► testing/dom.ts       itemCount
```

A test imports a helper by its relative path (`../testing/async`), as it imports the code it covers.
Vitest globals are off ([`../README.md`](../README.md)), so the helpers import what they need
themselves: `flush` takes `act` from Testing Library, `watchSubmits` takes `onTestFinished` from
Vitest to remove its listener, which is why it must be called while a test is running.

`flush` waits for a zero-delay timer inside `act`. It needs real timers: under
`vi.useFakeTimers()` that timer never fires by itself.

## Design

- **Never imported by the app.** Like `../api/fakeClient.ts`, these modules exist for tests. They
  import Vitest and Testing Library, which are devDependencies, and Vite bundles only what
  `main.tsx` reaches, so a module no component imports is left out of `web/dist`. Nothing enforces
  it beyond that: an app import of this directory is a review finding.
- **One definition per helper.** A helper two test files need lives here rather than in both, so a
  fix reaches every caller. One that a single file needs, or that is built around that file's
  fixtures (`deferredMovie` in `../detail/TitleDetail.test.tsx`), stays in that file.
- **Tested like the code they support.** A helper that is wrong fails, or worse passes, every test
  built on it, so each has its own scenarios beside it.
- **`apiError` runs the real client** over a fake `fetch` rather than calling the `ApiError`
  constructor, so the error a test rejects with has the shape `../api/client.ts` gives it.
- **`jsonResponse(status, body)` wraps `Response.json(body, { status })`.** The status comes
  first, so a call site whose body spans several lines still reads well.

## Not covered here

The stand-in `ApiClient` these helpers are used with is `fakeClient`, in
[`../api/README.md`](../api/README.md); it sits beside the client so that it keeps compiling as the
client grows. Stand-in video frames for stories are `fixtureFrame`, in
[`../ui/README.md`](../ui/README.md).
