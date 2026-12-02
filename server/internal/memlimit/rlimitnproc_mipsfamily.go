//go:build linux && (mips || mipsle || mips64 || mips64le)

package memlimit

// rlimitNproc is RLIMIT_NPROC from arch/mips/include/uapi/asm/resource.h,
// which package syscall does not name. mips numbers its rlimits apart from
// asm-generic: there 6, asm-generic's RLIMIT_NPROC, is RLIMIT_AS. The file
// name carries no _mips suffix, which Go would read as GOARCH=mips alone; the
// build line covers all four.
const rlimitNproc = 8
