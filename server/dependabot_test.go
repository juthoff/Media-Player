// Tests for .github/dependabot.yml (issue #701): every action in the
// workflows is pinned to a full commit SHA (ci_workflow_test.go scenario 8,
// audit_test.go scenario 6), which keeps a movable tag from changing under a
// run but also means nothing moves the pins forward. Dependabot does, weekly,
// through three `updates` entries: the GitHub Actions the workflows use, the
// base image of the Home Assistant add-on in deploy/addon/Dockerfile, and the
// base image of the dev image in deploy/image/Dockerfile (issue #941).
//
// They are configured differently on purpose. Every action bump lands in one
// grouped pull request, because they are routine and CI proves them. The
// add-on base image bump lands in a pull request of its own, ungrouped,
// because it must be reviewed by hand and the add-on's memory limits
// re-measured on the new base before it merges. The dev image's digest pin is
// there for reproducibility only and nothing was measured against it, so its
// bump goes green (server/image_test.go accepts any digest); it is ungrouped
// too, so it is never folded into the add-on's PR, which stays red until
// re-measured.
//
// Every entry also waits out a cooldown (issue #942): `cooldown: default-days:
// 7` holds a new release back for a week before Dependabot proposes it, the
// window in which a compromised release (tj-actions/changed-files, March 2025)
// is typically detected and pulled. The check loops over every entry, so an
// entry added later is covered without a new test.
//
// Entries are found by package-ecosystem and directory together, because two
// docker entries exist; the directory each must have is therefore enforced by
// the lookup itself rather than by a subtest.
//
// Placement note, same as makefile_cgo_test.go's: this sits at the server
// module's root rather than in an internal package because its subject is a
// repository-level file, not server behaviour, and the server module is the
// only Go module `make test` runs. It reaches outside the module through
// makefileRoot, which skips (loudly) if the module was extracted without the
// surrounding repository. Once the repository root is found, a missing
// dependabot.yml is a failure, not a skip.
//
// The config is parsed with go.yaml.in/yaml/v3; the workflows are read as raw
// text lines in scenario 4, because the version comment Dependabot needs is a
// YAML comment, which a decoded document no longer has.
//
// Scenarios:
//  1. The document — checks: .github/dependabot.yml exists and its `version`
//     decodes as the integer 2
//  2. GitHub Actions — checks: exactly one `updates` entry has
//     `package-ecosystem: github-actions` and `directory: /` (the lookup key,
//     so no separate directory subtest); its `schedule.interval` is `weekly`,
//     and some entry of its `groups` map has a `patterns` list containing
//     `*`, so every action bump lands in one PR
//  3. The add-on base image — checks: exactly one `updates` entry has
//     `package-ecosystem: docker` and `directory: /deploy/addon` (the lookup
//     key, so no separate directory subtest); its `schedule.interval` is
//     `weekly`, and it has no `groups` key, so the bump is a PR of its own
//  4. Version comments on pinned actions, in two parts:
//     4a. The workflows — checks: every raw line of ci.yml and audit.yml whose
//     trimmed text, less a leading `- `, starts with `uses:` has the form
//     `uses: <ref> # v<version>`, where <ref> matches pinnedUses, and at
//     least one such line exists per file; Dependabot rewrites the version
//     comment beside a SHA pin only when the comment is there
//     4b. The rule itself — checks: dependabotUsesLineProblem on literal lines
//     accepts a SHA pin with a `# v1`, `# v1.2` or `# v1.2.3` comment, and
//     names the problem for: no comment, a comment without the `v`, a comment
//     with trailing text, a tag ref, a short SHA and an uppercase SHA
//  5. The dev image base — checks: exactly one `updates` entry has
//     `package-ecosystem: docker` and `directory: /deploy/image`; its
//     `schedule.interval` is `weekly`, its `schedule.day` is `monday`, and it
//     has no `groups` key, so the bump is a PR of its own and never folded
//     into the add-on's
//  6. The cooldown — checks: there is at least one `updates` entry, and every
//     entry (one subtest each, named by package-ecosystem and directory) has
//     `cooldown.default-days` equal to dependabotCooldownDays, 7, and no other
//     cooldown key (`include`, `exclude`, `semver-*-days`) that could exempt
//     packages from it
package server_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// dependabotPath is the Dependabot configuration under test, relative to the
// repository root makefileRoot finds.
const dependabotPath = ".github/dependabot.yml"

// dependabotCooldownDays is the `cooldown.default-days` every `updates` entry
// must set: a week covers the window in which a compromised release, such as
// tj-actions/changed-files in March 2025, is typically detected and pulled, so
// Dependabot never proposes a release younger than that as a version update
// (GitHub does not delay security updates).
const dependabotCooldownDays = 7

// dependabotVersionComment matches the version comment Dependabot keeps in
// step with a SHA pin: `v` and one to three dot-separated numbers, nothing
// else.
var dependabotVersionComment = regexp.MustCompile(`^v[0-9]+(\.[0-9]+){0,2}$`)

// dependabotConfig is the subset of a Dependabot configuration document these
// tests read.
type dependabotConfig struct {
	// Version is the top-level `version`, untyped so a string "2" is reported
	// as what it is rather than failing the decode.
	Version any `yaml:"version"`
	// Updates are the `updates` entries, one per ecosystem and directory.
	Updates []dependabotUpdate `yaml:"updates"`
}

// dependabotUpdate is the subset of one `updates` entry these tests read.
type dependabotUpdate struct {
	// PackageEcosystem is the entry's `package-ecosystem`.
	PackageEcosystem string `yaml:"package-ecosystem"`
	// Directory is the entry's `directory`, where Dependabot looks for the
	// manifests of PackageEcosystem.
	Directory string `yaml:"directory"`
	// Schedule is the entry's `schedule` block.
	Schedule struct {
		// Interval is how often Dependabot checks, such as `weekly`.
		Interval string `yaml:"interval"`
		// Day is the weekday a `weekly` interval runs on, such as `monday`.
		Day string `yaml:"day"`
	} `yaml:"schedule"`
	// Cooldown is the entry's `cooldown` block, which holds new releases back
	// before Dependabot proposes them.
	Cooldown struct {
		// DefaultDays is how many days a release must have been out before
		// Dependabot proposes it; 0 when the key is absent.
		DefaultDays int `yaml:"default-days"`
		// Exempt holds every other key of the block, such as `include`,
		// `exclude` or `semver-patch-days`, each of which could shorten the
		// cooldown for some packages while `default-days` still reads 7.
		Exempt map[string]yaml.Node `yaml:",inline"`
	} `yaml:"cooldown"`
	// Groups is the entry's `groups` key as a raw node; a non-zero Kind means
	// the key is present, even with a null value.
	Groups yaml.Node `yaml:"groups"`
}

// dependabotGroup is the subset of one `groups` entry these tests read.
type dependabotGroup struct {
	// Patterns are the dependency name patterns the group collects.
	Patterns []string `yaml:"patterns"`
}

// loadDependabot reads and parses dependabotPath, failing the test if the
// file is missing or is not a YAML document.
func loadDependabot(t *testing.T) dependabotConfig {
	t.Helper()

	data := readRepoFile(t, dependabotPath, "issue #701 needs a Dependabot config there that moves the "+
		"SHA-pinned actions and the add-on base image forward")
	var cfg dependabotConfig
	if err := yaml.Unmarshal([]byte(data), &cfg); err != nil {
		t.Fatalf("parse %s: %v", dependabotPath, err)
	}
	return cfg
}

// dependabotUpdateFor returns the one `updates` entry of cfg whose
// package-ecosystem is ecosystem and whose directory is directory, failing the
// test if there is none or more than one. Matching on both is what tells the
// add-on's docker entry from the dev image's, and it enforces each entry's
// directory as a side effect.
func dependabotUpdateFor(t *testing.T, cfg dependabotConfig, ecosystem, directory string) dependabotUpdate {
	t.Helper()

	var found []dependabotUpdate
	for _, update := range cfg.Updates {
		if update.PackageEcosystem == ecosystem && update.Directory == directory {
			found = append(found, update)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%s has %d updates with package-ecosystem %s and directory %s, want exactly 1",
			dependabotPath, len(found), ecosystem, directory)
	}
	return found[0]
}

// dependabotUsesLineProblem returns why line, one raw line of a workflow
// whose trimmed text (less a leading `- `) starts with `uses:`, is not a
// SHA-pinned action with a version comment Dependabot can keep current, or ""
// when it is.
func dependabotUsesLineProblem(line string) string {
	rest := strings.TrimPrefix(strings.TrimSpace(line), "- ")
	rest, ok := strings.CutPrefix(rest, "uses:")
	if !ok {
		return "not a uses: line"
	}
	ref, comment, found := strings.Cut(strings.TrimSpace(rest), " # ")
	if !pinnedUses.MatchString(strings.TrimSpace(ref)) {
		return "ref " + ref + " is not owner/repo@<40 lowercase hex commit SHA>"
	}
	if !found {
		return "no ` # v<version>` comment, so Dependabot bumps the SHA but cannot say which release it is"
	}
	if !dependabotVersionComment.MatchString(strings.TrimSpace(comment)) {
		return "comment " + comment + " is not v<version>"
	}
	return ""
}

// TestDependabotConfigIsVersion2 pins scenario 1: the file exists and uses the
// configuration format Dependabot reads.
func TestDependabotConfigIsVersion2(t *testing.T) {
	t.Parallel()

	cfg := loadDependabot(t)
	// Attributes checked: cfg.Version decodes as the int 2
	if version, ok := cfg.Version.(int); !ok || version != 2 {
		t.Errorf("%s version = %v (%T), want the integer 2", dependabotPath, cfg.Version, cfg.Version)
	}
}

// TestDependabotGroupsEveryActionBump pins scenario 2: the GitHub Actions the
// workflows pin are checked weekly and every bump lands in one PR.
func TestDependabotGroupsEveryActionBump(t *testing.T) {
	t.Parallel()

	// The directory is the repository root, from which Dependabot finds
	// .github/workflows; the lookup enforces it.
	update := dependabotUpdateFor(t, loadDependabot(t), "github-actions", "/")
	tests := []struct {
		// name is the subtest name.
		name string
		// check reports what is wrong with update.
		check func(t *testing.T)
	}{
		{
			name: "weekly schedule",
			check: func(t *testing.T) {
				// Attributes checked: update.Schedule.Interval
				if update.Schedule.Interval != "weekly" {
					t.Errorf("github-actions schedule.interval = %q, want %q", update.Schedule.Interval, "weekly")
				}
			},
		},
		{
			name: "one group collects every action",
			check: func(t *testing.T) {
				// Attributes checked: the patterns of each decoded groups entry
				if update.Groups.Kind == 0 {
					t.Fatalf("github-actions has no groups key, so each action bump is a PR of its own")
				}
				var groups map[string]dependabotGroup
				if err := update.Groups.Decode(&groups); err != nil {
					t.Fatalf("decode github-actions groups: %v", err)
				}
				for _, group := range groups {
					if slices.Contains(group.Patterns, "*") {
						return
					}
				}
				t.Errorf("github-actions groups = %v, want a group whose patterns contain %q", groups, "*")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.check(t)
		})
	}
}

// TestDependabotKeepsTheAddonBaseBumpSeparate pins scenario 3: the add-on's
// base image is checked weekly and its bump is a PR of its own, reviewed by
// hand with the memory limits re-measured.
func TestDependabotKeepsTheAddonBaseBumpSeparate(t *testing.T) {
	t.Parallel()

	update := dependabotUpdateFor(t, loadDependabot(t), "docker", "/deploy/addon")
	tests := []struct {
		// name is the subtest name.
		name string
		// check reports what is wrong with update.
		check func(t *testing.T)
	}{
		{
			name: "weekly schedule",
			check: func(t *testing.T) {
				// Attributes checked: update.Schedule.Interval
				if update.Schedule.Interval != "weekly" {
					t.Errorf("docker schedule.interval = %q, want %q", update.Schedule.Interval, "weekly")
				}
			},
		},
		{
			name: "not grouped",
			check: func(t *testing.T) {
				// Attributes checked: update.Groups absent
				if update.Groups.Kind != 0 {
					t.Errorf("docker has a groups key; the add-on base bump must be a PR of its own, "+
						"reviewed by hand with the memory limits re-measured (line %d)", update.Groups.Line)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.check(t)
		})
	}
}

// TestDependabotBumpsTheDevImageBase pins scenario 5: the dev image's base
// digest is checked weekly on Monday and its bump is a PR of its own, never
// folded into the add-on's, whose PR stays red until re-measured.
func TestDependabotBumpsTheDevImageBase(t *testing.T) {
	t.Parallel()

	update := dependabotUpdateFor(t, loadDependabot(t), "docker", "/deploy/image")
	tests := []struct {
		// name is the subtest name.
		name string
		// check reports what is wrong with update.
		check func(t *testing.T)
	}{
		{
			name: "weekly schedule",
			check: func(t *testing.T) {
				// Attributes checked: update.Schedule.Interval
				if update.Schedule.Interval != "weekly" {
					t.Errorf("dev image docker schedule.interval = %q, want %q", update.Schedule.Interval, "weekly")
				}
			},
		},
		{
			name: "runs on monday",
			check: func(t *testing.T) {
				// Attributes checked: update.Schedule.Day
				if update.Schedule.Day != "monday" {
					t.Errorf("dev image docker schedule.day = %q, want %q", update.Schedule.Day, "monday")
				}
			},
		},
		{
			name: "not grouped",
			check: func(t *testing.T) {
				// Attributes checked: update.Groups absent
				if update.Groups.Kind != 0 {
					t.Errorf("dev image docker has a groups key; its bump must be a PR of its own, never folded "+
						"into the add-on's, which stays red until re-measured (line %d)", update.Groups.Line)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.check(t)
		})
	}
}

// TestDependabotCoolsDownEveryUpdate pins scenario 6: every `updates` entry
// waits dependabotCooldownDays before proposing a release, so a compromised
// one is likely pulled before it is ever proposed.
func TestDependabotCoolsDownEveryUpdate(t *testing.T) {
	t.Parallel()

	cfg := loadDependabot(t)
	if len(cfg.Updates) == 0 {
		t.Fatalf("%s has no updates entries, so the cooldown check below would prove nothing", dependabotPath)
	}
	for _, update := range cfg.Updates {
		t.Run(update.PackageEcosystem+" "+update.Directory, func(t *testing.T) {
			t.Parallel()

			// Attributes checked: update.Cooldown.DefaultDays, and no other
			// cooldown key
			for key := range update.Cooldown.Exempt {
				t.Errorf("%s %s cooldown has %s; only default-days is allowed, because any other key "+
					"can exempt packages from the week (issue #942)", update.PackageEcosystem, update.Directory, key)
			}
			if update.Cooldown.DefaultDays != dependabotCooldownDays {
				t.Errorf("%s %s cooldown.default-days = %d, want %d: a week covers the window in which "+
					"a compromised release is typically detected and pulled (issue #942)",
					update.PackageEcosystem, update.Directory, update.Cooldown.DefaultDays, dependabotCooldownDays)
			}
		})
	}
}

// TestDependabotCanReadEveryPinnedActionVersion pins scenario 4a: every
// `uses:` line of the workflows carries the version comment Dependabot keeps
// current beside the SHA.
func TestDependabotCanReadEveryPinnedActionVersion(t *testing.T) {
	t.Parallel()

	for _, rel := range []string{ciWorkflowPath, auditWorkflowPath} {
		t.Run(rel, func(t *testing.T) {
			t.Parallel()

			// Attributes checked: dependabotUsesLineProblem of each uses: line,
			// and the number of such lines
			uses := 0
			for i, line := range strings.Split(readRepoFile(t, rel, ""), "\n") {
				if !strings.HasPrefix(strings.TrimPrefix(strings.TrimSpace(line), "- "), "uses:") {
					continue
				}
				uses++
				if problem := dependabotUsesLineProblem(line); problem != "" {
					t.Errorf("%s line %d %q: %s", rel, i+1, strings.TrimSpace(line), problem)
				}
			}
			if uses == 0 {
				t.Errorf("%s has no uses: lines, so the check above proved nothing", rel)
			}
		})
	}
}

// TestDependabotUsesLineProblem pins scenario 4b: the rule scenario 4a
// applies, on literal lines, so each way of hiding a version from Dependabot
// is shown to be caught.
func TestDependabotUsesLineProblem(t *testing.T) {
	t.Parallel()

	// sha is a 40-digit lowercase hex commit SHA.
	const sha = "3d3c42e5aac5ba805825da76410c181273ba90b1"
	tests := []struct {
		// name is the subtest name.
		name string
		// line is one raw workflow line.
		line string
		// want is a fragment of the returned problem, or "" for none.
		want string
	}{
		{name: "major.minor.patch comment", line: "      - uses: actions/checkout@" + sha + " # v7.0.1"},
		{name: "major.minor comment", line: "        uses: actions/checkout@" + sha + " # v7.0"},
		{name: "major comment", line: "      - uses: actions/checkout@" + sha + " # v7"},
		{name: "no comment", line: "      - uses: actions/checkout@" + sha, want: "no ` # v<version>` comment"},
		{name: "comment without the v", line: "      - uses: actions/checkout@" + sha + " # 7.0.1", want: "is not v<version>"},
		{name: "comment with trailing text", line: "      - uses: actions/checkout@" + sha + " # v7.0.1 latest", want: "is not v<version>"},
		{name: "tag ref", line: "      - uses: actions/checkout@v7 # v7", want: "is not owner/repo@"},
		{name: "short SHA", line: "      - uses: actions/checkout@3d3c42e # v7.0.1", want: "is not owner/repo@"},
		{name: "uppercase SHA", line: "      - uses: actions/checkout@" + strings.ToUpper(sha) + " # v7.0.1", want: "is not owner/repo@"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Attributes checked: dependabotUsesLineProblem(tt.line) is "" or
			// contains tt.want
			got := dependabotUsesLineProblem(tt.line)
			if tt.want == "" && got != "" || tt.want != "" && !strings.Contains(got, tt.want) {
				t.Errorf("dependabotUsesLineProblem(%q) = %q, want a problem containing %q (\"\" for none)",
					tt.line, got, tt.want)
			}
		})
	}
}
