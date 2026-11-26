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
// The section runs from its heading to the next heading of level 1 to 3 that
// sits outside a code fence. Its curl commands are read out of its fenced code
// blocks, with ` \` continuations joined and single or double quotes stripped:
// the method is the argument after `-X` (GET without one) and the path is that
// of the `http://localhost:8080` URL, query string dropped.
//
// Scenarios:
//  1. section exists — checks: deploy/README.md has a line
//     `### Playing a title from a browser`
//  2. calls are in the contract — checks: every curl call's (method, path)
//     matches a `paths:` entry of contracts/openapi.yaml, a `{x}` template
//     segment matching any one segment and literal segments matching exactly;
//     an unmatched call is reported by its method and path
//  3. call order — checks: the operationIds of the matched calls contain
//     startScan, getScanStatus, issuePairing, claimPairing, listMovies as an
//     in-order subsequence
//  4. localStorage key — checks: the section's `localStorage.setItem("<key>"`
//     key equals the DEVICE_TOKEN_KEY constant in web/src/api/deviceToken.ts
//  5. play URL — checks: some `http://localhost:8080/#/play/...` URL in the
//     section has a hash that is `#/play/movie/` followed by exactly one
//     non-empty segment and matches PLAY_ROUTE in web/src/route.ts
//  6. no literal token — checks: every `Authorization: Bearer X` a curl call
//     carries has X starting with `$`, a shell variable reference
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
// this order: scan, wait for it, pair, claim the token, find a title.
var walkthroughOperations = []string{"startScan", "getScanStatus", "issuePairing", "claimPairing", "listMovies"}

// walkthroughHeadingLine matches a Markdown heading of level 1 to 3, the
// headings that end the walkthrough section.
var walkthroughHeadingLine = regexp.MustCompile(`^#{1,3} `)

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

// walkthroughSectionOf returns the walkthrough section of readme, from its
// heading up to the next level 1 to 3 heading outside a code fence, and
// whether the heading was found at all.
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
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "```") {
			inFence = !inFence
			continue
		}
		// INVARIANT: {1,3} is walkthroughHeading's level (###) and above; move the
		// heading and walkthroughHeadingLine must follow.
		if !inFence && walkthroughHeadingLine.MatchString(lines[i]) {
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
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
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
	// writes none, and a `$VAR` must survive as written for the bearer-token check.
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

// TestWalkthroughCallsMatchTheContract pins scenarios 2, 3 and 6: every curl
// command reaches an operation the contract defines, the commands run the
// scan-pair-list sequence in order, and none of them carries a literal token.
func TestWalkthroughCallsMatchTheContract(t *testing.T) {
	t.Parallel()

	calls := walkthroughCalls(t, walkthroughSection(t))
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
		{name: "calls scan, poll, issue, claim and list in that order", check: func(t *testing.T) {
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
		{name: "no call carries a literal bearer token", check: func(t *testing.T) {
			for _, call := range calls {
				for _, header := range call.Headers {
					name, value, ok := strings.Cut(header, ":")
					if !ok || !strings.EqualFold(strings.TrimSpace(name), "Authorization") {
						continue
					}
					scheme, token, _ := strings.Cut(strings.TrimSpace(value), " ")
					if !strings.EqualFold(scheme, "Bearer") {
						continue
					}
					if !strings.HasPrefix(strings.TrimSpace(token), "$") {
						t.Errorf("%s %s sends a literal bearer token (length %d), want a $VARIABLE; "+
							"a token never belongs in a committed file", call.Method, call.Path, len(token))
					}
				}
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.check)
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
