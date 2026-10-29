// Tests for rootUntouchedError's transparency to errors.Is and errors.As, and
// for rootFailure's rendering of the sentinels it can arrive wrapped in.
//
// Package scanner, not scanner_test: both subjects are unexported, and the
// property under test — that a wrapped sentinel still matches the same way an
// unwrapped one does — is invisible from outside the package. A full scan
// proves a wrapped failure changes the sweep's outcome (thumbnail_test.go
// scenarios 33 and 34), but says nothing about whether rootFailure renders the
// actionable sentence or falls through to its generic one, because both
// sentences name the same library and neither is otherwise distinguished by an
// end-to-end assertion. That gap is real: deleting rootUntouchedError's
// Unwrap method entirely would make every wrapped sentinel invisible to
// rootFailure's switch, and nothing outside this file would notice.
//
// Scenarios:
//  1. Error returns the wrapped error's message unchanged, plain and
//     multiply-wrapped
//  2. errors.Is sees each sentinel a wrap site can carry through the wrapper,
//     and does not over-match the others
//  3. errors.As finds the marker on a wrapped error, on one wrapped and then
//     wrapped again by fmt.Errorf, and not at all on a bare one
//  4. rootFailure renders the unreachable sentence through the wrapper
//  5. rootFailure renders the emptied sentence through the wrapper
//  6. rootFailure's default arm answers for an error that is neither
//     sentinel, bare or wrapped, and leaks neither a path nor the
//     underlying error's own text
//  7. rootFailure renders the index-too-large sentence through the wrapper,
//     naming what an operator has to do rather than inviting a plain rescan,
//     and no longer claiming the index holds "more files", since the cap is on
//     stored path bytes as well as rows (#524)
//  8. errRootIndexTooLarge's own message does not claim "more files" either
//     (#524)
package scanner

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// errBoom stands in for a storage error in the tables below: some failure
// that is neither of this package's sentinels, the shape rootFailure's
// default arm exists for.
var errBoom = errors.New("storage: boom")

func TestRootUntouchedErrorMessage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
	}{
		{"a sentinel", errRootUnreadable},
		{"a multiply-wrapped error", fmt.Errorf("probing %q: %w", "Dark", errBoom)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			wrapped := &rootUntouchedError{tc.err}
			if got, want := wrapped.Error(), tc.err.Error(); got != want {
				t.Errorf("(&rootUntouchedError{%v}).Error() = %q, want %q — this is the string "+
					"scanAll logs verbatim, and a wrapper that added its own text would prefix "+
					"every operator-facing cause with something that says nothing",
					tc.err, got, want)
			}
		})
	}
}

func TestRootUntouchedErrorIs(t *testing.T) {
	t.Parallel()

	sentinels := []error{errRootUnreadable, errRootEmptied, errRootIndexTooLarge, context.Canceled}
	tests := []struct {
		name string
		err  error
		is   error
	}{
		{"an unreadable root", errRootUnreadable, errRootUnreadable},
		{"an emptied root", errRootEmptied, errRootEmptied},
		{"a root whose index outgrew the cap", errRootIndexTooLarge, errRootIndexTooLarge},
		{"a cancelled probe pass", context.Canceled, context.Canceled},
		{"a wrapped sentinel wrapped again", fmt.Errorf("%w", errRootUnreadable), errRootUnreadable},
		{"a plain storage error", errBoom, errBoom},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			wrapped := &rootUntouchedError{tc.err}
			if !errors.Is(wrapped, tc.is) {
				t.Errorf("errors.Is(&rootUntouchedError{%v}, %v) = false, want true — "+
					"rootFailure's own errors.Is switch and scanAll's context.Canceled check "+
					"both depend on seeing straight through this wrapper", tc.err, tc.is)
			}
			for _, other := range sentinels {
				if other == tc.is {
					continue
				}
				if errors.Is(wrapped, other) {
					t.Errorf("errors.Is(&rootUntouchedError{%v}, %v) = true, want false — "+
						"a wrapper that matched every sentinel would make rootFailure's switch "+
						"render the wrong sentence", tc.err, other)
				}
			}
		})
	}
}

func TestRootUntouchedErrorAs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"a wrapped error", &rootUntouchedError{errRootUnreadable}, true},
		{"a wrapped error wrapped again by fmt.Errorf", fmt.Errorf("scanning %q: %w", "Filme",
			&rootUntouchedError{errRootUnreadable}), true},
		{"a bare, unwrapped sentinel", errRootUnreadable, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var untouched *rootUntouchedError
			if got := errors.As(tc.err, &untouched); got != tc.want {
				t.Errorf("errors.As(%v, &untouched) = %v, want %v — this is scanAll's own "+
					"classification of a scanRoot failure, and a false positive here would "+
					"let the sweep run around a root that may have written something, while "+
					"a false negative would needlessly disable it for one that wrote nothing",
					tc.err, got, tc.want)
			}
			if tc.want && !errors.Is(untouched, errRootUnreadable) {
				t.Errorf("the error errors.As found does not itself satisfy " +
					"errors.Is(untouched, errRootUnreadable) — As found a value that Is cannot " +
					"see through, which would be a different bug from the one this row is about")
			}
		})
	}
}

func TestRootFailure(t *testing.T) {
	t.Parallel()

	lib := library.Library{Name: "Filme", Path: "/mnt/nas/filme"}

	tests := []struct {
		name    string
		err     error
		want    string
		wantSub string
		// notSub is text the sentence must not contain, or empty for none.
		notSub string
	}{
		{"an unreadable root, bare", errRootUnreadable, "library root unreachable: Filme", "", ""},
		{"an unreadable root, wrapped", &rootUntouchedError{errRootUnreadable},
			"library root unreachable: Filme", "", ""},
		{"an emptied root, bare", errRootEmptied, "", "allowEmptyRoot", ""},
		{"an emptied root, wrapped", &rootUntouchedError{errRootEmptied}, "", "allowEmptyRoot", ""},
		// Since #524 the cap is on stored path bytes as well as on rows, so
		// the sentence no longer claims the index holds "more files": a root
		// refused for its bytes may hold far fewer files than the row cap.
		{"a root whose index outgrew the cap, bare", errRootIndexTooLarge, "", "prune its excess rows",
			"more files"},
		{"a root whose index outgrew the cap, wrapped", &rootUntouchedError{errRootIndexTooLarge},
			"", "prune its excess rows", "more files"},
		// #355: untouched joins a key fault onto the root's own failure, so an
		// emptied root's rescan advice must not win over it.
		{"a key fault joined onto an emptied root", errors.Join(errRootEmptied, library.ErrNoImageIDKey),
			"", "no usable thumbnail key", "allowEmptyRoot"},
		{"a plain storage error, bare", errBoom, "the scan of Filme could not be completed", "", ""},
		{"a plain storage error, wrapped", &rootUntouchedError{errBoom},
			"the scan of Filme could not be completed", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := rootFailure(lib, tc.err)
			if tc.want != "" && got != tc.want {
				t.Errorf("rootFailure(%v, %v) = %q, want %q — wrapping the same error must not "+
					"change the sentence an operator is shown", lib, tc.err, got, tc.want)
			}
			if tc.wantSub != "" && !strings.Contains(got, tc.wantSub) {
				t.Errorf("rootFailure(%v, %v) = %q, want it to contain %q",
					lib, tc.err, got, tc.wantSub)
			}
			if tc.notSub != "" && strings.Contains(got, tc.notSub) {
				t.Errorf("rootFailure(%v, %v) = %q, want it not to contain %q",
					lib, tc.err, got, tc.notSub)
			}
			if strings.Contains(got, lib.Path) || strings.Contains(got, "/") {
				t.Errorf("rootFailure(%v, %v) = %q, leaks a path — the contract requires that no "+
					"message it serves names the mount point", lib, tc.err, got)
			}
			if tc.name == "a plain storage error, bare" || tc.name == "a plain storage error, wrapped" {
				if strings.Contains(got, errBoom.Error()) {
					t.Errorf("rootFailure(%v, %v) = %q, leaks the underlying error's own text — "+
						"the default arm is a fixed sentence precisely so a storage driver's "+
						"message, which can itself carry a path, never reaches an operator "+
						"through this route", lib, tc.err, got)
				}
			}
		})
	}
}

// TestRootIndexTooLargeMessage covers errRootIndexTooLarge's own text, which
// scanAll logs verbatim. See scenario 8 in the file header.
func TestRootIndexTooLargeMessage(t *testing.T) {
	// Attributes checked: errRootIndexTooLarge.Error() does not claim the
	// index holds "more files", since a root refused for its path bytes may
	// hold far fewer rows than maxIndexedFiles (#524).
	t.Parallel()

	if got := errRootIndexTooLarge.Error(); strings.Contains(got, "more files") {
		t.Errorf("errRootIndexTooLarge.Error() = %q, want it not to contain %q — the bound is on "+
			"stored path bytes as well as rows, and an operator told a root holds too many files "+
			"would go looking for files that are not there", got, "more files")
	}
}
