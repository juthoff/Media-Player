// Tests for the GitHub Actions workflow at .github/workflows/publish-addon.yml
// (issue #776): on a version tag it builds the Home Assistant add-on image and
// pushes it to ghcr.io, under the name deploy/addon/config.yaml's `image` key
// gives the Supervisor, so an install pulls a prebuilt image instead of
// building one on the Pi.
//
// Placement note, same as ci_workflow_test.go's: this sits at the server
// module's root because its subject is a repository-level build file, and it
// reuses workflow_files_test.go's workflow types and helpers (loadWorkflow,
// workflowTriggers, workflowRunStep, pinnedUses, checkQemuStep,
// jobPermissionsOK). A missing workflow file is a failure, not a skip.
//
// Scenarios:
//  1. Triggers — checks: `on` names exactly `push`; push's `tags` is exactly
//     the list [v*]; push carries no `branches`, `branches-ignore` or `paths`
//     key, so only a version tag publishes
//  2. Workflow token — checks: top-level `permissions` is exactly
//     {contents: read}
//  3. Job token — checks: the job that runs the step whose trimmed `run` is
//     exactly `make addon-publish TAG="$TAG"` has `permissions` exactly
//     {contents: read, packages: write}, the one scope a ghcr.io push needs;
//     every other job's `permissions` passes jobPermissionsOK
//  4. Supply chain and fidelity — checks: every step's `uses` matches
//     pinnedUses; every job's `runs-on` is a string starting with `ubuntu-`
//     and no job has a `container`; no job or step has `continue-on-error`;
//     no `env` at workflow, job or step level sets CGO_ENABLED
//  5. Prerequisites — checks: in the publish job, at a lower step index than
//     `make addon-publish`: a docker/setup-qemu-action step passing
//     checkQemuStep; steps whose `uses` start with `actions/setup-go@` and
//     `actions/setup-node@`; a step whose trimmed `run` is `npm ci`; and a
//     step whose `run` contains `docker login ghcr.io` and `--password-stdin`
//  6. Tag hand-off — checks: the publish step's `env.TAG` is exactly
//     `${{ github.ref_name }}`
//  7. No script injection — checks: no step's `run`, in any job, contains
//     `${{`, so every expression reaches a script through `env`
//  8. Makefile dry run, skipped without make — checks: `make -n addon-publish
//     TAG=v<version> DOCKER=docker` succeeds and prints a line whose fields
//     are exactly `docker tag mediaplayer-addon:dev <image>:<version>` and one
//     whose fields are exactly `docker push <image>:<version>`, where version
//     and image come from deploy/addon/config.yaml and `{arch}` in the image
//     is replaced by aarch64
//  9. Refusal, skipped without make — checks, for each of TAG=v0.0.0-wrong,
//     TAG=v$(ADDON_VERSION) (make syntax, passed as one argument with no shell)
//     and an empty TAG=: `make addon-publish TAG=<tag> DOCKER=false
//     BIN_DIR=<temp dir>` exits non-zero, its output names v<version> and,
//     where the tag is non-empty, the tag itself — for the make-syntax tag the
//     literal text `$(ADDON_VERSION)`, so the tag was compared as written and
//     not expanded into a match — and it contains neither `go build` nor
//     `GOARCH`, so a tag that is not exactly v<version> is refused before
//     anything is built or pushed
//  10. No Actions cache — checks: in the publish job, every step whose `uses`
//     starts with `actions/setup-go@` has `with.cache` set to false (the bool
//     or the string "false"), and no step whose `uses` starts with
//     `actions/setup-node@` has a `with.cache` key, so no cache another
//     workflow wrote flows into the public image the packages:write token
//     pushes
package server_test

import (
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// publishWorkflowPath is the workflow file under test, relative to the
// repository root makefileRoot finds.
const publishWorkflowPath = ".github/workflows/publish-addon.yml"

// publishRun is the trimmed `run` of the step that publishes the image: the
// Makefile's own target, handed the tag through the step's env.
const publishRun = `make addon-publish TAG="$TAG"`

// publishLocalImage is the tag `make addon-image` gives the image it builds,
// which addon-publish retags under the ghcr.io name.
const publishLocalImage = "mediaplayer-addon:dev"

// loadPublishWorkflow reads and parses the workflow under test through
// loadWorkflow, naming issue #776 when the file is missing.
func loadPublishWorkflow(t *testing.T) workflow {
	t.Helper()

	return loadWorkflow(t, publishWorkflowPath,
		"issue #776 needs a workflow there that publishes the add-on image to ghcr.io on version tags")
}

// publishManifestRelease returns the `version` and `image` of the add-on
// manifest, failing the test if version is not a non-empty string. image is
// empty when the key is absent; a caller that needs it checks.
func publishManifestRelease(t *testing.T) (version, image string) {
	t.Helper()

	var manifest struct {
		// Version is the add-on release the Supervisor shows.
		Version string `yaml:"version"`
		// Image is the registry name the Supervisor pulls, with `{arch}` in it.
		Image string `yaml:"image"`
	}
	if err := yaml.Unmarshal(readAddonFile(t, "config.yaml"), &manifest); err != nil {
		t.Fatalf("parse %s/config.yaml: %v", addonDir, err)
	}
	if manifest.Version == "" {
		t.Fatalf("%s/config.yaml has no version", addonDir)
	}
	return manifest.Version, manifest.Image
}

// TestPublishWorkflowTriggersOnVersionTagsOnly pins scenario 1: a push of a
// v* tag publishes, and nothing else does.
func TestPublishWorkflowTriggersOnVersionTagsOnly(t *testing.T) {
	t.Parallel()

	triggers := workflowTriggers(t, loadPublishWorkflow(t).On)

	t.Run("on names exactly push", func(t *testing.T) {
		// Attributes checked: the set of event names under `on`
		if _, ok := triggers["push"]; !ok || len(triggers) != 1 {
			t.Errorf("`on` = %v, want exactly push; a pull request or a manual run must not publish", triggers)
		}
	})

	push, _ := triggers["push"].(map[string]any)

	t.Run("push tags are exactly v*", func(t *testing.T) {
		// Attributes checked: on.push.tags
		tags, ok := push["tags"].([]any)
		if !ok || len(tags) != 1 || tags[0] != "v*" {
			t.Errorf("on.push.tags = %v (%T), want exactly [v*]", push["tags"], push["tags"])
		}
	})

	for _, key := range []string{"branches", "branches-ignore", "paths"} {
		t.Run("push has no "+key+" filter", func(t *testing.T) {
			// Attributes checked: presence of on.push.<key>
			if value, ok := push[key]; ok {
				t.Errorf("on.push.%s = %v; a branch or path filter beside tags would make a push to that "+
					"branch publish, or a tag push skip publishing", key, value)
			}
		})
	}
}

// TestPublishWorkflowGrantsReadOnlyContents pins scenario 2: the token is
// read-only unless a job says otherwise.
func TestPublishWorkflowGrantsReadOnlyContents(t *testing.T) {
	t.Parallel()

	// Attributes checked: top-level Permissions
	perms, ok := loadPublishWorkflow(t).Permissions.(map[string]any)
	if !ok || len(perms) != 1 || perms["contents"] != "read" {
		t.Errorf("top-level permissions = %v, want exactly map[contents:read]", perms)
	}
}

// TestPublishWorkflowWidensOnlyThePublishJob pins scenario 3: only the job
// that pushes the image may write packages, and it may write nothing else.
func TestPublishWorkflowWidensOnlyThePublishJob(t *testing.T) {
	t.Parallel()

	wf := loadPublishWorkflow(t)
	publishJob, _ := workflowRunStep(t, wf, publishWorkflowPath, publishRun)

	for _, id := range sortedJobIDs(wf) {
		t.Run(id, func(t *testing.T) {
			perms := wf.Jobs[id].Permissions
			if id != publishJob {
				// Attributes checked: this job's Permissions, through jobPermissionsOK
				if !jobPermissionsOK(perms) {
					t.Errorf("job %s permissions = %v, want the key absent or exactly {contents: read}; only "+
						"the publish job %s pushes", id, perms, publishJob)
				}
				return
			}
			// Attributes checked: the publish job's Permissions map
			m, ok := perms.(map[string]any)
			if !ok || len(m) != 2 || m["contents"] != "read" || m["packages"] != "write" {
				t.Errorf("job %s permissions = %v (%T), want exactly {contents: read, packages: write}",
					id, perms, perms)
			}
		})
	}
}

// TestPublishWorkflowMatchesTheCIRules pins scenario 4: the rules the CI
// workflow keeps — pinned actions, hosted Ubuntu runners, no tolerated
// failures, no CGO_ENABLED override — hold here too.
func TestPublishWorkflowMatchesTheCIRules(t *testing.T) {
	t.Parallel()

	wf := loadPublishWorkflow(t)

	t.Run("workflow env", func(t *testing.T) {
		// Attributes checked: presence of env.CGO_ENABLED
		if _, ok := wf.Env["CGO_ENABLED"]; ok {
			t.Errorf("workflow env sets CGO_ENABLED; the Makefile owns that value")
		}
	})
	for _, id := range sortedJobIDs(wf) {
		t.Run("job "+id, func(t *testing.T) {
			job := wf.Jobs[id]
			// Attributes checked: RunsOn, Container, ContinueOnError and Env
			// of the job, then Uses, ContinueOnError and Env of every step
			runsOn, ok := job.RunsOn.(string)
			if !ok || !strings.HasPrefix(runsOn, "ubuntu-") {
				t.Errorf("job %s runs-on = %v (%T), want a string starting with ubuntu-", id, job.RunsOn, job.RunsOn)
			}
			if job.Container.Kind != 0 {
				t.Errorf("job %s has a `container` key, want it to run on the hosted runner", id)
			}
			if job.ContinueOnError.Kind != 0 {
				t.Errorf("job %s has continue-on-error; a failed publish must fail the run", id)
			}
			if _, ok := job.Env["CGO_ENABLED"]; ok {
				t.Errorf("job %s env sets CGO_ENABLED; the Makefile owns that value", id)
			}
			for i, step := range job.Steps {
				if step.Uses != "" && !pinnedUses.MatchString(step.Uses) {
					t.Errorf("job %s step %d: uses %q, want owner/repo@<40 lowercase hex commit SHA>",
						id, i, step.Uses)
				}
				if step.ContinueOnError.Kind != 0 {
					t.Errorf("job %s step %d (%s) has continue-on-error; a failing step must fail the run",
						id, i, step.label())
				}
				if _, ok := step.Env["CGO_ENABLED"]; ok {
					t.Errorf("job %s step %d (%s) env sets CGO_ENABLED; the Makefile owns that value",
						id, i, step.label())
				}
			}
		})
	}
}

// TestPublishWorkflowPreparesTheRunnerBeforePublishing pins scenario 5: each
// prerequisite of building and pushing the arm64 image sits earlier in the
// publish job.
func TestPublishWorkflowPreparesTheRunnerBeforePublishing(t *testing.T) {
	t.Parallel()

	wf := loadPublishWorkflow(t)
	jobID, publish := workflowRunStep(t, wf, publishWorkflowPath, publishRun)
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
		{
			name: "docker login to ghcr.io reads the password from stdin",
			matches: func(step workflowStep) bool {
				return strings.Contains(step.Run, "docker login ghcr.io") && strings.Contains(step.Run, "--password-stdin")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: whether a step before the publish step in its
			// job matches the prerequisite, and that step's configuration
			i := slices.IndexFunc(steps[:publish], tt.matches)
			if i < 0 {
				t.Fatalf("job %s has no such step before `%s` at step %d", jobID, publishRun, publish)
			}
			if tt.check != nil {
				tt.check(t, steps[i])
			}
		})
	}
}

// TestPublishWorkflowHandsTheTagThroughEnv pins scenario 6: the publish step
// gets the pushed tag's name, and gets it as an environment variable.
func TestPublishWorkflowHandsTheTagThroughEnv(t *testing.T) {
	t.Parallel()

	wf := loadPublishWorkflow(t)
	jobID, publish := workflowRunStep(t, wf, publishWorkflowPath, publishRun)

	// Attributes checked: the publish step's Env["TAG"]
	const want = "${{ github.ref_name }}"
	if got := wf.Jobs[jobID].Steps[publish].Env["TAG"]; got != want {
		t.Errorf("job %s step %d env.TAG = %v, want %q", jobID, publish, got, want)
	}
}

// TestPublishWorkflowKeepsExpressionsOutOfScripts pins scenario 7: no
// expression is expanded into a shell script, where a crafted tag name could
// run as code.
func TestPublishWorkflowKeepsExpressionsOutOfScripts(t *testing.T) {
	t.Parallel()

	wf := loadPublishWorkflow(t)
	for _, id := range sortedJobIDs(wf) {
		t.Run(id, func(t *testing.T) {
			// Attributes checked: every step's Run, for the substring ${{
			for i, step := range wf.Jobs[id].Steps {
				if strings.Contains(step.Run, "${{") {
					t.Errorf("job %s step %d (%s) expands an expression in `run`; pass it through `env` "+
						"so it is data, not script", id, i, step.label())
				}
			}
		})
	}
}

// TestAddonPublishTagsAndPushesTheManifestRelease pins scenario 8: for the
// tag matching the manifest version, addon-publish retags the locally built
// image under the manifest's ghcr.io name and that version, and pushes it.
func TestAddonPublishTagsAndPushesTheManifestRelease(t *testing.T) {
	t.Parallel()

	version, image := publishManifestRelease(t)
	if image == "" {
		t.Fatalf("%s/config.yaml has no image; issue #776 names the ghcr.io package there", addonDir)
	}
	ref := strings.ReplaceAll(image, "{arch}", "aarch64") + ":" + version
	out := makeDryRun(t, "addon-publish", "TAG=v"+version, "DOCKER=docker")

	tests := []struct {
		// name is the subtest name.
		name string
		// want are the exact fields of one line the dry run must print.
		want []string
	}{
		{name: "tags the local image with the release", want: []string{"docker", "tag", publishLocalImage, ref}},
		{name: "pushes the release", want: []string{"docker", "push", ref}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the fields of each printed line
			for line := range strings.Lines(out) {
				if slices.Equal(strings.Fields(line), tt.want) {
					return
				}
			}
			t.Errorf("make -n addon-publish TAG=v%s printed no line %q:\n%s",
				version, strings.Join(tt.want, " "), out)
		})
	}
}

// TestAddonPublishRefusesAMismatchedTag pins scenario 9: a tag that is not
// exactly v<manifest version> — a wrong version, make syntax that would
// expand to the right one, or nothing — stops addon-publish before it builds
// anything, with a message naming the version the manifest expects.
func TestAddonPublishRefusesAMismatchedTag(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("skipping: make is not on PATH")
	}
	version, _ := publishManifestRelease(t)
	root := makefileRoot(t)

	tags := []struct {
		// name is the subtest name.
		name string
		// tag is the TAG value handed to make, as one argument with no shell.
		tag string
		// echoed is the text the refusal must repeat from the tag, or empty
		// when the tag has nothing to repeat.
		echoed string
	}{
		{name: "a different version", tag: "v0.0.0-wrong", echoed: "v0.0.0-wrong"},
		{
			// Expanded, this would equal v<version> and pass the check; it must
			// be compared, and reported, as the literal text it is.
			name:   "make syntax is taken literally",
			tag:    "v$(ADDON_VERSION)",
			echoed: "$(ADDON_VERSION)",
		},
		{name: "an empty tag", tag: ""},
	}
	for _, tc := range tags {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// BIN_DIR points at a temporary directory so that, should the
			// refusal regress, the build it lets through cannot touch the
			// checkout's bin/; DOCKER=false makes any docker call fail rather
			// than reach a daemon.
			cmd := exec.Command("make", "addon-publish", "TAG="+tc.tag, "DOCKER=false", "BIN_DIR="+t.TempDir())
			cmd.Dir = root
			raw, err := cmd.CombinedOutput()
			out := string(raw)

			// expectation is one claim about the run.
			type expectation struct {
				// name is the subtest name.
				name string
				// ok reports whether the run met the expectation.
				ok bool
				// why is the failure message.
				why string
			}
			tests := []expectation{
				{
					name: "exits non-zero",
					ok:   err != nil,
					why:  fmt.Sprintf("make addon-publish succeeded with TAG=%q, which is not v%s", tc.tag, version),
				},
				{
					name: "names the manifest version",
					ok:   strings.Contains(out, "v"+version),
					why:  "output does not name v" + version + ", the tag the manifest expects",
				},
				{
					name: "refuses before building",
					ok:   !strings.Contains(out, "go build") && !strings.Contains(out, "GOARCH"),
					why:  "output shows a build ran before the tag was checked",
				},
			}
			// An empty tag has nothing to repeat, and a row for it could not fail.
			if tc.echoed != "" {
				tests = append(tests, expectation{
					name: "names the tag",
					ok:   strings.Contains(out, tc.echoed),
					why:  "output does not repeat " + tc.echoed + " from the tag as written",
				})
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					// Attributes checked: make's exit status and combined output
					if !tt.ok {
						t.Errorf("TAG=%q: %s (exit error: %v)\noutput:\n%s", tc.tag, tt.why, err, out)
					}
				})
			}
		})
	}
}

// TestPublishWorkflowUsesNoActionsCache pins scenario 10: the publish job
// restores no Actions cache, Go's or npm's, since a cache another workflow
// wrote would flow into the public image this job's token can push.
func TestPublishWorkflowUsesNoActionsCache(t *testing.T) {
	t.Parallel()

	wf := loadPublishWorkflow(t)
	jobID, _ := workflowRunStep(t, wf, publishWorkflowPath, publishRun)
	steps := wf.Jobs[jobID].Steps

	tests := []struct {
		// name is the subtest name.
		name string
		// action is the `uses` prefix of the steps the row checks.
		action string
		// check reports what is wrong with one matching step's inputs.
		check func(t *testing.T, i int, step workflowStep)
	}{
		{
			// setup-go caches by default, so the input must be present and off.
			name:   "setup-go turns its cache off",
			action: "actions/setup-go@",
			check: func(t *testing.T, i int, step workflowStep) {
				if cache, ok := step.With["cache"]; !ok || fmt.Sprint(cache) != "false" {
					t.Errorf("job %s step %d (%s) with.cache = %v (set: %t), want false; setup-go restores "+
						"a module and build cache unless told not to", jobID, i, step.label(), cache, ok)
				}
			},
		},
		{
			// setup-node caches only when asked, so the input must be absent.
			name:   "setup-node is given no cache",
			action: "actions/setup-node@",
			check: func(t *testing.T, i int, step workflowStep) {
				if cache, ok := step.With["cache"]; ok {
					t.Errorf("job %s step %d (%s) with.cache = %v, want the key absent so no npm cache is "+
						"restored", jobID, i, step.label(), cache)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: with.cache of every publish-job step whose
			// uses starts with the row's action
			found := false
			for i, step := range steps {
				if strings.HasPrefix(step.Uses, tt.action) {
					found = true
					tt.check(t, i, step)
				}
			}
			if !found {
				t.Fatalf("job %s has no %s step; scenario 5 expects one", jobID, tt.action)
			}
		})
	}
}
