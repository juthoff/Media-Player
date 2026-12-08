// Tests for the GitHub Actions workflow at .github/workflows/publish-addon.yml
// (issue #776): on a version tag it builds the Home Assistant add-on image and
// pushes it to ghcr.io, under the name deploy/addon/config.yaml's `image` key
// gives the Supervisor, so an install pulls a prebuilt image instead of
// building one on the Pi.
//
// Placement note, same as ci_workflow_test.go's: this sits at the server
// module's root because its subject is a repository-level build file, and it
// reuses workflow_files_test.go's workflow types and helpers (loadWorkflow,
// workflowTriggers, workflowRunStep, eachWorkflowEnv, checkQemuStep,
// jobPermissionsOK, and the shared rules
// checkWorkflowGrantsReadOnlyContents, checkWorkflowPinsActionsToCommitSHAs,
// checkWorkflowRunsOnGitHubHostedUbuntu and checkWorkflowMatchesTheLocalBuild,
// #1017). A missing workflow file is a failure, not a skip.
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
//  10. No Actions cache — checks: in the build job (the job of the step whose
//     trimmed `run` is `make addon-image`), every step whose `uses` starts
//     with `actions/setup-go@` has `with.cache` set to false (the bool or the
//     string "false"), and no step whose `uses` starts with
//     `actions/setup-node@` has a `with.cache` key, so no cache another
//     workflow wrote flows into the public image the publish job pushes
//  11. Build outside the publish job (issue #1051) — checks: the build job's
//     id differs from the publish job's (the job of the publish step); in the
//     publish job, every step's `uses` is empty or starts with
//     `actions/checkout@` or `actions/download-artifact@`, and every step's
//     trimmed `run` is empty or exactly one of verifyRun (`sha256sum -c
//     --strict -` of the archive), loadRun (`docker load -i`), loginRun
//     (`docker login ghcr.io --password-stdin`) and the publish step's, so no
//     other command can ride along in one; and no value of the build job's `env`
//     or any of its steps' `env` contains `secrets.`, so no code from the
//     checkout or its dependencies runs where the packages:write token is
//  12. Image hand-off by digest (issue #1051) — checks: in the build job,
//     after the build step, a step with a non-empty `id` whose `run` contains
//     `docker save` and `mediaplayer-addon:dev`, then a step whose `uses`
//     starts with `actions/upload-artifact@`; the build job's
//     `outputs.digest` contains `steps.<that id>.outputs.digest`; the publish
//     job's `needs` names the build job (as a string or a list element); in
//     the publish job, in strictly increasing step order, an
//     `actions/download-artifact@` step, a step whose `run` contains
//     `sha256sum -c`, one whose `run` contains `docker load`, the login, and
//     the publish step; the sha256sum step's `env` has a value containing
//     `needs.<build job>.outputs.digest` and its `run` contains `--strict`;
//     the download step's `with.path` is a string under `${{ runner.temp }}`
//     with no `..` segment, `$` or `\` (underRunnerTemp, scenario 14), outside
//     the workspace, and the sha256sum and docker load steps'
//     `working-directory` equals it, so no file the
//     artifact carries lands beside the checkout where the publish step runs
//     make; and the upload and download steps' `with.name` are equal and
//     non-empty, so the publish job pushes only the image whose digest the
//     build job recorded
//  13. One local image name, skipped without make (issue #1054) — checks, with
//     ADDON_LOCAL_IMAGE=<publishLocalOverride> passed on the command line and
//     DOCKER=docker: for `make -n addon-image`, a line whose first fields are
//     `docker build` has a `-t` field followed by the override; for `make -n
//     addon-tag-push TAG=v<version>`, a line whose fields are exactly `docker
//     tag <override> <image>:<version>`, `{arch}` replaced by aarch64; for
//     `make -n addon-publish TAG=v<version>`, both lines, the build line before
//     the tag line, so the override reaches the sub-makes; and no target's
//     output contains `mediaplayer-addon:dev`, so the build and the retag read
//     the name from the one variable
//  14. Runner-temp containment, scenario 12's path check (issue #1059) —
//     checks: underRunnerTemp's result is true for `${{ runner.temp }}` alone,
//     a subdirectory of it, and a segment merely containing `..` (`a..b`); and
//     false for a `/..` segment that climbs out (`/../x`, `/a/../../x`, a
//     trailing `/..`), a nested expression after the prefix that could
//     evaluate to `..` (`/${{ '..' }}/x`, `/${{ env.SUB }}`), a backslash
//     (`/..\x`), a relative path, the empty string, and a prefix not ending at
//     `/` or the end of the string (`${{ runner.temp }}x/y`)
//  15. Copies of the local image name (issue #1064) — checks: makefileVarDefault
//     returns the value and true for a line whose whitespace-separated fields
//     are exactly NAME, `:=` and one value, spaces or tabs around them alike;
//     and false for no such line, a longer name with NAME as its prefix, a `#`
//     comment line, and an empty value, the first definition winning over a
//     later one. With the ADDON_LOCAL_IMAGE default it reads from the
//     Makefile: publishLocalImage equals it; some step of the build job (the
//     job of the step whose trimmed `run` is `make addon-image`) has a `run`
//     containing `docker save <default> `; and each of deploy/addon/README.md,
//     server/internal/media/memoryceilingmeasure_test.go and
//     server/internal/media/serverfloormeasure_test.go contains `-v <dir>:<dir>
//     <default> -test.run`, so no copy of the name drifts from the Makefile
//  16. Tag on main (issue #955) — checks: in the build job (the job of the
//     step whose trimmed `run` is `make addon-image`), the first step whose
//     `uses` starts with `actions/checkout@` has `with.fetch-depth` 0 (the int
//     or the string "0"), so origin/main is fetched; the step right after it
//     has a trimmed `run` exactly ancestorRun (`git merge-base --is-ancestor
//     HEAD refs/remotes/origin/main`, failing with an `::error::` naming $TAG otherwise),
//     its `env.TAG` is exactly `${{ github.ref_name }}`, and its index is lower
//     than the build step's, so a tag not on main builds nothing
//  17. Inspect before tag, skipped without make (issue #955) — checks, for each
//     of the targets addon-tag-push and addon-publish: in `make -n <target>
//     TAG=v<version> DOCKER=docker`, some line's fields contain the consecutive
//     fields `docker manifest inspect <image>:<version>`, at a lower line index
//     than the line whose fields are exactly `docker tag mediaplayer-addon:dev
//     <image>:<version>`, so the registry is asked before anything is tagged
//  18. Refusal of a published version, skipped without make (issue #955) —
//     checks, with BIN_DIR=<temp dir>: `make addon-tag-push TAG=v<version>
//     DOCKER=true` (inspect succeeds, so the version exists) exits non-zero, its
//     output contains <image>:<version> and `already published`, and no line's
//     first fields are `true tag` or `true push`; `make addon-tag-push
//     TAG=v<version> DOCKER=false` (inspect fails, so the version is new) prints
//     a line whose first fields are `false tag`, so it falls through to the
//     retag, and exits non-zero because that retag fails
package server_test

import (
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// publishWorkflowPath is the workflow file under test, relative to the
// repository root makefileRoot finds.
const publishWorkflowPath = ".github/workflows/publish-addon.yml"

// publishRun is the trimmed `run` of the step that publishes the image: the
// Makefile's push-only target, handed the tag through the step's env, which
// retags and pushes the image an earlier step built.
const publishRun = `make addon-tag-push TAG="$TAG"`

// buildRun is the trimmed `run` of the step that builds the add-on image, in
// a job of its own with a read-only token, so the build runs where no
// registry credential exists (issues #954 and #1051).
const buildRun = "make addon-image"

// ancestorRun is the trimmed `run` of the build job's step, right after its
// checkout, that refuses a tag whose commit is not on main (issue #955): the
// tag's name arrives through env.TAG, never expanded into the script, and main
// is named by its full ref, so a tag called origin/main cannot stand in for it.
const ancestorRun = `if ! git merge-base --is-ancestor HEAD refs/remotes/origin/main; then
  echo "::error::Tag $TAG is not on main; only a commit on main publishes."
  exit 1
fi`

// verifyRun is the trimmed `run` of the publish job's step that checks the
// downloaded image archive against the digest the build job recorded. It is
// the whole command, so scenario 11's allow-list cannot be passed by a step
// that runs something else beside it.
const verifyRun = `printf '%s  addon-image.tar\n' "$DIGEST" | sha256sum -c --strict -`

// loadRun is the trimmed `run` of the publish job's step that loads the
// verified archive into the runner's docker daemon, whole for the same reason.
const loadRun = "docker load -i addon-image.tar"

// loginRun is the trimmed `run` of the publish job's ghcr.io login, the token
// on stdin; scenario 11's allow-list matches it whole, as isLoginStep does not.
const loginRun = `printf %s "$TOKEN" | docker login ghcr.io -u "$ACTOR" --password-stdin`

// checkoutUses is the `uses` prefix of an actions/checkout step, one of the
// two actions scenario 11 lets the publish job use.
const checkoutUses = "actions/checkout@"

// uploadArtifactUses is the `uses` prefix of the build job's step that
// uploads the saved image archive (scenario 12).
const uploadArtifactUses = "actions/upload-artifact@"

// downloadArtifactUses is the `uses` prefix of the publish job's step that
// downloads that archive, the other action scenario 11 allows.
const downloadArtifactUses = "actions/download-artifact@"

// runnerTemp is the expression for the runner's temp dir, outside the
// workspace, which scenario 12 requires the artifact's download path to sit
// under.
const runnerTemp = "${{ runner.temp }}"

// publishLocalImage is the tag `make addon-image` gives the image it builds,
// which addon-tag-push retags under the ghcr.io name. It mirrors the
// Makefile's ADDON_LOCAL_IMAGE default and the name the publish workflow's
// `docker save` step archives; scenario 15 pins it, and those copies, to the
// Makefile default.
const publishLocalImage = "mediaplayer-addon:dev"

// publishLocalOverride is the ADDON_LOCAL_IMAGE value scenario 13 passes on
// the make command line, distinct from publishLocalImage so a recipe that
// still hard-codes the default is caught.
const publishLocalOverride = "example-local:override"

// publishTargets are the Makefile targets that push a release: addon-tag-push
// on its own, and addon-publish, which builds first and then runs it.
var publishTargets = []string{"addon-tag-push", "addon-publish"}

// isLoginStep reports whether step logs in to ghcr.io, reading the password
// from stdin rather than the command line.
func isLoginStep(step workflowStep) bool {
	return strings.Contains(step.Run, "docker login ghcr.io") && strings.Contains(step.Run, "--password-stdin")
}

// stepIndexFrom returns the index of the first step of steps at or after
// from that matches, or -1 when none does.
func stepIndexFrom(steps []workflowStep, from int, matches func(step workflowStep) bool) int {
	if i := slices.IndexFunc(steps[from:], matches); i >= 0 {
		return from + i
	}
	return -1
}

// underRunnerTemp reports whether path is runnerTemp itself or a path below
// it: the prefix must end at a `/` or at the end of path, and no
// `/`-separated segment after it may be `..`, which would climb back out
// into the workspace. The check reads the YAML text before Actions evaluates
// it, so the rest may hold no `$` either, since a nested expression could
// evaluate to `..`; and no `\`, a separator on a Windows runner.
func underRunnerTemp(path string) bool {
	rest, ok := strings.CutPrefix(path, runnerTemp)
	if !ok || (rest != "" && !strings.HasPrefix(rest, "/")) || strings.ContainsAny(rest, `$\`) {
		return false
	}
	return !slices.Contains(strings.Split(rest, "/"), "..")
}

// lineFieldsPrefix reports whether the whitespace-separated fields of line
// begin with prefix.
func lineFieldsPrefix(line string, prefix ...string) bool {
	fields := strings.Fields(line)
	return len(fields) >= len(prefix) && slices.Equal(fields[:len(prefix)], prefix)
}

// lineFieldsContain reports whether the whitespace-separated fields of line
// hold want as a run of consecutive fields, anywhere in the line, so a command
// inside an `if` or after `!` still matches.
func lineFieldsContain(line string, want ...string) bool {
	fields := strings.Fields(line)
	for i := 0; i+len(want) <= len(fields); i++ {
		if slices.Equal(fields[i:i+len(want)], want) {
			return true
		}
	}
	return false
}

// cpIntoDir returns the sources of a `cp` command line, already split into
// fields, whose last field (the destination) ends with dir. ok is false for
// any other line: not a cp, no source, or another destination. Taking the
// fields rather than the line lets a caller that also inspects the fields
// split each line once. The returned slice aliases fields; callers only read it.
func cpIntoDir(fields []string, dir string) (sources []string, ok bool) {
	if len(fields) < 3 || fields[0] != "cp" || !strings.HasSuffix(fields[len(fields)-1], dir) {
		return nil, false
	}
	return fields[1 : len(fields)-1], true
}

// makefileVarDefault returns the value of the first line of makefile whose
// whitespace-separated fields are exactly name, `:=` and one value. ok is
// false when no line has that shape, so a comment, a longer name sharing the
// prefix and an empty definition are not taken for it.
func makefileVarDefault(makefile, name string) (value string, ok bool) {
	for line := range strings.Lines(makefile) {
		if fields := strings.Fields(line); len(fields) == 3 && fields[0] == name && fields[1] == ":=" {
			return fields[2], true
		}
	}
	return "", false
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

// publishReleaseRef returns the manifest version and the ghcr.io reference
// addon-tag-push pushes it under, `{arch}` resolved to aarch64, failing the
// test if the manifest names no image.
func publishReleaseRef(t *testing.T) (version, ref string) {
	t.Helper()

	version, image := publishManifestRelease(t)
	if image == "" {
		t.Fatalf("%s/config.yaml has no image; issue #776 names the ghcr.io package there", addonDir)
	}
	return version, strings.ReplaceAll(image, "{arch}", "aarch64") + ":" + version
}

// TestUnderRunnerTemp pins scenario 14 (issue #1059): underRunnerTemp accepts
// only `${{ runner.temp }}` itself or a path below it, so scenario 12's
// download-path check cannot be passed by a `..` segment that climbs back out
// into the workspace, or by a prefix that merely starts the same way.
func TestUnderRunnerTemp(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// path is the download-artifact `with.path` value under test.
		path string
		// want is whether path stays inside the runner's temp dir.
		want bool
	}{
		{name: "the temp dir itself", path: "${{ runner.temp }}", want: true},
		{name: "a subdirectory of the temp dir", path: "${{ runner.temp }}/addon-image", want: true},
		{name: "a parent segment climbs out", path: "${{ runner.temp }}/../x", want: false},
		{name: "a deeper climb out", path: "${{ runner.temp }}/a/../../x", want: false},
		{name: "a trailing parent segment", path: "${{ runner.temp }}/..", want: false},
		{name: "dots inside a segment are not a parent segment", path: "${{ runner.temp }}/a..b", want: true},
		{name: "a relative path", path: "addon-image", want: false},
		{name: "the empty string", path: "", want: false},
		{name: "a prefix not ending at a slash", path: "${{ runner.temp }}x/y", want: false},
		{name: "a trailing slash", path: "${{ runner.temp }}/", want: true},
		{name: "a nested literal expression", path: "${{ runner.temp }}/${{ '..' }}/x", want: false},
		{name: "a nested expression spanning segments", path: "${{ runner.temp }}/${{ '../x' }}", want: false},
		{name: "a nested format call", path: "${{ runner.temp }}/${{ format('{0}{0}', '.') }}/x", want: false},
		{name: "a nested env reference", path: "${{ runner.temp }}/${{ env.SUB }}", want: false},
		{name: "a backslash separator", path: `${{ runner.temp }}/..\x`, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Attributes checked: underRunnerTemp's boolean result for tt.path
			if got := underRunnerTemp(tt.path); got != tt.want {
				t.Errorf("underRunnerTemp(%q) = %t, want %t", tt.path, got, tt.want)
			}
		})
	}
}

// TestMakefileVarDefault pins scenario 15's reader (issue #1064):
// makefileVarDefault finds a variable's `:=` default only on a line whose
// fields are exactly the name, `:=` and one value, so a longer name, a
// comment or an empty value cannot stand in for the definition.
func TestMakefileVarDefault(t *testing.T) {
	t.Parallel()

	// name is the variable every row looks up.
	const name = "ADDON_LOCAL_IMAGE"

	tests := []struct {
		// title is the subtest name.
		title string
		// makefile is the Makefile text searched.
		makefile string
		// want is the value makefileVarDefault must return.
		want string
		// wantOK is whether a definition must be found.
		wantOK bool
	}{
		{
			title:    "a plain definition",
			makefile: "ADDON_LOCAL_IMAGE := mediaplayer-addon:dev\n",
			want:     "mediaplayer-addon:dev",
			wantOK:   true,
		},
		{
			title:    "spaces and tabs around the operator and value",
			makefile: "ADDON_LOCAL_IMAGE  \t:=\t  mediaplayer-addon:dev \t\n",
			want:     "mediaplayer-addon:dev",
			wantOK:   true,
		},
		{
			title:    "a definition among other lines",
			makefile: "OTHER := x\nADDON_LOCAL_IMAGE := mediaplayer-addon:dev\nMORE := y\n",
			want:     "mediaplayer-addon:dev",
			wantOK:   true,
		},
		{
			title:    "no such line",
			makefile: "OTHER := x\n",
			wantOK:   false,
		},
		{
			title:    "a longer name with the name as its prefix",
			makefile: "ADDON_LOCAL_IMAGE_X := y\n",
			wantOK:   false,
		},
		{
			title:    "a comment mentioning a definition",
			makefile: "# ADDON_LOCAL_IMAGE := z\n",
			wantOK:   false,
		},
		{
			title:    "an empty value",
			makefile: "ADDON_LOCAL_IMAGE :=\n",
			wantOK:   false,
		},
		{
			title:    "the first definition wins",
			makefile: "ADDON_LOCAL_IMAGE := first:dev\nADDON_LOCAL_IMAGE := second:dev\n",
			want:     "first:dev",
			wantOK:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.title, func(t *testing.T) {
			t.Parallel()

			// Attributes checked: makefileVarDefault's value and ok results
			got, ok := makefileVarDefault(tt.makefile, name)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("makefileVarDefault(%q, %q) = (%q, %t), want (%q, %t)",
					tt.makefile, name, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// TestCpIntoDir pins the shared `cp` matcher (issue #1069): cpIntoDir accepts
// only a line whose first field is exactly `cp`, that names at least one
// source, and whose last field ends with dir, trailing slash included, so a
// copy into another directory, a different command or a bare destination
// cannot stand in for the copy a check looks for.
func TestCpIntoDir(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// fields is the command line under test, already split into fields.
		fields []string
		// dir is the destination suffix the line must end with.
		dir string
		// want is the sources cpIntoDir must return when wantOK is true.
		want []string
		// wantOK is whether the line must match.
		wantOK bool
	}{
		{name: "two sources into the add-on dir", fields: strings.Fields("cp a b bin/addon/"), dir: "/addon/", want: []string{"a", "b"}, wantOK: true},
		{name: "one source into the image dir", fields: strings.Fields("cp Dockerfile bin/image/"), dir: "/image/", want: []string{"Dockerfile"}, wantOK: true},
		{name: "a copy into another directory", fields: strings.Fields("cp a bin/image/"), dir: "/addon/", wantOK: false},
		{name: "no source", fields: strings.Fields("cp bin/addon/"), dir: "/addon/", wantOK: false},
		{name: "a different command", fields: strings.Fields("mkdir -p bin/addon/"), dir: "/addon/", wantOK: false},
		{name: "a command with cp as its prefix", fields: strings.Fields("cpx a bin/addon/"), dir: "/addon/", wantOK: false},
		{name: "an empty field list", fields: []string{}, dir: "/addon/", wantOK: false},
		{name: "cp not in command position", fields: strings.Fields("echo cp a bin/addon/"), dir: "/addon/", wantOK: false},
		{name: "a destination without the trailing slash", fields: strings.Fields("cp a bin/addon"), dir: "/addon/", wantOK: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Attributes checked: cpIntoDir's ok result, and its sources when ok is wanted
			got, ok := cpIntoDir(tt.fields, tt.dir)
			if ok != tt.wantOK {
				t.Fatalf("cpIntoDir(%q, %q) ok = %t, want %t", tt.fields, tt.dir, ok, tt.wantOK)
			}
			if tt.wantOK && !slices.Equal(got, tt.want) {
				t.Errorf("cpIntoDir(%q, %q) = %q, want %q", tt.fields, tt.dir, got, tt.want)
			}
		})
	}
}

// TestAddonLocalImageCopiesMatchTheMakefile pins scenario 15 (issue #1064):
// every literal copy of the local add-on image name — this file's
// publishLocalImage, the publish workflow's `docker save` step and the
// measurement `docker run` lines in the add-on README and the media package's
// measure tests — equals the Makefile's ADDON_LOCAL_IMAGE default, so a
// rename of the default cannot leave a copy behind.
func TestAddonLocalImageCopiesMatchTheMakefile(t *testing.T) {
	t.Parallel()

	def, ok := makefileVarDefault(readRepoFile(t, "Makefile", ""), "ADDON_LOCAL_IMAGE")
	if !ok {
		t.Fatal("Makefile has no `ADDON_LOCAL_IMAGE := <value>` line; issue #1054 names the local image there")
	}

	t.Run("publishLocalImage", func(t *testing.T) {
		// Attributes checked: the value of publishLocalImage
		if publishLocalImage != def {
			t.Errorf("publishLocalImage = %q, want %q, the Makefile's ADDON_LOCAL_IMAGE default",
				publishLocalImage, def)
		}
	})

	t.Run("the publish workflow saves the default", func(t *testing.T) {
		// Attributes checked: Run of every build-job step, for docker save <default>
		wf := loadPublishWorkflow(t)
		buildJob, _ := workflowRunStep(t, wf, publishWorkflowPath, buildRun)
		want := "docker save " + def + " "
		if !slices.ContainsFunc(wf.Jobs[buildJob].Steps, func(step workflowStep) bool {
			return strings.Contains(step.Run, want)
		}) {
			t.Errorf("%s: no step of job %s runs %q; want the Makefile's ADDON_LOCAL_IMAGE default %s saved",
				publishWorkflowPath, buildJob, want, def)
		}
	})

	// runLine is the `docker run` text each measurement instruction carries.
	runLine := "-v <dir>:<dir> " + def + " -test.run"
	for _, rel := range []string{
		"deploy/addon/README.md",
		"server/internal/media/memoryceilingmeasure_test.go",
		"server/internal/media/serverfloormeasure_test.go",
	} {
		t.Run(rel, func(t *testing.T) {
			t.Parallel()

			// Attributes checked: the file's text, for the docker run line
			if !strings.Contains(readRepoFile(t, rel, ""), runLine) {
				t.Errorf("%s does not contain %q; want its docker run line to name the Makefile's "+
					"ADDON_LOCAL_IMAGE default %s", rel, runLine, def)
			}
		})
	}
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
// build step. The ghcr.io login is not a build prerequisite; scenarios 11 and
// 12 pin that it happens in the publish job, after the image is handed over.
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

	version, ref := publishReleaseRef(t)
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

// TestAddonLocalImageNameIsOneOverridableVariable pins scenario 13 (issue
// #1054): addon-image builds, and addon-tag-push retags, the image named by
// ADDON_LOCAL_IMAGE, so overriding it on the command line moves both recipes
// — and addon-publish's sub-makes — off the default together.
func TestAddonLocalImageNameIsOneOverridableVariable(t *testing.T) {
	t.Parallel()

	version, ref := publishReleaseRef(t)
	tagFields := []string{"docker", "tag", publishLocalOverride, ref}
	override := "ADDON_LOCAL_IMAGE=" + publishLocalOverride

	// buildsOverride reports whether line runs docker build with `-t` followed
	// by the override.
	buildsOverride := func(line string) bool {
		if !lineFieldsPrefix(line, "docker", "build") {
			return false
		}
		fields := strings.Fields(line)
		i := slices.Index(fields, "-t")
		return i >= 0 && i+1 < len(fields) && fields[i+1] == publishLocalOverride
	}
	// tagsOverride reports whether line's fields are exactly the retag of the
	// override under the release name.
	tagsOverride := func(line string) bool { return slices.Equal(strings.Fields(line), tagFields) }

	tests := []struct {
		// target is the Makefile target dry-run.
		target string
		// args are the arguments after the target, the override among them.
		args []string
		// builds reports whether the target builds the image.
		builds bool
		// tags reports whether the target retags the image.
		tags bool
	}{
		{target: "addon-image", args: []string{"DOCKER=docker", override}, builds: true},
		{target: "addon-tag-push", args: []string{"TAG=v" + version, "DOCKER=docker", override}, tags: true},
		// make -n still runs a $(MAKE) line, so the sub-makes' recipes appear in
		// this dry run, and a command-line override reaches them via MAKEFLAGS.
		{target: "addon-publish", args: []string{"TAG=v" + version, "DOCKER=docker", override}, builds: true, tags: true},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			t.Parallel()

			out := makeDryRun(t, append([]string{tt.target}, tt.args...)...)
			outLines := slices.Collect(strings.Lines(out))
			buildLine := slices.IndexFunc(outLines, buildsOverride)
			tagLine := slices.IndexFunc(outLines, tagsOverride)
			command := "make -n " + tt.target + " " + strings.Join(tt.args, " ")

			checks := []struct {
				// name is the subtest name.
				name string
				// applies reports whether the row checks this target.
				applies bool
				// ok reports whether the dry run met the row.
				ok bool
				// why is the failure message.
				why string
			}{
				{
					name:    "builds under the override",
					applies: tt.builds,
					ok:      buildLine >= 0,
					why:     "no `docker build` line has `-t " + publishLocalOverride + "`",
				},
				{
					name:    "retags the override",
					applies: tt.tags,
					ok:      tagLine >= 0,
					why:     "no line is exactly `" + strings.Join(tagFields, " ") + "`",
				},
				{
					name:    "builds before retagging",
					applies: tt.builds && tt.tags,
					ok:      buildLine >= 0 && buildLine < tagLine,
					why:     fmt.Sprintf("build of the override at line %d, retag at line %d; want the build first (-1 means absent)", buildLine, tagLine),
				},
				{
					name:    "names no default image",
					applies: true,
					ok:      !strings.Contains(out, publishLocalImage),
					why:     "output still names " + publishLocalImage + ", so a recipe ignores ADDON_LOCAL_IMAGE",
				},
			}
			for _, check := range checks {
				if !check.applies {
					continue
				}
				t.Run(check.name, func(t *testing.T) {
					// Attributes checked: the fields and order of the dry run's
					// docker build and docker tag lines, and its text
					if !check.ok {
						t.Errorf("%s: %s:\n%s", command, check.why, out)
					}
				})
			}
		})
	}
}

// TestPublishWorkflowUsesNoActionsCache pins scenario 10: the build job
// restores no Actions cache, Go's or npm's, since a cache another workflow
// wrote would flow into the public image the publish job pushes.
func TestPublishWorkflowUsesNoActionsCache(t *testing.T) {
	t.Parallel()

	wf := loadPublishWorkflow(t)
	jobID, _ := workflowRunStep(t, wf, publishWorkflowPath, buildRun)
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
			// Attributes checked: with.cache of every build-job step whose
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

// TestPublishWorkflowBuildsOutsideThePublishJob pins scenario 11 (issue
// #1051): the image is built in a job whose token is read-only, and the job
// holding the packages:write token runs only checkout, the artifact download,
// the digest check, docker load, the login and the push — none of which runs
// code from the checkout's build or its dependencies.
func TestPublishWorkflowBuildsOutsideThePublishJob(t *testing.T) {
	t.Parallel()

	wf := loadPublishWorkflow(t)
	buildJob, _ := workflowRunStep(t, wf, publishWorkflowPath, buildRun)
	publishJob, _ := workflowRunStep(t, wf, publishWorkflowPath, publishRun)
	publishSteps := wf.Jobs[publishJob].Steps

	tests := []struct {
		// name is the subtest name.
		name string
		// check reports what is wrong with the job split.
		check func(t *testing.T)
	}{
		{
			name: "the build and the push run in different jobs",
			check: func(t *testing.T) {
				// Attributes checked: the job ids of the build and publish steps
				if buildJob == publishJob {
					t.Errorf("`%s` and `%s` both run in job %s; want the build in a job of its own, so no "+
						"build code runs beside the packages:write token", buildRun, publishRun, publishJob)
				}
			},
		},
		{
			name: "the publish job uses only checkout and download-artifact",
			check: func(t *testing.T) {
				// Attributes checked: Uses of every publish-job step
				for i, step := range publishSteps {
					if step.Uses == "" || strings.HasPrefix(step.Uses, checkoutUses) ||
						strings.HasPrefix(step.Uses, downloadArtifactUses) {
						continue
					}
					t.Errorf("job %s step %d (%s) uses %s; the publish job may use only %s and %s",
						publishJob, i, step.label(), step.Uses, checkoutUses, downloadArtifactUses)
				}
			},
		},
		{
			name: "the publish job runs only the hand-off, login and push",
			check: func(t *testing.T) {
				// Attributes checked: Run of every publish-job step, against the allow-list
				for i, step := range publishSteps {
					run := strings.TrimSpace(step.Run)
					// Whole-command matches: a substring match would let
					// `npm ci && docker load …` through.
					if slices.Contains([]string{"", verifyRun, loadRun, loginRun, publishRun}, run) {
						continue
					}
					t.Errorf("job %s step %d (%s) runs %q; the publish job may run only `%s`, `%s`, `%s` and `%s`",
						publishJob, i, step.label(), run, verifyRun, loadRun, loginRun, publishRun)
				}
			},
		},
		{
			name: "the build job is handed no secret",
			check: func(t *testing.T) {
				// Attributes checked: values of the build job's Env and of every
				// one of its steps' Env
				eachWorkflowEnv(wf, buildJob, func(where string, env map[string]any) {
					for _, key := range slices.Sorted(maps.Keys(env)) {
						if value := fmt.Sprint(env[key]); strings.Contains(value, "secrets.") {
							t.Errorf("job %s %senv.%s = %v; the build job must run without a secret",
								buildJob, where, key, value)
						}
					}
				})
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.check)
	}
}

// TestPublishWorkflowHandsTheImageOverByDigest pins scenario 12 (issue
// #1051): the build job saves the image it built, uploads the archive and
// publishes its digest as a job output; the publish job waits for the build
// job, downloads that same artifact into the runner's temp dir, checks it
// there against the digest before loading it, and only then logs in and
// pushes.
func TestPublishWorkflowHandsTheImageOverByDigest(t *testing.T) {
	t.Parallel()

	wf := loadPublishWorkflow(t)
	buildJob, build := workflowRunStep(t, wf, publishWorkflowPath, buildRun)
	publishJob, publish := workflowRunStep(t, wf, publishWorkflowPath, publishRun)
	buildSteps := wf.Jobs[buildJob].Steps
	publishSteps := wf.Jobs[publishJob].Steps

	save := stepIndexFrom(buildSteps, build+1, func(step workflowStep) bool {
		return strings.Contains(step.Run, "docker save") && strings.Contains(step.Run, publishLocalImage)
	})
	upload := stepIndexFrom(buildSteps, save+1, func(step workflowStep) bool {
		return strings.HasPrefix(step.Uses, uploadArtifactUses)
	})
	download := slices.IndexFunc(publishSteps, func(step workflowStep) bool {
		return strings.HasPrefix(step.Uses, downloadArtifactUses)
	})
	verify := slices.IndexFunc(publishSteps, func(step workflowStep) bool { return strings.Contains(step.Run, verifyRun) })
	load := slices.IndexFunc(publishSteps, func(step workflowStep) bool { return strings.Contains(step.Run, loadRun) })
	login := slices.IndexFunc(publishSteps, isLoginStep)

	tests := []struct {
		// name is the subtest name.
		name string
		// check reports what is wrong with the hand-off.
		check func(t *testing.T)
	}{
		{
			name: "the build job saves the built image under a step id",
			check: func(t *testing.T) {
				// Attributes checked: index and ID of the build-job step whose Run
				// contains docker save and the local image tag
				if save < 0 {
					t.Fatalf("job %s has no step after `%s` (step %d) whose run contains `docker save` and %s",
						buildJob, buildRun, build, publishLocalImage)
				}
				if buildSteps[save].ID == "" {
					t.Errorf("job %s step %d (%s) has no id; the job's outputs read the digest through it",
						buildJob, save, buildSteps[save].label())
				}
			},
		},
		{
			name: "the build job uploads the saved archive",
			check: func(t *testing.T) {
				// Attributes checked: index of an upload-artifact step after the save step
				if save < 0 || upload < 0 {
					t.Errorf("job %s: docker save at step %d, actions/upload-artifact after it at step %d; want "+
						"both, the upload after the save (-1 means absent)", buildJob, save, upload)
				}
			},
		},
		{
			name: "the build job outputs the saved digest",
			check: func(t *testing.T) {
				// Attributes checked: the build job's Outputs["digest"]
				if save < 0 || buildSteps[save].ID == "" {
					t.Fatalf("job %s has no docker save step with an id for outputs.digest to read", buildJob)
				}
				want := "steps." + buildSteps[save].ID + ".outputs.digest"
				if got := fmt.Sprint(wf.Jobs[buildJob].Outputs["digest"]); !strings.Contains(got, want) {
					t.Errorf("job %s outputs.digest = %q, want it to contain %s", buildJob, got, want)
				}
			},
		},
		{
			name: "the publish job needs the build job",
			check: func(t *testing.T) {
				// Attributes checked: the publish job's Needs, as a string or a list
				needs := wf.Jobs[publishJob].Needs
				named := false
				switch v := needs.(type) {
				case string:
					named = v == buildJob
				case []any:
					named = slices.Contains(v, any(buildJob))
				}
				if !named {
					t.Errorf("job %s needs = %v (%T), want it to name the build job %s", publishJob, needs, needs, buildJob)
				}
			},
		},
		{
			name: "the publish job downloads, verifies and loads before logging in and pushing",
			check: func(t *testing.T) {
				// Attributes checked: publish-job step indexes of download-artifact,
				// the sha256sum -c step, the docker load step, the login and the push
				order := []struct {
					// what names the step in the failure message.
					what string
					// index is the step's index in the publish job, -1 when absent.
					index int
				}{
					{downloadArtifactUses, download},
					{verifyRun, verify},
					{loadRun, load},
					{"docker login ghcr.io --password-stdin", login},
					{publishRun, publish},
				}
				for i, step := range order {
					if step.index < 0 {
						t.Errorf("job %s has no %s step", publishJob, step.what)
						continue
					}
					if i > 0 && order[i-1].index >= step.index {
						t.Errorf("job %s: %s at step %d, %s at step %d; want %s first",
							publishJob, order[i-1].what, order[i-1].index, step.what, step.index, order[i-1].what)
					}
				}
			},
		},
		{
			name: "the verify step is handed the build job's digest",
			check: func(t *testing.T) {
				// Attributes checked: values of the sha256sum -c step's Env
				if verify < 0 {
					t.Fatalf("job %s has no step whose run contains `%s`", publishJob, verifyRun)
				}
				want := "needs." + buildJob + ".outputs.digest"
				env := publishSteps[verify].Env
				for _, value := range env {
					if strings.Contains(fmt.Sprint(value), want) {
						return
					}
				}
				t.Errorf("job %s step %d (%s) env = %v, want a value containing %s",
					publishJob, verify, publishSteps[verify].label(), env, want)
			},
		},
		{
			name: "the verify step refuses malformed checksum lines",
			check: func(t *testing.T) {
				// Attributes checked: Run of the sha256sum -c step, for --strict
				if verify < 0 {
					t.Fatalf("job %s has no step whose run contains `%s`", publishJob, verifyRun)
				}
				if run := publishSteps[verify].Run; !strings.Contains(run, "--strict") {
					t.Errorf("job %s step %d (%s) runs %q, want --strict so a digest carrying extra, malformed "+
						"lines is refused", publishJob, verify, publishSteps[verify].label(), strings.TrimSpace(run))
				}
			},
		},
		{
			name: "the artifact lands outside the workspace and is verified and loaded there",
			check: func(t *testing.T) {
				// Attributes checked: the download step's With["path"], and the
				// WorkingDirectory of the sha256sum -c and docker load steps
				if download < 0 || verify < 0 || load < 0 {
					t.Fatalf("job %s: download-artifact at step %d, %s at step %d, %s at step %d; want all three "+
						"(-1 means absent)", publishJob, download, verifyRun, verify, loadRun, load)
				}
				path, _ := publishSteps[download].With["path"].(string)
				if !underRunnerTemp(path) {
					t.Errorf("job %s step %d (%s) with.path = %v, want a string under %s with no `..` segment; "+
						"a file the artifact carries beside the image (a GNUmakefile) must not land in the "+
						"checkout where `%s` runs after the login", publishJob, download,
						publishSteps[download].label(), publishSteps[download].With["path"], runnerTemp, publishRun)
					return
				}
				for _, i := range []int{verify, load} {
					if got := publishSteps[i].WorkingDirectory; got != path {
						t.Errorf("job %s step %d (%s) working-directory = %q, want %q, the directory the "+
							"artifact was downloaded to", publishJob, i, publishSteps[i].label(), got, path)
					}
				}
			},
		},
		{
			name: "upload and download name the same artifact",
			check: func(t *testing.T) {
				// Attributes checked: With["name"] of the upload and download steps
				if upload < 0 || download < 0 {
					t.Fatalf("upload-artifact at job %s step %d, download-artifact at job %s step %d; want both "+
						"(-1 means absent)", buildJob, upload, publishJob, download)
				}
				up, _ := buildSteps[upload].With["name"].(string)
				down, _ := publishSteps[download].With["name"].(string)
				if up == "" || up != down {
					t.Errorf("upload with.name = %v (%T), download with.name = %v (%T); want them equal, non-empty strings",
						buildSteps[upload].With["name"], buildSteps[upload].With["name"],
						publishSteps[download].With["name"], publishSteps[download].With["name"])
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.check)
	}
}

// TestPublishWorkflowRefusesATagNotOnMain pins scenario 16 (issue #955): the
// build job checks out the full history, then, before it builds anything,
// fails unless the tagged commit is an ancestor of origin/main, so a tag
// pushed on a branch publishes nothing.
func TestPublishWorkflowRefusesATagNotOnMain(t *testing.T) {
	t.Parallel()

	wf := loadPublishWorkflow(t)
	jobID, build := workflowRunStep(t, wf, publishWorkflowPath, buildRun)
	steps := wf.Jobs[jobID].Steps
	checkout := slices.IndexFunc(steps, func(step workflowStep) bool { return strings.HasPrefix(step.Uses, checkoutUses) })
	if checkout < 0 {
		t.Fatalf("job %s has no %s step", jobID, checkoutUses)
	}
	// ancestor is the index the ancestry step must sit at, right after the checkout.
	ancestor := checkout + 1
	if ancestor >= len(steps) {
		t.Fatalf("job %s has no step after its checkout at step %d; want `%s` there", jobID, checkout, ancestorRun)
	}

	tests := []struct {
		// name is the subtest name.
		name string
		// check reports what is wrong with the checkout or the ancestry step.
		check func(t *testing.T)
	}{
		{
			name: "the checkout fetches the full history",
			check: func(t *testing.T) {
				// Attributes checked: the checkout step's With["fetch-depth"]
				depth, ok := steps[checkout].With["fetch-depth"]
				if !ok || (depth != any(0) && depth != any("0")) {
					t.Errorf("job %s step %d (%s) with.fetch-depth = %v (%T, set: %t), want 0; a shallow "+
						"checkout has no origin/main to compare the tag against",
						jobID, checkout, steps[checkout].label(), depth, depth, ok)
				}
			},
		},
		{
			name: "the step after the checkout refuses a commit not on main",
			check: func(t *testing.T) {
				// Attributes checked: the trimmed Run of the step at checkout+1
				if got := strings.TrimSpace(steps[ancestor].Run); got != ancestorRun {
					t.Errorf("job %s step %d (%s) runs %q, want exactly %q", jobID, ancestor,
						steps[ancestor].label(), got, ancestorRun)
				}
			},
		},
		{
			name: "the ancestry step is handed the tag through env",
			check: func(t *testing.T) {
				// Attributes checked: the Env["TAG"] of the step at checkout+1
				const want = "${{ github.ref_name }}"
				if got := steps[ancestor].Env["TAG"]; got != want {
					t.Errorf("job %s step %d (%s) env.TAG = %v, want %q", jobID, ancestor,
						steps[ancestor].label(), got, want)
				}
			},
		},
		{
			name: "the ancestry check runs before the build",
			check: func(t *testing.T) {
				// Attributes checked: the index of the step at checkout+1 against the build step's
				if ancestor >= build {
					t.Errorf("job %s: the step after the checkout is at step %d, `%s` at step %d; want the "+
						"ancestry check first, so a tag not on main builds nothing", jobID, ancestor, buildRun, build)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.check)
	}
}

// TestAddonPublishInspectsTheRegistryBeforeTagging pins scenario 17 (issue
// #955): both release targets ask the registry for the release's manifest
// before they retag the local image, so a version already published is found
// before anything is tagged or pushed.
func TestAddonPublishInspectsTheRegistryBeforeTagging(t *testing.T) {
	t.Parallel()

	version, ref := publishReleaseRef(t)
	inspectFields := []string{"docker", "manifest", "inspect", ref}
	tagFields := []string{"docker", "tag", publishLocalImage, ref}

	for _, target := range publishTargets {
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			// Attributes checked: the line indexes of the docker manifest
			// inspect and docker tag lines in the dry run
			out := makeDryRun(t, target, "TAG=v"+version, "DOCKER=docker")
			outLines := slices.Collect(strings.Lines(out))
			inspectLine := slices.IndexFunc(outLines, func(line string) bool { return lineFieldsContain(line, inspectFields...) })
			tagLine := slices.IndexFunc(outLines, func(line string) bool { return slices.Equal(strings.Fields(line), tagFields) })
			if inspectLine < 0 || tagLine < 0 || inspectLine > tagLine {
				t.Errorf("make -n %s TAG=v%s DOCKER=docker: `%s` at line %d, `%s` at line %d; want the inspect "+
					"before the tag (-1 means absent):\n%s", target, version, strings.Join(inspectFields, " "),
					inspectLine, strings.Join(tagFields, " "), tagLine, out)
			}
		})
	}
}

// TestAddonTagPushRefusesAPublishedVersion pins scenario 18 (issue #955):
// addon-tag-push refuses, before it tags or pushes, a version whose manifest
// the registry already has, and goes on to the retag when the inspect fails.
// DOCKER stands in for the registry: `true` answers every inspect with a
// manifest, `false` answers none and fails every later docker call too.
func TestAddonTagPushRefusesAPublishedVersion(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("skipping: make is not on PATH")
	}
	version, ref := publishReleaseRef(t)
	root := makefileRoot(t)

	// anyLinePrefix reports whether some line of out has fields beginning with prefix.
	anyLinePrefix := func(out string, prefix ...string) bool {
		for line := range strings.Lines(out) {
			if lineFieldsPrefix(line, prefix...) {
				return true
			}
		}
		return false
	}

	// expectation is one claim about a run.
	type expectation struct {
		// name is the subtest name.
		name string
		// ok reports whether the run, given its combined output and exit error, met the expectation.
		ok func(out string, err error) bool
		// why is the failure message.
		why string
	}
	tests := []struct {
		// name is the subtest name.
		name string
		// docker is the DOCKER value, the stand-in registry's answer.
		docker string
		// expect are the claims the run must meet.
		expect []expectation
	}{
		{
			name:   "an existing version is refused",
			docker: "true",
			expect: []expectation{
				{
					name: "exits non-zero",
					ok:   func(_ string, err error) bool { return err != nil },
					why:  "make succeeded although the registry already has " + ref,
				},
				{
					name: "names the release and says it is already published",
					ok: func(out string, _ error) bool {
						return strings.Contains(out, ref) && strings.Contains(out, "already published")
					},
					why: "output does not name " + ref + " and say `already published`",
				},
				{
					name: "neither tags nor pushes",
					ok: func(out string, _ error) bool {
						return !anyLinePrefix(out, "true", "tag") && !anyLinePrefix(out, "true", "push")
					},
					why: "output has a `true tag` or `true push` line, so the version was retagged or pushed",
				},
			},
		},
		{
			name:   "a new version falls through to the retag",
			docker: "false",
			expect: []expectation{
				{
					name: "runs the retag",
					ok:   func(out string, _ error) bool { return anyLinePrefix(out, "false", "tag") },
					why:  "output has no `false tag` line, so a failed inspect did not fall through to the retag",
				},
				{
					name: "exits non-zero when the retag fails",
					ok:   func(_ string, err error) bool { return err != nil },
					why:  "make succeeded although `false tag` fails",
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// BIN_DIR points at a temporary directory, as in scenario 9, so a
			// regression that builds cannot touch the checkout's bin/.
			cmd := exec.Command("make", "addon-tag-push", "TAG=v"+version, "DOCKER="+tt.docker, "BIN_DIR="+t.TempDir())
			cmd.Dir = root
			raw, err := cmd.CombinedOutput()
			out := string(raw)

			for _, e := range tt.expect {
				t.Run(e.name, func(t *testing.T) {
					// Attributes checked: make's exit status and combined output
					if !e.ok(out, err) {
						t.Errorf("make addon-tag-push TAG=v%s DOCKER=%s: %s (exit error: %v)\noutput:\n%s",
							version, tt.docker, e.why, err, out)
					}
				})
			}
		})
	}
}
