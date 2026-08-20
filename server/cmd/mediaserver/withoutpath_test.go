// Tests for withoutPath, the three lines that keep a filesystem path out of an
// error this package logs beside a "path" attribute of its own.
//
// Placement note: this file is `package main`, which is forced rather than
// chosen — a main package cannot be imported, so an external test package in
// this directory could reach none of these functions. main_test.go records the
// same constraint for run, and signingkey_test.go for the key file.
//
// A file of its own rather than more of signingkey_test.go, and numbered from 1
// rather than continuing that file's sequence into signingkey_unix_test.go. The
// subject there is resolveSigningKey and the states a key file can be found in;
// the subject here is one helper those warnings pass through, reached with
// error values that no filesystem has to be put into a state to produce.
// main_test.go keeps its own numbering for the same reason.
//
// What is worth testing in three lines is the one choice inside them: a type
// assertion, and deliberately not errors.As. Both compile, both satisfy any
// test that only tries a bare *fs.PathError, and they part company on a wrapped
// one — errors.As finds the PathError at any depth and returns its Err,
// discarding every layer in between. Those layers are this file's own
// writeSigningKey saying "creating the signing key file" and its three
// siblings, which is the more useful half of the sentence an operator reads.
// Scenario 2 is the row that goes red if the assertion is ever swapped for
// errors.As; the rest are what keep it honest.
//
// This copy is duplicated from internal/storage rather than shared, the way
// dataDirMode already is, so it is tested twice as well —
// internal/storage/withoutpath_test.go is the other half, and neither test
// reaches across.
//
// Scenarios:
//  1. a bare *fs.PathError is stripped to its errno — checks: the returned
//     error against syscall.ELOOP by identity, and that the rendered text no
//     longer carries the path
//  2. a wrapped *fs.PathError is left exactly as it was — checks: that the same
//     error value comes back, and that the wrapping sentence, the path and the
//     errno are all still rendered. This is the row that reddens under
//     errors.As
//  3. an error this helper does not recognise comes back unchanged, and the one
//     it recognises besides *fs.PathError is stripped — checks: the returned
//     error by identity for errNotRegularFile and errForeignSigningKey, and for
//     an *os.LinkError that it is reduced to its Err with neither name left
//  4. errors.Is still holds through the strip — checks: the returned error
//     against syscall.EPERM by identity, and errors.Is against fs.ErrPermission
//     afterwards
//  5. nil is returned as nil — checks: the returned error against nil
//
// Out of scope:
//   - The warnings themselves. What loadOrCreateSigningKey and
//     tightenSigningKey log is asserted in signingkey_test.go and
//     signingkey_unix_test.go, where the errno arrives from a real filesystem;
//     this file pins the helper those lines go through and stages nothing.
//   - writeSigningKey's Sync and Close wraps, which keep their path on purpose.
//     Theirs is os.CreateTemp's name, a different file from the one the caller
//     logs, so it is the only thing in the line that says which temporary file
//     was left behind rather than a second copy of something already there.
//   - That the operation — "open", "chmod" — is discarded along with the path.
//     That is a consequence of returning Err rather than a decision of its own,
//     and every message that logs one of these already says what was being
//     attempted.
//   - internal/storage's copy, tested in its own package for the reason above.
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"testing"
)

// TestWithoutPath covers each shape of error the two call sites in this package
// can hand the helper. See the file header for the scenario list and for which
// row is the load-bearing one.
func TestWithoutPath(t *testing.T) {
	t.Parallel()

	// The path the key actually lives at under the add-on, so that the row
	// asserting the path is gone is asserting about the string an operator would
	// otherwise see twice on one line.
	const keyPath = "/var/lib/mediaplayer/stream-signing.key"
	const tempPath = "/var/lib/mediaplayer/stream-signing-2417.key"

	// Built once and referenced twice by scenario 2, as both the input and the
	// expected result: the row asserts identity, so the two must be the same
	// value rather than two errors that happen to render alike. The wrapping is
	// writeSigningKey's own, verbatim.
	wrapped := fmt.Errorf("creating the signing key file: %w",
		&fs.PathError{Op: "open", Path: tempPath, Err: syscall.EACCES})

	// Hoisted for the same reason: scenario 3's last row asserts that this exact
	// value comes back, so it has to be named once rather than built twice.
	renameFailed := &os.LinkError{Op: "rename", Old: tempPath, New: keyPath, Err: syscall.EXDEV}

	tests := []struct {
		name string
		// why says what the row buys and goes into the failure message. Each of
		// these is a different argument rather than a different value, and a
		// failure reporting only "got X, want Y" would leave the next reader to
		// work out which half of the function it came from.
		why string
		err error
		// want is compared by identity rather than with errors.Is. Three of the
		// rows are precisely about which value comes back, and errors.Is would be
		// satisfied by a wrapper around it — which is the substitution scenario 2
		// exists to catch.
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
			why: "an *fs.PathError renders as \"open " + keyPath + ": too many levels of symbolic " +
				"links\", and both call sites here already log the path in an attribute of its own " +
				"— the copy in front of the errno is what issue #121 removed",
			err:        &fs.PathError{Op: "open", Path: keyPath, Err: syscall.ELOOP},
			want:       syscall.ELOOP,
			wantText:   "too many levels of symbolic links",
			wantNoText: keyPath,
		},
		{
			name: "a wrapped fs.PathError is left exactly as it was",
			why: "this is the row that reddens if the type assertion is ever swapped for " +
				"errors.As, which is the tempting change and the wrong one: errors.As finds the " +
				"PathError at any depth and returns its Err, so \"creating the signing key file\" " +
				"and its three siblings are discarded along with the path — and that wrapping is " +
				"the half of the sentence saying which step of persisting the key failed, which " +
				"the errno alone does not",
			err:  wrapped,
			want: wrapped,
			// The whole rendering rather than the wrapping phrase alone. Under
			// errors.As what comes back renders as the bare errno, so a check for
			// the phrase would already fail — but asserting the path and the errno
			// with it says that a wrapped error is left alone entire, rather than
			// stripped somewhere in the middle. The path inside is the temporary
			// file's, which is deliberately still there: writeSigningKey strips at
			// the wrap, so what it hands back names the operation and nothing else.
			wantText: "creating the signing key file: open " + tempPath + ": permission denied",
		},
		{
			name: "errNotRegularFile comes back unchanged",
			why: "openSigningKey returns it bare so that loadOrCreateSigningKey can tell a " +
				"directory or a pipe at the key path from a read that failed, with errors.Is " +
				"rather than by matching prose. Replacing it here would collapse that branch",
			err:  errNotRegularFile,
			want: errNotRegularFile,
		},
		{
			name: "errForeignSigningKey comes back unchanged",
			why: "it has a branch of its own in loadOrCreateSigningKey, whose advice — give the " +
				"file to the user this server runs as — is wrong for every other failure, so the " +
				"value a switch matches on has to survive whatever the warning does to it",
			err:  errForeignSigningKey,
			want: errForeignSigningKey,
		},
		{
			name: "an os.LinkError is stripped too, which internal/storage's copy does not do",
			why: "os.Rename ends writeSigningKey, and its error names the destination — the same " +
				"path loadOrCreateSigningKey already logs in its own attribute, which is the " +
				"duplication this helper exists to remove. It is the one place the two copies of " +
				"this function differ, so this row is what says the difference is deliberate: " +
				"internal/storage renames nothing and a branch for it there would be dead code",
			err:  renameFailed,
			want: syscall.EXDEV,
			// Neither name survives, and the temporary one is no loss here: what
			// failed is the move into the destination, and the destination is the
			// path the warning carries.
			wantNoText: tempPath,
		},
		{
			name: "errors.Is still holds through the strip",
			why: "this is the property that makes the whole change safe. What is returned is " +
				"the bare syscall.Errno, so resolveSigningKey's switch on fs.ErrNotExist, " +
				"syscall.ELOOP and syscall.EMLINK still lands where it did — and so does every " +
				"fs.ErrPermission check above it",
			err:        &fs.PathError{Op: "chmod", Path: keyPath, Err: syscall.EPERM},
			want:       syscall.EPERM,
			wantIs:     fs.ErrPermission,
			wantNoText: keyPath,
		},
		{
			name: "nil is returned as nil",
			why: "both call sites reach this only inside an `if err != nil`, so nil is not a " +
				"state either produces — but a helper that panicked or invented an error for one " +
				"would be a fault waiting for the first caller who does not check first",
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
