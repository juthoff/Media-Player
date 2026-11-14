// Tests that every npm package with an install script is accounted for in
// ADR 0030 (issue #19). The repository installs with `ignore-scripts=true`, so
// no package's preinstall, install or postinstall hook ever runs; the ADR at
// docs/decisions/0030-ignore-install-scripts.md is the record of each package
// that has one and why skipping it is safe. A dependency bump that brings in a
// new install script turns this test red until the ADR says why it can be
// skipped.
//
// Placement note, same as makefile_cgo_test.go's: this sits at the server
// module's root because its subject is a repository-level file, and the server
// module is the only Go module `make test` runs. It reaches outside the module
// through makefileRoot, which skips (loudly) if the module was extracted
// without the surrounding repository. Once the repository root is found, a
// missing lockfile or a missing ADR is a failure, not a skip.
//
// Scenarios:
//  1. Collection — checks: package-lock.json at the repository root parses as
//     JSON and its `packages` map yields at least one entry with
//     `hasInstallScript: true` (today esbuild and fsevents), so a parser that
//     finds nothing cannot pass vacuously
//  2. Every install script is recorded — checks: for each such package (named
//     by the key after its last `node_modules/`, scoped names kept whole,
//     deduplicated and sorted), the ADR text contains the name wrapped in
//     backticks, one named subtest per package
package server_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// npmLockfilePath is the npm lockfile under test, relative to the repository
// root makefileRoot finds.
const npmLockfilePath = "package-lock.json"

// installScriptsADRPath is the decision record that must name every package
// with an install script, relative to the repository root.
const installScriptsADRPath = "docs/decisions/0030-ignore-install-scripts.md"

// npmLockfile is the subset of a package-lock.json (lockfileVersion 2 or 3)
// these tests read.
type npmLockfile struct {
	// Packages maps each install location — "" for the root project,
	// otherwise a path such as node_modules/esbuild or
	// node_modules/a/node_modules/b — to the package installed there.
	Packages map[string]npmLockPackage `json:"packages"`
}

// npmLockPackage is the subset of one lockfile `packages` entry these tests
// read.
type npmLockPackage struct {
	// HasInstallScript is true when the package declares a preinstall,
	// install or postinstall script that npm would run without
	// ignore-scripts.
	HasInstallScript bool `json:"hasInstallScript"`
}

// npmPackageName returns the package name an install location refers to: the
// part after its last `node_modules/`, so a nested install yields the inner
// package and a scoped package keeps its `@scope/` prefix.
func npmPackageName(location string) string {
	const marker = "node_modules/"
	if i := strings.LastIndex(location, marker); i >= 0 {
		return location[i+len(marker):]
	}
	return location
}

// packagesWithInstallScripts reads the repository's lockfile and returns the
// sorted, deduplicated names of every package marked hasInstallScript,
// failing the test if the lockfile is missing, unparsable or names none.
func packagesWithInstallScripts(t *testing.T, root string) []string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(npmLockfilePath)))
	if err != nil {
		t.Fatalf("read %s: %v", npmLockfilePath, err)
	}
	var lock npmLockfile
	if err := json.Unmarshal(data, &lock); err != nil {
		t.Fatalf("parse %s: %v", npmLockfilePath, err)
	}

	seen := map[string]bool{}
	for location, pkg := range lock.Packages {
		if pkg.HasInstallScript && location != "" {
			seen[npmPackageName(location)] = true
		}
	}
	if len(seen) == 0 {
		t.Fatalf("%s: no entry in `packages` has hasInstallScript: true; at least esbuild "+
			"is expected, so the lockfile shape or this parser has changed", npmLockfilePath)
	}

	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// TestNpmPackageNameTakesTheInnermostInstall pins the naming rule scenario 2
// relies on, so a nested or scoped install location maps to the package the
// ADR would name.
func TestNpmPackageNameTakesTheInnermostInstall(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// location is the lockfile `packages` key.
		location string
		// want is the package name it refers to.
		want string
	}{
		{name: "top-level install", location: "node_modules/esbuild", want: "esbuild"},
		{name: "nested install", location: "node_modules/a/node_modules/b", want: "b"},
		{name: "scoped install", location: "node_modules/@esbuild/darwin-arm64", want: "@esbuild/darwin-arm64"},
		{name: "nested scoped install", location: "node_modules/a/node_modules/@scope/x", want: "@scope/x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := npmPackageName(tt.location); got != tt.want {
				t.Errorf("npmPackageName(%q) = %q, want %q", tt.location, got, tt.want)
			}
		})
	}
}

// TestInstallScriptPackagesAreRecordedInADR0030 pins scenarios 1 and 2: every
// package the lockfile marks hasInstallScript is named, in backticks, by the
// ADR that justifies skipping install scripts.
func TestInstallScriptPackagesAreRecordedInADR0030(t *testing.T) {
	t.Parallel()

	root := makefileRoot(t)
	names := packagesWithInstallScripts(t, root)

	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(installScriptsADRPath)))
	if err != nil {
		t.Fatalf("read %s: %v — issue #19 needs an ADR there recording every package with an "+
			"install script (%s) and why skipping it under ignore-scripts=true is safe",
			installScriptsADRPath, err, strings.Join(names, ", "))
	}
	adr := string(data)

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(adr, "`"+name+"`") {
				t.Errorf("package %s runs an install script but ADR 0030 (%s) does not record "+
					"why skipping it is safe", name, installScriptsADRPath)
			}
		})
	}
}
