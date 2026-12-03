//go:build !linux

package memlimit

// checkTaskBudget does nothing off linux, where Dispatch applies no process
// cap and so has no task budget to check; it is defined so Dispatch's linux
// branch compiles on every GOOS.
func checkTaskBudget(uint64) {}

// countUIDTasks returns 0 off linux, which has no /proc to count. Dispatch
// never asks it there; it is defined for export_test.go's CountUIDTasks, which
// nproc_test.go's taskRoom calls on every GOOS.
func countUIDTasks(uint32, int) uint64 {
	return 0
}
