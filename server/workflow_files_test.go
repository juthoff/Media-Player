// Shared helpers for the GitHub Actions workflow tests at the server module's
// root (issue #909): the workflow document types, the loader, the readers that
// find a trigger or a step, the walker over a job's env maps (#1058), the pin
// patterns, and the property checks that
// ci.yml, audit.yml and publish-addon.yml are all held to. They used to live
// in ci_workflow_test.go under a `ci` prefix, which stopped being true once
// the audit and publish tests reused them.
//
// Placement note, same as repo_files_test.go's: the workflows are
// repository-level build files, not server behaviour, and the server module is
// the only Go module `make test` runs. Every read goes through readRepoFile,
// so a test skips loudly when the module has no surrounding repository and
// fails when the repository is there but the workflow is not.
//
// The workflows are parsed with go.yaml.in/yaml/v3. The YAML 1.1 gotcha — `on`
// read as the boolean true — does not apply: yaml/v3 keeps `on` as the string
// key "on" when decoding into a string-keyed map or a tagged struct field.
//
// The pure rule, jobPermissionsOK, and the walker, eachWorkflowEnv, are
// pinned by workflow_helpers_test.go.
package server_test

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// pinnedUses matches a `uses` value pinned to a full commit SHA: an
// owner/repo pair, an optional path inside that repository (as in
// github/codeql-action/init), then `@` and exactly 40 lowercase hex digits.
var pinnedUses = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+(/[A-Za-z0-9_./-]+)?@[0-9a-f]{40}$`)

// pinnedImage matches a container image reference that ends in a sha256
// digest — `@sha256:` and exactly 64 lowercase hex digits — so the image
// cannot move under the workflow the way a tag such as :latest can.
var pinnedImage = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)

// workflow is the subset of a GitHub Actions workflow document these tests
// read.
type workflow struct {
	// On is the `on` trigger block, kept untyped because GitHub accepts a
	// single event name, a list of names, or a map of name to filter.
	On any `yaml:"on"`
	// Permissions is the top-level `permissions` block, untyped because
	// GitHub accepts both a map and the shorthand strings read-all/write-all.
	Permissions any `yaml:"permissions"`
	// Env is the workflow-level `env` map.
	Env map[string]any `yaml:"env"`
	// Jobs maps each job id to its definition.
	Jobs map[string]workflowJob `yaml:"jobs"`
}

// workflowJob is the subset of one workflow job these tests read.
type workflowJob struct {
	// RunsOn is the job's `runs-on`, untyped because GitHub accepts a label
	// string, a list of labels, or a group/labels map.
	RunsOn any `yaml:"runs-on"`
	// Permissions is the job's `permissions` block, untyped for the same
	// reason as workflow.Permissions; nil when the key is absent.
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
	// Needs is the job's `needs`, untyped because GitHub accepts a single job
	// id string or a list of ids; nil when the key is absent.
	Needs any `yaml:"needs"`
	// Outputs maps each of the job's output names to its expression, nil when
	// the job declares no `outputs`.
	Outputs map[string]any `yaml:"outputs"`
	// Steps are the job's steps in execution order.
	Steps []workflowStep `yaml:"steps"`
}

// workflowStep is the subset of one job step these tests read.
type workflowStep struct {
	// Name is the step's display name, used only in failure messages.
	Name string `yaml:"name"`
	// ID is the step's `id`, which later steps and the job's `outputs` use to
	// read its outputs; empty when the key is absent.
	ID string `yaml:"id"`
	// Uses is the action reference, empty for a `run` step.
	Uses string `yaml:"uses"`
	// Run is the shell script, empty for a `uses` step.
	Run string `yaml:"run"`
	// With holds the action inputs of a `uses` step.
	With map[string]any `yaml:"with"`
	// Env is the step-level `env` map.
	Env map[string]any `yaml:"env"`
	// WorkingDirectory is the step's `working-directory`, the directory its
	// `run` script starts in; empty when the key is absent, which means the
	// workspace.
	WorkingDirectory string `yaml:"working-directory"`
	// ContinueOnError is the step's `continue-on-error` key as a raw node; a
	// non-zero Kind means the key is present.
	ContinueOnError yaml.Node `yaml:"continue-on-error"`
}

// label renders a step for a failure message: its name if it has one,
// otherwise its `uses` or `run`.
func (s workflowStep) label() string {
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
func loadWorkflow(t *testing.T, rel, missing string) workflow {
	t.Helper()

	var wf workflow
	if err := yaml.Unmarshal([]byte(readRepoFile(t, rel, missing)), &wf); err != nil {
		t.Fatalf("parse %s: %v", rel, err)
	}
	if len(wf.Jobs) == 0 {
		t.Fatalf("%s defines no jobs", rel)
	}
	return wf
}

// sortedJobIDs returns the workflow's job ids in a stable order, so failure
// messages and iteration do not depend on map order.
func sortedJobIDs(wf workflow) []string {
	ids := make([]string, 0, len(wf.Jobs))
	for id := range wf.Jobs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// workflowTriggers normalises the `on` block into a map from event name to
// that event's configuration (nil when the event is listed without any).
func workflowTriggers(t *testing.T, on any) map[string]any {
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

// workflowRunStep finds the first step, in sorted job order, of wf (the
// workflow at rel, named in the failure message) whose trimmed `run` is
// exactly cmd, failing the test if no job has one, and returns its job id and
// step index.
func workflowRunStep(t *testing.T, wf workflow, rel, cmd string) (string, int) {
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

// eachWorkflowEnv calls fn with the job-level `env` of job jobID in wf, then
// with each of its steps' `env` in step order, visiting no other job. where is
// "" for the job and "step <i> (<label>) " for a step, so "job <id> " + where +
// "env" names the map in a failure message. A key that is absent reaches fn as
// a nil map.
func eachWorkflowEnv(wf workflow, jobID string, fn func(where string, env map[string]any)) {
	job := wf.Jobs[jobID]
	fn("", job.Env)
	for i, step := range job.Steps {
		fn(fmt.Sprintf("step %d (%s) ", i, step.label()), step.Env)
	}
}

// jobPermissionsOK reports whether perms, a job's decoded `permissions`
// value, leaves the token no wider than read-only contents: either the key is
// absent (nil, so the top-level block applies) or it is exactly
// {contents: read}.
func jobPermissionsOK(perms any) bool {
	if perms == nil {
		return true
	}
	m, ok := perms.(map[string]any)
	return ok && len(m) == 1 && m["contents"] == "read"
}

// checkWorkflowJobPermissions fails the test once for every job of wf, the
// workflow at rel, whose `permissions` block jobPermissionsOK rejects.
func checkWorkflowJobPermissions(t *testing.T, wf workflow, rel string) {
	t.Helper()

	for _, id := range sortedJobIDs(wf) {
		if perms := wf.Jobs[id].Permissions; !jobPermissionsOK(perms) {
			t.Errorf("%s job %s permissions = %v (%T), want the key absent or exactly {contents: read} — "+
				"a job-level block replaces the top-level one, so anything else widens that job's token",
				rel, id, perms, perms)
		}
	}
}

// checkWorkflowGrantsReadOnlyContents fails the test unless the top-level
// `permissions` block of wf, the workflow at rel, is exactly {contents: read},
// so the workflow token can read the repository and nothing else.
func checkWorkflowGrantsReadOnlyContents(t *testing.T, wf workflow, rel string) {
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
// pinnedUses, so no step follows a tag or branch that can be moved under it.
func checkWorkflowPinsActionsToCommitSHAs(t *testing.T, wf workflow, rel string) {
	t.Helper()

	for _, id := range sortedJobIDs(wf) {
		t.Run(id, func(t *testing.T) {
			// Attributes checked: each non-empty step.Uses matches pinnedUses
			for i, step := range wf.Jobs[id].Steps {
				if step.Uses != "" && !pinnedUses.MatchString(step.Uses) {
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
func checkWorkflowRunsOnGitHubHostedUbuntu(t *testing.T, wf workflow, rel, containerWhy string) {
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
func checkWorkflowMatchesTheLocalBuild(t *testing.T, wf workflow, rel, jobWhy, stepWhy string) {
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
			eachWorkflowEnv(wf, id, func(where string, env map[string]any) {
				if _, ok := env["CGO_ENABLED"]; ok {
					t.Errorf("%s job %s %senv sets CGO_ENABLED; the Makefile owns that value", rel, id, where)
				}
			})
			job := wf.Jobs[id]
			if job.ContinueOnError.Kind != 0 {
				t.Errorf("%s job %s has continue-on-error; %s", rel, id, jobWhy)
			}
			for i, step := range job.Steps {
				if step.ContinueOnError.Kind != 0 {
					t.Errorf("%s job %s step %d (%s) has continue-on-error; %s", rel, id, i, step.label(), stepWhy)
				}
			}
		})
	}
}

// checkQemuStep reports what is wrong with a docker/setup-qemu-action step
// in job jobID: with.platforms must list arm64, with.image must be a binfmt
// image pinned by sha256 digest, and with.cache-image must be false so the
// pinned image is pulled rather than restored unchecked from cache.
func checkQemuStep(t *testing.T, jobID string, step workflowStep) {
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
	if !pinnedImage.MatchString(image) {
		t.Errorf("job %s: %s with.image = %q, want a binfmt image ending in @sha256:<64 lowercase hex>",
			jobID, step.label(), image)
	}
	if cache, ok := step.With["cache-image"]; !ok || fmt.Sprint(cache) != "false" {
		t.Errorf("job %s: %s with.cache-image = %v (set: %t), want false so the pinned image is pulled, never restored from cache",
			jobID, step.label(), cache, ok)
	}
}
