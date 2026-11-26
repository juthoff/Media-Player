// Tests for the repository-level wiring of the container browser playback
// check (issue #902): `make test-playback` runs tools/playback-check.sh, which
// starts the dev image under Docker Compose, scans a generated clip, pairs, and
// has headless Google Chrome, driven by the web workspace's Playwright, play
// `#/play/movie/<id>`. CI runs it in its own job (ci_workflow_test.go,
// scenario 16).
//
// Placement note, same as makefile_cgo_test.go's: this sits at the server
// module's root rather than in an internal package because its subject is a
// set of repository-level build files, not server behaviour, and the server
// module is the only Go module `make test` runs. It reaches outside the module
// through repo_files_test.go's readRepoFile, makefileRecipe, makeTestPrereqs
// and readPackageJSON and image_test.go's makeDryRun, and skips loudly if the
// module was extracted without the surrounding repository.
//
// The script is read as text, never run: running it needs Docker and Chrome,
// which is the CI job's business, not `make test`'s.
//
// Scenarios:
//  1. The Makefile target, in three parts:
//     1a. Recipe — checks: `make -n test-playback` succeeds and prints a line
//     containing `tools/playback-check.sh`
//     1b. Prerequisites — checks: the `test-playback:` rule line lists
//     `image-context`, so the binaries the dev image copies are built first
//     1c. Off the gate — checks: the `test:` rule's prerequisites do not list
//     `test-playback`, so `make test` needs neither Docker nor Chrome
//  2. tools/playback-check.sh, read as logical lines (backslash continuations
//     joined, `#` comment lines dropped) — checks: the file exists; some line
//     is exactly `set -euo pipefail`; at least one line contains
//     `docker compose`, and every such line contains both
//     `-p mediaplayer-playback` and `-f deploy/docker-compose.yml`; some line
//     contains `trap`, `EXIT` and `down -v`; some line contains `openssl rand`;
//     every assignment to MEDIAPLAYER_ADMIN_TOKEN takes a value starting with
//     `$` (after an optional double quote), never a literal; some line
//     contains `::add-mask::` and `MEDIAPLAYER_ADMIN_TOKEN`, after the first
//     token assignment and before the first `docker compose` line; at least
//     one line contains `docker run`, and every such line contains
//     `--network none`; some line contains `chmod 0644` and
//     `Playback Check (2026).mp4`, after the first `docker run` line and
//     before the first line containing `docker compose` and `up -d`; some line
//     contains `npm -w web run test:playback`
//  3. The web workspace, in three parts:
//     3a. web/package.json — checks: devDependencies.playwright is present and
//     an exact x.y.z version (no ^, ~ or range); scripts["test:playback"],
//     trimmed, is exactly `vitest run --config vitest.e2e.config.ts`
//     3b. web/vitest.e2e.config.ts — checks: the file exists and its text
//     contains `e2e/**/*.e2e.ts`
//     3c. web/vite.config.ts — checks: its text does not contain `e2e`, so
//     the default `vitest run` collects no browser test
//
// Out of scope: whether the script actually plays a clip (that is the CI
// job's run, not a unit test), and the e2e spec's own assertions (they live in
// web/e2e/ and run under Playwright).
package server_test

import (
	"slices"
	"strings"
	"testing"
)

// playbackScriptPath is the playback check script, relative to the repository
// root makefileRoot finds.
const playbackScriptPath = "tools/playback-check.sh"

// playbackScriptHint is the failure hint for a missing playback script.
const playbackScriptHint = "issue #902 needs the container browser playback check there"

// playbackE2EConfigPath is the Vitest config the browser test runs under,
// relative to the repository root.
const playbackE2EConfigPath = "web/vitest.e2e.config.ts"

// makefilePrereqs returns the whitespace-separated prerequisites on
// makefile's first line starting with `target:`. ok is false when no line
// starts with it. Like testPrereqs, it does not follow backslash
// continuations.
func makefilePrereqs(makefile, target string) (prereqs []string, ok bool) {
	for _, line := range strings.Split(makefile, "\n") {
		if rest, found := strings.CutPrefix(line, target+":"); found {
			return strings.Fields(rest), true
		}
	}
	return nil, false
}

// shellLogicalLines splits script into logical lines: a line ending in a
// backslash is joined to the next, each result is trimmed, and blank lines
// and lines starting with `#` are dropped.
func shellLogicalLines(script string) []string {
	var lines []string
	var pending strings.Builder
	for _, raw := range strings.Split(script, "\n") {
		line := strings.TrimSpace(raw)
		if joined, found := strings.CutSuffix(line, "\\"); found {
			pending.WriteString(joined)
			pending.WriteString(" ")
			continue
		}
		pending.WriteString(line)
		logical := strings.TrimSpace(pending.String())
		pending.Reset()
		if logical == "" || strings.HasPrefix(logical, "#") {
			continue
		}
		lines = append(lines, logical)
	}
	if rest := strings.TrimSpace(pending.String()); rest != "" && !strings.HasPrefix(rest, "#") {
		lines = append(lines, rest)
	}
	return lines
}

// containsAllOf reports whether s contains every one of parts.
func containsAllOf(s string, parts ...string) bool {
	for _, part := range parts {
		if !strings.Contains(s, part) {
			return false
		}
	}
	return true
}

// TestPlaybackCheckMakeTarget pins scenario 1: `make test-playback` runs the
// script after image-context, and `make test` does not reach it.
func TestPlaybackCheckMakeTarget(t *testing.T) {
	t.Parallel()

	makefile := readRepoFile(t, "Makefile", "")

	t.Run("the dry run invokes tools/playback-check.sh", func(t *testing.T) {
		t.Parallel()

		// Attributes checked: make -n test-playback exits zero and some printed
		// line contains tools/playback-check.sh
		out := makeDryRun(t, "test-playback")
		if !slices.ContainsFunc(strings.Split(out, "\n"), func(line string) bool {
			return strings.Contains(line, playbackScriptPath)
		}) {
			t.Errorf("make -n test-playback printed no line containing %s:\n%s", playbackScriptPath, out)
		}
	})

	t.Run("test-playback depends on image-context", func(t *testing.T) {
		t.Parallel()

		// Attributes checked: the test-playback rule line exists and lists
		// image-context
		prereqs, ok := makefilePrereqs(makefile, "test-playback")
		if !ok {
			t.Fatal("Makefile has no line starting with `test-playback:`")
		}
		if !slices.Contains(prereqs, "image-context") {
			t.Errorf("Makefile `test-playback:` prerequisites = %q, want them to include image-context — "+
				"the dev image copies the cross-built binaries that target assembles", prereqs)
		}
	})

	t.Run("make test does not depend on test-playback", func(t *testing.T) {
		t.Parallel()

		// Attributes checked: the test rule's prerequisites exclude test-playback
		if prereqs := makeTestPrereqs(t); slices.Contains(prereqs, "test-playback") {
			t.Errorf("Makefile `test:` prerequisites = %q include test-playback; `make test` must "+
				"run without Docker or Chrome, the playback check has its own CI job", prereqs)
		}
	})
}

// TestPlaybackCheckScript pins scenario 2: the script fails fast, keeps its
// Compose project apart from any other, always tears it down, never ships a
// fixed admin token and masks it in GitHub Actions, generates the clip without
// a network and leaves it readable to the server, and hands the browser run to
// the web workspace.
func TestPlaybackCheckScript(t *testing.T) {
	t.Parallel()

	lines := shellLogicalLines(readRepoFile(t, playbackScriptPath, playbackScriptHint))

	tests := []struct {
		// name is the subtest name.
		name string
		// check reports, through t, what is wrong with the script's logical
		// lines.
		check func(t *testing.T, lines []string)
	}{
		{
			name: "strict mode is set",
			check: func(t *testing.T, lines []string) {
				// Attributes checked: some line is exactly `set -euo pipefail`
				if !slices.Contains(lines, "set -euo pipefail") {
					t.Errorf("%s has no `set -euo pipefail` line; a failed step must stop the check", playbackScriptPath)
				}
			},
		},
		{
			name: "every docker compose call names the playback project and the dev compose file",
			check: func(t *testing.T, lines []string) {
				// Attributes checked: count of lines containing `docker compose`,
				// and each such line's -p and -f operands
				calls := 0
				for _, line := range lines {
					if !strings.Contains(line, "docker compose") {
						continue
					}
					calls++
					if !containsAllOf(line, "-p mediaplayer-playback", "-f deploy/docker-compose.yml") {
						t.Errorf("%s: %q lacks `-p mediaplayer-playback` or `-f deploy/docker-compose.yml`; "+
							"without both it can touch a developer's own compose project", playbackScriptPath, line)
					}
				}
				if calls == 0 {
					t.Errorf("%s never runs `docker compose`; the check starts the dev image through it", playbackScriptPath)
				}
			},
		},
		{
			name: "an EXIT trap takes the project down with its volumes",
			check: func(t *testing.T, lines []string) {
				// Attributes checked: some line contains trap, EXIT and `down -v`
				if !slices.ContainsFunc(lines, func(line string) bool {
					return containsAllOf(line, "trap", "EXIT", "down -v")
				}) {
					t.Errorf("%s has no `trap … EXIT` line running a compose `down -v`; a failed run "+
						"would leave the container and its volumes behind", playbackScriptPath)
				}
			},
		},
		{
			name: "the admin token is generated, never a literal",
			check: func(t *testing.T, lines []string) {
				// Attributes checked: some line contains `openssl rand`, and every
				// MEDIAPLAYER_ADMIN_TOKEN= assignment's value starts with $
				if !slices.ContainsFunc(lines, func(line string) bool {
					return strings.Contains(line, "openssl rand")
				}) {
					t.Errorf("%s never runs `openssl rand`; the admin token must be generated per run", playbackScriptPath)
				}
				for _, line := range lines {
					_, value, found := strings.Cut(line, "MEDIAPLAYER_ADMIN_TOKEN=")
					if found && !strings.HasPrefix(strings.TrimPrefix(value, `"`), "$") {
						t.Errorf("%s: %q assigns MEDIAPLAYER_ADMIN_TOKEN a literal; it must come from "+
							"`openssl rand`", playbackScriptPath, line)
					}
				}
			},
		},
		{
			name: "under GitHub Actions the admin token is masked before compose starts",
			check: func(t *testing.T, lines []string) {
				// Attributes checked: index of the first MEDIAPLAYER_ADMIN_TOKEN=
				// line, of the first line with ::add-mask:: and
				// MEDIAPLAYER_ADMIN_TOKEN, and of the first `docker compose` line
				assigned := slices.IndexFunc(lines, func(line string) bool {
					return strings.Contains(line, "MEDIAPLAYER_ADMIN_TOKEN=")
				})
				masked := slices.IndexFunc(lines, func(line string) bool {
					return containsAllOf(line, "::add-mask::", "MEDIAPLAYER_ADMIN_TOKEN")
				})
				compose := slices.IndexFunc(lines, func(line string) bool {
					return strings.Contains(line, "docker compose")
				})
				switch {
				case masked < 0:
					t.Errorf("%s never echoes `::add-mask::` with MEDIAPLAYER_ADMIN_TOKEN; a printed token "+
						"would reach the job log in clear", playbackScriptPath)
				case assigned < 0 || masked < assigned:
					t.Errorf("%s masks the admin token (logical line %d) before assigning it (logical line %d); "+
						"the mask would cover an empty string", playbackScriptPath, masked, assigned)
				case compose < 0 || masked > compose:
					t.Errorf("%s masks the admin token (logical line %d) after the first `docker compose` "+
						"(logical line %d); compose output before the mask is unredacted", playbackScriptPath, masked, compose)
				}
			},
		},
		{
			name: "every docker run has no network",
			check: func(t *testing.T, lines []string) {
				// Attributes checked: count of lines containing `docker run`, and
				// each such line's `--network none`
				runs := 0
				for _, line := range lines {
					if !strings.Contains(line, "docker run") {
						continue
					}
					runs++
					if !strings.Contains(line, "--network none") {
						t.Errorf("%s: %q lacks `--network none`; the clip is generated in-process and "+
							"needs no network", playbackScriptPath, line)
					}
				}
				if runs == 0 {
					t.Errorf("%s never runs `docker run`; the clip is generated by the image's ffmpeg", playbackScriptPath)
				}
			},
		},
		{
			name: "the clip is made world-readable between generating it and starting the server",
			check: func(t *testing.T, lines []string) {
				// Attributes checked: index of the first `docker run` line, of the
				// first line with `chmod 0644` and the clip's file name, and of the
				// first line with `docker compose` and `up -d`
				const clip = "Playback Check (2026).mp4"
				generated := slices.IndexFunc(lines, func(line string) bool {
					return strings.Contains(line, "docker run")
				})
				chmodded := slices.IndexFunc(lines, func(line string) bool {
					return containsAllOf(line, "chmod 0644", clip)
				})
				started := slices.IndexFunc(lines, func(line string) bool {
					return containsAllOf(line, "docker compose", "up -d")
				})
				switch {
				case chmodded < 0:
					t.Errorf("%s never runs `chmod 0644` on %q; under a strict umask uid 2001 cannot "+
						"read the clip", playbackScriptPath, clip)
				case generated < 0 || chmodded < generated:
					t.Errorf("%s runs chmod (logical line %d) before `docker run` generates the clip "+
						"(logical line %d)", playbackScriptPath, chmodded, generated)
				case started < 0 || chmodded > started:
					t.Errorf("%s runs chmod (logical line %d) after `docker compose … up -d` (logical line %d); "+
						"the startup scan could already have skipped the clip", playbackScriptPath, chmodded, started)
				}
			},
		},
		{
			name: "the browser run goes through the web workspace",
			check: func(t *testing.T, lines []string) {
				// Attributes checked: some line contains `npm -w web run test:playback`
				if !slices.ContainsFunc(lines, func(line string) bool {
					return strings.Contains(line, "npm -w web run test:playback")
				}) {
					t.Errorf("%s never runs `npm -w web run test:playback`", playbackScriptPath)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tt.check(t, lines)
		})
	}
}

// TestPlaybackCheckWebWorkspace pins scenario 3: Playwright is pinned, the
// browser test has its own script and config, and the default Vitest run
// stays browser-free.
func TestPlaybackCheckWebWorkspace(t *testing.T) {
	t.Parallel()

	t.Run("package.json pins playwright to an exact version", func(t *testing.T) {
		t.Parallel()

		// Attributes checked: devDependencies.playwright present and exact
		version := readPackageJSON(t, "web/package.json").DevDependencies["playwright"]
		if version == "" {
			t.Fatal("web/package.json devDependencies has no playwright")
		}
		if !exactVersion.MatchString(version) {
			t.Errorf("web/package.json devDependencies playwright = %q, want an exact version", version)
		}
	})

	t.Run("package.json runs the e2e config as test:playback", func(t *testing.T) {
		t.Parallel()

		// Attributes checked: scripts["test:playback"], trimmed
		const want = "vitest run --config vitest.e2e.config.ts"
		if got := strings.TrimSpace(readPackageJSON(t, "web/package.json").Scripts["test:playback"]); got != want {
			t.Errorf("web/package.json scripts[test:playback] = %q, want %q", got, want)
		}
	})

	t.Run("the e2e config includes only e2e specs", func(t *testing.T) {
		t.Parallel()

		// Attributes checked: the e2e config's text contains its include glob
		const include = "e2e/**/*.e2e.ts"
		if text := readRepoFile(t, playbackE2EConfigPath, "issue #902 needs the browser test's Vitest config there"); !strings.Contains(text, include) {
			t.Errorf("%s does not contain the include %q", playbackE2EConfigPath, include)
		}
	})

	t.Run("the default vite config does not reach e2e specs", func(t *testing.T) {
		t.Parallel()

		// Attributes checked: web/vite.config.ts's text contains no `e2e`
		if text := readRepoFile(t, "web/vite.config.ts", ""); strings.Contains(text, "e2e") {
			t.Errorf("web/vite.config.ts mentions e2e; the default `vitest run` must stay browser-free")
		}
	})
}
