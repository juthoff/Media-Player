// Tests for newProber and newThumbnailer, the two functions that resolve
// ffprobe and ffmpeg once at boot, for newSubtitleConverter, which builds on
// the second, and for what run does with each answer.
//
// The two are one subject rather than two. They make the same three-way
// decision, deliberately worded the same way in both places, and the whole
// point of the pair is that the two binaries are told apart from each other and
// that "not installed" is told apart from "installed and unusable":
//
//   - not there at all is a warning and a nil tool. A scan then fails, or
//     produces no pictures, and the server still browses and range-serves an
//     already-indexed library. Refusing to boot would turn a broken image into a
//     restart loop under the add-on supervisor.
//   - resolved but rejecting the argv this build requires is an error that stops
//     the boot. That is a machine fault every probe or extraction alike would
//     hit identically (#208, #324), and a scan run against it reads as a wave of
//     per-file refusals — which a rescan answers by deleting the library rather
//     than one title.
//   - resolved and usable is an info line naming the binary.
//
// newThumbnailer asks one question before any of those three, and newProber
// does not ask it at all: whether the signing key is long enough to sign with.
// Below the floor it answers nil and no error without resolving ffmpeg, and logs
// nothing, because every image id is keyed from that key (#352) and
// resolveSigningKey has already said why there are no thumbnails. Scenario 9
// pins that gate; every other ffmpeg scenario passes a usable key so it reaches
// the question it is about.
//
// newSubtitleConverter (#607) is the third, and asks none of those questions
// for itself: it rides on newThumbnailer's answer, so a nil thumbnailer is a nil
// converter with nothing logged, and only a resolved ffmpeg reaches the
// converter's own self-check — which refuses the boot, on the second bullet's
// terms, for a build that extracts frames but cannot convert subtitles.
// Scenarios 10 to 13 pin that.
//
// Placement note: this file is `package main`, which is forced rather than
// chosen — a main package cannot be imported, so an external test package in
// this directory could reach neither function. main_test.go records the same
// constraint for run.
//
// Nothing here calls t.Parallel, and that is load-bearing. Every scenario moves
// PATH, which is one process-wide value that exec.LookPath reads on every call,
// so a test replacing it while another resolved a binary would be a race with no
// lock to take — and testing refuses t.Setenv inside a parallel test for exactly
// that reason. t.Parallel's own contract is what makes the serial phase safe: a
// parallel test runs "with (and only with) other parallel tests", so TestRun has
// not begun its body while these are still in theirs. umask_test.go records the
// same argument for the process umask.
//
// The binaries are shell scripts rather than the real ffmpeg package, which is
// what makes every scenario deterministic and makes the suite runnable on a
// machine that has neither installed. A script that exits 0 satisfies all three
// of internal/media's self-checks — the argv check, the /dev/fd check, and the
// memory-ceiling check through internal/memlimit's trampoline, which TestMain
// already answers — and one that exits 1 fails the first of them.
//
// Scenarios:
//  1. a missing ffprobe is a warning and no prober — checks: the returned
//     *media.Prober is nil, the returned error is nil, the warning text, and
//     that the ready line was not logged
//  2. a missing ffmpeg is a warning and no thumbnailer — checks: the returned
//     *media.Thumbnailer is nil, the returned error is nil, the warning text,
//     and that the ready line was not logged
//  3. a resolved ffprobe is reported ready by path — checks: the returned error,
//     Prober.Binary(), and the info line and its ffprobe attribute
//  4. a resolved ffmpeg is reported ready by path and by cache — checks: the
//     returned error, Thumbnailer.Binary(), and the info line's ffmpeg and cache
//     attributes
//  5. an ffprobe that rejects this build's argv is an error, not a warning —
//     checks: that the error unwraps to media.ErrProbeArgvRejected, that no
//     prober came back, and that the not-found warning was not the one issued
//  6. an ffmpeg that rejects this build's argv is an error, not a warning —
//     checks: that the error unwraps to media.ErrExtractArgvRejected, that no
//     thumbnailer came back, and that the not-found warning was not the one
//     issued
//  7. run refuses to boot on an ffprobe it cannot use — checks: run's returned
//     error, that it unwraps to media.ErrProbeArgvRejected, and that the
//     listener was never bound
//  8. run refuses to boot on an ffmpeg it cannot use — checks: run's returned
//     error, that it unwraps to media.ErrExtractArgvRejected, and that the
//     listener was never bound
//  9. a signing key too short to sign with consults no ffmpeg — for an ffmpeg
//     that would pass and one that would fail its self-checks, checks: the
//     returned *media.Thumbnailer is nil, the returned error is nil, and that
//     neither the ready line nor the not-found warning was logged
//  10. no thumbnailer means no converter, said once — checks: that
//     newSubtitleConverter given a nil thumbnailer returns nil and nil without
//     resolving ffmpeg or logging anything, for a missing ffmpeg and for a
//     short key alike, since newThumbnailer has already said why (#607)
//  11. a resolved ffmpeg is reported ready to convert by path and by cache —
//     checks: the returned error, SubtitleConverter.Binary(), and the info
//     line's ffmpeg and cache attributes naming the subtitle directory
//  12. an ffmpeg that cannot convert subtitles is an error, not a warning —
//     checks: that the error unwraps to media.ErrConvertArgvRejected and that
//     no converter came back, for an ffmpeg a thumbnailer was built over
//  13. run refuses to boot on an ffmpeg that extracts but cannot convert —
//     checks: run's returned error, that it unwraps to
//     media.ErrConvertArgvRejected, and that the listener was never bound
//
// Out of scope:
//   - run booting with neither binary installed, which is what every other
//     scenario in main_test.go already does on a machine without ffmpeg and what
//     scenarios 1 and 2 pin the shape of directly.
//   - What a Prober or a Thumbnailer does once built. internal/media owns
//     probing, extraction and the self-checks themselves; this file owns the
//     answers cmd/mediaserver gives to their construction.
//   - run booting under a short signing key, and the warning that names the
//     withheld thumbnails. main_test.go and signingkey_test.go own those; this
//     file pins only newThumbnailer's own gate.
//   - The ErrProbeDescriptorUnusable and ErrProbeMemoryCeilingUnusable
//     rejections, and their extract-side twins. They reach newProber and
//     newThumbnailer through the same `case err != nil` arm scenarios 5 and 6
//     already enter, and staging one needs a binary that answers a probe
//     convincingly and then fails on a descriptor — which is internal/media's
//     own test surface, not this one's.
package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/config"
	"github.com/juthoff/Media-Player/server/internal/media"
)

// stubBinaries stages a directory holding one shell script per named binary,
// makes it the whole of PATH, and returns the directory.
//
// The body is the script's, so a caller decides per binary whether it succeeds
// or fails. `exit 0` is enough to satisfy all three of internal/media's
// self-checks: the argv check and the memory-ceiling check both look only at the
// exit status, and the descriptor check treats a clean run as proof the operand
// opened.
//
// The explicit Chmod after the write is not redundant. os.WriteFile applies the
// process umask to the mode it is given, and a runner whose umask cleared the
// execute bit would leave exec.LookPath reporting "not found" — which is
// scenario 1's staging, silently substituted for whichever scenario asked for
// this.
//
// PATH is replaced rather than prepended, so that a machine with the real ffmpeg
// package installed runs exactly the same scenarios as one without it.
func stubBinaries(t *testing.T, scripts map[string]string) string {
	t.Helper()

	dir := t.TempDir()
	for name, body := range scripts {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatalf("staging a stub %s: %v", name, err)
		}
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatalf("making the stub %s executable: %v", name, err)
		}
	}
	t.Setenv("PATH", dir)
	return dir
}

// TestNewProber covers how the command answers for ffprobe. See the file header
// for the scenario list and for why nothing here runs in parallel.
func TestNewProber(t *testing.T) {
	t.Run("a missing ffprobe is a warning and no prober", func(t *testing.T) {
		// Attributes checked: the returned prober, the returned error, the
		// warning text, and the absence of the ready line.
		stubBinaries(t, nil)
		logger, logged := signingKeyLogger()

		prober, err := newProber(t.Context(), logger, nil)

		if err != nil {
			t.Fatalf("newProber() = %v, want nil: refusing to boot over a missing ffmpeg package "+
				"would turn a broken image into a restart loop under the add-on supervisor", err)
		}
		if prober != nil {
			t.Errorf("newProber() returned a prober from a PATH with no ffprobe on it; "+
				"internal/scanner accepts a nil Prober precisely so a scan can report the absence "+
				"through the contract's failed state (%v)", prober.Binary())
		}
		got := logged.String()
		if want := "ffprobe was not found"; !strings.Contains(got, want) {
			t.Errorf("the log is %s, want it to mention %q", got, want)
		}
		if unwanted := "media inspection is ready"; strings.Contains(got, unwanted) {
			t.Errorf("the log is %s, want no %q line for a binary that was never resolved",
				got, unwanted)
		}
	})

	t.Run("a resolved ffprobe is reported ready by path", func(t *testing.T) {
		// Attributes checked: the returned error, Prober.Binary(), and the info
		// line and its ffprobe attribute.
		dir := stubBinaries(t, map[string]string{"ffprobe": "exit 0"})
		logger, logged := signingKeyLogger()

		prober, err := newProber(t.Context(), logger, nil)

		if err != nil {
			t.Fatalf("newProber() = %v, want a prober", err)
		}
		if prober == nil {
			t.Fatal("newProber() = nil, nil for an ffprobe that answers every self-check")
		}
		want := filepath.Join(dir, "ffprobe")
		if got := prober.Binary(); got != want {
			t.Errorf("Prober.Binary() = %q, want %q — the binary is resolved once at boot rather "+
				"than per file", got, want)
		}
		got := logged.String()
		if !strings.Contains(got, "media inspection is ready") || !strings.Contains(got, want) {
			t.Errorf("the log is %s, want it to record the resolved binary %q — which is what tells "+
				"an operator which ffprobe a scan will actually run", got, want)
		}
	})

	t.Run("an ffprobe that rejects this build's argv is an error, not a warning", func(t *testing.T) {
		// Attributes checked: that the error unwraps to
		// media.ErrProbeArgvRejected, that no prober came back, and that the
		// not-found warning was not the one issued.
		//
		// Unlike a missing binary, this is a resolved ffprobe this build cannot
		// use for every probe alike. Letting a scan run against it would misread
		// one machine fault as a wave of per-file refusals — and a rescan answers
		// that by deleting the library rather than one title (#208).
		stubBinaries(t, map[string]string{"ffprobe": "exit 1"})
		logger, logged := signingKeyLogger()

		prober, err := newProber(t.Context(), logger, nil)

		if !errors.Is(err, media.ErrProbeArgvRejected) {
			t.Fatalf("newProber() = %v, want an error unwrapping to media.ErrProbeArgvRejected", err)
		}
		if prober != nil {
			t.Error("newProber() returned both a prober and an error; a caller that ignored the " +
				"error would scan against a binary this build cannot use")
		}
		if unwanted := "ffprobe was not found"; strings.Contains(logged.String(), unwanted) {
			t.Errorf("the log is %s, want no %q line: the binary was found, and telling an "+
				"operator to install ffmpeg would send them to the wrong place",
				logged.String(), unwanted)
		}
	})
}

// TestNewThumbnailer covers how the command answers for ffmpeg — the same three
// decisions newProber makes, for the milder case, behind the signing-key gate
// newProber does not have. See the file header.
func TestNewThumbnailer(t *testing.T) {
	// The configuration is only read for the cache directory the ready line
	// carries, so one value serves every scenario below.
	cfg := config.Defaults()
	cfg.Data.Dir = filepath.Join(t.TempDir(), "data")
	// usableKey clears streaming.MinSigningKeyBytes, so every scenario but the
	// last reaches the ffmpeg question it is about.
	usableKey := []byte(storedSigningKey)

	t.Run("a missing ffmpeg is a warning and no thumbnailer", func(t *testing.T) {
		// Attributes checked: the returned thumbnailer, the returned error, the
		// warning text, and the absence of the ready line.
		stubBinaries(t, nil)
		logger, logged := signingKeyLogger()

		thumbnailer, err := newThumbnailer(t.Context(), logger, cfg, usableKey)

		if err != nil {
			t.Fatalf("newThumbnailer() = %v, want nil: a missing ffmpeg costs a scan its pictures "+
				"and nothing else, and a household with an indexed library can still watch it", err)
		}
		if thumbnailer != nil {
			t.Errorf("newThumbnailer() returned a thumbnailer from a PATH with no ffmpeg on it (%v)",
				thumbnailer.Binary())
		}
		got := logged.String()
		if want := "ffmpeg was not found"; !strings.Contains(got, want) {
			t.Errorf("the log is %s, want it to mention %q", got, want)
		}
		if unwanted := "thumbnail extraction is ready"; strings.Contains(got, unwanted) {
			t.Errorf("the log is %s, want no %q line for a binary that was never resolved",
				got, unwanted)
		}
	})

	t.Run("a resolved ffmpeg is reported ready by path and by cache", func(t *testing.T) {
		// Attributes checked: the returned error, Thumbnailer.Binary(), and the
		// info line's ffmpeg and cache attributes.
		dir := stubBinaries(t, map[string]string{"ffmpeg": "exit 0"})
		logger, logged := signingKeyLogger()

		thumbnailer, err := newThumbnailer(t.Context(), logger, cfg, usableKey)

		if err != nil {
			t.Fatalf("newThumbnailer() = %v, want a thumbnailer", err)
		}
		if thumbnailer == nil {
			t.Fatal("newThumbnailer() = nil, nil for an ffmpeg that answers every self-check")
		}
		want := filepath.Join(dir, "ffmpeg")
		if got := thumbnailer.Binary(); got != want {
			t.Errorf("Thumbnailer.Binary() = %q, want %q", got, want)
		}
		got := logged.String()
		if !strings.Contains(got, "thumbnail extraction is ready") || !strings.Contains(got, want) {
			t.Errorf("the log is %s, want it to record the resolved binary %q", got, want)
		}
		// The cache is on the server's own disk rather than on the NAS, and the
		// line is where an operator finds out which directory that is.
		if !strings.Contains(got, cfg.ThumbnailDir()) {
			t.Errorf("the log is %s, want it to name the cache directory %s",
				got, cfg.ThumbnailDir())
		}
	})

	t.Run("an ffmpeg that rejects this build's argv is an error, not a warning", func(t *testing.T) {
		// Attributes checked: that the error unwraps to
		// media.ErrExtractArgvRejected, that no thumbnailer came back, and that
		// the not-found warning was not the one issued.
		stubBinaries(t, map[string]string{"ffmpeg": "exit 1"})
		logger, logged := signingKeyLogger()

		thumbnailer, err := newThumbnailer(t.Context(), logger, cfg, usableKey)

		if !errors.Is(err, media.ErrExtractArgvRejected) {
			t.Fatalf("newThumbnailer() = %v, want an error unwrapping to media.ErrExtractArgvRejected",
				err)
		}
		if thumbnailer != nil {
			t.Error("newThumbnailer() returned both a thumbnailer and an error; the scan would " +
				"discover the fault silently, one warning per file forever")
		}
		if unwanted := "ffmpeg was not found"; strings.Contains(logged.String(), unwanted) {
			t.Errorf("the log is %s, want no %q line: the binary was found", logged.String(), unwanted)
		}
	})

	t.Run("a signing key too short to sign with consults no ffmpeg", func(t *testing.T) {
		// Every image id is keyed from the signing key and appears in every list
		// response, so one minted under a short key is an offline oracle for it
		// (#352). The rows differ only in whether ffmpeg would pass its
		// self-checks: the `exit 1` one would otherwise be ErrExtractArgvRejected,
		// so a nil error there is what proves ffmpeg was never run.
		tests := []struct {
			name   string
			script string
		}{
			{name: "with a usable ffmpeg", script: "exit 0"},
			{name: "with an ffmpeg this build cannot use", script: "exit 1"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the returned thumbnailer, the returned error,
				// and the absence of both the ready line and the not-found warning.
				stubBinaries(t, map[string]string{"ffmpeg": tc.script})
				logger, logged := signingKeyLogger()

				thumbnailer, err := newThumbnailer(t.Context(), logger, cfg, []byte(shortStoredKey))

				if err != nil {
					t.Fatalf("newThumbnailer() = %v, want nil: a short key already costs the "+
						"household its playback, and ffmpeg was not to be consulted at all", err)
				}
				if thumbnailer != nil {
					t.Errorf("newThumbnailer() returned a thumbnailer (%v) under a signing key too "+
						"short to sign with; every id it led to would be a guessing oracle for the key",
						thumbnailer.Binary())
				}
				// resolveSigningKey has already said why there are no thumbnails;
				// either of these lines would tell the operator something else.
				got := logged.String()
				for _, unwanted := range []string{"thumbnail extraction is ready", "ffmpeg was not found"} {
					if strings.Contains(got, unwanted) {
						t.Errorf("the log is %s, want no %q line", got, unwanted)
					}
				}
			})
		}
	})
}

// TestNewSubtitleConverter covers how the command answers for the subtitle
// conversion, which rides on the thumbnailer's answer: no thumbnailer, no
// converter and nothing more said. See scenarios 10 to 12 in the file header.
func TestNewSubtitleConverter(t *testing.T) {
	cfg := config.Defaults()
	cfg.Data.Dir = filepath.Join(t.TempDir(), "data")

	t.Run("no thumbnailer means no converter, said once", func(t *testing.T) {
		// Attributes checked: the returned converter and error, and that the
		// log gained nothing, for the two ways a boot ends up without a
		// thumbnailer.
		for name, scripts := range map[string]map[string]string{
			"a missing ffmpeg":                   nil,
			"a usable ffmpeg behind a short key": {"ffmpeg": "exit 0"},
		} {
			t.Run(name, func(t *testing.T) {
				stubBinaries(t, scripts)
				logger, logged := signingKeyLogger()

				converter, err := newSubtitleConverter(t.Context(), logger, cfg, nil)

				if err != nil || converter != nil {
					t.Fatalf("newSubtitleConverter(nil thumbnailer) = %v, %v; want nil, nil", converter, err)
				}
				if got := logged.String(); got != "" {
					t.Errorf("the log is %s, want nothing: newThumbnailer has already said why there is no ffmpeg to use", got)
				}
			})
		}
	})

	t.Run("a resolved ffmpeg is reported ready to convert by path and by cache", func(t *testing.T) {
		// Attributes checked: the returned error, SubtitleConverter.Binary(),
		// and the info line's ffmpeg and cache attributes.
		dir := stubBinaries(t, map[string]string{"ffmpeg": "exit 0"})
		logger, logged := signingKeyLogger()
		thumbnailer, err := newThumbnailer(t.Context(), logger, cfg, []byte(storedSigningKey))
		if err != nil || thumbnailer == nil {
			t.Fatalf("newThumbnailer() = %v, %v; want a thumbnailer over the stub", thumbnailer, err)
		}

		converter, err := newSubtitleConverter(t.Context(), logger, cfg, thumbnailer)

		if err != nil {
			t.Fatalf("newSubtitleConverter() = %v, want a converter", err)
		}
		if converter == nil {
			t.Fatal("newSubtitleConverter() = nil, nil for an ffmpeg that answers every self-check")
		}
		want := filepath.Join(dir, "ffmpeg")
		if got := converter.Binary(); got != want {
			t.Errorf("SubtitleConverter.Binary() = %q, want %q", got, want)
		}
		got := logged.String()
		if !strings.Contains(got, "subtitle conversion is ready") || !strings.Contains(got, want) {
			t.Errorf("the log is %s, want it to record the resolved binary %q as ready to convert", got, want)
		}
		if !strings.Contains(got, cfg.SubtitleDir()) {
			t.Errorf("the log is %s, want it to name the subtitle cache directory %s", got, cfg.SubtitleDir())
		}
	})

	t.Run("an ffmpeg that cannot convert subtitles is an error, not a warning", func(t *testing.T) {
		// Attributes checked: that the error unwraps to
		// media.ErrConvertArgvRejected and that no converter came back.
		//
		// The thumbnailer is built with its checks skipped, because an ffmpeg
		// that fails every run never gets as far as the converter through run;
		// what is under test is the converter's own answer to such a binary.
		dir := stubBinaries(t, map[string]string{"ffmpeg": "exit 1"})
		quiet, _ := signingKeyLogger()
		thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{
			Binary: filepath.Join(dir, "ffmpeg"), Logger: quiet, SkipArgvSelfCheck: true,
		})
		if err != nil {
			t.Fatalf("media.NewThumbnailer() with checks skipped = %v, want a thumbnailer", err)
		}
		logger, logged := signingKeyLogger()

		converter, err := newSubtitleConverter(t.Context(), logger, cfg, thumbnailer)

		if !errors.Is(err, media.ErrConvertArgvRejected) {
			t.Fatalf("newSubtitleConverter() = %v, want an error unwrapping to media.ErrConvertArgvRejected", err)
		}
		if converter != nil {
			t.Error("newSubtitleConverter() returned both a converter and an error; every conversion " +
				"would fail identically, one warning per track per scan")
		}
		if unwanted := "subtitle conversion is ready"; strings.Contains(logged.String(), unwanted) {
			t.Errorf("the log is %s, want no %q line for a binary that was refused", logged.String(), unwanted)
		}
	})
}

// TestRunRefusesAnUnusableBinary covers what run does with the error half of
// each answer above: it stops the boot, before anything has announced that the
// server is up. See scenarios 7, 8 and 13 in the file header.
func TestRunRefusesAnUnusableBinary(t *testing.T) {
	tests := []struct {
		name string
		// scripts is the whole of PATH for the scenario. The ffprobe row leaves
		// ffmpeg out entirely, because newProber runs first and nothing should
		// reach the ffmpeg question at all.
		scripts map[string]string
		want    error
	}{
		{
			name:    "an ffprobe this build cannot use",
			scripts: map[string]string{"ffprobe": "exit 1"},
			want:    media.ErrProbeArgvRejected,
		},
		{
			name: "an ffmpeg this build cannot use",
			// A working ffprobe is the staging rather than the subject: the
			// thumbnail question is only asked once the probe question has been
			// answered, so this row is the one that proves the two are resolved
			// separately rather than together. It also rests on run generating a
			// usable key when none is configured: under a short one newThumbnailer
			// never runs ffmpeg, and this row would boot instead of failing.
			scripts: map[string]string{"ffprobe": "exit 0", "ffmpeg": "exit 1"},
			want:    media.ErrExtractArgvRejected,
		},
		{
			name: "an ffmpeg that extracts but cannot convert subtitles",
			// An ffmpeg that answers every thumbnail self-check and refuses the
			// one run that names the webvtt encoder — a build without it. The
			// converter's own check is what has to catch that, after the
			// thumbnailer has been built over the same binary (#607).
			scripts: map[string]string{"ffprobe": "exit 0",
				"ffmpeg": "case \"$*\" in *webvtt*) exit 1;; esac\nexit 0"},
			want: media.ErrConvertArgvRejected,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: run's returned error, the sentinel it unwraps
			// to, and that ready was never called.
			stubBinaries(t, tc.scripts)

			var stdout, stderr syncBuffer
			err := run(t.Context(),
				[]string{"--http-addr", "127.0.0.1:0", "--data-dir", filepath.Join(t.TempDir(), "data")},
				noEnv, &stdout, &stderr, func(net.Addr) {
					t.Error("the listener was bound despite a binary this build cannot use; the " +
						"add-on supervisor would see a healthy process that fails every scan")
				})

			if !errors.Is(err, tc.want) {
				t.Fatalf("run() = %v, want an error unwrapping to %v (stderr: %s)",
					err, tc.want, stderr.String())
			}
		})
	}
}
