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
//     argv in full and in order, that -ss precedes -i, and that the offset is a
//     tenth of the runtime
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
//
// The numbering continues probe_test.go's and probe_unix_test.go's, because the
// package's scenarios are one list however many files they live in.
//
// Out of scope:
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
	"os"
	"path/filepath"
	"slices"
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
}

// newFakeExtract stands ffmpeg up as a shell script and returns a Thumbnailer
// that runs it.
func newFakeExtract(t *testing.T, opts fakeOptions) *fakeExtract {
	t.Helper()

	binaryPath, argvPath := stageFakeBinary(t, "ffmpeg", opts)

	logger := opts.logger
	if logger == nil {
		logger = discardLogger()
	}
	thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{
		Binary: binaryPath, Timeout: opts.timeout, Logger: logger,
	})
	if err != nil {
		t.Fatalf("NewThumbnailer() with the fake ffmpeg = %v, want nil", err)
	}
	return &fakeExtract{thumbnailer: thumbnailer, argvPath: argvPath}
}

// arguments returns the argv the fake recorded, and nil when the fake never ran.
func (f *fakeExtract) arguments(t *testing.T) []string {
	t.Helper()

	return recordedArguments(t, f.argvPath)
}

// TestExtractArguments covers how ffmpeg is invoked. See scenario 11 in the file
// header.
func TestExtractArguments(t *testing.T) {
	// Attributes checked: the recorded argv in full and in order, the position of
	// -ss relative to -i, and the seek offset against a tenth of the runtime.
	t.Parallel()

	fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
	root, rel := mediaFile(t, "Der Schuh des Manitu.mp4", notMP4)
	if _, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime); err != nil {
		t.Fatalf("Extract() = %v, want an extraction that ran to completion", err)
	}

	// PINNED DELIBERATELY. These flags are what ThumbnailRecipe stands for, and a
	// cached image's identifier is derived from that recipe — so a change to this
	// list that leaves the recipe alone means every household keeps serving frames
	// produced by the old one, for ever, with nothing to tell the two apart.
	// Changing this expectation means bumping media.ThumbnailRecipe in the same
	// commit.
	want := []string{
		// Not merely quiet: ffmpeg prints a build banner to stderr at the default
		// level, and any stderr at all is logged as a warning — one per file.
		"-hide_banner",
		"-v", "error",
		"-nostdin",
		// ffprobe picks a demuxer by content, so a file whose bytes are a playlist
		// would otherwise make the Pi fetch an attacker-chosen host on every scan.
		"-protocol_whitelist", "file",
		"-format_whitelist", "mov,mp4,m4a,3gp,3g2,mj2",
		// Before -i, which is the difference between one seek and reading a
		// gigabyte across SMB to throw it away. Asserted again below, by position,
		// so that a reordering shows up as the thing it is rather than as a diff.
		"-ss", defaultOffset,
		"-i", filepath.Join(root, rel),
		"-map", "0:V:0",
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
}

// TestExtractFrame covers a successful extraction. See scenario 12 in the file
// header.
func TestExtractFrame(t *testing.T) {
	// Attributes checked: the returned bytes against the fake's canned JPEG, and
	// that a second extraction is not handed the same backing array.
	t.Parallel()

	fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
	root, rel := mediaFile(t, "Der Schuh des Manitu.mp4", notMP4)

	image, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime)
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
	second, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime)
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

			image, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime)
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

	if _, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime); !errors.Is(err, media.ErrExtractTooLarge) {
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

	_, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime)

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

	_, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime)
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

		_, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime)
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

		_, err := fake.thumbnailer.Extract(ctx, root, rel, defaultRuntime)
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

		_, err := fake.thumbnailer.Extract(ctx, root, rel, defaultRuntime)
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

			image, err := fake.thumbnailer.Extract(t.Context(), root, rel, tc.duration)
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
		binaryPath, _ := stageFakeBinary(t, "ffmpeg", fakeOptions{stdout: cannedJPEG})
		thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{
			Binary: binaryPath, Logger: discardLogger(),
		})
		if err != nil {
			t.Fatalf("NewThumbnailer() with an explicit path = %v, want nil", err)
		}
		if got := thumbnailer.Binary(); got != binaryPath {
			t.Errorf("Binary() = %q, want the path it was configured with, %q", got, binaryPath)
		}

		// A bare name is what the add-on image actually configures. Any executable
		// on PATH proves the resolution; sh is the one this suite already needs.
		onPath, err := media.NewThumbnailer(media.ThumbnailOptions{Binary: "sh", Logger: discardLogger()})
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
			filepath.Join("library", "Filme"), "Manitu.mp4", defaultRuntime)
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
				_, err := fake.thumbnailer.Extract(t.Context(), root, tc.relPath, defaultRuntime)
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

	t.Run("a file that is not there is reported without naming it", func(t *testing.T) {
		// Attributes checked: that the error unwraps to fs.ErrNotExist rather than
		// surfacing as an opaque exit status, and that its text contains neither
		// the directory nor the file name.
		t.Parallel()

		fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
		dir := t.TempDir()

		_, err := fake.thumbnailer.Extract(t.Context(), dir, "gone/Manitu.mp4", defaultRuntime)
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
			_, err := fake.thumbnailer.Extract(t.Context(), root, rel, tc.duration)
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
