// Tests that the add-on's child uid count says why it is what it is (#1159).
//
// options-to-config.jq fixes runtime.childUidCount at addonChildUIDCount, and
// nothing about the number is self-evident: too small and runs queue in the
// lease pool, too large and it is a range of uids nobody can account for. The
// reason has to sit beside the number, in the jq and in ADR 0033, or the next
// reader changes one without knowing what the other depends on.
//
// Placement note, same as addon_test.go's: this sits at the server module's
// root because its subjects are repository-level files, and it reaches them
// through readRepoFile, which skips if the module was extracted without the
// surrounding repository.
//
// Scenarios:
//  1. The jq — checks: options-to-config.jq names the peak number of
//     concurrent children and points at ADR 0033, next to the count
//  2. The ADR — checks: docs/decisions/0033-run-media-children-as-an-unprivileged-uid.md
//     states that the count is at least the peak number of concurrent
//     children, so a run does not queue for a uid
package server_test

import (
	"strings"
	"testing"
)

// addonChildUIDCountJQ is options-to-config.jq, relative to the repository root.
const addonChildUIDCountJQ = "deploy/addon/options-to-config.jq"

// addonChildUIDCountADR is the ADR that records the child uid range.
const addonChildUIDCountADR = "docs/decisions/0033-run-media-children-as-an-unprivileged-uid.md"

// TestAddonChildUIDCountRationaleIsRecorded covers scenarios 1 and 2.
func TestAddonChildUIDCountRationaleIsRecorded(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// path is the file under test, relative to the repository root.
		path string
		// terms must all appear in the file.
		terms []string
	}{
		{
			name:  "options-to-config.jq",
			path:  addonChildUIDCountJQ,
			terms: []string{"peak number of concurrent children", "0033"},
		},
		{
			name:  "ADR 0033",
			path:  addonChildUIDCountADR,
			terms: []string{"at least the peak number of concurrent children"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: each term appears in the file's text, with
			// newlines and runs of spaces folded, so line wrapping does not matter.
			t.Parallel()

			text := strings.Join(strings.Fields(readRepoFile(t, tt.path, "issue #1159 records why the add-on's "+
				"runtime.childUidCount is what it is")), " ")
			for _, term := range tt.terms {
				if !strings.Contains(text, term) {
					t.Errorf("%s does not say %q; the count's reason must sit beside it (#1159)", tt.path, term)
				}
			}
		})
	}
}
