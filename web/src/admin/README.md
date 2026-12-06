# Admin screens

The operator's side of the web client: screens that act with the admin token rather than a device
token. Today that is one screen, at `#/admin/pairing`, which issues a pairing code for a device that
cannot wait for an approval, for example while a flood on the household's shared address holds
every `startPairing` slot (#362, #555).

## What's in here

| Path | |
|---|---|
| `AdminPairingView.tsx` | `AdminPairingView({ state, onAdminTokenChange, onDeviceNameChange, onIssue, onCopy, onDone })`: the stateless screen, a form or an issued code (#1007), drawn as the themed card of `ui/authScreen.css` (#1312). `groupsOfFour(code)` splits a code for reading. |
| `AdminPairingView.test.tsx` | The password and name fields, submitting and its guards, each error, the grouped code, the expiry `<time>`, the isolated name, Copy and Done, the always-present copy status, focus moving only on a status change, and nothing stored or fetched. |
| `AdminPairingView.stories.tsx` | One story per state, both Copy outcomes and a right-to-left name. |
| `AdminPairingView.stories.test.tsx` | Renders every story and checks what each one promises. |
| `AdminPairingPage.tsx` | `AdminPairingPage({ client, clipboard?, now? })`: the container that calls `issuePairing`, drops the code at its expiry and copies it. |
| `AdminPairingPage.test.tsx` | Issuing once, each error and its wording, Copy with and without a clipboard, expiry on an injected clock, Done, the focus after Issue, Done and expiry, Copy announced through one status node, abort on unmount, and neither credential in the URL, storage, the console or the page once a code is shown. |

## How it works

```
form ──Issue code──► form (issuing) ──issuePairing──► issued ──expiresAt passes──► form, "expired"
                            ├─ 401/403 ──► form, "not accepted"       │
                            └─ anything else ──► form, "try again"    └─ Done ──► form
```

`App` renders `AdminPairingPage` whenever the hash is exactly `#/admin/pairing`, paired or not:
the screen authorises with the admin token the operator types, through `ApiClient.issuePairing`
([`../api/README.md`](../api/README.md)), and never sends the device token. The new device enters
the code on its own pairing screen ([`../pairing/README.md`](../pairing/README.md)), which removes
the grouping spaces before it claims it.

## Design

- **Credentials live in component state only.** The admin token and the code are never put in the
  URL, storage or a log, and both go when the page unmounts. The route takes no parameters for that
  reason. The token field is a password field marked `new-password`, which password managers
  honour where they ignore `off`. React copies a controlled input's value into its `value`
  attribute, so the view removes that attribute after every render and the token is never in the
  page's HTML. Once a code is shown the form is unmounted, so the token is not in the page at all.
- **The code goes at its expiry.** A timer set for `expiresAt` (on an injectable clock) puts the
  form back with "expired", so a stale code is never on screen to be read out. Done drops it
  earlier, and an `expiresAt` already past, or unparseable, is never shown.
- **Errors are fixed words.** A 401 or 403 judges the admin token; anything else says try again.
  An error's own message is never shown, since a fetch error can quote the request's headers.
- **Copy may be unavailable.** `navigator.clipboard` exists only in a secure context, and the LAN
  port is plain HTTP ([ADR 0006](../../../docs/decisions/0006-lan-only-plain-http.md)). Copy then
  says to select the code instead; the grouped code is plain text for that reason. Copy writes the
  code without its spaces.
- **The focus follows the screen** (#1290). Issue and Done unmount the control that was pressed,
  so the view moves the focus itself: to the issued code (a `<code>` with `tabIndex={-1}`, so a
  screen reader reads it out without it joining the tab order), and back to the `Admin token`
  field when the form returns, after Done or expiry. It moves only on a change of status, never
  on the first render or when an error arrives, and it compares against the last status rather
  than a first-render flag so StrictMode's simulated remount moves nothing.
- **The Copy status is always there.** The `role="status"` paragraph is rendered, empty, from the
  moment the code appears, so "Copied." is announced as a change to a live region the reader
  already tracks; one inserted with its text is missed by some screen readers. It is not hidden
  while empty (`display: none` would take it out of the accessibility tree), so its line is
  reserved and the card does not shift when the message arrives.
- **No QR code.** It would need a dependency, and the code is short enough to read out.
- **Stateless view, container owns the lifetime**, as in [`../pairing/`](../pairing/README.md).
  The view's one ref of its own records where it last put the focus; nothing it draws depends on
  it.

## Not covered here

Approving a device's own pairing attempt and listing or revoking devices have no screen yet. The
`issuePairing` call is in [`../api/README.md`](../api/README.md).
