# Approving a device

The page where a household member approves a device that is waiting to pair (#5, ADR 0038). It
lives in the Media Player panel of the Home Assistant sidebar: Ingress names the logged-in Home
Assistant user to the server, and that identity, not a token, is what authorises the approval.

## What's in here

| Path | |
|---|---|
| `ApproveView.tsx` | `ApproveView({ state, onUserCodeChange, onContinue, onApprove, onCancel, onDone })`: the stateless page, drawn as the themed card of `ui/authScreen.css`: the code field, the confirmation that names the device, and the result, with each error's fixed words. |
| `ApproveView.test.tsx` | The region and heading, the code field and Continue, each error and the rate limit's wait, the isolated name in the question, the warning and the expiry, Approve, Cancel and Done, the focus moving only on a change of status, and nothing stored or fetched. |
| `ApproveView.stories.tsx` | One story per state: empty, typed, checking, each error, confirm (also with a right-to-left name, and after a rate-limited approval), approving and approved. |
| `ApproveView.stories.test.tsx` | Renders every story and checks what each one promises. |
| `ApprovePage.tsx` | `ApprovePage({ client })`: the container that looks the code up with `previewPairing`, then approves the same code with `approvePairing`, one request at a time, aborted on unmount. |
| `ApprovePage.test.tsx` | The trimmed lookup sent once, the confirmation and its focus, the approval sent once with the same code, Done and Cancel, each failed lookup and approval (kept on the confirmation or sent back to the code field), an edit clearing the error, abort on unmount with a late answer ignored, and nothing persisted or put in the URL. |

## How it works

```
entry ──Continue──► entry (busy) ──previewPairing──► confirm ──Approve──► confirm (busy) ──approvePairing──► approved
  ▲                      │                             │                       │                              │
  │                      └─ fails ─► entry, error      │                       ├─ fails: 400, 401, 403,       │
  │                                                    │                       │  404, 409 ─► entry, error    │
  │                                                    │                       │                              │
  │                                                    │                       └─ fails: network, 429, 421,   │
  │                                                    │                          any other ─► confirm, error │
  ├──────────────────── Cancel ◄───────────────────────┘                          (Approve is ready again)    │
  └────────────────────────────────────── Done ◄────────────────────────────────────────────────────────────┘
```

`App` renders `ApprovePage` whenever the hash is exactly `#/approve`, outside the device-token
gate, as it does the admin screen ([`../admin/README.md`](../admin/README.md)). It is reached from
inside the app: the top bar links it where the server let this browser in by its Home Assistant
identity ([`../shell/README.md`](../shell/README.md)), and the pairing screen links it for someone
holding a browser that is not yet paired ([`../pairing/README.md`](../pairing/README.md)). Both
calls go through the shared client ([`../api/README.md`](../api/README.md)) with no
`Authorization` header.

## Design

- **The user types the code.** A fragment on the Home Assistant panel URL never reaches the add-on's
  page ([`deploy/addon/README.md`](../../../deploy/addon/README.md)), so there is no
  `#/approve/<code>` link to follow, and the route takes no parameter.
- **Preview before approve.** Approving names no device, so the page first asks the server which
  device the code belongs to and shows its name through `IsolatedText` with the code's expiry,
  under "Only approve a device you are holding.". Approve then sends the same code it previewed,
  so a later edit cannot change what is approved.
- **No token of its own.** The page never sends the device token or an admin token: the Ingress
  proxy's `X-Remote-User-Id` authorises it. On the LAN port, where no proxy names a user, the
  server answers 401 or 403, which the page words as "open Media Player from the Home Assistant
  sidebar" and which never unpairs this browser. The admin token keeps its own screen,
  `#/admin/pairing`.
- **Errors are fixed words**, one per answer the contract gives the two operations: not a valid
  code (400), unknown or expired (404), already used or matching more than one waiting device
  (409), too many attempts with the server's wait (429), not allowed (401, 403), a server that
  does not answer under this address (421), and try again for anything else. An error's own
  message is never shown.
  An approval that fails for a reason about the code (400, 401, 403, 404, 409) returns to the
  code field with its error. One that says nothing about the code (a network error, a rate
  limit, a 421, any other failure) keeps the confirmation with its error and Approve ready again (#26), so the user
  neither retypes the code nor looks the device up again.
- **One request at a time.** A second press while one is in flight does nothing, and unmounting
  aborts whatever is, so a late answer never redraws the page.
- **No Cancel during an approval.** Aborting a `POST` stops only the waiting: one that already
  reached the server approves the device anyway. Going back to the code field would then tell the
  user nothing was approved while the device gets its token, so Cancel is disabled while the
  approval is in flight and the page waits for the server's answer.
- **The focus follows the screen.** Continue, Approve, Cancel and Done unmount the control that was
  pressed, so the view moves the focus to the question, the result or back to the code field, only
  on a change of status, as the admin screen does.
- **Stateless view, container owns the lifetime**, as in [`../pairing/`](../pairing/README.md) and
  [`../admin/`](../admin/README.md).

## Not covered here

Which Home Assistant users may approve is the server's decision (ADR 0038: every one); the page
only reports its answer. Listing and revoking devices have no screen yet.
