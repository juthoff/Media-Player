//go:build !linux

package memlimit

// countUIDTasks returns 0 off linux, where Dispatch applies no process cap and
// never asks; it is defined so Dispatch's linux branch compiles on every GOOS.
func countUIDTasks(uint32, int) uint64 {
	return 0
}
