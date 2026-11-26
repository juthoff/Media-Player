// Tests for the repository-document helpers the server module's root tests
// share (issue #895): testPrereqs, which reads the prerequisites of the
// Makefile's `test:` rule, and makefileRecipe, which reads a rule's recipe.
// Both are pure functions of the Makefile's text, so every scenario feeds them
// an inline Makefile rather than the repository's own.
//
// Scenarios for testPrereqs:
//  1. a plain `test: a b c` among other rules — checks: prereqs is [a b c],
//     ok is true
//  2. no `test:` line at all — checks: prereqs is nil (len 0), ok is false
//  3. only `test-race:` and `test-server:` rules — checks: ok is false, since
//     neither line starts with exactly `test:`
//  4. two `test:` lines — checks: prereqs are the first line's fields, ok is
//     true
//  5. `test:` with nothing after it — checks: ok is true, len(prereqs) is 0
//  6. a tab-indented `test: x` recipe line — checks: ok is false, since the
//     line does not start with `test:`
//  7. a backslash continuation after `test:` — checks: prereqs hold only the
//     first line's fields, the continuation line is not followed
//
// Scenarios for makefileRecipe:
//  1. a recipe ended by a blank line — checks: recipe is the tab lines before
//     the blank, ok is true
//  2. a recipe ended by the next rule line — checks: recipe stops at the
//     first non-tab line, ok is true
//  3. a missing target — checks: recipe is nil (len 0), ok is false
//  4. a target with no recipe lines — checks: ok is true, len(recipe) is 0
//  5. target `lint` against a Makefile holding only `lint-go:` — checks: ok
//     is false
//  6. target `test` against `test-race:` then `test: foo` — checks: the
//     `test:` rule's recipe is returned, not `test-race:`'s
//  7. a recipe line's indentation — checks: each recipe line keeps its
//     leading tab
//
// Out of scope: reading the repository's real Makefile (the tests that use
// these helpers do that, e.g. go_lint_test.go and audit_test.go).
package server_test

import (
	"slices"
	"testing"
)

// TestTestPrereqs pins how testPrereqs reads the `test:` rule's
// prerequisites. See the testPrereqs scenarios in the file header.
func TestTestPrereqs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// makefile is the Makefile text handed to testPrereqs.
		makefile string
		// want is the expected prereqs; only its elements and length are
		// compared, so nil and empty are not distinguished.
		want []string
		// wantOK is the expected ok result.
		wantOK bool
	}{
		{
			name:     "plain test rule among other rules",
			makefile: "build: gen\n\tgo build\n\ntest: a b c\n\tgo test\n\nlint: x\n",
			want:     []string{"a", "b", "c"},
			wantOK:   true,
		},
		{
			name:     "no test rule",
			makefile: "build: gen\n\tgo build\n",
			want:     nil,
			wantOK:   false,
		},
		{
			name:     "only test-race and test-server rules",
			makefile: "test-race: a\n\tgo test -race\n\ntest-server: b\n\tgo test\n",
			want:     nil,
			wantOK:   false,
		},
		{
			name:     "first of two test rules wins",
			makefile: "test: first one\n\ntest: second\n",
			want:     []string{"first", "one"},
			wantOK:   true,
		},
		{
			name:     "test rule with no prerequisites",
			makefile: "test:\n\tgo test\n",
			want:     nil,
			wantOK:   true,
		},
		{
			name:     "indented recipe line does not count",
			makefile: "all: build\n\ttest: x\n",
			want:     nil,
			wantOK:   false,
		},
		{
			name:     "backslash continuation is not followed",
			makefile: "test: a b \\\n\tc d\n",
			want:     []string{"a", "b", "\\"},
			wantOK:   true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, ok := testPrereqs(tc.makefile)
			// Attributes checked: ok, the prereqs' elements and length
			if ok != tc.wantOK {
				t.Errorf("testPrereqs ok = %v, want %v", ok, tc.wantOK)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("testPrereqs prereqs = %q (len %d), want %q (len %d)", got, len(got), tc.want, len(tc.want))
			}
		})
	}
}

// TestMakefileRecipe characterizes makefileRecipe's rule matching and recipe
// boundaries. See the makefileRecipe scenarios in the file header.
func TestMakefileRecipe(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// makefile is the Makefile text handed to makefileRecipe.
		makefile string
		// target is the rule name looked up.
		target string
		// want is the expected recipe; only its elements and length are
		// compared, so nil and empty are not distinguished.
		want []string
		// wantOK is the expected ok result.
		wantOK bool
	}{
		{
			name:     "recipe ends at the first blank line",
			makefile: "audit:\n\tone\n\ttwo\n\n\tafter blank\n",
			target:   "audit",
			want:     []string{"\tone", "\ttwo"},
			wantOK:   true,
		},
		{
			name:     "recipe ends at the first non-tab line",
			makefile: "audit:\n\tone\nnext: x\n\tother\n",
			target:   "audit",
			want:     []string{"\tone"},
			wantOK:   true,
		},
		{
			name:     "missing target",
			makefile: "build:\n\tgo build\n",
			target:   "audit",
			want:     nil,
			wantOK:   false,
		},
		{
			name:     "target with no recipe lines",
			makefile: "audit: a b\n\nbuild:\n\tgo build\n",
			target:   "audit",
			want:     nil,
			wantOK:   true,
		},
		{
			name:     "lint does not match lint-go",
			makefile: "lint-go:\n\tgolangci-lint run\n",
			target:   "lint",
			want:     nil,
			wantOK:   false,
		},
		{
			name:     "test matches test: and not test-race:",
			makefile: "test-race:\n\trace recipe\n\ntest: foo\n\ttest recipe\n",
			target:   "test",
			want:     []string{"\ttest recipe"},
			wantOK:   true,
		},
		{
			name:     "recipe lines keep their leading tab",
			makefile: "x:\n\t$(GO) vet ./...\n",
			target:   "x",
			want:     []string{"\t$(GO) vet ./..."},
			wantOK:   true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, ok := makefileRecipe(tc.makefile, tc.target)
			// Attributes checked: ok, the recipe's lines (leading tab kept) and length
			if ok != tc.wantOK {
				t.Errorf("makefileRecipe(%q) ok = %v, want %v", tc.target, ok, tc.wantOK)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("makefileRecipe(%q) recipe = %q (len %d), want %q (len %d)", tc.target, got, len(got), tc.want, len(tc.want))
			}
		})
	}
}
