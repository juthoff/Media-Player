// Tests for the trampoline value (#805): the one place a Prober, Thumbnailer
// or SubtitleConverter decides whether a child runs directly or through
// internal/memlimit's re-exec, and whether an exit status is the trampoline's
// own failure rather than the real binary's.
//
// Package media, not media_test: trampoline and its methods are unexported.
// Every method is pure, so nothing here forks; whether a wrapped argv actually
// reaches the real binary is memorylimit_test.go's to prove.
//
// Scenarios:
//  1. wrap on a trampoline with no limit hands back the binary and args
//     untouched, whether or not self is set, and whether or not a process cap
//     is set — checks: the returned program equals binary, and the returned
//     argv equals args element for element
//  2. wrap with a limit routes the exec through self with memlimit's own argv,
//     carrying the trampoline's RLIMIT_NPROC cap, 0 when none is set (#1237) —
//     checks: the returned program equals self, and the returned argv equals
//     memlimit.Args(limit, nproc, binary, args) element for element
//  3. failed with no limit is false for every code, memlimit's own failure
//     codes included, because no trampoline ran to produce one — checks: the
//     returned bool for 0, 1, 70, 71 and 72
//  4. failed with a limit agrees with memlimit.Failed — checks: the returned
//     bool is true for 70, 71 and 72 (a pool uid whose task budget was already
//     spent, #1249), false for 0, 1 and 73, and equals memlimit.Failed of the
//     same code
//  5. armed reports whether a limit is set, reading only the limit as wrap
//     does: false for the zero value, for a self with no limit and for a
//     process cap with no limit, true for a one-byte limit, a 512 MiB limit,
//     and a limit with an empty self — checks: the returned bool
//  6. builder returns a closure that execs exactly as wrap would on the argv
//     buildArgs makes for the operand: the binary and that argv untouched for
//     the zero value, for a self with no limit and for a process cap with no
//     limit, self with memlimit's own argv for a 512 MiB and a one-byte limit,
//     with and without a process cap — checks: the returned program equals
//     binary or self, and the returned argv equals buildArgs(operand) or
//     memlimit.Args(limit, nproc, binary, buildArgs(operand)) element for
//     element
//  7. the closure builder returns calls buildArgs with exactly the operand it
//     was given, once per call and never cached — checks: the operand
//     buildArgs received, and the number of buildArgs calls after one closure
//     call (1) and after a second (2)
//  8. failure turns a trampoline failure code into the error a caller returns
//     (#1257): nil for every code when not armed (70, 71 and 72 included) and
//     for 0, 1 and 73 when armed; the caller's sentinel itself for 70 and 71;
//     and for 72, a spent task budget, an error that wraps the sentinel and
//     names the process budget and its cap — for a local sentinel,
//     ErrProbeMemoryLimitFailed and ErrExtractMemoryLimitFailed, and for a cap
//     other than childProcessCap — checks: err == nil, err == sentinel, or
//     errors.Is(err, sentinel) with err != sentinel and err.Error() containing
//     "process budget" and t.nproc in decimal
//
// Out of scope:
//   - What Dispatch does with the argv wrap builds: internal/memlimit's own
//     tests and memorylimit_test.go cover the re-exec end to end.
package media

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/memlimit"
)

// TestTrampolineWrap covers scenarios 1 and 2 in the file header.
func TestTrampolineWrap(t *testing.T) {
	t.Parallel()

	const (
		// self stands in for this process's own executable.
		self = "/proc/self/exe"
		// binary stands in for a resolved ffprobe path.
		binary = "/usr/bin/ffprobe"
	)
	// args is a representative probe argv, the file path last.
	args := []string{"-v", "error", "-show_streams", "film.mp4"}

	tests := []struct {
		// name is the subtest's name.
		name string
		// tr is the trampoline under test.
		tr trampoline
		// wantProgram is the program wrap must return.
		wantProgram string
		// wantArgv is the argv wrap must return.
		wantArgv []string
	}{
		{
			name:        "the zero value execs the binary directly",
			tr:          trampoline{},
			wantProgram: binary,
			wantArgv:    args,
		},
		{
			name:        "a self with no limit still execs the binary directly",
			tr:          trampoline{self: self, limit: 0},
			wantProgram: binary,
			wantArgv:    args,
		},
		{
			name:        "a process cap with no limit still execs the binary directly",
			tr:          trampoline{self: self, limit: 0, nproc: childProcessCap},
			wantProgram: binary,
			wantArgv:    args,
		},
		{
			name:        "a limit execs self with memlimit's trampoline argv",
			tr:          trampoline{self: self, limit: 512 << 20},
			wantProgram: self,
			wantArgv:    memlimit.Args(512<<20, 0, binary, args),
		},
		{
			name:        "a one-byte limit is still a limit",
			tr:          trampoline{self: self, limit: 1},
			wantProgram: self,
			wantArgv:    memlimit.Args(1, 0, binary, args),
		},
		{
			name:        "a limit with a process cap carries the cap in memlimit's argv",
			tr:          trampoline{self: self, limit: 512 << 20, nproc: childProcessCap},
			wantProgram: self,
			wantArgv:    memlimit.Args(512<<20, childProcessCap, binary, args),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned program and argv.
			t.Parallel()

			program, argv := tc.tr.wrap(binary, args)

			if program != tc.wantProgram {
				t.Errorf("%+v.wrap() program = %q, want %q", tc.tr, program, tc.wantProgram)
			}
			if !slices.Equal(argv, tc.wantArgv) {
				t.Errorf("%+v.wrap() argv = %q, want %q", tc.tr, argv, tc.wantArgv)
			}
		})
	}
}

// TestTrampolineFailed covers scenarios 3 and 4 in the file header.
func TestTrampolineFailed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// tr is the trampoline under test.
		tr trampoline
		// exitCode is the child's exit status handed to failed.
		exitCode int
		// want is what failed must return.
		want bool
	}{
		{name: "no limit, success", tr: trampoline{self: "/proc/self/exe"}, exitCode: 0, want: false},
		{name: "no limit, ordinary refusal", tr: trampoline{self: "/proc/self/exe"}, exitCode: 1, want: false},
		{name: "no limit, setrlimit code is the binary's own", tr: trampoline{self: "/proc/self/exe"}, exitCode: 70, want: false},
		{name: "no limit, exec code is the binary's own", tr: trampoline{}, exitCode: 71, want: false},
		{name: "no limit, task budget code is the binary's own", tr: trampoline{self: "/proc/self/exe", nproc: childProcessCap}, exitCode: 72, want: false},
		{name: "limit, success", tr: trampoline{self: "/proc/self/exe", limit: 512 << 20}, exitCode: 0, want: false},
		{name: "limit, ordinary refusal", tr: trampoline{self: "/proc/self/exe", limit: 512 << 20}, exitCode: 1, want: false},
		{name: "limit, setrlimit failure", tr: trampoline{self: "/proc/self/exe", limit: 512 << 20}, exitCode: 70, want: true},
		{name: "limit, exec failure", tr: trampoline{self: "/proc/self/exe", limit: 512 << 20}, exitCode: 71, want: true},
		{name: "limit, task budget exhausted", tr: trampoline{self: "/proc/self/exe", limit: 512 << 20, nproc: childProcessCap}, exitCode: 72, want: true},
		{name: "limit, code past Dispatch's own", tr: trampoline{self: "/proc/self/exe", limit: 512 << 20, nproc: childProcessCap}, exitCode: 73, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned bool and, with a limit, that it
			// matches memlimit.Failed for the same code.
			t.Parallel()

			got := tc.tr.failed(tc.exitCode)

			if got != tc.want {
				t.Errorf("%+v.failed(%d) = %t, want %t", tc.tr, tc.exitCode, got, tc.want)
			}
			if tc.tr.limit > 0 && got != memlimit.Failed(tc.exitCode) {
				t.Errorf("%+v.failed(%d) = %t, but memlimit.Failed(%d) = %t — with a limit the "+
					"two must agree", tc.tr, tc.exitCode, got, tc.exitCode, memlimit.Failed(tc.exitCode))
			}
		})
	}
}

// failureShape is the kind of error trampoline.failure must return for one row
// of TestTrampolineFailure.
type failureShape int

const (
	// noFailure is a nil error: the exit code is the real binary's own.
	noFailure failureShape = iota
	// bareSentinel is the caller's sentinel itself, identical by ==, as every
	// trampoline failure was before #1257 and every one but the spent task
	// budget still is.
	bareSentinel
	// budgetExhausted is an error that wraps the caller's sentinel and names
	// the process budget and its cap (#1257).
	budgetExhausted
)

// TestTrampolineFailure covers scenario 8 in the file header.
func TestTrampolineFailure(t *testing.T) {
	t.Parallel()

	// errLocal stands in for a caller's own sentinel, so failure is seen to
	// wrap whatever it is handed rather than one of this package's two.
	errLocal := errors.New("local trampoline sentinel")
	// self stands in for this process's own executable.
	const self = "/proc/self/exe"
	// armed is a trampoline as armTrampolineSelf returns it for a child run
	// under a configured identity.
	armed := trampoline{self: self, limit: 512 << 20, nproc: childProcessCap}

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// tr is the trampoline under test.
		tr trampoline
		// exitCode is the child's exit status handed to failure.
		exitCode int
		// sentinel is the error handed to failure.
		sentinel error
		// want is the kind of error failure must return.
		want failureShape
	}{
		{name: "not armed, setrlimit code is the binary's own", tr: trampoline{}, exitCode: 70, sentinel: errLocal, want: noFailure},
		{name: "not armed, exec code is the binary's own", tr: trampoline{}, exitCode: 71, sentinel: errLocal, want: noFailure},
		{name: "not armed, task budget code is the binary's own", tr: trampoline{}, exitCode: 72, sentinel: errLocal, want: noFailure},
		{name: "armed, success", tr: armed, exitCode: 0, sentinel: errLocal, want: noFailure},
		{name: "armed, ordinary refusal", tr: armed, exitCode: 1, sentinel: errLocal, want: noFailure},
		{name: "armed, code past Dispatch's own", tr: armed, exitCode: 73, sentinel: errLocal, want: noFailure},
		{name: "armed, setrlimit failure is the bare sentinel", tr: armed, exitCode: 70, sentinel: errLocal, want: bareSentinel},
		{name: "armed, exec failure is the bare sentinel", tr: armed, exitCode: 71, sentinel: errLocal, want: bareSentinel},
		{name: "armed, spent task budget wraps a caller's sentinel", tr: armed, exitCode: 72, sentinel: errLocal, want: budgetExhausted},
		{name: "armed, spent task budget wraps the probe sentinel", tr: armed, exitCode: 72, sentinel: ErrProbeMemoryLimitFailed, want: budgetExhausted},
		{name: "armed, spent task budget wraps the extract sentinel", tr: armed, exitCode: 72, sentinel: ErrExtractMemoryLimitFailed, want: budgetExhausted},
		{
			name:     "armed, spent task budget names the trampoline's own cap",
			tr:       trampoline{self: self, limit: 512 << 20, nproc: 4096},
			exitCode: 72,
			sentinel: errLocal,
			want:     budgetExhausted,
		},
		{
			// Dispatch never checks a budget without a cap, so it cannot have
			// exited 72 here: no budget is named for a code it did not produce.
			name:     "armed with no process cap, 72 is the bare sentinel",
			tr:       trampoline{self: self, limit: 512 << 20},
			exitCode: 72,
			sentinel: errLocal,
			want:     bareSentinel,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: err == nil, err == tc.sentinel, or
			// errors.Is(err, tc.sentinel) with err != tc.sentinel and err.Error()
			// containing "process budget" and tc.tr.nproc in decimal.
			t.Parallel()

			err := tc.tr.failure(tc.exitCode, tc.sentinel)

			switch tc.want {
			case noFailure:
				if err != nil {
					t.Errorf("%+v.failure(%d, %v) = %v, want nil: the code is the real binary's own",
						tc.tr, tc.exitCode, tc.sentinel, err)
				}
			case bareSentinel:
				if err != tc.sentinel {
					t.Errorf("%+v.failure(%d, %v) = %v, want the sentinel itself, unwrapped",
						tc.tr, tc.exitCode, tc.sentinel, err)
				}
			case budgetExhausted:
				if !errors.Is(err, tc.sentinel) {
					t.Fatalf("%+v.failure(%d, %v) = %v, want it to unwrap to the sentinel: callers "+
						"classify every trampoline failure by it", tc.tr, tc.exitCode, tc.sentinel, err)
				}
				if err == tc.sentinel {
					t.Errorf("%+v.failure(%d, %v) is the bare sentinel, want it wrapped with the "+
						"exhausted process budget", tc.tr, tc.exitCode, tc.sentinel)
				}
				if !strings.Contains(err.Error(), "process budget") {
					t.Errorf("%+v.failure(%d, %v) = %q, want it to name the exhausted process budget",
						tc.tr, tc.exitCode, tc.sentinel, err)
				}
				if wantCap := strconv.FormatUint(tc.tr.nproc, 10); !strings.Contains(err.Error(), wantCap) {
					t.Errorf("%+v.failure(%d, %v) = %q, want it to name the cap %s",
						tc.tr, tc.exitCode, tc.sentinel, err, wantCap)
				}
			}
		})
	}
}

// TestTrampolineArmed covers scenario 5 in the file header.
func TestTrampolineArmed(t *testing.T) {
	t.Parallel()

	// self stands in for this process's own executable.
	const self = "/proc/self/exe"

	tests := []struct {
		// name is the subtest's name.
		name string
		// tr is the trampoline under test.
		tr trampoline
		// want is what armed must return.
		want bool
	}{
		{name: "the zero value is not armed", tr: trampoline{}, want: false},
		{name: "a self with no limit is not armed", tr: trampoline{self: self, limit: 0}, want: false},
		{name: "a process cap with no limit is not armed", tr: trampoline{self: self, nproc: childProcessCap}, want: false},
		{name: "a one-byte limit is still a limit", tr: trampoline{self: self, limit: 1}, want: true},
		{name: "a 512 MiB limit is armed", tr: trampoline{self: self, limit: 512 << 20}, want: true},
		{name: "a limit with an empty self is armed, reading only the limit as wrap does", tr: trampoline{limit: 512 << 20}, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned bool.
			t.Parallel()

			if got := tc.tr.armed(); got != tc.want {
				t.Errorf("%+v.armed() = %t, want %t", tc.tr, got, tc.want)
			}
		})
	}
}

// TestTrampolineBuilder covers scenarios 6 and 7 in the file header.
func TestTrampolineBuilder(t *testing.T) {
	t.Parallel()

	const (
		// self stands in for this process's own executable.
		self = "/proc/self/exe"
		// binary stands in for a resolved ffprobe path.
		binary = "/usr/bin/ffprobe"
		// operand stands in for the descriptor path a probe reads its file
		// through.
		operand = "/dev/fd/3"
	)
	// buildArgs is a representative probe argv builder, the operand last. It
	// is pure, so the expectations below can call it themselves.
	buildArgs := func(operand string) []string {
		return []string{"-v", "error", "-show_streams", operand}
	}

	tests := []struct {
		// name is the subtest's name.
		name string
		// tr is the trampoline under test.
		tr trampoline
		// wantProgram is the program the built closure must return.
		wantProgram string
		// wantArgv is the argv the built closure must return.
		wantArgv []string
	}{
		{
			name:        "the zero value execs the binary directly",
			tr:          trampoline{},
			wantProgram: binary,
			wantArgv:    buildArgs(operand),
		},
		{
			name:        "a self with no limit still execs the binary directly",
			tr:          trampoline{self: self, limit: 0},
			wantProgram: binary,
			wantArgv:    buildArgs(operand),
		},
		{
			name:        "a process cap with no limit still execs the binary directly",
			tr:          trampoline{self: self, limit: 0, nproc: childProcessCap},
			wantProgram: binary,
			wantArgv:    buildArgs(operand),
		},
		{
			name:        "a limit execs self with memlimit's trampoline argv",
			tr:          trampoline{self: self, limit: 512 << 20},
			wantProgram: self,
			wantArgv:    memlimit.Args(512<<20, 0, binary, buildArgs(operand)),
		},
		{
			name:        "a one-byte limit is still a limit",
			tr:          trampoline{self: self, limit: 1},
			wantProgram: self,
			wantArgv:    memlimit.Args(1, 0, binary, buildArgs(operand)),
		},
		{
			name:        "a limit with a process cap carries the cap in memlimit's argv",
			tr:          trampoline{self: self, limit: 512 << 20, nproc: childProcessCap},
			wantProgram: self,
			wantArgv:    memlimit.Args(512<<20, childProcessCap, binary, buildArgs(operand)),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned program and argv, the operand
			// buildArgs received, and the number of buildArgs calls after one
			// and after two closure calls.
			t.Parallel()

			// calls counts how many times the closure invoked buildArgs.
			calls := 0
			// gotOperand is the operand buildArgs last received.
			gotOperand := ""
			// counting wraps buildArgs, recording each call and its operand.
			counting := func(operand string) []string {
				calls++
				gotOperand = operand
				return buildArgs(operand)
			}

			build := tc.tr.builder(binary, counting)
			program, argv := build(operand)

			if program != tc.wantProgram {
				t.Errorf("%+v.builder()(%q) program = %q, want %q", tc.tr, operand, program, tc.wantProgram)
			}
			if !slices.Equal(argv, tc.wantArgv) {
				t.Errorf("%+v.builder()(%q) argv = %q, want %q", tc.tr, operand, argv, tc.wantArgv)
			}
			if gotOperand != operand {
				t.Errorf("%+v.builder()(%q) handed buildArgs %q, want %q", tc.tr, operand, gotOperand, operand)
			}
			if calls != 1 {
				t.Errorf("%+v.builder()(%q) called buildArgs %d times, want 1", tc.tr, operand, calls)
			}

			build(operand)
			if calls != 2 {
				t.Errorf("after a second call, buildArgs ran %d times in all, want 2 — "+
					"the closure must build a fresh argv on every call", calls)
			}
		})
	}
}
