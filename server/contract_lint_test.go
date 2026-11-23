// Tests for the repository-level wiring of the OpenAPI contract lint (issue
// #32): @redocly/cli is pinned at the npm workspace root, the Makefile has a
// `lint-contract` target that runs `redocly lint` on contracts/openapi.yaml,
// and `make test` depends on that target so CI cannot go green on a contract
// Redocly rejects.
//
// Placement note, same as makefile_cgo_test.go's and web_lint_test.go's: this
// sits at the server module's root rather than in an internal package because
// its subject is not server behaviour, it is a set of repository-level build
// files, and the server module is the only Go module `make test` runs. It
// reaches outside the module through readLintFile (declared in
// go_lint_test.go, built on makefile_cgo_test.go's makefileRoot), parses rules
// with makefileRecipe (declared in audit_test.go) and reads package.json with
// readPackageJSON (declared in web_lint_test.go), and skips loudly if the
// module was extracted without the surrounding repository.
//
// What Redocly itself reports about the contract is not pinned here; running
// the target is the check. This file only pins that the target exists, lints
// the contract with a ruleset it names explicitly, stays offline, and is
// reachable from `make test`.
//
// Scenarios:
//  1. the Makefile's `test:` rule — checks: `lint-contract` is among its
//     prerequisites
//  2. the Makefile's `lint-contract:` rule — checks: the rule exists, and its
//     recipe text contains `redocly lint`, `contracts/openapi.yaml`,
//     `--extends=recommended` (the ruleset spelled out, so a change of the
//     CLI's default cannot silently change the gate), `REDOCLY_TELEMETRY=off`
//     and `REDOCLY_SUPPRESS_UPDATE_NOTICE=true` (the gate sends nothing and
//     needs no network)
//  3. the root package.json — checks: devDependencies `@redocly/cli` is
//     present and pinned to an exact x.y.z version
package server_test

import (
	"slices"
	"strings"
	"testing"
)

// TestContractLintRunsUnderMakeTest pins that `make test` depends on
// `lint-contract`. See scenario 1 in the file header.
func TestContractLintRunsUnderMakeTest(t *testing.T) {
	t.Parallel()

	// INVARIANT: only the `test:` line itself is read; prerequisites wrapped onto
	// a backslash-continued line would be missed and fail this test falsely.
	for _, line := range strings.Split(readLintFile(t, "Makefile"), "\n") {
		prereqs, ok := strings.CutPrefix(line, "test:")
		if !ok {
			continue
		}
		// Attributes checked: the `test:` prerequisite list contains lint-contract
		if fields := strings.Fields(prereqs); !slices.Contains(fields, "lint-contract") {
			t.Errorf("Makefile `test:` prerequisites = %v, want them to include lint-contract — "+
				"without it `make test` (and so CI) passes on a contract Redocly rejects", fields)
		}
		return
	}
	t.Fatal("Makefile has no line starting with `test:`")
}

// TestContractLintTargetLintsContract pins that the Makefile's
// `lint-contract` rule runs `redocly lint` against contracts/openapi.yaml with
// an explicit ruleset and with telemetry and the update check turned off. See
// scenario 2 in the file header.
func TestContractLintTargetLintsContract(t *testing.T) {
	t.Parallel()

	recipe, ok := makefileRecipe(readLintFile(t, "Makefile"), "lint-contract")
	if !ok {
		t.Fatal("Makefile has no `lint-contract:` rule — `make test` has no contract lint to depend on")
	}
	joined := strings.Join(recipe, "\n")

	tests := []struct {
		// name is the subtest name.
		name string
		// want is the fragment the recipe text must contain.
		want string
		// why explains a missing fragment in the failure message.
		why string
	}{
		{
			name: "runs redocly lint",
			want: "redocly lint",
			why:  "the target exists to run Redocly's linter",
		},
		{
			name: "names the contract",
			want: "contracts/openapi.yaml",
			why:  "the contract is the file the gate lints",
		},
		{
			name: "names the recommended ruleset",
			want: "--extends=recommended",
			why:  "without it the ruleset is whatever the CLI defaults to, which a release can change silently",
		},
		{
			name: "turns telemetry off",
			want: "REDOCLY_TELEMETRY=off",
			why:  "the gate must send nothing anywhere",
		},
		{
			name: "suppresses the update notice",
			want: "REDOCLY_SUPPRESS_UPDATE_NOTICE=true",
			why:  "the gate must not reach the registry to check for a newer release, so it works offline",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Attributes checked: the lint-contract recipe text contains tc.want
			if !strings.Contains(joined, tc.want) {
				t.Errorf("Makefile `lint-contract` recipe = %q, want it to contain %q — %s", joined, tc.want, tc.why)
			}
		})
	}
}

// TestContractLintToolPinned pins that @redocly/cli is exact-versioned at the
// workspace root, so every machine and CI lint the contract with the same
// release. See scenario 3 in the file header.
func TestContractLintToolPinned(t *testing.T) {
	t.Parallel()

	// Attributes checked: devDependencies["@redocly/cli"] present and a plain
	// x.y.z version — not a range (^, ~, >=, x), a tag (latest) or a wildcard
	version := readPackageJSON(t, "package.json").DevDependencies["@redocly/cli"]
	if version == "" {
		t.Fatal("root package.json devDependencies has no @redocly/cli")
	}
	if !exactVersion.MatchString(version) {
		t.Errorf("root package.json devDependencies @redocly/cli = %q, want an exact version", version)
	}
}
