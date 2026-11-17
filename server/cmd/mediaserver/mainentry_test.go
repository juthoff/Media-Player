// Tests for main itself — the four lines between the process starting and run
// taking over.
//
// main_test.go and umask_test.go both record main as out of scope, on the
// grounds that no test process runs it. That was true and is what this file
// changes, for the one argument list where main returns instead of exiting:
// --version. config.Load answers it before it reads a file or an environment
// variable, so run prints a line and returns nil, main falls off the end, and
// everything main did on the way there is observable afterwards — which is the
// only shape in which any of it is.
//
// What that earns is small and worth stating exactly. It is the wiring: that
// main hands run the argument list this process was given rather than something
// of its own, that it hands it the real standard output rather than the log
// stream, and that the umask floor is installed by the time main is done. It is
// not the failure path, and it is not the order of the first two statements —
// see Out of scope.
//
// Placement note: this file is `package main`, which is forced rather than
// chosen — a main package cannot be imported. main_test.go records the same
// constraint for run.
//
// Nothing here calls t.Parallel, and it could not: the scenario replaces
// os.Args, os.Stdout and the process umask, three process-global values that a
// parallel test reading or writing at the same time would race on with no lock
// to take. t.Parallel's own contract is what makes the serial phase safe — a
// parallel test runs "with (and only with) other parallel tests" — and
// umask_test.go states the same argument at length for the third of them.
//
// Scenarios:
//  1. main prints the version to the real standard output and returns — checks:
//     that main returned at all, the line that reached os.Stdout, that the
//     argument list came from os.Args rather than from anywhere else, and the
//     process umask afterwards
//
// Out of scope:
//   - main's failure path: the fmt.Fprintln to stderr and the os.Exit(1) after
//     it. os.Exit ends the process, so a test that reached it would take the
//     test binary and every result it had not yet reported with it, and no
//     in-process assertion can observe a call that never returns. Named rather
//     than left silent: main's fmt.Fprintln(os.Stderr, …) and its os.Exit(1).
//   - That applyUmask runs before run rather than after it. Both orders leave
//     the same mask installed once main has returned, so nothing behavioural
//     tells them apart; asserting on it would be a claim about the syntax tree.
//     umask_test.go records the same limit.
//   - memlimit.Dispatch's re-exec, which never returns on the path it exists
//     for. TestMain answers the same sentinel for the whole binary, and
//     internal/memlimit owns the trampoline itself.
package main

import (
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
)

// TestMainEntryPoint covers main for the one argument list that lets it return.
// See the file header for the scenario list and for why nothing here runs in
// parallel.
func TestMainEntryPoint(t *testing.T) {
	// Attributes checked: that main returned, the line on os.Stdout, that the
	// arguments came from os.Args, and the process umask afterwards.

	// os.Args is what main reads and there is no parameter to pass instead —
	// that is the whole of what this scenario can observe about the wiring, so
	// it is moved rather than worked around. A version flag and nothing else:
	// go test's own flags would be rejected by config.Load, which is a different
	// scenario and one main_test.go already owns through run.
	originalArgs := os.Args
	t.Cleanup(func() { os.Args = originalArgs })
	os.Args = []string{"mediaserver", "--version"}

	// The real os.Stdout, for the same reason. Stdout is reserved for --version
	// precisely so it can be captured on its own, and a pipe is the only way to
	// read what a *os.File-typed global received. The line is a few dozen bytes,
	// far inside a pipe's buffer, so nothing here can deadlock on an unread
	// writer.
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatalf("opening a pipe to stand in for os.Stdout: %v", err)
	}
	originalStdout := os.Stdout
	t.Cleanup(func() {
		os.Stdout = originalStdout
		read.Close()
	})
	os.Stdout = write

	// The floor main installs is never lifted — it belongs to the process for
	// its whole life, and main's own failure path leaves through os.Exit, which
	// would run no restore. That is right for the server and wrong for a test
	// binary that has scenarios left to run, so the runner's own mask is put
	// back here rather than in main.
	originalUmask := syscall.Umask(0)
	syscall.Umask(originalUmask)
	t.Cleanup(func() { syscall.Umask(originalUmask) })

	main()

	// Reaching this line is itself an assertion: main returns only when run
	// returned nil, because every other path leaves through os.Exit(1) and would
	// take this test binary with it.
	os.Stdout = originalStdout
	if err := write.Close(); err != nil {
		t.Fatalf("closing the stand-in for os.Stdout: %v", err)
	}
	printed, err := io.ReadAll(read)
	if err != nil {
		t.Fatalf("reading what main wrote to os.Stdout: %v", err)
	}

	if got, want := strings.TrimSpace(string(printed)), versionString(); got != want {
		t.Errorf("main() wrote %q to os.Stdout, want %q — the line is what proves main passed "+
			"os.Args and os.Stdout through to run rather than an argument list of its own", got, want)
	}

	// syscall.Umask has no read-only form: it installs and reports in the same
	// call, so the floor is read by replacing it and immediately putting it
	// back.
	installed := syscall.Umask(originalUmask)
	syscall.Umask(installed)
	if installed != processUmask {
		t.Errorf("the process umask after main() is %#o, want %#o — the floor under the permission "+
			"bits of everything this process creates is main's to install, and run is deliberately "+
			"not the thing that moves it", installed, processUmask)
	}
}
