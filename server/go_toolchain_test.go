// Tests that the server module pins an exact Go toolchain and that the pin is
// recorded as a decision (issue #22). The `go` directive in server/go.mod only
// states the minimum language version; without a `toolchain` directive every
// machine builds with whatever Go it happens to have, so a release built on CI
// and one built on a laptop can differ. A single `toolchain goX.Y.Z` line makes
// GOTOOLCHAIN=auto fetch exactly that release, and ADR 0034 says why.
//
// Placement note, same as makefile_cgo_test.go's: this sits at the server
// module's root because its subjects are module- and repository-level files,
// and the server module is the only Go module `make test` runs. The ADR is
// reached through makefileRoot, which skips (loudly) if the module was
// extracted without the surrounding repository.
//
// go.mod is read with a small line parser rather than golang.org/x/mod/modfile
// so that x/mod, today only an indirect dependency, does not become a direct
// one for the sake of a test.
//
// Scenarios:
//  1. Parser — checks: goModDirectives returns the `go` directive's value and
//     every `toolchain` directive's value in file order, whether toolchain
//     follows or precedes go, with a trailing `//` comment stripped, with no
//     toolchain at all (empty slice), and with two toolchain lines (both
//     reported, so a duplicate is visible rather than silently collapsed)
//  2. go.mod pins a toolchain — checks: server/go.mod has exactly one
//     `toolchain` directive; its value matches goMAJOR.MINOR.PATCH with a
//     numeric patch (no rc or beta, no bare goMAJOR.MINOR); its MAJOR.MINOR
//     equals the `go` directive's MAJOR.MINOR
//  3. ADR 0034 records the pin — checks: docs/decisions/0034-pin-the-go-toolchain.md
//     exists at the repository root and its text contains the word
//     `toolchain`; the exact patch version is deliberately not required, so a
//     patch bump never needs an edit to an append-only ADR
package server_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// serverGoModPath is the module file under test, relative to the server
// module root the tests run in.
const serverGoModPath = "go.mod"

// goToolchainADRPath is the decision record that must explain the toolchain
// pin, relative to the repository root makefileRoot finds.
const goToolchainADRPath = "docs/decisions/0034-pin-the-go-toolchain.md"

// pinnedToolchainPattern matches a toolchain value naming one exact, released
// Go version: goMAJOR.MINOR.PATCH, all numeric, capturing MAJOR and MINOR.
var pinnedToolchainPattern = regexp.MustCompile(`^go(\d+)\.(\d+)\.(\d+)$`)

// goDirectivePattern matches a `go` directive value — MAJOR.MINOR with an
// optional .PATCH or pre-release suffix — capturing MAJOR and MINOR.
var goDirectivePattern = regexp.MustCompile(`^(\d+)\.(\d+)(?:\.\d+|rc\d+|beta\d+)?$`)

// goModDirectives parses go.mod text line by line and returns the value of
// its `go` directive (empty if there is none) and the values of every
// `toolchain` directive in file order. A `//` comment is stripped from each
// line, blank lines are skipped, and a line is a directive when its first
// field is exactly `go` or `toolchain`.
func goModDirectives(text string) (goVersion string, toolchains []string) {
	toolchains = []string{}
	for _, line := range strings.Split(text, "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "go":
			goVersion = fields[1]
		case "toolchain":
			toolchains = append(toolchains, fields[1])
		}
	}
	return goVersion, toolchains
}

// TestGoModDirectivesParsesGoAndToolchain pins scenario 1: the parser the
// go.mod test relies on finds the go and toolchain values in every layout
// the file can take.
func TestGoModDirectivesParsesGoAndToolchain(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// text is the go.mod content parsed.
		text string
		// wantGo is the expected `go` directive value.
		wantGo string
		// wantToolchains is the expected list of `toolchain` values, in order.
		wantToolchains []string
	}{
		{
			name:           "toolchain after go",
			text:           "module example.com/m\n\ngo 1.26\n\ntoolchain go1.26.3\n\nrequire x.y/z v1.0.0\n",
			wantGo:         "1.26",
			wantToolchains: []string{"go1.26.3"},
		},
		{
			name:           "toolchain before go",
			text:           "module example.com/m\n\ntoolchain go1.26.3\n\ngo 1.26.0\n",
			wantGo:         "1.26.0",
			wantToolchains: []string{"go1.26.3"},
		},
		{
			name:           "trailing comment stripped",
			text:           "module example.com/m\n\ngo 1.26 // language version\ntoolchain go1.26.3 // pinned, see ADR 0034\n",
			wantGo:         "1.26",
			wantToolchains: []string{"go1.26.3"},
		},
		{
			name:           "no toolchain",
			text:           "module example.com/m\n\n// toolchain go1.26.3\n\ngo 1.26\n",
			wantGo:         "1.26",
			wantToolchains: []string{},
		},
		{
			name:           "two toolchain lines both reported",
			text:           "module example.com/m\n\ngo 1.26\ntoolchain go1.26.3\ntoolchain go1.26.4\n",
			wantGo:         "1.26",
			wantToolchains: []string{"go1.26.3", "go1.26.4"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			gotGo, gotToolchains := goModDirectives(tt.text)
			if gotGo != tt.wantGo {
				t.Errorf("go directive = %q, want %q", gotGo, tt.wantGo)
			}
			if !slices.Equal(gotToolchains, tt.wantToolchains) {
				t.Errorf("toolchain directives = %q, want %q", gotToolchains, tt.wantToolchains)
			}
		})
	}
}

// TestGoModPinsAnExactToolchain pins scenario 2: server/go.mod names exactly
// one released Go version as its toolchain, on the same MAJOR.MINOR line as
// its go directive.
func TestGoModPinsAnExactToolchain(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(serverGoModPath)
	if err != nil {
		t.Fatalf("read server/%s: %v", serverGoModPath, err)
	}
	goVersion, toolchains := goModDirectives(string(data))

	if len(toolchains) != 1 {
		t.Fatalf("server/%s has %d toolchain directives %q, want exactly one `toolchain goX.Y.Z` "+
			"line pinning the Go release every build uses (issue #22)", serverGoModPath, len(toolchains), toolchains)
	}
	toolchain := toolchains[0]

	tc := pinnedToolchainPattern.FindStringSubmatch(toolchain)
	if tc == nil {
		t.Fatalf("server/%s: toolchain %q is not an exact released version of the form "+
			"goMAJOR.MINOR.PATCH (no rc or beta, no bare goMAJOR.MINOR)", serverGoModPath, toolchain)
	}

	gv := goDirectivePattern.FindStringSubmatch(goVersion)
	if gv == nil {
		t.Fatalf("server/%s: go directive %q is not of the form MAJOR.MINOR[.PATCH]", serverGoModPath, goVersion)
	}

	if tc[1] != gv[1] || tc[2] != gv[2] {
		t.Errorf("server/%s: toolchain %q is on Go %s.%s but the go directive %q is on %s.%s; "+
			"the pin must stay on the language version's MAJOR.MINOR line",
			serverGoModPath, toolchain, tc[1], tc[2], goVersion, gv[1], gv[2])
	}
}

// TestGoToolchainPinIsRecordedInADR0034 pins scenario 3: the decision to pin
// the toolchain has its ADR, and that ADR talks about the toolchain.
func TestGoToolchainPinIsRecordedInADR0034(t *testing.T) {
	t.Parallel()

	root := makefileRoot(t)
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(goToolchainADRPath)))
	if err != nil {
		t.Fatalf("read %s: %v — issue #22 needs an ADR there recording why server/go.mod "+
			"pins an exact Go toolchain", goToolchainADRPath, err)
	}
	if !strings.Contains(string(data), "toolchain") {
		t.Errorf("%s does not mention `toolchain`; it should record the toolchain pin in server/go.mod",
			goToolchainADRPath)
	}
}
