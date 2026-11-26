// Tests for the `### Playing a title from a browser` walkthrough in
// deploy/README.md (issue #891): the steps that take a fresh compose run from
// an empty index to a title playing in a browser. The walkthrough is prose a
// reader copies from, so nothing else would notice it drifting from the
// contract or the web app; these tests pin it against both.
//
// Placement note, same as compose_test.go's: this sits at the server module's
// root because its subject is a repository-level document, and the server
// module is the only Go module `make test` runs. It reaches outside the module
// through readRepoFile (repo_files_test.go), which skips (loudly) if the module
// was extracted without the surrounding repository, and reads the contract
// through contract_test.go's loadContract and operations. Once the repository
// root is found, a missing section is a failure, not a skip.
//
// The section runs from its heading to the next heading of its own level or
// above that sits outside a code fence. Its curl commands are read out of its
// fenced code blocks, with ` \` continuations joined and single or double
// quotes stripped: the method is the argument after `-X` (GET without one) and
// the path is that of the `http://localhost:8080` URL, query string dropped.
//
// Scenarios:
//  1. section exists — checks: deploy/README.md has a line
//     `### Playing a title from a browser`
//  2. calls are in the contract — checks: every curl call's (method, path)
//     matches a `paths:` entry of contracts/openapi.yaml, a `{x}` template
//     segment matching any one segment and literal segments matching exactly;
//     an unmatched call is reported by its method and path
//  3. call order — checks: the operationIds of the matched calls contain
//     getScanStatus, issuePairing, claimPairing, listMovies as an in-order
//     subsequence (the startup scan makes startScan a rescan step, #899)
//  4. localStorage key — checks: the section's `localStorage.setItem("<key>"`
//     key equals the DEVICE_TOKEN_KEY constant in web/src/api/deviceToken.ts
//  5. play URL — checks: some `http://localhost:8080/#/play/...` URL in the
//     section has a hash that is `#/play/movie/` followed by exactly one
//     non-empty segment and matches PLAY_ROUTE in web/src/route.ts
//  6. no Authorization header on the command line (issue #898) — checks: no
//     curl call has a `-H`/`--header` value whose name is `Authorization`
//     (case-insensitive), since curl's argv is readable by every local user
//     through `ps`; an offending call is reported by its method and path,
//     never by the token
//  7. authenticated calls read their headers from stdin or a file (issue #898)
//     — checks: every call matching a contract operation whose own `security`
//     is not optional (isOptionalSecurity: an empty list, or one holding an
//     empty requirement) has at least one `-H`/`--header` value starting with
//     `@`, curl's `@-` or `@file` form
//  8. no literal bearer token (issue #898) — checks: on every code line, the
//     word after each `Bearer` (case-insensitive) starts with `$`, or is a
//     printf `%s` (optionally followed by `\n`) whose next argument word starts
//     with `$`; an offending line is reported by its calls' methods and paths
//     and the token's length, never by the token. walkthroughLiteralBearers,
//     the check itself, is pinned against hand-written lines by
//     TestWalkthroughLiteralBearers
//  9. fence lines (issue #903) — checks: walkthroughIsFence is true for a line
//     whose trimmed text starts with three backticks (bare, with an info string,
//     or indented under a list item) and false for backticks after text, two
//     backticks or an empty line
//  10. heading level (issue #903) — checks: walkthroughHeadingLevel counts the
//     leading `#` of a heading followed by a space (walkthroughHeading is 3),
//     and is 0 for a `#` with no space after it, plain text or an empty line
//  11. section bounds (issue #903) — checks: walkthroughSectionOf on
//     hand-written READMEs returns ok=false without the heading, and otherwise
//     exactly the lines from the heading up to the next level 1 to 3 heading
//     outside a code fence: not a `####` heading, not a `# comment` inside an
//     indented fence, and up to the end of the file when no heading follows
package server_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// walkthroughReadme is the README holding the walkthrough, relative to the
// repository root makefileRoot finds.
const walkthroughReadme = "deploy/README.md"

// walkthroughHeading is the walkthrough section's heading line.
const walkthroughHeading = "### Playing a title from a browser"

// walkthroughOrigin is the origin every walkthrough URL starts with: the port
// deploy/docker-compose.yml publishes on localhost.
const walkthroughOrigin = "http://localhost:8080"

// walkthroughPlayPrefix is the hash prefix of a play route for a movie.
const walkthroughPlayPrefix = "#/play/movie/"

// walkthroughOperations are the operationIds the walkthrough must call, in
// this order: wait for the startup scan, pair, claim the token, find a title.
// startScan is not among them: compose scans on startup (#899), so the
// walkthrough only needs it for a rescan, wherever it shows that.
var walkthroughOperations = []string{"getScanStatus", "issuePairing", "claimPairing", "listMovies"}

// walkthroughSetItem matches a localStorage write and captures its key.
var walkthroughSetItem = regexp.MustCompile(`localStorage\.setItem\("([^"]*)"`)

// walkthroughPlayURL matches a play URL on walkthroughOrigin and captures its
// hash, which runs up to whitespace, a quote, a backtick or a closing
// parenthesis, so a `<id>` placeholder stays whole.
var walkthroughPlayURL = regexp.MustCompile(regexp.QuoteMeta(walkthroughOrigin) + "/(#/play/[^\\s\"'`)]*)")

// walkthroughTokenKey matches the DEVICE_TOKEN_KEY declaration in
// web/src/api/deviceToken.ts and captures its value.
var walkthroughTokenKey = regexp.MustCompile(`export const DEVICE_TOKEN_KEY = "([^"]*)";`)

// walkthroughPlayRoute matches the PLAY_ROUTE regex literal in
// web/src/route.ts and captures its source between the slashes.
var walkthroughPlayRoute = regexp.MustCompile(`const PLAY_ROUTE = /(.+)/;`)

// walkthroughCall is one curl command in the walkthrough.
type walkthroughCall struct {
	// Line is the command as written, continuations joined, for messages.
	Line string
	// Method is the upper-case HTTP method: `-X`'s argument, or GET.
	Method string
	// Path is the URL's path, without origin or query string; empty when the
	// command names no walkthroughOrigin URL.
	Path string
	// Headers are the values of the command's `-H` and `--header` arguments.
	Headers []string
}

// walkthroughIsFence reports whether line opens or closes a fenced code block:
// it starts with three backticks once leading whitespace is trimmed, because
// the walkthrough's fences sit indented under list items.
func walkthroughIsFence(line string) bool {
	return strings.HasPrefix(strings.TrimSpace(line), "```")
}

// walkthroughHeadingLevel returns the level of a Markdown heading line, the
// number of leading `#` when a space follows them, or 0 when line is not a
// heading.
func walkthroughHeadingLevel(line string) int {
	level := len(line) - len(strings.TrimLeft(line, "#"))
	if level == 0 || !strings.HasPrefix(line[level:], " ") {
		return 0
	}
	return level
}

// walkthroughEndsSection reports whether line is a heading that ends the
// walkthrough section: one of walkthroughHeading's own level or above.
func walkthroughEndsSection(line string) bool {
	level := walkthroughHeadingLevel(line)
	return level > 0 && level <= walkthroughHeadingLevel(walkthroughHeading)
}

// walkthroughSectionOf returns the walkthrough section of readme, from its
// heading up to the next heading of its level or above outside a code fence,
// and whether the heading was found at all.
func walkthroughSectionOf(readme string) (string, bool) {
	lines := strings.Split(readme, "\n")
	start := slices.IndexFunc(lines, func(line string) bool {
		return strings.TrimRight(line, " \r") == walkthroughHeading
	})
	if start < 0 {
		return "", false
	}
	end := len(lines)
	inFence := false
	for i := start + 1; i < len(lines); i++ {
		// Fences sit indented under list items, and a `# ...` line inside one is
		// a shell comment, not a heading: it must not end the section.
		if walkthroughIsFence(lines[i]) {
			inFence = !inFence
			continue
		}
		if !inFence && walkthroughEndsSection(lines[i]) {
			end = i
			break
		}
	}
	return strings.Join(lines[start:end], "\n"), true
}

// walkthroughSection reads deploy/README.md and returns the walkthrough
// section, failing the test if the file or the section is missing: issue #891
// is what puts it there.
func walkthroughSection(t *testing.T) string {
	t.Helper()

	section, ok := walkthroughSectionOf(readRepoFile(t, walkthroughReadme, ""))
	if !ok {
		t.Fatalf("%s has no %q section; issue #891 adds it under ### Local development with compose",
			walkthroughReadme, walkthroughHeading)
	}
	return section
}

// walkthroughCodeLines returns the lines inside the section's fenced code
// blocks, each line ending in ` \` joined with the one after it.
func walkthroughCodeLines(section string) []string {
	var lines []string
	inFence := false
	pending := ""
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimRight(line, " \r")
		if walkthroughIsFence(line) {
			// A block's last line ending in ` \` continues nothing: flush it
			// here so it cannot prefix the first line of the next block.
			if pending != "" {
				lines = append(lines, pending)
				pending = ""
			}
			inFence = !inFence
			continue
		}
		if !inFence {
			continue
		}
		if joined, ok := strings.CutSuffix(line, " \\"); ok {
			pending += joined + " "
			continue
		}
		lines = append(lines, pending+line)
		pending = ""
	}
	if pending != "" {
		lines = append(lines, pending)
	}
	return lines
}

// walkthroughWords splits a shell command line into words the way the shell
// would for these purposes: on unquoted whitespace, with single and double
// quotes removed and their contents kept together. Shell operators that sit
// as their own word (`|`, `&&`, `;`) are kept as words.
func walkthroughWords(line string) []string {
	var words []string
	var word strings.Builder
	inWord := false
	var quote rune
	// No backslash escapes, `$'...'`, `#` comments or expansion: the walkthrough
	// writes none, and a `$VAR` must survive as written for the literal bearer
	// token check (scenario 8, walkthroughLiteralBearers), as must the `\n` that
	// walkthroughPrintfConversions matches.
	for _, r := range line {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		words = append(words, word.String())
	}
	return words
}

// walkthroughIsCurl reports whether word invokes curl, bare or as the start of
// a command substitution such as `$(curl`.
func walkthroughIsCurl(word string) bool {
	return word == "curl" || strings.HasSuffix(word, "(curl")
}

// walkthroughCallsIn returns the curl commands on one code line. A command
// runs from its `curl` word to the next shell operator or the next `curl`.
func walkthroughCallsIn(line string) []walkthroughCall {
	var calls []walkthroughCall
	words := walkthroughWords(line)
	for i := 0; i < len(words); i++ {
		if !walkthroughIsCurl(words[i]) {
			continue
		}
		call := walkthroughCall{Line: strings.TrimSpace(line), Method: "GET"}
		for i++; i < len(words); i++ {
			word := words[i]
			// An operator ends the call only as its own spaced word. Stepping back
			// hands this word to the outer loop, so a second `curl` starts a call.
			if walkthroughIsCurl(word) || slices.Contains([]string{"|", "||", "&&", ";"}, word) {
				i--
				break
			}
			switch {
			// Spaced forms only: `-XPOST` or `--request=POST` would read as GET and
			// then miss the contract.
			case (word == "-X" || word == "--request") && i+1 < len(words):
				i++
				call.Method = strings.ToUpper(words[i])
			case (word == "-H" || word == "--header") && i+1 < len(words):
				i++
				call.Headers = append(call.Headers, words[i])
			case strings.HasPrefix(word, walkthroughOrigin):
				path := strings.TrimPrefix(word, walkthroughOrigin)
				path, _, _ = strings.Cut(path, "?")
				path, _, _ = strings.Cut(path, "#")
				// `$(curl ... URL)` leaves the substitution's `)` on the URL word;
				// see walkthroughIsCurl.
				call.Path = strings.TrimRight(path, ")")
			}
		}
		calls = append(calls, call)
	}
	return calls
}

// walkthroughCalls returns every curl command in the section's code blocks,
// failing the test if there are none.
func walkthroughCalls(t *testing.T, section string) []walkthroughCall {
	t.Helper()

	var calls []walkthroughCall
	for _, line := range walkthroughCodeLines(section) {
		calls = append(calls, walkthroughCallsIn(line)...)
	}
	if len(calls) == 0 {
		t.Fatalf("the %q section has no curl command in a code block", walkthroughHeading)
	}
	return calls
}

// walkthroughPathMatches reports whether a concrete request path matches a
// contract path template: same number of segments, a `{x}` segment matching
// any one non-empty segment, every other segment equal.
func walkthroughPathMatches(template, path string) bool {
	want, got := strings.Split(template, "/"), strings.Split(path, "/")
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		if strings.HasPrefix(want[i], "{") && strings.HasSuffix(want[i], "}") {
			if got[i] == "" {
				return false
			}
			continue
		}
		if want[i] != got[i] {
			return false
		}
	}
	return true
}

// walkthroughOperationFor returns the operation a call reaches, and whether
// there is one.
func walkthroughOperationFor(ops []operation, call walkthroughCall) (operation, bool) {
	for _, op := range ops {
		// Compared verbatim with contracts/openapi.yaml's paths: keys, which carry
		// /api/v1 because the contract's servers url is "/".
		if strings.ToUpper(op.method) == call.Method && walkthroughPathMatches(op.path, call.Path) {
			return op, true
		}
	}
	return operation{}, false
}

// walkthroughPrintfConversions are the credential words that are a printf
// conversion rather than a token: the format's `%s`, bare or followed by the
// literal `\n` that ends the header line. walkthroughWords leaves the
// backslash as written.
var walkthroughPrintfConversions = []string{"%s", `%s\n`}

// walkthroughLiteralBearers returns the length of every literal bearer token
// on one shell command line, or nil when there is none. A credential is the
// whitespace-separated field after a `Bearer` field (case-insensitive) within
// the line's words. It is fine when it starts with `$`, a shell variable, or
// when it is one of walkthroughPrintfConversions and the word after the one
// holding it, printf's next argument, starts with `$`. Anything else is a
// token committed to the README; for a conversion the reported length is that
// of the argument word, zero when there is none. Lengths, never values, so a
// failure message cannot leak the token it caught.
func walkthroughLiteralBearers(line string) []int {
	// fieldOf is one whitespace-separated piece of a word, with the index of
	// the word it came from, so a conversion can find printf's next argument.
	type fieldOf struct {
		// text is the field itself.
		text string
		// word is the index in words of the word holding the field.
		word int
	}
	words := walkthroughWords(line)
	var fields []fieldOf
	for i, word := range words {
		for _, text := range strings.Fields(word) {
			fields = append(fields, fieldOf{text: text, word: i})
		}
	}
	var lengths []int
	for i := 0; i+1 < len(fields); i++ {
		if !strings.EqualFold(fields[i].text, "Bearer") {
			continue
		}
		credential := fields[i+1]
		switch {
		case strings.HasPrefix(credential.text, "$"):
		case slices.Contains(walkthroughPrintfConversions, credential.text):
			argument := ""
			if credential.word+1 < len(words) {
				argument = words[credential.word+1]
			}
			if !strings.HasPrefix(argument, "$") {
				lengths = append(lengths, len(argument))
			}
		default:
			lengths = append(lengths, len(credential.text))
		}
	}
	return lengths
}

// walkthroughIsSubsequence reports whether want appears within got in order,
// not necessarily contiguously.
func walkthroughIsSubsequence(want, got []string) bool {
	i := 0
	for _, id := range got {
		if i < len(want) && id == want[i] {
			i++
		}
	}
	return i == len(want)
}

// walkthroughCheck is one named subtest of the walkthrough tests.
type walkthroughCheck struct {
	// name is the subtest name.
	name string
	// check fails the subtest if the property does not hold.
	check func(t *testing.T)
}

// TestWalkthroughSectionExists pins scenario 1: deploy/README.md carries the
// browser walkthrough under its compose section.
func TestWalkthroughSectionExists(t *testing.T) {
	t.Parallel()

	if section := walkthroughSection(t); strings.TrimSpace(strings.TrimPrefix(section, walkthroughHeading)) == "" {
		t.Errorf("the %q section is empty", walkthroughHeading)
	}
}

// TestWalkthroughCallsMatchTheContract pins scenarios 2, 3, 6, 7 and 8: every
// curl command reaches an operation the contract defines, the commands run the
// scan-pair-list sequence in order, none of them puts an Authorization header
// on its command line, every call to an authenticated operation reads a header
// from stdin or a file instead, and no code line writes a bearer token out.
func TestWalkthroughCallsMatchTheContract(t *testing.T) {
	t.Parallel()

	section := walkthroughSection(t)
	calls := walkthroughCalls(t, section)
	ops := operations(loadContract(t))

	tests := []walkthroughCheck{
		{name: "every call is a contract operation", check: func(t *testing.T) {
			for _, call := range calls {
				if call.Path == "" {
					t.Errorf("curl command names no %s URL: %s", walkthroughOrigin, call.Line)
					continue
				}
				if _, ok := walkthroughOperationFor(ops, call); !ok {
					t.Errorf("%s %s matches no operation in contracts/openapi.yaml: %s",
						call.Method, call.Path, call.Line)
				}
			}
		}},
		{name: "calls poll, issue, claim and list in that order", check: func(t *testing.T) {
			var ids []string
			for _, call := range calls {
				if op, ok := walkthroughOperationFor(ops, call); ok {
					ids = append(ids, op.id)
				}
			}
			if !walkthroughIsSubsequence(walkthroughOperations, ids) {
				t.Errorf("walkthrough calls %q, want %q among them in that order", ids, walkthroughOperations)
			}
		}},
		{name: "no call puts an Authorization header on its command line", check: func(t *testing.T) {
			for _, call := range calls {
				for _, header := range call.Headers {
					name, _, ok := strings.Cut(header, ":")
					// Only the name is inspected or reported: the value is the token.
					if ok && strings.EqualFold(strings.TrimSpace(name), "Authorization") {
						t.Errorf("%s %s passes an Authorization header in curl's argv, readable by any "+
							"local user through ps; pipe it in with -H @- instead", call.Method, call.Path)
					}
				}
			}
		}},
		{name: "authenticated calls read their headers from stdin or a file", check: func(t *testing.T) {
			for _, call := range calls {
				op, ok := walkthroughOperationFor(ops, call)
				// An unmatched call is reported by the "every call is a contract operation" subtest.
				// A nil security is not open: the operation inherits the contract's root
				// bearerAuth requirement.
				if !ok || isOptionalSecurity(field(op.node, "security")) {
					continue
				}
				if !slices.ContainsFunc(call.Headers, func(header string) bool {
					return strings.HasPrefix(header, "@")
				}) {
					t.Errorf("%s %s (%s) requires a credential but reads no header from stdin or a file; "+
						"want a -H @- or -H @file argument", call.Method, call.Path, op.id)
				}
			}
		}},
		{name: "no code line carries a literal bearer token", check: func(t *testing.T) {
			for i, line := range walkthroughCodeLines(section) {
				lengths := walkthroughLiteralBearers(line)
				if len(lengths) == 0 {
					continue
				}
				// The line holds the token, so it is described by its calls only.
				var targets []string
				for _, call := range walkthroughCallsIn(line) {
					targets = append(targets, call.Method+" "+call.Path)
				}
				t.Errorf("code line %d (curl calls %q) carries a literal bearer token (lengths %v), "+
					"want a $VARIABLE; a token never belongs in a committed file", i+1, targets, lengths)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.check)
	}
}

// TestWalkthroughLiteralBearers pins the check behind scenario 8 against
// hand-written lines, so a README that already passes cannot hide a check
// that has stopped catching anything: each case's line yields exactly the
// token lengths listed, none for a line whose credential is a variable.
func TestWalkthroughLiteralBearers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// line is the shell command line checked.
		line string
		// want is the literal token lengths walkthroughLiteralBearers must return.
		want []int
	}{
		{
			name: "README shape: printf %s with a variable piped to curl -H @- passes",
			line: `printf 'Authorization: Bearer %s\n' "$MEDIAPLAYER_ADMIN_TOKEN" | curl -X POST -H @- http://localhost:8080/api/v1/scans`,
		},
		{
			name: "literal token in the printf format fails",
			line: `printf 'Authorization: Bearer abc\n' | curl -H @- http://localhost:8080/api/v1/movies`,
			want: []int{len(`abc\n`)},
		},
		{
			name: "printf %s with a literal argument fails",
			line: `printf 'Authorization: Bearer %s\n' abc | curl -H @- http://localhost:8080/api/v1/movies`,
			want: []int{len("abc")},
		},
		{
			name: "printf %s with no argument fails",
			line: `printf 'Authorization: Bearer %s\n'`,
			want: []int{0},
		},
		{
			name: "-H with a variable passes this check",
			line: `curl -H "Authorization: Bearer $X" http://localhost:8080/api/v1/movies`,
		},
		{
			name: "-H with a literal token fails",
			line: `curl -H "Authorization: Bearer abc" http://localhost:8080/api/v1/movies`,
			want: []int{len("abc")},
		},
		{
			name: "lower-case scheme with a literal token fails",
			line: `curl -H "Authorization: bearer abcdef" http://localhost:8080/api/v1/movies`,
			want: []int{len("abcdef")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := walkthroughLiteralBearers(tt.line); !slices.Equal(got, tt.want) {
				t.Errorf("walkthroughLiteralBearers = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestWalkthroughIsFence pins scenario 9: the fence test walkthroughSectionOf
// and walkthroughCodeLines share recognises an opening or closing fence line,
// indented or not, and nothing that merely contains backticks.
func TestWalkthroughIsFence(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// line is the README line checked.
		line string
		// want is whether walkthroughIsFence must call line a fence.
		want bool
	}{
		{name: "bare fence", line: "```", want: true},
		{name: "fence with an info string", line: "```sh", want: true},
		{name: "fence indented under a list item", line: "   ```", want: true},
		{name: "backticks after text", line: "text ```", want: false},
		{name: "two backticks", line: "``", want: false},
		{name: "empty line", line: "", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := walkthroughIsFence(tt.line); got != tt.want {
				t.Errorf("walkthroughIsFence(%q) = %v, want %v", tt.line, got, tt.want)
			}
		})
	}
}

// TestWalkthroughHeadingLevel pins scenario 10: a heading's level is its
// count of leading `#` when a space follows them, and 0 for anything else.
func TestWalkthroughHeadingLevel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// heading is the README line checked.
		heading string
		// want is the level walkthroughHeadingLevel must return.
		want int
	}{
		{name: "walkthroughHeading is level 3", heading: walkthroughHeading, want: 3},
		{name: "level 1", heading: "# A", want: 1},
		{name: "level 4", heading: "#### A", want: 4},
		{name: "hash without a space is no heading", heading: "#A", want: 0},
		{name: "plain text is no heading", heading: "no heading", want: 0},
		{name: "empty line is no heading", heading: "", want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := walkthroughHeadingLevel(tt.heading); got != tt.want {
				t.Errorf("walkthroughHeadingLevel(%q) = %d, want %d", tt.heading, got, tt.want)
			}
		})
	}
}

// TestWalkthroughSectionOf pins scenario 11 against hand-written READMEs, so
// the section bounds hold whatever deploy/README.md happens to contain: each
// case's readme yields exactly the section and found flag listed.
func TestWalkthroughSectionOf(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// readme is the README text searched.
		readme string
		// want is the section walkthroughSectionOf must return.
		want string
		// wantOK is whether walkthroughSectionOf must report the heading found.
		wantOK bool
	}{
		{
			name:   "missing heading is not found",
			readme: "# Deploy\n\n### Something else\nbody\n",
			want:   "",
			wantOK: false,
		},
		{
			name:   "ends at the next level 2 heading",
			readme: "intro\n" + walkthroughHeading + "\nbody\n\n## Next\nafter\n",
			want:   walkthroughHeading + "\nbody\n",
			wantOK: true,
		},
		{
			name:   "ends at the next level 3 heading",
			readme: walkthroughHeading + "\nbody\n### Sibling\nafter\n",
			want:   walkthroughHeading + "\nbody",
			wantOK: true,
		},
		{
			name:   "does not end at a level 4 heading",
			readme: walkthroughHeading + "\nbody\n#### Sub-step\nmore\n## Next\nafter\n",
			want:   walkthroughHeading + "\nbody\n#### Sub-step\nmore",
			wantOK: true,
		},
		{
			name: "does not end at a comment line inside an indented fence",
			readme: walkthroughHeading + "\n1. Start it:\n   ```sh\n# start the stack\n   docker compose up\n   ```\n" +
				"done\n## Next\nafter\n",
			want:   walkthroughHeading + "\n1. Start it:\n   ```sh\n# start the stack\n   docker compose up\n   ```\ndone",
			wantOK: true,
		},
		{
			name:   "runs to the end of the file without a later heading",
			readme: "# Deploy\n" + walkthroughHeading + "\nbody\nlast\n",
			want:   walkthroughHeading + "\nbody\nlast\n",
			wantOK: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := walkthroughSectionOf(tt.readme)
			if ok != tt.wantOK {
				t.Fatalf("walkthroughSectionOf found = %v, want %v", ok, tt.wantOK)
			}
			if got != tt.want {
				t.Errorf("walkthroughSectionOf section = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestWalkthroughBrowserStepsMatchTheWebApp pins scenarios 4 and 5: the
// console step stores the token under the key the web app reads, and the play
// URL is one the web app's hash route accepts.
func TestWalkthroughBrowserStepsMatchTheWebApp(t *testing.T) {
	t.Parallel()

	section := walkthroughSection(t)

	tests := []walkthroughCheck{
		{name: "localStorage key is DEVICE_TOKEN_KEY", check: func(t *testing.T) {
			match := walkthroughTokenKey.FindStringSubmatch(readRepoFile(t, "web/src/api/deviceToken.ts", ""))
			if match == nil {
				t.Fatalf("web/src/api/deviceToken.ts has no `export const DEVICE_TOKEN_KEY = \"...\";`")
			}
			want := match[1]
			var keys []string
			for _, line := range walkthroughCodeLines(section) {
				for _, set := range walkthroughSetItem.FindAllStringSubmatch(line, -1) {
					keys = append(keys, set[1])
				}
			}
			if len(keys) == 0 {
				t.Fatalf("the %q section has no localStorage.setItem(\"<key>\", ...) in a code block", walkthroughHeading)
			}
			for _, key := range keys {
				if key != want {
					t.Errorf("walkthrough sets localStorage key %q, want DEVICE_TOKEN_KEY %q", key, want)
				}
			}
		}},
		{name: "play URL is a movie play route", check: func(t *testing.T) {
			match := walkthroughPlayRoute.FindStringSubmatch(readRepoFile(t, "web/src/route.ts", ""))
			if match == nil {
				t.Fatalf("web/src/route.ts has no `const PLAY_ROUTE = /.../;`")
			}
			// PLAY_ROUTE is JS regex source run through RE2: this holds while route.ts
			// uses no flags and stays inside the syntax both engines share.
			route, err := regexp.Compile(match[1])
			if err != nil {
				t.Fatalf("compile PLAY_ROUTE /%s/: %v", match[1], err)
			}
			hashes := walkthroughPlayURL.FindAllStringSubmatch(section, -1)
			if len(hashes) == 0 {
				t.Fatalf("the %q section has no %s/#/play/... URL", walkthroughHeading, walkthroughOrigin)
			}
			var seen []string
			for _, hash := range hashes {
				id, ok := strings.CutPrefix(hash[1], walkthroughPlayPrefix)
				if ok && id != "" && !strings.Contains(id, "/") && route.MatchString(hash[1]) {
					return
				}
				seen = append(seen, hash[1])
			}
			t.Errorf("play URL hashes %q, want one that is %s followed by one non-empty id segment "+
				"and matches web/src/route.ts PLAY_ROUTE /%s/", seen, walkthroughPlayPrefix, match[1])
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.check)
	}
}
