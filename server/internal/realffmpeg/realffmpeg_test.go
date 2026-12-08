// Tests for internal/realffmpeg, the test-support package that gates a test on
// a real ffmpeg and ffprobe and encodes the fixtures internal/media and
// internal/scanner share (#746).
//
// Scenarios:
//
//	A. EncodeFontsMatroska writes a file at path that ffprobe reads as exactly
//	   five attachment streams, one video stream and one audio stream — checks
//	   the count of each codec_type ffprobe reports for the written file (runs
//	   wherever ffmpeg and ffprobe are on PATH, darwin included)
//	B. on a GOOS other than linux, RequireLinux and RequireLinuxX264 each skip
//	   the calling test — checks t.Skipped() of a subtest that called each one
//	C. on linux with ffmpeg and ffprobe on PATH, RequireLinux does not skip the
//	   calling test — checks t.Skipped() of a subtest that called it
//	D. RequireEncoder skips the calling test for an encoder no ffmpeg build
//	   carries — checks t.Skipped() of a subtest that called it (runs anywhere:
//	   without ffmpeg the listing is empty and it skips too)
//	E. with ffmpeg on PATH, RequireEncoder does not skip for rawvideo, an
//	   encoder native to every build — checks t.Skipped() of a subtest that
//	   called it (#753)
//
// Out of scope:
//   - RequireLinuxX264 not skipping on a linux host whose ffmpeg lists
//     libx264: the only oracle for "lists libx264" is the same
//     `ffmpeg -encoders` parse the helper performs, so the test would restate
//     the implementation rather than check it.
//   - EncodeFontsMatroska skipping on an ffmpeg failure: forcing ffmpeg to fail
//     needs a fake on PATH, and t.Setenv rules out the parallelism the
//     package's callers rely on; the skip message is diagnostic only.
//   - The exact attachment sizes and the two-second duration: the scanner's
//     memory-ceiling scenario that consumes the fixture is what depends on the
//     size, and it asserts on the outcome that size produces.
package realffmpeg_test

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/realffmpeg"
)

// requireTools skips t unless both ffmpeg and ffprobe are on PATH, without any
// condition on GOOS, so that scenario A also runs on a darwin workstation.
func requireTools(t *testing.T) {
	t.Helper()

	for _, binary := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skipf("skipping: %s is not on PATH", binary)
		}
	}
}

// skippedBy runs require inside a fresh subtest named name and reports whether
// that subtest ended skipped. The subtest records t.Skipped() in a deferred
// call, so the record is taken even when require ends it through t.Skip's
// runtime.Goexit.
func skippedBy(t *testing.T, name string, require func(*testing.T)) bool {
	t.Helper()

	skipped := false
	t.Run(name, func(t *testing.T) {
		defer func() { skipped = t.Skipped() }()
		require(t)
	})
	return skipped
}

// TestEncodeFontsMatroskaStreams covers scenario A in the file header.
func TestEncodeFontsMatroskaStreams(t *testing.T) {
	t.Parallel()
	requireTools(t)

	// cases lists the files to encode and the stream counts ffprobe must find.
	cases := []struct {
		// name is the subtest name.
		name string
		// file is the base name written under a fresh temp dir.
		file string
		// want maps each ffprobe codec_type to how many streams carry it.
		want map[string]int
	}{
		{
			name: "five fonts, one video, one audio",
			file: "fonts.mkv",
			want: map[string]int{"attachment": 5, "video": 1, "audio": 1},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), tc.file)

			realffmpeg.EncodeFontsMatroska(t, path)

			cmd := exec.CommandContext(t.Context(), "ffprobe", "-v", "error",
				"-show_entries", "stream=codec_type", "-of", "csv=p=0", path)
			var diagnostics bytes.Buffer
			cmd.Stderr = &diagnostics
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("ffprobe %s: %v: %s", path, err, diagnostics.String())
			}

			got := map[string]int{}
			for line := range strings.FieldsSeq(string(out)) {
				got[strings.TrimSpace(line)]++
			}
			if len(got) != len(tc.want) {
				t.Errorf("codec_type counts = %v, want %v", got, tc.want)
			}
			for codecType, n := range tc.want {
				if got[codecType] != n {
					t.Errorf("%s streams = %d, want %d (all counts: %v)", codecType, got[codecType], n, got)
				}
			}
		})
	}
}

// TestRequireSkipsOffLinux covers scenario B in the file header.
func TestRequireSkipsOffLinux(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("skipping: this scenario checks the gate on a GOOS other than linux")
	}

	// cases lists the gates that must skip off linux.
	cases := []struct {
		// name is the subtest name.
		name string
		// require is the gate under test.
		require func(*testing.T)
	}{
		{name: "RequireLinux", require: realffmpeg.RequireLinux},
		{name: "RequireLinuxX264", require: realffmpeg.RequireLinuxX264},
	}

	for _, tc := range cases {
		if !skippedBy(t, tc.name, tc.require) {
			t.Errorf("%s did not skip on GOOS %s", tc.name, runtime.GOOS)
		}
	}
}

// TestRequireEncoder covers scenarios D and E in the file header.
func TestRequireEncoder(t *testing.T) {
	t.Run("an encoder no build carries skips", func(t *testing.T) {
		if !skippedBy(t, "RequireEncoder", func(t *testing.T) {
			realffmpeg.RequireEncoder(t, "no-such-encoder")
		}) {
			t.Error("RequireEncoder(no-such-encoder) did not skip")
		}
	})

	t.Run("a native encoder is admitted", func(t *testing.T) {
		if _, err := exec.LookPath("ffmpeg"); err != nil {
			t.Skip("skipping: ffmpeg is not on PATH")
		}
		if skippedBy(t, "RequireEncoder", func(t *testing.T) {
			realffmpeg.RequireEncoder(t, "rawvideo")
		}) {
			t.Error("RequireEncoder(rawvideo) skipped with ffmpeg on PATH")
		}
	})
}

// TestRequireLinuxAdmitsLinuxWithTools covers scenario C in the file header.
func TestRequireLinuxAdmitsLinuxWithTools(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skipf("skipping: this scenario checks the gate on linux; GOOS is %s", runtime.GOOS)
	}
	requireTools(t)

	// cases lists the gates that must let a linux host with both tools through.
	cases := []struct {
		// name is the subtest name.
		name string
		// require is the gate under test.
		require func(*testing.T)
	}{
		{name: "RequireLinux", require: realffmpeg.RequireLinux},
	}

	for _, tc := range cases {
		if skippedBy(t, tc.name, tc.require) {
			t.Errorf("%s skipped on linux with ffmpeg and ffprobe on PATH", tc.name)
		}
	}
}
