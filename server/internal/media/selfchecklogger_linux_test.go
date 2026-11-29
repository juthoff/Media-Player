//go:build linux

// Tests that the construction-time self-checks report a skipped group kill
// (#1085). finishChild warns when waitid fails and the kill of the child's
// process group is skipped (#1078); a self-check that hands runChild a logger
// nobody reads loses that warning, and with it the only sign that a descendant
// of the check may still be running.
//
// The failure is staged the way a deployment meets it: SIGCHLD set to SIG_IGN,
// so the kernel reaps every child the moment it exits and finishChild's waitid
// fails ECHILD on every run. That disposition is process-wide and would break
// every parallel test in this binary, so each scenario re-execs the test binary
// into TestSelfCheckLoggerHelper, which skips unless selfCheckLoggerModeEnv
// names a scenario. The child stages its fakes first (fakeexec.WriteScript
// execs the script once, which needs SIGCHLD left alone), then ignores
// SIGCHLD, runs the scenario with warningRecorder's logger wrapped in
// ctxMarkHandler and a context carrying runCtxMarker, and writes the log and
// the run's error into files the parent named; the parent asserts on them.
// ctxMarkHandler writes what the context each record arrived with carried
// into the line as ctxmark=, so the text log shows whether the runner's
// context reached the warning (#1091).
//
// Linux only: finishChild's waitid and its warning exist only there. Package
// media, not media_test: the runners are unexported. The fakes are
// selfcheck_test.go's and memoryceilingselfcheck_test.go's.
//
// Scenarios:
//  1. runSelfCheck passes its logger and its context to runChild — checks: the
//     log (exactly one line, carrying level=WARN, skippedKillWarning, the
//     waitid error "no child processes" and ctxmark=<runCtxMarker>, the
//     marker from the context the run was handed), and the run's error text
//     ("no child processes", proving the child was reaped behind the runner's
//     back)
//  2. runTrampolineSelfCheck, given an armed trampoline, does the same —
//     checks: the same two
//  3. runDescriptorSelfCheck does the same — checks: the same two
//  4. New, NewThumbnailer and NewSubtitleConverter hand Logger to their
//     self-checks — checks, per constructor: the log (exactly one line carrying
//     skippedKillWarning, and that line carrying level=WARN and "no child
//     processes"), and the constructor's error text ("no child processes": the
//     first self-check fails on Wait's ECHILD, so construction stops there).
//     Not ctxmark: a constructor takes no context and builds its own
//
// Out of scope:
//   - The memory-ceiling and descriptor checks behind a constructor's first
//     one: under SIG_IGN the first check already fails, so construction never
//     reaches them. Scenarios 2 and 3 cover the runners those checks call.
//   - A seccomp profile denying waitid, the other cause finishChild names: not
//     stageable without privileges; it reaches the same warning.
package media

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The variables the parent sets in the child's environment, and the -test.run
// pattern that selects the helper. Anchored, so it cannot also match the
// parent test that spawns it.
const (
	// selfCheckLoggerModeEnv names the scenario the child runs, by its subtest
	// name; empty makes TestSelfCheckLoggerHelper skip.
	selfCheckLoggerModeEnv = "MEDIA_SELFCHECK_LOGGER_MODE"
	// selfCheckLoggerOutEnv names the directory the child writes its log and
	// its run's error into.
	selfCheckLoggerOutEnv = "MEDIA_SELFCHECK_LOGGER_OUT"
	// selfCheckLoggerHelperName is the -test.run pattern for the child.
	selfCheckLoggerHelperName = "^TestSelfCheckLoggerHelper$"
)

// The files the child writes inside selfCheckLoggerOutEnv's directory.
const (
	// selfCheckLoggerLogFile holds everything the recorder logger was told.
	selfCheckLoggerLogFile = "log.txt"
	// selfCheckLoggerErrFile holds the run's error text, empty for nil.
	selfCheckLoggerErrFile = "err.txt"
)

// selfCheckLoggerTimeout bounds one child run. A healthy run takes well under
// a second; this only keeps a wedged child from hanging the suite.
const selfCheckLoggerTimeout = 60 * time.Second

// selfCheckLoggerScenario is one row of the table both halves share: the
// parent runs one subtest per row, and the child finds its row by name.
type selfCheckLoggerScenario struct {
	// name is the subtest's name and the value of selfCheckLoggerModeEnv.
	name string
	// prepare stages the scenario's fakes, with SIGCHLD still at its default,
	// and returns the action the child runs once SIGCHLD is ignored. The
	// action returns the run's error.
	prepare func(t *testing.T) func(ctx context.Context, logger *slog.Logger) error
	// constructor marks a row that goes through New, NewThumbnailer or
	// NewSubtitleConverter, whose log may carry other lines than the warning.
	constructor bool
}

// selfCheckLoggerScenarios is the table of scenarios 1 to 4 in the file header.
func selfCheckLoggerScenarios() []selfCheckLoggerScenario {
	return []selfCheckLoggerScenario{
		{
			name: "runSelfCheck logs a skipped group kill",
			prepare: func(t *testing.T) func(context.Context, *slog.Logger) error {
				binary, _ := exitingBinary(t, "ffprobe", "", "", 0)
				return func(ctx context.Context, logger *slog.Logger) error {
					return runSelfCheck(ctx, binary, probeArgvSelfCheckArgs(), ErrProbeArgvRejected, logger, nil)
				}
			},
		},
		{
			name: "runTrampolineSelfCheck logs a skipped group kill",
			prepare: func(t *testing.T) func(context.Context, *slog.Logger) error {
				binary, _ := exitingBinary(t, "ffprobe", "", "", 0)
				// tr.self is this test binary, re-exec'd with the scenario env
				// inherited; TestMain's memlimit.Dispatch execs the fake before m.Run.
				tr := resolveTrampolineForTest(t, testCeiling)
				return func(ctx context.Context, logger *slog.Logger) error {
					return runTrampolineSelfCheck(ctx, tr, binary, probeArgvSelfCheckArgs(),
						ErrProbeMemoryCeilingUnusable, logger, nil)
				}
			},
		},
		{
			name: "runDescriptorSelfCheck logs a skipped group kill",
			prepare: func(t *testing.T) func(context.Context, *slog.Logger) error {
				binary, _ := exitingBinary(t, "ffprobe", "", "", 0)
				return func(ctx context.Context, logger *slog.Logger) error {
					_, _, _, err := runDescriptorSelfCheck(ctx, descriptorCheckContent, directBuild(binary), logger, nil)
					return err
				}
			},
		},
		{
			name:        "New hands its Logger to the self-checks",
			constructor: true,
			prepare: func(t *testing.T) func(context.Context, *slog.Logger) error {
				binary, _ := exitingBinary(t, "ffprobe", "", "", 0)
				return func(_ context.Context, logger *slog.Logger) error {
					_, err := New(Options{Binary: binary, Logger: logger})
					return err
				}
			},
		},
		{
			name:        "NewThumbnailer hands its Logger to the self-checks",
			constructor: true,
			prepare: func(t *testing.T) func(context.Context, *slog.Logger) error {
				binary, _ := exitingBinary(t, "ffmpeg", "", "", 0)
				return func(_ context.Context, logger *slog.Logger) error {
					_, err := NewThumbnailer(ThumbnailOptions{Binary: binary, Logger: logger})
					return err
				}
			},
		},
		{
			name:        "NewSubtitleConverter hands its Logger to the self-check",
			constructor: true,
			prepare: func(t *testing.T) func(context.Context, *slog.Logger) error {
				binary, _ := exitingBinary(t, "ffmpeg", "", "", 0)
				return func(_ context.Context, logger *slog.Logger) error {
					_, err := NewSubtitleConverter(SubtitleConverterOptions{Binary: binary, Logger: logger})
					return err
				}
			},
		},
	}
}

// TestSelfCheckLoggerHelper is the child half of every scenario in the file
// header, not a scenario of its own: it runs only in a process
// TestSelfCheckRunnersLogASkippedGroupKill spawned, and skips otherwise.
func TestSelfCheckLoggerHelper(t *testing.T) {
	mode := os.Getenv(selfCheckLoggerModeEnv)
	if mode == "" {
		t.Skip("helper process for TestSelfCheckRunnersLogASkippedGroupKill; not a scenario on its own")
	}
	out := os.Getenv(selfCheckLoggerOutEnv)
	if out == "" {
		t.Fatalf("%s is set but %s is not", selfCheckLoggerModeEnv, selfCheckLoggerOutEnv)
	}

	var scenario *selfCheckLoggerScenario
	for _, s := range selfCheckLoggerScenarios() {
		if s.name == mode {
			scenario = &s
			break
		}
	}
	if scenario == nil {
		t.Fatalf("%s=%q names no scenario", selfCheckLoggerModeEnv, mode)
	}

	// Staged before SIGCHLD is ignored: WriteScript execs each fake once and
	// waits for it, which an auto-reaped child would fail.
	run := scenario.prepare(t)

	// From here every child is reaped by the kernel the moment it exits, so
	// finishChild's waitid fails ECHILD. Reset on cleanup so nothing that runs
	// after the scenario in this process inherits the auto-reap.
	signal.Ignore(syscall.SIGCHLD)
	t.Cleanup(func() { signal.Reset(syscall.SIGCHLD) })

	recorder, logged := warningRecorder()
	logger := slog.New(ctxMarkHandler{inner: recorder.Handler()})
	ctx := context.WithValue(t.Context(), runCtxKey{}, runCtxMarker)
	runErr := run(ctx, logger)

	errText := ""
	if runErr != nil {
		errText = runErr.Error()
	}
	if err := os.WriteFile(filepath.Join(out, selfCheckLoggerLogFile), []byte(logged()), 0o600); err != nil {
		t.Fatalf("writing the log for the parent: %v", err)
	}
	if err := os.WriteFile(filepath.Join(out, selfCheckLoggerErrFile), []byte(errText), 0o600); err != nil {
		t.Fatalf("writing the error for the parent: %v", err)
	}
}

// TestSelfCheckRunnersLogASkippedGroupKill covers scenarios 1 to 4 in the file
// header.
func TestSelfCheckRunnersLogASkippedGroupKill(t *testing.T) {
	t.Parallel()

	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}

	for _, tc := range selfCheckLoggerScenarios() {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the child's exit status, the lines of the log
			// it recorded and what the warning line carries, and the run's error
			// text.
			t.Parallel()

			out := t.TempDir()
			ctx, cancel := context.WithTimeout(t.Context(), selfCheckLoggerTimeout)
			defer cancel()

			cmd := exec.CommandContext(ctx, self, "-test.run="+selfCheckLoggerHelperName)
			cmd.Env = append(os.Environ(),
				selfCheckLoggerModeEnv+"="+tc.name,
				selfCheckLoggerOutEnv+"="+out)
			output, runErr := cmd.CombinedOutput()
			if runErr != nil {
				t.Fatalf("the helper process failed: %v; output:\n%s", runErr, output)
			}

			logBytes, err := os.ReadFile(filepath.Join(out, selfCheckLoggerLogFile))
			if err != nil {
				t.Fatalf("reading the child's log: %v — the helper never ran the scenario; output:\n%s",
					err, output)
			}
			errBytes, err := os.ReadFile(filepath.Join(out, selfCheckLoggerErrFile))
			if err != nil {
				t.Fatalf("reading the child's error: %v; output:\n%s", err, output)
			}

			// The staging itself: under SIG_IGN the kernel reaps the fake, so the
			// run fails on Wait's ECHILD. A run that succeeded was not staged.
			if errText := string(errBytes); !strings.Contains(errText, "no child processes") {
				t.Errorf("the run's error = %q, want it to carry Wait's ECHILD (\"no child processes\"): "+
					"with SIGCHLD ignored the fake is reaped before the runner can wait for it", errText)
			}

			log := string(logBytes)
			if log == "" {
				t.Fatal("the logger was told nothing, want the skipped-group-kill warning: a self-check " +
					"must hand runChild the logger it was given, not one that discards (#1085)")
			}
			lines := strings.Split(strings.TrimSuffix(log, "\n"), "\n")
			var warnings []string
			for _, line := range lines {
				if strings.Contains(line, skippedKillWarning) {
					warnings = append(warnings, line)
				}
			}
			if !tc.constructor && len(lines) != 1 {
				t.Errorf("the log = %q, want exactly one line: the runner logs nothing of its own", log)
			}
			if len(warnings) != 1 {
				t.Fatalf("the log = %q, want exactly one line carrying %q: one run, one skipped kill",
					log, skippedKillWarning)
			}
			for _, want := range []string{"level=WARN", "no child processes"} {
				if !strings.Contains(warnings[0], want) {
					t.Errorf("the warning line %q does not contain %q", warnings[0], want)
				}
			}
			// A constructor builds its own context, so only a runner, handed
			// the helper's, can carry the marker through to the warning.
			if want := ctxMarkKey + "=" + strconv.Quote(runCtxMarker); !tc.constructor &&
				!strings.Contains(warnings[0], want) {
				t.Errorf("the warning line %q does not contain %q: the runner must hand runChild "+
					"the context it was given, and finishChild must log the warning with it (#1091)",
					warnings[0], want)
			}
		})
	}
}

// ctxMarkKey is the attribute ctxMarkHandler adds to every record.
const ctxMarkKey = "ctxmark"

// ctxMarkHandler wraps another slog.Handler and adds ctxMarkKey to every
// record, valued with what runCtxKey resolved to in the context Handle
// received ("" when it carried nothing), so a text log line shows whether the
// caller's context reached the logging call.
type ctxMarkHandler struct {
	// inner is the handler records are passed on to.
	inner slog.Handler
}

// Enabled defers to inner.
func (h ctxMarkHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

// Handle adds ctxMarkKey, read from ctx, and passes the record on to inner.
func (h ctxMarkHandler) Handle(ctx context.Context, r slog.Record) error {
	marker, _ := ctx.Value(runCtxKey{}).(string)
	// Clone before AddAttrs: a Record copy shares its attr storage with the
	// caller's, and slog.Record forbids modifying both (see Record.Clone).
	r = r.Clone()
	r.AddAttrs(slog.String(ctxMarkKey, marker))
	return h.inner.Handle(ctx, r)
}

// WithAttrs wraps inner's WithAttrs, so the mark is still added.
func (h ctxMarkHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return ctxMarkHandler{inner: h.inner.WithAttrs(attrs)}
}

// WithGroup wraps inner's WithGroup, so the mark is still added.
func (h ctxMarkHandler) WithGroup(name string) slog.Handler {
	return ctxMarkHandler{inner: h.inner.WithGroup(name)}
}
