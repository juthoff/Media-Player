// Tests for the GitHub Actions workflow at .github/workflows/publish-addon.yml
// (issue #776): on a version tag it builds the Home Assistant add-on image and
// pushes it to ghcr.io, under the name deploy/addon/config.yaml's `image` key
// gives the Supervisor, so an install pulls a prebuilt image instead of
// building one on the Pi.
//
// Placement note, same as ci_workflow_test.go's: this sits at the server
// module's root because its subject is a repository-level build file, and it
// reuses workflow_files_test.go's workflow types and helpers (loadWorkflow,
// workflowTriggers, workflowRunStep, checkQemuStep, jobPermissionsOK, and the
// shared rules checkWorkflowGrantsReadOnlyContents,
// checkWorkflowPinsActionsToCommitSHAs, checkWorkflowRunsOnGitHubHostedUbuntu
// and checkWorkflowMatchesTheLocalBuild, #1017). A missing workflow file is a
// failure, not a skip.
//
// Scenarios:
//  1. Triggers — checks: `on` names exactly `push`; push's `tags` is exactly
//     the list [v*]; push carries no `branches`, `branches-ignore` or `paths`
//     key, so only a version tag publishes
//  2. Workflow token — checks: top-level `permissions` is exactly
//     {contents: read}
//  3. Job token — checks: the job that runs the step whose trimmed `run` is
//     exactly `make addon-tag-push TAG="$TAG"` has `permissions` exactly
//     {contents: read, packages: write}, the one scope a ghcr.io push needs;
//     every other job's `permissions` passes jobPermissionsOK
//  4. Supply chain and fidelity — checks: every step's `uses` matches
//     pinnedUses; every job's `runs-on` is a string starting with `ubuntu-`
//     and no job has a `container`; no job or step has `continue-on-error`;
//     no `env` at workflow, job or step level sets CGO_ENABLED
//  5. Build prerequisites — checks: in the job of the step whose trimmed
//     `run` is exactly `make addon-image`, at a lower step index than it: a
//     docker/setup-qemu-action step passing checkQemuStep; steps whose `uses`
//     start with `actions/setup-go@` and `actions/setup-node@`; and a step
//     whose trimmed `run` is `npm ci`
//  6. Tag hand-off — checks: the publish step's `env.TAG` is exactly
//     `${{ github.ref_name }}`
//  7. No script injection — checks: no step's `run`, in any job, contains
//     `${{`, so every expression reaches a script through `env`
//  8. Makefile dry run, skipped without make — checks, for each of the
//     targets addon-tag-push and addon-publish: `make -n <target>
//     TAG=v<version> DOCKER=docker` succeeds and prints a line whose fields
//     are exactly `docker tag mediaplayer-addon:dev <image>:<version>` and one
//     whose fields are exactly `docker push <image>:<version>`, where version
//     and image come from deploy/addon/config.yaml and `{arch}` in the image
//     is replaced by aarch64; for addon-publish, a line whose first fields are
//     `docker build` and which contains `mediaplayer-addon:dev` comes before
//     the docker tag line; for addon-tag-push, no line's first fields are
//     `docker build` and the output does not contain `go build`, so the push
//     target builds nothing (issue #954)
//  9. Refusal, skipped without make — checks, for each of the targets
//     addon-tag-push and addon-publish and each of TAG=v0.0.0-wrong,
//     TAG=v$(ADDON_VERSION) (make syntax, passed as one argument with no shell)
//     and an empty TAG=: `make <target> TAG=<tag> DOCKER=false
//     BIN_DIR=<temp dir>` exits non-zero, its output names v<version>, contains
//     `<target>: ` and not `<other target>: ` (the guard reports $@, and
//     addon-publish refuses before its addon-tag-push sub-make runs), and,
//     where the tag is non-empty, the tag itself — for the make-syntax tag the
//     literal text `$(ADDON_VERSION)`, so the tag was compared as written and
//     not expanded into a match — and it contains neither `go build`, `GOARCH`
//     nor `mediaplayer-addon:dev`, so a tag that is not exactly v<version> is
//     refused before anything is built, tagged or pushed
//  10. No Actions cache — checks: in the publish job, every step whose `uses`
//     starts with `actions/setup-go@` has `with.cache` set to false (the bool
//     or the string "false"), and no step whose `uses` starts with
//     `actions/setup-node@` has a `with.cache` key, so no cache another
//     workflow wrote flows into the public image the packages:write token
//     pushes
//  11. Login after build (issue #954) — checks: in the publish job, the index
//     of the step whose trimmed `run` is `make addon-image` is lower than the
//     index of the step whose `run` contains `docker login ghcr.io` and
//     `--password-stdin`, which is lower than the publish step's; and no
//     value of the build step's `env` contains `secrets.`, so neither the
//     build step's environment nor ~/.docker/config.json holds the registry
//     credential while the image is being built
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
// Makefile's push-only target, handed the tag through the step's env, which
// retags and pushes the image an earlier step built.
const publishRun = `make addon-tag-push TAG="$TAG"`

// buildRun is the trimmed `run` of the step that builds the add-on image,
// before the job logs in to ghcr.io, so the build runs with no registry
// credential written to disk or handed to its environment (issue #954).
const buildRun = "make addon-image"

// publishLocalImage is the tag `make addon-image` gives the image it builds,
// which addon-tag-push retags under the ghcr.io name.
const publishLocalImage = "mediaplayer-addon:dev"

// publishTargets are the Makefile targets that push a release: addon-tag-push
// on its own, and addon-publish, which builds first and then runs it.
var publishTargets = []string{"addon-tag-push", "addon-publish"}

// isLoginStep reports whether step logs in to ghcr.io, reading the password
// from stdin rather than the command line.
func isLoginStep(step workflowStep) bool {
	return strings.Contains(step.Run, "docker login ghcr.io") && strings.Contains(step.Run, "--password-stdin")
}

// lineFieldsPrefix reports whether the whitespace-separated fields of line
// begin with prefix.
func lineFieldsPrefix(line string, prefix ...string) bool {
	fields := strings.Fields(line)
	return len(fields) >= len(prefix) && slices.Equal(fields[:len(prefix)], prefix)
}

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

	checkWorkflowGrantsReadOnlyContents(t, loadPublishWorkflow(t), publishWorkflowPath)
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
// failures, no CGO_ENABLED override — hold here too, through the same shared
// helpers the CI and audit workflow tests call, with publish's own reasons.
func TestPublishWorkflowMatchesTheCIRules(t *testing.T) {
	t.Parallel()

	wf := loadPublishWorkflow(t)

	t.Run("pinned actions", func(t *testing.T) {
		checkWorkflowPinsActionsToCommitSHAs(t, wf, publishWorkflowPath)
	})
	t.Run("hosted runners", func(t *testing.T) {
		checkWorkflowRunsOnGitHubHostedUbuntu(t, wf, publishWorkflowPath, ", want it to run on the hosted runner")
	})
	t.Run("local build", func(t *testing.T) {
		checkWorkflowMatchesTheLocalBuild(t, wf, publishWorkflowPath,
			"a failed publish must fail the run", "a failing step must fail the run")
	})
}

// TestPublishWorkflowPreparesTheRunnerBeforeBuilding pins scenario 5: each
// prerequisite of building the arm64 image sits earlier in its job than the
// build step. The ghcr.io login is not a build prerequisite; scenario 11 pins
// where it goes.
func TestPublishWorkflowPreparesTheRunnerBeforeBuilding(t *testing.T) {
	t.Parallel()

	wf := loadPublishWorkflow(t)
	jobID, build := workflowRunStep(t, wf, publishWorkflowPath, buildRun)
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: whether a step before the build step in its
			// job matches the prerequisite, and that step's configuration
			i := slices.IndexFunc(steps[:build], tt.matches)
			if i < 0 {
				t.Fatalf("job %s has no such step before `%s` at step %d", jobID, buildRun, build)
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
// tag matching the manifest version, addon-tag-push and addon-publish both
// retag the locally built image under the manifest's ghcr.io name and that
// version, and push it; addon-publish builds the image first, and
// addon-tag-push builds nothing, so the workflow can log in between the two.
func TestAddonPublishTagsAndPushesTheManifestRelease(t *testing.T) {
	t.Parallel()

	version, image := publishManifestRelease(t)
	if image == "" {
		t.Fatalf("%s/config.yaml has no image; issue #776 names the ghcr.io package there", addonDir)
	}
	ref := strings.ReplaceAll(image, "{arch}", "aarch64") + ":" + version
	tagFields := []string{"docker", "tag", publishLocalImage, ref}

	tests := []struct {
		// target is the Makefile target dry-run.
		target string
		// builds reports whether the target builds the image before tagging it.
		builds bool
	}{
		{target: "addon-tag-push", builds: false},
		{target: "addon-publish", builds: true},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			t.Parallel()

			out := makeDryRun(t, tt.target, "TAG=v"+version, "DOCKER=docker")
			outLines := slices.Collect(strings.Lines(out))
			// lineIndex returns the index of the first line of out that
			// matches, or -1.
			lineIndex := func(matches func(line string) bool) int { return slices.IndexFunc(outLines, matches) }
			tagLine := lineIndex(func(line string) bool { return slices.Equal(strings.Fields(line), tagFields) })

			lines := []struct {
				// name is the subtest name.
				name string
				// want are the exact fields of one line the dry run must print.
				want []string
			}{
				{name: "tags the local image with the release", want: tagFields},
				{name: "pushes the release", want: []string{"docker", "push", ref}},
			}
			for _, line := range lines {
				t.Run(line.name, func(t *testing.T) {
					// Attributes checked: the fields of each printed line
					if lineIndex(func(l string) bool { return slices.Equal(strings.Fields(l), line.want) }) < 0 {
						t.Errorf("make -n %s TAG=v%s printed no line %q:\n%s",
							tt.target, version, strings.Join(line.want, " "), out)
					}
				})
			}

			if tt.builds {
				t.Run("builds the local image before tagging it", func(t *testing.T) {
					// Attributes checked: the index of the docker build line
					// naming the local image, against the docker tag line's
					buildLine := lineIndex(func(line string) bool {
						return lineFieldsPrefix(line, "docker", "build") && strings.Contains(line, publishLocalImage)
					})
					if buildLine < 0 || tagLine < 0 || buildLine > tagLine {
						t.Errorf("make -n %s TAG=v%s: docker build of %s at line %d, docker tag at line %d; "+
							"want a build line before the tag line:\n%s",
							tt.target, version, publishLocalImage, buildLine, tagLine, out)
					}
				})
				return
			}
			t.Run("builds nothing", func(t *testing.T) {
				// Attributes checked: presence of a docker build line and of
				// the text go build in the dry run
				if i := lineIndex(func(line string) bool { return lineFieldsPrefix(line, "docker", "build") }); i >= 0 {
					t.Errorf("make -n %s TAG=v%s runs docker build at line %d; the push-only target must not "+
						"build, so the workflow can log in after the build:\n%s", tt.target, version, i, out)
				}
				if strings.Contains(out, "go build") {
					t.Errorf("make -n %s TAG=v%s runs go build; the push-only target must not build:\n%s",
						tt.target, version, out)
				}
			})
		})
	}
}

// TestAddonPublishRefusesAMismatchedTag pins scenario 9: a tag that is not
// exactly v<manifest version> — a wrong version, make syntax that would
// expand to the right one, or nothing — stops addon-tag-push and
// addon-publish before either builds, tags or pushes anything, with a message
// naming the refusing target and the version the manifest expects.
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
	for _, target := range publishTargets {
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			// other is the release target this subtest does not run, whose
			// name a refusal from target must not carry.
			// INVARIANT: publishTargets holds exactly two targets; a third goes unchecked here.
			other := publishTargets[0]
			if other == target {
				other = publishTargets[1]
			}

			for _, tc := range tags {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()

					// BIN_DIR points at a temporary directory so that, should the
					// refusal regress, the build it lets through cannot touch the
					// checkout's bin/; DOCKER=false makes any docker call fail
					// rather than reach a daemon.
					cmd := exec.Command("make", target, "TAG="+tc.tag, "DOCKER=false", "BIN_DIR="+t.TempDir())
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
							why:  fmt.Sprintf("make %s succeeded with TAG=%q, which is not v%s", target, tc.tag, version),
						},
						{
							name: "names the manifest version",
							ok:   strings.Contains(out, "v"+version),
							why:  "output does not name v" + version + ", the tag the manifest expects",
						},
						{
							// The guard names $@, so a refusal says which target
							// refused, never the other one; addon-publish refuses
							// before it reaches its addon-tag-push sub-make.
							name: "names the refusing target",
							ok:   strings.Contains(out, target+": ") && !strings.Contains(out, other+": "),
							why:  "output does not name " + target + " as the target refusing, or names " + other,
						},
						{
							name: "refuses before building",
							ok:   !strings.Contains(out, "go build") && !strings.Contains(out, "GOARCH"),
							why:  "output shows a build ran before the tag was checked",
						},
						{
							name: "refuses before tagging or pushing",
							ok:   !strings.Contains(out, publishLocalImage),
							why:  "output names " + publishLocalImage + ", so an image was built, tagged or pushed before the tag was checked",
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
								t.Errorf("make %s TAG=%q: %s (exit error: %v)\noutput:\n%s",
									target, tc.tag, tt.why, err, out)
							}
						})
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

// TestPublishWorkflowLogsInAfterBuilding pins scenario 11 (issue #954): the
// publish job builds the image, then logs in to ghcr.io, then pushes, so the
// login has not yet written the registry credential to ~/.docker/config.json
// while the build runs code from the checkout and its dependencies. The build
// still shares the job with the token, so this narrows exposure rather than
// isolating it.
func TestPublishWorkflowLogsInAfterBuilding(t *testing.T) {
	t.Parallel()

	wf := loadPublishWorkflow(t)
	jobID, publish := workflowRunStep(t, wf, publishWorkflowPath, publishRun)
	steps := wf.Jobs[jobID].Steps
	build := slices.IndexFunc(steps, func(step workflowStep) bool { return strings.TrimSpace(step.Run) == buildRun })
	login := slices.IndexFunc(steps, isLoginStep)

	tests := []struct {
		// name is the subtest name.
		name string
		// check reports what is wrong with the step order or the build step.
		check func(t *testing.T)
	}{
		{
			name: "the build step precedes the login",
			check: func(t *testing.T) {
				if build < 0 || login < 0 || build > login {
					t.Errorf("job %s: `%s` at step %d, docker login ghcr.io --password-stdin at step %d; "+
						"want the build before the login (-1 means absent)", jobID, buildRun, build, login)
				}
			},
		},
		{
			name: "the login precedes the publish step",
			check: func(t *testing.T) {
				if login < 0 || login > publish {
					t.Errorf("job %s: docker login ghcr.io --password-stdin at step %d, `%s` at step %d; "+
						"want the login before the push (-1 means absent)", jobID, login, publishRun, publish)
				}
			},
		},
		{
			name: "the build step is handed no secret",
			check: func(t *testing.T) {
				if build < 0 {
					t.Fatalf("job %s has no step with `run: %s`", jobID, buildRun)
				}
				for key, value := range steps[build].Env {
					if strings.Contains(fmt.Sprint(value), "secrets.") {
						t.Errorf("job %s step %d (%s) env.%s = %v; the build must run without a secret",
							jobID, build, steps[build].label(), key, value)
					}
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the publish job's step indexes of the build,
			// login and publish steps, and the build step's Env values
			tt.check(t)
		})
	}
}
