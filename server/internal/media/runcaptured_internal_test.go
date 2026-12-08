// runcaptured_internal_test.go pins the one precondition runCaptured checks on
// its own identity argument (#1549): a child runs as one leased uid, so an
// Identity still describing a range of them is refused before any process is
// started.
//
// Scenarios:
//
//  1. a range (UIDCount above 1) is refused with errUnleasedRange, and no
//     process is started — the binary named does not exist, so reaching exec
//     would fail with a different error;
//  2. a nil identity, and one whose UIDCount is 0 or 1, is not refused: the run
//     goes on to exec, which is what fails here.
package media

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// execAttempted reports whether err is os/exec's failure to start a process,
// the *fs.PathError whose Op is "fork/exec".
func execAttempted(err error) bool {
	var pathErr *fs.PathError
	return errors.As(err, &pathErr) && pathErr.Op == "fork/exec"
}

// TestRunCapturedRefusesAUIDRange is the table for the scenarios above.
func TestRunCapturedRefusesAUIDRange(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		// name is the subtest's name.
		name string
		// leased is the identity handed to runCaptured.
		leased *Identity
		// refused is whether the call must fail with errUnleasedRange.
		refused bool
	}{
		{name: "a range of two uids is refused", leased: &Identity{UID: 1000, GID: 1000, UIDCount: 2}, refused: true},
		{name: "a range of many uids is refused", leased: &Identity{UID: 1000, GID: 1000, UIDCount: 64}, refused: true},
		{name: "a nil identity is not refused", leased: nil},
		{name: "a UIDCount of 0 is not refused", leased: &Identity{UID: 1000, GID: 1000}},
		{name: "a UIDCount of 1 is not refused", leased: &Identity{UID: 1000, GID: 1000, UIDCount: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			file, err := os.Open(os.DevNull)
			if err != nil {
				t.Fatalf("opening %s: %v", os.DevNull, err)
			}
			t.Cleanup(func() { _ = file.Close() })

			// A binary that does not exist: a call that reaches exec fails there —
			// with ENOENT, or EPERM first when a non-root test asks for a
			// Credential — so a fork/exec error is the proof a process was
			// attempted.
			binary := filepath.Join(t.TempDir(), "absent-ffprobe")
			logger := slog.New(slog.DiscardHandler)

			_, _, operand, err := runCaptured(t.Context(), binary, trampoline{}, tc.leased, logger, file,
				maxStdout, func(operand string) []string { return []string{operand} })

			if tc.refused {
				if !errors.Is(err, errUnleasedRange) {
					t.Fatalf("runCaptured() with UIDCount %d = %v, want errUnleasedRange",
						tc.leased.UIDCount, err)
				}
				if execAttempted(err) {
					t.Errorf("runCaptured() = %v, want no exec attempted for a range", err)
				}
				if operand == "" {
					t.Errorf("runCaptured() operand = %q, want the /dev/fd operand on the failing path too", operand)
				}
				return
			}
			if errors.Is(err, errUnleasedRange) {
				t.Fatalf("runCaptured() = %v, want a single identity let through", err)
			}
			if !execAttempted(err) {
				t.Errorf("runCaptured() = %v, want the exec of the absent binary attempted and failed", err)
			}
		})
	}
}
