// Tests for the repository-level wiring of the dependency audit (issue #18):
// an opt-in `make audit` target runs `npm audit` over the workspaces and a
// pinned govulncheck over the server module, it is kept out of `make test`
// because its result depends on the network and on advisories published after
// the commit, and a separate scheduled workflow, .github/workflows/audit.yml,
// is what runs it.
//
// Placement note, same as makefile_cgo_test.go's: this sits at the server
// module's root rather than in an internal package because its subject is not
// server behaviour, it is a set of repository-level build files, and the
// server module is the only Go module `make test` runs. It reaches outside the
// module through repo_files_test.go's readRepoFile, parses rules with its
// makefileRecipe and makeTestPrereqs, and skips loudly if the module was
// extracted without the surrounding repository.
//
// server/govulncheck.mod is read with generated_output_test.go's hand-rolled
// go.mod helpers, toolDirectives and moduleVersion, for the reason goModLines
// gives: golang.org/x/mod is only an indirect requirement here. The workflow
// is read with workflow_files_test.go's loadWorkflow and its workflow types,
// and scenarios 5–8 apply the rules ci.yml is held to through that file's
// shared checkWorkflow… helpers, so each rule is written once (issues #1001,
// #909).
//
// What the audit itself reports is not pinned here: that is the network- and
// time-dependent result this file exists to keep out of `make test`.
//
// Scenarios:
//  1. the Makefile's `audit:` rule — checks: one recipe line contains
//     `$(NPM) audit --audit-level=moderate`, and one contains
//     `tool -modfile=govulncheck.mod govulncheck`, the pinned tool and never a
//     govulncheck found on PATH
//  2. the Makefile's `test:` rule — checks: an `audit:` rule exists, and
//     `audit` is not among `test:`'s prerequisites
//  3. server/govulncheck.mod — checks: a `tool` directive for
//     golang.org/x/vuln/cmd/govulncheck, and a require of golang.org/x/vuln
//     at an exact vX.Y.Z (no pseudo-version, no prerelease suffix)
//  4. .github/workflows/audit.yml triggers — checks: `on` names exactly
//     `schedule` and `workflow_dispatch`; `schedule` is a non-empty list with
//     at least one entry whose `cron` is non-empty
//  5. audit.yml permissions — checks: top-level `permissions` is exactly
//     {contents: read} (checkWorkflowGrantsReadOnlyContents)
//  6. audit.yml supply chain — checks: every step's `uses` matches
//     pinnedUses (owner/repo[/path]@<40 lowercase hex>)
//     (checkWorkflowPinsActionsToCommitSHAs)
//  7. audit.yml runner — checks: no job has a `container` key and every job's
//     `runs-on` is a string starting with `ubuntu-`
//     (checkWorkflowRunsOnGitHubHostedUbuntu)
//  8. audit.yml fidelity to the local build — checks: no `env` map at
//     workflow, job or step level sets CGO_ENABLED, and no job or step carries
//     `continue-on-error` (checkWorkflowMatchesTheLocalBuild)
//  9. audit.yml runs the target — checks: some job has a step whose trimmed
//     `run` is exactly `make audit`, and in that job, at a lower step index, a
//     step whose `uses` starts with `actions/setup-go@` and whose
//     `with.go-version-file` is `server/go.mod`
//  10. the `audit:` recipe runs both audits even when the first fails, in two
//     parts. Why: make runs each logical recipe line in its own shell and stops
//     at the first one that exits non-zero, so a bare `$(NPM) audit` line that
//     finds an advisory would skip govulncheck entirely and hide every Go
//     finding until the npm one is fixed.
//     10a. The Makefile — checks: auditRecipeProblem on the real recipe is ""
//     10b. The rule itself — checks: auditRecipeProblem on literal recipes,
//     compared after backslash continuations are joined and whitespace runs
//     collapsed, accepts the one-shell `failed=0; … || failed=1; … ||
//     failed=1; exit $$failed` form with any spacing, and names the problem
//     for: each audit on its own bare line; the two audits in separate
//     shells; either audit without `|| failed=1`; both chained in one
//     command; `|| true` swallowing a failure; no `failed=0` before them; no
//     trailing `exit $$failed`; and a command after the exit
//  11. audit.yml job-level permissions — checks: every job's `permissions` key
//     is absent or exactly {contents: read}, through
//     checkWorkflowJobPermissions (whose rule workflow_helpers_test.go pins)
//  12. no tool modfile asks for a newer Go than setup-go installs (issue #910),
//     in two parts. Why: setup-go installs the toolchain server/go.mod names,
//     and a tool modfile whose `go` line is newer makes the go command fetch
//     another toolchain mid-run, or refuse with GOTOOLCHAIN=local.
//     12a. The modfiles — checks: toolModfileGoLineProblem on each of
//     server/govulncheck.mod and server/golangci-lint.mod against
//     server/go.mod is ""
//     12b. The rule itself — checks: toolModfileGoLineProblem on literal
//     files is "" for a `go` line at or below go.mod's `toolchain` (or, with
//     no `toolchain`, its `go` line), and non-empty for a newer patch, a
//     newer minor, a modfile with no `go` line or an invalid one, and a go.mod
//     with neither directive
package server_test

import (
	"fmt"
	"go/version"
	"maps"
	"slices"
	"strings"
	"testing"
)

// auditWorkflowPath is the scheduled audit workflow, relative to the
// repository root makefileRoot finds.
const auditWorkflowPath = ".github/workflows/audit.yml"

// auditWorkflowMissing explains a missing auditWorkflowPath in a failure
// message.
const auditWorkflowMissing = "issue #18 needs a scheduled workflow there that runs `make audit`"

// govulncheckModule is the module path the tool modfile must require.
const govulncheckModule = "golang.org/x/vuln"

// govulncheckTool is the package path the tool modfile's `tool` directive must
// name, the govulncheck command inside govulncheckModule.
const govulncheckTool = govulncheckModule + "/cmd/govulncheck"

// npmAuditInvocation is the fragment an `audit` recipe line must contain to
// audit the npm workspaces, failing on moderate, high and critical advisories.
const npmAuditInvocation = "$(NPM) audit --audit-level=moderate"

// govulncheckInvocation is the fragment an `audit` recipe line must contain:
// the go command's tool runner, pointed at the pinned modfile.
const govulncheckInvocation = "tool -modfile=govulncheck.mod govulncheck"

// TestAuditTargetRunsNpmAuditAndPinnedGovulncheck pins that `make audit`
// audits both toolchains' dependencies, govulncheck through the pinned
// modfile. See scenario 1 in the file header.
func TestAuditTargetRunsNpmAuditAndPinnedGovulncheck(t *testing.T) {
	t.Parallel()

	recipe, ok := makefileRecipe(readRepoFile(t, "Makefile", ""), "audit")
	if !ok {
		t.Fatal("Makefile has no line starting with `audit:` — issue #18 needs an opt-in audit target")
	}
	tests := []struct {
		// name is the subtest name.
		name string
		// want is the fragment some recipe line must contain.
		want string
		// why explains a missing fragment in the failure message.
		why string
	}{
		{
			name: "npm audit",
			want: npmAuditInvocation,
			why:  "the web workspaces' dependencies go unaudited",
		},
		{
			name: "pinned govulncheck",
			want: govulncheckInvocation,
			why:  "the target either skips the Go module or runs whatever govulncheck is on PATH",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Attributes checked: some recipe line contains tc.want
			if !slices.ContainsFunc(recipe, func(line string) bool {
				return strings.Contains(line, tc.want)
			}) {
				t.Errorf("Makefile `audit:` recipe = %q, want a line containing %q — otherwise %s",
					recipe, tc.want, tc.why)
			}
		})
	}
}

// TestAuditStaysOutOfMakeTest pins that `make test` does not depend on
// `audit`, whose result changes with the network and with advisories
// published after a commit. The `audit:` rule must exist, so the exclusion is
// not vacuously true. See scenario 2 in the file header.
func TestAuditStaysOutOfMakeTest(t *testing.T) {
	t.Parallel()

	if _, ok := makefileRecipe(readRepoFile(t, "Makefile", ""), "audit"); !ok {
		t.Fatal("Makefile has no line starting with `audit:`, so there is no audit target to keep out of `make test`")
	}
	// Attributes checked: `audit` is not a field of the prerequisite list
	if fields := makeTestPrereqs(t); slices.Contains(fields, "audit") {
		t.Errorf("Makefile `test:` prerequisites = %v, want them without audit — "+
			"a new advisory would turn `make test` (and so CI) red on an unchanged commit", fields)
	}
}

// TestAuditToolPinned pins that server/govulncheck.mod declares the
// govulncheck tool and requires its module at one tagged release. See
// scenario 3 in the file header.
func TestAuditToolPinned(t *testing.T) {
	t.Parallel()

	src := readRepoFile(t, "server/govulncheck.mod", "")
	tests := []struct {
		// name is the subtest name.
		name string
		// check reports what is wrong with src.
		check func(t *testing.T)
	}{
		{
			name: "tool directive",
			check: func(t *testing.T) {
				// Attributes checked: a `tool` directive names govulncheckTool
				if !slices.Contains(toolDirectives(src), govulncheckTool) {
					t.Errorf("server/govulncheck.mod has no `tool %s` directive", govulncheckTool)
				}
			},
		},
		{
			name: "exact require",
			check: func(t *testing.T) {
				// Attributes checked: a require of govulncheckModule whose version
				// matches exactGoVersion
				version := moduleVersion(src, govulncheckModule)
				if version == "" {
					t.Fatalf("server/govulncheck.mod does not require %s", govulncheckModule)
				}
				if !exactGoVersion.MatchString(version) {
					t.Errorf("server/govulncheck.mod requires %s %s, want an exact vX.Y.Z "+
						"release, not a pseudo-version or prerelease", govulncheckModule, version)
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

// TestAuditWorkflowTriggersOnScheduleAndManually pins that the audit runs on
// a cron schedule and on demand, and never on a push or pull request, where a
// new advisory would block unrelated work. See scenario 4 in the file header.
func TestAuditWorkflowTriggersOnScheduleAndManually(t *testing.T) {
	t.Parallel()

	triggers := workflowTriggers(t, loadWorkflow(t, auditWorkflowPath, auditWorkflowMissing).On)
	tests := []struct {
		// name is the subtest name.
		name string
		// check reports what is wrong with triggers.
		check func(t *testing.T)
	}{
		{
			name: "exactly schedule and workflow_dispatch",
			check: func(t *testing.T) {
				// Attributes checked: the sorted trigger names
				names := slices.Sorted(maps.Keys(triggers))
				if want := []string{"schedule", "workflow_dispatch"}; !slices.Equal(names, want) {
					t.Errorf("%s `on` = %v, want exactly %v", auditWorkflowPath, names, want)
				}
			},
		},
		{
			name: "schedule has a cron",
			check: func(t *testing.T) {
				// Attributes checked: schedule is a non-empty list, some entry has a
				// non-empty `cron`
				entries, ok := triggers["schedule"].([]any)
				if !ok || len(entries) == 0 {
					t.Fatalf("%s `on.schedule` = %v (%T), want a non-empty list of {cron: …}",
						auditWorkflowPath, triggers["schedule"], triggers["schedule"])
				}
				for _, entry := range entries {
					fields, _ := entry.(map[string]any)
					if cron, _ := fields["cron"].(string); strings.TrimSpace(cron) != "" {
						return
					}
				}
				t.Errorf("%s `on.schedule` = %v, want an entry with a non-empty cron", auditWorkflowPath, entries)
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

// TestAuditWorkflowGrantsReadOnlyContents pins that the audit workflow's token
// can read the repository and nothing else. See scenario 5 in the file header.
func TestAuditWorkflowGrantsReadOnlyContents(t *testing.T) {
	t.Parallel()

	checkWorkflowGrantsReadOnlyContents(t, loadWorkflow(t, auditWorkflowPath, auditWorkflowMissing), auditWorkflowPath)
}

// TestAuditWorkflowPinsActionsToCommitSHAs pins that no audit step follows a
// tag or branch that can be moved under it. See scenario 6 in the file header.
func TestAuditWorkflowPinsActionsToCommitSHAs(t *testing.T) {
	t.Parallel()

	checkWorkflowPinsActionsToCommitSHAs(t, loadWorkflow(t, auditWorkflowPath, auditWorkflowMissing), auditWorkflowPath)
}

// TestAuditWorkflowRunsOnGitHubHostedUbuntu pins that every audit job runs
// directly on a GitHub-hosted Ubuntu runner. See scenario 7 in the file
// header.
func TestAuditWorkflowRunsOnGitHubHostedUbuntu(t *testing.T) {
	t.Parallel()

	checkWorkflowRunsOnGitHubHostedUbuntu(t, loadWorkflow(t, auditWorkflowPath, auditWorkflowMissing), auditWorkflowPath,
		", want it to run on the runner itself")
}

// TestAuditWorkflowMatchesTheLocalBuild pins that the audit workflow neither
// overrides CGO_ENABLED nor lets a failing audit pass the run. See scenario 8
// in the file header.
func TestAuditWorkflowMatchesTheLocalBuild(t *testing.T) {
	t.Parallel()

	// why ends a continue-on-error failure, for a job and a step alike.
	const why = "a failing audit must fail the run"
	checkWorkflowMatchesTheLocalBuild(t, loadWorkflow(t, auditWorkflowPath, auditWorkflowMissing), auditWorkflowPath, why, why)
}

// TestAuditWorkflowRunsMakeAudit pins that the workflow runs the Makefile's
// own target, with the Go toolchain the server module declares set up first.
// See scenario 9 in the file header.
func TestAuditWorkflowRunsMakeAudit(t *testing.T) {
	t.Parallel()

	wf := loadWorkflow(t, auditWorkflowPath, auditWorkflowMissing)
	// Attributes checked: the job id and index of the step whose trimmed run is
	// `make audit`, then the uses and with.go-version-file of the steps before it
	id, audit := workflowRunStep(t, wf, auditWorkflowPath, "make audit")
	for _, step := range wf.Jobs[id].Steps[:audit] {
		if !strings.HasPrefix(step.Uses, "actions/setup-go@") {
			continue
		}
		if got := fmt.Sprint(step.With["go-version-file"]); got != "server/go.mod" {
			t.Errorf("%s job %s: %s with.go-version-file = %q, want %q",
				auditWorkflowPath, id, step.label(), got, "server/go.mod")
		}
		return
	}
	t.Errorf("%s job %s has no actions/setup-go@ step before `make audit` at step %d — "+
		"govulncheck runs under the go command, which must be the version server/go.mod declares",
		auditWorkflowPath, id, audit)
}

// TestAuditWorkflowJobsKeepReadOnlyContents pins that no audit job widens the
// token the top-level permissions block narrows. See scenario 11 in the file
// header.
func TestAuditWorkflowJobsKeepReadOnlyContents(t *testing.T) {
	t.Parallel()

	// Attributes checked: each job's Permissions, through jobPermissionsOK
	checkWorkflowJobPermissions(t, loadWorkflow(t, auditWorkflowPath, auditWorkflowMissing), auditWorkflowPath)
}

// makeLogicalLines joins recipe's backslash-continued lines into the logical
// lines make hands to one shell each, dropping each line's leading tab and
// trailing continuation backslash and collapsing every run of whitespace to a
// single space. A continuation on the last line still closes a logical line.
func makeLogicalLines(recipe []string) []string {
	var logical, pending []string
	for _, line := range recipe {
		body, continued := strings.CutSuffix(strings.TrimRight(line, " \t"), `\`)
		pending = append(pending, body)
		if !continued {
			logical = append(logical, strings.Join(strings.Fields(strings.Join(pending, " ")), " "))
			pending = nil
		}
	}
	if pending != nil {
		logical = append(logical, strings.Join(strings.Fields(strings.Join(pending, " ")), " "))
	}
	return logical
}

// auditRecipeProblem returns why recipe, the tab-indented lines of an
// `audit:` rule, would let one failing audit skip the other or let a failure
// pass, or "" when it would not. The accepted shape is one logical line
// (makeLogicalLines) whose `;`-separated commands are, in order: `failed=0`,
// npmAuditInvocation then govulncheckInvocation each as its own command ending
// in `|| failed=1`, and finally `exit $$failed`. A leading make prefix (`@`,
// `-` or `+`) on the first command and spacing around `||` are ignored.
func auditRecipeProblem(recipe []string) string {
	var line string
	for _, candidate := range makeLogicalLines(recipe) {
		if strings.Contains(candidate, npmAuditInvocation) {
			line = candidate
			break
		}
	}
	if line == "" {
		return "no recipe line runs " + npmAuditInvocation
	}
	if !strings.Contains(line, govulncheckInvocation) {
		return "npm audit and govulncheck do not share one shell, so the first failure stops make before the second runs"
	}
	var commands []string
	for _, command := range strings.Split(line, ";") {
		if command = strings.TrimSpace(command); command != "" {
			commands = append(commands, command)
		}
	}
	commands[0] = strings.TrimLeft(commands[0], "@-+ ")
	recordsFailure := func(command string) bool {
		return strings.HasSuffix(strings.ReplaceAll(command, " ", ""), "||failed=1")
	}
	npm := slices.IndexFunc(commands, func(c string) bool { return strings.Contains(c, npmAuditInvocation) })
	gov := slices.IndexFunc(commands, func(c string) bool { return strings.Contains(c, govulncheckInvocation) })
	switch {
	case npm == gov:
		return "npm audit and govulncheck are one command, so a failing npm audit can skip govulncheck"
	case !recordsFailure(commands[npm]):
		return "npm audit is not followed by `|| failed=1`: " + commands[npm]
	case !recordsFailure(commands[gov]):
		return "govulncheck is not followed by `|| failed=1`: " + commands[gov]
	case !slices.Contains(commands[:min(npm, gov)], "failed=0"):
		return "no `failed=0` before the audits, so `exit $$failed` can inherit a stale or empty value"
	case commands[len(commands)-1] != "exit $$failed":
		return "the recipe does not end with `exit $$failed`, so a recorded failure never fails make: " +
			commands[len(commands)-1]
	}
	return ""
}

// TestAuditTargetRunsBothAuditsBeforeFailing pins that the real `audit:`
// recipe runs govulncheck even when npm audit fails, and still exits non-zero
// if either did. See scenario 10a in the file header.
func TestAuditTargetRunsBothAuditsBeforeFailing(t *testing.T) {
	t.Parallel()

	recipe, ok := makefileRecipe(readRepoFile(t, "Makefile", ""), "audit")
	if !ok {
		t.Fatal("Makefile has no line starting with `audit:`")
	}
	// Attributes checked: auditRecipeProblem(recipe)
	if problem := auditRecipeProblem(recipe); problem != "" {
		t.Errorf("Makefile `audit:` recipe = %q: %s", recipe, problem)
	}
}

// TestAuditRecipeProblem pins the rule scenario 10a applies, on literal
// recipes, so each way of losing a finding is shown to be caught. See
// scenario 10b in the file header.
func TestAuditRecipeProblem(t *testing.T) {
	t.Parallel()

	const (
		// npm is the npm audit command as the real recipe spells it.
		npm = "$(NPM) audit --audit-level=moderate"
		// gov is the govulncheck command as the real recipe spells it.
		gov = "$(GO) -C $(SERVER_DIR) tool -modfile=govulncheck.mod govulncheck ./..."
	)
	tests := []struct {
		// name is the subtest name.
		name string
		// recipe is the rule's tab-indented lines.
		recipe []string
		// want is a fragment of the returned problem, or "" for none.
		want string
	}{
		{
			name: "one shell, each failure recorded, exit at the end",
			recipe: []string{
				"\t@failed=0; \\",
				"\t" + npm + " || failed=1; \\",
				"\t" + gov + " || failed=1; \\",
				"\texit $$failed",
			},
		},
		{
			name: "same shape with uneven spacing",
			recipe: []string{
				"\t@failed=0 ;\\",
				"\t  " + npm + "   ||failed=1 ;   \\  ",
				"\t" + gov + "\t|| failed=1;\\",
				"\t  exit   $$failed ; ",
			},
		},
		{
			name:   "each audit on its own bare line",
			recipe: []string{"\t" + npm, "\t" + gov},
			want:   "do not share one shell",
		},
		{
			name: "failures recorded but in separate shells",
			recipe: []string{
				"\t@failed=0",
				"\t" + npm + " || failed=1",
				"\t" + gov + " || failed=1",
				"\texit $$failed",
			},
			want: "do not share one shell",
		},
		{
			name: "npm audit without || failed=1",
			recipe: []string{
				"\t@failed=0; \\",
				"\t" + npm + "; \\",
				"\t" + gov + " || failed=1; \\",
				"\texit $$failed",
			},
			want: "npm audit is not followed",
		},
		{
			name: "govulncheck without || failed=1",
			recipe: []string{
				"\t@failed=0; \\",
				"\t" + npm + " || failed=1; \\",
				"\t" + gov + "; \\",
				"\texit $$failed",
			},
			want: "govulncheck is not followed",
		},
		{
			name: "both chained with && in one command",
			recipe: []string{
				"\t@failed=0; \\",
				"\t" + npm + " && " + gov + " || failed=1; \\",
				"\texit $$failed",
			},
			want: "are one command",
		},
		{
			name: "|| true swallows the failure",
			recipe: []string{
				"\t@failed=0; \\",
				"\t" + npm + " || true; \\",
				"\t" + gov + " || failed=1; \\",
				"\texit $$failed",
			},
			want: "npm audit is not followed",
		},
		{
			name: "no failed=0 before the audits",
			recipe: []string{
				"\t@" + npm + " || failed=1; \\",
				"\t" + gov + " || failed=1; \\",
				"\texit $$failed",
			},
			want: "no `failed=0`",
		},
		{
			name: "no exit at the end",
			recipe: []string{
				"\t@failed=0; \\",
				"\t" + npm + " || failed=1; \\",
				"\t" + gov + " || failed=1",
			},
			want: "does not end with `exit $$failed`",
		},
		{
			name: "a command after the exit",
			recipe: []string{
				"\t@failed=0; \\",
				"\t" + npm + " || failed=1; \\",
				"\t" + gov + " || failed=1; \\",
				"\texit $$failed; \\",
				"\techo done",
			},
			want: "does not end with `exit $$failed`",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Attributes checked: auditRecipeProblem(tt.recipe) is "" or contains
			// tt.want
			got := auditRecipeProblem(tt.recipe)
			if tt.want == "" && got != "" || tt.want != "" && !strings.Contains(got, tt.want) {
				t.Errorf("auditRecipeProblem(%q) = %q, want a problem containing %q (\"\" for none)",
					tt.recipe, got, tt.want)
			}
		})
	}
}

// goModDirective returns the value of the first line of gomod whose first
// field is name (for example "go" or "toolchain"), or "" if there is none.
// It reads only single-token directives, which is all `go` and `toolchain`
// ever are.
func goModDirective(gomod, name string) string {
	for _, fields := range goModLines(gomod) {
		if fields[0] == name && len(fields) == 2 {
			return fields[1]
		}
	}
	return ""
}

// toolModfileGoLineProblem returns why modfile's `go` line could make the go
// command switch away from the toolchain setup-go installs from gomod, or ""
// when it cannot. GOTOOLCHAIN=auto switches only when a `go` line is above the
// running toolchain, and setup-go installs gomod's `toolchain` directive,
// falling back to its `go` line. The comparison has to be against that
// toolchain and not against gomod's `go` line, because go/version sorts
// go1.26.0 above go1.26.
func toolModfileGoLineProblem(modfile, gomod string) string {
	toolchain := goModDirective(gomod, "toolchain")
	if toolchain == "" {
		if goLine := goModDirective(gomod, "go"); goLine != "" {
			toolchain = "go" + goLine
		}
	}
	if !version.IsValid(toolchain) {
		return fmt.Sprintf("go.mod names no valid toolchain or go directive (got %q)", toolchain)
	}
	goLine := goModDirective(modfile, "go")
	if goLine == "" {
		return "the tool modfile has no go directive"
	}
	if !version.IsValid("go" + goLine) {
		return fmt.Sprintf("the tool modfile's go directive %q is not a valid Go version", goLine)
	}
	if version.Compare("go"+goLine, toolchain) > 0 {
		return fmt.Sprintf("the tool modfile says go %s, above the %s toolchain, so GOTOOLCHAIN=auto would switch toolchains", goLine, toolchain)
	}
	return ""
}

// TestToolModfilesGoLineWithinToolchain pins that each tool modfile's `go`
// line is no newer than the toolchain setup-go installs from server/go.mod.
// See scenario 12a in the file header.
func TestToolModfilesGoLineWithinToolchain(t *testing.T) {
	t.Parallel()

	gomod := readRepoFile(t, "server/go.mod", "")
	tests := []struct {
		// name is the subtest name.
		name string
		// path is the tool modfile, relative to the repository root.
		path string
	}{
		{name: "govulncheck", path: "server/govulncheck.mod"},
		{name: "golangci-lint", path: "server/golangci-lint.mod"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Attributes checked: toolModfileGoLineProblem(modfile, gomod)
			if problem := toolModfileGoLineProblem(readRepoFile(t, tc.path, ""), gomod); problem != "" {
				t.Errorf("%s: %s — setup-go installs only the toolchain server/go.mod names", tc.path, problem)
			}
		})
	}
}

// TestToolModfileGoLineProblem pins the rule scenario 12a applies, on literal
// files, so both an accepted and each rejected shape are shown. See scenario
// 12b in the file header.
func TestToolModfileGoLineProblem(t *testing.T) {
	t.Parallel()

	const (
		// withToolchain is a go.mod shaped like the real one: a language
		// version and a newer patch toolchain.
		withToolchain = "module example.com/m\n\ngo 1.26\n\ntoolchain go1.26.11\n"
		// goLineOnly is a go.mod with no toolchain directive, so its go line is
		// the toolchain.
		goLineOnly = "module example.com/m\n\ngo 1.26\n"
		// neither is a go.mod with no go and no toolchain directive.
		neither = "module example.com/m\n"
	)
	tests := []struct {
		// name is the subtest name.
		name string
		// modfile is the tool modfile's text.
		modfile string
		// gomod is server/go.mod's text.
		gomod string
		// wantProblem says whether a non-empty problem is expected.
		wantProblem bool
	}{
		{
			name:    "go line below the toolchain",
			modfile: "module example.com/tool\n\ngo 1.26.0\n",
			gomod:   withToolchain,
		},
		{
			name:        "newer patch than the toolchain",
			modfile:     "module example.com/tool\n\ngo 1.26.12\n",
			gomod:       withToolchain,
			wantProblem: true,
		},
		{
			name:        "newer minor than the toolchain",
			modfile:     "module example.com/tool\n\ngo 1.27\n",
			gomod:       withToolchain,
			wantProblem: true,
		},
		{
			name:    "equal to the go line when there is no toolchain",
			modfile: "module example.com/tool\n\ngo 1.26\n",
			gomod:   goLineOnly,
		},
		{
			name:        "newer patch than the go line when there is no toolchain",
			modfile:     "module example.com/tool\n\ngo 1.26.1\n",
			gomod:       goLineOnly,
			wantProblem: true,
		},
		{
			name:        "modfile without a go line",
			modfile:     "module example.com/tool\n",
			gomod:       withToolchain,
			wantProblem: true,
		},
		{
			name:        "modfile go line is not a valid version",
			modfile:     "module example.com/tool\n\ngo latest\n",
			gomod:       withToolchain,
			wantProblem: true,
		},
		{
			name:        "go.mod with neither directive",
			modfile:     "module example.com/tool\n\ngo 1.26.0\n",
			gomod:       neither,
			wantProblem: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Attributes checked: whether toolModfileGoLineProblem(tt.modfile,
			// tt.gomod) is non-empty
			got := toolModfileGoLineProblem(tt.modfile, tt.gomod)
			if (got != "") != tt.wantProblem {
				t.Errorf("toolModfileGoLineProblem(%q, %q) = %q, want a problem: %t",
					tt.modfile, tt.gomod, got, tt.wantProblem)
			}
		})
	}
}
