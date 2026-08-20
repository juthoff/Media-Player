// Tests for withoutPath, the three lines that keep a filesystem path out of an
// error this package logs beside a "path" attribute of its own.
//
// Placement note: this is the third file in the package written as `package
// storage` rather than `package storage_test`, and it is in-package for
// dsn_test.go's reason — the subject is unexported and nothing outside can name
// it. Reaching it from outside would be worse here than it is there. Every call
// site hands the result to slog as the "error" attribute of a warning, so an
// external test would be asserting on the rendered form of a log line while
// staging an errno through the filesystem; and the one decision this function
// makes could not be reached that way at all, because no call site in this
// package ever hands it a wrapped error.
//
// The numbering restarts at 1 rather than continuing storage_test.go's, again
// for dsn_test.go's reason: that sequence belongs to Open and what it leaves
// behind, and this subject is no part of it.
//
// What is worth testing in three lines is the one choice inside them: a type
// assertion, and deliberately not errors.As. Both compile, both satisfy any
// test that only tries a bare *fs.PathError, and they part company on a wrapped
// one — errors.As finds the PathError at any depth and returns its Err,
// discarding every layer in between. In this tree those layers are
// cmd/mediaserver's "creating the signing key file" and its three siblings,
// which is the more useful half of the sentence. Scenario 2 is the row that
// goes red if the assertion is ever swapped for errors.As; the rest are what
// keep it honest.
//
// Scenarios:
//  1. a bare *fs.PathError is stripped to its errno — checks: the returned
//     error against syscall.ELOOP by identity, and that the rendered text no
//     longer carries the path
//  2. a wrapped *fs.PathError is left exactly as it was — checks: that the same
//     error value comes back, and that the wrapping sentence, the path and the
//     errno are all still rendered. This is the row that reddens under
//     errors.As
//  3. an error that is not an *fs.PathError comes back unchanged — checks: the
//     returned error by identity, for a plain errors.New and for
//     ErrIndexSymlink
//  4. errors.Is still holds through the strip — checks: the returned error
//     against syscall.EPERM by identity, and errors.Is against fs.ErrPermission
//     afterwards
//  5. nil is returned as nil — checks: the returned error against nil
//
// Out of scope:
//   - The warnings themselves. What each of the four call sites logs is
//     asserted in tighten_unix_test.go and storage_unix_test.go, where the errno
//     arrives from a real syscall; this file pins the helper those lines go
//     through and stages nothing on a filesystem.
//   - That the operation — "open", "chmod" — is discarded along with the path.
//     That is a consequence of returning Err rather than a decision of its own,
//     and every message that logs one of these already says what was being
//     attempted, so an assertion on its absence would pin a rendering rather
//     than a behaviour.
//   - cmd/mediaserver's copy of this function, which is duplicated rather than
//     shared on purpose. It is tested where it lives, in
//     cmd/mediaserver/withoutpath_test.go; one test spanning both would be the
//     coupling the duplication exists to avoid.
//   - internal/media's pathFree, which is a third spelling of the idea and a
//     different function: it also prepends an operation, and it exists to keep
//     paths out of an error that reaches a client through an unmatched_file row
//     rather than out of a log line.
//   - An *fs.PathError carrying a nil Err. Nothing in the standard library
//     builds one, and the shape it would produce — nil returned for a non-nil
//     error — is not reachable from any call site.
package storage

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"syscall"
	"testing"
)

// TestWithoutPath covers each shape of error the four call sites can hand the
// helper. See the file header for the scenario list, for why this test is
// in-package, and for which row is the load-bearing one.
func TestWithoutPath(t *testing.T) {
	t.Parallel()

	// The write-ahead log rather than the index itself, because that is the name
	// most of these warnings are about: it is absent on an ordinary start, so a
	// planted link or a refused open is likeliest to be found there.
	const plantedPath = "/var/lib/mediaplayer/index.db-wal"

	// Built once and referenced twice by scenario 2, as both the input and the
	// expected result. The row asserts identity, so the two must be the same
	// value and not two errors that happen to render alike.
	wrapped := fmt.Errorf("opening the index: %w",
		&fs.PathError{Op: "open", Path: plantedPath, Err: syscall.ELOOP})
	unrecognised := errors.New("storage: something with no path in it at all")

	tests := []struct {
		name string
		// why says what the row buys and goes into the failure message. Each of
		// these is a different argument rather than a different value, and a
		// failure reporting only "got X, want Y" would leave the next reader to
		// work out which half of the function it came from.
		why string
		err error
		// want is compared by identity rather than with errors.Is. Three of the
		// five rows are precisely about which value comes back, and errors.Is
		// would be satisfied by a wrapper around it — which is the substitution
		// scenario 2 exists to catch.
		want error
		// wantText and wantNoText are checked against the rendered message.
		// Empty means the row makes no claim about it.
		wantText   string
		wantNoText string
		// wantIs is the target errors.Is must still find afterwards. Nil means
		// the row makes no claim about it.
		wantIs error
	}{
		{
			name: "a bare fs.PathError is stripped to its errno",
			why: "an *fs.PathError renders as \"open " + plantedPath + ": too many levels of " +
				"symbolic links\", and every call site here already logs the path in an attribute " +
				"of its own — the copy in front of the errno is what issue #121 removed",
			err:        &fs.PathError{Op: "open", Path: plantedPath, Err: syscall.ELOOP},
			want:       syscall.ELOOP,
			wantText:   "too many levels of symbolic links",
			wantNoText: plantedPath,
		},
		{
			name: "a wrapped fs.PathError is left exactly as it was",
			why: "this is the row that reddens if the type assertion is ever swapped for " +
				"errors.As, which is the tempting change and the wrong one: errors.As finds the " +
				"PathError at any depth and returns its Err, so the wrapping — here \"opening the " +
				"index\", in cmd/mediaserver \"creating the signing key file\" and its three " +
				"siblings — is discarded along with the path, and that wrapping is the half of the " +
				"sentence that says what the server was doing",
			err:  wrapped,
			want: wrapped,
			// The whole rendering rather than the wrapping phrase alone. Under
			// errors.As what comes back renders as the bare errno, so a check for
			// the phrase would already fail — but asserting the path and the errno
			// with it says that a wrapped error is left alone entire, rather than
			// stripped somewhere in the middle.
			wantText: "opening the index: open " + plantedPath + ": too many levels of symbolic links",
		},
		{
			name: "an unrecognised error comes back unchanged",
			why: "the helper is reached with whatever the call site had. An error that is not " +
				"an *fs.PathError has no path to take off it, and returning anything but the " +
				"original would lose whatever a caller matches on",
			err:  unrecognised,
			want: unrecognised,
		},
		{
			name: "one of this package's own sentinels comes back unchanged",
			why: "ErrIndexSymlink is what refusePlantedIndex answers with, and Open's callers " +
				"tell it apart with errors.Is. A helper that replaced it would collapse a refusal " +
				"the tests outside this package match on into an opaque startup failure",
			err:  ErrIndexSymlink,
			want: ErrIndexSymlink,
		},
		{
			name: "errors.Is still holds through the strip",
			why: "this is the property that makes the whole change safe. What is returned is " +
				"the bare syscall.Errno, so every branch matching fs.ErrNotExist, fs.ErrPermission " +
				"or a specific errno still lands where it did — cmd/mediaserver's " +
				"resolveSigningKey switches on exactly that",
			err:        &fs.PathError{Op: "chmod", Path: plantedPath, Err: syscall.EPERM},
			want:       syscall.EPERM,
			wantIs:     fs.ErrPermission,
			wantNoText: plantedPath,
		},
		{
			name: "nil is returned as nil",
			why: "the call sites reach this only inside an `if err != nil`, so nil is not a " +
				"state any of them produces — but a helper that panicked or invented an error " +
				"for one would be a fault waiting for the first caller who does not check first",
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
			// than fail. Scenario 5 is the only row that gets here.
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
