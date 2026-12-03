// export_test.go exposes two names of the trampoline's task-budget pre-check
// (#1249) to this package's external tests: nproc_test.go sizes the caps its
// scenarios ask for above this uid's current task count plus the reserve, so a
// shared uid that already holds many tasks does not turn a cap those scenarios
// expect applied into a refusal.
//
// The _test.go suffix keeps both out of every non-test build.
package memlimit

// CountUIDTasks is countUIDTasks, the number of tasks the given real uid holds
// in /proc, the given pid excluded; 0 off linux.
var CountUIDTasks = countUIDTasks

// TargetTaskReserve is targetTaskReserve, the room in tasks a trampoline's
// applied cap must leave the target beyond what its uid already holds.
const TargetTaskReserve = targetTaskReserve
