//go:build unix

// A canary for escapesRoot's sentinel match, isolated from Probe and Extract.
//
// TestProbeEntryKind (probe_unix_test.go) and its Extract counterpart
// (thumbnail_unix_test.go) already stage a real symlink escape and a real
// intermediate-file substitution through a real os.Root, so a Go release that
// rewords errPathEscapes turns them red today. Both prove the predicates
// through the whole Probe/Extract call chain, though, which is exactly the
// chain a future refactor is most likely to touch — a change that stopped
// routing either scenario through openInRoot would silently stop exercising
// escapesRoot at all, and neither test would say why it went quiet. This file
// asks os.Root directly, with nothing routed through Probe, Extract or the
// fake ffprobe in between, so the canary keeps working even if that call
// chain changes shape (issue #327).
//
// Package media, not media_test: escapesRoot and intermediateNotDir are
// unexported.
//
// Scenarios:
//  1. escapesRoot recognises a real os.Root escape refusal — checks: a real
//     symlinked-away intermediate component, resolved through a real os.Root,
//     produces an error escapesRoot(err) reports true for
//  2. intermediateNotDir recognises a real os.Root ENOTDIR refusal — checks:
//     a real intermediate component replaced by a regular file, resolved
//     through a real os.Root, produces an error intermediateNotDir(err)
//     reports true for
package media

import (
	"os"
	"path/filepath"
	"testing"
)

// TestEscapesRootAgainstRealRoot is scenario 1. See the file header.
func TestEscapesRootAgainstRealRoot(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "Aussenlager")); err != nil {
		t.Fatalf("linking outside the root: %v", err)
	}

	r, err := os.OpenRoot(root)
	if err != nil {
		t.Fatalf("opening the root: %v", err)
	}
	defer r.Close()

	_, statErr := r.Lstat("Aussenlager/Folge.mp4")
	if statErr == nil {
		t.Fatal("Lstat() = nil, want os.Root to refuse an intermediate component that leaves it — " +
			"if it no longer does, escapesRoot has nothing left to recognise")
	}
	if !escapesRoot(statErr) {
		t.Errorf("escapesRoot(%v) = false, want true — either os.Root's escape-refusal wording "+
			"changed, or escapesRoot stopped matching it (issue #327)", statErr)
	}
}

// TestIntermediateNotDirAgainstRealRoot is scenario 2. See the file header.
func TestIntermediateNotDirAgainstRealRoot(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Mauer"), nil, 0o644); err != nil {
		t.Fatalf("creating the file standing where a directory is expected: %v", err)
	}

	r, err := os.OpenRoot(root)
	if err != nil {
		t.Fatalf("opening the root: %v", err)
	}
	defer r.Close()

	_, statErr := r.Lstat("Mauer/Folge.mp4")
	if statErr == nil {
		t.Fatal("Lstat() = nil, want os.Root to refuse resolving through a non-directory — " +
			"if it no longer does, intermediateNotDir has nothing left to recognise")
	}
	if !intermediateNotDir(statErr) {
		t.Errorf("intermediateNotDir(%v) = false, want true — os.Root's ENOTDIR shape for a "+
			"substituted intermediate component changed (issue #327)", statErr)
	}
}
