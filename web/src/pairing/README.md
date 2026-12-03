# Device pairing

The screens a browser goes through to get a device token: naming itself, showing the code an
approver confirms, and what happens when the attempt ends. A browser without a token sees this
instead of the app.

## What's in here

| Path | |
|---|---|
| `PairingView.tsx` | `PairingView({ state, onDeviceNameChange, onPair, onStartOver })`: the stateless screen, one rendering per `PairingViewState` (#1004). |
| `PairingView.test.tsx` | The name field and its limits, submitting, the user code and the isolated name, each end state's own message and its "Start over", the retry delay, paired, and nothing stored or fetched. |
| `PairingView.stories.tsx` | One story per state. |
| `PairingView.stories.test.tsx` | Renders every story and checks what each one promises. |

## How it works

```
naming ──Pair──► naming (starting) ──startPairing──► waiting ──pollForToken──► paired
   ▲                    │                              │
   │                    └─ fails ──► failed            ├─ 404 ──► refused
   │                                                   ├─ out of time ──► expired
   └───────────────── Start over ◄─────────────────────└─ server keeps failing ──► gave-up
```

`PairingView` draws one state and reports what the user did through three callbacks. It holds
no state of its own and calls no API: the container that owns the attempt passes the state in and
decides what each callback does.

## Design

- **Stateless.** Every state is a prop, so each one is a story and a test with no network, and the
  container is the only place the pairing's lifetime lives.
- **A distinct message per ending.** `refused` means the code will never work and a new attempt is
  needed; `gave-up` means the server was unreachable; `expired` means nobody approved in time;
  `failed` means pairing could not start, with the server's `Retry-After` when it named one. They
  call for different actions, so they read differently.
- **No automatic restart.** All pairing operations share one per-address budget on the server
  (#361), so only the user starts a new attempt, with "Start over".
- **The name is the user's to choose.** It is what the approver sees, so the field is prefilled
  with a guess and capped at the contract's 64 characters; a blank name cannot be submitted. On the
  waiting screen it is rendered through [`IsolatedText`](../ui/README.md).

## Not covered here

The API calls and the poll's retry rules are in [`../api/README.md`](../api/README.md).
