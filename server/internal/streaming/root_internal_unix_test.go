//go:build unix

// Tests for the comparison enterRoot uses to tell a root it opened from the one
// it checked.
//
// roots_unix_test.go's scenario 4 swaps the root for a symbolic link before the
// request, which enterRoot's Lstat refuses on its own; root_swap_unix_test.go's
// scenario 5 races a swap but cannot observe whether the guard fired. Neither
// fails if the descriptor comparison is dropped, so it is tested here directly:
// an Lstat of one directory against a root opened on another is exactly the
// state a swap between the two calls leaves behind, staged without a race.
//
// Package streaming, not streaming_test: sameDirectory is unexported.
//
// Scenarios, numbered on from root_swap_unix_test.go's:
//  6. a root opened on a different directory than the one checked is told
//     apart from it — checks: sameDirectory reports false for an Lstat of one
//     directory and a root opened on another, and true when both describe the
//     same directory
package streaming

import (
	"os"
	"testing"
)

// TestSameDirectory is scenario 6. See the file header.
func TestSameDirectory(t *testing.T) {
	t.Parallel()

	checkedDir := t.TempDir()
	otherDir := t.TempDir()
	checked, err := os.Lstat(checkedDir)
	if err != nil {
		t.Fatalf("Lstat of the checked directory: %v", err)
	}

	tests := []struct {
		name   string
		opened string
		want   bool
	}{
		{name: "the directory that was checked", opened: checkedDir, want: true},
		{name: "a different directory swapped in after the check", opened: otherDir, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r, err := os.OpenRoot(tt.opened)
			if err != nil {
				t.Fatalf("opening the root: %v", err)
			}
			defer r.Close()

			if got := sameDirectory(checked, r); got != tt.want {
				t.Errorf("sameDirectory() = %t, want %t", got, tt.want)
			}
		})
	}
}
