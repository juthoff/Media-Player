//go:build !linux

package media

import (
	"context"
	"log/slog"
	"os/exec"
)

// EnableDescendantSweep does nothing off linux: there is no child subreaper to
// become, so a descendant that leaves its child's process group still escapes
// the group kill. Every non-linux host is a developer's machine.
func EnableDescendantSweep(_ *slog.Logger) {}

// startTracked is cmd.Start: off linux nothing sweeps, so nothing is tracked,
// and finishchild_other.go has no untrack or sweep to call.
func startTracked(cmd *exec.Cmd) error { return cmd.Start() }

// childUIDBeforeRelease is nil off linux: with no sweep to reap what a kill
// helper re-parents, childUIDs releases a uid without killing anything (#1112).
var childUIDBeforeRelease func(ctx context.Context, uid, gid uint32) bool

// childUIDOnQuarantine is nil off linux: with no hook, nothing is quarantined
// (#1168).
var childUIDOnQuarantine func(uid uint32)
