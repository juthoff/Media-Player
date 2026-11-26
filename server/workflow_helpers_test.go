// Tests for the pure rule in workflow_files_test.go: jobPermissionsOK, which
// every workflow test applies to each job's `permissions` block.
//
// Scenarios:
//  1. jobPermissionsOK on literal job YAML — checks: it accepts an absent key
//     and {contents: read}, and rejects write-all, read-all,
//     {contents: write}, {contents: read} plus a second scope, and an empty
//     map (ci_workflow_test.go's scenario 12b)
package server_test

import (
	"testing"

	"gopkg.in/yaml.v3"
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
