// Tests for the confirmation Probe runs before it reports
// ErrProbeDescriptorUnusable (#784).
//
// That sentinel stops the scan of a whole root, which is right when /dev/fd is
// broken and wrong when one file is: a mode toggle the post-failure re-fstat
// misses, an NFSv4 ACL or an idmapped mount's check can each make ffprobe's
// open of /dev/fd/3 fail for one file alone. So Probe now re-runs the
// descriptor self-check New runs, against its own throwaway file and with the
// same binary and identity. A check that passes proves /dev/fd works, and the
// failure is reported as this file's — fs.ErrPermission, under
// ErrNotReadableByChild when a child identity is configured. A check that
// fails leaves the original error standing.
//
// Package media_test: the claim is about what internal/scanner can tell apart
// from outside — Probe's error and the sentinels it unwraps to. The fakes count
// their own invocations, which is the only outside evidence the confirmation
// ran at all, since a Prober built with SkipArgvSelfCheck skips only the
// construction-time checks and must still confirm here.
//
// Scenarios (TestProbeConfirmsAnUnusableDescriptor), no child identity:
//  1. ffprobe fails its first invocation with the descriptor failure and
//     answers every later one, so the confirmation passes — checks: that the
//     error unwraps to fs.ErrPermission and not to ErrProbeDescriptorUnusable,
//     ErrNotReadableByChild or *media.ProbeError, that Info came back zero,
//     that the message names neither the root nor the file, that the fake was
//     invoked exactly twice, and that a warning beyond ffprobe's own diagnostic
//     was logged
//  2. ffprobe fails every invocation with the descriptor failure, so the
//     confirmation fails too — checks: that the error unwraps to
//     ErrProbeDescriptorUnusable and not to fs.ErrPermission, and that the fake
//     was invoked exactly twice. The falsifying case for scenario 1: a Probe
//     that blamed the file for every descriptor failure would pass it, and
//     hide a broken /dev/fd behind one unreadable file per title
//
// Scenarios (TestProbeConfirmsAnUnusableDescriptorUnderAChildIdentity), root
// on linux only, for the reason requireRootOnLinuxForAFake gives:
//  3. scenario 1 under RunAs, on a fixture the child owns and may read, so the
//     re-fstat finds nothing to blame — checks: that the error unwraps to
//     ErrNotReadableByChild and fs.ErrPermission and not to
//     ErrProbeDescriptorUnusable, that Info came back zero, that the message
//     names neither the root nor the file, and that the fake was invoked
//     exactly twice
//
// Scenarios (TestProbeKeepsAnUnusableDescriptorWhenTheConfirmationNeverStarts):
//  4. ffprobe fails with the descriptor failure and removes itself, so the
//     confirmation's child cannot be started — checks: that the error unwraps
//     to ErrProbeDescriptorUnusable and not to fs.ErrPermission, and that the
//     fake ran exactly once
//
// Scenarios (TestProbeConfirmsThroughTheMemoryLimitTrampoline), every Prober
// built with a MemoryLimit, so its real probe runs through internal/memlimit's
// trampoline; the confirmation must run the same way, or it answers for a
// machine the probe never ran on (#788):
//  5. a trampoline that loses fd 3 before it execs ffprobe, standing in for a
//     fault only the trampoline path has, under an ffprobe that opens
//     /dev/fd/3 whenever it is there — checks: that the first run saw no fd 3
//     (the stand-in really dropped it), that the error unwraps to
//     ErrProbeDescriptorUnusable and not to fs.ErrPermission, and that the fake
//     was invoked exactly twice
//  6. the real trampoline (this test binary, whose TestMain dispatches it)
//     over scenario 1's recovering fake — checks: that the error unwraps to
//     fs.ErrPermission and not to ErrProbeDescriptorUnusable, and that the fake
//     was invoked exactly twice. The falsifying case for scenario 5: routing
//     the confirmation through the trampoline must not stop it clearing a
//     machine whose trampoline works
//  7. a trampoline that passes the probe through and then fails the
//     confirmation with memlimit's own exit code 71, without ever starting
//     ffprobe, over scenario 1's recovering fake — checks: that the error
//     unwraps to ErrProbeDescriptorUnusable and not to fs.ErrPermission, and
//     that the fake ran exactly once
//
// Out of scope:
//   - What internal/scanner does with these errors: its
//     descriptorconfirm_test.go drives a whole rescan through both outcomes.
//   - The re-fstat that runs ahead of the confirmation, which readable_test.go
//     covers as TestProbeAsksTheModeAgainWhenTheDescriptorFails.
//   - A real NFSv4 ACL or idmapped mount: neither can be staged portably, and
//     the fake reproduces exactly what ffprobe prints when one denies the open.
//   - A confirmation that cannot be staged (no temporary file), which cannot be
//     forced from outside the package without a test seam.
package media_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/fakeexec"
	"github.com/juthoff/Media-Player/server/internal/media"
)

// confirmedDocument is what the recovering fake prints once it has failed
// once: a valid document, so the confirmation's run exits cleanly.
const confirmedDocument = `{"format":{"format_name":"matroska,webm"},"streams":[]}`

// diagnosticWarning is the message Probe already logs for any ffprobe that
// wrote to stderr. Scenario 1 needs a warning other than this one, because the
// descriptor failure itself produces it whether or not anything was confirmed.
const diagnosticWarning = `msg="ffprobe reported a problem"`

// stageConfirmingFake writes a fake ffprobe into dir that fails its first
// invocation with the descriptor failure, and returns the script's path and
// the log it appends one line to per invocation.
//
// When recovers is true every later invocation prints confirmedDocument and
// exits 0, which is a working /dev/fd as the confirmation sees it; when false
// every invocation fails identically, which is a broken one. The marker that
// separates the first invocation from the rest lives in dir, so dir must be
// writable by whichever identity the fake runs as.
func stageConfirmingFake(t *testing.T, dir string, recovers bool) (binary, invocations string) {
	t.Helper()

	binary = filepath.Join(dir, "ffprobe")
	invocations = filepath.Join(dir, "invocations.log")
	marker := filepath.Join(dir, "failed-once")

	// Paths are single-quoted, and t.TempDir puts no apostrophe in one.
	script := "#!/bin/sh\n" +
		"printf 'run\\n' >> '" + invocations + "'\n"
	if recovers {
		script += "if [ -e '" + marker + "' ]; then\n" +
			"\tprintf '%s' '" + confirmedDocument + "'\n" +
			"\texit 0\n" +
			"fi\n" +
			": > '" + marker + "'\n"
	}
	script += "printf '%s' '" + descriptorFailureJSON + "'\n" +
		"printf '%s\\n' '" + descriptorFailureStderr + "' >&2\n" +
		"exit 1\n"
	fakeexec.WriteScript(t, binary, []byte(script))
	return binary, invocations
}

// invocationCount returns how many times a fake staged by stageConfirmingFake
// ran, zero when it never did.
func invocationCount(t *testing.T, invocations string) int {
	t.Helper()

	raw, err := os.ReadFile(invocations)
	if errors.Is(err, fs.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatalf("reading the fake's invocation log: %v", err)
	}
	return strings.Count(string(raw), "\n")
}

// warnedBeyondDiagnostics reports whether log, as recordingLogger renders it,
// holds a WARN line other than diagnosticWarning.
func warnedBeyondDiagnostics(log string) bool {
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "level=WARN") && !strings.Contains(line, diagnosticWarning) {
			return true
		}
	}
	return false
}

// stopsTheRootOverOneFile is why a scenario that blames the file must not keep
// ErrProbeDescriptorUnusable.
const stopsTheRootOverOneFile = "internal/scanner stops the scan of the whole root for that, over one file"

// checkDescriptorVerdict asserts which way Probe ruled on a descriptor failure:
// when filesFault is true err must unwrap to fs.ErrPermission, blaming the
// file, and not to ErrProbeDescriptorUnusable; when false the other way round,
// keeping the root stopped. why explains the sentinel err must carry and
// whyNotOther the one it must not, so each scenario keeps its own rationale
// (#784, #788) in the failure message.
//
// A missing fs.ErrPermission is fatal, because a caller that wanted the file
// blamed may go on to inspect err.Error(), which a nil err would panic on.
func checkDescriptorVerdict(t *testing.T, err error, filesFault bool, why, whyNotOther string) {
	t.Helper()

	if !filesFault {
		if !errors.Is(err, media.ErrProbeDescriptorUnusable) {
			t.Errorf("Probe() = %v, want it to unwrap to ErrProbeDescriptorUnusable: %s", err, why)
		}
		if errors.Is(err, fs.ErrPermission) {
			t.Errorf("Probe() = %v, want it not to unwrap to fs.ErrPermission: %s", err, whyNotOther)
		}
		return
	}

	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("Probe() = %v, want it to unwrap to fs.ErrPermission: %s", err, why)
	}
	if errors.Is(err, media.ErrProbeDescriptorUnusable) {
		t.Errorf("Probe() = %v, want it not to unwrap to ErrProbeDescriptorUnusable: %s", err, whyNotOther)
	}
}

// TestProbeConfirmsAnUnusableDescriptor covers scenarios 1 and 2 in the file
// header.
func TestProbeConfirmsAnUnusableDescriptor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// recovers is whether the fake answers every invocation after its
		// first, so that the confirmation passes.
		recovers bool
		// wantFilesFault is whether Probe must blame the file with
		// fs.ErrPermission; otherwise it must keep ErrProbeDescriptorUnusable.
		wantFilesFault bool
		// why is the reason Probe's error must unwrap to the sentinel
		// wantFilesFault selects; it ends that assertion's failure message.
		why string
		// whyNotOther is the reason it must not unwrap to the other sentinel.
		whyNotOther string
	}{
		{
			name:           "a descriptor failure the self-check does not reproduce is the file's own",
			recovers:       true,
			wantFilesFault: true,
			why: "the self-check opened /dev/fd/3 with the same binary, so the failed open was " +
				"this file's (#784)",
			whyNotOther: stopsTheRootOverOneFile,
		},
		{
			name:           "a descriptor failure the self-check reproduces stays an unusable descriptor",
			recovers:       false,
			wantFilesFault: false,
			why:            "the self-check failed the same way, so /dev/fd is broken for every file",
			whyNotOther: "blaming the file would hide a broken deployment behind one unreadable " +
				"file per title",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error's sentinels, errors.As against
			// *media.ProbeError, Info, the error text, the fake's invocation
			// count, and the logged warnings.
			t.Parallel()

			root, rel := mediaFile(t, "Das Boot.mkv", notMP4)
			binary, invocations := stageConfirmingFake(t, t.TempDir(), tc.recovers)
			logger, logged := recordingLogger()
			prober, err := media.New(media.Options{
				Binary: binary,
				Logger: logger,
				// The confirmation is not a construction-time check, so this
				// must not exempt it.
				SkipArgvSelfCheck: true,
			})
			if err != nil {
				t.Fatalf("New() = %v, want a Prober", err)
			}

			info, err := prober.Probe(t.Context(), root, rel)

			if got := invocationCount(t, invocations); got != 2 {
				t.Errorf("the fake ffprobe ran %d times, want 2: once for the file and once for the "+
					"self-check that decides whether /dev/fd or the file is at fault (#784)", got)
			}

			checkDescriptorVerdict(t, err, tc.wantFilesFault, tc.why, tc.whyNotOther)
			// Everything below pins the shape of a file-blamed error; a kept
			// ErrProbeDescriptorUnusable is fully judged by the verdict above.
			if !tc.wantFilesFault {
				return
			}

			if errors.Is(err, media.ErrNotReadableByChild) {
				t.Errorf("Probe() = %v, want it not to unwrap to ErrNotReadableByChild: no child "+
					"identity is configured, so there is no child to name", err)
			}
			var probeErr *media.ProbeError
			if errors.As(err, &probeErr) {
				t.Errorf("Probe() = %v, want it not to be a *media.ProbeError — internal/scanner "+
					"drops the row of a file ffprobe explained, and this one was never read", err)
			}
			checkInfo(t, info, media.Info{})
			if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), "Das Boot") {
				t.Errorf("Probe() error = %q, want it to name neither the root %q nor the file — "+
					"this string reaches a scan report", err.Error(), root)
			}
			if !warnedBeyondDiagnostics(logged()) {
				t.Errorf("log = %q, want a warning beyond %s saying the file was blamed: the "+
					"returned error names no file, so the log is the operator's only pointer to it",
					logged(), diagnosticWarning)
			}
		})
	}
}

// TestProbeKeepsAnUnusableDescriptorWhenTheConfirmationNeverStarts covers
// scenario 4 in the file header: a self-check whose child could not be started
// at all has proved nothing about /dev/fd, so it must not clear the machine.
func TestProbeKeepsAnUnusableDescriptorWhenTheConfirmationNeverStarts(t *testing.T) {
	// Attributes checked: the error's sentinels and the fake's invocation
	// count.
	t.Parallel()

	root, rel := mediaFile(t, "Das Boot.mkv", notMP4)
	dir := t.TempDir()
	binary := filepath.Join(dir, "ffprobe")
	invocations := filepath.Join(dir, "invocations.log")
	// Removes itself on its first run, as an add-on upgrade replacing ffprobe
	// mid-scan would, so the confirmation's exec finds nothing to start.
	script := "#!/bin/sh\n" +
		"printf 'run\\n' >> '" + invocations + "'\n" +
		"rm -f '" + binary + "'\n" +
		"printf '%s' '" + descriptorFailureJSON + "'\n" +
		"printf '%s\\n' '" + descriptorFailureStderr + "' >&2\n" +
		"exit 1\n"
	fakeexec.WriteScript(t, binary, []byte(script))

	prober, err := media.New(media.Options{
		Binary:            binary,
		Logger:            discardLogger(),
		SkipArgvSelfCheck: true,
	})
	if err != nil {
		t.Fatalf("New() = %v, want a Prober", err)
	}

	_, err = prober.Probe(t.Context(), root, rel)

	if got := invocationCount(t, invocations); got != 1 {
		t.Errorf("the fake ffprobe ran %d times, want 1: it removed itself, so the confirmation "+
			"must have failed to start rather than run", got)
	}
	checkDescriptorVerdict(t, err, false, // filesFault: the root must stop, not the file be blamed
		"a confirmation that never started proved nothing about /dev/fd, so the root must stop (#784)",
		"the file was blamed on a check that never ran")
}

// trampolineMemoryLimit is the MemoryLimit every Prober in
// TestProbeConfirmsThroughTheMemoryLimitTrampoline is built with. Any nonzero
// value routes the probe through the trampoline; 64 MiB is generous enough
// that the real one never refuses a shell script for it on linux, and darwin
// does not enforce it at all.
const trampolineMemoryLimit = 64 << 20

// keptThroughTheTrampoline is why a TestProbeConfirmsThroughTheMemoryLimitTrampoline
// scenario whose confirmation fails must keep ErrProbeDescriptorUnusable.
const keptThroughTheTrampoline = "a confirmation run through the trampoline did not open " +
	"/dev/fd, so nothing cleared the machine the probe ran on (#788)"

// blamedPastTheTrampoline is why such a scenario must not blame the file with
// fs.ErrPermission.
const blamedPastTheTrampoline = "the file was blamed on a confirmation that skipped, or never " +
	"got through, the trampoline the probe itself ran through (#788)"

// stageDescriptorSensitiveFake writes a fake ffprobe into dir that answers
// according to whether fd 3 is open in its own process: with it, it prints
// confirmedDocument and exits 0, as a working /dev/fd would let it; without
// it, it prints the descriptor failure and exits 1. It returns the script's
// path and the log it appends one line to per invocation — "run fd3" or
// "run no-fd3" — so a scenario can both count the runs and see which one
// lacked the descriptor.
func stageDescriptorSensitiveFake(t *testing.T, dir string) (binary, invocations string) {
	t.Helper()

	binary = filepath.Join(dir, "ffprobe")
	invocations = filepath.Join(dir, "invocations.log")
	// The test runs before any redirect, so no file the script itself opens
	// can land on fd 3 and be mistaken for the descriptor.
	script := "#!/bin/sh\n" +
		"if [ -r /dev/fd/3 ]; then\n" +
		"\tprintf 'run fd3\\n' >> '" + invocations + "'\n" +
		"\tprintf '%s' '" + confirmedDocument + "'\n" +
		"\texit 0\n" +
		"fi\n" +
		"printf 'run no-fd3\\n' >> '" + invocations + "'\n" +
		"printf '%s' '" + descriptorFailureJSON + "'\n" +
		"printf '%s\\n' '" + descriptorFailureStderr + "' >&2\n" +
		"exit 1\n"
	fakeexec.WriteScript(t, binary, []byte(script))
	return binary, invocations
}

// stageRecoveringFake adapts stageConfirmingFake, with recovers set, to the
// fake field of TestProbeConfirmsThroughTheMemoryLimitTrampoline's table.
func stageRecoveringFake(t *testing.T, dir string) (binary, invocations string) {
	t.Helper()

	return stageConfirmingFake(t, dir, true)
}

// stageFdDroppingTrampoline writes a stand-in trampoline into dir that drops
// memlimit.Args' sentinel and limit, closes fd 3 and execs the real binary
// with its arguments — a trampoline that loses the descriptor the probe was
// handed, which the direct exec Probe confirmed with before #788 never does.
// It returns the script's path.
func stageFdDroppingTrampoline(t *testing.T, dir string) string {
	t.Helper()

	self := filepath.Join(dir, "trampoline")
	script := "#!/bin/sh\n" +
		"shift 2\n" +
		"exec 3<&-\n" +
		"exec \"$@\"\n"
	fakeexec.WriteScript(t, self, []byte(script))
	return self
}

// stageOnceOnlyTrampoline writes a stand-in trampoline into dir that passes
// its first run through to the real binary, fd 3 and all, and fails every
// later run with exit status 71 — memlimit's own exec-failure code — without
// starting anything. It returns the script's path. The marker separating the
// first run from the rest lives in dir.
func stageOnceOnlyTrampoline(t *testing.T, dir string) string {
	t.Helper()

	self := filepath.Join(dir, "trampoline")
	marker := filepath.Join(dir, "passed-once")
	// Paths are single-quoted, and t.TempDir puts no apostrophe in one.
	script := "#!/bin/sh\n" +
		"if [ -e '" + marker + "' ]; then\n" +
		"\texit 71\n" +
		"fi\n" +
		": > '" + marker + "'\n" +
		"shift 2\n" +
		"exec \"$@\"\n"
	fakeexec.WriteScript(t, self, []byte(script))
	return self
}

// TestProbeConfirmsThroughTheMemoryLimitTrampoline covers scenarios 5 to 7 in
// the file header.
func TestProbeConfirmsThroughTheMemoryLimitTrampoline(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// fake stages the fake ffprobe into a directory and returns its path and
		// its invocation log.
		fake func(t *testing.T, dir string) (binary, invocations string)
		// trampoline stages a stand-in for the trampoline executable into a
		// directory and returns its path; nil keeps the real one New resolved.
		trampoline func(t *testing.T, dir string) string
		// wantRuns is how many times the fake must have been invoked.
		wantRuns int
		// wantFirstRunWithoutFd3 is whether the fake's first run must have found
		// fd 3 closed — the evidence that the stand-in trampoline really
		// dropped it, rather than the scenario passing for some other reason.
		wantFirstRunWithoutFd3 bool
		// wantFilesFault is whether Probe must blame the file with
		// fs.ErrPermission; otherwise it must keep ErrProbeDescriptorUnusable.
		wantFilesFault bool
		// why is the reason Probe's error must unwrap to the sentinel
		// wantFilesFault selects; it ends that assertion's failure message.
		why string
		// whyNotOther is the reason it must not unwrap to the other sentinel.
		whyNotOther string
	}{
		{
			name:                   "a descriptor failure only the trampoline causes stops the root",
			fake:                   stageDescriptorSensitiveFake,
			trampoline:             stageFdDroppingTrampoline,
			wantRuns:               2,
			wantFirstRunWithoutFd3: true,
			wantFilesFault:         false,
			why:                    keptThroughTheTrampoline,
			whyNotOther:            blamedPastTheTrampoline,
		},
		{
			name:           "the real trampoline still clears a machine whose descriptor works",
			fake:           stageRecoveringFake,
			trampoline:     nil,
			wantRuns:       2,
			wantFilesFault: true,
			why: "the confirmation opened /dev/fd/3 through the real trampoline, so the failed " +
				"open was this file's (#784)",
			whyNotOther: stopsTheRootOverOneFile,
		},
		{
			name:           "a trampoline failure during the confirmation clears nothing",
			fake:           stageRecoveringFake,
			trampoline:     stageOnceOnlyTrampoline,
			wantRuns:       1,
			wantFilesFault: false,
			why:            keptThroughTheTrampoline,
			whyNotOther:    blamedPastTheTrampoline,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error's sentinels, the fake's invocation
			// count and, for the fd-dropping trampoline, its first logged run.
			t.Parallel()

			root, rel := mediaFile(t, "Das Boot.mkv", notMP4)
			binary, invocations := tc.fake(t, t.TempDir())
			prober, err := media.New(media.Options{
				Binary:            binary,
				Logger:            discardLogger(),
				MemoryLimit:       trampolineMemoryLimit,
				SkipArgvSelfCheck: true,
			})
			if err != nil {
				t.Fatalf("New() = %v, want a Prober", err)
			}
			if tc.trampoline != nil {
				prober.SetTrampolineSelfForTest(tc.trampoline(t, t.TempDir()))
			}

			_, err = prober.Probe(t.Context(), root, rel)

			if tc.wantFirstRunWithoutFd3 {
				raw, readErr := os.ReadFile(invocations)
				if readErr != nil {
					t.Fatalf("reading the fake's invocation log: %v", readErr)
				}
				if first, _, _ := strings.Cut(string(raw), "\n"); first != "run no-fd3" {
					t.Fatalf("the fake's first run logged %q, want %q: the stand-in trampoline must "+
						"close fd 3 before the probe reaches ffprobe, or this scenario proves nothing",
						first, "run no-fd3")
				}
			}
			if got := invocationCount(t, invocations); got != tc.wantRuns {
				t.Errorf("the fake ffprobe ran %d times, want %d: the confirmation must run through "+
					"the same trampoline as the probe it confirms, and a trampoline that fails on its "+
					"own account never starts ffprobe (#788)", got, tc.wantRuns)
			}

			checkDescriptorVerdict(t, err, tc.wantFilesFault, tc.why, tc.whyNotOther)
		})
	}
}

// TestProbeConfirmsAnUnusableDescriptorUnderAChildIdentity covers scenario 3
// in the file header.
func TestProbeConfirmsAnUnusableDescriptorUnderAChildIdentity(t *testing.T) {
	// Attributes checked: the error's sentinels, Info, the error text, and the
	// fake's invocation count.
	t.Parallel()

	requireRootOnLinuxForAFake(t)

	// Owned by the child and readable to it, so neither the pre-fork check nor
	// the re-fstat after the failure finds a mode to blame: what is left is
	// the case only the confirmation can tell apart.
	root, rel := mediaFile(t, "Das Boot.mkv", notMP4)
	fixture := filepath.Join(root, rel)
	if err := os.Chown(fixture, int(unreadableChild.UID), int(unreadableChild.GID)); err != nil {
		t.Fatalf("chown %d:%d on the fixture: %v", unreadableChild.UID, unreadableChild.GID, err)
	}
	if err := os.Chmod(fixture, 0o644); err != nil {
		t.Fatalf("chmod 0644 on the fixture: %v", err)
	}
	openToTheChild(t, root)

	binDir := t.TempDir()
	openToTheChild(t, binDir)
	// Writable as well as traversable: the fake, running as the child, writes
	// its invocation log and its marker here.
	if err := os.Chmod(binDir, 0o777); err != nil {
		t.Fatalf("chmod 0777 on the fake's directory: %v", err)
	}
	binary, invocations := stageConfirmingFake(t, binDir, true)

	prober, err := media.New(media.Options{
		Binary:            binary,
		Logger:            discardLogger(),
		RunAs:             &unreadableChild,
		SkipArgvSelfCheck: true,
	})
	if err != nil {
		t.Fatalf("New() = %v, want a Prober", err)
	}

	info, err := prober.Probe(t.Context(), root, rel)

	if got := invocationCount(t, invocations); got != 2 {
		t.Errorf("the fake ffprobe ran %d times, want 2: once for the file and once for the "+
			"self-check (#784)", got)
	}
	if !errors.Is(err, media.ErrNotReadableByChild) {
		t.Fatalf("Probe() = %v, want it to unwrap to ErrNotReadableByChild: the child opened the "+
			"self-check's descriptor, so it is this file the child cannot open (#784)", err)
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Probe() = %v, want it to unwrap to fs.ErrPermission as well", err)
	}
	if errors.Is(err, media.ErrProbeDescriptorUnusable) {
		t.Errorf("Probe() = %v, want it not to unwrap to ErrProbeDescriptorUnusable — "+
			"internal/scanner stops the scan of the whole root for that, over one file", err)
	}
	checkInfo(t, info, media.Info{})
	if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), "Das Boot") {
		t.Errorf("Probe() error = %q, want it to name neither the root %q nor the file — "+
			"this string reaches a scan report", err.Error(), root)
	}
}
