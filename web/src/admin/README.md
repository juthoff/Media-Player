# Admin screens

The operator's side of the web client: screens that act with the admin token rather than a device
token. There are two, each linking the other: `#/admin/pairing` issues a pairing code for a device
that cannot wait for an approval, for example while a flood on the household's shared address holds
every `startPairing` slot (#362, #555), and `#/admin/scan` rescans every library and shows the run
until it ends (#11).

## What's in here

| Path | |
|---|---|
| `AdminPairingView.tsx` | `AdminPairingView({ state, onAdminTokenChange, onDeviceNameChange, onIssue, onCopy, onDone })`: the stateless screen, a form or an issued code (#1007), drawn as the themed card of `ui/authScreen.css` (#1312). `groupsOfFour(code)` splits a code for reading. |
| `AdminPairingView.test.tsx` | The password and name fields, submitting and its guards, each error, the grouped code, the expiry `<time>`, the isolated name, Copy and Done, the always-present copy status, focus moving only on a status change, the Rescan library link in every state, and nothing stored or fetched. |
| `AdminPairingView.stories.tsx` | One story per state, both Copy outcomes and a right-to-left name. |
| `AdminPairingView.stories.test.tsx` | Renders every story and checks what each one promises. |
| `AdminPairingPage.tsx` | `AdminPairingPage({ client, clipboard?, now? })`: the container that calls `issuePairing`, drops the code at its expiry (re-checked when the tab becomes visible) and copies it, and forgets the admin token on Done. |
| `AdminScanView.tsx` | `AdminScanView({ state, onAdminTokenChange, onStart, onDone })`: the stateless rescan screen (#11): the token form, the running scan's counts in a status with an indeterminate progress bar beside it (#45), and the result, each library's counts with its name isolated, the unmatched total and the unmatched files behind a closed disclosure, each with a `How to fix:` hint when its reason is known, or the server's isolated reason for a failure. |
| `AdminScanView.test.tsx` | The region and the link to pairing, the password field and its absent `value` attribute, starting and its guards, both form errors, running with and without counts and its progress bar (indeterminate, outside the status, absent in every other state), completed and failed with their lists and isolates, the unmatched files' disclosure (order, library name, `No path given`, markup drawn literally, the truncation line, none when empty, a plain-text `How to fix:` line only for a known reason), Done, focus moving only on a status change, and nothing stored or fetched. |
| `AdminScanView.stories.tsx` | One story per state: the form, starting, both errors, running with and without counts, completed (also with a right-to-left name, with unmatched files, and with a truncated list of them), failed with and without a reason, and lost contact. |
| `AdminScanView.stories.test.tsx` | Renders every story and checks what each one promises, the progress bar in both running stories and in no finished one included. |
| `AdminScanPage.tsx` | `AdminScanPage({ client, pollMs? })`: the container that calls `startScan`, takes a 409 `scan_in_progress` as a scan already running, polls `getScanStatus` `pollMs` (1000 ms) after each answer until the run ends, backing off while polls fail and giving up after six in a row (#27), and forgets the admin token on Done. |
| `AdminScanPage.test.tsx` | Starting once, the 202 and the 409, each refusal's wording, the poll's timing and one-at-a-time rule, running counts, completed and failed ending the poll, a completed report's unmatched files reaching the view, transient poll failures and their back-off, its reset and lost contact after six, a 401 while polling, Done clearing the token, the focus, abort and timer clearing on unmount, and the token in neither the URL, storage, the console nor the page's HTML. |
| `isPast.ts` | `isPast(expiresAt, now)`: whether a code's expiry is reached on this browser's clock, true for an unparseable one; the one test the issue step and the visibility recheck share (#1395). |
| `isPast.test.ts` | Before, at and after the expiry, and an unparseable `expiresAt`. |
| `unmatchedHints.ts` | `unmatchedHint(reason)`: the `How to fix` hint for a scan's unmatched reason, matched on the server's exact text (then a lookalike reason's `INDEXED_SUFFIX`, then `FFPROBE_PREFIX`); undefined for a reason it does not know. |
| `unmatchedHints.test.ts` | A hint for every `Reason…` constant read out of the two Go `reasons.go` files (the drift guard, which also counts them and checks the ffprobe prefix in `media/errors.go`), the keep-this-copy hint for each Indexed variant, the ffprobe prefix, exact matching only, and the season-folder hint's wording. Runs in the Node environment, since it reads files. |
| `useUncontrolledToken.ts` | `useUncontrolledToken(token)`: the ref both views give their `Admin token` field. After every commit it sets the field's live `value` to `token` (null leaves it alone), never the `value` attribute, so the token stays out of the page's HTML (#23, #28). |
| `useUncontrolledToken.test.tsx` | The token in the live value and not the attribute, a changed token, null leaving the field alone, a remounted field synced again, and the ref reaching the field. |
| `AdminPairingPage.test.tsx` | Issuing once, each error and its wording, Copy with and without a clipboard, expiry on an injected clock and on the tab becoming visible again, Done clearing the token, the focus after Issue, Done and expiry, Copy announced through one status node, abort and listener removal on unmount, neither credential in the URL, storage, the console or the page once a code is shown, and the token out of the page's HTML straight after typing and after a refusal. |

## How it works

```
form ──Issue code──► form (issuing) ──issuePairing──► issued ──expiresAt passes──► form, "expired"
                            ├─ 401/403 ──► form, "not accepted"       │   (timer, or tab visible again)
                            └─ anything else ──► form, "try again"    └─ Done ──► form, token cleared
```

```
form ──Rescan library──► form (starting) ──startScan──► running ──getScanStatus every pollMs──► completed / failed ──Done──► form, token cleared
                               ├─ 409 scan_in_progress ──► running        ├─ network, 5xx ──► running, asked again, each wait doubled (≤ 30 s)
                               ├─ 401/403 ──► form, "not accepted"        ├─ sixth failure in a row ──► lost ──Done──► form, token cleared
                               └─ anything else ──► form, "try again"     └─ 401/403 ──► form, "not accepted"
```

`App` renders `AdminScanPage` on exactly `#/admin/scan`, outside the gate like the pairing screen.
`LibraryProvider` is mounted only around the library pages, so going back to the library after a
scan loads the listings afresh and new titles show without a reload.

`App` renders `AdminPairingPage` whenever the hash is exactly `#/admin/pairing`, paired or not:
the screen authorises with the admin token the operator types, through `ApiClient.issuePairing`
([`../api/README.md`](../api/README.md)), and never sends the device token. The new device enters
the code on its own pairing screen ([`../pairing/README.md`](../pairing/README.md)), which removes
the grouping spaces before it claims it.

## Design

- **Credentials live in component state only.** The admin token and the code are never put in the
  URL, storage or a log, and both go when the page unmounts. The route takes no parameters for that
  reason. The token field is a password field marked `new-password`, which password managers
  honour where they ignore `off`. The field has no `value` prop (see below), so the token is never
  in the page's HTML. Once a code is shown the form is unmounted, so the token is not in the page
  at all.
- **Done forgets the admin token** (#1291). The token stays in the page's state while a code is
  shown, and through an error or an expired code, so the operator can try again without retyping
  it. Done means the operator is finished, so it clears the token as well as the code: the form
  returns with an empty `Admin token` field and the next code needs the token typed again. The
  view's field is set from that state and the form is unmounted while a code is shown, so
  nothing else holds it. No idle timeout was added: the page holds the token only while it is open.
- **The code goes at its expiry.** A timer set for `expiresAt` (on an injectable clock) puts the
  form back with "expired", so a stale code is never on screen to be read out; its delay is capped
  at `MAX_TIMER_MS` from `../api/pairing.ts`, since a longer one would fire at once. Done drops it
  earlier, and an `expiresAt` already past, or unparseable, is never shown. A hidden tab's timers
  may be throttled, or held while the machine sleeps, so the timer can fire late; while a code is
  shown the page also listens for `visibilitychange` and, when the tab becomes visible, compares
  `expiresAt` with the clock again and shows the expired form at once if it has passed (#1291).
  The listener exists only while a code is shown and is removed when it goes or the page unmounts.
  The server refuses an expired code either way; this only keeps a dead one off the screen.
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
- **Neither admin token field has a `value` prop** (#11, #23). React copies a controlled input's
  value into its `value` attribute, and writes it again after each change event, past any effect
  that removed it, so for a moment after each keystroke the token would be in the page's HTML.
  Both views give React no `value` to copy: their field's ref comes from `useUncontrolledToken`
  (#28), which sets the live `value` property from the state after every commit instead, so the
  attribute is never written and the rule lives in one place. The hook owns the ref, since a write
  through a ref received as a prop is what `react-hooks/immutability` refuses.
- **A scan is followed, not fire-and-forget.** The next status request goes `pollMs` after the
  previous answer, never on a fixed beat, so a slow server never has two outstanding. A network
  error or a 5xx while polling says nothing about the scan, so it is shown as still running and
  asked again, but each failure in a row doubles the wait (2 s, 4 s, 8 s, 16 s, then 30 s at most
  with the default `pollMs`), and after six in a row the page stops asking and says "Lost contact
  with the server." with Done (#27): a tab left open on a server that is down would otherwise
  send an admin-authorised request every second, with no way out. A good answer resets the count.
  A refused admin token also stops the poll, and so does an `idle` answer: the server keeps the
  scan's state in memory only, so `idle` after a start means a restart lost the run, which ends as
  "Scan failed." with Done rather than a poll that never ends. A 409 `scan_in_progress` at the start is
  someone else's scan, which the operator watches end just the same, and that includes the
  server's own nightly rescan (`scan.schedule`, #44): a scheduled run shows on `#/admin/scan` like
  any other, and one that comes due while a scan started here is running is skipped, not queued.
  Every library is scanned,
  incrementally: choosing libraries, a full re-probe and `allowEmptyRoot` are out of scope (#11).
- **The progress bar is indeterminate** (#45). `ScanStatus` reports counts so far and the library
  being walked, but no total, so there is nothing for a bar to fill towards. A determinate bar
  would need the contract to carry one (the number of libraries and the index of the current one,
  or a library's file total once its walk has listed it), so it was left out to keep this a
  frontend-only change. While `running`, a native `<progress>` with no `value`, labelled "Scan
  progress", shows from the first render, before any counts arrive, so the page never looks idle
  on a phone. It sits beside the `role="status"` line, not inside it. It never changes, so it
  announces nothing, and the status line remains what a screen reader hears on each poll. Its
  sliding segment (`.auth-card__progress` in `ui/authScreen.css`) stands still, partly filled,
  under `prefers-reduced-motion`. It goes with the running state, so completion, failure and lost
  contact replace it with their result.
- **A completed scan names its unmatched files.** The report already carries them
  (`ScanReport.unmatched`, up to 500, with `truncated` when the server cut the list), so this
  needed no contract change. They sit behind a native `<details>` ("Show unmatched files"), which
  starts closed: a library with hundreds of extras would otherwise push Done far down the card, and
  the disclosure needs no state in a view that holds none. Each item gives the library's name
  (looked up from the report's own libraries, left out for an id it does not list), the path, and
  the reason on a muted line below. Path, reason and name are all drawn through `IsolatedText`,
  because whoever writes to the share picks the file names. An empty path reads "No path given":
  the server sends one both for a condition of a whole root and for a path outside its root that
  nothing safe could name, so the label claims neither and the reason says which. The list keeps the
  report's order, which ranks security-relevant reasons first, so it is never sorted. When the list
  was cut, a line says "Showing the first N of M.", with M taken from the uncapped `unmatchedCount`.
  `seenAt` is not shown. The failed state does not
  list its unmatched files.
- **Each unmatched reason says how to fix it, from the client.** The server's reason says what went
  wrong in its own terms, "no season folder above the file", and not what to do about it. Under it,
  `unmatchedHints.ts` adds a plain-text "How to fix:" line, for example that a season folder must
  be named like `Season 1` or `Staffel 1` (a `1st Season` folder is not read) or the file must carry
  a season tag. The contract calls `reason` prose, not an enumeration, so the table is matched on
  the exact text with a quiet miss: a reason it does not know shows alone, and nothing breaks.
  Server-side reason codes would be sturdier, but would need a contract change. Instead, the
  table's test reads `server/internal/naming/reasons.go` and `server/internal/scanner/reasons.go`
  and fails when any `Reason…` constant has no hint, and both files say so in their headers, so a
  reworded reason cannot drop its hint unnoticed. A lookalike reason's `…Indexed` variant (the copy
  the library plays) gets "keep this one" instead of its base hint. ffprobe's own refusals, the one
  reason built at run time, are matched by their fixed prefix.
- **The server's reason for a failed scan is shown isolated.** It can quote a library's configured
  name or path, so it goes through `IsolatedText`, like each library's name.
- **No QR code.** It would need a dependency, and the code is short enough to read out.
- **Stateless view, container owns the lifetime**, as in [`../pairing/`](../pairing/README.md).
  The view's one ref of its own records where it last put the focus; nothing it draws depends on
  it.

## Not covered here

Approving a device's own pairing attempt is the Home Assistant user's page, `#/approve`
([`../approve/README.md`](../approve/README.md)). Listing or revoking devices has no screen yet. The
`issuePairing` call is in [`../api/README.md`](../api/README.md).
