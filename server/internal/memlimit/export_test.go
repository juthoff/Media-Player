// export_test.go exposes three internal names to this package's external
// tests. Two belong to the trampoline's task-budget pre-check (#1249):
// nproc_test.go sizes the caps its scenarios ask for above this uid's current
// task count plus the reserve, so a shared uid that already holds many tasks
// does not turn a cap those scenarios expect applied into a refusal. The third
// is the subprocess exit-status step dispatch_internal_test.go defines, so
// memlimit_test.go's subprocess scenarios share it rather than copy it (#1254).
//
// The _test.go suffix keeps all three out of every non-test build.
package memlimit

// CountUIDTasks is countUIDTasks, the number of tasks the given real uid holds
// in /proc, the given pid excluded; 0 off linux.
var CountUIDTasks = countUIDTasks

// TargetTaskReserve is targetTaskReserve, the room in tasks a trampoline's
// applied cap must leave the target beyond what its uid already holds.
const TargetTaskReserve = targetTaskReserve

// ExitCodeOf is exitCodeOf: a finished subprocess's exit status, 0 for a nil
// error, failing the test on an error that is not an *exec.ExitError.
var ExitCodeOf = exitCodeOf
