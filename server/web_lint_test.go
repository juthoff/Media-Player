// Tests for the repository-level wiring of the web lint and format tooling
// (issue #642): ESLint and Prettier are pinned at the npm workspace root, each
// TypeScript workspace exposes a `lint` script, and `make test` runs the
// Makefile's `lint-web` target so CI cannot go green on unlinted code.
//
// Placement note, same as makefile_cgo_test.go's: this sits at the server
// module's root rather than in an internal package because its subject is not
// server behaviour, it is a set of repository-level build files, and the
// server module is the only Go module `make test` runs. It reaches outside the
// module through repo_files_test.go's makeTestPrereqs and readPackageJSON,
// and skips loudly if the module was extracted without the surrounding
// repository.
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
	"slices"
	"strings"
	"testing"
)

// TestWebLintRunsUnderMakeTest pins that `make test` depends on `lint-web`.
// See scenario 1 in the file header.
func TestWebLintRunsUnderMakeTest(t *testing.T) {
	t.Parallel()

	if fields := makeTestPrereqs(t); !slices.Contains(fields, "lint-web") {
		t.Errorf("Makefile `test:` prerequisites = %v, want them to include lint-web — "+
			"without it `make test` (and so CI) passes on code ESLint and Prettier reject", fields)
	}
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
