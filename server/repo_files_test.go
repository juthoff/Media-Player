// Shared helpers for the repository-document tests at the server module's root
// (issue #895): the one reader of repo-relative files, the Makefile rule
// readers, and the package.json reader. Each lint, audit, deploy and generated
// tree test used to carry its own copy of these.
//
// Placement note, same as makefile_cgo_test.go's: the files these helpers read
// are repository-level build files, not server behaviour, and the server
// module is the only Go module `make test` runs. Every read goes through
// makefileRoot (declared in makefile_cgo_test.go), so a test skips loudly
// instead of failing when the module was extracted without the surrounding
// repository, and fails when the repository is there but the file is not.
//
// The pure helpers, testPrereqs and makefileRecipe, are pinned by
// repo_helpers_test.go.
package server_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// generateHint is the failure hint for a generated file that cannot be read:
// both generated trees are committed, so a missing one was deleted or never
// regenerated.
const generateHint = "run `make generate` and commit the result"

// readRepoFile reads rel, a slash-separated path relative to the repository
// root. A file that cannot be read fails the calling test fatally with
// `read <rel>: <err>`, followed by ` — <hint>` when hint is non-empty, so the
// message can say what is meant to put the file there. The test is skipped
// instead when the module has no surrounding repository (see makefileRoot).
func readRepoFile(t *testing.T, rel, hint string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(makefileRoot(t), filepath.FromSlash(rel)))
	if err != nil {
		if hint != "" {
			t.Fatalf("read %s: %v — %s", rel, err, hint)
		}
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

// makefileRecipe returns the recipe of the Makefile rule for target: the run
// of tab-indented lines after the line starting with `target:`, ending at the
// first blank or non-tab line. ok is false when no such rule line exists.
func makefileRecipe(makefile, target string) (recipe []string, ok bool) {
	lines := strings.Split(makefile, "\n")
	start := slices.IndexFunc(lines, func(line string) bool {
		return strings.HasPrefix(line, target+":")
	})
	if start < 0 {
		return nil, false
	}
	for _, line := range lines[start+1:] {
		if !strings.HasPrefix(line, "\t") {
			break
		}
		recipe = append(recipe, line)
	}
	return recipe, true
}

// testPrereqs returns the whitespace-separated prerequisites on makefile's
// first line starting with `test:`. ok is false when no line starts with it.
//
// INVARIANT: only the `test:` line itself is read; prerequisites wrapped onto a
// backslash-continued line are missed, so a test relying on them fails falsely
// rather than passing falsely.
func testPrereqs(makefile string) (prereqs []string, ok bool) {
	for line := range strings.SplitSeq(makefile, "\n") {
		if rest, found := strings.CutPrefix(line, "test:"); found {
			return strings.Fields(rest), true
		}
	}
	return nil, false
}

// makeTestPrereqs returns the prerequisites of the repository Makefile's
// `test:` rule (see testPrereqs), failing the calling test fatally when the
// Makefile has no such rule.
func makeTestPrereqs(t *testing.T) []string {
	t.Helper()

	prereqs, ok := testPrereqs(readRepoFile(t, "Makefile", ""))
	if !ok {
		t.Fatal("Makefile has no line starting with `test:`")
	}
	return prereqs
}

// packageJSON is the subset of an npm package.json these tests read. Every
// other key is ignored on decode, and a section the file omits stays a nil
// map, so a lookup in it yields "" — the tests read "" as "absent".
type packageJSON struct {
	// Scripts maps an npm script name to its command line.
	Scripts map[string]string `json:"scripts"`
	// DevDependencies maps a package name to its version specifier.
	DevDependencies map[string]string `json:"devDependencies"`
}

// exactVersion matches an npm version specifier that names one release:
// major.minor.patch with an optional prerelease suffix, and nothing npm would
// resolve as a range.
var exactVersion = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)

// readPackageJSON decodes the package.json at rel, a slash-separated path
// relative to the repository root, through readRepoFile. A missing or
// malformed file fails the calling test fatally.
func readPackageJSON(t *testing.T, rel string) packageJSON {
	t.Helper()

	var pkg packageJSON
	if err := json.Unmarshal([]byte(readRepoFile(t, rel, "")), &pkg); err != nil {
		t.Fatalf("decode %s: %v", rel, err)
	}
	return pkg
}
