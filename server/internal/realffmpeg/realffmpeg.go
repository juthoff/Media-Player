// Package realffmpeg holds the fixtures tests share when they run the real
// ffmpeg and ffprobe rather than a stand-in: the skip gates that decide whether
// such a test can mean anything on this machine, and the files it encodes.
//
// It is test support in the way net/http/httptest is: an ordinary package so
// that tests in several packages can share it, imported only from _test.go
// files and never from code the server ships. Stand-in executables live in
// internal/fakeexec instead; nothing here fakes a binary.
//
// The gates are linux-only because the memory ceiling these fixtures exist for
// is RLIMIT_AS, which enforces only there (see internal/memlimit's package
// comment for why darwin's Setrlimit(RLIMIT_AS, …) cannot).
package realffmpeg

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// listingTimeout bounds the one ffmpeg -encoders run per test binary. It runs
// outside any test's context, so a hung ffmpeg would otherwise hang the whole
// binary.
const listingTimeout = 30 * time.Second

// ffmpegEncoders returns ffmpeg's encoder listing, read once per test binary,
// or "" when ffmpeg fails to print it.
var ffmpegEncoders = sync.OnceValue(func() string {
	ctx, cancel := context.WithTimeout(context.Background(), listingTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-encoders").Output()
	if err != nil {
		return ""
	}
	return string(out)
})

// RequireLinux skips the calling test unless it runs on linux, where RLIMIT_AS
// is enforced, with both ffmpeg and ffprobe on PATH.
func RequireLinux(t *testing.T) {
	t.Helper()

	if runtime.GOOS != "linux" {
		t.Skip("skipping: the memory-limit trampoline only enforces on linux")
	}
	for _, binary := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skipf("skipping: %s is not on PATH", binary)
		}
	}
}

// RequireLinuxX264 is RequireLinux for a test that encodes H.264, as
// EncodeFontsMatroska does: it also skips unless this ffmpeg carries libx264,
// a build-time option rather than a guarantee. The listing pads each encoder
// name with spaces, so matching on the padded name keeps libx264rgb from
// answering for it.
func RequireLinuxX264(t *testing.T) {
	t.Helper()

	RequireLinux(t)
	if !strings.Contains(ffmpegEncoders(), " libx264 ") {
		t.Skip("skipping: this ffmpeg was built without libx264")
	}
}

// fontCount and fontBytes size EncodeFontsMatroska's attachments: five files
// of ten mebibytes, fifty in all, the way an anime release carries its
// typesetting.
const (
	// fontCount is how many font files are attached.
	fontCount = 5
	// fontBytes is the size of each attached font.
	fontBytes = 10 << 20
)

// EncodeFontsMatroska writes to path a two-second 1080p H.264/AAC Matroska
// carrying fifty mebibytes of attached fonts. The matroska demuxer reads every
// attachment into memory while it opens the file, so ffprobe's header read of
// it needs far more address space than its start-up does. A build that cannot
// produce it skips the test rather than failing it.
func EncodeFontsMatroska(t *testing.T, path string) {
	t.Helper()

	fonts := t.TempDir()
	font := make([]byte, fontBytes)
	for i := range font {
		font[i] = byte(i * 7)
	}
	args := []string{
		"-nostdin", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=24:duration=2",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-map", "0:v", "-map", "1:a",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac",
	}
	for i := range fontCount {
		fontPath := filepath.Join(fonts, fmt.Sprintf("Schrift%d.ttf", i))
		if err := os.WriteFile(fontPath, font, 0o600); err != nil {
			t.Fatalf("writing attachment %d: %v", i, err)
		}
		args = append(args, "-attach", fontPath,
			fmt.Sprintf("-metadata:s:t:%d", i), "mimetype=application/x-truetype-font")
	}
	args = append(args, path)

	cmd := exec.CommandContext(t.Context(), "ffmpeg", args...)
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	if err := cmd.Run(); err != nil {
		t.Skipf("skipping: this ffmpeg could not produce the fixture (%v): %s", err, diagnostics.String())
	}
}
