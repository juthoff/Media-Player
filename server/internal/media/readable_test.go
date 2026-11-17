// Tests for what Probe returns for a library file the configured child
// identity cannot read (#780).
//
// Since #717 every ffprobe runs as Options.RunAs, and a file that identity
// cannot read — a 0600 file owned by whoever copied it onto the share — made
// the child's open of /dev/fd/3 fail. Probe reported that as
// ErrProbeDescriptorUnusable, and internal/scanner stops the scan of the whole
// root for that sentinel, so one private file froze its library. Probe now
// reads the answer off the mode it already fstat'd and refuses the file itself,
// with ErrNotReadableByChild, without forking anything.
//
// Package media_test: the claim is about the exported surface internal/scanner
// reaches — New, Options.RunAs, Probe and the sentinels. readableBy's own
// decision table is readable_internal_test.go's.
//
// Scenarios (TestProbeRefusesAFileTheChildCannotRead):
//  1. a 0600 file owned by this process, probed under a child identity of
//     65534/65534, is refused as not readable by the child — checks: that the
//     error unwraps to ErrNotReadableByChild and to fs.ErrPermission, that it
//     does not unwrap to ErrProbeDescriptorUnusable, that Info came back zero,
//     that the message names neither the root nor the file, and that the fake
//     ffprobe recorded no argv, so no child was started
//  2. the same file under no child identity is not refused — checks: the
//     error is nil and the fake recorded its argv. The check belongs to RunAs
//     alone: the server itself can read the file
//  3. a 0644 file under the same child identity is not refused as not
//     readable — checks: the error does not unwrap to ErrNotReadableByChild.
//     The falsifying case for scenario 1: a Probe that refused every file
//     under an identity would pass it. What the error is instead depends on
//     privilege (a non-root test cannot switch uid at all), so only the
//     negative is asserted
//
// Scenarios (TestProbeAsksTheModeAgainWhenTheDescriptorFails), root on linux
// only — a child under another uid needs setgroups, which only root may call,
// and the fake must be reachable by that uid, which a darwin root's per-user
// 0700 temporary directory is not:
//  4. a file chmod'ed to deny the child between the pre-fork check and the
//     child's open of /dev/fd/3 is refused as not readable by the child — the
//     fake ffprobe, running as the child, chmods its own fixture to 0000 and
//     then reports the EACCES descriptor failure. Checks: that the error
//     unwraps to ErrNotReadableByChild and fs.ErrPermission and not to
//     ErrProbeDescriptorUnusable, that Info came back zero, that the message
//     names neither the root nor the file, that the fixture's mode afterwards
//     is 0000 (the fake ran and raced the check), and that the log carries the
//     "stopped being readable" warning rather than the pre-fork one
//  5. the same descriptor failure on a file whose mode still lets the child
//     read it passes through as ErrProbeDescriptorUnusable — checks: that the
//     error unwraps to ErrProbeDescriptorUnusable and not to
//     ErrNotReadableByChild, that the fixture's mode afterwards is still 0644,
//     and that the log carries no "stopped being readable" warning. The
//     falsifying case for scenario 4: a Probe that turned every descriptor
//     failure under RunAs into a per-file refusal would pass it, and would hide
//     a broken /dev/fd behind one unmatched file per title
//
// Out of scope:
//   - A real ffprobe under a real uid switch, which needs root on linux:
//     integration_test.go's TestIntegrationProbeRunsAsTheChildIdentity.
//   - A real ffprobe losing that race: its window is a fork wide, so only a fake
//     that performs the chmod itself can land inside it deterministically.
//   - What internal/scanner does with the error: its probe_internal_test.go
//     asserts the classification and childidentity_test.go a whole scan.
package media_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/fakeexec"
	"github.com/juthoff/Media-Player/server/internal/media"
)

// unreadableChild is the child identity the scenarios probe under: the
// overflow uid and gid, which owns nothing a test creates.
var unreadableChild = media.Identity{UID: 65534, GID: 65534}

// TestProbeRefusesAFileTheChildCannotRead covers scenarios 1 to 3 in the file
// header.
func TestProbeRefusesAFileTheChildCannotRead(t *testing.T) {
	t.Parallel()

	if uint32(os.Getuid()) == unreadableChild.UID || uint32(os.Getgid()) == unreadableChild.GID {
		t.Skip("skipping: this process runs as the overflow uid or gid, so the fixture's owner " +
			"or group class would be the child's own")
	}

	tests := []struct {
		// name is the subtest's name.
		name string
		// mode is the permission the fixture is given.
		mode os.FileMode
		// runAs is the child identity the Prober is built with, nil for none.
		runAs *media.Identity
		// wantNotReadable is whether Probe must refuse the file with
		// ErrNotReadableByChild without starting ffprobe.
		wantNotReadable bool
		// wantSuccess is whether Probe must succeed, the fake having run.
		wantSuccess bool
	}{
		{
			name:            "a file only its owner may read is refused before ffprobe starts",
			mode:            0o600,
			runAs:           &unreadableChild,
			wantNotReadable: true,
		},
		{
			name:        "the same file under no child identity is probed",
			mode:        0o600,
			runAs:       nil,
			wantSuccess: true,
		},
		{
			name:  "a world-readable file under the child identity is not refused as unreadable",
			mode:  0o644,
			runAs: &unreadableChild,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error's sentinels, Info, the error text,
			// and whether the fake recorded an argv.
			t.Parallel()

			root, rel := mediaFile(t, "Das Boot.mkv", notMP4)
			if err := os.Chmod(filepath.Join(root, rel), tc.mode); err != nil {
				t.Fatalf("chmod %#o on the fixture: %v", tc.mode, err)
			}
			// A fake that answers with a valid document, so a probe that
			// reaches it succeeds and records its argv: in scenario 1 that
			// record is the evidence ffprobe was started when it must not be.
			binary, argvPath, _, _ := stageFakeBinary(t, "ffprobe", fakeOptions{
				stdout: `{"format":{"format_name":"matroska,webm"},"streams":[]}`,
			})
			prober, err := media.New(media.Options{
				Binary:            binary,
				Logger:            discardLogger(),
				RunAs:             tc.runAs,
				SkipArgvSelfCheck: true,
			})
			if err != nil {
				t.Fatalf("New() = %v, want a Prober", err)
			}

			info, err := prober.Probe(t.Context(), root, rel)

			if tc.wantSuccess {
				if err != nil {
					t.Errorf("Probe() = %v, want nil: with no child identity the server reads the "+
						"file itself, so there is nothing to refuse", err)
				}
				if recordedArguments(t, argvPath) == nil {
					t.Error("the fake ffprobe recorded no argv, want it to have run")
				}
				return
			}
			if !tc.wantNotReadable {
				if errors.Is(err, media.ErrNotReadableByChild) {
					t.Errorf("Probe() = %v, want it not to unwrap to ErrNotReadableByChild: a "+
						"world-readable file is readable to any identity", err)
				}
				return
			}

			if !errors.Is(err, media.ErrNotReadableByChild) {
				t.Fatalf("Probe() = %v, want it to unwrap to ErrNotReadableByChild: uid %d cannot "+
					"read a 0600 file it does not own (#780)", err, unreadableChild.UID)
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
			if argv := recordedArguments(t, argvPath); argv != nil {
				t.Errorf("the fake ffprobe recorded argv %q, want it never started: the refusal is "+
					"decided from the file's mode, before any child is forked", argv)
			}
		})
	}
}

// raceWarning is the substring of the warning Probe logs when the file's mode
// stopped letting the child read it between the pre-fork check and the child's
// open. The pre-fork refusal logs a different line, so finding this one is what
// proves scenario 4 took the post-fork branch.
const raceWarning = "stopped being readable by the identity ffprobe runs as"

// requireRootOnLinuxForAFake skips the calling test unless it runs as root on
// linux. Root, because a child under another uid needs setgroups. Linux,
// because the fake is a script under t.TempDir and the child must reach it:
// linux's os.TempDir is the world-traversable /tmp, while a darwin root's is a
// per-user directory only root may enter.
func requireRootOnLinuxForAFake(t *testing.T) {
	t.Helper()

	if runtime.GOOS != "linux" {
		t.Skipf("skipping: the child cannot reach a fake under %s's temporary directory", runtime.GOOS)
	}
	if os.Geteuid() != 0 {
		t.Skip("skipping: only root can start a child under another uid")
	}
}

// openToTheChild makes dir and its parent — the per-test directory t.TempDir
// creates 0700 — traversable by every uid, so a child under unreadableChild
// can run a script in dir or chmod a file in it.
func openToTheChild(t *testing.T, dir string) {
	t.Helper()

	for _, d := range []string{filepath.Dir(dir), dir} {
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatalf("chmod 0755 on %s: %v", d, err)
		}
	}
}

// TestProbeAsksTheModeAgainWhenTheDescriptorFails covers scenarios 4 and 5 in
// the file header: the check Probe repeats on the same descriptor when ffprobe
// reports it unusable, which is what keeps a chmod racing the fork a fact about
// one file rather than a reason to stop the whole root (#780).
func TestProbeAsksTheModeAgainWhenTheDescriptorFails(t *testing.T) {
	t.Parallel()

	requireRootOnLinuxForAFake(t)

	tests := []struct {
		// name is the subtest's name.
		name string
		// revoke is whether the fake chmods the fixture to 0000 before it
		// reports the descriptor failure, as a chmod racing the fork would.
		revoke bool
		// wantMode is the fixture's permission once Probe has returned.
		wantMode os.FileMode
		// wantNotReadable is whether Probe must report ErrNotReadableByChild;
		// otherwise it must pass ErrProbeDescriptorUnusable through.
		wantNotReadable bool
	}{
		{
			name:            "a file chmod'ed away from the child during the probe is refused as not readable",
			revoke:          true,
			wantMode:        0,
			wantNotReadable: true,
		},
		{
			name:     "a descriptor failure on a file the child can still read stays an unusable descriptor",
			revoke:   false,
			wantMode: 0o644,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error's sentinels, Info, the error text,
			// the fixture's mode afterwards, and the logged warning.
			t.Parallel()

			// Owned by the child and readable to it, so the pre-fork check
			// passes and the fork happens; owned by it so that the fake,
			// running as it, may chmod the file.
			root, rel := mediaFile(t, "Das Boot.mkv", notMP4)
			fixture := filepath.Join(root, rel)
			if err := os.Chown(fixture, int(unreadableChild.UID), int(unreadableChild.GID)); err != nil {
				t.Fatalf("chown %d:%d on the fixture: %v", unreadableChild.UID, unreadableChild.GID, err)
			}
			if err := os.Chmod(fixture, 0o644); err != nil {
				t.Fatalf("chmod 0644 on the fixture: %v", err)
			}
			openToTheChild(t, root)

			// The fixture's path is written into the script rather than
			// passed: ffprobe is only ever handed /dev/fd/3. Single-quoted,
			// and t.TempDir puts no apostrophe in a path.
			script := "#!/bin/sh\n"
			if tc.revoke {
				script += "chmod 0000 '" + fixture + "' || exit 99\n"
			}
			script += "printf '%s' '" + eaccesFailureJSON + "'\n" +
				"printf '%s\\n' '" + eaccesFailureStderr + "' >&2\n" +
				"exit 1\n"
			binDir := t.TempDir()
			openToTheChild(t, binDir)
			binary := filepath.Join(binDir, "ffprobe")
			fakeexec.WriteScript(t, binary, []byte(script))

			logger, logged := recordingLogger()
			prober, err := media.New(media.Options{
				Binary:            binary,
				Logger:            logger,
				RunAs:             &unreadableChild,
				SkipArgvSelfCheck: true,
			})
			if err != nil {
				t.Fatalf("New() = %v, want a Prober", err)
			}

			info, err := prober.Probe(t.Context(), root, rel)

			after, statErr := os.Stat(fixture)
			if statErr != nil {
				t.Fatalf("stat on the fixture after Probe: %v", statErr)
			}
			if got := after.Mode().Perm(); got != tc.wantMode {
				t.Fatalf("the fixture's mode after Probe = %#o, want %#o: the fake must have run as "+
					"the child and done exactly what the scenario stages, or nothing below means "+
					"anything", got, tc.wantMode)
			}

			if !tc.wantNotReadable {
				if !errors.Is(err, media.ErrProbeDescriptorUnusable) {
					t.Errorf("Probe() = %v, want it to unwrap to ErrProbeDescriptorUnusable: the "+
						"child may still read this file, so its failed open says /dev/fd is broken, "+
						"which every later probe will hit too", err)
				}
				if errors.Is(err, media.ErrNotReadableByChild) {
					t.Errorf("Probe() = %v, want it not to unwrap to ErrNotReadableByChild: blaming "+
						"a readable file would hide a broken deployment behind one unmatched file "+
						"per title", err)
				}
				if strings.Contains(logged(), raceWarning) {
					t.Errorf("log = %q, want no %q warning for a file whose mode never changed",
						logged(), raceWarning)
				}
				return
			}

			if !errors.Is(err, media.ErrNotReadableByChild) {
				t.Fatalf("Probe() = %v, want it to unwrap to ErrNotReadableByChild: the file's mode "+
					"denies the child now, so the failed open is this file's, not the root's (#780)", err)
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
			if !strings.Contains(logged(), raceWarning) {
				t.Errorf("log = %q, want the %q warning: without it the refusal came from the "+
					"pre-fork check, and the re-check after the failure is untested",
					logged(), raceWarning)
			}
		})
	}
}
