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
//  6. no credential on the command line (issues #898, #996) — checks: no curl
//     call has a `-H`/`--header` value, spaced, glued or in `--header=` form,
//     whose name is `Authorization` (case-insensitive); none uses
//     `--oauth2-bearer`, `-u`/`--user` or `-b`/`--cookie` in any form; and no
//     walkthroughOrigin URL has a query parameter whose name contains `token`,
//     `code`, `key` or `auth` (case-insensitive), since curl's argv is readable
//     by every local user through `ps`; an offending call is reported by its
//     method and path, never by the token. walkthroughCallCredentialProblems,
//     the check itself, is pinned against hand-written lines by
//     TestWalkthroughCallCredentialProblems
//  7. authenticated calls read an Authorization header from stdin (issues #898,
//     #997) — checks: every call matching a contract operation whose own
//     `security` is not optional (isOptionalSecurity: an empty list, or one
//     holding an empty requirement) has a `-H @-` and is piped from a printf
//     whose format starts with `Authorization:` (case-insensitive); a header
//     file does not count, since its contents cannot be checked.
//     walkthroughReadsAuthorizationFromStdin, the check itself, is pinned
//     against hand-written lines by TestWalkthroughReadsAuthorizationFromStdin
//  8. no literal bearer token (issue #898) — checks: on every code line, the
//     word after each `Bearer` (case-insensitive) starts with `$`, or is a
//     printf `%s` (optionally followed by `\n`) whose own argument word, past
//     those of the format's earlier `%s` (#998), starts with `$`; a `Bearer`
//     with nothing after it fails with length 0; an offending line is reported by its calls' methods and paths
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
	"fmt"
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
	// Headers are the values of the command's `-H` and `--header` arguments,
	// spaced, glued (`-HName: value`) or in `--header=` form.
	Headers []string
	// Credentials names each argv credential form the command uses other than
	// a header (#996): a walkthroughCredentialOptions option, or a query
	// parameter walkthroughQueryCredential matches. Only the form is kept,
	// never its value.
	Credentials []string
	// Piped are the words of the command whose output is piped into this one
	// (`printf ... | curl`), from that command's first word up to the `|`; nil
	// when the call does not follow a `|` (#997).
	Piped []string
}

// walkthroughReadsAuthorizationFromStdin reports whether call reads an
// Authorization header from stdin (scenario 7, #997): it has a `-H @-` and the
// command piped into it is a printf whose format starts with `Authorization:`,
// case-insensitive. A header file does not count, since its contents cannot be
// checked.
func walkthroughReadsAuthorizationFromStdin(call walkthroughCall) bool {
	if !slices.Contains(call.Headers, "@-") || len(call.Piped) < 2 || call.Piped[0] != "printf" {
		return false
	}
	name, _, ok := strings.Cut(call.Piped[1], ":")
	return ok && strings.EqualFold(strings.TrimSpace(name), "Authorization")
}

// walkthroughPipedInto returns the words of the command that words[:curl] ends
// with when that command is piped into the word at index curl, or nil when the
// word before curl is not a `|`.
func walkthroughPipedInto(words []string, curl int) []string {
	if curl < 1 || words[curl-1] != "|" {
		return nil
	}
	start := curl - 1
	for start > 0 && !slices.Contains([]string{"|", "||", "&&", ";"}, words[start-1]) {
		start--
	}
	return words[start : curl-1]
}

// walkthroughCredentialOptions are the curl options that put a credential in
// argv whatever their value, so the walkthrough may use none of them (#996).
var walkthroughCredentialOptions = []string{"--oauth2-bearer", "-u", "--user", "-b", "--cookie"}

// walkthroughQueryCredential matches a query parameter name that reads as a
// credential (#996); other parameters, such as a future `limit`, stay legal.
var walkthroughQueryCredential = regexp.MustCompile(`(?i)token|code|key|auth`)

// walkthroughCredentialOption returns the walkthroughCredentialOptions entry
// word uses, spaced (the word itself), in `=` form, or glued for a short
// option (`-uname:secret`); spaced reports whether the value is the next word.
func walkthroughCredentialOption(word string) (option string, spaced, ok bool) {
	for _, opt := range walkthroughCredentialOptions {
		switch {
		case word == opt:
			return opt, true, true
		case strings.HasPrefix(word, opt+"="):
			return opt, false, true
		case len(opt) == 2 && len(word) > 2 && strings.HasPrefix(word, opt):
			return opt, false, true
		}
	}
	return "", false, false
}

// walkthroughQueryCredentials returns one form name per query parameter of
// rawQuery whose name walkthroughQueryCredential matches. The name is not put
// in the form: like the value, it is the URL's business, not the report's.
func walkthroughQueryCredentials(rawQuery string) []string {
	var forms []string
	for _, pair := range strings.Split(rawQuery, "&") {
		name, _, _ := strings.Cut(pair, "=")
		if walkthroughQueryCredential.MatchString(name) {
			forms = append(forms, "a credential in the URL's query string")
		}
	}
	return forms
}

// walkthroughCallCredentialProblems returns one message per argv credential
// call carries (scenario 6): an Authorization header in any -H form, and every
// entry of Credentials. Each message names the call by method and path only:
// the line, a header's value and a query string can all hold the token.
func walkthroughCallCredentialProblems(call walkthroughCall) []string {
	var problems []string
	for _, header := range call.Headers {
		name, _, ok := strings.Cut(header, ":")
		// Only the name is inspected or reported: the value is the token.
		if ok && strings.EqualFold(strings.TrimSpace(name), "Authorization") {
			problems = append(problems, fmt.Sprintf("%s %s passes an Authorization header in curl's argv, "+
				"readable by any local user through ps; pipe it in with -H @- instead", call.Method, call.Path))
		}
	}
	for _, form := range call.Credentials {
		problems = append(problems, fmt.Sprintf("%s %s puts a credential in curl's argv with %s, readable by "+
			"any local user through ps; pipe an Authorization header in with -H @- instead",
			call.Method, call.Path, form))
	}
	return problems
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
		call := walkthroughCall{Line: strings.TrimSpace(line), Method: "GET", Piped: walkthroughPipedInto(words, i)}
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
			case strings.HasPrefix(word, "--header="):
				call.Headers = append(call.Headers, strings.TrimPrefix(word, "--header="))
			case len(word) > 2 && strings.HasPrefix(word, "-H"):
				call.Headers = append(call.Headers, word[2:])
			case strings.HasPrefix(word, walkthroughOrigin):
				path := strings.TrimPrefix(word, walkthroughOrigin)
				path, _, _ = strings.Cut(path, "#")
				path, query, _ := strings.Cut(path, "?")
				call.Credentials = append(call.Credentials,
					walkthroughQueryCredentials(strings.TrimRight(query, ")"))...)
				// `$(curl ... URL)` leaves the substitution's `)` on the URL word;
				// see walkthroughIsCurl.
				call.Path = strings.TrimRight(path, ")")
			default:
				if option, spaced, ok := walkthroughCredentialOption(word); ok {
					call.Credentials = append(call.Credentials, option)
					// The value is the next word; skip it so it is never read as a URL.
					if spaced && i+1 < len(words) {
						i++
					}
				}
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
// the line's words, empty (length 0) when `Bearer` is the last field (#998).
// It is fine when it starts with `$`, a shell variable, or when it is one of
// walkthroughPrintfConversions and printf's argument for it starts with `$`:
// the word at the format word's index + 1 + the number of `%s` before this one
// in the format (#998). Anything else is a token committed to the README; for
// a conversion the reported length is that of the argument word, zero when
// there is none. Lengths, never values, so a failure message cannot leak the
// token it caught.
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
	for i := range fields {
		if !strings.EqualFold(fields[i].text, "Bearer") {
			continue
		}
		// A Bearer with nothing after it on the line has an empty credential.
		if i+1 == len(fields) {
			lengths = append(lengths, 0)
			continue
		}
		credential := fields[i+1]
		switch {
		case strings.HasPrefix(credential.text, "$"):
		case slices.Contains(walkthroughPrintfConversions, credential.text):
			// printf consumes one argument per %s, so this conversion takes the
			// argument after the ones the format's earlier %s took.
			earlier := 0
			for _, field := range fields[:i+1] {
				if field.word == credential.word {
					earlier += strings.Count(field.text, "%s")
				}
			}
			argument := ""
			if index := credential.word + 1 + earlier; index < len(words) {
				argument = words[index]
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
// on its command line, every call to an authenticated operation reads its
// Authorization header from a printf on stdin instead, and no code line writes
// a bearer token out.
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
		{name: "no call puts a credential on its command line", check: func(t *testing.T) {
			for _, call := range calls {
				for _, problem := range walkthroughCallCredentialProblems(call) {
					t.Error(problem)
				}
			}
		}},
		{name: "authenticated calls read an Authorization header from a printf on stdin", check: func(t *testing.T) {
			for _, call := range calls {
				op, ok := walkthroughOperationFor(ops, call)
				// An unmatched call is reported by the "every call is a contract operation" subtest.
				// A nil security is not open: the operation inherits the contract's root
				// bearerAuth requirement.
				if !ok || isOptionalSecurity(field(op.node, "security")) {
					continue
				}
				if !walkthroughReadsAuthorizationFromStdin(call) {
					t.Errorf("%s %s (%s) requires a credential but reads no Authorization header from stdin; "+
						"want printf 'Authorization: …' | curl -H @-", call.Method, call.Path, op.id)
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

// TestWalkthroughCallCredentialProblems pins the check behind scenario 6
// against hand-written lines (#996): every argv credential form is reported
// once, by method and path, and never with its value; a header read from stdin,
// an ordinary header and an ordinary query parameter are not reported.
func TestWalkthroughCallCredentialProblems(t *testing.T) {
	t.Parallel()

	// secret is the credential every offending case carries; no message may hold it.
	const secret = "s3cr3tvalue"
	const base = "curl -X POST " + walkthroughOrigin + "/api/v1/pairing/claim"
	tests := []struct {
		// name is the subtest name.
		name string
		// line is the shell command line checked.
		line string
		// want is how many problems walkthroughCallCredentialProblems must report.
		want int
	}{
		{name: "a spaced -H Authorization header", line: base + " -H 'Authorization: Bearer " + secret + "'", want: 1},
		{name: "a glued -H Authorization header", line: base + " '-HAuthorization: Bearer " + secret + "'", want: 1},
		{name: "a --header= Authorization header", line: base + " '--header=Authorization: Bearer " + secret + "'", want: 1},
		{name: "a spaced --oauth2-bearer", line: base + " --oauth2-bearer " + secret, want: 1},
		{name: "an = --oauth2-bearer", line: base + " --oauth2-bearer=" + secret, want: 1},
		{name: "a spaced -u", line: base + " -u admin:" + secret, want: 1},
		{name: "a glued -u", line: base + " -uadmin:" + secret, want: 1},
		{name: "a spaced --user", line: base + " --user admin:" + secret, want: 1},
		{name: "an = --user", line: base + " --user=admin:" + secret, want: 1},
		{name: "a spaced -b", line: base + " -b session=" + secret, want: 1},
		{name: "a glued -b", line: base + " -bsession=" + secret, want: 1},
		{name: "a spaced --cookie", line: base + " --cookie session=" + secret, want: 1},
		{name: "an = --cookie", line: base + " --cookie=session=" + secret, want: 1},
		{name: "a token query parameter", line: base + "?token=" + secret, want: 1},
		{name: "a code query parameter in upper case", line: base + "?CODE=" + secret, want: 1},
		{name: "a key query parameter inside a longer name", line: base + "?limit=5&apiKey=" + secret, want: 1},
		{name: "an auth query parameter", line: base + "?authorization=" + secret, want: 1},
		{name: "an ordinary query parameter", line: base + "?limit=5", want: 0},
		{name: "an ordinary header", line: base + " -H 'Content-Type: application/json'", want: 0},
		{name: "a header read from stdin", line: "printf 'Authorization: Bearer %s\\n' \"$TOKEN\" | " + base + " -H @-", want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var problems []string
			for _, call := range walkthroughCallsIn(tt.line) {
				problems = append(problems, walkthroughCallCredentialProblems(call)...)
			}
			if len(problems) != tt.want {
				t.Errorf("walkthroughCallCredentialProblems over %q = %q, want %d problems", tt.line, problems, tt.want)
			}
			for _, problem := range problems {
				if strings.Contains(problem, secret) {
					t.Errorf("problem %q holds the credential, want it named by method and path only", problem)
				}
				if !strings.HasPrefix(problem, "POST /api/v1/pairing/claim ") {
					t.Errorf("problem %q, want it to start with the call's method and path", problem)
				}
			}
		})
	}
}

// TestWalkthroughReadsAuthorizationFromStdin pins the check behind scenario 7
// against hand-written lines (#997): only a `-H @-` fed by a printf whose
// format starts with `Authorization:` counts, so a piped non-Authorization
// header, a header file and a bare `@-` with nothing in front do not.
func TestWalkthroughReadsAuthorizationFromStdin(t *testing.T) {
	t.Parallel()

	const curl = "curl -X POST -H @- " + walkthroughOrigin + "/api/v1/scans"
	tests := []struct {
		// name is the subtest name.
		name string
		// line is the shell command line holding one curl call.
		line string
		// want is what walkthroughReadsAuthorizationFromStdin must return.
		want bool
	}{
		{name: "README shape", line: `printf 'Authorization: Bearer %s\n' "$TOKEN" | ` + curl, want: true},
		{name: "lower-case header name", line: `printf 'authorization: Bearer %s\n' "$TOKEN" | ` + curl, want: true},
		{name: "a piped Content-Type header", line: `printf 'Content-Type: application/json\n' | ` + curl, want: false},
		{name: "a header file", line: "curl -X POST -H @/dev/null " + walkthroughOrigin + "/api/v1/scans", want: false},
		{name: "a bare -H @- with nothing piped in", line: curl, want: false},
		{name: "a non-printf command piped in", line: `echo 'Authorization: Bearer x' | ` + curl, want: false},
		{name: "a printf piped in without -H @-", line: `printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -d @- ` +
			walkthroughOrigin + "/api/v1/scans", want: false},
		{name: "a printf before an earlier command, not the pipe", line: `printf 'Authorization: Bearer %s\n' "$TOKEN" ; ` + curl,
			want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			calls := walkthroughCallsIn(tt.line)
			if len(calls) != 1 {
				t.Fatalf("walkthroughCallsIn(%q) = %d calls, want 1", tt.line, len(calls))
			}
			if got := walkthroughReadsAuthorizationFromStdin(calls[0]); got != tt.want {
				t.Errorf("walkthroughReadsAuthorizationFromStdin over %q = %v, want %v", tt.line, got, tt.want)
			}
		})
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
		{
			name: "a Bearer as the last field of the line fails with length 0 (#998)",
			line: `curl -H @- http://localhost:8080/api/v1/movies -H Authorization: Bearer`,
			want: []int{0},
		},
		{
			name: "the second %s takes the second argument, a literal, and fails (#998)",
			line: `printf 'X-User: %s\nAuthorization: Bearer %s\n' "$USER" abc | curl -H @- http://localhost:8080/api/v1/movies`,
			want: []int{len("abc")},
		},
		{
			name: "the second %s takes the second argument, a variable, and passes (#998)",
			line: `printf 'X-User: %s\nAuthorization: Bearer %s\n' abc "$TOKEN" | curl -H @- http://localhost:8080/api/v1/movies`,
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
