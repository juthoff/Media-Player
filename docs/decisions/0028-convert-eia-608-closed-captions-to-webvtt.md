# 0028. Convert eia_608 closed captions to WebVTT

## Status

Accepted 2026-11-12, for
[#636](https://github.com/juthoff/Media-Player-archive/issues/636). Extends
[0019](0019-select-tracks-in-the-player-and-convert-subtitles-once-at-scan-time.md),
which stands: subtitles are still converted once, at scan time, by the same
bounded `ffmpeg` run, and its list of converted codecs gains one name.
Corrected 2026-11-12 for
[#676](https://github.com/juthoff/Media-Player-archive/issues/676): the decision
stands, but a statement of fact in it does not — see **Corrections** at the end.

## Context

0019 converts `mov_text`, `subrip`, `webvtt`, `ass` and `ssa`, and treats every
other codec as unsupported. iTunes-style files carry closed captions as a `c608`
track, which `ffprobe` reports as a subtitle stream named `eia_608` with no
disposition flag set
([#633](https://github.com/juthoff/Media-Player-archive/issues/633)). #633 marked such a
track hearing-impaired by its codec, but left the codec off the converted list
until a real file had been shown to convert. Until then, the viewers the track is
flagged for got nothing from it.

`ffmpeg` carries a decoder for it, `cc_dec`, which turns CEA-608 into the same ASS
dialogue the other text decoders produce, so the existing `webvtt` encoder can
consume it unchanged.

## Decision

**`eia_608` is a converted subtitle codec.** A c608 track inside an indexed file
goes through the embedded-track conversion 0019 describes, with nothing added to
it:

- **No new demuxer and no new flag.** The track lives in an MP4-family file
  that already probed as one, so the run keeps the MP4-family
  `-format_whitelist`, `-protocol_whitelist file`, the memory, time and output
  bounds. The argv is byte-for-byte the one a `mov_text` track gets, and the
  conversion recipe does not change.
- **Proven against a real build.** Scenario 22 of
  `server/internal/media/integration_test.go` muxes a c608 track from an SCC
  caption, probes it, and converts it. The output is WebVTT with a timed cue
  carrying the caption text. ffmpeg's `mp4` and `ipod` muxers refuse the `c608`
  tag, so the fixture is a MOV, but an iTunes `.m4v` reaches the same `mov`
  demuxer.
- **Cue text stays untrusted.** It is rendered as 0019 requires for every other
  converted track.

CEA-708 is left open. `cc_dec` reads it too, but whether a `c708` track is
reported under the same codec name is not something any scenario pins, so
nothing here decides it.

## Alternatives considered and rejected

- **Keep `eia_608` unsupported.** That keeps the track listed as hearing-impaired
  while offering hearing-impaired viewers nothing, which is the gap #633 left open.
- **Refuse to start without `cc_dec`.** The startup self-check exists because a
  build that cannot convert at all would warn on every track of every scan. A
  build that lacks only `cc_dec` costs c608 tracks their captions and one warning
  each per scan, which does not justify refusing to serve the whole library.

## Consequences

- A c608 track indexed before this change keeps its stored
  `unsupported subtitle codec: eia_608`. The scanner's conversion pass skips a
  track whose row records a reason, and the row is rewritten only when its file
  is probed again, so such a track converts once its file changes. No add-on
  is deployed yet, so no installed library is affected, but any later widening
  of the list has the same catch.
- Roll-up and paint-on captions can come out as many short cues. A long film
  dense with them could pass `MaxWebVTTBytes` and fail as too large. The run
  stays bounded, and the track goes without captions.
- The add-on image's `ffmpeg` must carry `cc_dec`. It is a native decoder with no
  external library, so a default `configure` includes it, but the add-on is not
  built yet, so the image itself cannot be checked today. A build without it
  shows up as a conversion warning per c608 track per scan.
- Scenario 22's caption is never erased, and it still comes out as a timed
  cue. A file whose last caption stays on screen until the end does not lose
  that caption.

## Corrections

Corrected 2026-11-12 for
[#676](https://github.com/juthoff/Media-Player-archive/issues/676). The decision above
stands: `eia_608` is converted with `cc_dec`. One statement of fact in it does
not.

- **"A c608 track indexed before this change keeps its stored
  `unsupported subtitle codec: eia_608` … such a track converts once its file
  changes."** The conversion pass now skips a track on the current codec
  verdict, and on its stored reason only when that reason is a recorded
  conversion failure (`recordedFailure` in `server/internal/scanner/webvtt.go`).
  Such a track converts on the next scan of its unchanged file, and the
  conversion's result clears the stale reason. The same holds for any later
  widening of the list.
