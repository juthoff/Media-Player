// Tests that every file naming the generated trees names the same ones.
//
// Placement note: this file sits at the root of the server module for the same
// reason generated_output_test.go does — its subject is a set of repository
// artefacts rather than server behaviour, and the server module is the only Go
// module in the repo and the only thing `make test` runs. The parsers it tests
// live here too: there is no non-test package for repository artefacts, and
// nothing outside this check needs them.
//
// The problem: the list of trees `make generate` rewrites —
// server/internal/api/gen/** and packages/api-client/src/generated/** today — is
// spelled out in seven files, and nothing made them agree:
//
//   - .gitattributes marks each one linguist-generated=true;
//   - .claude/hooks/allow-tracked-source-edits.sh declines to auto-approve an
//     edit inside one, with a case arm per tree;
//   - .claude/hooks/format-on-edit.sh leaves a file inside one unformatted, with
//     one `*/<dir>/*` alternative per tree in a single case arm;
//   - .claude/rules/contract.md loads for a file inside one, through a
//     `<dir>/**` entry in its front matter's `paths:` list, next to the
//     contracts/** tree they are generated from;
//   - .gitignore's "Deliberately NOT ignored" comment block records that each is
//     committed on purpose;
//   - docs/architecture.md's "Generated code" section names each one;
//   - tools/check-generated.sh empties and compares each one, through the words
//     of its `trees=(…)` array.
//
// A tree only some of them know about is a tree that gets hand-edited without a
// prompt, one that reviewers see expanded in every diff, or one whose drift
// from the contract `make check-generated` never looks at.
//
// .gitattributes is the registry: it is the one of the seven that git itself
// reads, and its entries are machine-readable by construction. The other six
// are compared against it as sets, in both directions — a tree missing from a
// file and a tree only that file still lists are both drift.
//
// Scenarios:
//  1. .gitattributes parsing — checks: the directories returned for
//     `<dir>/** linguist-generated=true` lines, as a sorted list; file entries,
//     other attributes, `=false`, comments and blank lines excluded; extra
//     whitespace tolerated
//  2. hook parsing — checks: the directories returned for
//     `*/<dir>/*|<dir>/*) exit 0 ;;` arms, as a sorted list; the error returned
//     when the two halves of an arm disagree; unrelated arms excluded
//  3. .gitignore parsing — checks: the directories returned for `#   <dir>/**`
//     entries inside the "Deliberately NOT ignored" block, as a sorted list; file
//     entries, continuation lines and `/**` entries outside the block excluded
//  4. docs/architecture.md parsing — checks: the directories returned for
//     backticked `<dir>/**` tokens inside "## Generated code", as a sorted list;
//     tokens in other sections excluded; duplicates collapsed
//  5. the registry is real — checks: the registry parsed from the committed
//     .gitattributes is non-empty and each entry is a directory under the
//     repository root
//  6. the other six agree with the registry — checks, per file: the trees the
//     registry has that the file lacks, and the trees the file has that the
//     registry lacks, each named in the failure alongside the file; a tree the
//     file names because it is what the trees are generated from (contracts/ in
//     .claude/rules/contract.md) is neither missing nor extra
//  7. format-hook parsing — checks: the directories returned for each
//     `*/<dir>/*` alternative of an arm starting its line and ending
//     `) exit 0 ;;`, as a sorted list; an inline `case … in */node_modules/*)`
//     line and the extension arms (`*/web/*.ts|…`) excluded
//  8. rule front-matter parsing — checks: the directories returned for
//     `<dir>/**` items of the `paths:` list in the leading `---` front matter,
//     quoted or not, as a sorted list; file items, `/**` items after the closing
//     `---`, and a file without front matter or with unclosed front matter
//     excluded; comment lines between items skipped
//  9. check-script parsing — checks: the words of the `trees=(…)` array, as a
//     sorted list, on one line or several, quoted or not; the text of the error
//     returned when the script holds no such array, more than one, or any other
//     assignment to `trees` (an append, an indexed element, an indented
//     reassignment); an array under another name and one in a comment excluded
//
// Out of scope:
//   - Whether the hook actually declines those edits at runtime. The hook suite
//     (.claude/hooks/test/cases.jsonl, `make test-hooks`) exercises behaviour;
//     this file only checks that the lists agree.
//   - File entries such as package-lock.json and server/go.sum. They are
//     tool-maintained rather than contract-generated and their handling differs
//     per file by design.
//   - The agent specs under .claude/agents/ and the other prose that names a
//     generated tree. They mention the trees in running text with no shape a
//     parser could rely on, so they are kept right by review, not by this file.
package server_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// generatedTreesFromGitattributes returns the directory of every
// `<dir>/** linguist-generated=true` line in a .gitattributes body, without the
// trailing `/**`. Comments and blank lines are skipped and runs of whitespace
// between pattern and attribute are tolerated. A file entry (a pattern without
// `/**`, such as package-lock.json) is not a tree and is excluded, as is a `/**`
// pattern carrying any other attribute, linguist-generated=false included. As in
// git, the last setting of linguist-generated for a pattern wins.
func generatedTreesFromGitattributes(body string) []string {
	var order []string
	generated := map[string]bool{}
	for line := range strings.Lines(body) {
		fields := strings.Fields(line)
		if len(fields) < 2 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		dir, isTree := strings.CutSuffix(fields[0], "/**")
		if !isTree {
			continue
		}
		// Git applies attributes in order and the last setting wins, so a later
		// `=false`, `-linguist-generated` or `!linguist-generated` unregisters
		// a tree an earlier line marked.
		for _, attr := range fields[1:] {
			switch attr {
			case "linguist-generated=true", "linguist-generated":
				if _, seen := generated[dir]; !seen {
					order = append(order, dir)
				}
				generated[dir] = true
			case "linguist-generated=false", "-linguist-generated", "!linguist-generated":
				generated[dir] = false
			}
		}
	}
	return slices.DeleteFunc(order, func(dir string) bool { return !generated[dir] })
}

// hookTreeArm matches one generated-tree case arm of the hook,
// `*/<dir>/*|<dir>/*) exit 0 ;;`, capturing the directory named by each half.
// Neither capture may hold whitespace, `|` or `*`, which keeps the extension
// list (`*.go|*.ts|…`) and the lockfile arm (`go.sum|package-lock.json`) out.
var hookTreeArm = regexp.MustCompile(`(?m)^\s*\*/([^\s|*]+)/\*\|([^\s|*]+)/\*\)\s*exit 0\s*;;`)

// gitignoreBlockStart opens the .gitignore comment block that lists what the
// repository commits on purpose.
const gitignoreBlockStart = "# Deliberately NOT ignored"

// architectureSection is the heading of the docs/architecture.md section that
// names the generated trees.
const architectureSection = "## Generated code"

// backtickedTree matches a backticked `<dir>/**` token in Markdown, capturing
// the directory.
var backtickedTree = regexp.MustCompile("`([^`\\s]+)/\\*\\*`")

// generatedTreesFromHook returns the directory of every case arm of the shape
// `*/<dir>/*|<dir>/*) exit 0 ;;` in allow-tracked-source-edits.sh. The two
// halves cover an absolute and a repository-relative path to the same tree, so
// an arm whose halves name different directories is reported as an error rather
// than half-trusted. Arms of any other shape — the extension list, the lockfile
// arm, the basename list — are not trees and are not matched.
func generatedTreesFromHook(body string) ([]string, error) {
	var trees []string
	for _, arm := range hookTreeArm.FindAllStringSubmatch(body, -1) {
		if arm[1] != arm[2] {
			return nil, fmt.Errorf("case arm %q names %s/ in one half and %s/ in the other",
				strings.TrimSpace(arm[0]), arm[1], arm[2])
		}
		trees = append(trees, arm[1])
	}
	return trees, nil
}

// generatedTreesFromGitignore returns the directory of every `#   <dir>/**`
// entry in .gitignore's "Deliberately NOT ignored" comment block — the first
// token after the `#` ending in `/**`, with that suffix removed. The block opens
// at the line beginning `# Deliberately NOT ignored` and ends at the first line
// that does not start with `#`. File entries and continuation lines inside it are
// excluded, and a `/**` entry anywhere outside it is ignored.
func generatedTreesFromGitignore(body string) []string {
	var trees []string
	inBlock := false
	for line := range strings.Lines(body) {
		switch {
		case strings.HasPrefix(line, gitignoreBlockStart):
			inBlock = true
			continue
		case !strings.HasPrefix(line, "#"):
			inBlock = false
		}
		if !inBlock {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(line, "#"))
		if len(fields) == 0 {
			continue
		}
		if dir, isTree := strings.CutSuffix(fields[0], "/**"); isTree {
			trees = append(trees, dir)
		}
	}
	return trees
}

// generatedTreesFromArchitecture returns the directory of every backticked
// `<dir>/**` token inside docs/architecture.md's `## Generated code` section,
// which ends at the next `## ` heading. The same token anywhere else in the
// document is ignored, and a tree the section names more than once is returned
// once.
func generatedTreesFromArchitecture(body string) []string {
	var trees []string
	inSection := false
	for line := range strings.Lines(body) {
		if strings.HasPrefix(line, "## ") {
			inSection = strings.TrimSpace(line) == architectureSection
			continue
		}
		if !inSection {
			continue
		}
		for _, token := range backtickedTree.FindAllStringSubmatch(line, -1) {
			if !slices.Contains(trees, token[1]) {
				trees = append(trees, token[1])
			}
		}
	}
	return trees
}

// formatHookTreeArm matches one generated-tree case arm of format-on-edit.sh,
// `*/<dir>/*|*/<dir>/*) exit 0 ;;`, capturing the run of `*/<dir>/*`
// alternatives. The arm must start its line, which keeps out the inline
// `case "$file" in */node_modules/*) exit 0 ;; esac`, and each alternative must
// end at `/*` followed by `|` or `)`, which keeps out the extension arms
// (`*/web/*.ts|…`).
var formatHookTreeArm = regexp.MustCompile(`(?m)^[ \t]*(\*/[^\s|*]+/\*(?:\|\*/[^\s|*]+/\*)*)\)[ \t]*exit 0[ \t]*;;`)

// generatedTreesFromFormatHook returns the directory of every `*/<dir>/*`
// alternative in a case arm of format-on-edit.sh that ends `exit 0 ;;`. Unlike
// allow-tracked-source-edits.sh, this hook makes every path absolute before the
// arm, so each tree is one alternative rather than an absolute/relative pair,
// and several trees may share one arm.
func generatedTreesFromFormatHook(body string) []string {
	var trees []string
	for _, arm := range formatHookTreeArm.FindAllStringSubmatch(body, -1) {
		for alt := range strings.SplitSeq(arm[1], "|") {
			trees = append(trees, strings.TrimSuffix(strings.TrimPrefix(alt, "*/"), "/*"))
		}
	}
	return trees
}

// frontMatterFence opens and closes the YAML front matter of a
// .claude/rules/*.md file.
const frontMatterFence = "---"

// generatedTreesFromRulePaths returns the directory of every `<dir>/**` item of
// the `paths:` list in a rule file's front matter, which must open on the first
// line and ends at the next `---`. Quotes around an item are dropped; an item
// without `/**` is a file, not a tree, and is excluded, as is anything after the
// front matter closes. Comment lines are skipped. Front matter that never
// closes is not front matter, so it yields no trees.
func generatedTreesFromRulePaths(body string) []string {
	var trees []string
	first, inPaths := true, false
	for line := range strings.Lines(body) {
		trimmed := strings.TrimSpace(line)
		if first {
			if trimmed != frontMatterFence {
				return nil
			}
			first = false
			continue
		}
		if trimmed == frontMatterFence {
			return trees
		}
		item, isItem := strings.CutPrefix(trimmed, "- ")
		switch {
		case strings.HasPrefix(trimmed, "#"):
			// A YAML comment neither holds an item nor ends the list.
		case trimmed == "paths:":
			// Block-list form only: a flow list (`paths: [...]`) yields no trees,
			// which TestGeneratedTreesAgree reports as missing rather than passing.
			inPaths = true
		case isItem && inPaths:
			if dir, isTree := strings.CutSuffix(strings.Trim(item, `"'`), "/**"); isTree {
				trees = append(trees, dir)
			}
		case trimmed != "" && !isItem:
			// Another key ends the paths: list.
			inPaths = false
		}
	}
	return nil
}

// checkScriptTrees matches the `trees=(…)` array of tools/check-generated.sh,
// capturing the words between the parentheses. The assignment must start its
// line, which keeps out an array of another name and one inside a function or
// a comment; the words may run over several lines.
var checkScriptTrees = regexp.MustCompile(`(?m)^trees=\(([^()]*)\)`)

// checkScriptTreesAssignment matches any assignment to the script's `trees`
// variable, at the start of a line or indented: a plain one, an appending one
// (`trees+=`), an indexed one (`trees[2]=`), and each of those behind a
// `declare`, `local`, `readonly` or `typeset` word and its options. A comment
// line and a variable whose name merely ends in `trees` are not matched.
var checkScriptTreesAssignment = regexp.MustCompile(
	`(?m)^[ \t]*(?:(?:declare|local|readonly|typeset)[ \t]+(?:-\S+[ \t]+)*)?trees(?:\+|\[[^\]\n]*\])?=`)

// generatedTreesFromCheckScript returns the words of the `trees=(…)` array in
// tools/check-generated.sh, each one a directory the script empties, has
// regenerated and asks git about. Quotes around a word are dropped. The script
// works from that one array, so a body with no such array, or with more than
// one, is reported as an error rather than read as an empty or a merged list.
// So is a body that assigns to `trees` anywhere else — an append, an indexed
// element, a reassignment inside a function — because the list the script
// works from would then differ from the array read here.
func generatedTreesFromCheckScript(body string) ([]string, error) {
	arrays := checkScriptTrees.FindAllStringSubmatch(body, -1)
	if len(arrays) != 1 {
		return nil, fmt.Errorf("found %d `trees=(…)` arrays starting a line, want exactly one",
			len(arrays))
	}
	if assignments := len(checkScriptTreesAssignment.FindAllString(body, -1)); assignments != 1 {
		return nil, fmt.Errorf("found %d assignments to trees, want only the one array: "+
			"an append or a second assignment changes the list after it is read", assignments)
	}
	trees := strings.Fields(arrays[0][1])
	for i, tree := range trees {
		trees[i] = strings.Trim(tree, `"'`)
	}
	return trees, nil
}

// sortedTrees returns a sorted copy of trees, with nil and empty both rendered
// as an empty, non-nil slice, so a unit scenario compares the exact list a
// parser returned — duplicates included — without depending on its order.
func sortedTrees(trees []string) []string {
	out := append([]string{}, trees...)
	slices.Sort(out)
	return out
}

// infallible adapts a parser that cannot fail to the error-returning shape
// TestGeneratedTreesAgree's table expects, always reporting a nil error.
func infallible(parse func(string) []string) func(string) ([]string, error) {
	return func(body string) ([]string, error) { return parse(body), nil }
}

// TestGeneratedTreesFromGitattributes pins how the registry is read out of a
// .gitattributes body.
func TestGeneratedTreesFromGitattributes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the scenario, in plain English.
		name string
		// body is the .gitattributes text handed to the parser.
		body string
		// want is the directories the parser must return, in any order.
		want []string
	}{
		{
			name: "two trees marked linguist-generated are both returned",
			body: "# Generated.\n" +
				"server/internal/api/gen/** linguist-generated=true\n" +
				"packages/api-client/src/generated/** linguist-generated=true\n",
			want: []string{"packages/api-client/src/generated", "server/internal/api/gen"},
		},
		{
			name: "a file entry without /** is not a tree",
			body: "server/internal/api/gen/** linguist-generated=true\n" +
				"package-lock.json linguist-generated=true\n",
			want: []string{"server/internal/api/gen"},
		},
		{
			name: "a /** pattern with another attribute or =false is excluded",
			body: "server/internal/api/gen/** linguist-generated=true\n" +
				"web/vendor/** linguist-vendored=true\n" +
				"docs/examples/** linguist-generated=false\n",
			want: []string{"server/internal/api/gen"},
		},
		{
			name: "a later line unsetting linguist-generated wins, as in git",
			body: "server/internal/api/gen/** linguist-generated=true\n" +
				"packages/api-client/src/generated/** linguist-generated=true\n" +
				"server/internal/api/gen/** linguist-generated=false\n" +
				"packages/api-client/src/generated/** -linguist-generated\n" +
				"web/gen/** linguist-generated=true linguist-generated=false\n",
			want: []string{},
		},
		{
			name: "comments and blank lines are skipped, including a commented-out entry",
			body: "\n" +
				"# old/tree/** linguist-generated=true\n" +
				"\n" +
				"server/internal/api/gen/** linguist-generated=true\n",
			want: []string{"server/internal/api/gen"},
		},
		{
			name: "extra whitespace between pattern and attribute is tolerated",
			body: "server/internal/api/gen/**    linguist-generated=true\n" +
				"packages/api-client/src/generated/**\tlinguist-generated=true  \n",
			want: []string{"packages/api-client/src/generated", "server/internal/api/gen"},
		},
		{
			name: "empty input yields no trees",
			body: "",
			want: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the sorted list of directories returned.
			t.Parallel()

			got := sortedTrees(generatedTreesFromGitattributes(tt.body))
			if want := sortedTrees(tt.want); !slices.Equal(got, want) {
				t.Errorf("generatedTreesFromGitattributes() = %q, want %q", got, want)
			}
		})
	}
}

// hookFixtureHead is the part of allow-tracked-source-edits.sh before the
// generated-tree arms: the extension list, the basename list and the lockfile
// arm. None of them names a tree, so every hook scenario that includes it also
// checks they are left alone.
const hookFixtureHead = `case "$file" in
  *.go|*.ts|*.tsx|*.js|*.jsx|*.swift|*.sql|*.yaml|*.yml|*.md|*.json|*.mod) ;;
  *)
    case "$base" in
      Makefile|makefile|Dockerfile|Dockerfile.*|.editorconfig|.gitignore) ;;
      *) exit 0 ;;
    esac
    ;;
esac

case "$base" in
  go.sum|package-lock.json) exit 0 ;;
esac
`

// TestGeneratedTreesFromHook pins how the generated-tree case arms are read out
// of allow-tracked-source-edits.sh.
func TestGeneratedTreesFromHook(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the scenario, in plain English.
		name string
		// body is the hook script text handed to the parser.
		body string
		// want is the directories the parser must return, in any order, when
		// wantErr is false.
		want []string
		// wantErr says the parser must report an error.
		wantErr bool
	}{
		{
			name: "both generated-tree arms are returned",
			body: hookFixtureHead + `
case "$file" in
  */server/internal/api/gen/*|server/internal/api/gen/*) exit 0 ;;
  */packages/api-client/src/generated/*|packages/api-client/src/generated/*) exit 0 ;;
esac
`,
			want: []string{"packages/api-client/src/generated", "server/internal/api/gen"},
		},
		{
			name: "the extension, basename and lockfile arms are not trees",
			body: hookFixtureHead + `
case "$file" in
  */server/internal/api/gen/*|server/internal/api/gen/*) exit 0 ;;
esac
`,
			want: []string{"server/internal/api/gen"},
		},
		{
			name: "an arm whose two halves name different trees is an error",
			body: `case "$file" in
  */server/internal/api/gen/*|server/internal/api/generated/*) exit 0 ;;
esac
`,
			wantErr: true,
		},
		{
			name: "empty input yields no trees",
			body: "",
			want: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: whether an error is returned, and otherwise the
			// sorted list of directories returned.
			t.Parallel()

			got, err := generatedTreesFromHook(tt.body)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("generatedTreesFromHook() = %q, nil; want an error naming the mismatched arm", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("generatedTreesFromHook() error = %v, want nil", err)
			}
			if sorted, want := sortedTrees(got), sortedTrees(tt.want); !slices.Equal(sorted, want) {
				t.Errorf("generatedTreesFromHook() = %q, want %q", sorted, want)
			}
		})
	}
}

// TestGeneratedTreesFromGitignore pins how the generated trees are read out of
// .gitignore's "Deliberately NOT ignored" block.
func TestGeneratedTreesFromGitignore(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the scenario, in plain English.
		name string
		// body is the .gitignore text handed to the parser.
		body string
		// want is the directories the parser must return, in any order.
		want []string
	}{
		{
			name: "tree entries in the block are returned, file entries and continuations are not",
			body: "*.log\n" +
				"\n" +
				"# Deliberately NOT ignored, because this repo commits them:\n" +
				"#   package-lock.json               — `npm ci` needs it\n" +
				"#   server/go.sum                   — reproducible Go builds\n" +
				"#   server/internal/api/gen/**      — generated, but committed and reviewed\n" +
				"#   packages/api-client/src/generated/**  — same. The rest of that package\n" +
				"#                                     (package.json, tsconfig.json, src/index.ts,\n" +
				"#                                     README.md) is hand-written, not generated.\n",
			want: []string{"packages/api-client/src/generated", "server/internal/api/gen"},
		},
		{
			name: "a /** entry before the block or after it ends is ignored",
			body: "# Build output:\n" +
				"#   web/dist/**   — rebuilt by make build\n" +
				"\n" +
				"# Deliberately NOT ignored, because this repo commits them:\n" +
				"#   server/internal/api/gen/**      — generated\n" +
				"\n" +
				"#   stray/tree/**   — after the block\n" +
				"/bin/\n" +
				"#   other/tree/**\n",
			want: []string{"server/internal/api/gen"},
		},
		{
			name: "no block yields no trees",
			body: "# Build output:\n" +
				"#   web/dist/**\n",
			want: []string{},
		},
		{
			name: "empty input yields no trees",
			body: "",
			want: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the sorted list of directories returned.
			t.Parallel()

			got := sortedTrees(generatedTreesFromGitignore(tt.body))
			if want := sortedTrees(tt.want); !slices.Equal(got, want) {
				t.Errorf("generatedTreesFromGitignore() = %q, want %q", got, want)
			}
		})
	}
}

// TestGeneratedTreesFromArchitecture pins how the generated trees are read out
// of docs/architecture.md's "Generated code" section.
func TestGeneratedTreesFromArchitecture(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the scenario, in plain English.
		name string
		// body is the Markdown text handed to the parser.
		body string
		// want is the directories the parser must return, in any order.
		want []string
	}{
		{
			name: "backticked trees in the section are returned",
			body: "## Generated code\n" +
				"\n" +
				"- **Generated trees are never hand-edited.** Writes to\n" +
				"  `server/internal/api/gen/**` or `packages/api-client/src/generated/**`\n" +
				"  prompt. `packages/api-client/` itself is hand-maintained.\n",
			want: []string{"packages/api-client/src/generated", "server/internal/api/gen"},
		},
		{
			name: "a tree named twice in the section is returned once",
			body: "## Generated code\n" +
				"`server/internal/api/gen/**` is rewritten; never edit `server/internal/api/gen/**`.\n",
			want: []string{"server/internal/api/gen"},
		},
		{
			name: "the same token in another section is ignored",
			body: "## Layout\n" +
				"`web/dist/**` is build output.\n" +
				"\n" +
				"## Generated code\n" +
				"`server/internal/api/gen/**` is rewritten.\n" +
				"\n" +
				"## Testing\n" +
				"`stray/tree/**` is not generated.\n",
			want: []string{"server/internal/api/gen"},
		},
		{
			name: "an unbackticked path is not a token",
			body: "## Generated code\n" +
				"`server/internal/api/gen/**` and also server/other/** in prose.\n",
			want: []string{"server/internal/api/gen"},
		},
		{
			name: "empty input yields no trees",
			body: "",
			want: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the sorted list of directories returned.
			t.Parallel()

			got := sortedTrees(generatedTreesFromArchitecture(tt.body))
			if want := sortedTrees(tt.want); !slices.Equal(got, want) {
				t.Errorf("generatedTreesFromArchitecture() = %q, want %q", got, want)
			}
		})
	}
}

// formatHookFixtureHead is the part of format-on-edit.sh before the
// generated-tree arm: reading the path and making it absolute. Its `/*) ;;` arm
// names no tree, so every format-hook scenario that includes it also checks it
// is left alone.
const formatHookFixtureHead = `root="${CLAUDE_PROJECT_DIR:-.}"
case "$file" in
  /*) ;;
  *) file="$root/$file" ;;
esac
[ -f "$file" ] || exit 0
`

// formatHookFixtureTail is a trimmed copy of the part of format-on-edit.sh
// after the generated-tree arm, keeping each arm's shape but not its flags or
// comments: the gofmt arm, the prettier extension arms and the inline
// node_modules guard. None of them names a generated tree — the extension arms
// carry no `exit 0` and the guard does not start its line — so every
// format-hook scenario that includes it also checks they are left alone.
const formatHookFixtureTail = `
case "$file" in
  *.go)
    command -v gofmt >/dev/null 2>&1 && gofmt -w "$file" >/dev/null 2>&1
    ;;
  */web/*.ts|*/web/*.tsx|*/web/*.css|*/web/*.json|\
  */packages/*.ts|*/packages/*.tsx|*/packages/*.css|*/packages/*.json)
    case "$file" in */node_modules/*) exit 0 ;; esac
    if [ -x "$root/node_modules/.bin/prettier" ]; then
      "$root/node_modules/.bin/prettier" --write "$file" >/dev/null 2>&1
    fi
    ;;
esac

exit 0
`

// TestGeneratedTreesFromFormatHook pins how the generated trees are read out of
// format-on-edit.sh's skip arm.
func TestGeneratedTreesFromFormatHook(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the scenario, in plain English.
		name string
		// body is the hook script text handed to the parser.
		body string
		// want is the directories the parser must return, in any order.
		want []string
	}{
		{
			name: "both trees in one arm are returned",
			body: formatHookFixtureHead + `
case "$file" in
  */server/internal/api/gen/*|*/packages/api-client/src/generated/*) exit 0 ;;
esac
` + formatHookFixtureTail,
			want: []string{"packages/api-client/src/generated", "server/internal/api/gen"},
		},
		{
			name: "a single-tree arm is returned",
			body: formatHookFixtureHead + `
case "$file" in
  */server/internal/api/gen/*) exit 0 ;;
esac
` + formatHookFixtureTail,
			want: []string{"server/internal/api/gen"},
		},
		{
			name: "an inline case on a line that does not start with the arm is not a tree",
			body: `case "$file" in
  *.ts)
    case "$file" in */node_modules/*) exit 0 ;; esac
    ;;
esac
`,
			want: []string{},
		},
		{
			name: "the prettier extension arms are not trees",
			body: `case "$file" in
  */web/*.ts|*/web/*.tsx|*/web/*.css|*/web/*.json|\
  */packages/*.ts|*/packages/*.tsx|*/packages/*.css|*/packages/*.json)
    true
    ;;
esac
`,
			want: []string{},
		},
		{
			name: "empty input yields no trees",
			body: "",
			want: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the sorted list of directories returned.
			t.Parallel()

			got := sortedTrees(generatedTreesFromFormatHook(tt.body))
			if want := sortedTrees(tt.want); !slices.Equal(got, want) {
				t.Errorf("generatedTreesFromFormatHook() = %q, want %q", got, want)
			}
		})
	}
}

// TestGeneratedTreesFromRulePaths pins how the generated trees are read out of
// the `paths:` front matter of a .claude/rules/ file.
func TestGeneratedTreesFromRulePaths(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the scenario, in plain English.
		name string
		// body is the rule file's Markdown text handed to the parser.
		body string
		// want is the directories the parser must return, in any order.
		want []string
	}{
		{
			name: "quoted and unquoted tree items are returned",
			body: "---\n" +
				"paths:\n" +
				"  - \"contracts/**\"\n" +
				"  - server/internal/api/gen/**\n" +
				"  - \"packages/api-client/src/generated/**\"\n" +
				"---\n" +
				"\n" +
				"# The API contract and its generated trees\n",
			want: []string{"contracts", "packages/api-client/src/generated", "server/internal/api/gen"},
		},
		{
			name: "a tree list item in the body after the closing --- is ignored",
			body: "---\n" +
				"paths:\n" +
				"  - \"server/internal/api/gen/**\"\n" +
				"---\n" +
				"\n" +
				"# Notes\n" +
				"\n" +
				"- \"stray/tree/**\"\n",
			want: []string{"server/internal/api/gen"},
		},
		{
			name: "a file item is not a tree",
			body: "---\n" +
				"paths:\n" +
				"  - \"contracts/openapi.yaml\"\n" +
				"  - \"server/internal/api/gen/**\"\n" +
				"---\n",
			want: []string{"server/internal/api/gen"},
		},
		{
			name: "a file without front matter yields no trees",
			body: "# Go server\n" +
				"\n" +
				"paths:\n" +
				"  - \"server/**\"\n",
			want: []string{},
		},
		{
			name: "a comment line between items does not end the list",
			body: "---\n" +
				"paths:\n" +
				"  - \"server/internal/api/gen/**\"\n" +
				"  # the TypeScript half\n" +
				"  - \"packages/api-client/src/generated/**\"\n" +
				"---\n",
			want: []string{"packages/api-client/src/generated", "server/internal/api/gen"},
		},
		{
			name: "front matter that never closes yields no trees",
			body: "---\n" +
				"paths:\n" +
				"  - \"server/internal/api/gen/**\"\n",
			want: []string{},
		},
		{
			name: "empty input yields no trees",
			body: "",
			want: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the sorted list of directories returned.
			t.Parallel()

			got := sortedTrees(generatedTreesFromRulePaths(tt.body))
			if want := sortedTrees(tt.want); !slices.Equal(got, want) {
				t.Errorf("generatedTreesFromRulePaths() = %q, want %q", got, want)
			}
		})
	}
}

// TestGeneratedTreesFromCheckScript pins how the generated trees are read out
// of the `trees=(…)` array of tools/check-generated.sh.
func TestGeneratedTreesFromCheckScript(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the scenario, in plain English.
		name string
		// body is the script text handed to the parser.
		body string
		// want is the directories the parser must return, in any order, when
		// wantErr is empty.
		want []string
		// wantErr is text the parser's error must hold; empty means the parser
		// must not report one.
		wantErr string
	}{
		{
			name: "both words of a one-line array are returned",
			body: `#!/usr/bin/env bash
set -euo pipefail
trees=(server/internal/api/gen packages/api-client/src/generated)
for tree in "${trees[@]}"; do
  rm -rf -- "$tree"
done
`,
			want: []string{"packages/api-client/src/generated", "server/internal/api/gen"},
		},
		{
			name: "an array spread over several lines is read whole",
			body: `trees=(
  server/internal/api/gen
  packages/api-client/src/generated
)
`,
			want: []string{"packages/api-client/src/generated", "server/internal/api/gen"},
		},
		{
			name: "quotes around a word are dropped",
			body: `trees=("server/internal/api/gen" 'packages/api-client/src/generated')` + "\n",
			want: []string{"packages/api-client/src/generated", "server/internal/api/gen"},
		},
		{
			name: "an empty array yields no trees",
			body: "trees=()\n",
			want: []string{},
		},
		{
			name: "an array under another name is not the list",
			body: "other_trees=(docs)\ntrees=(server/internal/api/gen)\n",
			want: []string{"server/internal/api/gen"},
		},
		{
			name: "an array in a comment line is not the list",
			body: "# trees=(docs)\n  # trees+=(web/dist)\ntrees=(server/internal/api/gen)\n",
			want: []string{"server/internal/api/gen"},
		},
		{
			name:    "a script without the array is an error",
			body:    "#!/usr/bin/env bash\nbash tools/generate.sh\n",
			wantErr: "found 0 `trees=(…)` arrays",
		},
		{
			name: "a second array is an error",
			body: "trees=(server/internal/api/gen)\n" +
				"trees=(packages/api-client/src/generated)\n",
			wantErr: "found 2 `trees=(…)` arrays",
		},
		{
			name:    "an append to the array is an error",
			body:    "trees=(server/internal/api/gen)\ntrees+=(web/dist)\n",
			wantErr: "found 2 assignments to trees",
		},
		{
			name:    "an indexed element is an error",
			body:    "trees=(server/internal/api/gen)\ntrees[1]=web/dist\n",
			wantErr: "found 2 assignments to trees",
		},
		{
			name: "an indented reassignment is an error",
			body: `trees=(server/internal/api/gen)
reset() {
  local -a trees=(web/dist)
}
`,
			wantErr: "found 2 assignments to trees",
		},
		{
			name:    "empty input is an error",
			body:    "",
			wantErr: "found 0 `trees=(…)` arrays",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the text of the error returned, and without one
			// the sorted list of directories returned.
			t.Parallel()

			got, err := generatedTreesFromCheckScript(tt.body)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("generatedTreesFromCheckScript() = %q, %v; want an error holding %q",
						got, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("generatedTreesFromCheckScript() error = %v, want nil", err)
			}
			if sorted, want := sortedTrees(got), sortedTrees(tt.want); !slices.Equal(sorted, want) {
				t.Errorf("generatedTreesFromCheckScript() = %q, want %q", sorted, want)
			}
		})
	}
}

// generatedTreeRegistry parses the committed .gitattributes and fails when it
// names no tree. An empty registry would make every agreement check below
// compare nothing against nothing and pass.
func generatedTreeRegistry(t *testing.T) []string {
	t.Helper()

	// No hint: .gitattributes is not generated, so `make generate` is no remedy (#987).
	trees := generatedTreesFromGitattributes(readRepoFile(t, ".gitattributes", ""))
	if len(trees) == 0 {
		t.Fatal(".gitattributes, the registry of generated trees, marks no `<dir>/** " +
			"linguist-generated=true` entry: either the entries are gone or the parser no longer " +
			"recognises them, and every agreement check would compare against an empty set")
	}
	return trees
}

// TestGeneratedTreeRegistry checks that the registry read from the committed
// .gitattributes names real directories.
func TestGeneratedTreeRegistry(t *testing.T) {
	// Attributes checked: the registry is non-empty, and each entry is an
	// existing directory under the repository root.
	t.Parallel()

	for _, tree := range generatedTreeRegistry(t) {
		info, err := os.Stat(filepath.Join(repoRoot(t), filepath.FromSlash(tree)))
		switch {
		case err != nil:
			t.Errorf(".gitattributes marks %s/** as generated, but %s does not exist: %v", tree, tree, err)
		case !info.IsDir():
			t.Errorf(".gitattributes marks %s/** as generated, but %s is not a directory", tree, tree)
		}
	}
}

// TestGeneratedTreesAgree checks that the two hooks, the contract rule,
// .gitignore, docs/architecture.md and tools/check-generated.sh each name
// exactly the trees .gitattributes registers.
func TestGeneratedTreesAgree(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// rel is the slash-separated repository path of the file compared.
		rel string
		// parse reads that file's list of generated trees.
		parse func(body string) ([]string, error)
		// sourceTrees is the trees the file may name that the registry does not,
		// because the file also covers what the trees are generated from; such a
		// tree is neither missing nor extra.
		sourceTrees []string
	}{
		{
			rel:   ".claude/hooks/allow-tracked-source-edits.sh",
			parse: generatedTreesFromHook,
		},
		{
			rel:   ".claude/hooks/format-on-edit.sh",
			parse: infallible(generatedTreesFromFormatHook),
		},
		{
			rel:         ".claude/rules/contract.md",
			parse:       infallible(generatedTreesFromRulePaths),
			sourceTrees: []string{"contracts"},
		},
		{
			rel:   ".gitignore",
			parse: infallible(generatedTreesFromGitignore),
		},
		{
			rel:   "docs/architecture.md",
			parse: infallible(generatedTreesFromArchitecture),
		},
		{
			rel:   "tools/check-generated.sh",
			parse: generatedTreesFromCheckScript,
		},
	}

	for _, tt := range tests {
		t.Run(tt.rel, func(t *testing.T) {
			// Attributes checked: the trees the registry has that this file lacks,
			// and the trees this file has that the registry lacks.
			t.Parallel()

			registry := generatedTreeRegistry(t)
			got, err := tt.parse(readRepoFile(t, tt.rel, generateHint))
			if err != nil {
				t.Fatalf("%s: %v", tt.rel, err)
			}
			got = slices.DeleteFunc(got, func(tree string) bool {
				return slices.Contains(tt.sourceTrees, tree)
			})

			missing, extra := missingAndExtra(registry, got)
			for _, tree := range missing {
				t.Errorf("%s does not name %s/**, which .gitattributes — the registry of generated "+
					"trees — marks linguist-generated=true: add it to %s, or remove it from the registry "+
					"if the tree is no longer generated", tt.rel, tree, tt.rel)
			}
			for _, tree := range extra {
				t.Errorf("%s names %s/**, which .gitattributes — the registry of generated trees — "+
					"does not mark linguist-generated=true: register it there, or remove it from %s",
					tt.rel, tree, tt.rel)
			}
		})
	}
}
