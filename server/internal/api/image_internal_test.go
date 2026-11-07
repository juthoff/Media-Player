// Tests for image.go's withoutPath, the three lines that keep a filesystem path
// out of the error GetImage's one internalError call hands to the log.
//
// Placement note: this file is `package api` rather than `package api_test`,
// for errors_internal_test.go's reason and storage/withoutpath_test.go's. The
// subject is unexported and nothing outside can name it; more to the point, the
// one decision inside it — a type assertion rather than errors.As — cannot be
// reached through a request at all, because every failing syscall openCachedFile
// makes on the entry hands it an unwrapped *fs.PathError, and what rootdir.Open
// refuses the cache directory with has had its path stripped already. What a request can see of this
// helper, which is that the configured path reaches neither the response nor
// the log record, is asserted from outside in image_test.go's scenario 7.
//
// This is the third copy of the function in the tree — internal/storage and
// cmd/mediaserver hold the other two, duplicated on purpose — and it is tested
// where it lives for the same reason they are: one test spanning all three
// would be exactly the coupling the duplication exists to avoid.
//
// Scenarios:
//  1. a bare *fs.PathError is stripped to its errno — checks: the returned
//     error against syscall.ENOTDIR by identity, and that the rendered text no
//     longer carries the path
//  2. a wrapped *fs.PathError is left exactly as it was — checks: that the same
//     error value comes back, and that the wrapping sentence, the path and the
//     errno are all still rendered. This is the row that reddens under errors.As
//  3. an error that is not an *fs.PathError comes back unchanged — checks: the
//     returned error by identity
//  4. errors.Is still holds through the strip — checks: the returned error
//     against syscall.EACCES by identity, and errors.Is against fs.ErrPermission
//     afterwards
//  5. nil is returned as nil — checks: the returned error against nil
//
// Out of scope:
//   - The log line itself, which image_test.go asserts against a real ENOTDIR
//     staged on a filesystem rather than a constructed error.
//   - That the operation — "open", "stat" — is discarded along with the path.
//     That falls out of returning Err rather than being a decision of its own,
//     and internalError's message already says which operation failed.
package api

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"syscall"
	"testing"
)

// TestWithoutPath covers each shape of error getImage's two branches can hand
// the helper. See the file header for the scenario list and for why this test
// is in-package.
func TestWithoutPath(t *testing.T) {
	t.Parallel()

	// The shape the thumbnail cache actually produces: an absolute path under
	// the server's own data directory, which is the layout that must not reach a
	// log aggregator.
	const cachedFrame = "/var/lib/mediaplayer/thumbnails/im_dfx3hg2q4v.jpg"

	// Built once and referenced twice by scenario 2, as both the input and the
	// expected result: the row asserts identity, so the two have to be the same
	// value rather than two errors that render alike.
	wrapped := fmt.Errorf("opening a cached frame: %w",
		&fs.PathError{Op: "open", Path: cachedFrame, Err: syscall.ENOTDIR})
	unrecognised := errors.New("api: something with no path in it at all")

	tests := []struct {
		name string
		// why says what the row buys and goes into the failure message, because
		// each of these is a different argument rather than a different value.
		why string
		err error
		// want is compared by identity rather than with errors.Is, which a
		// wrapper around the right value would also satisfy — and that wrapper is
		// precisely the substitution scenario 2 exists to catch.
		want       error
		wantText   string
		wantNoText string
		// wantIs is the target errors.Is must still find afterwards. Nil means
		// the row makes no claim about it.
		wantIs error
	}{
		{
			name: "a bare fs.PathError is stripped to its errno",
			why: "os.Open hands back \"open " + cachedFrame + ": not a directory\", and the " +
				"absolute path in front of the errno is the data directory's layout — internalError " +
				"logs this value, so that is where it would end up",
			err:        &fs.PathError{Op: "open", Path: cachedFrame, Err: syscall.ENOTDIR},
			want:       syscall.ENOTDIR,
			wantText:   "not a directory",
			wantNoText: cachedFrame,
		},
		{
			name: "a wrapped fs.PathError is left exactly as it was",
			why: "this is the row that reddens if the type assertion is swapped for errors.As, " +
				"which is the tempting change and the wrong one: errors.As finds the PathError at any " +
				"depth and returns its Err, discarding every \"doing X: %w\" layer in between. " +
				"Neither call site adds one today, and this row is what keeps the guarantee from " +
				"silently depending on that staying true",
			err:  wrapped,
			want: wrapped,
			// The whole rendering rather than the wrapping phrase alone: under
			// errors.As what comes back renders as the bare errno, so asserting
			// the path and the errno with it says a wrapped error is left alone
			// entire rather than stripped somewhere in the middle.
			wantText: "opening a cached frame: open " + cachedFrame + ": not a directory",
		},
		{
			name: "an unrecognised error comes back unchanged",
			why: "the helper is reached with whatever the call site had. An error that is not an " +
				"*fs.PathError has no path to take off it, and returning anything but the original " +
				"would lose whatever a caller matches on",
			err:  unrecognised,
			want: unrecognised,
		},
		{
			name: "errors.Is still holds through the strip",
			why: "what comes back is the bare syscall.Errno, so a branch matching fs.ErrNotExist " +
				"or fs.ErrPermission still lands where it did — getImage's own not-exist check is " +
				"upstream of this, but internalError's callers are free to add one",
			err:        &fs.PathError{Op: "open", Path: cachedFrame, Err: syscall.EACCES},
			want:       syscall.EACCES,
			wantIs:     fs.ErrPermission,
			wantNoText: cachedFrame,
		},
		{
			name: "nil is returned as nil",
			why: "both call sites reach this only inside an `if err != nil`, so nil is not a state " +
				"either produces — but a helper that panicked on one would be a fault waiting for the " +
				"first caller who does not check first",
			err:  nil,
			want: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned error by identity, the text it
			// renders, and what errors.Is finds in it afterwards.
			t.Parallel()

			got := withoutPath(tc.err)

			if got != tc.want {
				t.Fatalf("withoutPath(%v) = %v, want %v: %s", tc.err, got, tc.want, tc.why)
			}
			if tc.wantIs != nil && !errors.Is(got, tc.wantIs) {
				t.Errorf("errors.Is(withoutPath(%v), %v) = false, want true: %s",
					tc.err, tc.wantIs, tc.why)
			}
			// Nothing left to render, and calling Error on it would panic rather
			// than fail. The nil row is the only one that gets here.
			if got == nil {
				return
			}
			if tc.wantText != "" && !strings.Contains(got.Error(), tc.wantText) {
				t.Errorf("withoutPath(%v) renders as %q, want it to carry %q: %s",
					tc.err, got.Error(), tc.wantText, tc.why)
			}
			if tc.wantNoText != "" && strings.Contains(got.Error(), tc.wantNoText) {
				t.Errorf("withoutPath(%v) renders as %q, want it not to carry %q: %s",
					tc.err, got.Error(), tc.wantNoText, tc.why)
			}
		})
	}
}
