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
//     cmd.Cancel (set, so it is a CommandContext) and cmd.SysProcAttr (nil)
//  2. childCmd builds a command under the configured identity — checks: the
//     same four, then SysProcAttr.Credential.Uid, .Gid, and .Groups an
//     explicit empty slice, so the child gets none of root's supplementary
//     groups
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
//
// Out of scope:
//   - That the kernel honours the credential: needs root, see
//     integration_test.go's TestIntegrationProbeRunsAsTheChildIdentity.
//   - The self-checks after each constructor's first: scenario 6's
//     constructors stop at the first one, verifyProbeArgv, verifyExtractArgv
//     or verifyConvertArgv, so the descriptor and memory-ceiling checks behind
//     them are not reached. The root-only integration scenario runs them all
//     under the identity.
package media

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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
			// cmd.SysProcAttr and, with an identity, its Credential's Uid, Gid
			// and Groups.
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

			if !tc.wantCredential {
				if cmd.SysProcAttr != nil {
					t.Errorf("cmd.SysProcAttr = %+v, want nil when no identity is configured — a "+
						"Credential of 0/0 would still call setgroups and fail for a non-root server",
						cmd.SysProcAttr)
				}
				return
			}
			if cmd.SysProcAttr == nil || cmd.SysProcAttr.Credential == nil {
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

	// root holds one file for each runtime site to open. Its content does not
	// matter: the fake reads nothing, and the identity run never starts.
	root := t.TempDir()
	for _, name := range []string{"film.mp4", "film.srt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0o600); err != nil {
			t.Fatalf("staging %s: %v", name, err)
		}
	}
	ownIdentity := &Identity{UID: uint32(os.Getuid()), GID: uint32(os.Getgid())}

	tests := []struct {
		// name is the exec site, used as the subtest's name.
		name string
		// binaryName is what the fake is called.
		binaryName string
		// run constructs against binary with runAs and drives the exec site,
		// returning the error the site reports.
		run func(t *testing.T, binary string, runAs *Identity) error
	}{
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
	for _, tc := range tests {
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
