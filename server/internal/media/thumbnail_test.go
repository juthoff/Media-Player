// Tests for internal/media.NewThumbnailer and Extract: the command line ffmpeg
// is given, the bytes it prints turned into a thumbnail, and every way the run
// itself can fail.
//
// ffmpeg is stood up as the same #!/bin/sh script that stands in for ffprobe —
// see media_test.go, which holds the harness and the helpers used below. That it
// is a real child process is the point rather than a convenience: a signal, a
// non-zero status, output past a cap and a run that outlives its deadline are
// facts about a process, and each of them means something different to a scan.
//
// Nothing here needs a real ffmpeg, and nothing here writes an image anywhere:
// Extract gives ffmpeg no output path and reads its standard output, so the
// fake's canned bytes are the whole fixture. `make test` therefore stays green on
// a machine with neither binary installed; integration_test.go is where a real
// ffmpeg is asked to produce a real frame, and it skips when there is none.
//
// Package media_test: NewThumbnailer, Thumbnailer, Extract, ThumbnailRecipe and
// the four extraction errors are the whole surface, and asserting from outside
// proves the scanner can use them the way it does.
//
// Scenarios:
//  11. ffmpeg is invoked the way the package documents — checks: the recorded
//     argv in full and in order, that -i names the fixed /dev/fd/3 descriptor
//     reference #95 put in place of the file's own path, that -ss precedes -i,
//     that -threads, -max_pixels, -protocol_whitelist and -format_whitelist
//     all precede it too — asserted by position rather than by index, so that
//     a repaired argv comparison still fails — that -max_alloc is present at
//     all, that it admits at least eight bytes for every pixel -max_pixels
//     does, that the offset is a tenth of the runtime, that -map carries
//     the absolute index the caller named rather than ffmpeg's own "0:V:0"
//     (scenario 24 below is the rest of that -map's story), and that ffmpeg
//     was started with no environment of its own — cmd.Env = []string{} is
//     what keeps MEDIAPLAYER_STREAMING_SIGNING_KEY out of a process parsing
//     bytes nobody here wrote (#197)
//  12. a frame comes back as the bytes ffmpeg printed — checks: the returned
//     image against the fake's canned JPEG, and that the caller's copy is not
//     the buffer the run filled
//  13. a clean exit that produced no frame is reported rather than cached —
//     checks: that the error unwraps to ErrNoFrame for no output at all, for
//     output shorter than the start-of-image marker, for output that begins
//     with something else, and for output whose marker is not at the front
//  14. an image past the cap is refused before it is looked at — checks: that
//     the error unwraps to ErrExtractTooLarge, and that the call returned at
//     all rather than deadlocking on a pipe nobody is draining
//  15. a file ffmpeg refuses becomes an ExtractError that names no path —
//     checks: ExtractError.ExitCode, the string Error() renders, that the error
//     names neither the directory nor the file, and that ffmpeg's own
//     diagnostics — which do name it — reached the log instead
//  16. an ffmpeg killed by a signal is not a verdict on the file — checks: that
//     the error unwraps to ErrExtractInterrupted and is not an *ExtractError
//  17. an extraction is bounded in time and follows its caller — checks: that a
//     fake outliving Options.Timeout unwraps to context.DeadlineExceeded, that
//     a context cancelled beforehand unwraps to context.Canceled, and that one
//     cancelled mid-run does too rather than to the deadline
//  18. a runtime that names no frame is refused before ffmpeg is started —
//     checks: the error for a zero and for a negative duration, and that the
//     fake recorded no argv for either
//  19. NewThumbnailer refuses what it cannot work without — checks: the error
//     message for a missing logger, that a binary which is not there unwraps to
//     ErrExtractUnavailable, that no Thumbnailer came back with either, and
//     Binary() for the one that is
//  20. Extract refuses a path it cannot vouch for — checks: the error for a
//     relative library root and for a stored path that climbs out of its root,
//     is absolute or is empty, and that ffmpeg was never started for any of
//     them
//  21. no error this package returns names the file — checks, for every failure
//     above at once: that neither the error's text nor the text of anything it
//     wraps contains the directory or the file name
//  22. a frame too large to build is refused before ffmpeg is forked, and an
//     unknown one is not — checks: DecodableGeometry's verdict at the budget
//     exactly and one pixel past it, for that pair transposed, for a near-budget
//     pair whose height divides the budget with a remainder, for UHD and for 8K,
//     for each way a dimension can be missing, for a zero and for a negative
//     pair, for the two pairs whose plausible width carries them past the width
//     clause and into the height clause — the only rows that reach the guard
//     against a divisor of zero or below — and for a pair whose product
//     overflows. Every one of those rows names no pixel format at all, which is
//     what a caller predating #205 hands it, and each has to answer exactly what
//     it answered before that issue
//  23. the same budget is narrowed by what a pixel actually costs — checks:
//     DecodableGeometry's verdict for the baseline eight-bit 4:2:0 frame at the
//     ceiling, for the ten-bit 4:4:4 frame of the same size #205 measured at
//     roughly 304 MB, for ten-bit 4:2:0 UHD, for both sides of the scaled 4:2:2
//     boundary together with the same pair carrying no format, for a format the
//     table does not list with and without a depth, for a depth carried only in
//     bits_per_raw_sample and for one the name and the container disagree
//     about, for a format cheaper than the baseline — which must not raise the
//     ceiling — and for the nil, zero and negative geometries reached with a
//     format costly enough to have narrowed one
//  24. the stream a caller names is the stream ffmpeg is asked to decode —
//     checks: the value following -map for the first stream in a file, for one
//     behind a single other stream, for one at the index where an absolute and
//     a video-relative specifier diverge, and for one in double figures; and
//     that exactly one -map is present
//  25. ffmpeg itself failing to start is not read as a verdict on the file —
//     checks: that the error names neither ErrExtractInterrupted nor an
//     *ExtractError, that it is not a context error, and that its text names
//     the running of ffmpeg — for a resolved binary path that stops existing
//     between NewThumbnailer and Extract, standing in for a stale path or a
//     package removed mid-scan, with no memory limit configured so the direct
//     exec is what fails rather than the trampoline memorylimit_test.go's own
//     scenario 6 already covers (#197)
//  26. the exit status outranks the output cap when a run trips both at once
//     — checks: that the error is an *ExtractError carrying the fake's exit
//     code, and that it unwraps to neither ErrExtractTooLarge nor ErrNoFrame
//     — mirroring probe_test.go's scenario 4 own precedence table for the
//     reason stated there: a refusal should say it was refused, not that its
//     output happened to be long (#197)
//  27. stderr on an extraction that still produced a frame is logged rather
//     than dropped — checks: that Extract still returns the frame with no
//     error, and that the diagnostic reached the log — every other scenario
//     with stderr set is also one where the run failed, so this is the one
//     proof that logging stderr does not depend on the exit status (#197)
//  28. ThumbnailRecipe moves when the parameters that decide a frame's pixels
//     do — checks: a fingerprint combining ThumbnailRecipe itself with every
//     frame-affecting flag thumbnailArgs renders (the scale, the quality, the
//     pixel format, the codec, the muxer and the seek offset) against one
//     literal, so that changing any of them without bumping the recipe — or
//     bumping the recipe without changing any of them — fails this test
//     rather than leaving a household's cache keyed as if nothing changed
//     (#197)
//  29. NewThumbnailer runs an argv self-check against the binary it just
//     resolved — checks: that a binary rejecting the self-check's synthetic
//     run fails NewThumbnailer with an error wrapping ErrExtractArgvRejected
//     and naming the binary's own diagnostic, that a binary accepting it
//     succeeds, and that the self-check's own recorded argv carries
//     thumbnailArgs' four resource bounds (#195) at their real values —
//     issue #208
//  30. a clean exit with no frame distinguishes a -max_alloc refusal from an
//     ordinary past-EOF seek — checks: that stderr shaped like the observed
//     refusal ("Error during demuxing: Cannot allocate memory") unwraps to
//     both ErrNoFrame and the new ErrExtractAllocCeiling, that the log
//     records the distinct allocation-ceiling line, and that an ordinary
//     no-frame case with unrelated or empty stderr still unwraps to
//     ErrNoFrame alone — proving the two are now told apart (#210)
//
// The numbering continues probe_test.go's and probe_unix_test.go's, because the
// package's scenarios are one list however many files they live in.
//
// Out of scope:
//   - Which stream ffmpeg really decodes. The fake here is a shell script that
//     decodes nothing and would accept any -map at all, so what can be asserted
//     is that the caller's index reaches the argv unaltered; that the frame
//     which comes back is made of that stream's pixels needs a real decoder,
//     and integration_test.go's scenario 12 is where it is asked (#207).
//   - Real ffmpeg, which integration_test.go covers when the binary is there.
//   - A named pipe or a directory standing where the walk saw a file, which
//     thumbnail_unix_test.go covers: staging one needs syscalls that do not
//     exist on every GOOS.
//   - What the frame looks like. This package chooses a scale and a quality and
//     hands them to an encoder; asserting on the pixels would be asserting on
//     ffmpeg's rate control.
package media_test

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// defaultRuntime is the runtime every scenario reports for its file unless it is
// about the runtime itself. A round number, so that the offset the package seeks
// to — a tenth of it — is a round number too and the argv assertion below reads
// as the arithmetic it is.
const defaultRuntime = 1500 * time.Second

// defaultOffset is what thumbnailOffset makes of defaultRuntime, in the fixed
// three-decimal form ffmpeg is given it in.
const defaultOffset = "150.000"

// defaultStreamIndex is the video stream every scenario names when it is not
// about which stream gets decoded.
//
// Zero, because the fixtures here are files with one picture track and ffprobe
// numbers the first stream in a file 0 — which is also what a caller holding
// Info.VideoStreamIndex for such a file would pass. The fake ffmpeg decodes
// nothing, so the value only ever reaches the recorded argv; scenarios that
// care what it does there use their own.
const defaultStreamIndex = 0

// mappedStreamIndex is the stream TestExtractArguments asks for, chosen so
// that the -map it pins cannot be satisfied by a hard-coded number.
//
// Two rather than zero, and not one either: "0:2" is a string no other
// argument in the argv contains, and it is the index a file whose default
// picture track sits behind an artwork track and a sound track really carries.
// Passing 0 here would leave "-map 0:0" indistinguishable from an
// implementation that ignored the parameter and printed the first stream.
const mappedStreamIndex = 2

// cannedJPEG is what the fake ffmpeg prints for a successful extraction: the
// start-of-image marker, a payload, and the end-of-image marker.
//
// Not a decodable JPEG, and it does not need to be. Extract never decodes what
// ffmpeg printed — it checks the marker and hands the bytes on — so a fixture
// with real entropy coding in it would test image/jpeg rather than this package.
var cannedJPEG = string([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10}) +
	"JFIF-------- a frame out of Der Schuh des Manitu --------" +
	string([]byte{0xFF, 0xD9})

// fakeExtract is a Thumbnailer wired to a shell script standing in for ffmpeg,
// together with the file that script records its argv into.
type fakeExtract struct {
	// thumbnailer is the Thumbnailer under test.
	thumbnailer *media.Thumbnailer
	// argvPath is where the fake writes one argument per line. It does not exist
	// until the fake has run, which is how a scenario proves it never did.
	argvPath string
	// envPath is where the fake writes its own environment. See
	// stageFakeBinary and fakeProbe.environment, which this mirrors.
	envPath string
}

// newFakeExtract stands ffmpeg up as a shell script and returns a Thumbnailer
// that runs it.
//
// Built through media.NewThumbnailerForTest rather than NewThumbnailer, for
// the reason newFake gives for its own probe-side counterpart: the fake's
// canned exit status and recorded argv exist to test Extract's own handling
// of a real process's failures, not to answer NewThumbnailer's argv
// self-check plausibly, and running that check here would both fail
// construction for every scenario that stages a non-zero exit on purpose and
// corrupt the recorded argv every scenario built on this helper asserts
// against. See NewThumbnailerForTest's own comment.
func newFakeExtract(t *testing.T, opts fakeOptions) *fakeExtract {
	t.Helper()

	binaryPath, argvPath, envPath, _ := stageFakeBinary(t, "ffmpeg", opts)

	logger := opts.logger
	if logger == nil {
		logger = discardLogger()
	}
	thumbnailer, err := media.NewThumbnailerForTest(media.ThumbnailOptions{
		Binary: binaryPath, Timeout: opts.timeout, Logger: logger,
	})
	if err != nil {
		t.Fatalf("NewThumbnailerForTest() with the fake ffmpeg = %v, want nil", err)
	}
	return &fakeExtract{thumbnailer: thumbnailer, argvPath: argvPath, envPath: envPath}
}

// arguments returns the argv the fake recorded, and nil when the fake never ran.
func (f *fakeExtract) arguments(t *testing.T) []string {
	t.Helper()

	return recordedArguments(t, f.argvPath)
}

// environment returns what the fake's own "env" printed, once the shell's own
// variables are filtered out. See fakeProbe.environment and filterShellEnv,
// which this is Extract's counterpart of.
func (f *fakeExtract) environment(t *testing.T) []string {
	t.Helper()

	return filterShellEnv(readEnvFile(t, f.envPath))
}

// TestExtractArguments covers how ffmpeg is invoked. See scenario 11 in the file
// header.
func TestExtractArguments(t *testing.T) {
	// Attributes checked: the recorded argv in full and in order, the position of
	// -ss and of the four bounding flags relative to -i, the seek offset against a
	// tenth of the runtime, the presence of -max_alloc, its value against
	// -max_pixels times the bytes a packed pixel costs, and that ffmpeg was
	// started with no environment of its own.
	t.Parallel()

	fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
	root, rel := mediaFile(t, "Der Schuh des Manitu.mp4", notMP4)
	if _, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, mappedStreamIndex); err != nil {
		t.Fatalf("Extract() = %v, want an extraction that ran to completion", err)
	}

	// The security property #197 exists to pin: cmd.Env = []string{} is what
	// keeps MEDIAPLAYER_STREAMING_SIGNING_KEY, and everything else in this
	// process's own environment, out of a child that parses bytes nobody here
	// wrote. Checked against the fake's own "env" rather than against argv,
	// because an empty environment is a fact about the process ffmpeg started
	// as, not about any flag on its command line.
	if got := fake.environment(t); len(got) != 0 {
		t.Errorf("ffmpeg ran with a non-empty environment %v, want none — anything here would "+
			"be handed to a process parsing untrusted bytes, the stream-signing key included", got)
	}

	// PINNED DELIBERATELY, and for two separate reasons that are worth telling
	// apart.
	//
	// Some of these flags decide what a frame looks like — the scale, the
	// quality, the pixel format, the codec, the stream -map selects, and the
	// offset the -ss arithmetic produces. A cached image's identifier is derived
	// from ThumbnailRecipe, so changing one of those without bumping the recipe
	// leaves every household serving frames made by the old one, for ever, with
	// nothing to tell the two apart. Those changes bump it in the same commit —
	// -map is the flag this package has already gotten that judgment wrong for
	// once: #207 replaced ffmpeg's own first-video-track rule with the exact
	// stream the probe selected, and that needed a bump (jpeg-v1 to jpeg-v2)
	// because two files that both decoded cleanly under the old rule and the new
	// one could still end up with different pixels, if the two rules picked
	// different streams for them. See TestExtractStreamSelector and
	// ThumbnailRecipe's own comment for the rest of that story.
	//
	// The rest decide only which files yield a frame at all, and never which
	// pixels one is made of once it is produced — the two whitelists (mov's
	// -format_whitelist is the worked example: it was part of jpeg-v1 as first
	// written and still is, because refusing a container earlier changes nothing
	// about the frame a file that clears it produces) and the four resource
	// bounds. They leave every frame that is still produced byte-identical, so
	// they do not bump the recipe; they are pinned here because the argv is an
	// interface and a silent reordering is a real defect. -ss drifting after -i
	// is the live example, and -threads or -max_pixels drifting after it would
	// bind the encoder instead of the decoder and quietly do nothing at all.
	want := []string{
		// Not merely quiet: ffmpeg prints a build banner to stderr at the default
		// level, and any stderr at all is logged as a warning — one per file.
		"-hide_banner",
		"-v", "error",
		"-nostdin",
		// The scale filter would otherwise take one thread per core, which leaves
		// one extraction at a time meaning one process rather than one core.
		"-filter_threads", "1",
		// ffmpeg picks a demuxer by content, so a file whose bytes are a playlist
		// would otherwise make the Pi fetch an attacker-chosen host on every scan.
		"-protocol_whitelist", "file",
		"-format_whitelist", "mov,mp4,m4a,3gp,3g2,mj2",
		// The first two are codec options, so before -i they bind the decoder and
		// after it they bind the MJPEG encoder — accepted without complaint, and
		// bounding nothing that matters. Verified against ffmpeg rather than
		// assumed: an over-budget file is refused with -max_pixels before -i and
		// thumbnailed cleanly with it after.
		//
		// -max_alloc is an fftools global and binds from either side of -i, so the
		// index it sits at here is pinned for readability rather than for meaning:
		// this list is the argv as written, and omitting one flag from it would
		// read as an oversight rather than as a statement. The loop below is where
		// position is asserted because position matters, and -max_alloc is
		// deliberately absent from it — so moving this line to the far side of -i
		// turns this comparison red over a change that is in fact harmless. Re-pin
		// it there and carry on; the relation asserted below is what has to hold.
		"-threads", "1",
		"-max_pixels", "8847360",
		"-max_alloc", "100663296",
		// Before -i, which is the difference between one seek and reading a
		// gigabyte across SMB to throw it away. Asserted again below, by position,
		// so that a reordering shows up as the thing it is rather than as a diff.
		"-ss", defaultOffset,
		// Not the file's own path any more (#95). The input operand is the
		// fixed reference to the descriptor Extract already opened and
		// verified — cmd.ExtraFiles places it at file descriptor 3 in the
		// child, and /dev/fd/3 is the name the kernel resolves straight back to
		// that open file description — so a rename at the file's own name after
		// the open cannot change which bytes ffmpeg decodes, and nothing a
		// library's layout can influence reaches this argument. Literal rather
		// than the unexported probeDescriptorPath, on the convention the
		// pixel/alloc pair above follows: this file is package media_test and
		// cannot reach an unexported constant, and pinning the string is the
		// point in any case.
		"-i", "/dev/fd/3",
		// The caller's own stream, as an absolute ffprobe index rather than as
		// ffmpeg's "0:V:0" — the first video stream in file order that is not an
		// attached picture, chosen by a rule this package never sees the result
		// of. The number is what the probe already selected, so the stream
		// DecodableGeometry answered for and the stream this decodes are the same
		// one by construction (#207). "0:2" and not "0:v:2": the latter would
		// mean the third *video* track, a different stream whenever an audio
		// track or an artwork track sits among the first three.
		"-map", "0:" + strconv.Itoa(mappedStreamIndex),
		"-frames:v", "1",
		"-vf", "scale=640:-2",
		// There is no filename for ffmpeg to infer the muxer from, because the
		// output is standard output — which is what keeps it from writing anywhere
		// on this machine's disk.
		"-f", "image2",
		"-c:v", "mjpeg",
		// A file tagged full-range would otherwise fail an extraction that has
		// nothing to do with its range.
		"-pix_fmt", "yuvj420p",
		"-q:v", "5",
		"-",
	}
	got := fake.arguments(t)
	if len(got) != len(want) {
		t.Fatalf("ffmpeg ran with %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("argv[%d] = %q, want %q", i, got[i], want[i])
		}
	}

	seek, input := slices.Index(got, "-ss"), slices.Index(got, "-i")
	if seek < 0 || input < 0 || seek > input {
		t.Errorf("-ss is at %d and -i at %d, want the seek first — after the input it is an "+
			"output option, and ffmpeg decodes the whole file up to the offset and discards it",
			seek, input)
	}

	// These four are positional for the same reason -ss is and with a quieter
	// failure: moved past -i they bind the output side instead — the MJPEG encoder
	// for the codec options, the image2 muxer for the whitelists — and ffmpeg
	// takes them there without a word. Exit zero, a thumbnail on standard output,
	// and nothing at all bounding the decode or the demuxer.
	//
	// The exact comparison above would catch that too, so what this loop is really
	// for is the way that comparison gets repaired. A reordering fails it as a
	// diff between two long lists with no argument attached, and the quickest fix
	// is to copy got over want — which is silent and wrong. This is the assertion
	// left standing afterwards, and it fails with the reason rather than with the
	// diff.
	//
	// -max_alloc is deliberately not in here. It is an fftools global and binds
	// from either side of -i, so pinning its position would state a fact that is
	// not true and invite the conclusion that the other four are alike. What it
	// needs instead is the relation asserted below.
	for _, bound := range []struct {
		// flag is the argument whose position is being asserted.
		flag string
		// consequence is what silently stops happening when it drifts past the
		// input. It differs per flag, and saying which is the whole value of
		// this loop over the comparison above.
		consequence string
	}{
		{
			flag:        "-threads",
			consequence: "the decode takes one thread per core on a machine that may be range-serving a film at the time",
		},
		{
			flag:        "-max_pixels",
			consequence: "the decoder builds a frame of whatever size the file's header asks for",
		},
		{
			flag:        "-protocol_whitelist",
			consequence: "the input is opened through every protocol libavformat has, http:// among them",
		},
		{
			flag: "-format_whitelist",
			consequence: "the input is demuxed by anything at all, so a file the " +
				"household wrote can be a playlist naming further paths of its own",
		},
	} {
		switch at := slices.Index(got, bound.flag); {
		case at < 0:
			t.Errorf("%s is missing from the argv, so %s", bound.flag, bound.consequence)
		case at > input:
			t.Errorf("%s is at %d and -i at %d, want it before the input — past it the flag "+
				"binds the output side and %s", bound.flag, at, input, bound.consequence)
		}
	}

	// The only assertion anywhere that ties the two bounds together. Each is
	// pinned above as a literal, so either can be moved on its own and stay green
	// — which is exactly what shipped: at 64 MiB -max_alloc sat below the block a
	// 4096x2160 packed frame needs, and the symptom was neither a crash nor an
	// error. ffmpeg reported "Cannot allocate memory" as a demuxing failure,
	// exited zero and wrote no frame, so the file went without a picture and the
	// run had nothing to say about it. This keeps the two numbers from drifting
	// back into that.
	//
	// A floor and not a guarantee, on the distinction maxDecodeAlloc's own comment
	// draws: this is the widest frame a real file carries inside the pixel budget,
	// not the widest that budget admits arithmetically. -max_pixels bounds a
	// product, so a degenerate 8847360x1 pads out past any ceiling in this range
	// and still lands in #210. What is asserted here is that an ordinary 4K frame
	// in the deepest format the format whitelist can deliver is not refused by the
	// bound sitting next to the one that just admitted it.
	pixels, alloc := decodeBound(t, got, "-max_pixels"), decodeBound(t, got, "-max_alloc")
	// Divided rather than multiplied to hold the same shape as the bound in
	// DecodableGeometry; for positive integers the two admit the same pairs.
	if alloc/bytesPerPackedPixel < pixels {
		t.Errorf("-max_alloc is %d and -max_pixels is %d, want a ceiling of at least %d — a 4K "+
			"frame at %d bytes per pixel is one block that large, and a ceiling under it refuses "+
			"a frame the bound beside it just admitted: ffmpeg calls that a demuxing failure, "+
			"exits zero and writes nothing, so the title loses its picture and no error is raised",
			alloc, pixels, pixels*bytesPerPackedPixel, bytesPerPackedPixel)
	}
}

// TestExtractStreamSelector covers the one argument that decides which stream is
// decoded. See scenario 24 in the file header.
func TestExtractStreamSelector(t *testing.T) {
	t.Parallel()

	// The parameter #207 added, tested for the property the whole fix rests on:
	// the number a caller passes is the number ffmpeg is asked to map, verbatim
	// and in the absolute form. Nothing else in this package can be wrong in a
	// way that produces a thumbnail of a stream the index never described.
	//
	// A table rather than one row because two distinct mistakes are possible and
	// a single index cannot separate them. An implementation that ignored the
	// parameter passes at whichever index it happened to hard-code, and one that
	// rendered a type-relative specifier — "0:v:2", the third *video* track —
	// passes at 0, where the two spellings coincide.
	tests := []struct {
		name        string
		streamIndex int
		want        string
	}{
		{
			name:        "the first stream in the file, where every ordinary single-track file sits",
			streamIndex: 0,
			want:        "0:0",
		},
		{
			// The row that catches a hard-coded selector. A file whose picture
			// track is second — artwork or a sound track ahead of it — is
			// ordinary, and 0:1 is what its row carries.
			name:        "a picture track behind one other stream",
			streamIndex: 1,
			want:        "0:1",
		},
		{
			// And the row that catches "0:v:N". At index 2 the absolute and the
			// video-relative spellings name different streams for any file
			// carrying a sound track, which every file in this library does.
			name:        "a default picture track behind an artwork track and a sound track",
			streamIndex: 2,
			want:        "0:2",
		},
		{
			// Two digits, because the index is rendered rather than indexed into
			// a table: a UHD rip with a dozen dubs and subtitle tracks really
			// does carry a second picture track this far along.
			name:        "a track in double figures, which a disc rip with many dubs reaches",
			streamIndex: 12,
			want:        "0:12",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the argument following -map in the recorded
			// argv, and that -map appears exactly once — a second one would make
			// ffmpeg write two streams and the first assertion would still pass.
			t.Parallel()

			fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
			root, rel := mediaFile(t, "Manitu.mp4", notMP4)
			if _, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, tc.streamIndex); err != nil {
				t.Fatalf("Extract() = %v, want an extraction that ran to completion", err)
			}

			got := fake.arguments(t)
			at := slices.Index(got, "-map")
			if at < 0 || at == len(got)-1 {
				t.Fatalf("ffmpeg ran with %v, want a -map carrying a value — without one it "+
					"decodes every stream in the file and the budget bounds none of them", got)
			}
			if got[at+1] != tc.want {
				t.Errorf("-map is %q, want %q — the caller named stream %d, which is the stream "+
					"the probe selected and DecodableGeometry was answered for; anything else is a "+
					"second, weaker selection made where nothing bounds it (#207)",
					got[at+1], tc.want, tc.streamIndex)
			}
			// A second -map would add an output stream rather than replace the
			// first, so the assertion above would hold while ffmpeg decoded both
			// tracks — including the oversized one the gate refused.
			if again := slices.Index(got[at+1:], "-map"); again >= 0 {
				t.Errorf("ffmpeg ran with more than one -map (%v), want exactly one: a second "+
					"selector adds a stream rather than replacing one", got)
			}
		})
	}
}

// bytesPerPackedPixel is the widest pixel format the extraction's own
// -format_whitelist can put in front of the decoder, in bytes per pixel.
//
// Eight: rgba64 and ayuv64 both cost that, an uncompressed track inside a .mov
// can carry either, and a packed format's planes are one allocation rather than
// three — so a frame at the pixel budget is 8,847,360 x 8 = 70,778,880 bytes in
// a single block, which is the number -max_alloc has to clear.
const bytesPerPackedPixel = 8

// decodeBound returns the integer operand of one resource-bounding flag in a
// recorded argv, failing the test when the flag is absent or carries something
// that is not a number.
//
// The absence check is the point rather than a courtesy. -max_alloc is pinned by
// the exact-argv comparison and by nothing else — it is not in the positional
// loop and cannot be — so a repair of that comparison which dropped the flag
// altogether would leave nothing anywhere to notice.
func decodeBound(t *testing.T, argv []string, flag string) int {
	t.Helper()

	at := slices.Index(argv, flag)
	if at < 0 {
		t.Fatalf("%s is missing from %v, so that bound is whatever ffmpeg defaults to rather "+
			"than what this package chose", flag, argv)
	}
	if at == len(argv)-1 {
		t.Fatalf("%s is the last argument in %v, so it carries no value at all", flag, argv)
	}
	value, err := strconv.Atoi(argv[at+1])
	if err != nil {
		t.Fatalf("%s is %q, want an integer: ffmpeg parses it as one and refuses the whole "+
			"command line otherwise (%v)", flag, argv[at+1], err)
	}
	return value
}

// TestExtractFrame covers a successful extraction. See scenario 12 in the file
// header.
func TestExtractFrame(t *testing.T) {
	// Attributes checked: the returned bytes against the fake's canned JPEG, and
	// that a second extraction is not handed the same backing array.
	t.Parallel()

	fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
	root, rel := mediaFile(t, "Der Schuh des Manitu.mp4", notMP4)

	image, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, defaultStreamIndex)
	if err != nil {
		t.Fatalf("Extract() = %v, want an extraction that ran to completion", err)
	}
	if string(image) != cannedJPEG {
		t.Errorf("Extract() returned %d bytes, want the %d ffmpeg printed — the caller writes "+
			"these to the cache verbatim", len(image), len(cannedJPEG))
	}

	// The returned slice is documented as a copy. A caller keeping one image while
	// extracting the next is the ordinary case in a scan, so an alias into a
	// shared buffer would be a thumbnail that quietly became another film's.
	second, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, defaultStreamIndex)
	if err != nil {
		t.Fatalf("the second Extract() = %v, want nil", err)
	}
	if len(image) > 0 && len(second) > 0 && &image[0] == &second[0] {
		t.Error("two extractions returned the same backing array; the second one would have " +
			"overwritten the first caller's image")
	}
}

// TestExtractNoFrame covers a clean exit that produced nothing usable. See
// scenario 13 in the file header.
func TestExtractNoFrame(t *testing.T) {
	t.Parallel()

	// The case that matters is a container overstating its duration: the seek
	// lands past the end of the stream, ffmpeg exits 0 and writes nothing. Without
	// this check the caller caches a zero-byte file — and because the identifier is
	// derived and stable, nothing ever regenerates it.
	tests := []struct {
		name   string
		stdout string
	}{
		{
			name:   "nothing at all, which is a seek past the end of a shorter-than-advertised file",
			stdout: "",
		},
		{
			name:   "fewer bytes than the start-of-image marker itself",
			stdout: string([]byte{0xFF, 0xD8}),
		},
		{
			name:   "output that is not an image, which is ffmpeg reporting on its standard output",
			stdout: "Output file #0 does not contain any stream\n",
		},
		{
			name:   "a marker that is there but not at the front, which is a prefixed image",
			stdout: "\n" + cannedJPEG,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that the error unwraps to ErrNoFrame, and that no
			// image came back with it.
			t.Parallel()

			fake := newFakeExtract(t, fakeOptions{stdout: tc.stdout})
			root, rel := mediaFile(t, "Manitu.mp4", notMP4)

			image, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, defaultStreamIndex)
			if !errors.Is(err, media.ErrNoFrame) {
				t.Fatalf("Extract() = %v, want it to unwrap to ErrNoFrame — a clean exit is not "+
					"proof of an image, and a cached one that is not a JPEG is never regenerated", err)
			}
			if image != nil {
				t.Errorf("Extract() returned %d bytes alongside the error, want none", len(image))
			}
		})
	}
}

// TestExtractTooLarge covers output past the cap. See scenario 14 in the file
// header.
func TestExtractTooLarge(t *testing.T) {
	// Attributes checked: that the error unwraps to ErrExtractTooLarge, and
	// implicitly that the call returned at all — a capped writer that failed its
	// Write would stop the copy goroutine and leave the child blocked on a full
	// pipe until WaitDelay expired.
	t.Parallel()

	// Three mebibytes against a two-mebibyte cap. A scaled-down single frame is
	// tens of kilobytes, so anything near this is a file answering with something
	// other than the thumbnail that was asked for.
	fake := newFakeExtract(t, fakeOptions{bulkKiB: 3 * 1024})
	root, rel := mediaFile(t, "Manitu.mp4", notMP4)

	if _, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, defaultStreamIndex); !errors.Is(err, media.ErrExtractTooLarge) {
		t.Errorf("Extract() = %v, want it to unwrap to ErrExtractTooLarge", err)
	}
}

// TestExtractRejectedFile covers a file ffmpeg will not decode. See scenario 15
// in the file header.
func TestExtractRejectedFile(t *testing.T) {
	// Attributes checked: ExtractError.ExitCode, the string Error() renders, that
	// the error names neither the directory nor the file, and that ffmpeg's own
	// diagnostics reached the log.
	t.Parallel()

	logger, logged := recordingLogger()
	root, rel := mediaFile(t, "Manitu.mp4", []byte("this is not a video\n"))
	// Real ffmpeg glues the input path into every one of its stderr lines, and has
	// no -show_error to name a fault without naming the file. Staging that here is
	// the whole point: this is the string that must not come back out.
	fake := newFakeExtract(t, fakeOptions{
		stderr: filepath.Join(root, rel) + ": Invalid data found when processing input\n",
		exit:   4,
		logger: logger,
	})

	_, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, defaultStreamIndex)

	var extractErr *media.ExtractError
	if !errors.As(err, &extractErr) {
		t.Fatalf("Extract() = %v, want a *media.ExtractError", err)
	}
	if extractErr.ExitCode != 4 {
		t.Errorf("ExtractError.ExitCode = %d, want 4", extractErr.ExitCode)
	}
	if want := "ffmpeg exited with status 4"; err.Error() != want {
		t.Errorf("Extract() error = %q, want %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), "Manitu") {
		t.Errorf("Extract() error = %q, want it to disclose neither the directory %q nor the "+
			"file name", err.Error(), root)
	}
	if got := logged(); !strings.Contains(got, "Invalid data found") {
		t.Errorf("the log recorded %q, want ffmpeg's diagnostics: this package is where they "+
			"stop, which is why they have to be logged here", got)
	}
}

// TestExtractInterrupted covers an ffmpeg the machine killed. See scenario 16 in
// the file header.
func TestExtractInterrupted(t *testing.T) {
	// Attributes checked: that the error unwraps to ErrExtractInterrupted and is
	// not an *ExtractError.
	t.Parallel()

	// The OOM killer on a Pi is the real case, and it matters more here than for a
	// probe: decoding and scaling a frame costs an order more memory than reading
	// a header. It says nothing about the file, so it must not become a verdict.
	fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG, killWithSignal: true})
	root, rel := mediaFile(t, "Manitu.mp4", notMP4)

	_, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, defaultStreamIndex)
	if !errors.Is(err, media.ErrExtractInterrupted) {
		t.Errorf("Extract() = %v, want it to unwrap to ErrExtractInterrupted", err)
	}
	var extractErr *media.ExtractError
	if errors.As(err, &extractErr) {
		t.Errorf("Extract() = %v, want no ExtractError: a signal says nothing about the file", err)
	}
}

// TestExtractDeadline covers the bounds on one extraction. See scenario 17 in
// the file header.
func TestExtractDeadline(t *testing.T) {
	t.Parallel()

	t.Run("an extraction that outlives its timeout is abandoned", func(t *testing.T) {
		// Attributes checked: that the error unwraps to context.DeadlineExceeded,
		// which is what tells a caller its own cancellation apart from this one.
		t.Parallel()

		fake := newFakeExtract(t, fakeOptions{
			stdout:       cannedJPEG,
			sleepSeconds: 1,
			timeout:      50 * time.Millisecond,
		})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)

		_, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, defaultStreamIndex)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Extract() = %v, want it to unwrap to context.DeadlineExceeded — a wedged "+
				"mount must cost a scan a minute per file rather than the whole night", err)
		}
	})

	t.Run("a caller cancelled before the call never starts ffmpeg", func(t *testing.T) {
		// Attributes checked: that the error unwraps to context.Canceled rather
		// than to the deadline, so a shutdown is not reported as a slow mount.
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)

		_, err := fake.thumbnailer.Extract(ctx, root, rel, defaultRuntime, defaultStreamIndex)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Extract() = %v, want it to unwrap to context.Canceled", err)
		}
	})

	t.Run("a caller cancelled while ffmpeg runs kills it and reports cancellation", func(t *testing.T) {
		// Attributes checked: that the error unwraps to context.Canceled and NOT to
		// the deadline. The scenario above short-circuits inside exec.Start without
		// forking, so it never reaches the path that has to tell a shutdown from a
		// timeout — this one does.
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG, sleepSeconds: 1})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)

		go func() {
			time.Sleep(50 * time.Millisecond)
			cancel()
		}()

		_, err := fake.thumbnailer.Extract(ctx, root, rel, defaultRuntime, defaultStreamIndex)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Extract() = %v, want it to unwrap to context.Canceled", err)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Extract() = %v, want cancellation reported as cancellation, not as a "+
				"timeout: the scanner drops one and reports the other", err)
		}
	})
}

// TestExtractDuration covers a runtime that places no frame. See scenario 18 in
// the file header.
func TestExtractDuration(t *testing.T) {
	t.Parallel()

	// Refused rather than clamped to zero. The caller has a probed runtime or it
	// has nothing, and a missing one reaching here would cache frame zero — a
	// black lead-in or a distributor card on most titles — under an identifier
	// that says the thumbnail is done and never needs doing again.
	tests := []struct {
		name     string
		duration time.Duration
	}{
		{
			name:     "zero, which is a file whose container reported no runtime",
			duration: 0,
		},
		{
			name:     "negative, which no caller means but the signature allows",
			duration: -time.Minute,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that an error came back with no image, and that
			// the fake recorded no argv.
			t.Parallel()

			fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
			root, rel := mediaFile(t, "Manitu.mp4", notMP4)

			image, err := fake.thumbnailer.Extract(t.Context(), root, rel, tc.duration, defaultStreamIndex)
			if err == nil {
				t.Fatalf("Extract() with a duration of %s = nil, want an error", tc.duration)
			}
			if image != nil {
				t.Errorf("Extract() returned %d bytes alongside the error, want none", len(image))
			}
			if args := fake.arguments(t); args != nil {
				t.Errorf("ffmpeg ran with %v, want it never to have been started — there is no "+
					"offset to seek to", args)
			}
		})
	}
}

// TestNewThumbnailer covers how a Thumbnailer is built. See scenario 19 in the
// file header.
func TestNewThumbnailer(t *testing.T) {
	t.Parallel()

	t.Run("NewThumbnailer refuses to run without a logger", func(t *testing.T) {
		// Attributes checked: the returned error and its message, and that no
		// Thumbnailer came back with it.
		t.Parallel()

		thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{})
		if err == nil {
			t.Fatal("NewThumbnailer() = nil, want an error: ffmpeg's diagnostics stop in this " +
				"package, so one with no logger would swallow every one of them")
		}
		if thumbnailer != nil {
			t.Error("NewThumbnailer() returned a Thumbnailer alongside the error")
		}
		if !strings.Contains(err.Error(), "logger") {
			t.Errorf("NewThumbnailer() = %v, want the message to name the logger", err)
		}
	})

	t.Run("NewThumbnailer reports a deployment with no ffmpeg", func(t *testing.T) {
		t.Parallel()

		// Milder than a missing ffprobe, and told apart from it for that reason: a
		// server with no ffmpeg indexes its library normally and generates no
		// thumbnails, where a server with no ffprobe cannot index at all.
		dir := t.TempDir()
		notExecutable := filepath.Join(dir, "ffmpeg-without-an-execute-bit")
		writeFile(t, notExecutable, []byte("#!/bin/sh\nexit 0\n"))

		tests := []struct {
			name       string
			binary     string
			skipAsRoot bool
		}{
			{
				name:   "a name that is on no PATH, which is an add-on image built without ffmpeg",
				binary: "ffmpeg-that-is-not-installed-9c1f",
			},
			{
				name:   "an absolute path that does not exist, which is a mistyped configuration",
				binary: filepath.Join(dir, "nowhere", "ffmpeg"),
			},
			{
				name:       "a file that is there but carries no execute bit",
				binary:     notExecutable,
				skipAsRoot: true,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that the error unwraps to
				// ErrExtractUnavailable and not to ErrProbeUnavailable, and that no
				// Thumbnailer came back with it.
				t.Parallel()

				if tc.skipAsRoot && os.Geteuid() == 0 {
					t.Skip("skipping: running as root, which may execute a file with no execute bit")
				}

				thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{
					Binary: tc.binary, Logger: discardLogger(),
				})
				if !errors.Is(err, media.ErrExtractUnavailable) {
					t.Errorf("NewThumbnailer() = %v, want it to unwrap to ErrExtractUnavailable: "+
						"cmd/mediaserver warns on this and starts anyway, and it can only tell "+
						"it from a missing ffprobe on the sentinel", err)
				}
				if errors.Is(err, media.ErrProbeUnavailable) {
					t.Errorf("NewThumbnailer() = %v, want the two missing binaries to stay "+
						"separate values: one costs pictures, the other costs the whole index", err)
				}
				if thumbnailer != nil {
					t.Error("NewThumbnailer() returned a Thumbnailer alongside the error")
				}
			})
		}
	})

	t.Run("the binary an extraction will run is resolved once", func(t *testing.T) {
		// Attributes checked: Binary() for an explicit absolute path, and that a
		// bare name found on PATH is reported as an absolute path.
		t.Parallel()

		// Resolved in the constructor so that a startup log line can record which
		// ffmpeg a whole scan used, and so that a mid-scan change to PATH cannot
		// alter what that scan means.
		//
		// media.NewThumbnailerForTest, not NewThumbnailer: "sh" a few lines below
		// understands none of the flags NewThumbnailer's own argv self-check
		// would run against it, and this subtest is about Binary()'s own
		// resolution rather than the self-check.
		binaryPath, _, _, _ := stageFakeBinary(t, "ffmpeg", fakeOptions{stdout: cannedJPEG})
		thumbnailer, err := media.NewThumbnailerForTest(media.ThumbnailOptions{
			Binary: binaryPath, Logger: discardLogger(),
		})
		if err != nil {
			t.Fatalf("NewThumbnailerForTest() with an explicit path = %v, want nil", err)
		}
		if got := thumbnailer.Binary(); got != binaryPath {
			t.Errorf("Binary() = %q, want the path it was configured with, %q", got, binaryPath)
		}

		// A bare name is what the add-on image actually configures. Any executable
		// on PATH proves the resolution; sh is the one this suite already needs.
		onPath, err := media.NewThumbnailerForTest(media.ThumbnailOptions{Binary: "sh", Logger: discardLogger()})
		if err != nil {
			t.Skipf("skipping: no sh on PATH to stand in for a bare binary name (%v)", err)
		}
		if got := onPath.Binary(); !filepath.IsAbs(got) {
			t.Errorf("Binary() = %q, want an absolute path: a relative one would depend on "+
				"whatever directory the scan happened to run in", got)
		}
	})
}

// TestExtractPath covers the paths Extract refuses. See scenario 20 in the file
// header.
func TestExtractPath(t *testing.T) {
	t.Parallel()

	t.Run("a relative library root is refused before ffmpeg is run", func(t *testing.T) {
		// Attributes checked: the error, and that the fake recorded no argv. The
		// absolute-root requirement is what makes the argv safe without a --
		// terminator, so it has to be enforced before the exec rather than after.
		t.Parallel()

		fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
		_, err := fake.thumbnailer.Extract(t.Context(),
			filepath.Join("library", "Filme"), "Manitu.mp4", defaultRuntime, defaultStreamIndex)
		if err == nil {
			t.Fatal("Extract() = nil, want an error for a relative library root")
		}
		if args := fake.arguments(t); args != nil {
			t.Errorf("ffmpeg ran with %v, want it never to have been started", args)
		}
	})

	t.Run("a stored path that leaves its root is refused before ffmpeg is run", func(t *testing.T) {
		t.Parallel()

		// The scanner's walk cannot produce any of these, but the value has been
		// through a database since then. A corrupt row has to become a refusal
		// rather than a syscall — and above all must never reach a child process as
		// the name of a file outside the library.
		root := t.TempDir()

		tests := []struct {
			name    string
			relPath string
		}{
			{
				name:    "a path climbing out of the root",
				relPath: "../Manitu.mp4",
			},
			{
				name:    "a path that is absolute rather than relative",
				relPath: filepath.Join(root, "Manitu.mp4"),
			},
			{
				name:    "no path at all, which names the root itself",
				relPath: "",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the error, and that the fake recorded no argv.
				t.Parallel()

				fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
				_, err := fake.thumbnailer.Extract(t.Context(), root, tc.relPath, defaultRuntime, defaultStreamIndex)
				if err == nil {
					t.Fatal("Extract() = nil, want an error for a path outside the library root")
				}
				if args := fake.arguments(t); args != nil {
					t.Errorf("ffmpeg ran with %v, want it never to have been started — a name the "+
						"root does not contain must not reach a child process", args)
				}
			})
		}
	})

	t.Run("a stored path with a trailing separator or a non-escaping .. still names the file it points at", func(t *testing.T) {
		// Attributes checked: that the extraction runs to completion rather than
		// misreporting ErrNotRegularFile. Both shapes pass filepath.IsLocal
		// uncleaned and would otherwise reach os.Root as a multi-component path,
		// resolving the file as if it needed to contain something and failing
		// with the same ENOTDIR a real intermediate substitution produces
		// (issue #327) — a misattribution for a row nothing happened to.
		t.Parallel()

		root, _ := mediaFile(t, "Manitu.mp4", []byte(cannedJPEG))

		tests := []struct {
			name    string
			relPath string
		}{
			{name: "a trailing separator", relPath: "Manitu.mp4/"},
			{name: "an internal .. that never climbs out", relPath: "Manitu.mp4/../Manitu.mp4"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that ffmpeg ran, which means the name reached
				// openInRoot as the plain file it names rather than being refused.
				t.Parallel()

				fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
				_, err := fake.thumbnailer.Extract(t.Context(), root, tc.relPath, defaultRuntime, defaultStreamIndex)
				if err != nil {
					t.Fatalf("Extract() = %v, want an extraction that ran to completion — Clean "+
						"should have reduced this to the plain file name before it ever reached "+
						"os.Root", err)
				}
				if args := fake.arguments(t); args == nil {
					t.Error("ffmpeg never ran, want it started for a file the root does contain")
				}
			})
		}
	})

	t.Run("a file that is not there is reported without naming it", func(t *testing.T) {
		// Attributes checked: that the error unwraps to fs.ErrNotExist rather than
		// surfacing as an opaque exit status, and that its text contains neither
		// the directory nor the file name.
		t.Parallel()

		fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
		dir := t.TempDir()

		_, err := fake.thumbnailer.Extract(t.Context(), dir, "gone/Manitu.mp4", defaultRuntime, defaultStreamIndex)
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Extract() = %v, want it to unwrap to fs.ErrNotExist", err)
		}
		if strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "Manitu") {
			t.Errorf("Extract() error = %q, want it to disclose neither the directory %q nor "+
				"the file name — an *fs.PathError would render both", err.Error(), dir)
		}
	})
}

// TestExtractErrorsNameNoFile covers the package's hard rule against every
// failure at once. See scenario 21 in the file header.
func TestExtractErrorsNameNoFile(t *testing.T) {
	t.Parallel()

	// The rule is stated once in the package documentation and is easy to break in
	// one branch while every other scenario stays green — so it is asserted across
	// the whole failure surface here rather than case by case. The file is given a
	// name and a directory that nothing else could produce, so a substring match
	// cannot pass by accident.
	const name = "Geheimnisvolle-Zutat-7f3a.mp4"

	tests := []struct {
		name     string
		opts     fakeOptions
		duration time.Duration
	}{
		{
			name:     "ffmpeg refused the file",
			opts:     fakeOptions{exit: 1},
			duration: defaultRuntime,
		},
		{
			name:     "ffmpeg wrote no frame",
			opts:     fakeOptions{stdout: ""},
			duration: defaultRuntime,
		},
		{
			name:     "ffmpeg wrote more than the cap allows",
			opts:     fakeOptions{bulkKiB: 3 * 1024},
			duration: defaultRuntime,
		},
		{
			name:     "a signal killed ffmpeg",
			opts:     fakeOptions{stdout: cannedJPEG, killWithSignal: true},
			duration: defaultRuntime,
		},
		{
			name:     "the extraction outlived its timeout",
			opts:     fakeOptions{stdout: cannedJPEG, sleepSeconds: 1, timeout: 50 * time.Millisecond},
			duration: defaultRuntime,
		},
		{
			name:     "the file reported no runtime to place a frame in",
			opts:     fakeOptions{stdout: cannedJPEG},
			duration: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that an error came back, and that neither its own
			// text nor that of anything it wraps contains the directory or the file
			// name.
			t.Parallel()

			// ffmpeg's diagnostics carry the path, and this is what would leak them:
			// the stderr the fake prints is exactly what the real binary prints.
			root, rel := mediaFile(t, name, notMP4)
			opts := tc.opts
			opts.stderr = filepath.Join(root, rel) + ": Invalid data found when processing input\n"

			fake := newFakeExtract(t, opts)
			_, err := fake.thumbnailer.Extract(t.Context(), root, rel, tc.duration, defaultStreamIndex)
			if err == nil {
				t.Fatal("Extract() = nil, want an error for this scenario to be about anything")
			}

			// Every wrapped layer, because errors.Is and errors.As look through them
			// and so does a caller that formats with %v after unwrapping once.
			for wrapped := err; wrapped != nil; wrapped = errors.Unwrap(wrapped) {
				text := wrapped.Error()
				if strings.Contains(text, root) || strings.Contains(text, name) {
					t.Errorf("Extract() error layer %q names the directory %q or the file %q — "+
						"the scanner logs this beside a title and the contract serves what it "+
						"stores, and neither may disclose the mount", text, root, name)
				}
			}
		})
	}
}

// TestDecodableGeometry covers the frame sizes this package will ask a decoder
// to build. See scenarios 22 and 23 in the file header.
func TestDecodableGeometry(t *testing.T) {
	t.Parallel()

	// A memory budget rather than a taste in formats. The DCI 4K this admits
	// measures around 113 MB of resident size for an ordinary 8-bit 4:2:0 file,
	// and 8K is four times the pixels — on a Pi 4 with one gigabyte that may be
	// range-serving a film while the extraction runs. The geometry comes out of a
	// header, so a file of a few kilobytes can ask for all of it.
	//
	// The constant's own doc carries the rest, including why a pixel count is not
	// a byte budget and what a deeper format costs inside the same bound.
	//
	// The two rows at 4096x2160 and 4097x2160 are the pair that fails if the
	// constant moves: one is the budget exactly and the other is a single pixel
	// column past it. The rest say what shape the rule has.
	//
	// Every row down to the overflow pair names no pixel format, which is what
	// the whole of this package's history handed the predicate before #205 —
	// and each answers exactly what it answered then. That is not incidental
	// coverage: the budget in the code only ever shrinks, so a nil format is
	// the row that proves it never moved for the callers that came first. The
	// rows after them are #205's own, where the format is what narrows it.
	//
	// The arithmetic those later rows are computed against, stated once so no
	// row has to restate it: the budget is 4096*2160 = 8,847,360 pixels at the
	// baseline of 1.5 bytes per pixel, and a format costing bpp bytes is
	// admitted 8,847,360 * 1.5 / bpp of them. So 4:2:2 eight-bit (2 bytes) gets
	// 6,635,520, ten-bit 4:2:0 (3 bytes) gets 4,423,680, and ten-bit 4:4:4
	// (6 bytes) gets 2,211,840.
	tests := []struct {
		name             string
		width            *int
		height           *int
		pixFmt           *string
		bitsPerRawSample *int64
		want             bool
	}{
		{
			name:   "DCI 4K, which is the budget exactly and has to be admitted",
			width:  ptr(4096),
			height: ptr(2160),
			want:   true,
		},
		{
			name:   "one pixel column past the budget, which is the first frame refused",
			width:  ptr(4097),
			height: ptr(2160),
			want:   false,
		},
		{
			name:   "the same pair transposed, because the bound is a product and not a rule per axis",
			width:  ptr(2160),
			height: ptr(4096),
			want:   true,
		},
		{
			// The predicate divides, and every row around this one divides
			// exactly — so none of them can tell floor(B/h) from B/h. Here the
			// quotient is 4097.4..., the product is 8,845,423 and inside the
			// budget, and the pair is admitted only because the truncated
			// quotient is compared with <= rather than <. That is the arithmetic
			// the function's own comment claims: for positive integers,
			// w <= floor(B/h) exactly when w*h <= B.
			name:   "a near-budget pair whose height divides the budget with a remainder",
			width:  ptr(4097),
			height: ptr(2159),
			want:   true,
		},
		{
			name:   "UHD, which is what a household's 4K rip actually is",
			width:  ptr(3840),
			height: ptr(2160),
			want:   true,
		},
		{
			name:   "8K, which this machine could not play either",
			width:  ptr(7680),
			height: ptr(4320),
			want:   false,
		},
		{
			name:   "a row nobody probed, which reports neither dimension",
			width:  nil,
			height: nil,
			want:   true,
		},
		{
			name:   "a height with no width, which is half a header and says nothing",
			width:  nil,
			height: ptr(2160),
			want:   true,
		},
		{
			name:   "a width with no height, which is the other half",
			width:  ptr(320),
			height: nil,
			want:   true,
		},
		{
			name:   "a pair of zeroes, which is a stream carrying no frame size at all",
			width:  ptr(0),
			height: ptr(0),
			want:   true,
		},
		{
			name:   "a negative dimension, which no probe stores and a row could still hold",
			width:  ptr(-4096),
			height: ptr(-2160),
			want:   true,
		},
		{
			// The row the guard actually exists for. Every case above it is
			// caught by the width clause, so this is the only one that reaches
			// the height clause at all — drop that clause and the divisor is
			// zero and this panics, while the rest of the table stays green.
			name:   "a plausible width with a zero height, which would divide by zero",
			width:  ptr(1920),
			height: ptr(0),
			want:   true,
		},
		{
			// And the sign, which the row above cannot speak for. Narrow that
			// clause to *height == 0 — the tidy a reader of its comment would
			// make, since a zero divisor is what panics and a negative one does
			// not — and this is the row that fails: 8847360 / -1080 truncates
			// toward zero to -8192, 1920 <= -8192 is false, and a header that
			// said nothing intelligible about its frame size is refused a picture
			// for ever instead of being admitted. A wrong answer rather than a
			// crash, which is the harder kind to notice.
			name:   "a plausible width with a negative height",
			width:  ptr(1920),
			height: ptr(-1080),
			want:   true,
		},
		{
			name:   "a pair whose product overflows, which must be refused rather than wrap small",
			width:  ptr(math.MaxInt),
			height: ptr(math.MaxInt),
			want:   false,
		},

		// #205's own rows begin here. Everything above answers for a caller that
		// names no format; everything below is about the format narrowing the
		// same ceiling.
		{
			// The reference pair the issue is stated in. An eight-bit 4:2:0 frame
			// is what maxDecodePixels was measured against — roughly 113 MB
			// resident at this size — so naming that format has to leave the
			// answer exactly where the row at the top of this table put it.
			// Scaling that moved this pixel would be scaling up, and the whole
			// design is that the budget only shrinks.
			name:   "DCI 4K in the eight-bit 4:2:0 the budget is stated in, which is unchanged",
			width:  ptr(4096),
			height: ptr(2160),
			pixFmt: ptr("yuv420p"),
			want:   true,
		},
		{
			// The measurement #205 was opened on: the same frame size, admitted
			// before this fix, costing roughly 304 MB against the Pi's one
			// gigabyte. Six bytes a pixel against the baseline's 1.5 leaves
			// 2,211,840 pixels, and 2160 rows of them is 1024 columns.
			name:   "the same frame at ten bits and 4:4:4, which is the 304 MB decode #205 measured",
			width:  ptr(4096),
			height: ptr(2160),
			pixFmt: ptr("yuv444p10le"),
			want:   false,
		},
		{
			// The commonest costly file a household actually holds, and the
			// clearest statement of what this fix takes away: an HDR rip is
			// three bytes a pixel, so the budget halves to 4,423,680 and UHD's
			// 8,294,400 no longer fits. The row above it in this table admits
			// the same geometry at eight bits.
			name:   "ten-bit 4:2:0 UHD, which is what an HDR rip is and is now past the budget",
			width:  ptr(3840),
			height: ptr(2160),
			pixFmt: ptr("yuv420p10le"),
			want:   false,
		},
		{
			// The scaled boundary, which no row above can reach: 4:2:2 at eight
			// bits is two bytes a pixel, so the budget is 6,635,520 and 2160
			// rows of it is exactly 3072 columns. This is the pair the scaling
			// arithmetic itself is pinned by — get the multiplication or the
			// truncation wrong by one and one of these two rows fails.
			name:   "eight-bit 4:2:2 at the scaled budget exactly",
			width:  ptr(3072),
			height: ptr(2160),
			pixFmt: ptr("yuv422p"),
			want:   true,
		},
		{
			name:   "one pixel column past the scaled budget, which the unscaled one still admits",
			width:  ptr(3073),
			height: ptr(2160),
			pixFmt: ptr("yuv422p"),
			want:   false,
		},
		{
			// The control for the two rows above, and the reason they prove
			// anything. 3073x2160 is 6,637,680 pixels, comfortably inside the
			// unscaled 8,847,360 — so the refusal above is the format's doing
			// and not the pixel count's. Without this row a predicate that had
			// simply lowered maxDecodePixels would pass the pair.
			name:   "the same over-budget-when-scaled pair with no format named, which stays admitted",
			width:  ptr(3073),
			height: ptr(2160),
			want:   true,
		},

		// #255's own rows begin here: two more chroma families pixFmtChromaFamilies
		// was still missing (p210, p410), and four float32 formats bytesPerSample
		// was silently mis-costing at a quarter of their real weight — it had no
		// suffix marking them as anything other than an ordinary eight-bit
		// sample. Each pair below is the scaled budget exactly and one column
		// past it, the same shape as the yuv422p pair above.
		{
			// p210 is 4:2:2 always-ten-bit, two samples/pixel at two bytes/sample:
			// four bytes/pixel, half of ten-bit 4:4:4's six. 8,847,360 * 1.5 / 4 =
			// 3,317,760, which is 1536 columns at this height.
			name:   "p210 at the scaled budget exactly",
			width:  ptr(1536),
			height: ptr(2160),
			pixFmt: ptr("p210le"),
			want:   true,
		},
		{
			name:   "one column past p210's scaled budget",
			width:  ptr(1537),
			height: ptr(2160),
			pixFmt: ptr("p210be"),
			want:   false,
		},
		{
			// p410 is 4:4:4 always-ten-bit: three samples/pixel at two
			// bytes/sample, six bytes/pixel — the same cost as yuv444p10le above,
			// so the same 1024-column budget.
			name:   "p410 at the scaled budget exactly",
			width:  ptr(1024),
			height: ptr(2160),
			pixFmt: ptr("p410le"),
			want:   true,
		},
		{
			name:   "one column past p410's scaled budget",
			width:  ptr(1025),
			height: ptr(2160),
			pixFmt: ptr("p410be"),
			want:   false,
		},
		{
			// grayf32 is one sample/pixel at four bytes/sample: four bytes/pixel,
			// the same cost as p210 above and the same 1536-column budget. Before
			// #255, bytesPerSample read grayf32le as one byte/sample — one
			// quarter this cost — so the real guard is the row below: it would
			// have stayed "true" (13,271,040 pixels admitted, unscaled) rather
			// than the "false" this pair now asserts.
			name:   "grayf32 at the scaled budget exactly",
			width:  ptr(1536),
			height: ptr(2160),
			pixFmt: ptr("grayf32le"),
			want:   true,
		},
		{
			name:   "one column past grayf32's scaled budget, which the pre-#255 quarter-cost admitted",
			width:  ptr(1537),
			height: ptr(2160),
			pixFmt: ptr("grayf32be"),
			want:   false,
		},
		{
			// gbrpf32 is planar RGB, three samples/pixel at four bytes/sample:
			// twelve bytes/pixel. 8,847,360 * 1.5 / 12 = 1,105,920, 512 columns.
			name:   "gbrpf32 at the scaled budget exactly",
			width:  ptr(512),
			height: ptr(2160),
			pixFmt: ptr("gbrpf32le"),
			want:   true,
		},
		{
			name:   "one column past gbrpf32's scaled budget",
			width:  ptr(513),
			height: ptr(2160),
			pixFmt: ptr("gbrpf32be"),
			want:   false,
		},
		{
			// gbrapf32 adds an alpha plane to gbrpf32: four samples/pixel at four
			// bytes/sample, sixteen bytes/pixel. 8,847,360 * 1.5 / 16 = 829,440,
			// 384 columns — the same cost and budget as rgbaf32 below, since both
			// are four four-byte samples per pixel.
			name:   "gbrapf32 at the scaled budget exactly",
			width:  ptr(384),
			height: ptr(2160),
			pixFmt: ptr("gbrapf32le"),
			want:   true,
		},
		{
			name:   "one column past gbrapf32's scaled budget",
			width:  ptr(385),
			height: ptr(2160),
			pixFmt: ptr("gbrapf32be"),
			want:   false,
		},
		{
			// rgbaf32 is packed RGBA: four samples/pixel at four bytes/sample,
			// the same sixteen bytes/pixel and 384-column budget as gbrapf32.
			name:   "rgbaf32 at the scaled budget exactly",
			width:  ptr(384),
			height: ptr(2160),
			pixFmt: ptr("rgbaf32le"),
			want:   true,
		},
		{
			name:   "one column past rgbaf32's scaled budget",
			width:  ptr(385),
			height: ptr(2160),
			pixFmt: ptr("rgbaf32be"),
			want:   false,
		},

		{
			// Read the permissive way, like an unknown geometry rather than like
			// an unknown container: this package's table lists the families a
			// consumer library holds, and a Bayer sensor format is not one of
			// them. The geometry is the full ceiling, so any narrowing at all
			// would refuse it — which is how this row can tell "unrecognized"
			// from "assumed expensive".
			name:   "a pixel format the table does not list, which narrows nothing",
			width:  ptr(4096),
			height: ptr(2160),
			pixFmt: ptr("bayer_bggr8"),
			want:   true,
		},
		{
			// And a depth cannot narrow one on its own. Without a chroma family
			// there is no bytes-per-pixel to scale by at all, so sixteen bits of
			// something unrecognized is still the baseline ceiling.
			name:             "an unlisted pixel format carrying a depth, which still narrows nothing",
			width:            ptr(4096),
			height:           ptr(2160),
			pixFmt:           ptr("bayer_bggr16le"),
			bitsPerRawSample: ptr(int64(16)),
			want:             true,
		},
		{
			// The fallback path: yuv420p carries no depth marker in its name, so
			// the container's own bits_per_raw_sample is the only thing that says
			// this frame is not eight-bit. Three bytes a pixel, 4,423,680 pixels,
			// 2048 columns at this height — refused where the identical name with
			// no depth beside it is admitted two rows further up.
			name:             "a depth the format's own name does not carry, taken from the container",
			width:            ptr(4096),
			height:           ptr(2160),
			pixFmt:           ptr("yuv420p"),
			bitsPerRawSample: ptr(int64(10)),
			want:             false,
		},
		{
			// The other side of that line. Eight bits is the baseline, so the
			// fallback must leave the ceiling alone rather than treating any
			// reported depth as a reason to narrow.
			name:             "the same format at eight bits, which is the baseline and narrows nothing",
			width:            ptr(4096),
			height:           ptr(2160),
			pixFmt:           ptr("yuv420p"),
			bitsPerRawSample: ptr(int64(8)),
			want:             true,
		},
		{
			// Precedence, and it is worth a row because the two sources really do
			// disagree on real files: bits_per_raw_sample is the source's
			// precision and the pix_fmt name is the storage width libavcodec
			// allocates. A ten-bit name against a container claiming eight is
			// still two bytes a sample, because two bytes is what gets allocated.
			name:             "a ten-bit name against a container claiming eight, where the name decides",
			width:            ptr(4096),
			height:           ptr(2160),
			pixFmt:           ptr("yuv420p10le"),
			bitsPerRawSample: ptr(int64(8)),
			want:             false,
		},
		{
			// Cheaper than the baseline, which must not buy a larger frame.
			// Grayscale is one byte a pixel against 1.5, so an unclamped scaling
			// would admit 13,271,040 pixels and this row would pass — it is the
			// row that fails if the "only ever shrinks" clamp is dropped.
			name:   "one pixel past the ceiling in grayscale, which is cheap and still refused",
			width:  ptr(4097),
			height: ptr(2160),
			pixFmt: ptr("gray"),
			want:   false,
		},
		{
			name:   "grayscale at the ceiling exactly, which is admitted like everything else there",
			width:  ptr(4096),
			height: ptr(2160),
			pixFmt: ptr("gray"),
			want:   true,
		},
		{
			name:   "an overflowing pair in a costly format, which is refused for the size either way",
			width:  ptr(math.MaxInt),
			height: ptr(math.MaxInt),
			pixFmt: ptr("yuv444p10le"),
			want:   false,
		},
		{
			// The guard order, which the scaling must not have disturbed. A row
			// nobody probed can still carry a format — Info leaves the two
			// independent — and a costly format is no reason to refuse a frame
			// whose size was never reported.
			name:   "a row reporting a costly format and no geometry at all",
			pixFmt: ptr("yuv444p10le"),
			want:   true,
		},
		{
			// And the divisor guard, reached with a narrowed budget rather than
			// the full one: scaling happens before the division, so a zero height
			// would panic against the scaled number just as readily.
			name:   "a zero height in a costly format, which would divide by zero",
			width:  ptr(1920),
			height: ptr(0),
			pixFmt: ptr("yuv444p10le"),
			want:   true,
		},
		{
			name:   "a negative height in a costly format, which is a header saying nothing",
			width:  ptr(1920),
			height: ptr(-1080),
			pixFmt: ptr("yuv444p10le"),
			want:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the verdict DecodableGeometry returns for one
			// declared frame size, pixel format and sample depth.
			t.Parallel()

			got := media.DecodableGeometry(tc.width, tc.height, tc.pixFmt, tc.bitsPerRawSample)
			if got == tc.want {
				return
			}
			if tc.want {
				t.Errorf("DecodableGeometry(%s, %s, %s, %s) = false, want true — this frame is inside "+
					"the budget its format is entitled to, or says nothing about its size, and "+
					"refusing it costs the title its picture for ever: nothing is cached, so nothing "+
					"is ever retried",
					show(tc.width), show(tc.height), show(tc.pixFmt), show(tc.bitsPerRawSample))
				return
			}
			t.Errorf("DecodableGeometry(%s, %s, %s, %s) = true, want false — ffmpeg would be forked "+
				"and asked to allocate the buffers for a frame this size in this format on a Pi with "+
				"a gigabyte, which the whole point of asking before forking is to avoid",
				show(tc.width), show(tc.height), show(tc.pixFmt), show(tc.bitsPerRawSample))
		})
	}
}

// TestThumbnailRecipe covers the value a cached image's identifier is derived
// from.
func TestThumbnailRecipe(t *testing.T) {
	// Attributes checked: that ThumbnailRecipe is non-empty and contains no
	// character that would be awkward in the identifier it is hashed into.
	t.Parallel()

	// It is deliberately a hand-written version rather than a rendering of the
	// constants, so nothing can assert it against them. What is left worth pinning
	// is that it exists: an empty recipe folds nothing into the identifier, and the
	// invalidation that is the whole reason for it silently stops happening.
	if media.ThumbnailRecipe == "" {
		t.Error("ThumbnailRecipe is empty; a change to the extraction parameters would then " +
			"leave every household serving frames produced by the old ones")
	}
	if strings.ContainsAny(media.ThumbnailRecipe, " \t\n\x00") {
		t.Errorf("ThumbnailRecipe = %q, want a bare token: it is written into log lines and "+
			"hashed into an identifier", media.ThumbnailRecipe)
	}
}

// TestExtractStartFailure covers ffmpeg itself failing to start. See scenario
// 25 in the file header.
func TestExtractStartFailure(t *testing.T) {
	// Attributes checked: that the error is neither ErrExtractInterrupted nor a
	// context error, that it is not an *ExtractError, and that its text names
	// what failed to run.
	t.Parallel()

	fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
	binary := fake.thumbnailer.Binary()
	root, rel := mediaFile(t, "Manitu.mp4", notMP4)

	// Removed after NewThumbnailer, which requires the path to resolve, so the
	// failure lands on cmd.Run's own exec of an absolute path that is no longer
	// there — the same fault memorylimit_test.go's own scenario 6 provokes, but
	// with no MemoryLimit configured here, so it is the direct exec that fails
	// rather than the trampoline. That is the branch this scenario is for:
	// Extract's plain fmt.Errorf("running ffmpeg: %w", …) fallback, reached
	// whenever runErr is not an *exec.ExitError at all.
	if err := os.Remove(binary); err != nil {
		t.Fatalf("removing the fake binary = %v, want it gone before Extract runs", err)
	}

	_, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, defaultStreamIndex)
	if err == nil {
		t.Fatal("Extract() = nil, want an error: ffmpeg was removed before this call could run it")
	}
	if errors.Is(err, media.ErrExtractInterrupted) {
		t.Errorf("Extract() = %v, want it not to unwrap to ErrExtractInterrupted: ffmpeg never "+
			"started, so this is not the signal case that sentinel names", err)
	}
	var extractErr *media.ExtractError
	if errors.As(err, &extractErr) {
		t.Errorf("Extract() = %v, want no *ExtractError: ffmpeg never ran, so there is no exit "+
			"status to build one from", err)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Extract() = %v, want neither context error: nothing here cancelled or expired "+
			"the call — the binary simply was not there to run", err)
	}
	if !strings.Contains(err.Error(), "running ffmpeg") {
		t.Errorf("Extract() = %q, want it to name what failed to run", err)
	}
}

// TestExtractCapPrecedence covers a run that both wrote past the output cap
// and exited non-zero. See scenario 26 in the file header.
func TestExtractCapPrecedence(t *testing.T) {
	// Attributes checked: ExtractError.ExitCode, and that the error unwraps to
	// neither ErrExtractTooLarge nor ErrNoFrame.
	t.Parallel()

	// Three mebibytes against the two-mebibyte cap, as TestExtractTooLarge
	// stages, but exiting non-zero this time — the pair of conditions Extract's
	// own documentation orders: the exit status is read before stdout.overflow
	// is ever consulted.
	fake := newFakeExtract(t, fakeOptions{bulkKiB: 3 * 1024, exit: 4})
	root, rel := mediaFile(t, "Manitu.mp4", notMP4)

	_, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, defaultStreamIndex)

	var extractErr *media.ExtractError
	if !errors.As(err, &extractErr) {
		t.Fatalf("Extract() = %v, want a *media.ExtractError: ffmpeg exited non-zero, so it "+
			"refused this file — what it printed on the way out must not turn that into a "+
			"verdict on the output size instead", err)
	}
	if extractErr.ExitCode != 4 {
		t.Errorf("ExtractError.ExitCode = %d, want 4", extractErr.ExitCode)
	}
	if errors.Is(err, media.ErrExtractTooLarge) {
		t.Errorf("Extract() = %v, want it not to unwrap to ErrExtractTooLarge: a rejected file "+
			"should report that it was rejected, not that its output happened to be long", err)
	}
	if errors.Is(err, media.ErrNoFrame) {
		t.Errorf("Extract() = %v, want it not to unwrap to ErrNoFrame either", err)
	}
}

// TestExtractStderrOnSuccess covers a run that produced a usable frame and
// still had something to say on stderr. See scenario 27 in the file header.
func TestExtractStderrOnSuccess(t *testing.T) {
	// Attributes checked: that Extract still returns the frame with no error,
	// and that the diagnostic reached the log.
	t.Parallel()

	logger, logged := recordingLogger()
	fake := newFakeExtract(t, fakeOptions{
		stdout: cannedJPEG,
		stderr: "deprecated pixel format used, make sure you did set range correctly\n",
		logger: logger,
	})
	root, rel := mediaFile(t, "Manitu.mp4", notMP4)

	image, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, defaultStreamIndex)
	if err != nil {
		t.Fatalf("Extract() = %v, want an extraction that ran to completion despite the "+
			"diagnostic on stderr — only the exit status and the bytes on stdout decide "+
			"whether a run produced a frame", err)
	}
	if string(image) != cannedJPEG {
		t.Errorf("Extract() returned %d bytes, want the %d ffmpeg printed", len(image), len(cannedJPEG))
	}
	if got := logged(); !strings.Contains(got, "deprecated pixel format") {
		t.Errorf("the log recorded %q, want ffmpeg's diagnostic — every other scenario that sets "+
			"stderr is also one where the run failed, so this is the only proof that logging it "+
			"does not depend on the exit status", got)
	}
}

// TestThumbnailRecipeTracksFrameAffectingArgs pins ThumbnailRecipe together
// with every argument that decides what a cached frame looks like, so that
// bumping one without the other fails here. See scenario 28 in the file
// header.
func TestThumbnailRecipeTracksFrameAffectingArgs(t *testing.T) {
	// Attributes checked: a single fingerprint combining ThumbnailRecipe with
	// the scale, the quality, the pixel format, the codec, the muxer and the
	// seek offset thumbnailArgs rendered, against one literal.
	t.Parallel()

	fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
	root, rel := mediaFile(t, "Manitu.mp4", notMP4)
	if _, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, defaultStreamIndex); err != nil {
		t.Fatalf("Extract() = %v, want an extraction that ran to completion", err)
	}
	got := fake.arguments(t)

	// Deliberately narrower than the full argv TestExtractArguments already
	// pins: everything joined in here is a flag ThumbnailRecipe's own comment
	// names as changing what a frame looks like, and nothing else — the two
	// whitelists and the resource bounds are excluded on purpose, because
	// thumbnailArgs' own documentation says bumping the recipe for one of
	// those would re-extract a household's whole library to arrive back
	// where it started.
	//
	// -map is frame-affecting too — #207 is why ThumbnailRecipe reads
	// jpeg-v2 rather than jpeg-v1 — but it is not in the fingerprint below
	// for a narrower reason than the whitelists': what it renders here is
	// defaultStreamIndex, the caller's own argument, not a package constant,
	// so pinning it would fingerprint this test's fixture rather than the
	// rule that maps it. TestExtractStreamSelector is where that rule is
	// covered.
	fingerprint := strings.Join([]string{
		media.ThumbnailRecipe,
		"vf=" + valueAfter(t, got, "-vf"),
		"q=" + valueAfter(t, got, "-q:v"),
		"pixfmt=" + valueAfter(t, got, "-pix_fmt"),
		"codec=" + valueAfter(t, got, "-c:v"),
		"muxer=" + valueAfter(t, got, "-f"),
		"offset=" + valueAfter(t, got, "-ss"),
	}, "|")

	const want = "jpeg-v2|vf=scale=640:-2|q=5|pixfmt=yuvj420p|codec=mjpeg|muxer=image2|offset=" + defaultOffset
	if fingerprint != want {
		t.Errorf("the recipe/argv fingerprint is %q, want %q — either ThumbnailRecipe moved with "+
			"nothing behind it that changes a pixel, or one of the flags that does changed "+
			"without a bump: either way every cached image would stay keyed as if nothing "+
			"changed, which is exactly the silent, permanent staleness thumbnailArgs' own "+
			"comment warns about", fingerprint, want)
	}
}

// valueAfter returns the argument following flag in argv, failing the test if
// the flag is absent or carries nothing.
func valueAfter(t *testing.T, argv []string, flag string) string {
	t.Helper()

	at := slices.Index(argv, flag)
	if at < 0 || at == len(argv)-1 {
		t.Fatalf("%s is missing from %v, or carries no value", flag, argv)
	}
	return argv[at+1]
}

// TestNewThumbnailerArgvSelfCheck covers NewThumbnailer's own argv
// self-check, run once against the binary NewThumbnailer just resolved and
// before any Thumbnailer is handed back. See scenario 29 in the file header.
//
// Built with media.NewThumbnailer directly, deliberately not through
// newFakeExtract: this test is about the self-check itself, which
// newFakeExtract's helper (media.NewThumbnailerForTest) exists specifically
// to skip.
func TestNewThumbnailerArgvSelfCheck(t *testing.T) {
	t.Parallel()

	t.Run("a binary that rejects the self-check's synthetic run fails NewThumbnailer", func(t *testing.T) {
		// Attributes checked: that NewThumbnailer returns an error wrapping
		// ErrExtractArgvRejected rather than a Thumbnailer, and that the
		// message carries the binary's own diagnostic — this is what
		// "naming the rejected flag" means in practice, since neither
		// ffmpeg nor ffprobe exposes anything more structured than a
		// stderr line for an unrecognised option.
		t.Parallel()

		dir := t.TempDir()
		binary := filepath.Join(dir, "ffmpeg")
		// Standing in for an ffmpeg old enough, or built without a filter
		// -filter_threads touches, to reject one of #195's four additions —
		// the wording is ffmpeg's real one for an unrecognised option,
		// staged here rather than run against a real old build this
		// repository has no way to pin.
		script := "#!/bin/sh\necho \"Unrecognized option 'filter_threads'.\" >&2\nexit 1\n"
		if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
			t.Fatalf("staging the rejecting fake: %v", err)
		}

		thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{Binary: binary, Logger: discardLogger()})
		if thumbnailer != nil {
			t.Error("NewThumbnailer() returned a Thumbnailer alongside the error")
		}
		if !errors.Is(err, media.ErrExtractArgvRejected) {
			t.Errorf("NewThumbnailer() = %v, want it to unwrap to ErrExtractArgvRejected: a binary "+
				"that rejects the self-check's synthetic run would otherwise reject every real "+
				"extraction identically, silently costing the whole library its thumbnails (issue "+
				"#208)", err)
		}
		if !strings.Contains(err.Error(), "Unrecognized option 'filter_threads'") {
			t.Errorf("NewThumbnailer() = %v, want the message to carry the binary's own diagnostic "+
				"naming what it rejected", err)
		}
	})

	t.Run("a binary that accepts the self-check's synthetic run succeeds", func(t *testing.T) {
		// Attributes checked: that NewThumbnailer returns no error for a
		// binary that exits cleanly regardless of its argv — the accept
		// half of the same gate, and what proves the self-check does not
		// fail construction on its own against an otherwise-working binary.
		t.Parallel()

		dir := t.TempDir()
		binary := filepath.Join(dir, "ffmpeg")
		if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatalf("staging the accepting fake: %v", err)
		}

		if _, err := media.NewThumbnailer(media.ThumbnailOptions{Binary: binary, Logger: discardLogger()}); err != nil {
			t.Errorf("NewThumbnailer() = %v, want nil: a binary that exits cleanly for any argv "+
				"passes the self-check", err)
		}
	})

	t.Run("the self-check runs the resource bounds thumbnailArgs itself carries", func(t *testing.T) {
		// Attributes checked: that the argv the self-check ran with includes
		// -threads, -filter_threads, -max_pixels and -max_alloc at the same
		// values thumbnailArgs itself uses — pinned so that a self-check
		// quietly checking the wrong numbers, or dropping one of the four
		// flags #195 actually put at risk, passes every other scenario in
		// this file while checking nothing that matters.
		t.Parallel()

		binary, argvPath, _, _ := stageFakeBinary(t, "ffmpeg", fakeOptions{})
		if _, err := media.NewThumbnailer(media.ThumbnailOptions{Binary: binary, Logger: discardLogger()}); err != nil {
			t.Fatalf("NewThumbnailer() = %v, want nil: the fake exits 0 for any argv", err)
		}

		got := recordedArguments(t, argvPath)
		if got := valueAfter(t, got, "-threads"); got != "1" {
			t.Errorf("the self-check ran with -threads %q, want \"1\"", got)
		}
		if got := valueAfter(t, got, "-filter_threads"); got != "1" {
			t.Errorf("the self-check ran with -filter_threads %q, want \"1\"", got)
		}
		// The same two literals TestExtractArguments pins for thumbnailArgs'
		// own pair.
		if got := decodeBound(t, got, "-max_pixels"); got != 8847360 {
			t.Errorf("the self-check ran with -max_pixels %d, want 8847360", got)
		}
		if got := decodeBound(t, got, "-max_alloc"); got != 100663296 {
			t.Errorf("the self-check ran with -max_alloc %d, want 100663296", got)
		}
	})
}

// TestExtractAllocCeilingRefusal covers the residual #210 was filed over: a
// clean exit with no frame has two causes indistinguishable from the bytes
// alone — a -max_alloc refusal and an ordinary seek past the end of the
// stream — and this proves stderr is now what tells them apart. See scenario
// 30 in the file header.
func TestExtractAllocCeilingRefusal(t *testing.T) {
	t.Parallel()

	t.Run("stderr shaped like an allocation-ceiling refusal", func(t *testing.T) {
		// Attributes checked: that the error unwraps to both ErrNoFrame — so a
		// caller matching only that, written before this distinction existed,
		// keeps seeing exactly what it always did — and to the new
		// ErrExtractAllocCeiling, and that the log carries a line distinct
		// from the generic ffmpeg-reported-a-problem diagnostic.
		t.Parallel()

		logger, logged := recordingLogger()
		// The literal line observed at a 64 MiB ceiling against a 4096x2160
		// b64a .mov, per the issue.
		fake := newFakeExtract(t, fakeOptions{
			stderr: "[in#0/mov,mp4,m4a,3gp,3g2,mj2] Error during demuxing: Cannot allocate memory\n",
			logger: logger,
		})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)

		image, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, defaultStreamIndex)
		if !errors.Is(err, media.ErrNoFrame) {
			t.Errorf("Extract() = %v, want it still to unwrap to ErrNoFrame", err)
		}
		if !errors.Is(err, media.ErrExtractAllocCeiling) {
			t.Errorf("Extract() = %v, want it to unwrap to ErrExtractAllocCeiling — stderr named "+
				"an allocation refused during demuxing, not an ordinary past-EOF seek", err)
		}
		if image != nil {
			t.Errorf("Extract() returned %d bytes alongside the error, want none", len(image))
		}
		if got := logged(); !strings.Contains(got, "allocation-ceiling") {
			t.Errorf("the log recorded %q, want a line distinct from the generic diagnostic — "+
				"an operator cannot otherwise tell this apart from a seek past the end of the "+
				"stream in the journal", got)
		}
	})

	t.Run("an ordinary no-frame case stays ErrNoFrame alone", func(t *testing.T) {
		// The negative case scenario 13 already covers by itself, repeated
		// here so the two are proven distinguishable side by side rather than
		// merely each individually correct.
		t.Parallel()

		logger, logged := recordingLogger()
		fake := newFakeExtract(t, fakeOptions{
			stdout: "",
			stderr: "Output file #0 does not contain any stream\n",
			logger: logger,
		})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)

		_, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, defaultStreamIndex)
		if !errors.Is(err, media.ErrNoFrame) {
			t.Fatalf("Extract() = %v, want it to unwrap to ErrNoFrame", err)
		}
		if errors.Is(err, media.ErrExtractAllocCeiling) {
			t.Errorf("Extract() = %v, want it not to unwrap to ErrExtractAllocCeiling — stderr "+
				"named nothing about an allocation", err)
		}
		if got := logged(); strings.Contains(got, "allocation-ceiling") {
			t.Errorf("the log recorded %q, want no allocation-ceiling line for a plain no-frame "+
				"case", got)
		}
	})

	t.Run("Cannot allocate memory alone, without a demuxing or decoding error, is not enough", func(t *testing.T) {
		// isAllocCeilingRefusal requires both substrings so that stderr
		// mentioning an allocation in a context other than a demuxing or
		// decoding failure does not false-positive.
		t.Parallel()

		fake := newFakeExtract(t, fakeOptions{
			stderr: "Cannot allocate memory\n",
		})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)

		_, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, defaultStreamIndex)
		if !errors.Is(err, media.ErrNoFrame) {
			t.Fatalf("Extract() = %v, want it to unwrap to ErrNoFrame", err)
		}
		if errors.Is(err, media.ErrExtractAllocCeiling) {
			t.Errorf("Extract() = %v, want it not to unwrap to ErrExtractAllocCeiling — stderr "+
				"named no demuxing or decoding error alongside the allocation", err)
		}
	})
}
