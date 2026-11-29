// scrubbedEnv and its tests (issue #1074). It is the helper the server module's
// root tests share to build a child process's environment: a copy of environ with
// every variable named in unset or set dropped, followed by set in order. A
// variable's name is the text before its first `=`, or the whole entry when it
// has none, and names match exactly.
//
// Scenarios for scrubbedEnv:
//  1. unset names two variables — checks: the result holds the remaining
//     entries in their original order, and nothing else
//  2. two set entries, one of them inherited twice — checks: each set name
//     appears exactly once, at the end, in set order, and the inherited values
//     are gone
//  3. unsetting HOST beside HOSTNAME and XHOST — checks: only HOST is dropped,
//     since names match exactly rather than by prefix or suffix
//  4. an entry A=b=c while unsetting b — checks: A=b=c is kept intact, since the
//     name ends at the first `=`
//  5. entries with no `=` — checks: one named in unset is dropped, one not named
//     is kept as it is
//  6. unset and set over an environ with spare capacity — checks: environ's
//     elements, and the backing array beyond its length, equal a clone taken
//     before the call
//  7. nil unset and no set — checks: the result equals environ, and writing to
//     the result leaves environ unchanged
//
// Every table scenario also checks that environ equals its pre-call clone.
//
// Out of scope: the tests that hand the result to exec.Cmd.Env, which exercise
// scrubbedEnv through a real child process.
package server_test

import (
	"slices"
	"strings"
	"testing"
)

// scrubbedEnv returns a copy of environ without any variable named in unset or
// set, followed by set in order, so each set variable appears exactly once and
// no inherited value of it survives. A name is the text before an entry's
// first `=`, matched exactly. environ, its backing array included, is never
// modified. Callers pass os.Environ() to give a child process the test's
// environment minus whatever could leak in from the shell running the tests:
//
//	cmd.Env = scrubbedEnv(os.Environ(), []string{"GIT_DIR"}, "PATH="+bin)
func scrubbedEnv(environ, unset []string, set ...string) []string {
	drop := slices.Clone(unset)
	for _, kv := range set {
		name, _, _ := strings.Cut(kv, "=")
		drop = append(drop, name)
	}

	env := make([]string, 0, len(environ)+len(set))
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(drop, name) {
			env = append(env, kv)
		}
	}
	return append(env, set...)
}

// TestScrubbedEnv pins how scrubbedEnv drops and appends variables. See the
// scenarios in the file header.
func TestScrubbedEnv(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// environ is the inherited environment handed to scrubbedEnv.
		environ []string
		// unset names the variables to drop.
		unset []string
		// set holds the NAME=value entries to append.
		set []string
		// want is the expected result.
		want []string
	}{
		{
			name:    "unset removes the named variables and keeps the rest in order",
			environ: []string{"A=1", "HOST=h", "B=2", "PORT=80", "C=3"},
			unset:   []string{"HOST", "PORT"},
			want:    []string{"A=1", "B=2", "C=3"},
		},
		{
			name:    "set replaces inherited variables and appends each once in set order",
			environ: []string{"PATH=/old", "A=1", "HOME=/h", "PATH=/older", "B=2"},
			unset:   []string{"A"},
			set:     []string{"PATH=/new", "HOME=/x"},
			want:    []string{"B=2", "PATH=/new", "HOME=/x"},
		},
		{
			name:    "unsetting HOST keeps HOSTNAME and XHOST",
			environ: []string{"HOSTNAME=n", "HOST=h", "XHOST=x"},
			unset:   []string{"HOST"},
			want:    []string{"HOSTNAME=n", "XHOST=x"},
		},
		{
			name:    "a value containing = is not split on a later =",
			environ: []string{"A=b=c", "b=1"},
			unset:   []string{"b"},
			want:    []string{"A=b=c"},
		},
		{
			name:    "an entry without = is dropped when named and kept otherwise",
			environ: []string{"FLAG", "KEEP", "X=1"},
			unset:   []string{"FLAG"},
			want:    []string{"KEEP", "X=1"},
		},
		{
			name:    "nil unset and no set returns environ as it is",
			environ: []string{"A=1", "B=2"},
			want:    []string{"A=1", "B=2"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			before := slices.Clone(tc.environ)
			got := scrubbedEnv(tc.environ, tc.unset, tc.set...)
			// Attributes checked: the result's entries, order and length; environ's entries
			if !slices.Equal(got, tc.want) {
				t.Errorf("scrubbedEnv(%q, %q, %q) = %q (len %d), want %q (len %d)", before, tc.unset, tc.set, got, len(got), tc.want, len(tc.want))
			}
			if !slices.Equal(tc.environ, before) {
				t.Errorf("scrubbedEnv modified environ: now %q, was %q", tc.environ, before)
			}
		})
	}

	t.Run("environ and its spare capacity are left unchanged", func(t *testing.T) {
		t.Parallel()

		backing := []string{"HOST=h", "A=1", "PATH=/old", "SPARE1", "SPARE2"}
		environ := backing[:3]
		before := slices.Clone(backing)
		got := scrubbedEnv(environ, []string{"HOST"}, "PATH=/new", "Z=9")
		// Attributes checked: the result's entries; environ's backing array, spare capacity included
		want := []string{"A=1", "PATH=/new", "Z=9"}
		if !slices.Equal(got, want) {
			t.Errorf("scrubbedEnv = %q, want %q", got, want)
		}
		if !slices.Equal(backing, before) {
			t.Errorf("scrubbedEnv wrote into environ's backing array: now %q, was %q", backing, before)
		}
	})

	t.Run("the result of a no-op scrub is a copy, not environ itself", func(t *testing.T) {
		t.Parallel()

		environ := []string{"A=1", "B=2"}
		got := scrubbedEnv(environ, nil)
		// Attributes checked: the result's entries; environ's entries after writing to the result
		if !slices.Equal(got, environ) {
			t.Fatalf("scrubbedEnv(%q, nil) = %q, want %q", environ, got, environ)
		}
		got[0] = "A=changed"
		if environ[0] != "A=1" {
			t.Errorf("writing to the result changed environ[0] to %q, want %q", environ[0], "A=1")
		}
	})
}
