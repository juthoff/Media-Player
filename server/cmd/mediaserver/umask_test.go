// Tests for applyUmask, the floor under the permission bits of everything this
// process creates, and the one thing main does that run does not.
//
// Placement note: this file is `package main`, which is forced rather than
// chosen — a main package cannot be imported, so an external test package in
// this directory could reach none of these functions. main_test.go records the
// same constraint for run, signingkey_test.go for the key file.
//
// A file of its own, and numbered from 1 rather than continuing another file's
// sequence. That is what withoutpath_test.go already does and says why: the
// subject decides the sequence, and this directory holds four of them — run in
// main_test.go, the key file across signingkey_test.go and its Unix half, one
// helper in withoutpath_test.go, and the process umask here.
//
// No build tag, unlike signingkey_unix_test.go next door. That file is tagged
// because staging a symbolic link and a named pipe is what Windows does
// differently, which is a question about the scenarios. This one would be
// asking a question about the package, and the package has already answered it:
// signingkey.go reaches for syscall.O_NOFOLLOW, syscall.Stat_t, syscall.ELOOP
// and syscall.EMLINK in untagged code, so nothing here builds anywhere
// syscall.Umask is missing. A tag would only imply a portability this directory
// does not have.
//
// Nothing in this file calls t.Parallel, and that is load-bearing rather than
// an oversight in a directory where nearly everything else does. A umask is one
// process-wide value that syscall.Umask reads and replaces in the same call, so
// a test moving it while another creates a file is a race with no lock to take.
// t.Parallel's own contract is what makes the serial phase safe: a parallel
// test runs "with (and only with) other parallel tests", so it has not begun
// its body while a non-parallel top-level test is still in its own — not merely
// "is not scheduled at this instant".
//
// The t.Chdir in the body is what keeps it that way, and it is there for that
// and nothing else — every path below is absolute, so nothing here needs a
// working directory. Its side effect is the whole point: testing refuses
// t.Chdir and t.Parallel in the same test, so a t.Parallel added to
// TestApplyUmask later, to match its neighbours, panics instead of quietly
// racing them.
//
// That guard reaches the function that called t.Chdir and not the subtests
// under it — measured rather than assumed. It does not need to. What must not
// be made parallel is the frame that moves the umask; the rows below only read
// what it left behind.
//
// Scenarios:
//  1. the mask applyUmask replaced is the one that was in force — checks: the
//     returned value against a sentinel installed immediately beforehand, which
//     is also what leaves the floor in place for scenario 2
//  2. the floor narrows every request and widens none — checks: the permission
//     bits of five freshly created entries, one per row of the table, covering
//     the widest a file and a directory can ask for, what SQLite asks for, what
//     os.CreateTemp and the signing key ask for, and dataDirMode
//  3. the floor still holds the value internal/storage repairs to — checks:
//     processUmask against 0o027. Scenario 2's dir-0750 row catches this floor
//     being tightened to 0o077 and nothing catches it being widened, or the
//     mask on the other side of the boundary moving; this is the half of the
//     pair that lives here, and internal/storage's scenario 40 is the other
//
// Out of scope:
//   - Driving run end to end under the floor. internal/storage narrows the
//     index and the names beside it to 0600 just after migrating, so an
//     assertion on a booted server's data directory would be re-asserting that
//     pass rather than this floor — measured, not assumed: the same boot under
//     `umask 000` leaves identical modes with and without the floor. What the
//     floor alone covers is what is created after that pass, which no test can
//     produce on demand.
//   - That main calls applyUmask before run rather than after it. Both orders
//     leave the same mask installed once main has returned, so nothing
//     behavioural can observe the difference, and an assertion on main's first
//     statement would be a claim about the syntax tree rather than about what
//     the server does. Recorded here as unverified rather than left to look
//     tested. That main installs the floor at all is verified —
//     mainentry_test.go runs main for the one argument list that lets it return
//     and reads the mask back afterwards.
package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// sentinelUmask is installed immediately before applyUmask so that scenario 1
// has a known value to expect back.
//
// It is neither the 0o022 a developer machine usually carries nor processUmask
// itself, so the assertion cannot pass by coincidence on either side: a
// an applyUmask that returned the mask it installed rather than the one it
// replaced would report 0o027 and be caught, and so would one that reported
// whatever the runner happened to start with.
const sentinelUmask = 0o007

// TestApplyUmask covers the floor the command puts under every file it creates.
// See the file header for the scenario list and for why nothing here runs in
// parallel.
func TestApplyUmask(t *testing.T) {
	// Not for a scratch directory: every path below is absolute. This is here
	// for its side effect, which is that it makes a t.Parallel added to this
	// function later panic rather than race. See the file header.
	t.Chdir(t.TempDir())

	// The floor goes in here rather than inside either subtest, because both
	// need it and neither owns it: scenario 1 only asserts on what the call
	// returned. The order of these three lines is itself part of the test.
	//
	// The restore puts back the runner's own mask, not the sentinel applyUmask
	// hands back on the line after it. Restoring replaced would read as
	// obviously correct and would leave the whole test binary at sentinelUmask,
	// which permits group-write — wider than the floor and wider than anything
	// a runner is likely to have started with.
	original := syscall.Umask(sentinelUmask)
	t.Cleanup(func() { syscall.Umask(original) })

	replaced := applyUmask()

	t.Run("the mask applyUmask replaced is the one that was in force", func(t *testing.T) {
		// Attributes checked: the returned mask against the sentinel installed
		// on the line above the call.
		if replaced != sentinelUmask {
			t.Errorf("applyUmask() = %#o, want %#o — the mask it replaced, which is what a "+
				"caller needs to put the process back", replaced, sentinelUmask)
		}
	})

	t.Run("the floor still holds the value internal/storage repairs to", func(t *testing.T) {
		// Attributes checked: processUmask against the number internal/storage's
		// dataDirTightenMask comes to.
		//
		// A literal and not that constant, which this package cannot see: it is
		// unexported, and a main package's tests cannot import their own package
		// let alone reach across for an internal detail. Both ends pin the same
		// stated number independently instead, which is what withoutpath_test.go
		// records about a value duplicated rather than shared — tested twice,
		// with neither test reaching across. internal/storage's scenario 40 is
		// the other half, and says so.
		//
		// Not folded into the table below. Those rows assert on a mode read back
		// off a file the floor was applied to, which is the floor's effect; this
		// asserts the floor's value, and a row that created nothing would have to
		// explain itself in a column the table does not have.
		const repair = 0o027

		if processUmask != repair {
			t.Errorf("processUmask = %#o, want %#o — internal/storage's dataDirTightenMask is what "+
				"it mirrors, and the two agree so that a file created under this floor needs no "+
				"repair from that pass. A floor that widened without the mask widening leaves a "+
				"window this command exists to close", processUmask, repair)
		}
	})

	t.Run("the floor narrows every request and widens none", func(t *testing.T) {
		// Attributes checked: the permission bits of five entries created under
		// the floor, one per row.
		//
		// why is carried into the failure message because each row is a
		// different argument rather than a different number: the two 0o750 rows
		// are what pin the choice of 0o027 over a tighter 0o077, and the 0o600
		// row is what says a floor never narrows what is already narrow.
		tests := []struct {
			name    string
			dir     bool
			request fs.FileMode
			want    fs.FileMode
			why     string
		}{
			{
				name:    "file-0666",
				request: 0o666,
				want:    0o640,
				why:     "the widest bits a file creation can ask for",
			},
			{
				name:    "file-0644",
				request: 0o644,
				want:    0o640,
				why:     "what SQLite creates a fresh index at, before internal/storage narrows it; the names beside it take the index's own mode rather than this one",
			},
			{
				name:    "file-0600",
				request: 0o600,
				want:    0o600,
				why:     "os.CreateTemp and signingKeyFileMode; a floor never narrows what is already narrow",
			},
			{
				name:    "dir-0777",
				dir:     true,
				request: 0o777,
				want:    0o750,
				why:     "the widest bits a directory creation can ask for",
			},
			{
				name:    "dir-0750",
				dir:     true,
				request: 0o750,
				want:    0o750,
				why:     "dataDirMode, which survives intact; this is the row that fails if the floor is tightened to 0o077",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				// A name of its own per row, because a umask applies where a
				// file is created and nowhere else: reusing a path would leave
				// every row after the first asserting on a mode the floor never
				// saw.
				path := filepath.Join(t.TempDir(), tt.name)

				if tt.dir {
					if err := os.MkdirAll(path, tt.request); err != nil {
						t.Fatalf("creating a directory at %#o: %v", tt.request, err)
					}
				} else if err := os.WriteFile(path, []byte("x"), tt.request); err != nil {
					t.Fatalf("creating a file at %#o: %v", tt.request, err)
				}

				if got := permOf(t, path); got != tt.want {
					t.Errorf("requested %#o, got %#o, want %#o — %s",
						tt.request, got, tt.want, tt.why)
				}
			})
		}
	})
}

// permOf returns the permission bits at path, failing the test if there is
// nothing there.
//
// Not signingkey_test.go's keyFileMode, which is the same three lines: that one
// says "want the key file to be there" when it fails, which would be the wrong
// sentence about every entry here, and half of them are directories rather than
// files at all.
func permOf(t *testing.T, path string) fs.FileMode {
	t.Helper()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("os.Stat(%s) = %v, want the entry the test just created", path, err)
	}
	return info.Mode().Perm()
}
