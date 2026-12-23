# The player

Plays one library item full-viewport in a `<video>` element under the client's own controls
([ADR 0036](../../../docs/decisions/0036-model-the-web-client-on-a-streaming-service-ui.md),
#1308): an overlay with Back and the title line, play and ten-second skips, a scrubber, volume,
full screen and an Audio & subtitles panel holding a subtitle menu and, where the browser can
switch audio tracks, an audio-language menu, each remembering the viewer's choice for the next
title. The keyboard drives all of it.

## What's in here

| Path | |
|---|---|
| `Player.tsx` | `Player({ title, context?, streamUrl, onError?, onLoaded?, startAt?, resume?, subtitles?, audio?, onSample?, next?, onLeave?, fullscreenOnPlay?, reconnecting? })`: the full-viewport stage, the `<video>` `useSharedVideo` hands it (in the provider's host beneath the stage, or its own attached while it is mounted; without native controls, on the signed URL) and the `PlayerOverlay` over it, fed from the element's events through `useMediaListeners`; the controls, the keyboard shortcuts, auto-hide, full screen of the document element (Safari's own player on an iPhone; on a phone or tablet already entered by the tap that opened the title, else by the first play, and leaving it leaves the player), a click on the video (mouse: play/pause; touch: show or hide the controls), one polite announcer, media errors, playing a title as it opens (#53) and resuming at `startAt`; with `subtitles`, one `<track>` on the loaded Blob URL; with `audio`, the chosen `audioTracks` entry enabled, and the audio menu offered when the browser's list lines up; with `onSample`, the progress samples; with `next`, the Next episode link and the Up next card from `UP_NEXT_LEAD_SECONDS` (20) before the end, either of which replaces the player's history entry; Back and the last Escape hand the Back route to `onLeave`, or replace the entry with it without one; while the video waits for data, or with `reconnecting`, the overlay's buffering spinner, and `Buffering…` announced once a wait has lasted `BUFFERING_ANNOUNCE_MS` (2 s) (#61). It composes `useAudioSwitch`, `useFullscreen`, `useAutoHide`, `usePressIntent`, `usePlayerKeys`, `useProgressSampler` and `useStallWatch`, takes its element commands from `mediaControls` and its mirrored state from `mediaStateOf`, started at `initialMediaOf`, and re-exports the type `PlayerAudio`, defined in `useAudioSwitch.ts`. |
| `Player.css` | The black stage filling the viewport, the video's host and the letterboxed video, the idle cursor, and the subtitle-failure notice. |
| `sharedVideo.tsx` | `SharedVideoProvider({ children })`, one `<video>` for every player mounted beneath it, which `App` keeps around the play route (#108) and which loses its signed `src` (removed, then `load()`) once the provider unmounts, after every player's `unmount` sample (#121); `useReleaseSharedVideo()`, which takes that `src` off as its caller mounts, for the play route's error alert (#129); `useSharedVideo()`, the provider's element, or one of the component's own outside a provider; `useVideoPlacement(element, host)`, which shows the provider's host while a player is mounted and pauses the element as it leaves, or attaches a player's own element to `host`, and says which (#120); and `useMediaListeners(element, handlers)`, the media events of an element React did not render, bound in a layout effect to the latest handlers, each called with no arguments. |
| `sharedVideo.test.tsx` | `useMediaListeners` calling the latest handler, with no arguments, and removing its listeners on unmount, and `useSharedVideo`'s element: one per component outside a provider, with the player's class and attributes and no `src`, and one for every component under a provider; and the provider's unmount taking the stream URL off its element and reloading it once, at once, with no timer left (#121); `useReleaseSharedVideo` clearing and reloading an element that holds a URL once, leaving one without and a caller outside a provider alone, and leaving the provider's unmount nothing to reload (#129); and the provider's own host holding its element and parked with no player, and `useVideoPlacement` placing an element not the provider's as outside one, keeping the host shown by a count while a second player stays, and under `StrictMode` (#120). |
| `Player.test.tsx` | The `<video>` attributes, the title rendered as text, the URL never logged or stored, the error, seek and resume hooks, a stall handed to the latest `onError` as `stalled` after `STALL_RENEW_MS` (#56), the buffering spinner following `waiting` and the events that end a wait (a moved `timeupdate` and `loadstart` among them, #63), never shown for `stalled`, no stall handed on after a media error, shown while `reconnecting`, and `Buffering…` announced only for a wait that lasts and taken back when it ends, a media error ending a wait, a second `waiting` not restarting the delay, no timer left by an unmount mid-wait and another announcement kept (#61), a title playing as it opens and a refused autoplay kept quiet, with no full screen asked for, the subtitle `<track>` and menu, the audio menu against a stubbed `audioTracks`, the overlay fed from media events, every control, full screen in each kind of browser, entered by the first play and its end leaving the player on a phone or tablet, every shortcut and where it is ignored, auto-hide with fake timers, a mouse click on the video toggling play and a touch or pen tap only showing or hiding the controls, the announcer, when the panel exists, the progress samples, and the Next episode link, the Up next card's timing, countdown, hand-over, dismissal and announcement, the card hidden under the open panel and counting on, the overlay's Next episode handing over only inside the Up next window, and Escape peeling the panel, the card, full screen and the player one per press, and leaving through `onLeave` or, without it, by replacing the entry, as the next episode always does; and, under a `SharedVideoProvider`, the provider's element played on, left in the provider's host, parked, paused once and with its `src` on unmount, and played again by the next player, never out of the page at a hand-over, the stage hosted and its own host empty but still the press surface, and outside a provider an element of the player's own attached and removed (#120), and a player replaced in one commit sampling its own position before the next URL reloads the element (#108), and the overlay drawing the element's mute and volume from the first render, not its old position or length (#123), and the provider's unmount clearing and reloading the element only after the player's `unmount` sample read its position, never at a hand-over (#121). |
| `PlayerOverlay.tsx` | `PlayerOverlay(props)`: the stateless controls — Back (a click goes to `onBack` instead, given one), the title line (`Series · S2:E4 · Episode`), play or pause and the ten-second skips, the scrubber with its buffered range and time as text, elapsed and remaining, mute and volume, Next episode (given `nextHref`; a click goes to `onNext` instead, given one), full screen, and the Audio & subtitles panel; with `buffering`, a decorative spinner ring beside the controls, which stays when they fade (#61). |
| `PlayerOverlay.css` | The gradient top and bottom bars, the centre buttons, the drawn track under an invisible range input, the panel card, the fade when idle, the buffering ring turning around the play button, still under reduced motion, and the narrow layout. |
| `PlayerOverlay.test.tsx` | Every control's name, value, value text and callback, the heading's parts and isolation, the clamped widths, the panel's wiring, Next episode's click going to `onNext` given one and left to the link without, Back's to `onBack` likewise, a Cmd, Ctrl, Shift or Alt click on either left to the link regardless, the buffering spinner drawn beside the controls, hidden from assistive technology and in sight while they are hidden, and statelessness. |
| `PlayerOverlay.stories.tsx` | `Visible`, `Hidden`, `Buffering`, `Paused`, `PanelOpen` and `Episode`, over a stand-in frame. |
| `PlayerOverlay.stories.test.tsx` | Renders every story: the story names, each state, nothing stored. |
| `nextEpisode.ts` | `NextUp`, what the player offers to play next, and `toNextUp(episode, imageUrl)`: that offer for an episode — title, `S2:E4`, play route and frame. Which episode comes next is `nextEpisode`, in `../library/episodeChain.ts`. |
| `nextEpisode.test.ts` | `toNextUp`'s offer: with a frame, without one, an id percent-encoded beside an untrusted title, and a frame the client refuses. |
| `useNextEpisode.ts` | `useNextEpisode(client, episodeId, seriesId)`: `getSeries` once the episode's series is known, the episode `../library/episodeChain.ts`'s `nextEpisode` names after it, and its `NextUp`; null for a movie, while loading and on any failure, which is never surfaced. |
| `useNextEpisode.test.ts` | The lookup against a fake client: the offer, none after the last episode, no request for a movie, quiet failures, aborts on unmount and on new ids, and no stale answer. |
| `NextEpisodeCard.tsx` | `NextEpisodeCard({ next, running, ended, onPlay, onDismiss, hidden? })`: the Up next region — frame, label, title, a ten-second countdown that holds while not running or while the tab is hidden, Play now, and Watch credits (Cancel once ended); with `hidden`, mounted and counting but out of sight. |
| `NextEpisodeCard.css` | The raised card in the lower right above the controls, the draining countdown bar, and `[hidden]` overriding its `display`. |
| `NextEpisodeCard.test.tsx` | The card's content, the countdown with fake timers, holding and resuming, one hand-over, Play now and a Cmd, Ctrl, Shift or Alt click on it left to the link, the dismiss button's two names, no timer left after unmount, and a hidden card counting on. |
| `NextEpisodeCard.stories.tsx` | `Counting`, `WithoutFrame`, `Ended`, `HiddenUnderPanel` (over the overlay with its panel open) and `UntrustedTitle`, on the player's stage. |
| `NextEpisodeCard.stories.test.tsx` | Renders every story: the story names, the frame or none, each button, the card hidden under the open panel, markup shown as text, nothing stored. |
| `playerKeys.ts` | `playerKeyAction(event)`: the shortcut a key names — Space/K, ←/→, ↑/↓, F, M, C, Escape — or none, and never with Alt, Control or Command held. |
| `playerKeys.test.ts` | Each key, both cases, modifiers, and keys that are not shortcuts. |
| `usePlayerKeys.ts` | `usePlayerKeys(handlers, wake)` (#1553): one document `keydown` listener for the player's life that wakes the controls on any key and hands the shortcut `playerKeyAction` names to the latest `PlayerKeyHandlers` — none from a field but Escape, no Space on a focused button, a held key repeating only seek and volume — preventing the default of a key it acts on. Two effects: keep the latest handler, then listen. |
| `usePlayerKeys.test.ts` | Each key reaching only its handler with its step, `wake` on every key, fields keeping their keys but Escape, Space left to a button but not a link, the default prevented only when acting, held keys repeating seek and volume only, modifiers ignored, the latest handlers after a rerender, and nothing after unmount. |
| `useFullscreen.ts` | `useFullscreen(video, onExit?)` (#1553), given the `<video>` element itself: whether the document element is the document's full-screen element, read at mount (a title opened by a tap on a phone or tablet arrives in it, #57) and following `fullscreenchange`; `onExit` told each time full screen ends, the document element leaving it or Safari's player closing (`webkitendfullscreen`), which `Player` leaves on on a phone or tablet (#30); whether the browser offers element full screen or (iPhone) only Safari's player for the video; `toggleFullscreen`, and `leaveFullscreen` for Escape, which says whether there was full screen to leave. It asks, leaves and tests through `../fullscreen.ts` (#76) and names no full-screen API of the document itself; Safari's `webkitEnterFullscreen` on the video is its own. Two effects: one keeps `onExit` current, one listens. Also the `WebkitVideo` type. |
| `useFullscreen.test.ts` | `fullscreenchange` to the document element, to another element and out; a hook mounted in full screen and that full screen ending; the listener removed on unmount; each kind of browser; the toggle entering, leaving, handing to Safari's player or doing nothing; refused requests swallowed; a browser that answers a request or an exit with no promise, or has no `exitFullscreen`, breaking neither the toggle nor `leaveFullscreen` (#76); `leaveFullscreen` with and without full screen; and `onExit` on each kind of exit only, both listeners removed on unmount, the latest callback called. |
| `mediaControls.ts` | `mediaControls(element, announce)` (#1553): the commands the controls and keys give the `<video>` element it is handed — play or pause, seek clamped to the length, skip, volume clamped to 0–1 (unmuting when audible), a volume step from 0 while muted, mute — each announced where the viewer should hear it. No state and no effect. |
| `mediaControls.test.ts` | Each command against a `<video>`: play and pause with a refused play swallowed, the seek and volume clamps, unmuting only when audible, a step from 0 while muted, mute, and each announcement's text. |
| `mediaState.ts` | `MediaState`, `INITIAL_MEDIA` and `mediaStateOf(video)` (#1553): what the overlay draws, read off the element after one of its events, lengths and positions through `seconds`; whether it waits for data is not in it, since only the element's events say so and `useStallWatch` reads them (#63); `initialMediaOf(video)`, what a player starts from on an element it is handed, `INITIAL_MEDIA` with the element's own volume and mute, which carry across a run of episodes (#123); and `bufferedEnd(video)`, the end of the buffered range around the position, else of the last one. Pure. |
| `mediaState.test.ts` | The initial state; the buffered end with nothing buffered, around the position, on a range's edge and between ranges; every field read off an element, unknown and endless values as 0, and nothing else in the state; and the state a player starts from, an element's volume and mute alone, `INITIAL_MEDIA` for a fresh one. |
| `mediaSeconds.ts` | `seconds(value)`: a media element's `duration` or `currentTime` as a finite, positive number, or 0; what `Player` mirrors and `useProgressSampler` reports as the length. |
| `mediaSeconds.test.ts` | A positive finite value kept, and NaN, both infinities, zero and a negative number as 0. |
| `useAutoHide.ts` | `useAutoHide(active)`: whether the controls are shown, hiding them three seconds after the last `wake` while `active`, or at once on `hide` until the next wake. |
| `useAutoHide.test.ts` | The countdown, wake, inactive, toggling active, no timer left behind, `hide` while active and inactive, and stable `wake` and `hide`, with fake timers. |
| `usePressIntent.ts` | `usePressIntent(visible, togglePlay, hide)`: the six handlers that note the press before a click on the video or on an overlay bar's empty part, forget a cancelled one, and decide the click — play or pause for a mouse on the video, hide shown controls for a touch or pen tap. No effect; the two presses live in refs. |
| `usePressIntent.test.ts` | Each pointer type against shown and hidden controls on the video and on a bar, a click with no press, a press used once, forgotten presses, `visible` read at the press, the latest `togglePlay` and `hide`, and the two presses kept apart. |
| `AudioMenu.tsx` | `AudioMenu({ tracks, selected, onSelect, supported })`: a labelled `<select>` of every audio track, unplayable ones disabled with their reason; nothing when unsupported or with fewer than two tracks. |
| `AudioMenu.test.tsx` | Hidden states, options and labels, disabled tracks, the selected value, `onSelect`, and an untrusted title shown as text. |
| `AudioMenu.stories.tsx` | `SingleTrack`, `SeveralTracks`, `UnplayableTracks`, `RememberedPreference`, `Unsupported`, and the shared `FIXTURE_AUDIO_TRACKS`. |
| `AudioMenu.stories.test.tsx` | Renders every story: the story names, each state's options, nothing stored. |
| `audioChoice.ts` | Pure rules `isPlayable`, `initialAudio(tracks, preference)` and `audioLabel(track)`, which is `trackLabelBase` plus the channel layout, and the browser seam `browserAudioTracks(video)`, `enableAudioTrack(list, position)` and `enabledAudioTrack(list)`. |
| `audioChoice.test.ts` | Each selection rule, each label part, and the seam against fake lists. |
| `audioPreference.ts` | `readAudioPreference` and `writeAudioPreference` on `localStorage` key `media-player.audio-language`: a language tag. |
| `audioPreference.test.ts` | Round trip, the empty and missing cases, and storage that throws. |
| `useAudio.ts` | `useAudio(tracks)`: the first choice per title and remembering a new one. |
| `useAudio.test.ts` | Choice, preference, a new title re-choosing, and a stable `select`. |
| `useAudioSwitch.ts` | `useAudioSwitch(audio)`: keeps the browser's `audioTracks` list from the last metadata load, says whether it lines up with the server's (`aligned`), enables the chosen entry on every load (`onLoadedMetadata(element)`) and every new choice, and reports a track the browser's own picker enabled through `audio.onSelect`. Defines `PlayerAudio`, the `audio` prop's shape. |
| `useAudioSwitch.test.ts` | The hook against fake lists on a detached `<video>`: alignment, a list of another length or none left alone, the choice applied on load, on a new choice and on a second load, the `change` listener added, replaced and removed, a switch made outside the menu reported, and `audio` taken away and given back. |
| `languageMatch.ts` | `languageRank(trackTag, preference)` (exact, primary subtag, none), `languageName(tag)`, `trackLabelBase(track)` — the start both menus' labels share: the language or `Unknown language`, then ` — title`, then ` (forced)` — and `isNonEmpty(value)`, re-exported from `../ui/isNonEmpty.ts` for every player module. |
| `languageMatch.test.ts` | Each rank, case, missing tags, a tag `Intl.DisplayNames` refuses, and each part of the label's shared beginning, which ends at the forced marker for an audio and a subtitle track alike. |
| `SubtitleMenu.tsx` | `SubtitleMenu({ tracks, selected, onSelect })`: a labelled `<select>` of Off and every track, unavailable ones disabled with their reason; nothing for a title without subtitles. |
| `SubtitleMenu.test.tsx` | Options, order and labels, disabled tracks, the selected value, `onSelect`, and an untrusted title shown as text. |
| `SubtitleMenu.stories.tsx` | `NoTracks`, `SeveralTracks`, `UnavailableTracks`, `RememberedPreference`, and the shared `FIXTURE_SUBTITLE_TRACKS`. |
| `SubtitleMenu.stories.test.tsx` | Renders every story: the story names, each state's options, nothing stored. |
| `subtitleChoice.ts` | Pure rules: `isSelectable(track)`, `initialSubtitle(tracks, preference)` and `subtitleLabel(track)`, which is `trackLabelBase` plus the SDH marker. |
| `subtitleChoice.test.ts` | Each selection rule and each label part, including a language `Intl.DisplayNames` refuses. |
| `subtitlePreference.ts` | `readSubtitlePreference` and `writeSubtitlePreference` on `localStorage` key `media-player.subtitle-language`: `off` or a language tag. |
| `subtitlePreference.test.ts` | Round trip, `off`, the empty and missing cases, and storage that throws. |
| `useSubtitle.ts` | `useSubtitle(client, tracks)`: the first choice, remembering a new one, and the chosen WebVTT fetched with the token into a Blob URL, revoked and aborted when the choice moves on. |
| `useSubtitle.test.ts` | The hook against a deferred fake client and stubbed `URL.createObjectURL`: choice, preference, Blob, revoke, abort, failure, unmount. |
| `Player.stories.tsx` | The workshop stories `Default`, `LongTitle` and `UntrustedTitle`, all on the fixture `FIXTURE_STREAM_URL`. |
| `Player.stories.test.tsx` | Renders every story: one `<video>` on the story's URL, fixture URLs only, markup shown as text, nothing stored. |
| `usePlayback.ts` | `usePlayback(client, item, start?)`: loads the title and a stream URL in parallel, starts at the title's saved position unless it is finished or `start` is `begin`, renews the URL after a media error or a stall on an expired URL (#56), and maps failures to `unpaired` (only the server's own 401, code `unauthorized`; a proxy's 401 is `failed`, #1331), `not-found`, `not-playable` or `failed`. A loaded state carries the overlay's `context`: the name, an episode's series and `S2:E4`, and the Back route to the title's detail; and `runtimeSeconds`, the probed `mediaInfo.durationSeconds`. Re-exports the type `PlaybackItem`, defined in `../route.ts` beside the play route that carries it, for every player module. |
| `usePlayback.test.ts` | The state machine against a fake client: parallel load, the start position, the probed runtime, renewal, the one-renewal cap, error mapping (a proxy's 401 is `failed`, not `unpaired`), abort on unmount and on an item change; and, on a fixed clock (#56), a stall ignored before `expiresAt` and renewed after, the same-position guard giving way for an expired URL only a minute after the last renewal, the renewed and the new item's expiry counting, and an unparseable one as expired. |
| `repeatsLastRenewal.ts` | `repeatsLastRenewal(currentTime, previous, expired, msSinceLastRenewal)`: `usePlayback`'s same-position guard as a pure function (#60) — a failure within `SAME_POSITION_SECONDS` of the last renewal's position must not renew again, unless the URL has expired and `EXPIRED_RENEWAL_GAP_MS` has passed since that renewal. |
| `repeatsLastRenewal.test.ts` | No previous renewal, the same position and its one-second edge, and an expired URL excusing the guard only once the gap has passed. |
| `useProgressSampler.ts` | `useProgressSampler(element, playing, onSample)`: when the player samples the `<video>` element it is handed (#1309) — an `interval` sample every `PROGRESS_INTERVAL_MS` while playing, `hidden` as the tab is hidden or the page unloaded, `unmount` as the player is left — and `emitSample(reason)` for the samples `Player` takes after a media event. Nothing is reported before `markLoaded()`, and `onSample` is read through a ref, so a re-render restarts no timer. |
| `useProgressSampler.test.ts` | The hook on a detached `<video>` with fake timers: the interval and its restart, nothing before metadata, each reason, an unknown length as 0, no `onSample`, a new `onSample` without a restart, the hidden and `pagehide` samples, one `unmount` sample from its element, no timer or listener left, and a stable `emitSample`. |
| `useStallWatch.ts` | `useStallWatch(element, onStall)` (#56, #63), given the `<video>` element itself: the one place that decides when a `<video>` waits for data while meant to play. One listening effect returns that as a flag (raised by `waiting` while not paused) and reports the position of a wait (`waiting` or `stalled` while not paused) that lasts `STALL_RENEW_MS` (8 s), once per stall; `playing`, `pause`, `ended`, `emptied`, `loadstart`, `error` and a `timeupdate` that moved end both. `stalled` arms the timer without raising the flag. `Player` draws the spinner from the flag and hands a stall to `onError` with `stalled`. |
| `useStallWatch.test.ts` | The hook on a detached `<video>` with fake timers: the grace period, one call, no restart on a second `waiting`, each disarming event, a `timeupdate` that did not move, nothing while paused, `stalled` like `waiting`, unmount, and the latest `onStall`; and the flag: raised by `waiting` only, never by `stalled`, dropped by each ending event, `error` disarming the timer too, kept through an unmoved `timeupdate`, a run-out timer and a second `waiting`. |
| `useProgressRecorder.ts` | `useProgressRecorder(client, item, runtimeSeconds?)`: turns the player's `PlaybackSample`s into `upsertProgress` calls (#1309), clamped to the shorter of the element's length and the probed runtime (#1333), `completed` only at the end, one ordinary request at a time with only the latest kept and aborted after `PROGRESS_TIMEOUT_MS` (10 s), and the hidden and unmount samples sent at once with `keepalive`, aborting the ordinary request on its way (#1332). Failures and aborts are dropped. |
| `useProgressRecorder.test.ts` | Each reason's request, clamping to the element's length and to the probed runtime, the samples not worth sending, the single-in-flight rule, keepalive overtaking, failures that neither retry nor escape, a new item, and, on fake timers, the timeout and the keepalive abort. |
| `PlayerPage.tsx` | `PlayerView({ state, subtitles?, audio?, onSample?, next?, onLeave? })`, the stateless rendering of each state, the player `reconnecting` while renewing (#61) and the error alert releasing the shared video's stream URL (#129), and `PlayerPage({ client, item, start?, onLeave? })`, which feeds it from `usePlayback`, `useSubtitle` and `useAudio` and records progress through `useProgressRecorder`. |
| `PlayerPage.test.tsx` | Each state's markup, the media callbacks, and the page end to end: load, play as it opens, renew (not playing again after a pause), a video stalled on an expired URL renewed and played on (#56), a default subtitle shown and turned off, a remembered audio language enabled, resume and start over, a progress PUT that never carries the stream URL and fails quietly, the ended PUT clamped to the probed runtime, and no URL in storage or the console; and, on a shared video, the stream URL taken off the element once a decode error, a failed renewal or a hand-over's failed next episode shows the alert, after the `unmount` sample read the real position, and never at a hand-over that loads (#129). |
| `PlayerPage.stories.tsx` | One story per state: `Loading`, `Playing`, `PlayingWithSubtitles`, `PlayingWithAudio`, `Renewing` (with the buffering spinner), `FetchError`, `NotPlayable`, `Unpaired`, from fixture states. |
| `PlayerPage.stories.test.tsx` | Renders every story: the story names, fixture URLs only, each state's markup, nothing stored. |

## How it works

```
PlayerPage ──usePlayback──► getMovie|getEpisode ┐
                        └─► createStreamUrl ────┴─► ready ──► <Player streamUrl> ──► <video src> ──range──► streamMedia
                                    ▲                                                    │
                                    └──────── renewing ◄── onMediaError(currentTime) ◄───┘ (403 after expiry:
                                                                                          error, or 8 s stalled)
```

`usePlayback` fetches the title and a signed URL and hands them to `PlayerView`, which renders
`Player`. The browser then issues its own range requests against `/stream/<token>`. When one of
those meets the 403 of an expired URL, the page sees either the `<video>` `error` event or, in
some browsers, nothing but a video waiting for data (#56). `Player` reports either with the
position playback reached, the second through `useStallWatch` once it has waited eight seconds,
and `usePlayback` fetches a fresh URL and resumes from there.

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

```
ready.audioTracks ──► useAudio ──initialAudio(tracks, readAudioPreference())──► selected
<video> loadedmetadata ──► useAudioSwitch: audioTracks.length === tracks.length? ──yes──► enable [selected], show AudioMenu
AudioMenu ──onSelect──► select(position) ──► writeAudioPreference(language) ──► useAudioSwitch: enable [position]
```

`useAudio` chooses once per title, the same way: the remembered language, else the file's default
track. `useAudioSwitch`, called by `Player`, does the switching. Each time the `<video>` loads
metadata, a renewed URL included, `Player` hands it the element: it checks the browser's
`audioTracks`, enables the chosen entry and turns the others off. It does this again on every new
choice.

```
<video> play, pause, timeupdate, durationchange, progress, volumechange ──► media state ──► <PlayerOverlay/>
<video> waiting (not paused) ──► useStallWatch's flag ──► spinner; after 2 s "Buffering…";  playing, pause, ended, emptied, loadstart, error, moved timeupdate ──► cleared
<PlayerOverlay/> buttons and sliders ──► video.play() / pause() / currentTime / volume / muted
document keydown ──► playerKeyAction ──► the same actions;  any input ──► useAutoHide.wake()
<video> pointerdown, click ──► usePressIntent ──mouse──► play / pause;  ──touch, pen──► controls shown? useAutoHide.hide() : (already woken)
```

`Player` mirrors the element's events into the state the overlay draws, and every control writes
back to the element rather than to that state, so the element stays the one source of truth.
`usePressIntent` holds the press before a click on the video or on an empty bar and decides what
that click does.

```
<video> playing ──every 10 s──┐
<video> pause, seeked, ended ─┼─► onSample({reason, positionSeconds, durationSeconds}) ──► useProgressRecorder
pagehide, tab hidden, unmount ┘                                                              │
                         PUT /api/v1/progress/{type}/{id} ◄── one at a time, latest kept ◄────┘ (hidden/unmount: at once, keepalive)
```

`Player` decides when to sample, and only once metadata has loaded: `useProgressSampler` runs the
interval and takes the hidden and unmount samples, and `Player`'s pause, seeked and ended handlers
and the hand-over to the next episode take theirs through its `emitSample`. `useProgressRecorder`
decides what reaches the server. The next sample is never more than ten seconds away, so a failed request
is simply dropped. The stream URL is never part of a sample.

An ordinary request still unanswered after `PROGRESS_TIMEOUT_MS`, one sample interval, is aborted
and frees the slot at once, so a hung request never holds back the newer sample kept behind it
(#1332). A keepalive request overtakes: it aborts the ordinary request on its way and drops the kept
sample, since both carry an older position that could otherwise land after it and overwrite it. A
sample taken after it, once the tab is back, is newer and goes out as usual. An abort is a client-side
guarantee only: a request the server already received may still arrive after a newer one. So every
update carries `writtenAt`, the moment its sample was taken (not sent), and the server ignores a write
older than the one it holds (#1388): a late request can no longer put the position back.

The server refuses a position past the title's probed runtime with a 400, and a browser can report
a duration a fraction of a second longer than ffprobe did. So `PlayerPage` hands the recorder the
ready state's `runtimeSeconds`, and every position is clamped to the shorter of the two lengths
(#1333); otherwise the ended update would be refused and the title never marked finished. A runtime
that is not a positive finite number is ignored and the element's length alone applies. The
element's length still gates sampling: no update goes out before it is known.

```
episode ready ──context.seriesId──► useNextEpisode ──getSeries──► library/episodeChain nextEpisode() ──► toNextUp() ──► NextUp ──► <Player next>
<Player> 20 s before the end, or at ended ──► <NextEpisodeCard> ──10 s, or Play now──► onSample(ended) ──► replaceRoute(next.href)
```

For an episode, the page looks up its series and offers the episode after it: as Next episode in
the overlay, and as the Up next card near the end. The hand-over records the episode as finished
before it routes on (from the overlay's link only within the Up next window), and `App` keys the player by its item, so the next episode mounts afresh, on the same `<video>` (#108).

## Design

- **The client draws its own controls** (ADR 0036). The `<video>` has no `controls`, so keyboard
  and screen-reader access are the client's job: every control is a named button, link or range
  input, the scrubber's value is read as time, and actions are announced through one polite
  status that is always in the page (a status inserted already filled is often not read).
- **Hidden controls stay reachable.** Auto-hide only fades the overlay and hides the cursor; the
  controls keep their place in the tab order, any key or pointer move wakes them, and a focused
  control shows them. They never hide while paused or with the panel open.
- **A click on the video depends on the pointer** (#1327, ADR 0036). A mouse click plays or
  pauses. A touch or pen tap never does: it shows hidden controls (the stage's `pointerdown`
  wakes them) or hides shown ones through `useAutoHide`'s `hide`, since on touch the first tap is
  how the viewer reaches the controls. The click itself carries no reliable pointer type in every
  Safari, so the video's `pointerdown` notes the type, and whether the controls showed before it
  woke them, for the click that follows; a click with no press before it counts as a mouse click.
  `usePressIntent` keeps that press and the bars' own, and decides both clicks.
  A press the browser cancels (a touch that became a pan) is forgotten on `pointercancel`, so it
  cannot leak into a later click that has no press of its own (#1390).
  The handler sits on the element holding the `<video>`, whose siblings are the overlay and the Up next card, so a
  click on a control never reaches it. The overlay's middle lets pointers through to the video;
  its top and bottom bars do not while shown, so they hand the presses and clicks on their empty
  part to `Player` (`onEmptyBarPointerDown`, `onEmptyBarClick`): a touch or pen tap on a bar's empty
  part — its gradient or a wrapper, not a control, the title or the panel — hides shown controls as
  a tap on the video does, and a mouse click there does nothing (#1389). What counts as the empty
  part is decided in `PlayerOverlay`, by a selector beside the bars' own markup (#1396); a press or
  click on a bar's content reaches `Player` only as a press to forget (`onForgetBarPress`, with
  the browser's own `pointercancel`), so a click on a control never acts on an earlier press that
  got no click. A bar's press is kept apart from the video's, so neither reaches the other's click.
- **A field owns its keys.** Shortcuts are ignored while a slider, select or text field has focus,
  except Escape, and Space is left to a focused button, which it already activates. A link is
  not a button: Space does not follow it but scrolls the page, so on a focused link, as anywhere
  else outside a field, Space toggles play (#1325).
- **Escape steps out one level at a time:** the panel, then a showing Up next card (dismissed as
  its own button does, so the countdown stops and it stays away for this title, #1324), then full
  screen, then the player, to the title's detail.
- **The Up next card yields to the open panel** (#1336). Both sit above the controls on the
  right, so near the end of an episode they would overlap. While the panel is open the card is
  hidden (`hidden`, out of sight and out of the accessibility tree) but stays mounted: its
  countdown keeps running and the hand-over happens on time, as it would for a viewer who is not
  touching anything, and closing the panel brings the card back with the seconds that are left.
  Holding the countdown instead would let a panel left open keep an episode from ever handing
  over. It is still announced once when it comes due, panel open or not. So Escape with both
  closes the panel, which shows the card again, and a second Escape dismisses it.
- **Next episode counts the title finished only near its end** (#1335). Inside the Up next window
  (the card due: `UP_NEXT_LEAD_SECONDS` from the end, or ended) the overlay's link hands over as
  Play now does, recording `completed` before it routes on; the window is the card's due window
  whether the card was dismissed or sits hidden under the panel, since a viewer in the credits has
  watched the episode either way. Earlier, the link only moves on, so an episode skipped mid-film
  keeps its place as in progress. It stays a real link with its `href` (the overlay's `onNext`
  takes a plain click), so a middle-click or a new tab still works.
- **Leaving the player never pushes a history entry.** The next episode, by hand-over or by the
  link, replaces the player's entry, so a run of episodes takes one entry. Back and the last
  Escape go through `onLeave`, which `App` makes a `history.back()` when the player was opened from
  the title's detail it leads to, and a replace otherwise. Pushing the detail on top of the player
  made the detail's Close, which goes back, return to the player: the viewer could never get home.
  The Back link keeps its `href` for a middle-click.
- **On an iPhone, full screen is Safari's own player.** iOS has no element full screen, so the
  button calls `webkitEnterFullscreen` and Safari's native controls take over until it closes.
- **On a phone or tablet, playback starts in full screen** (#30, #57). The in-app view fills the
  viewport on every device, so on a small screen it is indistinguishable from full screen; there
  playback goes straight to full screen, and leaving full screen (the button, Escape, or the
  platform's own control, which on an iPhone closes Safari's player with `webkitendfullscreen`)
  leaves the player for its Back route, as Back does: the in-app view there is nothing to return
  to. A device counts as a phone or tablet (`isTouchDevice` in `../touchDevice.ts`) when its
  primary pointer is coarse, or it is an iPad behind a trackpad, a mouse or desktop mode (a Mac's
  platform with touch points, which a Mac has none of, or the platform name `iPad` itself, which
  mobile mode and browsers other than Safari report), or an Android device in desktop mode
  (touch points on an ARM Linux platform, which an ARM Chromebook with a touch screen shares and
  so counts too). A touch-screen Windows or x86 laptop stays a desktop, and the user agent is
  never read, since iPadOS sends a Mac's. An iPad older than iPadOS 16.4 has only the prefixed
  element full screen, which is not used: there the first pressed Play hands over to Safari's
  player, as on an iPhone.
- **Full screen is asked for in the tap that opens the title** (#57). A browser grants full
  screen only to a user gesture, and a title that plays by itself as it opens (#53) has no press
  on the video to ask from. So every link that opens the player (`../openInFullscreen.ts`) asks
  inside its own tap, before the player exists, and what goes full screen is the document
  element: it is there before the player and outlives it. `useFullscreen` follows that element,
  so a player mounted in full screen knows it, shows Exit full screen and leaves when it ends. It
  reads the state from the document each render (`useSyncExternalStore`) instead of mirroring it
  from events: a mirror misses a change that lands between a render and its listener, and the
  first pressed Play would then leave a full screen it took to be off. The stage is fixed to the
  viewport and fills it either way. `App` ends full screen when the player stops being what is
  shown (the route leaves play, or a 401 brings the pairing screen up over a play route), so
  neither the library nor a sign-in screen is left in it; a loading or failed title on a play
  route keeps it until the viewer goes back, and a hand-over to the next episode, which stays on
  a play route, keeps it too. Where the tap could not ask — an iPhone, whose full
  screen is Safari's player and needs the `<video>`; a direct link; a reload — the first pressed
  Play asks instead, once per title. A refused request leaves playback in the in-app view, which
  then stays. An exit after the video has ended does not leave, since Safari closes its
  own player at the end and the Up next card must still show. How it looks on each device is
  checked by eye. That the player's full screen is the document element's is one module's
  knowledge, `../fullscreen.ts` (#76): the links, `useFullscreen` and `App` ask, leave and test
  through it, so a browser that returns no promise is tolerated in one place.
- **Whether the audio menu shows is derived, not stored** (#1272). `useAudioSwitch` reads the
  element's list on every `loadedmetadata` and derives `aligned` in render; the menu shows while
  that list is as long as the server's. The switching stays in an effect, which sets no state.
- **`Player` composes seven hooks, and the order of their calls is the order of its effects.**
  React runs a custom hook's effects at the position of its call. So `useAudioSwitch` comes first
  (enable the chosen track, then listen for the browser's own switch), then the player's own
  subtitle-memory effect, `useFullscreen`'s `fullscreenchange` listener, `useAutoHide`'s
  countdown, `usePlayerKeys`' two keydown effects, `useProgressSampler` (keep the latest
  `onSample`, the interval, then the hidden and unmount samples), `useStallWatch` (keep
  the latest `onStall`, then listen), and last the player's own effect that announces a wait for
  data (#61). Moving a call moves its effects.
  `usePressIntent` has no effect; it is called once `visible`, `hide` and `togglePlay` exist.
- **What has no effect is not a hook** (#1553). The element commands (`mediaControls`) and the
  mirrored state (`mediaStateOf`) hold no state of their own and run nothing after render, so they
  are a plain function and a pure one: `Player` builds the commands each render, around its
  `<video>` element and its one announcer, and hands them to the overlay and to `usePlayerKeys`.
- **The Up next window stays in `Player`** (decided again for #1553). It is derived in render
  from the media state `Player`
  mirrors, and its three flags are written by the player's own media handlers: `ended` by play,
  ended and seeked, `loaded` by the metadata load, the dismissal by Escape as well as the card. Its
  announcement goes through the player's one status. A hook for it would take the position, the
  length and the announcer in and hand three setters back, with no effect or handler of its own.
- **Direct play only** ([ADR 0005](../../../docs/decisions/0005-direct-play-only.md)). No
  transcoding, no codec fallback, no media-source plumbing: the URL goes straight into `src`.
- **The stream URL is a short-lived credential.** It appears in the `src` attribute and nowhere
  else: never logged, never persisted. A test pins this. The stories therefore play a fixture path
  that is not `/stream/`-shaped and serves nothing; they check layout and text, not playback.
- **Opening a title plays it** (#53). The first `loadedmetadata` of a player, a fresh open from
  Play, Resume, Start over or the next episode (`App` keys the player by its item), seeks to
  `startAt` and calls `play()`; a later one, a renewed URL, plays only with `resume`. A browser may
  refuse autoplay without a user gesture (a direct link, a reload): the refusal is swallowed and
  logs nothing, and the video stays paused under its
  controls, which do not hide while paused, for the viewer to press Play. There is no muted
  fallback: a start without sound is a worse surprise than one press. The autoplay goes to the
  element, not through the controls' play, so it never asks for full screen, which a browser grants
  only to a press; on a phone or tablet the tap that opened the title has asked already (#57), and
  where it could not, the first pressed play still enters it (#30). How it
  behaves on each device is checked by eye.
- **A run of episodes plays on one `<video>`** (#108). WebKit (Safari, iPhone, iPad) lets an
  element play with sound without a press only once the viewer has started that very element; a
  new one is locked again. The Up next hand-over, on the countdown or on Play now, plays the next
  episode only after the route change, its load and its metadata, long after any press, so a
  fresh element opened it paused. So the player does not render its `<video>`: `App` keeps one
  `SharedVideoProvider` around the keyed `PlayerPage`, and each `Player` sets the `src` of the
  provider's element and pauses it as it leaves, so a finished episode never plays on under the
  next one's loading; its `src` stays, so the `unmount` sample still reads where it stopped. Leaving the play route drops the element, and takes the signed URL off it first
  (#121): a component the provider renders after its children removes `src` and calls `load()`
  in its clean-up, which React runs after the players' own, so that sample is taken before the
  reload resets the position. The play route's error alert takes the URL off too, as it mounts
  (#129, `useReleaseSharedVideo`): no player is mounted under an alert, so nothing needs the URL,
  and it would otherwise stay on the parked element until the viewer left the route. That holds
  for a hand-over whose next episode fails as well: the previous episode's URL is released at
  once rather than kept for a retry the page does not offer. The release is a passive effect,
  for the same reason: the failed player's `unmount` sample runs first. React wires media events only on elements
  it renders, so `useMediaListeners` binds them; the subtitle `<track>` goes in through a portal,
  and a press on the video lands on the player's own host. Muting to get around the policy is not
  an option: a start without sound is a worse surprise than one press.
- **The shared `<video>` never leaves the page during a run** (#120). On an iPhone, Safari's own
  full-screen player belongs to the element and closes when it is detached, which a player
  attaching and removing it at every hand-over did. So the provider renders a host of its own
  before its children, fixed to the viewport, and keeps the element in it from its first commit to
  its last; the player's stage lies over it, see-through (`player--hosted`), and the stage's own
  host stays, empty, as the press surface, so `usePressIntent` is untouched. While no player is
  mounted (the next episode is loading) the provider's host is parked: `visibility: hidden`, not
  removed, so the finished episode's last frame does not show under *Loading…*. A player outside
  a provider (the stories, most tests) still attaches an element of its own to its own host
  (`useVideoPlacement` does either). Whether Safari then really keeps its full-screen player open
  across the hand-over, and whether the parked host's `visibility` bears on it, is checked on a
  device, not by these tests (#30).
- **Renewal follows the element, not the clock.** Playback already in progress outlives the URL's
  `expiresAt` (the contract), so swapping `src` on a timer would interrupt a film for nothing. A
  media error triggers one renewal, which resumes playback only if the video was playing. Three
  guards end in `failed` instead, so a file that will not play cannot loop on fresh URLs: a decode
  error (`MediaError` code 3), a second error before the renewed URL's metadata loads, and an error
  within a second of the previous renewal's position. `PlayerView` renders the same tree while
  renewing, so the `<video>` element survives the swap.
- **A stall on an expired URL renews too** (#56). The server drops a stream that made no progress
  for two minutes (a browser that buffered far ahead, a pause), and the URL lives five, so the
  browser's next range request often meets a 403. Some browsers, Safari among them, answer that
  with `waiting` or `stalled` and never fire `error`, which left playback stopped for good.
  `useStallWatch` reports a video that has waited eight seconds while meant to play, and
  `usePlayback` renews on it only once the URL is past its `expiresAt`: a stall on a URL the server
  still accepts is a slow network, which a fresh URL cannot help. For the same reason the
  same-position guard gives way once the URL has expired: an expired URL explains its own failure,
  wherever playback stood. Expiry is judged by this device's clock against the server's
  `expiresAt` (`isPast` of `../ui/isPast.ts`, the test the admin page shares), so a device clock
  running well behind the server's delays a stall renewal by the difference, and one running well
  ahead makes every URL look expired. So that case cannot loop a
  file that fails at one spot on fresh URLs, the guard gives way only once a minute has passed on
  the device's own clock since the last renewal: elapsed local time does not depend on skew.
- **Waiting for data shows** (#61). A video that runs out of data while meant to play, or whose
  URL is being renewed, would otherwise sit on a frozen frame under controls that say it is
  playing, for up to the eight seconds a stall takes to be renewed. `useStallWatch` decides the
  wait in one place, for the spinner and the stall timer alike (#63): it begins on `waiting` while
  not paused and ends on `playing`, `pause`, `ended`, `emptied`, `loadstart`, `error` and a
  `timeupdate` that moved the position, since playback visibly moving again is no wait. The one
  deliberate difference is `stalled`, which arms the timer but shows no spinner: it also fires on
  a network idle while the buffer still plays. The overlay draws a spinner ring for the hook's
  flag and for `reconnecting` alike. The ring is a sibling of the controls, so it stays when they fade, and
  wider than the play button, so it never covers Pause. It fades in after 300 ms, so a quick seek
  does not flash it, and stands still under reduced motion. It is decorative: a screen reader
  hears `Buffering…` through the player's one status, and only once a wait has lasted two seconds
  (`BUFFERING_ANNOUNCE_MS`); the text is taken back as the wait ends, so the next one is heard
  again. A renewal is announced by `PlayerView`'s own `Reconnecting…`, not here. Check a change
  here by eye in Safari and Chrome.
- **`PlayerView` is stateless** so the workshop shows every state from fixture data with no client
  and no request; `PlayerPage` is the thin container that adds `usePlayback`.
- **`playsinline`** keeps iOS Safari from forcing fullscreen on play, and **`preload="metadata"`**
  fetches duration and dimensions rather than starting to buffer the film. Both are set as
  attributes where the element is created (`sharedVideo.tsx`).
- **The title is untrusted** — it comes from a filename — so it is rendered as React text, never as
  HTML.
- **Track selection is the player's job alone**
  ([ADR 0019](../../../docs/decisions/0019-select-tracks-in-the-player-and-convert-subtitles-once-at-scan-time.md)):
  the stream URL is the same for every audio and subtitle
  track. Subtitles arrive through `getSubtitle` with the device token and are attached as Blob URL
  `<track>`s ([ADR 0025](../../../docs/decisions/0025-authorise-subtitle-fetches-with-the-device-token.md)); audio switching uses `video.audioTracks`
  where the browser has it, which today means Safari.
- **The audio menu shows only where switching works.** `lib.dom` does not declare `audioTracks`, so
  `audioChoice.ts` declares the little the player uses. The menu appears only after metadata loads,
  and only if the browser's list has exactly as many entries as `mediaInfo.audioTracks`. Tracks are
  matched by position, so a list of another length cannot be trusted to line up and is left alone.
  Any other browser plays the file's default track with no menu and no error. A title with one
  track has nothing to choose, so it shows no menu either. Check a change here by eye in Safari.
- **The audio choice is reapplied on every load.** A new `src`, which includes a renewed URL,
  rebuilds Safari's track list on the file's default, so `loadedmetadata` enables the chosen track
  again.
- **Safari's own audio picker counts as a choice.** On an iPhone, Safari's full-screen player can
  switch audio behind the menu, so `useAudioSwitch` listens for the list's `change` event and reports any
  other track it finds enabled through `onSelect`. The menu and the remembered language then follow, and the next
  load does not undo the switch. A position outside the list is ignored rather than turning every
  track off.
- **Within one language rank, the file's `default` track wins**, so a remembered `en` starts on the
  main English track, not on a commentary listed before it.
- **Tracks are identified by position, not id.** A subtitle id is content-addressed, so two tracks
  with the same text share one (the contract). Only the chosen track is fetched, and one `<track>`
  is mounted, keyed on its Blob URL, because browsers do not reliably reload a `<track>` whose
  `src` changes.
- **The chosen track is switched on explicitly.** `default` only counts in the browser's automatic
  selection while the media loads, and Safari's "Automatic" caption setting may overrule it, so
  `Player` sets the mounted track's `mode` to `showing`. On an iPhone, the caption button of
  Safari's full-screen player can still switch tracks behind the menu's back; the menu then shows
  the last choice made in it, not what is on screen. Check a change here by eye in Safari.
- **A remembered language matches its primary subtag too** (#654). The exact tag wins. Failing
  that, a track with the same primary subtag is chosen, in either direction: `pt-BR` finds `pt`, and
  `pt` finds `pt-BR`. A viewer who chose a regional variant still wants the language over nothing.
  Both menus share this rule through `languageMatch.ts`.
- **A remembered subtitle language the title lacks means off**, not the file's default: the viewer
  chose a language, not whatever the file prefers. A plain track in that language wins over forced
  or SDH ones. A track without a language leaves the remembered choice alone. **Audio cannot be
  off**, so a remembered audio language the title lacks falls back to the file's default track.
- **Nothing is dropped silently.** A subtitle the server could not convert, or has not converted
  yet, is a disabled option that says why. So is an audio track whose `playable` is false; the
  contract forbids offering one.

## Not covered here

The stream URL's lifetime and the range-serving rules are in the contract,
[`../../../contracts/openapi.yaml`](../../../contracts/openapi.yaml).
