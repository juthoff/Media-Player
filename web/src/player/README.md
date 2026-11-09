# The player

Plays one library item in the browser's own `<video>` element. It is the mount point for the
subtitle and audio-language menus of #610.

## What's in here

| Path | |
|---|---|
| `Player.tsx` | `Player({ title, streamUrl, onError?, onLoaded?, startAt?, resume? })`: the title as text and a `<video>` on the signed URL, reporting media errors and resuming at `startAt`. |
| `Player.test.tsx` | The `<video>` attributes, the title rendered as text, the URL never logged or stored, and the error, seek and resume hooks. |
| `Player.stories.tsx` | The workshop stories `Default`, `LongTitle` and `UntrustedTitle`, all on the fixture `FIXTURE_STREAM_URL`. |
| `Player.stories.test.tsx` | Renders every story: one `<video>` on the story's URL, fixture URLs only, markup shown as text, nothing stored. |
| `usePlayback.ts` | `usePlayback(client, item)`: loads the title and a stream URL in parallel, renews the URL after a media error, and maps failures to `unpaired`, `not-found`, `not-playable` or `failed`. |
| `usePlayback.test.ts` | The state machine against a fake client: parallel load, renewal, the one-renewal cap, error mapping, abort on unmount and on an item change. |
| `PlayerPage.tsx` | `PlayerView({ state })`, the stateless rendering of each state, and `PlayerPage({ client, item })`, which feeds it from `usePlayback`. |
| `PlayerPage.test.tsx` | Each state's markup, the media callbacks, and the page end to end: load, play, renew, and no URL in storage or the console. |
| `PlayerPage.stories.tsx` | One story per state: `Loading`, `Playing`, `Renewing`, `FetchError`, `NotPlayable`, `Unpaired`, from fixture states. |
| `PlayerPage.stories.test.tsx` | Renders every story: the story names, fixture URLs only, each state's markup, nothing stored. |

## How it works

```
PlayerPage ──usePlayback──► getMovie|getEpisode ┐
                        └─► createStreamUrl ────┴─► ready ──► <Player streamUrl> ──► <video src> ──range──► streamMedia
                                    ▲                                                    │
                                    └──────── renewing ◄── onMediaError(currentTime) ◄───┘ (403 after expiry)
```

`usePlayback` fetches the title and a signed URL and hands them to `PlayerView`, which renders
`Player`. The browser then issues its own range requests against `/stream/<token>`. When one of
those meets the 403 of an expired URL, the page sees only the `<video>` `error` event. `Player`
reports it with the position playback reached, and `usePlayback` fetches a fresh URL and resumes
from there. The track menus are not built yet.

## Design

- **Direct play only** ([ADR 0005](../../../docs/decisions/0005-direct-play-only.md)). No
  transcoding, no codec fallback, no media-source plumbing: the URL goes straight into `src`.
- **The stream URL is a short-lived credential.** It appears in the `src` attribute and nowhere
  else: never logged, never persisted. A test pins this. The stories therefore play a fixture path
  that is not `/stream/`-shaped and serves nothing; they check layout and text, not playback.
- **Renewal follows the error, not the clock.** Playback already in progress outlives the URL's
  `expiresAt` (the contract), so swapping `src` on a timer would interrupt a film for nothing. A
  media error triggers one renewal, which resumes playback only if the video was playing. Three
  guards end in `failed` instead, so a file that will not play cannot loop on fresh URLs: a decode
  error (`MediaError` code 3), a second error before the renewed URL's metadata loads, and an error
  within a second of the previous renewal's position. `PlayerView` renders the same tree while
  renewing, so the `<video>` element survives the swap.
- **`PlayerView` is stateless** so the workshop shows every state from fixture data with no client
  and no request; `PlayerPage` is the thin container that adds `usePlayback`.
- **`playsInline`** keeps iOS Safari from forcing fullscreen on play, and **`preload="metadata"`**
  fetches duration and dimensions rather than starting to buffer the film.
- **The title is untrusted** — it comes from a filename — so it is rendered as React text, never as
  HTML.
- **Track selection is the player's job alone**
  ([ADR 0019](../../../docs/decisions/0019-select-tracks-in-the-player-and-convert-subtitles-once-at-scan-time.md)):
  the stream URL is the same for every audio and subtitle
  track. Subtitles arrive through `getSubtitle` with the device token and are attached as Blob URL
  `<track>`s ([ADR 0025](../../../docs/decisions/0025-authorise-subtitle-fetches-with-the-device-token.md)); audio switching uses `video.audioTracks`
  where the browser has it, which today means Safari.

## Not covered here

The stream URL's lifetime and the range-serving rules are in the contract,
[`../../../contracts/openapi.yaml`](../../../contracts/openapi.yaml).
