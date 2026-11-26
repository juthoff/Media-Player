// Tests for the GitHub Actions workflow at .github/workflows/ci.yml — the one
// place `make test` runs on every push and pull request (issue #16), so a red
// test suite is visible on a branch before it reaches main.
//
// Placement note, same as makefile_cgo_test.go's: this sits at the server
// module's root rather than in an internal package because its subject is a
// repository-level build file, not server behaviour, and the server module is
// the only Go module `make test` runs. It reaches outside the module for the
// workflow under test through makefileRoot, which skips (loudly) if the module
// was extracted without the surrounding repository. Once the repository root
// is found, a missing workflow file is a failure, not a skip.
//
// The workflow is parsed with gopkg.in/yaml.v3. The YAML 1.1 gotcha — `on`
// read as the boolean true — does not apply: yaml.v3 keeps `on` as the string
// key "on" when decoding into a string-keyed map or a tagged struct field.
//
// Scenarios:
//  1. Triggers — checks: `on` names both `push` and `pull_request`, and
//     neither carries a `branches` or `branches-ignore` filter, so every push
//     to every branch and every pull request runs the suite
//  2. The suite itself — checks: some step's `run`, trimmed, is exactly
//     `make test`, the repository's one test entrypoint
//  3. Node dependencies — checks: a step whose trimmed `run` is `npm ci` sits
//     in the same job as, and at a lower index than, the `make test` step
//     (`make test` runs the web workspace's tests, which need node_modules)
//  4. Go toolchain — checks: at least one step uses `actions/setup-go@…`, and
//     every such step in every job has `with.go-version-file` equal to
//     `server/go.mod`, so CI builds with the Go version the module declares
//     rather than a second copy of it
//  5. Node toolchain — checks: at least one step uses `actions/setup-node@…`,
//     and every such step in every job has `with.node-version` equal to 22, as
//     a string or an integer
//  6. ffmpeg — checks: a step whose `run` contains both `apt-get install` and
//     `ffmpeg` sits in the same job as, and at a lower index than, the
//     `make test` step, so the media tests that shell out to ffprobe/ffmpeg
//     run instead of skipping on an absent binary
//  7. Runner — checks: no job has a `container` key, and every job's
//     `runs-on` is a string starting with `ubuntu-`; GitHub-hosted runners run
//     as a non-root user, so the os.Geteuid() == 0 skip guards in the media
//     and scanner tests do not silently skip their permission cases
//  8. Supply chain — checks: top-level `permissions` is exactly
//     {contents: read}, and every step's `uses` is `owner/repo[/path]@` plus a
//     40-character lowercase hex commit SHA, never a movable tag or branch
//  9. Fidelity to the local build — checks: no `env` map at workflow, job or
//     step level sets CGO_ENABLED (the Makefile forces it to 0 and CI must not
//     second-guess that), and no job or step carries `continue-on-error`, so a
//     failing step always fails the run
//  10. The add-on image (issue #715), in two parts:
//     10a. Build — checks: some job has a step whose trimmed `run` is exactly
//     `make addon-image`, so the Home Assistant add-on image the Makefile
//     defines is built on every push and pull request
//     10b. Prerequisites — checks: in the job that runs `make addon-image`, at
//     a lower step index: a step whose `uses` starts with
//     `docker/setup-qemu-action@`, whose `with.platforms` (a comma-separated
//     string) lists `arm64` or `linux/arm64`, and whose `with.image` ends in
//     `@sha256:` plus 64 lowercase hex digits (the binfmt image pinned by
//     digest, never a movable tag), and whose `with.cache-image` is present
//     and false (a cached binfmt image is restored without its digest being
//     re-checked, so the pin would hold only on the first run); a step whose
//     trimmed `run` is `npm ci`;
//     and a step whose `uses` starts with `actions/setup-go@`
//  11. The multi-arch dev image (issue #14), in three parts:
//     11a. Build — checks: some job has a step whose trimmed `run` is exactly
//     `make image` (so `make addon-image` does not count), building the
//     linux/arm64 + linux/amd64 image from deploy/image/
//     11b. Prerequisites — checks: in the job that runs `make image`, at a
//     lower step index: a `docker/setup-qemu-action@` step held to 10b's
//     platforms, digest and cache-image rules; a step whose `uses` starts
//     with `docker/setup-buildx-action@` and whose `with.driver-opts` (a
//     string; newline-separated entries, each trimmed, blanks dropped) has
//     exactly one `image=` entry, naming `moby/buildkit@…` or
//     `docker.io/moby/buildkit@…` and ending in `@sha256:` plus 64 lowercase
//     hex digits (the BuildKit image the docker-container builder pulls,
//     pinned by digest, never a movable tag), and which sets no `driver`
//     other than docker-container, no `endpoint` and no `version`, any of
//     which would get around that pin (enforced through
//     ciBuildxBuilderProblems, issue #905); steps whose `uses` start with
//     `actions/setup-go@` and `actions/setup-node@`; and a step whose trimmed
//     `run` is `npm ci`
//     11c. The builder rule itself — checks: ciBuildxBuilderProblems on
//     literal step YAML returns no problem for an absent `driver`, for
//     `driver: docker-container` and for `driver-opts` alone, and one problem
//     naming the input for `driver: docker`, `driver: remote`, an `endpoint`
//     (an empty string included) and a `version` (latest or a pinned tag),
//     one per input when several are set; input names match ignoring case,
//     as the runner matches them (`Driver: docker` is flagged)
//  12. Job-level permissions, in two parts:
//     12a. The workflow — checks: every job's `permissions` key is absent or
//     exactly {contents: read}, so no job widens the token scenario 8's
//     top-level block narrows (a job-level block replaces the top-level one
//     for that job, it does not intersect with it)
//     12b. The rule itself — checks: ciJobPermissionsOK on literal job YAML
//     accepts an absent key and {contents: read}, and rejects write-all,
//     read-all, {contents: write}, {contents: read} plus a second scope, and
//     an empty map
//  13. Generated trees (issue #36) — checks: some job has a step whose
//     trimmed `run` is exactly `make check-generated`, and in that job, at a
//     lower step index, steps whose `uses` start with `actions/setup-go@` and
//     `actions/setup-node@` and a step whose trimmed `run` is `npm ci` (the
//     regeneration needs both toolchains and the workspace's
//     openapi-typescript), so a contract change committed without its
//     regenerated trees fails the run
//  14. The race detector on Linux (issue #699), in four parts:
//     14a. Run — checks: some job has a step whose trimmed `run` is exactly
//     `make test-race` (so `make test` does not count)
//     14b. Prerequisites — checks: in the job that runs `make test-race`, at a
//     lower step index: steps whose `uses` start with `actions/setup-go@` and
//     `actions/setup-node@`, a step whose trimmed `run` contains both
//     `apt-get install` and `ffmpeg`, and a step whose trimmed `run` is
//     `npm ci`, so the race run executes the same Go suite as `make test`
//     instead of skipping the media and node_modules-dependent tests
//     14c. Timeout — checks: that job's `timeout-minutes` decodes as an integer
//     of at least 40: the Makefile's `go test -timeout 30m` plus 10 minutes for
//     the setup and compile that timeout does not count, so go test's own
//     timeout panic and its goroutine dump fire before GitHub kills the job
//     14d. Separation — checks: the job that runs `make test-race` is not the
//     job that runs `make test`, so the race run sits in a parallel job and
//     leaves the gate's wall-clock time unchanged
//  15. The static arm64 cross-build (issue #700), in two parts:
//     15a. Job — checks: some job has a step whose trimmed `run` is exactly
//     `make addon-image`, which builds the add-on from the linux/arm64
//     cross-build (the `image` job reaches it too, through image-context)
//     15b. Chain — checks: `make -n DOCKER=docker addon-image` prints a line
//     whose fields contain `build`, `GOOS=linux` and `GOARCH=arm64` and whose
//     `-o` operand ends in `/mediaserver-linux-arm64`, so addon-image still
//     reaches build-linux-arm64 through addon-context and the CI job keeps
//     proving the static arm64 cross-build the add-on ships
//  16. The container browser playback check (issue #902), in three parts:
//     16a. Job — checks: some step's trimmed `run` is exactly
//     `make test-playback`, and the job holding it has the id `playback`
//     16b. Prerequisites — checks: in that job, at a lower step index, steps
//     whose `uses` start with `actions/setup-go@` and `actions/setup-node@`
//     and a step whose trimmed `run` is `npm ci` (the check builds the dev
//     image's binaries and drives Chrome through the web workspace's
//     Playwright)
//     16c. Separation — checks: the job that runs `make test-playback` is not
//     the job that runs `make test`, so a browser and a container never sit
//     on the gate's path
//  17. The Go module cache key (issue #907), in two parts:
//     17a. The entries rule — checks: ciCacheDependencyPaths on literal step
//     YAML returns the `with.cache-dependency-path` string split on newlines,
//     each entry trimmed and blank lines dropped: one entry for a single-line
//     string, both in order for a `|` block of two lines, and none for an
//     absent key or a non-string value (a YAML list)
//     17b. The workflow — checks: in the job that runs `make test`, at least
//     one step's `uses` starts with `actions/setup-go@`, and every such step's
//     cache-dependency-path entries contain both `server/go.sum` and
//     `server/golangci-lint.sum`, so a golangci-lint bump (`make lint-go` runs
//     inside `make test` from the pinned tool modfile) changes the cache key
//     instead of restoring a stale module cache
//
// Scenarios 7, 8 and 9 run through checkWorkflowRunsOnGitHubHostedUbuntu,
// checkWorkflowGrantsReadOnlyContents, checkWorkflowPinsActionsToCommitSHAs
// and checkWorkflowMatchesTheLocalBuild, which audit_test.go applies to
// audit.yml as well (issue #1001). Each takes the workflow's path for its
// failure messages and, where the two files differ, that workflow's reason.
package server_test

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// ciWorkflowPath is the workflow file under test, relative to the repository
// root makefileRoot finds.
const ciWorkflowPath = ".github/workflows/ci.yml"

// ciPinnedUses matches a `uses` value pinned to a full commit SHA: an
// owner/repo pair, an optional path inside that repository (as in
// github/codeql-action/init), then `@` and exactly 40 lowercase hex digits.
var ciPinnedUses = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+(/[A-Za-z0-9_./-]+)?@[0-9a-f]{40}$`)

// ciPinnedImage matches a container image reference that ends in a sha256
// digest — `@sha256:` and exactly 64 lowercase hex digits — so the image
// cannot move under the workflow the way a tag such as :latest can.
var ciPinnedImage = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)

// ciPinnedBuildkit matches the whole value of a setup-buildx `image=` driver
// option: moby/buildkit, bare or under docker.io, pinned by sha256 digest.
// It is anchored at both ends, so a comma-separated second option smuggled
// into the same line — buildx parses each driver option as CSV — never passes.
var ciPinnedBuildkit = regexp.MustCompile(`^(docker\.io/)?moby/buildkit@sha256:[0-9a-f]{64}$`)

// ciWorkflow is the subset of a GitHub Actions workflow document these tests
// read.
type ciWorkflow struct {
	// On is the `on` trigger block, kept untyped because GitHub accepts a
	// single event name, a list of names, or a map of name to filter.
	On any `yaml:"on"`
	// Permissions is the top-level `permissions` block, untyped because
	// GitHub accepts both a map and the shorthand strings read-all/write-all.
	Permissions any `yaml:"permissions"`
	// Env is the workflow-level `env` map.
	Env map[string]any `yaml:"env"`
	// Jobs maps each job id to its definition.
	Jobs map[string]ciJob `yaml:"jobs"`
}

// ciJob is the subset of one workflow job these tests read.
type ciJob struct {
	// RunsOn is the job's `runs-on`, untyped because GitHub accepts a label
	// string, a list of labels, or a group/labels map.
	RunsOn any `yaml:"runs-on"`
	// Permissions is the job's `permissions` block, untyped for the same
	// reason as ciWorkflow.Permissions; nil when the key is absent.
	Permissions any `yaml:"permissions"`
	// TimeoutMinutes is the job's `timeout-minutes`, untyped because GitHub
	// also accepts an expression string; nil when the key is absent, an int
	// when it is a plain integer.
	TimeoutMinutes any `yaml:"timeout-minutes"`
	// Container is the job's `container` key as a raw node; a non-zero Kind
	// means the key is present, even with a null value.
	Container yaml.Node `yaml:"container"`
	// ContinueOnError is the job's `continue-on-error` key as a raw node; a
	// non-zero Kind means the key is present.
	ContinueOnError yaml.Node `yaml:"continue-on-error"`
	// Env is the job-level `env` map.
	Env map[string]any `yaml:"env"`
	// Steps are the job's steps in execution order.
	Steps []ciStep `yaml:"steps"`
}

// ciStep is the subset of one job step these tests read.
type ciStep struct {
	// Name is the step's display name, used only in failure messages.
	Name string `yaml:"name"`
	// Uses is the action reference, empty for a `run` step.
	Uses string `yaml:"uses"`
	// Run is the shell script, empty for a `uses` step.
	Run string `yaml:"run"`
	// With holds the action inputs of a `uses` step.
	With map[string]any `yaml:"with"`
	// Env is the step-level `env` map.
	Env map[string]any `yaml:"env"`
	// ContinueOnError is the step's `continue-on-error` key as a raw node; a
	// non-zero Kind means the key is present.
	ContinueOnError yaml.Node `yaml:"continue-on-error"`
}

// label renders a step for a failure message: its name if it has one,
// otherwise its `uses` or `run`.
func (s ciStep) label() string {
	switch {
	case s.Name != "":
		return s.Name
	case s.Uses != "":
		return "uses " + s.Uses
	default:
		return "run " + strings.TrimSpace(s.Run)
	}
}

// loadWorkflow reads and parses the workflow at rel, a slash-separated path
// relative to the repository root makefileRoot finds, failing the test if the
// file is missing or is not a YAML document with at least one job. missing is
// appended to the failure message when the file cannot be read, naming what
// the workflow is for.
func loadWorkflow(t *testing.T, rel, missing string) ciWorkflow {
	t.Helper()

	var wf ciWorkflow
	if err := yaml.Unmarshal([]byte(readRepoFile(t, rel, missing)), &wf); err != nil {
		t.Fatalf("parse %s: %v", rel, err)
	}
	if len(wf.Jobs) == 0 {
		t.Fatalf("%s defines no jobs", rel)
	}
	return wf
}

// loadCIWorkflow reads and parses the workflow under test through
// loadWorkflow, keeping issue #16's explanation for a missing file.
func loadCIWorkflow(t *testing.T) ciWorkflow {
	t.Helper()

	return loadWorkflow(t, ciWorkflowPath,
		"issue #16 needs a workflow there that runs `make test` on every push and pull request")
}

// sortedJobIDs returns the workflow's job ids in a stable order, so failure
// messages and iteration do not depend on map order.
func sortedJobIDs(wf ciWorkflow) []string {
	ids := make([]string, 0, len(wf.Jobs))
	for id := range wf.Jobs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// ciTriggers normalises the `on` block into a map from event name to that
// event's configuration (nil when the event is listed without any).
func ciTriggers(t *testing.T, on any) map[string]any {
	t.Helper()

	triggers := map[string]any{}
	switch v := on.(type) {
	case string:
		triggers[v] = nil
	case []any:
		for _, event := range v {
			triggers[fmt.Sprint(event)] = nil
		}
	case map[string]any:
		for event, config := range v {
			triggers[event] = config
		}
	default:
		t.Fatalf("workflow `on` is %T (%v), want an event name, a list or a map", on, on)
	}
	return triggers
}

// ciRunStep finds the first step, in sorted job order, of wf (the workflow at
// rel, named in the failure message) whose trimmed `run` is exactly cmd,
// failing the test if no job has one, and returns its job id and step index.
func ciRunStep(t *testing.T, wf ciWorkflow, rel, cmd string) (string, int) {
	t.Helper()

	for _, id := range sortedJobIDs(wf) {
		for i, step := range wf.Jobs[id].Steps {
			if strings.TrimSpace(step.Run) == cmd {
				return id, i
			}
		}
	}
	t.Fatalf("%s: no step has `run: %s`", rel, cmd)
	return "", 0
}

// ciMakeTestStep finds the step of the CI workflow whose trimmed `run` is
// exactly `make test`, failing the test if no job has one, and returns its job
// id and step index.
func ciMakeTestStep(t *testing.T, wf ciWorkflow) (string, int) {
	t.Helper()

	return ciRunStep(t, wf, ciWorkflowPath, "make test")
}

// ciJobPermissionsOK reports whether perms, a job's decoded `permissions`
// value, leaves the token no wider than read-only contents: either the key is
// absent (nil, so the top-level block applies) or it is exactly
// {contents: read}.
func ciJobPermissionsOK(perms any) bool {
	if perms == nil {
		return true
	}
	m, ok := perms.(map[string]any)
	return ok && len(m) == 1 && m["contents"] == "read"
}

// ciCheckJobPermissions fails the test once for every job of wf, the workflow
// at rel, whose `permissions` block ciJobPermissionsOK rejects.
func ciCheckJobPermissions(t *testing.T, wf ciWorkflow, rel string) {
	t.Helper()

	for _, id := range sortedJobIDs(wf) {
		if perms := wf.Jobs[id].Permissions; !ciJobPermissionsOK(perms) {
			t.Errorf("%s job %s permissions = %v (%T), want the key absent or exactly {contents: read} — "+
				"a job-level block replaces the top-level one, so anything else widens that job's token",
				rel, id, perms, perms)
		}
	}
}

// checkWorkflowGrantsReadOnlyContents fails the test unless the top-level
// `permissions` block of wf, the workflow at rel, is exactly {contents: read},
// so the workflow token can read the repository and nothing else.
func checkWorkflowGrantsReadOnlyContents(t *testing.T, wf ciWorkflow, rel string) {
	t.Helper()

	// Attributes checked: permissions is a map with the single entry contents: read
	perms, ok := wf.Permissions.(map[string]any)
	if !ok {
		t.Fatalf("%s top-level permissions = %v (%T), want exactly {contents: read}", rel, wf.Permissions, wf.Permissions)
	}
	if len(perms) != 1 || perms["contents"] != "read" {
		t.Errorf("%s top-level permissions = %v, want exactly map[contents:read]", rel, perms)
	}
}

// checkWorkflowPinsActionsToCommitSHAs runs one subtest per job of wf, the
// workflow at rel, failing it for every step whose `uses` does not match
// ciPinnedUses, so no step follows a tag or branch that can be moved under it.
func checkWorkflowPinsActionsToCommitSHAs(t *testing.T, wf ciWorkflow, rel string) {
	t.Helper()

	for _, id := range sortedJobIDs(wf) {
		t.Run(id, func(t *testing.T) {
			// Attributes checked: each non-empty step.Uses matches ciPinnedUses
			for i, step := range wf.Jobs[id].Steps {
				if step.Uses != "" && !ciPinnedUses.MatchString(step.Uses) {
					t.Errorf("%s job %s step %d: uses %q, want owner/repo@<40 lowercase hex commit SHA>",
						rel, id, i, step.Uses)
				}
			}
		})
	}
}

// checkWorkflowRunsOnGitHubHostedUbuntu runs one subtest per job of wf, the
// workflow at rel, failing it when the job has a `container` key or a
// `runs-on` that is not a string starting with `ubuntu-`. containerWhy follows
// the job id in the container failure, saying why that workflow must not use
// one.
func checkWorkflowRunsOnGitHubHostedUbuntu(t *testing.T, wf ciWorkflow, rel, containerWhy string) {
	t.Helper()

	for _, id := range sortedJobIDs(wf) {
		t.Run(id, func(t *testing.T) {
			// Attributes checked: job.Container absent, job.RunsOn a string with
			// prefix ubuntu-
			job := wf.Jobs[id]
			if job.Container.Kind != 0 {
				t.Errorf("%s job %s has a `container` key%s", rel, id, containerWhy)
			}
			runsOn, ok := job.RunsOn.(string)
			if !ok || !strings.HasPrefix(runsOn, "ubuntu-") {
				t.Errorf("%s job %s runs-on = %v (%T), want a string starting with ubuntu-",
					rel, id, job.RunsOn, job.RunsOn)
			}
		})
	}
}

// checkWorkflowMatchesTheLocalBuild fails the test when wf, the workflow at
// rel, sets CGO_ENABLED in its workflow, job or step `env` (the Makefile owns
// that value), or when a job or step carries `continue-on-error`. It runs a
// "workflow env" subtest and one "job <id>" subtest per job. jobWhy and
// stepWhy end the continue-on-error failure for a job and a step, saying what
// a failure there must do.
func checkWorkflowMatchesTheLocalBuild(t *testing.T, wf ciWorkflow, rel, jobWhy, stepWhy string) {
	t.Helper()

	t.Run("workflow env", func(t *testing.T) {
		// Attributes checked: wf.Env has no CGO_ENABLED key
		if _, ok := wf.Env["CGO_ENABLED"]; ok {
			t.Errorf("%s workflow env sets CGO_ENABLED; the Makefile owns that value", rel)
		}
	})
	for _, id := range sortedJobIDs(wf) {
		t.Run("job "+id, func(t *testing.T) {
			// Attributes checked: job and step Env have no CGO_ENABLED key, job and
			// step ContinueOnError absent
			job := wf.Jobs[id]
			if _, ok := job.Env["CGO_ENABLED"]; ok {
				t.Errorf("%s job %s env sets CGO_ENABLED; the Makefile owns that value", rel, id)
			}
			if job.ContinueOnError.Kind != 0 {
				t.Errorf("%s job %s has continue-on-error; %s", rel, id, jobWhy)
			}
			for i, step := range job.Steps {
				if _, ok := step.Env["CGO_ENABLED"]; ok {
					t.Errorf("%s job %s step %d (%s) env sets CGO_ENABLED; the Makefile owns that value",
						rel, id, i, step.label())
				}
				if step.ContinueOnError.Kind != 0 {
					t.Errorf("%s job %s step %d (%s) has continue-on-error; %s", rel, id, i, step.label(), stepWhy)
				}
			}
		})
	}
}

// TestCIWorkflowTriggersOnEveryPushAndPullRequest pins scenario 1: both
// events are listed and neither is narrowed to some branches.
func TestCIWorkflowTriggersOnEveryPushAndPullRequest(t *testing.T) {
	t.Parallel()

	triggers := ciTriggers(t, loadCIWorkflow(t).On)
	for _, event := range []string{"push", "pull_request"} {
		t.Run(event, func(t *testing.T) {
			config, ok := triggers[event]
			if !ok {
				t.Fatalf("`on` does not list %s, so a %s does not run the suite", event, event)
			}
			filters, _ := config.(map[string]any)
			for _, key := range []string{"branches", "branches-ignore"} {
				if _, ok := filters[key]; ok {
					t.Errorf("`on.%s` has a %s filter (%v); the suite must run for every branch",
						event, key, filters[key])
				}
			}
		})
	}
}

// TestCIWorkflowRunsMakeTest pins scenario 2: the workflow runs the
// repository's own test entrypoint rather than a hand-rolled copy of it.
func TestCIWorkflowRunsMakeTest(t *testing.T) {
	t.Parallel()

	ciMakeTestStep(t, loadCIWorkflow(t))
}

// TestCIWorkflowPreparesTheRunnerBeforeMakeTest pins scenarios 3 and 6: each
// prerequisite step sits earlier in the job that runs `make test`.
func TestCIWorkflowPreparesTheRunnerBeforeMakeTest(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	jobID, makeTest := ciMakeTestStep(t, wf)
	steps := wf.Jobs[jobID].Steps

	tests := []struct {
		// name is the subtest name.
		name string
		// matches reports whether a step is the prerequisite.
		matches func(run string) bool
	}{
		{
			name:    "npm ci installs the workspace dependencies",
			matches: func(run string) bool { return run == "npm ci" },
		},
		{
			name: "apt-get installs ffmpeg",
			matches: func(run string) bool {
				return strings.Contains(run, "apt-get install") && strings.Contains(run, "ffmpeg")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for i, step := range steps {
				if tt.matches(strings.TrimSpace(step.Run)) {
					if i > makeTest {
						t.Errorf("job %s: step %d (%s) runs after `make test` at step %d",
							jobID, i, step.label(), makeTest)
					}
					return
				}
			}
			t.Errorf("job %s has no such step before `make test` at step %d", jobID, makeTest)
		})
	}
}

// TestCIWorkflowSetsUpToolchains pins scenarios 4 and 5: the Go and Node
// setup actions take the versions the repository builds with.
func TestCIWorkflowSetsUpToolchains(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)

	tests := []struct {
		// name is the subtest name.
		name string
		// action is the `uses` prefix, up to and including the `@`.
		action string
		// input is the `with` key under test.
		input string
		// want is the input's value, rendered with fmt.Sprint so the integer
		// 22 and the string "22" compare equal.
		want string
	}{
		{name: "setup-go reads server/go.mod", action: "actions/setup-go@", input: "go-version-file", want: "server/go.mod"},
		{name: "setup-node pins Node 22", action: "actions/setup-node@", input: "node-version", want: "22"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			found := 0
			for _, id := range sortedJobIDs(wf) {
				for i, step := range wf.Jobs[id].Steps {
					if !strings.HasPrefix(step.Uses, tt.action) {
						continue
					}
					found++
					value, ok := step.With[tt.input]
					if !ok {
						t.Errorf("job %s step %d: %s has no with.%s", id, i, step.Uses, tt.input)
						continue
					}
					if got := fmt.Sprint(value); got != tt.want {
						t.Errorf("job %s step %d: %s with.%s = %q, want %q", id, i, step.Uses, tt.input, got, tt.want)
					}
				}
			}
			if found == 0 {
				t.Errorf("no step uses %s…", tt.action)
			}
		})
	}
}

// ciCheckQemuStep reports what is wrong with a docker/setup-qemu-action step
// in job jobID: with.platforms must list arm64, with.image must be a binfmt
// image pinned by sha256 digest, and with.cache-image must be false so the
// pinned image is pulled rather than restored unchecked from cache.
func ciCheckQemuStep(t *testing.T, jobID string, step ciStep) {
	t.Helper()

	platforms := fmt.Sprint(step.With["platforms"])
	listsArm64 := false
	for _, platform := range strings.Split(platforms, ",") {
		switch strings.TrimSpace(platform) {
		case "arm64", "linux/arm64":
			listsArm64 = true
		}
	}
	if !listsArm64 {
		t.Errorf("job %s: %s with.platforms = %q, want a comma-separated list naming arm64",
			jobID, step.label(), platforms)
	}
	image, _ := step.With["image"].(string)
	if !ciPinnedImage.MatchString(image) {
		t.Errorf("job %s: %s with.image = %q, want a binfmt image ending in @sha256:<64 lowercase hex>",
			jobID, step.label(), image)
	}
	if cache, ok := step.With["cache-image"]; !ok || fmt.Sprint(cache) != "false" {
		t.Errorf("job %s: %s with.cache-image = %v (set: %t), want false so the pinned image is pulled, never restored from cache",
			jobID, step.label(), cache, ok)
	}
}

// ciBuildxBuilderProblems returns one human-readable problem per
// docker/setup-buildx-action input in with that gets around the digest-pinned
// BuildKit image: a `driver` other than docker-container, and any `endpoint`
// or `version`. Each problem names its input, and they come in that order.
// A key counts as set whatever its value, so `endpoint: ""` is still reported.
func ciBuildxBuilderProblems(with map[string]any) []string {
	var problems []string
	// The action's default driver is docker-container; docker and remote
	// ignore driver-opts' image= entirely.
	for _, driver := range ciFoldedInputs(with, "driver") {
		if fmt.Sprint(driver) != "docker-container" {
			problems = append(problems, fmt.Sprintf("with.driver = %v, want docker-container or unset: "+
				"any other driver ignores the pinned image= driver option", driver))
			break
		}
	}
	if endpoints := ciFoldedInputs(with, "endpoint"); len(endpoints) > 0 {
		problems = append(problems, fmt.Sprintf("with.endpoint = %q is set, want it unset: "+
			"the builder would run elsewhere instead of from the pinned image", fmt.Sprint(endpoints[0])))
	}
	if versions := ciFoldedInputs(with, "version"); len(versions) > 0 {
		problems = append(problems, fmt.Sprintf("with.version = %q is set, want it unset: "+
			"it downloads an unchecksummed buildx binary from GitHub releases", fmt.Sprint(versions[0])))
	}
	return problems
}

// ciFoldedInputs returns the value of every key in with that equals name
// ignoring case, in sorted key order: the runner matches action input names
// case-insensitively, so `Driver:` sets the driver input as `driver:` does.
func ciFoldedInputs(with map[string]any, name string) []any {
	var keys []string
	for key := range with {
		if strings.EqualFold(key, name) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	values := make([]any, 0, len(keys))
	for _, key := range keys {
		values = append(values, with[key])
	}
	return values
}

// ciCheckBuildxStep reports what is wrong with a docker/setup-buildx-action
// step in job jobID: no input may get around the pin (ciBuildxBuilderProblems),
// and with.driver-opts must be a string whose newline-separated
// entries (trimmed, blanks dropped) hold exactly one `image=` entry, and that
// entry must name moby/buildkit, bare or under docker.io, pinned by sha256
// digest, so the docker-container builder never pulls BuildKit by a movable
// tag.
func ciCheckBuildxStep(t *testing.T, jobID string, step ciStep) {
	t.Helper()

	for _, problem := range ciBuildxBuilderProblems(step.With) {
		t.Errorf("job %s: %s %s", jobID, step.label(), problem)
	}

	raw, ok := step.With["driver-opts"]
	opts, isString := raw.(string)
	if !ok || !isString {
		t.Errorf("job %s: %s with.driver-opts = %v (set: %t), want a string with an "+
			"image=docker.io/moby/buildkit@sha256:<64 lowercase hex> entry",
			jobID, step.label(), raw, ok)
		return
	}
	var images []string
	for _, entry := range strings.Split(opts, "\n") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if value, found := strings.CutPrefix(entry, "image="); found {
			images = append(images, value)
		}
	}
	if len(images) != 1 {
		t.Errorf("job %s: %s with.driver-opts = %q has %d image= entries %q, want exactly one",
			jobID, step.label(), opts, len(images), images)
		return
	}
	if image := images[0]; !ciPinnedBuildkit.MatchString(image) {
		t.Errorf("job %s: %s with.driver-opts image = %q, want exactly [docker.io/]moby/buildkit"+
			"@sha256:<64 lowercase hex> and nothing else",
			jobID, step.label(), image)
	}
}

// TestCIWorkflowBuildsTheAddonImage pins scenario 10a: the workflow builds
// the add-on image through the Makefile's own target.
func TestCIWorkflowBuildsTheAddonImage(t *testing.T) {
	t.Parallel()

	ciRunStep(t, loadCIWorkflow(t), ciWorkflowPath, "make addon-image")
}

// TestCIWorkflowPreparesTheRunnerBeforeMakeAddonImage pins scenario 10b: each
// prerequisite of the arm64 image build sits earlier in the job that runs
// `make addon-image`.
func TestCIWorkflowPreparesTheRunnerBeforeMakeAddonImage(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	jobID, addonImage := ciRunStep(t, wf, ciWorkflowPath, "make addon-image")
	steps := wf.Jobs[jobID].Steps

	tests := []struct {
		// name is the subtest name.
		name string
		// matches reports whether a step is the prerequisite.
		matches func(step ciStep) bool
		// check, when non-nil, reports what is wrong with the matched step's
		// configuration.
		check func(t *testing.T, step ciStep)
	}{
		{
			name:    "setup-qemu registers arm64 from a digest-pinned binfmt image",
			matches: func(step ciStep) bool { return strings.HasPrefix(step.Uses, "docker/setup-qemu-action@") },
			check:   func(t *testing.T, step ciStep) { ciCheckQemuStep(t, jobID, step) },
		},
		{
			name:    "npm ci installs the workspace dependencies",
			matches: func(step ciStep) bool { return strings.TrimSpace(step.Run) == "npm ci" },
		},
		{
			name:    "setup-go installs the Go toolchain",
			matches: func(step ciStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-go@") },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, step := range steps[:addonImage] {
				if tt.matches(step) {
					if tt.check != nil {
						tt.check(t, step)
					}
					return
				}
			}
			t.Errorf("job %s has no such step before `make addon-image` at step %d", jobID, addonImage)
		})
	}
}

// TestCIWorkflowBuildsTheMultiArchImage pins scenario 11a: the workflow
// builds the multi-arch dev image through the Makefile's own target. The match
// is on the whole trimmed `run`, so `make addon-image` never stands in for it.
func TestCIWorkflowBuildsTheMultiArchImage(t *testing.T) {
	t.Parallel()

	ciRunStep(t, loadCIWorkflow(t), ciWorkflowPath, "make image")
}

// TestCIWorkflowPreparesTheRunnerBeforeMakeImage pins scenario 11b: each
// prerequisite of the multi-platform buildx build sits earlier in the job
// that runs `make image`.
func TestCIWorkflowPreparesTheRunnerBeforeMakeImage(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	jobID, image := ciRunStep(t, wf, ciWorkflowPath, "make image")
	steps := wf.Jobs[jobID].Steps

	tests := []struct {
		// name is the subtest name.
		name string
		// matches reports whether a step is the prerequisite.
		matches func(step ciStep) bool
		// check, when non-nil, reports what is wrong with the matched step's
		// configuration.
		check func(t *testing.T, step ciStep)
	}{
		{
			name:    "setup-qemu registers arm64 from a digest-pinned binfmt image",
			matches: func(step ciStep) bool { return strings.HasPrefix(step.Uses, "docker/setup-qemu-action@") },
			check:   func(t *testing.T, step ciStep) { ciCheckQemuStep(t, jobID, step) },
		},
		{
			name: "setup-buildx provides a multi-platform builder from a digest-pinned moby/buildkit image",
			// GitHub resolves owner/repo case-insensitively, so the prefix is
			// matched folded and a `Docker/Setup-Buildx-Action@` step is checked too.
			matches: func(step ciStep) bool {
				return strings.HasPrefix(strings.ToLower(step.Uses), "docker/setup-buildx-action@")
			},
			check: func(t *testing.T, step ciStep) { ciCheckBuildxStep(t, jobID, step) },
		},
		{
			name:    "setup-go installs the Go toolchain",
			matches: func(step ciStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-go@") },
		},
		{
			name:    "setup-node installs the Node toolchain",
			matches: func(step ciStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-node@") },
		},
		{
			name:    "npm ci installs the workspace dependencies",
			matches: func(step ciStep) bool { return strings.TrimSpace(step.Run) == "npm ci" },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Every matching step is checked, not just the first: a second
			// setup-buildx step would replace the builder the first one pinned.
			found := false
			for _, step := range steps[:image] {
				if tt.matches(step) {
					found = true
					if tt.check != nil {
						tt.check(t, step)
					}
				}
			}
			if !found {
				t.Errorf("job %s has no such step before `make image` at step %d", jobID, image)
			}
		})
	}
}

// TestCIBuildxBuilderRule pins scenario 11c: the rule 11b applies to the
// setup-buildx step's builder inputs, checked on literal step YAML so each
// input that would get around the digest-pinned BuildKit image is shown to be
// flagged, by name, once.
func TestCIBuildxBuilderRule(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// step is one step's YAML, decoded into a ciStep.
		step string
		// want lists the inputs expected to be flagged, in the order driver,
		// endpoint, version; problem i must contain want[i].
		want []string
	}{
		{name: "driver absent", step: "uses: docker/setup-buildx-action@x\nwith:\n  platforms: linux/arm64\n"},
		{name: "driver docker-container", step: "uses: docker/setup-buildx-action@x\nwith:\n  driver: docker-container\n"},
		{name: "driver-opts alone", step: "uses: docker/setup-buildx-action@x\nwith:\n  driver-opts: image=moby/buildkit@sha256:abc\n"},
		{name: "driver docker", step: "uses: docker/setup-buildx-action@x\nwith:\n  driver: docker\n", want: []string{"driver"}},
		{name: "driver remote", step: "uses: docker/setup-buildx-action@x\nwith:\n  driver: remote\n", want: []string{"driver"}},
		{name: "endpoint set", step: "uses: docker/setup-buildx-action@x\nwith:\n  endpoint: tcp://buildkitd:1234\n", want: []string{"endpoint"}},
		{name: "endpoint empty string", step: "uses: docker/setup-buildx-action@x\nwith:\n  endpoint: \"\"\n", want: []string{"endpoint"}},
		{name: "version latest", step: "uses: docker/setup-buildx-action@x\nwith:\n  version: latest\n", want: []string{"version"}},
		{name: "version pinned tag", step: "uses: docker/setup-buildx-action@x\nwith:\n  version: v0.20.0\n", want: []string{"version"}},
		{name: "driver docker under a capitalised key", step: "uses: docker/setup-buildx-action@x\nwith:\n  Driver: docker\n", want: []string{"driver"}},
		{name: "version under an upper-case key", step: "uses: docker/setup-buildx-action@x\nwith:\n  VERSION: latest\n", want: []string{"version"}},
		{name: "driver docker plus endpoint", step: "uses: docker/setup-buildx-action@x\nwith:\n  driver: docker\n  endpoint: tcp://buildkitd:1234\n", want: []string{"driver", "endpoint"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var step ciStep
			if err := yaml.Unmarshal([]byte(tt.step), &step); err != nil {
				t.Fatalf("decode %q: %v", tt.step, err)
			}
			// Attributes checked: len(ciBuildxBuilderProblems(step.With)), and
			// each problem's text naming the flagged input
			problems := ciBuildxBuilderProblems(step.With)
			if len(problems) != len(tt.want) {
				t.Fatalf("ciBuildxBuilderProblems(%v) = %q (%d problems), want %d naming %v",
					step.With, problems, len(problems), len(tt.want), tt.want)
			}
			for i, input := range tt.want {
				if !strings.Contains(problems[i], input) {
					t.Errorf("ciBuildxBuilderProblems(%v)[%d] = %q, want it to name %q",
						step.With, i, problems[i], input)
				}
			}
		})
	}
}

// TestCIWorkflowChecksGeneratedTrees pins scenario 13: the workflow runs
// `make check-generated`, and each prerequisite of a regeneration sits earlier
// in the job that runs it.
func TestCIWorkflowChecksGeneratedTrees(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	jobID, check := ciRunStep(t, wf, ciWorkflowPath, "make check-generated")
	steps := wf.Jobs[jobID].Steps

	tests := []struct {
		// name is the subtest name.
		name string
		// matches reports whether a step is the prerequisite.
		matches func(step ciStep) bool
	}{
		{
			name:    "setup-go installs the Go toolchain",
			matches: func(step ciStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-go@") },
		},
		{
			name:    "setup-node installs the Node toolchain",
			matches: func(step ciStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-node@") },
		},
		{
			name:    "npm ci installs the workspace dependencies",
			matches: func(step ciStep) bool { return strings.TrimSpace(step.Run) == "npm ci" },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: whether a step before `make check-generated`
			// in its job matches the prerequisite.
			if !slices.ContainsFunc(steps[:check], tt.matches) {
				t.Errorf("job %s has no such step before `make check-generated` at step %d", jobID, check)
			}
		})
	}
}

// ciMakeTestRaceStep finds the step of the CI workflow whose trimmed `run` is
// exactly `make test-race`, failing the test if no job has one, and returns its
// job id and step index.
func ciMakeTestRaceStep(t *testing.T, wf ciWorkflow) (string, int) {
	t.Helper()

	return ciRunStep(t, wf, ciWorkflowPath, "make test-race")
}

// ciRaceGoTestTimeoutMinutes is the `go test -timeout 30m` of the Makefile's
// test-race recipe, in minutes: the job running `make test-race` must outlast
// it, so go test's own timeout panic, with its goroutine dump, is what ends a
// hung run.
const ciRaceGoTestTimeoutMinutes = 30

// ciRaceSetupHeadroomMinutes is the time the race job needs on top of
// ciRaceGoTestTimeoutMinutes before any test binary starts: checkout, the two
// toolchains, apt, npm ci and the race-instrumented compile, none of which go
// test's timeout counts. A job limit of 31 would let GitHub cancel the job
// before go test's panic could fire.
const ciRaceSetupHeadroomMinutes = 10

// TestCIWorkflowRunsMakeTestRace pins scenario 14a: the workflow runs the
// Makefile's race target, the one cgo-enabled Go invocation, on Linux.
func TestCIWorkflowRunsMakeTestRace(t *testing.T) {
	t.Parallel()

	// Attributes checked: some step's trimmed Run equals `make test-race`
	ciMakeTestRaceStep(t, loadCIWorkflow(t))
}

// TestCIWorkflowPreparesTheRunnerBeforeMakeTestRace pins scenario 14b: each
// prerequisite of the full Go suite sits earlier in the job that runs
// `make test-race`.
func TestCIWorkflowPreparesTheRunnerBeforeMakeTestRace(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	jobID, race := ciMakeTestRaceStep(t, wf)
	steps := wf.Jobs[jobID].Steps

	tests := []struct {
		// name is the subtest name.
		name string
		// matches reports whether a step is the prerequisite.
		matches func(step ciStep) bool
	}{
		{
			name:    "setup-go installs the Go toolchain",
			matches: func(step ciStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-go@") },
		},
		{
			name:    "setup-node installs the Node toolchain",
			matches: func(step ciStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-node@") },
		},
		{
			name: "apt-get installs ffmpeg",
			matches: func(step ciStep) bool {
				run := strings.TrimSpace(step.Run)
				return strings.Contains(run, "apt-get install") && strings.Contains(run, "ffmpeg")
			},
		},
		{
			name:    "npm ci installs the workspace dependencies",
			matches: func(step ciStep) bool { return strings.TrimSpace(step.Run) == "npm ci" },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: whether a step before `make test-race` in its
			// job matches the prerequisite.
			if !slices.ContainsFunc(steps[:race], tt.matches) {
				t.Errorf("job %s has no such step before `make test-race` at step %d", jobID, race)
			}
		})
	}
}

// TestCIWorkflowRaceJobOutlastsGoTestTimeout pins scenario 14c: the job that
// runs `make test-race` gives go test's 30-minute timeout room to fire first,
// after the setup and compile time that timeout does not count.
func TestCIWorkflowRaceJobOutlastsGoTestTimeout(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	jobID, _ := ciMakeTestRaceStep(t, wf)
	raw := wf.Jobs[jobID].TimeoutMinutes

	// Attributes checked: the job's TimeoutMinutes decodes as an int of at
	// least 30 plus the setup headroom
	want := ciRaceGoTestTimeoutMinutes + ciRaceSetupHeadroomMinutes
	minutes, ok := raw.(int)
	if !ok {
		t.Fatalf("job %s timeout-minutes = %v (%T), want an integer of at least %d",
			jobID, raw, raw, want)
	}
	if minutes < want {
		t.Errorf("job %s timeout-minutes = %d, want at least %d (go test's %d plus %d of setup and "+
			"compile) so go test's own timeout panic and goroutine dump fire before GitHub kills the job",
			jobID, minutes, want, ciRaceGoTestTimeoutMinutes, ciRaceSetupHeadroomMinutes)
	}
}

// TestCIWorkflowRunsTheRaceSuiteBesideTheGate pins scenario 14d: `make
// test-race` runs in its own job, parallel to the one that runs `make test`.
func TestCIWorkflowRunsTheRaceSuiteBesideTheGate(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	raceJob, _ := ciMakeTestRaceStep(t, wf)
	testJob, _ := ciMakeTestStep(t, wf)

	// Attributes checked: the job ids of the two steps differ
	if raceJob == testJob {
		t.Errorf("job %s runs both `make test` and `make test-race`; the race run belongs in a "+
			"separate job so the gate's wall-clock time is unchanged", raceJob)
	}
}

// TestCIWorkflowCrossBuildsLinuxArm64 pins scenario 15: CI runs `make
// addon-image`, and that target still cross-compiles the static linux/arm64
// binary on its way to the image, so dropping a link of the
// addon-image → addon-context → build-linux-arm64 chain fails here.
func TestCIWorkflowCrossBuildsLinuxArm64(t *testing.T) {
	t.Parallel()

	// Attributes checked: some step's trimmed Run equals `make addon-image`
	ciRunStep(t, loadCIWorkflow(t), ciWorkflowPath, "make addon-image")

	// Attributes checked: a line of the dry run's output is a go build with
	// GOOS=linux GOARCH=arm64 -o …/mediaserver-linux-arm64
	out := makeDryRun(t, "DOCKER=docker", "addon-image")
	if !printsLinuxCrossBuild(out, "arm64") {
		t.Errorf("make -n addon-image printed no go build with GOOS=linux GOARCH=arm64 "+
			"-o …/mediaserver-linux-arm64; CI's addon-image job proves the static arm64 cross-build "+
			"the add-on ships (#700), so addon-image must reach build-linux-arm64:\n%s", out)
	}
}

// ciPlaybackJobID is the id of the job issue #902 adds to run the container
// browser playback check.
const ciPlaybackJobID = "playback"

// ciMakeTestPlaybackStep finds the step of the CI workflow whose trimmed `run`
// is exactly `make test-playback`, failing the test if no job has one, and
// returns its job id and step index.
func ciMakeTestPlaybackStep(t *testing.T, wf ciWorkflow) (string, int) {
	t.Helper()

	return ciRunStep(t, wf, ciWorkflowPath, "make test-playback")
}

// TestCIWorkflowRunsMakeTestPlayback pins scenario 16a: the workflow runs the
// Makefile's playback check, in a job named for it.
func TestCIWorkflowRunsMakeTestPlayback(t *testing.T) {
	t.Parallel()

	// Attributes checked: some step's trimmed Run equals `make test-playback`,
	// and its job id is `playback`
	jobID, _ := ciMakeTestPlaybackStep(t, loadCIWorkflow(t))
	if jobID != ciPlaybackJobID {
		t.Errorf("`make test-playback` runs in job %s, want job %s", jobID, ciPlaybackJobID)
	}
}

// TestCIWorkflowPreparesTheRunnerBeforeMakeTestPlayback pins scenario 16b:
// each prerequisite of the playback check sits earlier in the job that runs
// `make test-playback`.
func TestCIWorkflowPreparesTheRunnerBeforeMakeTestPlayback(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	jobID, playback := ciMakeTestPlaybackStep(t, wf)
	steps := wf.Jobs[jobID].Steps

	tests := []struct {
		// name is the subtest name.
		name string
		// matches reports whether a step is the prerequisite.
		matches func(step ciStep) bool
	}{
		{
			name:    "setup-go installs the Go toolchain",
			matches: func(step ciStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-go@") },
		},
		{
			name:    "setup-node installs the Node toolchain",
			matches: func(step ciStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-node@") },
		},
		{
			name:    "npm ci installs the workspace dependencies",
			matches: func(step ciStep) bool { return strings.TrimSpace(step.Run) == "npm ci" },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: whether a step before `make test-playback` in
			// its job matches the prerequisite.
			if !slices.ContainsFunc(steps[:playback], tt.matches) {
				t.Errorf("job %s has no such step before `make test-playback` at step %d", jobID, playback)
			}
		})
	}
}

// TestCIWorkflowRunsThePlaybackCheckBesideTheGate pins scenario 16c: `make
// test-playback` runs in its own job, parallel to the one that runs `make
// test`.
func TestCIWorkflowRunsThePlaybackCheckBesideTheGate(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	playbackJob, _ := ciMakeTestPlaybackStep(t, wf)
	testJob, _ := ciMakeTestStep(t, wf)

	// Attributes checked: the job ids of the two steps differ
	if playbackJob == testJob {
		t.Errorf("job %s runs both `make test` and `make test-playback`; the playback check "+
			"belongs in a separate job so the gate needs neither Docker nor Chrome", playbackJob)
	}
}

// ciCacheDependencyPaths returns the entries of an actions/setup-go step's
// `cache-dependency-path` input in with: the string split on newlines, each
// entry trimmed and blank ones dropped, in order. It returns nil when the input
// is absent or is not a string, since the action takes a (possibly multi-line)
// string and nothing else.
func ciCacheDependencyPaths(with map[string]any) []string {
	raw, ok := with["cache-dependency-path"].(string)
	if !ok {
		return nil
	}
	var entries []string
	for _, entry := range strings.Split(raw, "\n") {
		if entry = strings.TrimSpace(entry); entry != "" {
			entries = append(entries, entry)
		}
	}
	return entries
}

// TestCICacheDependencyPathsRule pins scenario 17a: the reading of a
// setup-go step's `cache-dependency-path` that 17b relies on, checked on
// literal step YAML so each shape the input can take is shown to yield the
// entries the action would hash.
func TestCICacheDependencyPathsRule(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// step is one step's YAML, decoded into a ciStep.
		step string
		// want is the expected entries, in order; nil means none.
		want []string
	}{
		{
			name: "single-line string",
			step: "uses: actions/setup-go@x\nwith:\n  cache-dependency-path: server/go.sum\n",
			want: []string{"server/go.sum"},
		},
		{
			name: "block of two lines",
			step: "uses: actions/setup-go@x\nwith:\n  cache-dependency-path: |\n    server/go.sum\n    server/golangci-lint.sum\n",
			want: []string{"server/go.sum", "server/golangci-lint.sum"},
		},
		{
			name: "block with padded and blank lines",
			step: "uses: actions/setup-go@x\nwith:\n  cache-dependency-path: |\n    server/go.sum   \n\n    server/golangci-lint.sum\n",
			want: []string{"server/go.sum", "server/golangci-lint.sum"},
		},
		{
			name: "key absent",
			step: "uses: actions/setup-go@x\nwith:\n  go-version-file: server/go.mod\n",
		},
		{
			name: "non-string value",
			step: "uses: actions/setup-go@x\nwith:\n  cache-dependency-path:\n    - server/go.sum\n    - server/golangci-lint.sum\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var step ciStep
			if err := yaml.Unmarshal([]byte(tt.step), &step); err != nil {
				t.Fatalf("decode %q: %v", tt.step, err)
			}
			// Attributes checked: ciCacheDependencyPaths(step.With), its length
			// and each entry in order (slices.Equal treats nil and empty alike)
			got := ciCacheDependencyPaths(step.With)
			if !slices.Equal(got, tt.want) {
				t.Errorf("ciCacheDependencyPaths(%v) = %q, want %q", step.With, got, tt.want)
			}
		})
	}
}

// TestCIWorkflowKeysTheGoCacheOnTheLintToolSums pins scenario 17b: every
// setup-go step in the job that runs `make test` keys its module cache on
// both server/go.sum and server/golangci-lint.sum, the way audit.yml lists
// server/govulncheck.sum.
func TestCIWorkflowKeysTheGoCacheOnTheLintToolSums(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	jobID, _ := ciMakeTestStep(t, wf)

	// Attributes checked: the number of setup-go steps in the job, and each
	// one's ciCacheDependencyPaths entries
	found := 0
	for _, step := range wf.Jobs[jobID].Steps {
		if !strings.HasPrefix(step.Uses, "actions/setup-go@") {
			continue
		}
		found++
		entries := ciCacheDependencyPaths(step.With)
		for _, want := range []string{"server/go.sum", "server/golangci-lint.sum"} {
			if !slices.Contains(entries, want) {
				t.Errorf("%s job %s: %s with.cache-dependency-path entries = %q, want them to include %s — "+
					"`make test` runs golangci-lint from its pinned tool modfile, so without "+
					"server/golangci-lint.sum in the cache key a golangci-lint bump restores a stale module cache",
					ciWorkflowPath, jobID, step.label(), entries, want)
			}
		}
	}
	if found == 0 {
		t.Errorf("%s job %s has no step using actions/setup-go@…, so nothing keys its module cache",
			ciWorkflowPath, jobID)
	}
}

// TestCIWorkflowRunsOnGitHubHostedUbuntu pins scenario 7: every job runs
// directly on a GitHub-hosted Ubuntu runner, as a non-root user.
func TestCIWorkflowRunsOnGitHubHostedUbuntu(t *testing.T) {
	t.Parallel()

	checkWorkflowRunsOnGitHubHostedUbuntu(t, loadCIWorkflow(t), ciWorkflowPath,
		"; a container usually runs as root, and the media and scanner tests skip their permission cases under root")
}

// TestCIWorkflowGrantsReadOnlyContents pins the permissions half of
// scenario 8: the workflow token can read the repository and nothing else.
func TestCIWorkflowGrantsReadOnlyContents(t *testing.T) {
	t.Parallel()

	checkWorkflowGrantsReadOnlyContents(t, loadCIWorkflow(t), ciWorkflowPath)
}

// TestCIWorkflowJobsKeepReadOnlyContents pins scenario 12a: no job of the CI
// workflow widens the token the top-level permissions block narrows.
func TestCIWorkflowJobsKeepReadOnlyContents(t *testing.T) {
	t.Parallel()

	// Attributes checked: each job's Permissions, through ciJobPermissionsOK
	ciCheckJobPermissions(t, loadCIWorkflow(t), ciWorkflowPath)
}

// TestCIJobPermissionsRule pins scenario 12b: the rule scenario 12a applies,
// checked on literal job YAML so a job-level grant it should reject is shown
// to fail it.
func TestCIJobPermissionsRule(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// job is one job's YAML, decoded into a ciJob.
		job string
		// want is ciJobPermissionsOK's verdict on the decoded Permissions.
		want bool
	}{
		{name: "key absent", job: "runs-on: ubuntu-24.04\n", want: true},
		{name: "contents read", job: "permissions:\n  contents: read\n", want: true},
		{name: "write-all shorthand", job: "permissions: write-all\n", want: false},
		{name: "read-all shorthand", job: "permissions: read-all\n", want: false},
		{name: "contents write", job: "permissions:\n  contents: write\n", want: false},
		{name: "contents read plus a second scope", job: "permissions:\n  contents: read\n  id-token: write\n", want: false},
		{name: "empty map", job: "permissions: {}\n", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var job ciJob
			if err := yaml.Unmarshal([]byte(tt.job), &job); err != nil {
				t.Fatalf("decode %q: %v", tt.job, err)
			}
			// Attributes checked: ciJobPermissionsOK(job.Permissions)
			if got := ciJobPermissionsOK(job.Permissions); got != tt.want {
				t.Errorf("ciJobPermissionsOK(%v) for job %q = %t, want %t", job.Permissions, tt.job, got, tt.want)
			}
		})
	}
}

// TestCIWorkflowPinsActionsToCommitSHAs pins the supply-chain half of
// scenario 8: no step follows a tag or branch that can be moved under it.
func TestCIWorkflowPinsActionsToCommitSHAs(t *testing.T) {
	t.Parallel()

	checkWorkflowPinsActionsToCommitSHAs(t, loadCIWorkflow(t), ciWorkflowPath)
}

// TestCIWorkflowMatchesTheLocalBuild pins scenario 9: CI neither overrides
// CGO_ENABLED nor lets a failing step pass the run.
func TestCIWorkflowMatchesTheLocalBuild(t *testing.T) {
	t.Parallel()

	checkWorkflowMatchesTheLocalBuild(t, loadCIWorkflow(t), ciWorkflowPath,
		"a failing job must fail the run", "a failing step must fail the run")
}
