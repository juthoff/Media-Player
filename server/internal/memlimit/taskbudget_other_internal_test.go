//go:build !linux

// Tests checkTaskBudget off linux, where Dispatch applies no process cap and
// so has no task budget to check (#1258). On linux the pre-check is covered
// end to end by TestDispatchRefusesExhaustedTaskBudget,
// TestDispatchRefusesAgainstInheritedSoftCap and TestDispatchSkipsTaskBudgetAsRoot.
//
// Package memlimit, not memlimit_test: checkTaskBudget is unexported.
//
// Scenarios:
//
//  19. (off linux) checkTaskBudget returns rather than exiting, table-driven
//     over 0, 1, a cap below targetTaskReserve and an unlimited cap — a cap of
//     1 would refuse on linux for any non-root uid. checks: the call returns,
//     so this test process is still running to report the subtest passed
package memlimit

import (
	"math"
	"testing"
)

// TestCheckTaskBudgetOffLinux covers scenario 19 off linux.
func TestCheckTaskBudgetOffLinux(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// nproc is the cap handed to checkTaskBudget.
		nproc uint64
	}{
		{name: "no cap", nproc: 0},
		{name: "a cap of 1", nproc: 1},
		{name: "a cap below the reserve", nproc: targetTaskReserve - 1},
		{name: "an unlimited cap", nproc: math.MaxUint64},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: checkTaskBudget returns; an os.Exit would end
			// the whole test binary with no pass reported.
			t.Parallel()

			checkTaskBudget(tc.nproc)
		})
	}
}
