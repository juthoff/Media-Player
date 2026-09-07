// Tests for pathFree, the one function standing between a filesystem error and
// an unmatched_file row served to a household.
//
// An *fs.PathError renders as "open /mnt/media/Der Schuh des Manitu.mp4:
// permission denied", and every error this package returns may end up in front
// of a client. Unwrapping to the bare syscall error is what drops the path while
// keeping what callers match on — internal/scanner's classifyProbeFailure reads
// fs.ErrNotExist and fs.ErrPermission out of exactly these, and a wrapping that
// broke errors.Is would silently reclassify a vanished file as an unreadable
// one.
//
// Package media, not media_test: pathFree is unexported, and openInRoot is the
// only caller — every error it hands over is an *fs.PathError, so the arm for
// anything else has no route in from outside this file.
//
// Scenarios:
//  1. a path error keeps its sentinel and loses its path — checks: the text
//     rendered, that errors.Is still holds against fs.ErrNotExist, and that
//     neither the path nor the syscall's own op appears
//  2. the path error is found through a wrapping — checks: the same three, for
//     an *fs.PathError that arrives inside another error
//  3. an error that is not a path error is wrapped unchanged — checks: the text
//     rendered, and that errors.Is still reaches the original
//
// Out of scope:
//   - Which errors openInRoot actually produces, which open_test.go and
//     probe_unix_test.go cover through Probe.
package media

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
)

// libraryPath is the kind of name a real error would carry: a mount point, a
// German title, and a space in the middle of it. Every assertion below is that
// none of it survives.
const libraryPath = "/mnt/media/Filme/Der Schuh des Manitu.mp4"

// TestPathFree covers all three scenarios in the file header.
func TestPathFree(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// op is what was being attempted, err what failed.
		op  string
		err error
		// wantMessage is the whole text pathFree renders, and wantTarget what
		// errors.Is must still find in it.
		wantMessage string
		wantTarget  error
	}{
		{
			name:        "a path error keeps its sentinel and loses its path",
			op:          "looking at the file",
			err:         &fs.PathError{Op: "lstat", Path: libraryPath, Err: fs.ErrNotExist},
			wantMessage: "looking at the file: file does not exist",
			wantTarget:  fs.ErrNotExist,
		},
		{
			// os.Root's own errors arrive wrapped often enough that a match on
			// the outermost type alone would let a path through.
			name:        "a path error inside another error is still found",
			op:          "opening the file",
			err:         fmt.Errorf("resolving the name: %w", &fs.PathError{Op: "openat", Path: libraryPath, Err: fs.ErrPermission}),
			wantMessage: "opening the file: permission denied",
			wantTarget:  fs.ErrPermission,
		},
		{
			// The arm openInRoot cannot reach today: every error it hands over
			// is an *fs.PathError. It exists so that a future caller passing
			// something else gets the op attached rather than a bare error, and
			// this is what says so.
			name:        "an error carrying no path is wrapped unchanged",
			op:          "reading the file's size",
			err:         errBoxReadRefused,
			wantMessage: "reading the file's size: " + errBoxReadRefused.Error(),
			wantTarget:  errBoxReadRefused,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the whole message pathFree renders, that
			// errors.Is still reaches the target, and that no fragment of the
			// library path survives.
			t.Parallel()

			got := pathFree(tc.op, tc.err)

			if got.Error() != tc.wantMessage {
				t.Errorf("pathFree() = %q, want %q", got.Error(), tc.wantMessage)
			}
			if !errors.Is(got, tc.wantTarget) {
				t.Errorf("pathFree() = %v, want it to unwrap to %v — classifyProbeFailure reads "+
					"the reason it records straight out of this", got, tc.wantTarget)
			}
			if strings.Contains(got.Error(), libraryPath) {
				t.Errorf("pathFree() = %q, want a message naming no path: this value can end up "+
					"in an unmatched_file row a client is served", got.Error())
			}
		})
	}
}
