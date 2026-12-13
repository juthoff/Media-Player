# Device pairing

The screens a browser goes through to get a device token: naming itself, showing the code an
approver confirms, and what happens when the attempt ends, or, instead, entering a code an
administrator issued for it. A browser without a token sees this instead of the app.

## What's in here

| Path | |
|---|---|
| `PairingView.tsx` | `PairingView({ state, homeScreenHint, onDeviceNameChange, onPair, onStartOver, onIssuedCodeChange, onClaimCode })`: the stateless screen, one rendering per `PairingViewState` (#1004), with the issued-code form (#1008) and the optional Add to Home Screen hint (#1298), and, on the naming screen, a link to the approval page `#/approve` (#5), drawn as the themed card of `ui/authScreen.css` (#1312). |
| `PairingView.test.tsx` | The name field and its limits, submitting, the issued-code field, its button and its two errors with the rate limit's wait, the already-running notice, the user code, the isolated name and where to enter the code, each end state's own message and its "Start over", the retry delay, the unsaved state's advice and its orphaned-device sentence, paired, the Home Screen hint in every state or none, the Approve a device link, and nothing stored or fetched. |
| `PairingView.stories.tsx` | One story per state, including a typed, a checking, a rejected and a rate-limited issued code, a press refused because another view is pairing, and naming with the Home Screen hint. |
| `PairingView.stories.test.tsx` | Renders every story and checks what each one promises. |
| `PairingPage.tsx` | `PairingPage({ client, onPaired, suggestHomeScreen })`: the container that runs one attempt, `startPairing` → `pollForToken` (#1005) or `claimPairing` with an issued code (#1008), then `writeDeviceToken` → `onPaired()`, or `unsaved` when the browser refuses the token (#1288), one per tab; it decides the Home Screen hint once, from the browser unless told (#1298). |
| `PairingPage.test.tsx` | The prefilled name, the trimmed name sent once, the code shown and the poll's options, the token stored before `onPaired`, a token storage refuses, each ending, Start over, abort on unmount, the per-tab lock and the notice a refused press shows, StrictMode, the issued code: claimed once, each answer's error, a 429's wait, never persisted, and the Home Screen hint, told or read from a stubbed browser. |
| `deviceName.ts` | `guessDeviceName(userAgent)`: "Safari on iPhone" and the like, the name field's starting value; and `MAX_DEVICE_NAME_LENGTH`, the contract's 64, which this form and `../admin`'s both cap their field at (#1393). |
| `deviceName.test.ts` | Real user agents of each browser and platform, the unknown cases, the length bound, and the limit's value. |
| `standalone.ts` | `HOME_SCREEN_HINT`, the hint's one text, and `readBrowserEnvironment()`, `isStandalone(env)`, `isSafari(userAgent)` and `shouldSuggestHomeScreen(env)`: whether to show it (#1298), here and in the shell's banner; `decideHomeScreenHint(suggest)`, the one fallback from an explicit choice to the browser that `PairingPage` and `App` share (#1393). |
| `standalone.test.ts` | Each standalone signal alone, both and neither; Safari on iPhone, iPad and Mac; the browsers that also say `Safari/` or `Version/`; the decision; and the globals read, present or missing. |

## How it works

```
naming ──Pair──► naming (starting) ──startPairing──► waiting ──pollForToken──► approved
   ▲                    │                              │
   │                    └─ fails ──► failed            ├─ 404 ──► refused
   │                                                   ├─ out of time ──► expired
   └───────────────── Start over ◄─────────────────────└─ server keeps failing ──► gave-up
```

```
naming ──Use code──► naming (claiming) ──claimPairing──► approved
                            ├─ pending, or a 4xx but 429 ──► naming, "not accepted"
                            ├─ 429 with Retry-After ──────► naming, "could not check", "try again in N s"
                            └─ 429, 5xx, network ─────────► naming, "could not check"
```

```
approved ──writeDeviceToken──► stored ──► paired, onPaired()
                         └─── refused ──► unsaved (Start over)
```

```
naming ──Pair or Use code, another view's attempt running──► naming, "already running" (#1287)
```

`PairingView` draws one state and reports what the user did through its callbacks. It holds
no state of its own and calls no API. `PairingPage` owns the attempt: it starts one when the user
presses Pair, never on mount, shows the user code while `pollForToken` runs, stores the token
with `writeDeviceToken` and only then calls `onPaired`, or shows `unsaved` when storage refuses it.

```
App ── no stored token ──► <PairingPage onPaired={() => setAccess("token")}> ──► <PairingView state=…>
 ├──── token stored ──────► the routes (#/play/…)
 └──── identity accepted ─► the routes, never this screen
```

`App` keeps `access` in state, read once from `readDeviceToken()` at mount, and shows the pairing
screen in place of every route while it is `unpaired`; `route.ts` knows nothing of pairing. Behind
Home Assistant Ingress the server authorises the browser by the Home Assistant identity, so `App`
never mounts this screen there and no token is written on Home Assistant's origin (#1583; see
[`../README.md`](../README.md)). It does mount behind a proxy the server does not trust, where
pairing works as anywhere else.

## Design

- **Stateless.** Every state is a prop, so each one is a story and a test with no network, and the
  container is the only place the pairing's lifetime lives.
- **A distinct message per ending.** `refused` means the code will never work and a new attempt is
  needed; `gave-up` means the server was unreachable; `expired` means nobody approved in time;
  `failed` means pairing could not start, with the server's `Retry-After` when it named one;
  `unsaved` means the server issued a token this browser would not store. They call for different
  actions, so they read differently.
- **No token stored, no app** (#1288). A private window or full storage can refuse
  `writeDeviceToken`. Letting the app in then would send every request without a token, so the page
  shows `unsaved` and never calls `onPaired`. The issued token is lost with the page (nothing else
  may hold it), so the way out is to allow storage and start over, which pairs anew.
- **The refused token's device is left orphaned, and said so** (#1314). The server registered the
  device when it issued the token, so the record outlives the page, and starting over adds a second
  one. The page does not revoke it; the `unsaved` text tells the user an administrator can revoke
  the unused device, through the admin API's `listDevices` and `revokeDevice` (there is no device
  screen yet). Accepted in
  [ADR 0026](../../../docs/decisions/0026-keep-the-device-token-in-localstorage.md): only the
  token's hash is on the server, so the orphan grants nothing.
- **No automatic restart.** All pairing operations share one per-address budget on the server
  (#361), so only the user starts a new attempt, with "Start over".
- **An issued code is its own route, not a step of the attempt** (#1008). An administrator's
  `issuePairing` approves the code when it issues it, so one `claimPairing` either returns the token
  or never will: no poll. A code still `pending` came from some device's own attempt, so it counts as
  rejected. A rejected code stays in the field to be corrected; a `failed` one (rate limit, server
  error, network) may work as it is. A rate-limited claim keeps the server's `Retry-After` as
  `codeRetryAfterSeconds` and says "Could not check the code. Try again in N seconds." (#1289), the
  same wait the Pair route's `failed` shows, so both routes tell the user how long to wait. An edit
  of the name keeps the code's error and its wait; an edit of the code clears both. The code is a credential until claimed: it lives in the page's
  state only, and its field is neither autocompleted, spell-checked nor auto-capitalised (it is
  case-sensitive). Whitespace is removed before the claim, since no code contains any and the admin
  screen shows codes in groups of four.
- **One attempt per tab.** A module-level lock in `PairingPage.tsx`, shared by Pair and Use code,
  lets a second attempt start only once the first has ended. While one runs, both fields are
  read-only and both buttons disabled. It is released in `finally` and also the moment the attempt is
  aborted, so a page that unmounts mid-request frees the tab without waiting for the request. There
  is no cross-tab lock.
- **A refused press says so** (#1287). Pair or Use code pressed in a second view while the first
  view's attempt holds the lock starts nothing, but it is not silent: the second view's form gets
  `alreadyRunning` and shows "Pairing is already running in another view of this tab. Try again
  once it ends." as an `alert`, like the code's own errors. Its fields and buttons stay usable, so
  the same press starts the attempt once the other has ended, which clears the notice; the first
  view's attempt is untouched.
- **Abort on unmount, start on a click.** The attempt's `AbortController` is aborted in the effect
  cleanup, and a late answer is ignored, so nothing is stored after the page is gone. Nothing starts
  in an effect, so StrictMode's simulated remount starts nothing twice.
- **The pairing gate is also the revocation path** (#1330). When the server itself refuses the
  token mid-session (a 401 with the code `unauthorized`), `App` forgets it and sets `access` to
  `unpaired`, so this screen replaces the page or the player at once, without a reload. A proxy's 401 (#1331)
  keeps the token and the page.
- **Safari is told to add the app to the Home Screen** (#1298). Safari deletes a site's
  `localStorage`, the device token with it, after seven days of Safari use without a visit, unless
  the site runs as a Home Screen web app, which keeps its own storage
  ([ADR 0026](../../../docs/decisions/0026-keep-the-device-token-in-localstorage.md)). So in Safari,
  when neither `navigator.standalone` nor `display-mode: standalone` says the page is a web app,
  every state of the card, paired included, ends with "Safari forgets this pairing after a week
  without a visit. On iPhone or iPad, add Media Player to your Home Screen so this device stays
  paired." It is plain text, not a live region: the same advice in every state is not news.
  `standalone.ts` keeps the detection narrow and pure: Safari is a user agent with `Version/` and
  `Safari/` and none of the other iOS browsers' own marks (`CriOS/`, `FxiOS/`, `EdgiOS/`, `OPiOS/`)
  or `Chrome/` or `Android`; only `readBrowserEnvironment` touches the globals. `App` calls it once
  on mount and passes the answer as `suggestHomeScreen`; a `PairingPage` given none calls it
  itself, so tests and stories inject the answer. Once paired, the same text shows as the shell's
  dismissible banner below the top bar ([`../shell/README.md`](../shell/README.md)), because the
  card is gone the moment `onPaired` runs. It is only a hint: no Service Worker
  (`.claude/rules/web.md`) and no storage grant on plain HTTP.
- **The name is the user's to choose.** It is what the approver sees, so the field is prefilled
  with a guess and capped at the contract's 64 characters; a blank name cannot be submitted. On the
  waiting screen it is rendered through [`IsolatedText`](../ui/README.md).
- **The waiting screen names where to approve, it does not link there** (#6, ADR 0038). It says to
  open Media Player in Home Assistant, choose Approve a device ([`../approve/`](../approve/README.md))
  and enter the code, which stays shown in full so it can be compared on the approval page. A link
  could not work: a fragment on the Home Assistant panel URL never reaches the add-on's page, and
  the server cannot know Home Assistant's address as this device sees it. The admin screen remains
  a way to pair and is not mentioned here.

## Not covered here

The API calls and the poll's retry rules are in [`../api/README.md`](../api/README.md). The
operator's screen that issues the codes this screen accepts is in
[`../admin/README.md`](../admin/README.md).
