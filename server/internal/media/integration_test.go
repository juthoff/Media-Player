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
// the coverage.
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
	"image"
	_ "image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/media"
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

// ffmpegEncoders returns ffmpeg's encoder listing, read once per test binary.
// libx264 and libx265 are build-time options rather than guarantees, so a
// scenario that needs one has to ask first.
var ffmpegEncoders = sync.OnceValue(func() string {
	out, err := exec.Command("ffmpeg", "-hide_banner", "-encoders").Output()
	if err != nil {
		return ""
	}
	return string(out)
})

// hasEncoder reports whether this ffmpeg can encode with the named encoder. The
// listing pads each name with spaces, so matching on a padded name avoids
// libx264 answering for libx264rgb.
func hasEncoder(name string) bool {
	return strings.Contains(ffmpegEncoders(), " "+name+" ")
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

// requireEncoder skips the calling test unless this ffmpeg carries the encoder.
func requireEncoder(t *testing.T, name string) {
	t.Helper()

	if !hasEncoder(name) {
		t.Skipf("skipping: this ffmpeg was built without %s; probe_test.go covers the same case "+
			"against a canned document", name)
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

	root = t.TempDir()
	path := filepath.Join(root, name)
	argv := append([]string{"-nostdin", "-loglevel", "error", "-y"}, args...)
	argv = append(argv, path)

	cmd := exec.CommandContext(t.Context(), "ffmpeg", argv...)
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	if err := cmd.Run(); err != nil {
		t.Skipf("skipping: this ffmpeg could not produce %s (%v): %s", name, err, diagnostics.String())
	}

	stat, err := os.Stat(path)
	if err != nil || stat.Size() == 0 {
		t.Skipf("skipping: ffmpeg reported success but wrote no %s", name)
	}
	return root, name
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
		Container: ptr("mp4"), VideoCodec: ptr("h264"), AudioCodec: ptr("aac"),
		DurationSeconds: got.DurationSeconds, BitrateBps: got.BitrateBps,
		Width: ptr(320), Height: ptr(240),
		// Pinned by the argv above rather than left to the encoder's taste, which
		// is what makes it assertable here at all: h264AAC passes -pix_fmt
		// yuv420p, so a real ffprobe naming anything else means this package read
		// the field off the wrong stream or not at all.
		PixFmt:           ptr("yuv420p"),
		BitsPerRawSample: got.BitsPerRawSample,
		// h264AAC maps the video source first and the audio second, so a real
		// ffprobe numbers the picture track 0. Pinned rather than taken from
		// got, unlike the two fields above it: the encoder decides a depth and a
		// bitrate, while the stream order is this argv's own and a build that
		// reported anything else here would be describing a different track than
		// the geometry beside it came from.
		VideoStreamIndex: ptr(0),
		Faststart:        ptr(true), Playable: true,
	})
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
	if !equal(got.VideoCodec, ptr("hevc")) {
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
	if !equal(got.Container, ptr("m4v")) {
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
	// Width and Height are the coded frame size, and are what name a track once
	// two of them differ in shape.
	Width, Height int
	// Disposition carries the only flag these scenarios read.
	Disposition struct {
		// Default marks the track a player would pick.
		Default int `json:"default"`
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
	if !equal(info.Width, ptr(640)) || !equal(info.Height, ptr(160)) {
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
	var extractErr *media.ExtractError
	if !errors.As(err, &extractErr) {
		t.Fatalf("Extract() = %v, want a *media.ExtractError — ffmpeg decoded a frame of "+
			"8,912,896 pixels, so the bound the argv carries is not reaching the decoder and a "+
			"file whose header declares an enormous frame would allocate for it", err)
	}
	if frame != nil {
		t.Errorf("Extract() returned %d bytes alongside the error, want none", len(frame))
	}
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
	// allows. Keep this in step with probeArgs by hand: it is a control only
	// while it differs from the real argv by exactly the bounding flags, and
	// nothing checks that it still does.
	//
	// prober.Binary() rather than a second "ffprobe" lookup through PATH, so
	// "the identical binary" a few lines below is true by construction rather
	// than by two lookups happening to agree.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	controlArgv := []string{
		"-v", "error", "-print_format", "json", "-show_error", "-show_format", "-show_streams",
		"-protocol_whitelist", "file", "--", path,
	}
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
	var probeErr *media.ProbeError
	if !errors.As(err, &probeErr) {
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

	// The PATH check first: requireEncoder's ffmpegEncoders() swallows a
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
