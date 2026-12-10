// Tests for the multi-arch dev image under deploy/image/ (issue #14) — a
// plain Docker image of the server for linux/arm64 and linux/amd64, built
// beside, and separate from, the Home Assistant add-on in deploy/addon/.
//
// Placement note, same as addon_test.go's: this sits at the server module's
// root rather than in an internal package because its subject is a set of
// repository-level deployment files, not server behaviour, and the server
// module is the only Go module `make test` runs. It reaches outside the module
// through makefileRoot, which skips (loudly) if the module was extracted
// without the surrounding repository. Once the repository root is found, a
// missing image file or Makefile target is a failure, not a skip.
//
// The Dockerfile is read with addon_test.go's helpers
// (dockerfileInstructions, addonKeyword, addonCopySources, addonCopyDest,
// containsAll and the chmod patterns), so both images are judged by one parser.
//
// Scenarios:
//  1. Dockerfile — checks: the only FROM is `debian:trixie-slim` pinned by
//     `@sha256:` and 64 lowercase hex digits, one stage only; some apt-get
//     install RUN installs plain `ffmpeg`, and none names an ffmpeg with a
//     version, release or architecture suffix or passes `-t` or
//     `--target-release` (#716); some RUN contains both `cc_dec` and `lavfi`,
//     the build-time ffmpeg capability gate (ADR 0028); some RUN runs
//     `groupadd --system --gid 2001 mediachild` and some RUN `useradd --system
//     --uid 2001 --gid 2001 --no-create-home --shell /usr/sbin/nologin
//     mediachild` (#717); `ARG TARGETARCH` is declared at a lower instruction
//     index than the binary COPY, whose only source is literally
//     `mediaserver-linux-${TARGETARCH}`, whose flags include `--chmod=0755`, and
//     whose destination is /usr/bin/mediaserver; every COPY/ADD source is a
//     bare name (no `/`, not `.` or `..`), and every source but the binary is a
//     file in deploy/image/; no chmod (RUN chmod or COPY --chmod) sets a
//     setuid, setgid or sticky bit (#219); the last CMD is the exec-form JSON
//     array exactly ["/usr/bin/mediaserver"]; ENV sets MEDIAPLAYER_DATA_DIR to
//     /data and MEDIAPLAYER_HTTP_ADDR to :8080; some EXPOSE lists 8080
//  2. make image-context, skipped without make — checks: the recipe `make -n`
//     prints has a cp into bin/image/; its sources include
//     deploy/image/Dockerfile (not the add-on's); and the base names it copies
//     include every Dockerfile COPY/ADD source with `${TARGETARCH}` expanded
//     to both arm64 and amd64, so mediaserver-linux-arm64 and
//     mediaserver-linux-amd64 both reach the context
//  3. make build-linux-amd64, skipped without make — checks: some line of the
//     printed recipe is a `go build` carrying the fields GOOS=linux and
//     GOARCH=amd64 and an `-o` operand ending in /mediaserver-linux-amd64
//  4. make image, skipped without make — checks: some line of the printed
//     recipe runs `docker buildx build` with `--platform` set to exactly
//     linux/arm64,linux/amd64 and a context operand ending in /bin/image
package server_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// imageDir is the dev image's directory, relative to the repository root
// makefileRoot finds.
const imageDir = "deploy/image"

// imageBinarySource is the binary COPY's source as the Dockerfile writes it:
// BuildKit expands TARGETARCH per platform, so one Dockerfile picks the arm64
// or the amd64 binary out of the same context.
const imageBinarySource = "mediaserver-linux-${TARGETARCH}"

// imageArches are the architectures the dev image is built for, the values
// BuildKit gives TARGETARCH for linux/arm64 and linux/amd64.
var imageArches = []string{"arm64", "amd64"}

// imageFrom matches the one FROM the dev image may have: Debian trixie-slim
// pinned by its sha256 digest, never a movable tag alone (#1434).
var imageFrom = regexp.MustCompile(`^FROM debian:trixie-slim@sha256:[0-9a-f]{64}$`)

// imageFilePath returns the absolute path of name inside the image directory.
func imageFilePath(t *testing.T, name string) string {
	t.Helper()

	return filepath.Join(makefileRoot(t), filepath.FromSlash(imageDir), name)
}

// readImageFile reads name from the image directory, failing the test if it is
// missing: issue #14 is what puts it there.
func readImageFile(t *testing.T, name string) []byte {
	t.Helper()

	return []byte(readRepoFile(t, imageDir+"/"+name, "issue #14 needs it there"))
}

// imageEnv collects every ENV instruction's assignments into one map, later
// instructions winning, accepting both the `ENV KEY=value ...` form and the
// legacy `ENV KEY value` form, with surrounding double quotes stripped.
func imageEnv(instructions []string) map[string]string {
	env := map[string]string{}
	for _, instruction := range instructions {
		keyword, rest := addonKeyword(instruction)
		if keyword != "ENV" {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		if !strings.Contains(fields[0], "=") {
			env[fields[0]] = strings.Trim(strings.Join(fields[1:], " "), `"`)
			continue
		}
		for _, field := range fields {
			if key, value, ok := strings.Cut(field, "="); ok {
				env[key] = strings.Trim(value, `"`)
			}
		}
	}
	return env
}

// makeDryRun runs `make -n` with args at the repository root and returns what
// it prints, skipping without make and failing the test if make refuses,
// which is what a missing target does.
func makeDryRun(t *testing.T, args ...string) string {
	t.Helper()

	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("skipping: make is not on PATH")
	}
	cmd := exec.Command("make", append([]string{"-n"}, args...)...)
	cmd.Dir = makefileRoot(t)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make -n %s: %v\noutput:\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// TestImageDockerfileBuildsTheMultiArchImage pins scenario 1: the dev image
// is digest-pinned Debian plus Debian's ffmpeg, the mediachild account, and
// the static binary for whichever architecture BuildKit is building, run
// directly as the container's command.
func TestImageDockerfileBuildsTheMultiArchImage(t *testing.T) {
	t.Parallel()

	instructions := dockerfileInstructions(string(readImageFile(t, "Dockerfile")))
	var runs []string
	for _, instruction := range instructions {
		if keyword, rest := addonKeyword(instruction); keyword == "RUN" {
			runs = append(runs, rest)
		}
	}

	t.Run("the only FROM is digest-pinned debian trixie-slim", func(t *testing.T) {
		var froms []string
		for _, instruction := range instructions {
			if keyword, _ := addonKeyword(instruction); keyword == "FROM" {
				froms = append(froms, instruction)
			}
		}
		if len(froms) != 1 || !imageFrom.MatchString(froms[0]) {
			t.Errorf("FROM instructions = %q, want exactly one matching %s; one stage, pinned by digest",
				froms, imageFrom)
		}
	})

	t.Run("ffmpeg is installed without a version or release pin", func(t *testing.T) {
		plain := false
		for _, run := range runs {
			if !strings.Contains(run, "apt-get") || !strings.Contains(run, "install") {
				continue
			}
			for field := range strings.FieldsSeq(run) {
				switch {
				case field == "ffmpeg":
					plain = true
				case strings.HasPrefix(field, "ffmpeg"), field == "-t", strings.HasPrefix(field, "--target-release"):
					t.Errorf("apt-get install carries %q, want plain ffmpeg from trixie; ffmpeg floats within "+
						"trixie on purpose because Debian drops superseded versions from the archive (#716)", field)
				}
			}
		}
		if !plain {
			t.Errorf("no apt-get install RUN installs plain ffmpeg")
		}
	})

	tests := []struct {
		// name is the subtest name.
		name string
		// terms must all appear in one RUN instruction.
		terms []string
	}{
		{name: "build checks ffmpeg for cc_dec and lavfi", terms: []string{"cc_dec", "lavfi"}},
		{
			name:  "a system group for the media children is created with gid 2001",
			terms: []string{"groupadd --system --gid " + addonChildID + " " + addonChildUser},
		},
		{
			name: "a system user for the media children is created with uid 2001",
			terms: []string{"useradd --system --uid " + addonChildID + " --gid " + addonChildID +
				" --no-create-home --shell /usr/sbin/nologin " + addonChildUser},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, run := range runs {
				if containsAll(run, tt.terms) {
					return
				}
			}
			t.Errorf("no RUN instruction contains all of %q", tt.terms)
		})
	}

	argIndex, binaryIndex := -1, -1
	for i, instruction := range instructions {
		keyword, rest := addonKeyword(instruction)
		if keyword == "ARG" && argIndex < 0 && (rest == "TARGETARCH" || strings.HasPrefix(rest, "TARGETARCH=")) {
			argIndex = i
		}
		if binaryIndex < 0 && slices.Equal(addonCopySources(instruction), []string{imageBinarySource}) {
			binaryIndex = i
		}
	}

	t.Run("the binary COPY picks the binary for TARGETARCH", func(t *testing.T) {
		if binaryIndex < 0 {
			t.Fatalf("no COPY has the single source %q; one Dockerfile must serve both architectures", imageBinarySource)
		}
		if argIndex < 0 || argIndex > binaryIndex {
			t.Errorf("ARG TARGETARCH at instruction %d, binary COPY at %d; want the ARG declared first, or "+
				"${TARGETARCH} expands to nothing", argIndex, binaryIndex)
		}
	})

	t.Run("the binary COPY sets mode 0755", func(t *testing.T) {
		if binaryIndex < 0 {
			t.Fatalf("no COPY has the single source %q", imageBinarySource)
		}
		if !slices.Contains(strings.Fields(instructions[binaryIndex]), "--chmod=0755") {
			t.Errorf("%q has no --chmod=0755; the binary must be executable and carry no special bit (#219)",
				instructions[binaryIndex])
		}
	})

	t.Run("binary is copied to /usr/bin/mediaserver", func(t *testing.T) {
		if got := addonCopyDest(instructions, imageBinarySource); got != "/usr/bin/mediaserver" {
			t.Errorf("COPY %s lands at %q, want /usr/bin/mediaserver", imageBinarySource, got)
		}
	})

	t.Run("every COPY source is a bare name in the image folder", func(t *testing.T) {
		for _, instruction := range instructions {
			for _, src := range addonCopySources(instruction) {
				if strings.Contains(src, "/") || src == "." || src == ".." {
					t.Errorf("%q copies %q, want a bare name in the flat build context", instruction, src)
					continue
				}
				if src == imageBinarySource {
					continue
				}
				if _, err := os.Stat(imageFilePath(t, src)); err != nil {
					t.Errorf("%q copies %q, which is not a file in %s: %v", instruction, src, imageDir, err)
				}
			}
		}
	})

	t.Run("no chmod sets a special bit", func(t *testing.T) {
		for _, instruction := range instructions {
			for _, match := range addonChmodMode.FindAllStringSubmatch(instruction, -1) {
				mode := match[1]
				if addonSpecialSymbolic.MatchString(mode) || addonSpecialOctal.MatchString(mode) {
					t.Errorf("%q sets a setuid, setgid or sticky bit with mode %s", instruction, mode)
				}
			}
		}
	})

	t.Run("CMD execs /usr/bin/mediaserver", func(t *testing.T) {
		cmd := ""
		for _, instruction := range instructions {
			if keyword, rest := addonKeyword(instruction); keyword == "CMD" {
				cmd = rest
			}
		}
		if !strings.HasPrefix(cmd, "[") {
			t.Fatalf("CMD = %q, want the exec form [\"/usr/bin/mediaserver\"], so the server is PID 1 and "+
				"receives SIGTERM itself", cmd)
		}
		var argv []string
		if err := json.Unmarshal([]byte(cmd), &argv); err != nil {
			t.Fatalf("CMD %s is not a JSON array of strings: %v", cmd, err)
		}
		if !slices.Equal(argv, []string{"/usr/bin/mediaserver"}) {
			t.Errorf("CMD = %q, want exactly [\"/usr/bin/mediaserver\"]", argv)
		}
	})

	env := imageEnv(instructions)
	envs := []struct {
		// key is the environment variable under test.
		key string
		// want is the value ENV must give it.
		want string
	}{
		{key: "MEDIAPLAYER_DATA_DIR", want: "/data"},
		{key: "MEDIAPLAYER_HTTP_ADDR", want: ":8080"},
		// #717: ffprobe and ffmpeg drop to mediachild by default, as the
		// add-on's options-to-config.jq makes them, rather than parse
		// untrusted media as root.
		{key: "MEDIAPLAYER_RUNTIME_CHILD_UID", want: addonChildID},
		{key: "MEDIAPLAYER_RUNTIME_CHILD_GID", want: addonChildID},
		// #1160: the range, not a single uid, as the add-on's
		// options-to-config.jq sets it (#1111), so two children running at once
		// never share a uid in this image either. The image creates no
		// accounts for 2002-2004: setuid needs none (ADR 0033).
		{key: "MEDIAPLAYER_RUNTIME_CHILD_UID_COUNT", want: strconv.Itoa(addonChildUIDCount)},
	}
	for _, tt := range envs {
		t.Run("ENV sets "+tt.key, func(t *testing.T) {
			if got, ok := env[tt.key]; !ok || got != tt.want {
				t.Errorf("ENV %s = %q (set: %t), want %q", tt.key, got, ok, tt.want)
			}
		})
	}

	t.Run("EXPOSE 8080", func(t *testing.T) {
		for _, instruction := range instructions {
			keyword, rest := addonKeyword(instruction)
			if keyword != "EXPOSE" {
				continue
			}
			for port := range strings.FieldsSeq(rest) {
				if port == "8080" || port == "8080/tcp" {
					return
				}
			}
		}
		t.Errorf("no EXPOSE lists 8080, the port MEDIAPLAYER_HTTP_ADDR listens on")
	})
}

// TestImageContextCopiesEveryCopySource pins scenario 2: a COPY source the
// Makefile forgets to put in the build context — for either architecture —
// fails here, not at image build time.
func TestImageContextCopiesEveryCopySource(t *testing.T) {
	t.Parallel()

	out := makeDryRun(t, "image-context")

	var sources []string
	copied := map[string]bool{}
	for line := range strings.Lines(out) {
		lineSources, ok := cpIntoDir(strings.Fields(line), "/image/")
		if !ok {
			continue
		}
		for _, src := range lineSources {
			sources = append(sources, src)
			copied[filepath.Base(src)] = true
		}
	}
	if len(copied) == 0 {
		t.Fatalf("make -n image-context printed no cp into bin/image/:\n%s", out)
	}

	t.Run("the Dockerfile comes from deploy/image", func(t *testing.T) {
		if !slices.Contains(sources, imageDir+"/Dockerfile") {
			t.Errorf("make image-context copies %q, want %s/Dockerfile among them, not the add-on's", sources, imageDir)
		}
	})

	want := []string{"Dockerfile"}
	for _, instruction := range dockerfileInstructions(string(readImageFile(t, "Dockerfile"))) {
		for _, src := range addonCopySources(instruction) {
			if !strings.Contains(src, "${TARGETARCH}") {
				want = append(want, src)
				continue
			}
			for _, arch := range imageArches {
				want = append(want, strings.ReplaceAll(src, "${TARGETARCH}", arch))
			}
		}
	}
	for _, name := range want {
		t.Run("copies "+name, func(t *testing.T) {
			if !copied[name] {
				t.Errorf("make image-context does not copy %q into the build context; the image build would "+
					"fail on it", name)
			}
		})
	}
}

// printsLinuxCrossBuild reports whether out, the output of a `make -n`, has a
// line whose fields contain `build`, `GOOS=linux` and `GOARCH=` plus arch, and
// whose `-o` operand ends in `/mediaserver-linux-` plus arch: the Makefile's
// static cross-compile of the server for that architecture.
func printsLinuxCrossBuild(out, arch string) bool {
	for line := range strings.Lines(out) {
		fields := strings.Fields(line)
		if !slices.Contains(fields, "build") || !slices.Contains(fields, "GOOS=linux") ||
			!slices.Contains(fields, "GOARCH="+arch) {
			continue
		}
		if i := slices.Index(fields, "-o"); i >= 0 && i+1 < len(fields) &&
			strings.HasSuffix(fields[i+1], "/mediaserver-linux-"+arch) {
			return true
		}
	}
	return false
}

// TestImageBuildLinuxAmd64CrossCompiles pins scenario 3: the amd64 binary the
// image context needs is cross-compiled the way the arm64 one is.
func TestImageBuildLinuxAmd64CrossCompiles(t *testing.T) {
	t.Parallel()

	out := makeDryRun(t, "build-linux-amd64")
	if printsLinuxCrossBuild(out, "amd64") {
		return
	}
	t.Errorf("make -n build-linux-amd64 printed no go build with GOOS=linux GOARCH=amd64 "+
		"-o …/mediaserver-linux-amd64:\n%s", out)
}

// platformFlag returns the value of the --platform flag among a docker command
// line's fields, in either spelling (`--platform=x` or `--platform x`), or ""
// if there is none. The last one wins.
func platformFlag(fields []string) string {
	platforms := ""
	for i, field := range fields {
		if value, ok := strings.CutPrefix(field, "--platform="); ok {
			platforms = value
		} else if field == "--platform" && i+1 < len(fields) {
			platforms = fields[i+1]
		}
	}
	return platforms
}

// TestImageTargetBuildsBothPlatforms pins scenario 4: `make image` builds one
// multi-platform image from the assembled context with buildx.
func TestImageTargetBuildsBothPlatforms(t *testing.T) {
	t.Parallel()

	out := makeDryRun(t, "DOCKER=docker", "image")
	for line := range strings.Lines(out) {
		fields := strings.Fields(line)
		if !lineFieldsPrefix(line, "docker", "buildx", "build") {
			continue
		}
		platforms := platformFlag(fields)
		if platforms != "linux/arm64,linux/amd64" {
			t.Errorf("%q builds --platform %q, want exactly linux/arm64,linux/amd64", strings.TrimSpace(line), platforms)
		}
		if context := strings.TrimSuffix(fields[len(fields)-1], "/"); !strings.HasSuffix(context, "/bin/image") {
			t.Errorf("%q builds context %q, want $(BIN_DIR)/image, which image-context assembles",
				strings.TrimSpace(line), context)
		}
		return
	}
	t.Errorf("make -n image printed no `docker buildx build` line:\n%s", out)
}
