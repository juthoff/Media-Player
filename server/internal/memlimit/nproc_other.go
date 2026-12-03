//go:build !linux

package memlimit

// setNprocCap does nothing off linux, where Dispatch never calls it; it is
// defined so Dispatch's linux branch compiles on every GOOS.
func setNprocCap(uint64) error {
	return nil
}

// nprocSoftCap returns nproc unchanged off linux, where Dispatch never calls
// it; it is defined so Dispatch's linux branch compiles on every GOOS.
func nprocSoftCap(nproc uint64) uint64 {
	return nproc
}
