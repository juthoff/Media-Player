//go:build unix

// Tests for the unprivileged child identity (#717): the add-on's server stays
// root, and every ffprobe and ffmpeg it starts — directly or through
// internal/memlimit's trampoline — runs as a configured uid and gid instead.
//
// What can be proven without root is what each exec is built with, not what
// the kernel does with it: a non-root process cannot setuid to anyone, so the
// credential is asserted on the *exec.Cmd childCmd returns, and the kernel's
// side of the bargain is integration_test.go's root-only scenario. The one
// other thing a different uid changes is the descriptor self-check's
// throwaway file: on linux a child re-opening /dev/fd/3 is re-checked against
// the inode's own mode, so a file only root can read is a file the child
// cannot open, and the staging seam is asserted on the mode it leaves.
//
// Package media, not media_test: childCmd and stageDescriptorCheckFile are
// unexported, and the three constructors' carried identity is read through
// export_test.go's RunAsForTest accessors. The unix build constraint is
// syscall.Credential's, which windows does not have.
//
// Scenarios:
//  1. childCmd builds a command with no identity of its own when none is
//     configured — checks: cmd.Path, cmd.Args, cmd.Env (non-nil and empty),
//     cmd.Cancel (set, so it is a CommandContext), cmd.SysProcAttr.Setpgid
//     (true, so the child leads a process group of its own, #779) and
//     cmd.SysProcAttr.Credential (nil: a Credential of 0/0 would still call
//     setgroups, which a non-root server may not)
//  2. childCmd builds a command under the configured identity — checks: the
//     same four, SysProcAttr.Setpgid (true), then SysProcAttr.Credential.Uid,
//     .Gid, and .Groups an explicit empty slice, so the child gets none of
//     root's supplementary groups
//  3. New, NewThumbnailer and NewSubtitleConverter carry Options.RunAs into
//     what they build — checks, per constructor: RunAsForTest() is nil for a
//     nil RunAs and equals the configured Identity's UID and GID otherwise
//  4. the descriptor self-check's throwaway file is other-readable only when
//     a child identity is configured — checks: the file's permission bits
//     (0600 without, 0644 with), its content read from the returned handle,
//     which proves the offset is back at zero, and that the file exists at
//     its own name until the caller removes it
//  5. a throwaway file that cannot be created is reported as unstaged —
//     checks: that the error unwraps to errDescriptorCheckNotStaged and that
//     no file comes back
//  6. every exec site applies the configured identity, observed without root —
//     New, NewThumbnailer and NewSubtitleConverter with their self-checks on,
//     and Probe, Extract and ConvertSidecar. The identity is this process's own
//     uid and gid, which a non-root process still cannot switch to: the fork
//     calls setgroups for any Credential, and that needs privilege on linux
//     and darwin alike. checks, per site: that with no identity the fake
//     binary started (its argv file exists), and that with the identity it
//     never started (no argv file) and the returned error carries EPERM's
//     text. Skipped as root, where the switch succeeds and nothing fails.
//  7. a grandchild the child forked is gone once runChild returns (#779) —
//     after a normal exit with the grandchild detached from every stream,
//     after the context's deadline kills a child still running, and after
//     WaitDelay gives up on a grandchild still holding the child's stdout.
//     checks, per case: that the fake recorded the grandchild's pid, and that
//     within five seconds kill(pid, 0) answers ESRCH or, on linux,
//     /proc/<pid>/stat reports it a zombie
//  8. every exec site kills its child's process group after the child exits
//     (#779) — New, NewThumbnailer and NewSubtitleConverter with their
//     self-checks on, and Probe, Extract and ConvertSidecar, all with no
//     identity. checks, per site: that the fake recorded at least one
//     grandchild pid, and that each one is dead (as scenario 7) after the call
//     returns; the call's own error is not asserted
//  9. killGroup kills a live group — checks: killGroup's return (nil for a
//     running, unreaped child that leads its group) and that Wait reports the
//     leader killed by SIGKILL
//  10. childCmd's Cancel kills the leader only, and reports what exec.Cmd's
//     Cancel contract expects, called directly on a started command — a leader still
//     in its own group, a leader that moved itself into another process group
//     (skipped without /usr/bin/perl, which the fake uses to call setpgid), and
//     a child already reaped. checks: Cancel's return (nil for both live
//     leaders, matching os.ErrProcessDone for the reaped one), for the moved
//     leader that getpgid no longer names its own pid before Cancel, and for
//     the live ones that Wait reports the leader killed by SIGKILL
//  11. a run whose context is cancelled returns the kill as runChild's error —
//     the same two live leaders, cancelled once the fake reports it is ready.
//     checks: that runChild returns within ten seconds of starting, five for
//     the fake to get ready and five for the kill (no WaitDelay is set, so a
//     leader the group kill missed would hold it for the fake's full five
//     minutes), that the fake reported ready first, and that its error is an
//     *exec.ExitError whose wait status is a SIGKILL
//  12. startupDeadline bounds the wait for a fake to start by the test
//     binary's own deadline, not grandchildDeadline (#968) — a far deadline,
//     one closer than startupMargin plus grandchildDeadline, one already
//     past, and no deadline at all. checks: the returned time, equal to the
//     deadline less startupMargin, now plus grandchildDeadline (never less
//     than the old bound), or now plus startupFallback
//  13. childCmd's Cancel never signals the group (#999) — a leader that forked a
//     detached grandchild and then execs a five-minute sleep, cancelled directly
//     once its pid file holds a line. checks: Cancel's return (nil), that Wait
//     reports the leader killed by SIGKILL, and that the grandchild is still
//     running throughout a short grace period afterwards: kill(pid, 0) succeeds
//     and processGone reports false. The group is finishChild's to kill, once
//     the leader has exited and before it is reaped; here only cleanup's
//     release of its FIFO (releaseFIFO) ends it
//  14. finishChild hands kill the leader's pid and returns Wait's error (#999) —
//     a leader exiting 3 and a leader exiting 0, with a kill func that records
//     its argument and fails. checks: the pids kill was called with (exactly
//     one, cmd.Process.Pid), and finishChild's return — an *exec.ExitError with
//     ExitCode 3, or nil — so kill's own error is ignored
//  16. WaitDelay still bounds a run whose stdout is held by a descendant the
//     group kill cannot reach (#1080) — a leader that forks a child, moves it
//     into a process group of its own with setpgid, and exits 0 while that
//     child blocks until cleanup holding the leader's stdout pipe. checks:
//     that runChild's error matches exec.ErrWaitDelay, that it returns within
//     WaitDelay plus pipeHolderMargin, and that getpgid of the recorded pid no
//     longer names the leader's, so the holder really was outside the group
//
// Scenario 15, that on linux the group kill runs while the leader is an
// unreaped zombie, is finishchild_linux_test.go's, as are scenarios 17 to 19,
// that on linux a Cancel armed by armGroupCancel kills the group at once
// unless the reap has begun (#1087).
//
// Out of scope:
//   - That the kernel honours the credential: needs root, see
//     integration_test.go's TestIntegrationProbeRunsAsTheChildIdentity.
//   - That a grandchild which calls setsid or setpgid to leave the group is
//     killed: a group kill cannot reach it by construction; the linux
//     descendant sweep does, which sweep_linux_test.go pins with the sweep on.
//     It is off here, as in every parallel test. Scenario 16 pins what still
//     holds for one that keeps the child's stdout, that WaitDelay bounds the
//     run; scenario 10's moved leader leaves another running in the group it
//     moved to. Only cleanup ends either, by releasing the FIFO it blocks on
//     (releaseFIFO).
//   - That killGroup reports a group already gone as os.ErrProcessDone: the
//     only way to produce one on demand is to signal the group of a leader
//     already reaped, whose pid may by then be someone else's (#1000). That
//     case was dropped with the cleanup that SIGKILLed recorded pids; no test
//     here signals a pid it is not the unreaped parent of.
//   - A leader that leaves with setsid rather than setpgid: a group leader may
//     not call setsid, and Setpgid makes every child one, so setpgid into a
//     group its own forked child created is the only way out it has.
//   - killGroup on a pid recycled between the reap and the kill: on linux
//     finishChild kills before the reap, which finishchild_linux_test.go's
//     scenario 15 pins; elsewhere it kills after the reap, the residual race
//     finishChild's doc accepts on a dev-only platform, not reproducible on
//     demand.
//   - Which signal kills the group: the scenarios observe only that the
//     grandchild is gone. Every grandchild blocks reading a FIFO rather than
//     sleeping, so one the code under test leaves behind ends at cleanup
//     without a signal (releaseFIFO); leaders, the test's own children, are
//     killed through their os.Process handle.
//   - The self-checks after each constructor's first: scenario 6's
//     constructors stop at the first one, verifyProbeArgv, verifyExtractArgv
//     or verifyConvertArgv, so the descriptor and memory-ceiling checks behind
//     them are not reached. The root-only integration scenario runs them all
//     under the identity.
package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestChildCmd covers scenarios 1 and 2 in the file header.
func TestChildCmd(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// runAs is the identity handed to childCmd.
		runAs *Identity
		// wantCredential is whether SysProcAttr.Credential must be set.
		wantCredential bool
	}{
		{name: "no identity configured leaves the child as whoever the server is", runAs: nil},
		{
			name:           "a configured identity becomes the child's uid, gid and no groups",
			runAs:          &Identity{UID: 2001, GID: 2002},
			wantCredential: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: cmd.Path, cmd.Args, cmd.Env, cmd.Cancel,
			// cmd.SysProcAttr.Setpgid, cmd.SysProcAttr.Credential and, with an
			// identity, its Uid, Gid and Groups.
			t.Parallel()

			binary := filepath.Join(t.TempDir(), "ffprobe")
			args := []string{"-v", "error", probeDescriptorPath}

			cmd := childCmd(t.Context(), binary, args, tc.runAs)

			if cmd.Path != binary {
				t.Errorf("cmd.Path = %q, want %q", cmd.Path, binary)
			}
			if want := append([]string{binary}, args...); !slices.Equal(cmd.Args, want) {
				t.Errorf("cmd.Args = %q, want %q", cmd.Args, want)
			}
			// Non-nil and empty: a nil Env inherits this process's whole
			// environment, signing key included (#197).
			if cmd.Env == nil || len(cmd.Env) != 0 {
				t.Errorf("cmd.Env = %#v, want a non-nil empty slice — nil inherits the server's "+
					"environment, MEDIAPLAYER_STREAMING_SIGNING_KEY included", cmd.Env)
			}
			if cmd.Cancel == nil {
				t.Error("cmd.Cancel = nil, want it set: without exec.CommandContext a probe's " +
					"timeout never kills its child")
			}

			// Both cases: the child leads a process group of its own, so a
			// grandchild it forks can be killed with it (#779).
			if cmd.SysProcAttr == nil {
				t.Fatal("cmd.SysProcAttr = nil, want Setpgid set: without a process group of " +
					"its own, killing the child leaves any grandchild running (#779)")
			}
			if !cmd.SysProcAttr.Setpgid {
				t.Error("cmd.SysProcAttr.Setpgid = false, want true: without a process group of " +
					"its own, killing the child leaves any grandchild running (#779)")
			}

			if !tc.wantCredential {
				if cmd.SysProcAttr.Credential != nil {
					t.Errorf("cmd.SysProcAttr.Credential = %+v, want nil when no identity is "+
						"configured — a Credential of 0/0 would still call setgroups and fail for a "+
						"non-root server", *cmd.SysProcAttr.Credential)
				}
				return
			}
			if cmd.SysProcAttr.Credential == nil {
				t.Fatalf("cmd.SysProcAttr = %+v, want a Credential carrying %+v", cmd.SysProcAttr, *tc.runAs)
			}
			cred := cmd.SysProcAttr.Credential
			if cred.Uid != tc.runAs.UID {
				t.Errorf("Credential.Uid = %d, want %d", cred.Uid, tc.runAs.UID)
			}
			if cred.Gid != tc.runAs.GID {
				t.Errorf("Credential.Gid = %d, want %d", cred.Gid, tc.runAs.GID)
			}
			// Empty: the child must hold none of root's supplementary groups.
			// Non-nil as well, because childCmd states the empty list rather than
			// relying on linux's fork treating nil the same way.
			if cred.Groups == nil || len(cred.Groups) != 0 {
				t.Errorf("Credential.Groups = %#v, want an explicit empty slice — the child must "+
					"get no supplementary groups", cred.Groups)
			}
		})
	}
}

// TestConstructorsCarryRunAs covers scenario 3 in the file header.
func TestConstructorsCarryRunAs(t *testing.T) {
	t.Parallel()

	constructors := []struct {
		// name is the constructor's name, used as the subtest's.
		name string
		// build constructs against binary with runAs and returns what the
		// built value's RunAsForTest reports.
		build func(t *testing.T, binary string, runAs *Identity) *Identity
	}{
		{
			name: "New",
			build: func(t *testing.T, binary string, runAs *Identity) *Identity {
				t.Helper()
				p, err := NewForTest(Options{Binary: binary, Logger: discardLogger(), RunAs: runAs})
				if err != nil {
					t.Fatalf("New() = %v, want a Prober", err)
				}
				return p.RunAsForTest()
			},
		},
		{
			name: "NewThumbnailer",
			build: func(t *testing.T, binary string, runAs *Identity) *Identity {
				t.Helper()
				th, err := NewThumbnailerForTest(ThumbnailOptions{Binary: binary, Logger: discardLogger(), RunAs: runAs})
				if err != nil {
					t.Fatalf("NewThumbnailer() = %v, want a Thumbnailer", err)
				}
				return th.RunAsForTest()
			},
		},
		{
			name: "NewSubtitleConverter",
			build: func(t *testing.T, binary string, runAs *Identity) *Identity {
				t.Helper()
				c, err := NewSubtitleConverterForTest(SubtitleConverterOptions{Binary: binary, Logger: discardLogger(), RunAs: runAs})
				if err != nil {
					t.Fatalf("NewSubtitleConverter() = %v, want a SubtitleConverter", err)
				}
				return c.RunAsForTest()
			},
		},
	}
	identities := []struct {
		// name is the subtest's name.
		name string
		// runAs is the configured identity, nil for none.
		runAs *Identity
	}{
		{name: "no identity", runAs: nil},
		{name: "a configured identity", runAs: &Identity{UID: 2001, GID: 2002}},
	}

	for _, ctor := range constructors {
		for _, id := range identities {
			t.Run(ctor.name+"/"+id.name, func(t *testing.T) {
				// Attributes checked: RunAsForTest() — nil for no identity,
				// otherwise its UID and GID.
				t.Parallel()

				binary, _ := exitingBinary(t, "ffmpeg", "", "", 0)
				got := ctor.build(t, binary, id.runAs)

				if id.runAs == nil {
					if got != nil {
						t.Errorf("RunAsForTest() = %+v, want nil: no identity was configured", *got)
					}
					return
				}
				if got == nil {
					t.Fatalf("RunAsForTest() = nil, want %+v — the identity never reached the "+
						"value that execs the children", *id.runAs)
				}
				if *got != *id.runAs {
					t.Errorf("RunAsForTest() = %+v, want %+v", *got, *id.runAs)
				}
			})
		}
	}
}

// TestStageDescriptorCheckFile covers scenario 4 in the file header.
func TestStageDescriptorCheckFile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// runAs is the identity the check's child will run as.
		runAs *Identity
		// wantPerm is the permission the staged file must carry.
		wantPerm os.FileMode
	}{
		{
			// Unchanged from before #717: os.CreateTemp's own 0600, readable by
			// the server and the child it runs as itself.
			name:     "without a child identity the file stays private",
			runAs:    nil,
			wantPerm: 0o600,
		},
		{
			// A child under another uid re-opens /dev/fd/3 against the inode's
			// mode on linux; 0600 owned by root would fail every descriptor
			// check and refuse construction.
			name:     "with a child identity the file is other-readable",
			runAs:    &Identity{UID: 2001, GID: 2001},
			wantPerm: 0o644,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the staged file's permission bits, the bytes
			// read back from the returned handle, and that the file exists at
			// its name.
			t.Parallel()

			f, err := stageDescriptorCheckFile(descriptorCheckContent, tc.runAs)
			if err != nil {
				t.Fatalf("stageDescriptorCheckFile() = %v, want a staged file", err)
			}
			t.Cleanup(func() {
				f.Close()
				os.Remove(f.Name())
			})

			info, err := os.Stat(f.Name())
			if err != nil {
				t.Fatalf("stat of the staged file %s: %v — it must exist until the caller removes it",
					f.Name(), err)
			}
			if got := info.Mode().Perm(); got != tc.wantPerm {
				t.Errorf("staged file mode = %#o, want %#o", got, tc.wantPerm)
			}
			got, err := io.ReadAll(f)
			if err != nil {
				t.Fatalf("reading the staged file through its handle: %v", err)
			}
			if !slices.Equal(got, descriptorCheckContent) {
				t.Errorf("read %v from the staged handle, want %v — the file must be rewound "+
					"before a child inherits the descriptor", got, descriptorCheckContent)
			}
		})
	}
}

// TestStageDescriptorCheckFileCannotStage covers scenario 5 in the file
// header. Not parallel: unstageableTempDir sets TMPDIR for the process.
func TestStageDescriptorCheckFileCannotStage(t *testing.T) {
	// Attributes checked: that the error unwraps to errDescriptorCheckNotStaged,
	// and that the returned file is nil.
	unstageableTempDir(t)

	f, err := stageDescriptorCheckFile(descriptorCheckContent, &Identity{UID: 2001, GID: 2001})
	if f != nil {
		f.Close()
		os.Remove(f.Name())
		t.Errorf("stageDescriptorCheckFile() returned a file %s alongside a failure", f.Name())
	}
	if !errors.Is(err, errDescriptorCheckNotStaged) {
		t.Errorf("stageDescriptorCheckFile() = %v, want it to unwrap to errDescriptorCheckNotStaged — "+
			"the callers tell \"never asked\" from \"answered and failed\" by it", err)
	}
}

// TestEveryExecSiteAppliesRunAs covers scenario 6 in the file header.
//
// childCmd's Credential is what turns into setgroups, setgid and setuid in
// the forked child before it execs. A non-root process asking for its own
// uid and gid still fails the first of those with EPERM, so the fork reports
// that error and the binary is never executed. That failure is the
// observation: an exec site that dropped runAs would run the fake as this
// process and record its argv.
func TestEveryExecSiteAppliesRunAs(t *testing.T) {
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("as root the switch to any identity succeeds, so there is no failure to observe; " +
			"integration_test.go's root-only scenario covers this case")
	}

	// The identity run never starts, so the staged files' content is moot.
	root := stageExecSiteRoot(t)
	ownIdentity := &Identity{UID: uint32(os.Getuid()), GID: uint32(os.Getgid())}

	for _, tc := range execSites(root) {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whether the fake recorded its argv, with no
			// identity and with one, and the identity run's error text.
			t.Parallel()

			// The control: the same site and fake with no identity does start
			// the binary, so an absent argv file below is the credential's
			// doing rather than a fake that never runs.
			controlBinary, controlArgv := exitingBinary(t, tc.binaryName, "", "", 0)
			_ = tc.run(t, controlBinary, nil)
			if _, err := os.Stat(controlArgv); err != nil {
				t.Fatalf("with no identity the fake did not record its argv (%v); the scenario "+
					"cannot tell a dropped identity from a fake that never runs", err)
			}

			binary, argvPath := exitingBinary(t, tc.binaryName, "", "", 0)
			err := tc.run(t, binary, ownIdentity)

			if err == nil || !strings.Contains(err.Error(), syscall.EPERM.Error()) {
				t.Errorf("%s as uid %d gid %d = %v, want an error carrying %q — without "+
					"privilege the fork's setgroups fails, so any other outcome means this site "+
					"started its child without the configured Credential",
					tc.name, ownIdentity.UID, ownIdentity.GID, err, syscall.EPERM.Error())
			}
			if _, statErr := os.Stat(argvPath); !errors.Is(statErr, fs.ErrNotExist) {
				t.Errorf("the fake recorded an argv at %s (stat: %v), want it never executed: this "+
					"site ran ffprobe or ffmpeg as the server instead of as the configured identity",
					argvPath, statErr)
			}
		})
	}
}

// execSite is one place this package execs ffprobe or ffmpeg, driven through
// the public entry point that reaches it. Shared by scenarios 6 and 8.
type execSite struct {
	// name is the exec site, used as the subtest's name.
	name string
	// binaryName is what the fake is called.
	binaryName string
	// run constructs against binary with runAs and drives the exec site,
	// returning the error the site reports.
	run func(t *testing.T, binary string, runAs *Identity) error
}

// stageExecSiteRoot returns a library root holding the film.mp4 and film.srt
// that execSites' runtime sites open. Their content is one byte: every fake
// that reads them ignores what is there.
func stageExecSiteRoot(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	for _, name := range []string{"film.mp4", "film.srt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0o600); err != nil {
			t.Fatalf("staging %s: %v", name, err)
		}
	}
	return root
}

// execSites lists every exec site in the package: the three constructors with
// their self-checks on, and Probe, Extract and ConvertSidecar on a value built
// with them off, each opening its file under root (stageExecSiteRoot).
func execSites(root string) []execSite {
	return []execSite{
		{
			name:       "New's self-checks",
			binaryName: "ffprobe",
			run: func(t *testing.T, binary string, runAs *Identity) error {
				t.Helper()
				_, err := New(Options{Binary: binary, Logger: discardLogger(), RunAs: runAs})
				return err
			},
		},
		{
			name:       "NewThumbnailer's self-checks",
			binaryName: "ffmpeg",
			run: func(t *testing.T, binary string, runAs *Identity) error {
				t.Helper()
				_, err := NewThumbnailer(ThumbnailOptions{Binary: binary, Logger: discardLogger(), RunAs: runAs})
				return err
			},
		},
		{
			name:       "NewSubtitleConverter's self-checks",
			binaryName: "ffmpeg",
			run: func(t *testing.T, binary string, runAs *Identity) error {
				t.Helper()
				_, err := NewSubtitleConverter(SubtitleConverterOptions{Binary: binary, Logger: discardLogger(), RunAs: runAs})
				return err
			},
		},
		{
			name:       "Probe",
			binaryName: "ffprobe",
			run: func(t *testing.T, binary string, runAs *Identity) error {
				t.Helper()
				p, err := NewForTest(Options{Binary: binary, Logger: discardLogger(), RunAs: runAs})
				if err != nil {
					t.Fatalf("New() = %v, want a Prober", err)
				}
				_, err = p.Probe(t.Context(), root, "film.mp4")
				return err
			},
		},
		{
			name:       "Extract",
			binaryName: "ffmpeg",
			run: func(t *testing.T, binary string, runAs *Identity) error {
				t.Helper()
				th, err := NewThumbnailerForTest(ThumbnailOptions{Binary: binary, Logger: discardLogger(), RunAs: runAs})
				if err != nil {
					t.Fatalf("NewThumbnailer() = %v, want a Thumbnailer", err)
				}
				_, err = th.Extract(t.Context(), root, "film.mp4", time.Minute, 0)
				return err
			},
		},
		{
			name:       "ConvertSidecar",
			binaryName: "ffmpeg",
			run: func(t *testing.T, binary string, runAs *Identity) error {
				t.Helper()
				c, err := NewSubtitleConverterForTest(SubtitleConverterOptions{Binary: binary, Logger: discardLogger(), RunAs: runAs})
				if err != nil {
					t.Fatalf("NewSubtitleConverter() = %v, want a SubtitleConverter", err)
				}
				_, err = c.ConvertSidecar(t.Context(), root, "film.srt", "subrip")
				return err
			},
		},
	}
}

// grandchildDeadline is how long a scenario waits for a grandchild to be gone
// after the call that should have killed it returns. A SIGKILL lands in
// microseconds; the margin is for a loaded CI host, and a grandchild that
// survives blocks until cleanup (releaseFIFO), so the wait cannot pass by
// accident. It bounds kills only: a wait for a fake to start runs to
// startupDeadline.
const grandchildDeadline = 5 * time.Second

// forkingBinary stages a fake named name that starts a grandchild blocked
// reading releasePath (releaseFIFO), appends the grandchild's pid as one line
// to pidPath, and then runs tail. detached redirects all three of the
// grandchild's streams to /dev/null; otherwise it keeps the fake's stdout, as a
// helper ffmpeg left holding its parent's pipe would. cat writes nothing to it:
// nothing is ever written into the FIFO.
//
// A plain sh background job, not setsid: without job control it stays in the
// fake's own process group, which is what a forked ffmpeg helper does, and the
// group is the thing #779 kills. cat is named by absolute path because
// childCmd empties the environment, PATH included.
func forkingBinary(t *testing.T, name, pidPath, releasePath string, detached bool, tail string) string {
	t.Helper()

	redirect := "</dev/null 2>/dev/null"
	if detached {
		redirect = "</dev/null >/dev/null 2>&1"
	}
	body := fmt.Sprintf("/bin/cat '%s' %s &\necho $! >> '%s'\n%s", releasePath, redirect, pidPath, tail)
	binary, _ := stageSelfCheckBinary(t, name, body)
	return binary
}

// releaseFIFO creates a FIFO under a fresh t.TempDir, holds it open for
// reading and writing until t's cleanup closes it, and returns its path. A
// grandchild a fake starts blocks reading it in place of sleeping, so a run in
// which the code under test leaves a grandchild behind — every red run — still
// leaves nothing on the host: once the test's descriptor closes, the FIFO has
// no writer and the reader sees EOF and exits (#1000).
//
// No signal is sent, so cleanup can never reach a pid that has been reaped and
// reused; the grandchildren are not the test's children, and their pids are
// not its to signal. The descriptor is opened O_RDWR so the open does not block
// for a reader, and close-on-exec, as os.OpenFile always opens, so no child
// inherits a writer that would keep its siblings blocked past cleanup.
//
// One window stays open: a grandchild that reaches its open only after cleanup
// finds no writer and blocks in the open itself. That needs a test to end while
// the grandchild is still being exec'd, and every scenario waits at least for
// the fork's pid line and the call it is about.
func releaseFIFO(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "release")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatalf("creating the release FIFO: %v", err)
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("holding the release FIFO open: %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return path
}

// recordedGrandchildPIDs reads the pids a forkingBinary fake appended to
// pidPath, and fails the test when there are none: a fake that never forked
// leaves nothing for the scenario to observe.
func recordedGrandchildPIDs(t *testing.T, pidPath string) []int {
	t.Helper()

	raw, err := os.ReadFile(pidPath)
	if err != nil {
		t.Fatalf("reading the grandchild pid file: %v — the fake never ran or never forked", err)
	}
	var pids []int
	for line := range strings.FieldsSeq(string(raw)) {
		pid, err := strconv.Atoi(line)
		if err != nil || pid <= 0 {
			t.Fatalf("grandchild pid file holds %q, want one positive pid per line", raw)
		}
		pids = append(pids, pid)
	}
	if len(pids) == 0 {
		t.Fatal("the grandchild pid file is empty — the fake never forked")
	}
	return pids
}

// processGone reports whether pid no longer runs: kill(pid, 0) answers ESRCH,
// or, where /proc exists, the process is a zombie. A zombie has been killed
// and only waits for a reaper, which in a container whose init does not reap
// may never come, so it counts as gone.
func processGone(pid int) bool {
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return true
	}
	state, err := procState(pid)
	return err == nil && state == "Z"
}

// procState returns the state field of /proc/<pid>/stat — the first field
// after the command name, which is in parentheses and may itself contain
// spaces and parentheses — or the read's error. It returns "" and a nil error
// for a stat line with no field after the name. Shared by processGone and
// finishchild_linux_test.go's scenario 15; where /proc does not exist, the
// read's error is all it returns.
func procState(pid int) (string, error) {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return "", err
	}
	stat := string(raw)
	fields := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
	if len(fields) == 0 {
		return "", nil
	}
	return fields[0], nil
}

// requireGrandchildrenGone fails the test for every pid recorded in pidPath
// still running grandchildDeadline after it is called. Shared by scenarios 7
// and 8.
func requireGrandchildrenGone(t *testing.T, pidPath string) {
	t.Helper()

	pids := recordedGrandchildPIDs(t, pidPath)
	deadline := time.Now().Add(grandchildDeadline)
	for {
		alive := slices.DeleteFunc(slices.Clone(pids), processGone)
		if len(alive) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("grandchild pid(s) %v still running %v after the call returned, want them "+
				"killed with the child's process group (#779)", alive, grandchildDeadline)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// cancelOncePIDRecorded calls cancel as soon as pidPath holds a whole line —
// not merely exists, since the shell creates the file before echo writes into
// it — or at deadline if it never does, so the goroutine running it always
// ends, and as soon as ctx, which cancel belongs to, is done by any other
// route. Callers pass testStartupDeadline: the wait is for a fake to start, so
// a fixed bound cancels before the fork under load (#968). It takes the
// deadline rather than a *testing.T, which a goroutine outliving its test may
// not touch.
func cancelOncePIDRecorded(ctx context.Context, cancel context.CancelFunc, pidPath string, deadline time.Time) {
	defer cancel()

	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(pidPath); err == nil && bytes.HasSuffix(raw, []byte("\n")) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// TestRunChildKillsGrandchildren covers scenario 7 in the file header.
func TestRunChildKillsGrandchildren(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// detached is whether the grandchild lets go of the fake's stdout.
		detached bool
		// tail is what the fake runs after forking.
		tail string
		// cancelAfterFork cancels the run's context once the fake has
		// recorded its grandchild, so cmd.Cancel kills a child still running.
		cancelAfterFork bool
		// captureStdout sets cmd.Stdout to a buffer, so the child's stdout is
		// a pipe the run waits on.
		captureStdout bool
		// waitDelay is cmd.WaitDelay.
		waitDelay time.Duration
	}{
		{
			name:     "a child that exits normally leaves no detached grandchild behind",
			detached: true,
			tail:     "exit 0\n",
		},
		{
			// exec, so the process the cancellation kills is the fake itself,
			// still running; the grandchild was forked before it. Cancelled on
			// the pid file rather than on a timer: a freshly staged script's
			// first exec can take longer than any short deadline, and a
			// cancellation before the fork leaves nothing to observe.
			name:            "a child killed by its context's cancellation takes its grandchild with it",
			detached:        true,
			tail:            "exec /bin/sleep 300\n",
			cancelAfterFork: true,
		},
		{
			// The grandchild holds the stdout pipe, so elsewhere the run
			// returns only when WaitDelay gives up on it; on linux the group
			// kill closes the pipe before Wait, so WaitDelay is never reached
			// here. Scenario 16 pins the linux WaitDelay path, with a holder
			// outside the group.
			name:          "a grandchild holding the child's stdout past WaitDelay is killed",
			detached:      false,
			tail:          "exit 0\n",
			captureStdout: true,
			waitDelay:     200 * time.Millisecond,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the grandchild pid the fake recorded, and
			// that it is dead (ESRCH or a zombie) within grandchildDeadline of
			// runChild returning.
			t.Parallel()

			pidPath := filepath.Join(t.TempDir(), "grandchild.pid")
			binary := forkingBinary(t, "ffmpeg", pidPath, releaseFIFO(t), tc.detached, tc.tail)

			ctx := t.Context()
			if tc.cancelAfterFork {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
				go cancelOncePIDRecorded(ctx, cancel, pidPath, testStartupDeadline(t))
			}
			cmd := childCmd(ctx, binary, nil, nil)
			if tc.captureStdout {
				cmd.Stdout = &bytes.Buffer{}
			}
			cmd.WaitDelay = tc.waitDelay

			// The run's error is not the subject: the deadline case reports
			// the kill, the WaitDelay case exec.ErrWaitDelay off linux (on
			// linux the group kill closes the pipe before Wait, so nil).
			_ = runChild(ctx, cmd, discardLogger())

			requireGrandchildrenGone(t, pidPath)
		})
	}
}

// pipeHolderProgram is the perl program scenario 16's fake runs, with the pid
// file and the release FIFO (releaseFIFO) as its two arguments. It forks a
// child that makes a process group of its own and execs a cat blocked reading
// the FIFO, keeping the stdout it inherited — the fake's, the pipe runChild
// waits on — and sending stdin and stderr to /dev/null. The fake appends the
// child's pid to the pid file and exits 0, so the group it leads is left
// without the one process holding the pipe.
//
// Both sides set the child's group, the usual idiom, so the move is done
// before the leader exits whichever runs first. No single quote anywhere: the
// fake hands it to perl inside one.
const pipeHolderProgram = `use POSIX ();
my ($pids, $release) = @ARGV;
my $c = fork();
die "fork: $!" unless defined $c;
if ($c == 0) {
  POSIX::setpgid(0, 0);
  open(STDIN, "<", "/dev/null"); open(STDERR, ">", "/dev/null");
  exec "/bin/cat", $release; exit 1;
}
POSIX::setpgid($c, $c);
open(my $p, ">>", $pids) or die "pid file: $!"; print $p "$c\n"; close $p;
exit 0;
`

// pipeHolderWaitDelay is cmd.WaitDelay in scenario 16: how long runChild
// waits on the held pipe before giving up on it.
const pipeHolderWaitDelay = 200 * time.Millisecond

// pipeHolderMargin is how much longer than pipeHolderWaitDelay scenario 16
// lets runChild take. Most of it covers a freshly staged fake's slow first
// exec under a loaded make test (#968); a holder WaitDelay failed to give up
// on would hold the run until cleanup releases its FIFO, so the bound cannot
// pass by accident.
const pipeHolderMargin = 30 * time.Second

// TestRunChildGivesUpOnAPipeHolderOutsideTheGroup covers scenario 16 in the
// file header.
func TestRunChildGivesUpOnAPipeHolderOutsideTheGroup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
	}{
		{name: "a stdout holder that left the group with setpgid is given up on after WaitDelay"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: runChild's error (exec.ErrWaitDelay), the
			// run's elapsed time, and getpgid of the recorded holder pid.
			t.Parallel()

			if _, err := os.Stat(perlPath); err != nil {
				t.Skipf("%s is not available (%v); the fake needs it to call setpgid", perlPath, err)
			}
			pidPath := filepath.Join(t.TempDir(), "holder.pid")
			body := "exec " + perlPath + " -e '" + pipeHolderProgram + "' '" + pidPath + "' '" + releaseFIFO(t) + "'\n"
			binary, _ := stageSelfCheckBinary(t, "ffmpeg", body)

			cmd := childCmd(t.Context(), binary, nil, nil)
			cmd.Stdout = &bytes.Buffer{}
			cmd.WaitDelay = pipeHolderWaitDelay

			start := time.Now()
			err := runChild(t.Context(), cmd, discardLogger())
			elapsed := time.Since(start)

			if !errors.Is(err, exec.ErrWaitDelay) {
				t.Errorf("runChild() = %v, want an error matching exec.ErrWaitDelay: the holder "+
					"outside the group keeps the stdout pipe open, so only WaitDelay ends the run", err)
			}
			if bound := pipeHolderWaitDelay + pipeHolderMargin; elapsed >= bound {
				t.Errorf("runChild took %v, want under %v: WaitDelay must bound a run whose pipe "+
					"a descendant outside the group still holds", elapsed, bound)
			}

			holder := recordedGrandchildPIDs(t, pidPath)[0]
			pgid, err := syscall.Getpgid(holder)
			if err != nil {
				t.Fatalf("getpgid(%d): %v, want the holder still blocked: gone means the group "+
					"kill reached it, so it never left the group and this case proves nothing", holder, err)
			}
			if pgid == cmd.Process.Pid {
				t.Errorf("getpgid(%d) = %d, the leader's own group, want another: the holder never "+
					"left the group, so the group kill could reach it and this case proves nothing",
					holder, pgid)
			}
		})
	}
}

// TestEveryExecSiteKillsItsProcessGroup covers scenario 8 in the file header.
//
// Each site's fake forks a detached grandchild and exits 0. What each call
// returns depends on the site — a self-check refuses the empty output, Probe
// cannot parse it — and is not the subject; the grandchild is.
func TestEveryExecSiteKillsItsProcessGroup(t *testing.T) {
	t.Parallel()

	root := stageExecSiteRoot(t)

	for _, tc := range execSites(root) {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the grandchild pid(s) the fake recorded, and
			// that each is dead (ESRCH or a zombie) within grandchildDeadline
			// of the call returning.
			t.Parallel()

			pidPath := filepath.Join(t.TempDir(), "grandchild.pid")
			binary := forkingBinary(t, tc.binaryName, pidPath, releaseFIFO(t), true, "exit 0\n")

			_ = tc.run(t, binary, nil)

			requireGrandchildrenGone(t, pidPath)
		})
	}
}

// perlPath is the interpreter groupLeavingLeader's fake runs. Named by
// absolute path because childCmd empties the environment, PATH included.
const perlPath = "/usr/bin/perl"

// groupLeavingProgram is the perl program groupLeavingLeader's fake runs, with
// the ready file, the pid file and the release FIFO (releaseFIFO) as its three
// arguments. It forks a child that makes a process group of its own and execs a
// cat blocked reading the FIFO, then moves itself into that group — so the
// group childCmd made it lead is left with no member — appends the child's
// pid and its own to the pid file, writes one line to the ready file, and
// execs a five-minute sleep under its own pid.
//
// setpgid rather than setsid because a group leader may not call setsid, and
// Setpgid makes the fake one. Both sides set the child's group, the usual
// idiom, so it exists before the leader joins it whichever runs first. No
// single quote anywhere: the fake hands it to perl inside one.
const groupLeavingProgram = `use POSIX ();
my ($ready, $pids, $release) = @ARGV;
my $c = fork();
die "fork: $!" unless defined $c;
if ($c == 0) { POSIX::setpgid(0, 0); exec "/bin/cat", $release; exit 1; }
POSIX::setpgid($c, $c);
POSIX::setpgid(0, $c) or die "setpgid: $!";
open(my $p, ">>", $pids) or die "pid file: $!"; print $p "$c\n$$\n"; close $p;
open(my $r, ">", $ready) or die "ready file: $!"; print $r "moved\n"; close $r;
exec "/bin/sleep", "300";
`

// leaderSetup stages a fake child that, once started, keeps running for five
// minutes as the same pid. Shared by scenarios 10 and 11.
type leaderSetup struct {
	// name is the subtest's name.
	name string
	// stage writes the fake and returns its path. The fake appends every pid
	// it leaves running, its own included, to pidPath, and writes one line to
	// readyPath once it is in the state the scenario is about. A process it
	// forks blocks reading releasePath (releaseFIFO) rather than sleeping.
	stage func(t *testing.T, pidPath, readyPath, releasePath string) string
	// leftGroup is whether the fake moves itself out of the group it leads.
	leftGroup bool
}

// leaderSetups lists the two live leaders scenarios 10 and 11 cancel: one
// still in the process group childCmd made it lead, and one that left it.
func leaderSetups() []leaderSetup {
	return []leaderSetup{
		{
			name:  "a leader still in its own group",
			stage: sleepingLeader,
		},
		{
			name:      "a leader that moved itself into another group",
			stage:     groupLeavingLeader,
			leftGroup: true,
		},
	}
}

// sleepingLeader stages a fake that records its pid, reports ready and execs a
// five-minute sleep, staying the leader of its own group throughout. It forks
// nothing, so releasePath goes unused.
func sleepingLeader(t *testing.T, pidPath, readyPath, _ string) string {
	t.Helper()

	body := "echo $$ >> '" + pidPath + "'\n" +
		"echo ready > '" + readyPath + "'\n" +
		"exec /bin/sleep 300\n"
	binary, _ := stageSelfCheckBinary(t, "ffmpeg", body)
	return binary
}

// groupLeavingLeader stages a fake that runs groupLeavingProgram, skipping the
// test where perlPath does not exist: /bin/sh has no builtin that calls
// setpgid on itself.
func groupLeavingLeader(t *testing.T, pidPath, readyPath, releasePath string) string {
	t.Helper()

	if _, err := os.Stat(perlPath); err != nil {
		t.Skipf("%s is not available (%v); the fake needs it to call setpgid", perlPath, err)
	}
	body := "exec " + perlPath + " -e '" + groupLeavingProgram + "' '" + readyPath + "' '" + pidPath +
		"' '" + releasePath + "'\n"
	binary, _ := stageSelfCheckBinary(t, "ffmpeg", body)
	return binary
}

// startupMargin is how long before the test binary's own deadline a wait for a
// fake to start gives up, so the scenario still reports which fake never
// started — and its cleanups still kill what did — before go test panics on
// its -timeout.
const startupMargin = 30 * time.Second

// startupFallback bounds a wait for a fake to start when the test binary has no
// deadline (-timeout 0), so a fake that never starts fails the test instead of
// hanging it.
const startupFallback = 2 * time.Minute

// startupDeadline returns when a wait for a freshly staged fake to start —
// exec, fork, write its pid or ready file — gives up, given the test binary's
// deadline as testing.T.Deadline reports it.
//
// Unlike a kill, which lands in microseconds and is bounded by
// grandchildDeadline, a start is scheduling: under a loaded make test a fake's
// first exec can take longer than any fixed bound (#968). So the wait runs to
// startupMargin before the binary's deadline, never less than
// grandchildDeadline from now, and startupFallback from now when there is no
// deadline.
func startupDeadline(now, testDeadline time.Time, hasDeadline bool) time.Time {
	if !hasDeadline {
		return now.Add(startupFallback)
	}
	floor := now.Add(grandchildDeadline)
	if bound := testDeadline.Add(-startupMargin); bound.After(floor) {
		return bound
	}
	return floor
}

// testStartupDeadline is startupDeadline for t's test binary, measured from
// now.
func testStartupDeadline(t *testing.T) time.Time {
	t.Helper()

	testDeadline, ok := t.Deadline()
	return startupDeadline(time.Now(), testDeadline, ok)
}

// waitForReady waits, until the testStartupDeadline taken when it is called,
// for readyPath to hold a whole line, and fails the test when it never does:
// the fake died or never reached the state the scenario needs.
func waitForReady(t *testing.T, readyPath string) {
	t.Helper()

	start := time.Now()
	deadline := testStartupDeadline(t)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(readyPath); err == nil && bytes.HasSuffix(raw, []byte("\n")) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the fake did not report ready within %v", deadline.Sub(start).Round(time.Millisecond))
}

// TestStartupDeadline covers scenario 12 in the file header.
func TestStartupDeadline(t *testing.T) {
	t.Parallel()

	// now is the fixed instant every case measures from.
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		// name is the subtest's name.
		name string
		// testDeadline is the deadline handed to startupDeadline.
		testDeadline time.Time
		// hasDeadline is whether the test binary reports a deadline at all.
		hasDeadline bool
		// want is the time startupDeadline must return.
		want time.Time
	}{
		{
			// Attributes checked: the returned time is testDeadline less startupMargin.
			name:         "a far deadline leaves startupMargin before it",
			testDeadline: now.Add(10 * time.Minute),
			hasDeadline:  true,
			want:         now.Add(10 * time.Minute).Add(-startupMargin),
		},
		{
			// Attributes checked: the returned time is now plus grandchildDeadline.
			name:         "a deadline closer than startupMargin plus grandchildDeadline keeps the old bound",
			testDeadline: now.Add(20 * time.Second),
			hasDeadline:  true,
			want:         now.Add(grandchildDeadline),
		},
		{
			// Attributes checked: the returned time is now plus grandchildDeadline.
			name:         "a deadline already past keeps the old bound",
			testDeadline: now.Add(-time.Minute),
			hasDeadline:  true,
			want:         now.Add(grandchildDeadline),
		},
		{
			// Attributes checked: the returned time is now plus startupFallback.
			name:         "no deadline falls back to startupFallback",
			testDeadline: time.Time{},
			hasDeadline:  false,
			want:         now.Add(startupFallback),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := startupDeadline(now, tt.testDeadline, tt.hasDeadline)
			if !got.Equal(tt.want) {
				t.Errorf("startupDeadline(%v, %v, %v) = %v, want %v",
					now, tt.testDeadline, tt.hasDeadline, got, tt.want)
			}
		})
	}
}

// requireKilledBySIGKILL fails the test unless err is an *exec.ExitError whose
// wait status says the process died of SIGKILL. what names the call that
// returned err.
func requireKilledBySIGKILL(t *testing.T, what string, err error) {
	t.Helper()

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("%s = %v (%T), want an *exec.ExitError for a child killed by SIGKILL", what, err, err)
	}
	status, ok := exitErr.Sys().(syscall.WaitStatus)
	if !ok {
		t.Fatalf("%s's ExitError carries %T, want a syscall.WaitStatus", what, exitErr.Sys())
	}
	if !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Errorf("%s = %v, want the child killed by SIGKILL", what, err)
	}
}

// TestKillGroup covers scenario 9 in the file header.
func TestKillGroup(t *testing.T) {
	t.Parallel()

	t.Run("a running child's group is killed", func(t *testing.T) {
		// Attributes checked: killGroup's return, and Wait's error (SIGKILL).
		t.Parallel()

		dir := t.TempDir()
		binary := sleepingLeader(t, filepath.Join(dir, "pids"), filepath.Join(dir, "ready"), "")

		cmd := childCmd(t.Context(), binary, nil, nil)
		if err := cmd.Start(); err != nil {
			t.Fatalf("starting the fake: %v", err)
		}

		if err := killGroup(cmd.Process.Pid); err != nil {
			t.Errorf("killGroup(%d) = %v, want nil for a group whose leader is running", cmd.Process.Pid, err)
		}
		requireKilledBySIGKILL(t, "Wait after killGroup", cmd.Wait())
	})
}

// TestChildCmdCancel covers scenario 10 in the file header.
func TestChildCmdCancel(t *testing.T) {
	t.Parallel()

	for _, tc := range leaderSetups() {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: Cancel's return (nil), for the moved leader
			// getpgid before Cancel, and Wait's error (SIGKILL).
			t.Parallel()

			dir := t.TempDir()
			pidPath := filepath.Join(dir, "pids")
			readyPath := filepath.Join(dir, "ready")
			binary := tc.stage(t, pidPath, readyPath, releaseFIFO(t))

			cmd := childCmd(t.Context(), binary, nil, nil)
			if err := cmd.Start(); err != nil {
				t.Fatalf("starting the fake: %v", err)
			}
			// Wait on every path, so the fake is reaped whatever fails below.
			// waitResult is Wait's answer, safe to read once waited is closed.
			var waitResult error
			waited := make(chan struct{})
			go func() {
				waitResult = cmd.Wait()
				close(waited)
			}()
			defer func() {
				_ = cmd.Process.Kill()
				<-waited
			}()
			waitForReady(t, readyPath)

			pid := cmd.Process.Pid
			if tc.leftGroup {
				pgid, err := syscall.Getpgid(pid)
				if err != nil {
					t.Fatalf("getpgid(%d): %v", pid, err)
				}
				if pgid == pid {
					t.Fatalf("getpgid(%d) = its own pid, want another group: the fake never left "+
						"the group it leads, so this case proves nothing", pid)
				}
			}

			if err := cmd.Cancel(); err != nil {
				t.Errorf("Cancel() = %v, want nil: the leader was running and was killed", err)
			}

			select {
			case <-waited:
				requireKilledBySIGKILL(t, "Wait after Cancel", waitResult)
			case <-time.After(grandchildDeadline):
				t.Errorf("the leader still ran %v after Cancel, want it killed even outside "+
					"the group it leads", grandchildDeadline)
			}
		})
	}

	t.Run("a child already reaped", func(t *testing.T) {
		// Attributes checked: Cancel's return matches os.ErrProcessDone.
		t.Parallel()

		binary, _ := exitingBinary(t, "ffmpeg", "", "", 0)
		cmd := childCmd(t.Context(), binary, nil, nil)
		if err := cmd.Run(); err != nil {
			t.Fatalf("running the fake: %v, want a clean exit", err)
		}

		if err := cmd.Cancel(); !errors.Is(err, os.ErrProcessDone) {
			t.Errorf("Cancel() = %v, want an error matching os.ErrProcessDone — anything else "+
				"after a clean exit makes Wait report a failure the child never had", err)
		}
	})
}

// TestRunChildCancelledReportsTheKill covers scenario 11 in the file header.
func TestRunChildCancelledReportsTheKill(t *testing.T) {
	t.Parallel()

	for _, tc := range leaderSetups() {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that runChild returns within
			// grandchildDeadline of the cancellation, and its error (an
			// *exec.ExitError for SIGKILL).
			t.Parallel()

			dir := t.TempDir()
			pidPath := filepath.Join(dir, "pids")
			readyPath := filepath.Join(dir, "ready")
			binary := tc.stage(t, pidPath, readyPath, releaseFIFO(t))

			// A child of t.Context(), which is cancelled once the test ends,
			// so a run that never returns below still has its leader killed
			// through cmd's Cancel, by handle.
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			startup := testStartupDeadline(t)
			go cancelOncePIDRecorded(ctx, cancel, readyPath, startup)
			// No WaitDelay: only Cancel can end this run before the sleep does.
			cmd := childCmd(ctx, binary, nil, nil)

			done := make(chan error, 1)
			go func() { done <- runChild(ctx, cmd, discardLogger()) }()

			select {
			case err := <-done:
				if _, statErr := os.Stat(readyPath); statErr != nil {
					t.Fatalf("runChild returned %v before the fake reported ready (%v); it never "+
						"reached the state this case cancels", err, statErr)
				}
				requireKilledBySIGKILL(t, "runChild after cancellation", err)
			case <-time.After(time.Until(startup) + grandchildDeadline):
				// Two bounds: the startup deadline for the fake to report
				// ready, then grandchildDeadline for the kill to land.
				t.Errorf("runChild had not returned %v after the startup deadline, want the cancelled "+
					"leader killed even outside the group it leads", grandchildDeadline)
			}
		})
	}
}

// cancelSparesGroupGrace is how long scenario 13 watches the grandchild after
// Cancel and Wait have returned. A group kill lands in microseconds, so a
// Cancel that still signalled the group would have the grandchild gone well
// within it.
const cancelSparesGroupGrace = 200 * time.Millisecond

// TestChildCmdCancelSparesTheGroup covers scenario 13 in the file header.
func TestChildCmdCancelSparesTheGroup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// tail is what the fake runs after forking its grandchild.
		tail string
	}{
		{
			// exec, so the process Cancel kills is the fake itself, still
			// running, with its grandchild in the group it leads.
			name: "a leader still running beside its detached grandchild",
			tail: "exec /bin/sleep 300\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: Cancel's return (nil), Wait's error
			// (SIGKILL), and kill(pid, 0) and processGone for the grandchild
			// throughout cancelSparesGroupGrace.
			t.Parallel()

			pidPath := filepath.Join(t.TempDir(), "grandchild.pid")
			binary := forkingBinary(t, "ffmpeg", pidPath, releaseFIFO(t), true, tc.tail)

			cmd := childCmd(t.Context(), binary, nil, nil)
			if err := cmd.Start(); err != nil {
				t.Fatalf("starting the fake: %v", err)
			}
			// Wait on every path, so the fake is reaped whatever fails below.
			// waitResult is Wait's answer, safe to read once waited is closed.
			var waitResult error
			waited := make(chan struct{})
			go func() {
				waitResult = cmd.Wait()
				close(waited)
			}()
			defer func() {
				_ = cmd.Process.Kill()
				<-waited
			}()
			// The pid file holds a whole line once the grandchild is forked.
			waitForReady(t, pidPath)
			grandchild := recordedGrandchildPIDs(t, pidPath)[0]

			if err := cmd.Cancel(); err != nil {
				t.Errorf("Cancel() = %v, want nil: the leader was running and was killed", err)
			}
			select {
			case <-waited:
				requireKilledBySIGKILL(t, "Wait after Cancel", waitResult)
			case <-time.After(grandchildDeadline):
				t.Fatalf("the leader still ran %v after Cancel, want it killed", grandchildDeadline)
			}

			deadline := time.Now().Add(cancelSparesGroupGrace)
			for time.Now().Before(deadline) {
				if err := syscall.Kill(grandchild, 0); err != nil || processGone(grandchild) {
					t.Fatalf("grandchild %d gone after Cancel (kill(pid, 0) = %v), want it still "+
						"running: Cancel must kill the leader only and leave the group to "+
						"finishChild, which kills it before the leader is reaped (#999)", grandchild, err)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

// errKillRefused is what scenario 14's kill func returns, an error finishChild
// must ignore.
var errKillRefused = errors.New("kill refused")

// TestFinishChild covers scenario 14 in the file header.
func TestFinishChild(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// exit is the status the fake exits with.
		exit int
		// wantExitCode is the ExitCode finishChild's *exec.ExitError must
		// carry, or 0 for finishChild to return nil.
		wantExitCode int
	}{
		{name: "a leader exiting 3 is reported as Wait reports it", exit: 3, wantExitCode: 3},
		{name: "a leader exiting 0 is reported as success", exit: 0, wantExitCode: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the pids kill was called with, and
			// finishChild's return (an *exec.ExitError's ExitCode, or nil).
			t.Parallel()

			binary, _ := exitingBinary(t, "ffmpeg", "", "", tc.exit)
			cmd := childCmd(t.Context(), binary, nil, nil)
			if err := cmd.Start(); err != nil {
				t.Fatalf("starting the fake: %v", err)
			}

			// kills is every pid the kill func was handed. finishChild calls it
			// on this goroutine, before it returns, so no lock is needed.
			var kills []int
			// No gate: armGroupCancel was never called, so nil, which
			// finishChild must accept.
			err := finishChild(t.Context(), cmd, nil, func(pid int) error {
				kills = append(kills, pid)
				return errKillRefused
			}, discardLogger())

			if want := []int{cmd.Process.Pid}; !slices.Equal(kills, want) {
				t.Errorf("kill was called with %v, want exactly %v: finishChild must kill the "+
					"leader's group once", kills, want)
			}
			if errors.Is(err, errKillRefused) {
				t.Fatalf("finishChild() = %v, want kill's error ignored and Wait's returned", err)
			}
			if tc.wantExitCode == 0 {
				if err != nil {
					t.Errorf("finishChild() = %v, want nil for a leader that exited 0", err)
				}
				return
			}
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				t.Fatalf("finishChild() = %v (%T), want an *exec.ExitError for exit %d", err, err, tc.exit)
			}
			if got := exitErr.ExitCode(); got != tc.wantExitCode {
				t.Errorf("finishChild()'s ExitCode() = %d, want %d", got, tc.wantExitCode)
			}
		})
	}
}
