// Tests for the pure helpers in workflow_files_test.go: jobPermissionsOK, which
// every workflow test applies to each job's `permissions` block, and
// eachWorkflowEnv, which walks one job's `env` maps.
//
// Scenarios:
//  1. jobPermissionsOK on literal job YAML — checks: it accepts an absent key
//     and {contents: read}, and rejects write-all, read-all,
//     {contents: write}, {contents: read} plus a second scope, and an empty
//     map (ci_workflow_test.go's scenario 12b)
//  2. eachWorkflowEnv on literal workflow YAML — checks: the ordered list of
//     (where, env) pairs passed to fn: the job-level env first with where "",
//     then each step's env in step order with where "step <i> (<label>) ",
//     a nil env for a step or job without one, exactly one call for a job
//     with no steps, and no call for any other job in the workflow
package server_test

import (
	"reflect"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestJobPermissionsRule pins scenario 1: the rule ci_workflow_test.go's
// scenario 12a applies, checked on literal job YAML so a job-level grant it
// should reject is shown to fail it.
func TestJobPermissionsRule(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// job is one job's YAML, decoded into a workflowJob.
		job string
		// want is jobPermissionsOK's verdict on the decoded Permissions.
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

			var job workflowJob
			if err := yaml.Unmarshal([]byte(tt.job), &job); err != nil {
				t.Fatalf("decode %q: %v", tt.job, err)
			}
			// Attributes checked: jobPermissionsOK(job.Permissions)
			if got := jobPermissionsOK(job.Permissions); got != tt.want {
				t.Errorf("jobPermissionsOK(%v) for job %q = %t, want %t", job.Permissions, tt.job, got, tt.want)
			}
		})
	}
}

// envCall records one call eachWorkflowEnv makes to its fn.
type envCall struct {
	// where is the location prefix fn received: "" for the job-level env,
	// "step <i> (<label>) " for a step's.
	where string
	// env is the env map fn received, nil when the job or step has none.
	env map[string]any
}

// TestEachWorkflowEnv pins scenario 2: eachWorkflowEnv hands fn the requested
// job's own env and then every step's, in order and labelled, and nothing
// from any other job.
func TestEachWorkflowEnv(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// workflow is a whole workflow's YAML, decoded into a workflow.
		workflow string
		// jobID is the job eachWorkflowEnv is asked to walk.
		jobID string
		// want is every call fn should receive, in order.
		want []envCall
	}{
		{
			name: "job env then each step env in order",
			workflow: "jobs:\n" +
				"  build:\n" +
				"    env:\n" +
				"      A: x\n" +
				"    steps:\n" +
				"      - name: named\n" +
				"        env:\n" +
				"          B: y\n" +
				"      - run: echo hi\n",
			jobID: "build",
			want: []envCall{
				{where: "", env: map[string]any{"A": "x"}},
				{where: "step 0 (named) ", env: map[string]any{"B": "y"}},
				{where: "step 1 (run echo hi) ", env: nil},
			},
		},
		{
			name: "job with no env and no steps",
			workflow: "jobs:\n" +
				"  empty:\n" +
				"    runs-on: ubuntu-24.04\n",
			jobID: "empty",
			want: []envCall{
				{where: "", env: nil},
			},
		},
		{
			name: "only the requested job is visited",
			workflow: "jobs:\n" +
				"  wanted:\n" +
				"    env:\n" +
				"      A: x\n" +
				"    steps:\n" +
				"      - name: mine\n" +
				"        env:\n" +
				"          B: y\n" +
				"  other:\n" +
				"    env:\n" +
				"      C: z\n" +
				"    steps:\n" +
				"      - name: theirs\n" +
				"        env:\n" +
				"          D: w\n",
			jobID: "wanted",
			want: []envCall{
				{where: "", env: map[string]any{"A": "x"}},
				{where: "step 0 (mine) ", env: map[string]any{"B": "y"}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var wf workflow
			if err := yaml.Unmarshal([]byte(tt.workflow), &wf); err != nil {
				t.Fatalf("decode %q: %v", tt.workflow, err)
			}
			var got []envCall
			eachWorkflowEnv(wf, tt.jobID, func(where string, env map[string]any) {
				got = append(got, envCall{where: where, env: env})
			})
			// Attributes checked: the ordered (where, env) pairs fn received
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("eachWorkflowEnv(%q) calls = %#v, want %#v", tt.jobID, got, tt.want)
			}
		})
	}
}
