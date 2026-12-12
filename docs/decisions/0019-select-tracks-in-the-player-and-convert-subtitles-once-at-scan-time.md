# 0019. Select tracks in the player; convert text subtitles to WebVTT once, at scan time

## Status

Accepted 2026-10-31, for
[#603](https://github.com/juthoff/Media-Player-archive/issues/603), ahead of the rest of
[#602](https://github.com/juthoff/Media-Player-archive/issues/602). Extends
[0005](0005-direct-play-only.md), which stands: no file's video or audio is ever
re-encoded, originals are still range-served, and only `.mp4` and `.m4v` are
indexed. This record settles which tracks a viewer may choose among, how
subtitles reach a player, and the one use of `ffmpeg` it adds beside the
thumbnail. How a cached subtitle is fetched, left open below, is settled by
[0025](0025-authorise-subtitle-fetches-with-the-device-token.md): with the
device token. The list of converted codecs is extended by
[0028](0028-convert-eia-608-closed-captions-to-webvtt.md) with `eia_608` closed
captions.

## Context

[0005](0005-direct-play-only.md) was written as if every file held one video
and one audio stream. The library is not like that. Files carry several audio
languages, some carry embedded `mov_text` subtitle tracks, and some sit beside
`.srt`, `.vtt` or `.ass` sidecars. The household wants to pick the language and
the subtitles for a title.

The index already copes with several audio streams, but only by ignoring all
but one: the direct-play verdict is decided by the track the muxer marked
default, so a German AC-3 second track cannot condemn a file whose English AAC
track plays. Nothing about subtitles is read, stored or served.

0005 lists "audio channel and language fallbacks" and "subtitle burn-in" among
the costs that make transcoding servers complicated. Neither is needed to choose
a track. A browser can switch between the audio tracks of a single MP4 itself —
Safari exposes them as `HTMLMediaElement.audioTracks` — and AVPlayer does the
same through a media selection group. Subtitles are the part that needs the
server: a `<track>` element renders WebVTT and nothing else, and an embedded
`mov_text` track cannot be reached from a page without demuxing the MP4 in
JavaScript.

The constraints are the familiar ones. The share is read-only
([0001](0001-server-does-not-run-on-the-nas.md)), so anything derived from it
lives on the server's own disk. The Pi has a weak CPU and 1 GB of memory
([0002](0002-run-as-a-home-assistant-add-on.md)), so nothing expensive may run
per request. And a sidecar is as writable by anyone on the share as a filename
is ([0016](0016-metadata-comes-from-sidecars-not-the-network.md)), so its text is
untrusted input.

## Decision

**Choosing a track is metadata only and never touches the bytes; subtitles are
converted to WebVTT by `ffmpeg` once at scan time and cached on the server's
own disk.**

- **Track selection re-encodes and remuxes nothing.** No server work happens
  when a viewer picks a track. The stream URL and its byte ranges are the same
  whichever track plays; the client enables the track it wants in the one MP4
  it is already reading. The server's part is listing the tracks a file has.
- **Subtitles are converted at scan time, never per request.** Each text
  subtitle track, embedded or sidecar, is converted to WebVTT by one bounded
  `ffmpeg` run — limited in time and in output size. A `.vtt` sidecar goes
  through the same conversion, so every cached file is the server's own bounded
  output rather than a file copied off the share.
- **The result is cached like a thumbnail.** It lives under the data directory
  beside the thumbnail cache, under a name derived from the content and keyed
  by a server secret. A rescan
  of a file that has not changed converts nothing, and a clean scan of every
  root sweeps cached files no track points at any more.
- **This is the one `ffmpeg` use besides the thumbnail.** 0005's "`ffmpeg` is
  used only to extract a thumbnail frame" now carries this exception and no
  other.

The conversion inherits the thumbnail run's hardening, and adds to it where its
input is not an MP4:

- **The demuxer is fixed, never sniffed.** `ffmpeg` picks a demuxer by content,
  so a file named `Movie.en.srt` can be a playlist or an ffconcat script naming
  other files. A sidecar run therefore names its demuxer from the sidecar's
  extension (`srt`, `ass`, `webvtt`) and carries `-format_whitelist` equal to
  that one name; an embedded track keeps the MP4-family list the thumbnail
  uses. `-protocol_whitelist file` stays on both.
- **Input is a descriptor, output is a pipe.** Every source reaches `ffmpeg` as
  a descriptor opened through the same root-confined, regular-file-only open a
  media file and an `.nfo` get, never as a path on its argv; the WebVTT comes
  back on stdout and the server writes the cache file itself.
- **Every axis is bounded, not only time and output.** The run gets the address
  space ceiling the probe and thumbnail runs get, because the text demuxers
  hold their whole input in memory; a sidecar's size is checked before the run
  starts; the number and total bytes of subtitle sidecars are capped per title
  and per root, as plot text is under
  [0016](0016-metadata-comes-from-sidecars-not-the-network.md); and conversions
  share the scan's existing concurrency bound.
- **The cache is its own.** Subtitles get their own directory under the data
  directory, never the thumbnail one, and a sweep deletes only names of the
  shape it mints.

What is direct-playable, per track:

- **Video:** `h264` or `hevc`, unchanged, with the cover-art and encryption
  rules as they were.
- **Audio:** each track is judged on its own — AAC or not, encrypted or not —
  in the reason vocabulary the verdict already uses (`unsupported audio codec:
  …`, `encrypted or DRM-protected audio track`). The file's `playable` and its
  reason are still decided by the default track alone, with the verdict's rule
  order untouched, so no stored row and no served reason changes. A non-AAC
  extra track is indexed with its reason but never offered for selection.
- **Subtitles:** `mov_text`, `subrip`, `webvtt`, `ass` and `ssa` are converted.
  ASS styling and positioning are dropped; the text survives. The bitmap codecs
  — `hdmv_pgs_subtitle`, `dvd_subtitle`, `dvb_subtitle` — cannot become text
  without OCR and are recorded as unsupported with a reason, not a failed scan.
  A subtitle track never affects the file's `playable`.

Two things are deliberately left open. The container allowlist is not widened,
so bitmap subtitles mostly cannot arrive at all and that list is defensive. And
how the operation serving a cached subtitle is authorised turns on
[0010](0010-image-ids-are-the-capability.md), so it is settled with that
operation rather than here — and dialogue is closer to the film than a poster
is, so that record does not inherit 0010's answer by default. Whatever it
decides, three things hold now:

- **Any subtitle id that reaches a URL is keyed.** A plain hash of the cue text
  would let anyone holding a public subtitle file confirm the household owns
  that title. The id is an HMAC under its own key derived from the configured
  secret, as an image id is, and is shape-checked before it touches a path.
- **The route is same-origin.** The PWA is served from the server itself, so a
  `<track>` needs no `Access-Control-Allow-Origin`, and none is sent.
- **The id is redacted from logs** wherever a stream token or image id already
  is.

## Alternatives considered and rejected

- **Burn subtitles into the picture.** That is re-encoding the video, which
  0005 rejects outright, and it fixes one language per output.
- **Convert per request.** Puts `ffmpeg` on the serving path and spends CPU on
  every playback. A file that fails to convert would fail under the viewer's
  finger instead of in the scan report, where 0005 puts every other unplayable
  file.
- **Parse SRT and ASS in the client.** Every client would carry its own parser,
  embedded `mov_text` would still be out of reach, and the server would be
  serving raw files off the share as they were written.
- **HLS with alternate renditions.** Gives AVPlayer native subtitle selection,
  but brings a playlist and segment model, and segmenting is remuxing — against
  0005's "a correct HTTP range implementation and nothing more". It is the thing
  to revisit if the iOS client cannot present side-loaded subtitles well.
- **Remux a single-track copy per selection.** No re-encode, but it costs I/O on
  every request and breaks plain range seeking unless the result is cached, and
  caching it is the doubled storage 0005 rejected.
- **Let any AAC track make a file playable.** A player opens on the default
  track, so the verdict would promise playback the file does not give as
  opened, and every persisted reason for such a file would change.

0005's rejection of "transcode on demand and cache the result" does not reach
this decision: it was about doubled storage and a CPU the Pi does not have, and
a subtitle track is a few kilobytes of cue text made once.

## Consequences

- The file verdict and its persisted reasons are unchanged. Per-track verdicts
  are new data alongside them.
- Every audio track travels in the stream whichever one plays. The cost is small
  next to the video.
- `audioTracks` is Safari's; other browsers keep it behind flags. The PWA
  targets Safari ([0004](0004-react-pwa-instead-of-native-ios.md)), and any
  other browser simply plays the default track.
- Note (#1308, [0036](0036-model-the-web-client-on-a-streaming-service-ui.md)):
  the web player no longer shows the browser's native controls, so on desktop
  and iPad Safari's own audio and caption pickers are gone and the player's
  Audio & subtitles panel is the only place to switch. On an iPhone, full screen
  still hands the video to Safari's native player, whose pickers can switch
  audio behind the panel; the player keeps listening for the audio list's
  `change` event and adopts such a switch as the viewer's choice.
- Safari may list an embedded `mov_text` track in `textTracks` on its own. The
  web player offers the server's list, so a track is not shown twice.
- Bitmap subtitles are not shown. They are listed with a reason, the way an
  unplayable file is.
- The server's disk gains a second disposable cache. Deleting it costs one
  `ffmpeg` run per text track on the next scan.
- A scan pays one conversion per text track per content change. Pulling one
  track out of an interleaved MP4 can mean reading across much of the file over
  the share, which is why it happens at scan time and only on change.
- Cue text is still untrusted after conversion, and WebVTT carries markup. The
  web player renders cues through the native `<track>` or as text content,
  never by assigning cue text as HTML; an iOS renderer uses plain or sanitised
  attributed text, never an HTML conversion. Track titles and language labels
  come from the file and are rendered as text too.
- On iOS, in-file audio and `mov_text` tracks are media selection options; a
  side-loaded WebVTT on a progressive MP4 is not, so the iOS client may have to
  draw those cues itself.
