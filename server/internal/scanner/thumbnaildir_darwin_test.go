//go:build darwin

// Tests for the half of tightenThumbnailDir that a chmod which fails is the
// whole of: a cache directory this process can open, finds open to the rest of
// the machine, and cannot narrow.
//
// The other two arms need nothing from this file. A directory that cannot be
// opened at all is thumbnailcache_internal_test.go's, staged with a path that is
// not a directory; a directory already narrow enough is every scan in the suite.
// What is left is a chmod that is refused, and the three routes to one are a
// second uid, which a test process cannot arrange; a filesystem that accepts the
// call and keeps the mode it was mounted with, which a test cannot mount; and an
// immutable flag, which needs no privilege at all.
//
// The third is what this file uses, following internal/storage's
// immutable_darwin_test.go exactly: chflags(2) with UF_IMMUTABLE — `chflags
// uchg` — is settable by the owner, makes fchmod answer EPERM while leaving the
// mode exactly as staged, and is reversible by the same call. Everything it
// touches is inside t.TempDir, so no system directory is involved and a root
// runner is no different from an ordinary one.
//
// Build-tagged darwin and not unix, which is the cost of it, and the same cost
// that file accepts: Linux's equivalent is chattr +i, and setting
// FS_IMMUTABLE_FL needs CAP_LINUX_IMMUTABLE, so a unix-tagged version would fail
// on any CI runner without that capability and skipping there would leave a
// scenario that only ever skips. Unlike storage's, this is the only coverage
// this arm has anywhere — stated plainly rather than glossed: on a Linux CI
// runner tightenThumbnailDir's failed-chmod arm goes unexercised, and what
// stands behind it there is the assertion below having been run on a developer
// machine.
//
// Package scanner, not scanner_test: tightenThumbnailDir is unexported, so
// what a scenario can observe is the root it hands back, the log line and the
// mode afterwards.
//
// Scenarios:
//  1. a cache directory that cannot be narrowed is reported, left as it is and
//     still handed back as a root — checks: the warning that the tightening
//     failed, that the earlier warning naming the directory as exposed was
//     written too, that tightenThumbnailDir returns a non-nil *os.Root (a
//     refused chmod is a warning, not a refusal, #709), and the directory's own
//     permission bits afterwards
//
// Out of scope:
//   - Every reason a chmod can fail other than the flag staged here. The
//     function does the same thing with any of them — one warning, and the
//     directory left as it is — so staging a second errno would re-run this
//     scenario rather than add one.
package scanner

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// ufImmutable is UF_IMMUTABLE from <sys/stat.h>: the owner-settable flag that
// makes a file or directory unmodifiable, which `chflags uchg` sets.
//
// Written out rather than imported, for the reason internal/storage's own copy
// gives: the standard library's syscall package exports Chflags on darwin but
// none of the flag values to pass it, and golang.org/x/sys/unix is an indirect
// dependency that importing from a test would promote. A wrong value would not
// go unnoticed — the chmod would then succeed and the assertion below would
// fail rather than pass quietly.
const ufImmutable = 0x00000002

// capturingHandler collects the messages written through it.
//
// Messages only: what this scenario asserts is which of the two lines were
// written, and the attributes carried alongside them are thumbnail.go's own
// business rather than this file's.
type capturingHandler struct {
	mu       sync.Mutex
	messages []string
}

func (h *capturingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *capturingHandler) Handle(_ context.Context, record slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.messages = append(h.messages, record.Message)
	return nil
}

func (h *capturingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *capturingHandler) WithGroup(string) slog.Handler { return h }

// wrote reports whether any captured message starts with prefix.
//
// A prefix rather than the whole message, so a reworded explanation does not
// fail a scenario that is about which branch ran.
func (h *capturingHandler) wrote(prefix string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	for _, message := range h.messages {
		if strings.HasPrefix(message, prefix) {
			return true
		}
	}
	return false
}

func TestTightenThumbnailDirReportsAChmodItCannotMake(t *testing.T) {
	// Attributes checked: the two warnings written, whether a root came back,
	// and the directory's permission bits afterwards.
	t.Parallel()

	// Wide open, which is what makes the function try to narrow it at all, and
	// created explicitly at that mode rather than left to a umask that would
	// only ever remove bits.
	dir := filepath.Join(t.TempDir(), "thumbnails")
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatalf("staging the loose cache directory: %v", err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatalf("setting the loose mode past the umask: %v", err)
	}

	if err := syscall.Chflags(dir, ufImmutable); err != nil {
		// Skipped rather than failed, following storage's own reasoning: the
		// flag is a filesystem feature and not every volume a developer checks
		// out onto carries one, and a test that cannot stage its precondition
		// has found nothing about the subject.
		t.Skipf("chflags uchg on %s: %v — this filesystem carries no immutable flag, so the one "+
			"privilege-free way to stage a chmod that fails is unavailable here", dir, err)
	}
	// Registered the instant the flag is set and before the first assertion.
	// Cleanups run last-in-first-out, so this fires ahead of t.TempDir's own
	// removal; without it a failure below would leave an immutable directory
	// that RemoveAll cannot delete.
	t.Cleanup(func() { _ = syscall.Chflags(dir, 0) })

	handler := &capturingHandler{}
	root := tightenThumbnailDir(t.Context(), slog.New(handler), dir)
	if root == nil {
		t.Errorf("tightenThumbnailDir() = nil, want a root: a chmod that was refused is warned " +
			"about and the cache still used, as before #709 — only a foreign owner or a directory " +
			"that cannot be opened withholds the root")
	} else {
		t.Cleanup(func() { _ = root.Close() })
	}

	if !handler.wrote("the thumbnail cache directory is open to the rest of this machine") {
		t.Errorf("the exposure warning was never written; without it a household is never warned "+
			"at all that a cache the rest of the machine could reach is to be treated as exposed. "+
			"Captured: %v", handler.messages)
	}
	if !handler.wrote("tightening the thumbnail cache directory failed") {
		t.Errorf("the failed-tightening warning was never written, so a directory this server "+
			"could not narrow looks exactly like one it narrowed successfully. Captured: %v",
			handler.messages)
	}

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat of the cache directory: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o777 {
		t.Errorf("the cache directory is mode %o, want the 777 it was staged at — a chmod that "+
			"was refused must leave the mode exactly as it found it, which is what the warning "+
			"is describing", got)
	}
}
