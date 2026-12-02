//go:build linux && !mips && !mipsle && !mips64 && !mips64le

package memlimit

// rlimitNproc is RLIMIT_NPROC from asm-generic/resource.h, which package
// syscall does not name. Every linux GOARCH but mips uses that numbering,
// amd64 and arm64, which the server ships for, among them; on mips 6 is
// RLIMIT_AS, so rlimitnproc_mipsfamily.go gives mips its own value.
const rlimitNproc = 6
