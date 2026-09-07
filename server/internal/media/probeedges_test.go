// Tests for the edges of what Probe reports — the rows probe_test.go's own
// tables leave out because each needs something other than a canned document to
// stage: a library root that is not there at all, a document that names no
// format, a name whose extension the index does not carry, a file that reports
// no runtime anywhere, and a file that stops existing while ffprobe is reading
// it.
//
// Every one of them is a case where the honest answer is "nothing", and the
// interesting property is that Probe says so rather than either guessing or
// failing. Three of the five would be invisible in a table of documents: the
// unmounted root is a fact about the filesystem, the unindexed extension is a
// fact about the name, and the truncation is a fact about timing.
//
// Package media_test: New, Probe and Info are the whole surface used here. The
// harness — newFake, probeCanned, mediaFile, recordingLogger and the box
// builders — is media_test.go's and probe_test.go's; see those for how the fake
// ffprobe is stood up.
//
// Scenarios:
//  31. a library root that is not mounted fails the probe rather than the file —
//     checks: that the error unwraps to fs.ErrNotExist, that it names what was
//     being attempted, that it names neither the root nor the file, and that
//     ffprobe was never started
//  32. a document that names no format at all reports an unknown container —
//     checks: Info.Container, Info.Playable and Info.PlayabilityReason, for a
//     format object carrying no format_name
//  33. an MP4 behind an extension the index does not carry reports an unknown
//     container and still plays — checks: Info.Container, Info.Playable and
//     Info.PlayabilityReason for a .mkv name over an MP4-family document. This
//     is containerFromExtension's documented price: the allowlist that keeps a
//     filename fragment out of a served field also costs such a file its name
//  34. a file that reports no runtime on either the container or the track
//     leaves the field empty — checks: Info.DurationSeconds and
//     Info.PlayabilityReason for an audio-only document whose format block
//     carries no duration, the one shape that reaches durationOf's last arm
//  35. a file truncated while ffprobe was reading it costs its box layout and
//     nothing else — checks: that Probe returns no error, that Info.Faststart is
//     nil, that Info.Container still describes the document ffprobe printed, and
//     that the unreadable layout reached the log. The same layout answers true in
//     faststart_test.go's first row, so nil here is the truncation and not the
//     bytes
//
// The numbering continues thumbnail_test.go's, because the package's scenarios
// are one list however many files they live in.
//
// Out of scope:
//   - Everything else Info carries, which probe_test.go covers document by
//     document.
//   - A root that exists but cannot be opened, and a file whose fstat fails
//     after it has been opened: both need a filesystem this suite cannot stage
//     without root, and the first is the same pathFree wrapping scenario 31
//     already pins.
package media_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// truncatingFake stands ffprobe up as a shell script that empties targetPath
// before printing its canned document.
//
// It is stageFakeBinary's one-off cousin rather than another fakeOptions field:
// what makes the scenario is that the file is destroyed *between* the fstat
// openInRoot performs and the box walk that reads from the descriptor it
// returned, and the only place with that timing is inside the child process
// Probe is waiting on. Nothing else in the harness needs it.
func truncatingFake(t *testing.T, targetPath, document string) string {
	t.Helper()

	dir := t.TempDir()
	stdoutPath := filepath.Join(dir, "stdout")
	writeFile(t, stdoutPath, []byte(document))

	binaryPath := filepath.Join(dir, "ffprobe")
	script := "#!/bin/sh\n" +
		fmt.Sprintf(": > '%s'\n", targetPath) +
		fmt.Sprintf("cat '%s'\n", stdoutPath) +
		"exit 0\n"
	if err := os.WriteFile(binaryPath, []byte(script), 0o755); err != nil {
		t.Fatalf("staging the truncating fake ffprobe: %v", err)
	}
	return binaryPath
}

// TestProbeUnmountedRoot covers scenario 31 in the file header.
func TestProbeUnmountedRoot(t *testing.T) {
	// Attributes checked: that the error unwraps to fs.ErrNotExist, the text it
	// renders, that neither the root nor the file name appears in it, and the
	// argv the fake recorded — nil, because nothing should have been started.
	t.Parallel()

	fake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
	// An absolute path that is not there: the shape an SMB mount takes when the
	// NAS is off, which is the failure this whole package is careful about
	// telling apart from a file that is genuinely gone.
	root := filepath.Join(t.TempDir(), "keller", "nicht-eingehaengt")
	const rel = "Der Schuh des Manitu.mp4"

	_, err := fake.prober.Probe(t.Context(), root, rel)

	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Probe() = %v, want it to unwrap to fs.ErrNotExist — a root that is not mounted "+
			"is the deployment's problem, and a caller has to be able to tell it from a file "+
			"that was refused", err)
	}
	if !strings.Contains(err.Error(), "opening the library root") {
		t.Errorf("Probe() = %v, want the message to say what was being attempted — it is all "+
			"that is left once the path is stripped out of it", err)
	}
	// The rule the package comment states: no error this package returns names
	// the file. pathFree is what holds it here, and an *fs.PathError returned
	// unwrapped would carry the whole path.
	if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), rel) {
		t.Errorf("Probe() = %v, want an error naming neither %q nor %q", err, root, rel)
	}
	if argv := fake.arguments(t); argv != nil {
		t.Errorf("ffprobe ran with %v, want it never to have started: there was nothing to hand it", argv)
	}
}

// TestProbeContainerEdges covers scenarios 32 and 33 in the file header.
func TestProbeContainerEdges(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		file     string
		document string
		// wantContainer is Info.Container, wantPlayable Info.Playable and
		// wantReason Info.PlayabilityReason — nil for a file that plays.
		wantContainer string
		wantPlayable  bool
		wantReason    *string
	}{
		{
			// ffprobe prints a format object for anything it opened, but a
			// build that could not name the demuxer leaves format_name out of
			// it. Reporting the empty string in a reason served to a household
			// would be worse than saying "unknown".
			name:          "a document that names no format at all",
			file:          "Der Schuh des Manitu.mp4",
			document:      probeJSON(`{}`, h264Stream, aacStream),
			wantContainer: "unknown",
			wantPlayable:  false,
			wantReason:    ptr("unsupported container: unknown"),
		},
		{
			// The MP4 demuxer serves .mov, .3gp and the rest of the family, so
			// a file with one of those extensions probes as MP4 and still has
			// no name the contract's own field may carry. It plays; it is only
			// its container that cannot be named.
			name:          "an MP4-family document behind an extension the index does not carry",
			file:          "Der Schuh des Manitu.mkv",
			document:      minimalMP4JSON,
			wantContainer: "unknown",
			wantPlayable:  true,
			wantReason:    nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: Info.Container, Info.Playable and
			// Info.PlayabilityReason.
			t.Parallel()

			got, err := probeCanned(t, tc.file, tc.document)
			if err != nil {
				t.Fatalf("Probe() = %v, want a probe that ran to completion: a container this "+
					"package cannot name is a value, not a failure", err)
			}
			if got.Container == nil || *got.Container != tc.wantContainer {
				t.Errorf("Info.Container = %s, want %q", show(got.Container), tc.wantContainer)
			}
			if got.Playable != tc.wantPlayable {
				t.Errorf("Info.Playable = %t, want %t", got.Playable, tc.wantPlayable)
			}
			if !equal(got.PlayabilityReason, tc.wantReason) {
				t.Errorf("Info.PlayabilityReason = %s, want %s",
					show(got.PlayabilityReason), show(tc.wantReason))
			}
		})
	}
}

// TestProbeNoRuntimeAnywhere covers scenario 34 in the file header.
func TestProbeNoRuntimeAnywhere(t *testing.T) {
	// Attributes checked: Info.DurationSeconds and Info.PlayabilityReason.
	//
	// Audio only, deliberately: a video track is where durationOf falls back to
	// when the container reports nothing, so a file with no video track at all
	// is the one shape that leaves it with nothing left to read.
	t.Parallel()

	got, err := probeCanned(t, "Der Schuh des Manitu.mp4", probeJSON(durationLessFormat, aacStream))
	if err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion: a file that reports no "+
			"runtime is a nullable column, not a broken file", err)
	}
	if got.DurationSeconds != nil {
		t.Errorf("Info.DurationSeconds = %s, want nil — neither the container nor any track "+
			"reported one, and synthesising a number would put a claim in front of a scrub bar "+
			"that nothing in the file supports", show(got.DurationSeconds))
	}
	if want := ptr("no video stream"); !equal(got.PlayabilityReason, want) {
		t.Errorf("Info.PlayabilityReason = %s, want %s", show(got.PlayabilityReason), show(want))
	}
}

// TestProbeFileTruncatedMidRun covers scenario 35 in the file header.
func TestProbeFileTruncatedMidRun(t *testing.T) {
	// Attributes checked: the error Probe returns, Info.Faststart,
	// Info.Container, and the log line the unreadable layout produced.
	//
	// The fake empties the file itself, which is the only way to reach the box
	// walk's own read failure without a fake filesystem: openInRoot has already
	// fstat'd a file of some size, so the walk still believes there are bytes to
	// read while the descriptor has none left to give.
	t.Parallel()

	root := t.TempDir()
	const rel = "Der Schuh des Manitu.mp4"
	// The faststart layout faststart_test.go's first row proves answers true.
	// Nothing about these bytes is what makes the answer nil below.
	writeFile(t, filepath.Join(root, rel),
		concat(ftyp, box("moov", []byte("metadata")), box("mdat", []byte("media"))))

	logger, logged := recordingLogger()
	prober, err := media.NewForTest(media.Options{
		Binary: truncatingFake(t, filepath.Join(root, rel), minimalMP4JSON),
		Logger: logger,
	})
	if err != nil {
		t.Fatalf("NewForTest() with the truncating fake ffprobe = %v, want nil", err)
	}

	got, probeErr := prober.Probe(t.Context(), root, rel)

	if probeErr != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion: not knowing where moov sits "+
			"is a nil field, not a broken file", probeErr)
	}
	if got.Faststart != nil {
		t.Errorf("Info.Faststart = %s, want nil — the bytes the walk would have read are gone, "+
			"and either answer would describe a layout that is no longer there", show(got.Faststart))
	}
	if got.Container == nil || *got.Container != "mp4" {
		t.Errorf("Info.Container = %s, want \"mp4\" — everything ffprobe already printed still "+
			"stands; only the layout was lost", show(got.Container))
	}
	if entries := logged(); !strings.Contains(entries, "could not read the file's box layout") {
		t.Errorf("the log recorded %q, want the unreadable box layout in it — it is the only "+
			"signal an operator gets that the field is empty for a reason", entries)
	}
}
