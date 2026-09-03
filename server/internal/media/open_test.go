// Tests for escapesRoot and intermediateNotDir, the two predicates openInRoot
// uses to fold an os.Root resolution refusal into ErrNotRegularFile rather
// than an ordinary, unexplained I/O failure (issues #96 and #326).
//
// Package media, not media_test: both predicates are unexported, and each is
// asked twice per call to openInRoot — once after Lstat, once after
// OpenFile — but only the Lstat call site is reachable through a real
// staged filesystem without winning a race against the two syscalls (see
// probe_unix_test.go's substitution race, which targets a different window).
// Testing the predicates directly over constructed *fs.PathError values
// covers the OpenFile call site's logic too, without depending on ever
// winning that race.
//
// Scenarios:
//  1. escapesRoot recognises os.Root's own escape-refusal text, wrapped as
//     from either syscall this package's two call sites use — checks:
//     escapesRoot returns true for a *fs.PathError wrapping the sentinel text
//     under Op "statat" (Lstat's own rendering) and under Op "openat"
//  2. escapesRoot does not recognise an unrelated *fs.PathError — checks: the
//     return for fs.ErrNotExist, for fs.ErrPermission, and for a similar but
//     not identical message
//  3. escapesRoot does not recognise a nil error, or one that is not an
//     *fs.PathError at all — checks: the return for nil and for a bare
//     errors.New
//  4. intermediateNotDir recognises syscall.ENOTDIR under either op — checks:
//     the return for a *fs.PathError wrapping syscall.ENOTDIR under Op
//     "statat" and under Op "openat"
//  5. intermediateNotDir does not recognise an unrelated *fs.PathError, a nil
//     error, or an unrelated bare error, but does recognise syscall.ENOTDIR
//     even unwrapped — checks: the return for fs.ErrNotExist, for
//     fs.ErrPermission, for nil, for a bare errors.New, and for
//     syscall.ENOTDIR itself
//
// Out of scope:
//   - What openInRoot does with a true answer from either predicate, which
//     probe_unix_test.go and thumbnail_unix_test.go's staged-filesystem
//     scenarios own.
//   - Winning the actual Lstat/OpenFile race window, which
//     probe_unix_test.go's TestProbeNamedPipeRace substitution race
//     targets for a different pair of outcomes.
package media

import (
	"errors"
	"io/fs"
	"syscall"
	"testing"
)

func TestEscapesRoot(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "os.Root's escape refusal wrapped from Lstat",
			err:  &fs.PathError{Op: "statat", Path: "irrelevant", Err: errors.New(osErrPathEscapes)},
			want: true,
		},
		{
			name: "os.Root's escape refusal wrapped from OpenFile",
			err:  &fs.PathError{Op: "openat", Path: "irrelevant", Err: errors.New(osErrPathEscapes)},
			want: true,
		},
		{
			name: "a genuine fs.ErrNotExist",
			err:  &fs.PathError{Op: "statat", Path: "irrelevant", Err: fs.ErrNotExist},
			want: false,
		},
		{
			name: "a genuine fs.ErrPermission",
			err:  &fs.PathError{Op: "statat", Path: "irrelevant", Err: fs.ErrPermission},
			want: false,
		},
		{
			name: "a message that is close but not identical to the sentinel",
			err:  &fs.PathError{Op: "statat", Path: "irrelevant", Err: errors.New("path escapes from parent directory")},
			want: false,
		},
		{
			name: "nil",
			err:  nil,
			want: false,
		},
		{
			name: "an error that is not an *fs.PathError at all",
			err:  errors.New(osErrPathEscapes),
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := escapesRoot(tc.err); got != tc.want {
				t.Errorf("escapesRoot(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestIntermediateNotDir(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "syscall.ENOTDIR wrapped from Lstat",
			err:  &fs.PathError{Op: "statat", Path: "irrelevant", Err: syscall.ENOTDIR},
			want: true,
		},
		{
			name: "syscall.ENOTDIR wrapped from OpenFile",
			err:  &fs.PathError{Op: "openat", Path: "irrelevant", Err: syscall.ENOTDIR},
			want: true,
		},
		{
			name: "a genuine fs.ErrNotExist",
			err:  &fs.PathError{Op: "statat", Path: "irrelevant", Err: fs.ErrNotExist},
			want: false,
		},
		{
			name: "a genuine fs.ErrPermission",
			err:  &fs.PathError{Op: "statat", Path: "irrelevant", Err: fs.ErrPermission},
			want: false,
		},
		{
			name: "nil",
			err:  nil,
			want: false,
		},
		{
			name: "an unrelated error that is not an *fs.PathError at all",
			err:  errors.New("something else went wrong"),
			want: false,
		},
		{
			// errors.Is walks the chain without requiring an *fs.PathError
			// wrapper, unlike escapesRoot's exact-message match — so this is
			// recognised even unwrapped, which is deliberately looser than
			// escapesRoot and worth pinning rather than leaving implicit.
			name: "syscall.ENOTDIR itself, unwrapped",
			err:  syscall.ENOTDIR,
			want: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := intermediateNotDir(tc.err); got != tc.want {
				t.Errorf("intermediateNotDir(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
