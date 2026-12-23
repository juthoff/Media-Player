// Tests for internal/media against a real ffprobe, over files a real ffmpeg
// produced.
//
// The canned documents in probe_test.go prove the package reads ffprobe's output
// correctly. They cannot prove that what ffprobe actually prints still looks like
// those documents — a field renamed upstream would leave every one of them green
// while the scanner indexed nothing. These scenarios close that gap, at the price
// of needing both binaries and of being able to cover only what this machine's
// ffmpeg can encode.
//
// Everything here skips rather than fails when a tool or an encoder is missing:
// `make test` has to stay green for a contributor with no ffmpeg, and the add-on
// image is where the real guarantee lives. Every scenario that can skip has a
// canned twin in probe_test.go, so a skip narrows the evidence without erasing
// the coverage — except scenario 17, which by its own nature can have none: it
// tests a -map spelling no production code emits, so there is no package
// behaviour for a canned document to stand in for.
//
// Package media_test: see media_test.go.
//
// Scenarios:
//  1. a file ffmpeg produced to be playable is read as playable — checks:
//     Container, VideoCodec, AudioCodec, Width, Height, PixFmt,
//     BitsPerRawSample, DurationSeconds, BitrateBps, Faststart and Playable
//  2. the moov position is read from the bytes, not from ffprobe — checks:
//     Info.Faststart for the same content muxed with and without
//     -movflags +faststart
//  3. the extension is what separates the two containers — checks:
//     Info.Container for an .m4v holding the same MP4 bytes
//  4. a file this server cannot direct-play is indexed with a reason — checks:
//     Playable and PlayabilityReason for AC-3 audio, MPEG-4 video, a file with
//     no audio track, and a Matroska file behind an .mp4 name
//  5. a file that is not media at all is refused — checks: that Probe returns a
//     *ProbeError, and that neither the error nor the log-free path of it names
//     the file
//  6. a real ffmpeg grabs a real frame out of a real file — checks: that the
//     returned bytes begin with the JPEG start-of-image marker, the decoded
//     image's width against the scale the package asks for, and that its height
//     follows the source's aspect ratio
//  7. a real ffmpeg refuses a frame past the decode budget — checks: that
//     Extract returns an *ExtractError and no bytes for a file whose frame is
//     just over maxDecodePixels
//  8. a real ffprobe refuses to decode a crafted zero-geometry container —
//     checks: that a control run of ffprobe without probeArgs' bound recovers
//     the fixture's true, over-budget geometry, proving the fixture reaches
//     try_decode_frame at all, and that Probe through the real, bound argv
//     returns a *ProbeError instead
//  9. an honestly-muxed file above the same ceiling is refused too, not only a
//     crafted one — checks: that Probe returns a *ProbeError that is neither
//     ErrMalformedOutput nor ErrProbeInterrupted, that it names neither the
//     root nor the file, that the returned Info is the zero value, and that
//     ffprobe's diagnostics reached the log
//  10. the decode bound admits a file that needs try_decode_frame but fits the
//     budget — checks: Info.Width and Info.Height recovered from the
//     bitstream of a crafted, geometry-withheld fixture well inside
//     maxDecodePixels
//  11. maxProbeStreams admits a realistic track count and refuses one past it
//     — checks: a 40-stream file probes cleanly with its real geometry; a
//     65-stream file returns a *ProbeError with a populated Code and Message,
//     neither ErrMalformedOutput nor ErrProbeInterrupted, naming neither the
//     root nor the file, with Info the zero value
//  12. the stream the geometry is read from is the stream ffmpeg decodes —
//     checks, for a file whose two video tracks differ in aspect and whose
//     *second* one is the muxer's default: the fixture's own stream list and
//     default flags from a control ffprobe run, Info.VideoStreamIndex,
//     Info.Width and Info.Height, the Width and Height image.DecodeConfig reads
//     out of the JPEG Extract returned for that index, and the same for a
//     second extraction naming the other track — the control that shows the
//     index is what decides. This is issue #207's done-when, and the only
//     scenario anywhere that can make it: the fake ffmpeg every other thumbnail
//     test runs against decodes nothing and would accept any -map at all
//  13. a file substituted at the same name after Probe has already opened and
//     verified it is not what ffprobe describes — checks: Info.Width and
//     Info.Height still name the original 320x240 fixture, against a real
//     ffprobe reading through a wrapper that signals this test the moment
//     the child process has started, deterministically after openInRoot's
//     own open — timed against a 640x480 fixture swapped into place at that
//     point, so a build that regressed to re-opening by name would report
//     the substitute's geometry instead. This is issue #95's done-when.
//  14. the same substitution against Extract — checks: the extracted frame's
//     height still names the original fixture's aspect ratio rather than the
//     substitute's, on the same synchronization scenario 13 uses. Issue #95
//     names this the worse of the two consequences, since the wrong frame
//     would be cached under the original file's identifier.
//  15. -format_whitelist actually rejects a real Matroska file, not only a
//     name the spelling of the flag happens to admit — checks: that Extract
//     returns an *ExtractError for a Matroska muxed behind an .mp4 name, the
//     same fixture TestIntegrationUnplayable's own Matroska case builds, and
//     that an ordinary MP4 encoded the same way except for -f does not (#197,
//     flagged in review of #8: thumbnail_test.go's canned fake accepts any
//     -format_whitelist spelling at all, so only a real ffmpeg can prove the
//     flag actually does something)
//  16. New's and NewThumbnailer's own argv self-checks (issue #208) against
//     real binaries rather than a fake that would accept any argv at all —
//     checks: that New and NewThumbnailer both succeed against this
//     machine's real ffprobe/ffmpeg, proving the check does not itself
//     become the failure it exists to prevent; and that each fails with an
//     error wrapping ErrProbeArgvRejected/ErrExtractArgvRejected, naming the
//     rejected flag, against a wrapper that makes the real binary reject one
//     of the flags probeArgs/thumbnailArgs actually carry — standing in for
//     the old-or-differently-built ffmpeg the self-check exists to catch,
//     which this repository has no way to install and run for real
//  17. a raw ffmpeg run using the type-relative "0:v:0" -map specifier
//     decodes cover art rather than the feature track, against a real file
//     whose first video stream is picture-shaped and whose second is an
//     ordinary H.264 track — checks: the fixture's own two video streams as
//     a control ffprobe reports them, and the decoded geometry of a raw
//     "-map 0:v:0" extraction against the picture's dimensions rather than
//     the feature's. thumbnailArgs' own comment states this as the reason
//     streamIndex is mapped by absolute index; Thumbnailer.Extract itself
//     never emits "0:v:N" at all (see TestExtractStreamSelector), so this
//     is the only place the claim about what it would have done is proven
//     rather than left as prose (#328)
//  18. iTunes-style tags a real mp4 muxer wrote come back as the nine Tag
//     fields (#598) — checks: every Tag field for a file written with -metadata
//     for each atom, which is what proves the ffprobe key names the canned
//     documents in probe_test.go assume (episode_sort for tves, media_type for
//     stik, synopsis for ldes) are the ones a real ffprobe prints
//  19. a real ffmpeg converts real subtitles to WebVTT (#607) — checks: for a
//     SubRip, a WebVTT and an ASS sidecar, that ConvertSidecar's output begins
//     with the WEBVTT signature and carries both cues' text, and that the ASS
//     override tag is gone from it; and for an MP4 muxed with that SubRip as a
//     mov_text track, that ConvertTrack of the index a real ffprobe reports for
//     it produces the same two cues. The fake in webvtt_test.go accepts any
//     argv, so this is the only place the demuxer names, the whitelist and the
//     encoder are proven against a build rather than pinned as strings; and
//     that NewSubtitleConverter's own self-check passes against this machine's
//     ffmpeg
//  20. what a real mux and probe round-trip reports for an SDH subtitle track
//     (#632) — checks: the hearing_impaired and captions dispositions a control
//     ffprobe run reads off a mov_text MP4 muxed with neither flag, with each
//     one and with both, and off a SubRip Matroska muxed as hearing_impaired;
//     and that Info.SubtitleTracks[0].HearingImpaired is set whenever either
//     flag is. The finding it pins is that in an MP4 either flag comes back as
//     both, so #630's hearing_impaired read already fires on MP4 and the
//     captions read is what makes the mapping deliberate. Its canned twin is
//     scenario 10's captions rows in probe_test.go
//  21. what a real mux and probe round-trip reports for an iTunes-style c608
//     closed-caption track (#633) — checks: the codec_type, codec_name,
//     codec_tag_string and the hearing_impaired and captions dispositions a
//     control ffprobe run reads off a MOV muxed with a stream-copied SCC
//     caption, and that Info.SubtitleTracks[0] is HearingImpaired and carries
//     no UnsupportedReason (#636). The finding it pins is that the track comes
//     back as a subtitle stream named eia_608 with neither flag, so only its
//     codec can mark it. ffmpeg encodes no CEA-608 and its mp4 and ipod muxers
//     refuse the c608 tag, so the MOV is the one fixture this build can make;
//     the .mp4 and .m4v subtests record that refusal as a skip, and an iTunes
//     .m4v reaches the same mov demuxer. Its canned twin is scenario 10's
//     eia_608 row
//  22. a real ffmpeg converts a real c608 closed-caption track to WebVTT
//     through its cc_dec decoder (#636) — checks: for scenario 21's MOV, that
//     WebVTTUnsupportedReason of the codec a real ffprobe reports is nil, and
//     that ConvertTrack of the index it reports produces output beginning with
//     the WEBVTT signature, carrying a cue timing line and the caption's text,
//     Hello. This is what earns eia_608 its place among the convertible codecs:
//     the fake in webvtt_test.go would accept any argv, and only a real cc_dec
//     can show the caption becomes a cue rather than an empty document
//  23. the children run as the configured identity, not as root (#717) —
//     linux and root only, skipped elsewhere: checks that New with RunAs
//     nobody (65534/65534) succeeds, so its descriptor self-check's child can
//     read the staged file; that Probe of a root-owned 0600 fixture unwraps to
//     ErrNotReadableByChild and fs.ErrPermission and not to
//     ErrProbeDescriptorUnusable, refused from the inode's mode before
//     ffprobe is forked (#780); that NewThumbnailer and NewSubtitleConverter
//     under the same identity pass their own self-checks; and the identity
//     record (#786): through a /bin/sh wrapper that appends the output of
//     `id -u`, `id -g` and `id -G` to a log before exec'ing the real ffprobe,
//     that New's self-check children wrote at least one line, that Probe of a
//     root-owned 0644 fixture returns nil and wrote exactly one more, and that
//     every line is exactly "65534 65534 65534" — uid, gid and the
//     supplementary groups. Since #780 the 0600 case proves only the mode
//     check, and a 0644 Probe passes under root as well, so the record is the
//     one check that fails when the child keeps root: it would log 0. It also
//     carries the 0644 case, which is why no separate row does (#966).
//     MemoryLimit stays zero: the trampoline under another uid is the
//     add-on's to prove, since a go test binary sits in a root-only build
//     directory nobody cannot exec
//  24. a cover a real mp4 muxer embedded is recorded by the index a real
//     ffprobe gives it (#111) — checks: that a control ffprobe run lists
//     exactly one video stream with attached_pic set, in mjpeg, and one
//     without; Info.CoverStreamIndex against the attached one's index;
//     Info.VideoStreamIndex against the other's; and Info.Playable. Its canned
//     twin is probe_test.go's scenario 11
//
// Out of scope:
//   - Encrypted media. `-encryption_scheme` exists on the mp4 muxer, but what
//     ffprobe reports for its output is not something these scenarios could
//     confirm without a FairPlay file to compare against, and a test built on a
//     guess is worse than none. probe_test.go covers the reported shape.
//   - The malformed box layouts in faststart_test.go, which no muxer produces.
package media_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/fakeexec"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/realffmpeg"
)

// The two synthetic sources every fixture is built from. One second at a small
// frame size keeps the whole file well under a hundred kilobytes, which matters
// because a dozen of them are encoded on every run.
var (
	// videoSource is ffmpeg's test pattern.
	videoSource = []string{"-f", "lavfi", "-i", "testsrc=size=320x240:rate=15:duration=1"}
	// audioSource is a 440 Hz tone.
	audioSource = []string{"-f", "lavfi", "-i", "sine=frequency=440:duration=1"}
)

// ffmpegListing runs ffmpeg with one listing flag and returns what it prints,
// or "" when it fails. It is bounded because it runs outside any test's
// context: a hung ffmpeg here would otherwise hang the whole test binary. It
// takes no test's context on purpose. Its answer is computed once and kept for
// every test that asks, so it must not come out empty because the first test
// to ask was cancelled.
func ffmpegListing(flag string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", flag).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// requireTools skips the calling test unless both binaries are present, and
// returns a Prober wired to the real ffprobe.
func requireTools(t *testing.T) *media.Prober {
	t.Helper()

	for _, binary := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skipf("skipping: %s is not on PATH", binary)
		}
	}

	prober, err := media.New(media.Options{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("New() = %v, want a Prober: ffprobe was found on PATH a moment ago", err)
	}
	return prober
}

// requireThumbnailer skips the calling test unless both binaries are present,
// and returns a Thumbnailer wired to the real ffmpeg.
//
// Both, rather than only ffmpeg: the fixture an extraction needs is one this
// machine's ffmpeg has to encode first, which is the same requirement every
// other scenario in this file has.
func requireThumbnailer(t *testing.T) *media.Thumbnailer {
	t.Helper()

	requireTools(t)

	thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("NewThumbnailer() = %v, want a Thumbnailer: ffmpeg was found on PATH a moment ago", err)
	}
	return thumbnailer
}

// requireConverter skips the calling test unless both binaries are present,
// and returns a SubtitleConverter wired to the real ffmpeg, on
// requireThumbnailer's terms.
func requireConverter(t *testing.T) *media.SubtitleConverter {
	t.Helper()

	requireTools(t)

	converter, err := media.NewSubtitleConverter(media.SubtitleConverterOptions{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("NewSubtitleConverter() = %v, want a converter: ffmpeg was found on PATH a moment ago", err)
	}
	return converter
}

// requireEncoder skips the calling test unless this ffmpeg carries the encoder.
// It delegates to realffmpeg.RequireEncoder, the module's one encoder-listing
// parser and cache (#753). A scenario it skips is still covered against a
// canned document in probe_test.go.
func requireEncoder(t *testing.T, name string) {
	t.Helper()

	realffmpeg.RequireEncoder(t, name)
}

// ffmpegDemuxers returns ffmpeg's demuxer listing, read once per test binary:
// libx264 and libx265 are build-time options rather than guarantees, and the
// SCC demuxer is one too.
var ffmpegDemuxers = sync.OnceValue(func() string { return ffmpegListing("-demuxers") })

// requireDemuxer skips the calling test unless this ffmpeg can read the named
// input format. The listing pads each name with spaces, as
// realffmpeg.RequireEncoder relies on.
func requireDemuxer(t *testing.T, name string) {
	t.Helper()

	if !strings.Contains(ffmpegDemuxers(), " "+name+" ") {
		t.Skipf("skipping: this ffmpeg was built without the %s demuxer; probe_test.go covers the same case "+
			"against a canned document", name)
	}
}

// ffmpegDecoders returns ffmpeg's decoder listing, read once per test binary,
// for the same reason ffmpegDemuxers exists: cc_dec, which scenario 22 converts
// closed captions with, is a decoder a build can leave out.
var ffmpegDecoders = sync.OnceValue(func() string { return ffmpegListing("-decoders") })

// requireDecoder skips the calling test unless this ffmpeg carries the named
// decoder. The listing pads each name with spaces, as
// realffmpeg.RequireEncoder relies on.
func requireDecoder(t *testing.T, name string) {
	t.Helper()

	if !strings.Contains(ffmpegDecoders(), " "+name+" ") {
		t.Skipf("skipping: this ffmpeg was built without the %s decoder; webvtt_test.go covers the "+
			"codec verdict without it", name)
	}
}

// encode produces one fixture and returns the directory it wrote it in
// alongside its name, in the two parts Probe takes them.
//
// A failure skips rather than fails: ffmpeg's encoders, muxers and option
// spellings vary between builds, and a fixture this build cannot produce is not
// evidence that the package is wrong.
func encode(t *testing.T, name string, args ...string) (root, rel string) {
	t.Helper()

	root, rel, err := mux(t, name, args...)
	if err != nil {
		t.Skipf("skipping: %v", err)
	}
	return root, rel
}

// mux is encode without the skip: it returns why this ffmpeg could not produce
// the fixture, ffmpeg's own diagnostics included, so that a scenario whose
// fixture the build is known to support can fail on it instead.
func mux(t *testing.T, name string, args ...string) (root, rel string, err error) {
	t.Helper()

	root = t.TempDir()
	path := filepath.Join(root, name)
	argv := append([]string{"-nostdin", "-loglevel", "error", "-y"}, args...)
	argv = append(argv, path)

	cmd := exec.CommandContext(t.Context(), "ffmpeg", argv...)
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	if err := cmd.Run(); err != nil {
		return "", "", fmt.Errorf("this ffmpeg could not produce %s (%w): %s", name, err, diagnostics.String())
	}

	stat, err := os.Stat(path)
	if err != nil || stat.Size() == 0 {
		return "", "", fmt.Errorf("ffmpeg reported success but wrote no %s", name)
	}
	return root, name, nil
}

// h264AAC returns the arguments for the canonical playable encode, to which a
// scenario appends whatever it is varying.
func h264AAC() []string {
	args := append([]string{}, videoSource...)
	args = append(args, audioSource...)
	return append(args,
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-shortest")
}

// audioChannels is the channel count of info's first audio track, or nil when
// it lists none, so that a row can take the encoder's answer without indexing
// past an empty list.
func audioChannels(info media.Info) *int {
	if len(info.AudioTracks) == 0 {
		return nil
	}
	return info.AudioTracks[0].Channels
}

// TestIntegrationPlayable covers a file that should read as playable in every
// field. See scenario 1 in the file header.
func TestIntegrationPlayable(t *testing.T) {
	// Attributes checked: every field of Info except PlayabilityReason, which is
	// nil for a playable file and asserted through Playable.
	t.Parallel()

	prober := requireTools(t)
	requireEncoder(t, "libx264")

	root, rel := encode(t, "Der Schuh des Manitu.mp4", append(h264AAC(), "-movflags", "+faststart")...)

	got, err := prober.Probe(t.Context(), root, rel)
	if err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
	}

	checkInfo(t, got, media.Info{
		Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
		DurationSeconds: got.DurationSeconds, BitrateBps: got.BitrateBps,
		Width: new(320), Height: new(240),
		// Pinned by the argv above rather than left to the encoder's taste, which
		// is what makes it assertable here at all: h264AAC passes -pix_fmt
		// yuv420p, so a real ffprobe naming anything else means this package read
		// the field off the wrong stream or not at all.
		PixFmt:           new("yuv420p"),
		BitsPerRawSample: got.BitsPerRawSample,
		// h264AAC maps the video source first and the audio second, so a real
		// ffprobe numbers the picture track 0. Pinned rather than taken from
		// got, unlike the two fields above it: the encoder decides a depth and a
		// bitrate, while the stream order is this argv's own and a build that
		// reported anything else here would be describing a different track than
		// the geometry beside it came from.
		VideoStreamIndex: new(0),
		Faststart:        new(true), Playable: true,
		// The audio source is mapped second, so it is stream 1. ffmpeg's mp4
		// muxer writes "und" for a track nobody gave a language, which reads as
		// none; the channel count is the encoder's choice, so it is copied from
		// got here and the check below is the one that actually tests it.
		AudioTracks: []media.AudioTrack{{
			Index: 1, Codec: new("aac"), Default: true, Playable: true,
			Channels: audioChannels(got),
		}},
	})
	if channels := audioChannels(got); channels == nil || *channels < 1 {
		t.Errorf("Info.AudioTracks[0].Channels = %s, want a positive channel count", show(channels))
	}
	// Duration and bitrate depend on the encoder's exact output, so they are
	// checked for plausibility rather than for a value.
	if got.DurationSeconds == nil || *got.DurationSeconds < 0.5 || *got.DurationSeconds > 2 {
		t.Errorf("Info.DurationSeconds = %s, want roughly one second", show(got.DurationSeconds))
	}
	if got.BitrateBps == nil || *got.BitrateBps <= 0 {
		t.Errorf("Info.BitrateBps = %s, want a positive bitrate", show(got.BitrateBps))
	}
	// The depth is the encoder's to report rather than the argv's to demand:
	// bits_per_raw_sample is filled in from the bitstream's own SPS, and a build
	// whose x264 does not write it leaves the field absent. What cannot happen is
	// a value other than eight, because the pixel format above is an eight-bit
	// one — that would mean the two halves of the decode-cost estimate were read
	// off different streams.
	if got.BitsPerRawSample != nil && *got.BitsPerRawSample != 8 {
		t.Errorf("Info.BitsPerRawSample = %s for a yuv420p encode, want 8 or nothing at all",
			show(got.BitsPerRawSample))
	}
}

// TestIntegrationTags covers embedded metadata as a real muxer writes it. See
// scenario 18 in the file header.
func TestIntegrationTags(t *testing.T) {
	// Attributes checked: the nine Tag fields. The rest of the Info is
	// TestIntegrationPlayable's subject and is not repeated here.
	t.Parallel()

	prober := requireTools(t)
	requireEncoder(t, "libx264")

	// The mp4 muxer maps each of these keys onto its iTunes atom: title to
	// ©nam, date to ©day, synopsis to ldes, show to tvsh, season_number to
	// tvsn, episode_sort to tves, episode_id to tven and media_type to stik.
	args := append(h264AAC(),
		"-metadata", "title=Pilot",
		"-metadata", "date=2008-01-20",
		"-metadata", "genre=Drama",
		"-metadata", "synopsis=A chemistry teacher.",
		"-metadata", "show=Breaking Bad",
		"-metadata", "season_number=1",
		"-metadata", "episode_sort=2",
		"-metadata", "episode_id=S01E02",
		"-metadata", "media_type=10",
	)
	root, rel := encode(t, "Pilot.m4v", append(args, "-f", "mp4")...)

	got, err := prober.Probe(t.Context(), root, rel)
	if err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
	}

	for _, check := range []struct {
		field     string
		got, want string
	}{
		{"TagTitle", show(got.TagTitle), "Pilot"},
		{"TagYear", show(got.TagYear), "2008"},
		{"TagGenre", show(got.TagGenre), "Drama"},
		{"TagDescription", show(got.TagDescription), "A chemistry teacher."},
		{"TagShow", show(got.TagShow), "Breaking Bad"},
		{"TagSeason", show(got.TagSeason), "1"},
		{"TagEpisode", show(got.TagEpisode), "2"},
		{"TagEpisodeID", show(got.TagEpisodeID), "S01E02"},
		{"TagMediaKind", show(got.TagMediaKind), "10"},
	} {
		if check.got != check.want {
			t.Errorf("Info.%s = %s, want %s — the muxer wrote it, so a mismatch means this "+
				"ffprobe prints that atom under a different key than the package reads", check.field, check.got, check.want)
		}
	}
}

// The two cues every subtitle fixture below carries, inside the first second
// so that a one-second video muxed with them keeps both.
const (
	// integrationSRT is a SubRip file with two cues.
	integrationSRT = "1\n00:00:00,100 --> 00:00:00,400\nGuten Tag.\n\n2\n00:00:00,500 --> 00:00:00,900\nAuf Wiedersehen.\n"
	// integrationVTT is the same two cues as WebVTT.
	integrationVTT = "WEBVTT\n\n00:00:00.100 --> 00:00:00.400\nGuten Tag.\n\n00:00:00.500 --> 00:00:00.900\nAuf Wiedersehen.\n"
	// integrationASS is the same two cues as ASS, the first one italic through
	// an override tag the conversion is expected to drop.
	integrationASS = "[Script Info]\nScriptType: v4.00+\nPlayResX: 384\nPlayResY: 288\n\n" +
		"[V4+ Styles]\nFormat: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, " +
		"Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, " +
		"Alignment, MarginL, MarginR, MarginV, Encoding\n" +
		"Style: Default,Arial,20,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,2,2,2,10,10,10,1\n\n" +
		"[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n" +
		"Dialogue: 0,0:00:00.10,0:00:00.40,Default,,0,0,0,,{\\i1}Guten Tag.{\\i0}\n" +
		"Dialogue: 0,0:00:00.50,0:00:00.90,Default,,0,0,0,,Auf Wiedersehen.\n"
)

// assertConvertedCues fails the test unless out is WebVTT carrying both of the
// fixture cues' text and none of the ASS override tag.
func assertConvertedCues(t *testing.T, what string, out []byte) {
	t.Helper()

	text := string(out)
	if !strings.HasPrefix(text, "WEBVTT") {
		t.Fatalf("%s = %q, want output beginning with the WEBVTT signature", what, text)
	}
	for _, cue := range []string{"Guten Tag.", "Auf Wiedersehen."} {
		if !strings.Contains(text, cue) {
			t.Errorf("%s = %q, want it to carry the cue %q", what, text, cue)
		}
	}
	if strings.Contains(text, `{\i1}`) {
		t.Errorf("%s = %q, want the ASS override tag dropped: styling does not survive, the text does", what, text)
	}
}

// TestIntegrationConvertSubtitles covers real conversions. See scenario 19 in
// the file header.
func TestIntegrationConvertSubtitles(t *testing.T) {
	t.Parallel()

	t.Run("each kind of sidecar", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name    string
			rel     string
			codec   string
			content string
		}{
			{name: "SubRip", rel: "Manitu.en.srt", codec: "subrip", content: integrationSRT},
			{name: "WebVTT", rel: "Manitu.en.vtt", codec: "webvtt", content: integrationVTT},
			{name: "ASS", rel: "Manitu.en.ass", codec: "ass", content: integrationASS},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the output's signature, both cues, and
				// the absence of the override tag.
				t.Parallel()

				converter := requireConverter(t)
				root := t.TempDir()
				rel := writeSidecar(t, root, tc.rel, []byte(tc.content))

				out, err := converter.ConvertSidecar(t.Context(), root, rel, tc.codec)
				if err != nil {
					t.Fatalf("ConvertSidecar(%s) = %v, want a conversion", tc.name, err)
				}
				assertConvertedCues(t, "ConvertSidecar("+tc.name+")", out)
			})
		}
	})

	t.Run("an embedded mov_text track", func(t *testing.T) {
		// Attributes checked: the probe's subtitle track index for a file muxed
		// with the SubRip fixture as mov_text, and ConvertTrack's output for
		// that index.
		t.Parallel()

		prober := requireTools(t)
		converter := requireConverter(t)
		requireEncoder(t, "libx264")

		srt := filepath.Join(t.TempDir(), "cues.srt")
		if err := os.WriteFile(srt, []byte(integrationSRT), 0o644); err != nil {
			t.Fatalf("staging the SubRip input: %v", err)
		}
		args := append([]string{}, videoSource...)
		args = append(args, "-i", srt,
			"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
			"-c:s", "mov_text")
		root, rel := encode(t, "Manitu.mp4", args...)

		info, err := prober.Probe(t.Context(), root, rel)
		if err != nil {
			t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
		}
		if len(info.SubtitleTracks) != 1 {
			t.Fatalf("Info.SubtitleTracks = %d tracks, want the one mov_text track the muxer wrote", len(info.SubtitleTracks))
		}
		if reason := media.WebVTTUnsupportedReason(info.SubtitleTracks[0].Codec); reason != nil {
			t.Fatalf("WebVTTUnsupportedReason(%s) = %q, want nil for the codec a real muxer writes", show(info.SubtitleTracks[0].Codec), *reason)
		}

		out, err := converter.ConvertTrack(t.Context(), root, rel, info.SubtitleTracks[0].Index)
		if err != nil {
			t.Fatalf("ConvertTrack() = %v, want a conversion", err)
		}
		assertConvertedCues(t, "ConvertTrack()", out)
	})
}

// TestIntegrationConvertClosedCaptions covers a real conversion of a c608
// closed-caption track. See scenario 22 in the file header.
func TestIntegrationConvertClosedCaptions(t *testing.T) {
	// Attributes checked: WebVTTUnsupportedReason of the codec a real ffprobe
	// reports for the track, and ConvertTrack's output for its index — the
	// WEBVTT signature, a cue timing line and the caption's text.
	t.Parallel()

	prober := requireTools(t)
	converter := requireConverter(t)
	requireEncoder(t, "libx264")
	requireDemuxer(t, "scc")
	requireDecoder(t, "cc_dec")

	scc := filepath.Join(t.TempDir(), "cues.scc")
	if err := os.WriteFile(scc, []byte(integrationSCC), 0o644); err != nil {
		t.Fatalf("staging the SCC input: %v", err)
	}
	args := append([]string{}, videoSource...)
	args = append(args, "-i", scc, "-map", "0:v", "-map", "1",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:s", "copy", "-tag:s", "c608")
	// mux, not encode: scenario 21 requires the same MOV, so a build that
	// passed every skip above has no excuse to refuse it.
	root, rel, err := mux(t, "Cc.mov", args...)
	if err != nil {
		t.Fatalf("muxing the c608 fixture: %v", err)
	}

	info, err := prober.Probe(t.Context(), root, rel)
	if err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
	}
	if len(info.SubtitleTracks) != 1 {
		t.Fatalf("Info.SubtitleTracks = %d tracks, want the one c608 track the muxer wrote", len(info.SubtitleTracks))
	}
	track := info.SubtitleTracks[0]
	// Reported, not fatal: the conversion below is evidence in its own right,
	// and a verdict that still refuses the codec should not hide whether
	// cc_dec can do the work.
	if reason := media.WebVTTUnsupportedReason(track.Codec); reason != nil {
		t.Errorf("WebVTTUnsupportedReason(%s) = %q, want nil for a c608 track cc_dec converts", show(track.Codec), *reason)
	}

	out, err := converter.ConvertTrack(t.Context(), root, rel, track.Index)
	if err != nil {
		t.Fatalf("ConvertTrack() = %v, want a conversion", err)
	}
	text := string(out)
	if !strings.HasPrefix(text, "WEBVTT") {
		t.Fatalf("ConvertTrack() = %q, want output beginning with the WEBVTT signature", text)
	}
	if !strings.Contains(text, "-->") {
		t.Errorf("ConvertTrack() = %q, want a cue timing line: a signature alone means cc_dec decoded no caption", text)
	}
	if !strings.Contains(text, "Hello") {
		t.Errorf("ConvertTrack() = %q, want it to carry the caption text %q", text, "Hello")
	}
}

// controlSubtitleStream is one stream of a control ffprobe run, read for the
// two dispositions scenario 20 pins and the codec names scenario 21 pins
// beside them. Its own type for the reason
// controlStream gives: the control must be able to disagree with the probe.
type controlSubtitleStream struct {
	// Index is ffprobe's absolute stream number.
	Index int `json:"index"`
	// CodecType is what separates the subtitle tracks from everything else.
	CodecType string `json:"codec_type"`
	// CodecName is ffprobe's name for the track's codec, which scenario 21 pins
	// as eia_608 for a c608 closed-caption track.
	CodecName string `json:"codec_name"`
	// CodecTagString is the sample entry the container names the track by, c608
	// for scenario 21's closed captions.
	CodecTagString string `json:"codec_tag_string"`
	// Disposition carries the two flags an SDH track could arrive with.
	Disposition struct {
		// HearingImpaired is ffprobe's hearing_impaired flag, zero or one. It is
		// the only one of the two a Matroska track muxed as hearing_impaired
		// reports.
		HearingImpaired int `json:"hearing_impaired"`
		// Captions is ffprobe's captions flag, zero or one, which the probe
		// counts as SDH. An MP4 track muxed with either flag reports it set.
		Captions int `json:"captions"`
	} `json:"disposition"`
}

// subtitleStreams runs ffprobe directly and returns the subtitle tracks of one
// file, in the order ffprobe lists them — videoStreams' control run, read for
// subtitles.
func subtitleStreams(t *testing.T, ffprobe, path string) []controlSubtitleStream {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, ffprobe,
		"-v", "error", "-print_format", "json", "-show_streams",
		"-protocol_whitelist", "file", "--", path).Output()
	if err != nil {
		t.Fatalf("control ffprobe run on the fixture: %v", err)
	}
	var document struct {
		Streams []controlSubtitleStream `json:"streams"`
	}
	if err := json.Unmarshal(out, &document); err != nil {
		t.Fatalf("decoding the control run's output: %v", err)
	}

	var subtitles []controlSubtitleStream
	for _, stream := range document.Streams {
		if stream.CodecType == "subtitle" {
			subtitles = append(subtitles, stream)
		}
	}
	return subtitles
}

// TestIntegrationSubtitleDisposition pins what a real mux and probe round-trip
// of an SDH subtitle track reports, and that Probe maps it. See scenario 20 in
// the file header.
func TestIntegrationSubtitleDisposition(t *testing.T) {
	// Attributes checked: the hearing_impaired and captions dispositions a
	// control ffprobe run reports for each fixture, and
	// Info.SubtitleTracks[0].HearingImpaired.
	t.Parallel()

	tests := []struct {
		// name is the subtest's name, saying which muxer and flags it covers.
		name string
		// file is the fixture's name; its extension picks the muxer.
		file string
		// codec is the subtitle encoder for that muxer.
		codec string
		// disposition is what -disposition:s:0 asks the muxer to write.
		disposition string
		// wantHearingImpaired and wantCaptions are what the control run reports
		// back, which is the finding this scenario records.
		wantHearingImpaired, wantCaptions int
	}{
		{
			// The control for the three below: without it, a demuxer that set
			// both flags on every mov_text track would pass them all.
			name: "an mp4 track muxed with no flag", file: "Plain.mp4", codec: "mov_text",
			disposition: "0", wantHearingImpaired: 0, wantCaptions: 0,
		},
		// Whichever of the two flags the mp4 muxer is given, both come back, so
		// in an MP4 written by ffmpeg the two cannot be told apart.
		{
			name: "an mp4 track muxed as hearing_impaired", file: "Sdh.mp4", codec: "mov_text",
			disposition: "hearing_impaired", wantHearingImpaired: 1, wantCaptions: 1,
		},
		{
			name: "an mp4 track muxed as captions", file: "Captions.mp4", codec: "mov_text",
			disposition: "captions", wantHearingImpaired: 1, wantCaptions: 1,
		},
		{
			name: "an mp4 track muxed with both flags", file: "Both.mp4", codec: "mov_text",
			disposition: "hearing_impaired+captions", wantHearingImpaired: 1, wantCaptions: 1,
		},
		{
			// The same ffprobe keeps the two flags apart here, which places the
			// collapse in the MP4 round trip rather than in ffprobe itself.
			name: "a matroska track muxed as hearing_impaired", file: "Sdh.mkv", codec: "srt",
			disposition: "hearing_impaired", wantHearingImpaired: 1, wantCaptions: 0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			prober := requireTools(t)
			requireEncoder(t, "libx264")

			srt := filepath.Join(t.TempDir(), "cues.srt")
			if err := os.WriteFile(srt, []byte(integrationSRT), 0o644); err != nil {
				t.Fatalf("staging the SubRip input: %v", err)
			}
			args := append([]string{}, videoSource...)
			args = append(args, "-i", srt,
				"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
				"-c:s", tc.codec, "-disposition:s:0", tc.disposition)
			root, rel := encode(t, tc.file, args...)

			// A lost disposition is not a reason to skip, unlike scenario 12's:
			// what survives the round trip is exactly what this records.
			streams := subtitleStreams(t, prober.Binary(), filepath.Join(root, rel))
			if len(streams) != 1 {
				t.Fatalf("control run lists %d subtitle streams, want the one the muxer was given", len(streams))
			}
			got := streams[0].Disposition
			if got.HearingImpaired != tc.wantHearingImpaired || got.Captions != tc.wantCaptions {
				t.Errorf("control run reports hearing_impaired=%d captions=%d, want %d and %d: "+
					"what this ffmpeg round-trips for a %s SDH track has changed, so revisit #632's mapping",
					got.HearingImpaired, got.Captions, tc.wantHearingImpaired, tc.wantCaptions,
					filepath.Ext(tc.file))
			}

			info, err := prober.Probe(t.Context(), root, rel)
			if err != nil {
				t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
			}
			if len(info.SubtitleTracks) != 1 {
				t.Fatalf("Info.SubtitleTracks = %d tracks, want one", len(info.SubtitleTracks))
			}
			// Taken from the control run, not the table, so a changed round trip
			// fails only the check above and this one still tests the mapping.
			want := got.HearingImpaired == 1 || got.Captions == 1
			if info.SubtitleTracks[0].HearingImpaired != want {
				t.Errorf("Info.SubtitleTracks[0].HearingImpaired = %t, want %t for hearing_impaired=%d captions=%d",
					info.SubtitleTracks[0].HearingImpaired, want, got.HearingImpaired, got.Captions)
			}
		})
	}
}

// integrationSCC is one CEA-608 caption in Scenarist SCC form, starting at the
// first frame so a one-second video muxed with it keeps it: load, position,
// a few characters, then display. ffmpeg cannot encode CEA-608, so scenarios 21
// and 22 copy these bytes into the container as they are.
const integrationSCC = "Scenarist_SCC V1.0\n\n" +
	// CEA-608 channel 1 byte pairs, odd parity, each control code sent twice as the
	// spec expects: RCL, ENM, a preamble address, the text, EDM, then EOC to display.
	"00:00:00:00\t9420 9420 94ae 94ae 9452 9452 c8e5 ecec ef80 942c 942c 942f 942f\n"

// TestIntegrationClosedCaptionTrack pins what a real mux and probe round-trip
// of an iTunes-style c608 closed-caption track reports, and that Probe maps it.
// See scenario 21 in the file header.
func TestIntegrationClosedCaptionTrack(t *testing.T) {
	// Attributes checked: codec_type, codec_name, codec_tag_string and the
	// hearing_impaired and captions dispositions a control ffprobe run reports,
	// and Info.SubtitleTracks[0].HearingImpaired and UnsupportedReason.
	t.Parallel()

	tests := []struct {
		// name is the subtest's name, saying which muxer it covers.
		name string
		// file is the fixture's name; its extension picks the muxer.
		file string
		// required makes a refused mux fail the subtest rather than skip it:
		// the mov muxer's tag table carries c608, so a build with the SCC
		// demuxer has no excuse there, and a scenario that could only ever skip
		// would pin nothing.
		required bool
	}{
		{name: "a mov track", file: "Cc.mov", required: true},
		// iTunes' own .m4v and a plain .mp4 are tried too; what their muxers
		// make of a c608 track is part of what this records.
		{name: "an m4v track", file: "Cc.m4v"},
		{name: "an mp4 track", file: "Cc.mp4"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			prober := requireTools(t)
			requireEncoder(t, "libx264")
			requireDemuxer(t, "scc")

			scc := filepath.Join(t.TempDir(), "cues.scc")
			if err := os.WriteFile(scc, []byte(integrationSCC), 0o644); err != nil {
				t.Fatalf("staging the SCC input: %v", err)
			}
			args := append([]string{}, videoSource...)
			args = append(args, "-i", scc, "-map", "0:v", "-map", "1",
				"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
				"-c:s", "copy", "-tag:s", "c608")
			root, rel, err := mux(t, tc.file, args...)
			if err != nil {
				// Only the muxer's own refusal of the codec is a finding to record;
				// anything else, such as a broken encode, fails like the mov case.
				if tc.required || !strings.Contains(err.Error(), "Could not find tag for codec eia_608") {
					t.Fatalf("muxing the c608 fixture: %v", err)
				}
				t.Skipf("skipping: the %s muxer refuses a c608 track: %v", filepath.Ext(tc.file), err)
			}

			streams := subtitleStreams(t, prober.Binary(), filepath.Join(root, rel))
			if len(streams) != 1 {
				t.Fatalf("control run lists %d subtitle streams, want the one the muxer was given: "+
					"a c608 track read back as a data stream needs its own decision, not this mapping",
					len(streams))
			}
			got := streams[0]
			if got.CodecName != "eia_608" || got.CodecTagString != "c608" {
				t.Errorf("control run reports codec_name=%q codec_tag_string=%q, want eia_608 and c608",
					got.CodecName, got.CodecTagString)
			}
			if got.Disposition.HearingImpaired != 0 || got.Disposition.Captions != 0 {
				t.Errorf("control run reports hearing_impaired=%d captions=%d, want 0 and 0: "+
					"what this ffmpeg round-trips for a c608 track has changed, so revisit #633's mapping",
					got.Disposition.HearingImpaired, got.Disposition.Captions)
			}

			info, err := prober.Probe(t.Context(), root, rel)
			if err != nil {
				t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
			}
			if len(info.SubtitleTracks) != 1 {
				t.Fatalf("Info.SubtitleTracks = %d tracks, want one", len(info.SubtitleTracks))
			}
			// The codec decides, not the control run's dispositions: a c608 track
			// is hearing-impaired with no flag at all.
			track := info.SubtitleTracks[0]
			if !track.HearingImpaired {
				t.Errorf("Info.SubtitleTracks[0].HearingImpaired = false, want true for a c608 closed-caption track")
			}
			// cc_dec converts it (scenario 22), so the probe lists it as convertible.
			if track.UnsupportedReason != nil {
				t.Errorf("Info.SubtitleTracks[0].UnsupportedReason = %q, want nil for a c608 track cc_dec converts",
					*track.UnsupportedReason)
			}
		})
	}
}

// TestIntegrationHEVC covers the second codec direct play allows. See scenario 1
// in the file header.
func TestIntegrationHEVC(t *testing.T) {
	// Attributes checked: Info.VideoCodec and Info.Playable. HEVC is playable by
	// decision rather than by browser support — ADR 0005 records that this
	// library was encoded for Apple devices in the first place.
	t.Parallel()

	prober := requireTools(t)
	requireEncoder(t, "libx265")

	args := append([]string{}, videoSource...)
	args = append(args, audioSource...)
	args = append(args,
		"-c:v", "libx265", "-preset", "ultrafast", "-tag:v", "hvc1", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-shortest")

	root, rel := encode(t, "Manitu.mp4", args...)
	got, err := prober.Probe(t.Context(), root, rel)
	if err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
	}
	if !equal(got.VideoCodec, new("hevc")) {
		t.Errorf("Info.VideoCodec = %s, want hevc", show(got.VideoCodec))
	}
	if !got.Playable {
		t.Errorf("Info.Playable = false (%s), want true", show(got.PlayabilityReason))
	}
}

// TestIntegrationFaststart covers the box walk against files a real muxer laid
// out. See scenario 2 in the file header.
func TestIntegrationFaststart(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		extra []string
		want  bool
	}{
		{
			name:  "a file muxed with +faststart carries its moov at the front",
			extra: []string{"-movflags", "+faststart"},
			want:  true,
		},
		{
			name: "the mp4 muxer leaves moov at the end when it is not asked otherwise",
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: Info.Faststart, which is the one field ffprobe
			// does not report and this package reads for itself.
			t.Parallel()

			prober := requireTools(t)
			requireEncoder(t, "libx264")

			root, rel := encode(t, "Manitu.mp4", append(h264AAC(), tc.extra...)...)
			got, err := prober.Probe(t.Context(), root, rel)
			if err != nil {
				t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
			}
			if !equal(got.Faststart, &tc.want) {
				t.Errorf("Info.Faststart = %s, want %t", show(got.Faststart), tc.want)
			}
		})
	}
}

// TestIntegrationContainerFromExtension covers the one thing ffprobe cannot tell
// this package. See scenario 3 in the file header.
func TestIntegrationContainerFromExtension(t *testing.T) {
	// Attributes checked: Info.Container and Info.Playable for MP4 bytes behind
	// an .m4v name. One demuxer serves both, so ffprobe reports the same format
	// for each and only the extension separates them.
	t.Parallel()

	prober := requireTools(t)
	requireEncoder(t, "libx264")

	root, rel := encode(t, "Manitu.m4v", append(h264AAC(), "-f", "mp4", "-movflags", "+faststart")...)

	got, err := prober.Probe(t.Context(), root, rel)
	if err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
	}
	if !equal(got.Container, new("m4v")) {
		t.Errorf("Info.Container = %s, want m4v", show(got.Container))
	}
	if !got.Playable {
		t.Errorf("Info.Playable = false (%s), want true", show(got.PlayabilityReason))
	}
}

// TestIntegrationUnplayable covers the files that are indexed with a reason. See
// scenario 4 in the file header.
func TestIntegrationUnplayable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		encoder    string
		file       string
		args       []string
		wantReason string
	}{
		{
			name:    "AC-3 audio, which is what a European release most often carries",
			encoder: "libx264",
			file:    "Manitu.mp4",
			args: append(append(append([]string{}, videoSource...), audioSource...),
				"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
				"-c:a", "ac3", "-shortest"),
			wantReason: "unsupported audio codec: ac3",
		},
		{
			name:    "MPEG-4 part 2 video, which Safari will not decode",
			encoder: "mpeg4",
			file:    "Manitu.mp4",
			args: append(append(append([]string{}, videoSource...), audioSource...),
				"-c:v", "mpeg4", "-c:a", "aac", "-shortest"),
			wantReason: "unsupported video codec: mpeg4",
		},
		{
			name:    "a file with a picture and no sound",
			encoder: "libx264",
			file:    "Manitu.mp4",
			args: append(append([]string{}, videoSource...),
				"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p"),
			wantReason: "no audio stream",
		},
		{
			name:       "Matroska behind an mp4 name, which the extension alone would not catch",
			encoder:    "libx264",
			file:       "Manitu.mp4",
			args:       append(h264AAC(), "-f", "matroska"),
			wantReason: "unsupported container: matroska,webm",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that Probe returned no error — an unplayable
			// file is still indexed — and Info.Playable with its reason.
			t.Parallel()

			prober := requireTools(t)
			requireEncoder(t, tc.encoder)

			root, rel := encode(t, tc.file, tc.args...)
			got, err := prober.Probe(t.Context(), root, rel)
			if err != nil {
				t.Fatalf("Probe() = %v, want a verdict rather than an error", err)
			}
			if got.Playable {
				t.Error("Info.Playable = true, want false")
			}
			if got.PlayabilityReason == nil || *got.PlayabilityReason != tc.wantReason {
				t.Errorf("Info.PlayabilityReason = %s, want %q", show(got.PlayabilityReason), tc.wantReason)
			}
		})
	}
}

// TestIntegrationNotMedia covers a file real ffprobe refuses. See scenario 5 in
// the file header.
func TestIntegrationNotMedia(t *testing.T) {
	// Attributes checked: that the error is a *ProbeError carrying ffprobe's own
	// code and message, and that its text names neither the directory nor the
	// file — which is what the -show_error object buys over stderr, asserted here
	// against the real thing rather than against a fake.
	t.Parallel()

	prober := requireTools(t)
	root, rel := mediaFile(t, "Manitu.mp4", []byte("this is not a video\n"))

	_, err := prober.Probe(t.Context(), root, rel)

	var probeErr *media.ProbeError
	if !errors.As(err, &probeErr) {
		t.Fatalf("Probe() = %v, want a *media.ProbeError", err)
	}
	if probeErr.ExitCode == 0 {
		t.Error("ProbeError.ExitCode = 0, want a non-zero status")
	}
	if probeErr.Message == "" {
		t.Error("ProbeError.Message is empty, want ffprobe's own description of the fault")
	}
	if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), "Manitu") {
		t.Errorf("Probe() error = %q, want it to disclose neither the directory %q nor the file name",
			err.Error(), root)
	}
}

// TestIntegrationExtract covers a real frame out of a real file. See scenario 6
// in the file header.
func TestIntegrationExtract(t *testing.T) {
	// Attributes checked: the JPEG start-of-image marker at the front of the
	// returned bytes, the decoded image's Width and Height, and the format
	// image.DecodeConfig names.
	t.Parallel()

	// thumbnail_test.go proves this package reads what a process printed. It
	// cannot prove that the argv it composes still means what it meant to ffmpeg —
	// a renamed filter, a muxer that stopped accepting "-" — which would leave
	// every canned scenario green while a household's library grew no pictures.
	thumbnailer := requireThumbnailer(t)
	requireEncoder(t, "libx264")

	// 320x240 at the source, so the scale the package asks for is an upscale and
	// the resulting width cannot be the source's by coincidence.
	root, rel := encode(t, "Der Schuh des Manitu.mp4", append(h264AAC(), "-movflags", "+faststart")...)

	// Stream 0: h264AAC maps one video track and one audio track, in that
	// order, so the picture is ffprobe's stream 0 — the number a caller would
	// have taken from Info.VideoStreamIndex for this file.
	// TestIntegrationExtractTargetsSelectedStream is where that correspondence
	// is proven rather than asserted from the argv.
	frame, err := thumbnailer.Extract(t.Context(), root, rel, time.Second, 0)
	if err != nil {
		t.Fatalf("Extract() = %v, want a frame: this ffmpeg encoded the file a moment ago", err)
	}

	// The marker Extract itself tests for, asserted here against bytes a real
	// encoder produced rather than against the fixture that was written to satisfy
	// it.
	if want := []byte{0xFF, 0xD8, 0xFF}; !bytes.HasPrefix(frame, want) {
		t.Fatalf("Extract() returned %d bytes beginning %x, want the JPEG start-of-image "+
			"marker %x", len(frame), frame[:min(len(frame), 4)], want)
	}

	config, format, err := image.DecodeConfig(bytes.NewReader(frame))
	if err != nil {
		t.Fatalf("decoding the extracted frame: %v — Extract accepted it as an image", err)
	}
	if format != "jpeg" {
		t.Errorf("the extracted frame decodes as %q, want jpeg", format)
	}
	// The width the package pins, and the height its aspect ratio implies: a grid
	// tile on a retina display, and small enough that a library of several thousand
	// costs tens of megabytes on the Pi's SSD rather than gigabytes.
	if config.Width != 640 {
		t.Errorf("the extracted frame is %d pixels wide, want 640", config.Width)
	}
	if config.Height != 480 {
		t.Errorf("the extracted frame is %d pixels high, want 480 — the height follows the "+
			"source's 4:3 aspect ratio rather than being pinned", config.Height)
	}
}

// TestIntegrationExtractRejectsNonMovContainer covers -format_whitelist against
// a real ffmpeg. See scenario 15 in the file header.
func TestIntegrationExtractRejectsNonMovContainer(t *testing.T) {
	// Attributes checked: that a Matroska file behind an .mp4 name yields an
	// *ExtractError and no bytes, and that an ordinary MP4 encoded the same
	// way except for -f does not.
	t.Parallel()

	// thumbnailArgs' own -format_whitelist mov,mp4,m4a,3gp,3g2,mj2 is pinned
	// as a literal in thumbnail_test.go's TestExtractArguments, and its
	// refusal is exercised there too — but only against the fake ffmpeg,
	// which is a shell script that decodes nothing and would print the same
	// canned frame for any format whitelist spelling at all, valid or
	// misspelled. Only a real ffmpeg can prove the flag actually rejects
	// what it names.
	thumbnailer := requireThumbnailer(t)
	requireEncoder(t, "libx264")

	// The same fixture TestIntegrationUnplayable's own "Matroska behind an
	// mp4 name" case builds: an ordinary h264/aac encode, muxed as Matroska
	// by -f rather than by the file's own name.
	root, rel := encode(t, "Manitu.mp4", append(h264AAC(), "-f", "matroska")...)

	// Stream 0, on TestIntegrationExtract's own reasoning: h264AAC maps one
	// video track before one audio track, so the picture is stream 0
	// whichever muxer wrote it.
	_, err := thumbnailer.Extract(t.Context(), root, rel, time.Second, 0)

	var extractErr *media.ExtractError
	if !errors.As(err, &extractErr) {
		t.Fatalf("Extract() = %v, want a *media.ExtractError — a Matroska file is exactly what "+
			"-format_whitelist exists to keep this package from demuxing at all", err)
	}
	if extractErr.ExitCode == 0 {
		t.Error("ExtractError.ExitCode = 0, want a non-zero status: ffmpeg refused to open the input")
	}

	// The control, on the same rule the other tables in this file use one
	// for: without it, a build that broke -format_whitelist entirely — an
	// empty string, a typo that matches nothing — would still refuse this
	// file, for the wrong reason, and pass the assertion above regardless.
	controlRoot, controlRel := encode(t, "Manitu.mp4", h264AAC()...)
	if _, err := thumbnailer.Extract(t.Context(), controlRoot, controlRel, time.Second, 0); err != nil {
		t.Errorf("Extract() on the ordinary MP4 = %v, want a frame: this file differs from the "+
			"Matroska one only in which muxer wrote it, so a refusal here means the assertion "+
			"above was never about the container at all", err)
	}
}

// twoAngleSource returns the ffmpeg arguments for a file carrying two video
// tracks of deliberately different shape, the second of which is the one the
// muxer marks default.
//
// 320x240 and 640x160 rather than two arbitrary sizes: 4:3 and 4:1 scale to
// 640x480 and 640x160 under thumbnailArgs' own scale=640:-2, so the height of
// the extracted JPEG names which track was decoded on its own. A pair differing
// only in area would come back at the same height and prove nothing.
//
// The dispositions are set explicitly in both directions. lavfi inputs carry no
// disposition at all, so without the first of these ffmpeg's own "first stream
// of each type is default" would leave the flag where file order already points
// and the fixture would not be a disagreement.
func twoAngleSource() []string {
	return []string{
		"-f", "lavfi", "-i", "color=c=red:s=320x240:r=15:d=1",
		"-f", "lavfi", "-i", "color=c=blue:s=640x160:r=15:d=1",
		"-map", "0:v", "-map", "1:v",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-disposition:v:0", "0", "-disposition:v:1", "default",
	}
}

// controlStream is one track as a control ffprobe run describes it, narrowed to
// what a stream-selection scenario has to distinguish tracks by.
//
// Deliberately its own type rather than internal/media's probeStream, which is
// unexported and could not be reached from here in any case: a control has to
// be able to disagree with the package under test, and sharing its decoder
// would be the one way to guarantee it never does.
type controlStream struct {
	// Index is ffprobe's absolute stream number, which is what -map addresses.
	Index int `json:"index"`
	// CodecType is what separates the video tracks from everything else.
	CodecType string `json:"codec_type"`
	// CodecName is read only where a scenario's fixture withholds every
	// disposition a selector could otherwise tell two streams apart by,
	// scenario 17's still-image track among them.
	CodecName string `json:"codec_name"`
	// Width and Height are the coded frame size, and are what name a track once
	// two of them differ in shape.
	Width, Height int
	// Disposition carries the only flags these scenarios read.
	Disposition struct {
		// Default marks the track a player would pick.
		Default int `json:"default"`
		// AttachedPic marks the picture the muxer attached as the file's
		// cover, which scenario 24 reads the expected index off.
		AttachedPic int `json:"attached_pic"`
	} `json:"disposition"`
}

// videoStreams runs ffprobe directly and returns the video tracks of one file,
// in the order ffprobe lists them.
//
// A control run rather than a second use of Probe, for the reason scenario 8's
// own control gives: this has to describe the fixture independently of the
// package that is under test, or a selection bug would be checked against
// itself.
func videoStreams(t *testing.T, ffprobe, path string) []controlStream {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, ffprobe,
		"-v", "error", "-print_format", "json", "-show_streams",
		"-protocol_whitelist", "file", "--", path).Output()
	if err != nil {
		t.Fatalf("control ffprobe run on the fixture: %v", err)
	}
	var document struct {
		Streams []controlStream `json:"streams"`
	}
	if err := json.Unmarshal(out, &document); err != nil {
		t.Fatalf("decoding the control run's output: %v", err)
	}

	var video []controlStream
	for _, stream := range document.Streams {
		if stream.CodecType == "video" {
			video = append(video, stream)
		}
	}
	return video
}

// TestIntegrationExtractTargetsSelectedStream is issue #207's done-when: the
// stream the geometry is read from is the stream ffmpeg decodes, against a
// fixture whose probe-selected stream and file-order-first stream are genuinely
// different tracks. See scenario 12 in the file header.
func TestIntegrationExtractTargetsSelectedStream(t *testing.T) {
	// Attributes checked: the fixture's own two video streams and their default
	// flags as a control ffprobe reports them; Info.VideoStreamIndex,
	// Info.Width and Info.Height from the real Prober; and the Width and Height
	// image.DecodeConfig reads out of the JPEG the real Thumbnailer returned,
	// against the selected stream's aspect ratio rather than the other one's.
	t.Parallel()

	// No fake can make this claim, and thumbnail_test.go's own header says so:
	// the fake ffmpeg is a shell script that decodes nothing, so it will accept
	// any -map at all and print the same canned frame. Which stream was really
	// decoded is a property of a decoder, and this is the only place in the
	// repository where a real one is asked.
	//
	// It is also the test that separates the fix from what preceded it. The old
	// argv asked for -map 0:V:0 — the first video stream in file order that is
	// not an attached picture — while the probe picked the stream the muxer
	// marked default. For the fixture below those are two different tracks of
	// two different shapes, so the old code returns a 640x480 frame where the
	// row said 640x160, and the decode-byte budget in DecodableGeometry was
	// therefore evaluated against a stream nothing went on to decode.
	prober := requireTools(t)
	thumbnailer := requireThumbnailer(t)
	requireEncoder(t, "libx264")

	root, rel := encode(t, "Doppelspur.mp4", twoAngleSource()...)
	path := filepath.Join(root, rel)

	// The fixture is a precondition rather than the subject, so it is checked
	// first and on its own terms. A build whose mov muxer dropped the
	// disposition, or which refused the second -map, would otherwise leave every
	// assertion below passing against a file with one usable track — the exact
	// shape that cannot tell the two selection rules apart.
	streams := videoStreams(t, prober.Binary(), path)
	if len(streams) != 2 {
		t.Skipf("skipping: this ffmpeg muxed %d video streams into the fixture, want 2 — "+
			"the two selection rules cannot disagree about a file with one track, so there "+
			"is nothing here to prove", len(streams))
	}
	if streams[0].Width != 320 || streams[0].Height != 240 ||
		streams[1].Width != 640 || streams[1].Height != 160 {
		t.Skipf("skipping: this ffmpeg wrote streams sized %dx%d and %dx%d, want 320x240 then "+
			"640x160 — the frame's height is what names the decoded track, and it can only do "+
			"that while the two differ in aspect",
			streams[0].Width, streams[0].Height, streams[1].Width, streams[1].Height)
	}
	if streams[0].Disposition.Default != 0 || streams[1].Disposition.Default != 1 {
		t.Skipf("skipping: this ffmpeg marked default=%d on the first video stream and default=%d "+
			"on the second, want 0 then 1 — without that the probe's rule and file order name the "+
			"same track and the fixture is not a disagreement",
			streams[0].Disposition.Default, streams[1].Disposition.Default)
	}

	info, err := prober.Probe(t.Context(), root, rel)
	if err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion: this ffmpeg muxed the file "+
			"a moment ago and a control ffprobe just described it", err)
	}
	// The probe's half of the claim. Everything the index has to say about this
	// file's picture — the codec, the geometry, the pixel format the decode
	// budget is scaled by — was read off the stream this number names.
	if info.VideoStreamIndex == nil || *info.VideoStreamIndex != streams[1].Index {
		t.Fatalf("Info.VideoStreamIndex = %s, want %d — the muxer marked the second video track "+
			"default, so that is the track a player would use and the one selectStream picked "+
			"every other field below off",
			show(info.VideoStreamIndex), streams[1].Index)
	}
	if !equal(info.Width, new(640)) || !equal(info.Height, new(160)) {
		t.Fatalf("Info.Width and Height are %s and %s, want 640 and 160 — the geometry has to come "+
			"off the same track the index names, or the two halves of this scenario are about "+
			"different streams", show(info.Width), show(info.Height))
	}

	// The extraction's half, through the exact number the row carries. A caller
	// is what makes the two agree — see DecodableGeometry's own comment — and
	// this is that caller doing it.
	frame, err := thumbnailer.Extract(t.Context(), root, rel, time.Second, *info.VideoStreamIndex)
	if err != nil {
		t.Fatalf("Extract() = %v, want a frame from stream %d", err, *info.VideoStreamIndex)
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(frame))
	if err != nil {
		t.Fatalf("decoding the extracted frame: %v — Extract accepted it as an image", err)
	}
	if format != "jpeg" {
		t.Errorf("the extracted frame decodes as %q, want jpeg", format)
	}
	if config.Width != 640 {
		t.Errorf("the extracted frame is %d pixels wide, want 640 — thumbnailWidth is pinned "+
			"regardless of which stream was decoded", config.Width)
	}
	// The whole scenario, in one number. 640x160 is the 4:1 default track scaled
	// to the pinned width; 640x480 is the 4:3 track at index 0, which is what
	// -map 0:V:0 decoded before this fix and what the budget was never
	// evaluated against.
	switch config.Height {
	case 160:
		// The frame came from the stream the index names.
	case 480:
		t.Errorf("the extracted frame is 640x%d, want 640x160 — that is the 4:3 track at index "+
			"%d, so ffmpeg decoded the first video stream in file order rather than the stream "+
			"%d the probe selected and DecodableGeometry was answered for (#207)",
			config.Height, streams[0].Index, *info.VideoStreamIndex)
	default:
		t.Errorf("the extracted frame is 640x%d, want 640x160 — the height follows the decoded "+
			"stream's aspect ratio, and neither of this file's two tracks has that one",
			config.Height)
	}

	// The control, and what makes the assertion above falsifiable rather than
	// merely satisfied. It extracts from the other track of the same file and
	// requires a visibly different frame — so a build that ignored streamIndex
	// entirely, or an ffmpeg that silently fell back to one track for both
	// requests, fails here instead of passing everything above by returning the
	// right picture for the wrong reason.
	//
	// It is also this file's only statement of what the old rule produced.
	// -map 0:V:0 named exactly this stream, so 640x480 is the frame a household
	// with such a file had cached against a row describing a 640x160 one.
	other, err := thumbnailer.Extract(t.Context(), root, rel, time.Second, streams[0].Index)
	if err != nil {
		t.Fatalf("Extract() from the non-default track at index %d = %v, want a frame: both "+
			"tracks are ordinary H.264 and the control run described them equally",
			streams[0].Index, err)
	}
	otherConfig, _, err := image.DecodeConfig(bytes.NewReader(other))
	if err != nil {
		t.Fatalf("decoding the frame extracted from index %d: %v", streams[0].Index, err)
	}
	if otherConfig.Height != 480 {
		t.Errorf("the frame extracted from index %d is 640x%d, want 640x480 — that track is "+
			"320x240, so a different height means the index this test varies is not what decides "+
			"which stream is decoded, and the assertion above proved nothing",
			streams[0].Index, otherConfig.Height)
	}
}

// coverArtAheadOfFeatureSource encodes a real MP4 whose first video stream is a
// single-frame 64x64 MJPEG still and whose second is an ordinary 320x240 H.264
// feature track, in that file order, and returns it in the two parts encode
// itself returns: the directory and the name inside it. A build that cannot
// produce either pass skips the calling test, on encode's own terms.
//
// mjpeg rather than any other still codec because it is a member of
// coverArtCodecs — the third of isCoverArt's three tests (verdict.go), the one
// that recognizes artwork by codec name when no disposition says so. Neither
// attached_pic nor still_image is set here on purpose: the mov muxer places
// artwork on its own terms rather than where -map put it, at the trailing
// iTunes-style position, which is standard for a cover and the opposite of what
// this fixture needs. isCoverArt runs three tests precisely because the muxers
// disagree like that, so recognizing the still by codec alone reaches the same
// classification without arguing with the muxer over track order. Two ffmpeg
// passes rather than one, the still encoded on its own first, so its
// single-frame shape is settled before it is muxed in front of the feature.
//
// 64x64 against 320x240 differs in both dimensions rather than only in aspect
// ratio, unlike twoAngleSource's 4:3-against-4:1 pair, because the two fixtures
// are read through different argv: controlExtractWithMapSpecifier applies no
// scale filter, so the decoded frame comes back at its source stream's own size
// and either dimension names the track it was decoded from. The file stays in
// the MP4 family the rest of this package indexes, so the scenario stands in for
// a file a household could actually hold — not because the control run below
// carries a -format_whitelist, which it does not.
func coverArtAheadOfFeatureSource(t *testing.T) (root, rel string) {
	t.Helper()

	// color= is an unbounded source (no d=), so -frames:v 1 is load-bearing: image2
	// refuses a second frame under a pattern-free name and encode would skip instead.
	coverRoot, coverRel := encode(t, "cover.jpg", "-f", "lavfi", "-i", "color=c=red:size=64x64", "-frames:v", "1")

	args := []string{"-i", filepath.Join(coverRoot, coverRel)}
	// The feature track's 320x240 is videoSource's own size rather than this fixture's:
	// resizing that shared var turns the caller's precondition guard into a silent skip.
	args = append(args, videoSource...)
	args = append(args,
		"-map", "0:v", "-map", "1:v",
		// No caller re-checks that isCoverArt still classifies this: nothing in
		// scenario 17 runs Probe, so dropping mjpeg from coverArtCodecs stays green.
		"-c:v:0", "mjpeg",
		"-c:v:1", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
	)
	return encode(t, "Titelbild.mp4", args...)
}

// controlExtractWithMapSpecifier runs ffmpeg directly against path with spec as
// its only -map argument, and returns the one MJPEG frame it wrote to stdout.
//
// Raw rather than through Thumbnailer.Extract, and for a different reason than
// videoStreams is raw: videoStreams has to be able to disagree with the package
// under test, while this argv asks for something the package cannot be asked for
// at all. thumbnailArgs only ever maps an absolute stream index —
// TestExtractStreamSelector pins that — so a type-relative specifier like
// "0:v:0" has no production caller, and composing one here is the only way to
// put it in front of a real decoder.
//
// Deliberately not thumbnailArgs, and carrying none of its bounds or its
// -format_whitelist: nothing this returns says anything about the production
// argv, only about what the specifier itself means to ffmpeg. What it does keep
// is MJPEG output and no scale filter, so the frame arrives at the decoded
// stream's native size and image.DecodeConfig can name which stream that was —
// the property every caller of this asserts on.
func controlExtractWithMapSpecifier(t *testing.T, ffmpeg, path, spec string) []byte {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, ffmpeg,
		"-hide_banner", "-v", "error", "-nostdin",
		"-protocol_whitelist", "file",
		"-i", path,
		"-map", spec,
		"-frames:v", "1",
		"-f", "image2",
		"-c:v", "mjpeg",
		"-pix_fmt", "yuvj420p",
		"-")
	// Mirrors media.go's own waitDelay: SIGKILL from the context deadline does
	// not unblock Wait by itself if a grandchild still holds the stdout pipe's
	// write end, and Output wires that pipe up on this helper's behalf.
	cmd.WaitDelay = 5 * time.Second
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("control ffmpeg run selecting %q: %v: %s", spec, err, diagnostics.String())
	}
	if len(out) == 0 {
		t.Fatalf("control ffmpeg run selecting %q exited cleanly but wrote no frame", spec)
	}
	return out
}

// TestIntegrationLowercaseMapSelectsCoverArt pins thumbnailArgs' own claim
// about the discarded "0:v:N" spelling: given a stream isCoverArt would
// recognize as artwork sitting ahead of the feature track in file order, a
// raw ffmpeg run using the type-relative "0:v:0" specifier decodes that
// artwork rather than the feature. See scenario 17 in the file header.
//
// Split out of #8's final review during #197 (flagged there as unproven) and
// deferred as #328: current production code never emits "0:v:N" or "0:V:N" —
// TestExtractStreamSelector already pins that thumbnailArgs always maps an
// absolute index — so this is a test of a discarded historical selector's
// documented claim, not of any path a regression in this package could reach.
//
// Which is what decides how to read a failure here. Nothing in this package can
// have broken, so either ffmpeg's specifier semantics changed or the prose was
// wrong all along, and the repair is to correct thumbnailArgs' own -map comment
// rather than to touch any argv.
//
// The fixture sets neither attached_pic nor still_image on its still — the two
// dispositions ffmpeg's uppercase "V" filters on — so the "0:V:0" the pre-#207
// argv actually used would not have excluded it either. Artwork recognized by
// codec name rather than by a flag is therefore the interesting case, and the
// lowercase spelling is the one asserted below.
func TestIntegrationLowercaseMapSelectsCoverArt(t *testing.T) {
	// Attributes checked: the fixture's own two video streams and their
	// dimensions as a control ffprobe reports them, and the decoded geometry
	// of a raw "-map 0:v:0" run against the picture stream's dimensions
	// rather than the feature stream's.
	t.Parallel()

	// Neither Probe nor Extract is called anywhere below: both of these are here for
	// their Binary() and for the skip gate. The subject is ffmpeg's -map, not them.
	prober := requireTools(t)
	thumbnailer := requireThumbnailer(t)
	requireEncoder(t, "libx264")
	requireEncoder(t, "mjpeg")

	root, rel := coverArtAheadOfFeatureSource(t)
	path := filepath.Join(root, rel)

	// The fixture is a precondition, checked on its own terms before it is
	// asked to prove anything: a build whose mov muxer reordered the streams
	// anyway, or that produced them at some other size, would otherwise leave
	// the assertion below passing by coincidence rather than by naming the
	// stream this scenario means to.
	streams := videoStreams(t, prober.Binary(), path)
	if len(streams) != 2 {
		t.Skipf("skipping: this ffmpeg muxed %d video streams into the fixture, want 2 — "+
			"there is no ordering to prove anything about with fewer than two", len(streams))
	}
	if streams[0].Width != 64 || streams[0].Height != 64 {
		t.Skipf("skipping: this ffmpeg wrote the first video stream at %dx%d, want 64x64 — "+
			"the fixture's picture-shaped stream is not first, so \"0:v:0\" naming it would "+
			"prove nothing", streams[0].Width, streams[0].Height)
	}
	if streams[1].Width != 320 || streams[1].Height != 240 {
		t.Skipf("skipping: this ffmpeg wrote the second video stream at %dx%d, want 320x240 — "+
			"the feature track has to differ in size from the picture for the geometry below to "+
			"tell them apart", streams[1].Width, streams[1].Height)
	}
	// The one precondition size alone cannot pin: neither attached_pic nor
	// still_image is set on this fixture on purpose (see coverArtAheadOfFeatureSource),
	// so mjpeg is the only thing that makes streams[0] artwork rather than merely
	// a small video. Without this guard a build that muxed a 64x64 H.264 track
	// first would still pass every assertion below while proving only that
	// "0:v:0" picks the first video stream — a claim nobody disputes.
	if streams[0].CodecName != "mjpeg" {
		t.Skipf("skipping: this ffmpeg's first video stream is %q, want mjpeg — the fixture's "+
			"still has to be built from a codec isCoverArt recognizes by name, since neither "+
			"disposition it also checks is set here", streams[0].CodecName)
	}

	frame := controlExtractWithMapSpecifier(t, thumbnailer.Binary(), path, "0:v:0")
	config, format, err := image.DecodeConfig(bytes.NewReader(frame))
	if err != nil {
		t.Fatalf("decoding the control extraction's output: %v — ffmpeg accepted the request "+
			"and wrote a frame a moment ago", err)
	}
	if format != "jpeg" {
		t.Errorf("the control extraction decodes as %q, want jpeg", format)
	}
	if config.Width != streams[0].Width || config.Height != streams[0].Height {
		t.Errorf("the control extraction is %dx%d, want %dx%d — \"0:v:0\" was supposed to name "+
			"the picture-shaped stream at index %d, not the %dx%d feature track at index %d: "+
			"thumbnailArgs' own comment about this discarded spelling would be unproven",
			config.Width, config.Height, streams[0].Width, streams[0].Height, streams[0].Index,
			streams[1].Width, streams[1].Height, streams[1].Index)
	}

	// The control, and what makes the assertion above falsifiable rather than
	// merely satisfied — the same shape scenario 12 uses its second extraction
	// for. Naming the feature track by its own absolute index, the only spelling
	// thumbnailArgs ever emits, has to decode 320x240: if it came back 64x64 too,
	// every assertion above would have passed for a decoder that ignores -map
	// entirely rather than one that resolves "0:v:0" the way the claim says.
	other := controlExtractWithMapSpecifier(t, thumbnailer.Binary(), path, "0:"+strconv.Itoa(streams[1].Index))
	otherConfig, _, err := image.DecodeConfig(bytes.NewReader(other))
	if err != nil {
		t.Fatalf("decoding the frame extracted from index %d: %v", streams[1].Index, err)
	}
	if otherConfig.Width != streams[1].Width || otherConfig.Height != streams[1].Height {
		t.Errorf("naming the feature track by its own absolute index decoded %dx%d, want %dx%d — "+
			"a decoder that returned the same frame regardless of -map would make the assertion "+
			"above meaningless", otherConfig.Width, otherConfig.Height, streams[1].Width, streams[1].Height)
	}
}

// embeddedCoverSource encodes a real MP4 carrying an H.264 feature, an AAC
// track and a 64x96 JPEG cover attached the way iTunes attaches one, and
// returns it in the two parts encode returns. A build that cannot produce
// either pass skips the calling test, on encode's own terms.
//
// The mp4 muxer needs no flag beyond the disposition to write the cover: a
// video stream marked -disposition:v:1 attached_pic, carrying one JPEG or PNG
// packet, is written as the covr atom under moov/udta/meta/ilst rather than as
// a track, and the mov demuxer reads that atom back as a video stream with
// attached_pic set, numbered after every real track. That is why the cover is
// stream-copied from a still encoded in a pass of its own rather than encoded
// in this one: copy keeps it the single packet the muxer requires, where an
// encode from a lavfi source would hand it a stream of frames. -shortest is
// left out deliberately, unlike h264AAC: both lavfi sources already last one
// second, and the cover's one packet is no duration for it to cut to.
//
// The expected index is read off a control run rather than assumed, so a
// muxer that someday numbers the cover differently changes the fixture, not
// the claim.
func embeddedCoverSource(t *testing.T) (root, rel string) {
	t.Helper()

	// color= is unbounded, so -frames:v 1 is what makes image2 write one file;
	// see coverArtAheadOfFeatureSource.
	coverRoot, coverRel := encode(t, "cover.jpg", "-f", "lavfi", "-i", "color=c=red:size=64x96", "-frames:v", "1")

	return embeddedCoverFilm(t, filepath.Join(coverRoot, coverRel), videoSource)
}

// embeddedCoverFilm is embeddedCoverSource's second pass on its own: it muxes
// the still at coverPath, a JPEG or a PNG file, as the attached cover of an
// MP4 whose H.264 feature is encoded from featureSource (lavfi input
// arguments, one second long, as videoSource is) beside an AAC track, and
// returns the film in encode's two parts. The cover is stream-copied, so its
// bytes reach the covr atom as they stand in coverPath, an embedded colour
// profile included.
func embeddedCoverFilm(t *testing.T, coverPath string, featureSource []string) (root, rel string) {
	t.Helper()

	args := append([]string{}, featureSource...)
	args = append(args, audioSource...)
	args = append(args,
		"-i", coverPath,
		"-map", "0:v", "-map", "1:a", "-map", "2:v",
		"-c:v:0", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac",
		"-c:v:1", "copy", "-disposition:v:1", "attached_pic",
	)
	return encode(t, "Mit Titelbild.mp4", args...)
}

// TestIntegrationEmbeddedCoverStream covers the embedded cover's index as a
// real muxer writes it and a real ffprobe reads it. See scenario 24 in the
// file header.
func TestIntegrationEmbeddedCoverStream(t *testing.T) {
	// Attributes checked: the control run's video streams, their attached_pic
	// flags and the cover's codec; Info.CoverStreamIndex, Info.VideoStreamIndex
	// and Info.Playable.
	t.Parallel()

	prober := requireTools(t)
	requireEncoder(t, "libx264")
	requireEncoder(t, "mjpeg")

	root, rel := embeddedCoverSource(t)

	// The fixture is a precondition: a build whose muxer dropped the
	// disposition would leave two plain video tracks, and a probe recording no
	// cover for that file would be right.
	var cover, feature []controlStream
	for _, stream := range videoStreams(t, prober.Binary(), filepath.Join(root, rel)) {
		if stream.Disposition.AttachedPic == 1 {
			cover = append(cover, stream)
		} else {
			feature = append(feature, stream)
		}
	}
	if len(cover) != 1 || len(feature) != 1 {
		t.Skipf("skipping: this ffmpeg muxed %d attached pictures and %d other video streams, want "+
			"one of each — without an attached cover there is nothing for the probe to record",
			len(cover), len(feature))
	}
	if cover[0].CodecName != "mjpeg" {
		t.Fatalf("the control run reads the attached picture as %q, want mjpeg: the cover was "+
			"stream-copied from a JPEG", cover[0].CodecName)
	}

	info, err := prober.Probe(t.Context(), root, rel)
	if err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
	}
	if info.CoverStreamIndex == nil || *info.CoverStreamIndex != cover[0].Index {
		t.Errorf("Info.CoverStreamIndex = %s, want %d — the index a real ffprobe gives the "+
			"attached picture is the only number a later extraction can -map it by",
			show(info.CoverStreamIndex), cover[0].Index)
	}
	if info.VideoStreamIndex == nil || *info.VideoStreamIndex != feature[0].Index {
		t.Errorf("Info.VideoStreamIndex = %s, want %d — the cover must not displace the feature",
			show(info.VideoStreamIndex), feature[0].Index)
	}
	if !info.Playable {
		t.Errorf("Info.Playable = false (%s), want true: an H.264/AAC MP4 plays with or without "+
			"a cover", show(info.PlayabilityReason))
	}
}

// TestIntegrationOversizedFrame covers the decode bound against a real decoder.
// See scenario 7 in the file header.
func TestIntegrationOversizedFrame(t *testing.T) {
	// Attributes checked: that Extract's error is a *media.ExtractError — ffmpeg
	// ran and refused the file — and that no image came back with it.
	t.Parallel()

	// The only scenario anywhere that proves -max_pixels is live rather than
	// merely accepted. thumbnail_test.go pins it in the argv and asserts it sits
	// before -i, but the fake ffmpeg it pins against is a shell script that would
	// take any flag at all — so a spelling libavutil stopped recognising, or the
	// bound moved after -i where it binds the encoder instead, would leave every
	// canned scenario green while a header claiming an enormous frame had the Pi
	// allocate for it.
	//
	// -max_alloc is not exercised here. Nothing in this file asks for a single
	// block over ninety-six mebibytes, so this proves it accepted and not that it
	// bounds anything — and its refusal path exits zero with no frame, which is
	// #210 rather than something to assert on.
	//
	// DecodableGeometry is the layer that keeps the ordinary case from costing a
	// process, and it answers from what the index was told. This is the other
	// layer: what the bitstream turns out to hold, which no header has to agree
	// with. Extract is called directly, so nothing but the argv can produce the
	// refusal.
	thumbnailer := requireThumbnailer(t)
	requireEncoder(t, "libx264")

	// 4096x2176 is 8,912,896 pixels against a budget of 8,847,360 — one macroblock
	// row over, which is the smallest overshoot the encoder can be asked for and
	// still about a second to produce at ultrafast. A frame far larger would prove
	// the same thing and cost the suite real time on every run.
	//
	// What the refusal reads as, when this was written: "[h264 @ ...] Picture size
	// 4096x2176 exceeds specified max pixel count 8847360". Recorded here rather
	// than asserted on, because the wording is libavutil's and moves between
	// builds while the exit status does not.
	source := []string{"-f", "lavfi", "-i", "testsrc=size=4096x2176:rate=15:duration=1"}
	args := append(append([]string{}, source...),
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p")
	root, rel := encode(t, "Riesenbild.mp4", args...)

	// Stream 0: the encode above maps one video track and nothing else.
	frame, err := thumbnailer.Extract(t.Context(), root, rel, time.Second, 0)

	// Any non-zero exit satisfies this, including "Unrecognized option", so on its
	// own it would pass just as well against an argv ffmpeg refused outright — a
	// misspelled -max_pixels, a flag libavutil dropped. What rules that out is
	// TestIntegrationExtract, which runs the same argv against an ordinary file
	// and requires exit zero and a decodable frame. The two are a pair: this one
	// says the bound refuses, that one says the command line is otherwise sound.
	// Neither is worth much without the other, so do not skip or delete that one
	// without reading this.
	if _, ok := errors.AsType[*media.ExtractError](err); !ok {
		t.Fatalf("Extract() = %v, want a *media.ExtractError — ffmpeg decoded a frame of "+
			"8,912,896 pixels, so the bound the argv carries is not reaching the decoder and a "+
			"file whose header declares an enormous frame would allocate for it", err)
	}
	if frame != nil {
		t.Errorf("Extract() returned %d bytes alongside the error, want none", len(frame))
	}
}

// controlArgvFromProbeArgs derives TestIntegrationProbeDecodeBound's control
// argv from media.ProbeArgsForTest's actual output, rather than a
// hand-copied list of the same flags: it strips the three #206 bounding-flag
// pairs (-max_pixels, -max_alloc and -max_streams, each with its value) and
// substitutes path for the fixed "/dev/fd/3" probeArgs points ffprobe at,
// since the control has to read the fixture straight off disk rather than
// through the descriptor Probe passes.
//
// This is what "probeArgs' own flags, minus the three bounding flags" means
// in code rather than only in a comment (#214): a future edit to probeArgs
// that adds, removes or renames a flag changes what this control strips or
// leaves in, so a drift that would have silently weakened the hand-written
// list instead changes the control run's own behaviour — and the two
// t.Fatalf calls below turn the two ways that could happen unnoticed (a
// bounding flag renamed out from under the strip list, or the descriptor
// placeholder renamed out from under the substitution) into a named failure
// rather than a control that quietly stopped being one.
func controlArgvFromProbeArgs(t *testing.T, path string) []string {
	t.Helper()

	const probeDescriptorPath = "/dev/fd/3"
	bounding := map[string]bool{"-max_pixels": true, "-max_alloc": true, "-max_streams": true}

	full := media.ProbeArgsForTest()
	argv := make([]string, 0, len(full))
	stripped := map[string]bool{}
	substituted := false
	for i := 0; i < len(full); i++ {
		if bounding[full[i]] {
			stripped[full[i]] = true
			i++ // also drop the value this flag takes
			continue
		}
		arg := full[i]
		if arg == probeDescriptorPath {
			arg = path
			substituted = true
		}
		argv = append(argv, arg)
	}

	if len(stripped) != len(bounding) {
		t.Fatalf("ProbeArgsForTest() = %v, want all of %v present — this control is only \"probeArgs "+
			"minus the bounding flags\" if every one of them was actually found and stripped; "+
			"probeArgs no longer names one of them under the name this derivation looks for",
			full, bounding)
	}
	if !substituted {
		t.Fatalf("ProbeArgsForTest() = %v, want it to still name %q as its input — the control run has "+
			"to point at the fixture's real path instead, and this is the one substitution this "+
			"derivation makes on purpose", full, probeDescriptorPath)
	}
	return argv
}

// TestIntegrationProbeDecodeBound covers the probe-side decode bound added by
// #206, against a real ffprobe. See scenario 8 in the file header.
func TestIntegrationProbeDecodeBound(t *testing.T) {
	// Attributes checked: that a control run of ffprobe, given the fixture and
	// none of probeArgs' bounding flags, recovers the fixture's true geometry —
	// proving the fixture reaches try_decode_frame and is not refused for some
	// unrelated reason — and that Probe, through the package's own bound argv,
	// returns a *media.ProbeError instead.
	t.Parallel()

	prober := requireTools(t)
	requireEncoder(t, "libx264")

	// The same overshoot TestIntegrationOversizedFrame uses, for the same
	// reason: 4096x2176 is the smallest amount over maxDecodePixels a real
	// encoder can be asked for and still cost about a second to produce.
	//
	// "-f h264" is what makes this an elementary stream rather than a muxed
	// file: ffmpeg's raw H.264 muxer writes Annex-B, so the SPS, PPS and every
	// slice carry their own start codes in-band — exactly the shape an avc1
	// track with no avcC commits a decoder to reading, and exactly what #206
	// describes as the trigger.
	source := []string{"-f", "lavfi", "-i", "testsrc=size=4096x2176:rate=15:duration=1"}
	args := append(append([]string{}, source...),
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-f", "h264")
	elementaryRoot, elementaryRel := encode(t, "Riesenbild.h264", args...)
	elementary, err := os.ReadFile(filepath.Join(elementaryRoot, elementaryRel))
	if err != nil {
		t.Fatalf("reading the elementary stream ffmpeg just wrote: %v", err)
	}

	root := t.TempDir()
	path := filepath.Join(root, "Riesenbild.mp4")
	if err := os.WriteFile(path, buildZeroGeometryFixture(elementary), 0o644); err != nil {
		t.Fatalf("writing the crafted fixture: %v", err)
	}

	// The control run: probeArgs' own flags, minus the three #206 added, run
	// directly against the fixture rather than through the package. Only
	// this scenario needs a raw ffprobe invocation — every other one in this
	// file goes through the package under test, because only here is the
	// point to compare against what the package deliberately no longer
	// allows. controlArgvFromProbeArgs derives this from probeArgs' actual
	// output rather than a hand-copied list, so it stays "the real argv minus
	// the bounding flags" even as probeArgs changes (#214) — nothing here has
	// to be kept in step by hand any more.
	//
	// prober.Binary() rather than a second "ffprobe" lookup through PATH, so
	// "the identical binary" a few lines below is true by construction rather
	// than by two lookups happening to agree.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	controlArgv := controlArgvFromProbeArgs(t, path)
	controlCmd := exec.CommandContext(ctx, prober.Binary(), controlArgv...)
	var controlStderr bytes.Buffer
	controlCmd.Stderr = &controlStderr
	controlOut, err := controlCmd.Output()
	if err != nil {
		t.Fatalf("control ffprobe run on the fixture: %v (%s) — want it to exit cleanly and "+
			"recover the fixture's true geometry, which is what proves the fixture reaches "+
			"try_decode_frame at all", err, controlStderr.String())
	}
	var control struct {
		Streams []struct{ Width, Height int } `json:"streams"`
	}
	if err := json.Unmarshal(controlOut, &control); err != nil {
		t.Fatalf("decoding the control run's output: %v", err)
	}
	if len(control.Streams) != 1 || control.Streams[0].Width != 4096 || control.Streams[0].Height != 2176 {
		t.Fatalf("control ffprobe run reported streams %+v, want one stream at 4096x2176 — "+
			"without that, this fixture is not proven to reach try_decode_frame and the "+
			"assertion below would pass for a reason unrelated to the decode bound",
			control.Streams)
	}

	// The patched run: Probe, through the real Prober and the real probeArgs.
	// Any non-zero exit satisfies errors.As on its own, the same caveat
	// TestIntegrationOversizedFrame notes for its own pair — what rules that
	// out here is the control run just above, which used the identical
	// fixture and the identical binary and came back describing a real
	// 4096x2176 frame. Neither assertion is worth much without the other.
	_, err = prober.Probe(t.Context(), root, "Riesenbild.mp4")
	if _, ok := errors.AsType[*media.ProbeError](err); !ok {
		t.Fatalf("Probe() = %v, want a *media.ProbeError — the control run above recovered this "+
			"fixture's true geometry, so a decode happened, and probeArgs' -max_pixels/-max_alloc "+
			"are not reaching it", err)
	}
}

// TestIntegrationHonestOversizedFile covers the cost #206 accepted rather than
// overlooked: an honestly-muxed file above maxDecodePixels is refused exactly
// like the crafted fixture above, not only permitted at unbounded cost. See
// scenario 9 in the file header.
func TestIntegrationHonestOversizedFile(t *testing.T) {
	// Attributes checked: that Probe returns a *media.ProbeError (the file is
	// dropped, not the scan root it sits in — see #206's ffprobe.go comment on
	// ErrProbeInterrupted vs ProbeError); that the error is neither
	// ErrMalformedOutput nor ErrProbeInterrupted, the two classifications that
	// end a scan rather than a title (scanner/probe.go's classifyProbeFailure);
	// that the error names neither the root nor the file; that the returned
	// Info is the zero value, so nothing half-probed reaches media_file; and
	// that ffprobe's diagnostics reached the log, since the error itself
	// carries no reason for this refusal.
	t.Parallel()

	// The PATH check first: requireEncoder's encoder listing swallows a
	// failed exec.Command and returns "", so calling it before this loop
	// would skip a machine with no ffmpeg at all with "built without
	// libx264" — blaming the build for a missing binary.
	for _, binary := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skipf("skipping: %s is not on PATH", binary)
		}
	}
	requireEncoder(t, "libx264")
	// Not requireTools: it wires a discardLogger, and the log assertion below
	// needs a recording one. Only the PATH loop above is shared.
	logger, log := recordingLogger()
	prober, err := media.New(media.Options{Logger: logger})
	if err != nil {
		t.Fatalf("New() = %v, want a Prober: ffprobe was found on PATH a moment ago", err)
	}

	// The same fixture TestIntegrationOversizedFrame builds for the extraction
	// side: an ordinary mux, a real avcC, real width and height in the
	// VisualSampleEntry — nothing crafted. If this ever starts probing clean
	// again, it means this ffmpeg no longer opens a codec for a stream whose
	// geometry the container already gave, which is an improvement and shrinks
	// #206's accepted cost — update the paragraphs in doc.go, ffprobe.go and
	// maxDecodePixels' own comment that describe it. Do not delete this test.
	source := []string{"-f", "lavfi", "-i", "testsrc=size=4096x2176:rate=15:duration=1"}
	args := append(append([]string{}, source...),
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p")
	root, rel := encode(t, "Riesenbild.mp4", args...)

	got, err := prober.Probe(t.Context(), root, rel)

	var probeErr *media.ProbeError
	if !errors.As(err, &probeErr) {
		t.Fatalf("Probe() = %v, want a *media.ProbeError: this ffmpeg opens a codec for a video "+
			"stream even when the container already declares its geometry (verified against a "+
			"real ffprobe during #206's implementation), so an honest file above maxDecodePixels "+
			"is refused the same way a crafted one is", err)
	}
	if errors.Is(err, media.ErrMalformedOutput) || errors.Is(err, media.ErrProbeInterrupted) {
		t.Errorf("Probe() = %v, want neither ErrMalformedOutput nor ErrProbeInterrupted: either "+
			"would abort the whole scan root rather than drop this one title", err)
	}
	if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), "Riesenbild") {
		t.Errorf("Probe() error = %q, want it to disclose neither the directory %q nor the file "+
			"name", err.Error(), root)
	}
	// The claim doc.go and ffprobe.go both make about this refusal: it costs
	// more than an ordinary ProbeError, because the JSON ffprobe was printing
	// was cut off before -show_error's object, so there is no better reason
	// than a bare exit status.
	if probeErr.Code != 0 {
		t.Errorf("ProbeError.Code = %d, want 0 — the document was cut off before an error object "+
			"could be printed", probeErr.Code)
	}
	if probeErr.Message != "" {
		t.Errorf("ProbeError.Message = %q, want it empty for the same reason", probeErr.Message)
	}
	checkInfo(t, got, media.Info{})
	if got := log(); !strings.Contains(got, "ffprobe reported a problem") || !strings.Contains(got, "Riesenbild") {
		t.Errorf("the log recorded %q, want ffprobe's diagnostics naming the file — the error "+
			"itself is not allowed to, so this is the only place the reason for this refusal "+
			"reaches anything", got)
	}
}

// TestIntegrationProbeAdmitsInsideBudget is the counterweight to every other
// scenario in this file that asserts a refusal: it proves probeArgs' decode
// bound admits a file that needs a decode to be described, rather than
// refusing every file that reaches try_decode_frame regardless of size. See
// scenario 10 in the file header.
func TestIntegrationProbeAdmitsInsideBudget(t *testing.T) {
	// Attributes checked: that Probe returns no error, and that Info.Width and
	// Info.Height come back as the bitstream's real dimensions — recovered
	// through the same try_decode_frame fallback the crafted fixture forces,
	// on a frame small enough that -max_pixels/-max_alloc do not refuse it.
	t.Parallel()

	prober := requireTools(t)
	requireEncoder(t, "libx264")

	// Well inside maxDecodePixels (8,847,360): 320x240 is 76,800.
	source := []string{"-f", "lavfi", "-i", "testsrc=size=320x240:rate=15:duration=1"}
	args := append(append([]string{}, source...),
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-f", "h264")
	elementaryRoot, elementaryRel := encode(t, "Kleinbild.h264", args...)
	elementary, err := os.ReadFile(filepath.Join(elementaryRoot, elementaryRel))
	if err != nil {
		t.Fatalf("reading the elementary stream ffmpeg just wrote: %v", err)
	}

	root := t.TempDir()
	path := filepath.Join(root, "Kleinbild.mp4")
	if err := os.WriteFile(path, buildZeroGeometryFixture(elementary), 0o644); err != nil {
		t.Fatalf("writing the crafted fixture: %v", err)
	}

	// A control proving the geometry really is unobtainable without a decode,
	// the same discipline scenario 8 applies to its own fixture: run against
	// an artificially tiny -max_pixels, below 320x240's 76,800, and require
	// that it does not recover the real geometry either. Without this, a
	// future change that stops withholding geometry in the crafted tkhd/
	// sample entry would leave this test passing for a reason unrelated to
	// try_decode_frame — the container would simply say 320x240 outright.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	controlArgv := []string{
		"-v", "error", "-print_format", "json", "-show_streams",
		"-protocol_whitelist", "file", "-max_pixels", "65536", "--", path,
	}
	controlOut, _ := exec.CommandContext(ctx, prober.Binary(), controlArgv...).Output()
	var control struct {
		Streams []struct{ Width, Height int } `json:"streams"`
	}
	_ = json.Unmarshal(controlOut, &control)
	if len(control.Streams) == 1 && control.Streams[0].Width == 320 && control.Streams[0].Height == 240 {
		t.Fatalf("a control run with -max_pixels below this fixture's own geometry still recovered " +
			"320x240, so this fixture no longer withholds its geometry from the container — the " +
			"assertion below would pass for a reason unrelated to try_decode_frame")
	}

	got, err := prober.Probe(t.Context(), root, "Kleinbild.mp4")
	if err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion: a 320x240 frame is well "+
			"inside the decode budget, so a refusal here means the bound is refusing every file "+
			"try_decode_frame reaches rather than only the ones over its ceiling", err)
	}
	if got.Width == nil || *got.Width != 320 || got.Height == nil || *got.Height != 240 {
		t.Errorf("Probe() reported width %s height %s, want 320x240 recovered from the "+
			"bitstream — the container's own tkhd and sample entry both declare zero",
			show(got.Width), show(got.Height))
	}
}

// multiStreamSource returns the ffmpeg arguments for a one-video, n-audio-track
// file, all encoded from the package's own tiny synthetic sources: a single
// audio input mapped n times, so an arbitrary track count costs one extra
// -map rather than n encodes. Each -map of the same input stream still
// produces its own independently encoded output track.
func multiStreamSource(n int) []string {
	args := append(append([]string{}, videoSource...), audioSource...)
	args = append(args, "-map", "0:v")
	for range n {
		args = append(args, "-map", "1:a")
	}
	return append(args, "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-shortest")
}

// TestIntegrationProbeStreamCountBound covers maxProbeStreams against a real
// ffprobe: that it admits a file with a realistic track count and refuses one
// carrying more streams than the ceiling, rather than merely being present in
// the argv. See scenario 11 in the file header.
func TestIntegrationProbeStreamCountBound(t *testing.T) {
	// Attributes checked: that a 40-track file (1 video + 39 audio, well
	// inside a real UHD rip's track count) probes cleanly with its real
	// geometry; that a 65-track file — one past maxProbeStreams — comes back
	// as a *media.ProbeError carrying a populated Code and Message (unlike
	// the pixel/alloc bound's refusal, this one is caught before any decode
	// is attempted, so ffprobe has a complete -show_error object to print);
	// that the error unwraps to neither ErrMalformedOutput nor
	// ErrProbeInterrupted; that it names neither the root nor the file; and
	// that Info comes back as the zero value.
	t.Parallel()

	prober := requireTools(t)
	requireEncoder(t, "libx264")

	admitRoot, admitRel := encode(t, "Serie-Staffel.mp4", multiStreamSource(39)...)
	admitInfo, err := prober.Probe(t.Context(), admitRoot, admitRel)
	if err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion: 40 streams is well inside "+
			"maxProbeStreams, and its own comment argues that ceiling has to stay generous enough "+
			"to admit a real disc rip's dubs and subtitle tracks", err)
	}
	if admitInfo.Width == nil || *admitInfo.Width != 320 || admitInfo.Height == nil || *admitInfo.Height != 240 {
		t.Errorf("the 40-stream file reported width %s height %s, want 320x240 — "+
			"avformat_find_stream_info did not complete across every stream",
			show(admitInfo.Width), show(admitInfo.Height))
	}

	refuseRoot, refuseRel := encode(t, "Serie-Staffel-Uebergross.mp4", multiStreamSource(64)...)
	refuseInfo, err := prober.Probe(t.Context(), refuseRoot, refuseRel)

	var probeErr *media.ProbeError
	if !errors.As(err, &probeErr) {
		t.Fatalf("Probe() = %v, want a *media.ProbeError: 65 streams is one past maxProbeStreams", err)
	}
	if errors.Is(err, media.ErrMalformedOutput) || errors.Is(err, media.ErrProbeInterrupted) {
		t.Errorf("Probe() = %v, want neither ErrMalformedOutput nor ErrProbeInterrupted: either "+
			"would abort the whole scan root rather than drop this one title", err)
	}
	// -max_streams is caught in avformat_new_stream during the header read,
	// before avformat_find_stream_info ever opens a decoder — so unlike the
	// pixel/alloc refusal, ffprobe has a complete document to print and
	// Code/Message are populated rather than zero. Recorded here rather than
	// asserted on beyond non-empty, because the wording is libavutil's own
	// ("Cannot allocate memory", code -12 at the time this was written) and
	// moves between builds.
	if probeErr.Code == 0 {
		t.Errorf("ProbeError.Code = 0, want it populated: this refusal is caught before any " +
			"decode is attempted, so ffprobe has a complete -show_error object to print")
	}
	if probeErr.Message == "" {
		t.Errorf("ProbeError.Message = %q, want it populated for the same reason", probeErr.Message)
	}
	if strings.Contains(err.Error(), refuseRoot) || strings.Contains(err.Error(), "Uebergross") {
		t.Errorf("Probe() error = %q, want it to disclose neither the directory %q nor the file "+
			"name", err.Error(), refuseRoot)
	}
	checkInfo(t, refuseInfo, media.Info{})
}

// sizedH264AAC returns the arguments for an ordinary playable encode at a
// chosen frame size, so two fixtures can be told apart by their geometry
// alone — the property TestIntegrationProbeSurvivesPathSubstitution and
// TestIntegrationExtractSurvivesPathSubstitution each check to tell which of
// two files was actually read.
func sizedH264AAC(width, height int) []string {
	source := []string{"-f", "lavfi", "-i", fmt.Sprintf("testsrc=size=%dx%d:rate=15:duration=1", width, height)}
	args := append(append([]string{}, source...), audioSource...)
	return append(args,
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-shortest")
}

// wrapWithSentinel writes a shell script that creates sentinelPath and then
// execs realBinary with whatever arguments it was itself given, and returns
// the wrapper's own path.
//
// The touch is what turns "the real binary has started" into an event a test
// can synchronize on exactly, rather than guessing how long Probe or
// Extract's own internal open takes relative to a fixed sleep. Both this
// package's exec.CommandContext and the wrapper's own exec preserve an
// inherited file descriptor across the hop — neither sets FD_CLOEXEC on it —
// so cmd.ExtraFiles reaches the real binary through this wrapper exactly as
// it would reach it directly.
func wrapWithSentinel(t *testing.T, realBinary string) (wrapperPath, sentinelPath string) {
	t.Helper()

	dir := t.TempDir()
	sentinelPath = filepath.Join(dir, "started")
	wrapperPath = filepath.Join(dir, filepath.Base(realBinary))

	script := fmt.Sprintf("#!/bin/sh\ntouch '%s'\nexec '%s' \"$@\"\n", sentinelPath, realBinary)
	fakeexec.WriteScript(t, wrapperPath, []byte(script))
	return wrapperPath, sentinelPath
}

// waitForSentinel blocks until path exists, and reports whether it did.
//
// Polled rather than watched: the real ffprobe or ffmpeg this wraps starts in
// anywhere from a few hundred microseconds to several milliseconds depending
// on the host, and a filesystem watch would be more machinery than the
// property being waited on justifies.
//
// Reports failure through t.Errorf and a bool return rather than t.Fatalf:
// both call sites run this from a goroutine other than the one running the
// test, and testing.T documents FailNow (which Fatalf calls) as safe only
// from that one goroutine — called elsewhere it Goexits the calling goroutine
// without stopping the test, which here would skip the rename these callers
// exist to perform and fail the test on the wrong assertion instead.
func waitForSentinel(t *testing.T, path string) bool {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		time.Sleep(time.Millisecond)
	}
	t.Errorf("the wrapped process never started: %s was never created", path)
	return false
}

// TestIntegrationProbeSurvivesPathSubstitution is issue #95's done-when for
// Probe: once this package has opened and fstat'd a file, nothing that
// happens to its name afterwards can change what ffprobe describes. See
// scenario 13 in the file header, and doc.go's "Opening a file" section for
// what closing this means architecturally.
func TestIntegrationProbeSurvivesPathSubstitution(t *testing.T) {
	// Attributes checked: Info.Width and Info.Height, against a real ffprobe
	// reading a file substituted at the same name after this package's own
	// open — timed deterministically via wrapWithSentinel rather than by a
	// race that might or might not land in the interesting window.
	t.Parallel()

	requireTools(t)
	requireEncoder(t, "libx264")

	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Fatalf("requireTools just confirmed ffprobe is on PATH: %v", err)
	}

	// Two fixtures whose geometry cannot be confused for one another.
	originalRoot, originalRel := encode(t, "A.mp4", sizedH264AAC(320, 240)...)
	original, err := os.ReadFile(filepath.Join(originalRoot, originalRel))
	if err != nil {
		t.Fatalf("reading the fixture ffmpeg just encoded: %v", err)
	}
	substituteRoot, substituteRel := encode(t, "B.mp4", sizedH264AAC(640, 480)...)
	substitute, err := os.ReadFile(filepath.Join(substituteRoot, substituteRel))
	if err != nil {
		t.Fatalf("reading the fixture ffmpeg just encoded: %v", err)
	}

	// The original starts out at the name Probe is asked for; the substitute
	// is staged beside it, on the same filesystem, so the swap below is one
	// atomic rename rather than a copy a partial write could be observed
	// mid-way through.
	root, rel := mediaFile(t, "Manitu.mp4", original)
	staged := filepath.Join(root, ".substitute.mp4")
	writeFile(t, staged, substitute)

	wrapper, sentinel := wrapWithSentinel(t, ffprobe)
	// media.NewForTest, not New: New's own argv self-check would touch the
	// sentinel itself, during construction and well before the goroutine
	// below starts polling for it — which would make waitForSentinel return
	// immediately, on the self-check's own touch, and race the rename against
	// Probe's openInRoot instead of synchronizing with it. The self-check
	// itself is proven separately, in TestIntegrationSelfCheckAcceptsRealBinaries.
	prober, err := media.NewForTest(media.Options{Binary: wrapper, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("NewForTest() with the sentinel wrapper = %v, want nil: it is ffprobe under another name", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		// By the time the wrapper's touch lands, Probe's own openInRoot has
		// already opened and fstat'd the original file — that call happens
		// strictly before Probe ever execs anything. So this rename can only
		// ever race what the child does with a descriptor already captured,
		// never the open itself.
		if !waitForSentinel(t, sentinel) {
			return
		}
		if err := os.Rename(staged, filepath.Join(root, rel)); err != nil {
			t.Errorf("substituting the file mid-probe: %v", err)
		}
	}()

	got, err := prober.Probe(t.Context(), root, rel)
	<-done
	if err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
	}

	// The file at this name is 640x480 by the time Probe returns — the
	// rename above is what makes that true — so 320x240 here can only have
	// come from the descriptor openInRoot verified, not from ffprobe
	// re-resolving the name it was given.
	if got.Width == nil || *got.Width != 320 || got.Height == nil || *got.Height != 240 {
		t.Fatalf("Probe() reported %sx%s, want 320x240 — the file substituted at the same "+
			"name mid-probe is 640x480, so anything else here means ffprobe read the name "+
			"instead of the descriptor this package already verified",
			show(got.Width), show(got.Height))
	}
}

// TestIntegrationExtractSurvivesPathSubstitution is issue #95's done-when for
// Extract, which doc.go names as the worse of the two consequences: the
// wrong frame would be cached under the original file's own identifier. See
// scenario 14 in the file header.
func TestIntegrationExtractSurvivesPathSubstitution(t *testing.T) {
	// Attributes checked: the extracted frame's height, against a real ffmpeg
	// reading a file substituted at the same name after this package's own
	// open, on the same synchronization TestIntegrationProbeSurvivesPathSubstitution
	// uses.
	t.Parallel()

	requireTools(t)
	requireEncoder(t, "libx264")

	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatalf("requireTools just confirmed ffmpeg is on PATH: %v", err)
	}

	// 4:3 and 4:1, the same pair twoAngleSource uses for the same reason:
	// they scale to different heights under thumbnailArgs' own
	// scale=640:-2, so the extracted frame's height alone says which file
	// was actually decoded.
	originalRoot, originalRel := encode(t, "A.mp4", sizedH264AAC(320, 240)...)
	original, err := os.ReadFile(filepath.Join(originalRoot, originalRel))
	if err != nil {
		t.Fatalf("reading the fixture ffmpeg just encoded: %v", err)
	}
	substituteRoot, substituteRel := encode(t, "B.mp4", sizedH264AAC(640, 160)...)
	substitute, err := os.ReadFile(filepath.Join(substituteRoot, substituteRel))
	if err != nil {
		t.Fatalf("reading the fixture ffmpeg just encoded: %v", err)
	}

	root, rel := mediaFile(t, "Manitu.mp4", original)
	staged := filepath.Join(root, ".substitute.mp4")
	writeFile(t, staged, substitute)

	wrapper, sentinel := wrapWithSentinel(t, ffmpeg)
	// media.NewThumbnailerForTest, not NewThumbnailer, for the reason
	// TestIntegrationProbeSurvivesPathSubstitution's identical substitution
	// gives: the real self-check would touch the sentinel itself during
	// construction, before the goroutine below ever starts polling for it.
	thumbnailer, err := media.NewThumbnailerForTest(media.ThumbnailOptions{Binary: wrapper, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("NewThumbnailerForTest() with the sentinel wrapper = %v, want nil: it is ffmpeg "+
			"under another name", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		// See TestIntegrationProbeSurvivesPathSubstitution: the touch cannot
		// land before Extract's own openInRoot already succeeded.
		if !waitForSentinel(t, sentinel) {
			return
		}
		if err := os.Rename(staged, filepath.Join(root, rel)); err != nil {
			t.Errorf("substituting the file mid-extraction: %v", err)
		}
	}()

	// Stream 0: sizedH264AAC maps one video track and one audio track, in
	// that order.
	frame, err := thumbnailer.Extract(t.Context(), root, rel, time.Second, 0)
	<-done
	if err != nil {
		t.Fatalf("Extract() = %v, want a frame: this ffmpeg encoded the fixture a moment ago", err)
	}

	config, format, err := image.DecodeConfig(bytes.NewReader(frame))
	if err != nil {
		t.Fatalf("decoding the extracted frame: %v — Extract accepted it as an image", err)
	}
	if format != "jpeg" {
		t.Errorf("the extracted frame decodes as %q, want jpeg", format)
	}
	// The file at this name is the 4:1 fixture by the time Extract returns,
	// which scales to 640x160 unchanged (it is already at the pinned
	// width). Reporting 480 — the 4:3 original's own height — is what
	// proves the descriptor, not the substituted name, is what ffmpeg
	// decoded.
	if config.Height != 480 {
		t.Errorf("the extracted frame is 640x%d, want 640x480 — the file substituted at the "+
			"same name mid-extraction scales to 640x160, so anything else here means ffmpeg "+
			"read the name instead of the descriptor this package already verified",
			config.Height)
	}
}

// wrapAlwaysRejectingOneFlag writes a shell script that execs realBinary with
// one additional, deliberately unrecognised flag appended after whatever
// arguments it was itself given, and returns the wrapper's own path.
//
// Standing in for the trigger issue #208 exists to catch: an ffmpeg or
// ffprobe old enough, or built without a filter one of probeArgs' or
// thumbnailArgs' own flags touches, to reject an ordinary argument outright.
// This repository has no such build to install and run for real, so a
// wrapper around today's real binary — which then genuinely refuses to
// start, on its own real argument parser rather than a fake's canned exit
// status — is what proves New's and NewThumbnailer's self-checks reach a
// real subprocess's actual exit status and diagnostic. thumbnail_test.go's
// own header makes the same point for -format_whitelist: a shell script
// standing in for ffmpeg would accept any flag at all, valid or misspelled,
// so only a real binary can prove a rejection is really happening.
//
// Appended rather than prepended: ffprobe/ffmpeg parse their argv in order,
// and the self-check's own "-v error" has to be consumed before this flag is
// reached — placed first, the flag's own unexpected-argument handling
// swallows the following token (here, "-v") as its value instead of failing
// on its name alone, and errors out only after the loglevel was never
// applied, leaving the full startup banner in front of the one line this
// wrapper exists to trigger.
func wrapAlwaysRejectingOneFlag(t *testing.T, realBinary string) (wrapperPath string) {
	t.Helper()

	dir := t.TempDir()
	wrapperPath = filepath.Join(dir, filepath.Base(realBinary))
	script := fmt.Sprintf("#!/bin/sh\nexec '%s' \"$@\" '-this-flag-does-not-exist-9c1f'\n", realBinary)
	fakeexec.WriteScript(t, wrapperPath, []byte(script))
	return wrapperPath
}

// TestIntegrationSelfCheckAcceptsRealBinaries covers New's and
// NewThumbnailer's own argv self-checks (issue #208) against this machine's
// real ffprobe and ffmpeg. See scenario 16 in the file header.
func TestIntegrationSelfCheckAcceptsRealBinaries(t *testing.T) {
	// Attributes checked: that New and NewThumbnailer both succeed. Every
	// other integration test in this package already depends on this
	// implicitly, through requireTools and requireThumbnailer — this is the
	// one scenario that states it as the property under test rather than as
	// a precondition for something else, and the one that would go red first
	// if the self-check itself ever became the failure #208 exists to
	// prevent.
	t.Parallel()

	requireTools(t)

	if _, err := media.New(media.Options{Logger: discardLogger()}); err != nil {
		t.Errorf("New() = %v, want nil: this machine's real ffprobe should accept probeArgs' own "+
			"resource bounds — a real ffprobe rejecting its own self-check would mean the check "+
			"is unusable rather than protective", err)
	}
	if _, err := media.NewThumbnailer(media.ThumbnailOptions{Logger: discardLogger()}); err != nil {
		t.Errorf("NewThumbnailer() = %v, want nil: this machine's real ffmpeg should accept "+
			"thumbnailArgs' own resource bounds, for the same reason", err)
	}
}

// TestIntegrationSelfCheckRejectsABrokenBinary covers the reject half of the
// same self-checks, against a real ffprobe/ffmpeg made to refuse one flag
// rather than a fake standing in for one. See scenario 16 in the file
// header.
func TestIntegrationSelfCheckRejectsABrokenBinary(t *testing.T) {
	t.Parallel()

	t.Run("New", func(t *testing.T) {
		// Attributes checked: that New returns no Prober, that the error
		// wraps ErrProbeArgvRejected, and that its message names the flag
		// the wrapper made ffprobe reject — proving the diagnostic a real
		// build prints, not only a staged fake's, reaches the caller.
		t.Parallel()

		requireTools(t)
		ffprobe, err := exec.LookPath("ffprobe")
		if err != nil {
			t.Fatalf("requireTools just confirmed ffprobe is on PATH: %v", err)
		}
		wrapper := wrapAlwaysRejectingOneFlag(t, ffprobe)

		prober, err := media.New(media.Options{Binary: wrapper, Logger: discardLogger()})
		if prober != nil {
			t.Error("New() returned a Prober alongside the error")
		}
		if !errors.Is(err, media.ErrProbeArgvRejected) {
			t.Errorf("New() = %v, want it to unwrap to ErrProbeArgvRejected", err)
		}
		if !strings.Contains(err.Error(), "this-flag-does-not-exist-9c1f") {
			t.Errorf("New() = %v, want the message to name the flag a real ffprobe rejected", err)
		}
	})

	t.Run("NewThumbnailer", func(t *testing.T) {
		// Attributes checked: NewThumbnailer's counterpart to the New
		// subtest above.
		t.Parallel()

		requireTools(t)
		ffmpeg, err := exec.LookPath("ffmpeg")
		if err != nil {
			t.Fatalf("requireTools just confirmed ffmpeg is on PATH: %v", err)
		}
		wrapper := wrapAlwaysRejectingOneFlag(t, ffmpeg)

		thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{Binary: wrapper, Logger: discardLogger()})
		if thumbnailer != nil {
			t.Error("NewThumbnailer() returned a Thumbnailer alongside the error")
		}
		if !errors.Is(err, media.ErrExtractArgvRejected) {
			t.Errorf("NewThumbnailer() = %v, want it to unwrap to ErrExtractArgvRejected", err)
		}
		if !strings.Contains(err.Error(), "this-flag-does-not-exist-9c1f") {
			t.Errorf("NewThumbnailer() = %v, want the message to name the flag a real ffmpeg "+
				"rejected", err)
		}
	})
}

// nobody is the identity scenario 23 drops its children to: 65534 is the
// overflow uid and gid every linux distribution reserves for "no one", so it
// owns nothing a root-created fixture could be readable to by accident, and
// its ids can never be mistaken for root's 0 in the identity record.
var nobody = media.Identity{UID: 65534, GID: 65534}

// nobodyIdentityLine is the line wrapRecordingIdentity's wrapper must log for
// a child running as nobody with no supplementary groups: `id -u`, `id -g`
// and `id -G`, where the last prints only the effective gid once setgroups
// has emptied the list.
const nobodyIdentityLine = "65534 65534 65534"

// requireRootOnLinux skips the calling test unless it runs as root on linux.
// Root, because only root can hand a child another uid. Linux, for two
// reasons: a child's /dev/fd/3 there re-opens the inode under the child's own
// uid, which is why Probe refuses a file that identity cannot read from its
// mode before forking (#780), and a child under another uid can reach a script
// under t.TempDir — scenario 23's identity-recording wrapper, or
// readable_test.go's and descriptorconfirm_test.go's fakes — because linux's os.TempDir is the
// world-traversable /tmp, while a darwin root's is a per-user directory only
// root may enter. All three files share it (#966).
func requireRootOnLinux(t *testing.T) {
	t.Helper()

	if runtime.GOOS != "linux" {
		t.Skipf("skipping: a child under another uid is only staged on linux, this is %s", runtime.GOOS)
	}
	if os.Geteuid() != 0 {
		t.Skip("skipping: only root can start a child under another uid")
	}
}

// wrapRecordingIdentity writes a /bin/sh wrapper around realBinary that
// appends one line, `$(id -u) $(id -g) $(id -G)`, to logPath beside itself
// and then execs realBinary with its own arguments unchanged, so every child
// a Prober starts through it leaves a record of the identity the kernel ran
// it as. Modelled on wrapAlwaysRejectingOneFlag, but the real binary's
// behaviour is untouched: the self-checks and Probe see a real ffprobe.
//
// The wrapper's directory is opened to every uid and made writable, since
// the wrapper runs as the child identity and creates the log itself. id is
// resolved here and written into the script by absolute path, because the
// child starts with an empty environment and so no PATH.
func wrapRecordingIdentity(t *testing.T, realBinary string) (wrapperPath, logPath string) {
	t.Helper()

	id, err := exec.LookPath("id")
	if err != nil {
		t.Fatalf("no id binary to record the child's identity with, and skipping would hide the one check that fails when the child keeps root: %v", err)
	}

	dir := t.TempDir()
	openToTheChild(t, dir)
	// Writable as well as traversable: the wrapper, running as the child,
	// creates and appends to its identity log here.
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatalf("chmod 0777 on the wrapper's directory: %v", err)
	}

	wrapperPath = filepath.Join(dir, filepath.Base(realBinary))
	logPath = filepath.Join(dir, "identity.log")
	// %[1]s is id three times over; every path is single-quoted for sh, which
	// assumes none of them contains a ' of its own.
	script := fmt.Sprintf("#!/bin/sh\necho \"$('%[1]s' -u) $('%[1]s' -g) $('%[1]s' -G)\" >> '%[2]s'\nexec '%[3]s' \"$@\"\n",
		id, logPath, realBinary)
	fakeexec.WriteScript(t, wrapperPath, []byte(script))
	return wrapperPath, logPath
}

// identityLines returns the lines wrapRecordingIdentity's wrapper has logged
// so far, none when it has not yet created the log.
func identityLines(t *testing.T, logPath string) []string {
	t.Helper()

	data, err := os.ReadFile(logPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("reading the identity log: %v", err)
	}
	trimmed := strings.TrimRight(string(data), "\n")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "\n")
}

// TestIntegrationProbeRunsAsTheChildIdentity covers scenario 23 in the file
// header: the kernel's side of #717's privilege drop.
func TestIntegrationProbeRunsAsTheChildIdentity(t *testing.T) {
	t.Parallel()

	requireRootOnLinux(t)
	requireTools(t)

	// Built once and shared: New under nobody is itself the first assertion,
	// since its descriptor self-check is a child under nobody re-opening a
	// root-owned throwaway file.
	prober, err := media.New(media.Options{Logger: discardLogger(), RunAs: &nobody})
	if err != nil {
		t.Fatalf("New(RunAs: nobody) = %v, want a Prober — the descriptor self-check's throwaway "+
			"file must be readable to the child identity, or every drop refuses construction", err)
	}

	// The world-readable case lives in "the probe's child reports the identity
	// it runs as" below, which proves strictly more of it (#966).
	t.Run("a file only root may read is refused as not readable by the child", func(t *testing.T) {
		// Attributes checked: Probe's error, unwrapping to
		// ErrNotReadableByChild and fs.ErrPermission, and not to
		// ErrProbeDescriptorUnusable.
		//
		// The child would hold the server's descriptor, but /dev/fd/3
		// re-opens the inode as nobody, so a file only root may read is
		// unreadable to it. Since #780 Probe sees that from the inode's own
		// mode before forking, and reports it as a fact about the file rather
		// than as an unusable descriptor, which would stop the scan of the
		// whole root.
		t.Parallel()

		// mpeg4 rather than libx264: a native encoder every build has, and
		// playability is beside the point here.
		root, rel := encode(t, "Das Boot.mp4", append(append([]string{}, videoSource...), "-c:v", "mpeg4")...)
		if err := os.Chmod(filepath.Join(root, rel), 0o600); err != nil {
			t.Fatalf("chmod 0600 on the fixture: %v", err)
		}

		_, err := prober.Probe(t.Context(), root, rel)

		if !errors.Is(err, media.ErrNotReadableByChild) {
			t.Errorf("Probe() = %v, want it to unwrap to ErrNotReadableByChild: ffprobe under "+
				"nobody cannot read a file only root may read, and Probe must say so before "+
				"forking it (#780)", err)
		}
		if !errors.Is(err, fs.ErrPermission) {
			t.Errorf("Probe() = %v, want it to unwrap to fs.ErrPermission as well", err)
		}
		if errors.Is(err, media.ErrProbeDescriptorUnusable) {
			t.Errorf("Probe() = %v, want it not to unwrap to ErrProbeDescriptorUnusable — "+
				"internal/scanner aborts the whole root for that, over one file's mode (#780)", err)
		}
	})

	t.Run("the ffmpeg constructors pass their self-checks under the identity", func(t *testing.T) {
		// Attributes checked: NewThumbnailer's and NewSubtitleConverter's
		// errors, both nil — each stages a throwaway file a child under nobody
		// re-opens, exactly as New's descriptor check does.
		t.Parallel()

		if _, err := media.NewThumbnailer(media.ThumbnailOptions{Logger: discardLogger(), RunAs: &nobody}); err != nil {
			t.Errorf("NewThumbnailer(RunAs: nobody) = %v, want nil", err)
		}
		if _, err := media.NewSubtitleConverter(media.SubtitleConverterOptions{Logger: discardLogger(), RunAs: &nobody}); err != nil {
			t.Errorf("NewSubtitleConverter(RunAs: nobody) = %v, want nil", err)
		}
	})

	t.Run("the probe's child reports the identity it runs as", func(t *testing.T) {
		// Attributes checked: New's error (nil); the identity log's lines
		// after New (at least one, each exactly nobodyIdentityLine); Probe's
		// error on a root-owned 0644 fixture (nil); and the log's lines after
		// Probe (exactly one more, also nobodyIdentityLine). The one check in
		// scenario 23 that fails when the child keeps root (#786).
		t.Parallel()

		ffprobe, err := exec.LookPath("ffprobe")
		if err != nil {
			t.Fatalf("requireTools just confirmed ffprobe is on PATH: %v", err)
		}
		wrapper, identityLog := wrapRecordingIdentity(t, ffprobe)

		// No SkipArgvSelfCheck: construction's own children go through the
		// wrapper too, so they are recorded as well.
		recording, err := media.New(media.Options{Binary: wrapper, Logger: discardLogger(), RunAs: &nobody})
		if err != nil {
			t.Fatalf("New(Binary: identity-recording wrapper, RunAs: nobody) = %v, want a Prober", err)
		}

		afterNew := identityLines(t, identityLog)
		if len(afterNew) == 0 {
			t.Fatalf("the identity log is empty after New, want a line per self-check child: the " +
				"wrapper never ran, or could not write beside itself")
		}
		for i, line := range afterNew {
			if line != nobodyIdentityLine {
				t.Errorf("identity log line %d after New = %q, want %q (uid gid groups): a "+
					"self-check child that kept root would log 0", i+1, line, nobodyIdentityLine)
			}
		}

		root, rel := encode(t, "Das Boot.mp4", append(append([]string{}, videoSource...), "-c:v", "mpeg4")...)
		if err := os.Chmod(filepath.Join(root, rel), 0o644); err != nil {
			t.Fatalf("chmod 0644 on the fixture: %v", err)
		}

		if _, err := recording.Probe(t.Context(), root, rel); err != nil {
			t.Errorf("Probe() = %v, want nil: a world-readable file is readable to nobody", err)
		}

		afterProbe := identityLines(t, identityLog)
		if got := len(afterProbe) - len(afterNew); got != 1 {
			t.Fatalf("Probe added %d lines to the identity log, want exactly 1: one ffprobe "+
				"child per successful Probe", got)
		}
		if line := afterProbe[len(afterProbe)-1]; line != nobodyIdentityLine {
			t.Errorf("identity log line for Probe's child = %q, want %q (uid gid groups): a "+
				"child that kept root would log 0", line, nobodyIdentityLine)
		}
	})
}
