# The player

Plays one library item in the browser's own `<video>` element. It is the mount point for the
subtitle and audio-language menus of #610.

## What's in here

| Path | |
|---|---|
| `Player.tsx` | `Player({ title, streamUrl })`: the title as text and a `<video>` on the signed URL. |
| `Player.test.tsx` | The `<video>` attributes, the title rendered as text, and the URL never logged or stored. |
| `Player.stories.tsx` | The workshop stories `Default`, `LongTitle` and `UntrustedTitle`, all on the fixture `FIXTURE_STREAM_URL`. |
| `Player.stories.test.tsx` | Renders every story: one `<video>` on the story's URL, fixture URLs only, markup shown as text, nothing stored. |

## How it works

```
createStreamUrl ──► { url: /stream/<token> } ──► <Player streamUrl> ──► <video src> ──range──► streamMedia
```

The caller fetches the signed URL and passes it in; the component renders only. The browser then
issues its own range requests against `/stream/<token>` for seeking. Fetching the URL, renewing it
once it expires, and the track menus are not built yet.

## Design

- **Direct play only** ([ADR 0005](../../../docs/decisions/0005-direct-play-only.md)). No
  transcoding, no codec fallback, no media-source plumbing: the URL goes straight into `src`.
- **The stream URL is a short-lived credential.** It appears in the `src` attribute and nowhere
  else: never logged, never persisted. A test pins this. The stories therefore play a fixture path
  that is not `/stream/`-shaped and serves nothing; they check layout and text, not playback.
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
