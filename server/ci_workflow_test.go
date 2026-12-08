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
// The workflow is parsed with go.yaml.in/yaml/v3. The YAML 1.1 gotcha — `on`
// read as the boolean true — does not apply: yaml/v3 keeps `on` as the string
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
//     and every such step in every job has `with.node-version` equal to
//     ciNodeMajor (26, the Active LTS line, issue #1440), as a string or an
//     integer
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
//  11. The multi-arch dev image (issue #14), in five parts:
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
//     other than docker-container, no `endpoint`, no `version`, no
//     `append` (#1013), no `use` other than true and no `name` (#1014), any of
//     which would get around that pin (enforced
//     through ciBuildxBuilderProblems, issue #905); steps whose `uses` start with
//     `actions/setup-go@` and `actions/setup-node@`; and a step whose trimmed
//     `run` is `npm ci`
//     11c. The builder rule itself — checks: ciBuildxBuilderProblems on
//     literal step YAML returns no problem for an absent `driver`, for
//     `driver: docker-container` and for `driver-opts` alone, and one problem
//     naming the input for `driver: docker`, `driver: remote`, an `endpoint`
//     (an empty string included), a `version` (latest or a pinned tag), an
//     `append` (any value, an empty string included), a `use` of false, "false"
//     or "" (true, bare or quoted, passes) and a `name`, one per input when
//     several are set, while a step's own `name:` is not the input; input
//     names match ignoring case, as the runner matches them (`Driver: docker`
//     is flagged)
//     11d. No builder switch outside setup-buildx (#1015) — checks: no `run`
//     step anywhere in the job that runs `make image` invokes `docker buildx
//     create` or `docker buildx use`, no BUILDX_BUILDER key sits in the
//     workflow env, that job's env or any of its step envs, and no line of the
//     Makefile's `image` recipe passes `--builder` (ciBuilderSwitchProblems,
//     ciImageRecipeBuilderProblems)
//     11e. The switch rules themselves — checks: on literal workflow YAML, one
//     problem per `buildx create`/`buildx use` step before or after `make
//     image` (in a multi-line script and with doubled spaces too) and per
//     BUILDX_BUILDER at each level (an empty value included), none for a plain
//     job, `buildx build`, an unrelated env key or a switch in another job; on
//     literal recipe lines, one problem per line passing `--builder`, spaced
//     or in `=` form, none without it
//  12. Job-level permissions, in two parts:
//     12a. The workflow — checks: every job's `permissions` key is absent or
//     exactly {contents: read}, so no job widens the token scenario 8's
//     top-level block narrows (a job-level block replaces the top-level one
//     for that job, it does not intersect with it)
//     12b. The rule itself — checks: jobPermissionsOK on literal job YAML
//     accepts an absent key and {contents: read}, and rejects write-all,
//     read-all, {contents: write}, {contents: read} plus a second scope, and
//     an empty map (TestJobPermissionsRule in workflow_helpers_test.go)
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
//  18. The root-only media tests (issue #1162), in two parts:
//     18a. The step — checks: the job that runs `make test` also runs `make
//     test-root`, at a higher step index, after a step whose `run` contains
//     both `apt-get install` and `ffmpeg`, so the tests that skip themselves
//     under a non-root user run on every push as root, on the hosted runner
//     and not in a container (scenario 7 still holds)
//     18b. The recipe — checks: the Makefile's test-root recipe has a line
//     whose fields contain `test`, `-exec`, `sudo`, `-count=1` and
//     `./internal/media`, so go test builds the test binary as the runner user
//     and only the binary runs as root, in the package directory
//  19. The embedded web bundle (issue #723), in four parts:
//     19a. The step — checks: some step's trimmed `run` is exactly `make
//     check-webui-embedded`, in the job that runs `make test` and at a higher
//     step index (the gate reports first)
//     19b. Prerequisites — checks: in that job, at a lower step index than
//     `make check-webui-embedded`, steps whose `uses` start with
//     `actions/setup-go@` and `actions/setup-node@` and a step whose trimmed
//     `run` is `npm ci`, so the check's `make build` really builds the bundle
//     instead of skipping npm
//     19c. The rule — checks: the Makefile's check-webui-embedded rule lists
//     `build` among its prerequisites, and `make -n check-webui-embedded`
//     prints a `test -f` or `[ -f` (optionally negated with `!`, or `-s`)
//     check on server/internal/webui/dist/index.html on a line after the go
//     build of bin/mediaserver, so the check looks at the copy the server
//     embeds, after the build that produces it
//     19d. The verdict — checks: `make -f <repo Makefile> -o build
//     check-webui-embedded`, run in a temporary directory so the build is
//     skipped and the checked path resolves under it, exits non-zero and names
//     index.html when server/internal/webui/dist/index.html is absent (and is
//     not make's own "No rule to make target"), and exits zero when it is
//     present
//  20. The Storybook stories as browser tests (issue #647), in four parts:
//     20a. Job — checks: some step's trimmed `run` is exactly
//     `make test-stories`, and the job holding it has the id `stories`
//     20b. Prerequisites — checks: in that job, at a lower step index, a step
//     whose `uses` starts with `actions/setup-node@`, a step whose trimmed
//     `run` is `npm ci`, and a step whose `run` contains `playwright install`
//     and `chromium`
//     20c. Separation — checks: the job that runs `make test-stories` is not
//     the job that runs `make test`
//     20d. Out of the gate — checks: the Makefile has a test-stories rule, the
//     test rule's prerequisites do not include it, `make -n test-stories`
//     prints `test:stories`, and web/vite.config.ts contains neither
//     `storybookTest` nor `browser:`
//  21. One Node line everywhere (issue #1440) — checks: every step whose
//     `uses` starts with `actions/setup-node@` in audit.yml and
//     publish-addon.yml has `with.node-version` equal to ciNodeMajor (ci.yml's
//     are scenario 5's), each of the two has at least one such step, and the
//     root package.json's
//     `engines.node` is exactly `>=` plus ciNodeMajor, so the version CI
//     installs and the one npm enforces locally cannot drift apart
//
// Scenarios 7, 8 and 9 run through checkWorkflowRunsOnGitHubHostedUbuntu,
// checkWorkflowGrantsReadOnlyContents, checkWorkflowPinsActionsToCommitSHAs
// and checkWorkflowMatchesTheLocalBuild, which audit_test.go applies to
// audit.yml as well (issue #1001). Each takes the workflow's path for its
// failure messages and, where the two files differ, that workflow's reason.
// Those four, the workflow types and the other helpers every workflow test
// shares live in workflow_files_test.go (issue #909); the ci-prefixed helpers
// left here are ci.yml's own.
package server_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// ciWorkflowPath is the workflow file under test, relative to the repository
// root makefileRoot finds.
const ciWorkflowPath = ".github/workflows/ci.yml"

// ciNodeMajor is the Node release line every workflow's setup-node installs
// and the root package.json's engines.node requires (scenarios 5 and 21).
const ciNodeMajor = "26"

// nodeWorkflowPaths are the workflows other than ci.yml that install Node,
// relative to the repository root makefileRoot finds (scenario 21); ci.yml's
// own setup-node steps are scenario 5's.
var nodeWorkflowPaths = []string{
	".github/workflows/audit.yml",
	".github/workflows/publish-addon.yml",
}

// ciPinnedBuildkit matches the whole value of a setup-buildx `image=` driver
// option: moby/buildkit, bare or under docker.io, pinned by sha256 digest.
// It is anchored at both ends, so a comma-separated second option smuggled
// into the same line — buildx parses each driver option as CSV — never passes.
var ciPinnedBuildkit = regexp.MustCompile(`^(docker\.io/)?moby/buildkit@sha256:[0-9a-f]{64}$`)

// loadCIWorkflow reads and parses the workflow under test through
// loadWorkflow, keeping issue #16's explanation for a missing file.
func loadCIWorkflow(t *testing.T) workflow {
	t.Helper()

	return loadWorkflow(t, ciWorkflowPath,
		"issue #16 needs a workflow there that runs `make test` on every push and pull request")
}

// ciMakeTestStep finds the step of the CI workflow whose trimmed `run` is
// exactly `make test`, failing the test if no job has one, and returns its job
// id and step index.
func ciMakeTestStep(t *testing.T, wf workflow) (string, int) {
	t.Helper()

	return workflowRunStep(t, wf, ciWorkflowPath, "make test")
}

// TestCIWorkflowTriggersOnEveryPushAndPullRequest pins scenario 1: both
// events are listed and neither is narrowed to some branches.
func TestCIWorkflowTriggersOnEveryPushAndPullRequest(t *testing.T) {
	t.Parallel()

	triggers := workflowTriggers(t, loadCIWorkflow(t).On)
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
		// 26 and the string "26" compare equal.
		want string
	}{
		{name: "setup-go reads server/go.mod", action: "actions/setup-go@", input: "go-version-file", want: "server/go.mod"},
		{name: "setup-node pins the Node line", action: "actions/setup-node@", input: "node-version", want: ciNodeMajor},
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

// TestNodeLineIsOneEverywhere pins scenario 21: the workflows besides ci.yml
// that install Node install ciNodeMajor, and the root package.json's
// engines.node asks for that line or later, so CI and a local `npm ci` run the
// same Node. Together with scenario 5 it covers every setup-node step.
func TestNodeLineIsOneEverywhere(t *testing.T) {
	t.Parallel()

	for _, path := range nodeWorkflowPaths {
		t.Run(path, func(t *testing.T) {
			t.Parallel()

			wf := loadWorkflow(t, path, "the workflow installs Node (issue #1440)")
			found := 0
			for _, id := range sortedJobIDs(wf) {
				for i, step := range wf.Jobs[id].Steps {
					if !strings.HasPrefix(step.Uses, "actions/setup-node@") {
						continue
					}
					found++
					if got := fmt.Sprint(step.With["node-version"]); got != ciNodeMajor {
						t.Errorf("job %s step %d: setup-node with.node-version = %q, want %q", id, i, got, ciNodeMajor)
					}
				}
			}
			if found == 0 {
				t.Errorf("%s has no actions/setup-node step", path)
			}
		})
	}

	t.Run("package.json engines.node", func(t *testing.T) {
		t.Parallel()

		var manifest struct {
			// Engines is the manifest's `engines` map, keyed by runtime.
			Engines map[string]string `json:"engines"`
		}
		raw := readRepoFile(t, "package.json", "the npm workspace root declares engines (issue #1440)")
		if err := json.Unmarshal([]byte(raw), &manifest); err != nil {
			t.Fatalf("parse package.json: %v", err)
		}
		if got, want := manifest.Engines["node"], ">="+ciNodeMajor; got != want {
			t.Errorf("package.json engines.node = %q, want %q", got, want)
		}
	})
}

// ciBuildxBuilderProblems returns one human-readable problem per
// docker/setup-buildx-action input in with that gets around the digest-pinned
// BuildKit image: a `driver` other than docker-container, any `endpoint`,
// `version` or `append`, a `use` other than true, and any `name`. Each problem
// names its input, and they come in that order.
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
	// Refused outright rather than parsed (#1013): nothing uses it, and an
	// appended node's endpoint and driver-opts cannot be checked reliably.
	if len(ciFoldedInputs(with, "append")) > 0 {
		problems = append(problems, "with.append is set, want it unset: an appended builder node can run "+
			"an unpinned BuildKit image or a remote daemon, and buildx may schedule a platform onto it")
	}
	// The action's default is true; anything else leaves `make image` on the
	// runner's default docker builder, never the pinned one (#1014).
	for _, use := range ciFoldedInputs(with, "use") {
		if fmt.Sprint(use) != "true" {
			problems = append(problems, fmt.Sprintf("with.use = %q, want true or unset: otherwise the "+
				"build runs on the runner's default builder instead of the pinned one", fmt.Sprint(use)))
			break
		}
	}
	if names := ciFoldedInputs(with, "name"); len(names) > 0 {
		problems = append(problems, fmt.Sprintf("with.name = %q is set, want it unset: it can name a "+
			"pre-existing builder the pin does not govern", fmt.Sprint(names[0])))
	}
	return problems
}

// ciBuildxSwitch matches a shell script line that runs `docker buildx create`
// or `docker buildx use`, however the words are spaced: either one leaves a
// builder other than setup-buildx's pinned one selected (#1015).
var ciBuildxSwitch = regexp.MustCompile(`\bdocker\s+buildx\s+(create|use)\b`)

// ciBuilderFlag matches buildx's `--builder` flag, spaced or in `=` form.
var ciBuilderFlag = regexp.MustCompile(`--builder\b`)

// ciBuilderSwitchProblems returns one problem per way job jobID of wf switches
// away from the pinned builder without touching the setup-buildx step (#1015):
// a `run` step anywhere in the job that invokes `docker buildx create` or
// `docker buildx use`, and a BUILDX_BUILDER key, whatever its value, in the
// workflow env, the job env or any of the job's step envs. Anywhere in the job
// rather than only before `make image`: a switch after the build is never
// legitimate either.
func ciBuilderSwitchProblems(wf workflow, jobID string) []string {
	var problems []string
	if _, ok := wf.Env["BUILDX_BUILDER"]; ok {
		problems = append(problems, "the workflow env sets BUILDX_BUILDER, want it unset: it selects "+
			"a builder other than the one setup-buildx pinned")
	}
	job := wf.Jobs[jobID]
	if _, ok := job.Env["BUILDX_BUILDER"]; ok {
		problems = append(problems, fmt.Sprintf("job %s env sets BUILDX_BUILDER, want it unset: it selects "+
			"a builder other than the one setup-buildx pinned", jobID))
	}
	for i, step := range job.Steps {
		if _, ok := step.Env["BUILDX_BUILDER"]; ok {
			problems = append(problems, fmt.Sprintf("job %s step %d (%s) env sets BUILDX_BUILDER, want it "+
				"unset: it selects a builder other than the one setup-buildx pinned", jobID, i, step.label()))
		}
		if ciBuildxSwitch.MatchString(step.Run) {
			problems = append(problems, fmt.Sprintf("job %s step %d (%s) runs docker buildx create or use, "+
				"want neither: it switches away from the builder setup-buildx pinned", jobID, i, step.label()))
		}
	}
	return problems
}

// ciImageRecipeBuilderProblems returns one problem per line of the Makefile's
// image recipe that passes buildx a `--builder` flag (#1015), which would build
// on a builder other than the one setup-buildx pinned.
func ciImageRecipeBuilderProblems(recipe []string) []string {
	var problems []string
	for _, line := range recipe {
		if ciBuilderFlag.MatchString(line) {
			problems = append(problems, fmt.Sprintf("image recipe line %q passes --builder, want none: "+
				"the build must run on the builder setup-buildx pinned", strings.TrimSpace(line)))
		}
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
func ciCheckBuildxStep(t *testing.T, jobID string, step workflowStep) {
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
	for entry := range strings.SplitSeq(opts, "\n") {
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

	workflowRunStep(t, loadCIWorkflow(t), ciWorkflowPath, "make addon-image")
}

// TestCIWorkflowPreparesTheRunnerBeforeMakeAddonImage pins scenario 10b: each
// prerequisite of the arm64 image build sits earlier in the job that runs
// `make addon-image`.
func TestCIWorkflowPreparesTheRunnerBeforeMakeAddonImage(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	jobID, addonImage := workflowRunStep(t, wf, ciWorkflowPath, "make addon-image")
	steps := wf.Jobs[jobID].Steps

	tests := []struct {
		// name is the subtest name.
		name string
		// matches reports whether a step is the prerequisite.
		matches func(step workflowStep) bool
		// check, when non-nil, reports what is wrong with the matched step's
		// configuration.
		check func(t *testing.T, step workflowStep)
	}{
		{
			name:    "setup-qemu registers arm64 from a digest-pinned binfmt image",
			matches: func(step workflowStep) bool { return strings.HasPrefix(step.Uses, "docker/setup-qemu-action@") },
			check:   func(t *testing.T, step workflowStep) { checkQemuStep(t, jobID, step) },
		},
		{
			name:    "npm ci installs the workspace dependencies",
			matches: func(step workflowStep) bool { return strings.TrimSpace(step.Run) == "npm ci" },
		},
		{
			name:    "setup-go installs the Go toolchain",
			matches: func(step workflowStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-go@") },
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

	workflowRunStep(t, loadCIWorkflow(t), ciWorkflowPath, "make image")
}

// TestCIWorkflowPreparesTheRunnerBeforeMakeImage pins scenario 11b: each
// prerequisite of the multi-platform buildx build sits earlier in the job
// that runs `make image`.
func TestCIWorkflowPreparesTheRunnerBeforeMakeImage(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	jobID, image := workflowRunStep(t, wf, ciWorkflowPath, "make image")
	steps := wf.Jobs[jobID].Steps

	tests := []struct {
		// name is the subtest name.
		name string
		// matches reports whether a step is the prerequisite.
		matches func(step workflowStep) bool
		// check, when non-nil, reports what is wrong with the matched step's
		// configuration.
		check func(t *testing.T, step workflowStep)
	}{
		{
			name:    "setup-qemu registers arm64 from a digest-pinned binfmt image",
			matches: func(step workflowStep) bool { return strings.HasPrefix(step.Uses, "docker/setup-qemu-action@") },
			check:   func(t *testing.T, step workflowStep) { checkQemuStep(t, jobID, step) },
		},
		{
			name: "setup-buildx provides a multi-platform builder from a digest-pinned moby/buildkit image",
			// GitHub resolves owner/repo case-insensitively, so the prefix is
			// matched folded and a `Docker/Setup-Buildx-Action@` step is checked too.
			matches: func(step workflowStep) bool {
				return strings.HasPrefix(strings.ToLower(step.Uses), "docker/setup-buildx-action@")
			},
			check: func(t *testing.T, step workflowStep) { ciCheckBuildxStep(t, jobID, step) },
		},
		{
			name:    "setup-go installs the Go toolchain",
			matches: func(step workflowStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-go@") },
		},
		{
			name:    "setup-node installs the Node toolchain",
			matches: func(step workflowStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-node@") },
		},
		{
			name:    "npm ci installs the workspace dependencies",
			matches: func(step workflowStep) bool { return strings.TrimSpace(step.Run) == "npm ci" },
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

// TestCIWorkflowKeepsThePinnedBuilder pins scenario 11d against the real
// files: nothing in the image job or the Makefile's image recipe switches to a
// builder other than the one setup-buildx pinned.
func TestCIWorkflowKeepsThePinnedBuilder(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	jobID, _ := workflowRunStep(t, wf, ciWorkflowPath, "make image")
	for _, problem := range ciBuilderSwitchProblems(wf, jobID) {
		t.Errorf("%s: %s", ciWorkflowPath, problem)
	}
	recipe, ok := makefileRecipe(readRepoFile(t, "Makefile", ""), "image")
	if !ok {
		t.Fatal("the Makefile has no image: rule")
	}
	for _, problem := range ciImageRecipeBuilderProblems(recipe) {
		t.Errorf("Makefile: %s", problem)
	}
}

// TestCIBuilderSwitchRule pins scenario 11e: the rules 11d applies, checked on
// literal workflow YAML and recipe lines so each builder switch is shown to be
// flagged once, and the shapes that switch nothing are not.
func TestCIBuilderSwitchRule(t *testing.T) {
	t.Parallel()

	const image = "jobs:\n  image:\n"
	workflows := []struct {
		// name is the subtest name.
		name string
		// doc is a whole workflow document whose job `image` is checked.
		doc string
		// want is how many problems ciBuilderSwitchProblems must report.
		want int
	}{
		{name: "plain image job", doc: image + "    steps:\n      - uses: docker/setup-buildx-action@x\n      - run: make image\n"},
		{name: "buildx create --use before make image", doc: image + "    steps:\n      - run: docker buildx create --use --name other\n      - run: make image\n", want: 1},
		{name: "buildx use after make image", doc: image + "    steps:\n      - run: make image\n      - run: docker buildx use other\n", want: 1},
		{name: "buildx create inside a longer script", doc: image + "    steps:\n      - run: |\n          echo hi\n          docker  buildx  create other\n", want: 1},
		{name: "buildx build is not a switch", doc: image + "    steps:\n      - run: docker buildx build .\n"},
		{name: "buildx in another job is not checked", doc: "jobs:\n  other:\n    steps:\n      - run: docker buildx use other\n  image:\n    steps:\n      - run: make image\n"},
		{name: "BUILDX_BUILDER in the workflow env", doc: "env:\n  BUILDX_BUILDER: other\n" + image + "    steps:\n      - run: make image\n", want: 1},
		{name: "BUILDX_BUILDER in the job env", doc: image + "    env:\n      BUILDX_BUILDER: other\n    steps:\n      - run: make image\n", want: 1},
		{name: "BUILDX_BUILDER in a step env", doc: image + "    steps:\n      - run: make image\n        env:\n          BUILDX_BUILDER: other\n", want: 1},
		{name: "BUILDX_BUILDER empty in a step env", doc: image + "    steps:\n      - run: make image\n        env:\n          BUILDX_BUILDER: \"\"\n", want: 1},
		{name: "an unrelated env key", doc: image + "    env:\n      DOCKER_BUILDKIT: \"1\"\n    steps:\n      - run: make image\n"},
	}
	for _, tt := range workflows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var wf workflow
			if err := yaml.Unmarshal([]byte(tt.doc), &wf); err != nil {
				t.Fatalf("decode %q: %v", tt.doc, err)
			}
			if problems := ciBuilderSwitchProblems(wf, "image"); len(problems) != tt.want {
				t.Errorf("ciBuilderSwitchProblems = %q (%d problems), want %d", problems, len(problems), tt.want)
			}
		})
	}

	recipes := []struct {
		// name is the subtest name.
		name string
		// recipe is the image rule's recipe lines.
		recipe []string
		// want is how many problems ciImageRecipeBuilderProblems must report.
		want int
	}{
		{name: "recipe without --builder", recipe: []string{"\t$(DOCKER) buildx build --platform linux/arm64 -t x ."}},
		{name: "recipe with a spaced --builder", recipe: []string{"\t$(DOCKER) buildx build --builder other -t x ."}, want: 1},
		{name: "recipe with --builder=", recipe: []string{"\t$(DOCKER) buildx --builder=other build -t x ."}, want: 1},
		{name: "--builder on two lines", recipe: []string{"\t$(DOCKER) buildx --builder a build .", "\t$(DOCKER) buildx --builder b build ."}, want: 2},
	}
	for _, tt := range recipes {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if problems := ciImageRecipeBuilderProblems(tt.recipe); len(problems) != tt.want {
				t.Errorf("ciImageRecipeBuilderProblems(%q) = %q (%d problems), want %d",
					tt.recipe, problems, len(problems), tt.want)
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
		// step is one step's YAML, decoded into a workflowStep.
		step string
		// want lists the inputs expected to be flagged, in the order driver,
		// endpoint, version, append, use, name; problem i must contain want[i].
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
		{name: "append set", step: "uses: docker/setup-buildx-action@x\nwith:\n  append: |\n    - endpoint: tcp://buildkitd:1234\n", want: []string{"append"}},
		{name: "append empty string", step: "uses: docker/setup-buildx-action@x\nwith:\n  append: \"\"\n", want: []string{"append"}},
		{name: "append under a capitalised key", step: "uses: docker/setup-buildx-action@x\nwith:\n  Append: x\n", want: []string{"append"}},
		{name: "use true", step: "uses: docker/setup-buildx-action@x\nwith:\n  use: true\n"},
		{name: "use quoted true", step: "uses: docker/setup-buildx-action@x\nwith:\n  use: \"true\"\n"},
		{name: "use false", step: "uses: docker/setup-buildx-action@x\nwith:\n  use: false\n", want: []string{"use"}},
		{name: "use quoted false", step: "uses: docker/setup-buildx-action@x\nwith:\n  use: \"false\"\n", want: []string{"use"}},
		{name: "use empty string", step: "uses: docker/setup-buildx-action@x\nwith:\n  use: \"\"\n", want: []string{"use"}},
		{name: "use false under an upper-case key", step: "uses: docker/setup-buildx-action@x\nwith:\n  USE: false\n", want: []string{"use"}},
		{name: "name set", step: "uses: docker/setup-buildx-action@x\nwith:\n  name: builder\n", want: []string{"name"}},
		{name: "a step name is not the name input", step: "name: set up buildx\nuses: docker/setup-buildx-action@x\nwith:\n  driver-opts: image=moby/buildkit@sha256:abc\n"},
		{name: "use false plus name", step: "uses: docker/setup-buildx-action@x\nwith:\n  use: false\n  name: builder\n", want: []string{"use", "name"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var step workflowStep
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
	jobID, check := workflowRunStep(t, wf, ciWorkflowPath, "make check-generated")
	steps := wf.Jobs[jobID].Steps

	tests := []struct {
		// name is the subtest name.
		name string
		// matches reports whether a step is the prerequisite.
		matches func(step workflowStep) bool
	}{
		{
			name:    "setup-go installs the Go toolchain",
			matches: func(step workflowStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-go@") },
		},
		{
			name:    "setup-node installs the Node toolchain",
			matches: func(step workflowStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-node@") },
		},
		{
			name:    "npm ci installs the workspace dependencies",
			matches: func(step workflowStep) bool { return strings.TrimSpace(step.Run) == "npm ci" },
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
func ciMakeTestRaceStep(t *testing.T, wf workflow) (string, int) {
	t.Helper()

	return workflowRunStep(t, wf, ciWorkflowPath, "make test-race")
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
		matches func(step workflowStep) bool
	}{
		{
			name:    "setup-go installs the Go toolchain",
			matches: func(step workflowStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-go@") },
		},
		{
			name:    "setup-node installs the Node toolchain",
			matches: func(step workflowStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-node@") },
		},
		{
			name: "apt-get installs ffmpeg",
			matches: func(step workflowStep) bool {
				run := strings.TrimSpace(step.Run)
				return strings.Contains(run, "apt-get install") && strings.Contains(run, "ffmpeg")
			},
		},
		{
			name:    "npm ci installs the workspace dependencies",
			matches: func(step workflowStep) bool { return strings.TrimSpace(step.Run) == "npm ci" },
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

// TestCIWorkflowRunsTheRootOnlyMediaTests pins scenario 18a: the gate job runs
// `make test-root` after `make test` and after ffmpeg is installed, so the
// media tests that skip under a non-root user run instead of skipping.
func TestCIWorkflowRunsTheRootOnlyMediaTests(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	rootJob, root := workflowRunStep(t, wf, ciWorkflowPath, "make test-root")
	testJob, makeTest := ciMakeTestStep(t, wf)

	// Attributes checked: the two steps share a job, `make test-root` comes
	// later, and an ffmpeg install precedes it
	if rootJob != testJob {
		t.Fatalf("`make test-root` runs in job %s, want the gate's job %s, which already has the "+
			"toolchain and ffmpeg", rootJob, testJob)
	}
	if root <= makeTest {
		t.Errorf("job %s: `make test-root` at step %d runs before `make test` at step %d; the gate reports first",
			rootJob, root, makeTest)
	}
	ffmpeg := slices.ContainsFunc(wf.Jobs[rootJob].Steps[:root], func(step workflowStep) bool {
		run := strings.TrimSpace(step.Run)
		return strings.Contains(run, "apt-get install") && strings.Contains(run, "ffmpeg")
	})
	if !ffmpeg {
		t.Errorf("job %s has no ffmpeg install before `make test-root` at step %d; without it the "+
			"root-only media tests skip", rootJob, root)
	}
}

// TestMakeTestRootRunsTheMediaPackageUnderSudo pins scenario 18b: the target
// compiles as the invoking user and runs only the test binary as root.
func TestMakeTestRootRunsTheMediaPackageUnderSudo(t *testing.T) {
	t.Parallel()

	recipe, ok := makefileRecipe(readRepoFile(t, "Makefile", ""), "test-root")
	if !ok {
		t.Fatal("the Makefile has no test-root: rule")
	}
	// Attributes checked: some recipe line's fields contain every wanted word
	want := []string{"test", "-exec", "sudo", "-count=1", "./internal/media"}
	for _, line := range recipe {
		fields := strings.Fields(line)
		if !slices.ContainsFunc(want, func(w string) bool { return !slices.Contains(fields, w) }) {
			return
		}
	}
	t.Errorf("no test-root recipe line has all of %q as fields: %q", want, recipe)
}

// TestCIWorkflowCrossBuildsLinuxArm64 pins scenario 15: CI runs `make
// addon-image`, and that target still cross-compiles the static linux/arm64
// binary on its way to the image, so dropping a link of the
// addon-image → addon-context → build-linux-arm64 chain fails here.
func TestCIWorkflowCrossBuildsLinuxArm64(t *testing.T) {
	t.Parallel()

	// Attributes checked: some step's trimmed Run equals `make addon-image`
	workflowRunStep(t, loadCIWorkflow(t), ciWorkflowPath, "make addon-image")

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
func ciMakeTestPlaybackStep(t *testing.T, wf workflow) (string, int) {
	t.Helper()

	return workflowRunStep(t, wf, ciWorkflowPath, "make test-playback")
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
		matches func(step workflowStep) bool
	}{
		{
			name:    "setup-go installs the Go toolchain",
			matches: func(step workflowStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-go@") },
		},
		{
			name:    "setup-node installs the Node toolchain",
			matches: func(step workflowStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-node@") },
		},
		{
			name:    "npm ci installs the workspace dependencies",
			matches: func(step workflowStep) bool { return strings.TrimSpace(step.Run) == "npm ci" },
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
	for entry := range strings.SplitSeq(raw, "\n") {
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
		// step is one step's YAML, decoded into a workflowStep.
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

			var step workflowStep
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

// ciCheckWebUIEmbedded is the Makefile target issue #723 adds, and CI runs, to
// fail a build whose server would embed no web client.
const ciCheckWebUIEmbedded = "check-webui-embedded"

// ciWebUIIndex is the bundle entry point the server embeds, relative to the
// directory make runs in: the Makefile's $(WEBUI_DIST)/index.html.
const ciWebUIIndex = "server/internal/webui/dist/index.html"

// ciWebUIIndexCheck matches a shell existence test on ciWebUIIndex — `test` or
// `[`, optionally negated, with -f or -s — the path bare, quoted or behind an
// absolute prefix such as an expanded $(CURDIR).
var ciWebUIIndexCheck = regexp.MustCompile(`(\btest|\[)\s+(!\s+)?-[fs]\s+["']?(\S*/)?` +
	regexp.QuoteMeta(ciWebUIIndex) + `\b`)

// ciMakeCheckWebUIEmbeddedStep finds the step of the CI workflow whose trimmed
// `run` is exactly `make check-webui-embedded`, failing the test if no job has
// one, and returns its job id and step index.
func ciMakeCheckWebUIEmbeddedStep(t *testing.T, wf workflow) (string, int) {
	t.Helper()

	return workflowRunStep(t, wf, ciWorkflowPath, "make "+ciCheckWebUIEmbedded)
}

// TestCIWorkflowChecksTheWebBundleIsEmbedded pins scenario 19a: the gate job
// runs `make check-webui-embedded` after `make test`.
func TestCIWorkflowChecksTheWebBundleIsEmbedded(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	checkJob, check := ciMakeCheckWebUIEmbeddedStep(t, wf)
	testJob, makeTest := ciMakeTestStep(t, wf)

	// Attributes checked: the two steps' job ids are equal, and the check's
	// step index is higher than `make test`'s
	if checkJob != testJob {
		t.Fatalf("`make %s` runs in job %s, want the gate's job %s, which already has both toolchains "+
			"and node_modules", ciCheckWebUIEmbedded, checkJob, testJob)
	}
	if check <= makeTest {
		t.Errorf("job %s: `make %s` at step %d runs before `make test` at step %d; the gate reports first",
			checkJob, ciCheckWebUIEmbedded, check, makeTest)
	}
}

// TestCIWorkflowPreparesTheRunnerBeforeMakeCheckWebUIEmbedded pins scenario
// 19b: each prerequisite of a real bundle build sits earlier in the job that
// runs `make check-webui-embedded`.
func TestCIWorkflowPreparesTheRunnerBeforeMakeCheckWebUIEmbedded(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	jobID, check := ciMakeCheckWebUIEmbeddedStep(t, wf)
	steps := wf.Jobs[jobID].Steps

	tests := []struct {
		// name is the subtest name.
		name string
		// matches reports whether a step is the prerequisite.
		matches func(step workflowStep) bool
	}{
		{
			name:    "setup-go installs the Go toolchain",
			matches: func(step workflowStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-go@") },
		},
		{
			name:    "setup-node installs the Node toolchain",
			matches: func(step workflowStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-node@") },
		},
		{
			name:    "npm ci installs the workspace dependencies",
			matches: func(step workflowStep) bool { return strings.TrimSpace(step.Run) == "npm ci" },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: whether a step before `make
			// check-webui-embedded` in its job matches the prerequisite.
			if !slices.ContainsFunc(steps[:check], tt.matches) {
				t.Errorf("job %s has no such step before `make %s` at step %d", jobID, ciCheckWebUIEmbedded, check)
			}
		})
	}
}

// TestMakeCheckWebUIEmbeddedChecksTheEmbeddedCopyAfterBuilding pins scenario
// 19c: the rule depends on `build`, and its dry run tests for the embedded
// index.html after the server binary is built.
func TestMakeCheckWebUIEmbeddedChecksTheEmbeddedCopyAfterBuilding(t *testing.T) {
	t.Parallel()

	// Attributes checked: the rule line's prerequisites contain `build`
	prereqs, ok := makefilePrereqs(readRepoFile(t, "Makefile", ""), ciCheckWebUIEmbedded)
	if !ok {
		t.Fatalf("the Makefile has no %s: rule; issue #723 adds it so CI fails a build that embeds no "+
			"web client", ciCheckWebUIEmbedded)
	}
	if !slices.Contains(prereqs, "build") {
		t.Errorf("%s: prerequisites = %q, want them to include build, so the check runs on what "+
			"`make build` just produced", ciCheckWebUIEmbedded, prereqs)
	}

	// Attributes checked: the index of the dry run's go build line for
	// bin/mediaserver, and the index of a later line testing ciWebUIIndex
	lines := strings.Split(makeDryRun(t, ciCheckWebUIEmbedded), "\n")
	goBuild := slices.IndexFunc(lines, func(line string) bool {
		fields := strings.Fields(line)
		at := slices.Index(fields, "-o")
		return slices.Contains(fields, "build") && at >= 0 && at+1 < len(fields) &&
			strings.HasSuffix(fields[at+1], "/bin/mediaserver")
	})
	if goBuild < 0 {
		t.Fatalf("make -n %s printed no go build -o …/bin/mediaserver, so it does not reach build:\n%s",
			ciCheckWebUIEmbedded, strings.Join(lines, "\n"))
	}
	if !slices.ContainsFunc(lines[goBuild+1:], ciWebUIIndexCheck.MatchString) {
		t.Errorf("make -n %s printed no `test -f`/`[ -f` on %s after the go build at line %d; the check "+
			"must look at the copy the server embeds, once the build has made it:\n%s",
			ciCheckWebUIEmbedded, ciWebUIIndex, goBuild, strings.Join(lines, "\n"))
	}
}

// TestMakeCheckWebUIEmbeddedFailsWithoutTheBundle pins scenario 19d: with the
// build skipped (`-o build`), the recipe alone fails when the embedded
// index.html is absent and passes when it is there. make runs in a temporary
// directory with -f naming the real Makefile, so the relative
// $(WEBUI_DIST)/index.html resolves under that directory and the repository's
// own build output is never read.
func TestMakeCheckWebUIEmbeddedFailsWithoutTheBundle(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("skipping: make is not on PATH")
	}
	makefile := filepath.Join(makefileRoot(t), "Makefile")

	tests := []struct {
		// name is the subtest name.
		name string
		// present reports whether the test writes ciWebUIIndex before running
		// the target.
		present bool
		// wantFail reports whether the target must exit non-zero.
		wantFail bool
	}{
		{name: "index.html absent fails", present: false, wantFail: true},
		{name: "index.html present passes", present: true, wantFail: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			// The dist directory exists in both cases, as build-web leaves it
			// with only .gitkeep when there is no bundle.
			index := filepath.Join(dir, filepath.FromSlash(ciWebUIIndex))
			dist := filepath.Dir(index)
			if err := os.MkdirAll(dist, 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", dist, err)
			}
			if err := os.WriteFile(filepath.Join(dist, ".gitkeep"), nil, 0o644); err != nil {
				t.Fatalf("write .gitkeep: %v", err)
			}
			if tt.present {
				if err := os.WriteFile(index, []byte("<!doctype html>\n"), 0o644); err != nil {
					t.Fatalf("write %s: %v", index, err)
				}
			}

			cmd := exec.Command("make", "-f", makefile, "-o", "build", ciCheckWebUIEmbedded)
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()

			// Attributes checked: whether make exited non-zero, that a failure
			// is not make's missing-rule error, and that it names index.html
			if strings.Contains(string(out), "No rule to make target") {
				t.Fatalf("make %s: the Makefile has no such target; issue #723 adds it:\n%s",
					ciCheckWebUIEmbedded, out)
			}
			if failed := err != nil; failed != tt.wantFail {
				t.Fatalf("make -o build %s with index.html present=%t: err = %v, want failure=%t:\n%s",
					ciCheckWebUIEmbedded, tt.present, err, tt.wantFail, out)
			}
			if tt.wantFail && !strings.Contains(string(out), "index.html") {
				t.Errorf("make -o build %s failed without naming index.html, so the log does not say "+
					"what is missing:\n%s", ciCheckWebUIEmbedded, out)
			}
		})
	}
}

// ciStoriesJobID is the id of the job issue #647 adds to run every Storybook
// story as a browser test.
const ciStoriesJobID = "stories"

// ciTestStories is the Makefile target that runs the stories in a browser.
const ciTestStories = "test-stories"

// ciMakeTestStoriesStep finds the step of the CI workflow whose trimmed `run`
// is exactly `make test-stories`, failing the test if no job has one, and
// returns its job id and step index.
func ciMakeTestStoriesStep(t *testing.T, wf workflow) (string, int) {
	t.Helper()

	return workflowRunStep(t, wf, ciWorkflowPath, "make "+ciTestStories)
}

// TestCIWorkflowRunsMakeTestStories pins scenario 20a: the workflow runs the
// story browser tests, in a job named for them.
func TestCIWorkflowRunsMakeTestStories(t *testing.T) {
	t.Parallel()

	// Attributes checked: some step's trimmed Run equals `make test-stories`,
	// and its job id is `stories`
	jobID, _ := ciMakeTestStoriesStep(t, loadCIWorkflow(t))
	if jobID != ciStoriesJobID {
		t.Errorf("`make %s` runs in job %s, want job %s", ciTestStories, jobID, ciStoriesJobID)
	}
}

// TestCIWorkflowPreparesTheRunnerBeforeMakeTestStories pins scenario 20b:
// Node, the workspace dependencies and Playwright's Chromium are all in place
// before the job runs `make test-stories`.
func TestCIWorkflowPreparesTheRunnerBeforeMakeTestStories(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	jobID, stories := ciMakeTestStoriesStep(t, wf)
	steps := wf.Jobs[jobID].Steps

	tests := []struct {
		// name is the subtest name.
		name string
		// matches reports whether a step is the prerequisite.
		matches func(step workflowStep) bool
	}{
		{
			name:    "setup-node installs the Node toolchain",
			matches: func(step workflowStep) bool { return strings.HasPrefix(step.Uses, "actions/setup-node@") },
		},
		{
			name:    "npm ci installs the workspace dependencies",
			matches: func(step workflowStep) bool { return strings.TrimSpace(step.Run) == "npm ci" },
		},
		{
			name: "playwright installs Chromium",
			matches: func(step workflowStep) bool {
				return strings.Contains(step.Run, "playwright install") && strings.Contains(step.Run, "chromium")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: whether a step before `make test-stories` in
			// its job matches the prerequisite.
			if !slices.ContainsFunc(steps[:stories], tt.matches) {
				t.Errorf("job %s has no such step before `make %s` at step %d", jobID, ciTestStories, stories)
			}
		})
	}
}

// TestCIWorkflowRunsTheStoriesBesideTheGate pins scenario 20c: `make
// test-stories` runs in its own job, so the gate never needs a browser.
func TestCIWorkflowRunsTheStoriesBesideTheGate(t *testing.T) {
	t.Parallel()

	wf := loadCIWorkflow(t)
	storiesJob, _ := ciMakeTestStoriesStep(t, wf)
	testJob, _ := ciMakeTestStep(t, wf)

	// Attributes checked: the job ids of the two steps differ
	if storiesJob == testJob {
		t.Errorf("job %s runs both `make test` and `make %s`; the story browser tests belong in a "+
			"separate job so the gate needs no browser", storiesJob, ciTestStories)
	}
}

// TestMakeTestStoriesStaysOutOfTheGate pins scenario 20d: the target runs the
// web workspace's test:stories script, `make test` does not depend on it, and
// the default Vitest config the gate and every root-level run load holds no
// browser project.
func TestMakeTestStoriesStaysOutOfTheGate(t *testing.T) {
	t.Parallel()

	makefile := readRepoFile(t, "Makefile", "")

	// Attributes checked: the rule exists, and test's prerequisites exclude it
	if _, ok := makefilePrereqs(makefile, ciTestStories); !ok {
		t.Fatalf("the Makefile has no %s: rule; issue #647 adds it to run every story in a browser",
			ciTestStories)
	}
	testPrereqs, ok := makefilePrereqs(makefile, "test")
	if !ok {
		t.Fatal("the Makefile has no test: rule")
	}
	if slices.Contains(testPrereqs, ciTestStories) {
		t.Errorf("test: depends on %s; the gate must keep working without a browser installed", ciTestStories)
	}

	// Attributes checked: some line of the dry run names the test:stories script
	if out := makeDryRun(t, ciTestStories); !strings.Contains(out, "test:stories") {
		t.Errorf("make -n %s does not run the web workspace's test:stories script:\n%s", ciTestStories, out)
	}

	// Attributes checked: web/vite.config.ts's text has no storybookTest and no browser block
	viteConfig := readRepoFile(t, "web/vite.config.ts", "")
	for _, word := range []string{"storybookTest", "browser:"} {
		if strings.Contains(viteConfig, word) {
			t.Errorf("web/vite.config.ts contains %q; the default `vitest run` must stay browser-free, so the "+
				"story browser tests live in web/vitest.storybook.config.ts", word)
		}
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

	// Attributes checked: each job's Permissions, through jobPermissionsOK
	checkWorkflowJobPermissions(t, loadCIWorkflow(t), ciWorkflowPath)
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
