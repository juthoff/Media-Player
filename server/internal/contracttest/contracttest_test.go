// Tests for internal/contracttest, the test-support package through which the
// contract tests of internal/api, internal/scanner and the module root find and
// parse contracts/openapi.yaml (#1485).
//
// Scenarios:
//
//	A. the contract is read through a path inside the server module (#33) —
//	   checks, through CheckPath run from this package's directory: that Path
//	   does not climb out of the module root with `..`, and that it names the
//	   same file as the repository's contracts/openapi.yaml
//	B. Path skips the calling test in a directory with no link above it, and
//	   below a link that dangles — checks t.Skipped() of a subtest that called
//	   it
//	C. Load returns the contract's root mapping — checks the node's kind, and
//	   that Field finds a `paths` mapping under it
//	D. LoadFile returns the root mapping of a document it is pointed at —
//	   checks the node's kind and the scalar under one of its keys
//	E. LoadFile fails the test on a file it cannot use — for a missing file,
//	   text that is not YAML, an empty file and a document whose root is a
//	   sequence, checks that Fatalf was called, that LoadFile did not return
//	   normally, and that the message names the path and the step that failed
//	F. Field reads one key of a mapping — checks the value returned for a key
//	   the mapping holds, and nil for a key it does not hold, for a node that
//	   is not a mapping and for a nil node
//
// Out of scope:
//   - CheckPath reporting a path outside the module or a copy of the contract:
//     either needs a module laid out wrongly on disk, and a subtest that fails
//     cannot be observed without failing this package's own run.
//   - What the contract says: server/contract_test.go and the two packages'
//     comparisons own that.
package contracttest_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/juthoff/Media-Player/server/internal/contracttest"
)

// TestPathIsInsideModule covers scenario A in the file header. go test's cache
// key ignores files opened outside the module root, so a contract read from
// outside it lets a stale cached pass survive an edit to the contract.
func TestPathIsInsideModule(t *testing.T) {
	t.Parallel()

	contracttest.CheckPath(t, "every test that loads the contract")
}

// skippedBy runs call inside a fresh subtest named name and reports whether
// that subtest ended skipped. The subtest records t.Skipped() in a deferred
// call, so the record is taken even when call ends it through t.Skip's
// runtime.Goexit.
func skippedBy(t *testing.T, name string, call func(*testing.T)) bool {
	t.Helper()

	skipped := false
	t.Run(name, func(t *testing.T) {
		defer func() { skipped = t.Skipped() }()
		call(t)
	})
	return skipped
}

// TestPathSkipsWithoutTheLink covers scenario B in the file header. It is not
// parallel: t.Chdir moves the whole process, and Path reads the working
// directory. The temporary directory is taken to lie outside any checkout of
// this repository, so nothing above it holds a testdata/openapi.yaml.
func TestPathSkipsWithoutTheLink(t *testing.T) {
	// cases lists the directories Path is started in.
	cases := []struct {
		// name is the subtest name.
		name string
		// stage prepares dir, the directory Path starts in.
		stage func(t *testing.T, dir string)
	}{
		{
			name:  "no link above the working directory",
			stage: func(*testing.T, string) {},
		},
		{
			name: "a link whose target does not exist",
			stage: func(t *testing.T, dir string) {
				t.Helper()
				if err := os.Mkdir(filepath.Join(dir, "testdata"), 0o755); err != nil {
					t.Fatalf("creating testdata: %v", err)
				}
				link := filepath.Join(dir, "testdata", "openapi.yaml")
				if err := os.Symlink(filepath.Join(dir, "contracts", "openapi.yaml"), link); err != nil {
					t.Fatalf("creating the dangling link %s: %v", link, err)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.stage(t, dir)
			t.Chdir(dir)

			skipped := skippedBy(t, "Path", func(t *testing.T) { contracttest.Path(t) })

			if !skipped {
				t.Errorf("Path did not skip the calling test in %s, which has no usable "+
					"testdata/openapi.yaml above it", dir)
			}
		})
	}
}

// TestLoadReturnsTheContractRoot covers scenario C in the file header.
func TestLoadReturnsTheContractRoot(t *testing.T) {
	t.Parallel()

	root := contracttest.Load(t)

	if root == nil || root.Kind != yaml.MappingNode {
		t.Fatalf("Load returned %+v, want the contract's root mapping", root)
	}
	paths := contracttest.Field(root, "paths")
	if paths == nil || paths.Kind != yaml.MappingNode {
		t.Errorf("Field(root, %q) = %+v, want the contract's paths mapping", "paths", paths)
	}
}

// writeDocument writes body to a file named doc.yaml in a fresh temporary
// directory and returns its path.
func writeDocument(t *testing.T, body string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "doc.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
	return path
}

// TestLoadFileReturnsTheRootMapping covers scenario D in the file header.
func TestLoadFileReturnsTheRootMapping(t *testing.T) {
	t.Parallel()

	// cases lists the documents LoadFile is pointed at.
	cases := []struct {
		// name is the subtest name.
		name string
		// body is the document's text.
		body string
		// key is a key of the document's root mapping.
		key string
		// want is the scalar stored under key.
		want string
	}{
		{
			name: "one key",
			body: "openapi: 3.0.3\n",
			key:  "openapi",
			want: "3.0.3",
		},
		{
			name: "a key after a nested mapping",
			body: "info:\n  title: x\nopenapi: 3.0.3\n",
			key:  "openapi",
			want: "3.0.3",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := contracttest.LoadFile(t, writeDocument(t, tc.body))

			if root == nil || root.Kind != yaml.MappingNode {
				t.Fatalf("LoadFile returned %+v, want the document's root mapping", root)
			}
			got := contracttest.Field(root, tc.key)
			if got == nil || got.Value != tc.want {
				t.Errorf("Field(root, %q) = %+v, want the scalar %q", tc.key, got, tc.want)
			}
		})
	}
}

// recordingTB is a testing.TB whose Fatalf records its message and stops the
// calling goroutine instead of failing the real test, so a test can assert on
// LoadFile's failure path.
type recordingTB struct {
	testing.TB
	// fatal is the formatted message of the last Fatalf call, empty if none.
	fatal string
	// fataled reports whether Fatalf was called.
	fataled bool
}

// Helper does nothing; the recording TB has no output to attribute.
func (r *recordingTB) Helper() {}

// Fatalf records the formatted message and ends the calling goroutine, as
// testing.T's Fatalf does.
func (r *recordingTB) Fatalf(format string, args ...any) {
	r.fataled = true
	r.fatal = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// TestLoadFileFailsTheTest covers scenario E in the file header.
func TestLoadFileFailsTheTest(t *testing.T) {
	t.Parallel()

	// cases lists files LoadFile cannot return a root mapping for.
	cases := []struct {
		// name is the subtest name.
		name string
		// path builds the file under test and returns its path.
		path func(t *testing.T) string
		// wantStep is the text that names the failed step in the message.
		wantStep string
	}{
		{
			name:     "missing file",
			path:     func(t *testing.T) string { return filepath.Join(t.TempDir(), "missing.yaml") },
			wantStep: "read ",
		},
		{
			name:     "not YAML",
			path:     func(t *testing.T) string { return writeDocument(t, "paths: [unclosed\n") },
			wantStep: "parse ",
		},
		{
			name:     "empty file",
			path:     func(t *testing.T) string { return writeDocument(t, "") },
			wantStep: "expected a single YAML document, got 0",
		},
		{
			name:     "root is a sequence",
			path:     func(t *testing.T) string { return writeDocument(t, "- one\n- two\n") },
			wantStep: "expected the document root to be a mapping",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := tc.path(t)
			rec := &recordingTB{TB: t}
			returned := false

			done := make(chan struct{})
			go func() {
				defer close(done)
				contracttest.LoadFile(rec, path)
				returned = true
			}()
			<-done

			if !rec.fataled {
				t.Fatalf("LoadFile(%q) did not call Fatalf", path)
			}
			if returned {
				t.Errorf("LoadFile returned normally after Fatalf")
			}
			if !strings.Contains(rec.fatal, path) {
				t.Errorf("Fatalf message %q does not name %q", rec.fatal, path)
			}
			if !strings.Contains(rec.fatal, tc.wantStep) {
				t.Errorf("Fatalf message %q does not name the step %q", rec.fatal, tc.wantStep)
			}
		})
	}
}

// TestField covers scenario F in the file header.
func TestField(t *testing.T) {
	t.Parallel()

	doc := writeDocument(t, "security:\n  - bearerAuth: []\npaths: {}\n")
	mapping := contracttest.LoadFile(t, doc)
	sequence := contracttest.Field(mapping, "security")

	// cases lists the nodes and keys Field is asked for.
	cases := []struct {
		// name is the subtest name.
		name string
		// node is the node Field reads.
		node *yaml.Node
		// key is the key asked for.
		key string
		// wantKind is the kind of the node Field must return, zero for nil.
		wantKind yaml.Kind
	}{
		{name: "the mapping's first key", node: mapping, key: "security", wantKind: yaml.SequenceNode},
		{name: "the mapping's last key", node: mapping, key: "paths", wantKind: yaml.MappingNode},
		{name: "a key the mapping does not hold", node: mapping, key: "components"},
		{name: "a node that is not a mapping", node: sequence, key: "bearerAuth"},
		{name: "a nil node", node: nil, key: "paths"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := contracttest.Field(tc.node, tc.key)

			if tc.wantKind == 0 {
				if got != nil {
					t.Errorf("Field(%q) = %+v, want nil", tc.key, got)
				}
				return
			}
			if got == nil || got.Kind != tc.wantKind {
				t.Errorf("Field(%q) = %+v, want a node of kind %v", tc.key, got, tc.wantKind)
			}
		})
	}
}
