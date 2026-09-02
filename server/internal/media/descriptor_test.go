// Tests for the descriptor internal/media hands ffprobe and ffmpeg in place of
// the file's own path (#95).
//
// probe_test.go and thumbnail_test.go pin the string that reaches the argv —
// "--", "/dev/fd/3" for a probe, "-i", "/dev/fd/3" for an extraction — and a
// pinned string is a statement about spelling, not about what the child can do
// with it. integration_test.go's scenarios 13 and 14 make the behavioural claim
// against real binaries, and they skip on a machine with no ffmpeg installed.
// What is left over, and what these scenarios own, is the wiring underneath the
// string: that cmd.ExtraFiles really does place the descriptor openInRoot
// verified where the argument says it is, and that it is still there once the
// memory-limit trampoline has re-exec'd in between.
//
// The trampoline half is the part nothing else covers at all. #212's own
// scenarios prove the argv survives Dispatch; none of them prove an inherited
// descriptor does, and the two real-binary substitution scenarios never take
// the trampoline path — TestIntegrationMemoryLimit* skips off linux, and the
// trampoline enforces nothing there in any case. A fake is the right tool for
// exactly that reason: it runs everywhere the suite does.
//
// The fake reads whatever its own input operand names rather than a canned
// file (fakeOptions.echoInput, in media_test.go), so the file staged on disk is
// the fixture in both directions: its bytes are the ffprobe document one
// scenario decodes, and the JPEG the other one gets back. A run whose
// descriptor never arrived prints nothing at all, which is what makes each
// assertion falsifiable — Probe reports ErrMalformedOutput and Extract reports
// ErrNoFrame, neither of which this file's expectations can be satisfied by.
//
// Package media_test: see media_test.go, which holds the fake and the helpers.
//
// Scenarios:
//  25. the operand Probe puts in ffprobe's argv opens, inside the child, the
//     very file this package verified — checks: Info.Container, decoded from a
//     document that could only have been read back through that operand, with
//     the trampoline disabled and with it in play
//  26. the same for Extract — checks: the returned frame byte for byte against
//     the file's own contents, likewise on both paths. #95 names this the
//     worse of the two consequences, because a frame read from the wrong bytes
//     is cached under the right file's identifier
//  27. a probe diagnostic is still attributed to the file in the log, even
//     though ffprobe's own stderr line now names only probeDescriptorPath —
//     checks: the log line names the root and the file, ProbeError.ExitCode/
//     .Code/.Message, and that Error() names neither
//  28. the same for an extraction — checks: the log line, ExtractError.ExitCode,
//     and that Error() names neither
//
// The numbering continues thumbnail_test.go's, because the package's scenarios
// are one list however many files they live in.
//
// Out of scope:
//   - Whether /dev/fd is present at all. It is a property of the platform
//     rather than of this package — a symlink to /proc/self/fd on linux, an
//     fdescfs mount on darwin, and TestMain skips the whole package on the one
//     GOOS that has neither. A machine missing it fails these scenarios
//     honestly, which is the right outcome: the shipped code would not work
//     there either.
//   - Which offset the child starts reading at. The fixtures here are read
//     whole from the front, and probeDescriptorPath's own comment is where the
//     independent-file-description argument lives.
//   - Everything the child does with the bytes. The fake decodes nothing;
//     integration_test.go is where a real decoder is asked.
package media_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// descriptorLimit is the ceiling the trampoline rows below are built with.
//
// Any nonzero value would do: what these scenarios exercise is the extra exec
// hop a nonzero MemoryLimit puts in front of the real binary, not the bound
// itself, which memlimit applies on linux only and which nothing here runs
// close to. Sixty-four mebibytes is the same figure memorylimit_test.go uses
// for the same reason.
const descriptorLimit = 64 << 20

// descriptorPaths is the table both scenarios below run: the direct exec every
// caller that asks for no memory bound gets, and the trampoline hop
// cmd/mediaserver's own Prober and Thumbnailer take.
var descriptorPaths = []struct {
	// name says which of the two execs the row is about.
	name string
	// memoryLimit is Options.MemoryLimit or ThumbnailOptions.MemoryLimit. Zero
	// disables the trampoline entirely rather than selecting a default.
	memoryLimit uint64
}{
	{
		name:        "run directly, which is what an unset MemoryLimit gets",
		memoryLimit: 0,
	},
	{
		// The hop nothing else proves a descriptor survives. Dispatch replaces
		// its own process image with execve rather than forking, so fd 3 is
		// expected to arrive untouched — expected being the whole point of
		// asking.
		name:        "run through the memory-limit trampoline, which re-execs in place first",
		memoryLimit: descriptorLimit,
	},
}

// TestProbeReadsTheDescriptorItNamed covers the operand ffprobe is given. See
// scenario 25 in the file header.
func TestProbeReadsTheDescriptorItNamed(t *testing.T) {
	t.Parallel()

	for _, tc := range descriptorPaths {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: Info.Container, against a fake that printed
			// nothing but what its own input operand resolved to.
			t.Parallel()

			// No canned stdout at all: with echoInput set, the only bytes this
			// fake can print are the ones it reads through the operand Probe
			// gave it. A build that stopped populating cmd.ExtraFiles leaves it
			// with an operand it cannot open, an empty stdout, and an
			// ErrMalformedOutput below rather than a container.
			fake := newFake(t, fakeOptions{echoInput: true})
			prober := fake.prober
			if tc.memoryLimit > 0 {
				var err error
				prober, err = media.NewForTest(media.Options{
					Binary:      fake.prober.Binary(),
					Logger:      discardLogger(),
					MemoryLimit: tc.memoryLimit,
				})
				if err != nil {
					t.Fatalf("NewForTest() = %v, want a Prober: the fake was resolved a moment ago", err)
				}
			}

			// The document is the file's own contents, which is what makes the
			// assertion below a statement about which bytes the child reached.
			// It is not an MP4, so the box walk finds no layout and Faststart
			// stays nil — this scenario is about the descriptor, and
			// faststart_test.go owns that walk.
			root, rel := mediaFile(t, "Manitu.mp4", []byte(minimalMP4JSON))

			info, err := prober.Probe(t.Context(), root, rel)
			if err != nil {
				t.Fatalf("Probe() = %v, want a probe that ran to completion — the fake prints "+
					"what its input operand names and nothing else, so an error here means the "+
					"child could not open the descriptor the argv pointed it at", err)
			}
			if got, want := show(info.Container), "mp4"; got != want {
				t.Errorf("Info.Container = %s, want %s — the document this was decoded from is the "+
					"staged file's own contents, reachable only through the descriptor "+
					"cmd.ExtraFiles handed the child at fd 3", got, want)
			}
		})
	}
}

// TestExtractReadsTheDescriptorItNamed covers the operand ffmpeg is given. See
// scenario 26 in the file header.
func TestExtractReadsTheDescriptorItNamed(t *testing.T) {
	t.Parallel()

	for _, tc := range descriptorPaths {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the bytes Extract returned, against the bytes
			// staged on disk.
			t.Parallel()

			fake := newFakeExtract(t, fakeOptions{echoInput: true})
			thumbnailer := fake.thumbnailer
			if tc.memoryLimit > 0 {
				var err error
				thumbnailer, err = media.NewThumbnailerForTest(media.ThumbnailOptions{
					Binary:      fake.thumbnailer.Binary(),
					Logger:      discardLogger(),
					MemoryLimit: tc.memoryLimit,
				})
				if err != nil {
					t.Fatalf("NewThumbnailerForTest() = %v, want a Thumbnailer: the fake was resolved a "+
						"moment ago", err)
				}
			}

			// The file's contents are a JPEG rather than a video, because what
			// stands in for ffmpeg copies its input to standard output: the
			// frame that comes back is the fixture, so comparing the two is
			// asking which file the child actually read.
			root, rel := mediaFile(t, "Manitu.mp4", []byte(cannedJPEG))

			frame, err := thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, defaultStreamIndex)
			if err != nil {
				t.Fatalf("Extract() = %v, want a frame — the fake prints what its -i operand "+
					"names and nothing else, so an error here means the child could not open "+
					"the descriptor the argv pointed it at", err)
			}
			if string(frame) != cannedJPEG {
				t.Errorf("Extract() returned %d bytes, want the %d staged at the file's own name — "+
					"anything else means ffmpeg's -i operand reached bytes this package never "+
					"opened", len(frame), len(cannedJPEG))
			}
		})
	}
}

// TestProbeDiagnosticStillNamesTheFileInTheLog covers what an operator sees
// when a probe fails, now that ffprobe's own stderr line names only
// probeDescriptorPath rather than the file. See scenario 27 in the file
// header.
func TestProbeDiagnosticStillNamesTheFileInTheLog(t *testing.T) {
	t.Parallel()

	// Attributes checked: the log line names the root and the file;
	// ProbeError.ExitCode, .Code and .Message; and that Error() names neither.
	logger, logged := recordingLogger()
	root, rel := mediaFile(t, "Manitu.mp4", []byte("this is not a video\n"))
	// Real ffprobe glues its own input operand to the front of every stderr
	// line — since #95 that operand is probeDescriptorPath, not the file, so
	// staging anything else here would pin a diagnostic ffprobe no longer
	// prints.
	fake := newFake(t, fakeOptions{
		stdout: `{"error":{"code":-1094995529,"string":"Invalid data found when processing input"}}`,
		stderr: "/dev/fd/3: Invalid data found when processing input\n",
		exit:   1,
		logger: logger,
	})

	_, err := fake.prober.Probe(t.Context(), root, rel)

	var probeErr *media.ProbeError
	if !errors.As(err, &probeErr) {
		t.Fatalf("Probe() = %v, want a *media.ProbeError", err)
	}
	if probeErr.ExitCode != 1 {
		t.Errorf("ProbeError.ExitCode = %d, want 1", probeErr.ExitCode)
	}
	if probeErr.Code != -1094995529 {
		t.Errorf("ProbeError.Code = %d, want -1094995529", probeErr.Code)
	}
	if want := "Invalid data found when processing input"; probeErr.Message != want {
		t.Errorf("ProbeError.Message = %q, want %q", probeErr.Message, want)
	}
	if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), "Manitu") {
		t.Errorf("Probe() error = %q, want it to disclose neither the root %q nor the file name",
			err.Error(), root)
	}
	got := logged()
	if !strings.Contains(got, "Invalid data found") {
		t.Errorf("the log recorded %q, want ffprobe's diagnostics", got)
	}
	if !strings.Contains(got, root) || !strings.Contains(got, "Manitu") {
		t.Errorf("the log recorded %q, want it to still name the file — ffprobe's own line no "+
			"longer does, now that its operand is probeDescriptorPath rather than the path, so "+
			"an operator's only way to tell which of many files a diagnostic belongs to has to "+
			"come from this package rather than from the child", got)
	}
}

// TestExtractDiagnosticStillNamesTheFileInTheLog covers the same property for
// an extraction. See scenario 28 in the file header.
func TestExtractDiagnosticStillNamesTheFileInTheLog(t *testing.T) {
	t.Parallel()

	// Attributes checked: the log line names the root and the file;
	// ExtractError.ExitCode; and that Error() names neither.
	logger, logged := recordingLogger()
	root, rel := mediaFile(t, "Manitu.mp4", []byte("this is not a video\n"))
	fake := newFakeExtract(t, fakeOptions{
		stderr: "/dev/fd/3: Invalid data found when processing input\n",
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
	if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), "Manitu") {
		t.Errorf("Extract() error = %q, want it to disclose neither the root %q nor the file name",
			err.Error(), root)
	}
	got := logged()
	if !strings.Contains(got, "Invalid data found") {
		t.Errorf("the log recorded %q, want ffmpeg's diagnostics", got)
	}
	if !strings.Contains(got, root) || !strings.Contains(got, "Manitu") {
		t.Errorf("the log recorded %q, want it to still name the file — ffmpeg's own line no "+
			"longer does, now that its operand is probeDescriptorPath rather than the path, so "+
			"an operator's only way to tell which of many files a diagnostic belongs to has to "+
			"come from this package rather than from the child", got)
	}
}
