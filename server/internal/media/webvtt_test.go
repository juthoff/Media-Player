// Tests for internal/media.NewSubtitleConverter, ConvertTrack and
// ConvertSidecar: the command line ffmpeg is given for an embedded subtitle
// track and for each kind of sidecar, the bytes it prints handed back as
// WebVTT, every way the run itself can fail, and the codec verdict that decides
// which tracks are ever handed to it at all (issue #607, ADR 0019).
//
// ffmpeg is stood up as the same #!/bin/sh script that stands in for it in
// thumbnail_test.go — see media_test.go for the harness — and for the same
// reason: a signal, a non-zero status, output past a cap and a run that
// outlives its deadline are facts about a process. Nothing here needs a real
// ffmpeg; integration_test.go is where one converts a real SubRip file and a
// real mov_text track, and it skips when there is none.
//
// Package media_test: the converter, its two methods, WebVTTRecipe,
// MaxWebVTTBytes, WebVTTUnsupportedReason and the conversion errors are the
// whole surface the scanner reaches.
//
// Scenarios:
//  1. an embedded track is converted the way the package documents — checks:
//     the recorded argv in full and in order; that -i names /dev/fd/3; that
//     the two whitelists and -threads precede -i; that exactly one -map is
//     present and carries the caller's absolute stream index; that no -ss is
//     given; that the output is the webvtt muxer on standard output; and that
//     ffmpeg ran with no environment of its own
//  2. a sidecar is converted under the demuxer its codec names — checks: the
//     recorded argv for a subrip, a webvtt and an ass sidecar, each carrying
//     -f and -format_whitelist equal to that one demuxer name, -map 0:s:0,
//     and no -max_pixels or -ss; and that an unknown codec is refused before
//     ffmpeg is started
//  3. the child reads the file's own bytes through the descriptor — checks:
//     the returned WebVTT against the sidecar's content, for a fake that
//     prints whatever its input operand names
//  4. the WebVTT comes back as the bytes ffmpeg printed — checks: the result
//     against the fake's canned output for a two-cue file and for a bare
//     header, which is a track with no cues and is cached rather than
//     refused; and that the caller's copy is not the buffer the run filled
//  5. a clean exit that printed no WebVTT is refused — checks: that the error
//     unwraps to ErrNoWebVTT for no output, for output shorter than the
//     signature, for output that begins with something else and for a
//     signature not at the front
//  6. output past the cap is refused, and the exit status outranks it —
//     checks: ErrConvertTooLarge for a fake printing past MaxWebVTTBytes with
//     a clean exit, and an *ExtractError carrying the exit code — unwrapping
//     to neither ErrConvertTooLarge nor ErrNoWebVTT — when the same run also
//     exits non-zero
//  7. a conversion is bounded in time and follows its caller — checks:
//     context.DeadlineExceeded for a fake outliving the timeout, and
//     context.Canceled for a caller cancelled beforehand
//  8. a killed ffmpeg is not a verdict on the file — checks: that the error
//     unwraps to ErrExtractInterrupted and is not an *ExtractError
//  9. a file ffmpeg refuses becomes an ExtractError that names no path —
//     checks: ExtractError.ExitCode, the rendered message, that it names
//     neither the directory nor the file, and that ffmpeg's own diagnostics
//     reached the log
//  10. a sidecar that grew past the cap since the scan is refused before any
//     fork — checks: ErrSidecarTooLarge for a file one byte past
//     MaxSubtitleSidecarBytes and no recorded argv; success for a file
//     exactly at it
//  11. a path the package cannot vouch for is refused before any fork —
//     checks: an error and no recorded argv for a relative root, a stored
//     path that climbs out, an absolute one, an empty one, a negative stream
//     index and a missing file; and that no error names the root or the file
//  12. the codec verdict admits the text codecs and names the rest — checks:
//     WebVTTUnsupportedReason for each of the five convertible text codecs,
//     eia_608 closed captions (#636), the three bitmap codecs, an unknown
//     name and a nil codec
//  13. NewSubtitleConverter refuses what it cannot work without and checks
//     the binary it resolved — checks: the message for a missing logger;
//     ErrExtractUnavailable for a binary that is not there; that a binary
//     rejecting the self-check's run fails with ErrConvertArgvRejected
//     carrying its diagnostic; that one accepting it constructs and reports
//     its path through Binary(); and that the self-check's recorded argv
//     converts a staged SubRip file through the webvtt encoder
//
// Out of scope:
//   - What a real conversion produces, which integration_test.go covers.
//   - A named pipe or a symbolic link standing where the file was, which
//     openInRoot's own unix tests cover for every caller at once.
//   - The memory-ceiling self-check, which memoryceilingconstruction_test.go
//     covers through the mechanism this constructor shares with the others.
package media_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// cannedWebVTT is what the fake prints for a successful conversion: a header
// and two cues, the shape the webvtt muxer writes for a short SubRip file.
const cannedWebVTT = "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nGuten Tag.\n\n00:00:03.000 --> 00:00:04.000\nAuf Wiedersehen.\n"

// subtitleStreamIndex is the embedded track every scenario converts when it
// is not about which one: seven, a number no other argument carries, so a
// -map built from a hard-coded value cannot satisfy the comparison.
const subtitleStreamIndex = 7

// fakeConvert is a SubtitleConverter wired to a shell script standing in for
// ffmpeg, together with the files that script records its argv and its
// environment into.
type fakeConvert struct {
	// converter is the SubtitleConverter under test.
	converter *media.SubtitleConverter
	// argvPath is where the fake writes one argument per line. It does not
	// exist until the fake has run, which is how a scenario proves it never did.
	argvPath string
	// envPath is where the fake writes its own environment.
	envPath string
}

// newFakeConvert stands ffmpeg up as a shell script and returns a converter
// that runs it, through media.NewSubtitleConverterForTest for the reason
// newFakeExtract goes through its own counterpart.
func newFakeConvert(t *testing.T, opts fakeOptions) *fakeConvert {
	t.Helper()

	binaryPath, argvPath, envPath, _ := stageFakeBinary(t, "ffmpeg", opts)

	logger := opts.logger
	if logger == nil {
		logger = discardLogger()
	}
	converter, err := media.NewSubtitleConverterForTest(media.SubtitleConverterOptions{
		Binary: binaryPath, Timeout: opts.timeout, Logger: logger,
	})
	if err != nil {
		t.Fatalf("NewSubtitleConverterForTest() with the fake ffmpeg = %v, want nil", err)
	}
	return &fakeConvert{converter: converter, argvPath: argvPath, envPath: envPath}
}

// arguments returns the argv the fake recorded, and nil when it never ran.
func (f *fakeConvert) arguments(t *testing.T) []string {
	t.Helper()

	return recordedArguments(t, f.argvPath)
}

// environment returns what the fake's own "env" printed, once the shell's own
// variables are filtered out.
func (f *fakeConvert) environment(t *testing.T) []string {
	t.Helper()

	return filterShellEnv(readEnvFile(t, f.envPath))
}

// convertArgvPrefix is the part of every conversion argv that precedes the
// demuxer-specific flags: quiet, no stdin, and the protocol whitelist.
var convertArgvPrefix = []string{"-hide_banner", "-v", "error", "-nostdin", "-protocol_whitelist", "file"}

// convertArgvSuffix is the part of every conversion argv after the input: the
// stream mapped, the webvtt encoder and the webvtt muxer on standard output.
func convertArgvSuffix(mapSpec string) []string {
	return []string{"-map", mapSpec, "-c:s", "webvtt", "-f", "webvtt", "-"}
}

// assertArgv compares a recorded argv against the one expected, position by
// position, and fails with the first disagreement.
func assertArgv(t *testing.T, got, want []string) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("ffmpeg ran with %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("argv[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestConvertTrackArguments covers how ffmpeg is invoked for an embedded
// track. See scenario 1 in the file header.
func TestConvertTrackArguments(t *testing.T) {
	// Attributes checked: the recorded argv in full, the position of the two
	// whitelists and -threads relative to -i, the single -map, the absence of
	// -ss, and that ffmpeg ran with no environment.
	t.Parallel()

	fake := newFakeConvert(t, fakeOptions{stdout: cannedWebVTT})
	root, rel := mediaFile(t, "Der Schuh des Manitu.mp4", notMP4)
	if _, err := fake.converter.ConvertTrack(t.Context(), root, rel, subtitleStreamIndex); err != nil {
		t.Fatalf("ConvertTrack() = %v, want a conversion that ran to completion", err)
	}

	if got := fake.environment(t); len(got) != 0 {
		t.Errorf("ffmpeg ran with a non-empty environment %v, want none — the stream-signing key "+
			"must never reach a process parsing untrusted bytes", got)
	}

	// Pinned for the reason TestExtractArguments pins thumbnailArgs: the argv
	// is an interface, and a flag drifting past -i stops bounding anything
	// without a word. The MP4-family whitelist is the thumbnail's, because an
	// embedded track lives in a file that already probed as one of these.
	want := slices.Concat(convertArgvPrefix, []string{
		"-format_whitelist", "mov,mp4,m4a,3gp,3g2,mj2",
		"-threads", "1",
		"-max_pixels", "8847360",
		"-max_alloc", "100663296",
		"-i", "/dev/fd/3",
	}, convertArgvSuffix("0:"+strconv.Itoa(subtitleStreamIndex)))
	got := fake.arguments(t)
	assertArgv(t, got, want)

	input := slices.Index(got, "-i")
	for _, flag := range []string{"-protocol_whitelist", "-format_whitelist", "-threads", "-max_pixels"} {
		if at := slices.Index(got, flag); at < 0 || at > input {
			t.Errorf("%s is at %d and -i at %d, want it before the input — past it the flag binds the "+
				"output side and bounds nothing", flag, at, input)
		}
	}
	if n := strings.Count(" "+strings.Join(got, " ")+" ", " -map "); n != 1 {
		t.Errorf("the argv carries %d -map flags, want exactly one: a second one would mux a stream "+
			"the webvtt muxer refuses", n)
	}
	if slices.Contains(got, "-ss") {
		t.Error("the argv carries -ss, want the whole track: a conversion starts at the beginning")
	}
}

// TestConvertSidecarArguments covers how ffmpeg is invoked for each kind of
// sidecar, and the refusal of a codec it has no demuxer for. See scenario 2.
func TestConvertSidecarArguments(t *testing.T) {
	t.Parallel()

	// The demuxer is named rather than sniffed, and the whitelist is that one
	// name: ffmpeg picks a demuxer by content, so a file named Movie.en.srt
	// can be a playlist naming further paths, which ADR 0019 is explicit about.
	tests := []struct {
		name    string
		codec   string
		demuxer string
	}{
		{name: "a SubRip file", codec: "subrip", demuxer: "srt"},
		{name: "a WebVTT file, converted rather than copied", codec: "webvtt", demuxer: "webvtt"},
		{name: "an ASS file, the parser treated as hostile", codec: "ass", demuxer: "ass"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the recorded argv in full.
			t.Parallel()

			fake := newFakeConvert(t, fakeOptions{stdout: cannedWebVTT})
			root := t.TempDir()
			rel := writeSidecar(t, root, "Manitu.en.srt", []byte("1\n00:00:01,000 --> 00:00:02,000\nGuten Tag.\n"))
			if _, err := fake.converter.ConvertSidecar(t.Context(), root, rel, tc.codec); err != nil {
				t.Fatalf("ConvertSidecar() = %v, want a conversion that ran to completion", err)
			}

			want := slices.Concat(convertArgvPrefix, []string{
				"-f", tc.demuxer,
				"-format_whitelist", tc.demuxer,
				"-threads", "1",
				"-max_alloc", "100663296",
				"-i", "/dev/fd/3",
			}, convertArgvSuffix("0:s:0"))
			assertArgv(t, fake.arguments(t), want)
		})
	}

	t.Run("a codec with no demuxer is refused before ffmpeg is started", func(t *testing.T) {
		// Attributes checked: an error, no bytes, and no recorded argv, for a
		// codec the sidecar table's CHECK admits nothing like and for an empty
		// one.
		t.Parallel()

		for _, codec := range []string{"hdmv_pgs_subtitle", "srt", ""} {
			fake := newFakeConvert(t, fakeOptions{stdout: cannedWebVTT})
			root := t.TempDir()
			rel := writeSidecar(t, root, "Manitu.srt", []byte("1\n"))

			out, err := fake.converter.ConvertSidecar(t.Context(), root, rel, codec)
			if err == nil || out != nil {
				t.Errorf("ConvertSidecar(codec %q) = %d bytes, %v; want an error and no bytes", codec, len(out), err)
			}
			if argv := fake.arguments(t); argv != nil {
				t.Errorf("ConvertSidecar(codec %q) started ffmpeg with %v, want no fork for a codec it "+
					"has no demuxer name for", codec, argv)
			}
		}
	})
}

// TestConvertReadsTheDescriptor covers the input reaching the child through
// the descriptor rather than by name. See scenario 3.
func TestConvertReadsTheDescriptor(t *testing.T) {
	// Attributes checked: the returned bytes against the sidecar's own content,
	// for a fake that prints whatever its input operand names.
	t.Parallel()

	content := []byte("WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nread through the descriptor\n")
	fake := newFakeConvert(t, fakeOptions{echoInput: true})
	root := t.TempDir()
	rel := writeSidecar(t, root, "Manitu.vtt", content)

	got, err := fake.converter.ConvertSidecar(t.Context(), root, rel, "webvtt")
	if err != nil {
		t.Fatalf("ConvertSidecar() = %v, want a conversion that ran to completion", err)
	}
	if string(got) != string(content) {
		t.Errorf("the child read %q through /dev/fd/3, want the sidecar's own %q", got, content)
	}
}

// TestConvertResult covers a successful conversion's bytes. See scenario 4.
func TestConvertResult(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		stdout string
	}{
		{name: "a two-cue file", stdout: cannedWebVTT},
		// The webvtt muxer always writes its header, so a track with no cues
		// is a valid, nearly empty file. It is cached rather than refused,
		// because a refusal would fork ffmpeg for that track on every scan.
		{name: "a bare header, which is a track with no cues", stdout: "WEBVTT\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned bytes, and that two conversions
			// do not share a backing array.
			t.Parallel()

			fake := newFakeConvert(t, fakeOptions{stdout: tc.stdout})
			root, rel := mediaFile(t, "Manitu.mp4", notMP4)

			first, err := fake.converter.ConvertTrack(t.Context(), root, rel, subtitleStreamIndex)
			if err != nil {
				t.Fatalf("ConvertTrack() = %v, want a conversion that ran to completion", err)
			}
			if string(first) != tc.stdout {
				t.Errorf("ConvertTrack() = %q, want the %q ffmpeg printed", first, tc.stdout)
			}
			second, err := fake.converter.ConvertTrack(t.Context(), root, rel, subtitleStreamIndex)
			if err != nil {
				t.Fatalf("the second ConvertTrack() = %v, want nil", err)
			}
			if len(first) > 0 && len(second) > 0 && &first[0] == &second[0] {
				t.Error("two conversions returned the same backing array; the second would overwrite " +
					"the first caller's file before it was written")
			}
		})
	}
}

// TestConvertNoWebVTT covers a clean exit that printed nothing usable. See
// scenario 5.
func TestConvertNoWebVTT(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		stdout string
	}{
		{name: "nothing at all", stdout: ""},
		{name: "fewer bytes than the signature", stdout: "WEBVT"},
		{name: "output that is not WebVTT, which is ffmpeg reporting on its standard output", stdout: "Output file is empty\n"},
		{name: "a signature that is there but not at the front", stdout: "\nWEBVTT\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that the error unwraps to ErrNoWebVTT and
			// that no bytes came back with it.
			t.Parallel()

			fake := newFakeConvert(t, fakeOptions{stdout: tc.stdout})
			root, rel := mediaFile(t, "Manitu.mp4", notMP4)

			out, err := fake.converter.ConvertTrack(t.Context(), root, rel, subtitleStreamIndex)
			if !errors.Is(err, media.ErrNoWebVTT) {
				t.Fatalf("ConvertTrack() = %v, want it to unwrap to ErrNoWebVTT — a clean exit is not "+
					"proof of a subtitle, and a cached file that is not WebVTT is never regenerated", err)
			}
			if out != nil {
				t.Errorf("ConvertTrack() returned %d bytes alongside the error, want none", len(out))
			}
		})
	}
}

// TestConvertTooLarge covers output past the cap and its precedence against
// the exit status. See scenario 6.
func TestConvertTooLarge(t *testing.T) {
	t.Parallel()

	t.Run("output past the cap with a clean exit", func(t *testing.T) {
		// Attributes checked: that the error unwraps to ErrConvertTooLarge,
		// and implicitly that the call returned at all.
		t.Parallel()

		// Nine mebibytes against an eight-mebibyte cap: a feature film's
		// subtitles are a few hundred kilobytes, so anything near this is a
		// file answering with something other than cue text.
		fake := newFakeConvert(t, fakeOptions{bulkKiB: 9 * 1024})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)

		if _, err := fake.converter.ConvertTrack(t.Context(), root, rel, subtitleStreamIndex); !errors.Is(err, media.ErrConvertTooLarge) {
			t.Errorf("ConvertTrack() = %v, want it to unwrap to ErrConvertTooLarge", err)
		}
	})

	t.Run("the exit status outranks the cap", func(t *testing.T) {
		// Attributes checked: an *ExtractError carrying the exit code, and
		// that the error unwraps to neither ErrConvertTooLarge nor ErrNoWebVTT.
		t.Parallel()

		fake := newFakeConvert(t, fakeOptions{bulkKiB: 9 * 1024, exit: 4})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)

		_, err := fake.converter.ConvertTrack(t.Context(), root, rel, subtitleStreamIndex)
		var extractErr *media.ExtractError
		if !errors.As(err, &extractErr) || extractErr.ExitCode != 4 {
			t.Fatalf("ConvertTrack() = %v, want an *ExtractError with exit code 4 — a refusal should say "+
				"it was refused, not that its output happened to be long", err)
		}
		if errors.Is(err, media.ErrConvertTooLarge) || errors.Is(err, media.ErrNoWebVTT) {
			t.Errorf("ConvertTrack() = %v, want neither ErrConvertTooLarge nor ErrNoWebVTT alongside the status", err)
		}
	})
}

// TestConvertDeadline covers the bounds on one conversion. See scenario 7.
func TestConvertDeadline(t *testing.T) {
	t.Parallel()

	t.Run("a conversion that outlives its timeout is abandoned", func(t *testing.T) {
		// Attributes checked: that the error unwraps to context.DeadlineExceeded.
		t.Parallel()

		fake := newFakeConvert(t, fakeOptions{stdout: cannedWebVTT, sleepSeconds: 1, timeout: 50 * time.Millisecond})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)

		if _, err := fake.converter.ConvertTrack(t.Context(), root, rel, subtitleStreamIndex); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("ConvertTrack() = %v, want it to unwrap to context.DeadlineExceeded", err)
		}
	})

	t.Run("a caller cancelled before the call never starts ffmpeg", func(t *testing.T) {
		// Attributes checked: that the error unwraps to context.Canceled and
		// that no argv was recorded.
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		fake := newFakeConvert(t, fakeOptions{stdout: cannedWebVTT})
		root := t.TempDir()
		rel := writeSidecar(t, root, "Manitu.srt", []byte("1\n"))

		if _, err := fake.converter.ConvertSidecar(ctx, root, rel, "subrip"); !errors.Is(err, context.Canceled) {
			t.Errorf("ConvertSidecar() = %v, want it to unwrap to context.Canceled", err)
		}
		if argv := fake.arguments(t); argv != nil {
			t.Errorf("ConvertSidecar() started ffmpeg with %v after its caller had cancelled", argv)
		}
	})
}

// TestConvertInterrupted covers an ffmpeg the machine killed. See scenario 8.
func TestConvertInterrupted(t *testing.T) {
	// Attributes checked: that the error unwraps to ErrExtractInterrupted and
	// is not an *ExtractError.
	t.Parallel()

	fake := newFakeConvert(t, fakeOptions{stdout: cannedWebVTT, killWithSignal: true})
	root, rel := mediaFile(t, "Manitu.mp4", notMP4)

	_, err := fake.converter.ConvertTrack(t.Context(), root, rel, subtitleStreamIndex)
	if !errors.Is(err, media.ErrExtractInterrupted) {
		t.Errorf("ConvertTrack() = %v, want it to unwrap to ErrExtractInterrupted", err)
	}
	var extractErr *media.ExtractError
	if errors.As(err, &extractErr) {
		t.Errorf("ConvertTrack() = %v, want no ExtractError: a signal says nothing about the file", err)
	}
}

// TestConvertRejectedFile covers a file ffmpeg will not convert. See
// scenario 9.
func TestConvertRejectedFile(t *testing.T) {
	// Attributes checked: ExtractError.ExitCode, the rendered message, that it
	// names neither the directory nor the file, and that the diagnostics
	// reached the log.
	t.Parallel()

	logger, logged := recordingLogger()
	root := t.TempDir()
	rel := writeSidecar(t, root, "Manitu.en.ass", []byte("[Script Info]\nnot really\n"))
	fake := newFakeConvert(t, fakeOptions{
		stderr: filepath.Join(root, rel) + ": Invalid data found when processing input\n",
		exit:   3,
		logger: logger,
	})

	_, err := fake.converter.ConvertSidecar(t.Context(), root, rel, "ass")

	var extractErr *media.ExtractError
	if !errors.As(err, &extractErr) {
		t.Fatalf("ConvertSidecar() = %v, want a *media.ExtractError", err)
	}
	if extractErr.ExitCode != 3 {
		t.Errorf("ExtractError.ExitCode = %d, want 3", extractErr.ExitCode)
	}
	if want := "ffmpeg exited with status 3"; err.Error() != want {
		t.Errorf("ConvertSidecar() error = %q, want %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), "Manitu") {
		t.Errorf("ConvertSidecar() error = %q, want it to disclose neither the directory nor the file", err.Error())
	}
	if got := logged(); !strings.Contains(got, "Invalid data found") {
		t.Errorf("the log recorded %q, want ffmpeg's diagnostics: this package is where they stop", got)
	}
}

// TestConvertSidecarRecheck covers the size re-check at conversion time. See
// scenario 10.
func TestConvertSidecarRecheck(t *testing.T) {
	t.Parallel()

	// CheckSubtitleSidecar caps the file at scan time; a file can grow between
	// then and now, and the text demuxers hold their whole input in memory.
	tests := []struct {
		name string
		size int64
		ok   bool
	}{
		{name: "a file one byte past the cap", size: subtitleSidecarCap + 1},
		{name: "a file exactly at the cap", size: subtitleSidecarCap, ok: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error against ErrSidecarTooLarge, and
			// whether ffmpeg was started.
			t.Parallel()

			fake := newFakeConvert(t, fakeOptions{stdout: cannedWebVTT})
			root := t.TempDir()
			rel := sizedFile(t, root, "Manitu.srt", tc.size)

			_, err := fake.converter.ConvertSidecar(t.Context(), root, rel, "subrip")
			if tc.ok && err != nil {
				t.Fatalf("ConvertSidecar() = %v, want a file at the cap to convert", err)
			}
			if !tc.ok {
				if !errors.Is(err, media.ErrSidecarTooLarge) {
					t.Errorf("ConvertSidecar() = %v, want ErrSidecarTooLarge", err)
				}
				if argv := fake.arguments(t); argv != nil {
					t.Errorf("ConvertSidecar() started ffmpeg with %v for a file past the cap", argv)
				}
			}
		})
	}
}

// TestConvertRefusesPaths covers the paths refused before any fork, and that
// no error names one. See scenario 11.
func TestConvertRefusesPaths(t *testing.T) {
	t.Parallel()

	root, rel := mediaFile(t, "Manitu.mp4", notMP4)
	tests := []struct {
		name  string
		root  string
		rel   string
		index int
		// trackOnly marks a refusal only ConvertTrack can make: a sidecar has
		// no stream index to be negative.
		trackOnly bool
	}{
		{name: "a relative library root", root: "library", rel: rel},
		{name: "a stored path that climbs out of its root", root: root, rel: "../" + rel},
		{name: "an absolute stored path", root: root, rel: filepath.Join(root, rel)},
		{name: "an empty stored path", root: root, rel: ""},
		{name: "a negative stream index", root: root, rel: rel, index: -1, trackOnly: true},
		{name: "a file that is not there", root: root, rel: "Nirgendwo.mp4"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: an error from each method the row reaches, no
			// recorded argv, and that no error names the root or the file.
			t.Parallel()

			fake := newFakeConvert(t, fakeOptions{stdout: cannedWebVTT})
			_, trackErr := fake.converter.ConvertTrack(t.Context(), tc.root, tc.rel, tc.index)
			errs := []error{trackErr}
			if !tc.trackOnly {
				_, sidecarErr := fake.converter.ConvertSidecar(t.Context(), tc.root, tc.rel, "subrip")
				errs = append(errs, sidecarErr)
			}
			for _, err := range errs {
				if err == nil {
					t.Fatalf("ConvertTrack()/ConvertSidecar() errors = %v, want every one refused", errs)
				}
				if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), "Manitu") {
					t.Errorf("error %q names the root or the file", err.Error())
				}
			}
			if argv := fake.arguments(t); argv != nil {
				t.Errorf("ffmpeg was started with %v, want no fork for a path the package cannot vouch for", argv)
			}
		})
	}
}

// TestWebVTTUnsupportedReason covers the codec verdict. See scenario 12.
func TestWebVTTUnsupportedReason(t *testing.T) {
	t.Parallel()

	tests := []struct {
		codec *string
		want  *string
	}{
		{codec: ptr("mov_text")},
		{codec: ptr("subrip")},
		{codec: ptr("webvtt")},
		{codec: ptr("ass")},
		{codec: ptr("ssa")},
		{codec: ptr("hdmv_pgs_subtitle"), want: ptr("unsupported subtitle codec: hdmv_pgs_subtitle")},
		{codec: ptr("dvd_subtitle"), want: ptr("unsupported subtitle codec: dvd_subtitle")},
		{codec: ptr("dvb_subtitle"), want: ptr("unsupported subtitle codec: dvb_subtitle")},
		// Closed captions convert through ffmpeg's cc_dec, which scenario 22 of
		// integration_test.go proves against a real c608 track (#636).
		{codec: ptr("eia_608")},
		{codec: ptr("something_else"), want: ptr("unsupported subtitle codec: something_else")},
		{codec: nil, want: ptr("unsupported subtitle codec: unknown")},
	}
	for _, tc := range tests {
		t.Run(show(tc.codec), func(t *testing.T) {
			// Attributes checked: the reason, nil told apart from text.
			t.Parallel()

			if got := media.WebVTTUnsupportedReason(tc.codec); !equal(got, tc.want) {
				t.Errorf("WebVTTUnsupportedReason(%s) = %s, want %s", show(tc.codec), show(got), show(tc.want))
			}
		})
	}
}

// TestNewSubtitleConverter covers construction and its self-check. See
// scenario 13.
func TestNewSubtitleConverter(t *testing.T) {
	t.Parallel()

	t.Run("a missing logger is refused", func(t *testing.T) {
		// Attributes checked: the error message and that no converter came back.
		t.Parallel()

		converter, err := media.NewSubtitleConverter(media.SubtitleConverterOptions{})
		if err == nil || !strings.Contains(err.Error(), "logger") {
			t.Errorf("NewSubtitleConverter() = %v, want an error naming the logger", err)
		}
		if converter != nil {
			t.Error("NewSubtitleConverter() returned a converter alongside the error")
		}
	})

	t.Run("a binary that is not there is reported as unavailable", func(t *testing.T) {
		// Attributes checked: that the error unwraps to ErrExtractUnavailable.
		t.Parallel()

		converter, err := media.NewSubtitleConverter(media.SubtitleConverterOptions{
			Binary: "ffmpeg-that-is-not-installed-9c1f", Logger: discardLogger(),
		})
		if !errors.Is(err, media.ErrExtractUnavailable) {
			t.Errorf("NewSubtitleConverter() = %v, want it to unwrap to ErrExtractUnavailable", err)
		}
		if converter != nil {
			t.Error("NewSubtitleConverter() returned a converter alongside the error")
		}
	})

	t.Run("a binary that rejects the self-check's run fails construction", func(t *testing.T) {
		// Attributes checked: ErrConvertArgvRejected, the binary's own
		// diagnostic in the message, and no converter.
		t.Parallel()

		binary := filepath.Join(t.TempDir(), "ffmpeg")
		script := "#!/bin/sh\necho \"Unknown encoder 'webvtt'\" >&2\nexit 1\n"
		if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
			t.Fatalf("staging the rejecting fake: %v", err)
		}

		converter, err := media.NewSubtitleConverter(media.SubtitleConverterOptions{Binary: binary, Logger: discardLogger()})
		if converter != nil {
			t.Error("NewSubtitleConverter() returned a converter alongside the error")
		}
		if !errors.Is(err, media.ErrConvertArgvRejected) {
			t.Errorf("NewSubtitleConverter() = %v, want it to unwrap to ErrConvertArgvRejected: an ffmpeg "+
				"built without the webvtt encoder would otherwise fail every conversion identically, one "+
				"warning per track per scan, for ever", err)
		}
		if err != nil && !strings.Contains(err.Error(), "Unknown encoder 'webvtt'") {
			t.Errorf("NewSubtitleConverter() = %v, want the message to carry the binary's own diagnostic", err)
		}
	})

	t.Run("a binary that accepts the self-check constructs and is reported", func(t *testing.T) {
		// Attributes checked: a nil error, Binary() against the staged path,
		// and the self-check's recorded argv.
		t.Parallel()

		binary, argvPath, _, _ := stageFakeBinary(t, "ffmpeg", fakeOptions{})
		converter, err := media.NewSubtitleConverter(media.SubtitleConverterOptions{Binary: binary, Logger: discardLogger()})
		if err != nil {
			t.Fatalf("NewSubtitleConverter() = %v, want nil: the fake exits 0 for any argv", err)
		}
		if got := converter.Binary(); got != binary {
			t.Errorf("Binary() = %q, want the path it was configured with, %q", got, binary)
		}

		// The self-check converts a staged SubRip file rather than a synthetic
		// frame: what has to be proven is the srt demuxer, the webvtt encoder
		// and the muxer, which a real ffmpeg built without any of them fails.
		got := recordedArguments(t, argvPath)
		if v := valueAfter(t, got, "-f"); v != "srt" {
			t.Errorf("the self-check ran with -f %q first, want srt", v)
		}
		if v := valueAfter(t, got, "-c:s"); v != "webvtt" {
			t.Errorf("the self-check ran with -c:s %q, want webvtt", v)
		}
		if v := valueAfter(t, got, "-i"); v != "/dev/fd/3" {
			t.Errorf("the self-check ran with -i %q, want the descriptor operand", v)
		}
	})
}
