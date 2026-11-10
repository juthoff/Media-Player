# The player

Plays one library item in the browser's own `<video>` element, with a subtitle menu that remembers
the viewer's choice for the next title. The audio-language menu of #610 is still to come.

## What's in here

| Path | |
|---|---|
| `Player.tsx` | `Player({ title, streamUrl, onError?, onLoaded?, startAt?, resume?, subtitles? })`: the title as text and a `<video>` on the signed URL, reporting media errors and resuming at `startAt`; with `subtitles`, the subtitle menu and one `<track>` on the loaded Blob URL. |
| `Player.test.tsx` | The `<video>` attributes, the title rendered as text, the URL never logged or stored, the error, seek and resume hooks, and the subtitle menu and `<track>`. |
| `SubtitleMenu.tsx` | `SubtitleMenu({ tracks, selected, onSelect })`: a labelled `<select>` of Off and every track, unavailable ones disabled with their reason; nothing for a title without subtitles. |
| `SubtitleMenu.test.tsx` | Options, order and labels, disabled tracks, the selected value, `onSelect`, and an untrusted title shown as text. |
| `SubtitleMenu.stories.tsx` | `NoTracks`, `SeveralTracks`, `UnavailableTracks`, `RememberedPreference`, and the shared `FIXTURE_SUBTITLE_TRACKS`. |
| `SubtitleMenu.stories.test.tsx` | Renders every story: the story names, each state's options, nothing stored. |
| `subtitleChoice.ts` | Pure rules: `isNonEmpty`, `isSelectable`, `initialSubtitle(tracks, preference)` and `subtitleLabel(track)`. |
| `subtitleChoice.test.ts` | Each selection rule and each label part, including a language `Intl.DisplayNames` refuses. |
| `subtitlePreference.ts` | `readSubtitlePreference` and `writeSubtitlePreference` on `localStorage` key `media-player.subtitle-language`: `off` or a language tag. |
| `subtitlePreference.test.ts` | Round trip, `off`, the empty and missing cases, and storage that throws. |
| `useSubtitle.ts` | `useSubtitle(client, tracks)`: the first choice, remembering a new one, and the chosen WebVTT fetched with the token into a Blob URL, revoked and aborted when the choice moves on. |
| `useSubtitle.test.ts` | The hook against a deferred fake client and stubbed `URL.createObjectURL`: choice, preference, Blob, revoke, abort, failure, unmount. |
| `Player.stories.tsx` | The workshop stories `Default`, `LongTitle` and `UntrustedTitle`, all on the fixture `FIXTURE_STREAM_URL`. |
| `Player.stories.test.tsx` | Renders every story: one `<video>` on the story's URL, fixture URLs only, markup shown as text, nothing stored. |
| `usePlayback.ts` | `usePlayback(client, item)`: loads the title and a stream URL in parallel, renews the URL after a media error, and maps failures to `unpaired`, `not-found`, `not-playable` or `failed`. |
| `usePlayback.test.ts` | The state machine against a fake client: parallel load, renewal, the one-renewal cap, error mapping, abort on unmount and on an item change. |
| `PlayerPage.tsx` | `PlayerView({ state, subtitles? })`, the stateless rendering of each state, and `PlayerPage({ client, item })`, which feeds it from `usePlayback` and `useSubtitle`. |
| `PlayerPage.test.tsx` | Each state's markup, the media callbacks, and the page end to end: load, play, renew, a default subtitle shown and turned off, and no URL in storage or the console. |
| `PlayerPage.stories.tsx` | One story per state: `Loading`, `Playing`, `PlayingWithSubtitles`, `Renewing`, `FetchError`, `NotPlayable`, `Unpaired`, from fixture states. |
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
from there.

```
ready.subtitleTracks ──► useSubtitle ──initialSubtitle(tracks, readSubtitlePreference())──► selected
                              │                                                               │
                              └─► getSubtitle(id) ──► Blob(text/vtt) ──► blob: URL ──► <track src default>
SubtitleMenu ──onSelect──► select(position) ──► writeSubtitlePreference(language | "off")
```

`usePlayback` hands over the title's `mediaInfo.subtitleTracks` with the same array across a
renewal, so `useSubtitle` chooses once per title: the remembered language, else the file's default
track. It fetches the chosen file, makes a Blob URL, and revokes it (aborting a fetch still on its
way) when the choice moves on or the page goes. A choice in the menu is remembered for the next
title as the track's language, or `off`.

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
  `<track>`s ([ADR 0025](../../../docs/decisions/0025-authorise-subtitle-fetches-with-the-device-token.md)); audio switching will use `video.audioTracks`
  where the browser has it, which today means Safari.
- **Tracks are identified by position, not id.** A subtitle id is content-addressed, so two tracks
  with the same text share one (the contract). Only the chosen track is fetched, and one `<track>`
  is mounted, keyed on its Blob URL, because browsers do not reliably reload a `<track>` whose
  `src` changes.
- **The chosen track is switched on explicitly.** `default` only counts in the browser's automatic
  selection while the media loads, and Safari's "Automatic" caption setting may overrule it, so
  `Player` sets the mounted track's `mode` to `showing`. Safari's own caption button in the native
  controls can still switch tracks behind the menu's back; the menu then shows the last choice made
  in it, not what is on screen. Check a change here by eye in Safari.
- **A remembered language the title lacks means off**, not the file's default: the viewer chose a
  language, not whatever the file prefers. A plain track in that language wins over forced or SDH
  ones. A track without a language leaves the remembered choice alone.
- **Nothing is dropped silently.** A subtitle the server could not convert, or has not converted
  yet, is a disabled option that says why.

## Not covered here

The stream URL's lifetime and the range-serving rules are in the contract,
[`../../../contracts/openapi.yaml`](../../../contracts/openapi.yaml).
