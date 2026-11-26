// Tests for the repository-level wiring of the Go lint tooling (issue #17):
// golangci-lint is pinned in its own tool modfile beside the server module, a
// checked-in .golangci.yml configures it, and `make test` runs the Makefile's
// `lint-go` target so CI cannot go green on code the linters reject.
//
// Placement note, same as makefile_cgo_test.go's: this sits at the server
// module's root rather than in an internal package because its subject is not
// server behaviour, it is a set of repository-level build files, and the
// server module is the only Go module `make test` runs. It reaches outside the
// module through makefileRoot (declared in makefile_cgo_test.go) and skips
// loudly if the module was extracted without the surrounding repository.
//
// server/golangci-lint.mod is read with generated_output_test.go's hand-rolled
// go.mod helpers, toolDirectives and moduleVersion, for the reason goModLines
// gives: golang.org/x/mod is only an indirect requirement here.
//
// What the linters themselves report is not pinned here: running
// golangci-lint is `make lint-go`'s job, and this file only pins that the
// tool, its version and its config are reachable from `make test`.
//
// Scenarios:
//  1. the Makefile's `test:` rule — checks: `lint-go` is among its
//     prerequisites
//  2. the Makefile's `lint-go:` rule — checks: one of its recipe lines runs
//     `tool -modfile=golangci-lint.mod golangci-lint run`, the pinned tool and
//     never a golangci-lint found on PATH
//  3. server/golangci-lint.mod — checks: a `tool` directive for
//     github.com/golangci/golangci-lint/v2/cmd/golangci-lint, and a require of
//     github.com/golangci/golangci-lint/v2 at an exact vX.Y.Z (no
//     pseudo-version, no prerelease suffix)
//  4. the root .golangci.yml — checks: it parses as YAML, `version` is the
//     string "2", `linters.default` is non-empty, and
//     `linters.exclusions.paths` holds server/internal/api/gen
//  5. the root .golangci.yml's linters beyond the standard set (issue #894) —
//     checks: `linters.enable` holds misspell and nolintlint, and
//     `linters.settings.nolintlint.require-explanation` and `.require-specific`
//     are both true
//  6. the root .golangci.yml's errorlint wiring (issue #980) — checks:
//     `linters.enable` holds errorlint, and `linters.exclusions.rules` holds a
//     rule whose `linters` is exactly [errorlint], whose `path` is `_test\.go`
//     and whose `text` is `comparing with`, so tests may compare errors by
//     identity while every production comparison stays checked
//  7. the root .golangci.yml's revive wiring (issue #981) — checks:
//     `linters.enable` holds revive,
//     `linters.settings.revive.enable-default-rules` is true, so a configured
//     rule list adds to revive's defaults instead of replacing them, and
//     `linters.settings.revive.rules` holds a `context-as-argument` rule whose
//     `arguments` hold a map with `allow-types-before` set to `*testing.T`, so
//     a Go test helper may take t before ctx
//  8. the root .golangci.yml's gosec wiring (issue #982) — checks:
//     `linters.enable` holds gosec, `linters.settings.gosec.excludes` holds
//     G104 (errcheck and the std-error-handling preset own discarded errors),
//     and `linters.exclusions.rules` holds a rule whose `linters` is exactly
//     [gosec], whose `path` is `_test\.go` and whose `text` is empty, so every
//     gosec rule is dropped in tests and none in production
package server_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// golangciLintModule is the module path the tool modfile must require.
const golangciLintModule = "github.com/golangci/golangci-lint/v2"

// golangciLintTool is the package path the tool modfile's `tool` directive
// must name, the golangci-lint command inside golangciLintModule.
const golangciLintTool = golangciLintModule + "/cmd/golangci-lint"

// lintGoInvocation is the fragment a `lint-go` recipe line must contain: the
// go command's tool runner, pointed at the pinned modfile.
const lintGoInvocation = "tool -modfile=golangci-lint.mod golangci-lint run"

// exactGoVersion matches a Go module version that names one tagged release:
// vX.Y.Z and nothing more, so a pseudo-version (v0.0.0-2024…-abcdef) or a
// prerelease (v2.1.0-rc.1) or a +incompatible build suffix is rejected.
var exactGoVersion = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// golangciConfig is the subset of .golangci.yml these tests read.
type golangciConfig struct {
	// Version is kept as a node so its YAML tag can be checked: golangci-lint
	// v2 wants the string "2", and an unquoted 2 decodes as an integer.
	Version yaml.Node `yaml:"version"`
	// Linters is the `linters` section.
	Linters struct {
		// Default names the base linter set (standard, all, none, fast).
		Default string `yaml:"default"`
		// Exclusions is the `linters.exclusions` section.
		Exclusions struct {
			// Paths lists the path patterns whose issues are dropped.
			Paths []string `yaml:"paths"`
			// Rules lists the per-issue exclusion rules: each drops the issues
			// that match every one of its non-empty fields.
			Rules []golangciExclusionRule `yaml:"rules"`
		} `yaml:"exclusions"`
		// Enable lists the linters turned on in addition to the Default set.
		Enable []string `yaml:"enable"`
		// Settings is the `linters.settings` section, per-linter options.
		Settings struct {
			// Nolintlint holds the options of the nolintlint linter, which polices
			// `//nolint` directives themselves.
			Nolintlint struct {
				// RequireExplanation makes nolintlint reject a `//nolint` directive
				// that does not say why the finding is suppressed.
				RequireExplanation bool `yaml:"require-explanation"`
				// RequireSpecific makes nolintlint reject a `//nolint` directive that
				// does not name the linter it suppresses.
				RequireSpecific bool `yaml:"require-specific"`
			} `yaml:"nolintlint"`
			// Revive holds the options of the revive linter, a configurable
			// successor to golint.
			Revive struct {
				// EnableDefaultRules makes revive run its default rule set in
				// addition to Rules; without it a configured rule list replaces the
				// defaults.
				EnableDefaultRules bool `yaml:"enable-default-rules"`
				// Rules lists the revive rules configured explicitly.
				Rules []golangciReviveRule `yaml:"rules"`
			} `yaml:"revive"`
			// Gosec holds the options of the gosec linter, which reports
			// security-relevant patterns such as unchecked file paths and weak
			// permissions.
			Gosec struct {
				// Excludes lists the gosec rule IDs (G104, G304, …) that are not run
				// at all.
				Excludes []string `yaml:"excludes"`
			} `yaml:"gosec"`
		} `yaml:"settings"`
	} `yaml:"linters"`
}

// golangciExclusionRule is one entry of .golangci.yml's
// `linters.exclusions.rules`, the subset of its fields these tests read.
type golangciExclusionRule struct {
	// Linters names the linters whose issues the rule drops.
	Linters []string `yaml:"linters"`
	// Path is the regular expression a file's path must match for the rule to
	// apply.
	Path string `yaml:"path"`
	// Text is the regular expression an issue's message must match for the
	// rule to apply.
	Text string `yaml:"text"`
}

// golangciReviveRule is one entry of .golangci.yml's
// `linters.settings.revive.rules`, the subset of its fields these tests read.
type golangciReviveRule struct {
	// Name is the revive rule the entry configures.
	Name string `yaml:"name"`
	// Arguments holds the rule's options as YAML decodes them: each element is
	// a scalar, a list or a map[string]any, depending on the rule.
	Arguments []any `yaml:"arguments"`
}

// readLintFile reads rel, a slash-separated path relative to the repository
// root, failing the calling test fatally when it cannot be read and skipping
// it when the module has no surrounding repository (see makefileRoot). It is
// not generated_output_test.go's readRepoFile, whose failure message points at
// `make generate`, which produces none of the files read here.
func readLintFile(t *testing.T, rel string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(makefileRoot(t), filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

// TestGoLintRunsUnderMakeTest pins that `make test` depends on `lint-go`.
// See scenario 1 in the file header.
func TestGoLintRunsUnderMakeTest(t *testing.T) {
	t.Parallel()

	// INVARIANT: only the `test:` line itself is read; prerequisites wrapped onto
	// a backslash-continued line would be missed and fail this test falsely.
	for _, line := range strings.Split(readLintFile(t, "Makefile"), "\n") {
		prereqs, ok := strings.CutPrefix(line, "test:")
		if !ok {
			continue
		}
		if fields := strings.Fields(prereqs); !slices.Contains(fields, "lint-go") {
			t.Errorf("Makefile `test:` prerequisites = %v, want them to include lint-go — "+
				"without it `make test` (and so CI) passes on code golangci-lint rejects", fields)
		}
		return
	}
	t.Fatal("Makefile has no line starting with `test:`")
}

// TestGoLintTargetRunsPinnedTool pins that `make lint-go` runs golangci-lint
// through the go command's tool runner and the pinned modfile. See scenario 2
// in the file header.
func TestGoLintTargetRunsPinnedTool(t *testing.T) {
	t.Parallel()

	// makefileRecipe is declared in audit_test.go.
	recipe, ok := makefileRecipe(readLintFile(t, "Makefile"), "lint-go")
	if !ok {
		t.Fatal("Makefile has no line starting with `lint-go:`")
	}
	// Attributes checked: some recipe line contains lintGoInvocation
	if !slices.ContainsFunc(recipe, func(line string) bool {
		return strings.Contains(line, lintGoInvocation)
	}) {
		t.Errorf("Makefile `lint-go:` recipe = %q, want a line containing %q — "+
			"otherwise the target runs whatever golangci-lint is on PATH, not the pinned one",
			recipe, lintGoInvocation)
	}
}

// TestGoLintToolPinned pins that server/golangci-lint.mod declares the
// golangci-lint tool and requires its module at one tagged release. See
// scenario 3 in the file header.
func TestGoLintToolPinned(t *testing.T) {
	t.Parallel()

	src := readLintFile(t, "server/golangci-lint.mod")
	tests := []struct {
		name  string
		check func(t *testing.T)
	}{
		{
			name: "tool directive",
			check: func(t *testing.T) {
				// Attributes checked: a `tool` directive names golangciLintTool
				if !slices.Contains(toolDirectives(src), golangciLintTool) {
					t.Errorf("server/golangci-lint.mod has no `tool %s` directive", golangciLintTool)
				}
			},
		},
		{
			name: "exact require",
			check: func(t *testing.T) {
				// Attributes checked: a require of golangciLintModule whose version
				// matches exactGoVersion
				version := moduleVersion(src, golangciLintModule)
				if version == "" {
					t.Fatalf("server/golangci-lint.mod does not require %s", golangciLintModule)
				}
				if !exactGoVersion.MatchString(version) {
					t.Errorf("server/golangci-lint.mod requires %s %s, want an exact vX.Y.Z "+
						"release, not a pseudo-version or prerelease", golangciLintModule, version)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.check(t)
		})
	}
}

// TestGoLintConfig pins the shape of the root .golangci.yml that
// golangci-lint v2 needs, the exclusion of the generated API tree, and the
// linters enabled beyond the standard set. See scenarios 4 to 8 in the file
// header.
func TestGoLintConfig(t *testing.T) {
	t.Parallel()

	var cfg golangciConfig
	if err := yaml.Unmarshal([]byte(readLintFile(t, ".golangci.yml")), &cfg); err != nil {
		t.Fatalf("decode .golangci.yml: %v", err)
	}
	tests := []struct {
		name  string
		check func(t *testing.T)
	}{
		{
			name: "version",
			check: func(t *testing.T) {
				// Attributes checked: version is a scalar tagged !!str with value "2"
				v := cfg.Version
				if v.Kind != yaml.ScalarNode || v.Tag != "!!str" || v.Value != "2" {
					t.Errorf(".golangci.yml version = %q (tag %q), want the string \"2\" — "+
						"golangci-lint v2 refuses a config without it", v.Value, v.Tag)
				}
			},
		},
		{
			name: "linters.default",
			check: func(t *testing.T) {
				// Attributes checked: linters.default is non-empty
				if strings.TrimSpace(cfg.Linters.Default) == "" {
					t.Error(".golangci.yml linters.default is missing or empty")
				}
			},
		},
		{
			name: "generated tree excluded",
			check: func(t *testing.T) {
				// Attributes checked: linters.exclusions.paths holds exactly
				// server/internal/api/gen. Paths resolve against the config file at the
				// repository root, so an entry without the server/ prefix matches nothing.
				paths := cfg.Linters.Exclusions.Paths
				if !slices.Contains(paths, "server/internal/api/gen") {
					t.Errorf(".golangci.yml linters.exclusions.paths = %q, want server/internal/api/gen — "+
						"the generated tree is never hand-edited, so its issues cannot be fixed", paths)
				}
			},
		},
		{
			name: "misspell enabled",
			check: func(t *testing.T) {
				// Attributes checked: linters.enable holds misspell
				if enable := cfg.Linters.Enable; !slices.Contains(enable, "misspell") {
					t.Errorf(".golangci.yml linters.enable = %q, want it to include misspell — "+
						"the standard set does not catch misspelled words in comments and strings", enable)
				}
			},
		},
		{
			name: "nolintlint enabled",
			check: func(t *testing.T) {
				// Attributes checked: linters.enable holds nolintlint
				if enable := cfg.Linters.Enable; !slices.Contains(enable, "nolintlint") {
					t.Errorf(".golangci.yml linters.enable = %q, want it to include nolintlint — "+
						"without it a //nolint directive suppresses findings unchecked", enable)
				}
			},
		},
		{
			name: "nolintlint requires explanation",
			check: func(t *testing.T) {
				// Attributes checked: linters.settings.nolintlint.require-explanation is true
				if !cfg.Linters.Settings.Nolintlint.RequireExplanation {
					t.Error(".golangci.yml linters.settings.nolintlint.require-explanation is not true — " +
						"a //nolint directive must say why the finding is suppressed")
				}
			},
		},
		{
			name: "nolintlint requires specific linter",
			check: func(t *testing.T) {
				// Attributes checked: linters.settings.nolintlint.require-specific is true
				if !cfg.Linters.Settings.Nolintlint.RequireSpecific {
					t.Error(".golangci.yml linters.settings.nolintlint.require-specific is not true — " +
						"a bare //nolint silences every linter on the line, not just the one meant")
				}
			},
		},
		{
			name: "errorlint enabled",
			check: func(t *testing.T) {
				// Attributes checked: linters.enable holds errorlint
				if enable := cfg.Linters.Enable; !slices.Contains(enable, "errorlint") {
					t.Errorf(".golangci.yml linters.enable = %q, want it to include errorlint — "+
						"the standard set lets == on an error and %%v on a wrapped cause through", enable)
				}
			},
		},
		{
			name: "errorlint comparisons allowed in tests only",
			check: func(t *testing.T) {
				// Attributes checked: some linters.exclusions.rules entry has linters
				// exactly [errorlint], path `_test\.go` and text `comparing with`
				rules := cfg.Linters.Exclusions.Rules
				if !slices.ContainsFunc(rules, func(r golangciExclusionRule) bool {
					return slices.Equal(r.Linters, []string{"errorlint"}) &&
						r.Path == `_test\.go` && r.Text == "comparing with"
				}) {
					t.Errorf(".golangci.yml linters.exclusions.rules = %+v, want a rule with linters "+
						"[errorlint], path %q and text %q — tests compare errors by identity on purpose, "+
						"while a production comparison must stay checked", rules, `_test\.go`, "comparing with")
				}
			},
		},
		{
			name: "revive enabled",
			check: func(t *testing.T) {
				// Attributes checked: linters.enable holds revive
				if enable := cfg.Linters.Enable; !slices.Contains(enable, "revive") {
					t.Errorf(".golangci.yml linters.enable = %q, want it to include revive — "+
						"the standard set checks no naming, doc-comment or context-argument style", enable)
				}
			},
		},
		{
			name: "revive keeps its default rules",
			check: func(t *testing.T) {
				// Attributes checked: linters.settings.revive.enable-default-rules is true
				if !cfg.Linters.Settings.Revive.EnableDefaultRules {
					t.Error(".golangci.yml linters.settings.revive.enable-default-rules is not true — " +
						"a configured rule list would replace revive's defaults instead of adding to them")
				}
			},
		},
		{
			name: "revive context-as-argument allows *testing.T first",
			check: func(t *testing.T) {
				// Attributes checked: some linters.settings.revive.rules entry is named
				// context-as-argument and one of its arguments is a map whose
				// allow-types-before value is the string *testing.T
				rules := cfg.Linters.Settings.Revive.Rules
				if !slices.ContainsFunc(rules, func(r golangciReviveRule) bool {
					return r.Name == "context-as-argument" && slices.ContainsFunc(r.Arguments, func(arg any) bool {
						m, ok := arg.(map[string]any)
						return ok && m["allow-types-before"] == "*testing.T"
					})
				}) {
					t.Errorf(".golangci.yml linters.settings.revive.rules = %+v, want a context-as-argument "+
						"rule with argument allow-types-before: %q — a Go test helper takes t first, then ctx",
						rules, "*testing.T")
				}
			},
		},
		{
			name: "gosec enabled",
			check: func(t *testing.T) {
				// Attributes checked: linters.enable holds gosec
				if enable := cfg.Linters.Enable; !slices.Contains(enable, "gosec") {
					t.Errorf(".golangci.yml linters.enable = %q, want it to include gosec — "+
						"the standard set reports no unconfined file paths, weak permissions or "+
						"other security-relevant patterns", enable)
				}
			},
		},
		{
			name: "gosec G104 excluded",
			check: func(t *testing.T) {
				// Attributes checked: linters.settings.gosec.excludes holds G104
				if excludes := cfg.Linters.Settings.Gosec.Excludes; !slices.Contains(excludes, "G104") {
					t.Errorf(".golangci.yml linters.settings.gosec.excludes = %q, want it to include G104 — "+
						"errcheck and the std-error-handling preset already own discarded errors, so "+
						"gosec's duplicate would re-report every best-effort Close the preset allows", excludes)
				}
			},
		},
		{
			name: "gosec silent in tests only",
			check: func(t *testing.T) {
				// Attributes checked: some linters.exclusions.rules entry has linters
				// exactly [gosec], path `_test\.go` and an empty text
				rules := cfg.Linters.Exclusions.Rules
				if !slices.ContainsFunc(rules, func(r golangciExclusionRule) bool {
					return slices.Equal(r.Linters, []string{"gosec"}) &&
						r.Path == `_test\.go` && r.Text == ""
				}) {
					t.Errorf(".golangci.yml linters.exclusions.rules = %+v, want a rule with linters "+
						"[gosec], path %q and no text — tests write temp files and run fixed commands "+
						"on purpose, while every production finding must stay reported", rules, `_test\.go`)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.check(t)
		})
	}
}
