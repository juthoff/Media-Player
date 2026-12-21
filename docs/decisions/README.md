# Architecture decision records

One file per decision, numbered in the order they were taken. Each records the
context that forced a choice, the choice itself, the alternatives that were
rejected and why, and the consequences accepted along with it.

The first seven were taken during planning, before any code existed, and were
first written down as the rationale table in the [project README](../../README.md).
They are transcribed here in full so that the reasoning survives independently
of the README's summary.

[0008](0008-npm-workspaces.md) is different in kind. The rule it records was
already in force in `.npmrc` and [`architecture.md`](../architecture.md) before
the record was written; it transcribes an existing rule rather than settling a
new question. A record may postdate the rule it explains — what it may not do
is postdate it silently, which is why its **Status** carries both dates.
[0018](0018-match-closed-body-field-names-without-regard-to-case.md) is the same
kind: it gathers a decision first recorded in a code comment and the contract.

| # | Decision |
|---|---|
| [0001](0001-server-does-not-run-on-the-nas.md) | The server does not run on the NAS |
| [0002](0002-run-as-a-home-assistant-add-on.md) | Run as a Home Assistant add-on on a Raspberry Pi 4 |
| [0003](0003-write-the-server-in-go.md) | Write the server in Go, not TypeScript |
| [0004](0004-react-pwa-instead-of-native-ios.md) | Ship a React PWA instead of a native iOS app |
| [0005](0005-direct-play-only.md) | Direct play only — never transcode |
| [0006](0006-lan-only-plain-http.md) | LAN-only over plain HTTP |
| [0007](0007-openapi-as-the-shared-contract.md) | OpenAPI is the contract shared across all clients |
| [0008](0008-npm-workspaces.md) | Use npm workspaces, never pnpm or yarn |
| [0009](0009-refuse-to-start-rather-than-boot-a-doubtful-index.md) | Refuse to start rather than boot a doubtful index |
| [0010](0010-image-ids-are-the-capability.md) | A thumbnail's own id is its capability |
| [0011](0011-tombstone-and-reap-vanished-media-files.md) | Tombstone a vanished file and reap it after 30 days |
| [0012](0012-keep-the-image-id-as-the-cache-filename.md) | Keep the image id as the cached frame's filename |
| [0013](0013-reap-a-tombstoned-slot-holder-when-a-present-file-claims-it.md) | Reap a tombstoned slot holder when a present file claims its slot |
| [0014](0014-reap-the-oldest-tombstones-when-a-root-is-over-its-index-ceiling.md) | Reap the oldest tombstones when a root is over its index ceiling |
| [0015](0015-seal-the-index-pools-once-open-has-filled-them.md) | Seal the index pools once Open has filled them |
| [0016](0016-metadata-comes-from-sidecars-not-the-network.md) | Metadata comes from sidecar files, not the network |
| [0017](0017-answer-only-to-host-names-public-dns-cannot-produce.md) | Answer only to host names public DNS cannot produce |
| [0018](0018-match-closed-body-field-names-without-regard-to-case.md) | Match closed-body field names without regard to case |
| [0019](0019-select-tracks-in-the-player-and-convert-subtitles-once-at-scan-time.md) | Select tracks in the player; convert text subtitles to WebVTT once, at scan time |
| [0020](0020-read-bare-number-season-folders-behind-an-opt-in.md) | Read bare-number season folders behind a per-library opt-in |
| [0021](0021-embedded-tags-take-precedence.md) | A file's own tags take precedence over its sidecar and its path |
| [0022](0022-route-titles-by-their-embedded-media-kind.md) | A file's embedded media kind decides whether it is a film or an episode |
| [0023](0023-genres-are-a-list-read-from-the-tag-then-the-sidecar.md) | Genres are a list, read from the file's tag and then its sidecar |
| [0024](0024-fall-back-to-tvshow-nfo-genres-when-no-episode-carries-any.md) | Fall back to a series' tvshow.nfo genres when no episode carries any |
| [0025](0025-authorise-subtitle-fetches-with-the-device-token.md) | Authorise subtitle fetches with the device token |
| [0026](0026-keep-the-device-token-in-localstorage.md) | Keep the web client's device token in localStorage |
| [0027](0027-bind-a-pairing-claim-to-the-literal-source-address.md) | Bind a pairing claim to the literal source address, dual-stack included |
| [0028](0028-convert-eia-608-closed-captions-to-webvtt.md) | Convert eia_608 closed captions to WebVTT |
| [0029](0029-attribute-pairing-through-an-explicitly-trusted-proxy.md) | Attribute pairing through an explicitly trusted proxy |
| [0030](0030-ignore-install-scripts.md) | Run no dependency install scripts |
| [0031](0031-serve-the-web-client-outside-the-contract.md) | Serve the web client outside the contract, from the fallback route |
| [0032](0032-resolve-client-urls-against-the-page-directory.md) | Resolve the client's URLs against the directory it was served from |
| [0033](0033-run-media-children-as-an-unprivileged-uid.md) | Run the ffprobe and ffmpeg children as an unprivileged uid; the server stays root |
| [0034](0034-pin-the-go-toolchain.md) | Pin the Go toolchain to an exact patch release in `go.mod` |
| [0035](0035-keep-the-memlimit-trampoline-in-go.md) | Keep the memlimit trampoline in Go |
| [0036](0036-model-the-web-client-on-a-streaming-service-ui.md) | Model the web client's design and controls on a streaming-service UI (Netflix) |
| [0037](0037-order-progress-writes-by-client-time.md) | Order progress writes by the client's sample time |
| [0038](0038-acquire-device-tokens-through-the-device-grant-with-home-assistant-approvers.md) | Acquire every device token through the device grant, with Home Assistant users as approvers |
| [0039](0039-a-home-assistant-user-has-no-device.md) | A Home Assistant user authorised through Ingress has no device |
| [0040](0040-believe-the-home-assistant-identity-only-from-proxies-listed-for-it.md) | Believe the Home Assistant identity only from proxies listed for it |
| [0041](0041-continue-watching-offers-a-series-once-and-moves-on.md) | Continue watching offers a series once, moves on to the next episode, and borrows its cover |
| [0042](0042-the-series-button-follows-an-episode-left-at-zero.md) | Follow an episode left at 0 on the series' button, and accept one same-second tie |
| [0043](0043-read-season-posters-and-compose-them-into-covers.md) | Read a season's poster file and compose it into a 16:9 cover |
| [0044](0044-read-a-series-poster-as-the-series-image.md) | Read a series' poster file as the series' image, and as the cover of a season without its own |
| [0045](0045-a-series-shows-its-current-seasons-cover.md) | A series shows the cover of the season the household is in, and stores its first season's when it has no poster of its own |
| [0046](0046-a-series-card-is-portrait-and-shows-the-poster.md) | A series card is portrait and shows the poster, composed a second time as a 2:3 picture with nothing around it |
| [0047](0047-every-title-card-is-a-portrait-cover.md) | Every title card is a portrait cover: a film reads its own poster, sidecar before embedded art, and every row and grid is portrait |

## Writing a new one

Copy the section headings from any existing record:

```markdown
# NNNN. Title in the imperative

## Status
## Context
## Decision
## Alternatives considered and rejected
## Consequences
```

Number sequentially and never renumber. Nothing already written in an accepted
record is rewritten or deleted; a record only grows, and only in two places —
its **Status** section, which may gain a sentence, and a `## Corrections`
section at the end. Everything between them stays as it was accepted. Three
things can happen to a record afterwards, and all of them add rather than
replace:

- **The decision no longer holds.** It gets a new record that supersedes it;
  both then carry a line in their **Status** section pointing at the other.
- **The decision holds, and a later question turns on what it settled.** It
  gets a new record that extends it — the older one keeps its argument intact
  and gains one sentence in **Status** naming the extension, and the newer one
  says what it is extending and that the older still stands.
  [0010](0010-image-ids-are-the-capability.md) and
  [0012](0012-keep-the-image-id-as-the-cache-filename.md) are the worked pair.
- **The decision holds, but something the record states as fact turned out not
  to be true.** It keeps its number and its text and gains a `## Corrections`
  section at the end.

## Correcting one

Which of the two applies is decided by what went wrong, not by how much of the
record is affected. If the choice itself has been overtaken, the record is
superseded. If the choice still stands and what failed is a claim the record
makes about the world around it — a path that has since moved, a tool that
turned out to work differently, a guard described more broadly than it was
built — the record is corrected. The bar is that the claim is false, not that
it is loose: a record is an argument, not a specification, and correcting every
imprecise phrase would bury the ones that matter.

Corrections are appended, never merged in. The record's own argument — Context,
Decision, Alternatives, Consequences — stays exactly as it was accepted, wrong
sentences included: it is what was believed at the time, and someone tracing
why the code looks the way it does is better served by the claim plus a dated
retraction than by a tidy text that was never true. A new record therefore
never starts with a Corrections section; it grows one only if it needs one.

The section goes last, after **Consequences**. One paragraph per dated round of
corrections — the date, the issue that found them, and what still stands — then
one bullet per falsified claim, each quoting what the record says before
stating what is true and where to check it:

```markdown
## Corrections

Corrected YYYY-MM-DD for
[#NN](https://github.com/juthoff/Media-Player/issues/NN). The decision above
stands: <what is still true>. <N> statements of fact in it do not.

- **<What the record says.>** <What is true, and where it can be checked.>
```

A corrected record says so in its **Status** section as well, in one sentence,
so a reader who stops at the top is not left with the version that was wrong.
[0007](0007-openapi-as-the-shared-contract.md) is the worked example.
