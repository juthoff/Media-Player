//go:build unix

// Tests for Open refusing a library root that is not the directory configured at
// its path, and for the error contract its three callers map from.
//
// Package rootdir, not rootdir_test: enter is unexported, and it is the only way
// to stage the state a swap between the Lstat and os.OpenRoot leaves behind
// without racing one.
//
// Scenarios:
//  1. a real directory opens — checks: Open returns a root whose descriptor is
//     the directory an Lstat of the path describes, and a file inside it opens
//     through that root
//  2. a regular file is refused — checks: ErrNotDirectory, nil root, no path in
//     the error
//  3. a symbolic link to a directory is refused — checks: ErrNotDirectory, nil
//     root, no path in the error
//  4. a missing path is refused as the filesystem's failure — checks:
//     errors.Is fs.ErrNotExist, not an OpenError, neither sentinel, nil root, no
//     path in the error
//  5. a directory os.OpenRoot cannot open is refused as an open failure —
//     checks: *OpenError, errors.Is fs.ErrPermission, nil root, no path in the
//     error
//  6. a root opened on a different directory than the one checked is told apart
//     from it — checks: enter returns ErrReplaced and a nil root for an Lstat of
//     one directory against another, and a root when both are the same
package rootdir

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOpen is scenarios 1 to 4. See the file header.
func TestOpen(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	dir := filepath.Join(base, "Filme")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("staging a directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Film.mp4"), []byte("film"), 0o644); err != nil {
		t.Fatalf("staging a film: %v", err)
	}
	file := filepath.Join(base, "Film.mp4")
	if err := os.WriteFile(file, []byte("film"), 0o644); err != nil {
		t.Fatalf("staging a file: %v", err)
	}
	link := filepath.Join(base, "Verknüpfung")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatalf("staging a symbolic link: %v", err)
	}
	missing := filepath.Join(base, "Fehlt")

	tests := []struct {
		name    string
		path    string
		wantErr error
	}{
		{name: "a directory", path: dir},
		{name: "a regular file", path: file, wantErr: ErrNotDirectory},
		{name: "a symbolic link to a directory", path: link, wantErr: ErrNotDirectory},
		{name: "a missing path", path: missing, wantErr: fs.ErrNotExist},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root, err := Open(tt.path)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("Open() = %v, want a root", err)
				}
				defer root.Close()
				assertIsDirectory(t, root, tt.path)
				f, err := root.Open("Film.mp4")
				if err != nil {
					t.Fatalf("opening a file through the root: %v", err)
				}
				f.Close()
				return
			}
			assertRefused(t, root, err, tt.path)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Open() = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == fs.ErrNotExist {
				var openErr *OpenError
				if errors.As(err, &openErr) || errors.Is(err, ErrNotDirectory) || errors.Is(err, ErrReplaced) {
					t.Errorf("Open() = %v, want the Lstat's own failure", err)
				}
			}
		})
	}
}

// TestOpenUnopenableDirectory is scenario 5. See the file header. Not parallel:
// it changes a directory's mode, and the other tests stage their own.
func TestOpenUnopenableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens a directory whatever its mode")
	}
	dir := filepath.Join(t.TempDir(), "Gesperrt")
	if err := os.Mkdir(dir, 0o000); err != nil {
		t.Fatalf("staging a directory: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	root, err := Open(dir)
	assertRefused(t, root, err, dir)
	var openErr *OpenError
	if !errors.As(err, &openErr) {
		t.Errorf("Open() = %v, want an *OpenError", err)
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Open() = %v, want fs.ErrPermission", err)
	}
}

// TestEnter is scenario 6. See the file header.
func TestEnter(t *testing.T) {
	t.Parallel()

	checkedDir := t.TempDir()
	otherDir := t.TempDir()
	checked, err := os.Lstat(checkedDir)
	if err != nil {
		t.Fatalf("Lstat of the checked directory: %v", err)
	}

	tests := []struct {
		name    string
		opened  string
		wantErr error
	}{
		{name: "the directory that was checked", opened: checkedDir},
		{name: "a different directory swapped in after the check", opened: otherDir, wantErr: ErrReplaced},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root, err := enter(tt.opened, checked)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("enter() = %v, want a root", err)
				}
				root.Close()
				return
			}
			assertRefused(t, root, err, tt.opened)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("enter() = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

// assertIsDirectory fails the test unless root's descriptor is the directory an
// Lstat of path describes.
func assertIsDirectory(t *testing.T, root *os.Root, path string) {
	t.Helper()
	want, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("Lstat of the directory: %v", err)
	}
	got, err := root.Stat(".")
	if err != nil {
		t.Fatalf("Stat through the root: %v", err)
	}
	if !os.SameFile(want, got) {
		t.Error("the root is not the directory at its path")
	}
}

// assertRefused fails the test unless err is set, root is nil, and the error
// does not name path: every caller logs or returns these errors, and a library
// root's mount point is not something any of them may leak.
func assertRefused(t *testing.T, root *os.Root, err error, path string) {
	t.Helper()
	if root != nil {
		root.Close()
		t.Error("a refused root was returned, want nil")
	}
	if err == nil {
		t.Fatal("got no error, want a refusal")
	}
	if strings.Contains(err.Error(), path) {
		t.Errorf("the error %q names the path", err)
	}
}
