//go:build !linux

// Tests nprocSoftCap off linux, where Dispatch never calls it and it has no
// limit to clamp against. nproc_linux_internal_test.go covers linux.
//
// Package memlimit, not memlimit_test: nprocSoftCap is unexported.
//
// Scenarios:
//
//  19. (off linux) nprocSoftCap returns its argument unchanged, table-driven
//     over 0, 1, 512 and an unlimited cap. checks: the returned value
package memlimit

import (
	"math"
	"testing"
)

// TestNprocSoftCapOffLinux covers scenario 19 off linux.
func TestNprocSoftCapOffLinux(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// nproc is the cap handed to nprocSoftCap.
		nproc uint64
	}{
		{name: "a cap of 0 is returned unchanged", nproc: 0},
		{name: "a cap of 1 is returned unchanged", nproc: 1},
		{name: "a cap of 512 is returned unchanged", nproc: 512},
		{name: "an unlimited cap is returned unchanged", nproc: math.MaxUint64},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned value.
			t.Parallel()

			if got := nprocSoftCap(tc.nproc); got != tc.nproc {
				t.Errorf("nprocSoftCap(%d) = %d off linux, want %d unchanged", tc.nproc, got, tc.nproc)
			}
		})
	}
}
