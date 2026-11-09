// Tests for the repository-level wiring of the web lint and format tooling
// (issue #642): ESLint and Prettier are pinned at the npm workspace root, each
// TypeScript workspace exposes a `lint` script, and `make test` runs the
// Makefile's `lint-web` target so CI cannot go green on unlinted code.
//
// Placement note, same as makefile_cgo_test.go's: this sits at the server
// module's root rather than in an internal package because its subject is not
// server behaviour, it is a set of repository-level build files, and the
// server module is the only Go module `make test` runs. It reaches outside the
// module through makefileRoot (declared in makefile_cgo_test.go) and skips
// loudly if the module was extracted without the surrounding repository.
//
// What the configs themselves do — the rule set, the ignores, the resolved
// Prettier config — is pinned by web/src/lint.test.ts through the ESLint and
// Prettier APIs; this file only pins that the configs are reachable from
// `make test` and `npm run lint`.
//
// Scenarios:
//  1. the Makefile's `test:` rule — checks: `lint-web` is among its
//     prerequisites
//  2. each TypeScript workspace's package.json — checks: `scripts.lint` is
//     present and non-empty, for web and packages/api-client
//  3. the root package.json — checks: devDependencies `eslint` and
//     `prettier` are present and pinned to an exact x.y.z version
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
// relative to the repository root. A missing or malformed file fails the
// calling test fatally, and the test is skipped instead when the module has
// been checked out without the surrounding repository (see makefileRoot).
func readPackageJSON(t *testing.T, rel string) packageJSON {
	t.Helper()

	path := filepath.Join(makefileRoot(t), filepath.FromSlash(rel))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	var pkg packageJSON
	if err := json.Unmarshal(data, &pkg); err != nil {
		t.Fatalf("decode %s: %v", rel, err)
	}
	return pkg
}

// TestWebLintRunsUnderMakeTest pins that `make test` depends on `lint-web`.
// See scenario 1 in the file header.
func TestWebLintRunsUnderMakeTest(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(filepath.Join(makefileRoot(t), "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	// INVARIANT: only the `test:` line itself is read; prerequisites wrapped onto
	// a backslash-continued line would be missed and fail this test falsely.
	for _, line := range strings.Split(string(data), "\n") {
		prereqs, ok := strings.CutPrefix(line, "test:")
		if !ok {
			continue
		}
		if fields := strings.Fields(prereqs); !slices.Contains(fields, "lint-web") {
			t.Errorf("Makefile `test:` prerequisites = %v, want them to include lint-web — "+
				"without it `make test` (and so CI) passes on code ESLint and Prettier reject", fields)
		}
		return
	}
	t.Fatal("Makefile has no line starting with `test:`")
}

// TestWebLintWorkspaceScripts pins that each TypeScript workspace exposes a
// `lint` script for the root `npm run lint --workspaces` to fan out to. See
// scenario 2 in the file header.
func TestWebLintWorkspaceScripts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		path string
	}{
		{name: "web", path: "web/package.json"},
		{name: "api-client", path: "packages/api-client/package.json"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Attributes checked: scripts.lint is present and non-empty
			if got := strings.TrimSpace(readPackageJSON(t, tc.path).Scripts["lint"]); got == "" {
				t.Errorf("%s scripts.lint is missing or empty — `npm run lint --workspaces "+
					"--if-present` silently skips this workspace", tc.path)
			}
		})
	}
}

// TestWebLintToolsPinned pins that ESLint and Prettier are exact-versioned at
// the workspace root, so every machine lints and formats with the same
// release. See scenario 3 in the file header.
func TestWebLintToolsPinned(t *testing.T) {
	t.Parallel()

	deps := readPackageJSON(t, "package.json").DevDependencies
	for _, name := range []string{"eslint", "prettier"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Attributes checked: devDependencies[name] present and a plain x.y.z
			// version — not a range (^, ~, >=, x), a tag (latest) or a wildcard
			version := deps[name]
			if version == "" {
				t.Fatalf("root package.json devDependencies has no %s", name)
			}
			if !exactVersion.MatchString(version) {
				t.Errorf("root package.json devDependencies %s = %q, want an exact version", name, version)
			}
		})
	}
}
