# 0005. Direct play only — never transcode

## Status

Accepted, 2026-08-14. Taken during planning and first recorded in the project
README; transcribed here in full. Bounded by the hardware chosen in
[0002](0002-run-as-a-home-assistant-add-on.md), and the reason
[0004](0004-react-pwa-instead-of-native-ios.md) can rely on a plain `<video>`
element. Extended 2026-10-31 by
[0019](0019-select-tracks-in-the-player-and-convert-subtitles-once-at-scan-time.md)
for [#603](https://github.com/juthoff/Media-Player-archive/issues/603): choosing among a
file's audio and subtitle tracks re-encodes nothing, and `ffmpeg` gains one
scan-time use beside the thumbnail — converting each text subtitle track to
WebVTT once and caching it on the server's disk — so the Decision's "used only
to extract a thumbnail frame" carries that one exception.

## Context

Transcoding is what makes a general-purpose media server complicated and
expensive. It brings a codec compatibility matrix, audio channel and language
fallbacks, subtitle burn-in, bitrate ladders, a session model, and a CPU budget
that determines how many people can watch at once. On a Raspberry Pi 4 it is
also the one workload the hardware genuinely cannot absorb.

This library does not need it. Every file is MP4 or M4V holding H.264 or HEVC
video with AAC audio, because it was encoded for Apple devices in the first
place. Safari and AVPlayer play it natively. The server's job is therefore to
find the file and hand over its bytes.

## Decision

The server never re-encodes. It serves original files over HTTP with range
requests, and indexes only `.mp4` and `.m4v`. Seeking works because the client
asks for the byte ranges it needs. `ffprobe` is used once per file at scan time
to read metadata; `ffmpeg` is used only to extract a thumbnail frame.

## Alternatives considered and rejected

- **On-the-fly transcoding.** The Pi 4 has no hardware encoder worth using for
  this and its CPU would manage roughly one 1080p stream. It would convert a
  service with near-zero steady-state load into one with a hard concurrency
  ceiling, and every playback problem would become a transcoding problem.
- **Transcode on demand and cache the result.** Doubles the storage for any file
  that needs it, and the NAS mount is read-only so the cache lands on the Pi's
  SSD. Solves a problem this library does not have.
- **Accept any container and format, transcoding only what fails.** Sounds like
  a safety net, but it is the full codec matrix with extra branching — the cost
  is in supporting the path at all, not in how often it runs.

## Consequences

- Steady-state CPU is close to idle. The throughput limit is the Pi's NIC, not
  the processor: roughly 30 concurrent 1080p streams.
- Files outside `.mp4` / `.m4v`, or holding a codec Safari will not play, are
  simply not playable. They are recorded with a reason and surfaced in the scan
  report rather than silently dropped — nothing disappears without explanation.
- Adding a file to the library means encoding it correctly first. That
  requirement sits with whoever adds it, outside this system.
- The streaming path is a correct HTTP range implementation and nothing more,
  which keeps it small enough to reason about and test properly.
