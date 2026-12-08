// Tests for deploy/docker-compose.yml (issue #890) — a local-development-only
// Compose file that runs the dev image built from deploy/image/ against a
// library mounted from the host.
//
// Placement note, same as addon_test.go's and image_test.go's: this sits at the
// server module's root rather than in an internal package because its subject
// is a repository-level deployment file, not server behaviour, and the server
// module is the only Go module `make test` runs. It reaches outside the module
// through makefileRoot, which skips (loudly) if the module was extracted
// without the surrounding repository. Once the repository root is found, a
// missing deploy/docker-compose.yml is a failure, not a skip.
//
// The Compose file is parsed with go.yaml.in/yaml/v3. Volumes, ports and the
// environment are each accepted in Compose's short and long forms, so the
// tests pin what the service does rather than how the file spells it.
//
// Scenarios, all on the one service named `mediaserver`:
//  1. image and build — checks: `image` is exactly mediaplayer:dev; the build
//     context, resolved against deploy/, is <repo>/bin/image, the folder
//     `make image-context` assembles
//  2. ports — checks: some `ports` entry publishes the container port of
//     deploy/image/Dockerfile's MEDIAPLAYER_HTTP_ADDR (8080)
//  3. data volume — checks: some volume mounts at the Dockerfile's
//     MEDIAPLAYER_DATA_DIR (/data) from a named volume
//     (a source with no `/`, `.`, `~` or `$` prefix), and that name is declared
//     under the top-level `volumes:`
//  4. library mount — checks: some volume's source begins with
//     `${MEDIAPLAYER_LIBRARY`; it is read-only; its target is neither /data,
//     /config nor under either
//  5. config mount — checks: `environment` sets MEDIAPLAYER_CONFIG; some volume
//     targets exactly that path, is read-only, and has a `./` source naming a
//     regular file under deploy/
//  6. admin token — checks: `environment` lists MEDIAPLAYER_ADMIN_TOKEN as a
//     pass-through with no value, never a literal token
//  7. user — checks: the service has no `user` key, because the server must
//     start as root to drop its media children to uid 2001 (ADR 0033)
//  8. config file — checks: the file scenario 5 mounts loads through
//     config.Load with an empty environment and no error; it declares at
//     least one library; every library's Path equals or sits under scenario
//     4's mount target
//  9. drops every capability — checks: `cap_drop`, each entry upper-cased and
//     stripped of an optional CAP_ prefix, contains ALL (issue #897)
//  10. adds back only SETUID, SETGID and KILL — checks: `cap_add`, normalised
//     the same way, deduplicated and sorted, is exactly [KILL SETGID SETUID]
//  11. sets no-new-privileges and weakens no confinement — checks:
//     `security_opt` contains `no-new-privileges:true` (or `=true`) or a bare
//     `no-new-privileges`, which Docker reads as true; it has no entry
//     `no-new-privileges:false` (or `=false`), and none starting with
//     `seccomp:unconfined`, `apparmor:unconfined`, `label:disable` or
//     `systempaths:unconfined`, each also in its `=` spelling
//  12. not privileged — checks: `privileged` is absent or decodes as the bool
//     false; true (in any spelling yaml/v3 decodes as true) or a value that is
//     not a bool fails, because privileged grants every capability and lifts
//     seccomp and AppArmor whatever cap_drop says, undoing #897
//  13. the security_opt verdict — checks: composeSecurityOptProblems, over named
//     security_opt lists, returns one problem per offending entry (and one for
//     a missing no-new-privileges), each naming the entry, and none for the
//     safe lists
//  14. the privileged verdict — checks: composePrivilegedProblem, over named
//     `privileged` values parsed from YAML, returns "" for absent and false and
//     a problem naming the value for true, yes and non-bool values
package server_test

import (
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/juthoff/Media-Player/server/internal/config"
)

// composeFile is the Compose file's path relative to the repository root
// makefileRoot finds.
const composeFile = "deploy/docker-compose.yml"

// composeServiceName is the one service the Compose file runs.
const composeServiceName = "mediaserver"

// composeLibraryVar is how a library mount's source must begin: Compose
// interpolation of MEDIAPLAYER_LIBRARY, with or without a `:?message` or
// default after it.
const composeLibraryVar = "${MEDIAPLAYER_LIBRARY"

// composeMount is one entry of a service's `volumes`, normalised from either
// Compose's short `source:target[:mode]` string or its long mapping form.
type composeMount struct {
	// Source is the host path, interpolation or named volume mounted; empty
	// for an anonymous volume.
	Source string
	// Target is the path inside the container.
	Target string
	// ReadOnly reports a `ro` mode (short form) or `read_only: true` (long).
	ReadOnly bool
}

// composeEnvValue is one entry of a service's `environment`.
type composeEnvValue struct {
	// Value is the literal value, meaningful only when HasValue is true.
	Value string
	// HasValue is false for a pass-through: a bare `KEY` in the list form or a
	// null in the map form, both of which take the value from the host shell.
	HasValue bool
}

// composeService is the parsed `mediaserver` service plus what the tests need
// from around it.
type composeService struct {
	// DeployDir is the absolute path of deploy/, against which Compose
	// resolves the file's relative paths.
	DeployDir string
	// Keys are the service's own top-level keys.
	Keys []string
	// Image is the service's `image`.
	Image string
	// BuildContext is the service's build context as written, "" without one.
	BuildContext string
	// ContainerPorts are the container-side ports of every `ports` entry.
	ContainerPorts []string
	// Mounts are the service's `volumes`.
	Mounts []composeMount
	// Env is the service's `environment`, keyed by variable name.
	Env map[string]composeEnvValue
	// NamedVolumes are the names declared under the file's top-level
	// `volumes`.
	NamedVolumes []string
	// CapDrop are the service's `cap_drop` entries as written.
	CapDrop []string
	// CapAdd are the service's `cap_add` entries as written.
	CapAdd []string
	// SecurityOpt are the service's `security_opt` entries as written.
	SecurityOpt []string
	// Privileged is the service's `privileged` node as written, the zero node
	// (Kind 0) without one.
	Privileged yaml.Node
}

// loadComposeService reads and parses the Compose file, failing the test if it
// is missing or has no `mediaserver` service: issue #890 is what puts it there.
func loadComposeService(t *testing.T) composeService {
	t.Helper()

	root := makefileRoot(t)
	data := readRepoFile(t, composeFile, "issue #890 needs it there")

	var file struct {
		// Services are the file's services, keyed by name.
		Services map[string]yaml.Node `yaml:"services"`
		// Volumes are the file's named volume declarations.
		Volumes map[string]yaml.Node `yaml:"volumes"`
	}
	if err := yaml.Unmarshal([]byte(data), &file); err != nil {
		t.Fatalf("parse %s: %v", composeFile, err)
	}
	node, ok := file.Services[composeServiceName]
	if !ok {
		t.Fatalf("%s has no service named %q", composeFile, composeServiceName)
	}

	var raw map[string]yaml.Node
	if err := node.Decode(&raw); err != nil {
		t.Fatalf("decode service %q: %v", composeServiceName, err)
	}
	svc := composeService{
		DeployDir:    filepath.Join(root, "deploy"),
		Keys:         slices.Collect(maps.Keys(raw)),
		Image:        raw["image"].Value,
		NamedVolumes: slices.Collect(maps.Keys(file.Volumes)),
	}
	if build, ok := raw["build"]; ok {
		svc.BuildContext = composeBuildContext(t, build)
	}
	for _, entry := range raw["ports"].Content {
		svc.ContainerPorts = append(svc.ContainerPorts, composeContainerPort(t, entry))
	}
	for _, entry := range raw["volumes"].Content {
		svc.Mounts = append(svc.Mounts, composeParseMount(t, entry))
	}
	if env, ok := raw["environment"]; ok {
		svc.Env = composeParseEnv(t, env)
	}
	svc.CapDrop = composeScalars(raw["cap_drop"])
	svc.CapAdd = composeScalars(raw["cap_add"])
	svc.SecurityOpt = composeScalars(raw["security_opt"])
	svc.Privileged = raw["privileged"]
	return svc
}

// composeUnconfinedOpts are the security_opt prefixes that switch off a layer
// of the container's confinement, each in Docker's `:` and `=` spellings, with
// what the entry undoes.
var composeUnconfinedOpts = []struct {
	// prefix is how an offending entry begins.
	prefix string
	// undoes says what the entry switches off.
	undoes string
}{
	{"seccomp:unconfined", "runs without the seccomp syscall filter"},
	{"seccomp=unconfined", "runs without the seccomp syscall filter"},
	{"apparmor:unconfined", "runs without an AppArmor profile"},
	{"apparmor=unconfined", "runs without an AppArmor profile"},
	{"label:disable", "turns off SELinux labelling"},
	{"label=disable", "turns off SELinux labelling"},
	{"systempaths:unconfined", "unmasks the kernel paths under /proc and /sys"},
	{"systempaths=unconfined", "unmasks the kernel paths under /proc and /sys"},
}

// composeSecurityOptProblems returns why the security_opt entries opts fail
// scenario 11, one message per offending entry plus one if no-new-privileges
// is not set to true, and nil if they pass.
func composeSecurityOptProblems(opts []string) []string {
	var problems []string
	if !slices.ContainsFunc(opts, func(opt string) bool {
		return opt == "no-new-privileges" || opt == "no-new-privileges:true" || opt == "no-new-privileges=true"
	}) {
		problems = append(problems, fmt.Sprintf("security_opt = %q, want no-new-privileges:true (or the bare "+
			"no-new-privileges Docker reads as true) so no child can regain privileges through a setuid binary", opts))
	}
	for _, opt := range opts {
		if opt == "no-new-privileges:false" || opt == "no-new-privileges=false" {
			problems = append(problems, fmt.Sprintf("security_opt has %q, which lets a child regain privileges "+
				"through a setuid binary or file capabilities; want only no-new-privileges:true", opt))
		}
		for _, bad := range composeUnconfinedOpts {
			if strings.HasPrefix(opt, bad.prefix) {
				problems = append(problems, fmt.Sprintf("security_opt has %q, so the container %s; the root "+
					"server must keep Docker's default confinement on top of cap_drop (issue #897)", opt, bad.undoes))
			}
		}
	}
	return problems
}

// composePrivilegedProblem returns why the service's `privileged` node fails
// scenario 12, or "" if it is absent or false. A value that does not decode as
// a bool is a problem too, since Compose would reject or misread it.
func composePrivilegedProblem(node yaml.Node) string {
	if node.IsZero() {
		return ""
	}
	var on bool
	if err := node.Decode(&on); err != nil {
		return fmt.Sprintf("privileged = %q is not a bool (%v); want it absent or false", node.Value, err)
	}
	if on {
		return fmt.Sprintf("privileged = %q, want it absent or false: privileged grants every capability and "+
			"lifts seccomp and AppArmor whatever cap_drop says, silently undoing issue #897", node.Value)
	}
	return ""
}

// composeScalars returns the value of every entry of the sequence node, nil
// for a missing key, whose zero node has no entries.
func composeScalars(node yaml.Node) []string {
	var out []string
	for _, entry := range node.Content {
		out = append(out, entry.Value)
	}
	return out
}

// composeCapName normalises a capability as Compose accepts it, `chown`,
// `CHOWN` or `CAP_CHOWN` alike, to its upper-case name without the CAP_
// prefix.
func composeCapName(name string) string {
	return strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(name)), "CAP_")
}

// composeCapNames normalises every capability in names with composeCapName,
// then sorts and deduplicates them.
func composeCapNames(names []string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		out = append(out, composeCapName(name))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// composeBuildContext returns the context of a `build` given as a bare string
// or as a mapping with `context`, which Compose defaults to ".".
func composeBuildContext(t *testing.T, node yaml.Node) string {
	t.Helper()

	if node.Kind == yaml.ScalarNode {
		return node.Value
	}
	var build struct {
		// Context is the build context directory.
		Context string `yaml:"context"`
	}
	if err := node.Decode(&build); err != nil {
		t.Fatalf("decode build: %v", err)
	}
	if build.Context == "" {
		return "."
	}
	return build.Context
}

// composeContainerPort returns the container side of one `ports` entry: the
// last colon-separated field of the short form without its `/protocol`, or the
// long form's `target`.
func composeContainerPort(t *testing.T, node *yaml.Node) string {
	t.Helper()

	if node.Kind == yaml.ScalarNode {
		fields := strings.Split(node.Value, ":")
		port, _, _ := strings.Cut(fields[len(fields)-1], "/")
		return port
	}
	var long struct {
		// Target is the container port.
		Target int `yaml:"target"`
	}
	if err := node.Decode(&long); err != nil {
		t.Fatalf("decode port %v: %v", node.Value, err)
	}
	return strconv.Itoa(long.Target)
}

// composeParseMount normalises one `volumes` entry. A short-form source that
// is an interpolation runs past its closing brace to the next colon, so a
// `:?message` inside it is not mistaken for the source/target separator.
func composeParseMount(t *testing.T, node *yaml.Node) composeMount {
	t.Helper()

	if node.Kind != yaml.ScalarNode {
		var long struct {
			// Source is the mounted host path or volume name.
			Source string `yaml:"source"`
			// Target is the path inside the container.
			Target string `yaml:"target"`
			// ReadOnly makes the mount read-only.
			ReadOnly bool `yaml:"read_only"`
		}
		if err := node.Decode(&long); err != nil {
			t.Fatalf("decode volume: %v", err)
		}
		return composeMount{Source: long.Source, Target: long.Target, ReadOnly: long.ReadOnly}
	}

	spec := node.Value
	var source, rest string
	switch {
	case strings.HasPrefix(spec, "${"):
		end := strings.Index(spec, "}")
		if end < 0 {
			return composeMount{Source: spec}
		}
		// The source goes on past the brace up to the next colon, so a
		// `${VAR}/sub` source keeps its suffix.
		suffix, after, _ := strings.Cut(spec[end+1:], ":")
		source, rest = spec[:end+1]+suffix, after
	case strings.Contains(spec, ":"):
		source, rest, _ = strings.Cut(spec, ":")
	default:
		return composeMount{Target: spec}
	}
	target, mode, _ := strings.Cut(rest, ":")
	return composeMount{Source: source, Target: target, ReadOnly: slices.Contains(strings.Split(mode, ","), "ro")}
}

// composeParseEnv reads `environment` in either the list form (`KEY=value`,
// or a bare `KEY` for a pass-through) or the map form (a null value for a
// pass-through).
func composeParseEnv(t *testing.T, node yaml.Node) map[string]composeEnvValue {
	t.Helper()

	env := map[string]composeEnvValue{}
	switch node.Kind {
	case yaml.SequenceNode:
		for _, entry := range node.Content {
			key, value, ok := strings.Cut(entry.Value, "=")
			env[key] = composeEnvValue{Value: value, HasValue: ok}
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, value := node.Content[i], node.Content[i+1]
			// yaml/v3 tags `KEY:`, `KEY: null` and `KEY: ~` alike as !!null, the
			// pass-through; `KEY: ""` is a !!str and so a literal empty value.
			env[key.Value] = composeEnvValue{Value: value.Value, HasValue: value.Tag != "!!null"}
		}
	default:
		t.Fatalf("environment is neither a list nor a map: %q", node.Value)
	}
	return env
}

// composeUnder reports whether the container path p equals dir or sits below
// it.
func composeUnder(p, dir string) bool {
	p, dir = path.Clean(p), path.Clean(dir)
	return p == dir || strings.HasPrefix(p, dir+"/")
}

// composeLibraryMount returns the mount whose source interpolates
// MEDIAPLAYER_LIBRARY, failing the test if there is none.
func composeLibraryMount(t *testing.T, svc composeService) composeMount {
	t.Helper()

	for _, mount := range svc.Mounts {
		if strings.HasPrefix(mount.Source, composeLibraryVar) {
			return mount
		}
	}
	t.Fatalf("no volume's source begins with %s; mounts = %+v", composeLibraryVar, svc.Mounts)
	return composeMount{}
}

// composeConfigMount returns the mount whose target is MEDIAPLAYER_CONFIG's
// value, failing the test if the variable or the mount is missing.
func composeConfigMount(t *testing.T, svc composeService) composeMount {
	t.Helper()

	cfg, ok := svc.Env[config.EnvConfig]
	if !ok || !cfg.HasValue || cfg.Value == "" {
		t.Fatalf("environment %s = %+v (set: %t), want the path of the mounted config file",
			config.EnvConfig, cfg, ok)
	}
	for _, mount := range svc.Mounts {
		if mount.Target == cfg.Value {
			return mount
		}
	}
	t.Fatalf("no volume targets %s=%q; mounts = %+v", config.EnvConfig, cfg.Value, svc.Mounts)
	return composeMount{}
}

// composeCheck is one named subtest of the compose tests: a property of the
// compose service or of the config it mounts.
type composeCheck struct {
	// name is the subtest name.
	name string
	// check fails the subtest if the property does not hold.
	check func(t *testing.T)
}

// TestComposeRunsTheDevImage pins scenarios 1 to 7 and 9 to 12: the service
// runs the dev image built from the assembled context, publishes 8080, keeps
// its state in a named volume, reads the library and its config read-only,
// takes the admin token from the host shell, starts as root, drops every
// capability but SETUID, SETGID and KILL, sets no-new-privileges without
// unconfining seccomp, AppArmor or SELinux, and is not privileged.
func TestComposeRunsTheDevImage(t *testing.T) {
	t.Parallel()

	svc := loadComposeService(t)
	root := filepath.Dir(svc.DeployDir)

	// The port and the data directory are the image's, read from its ENV so a
	// Dockerfile change that image_test.go follows cannot leave this file behind.
	imageVars := imageEnv(dockerfileInstructions(string(readImageFile(t, "Dockerfile"))))
	_, httpPort, _ := net.SplitHostPort(imageVars["MEDIAPLAYER_HTTP_ADDR"])
	dataDir := imageVars["MEDIAPLAYER_DATA_DIR"]
	if httpPort == "" || dataDir == "" {
		t.Fatalf("deploy/image/Dockerfile ENV gives MEDIAPLAYER_HTTP_ADDR port %q, MEDIAPLAYER_DATA_DIR %q; want both",
			httpPort, dataDir)
	}

	tests := []composeCheck{
		{name: "image is mediaplayer:dev", check: func(t *testing.T) {
			if svc.Image != "mediaplayer:dev" {
				t.Errorf("image = %q, want mediaplayer:dev", svc.Image)
			}
		}},
		{name: "build context is bin/image", check: func(t *testing.T) {
			if svc.BuildContext == "" {
				t.Fatalf("service has no build context; want ../bin/image, which make image-context assembles")
			}
			got := filepath.Join(svc.DeployDir, filepath.FromSlash(svc.BuildContext))
			if want := filepath.Join(root, "bin", "image"); got != want {
				t.Errorf("build context %q resolves to %s, want %s", svc.BuildContext, got, want)
			}
		}},
		{name: "publishes the container port MEDIAPLAYER_HTTP_ADDR listens on", check: func(t *testing.T) {
			if !slices.Contains(svc.ContainerPorts, httpPort) {
				t.Errorf("container ports = %q, want %s among them, where MEDIAPLAYER_HTTP_ADDR listens",
					svc.ContainerPorts, httpPort)
			}
		}},
		{name: "a declared named volume mounts at MEDIAPLAYER_DATA_DIR", check: func(t *testing.T) {
			for _, mount := range svc.Mounts {
				if path.Clean(mount.Target) != dataDir {
					continue
				}
				if mount.Source == "" || strings.ContainsAny(mount.Source[:1], "/.~$") {
					t.Fatalf("%s is mounted from %q, want a named volume so the index survives the container",
						dataDir, mount.Source)
				}
				if !slices.Contains(svc.NamedVolumes, mount.Source) {
					t.Errorf("%s's volume %q is not declared under top-level volumes (declared: %q)",
						dataDir, mount.Source, svc.NamedVolumes)
				}
				return
			}
			t.Errorf("no volume mounts at %s; mounts = %+v", dataDir, svc.Mounts)
		}},
		{name: "the library mounts read-only outside /data and /config", check: func(t *testing.T) {
			mount := composeLibraryMount(t, svc)
			if !mount.ReadOnly {
				t.Errorf("library mount %+v is writable, want :ro; the server never writes to the library", mount)
			}
			if mount.Target == "" || composeUnder(mount.Target, "/data") || composeUnder(mount.Target, "/config") {
				t.Errorf("library mount target = %q, want a path outside /data and /config", mount.Target)
			}
		}},
		{name: "MEDIAPLAYER_CONFIG names a read-only mount of a file in deploy", check: func(t *testing.T) {
			mount := composeConfigMount(t, svc)
			if !mount.ReadOnly {
				t.Errorf("config mount %+v is writable, want :ro", mount)
			}
			if !strings.HasPrefix(mount.Source, "./") {
				t.Fatalf("config mount source = %q, want a ./ path relative to deploy/", mount.Source)
			}
			info, err := os.Stat(filepath.Join(svc.DeployDir, filepath.FromSlash(mount.Source)))
			if err != nil || !info.Mode().IsRegular() {
				t.Errorf("config mount source %q is not a regular file under deploy/: %v", mount.Source, err)
			}
		}},
		{name: "MEDIAPLAYER_ADMIN_TOKEN passes through from the host", check: func(t *testing.T) {
			got, ok := svc.Env["MEDIAPLAYER_ADMIN_TOKEN"]
			if !ok {
				t.Fatalf("environment has no MEDIAPLAYER_ADMIN_TOKEN; want it passed through from the host shell")
			}
			if got.HasValue {
				t.Errorf("environment sets MEDIAPLAYER_ADMIN_TOKEN to a literal value, want a bare pass-through; "+
					"a token never belongs in a committed file (value length %d)", len(got.Value))
			}
		}},
		{name: "no user key", check: func(t *testing.T) {
			if slices.Contains(svc.Keys, "user") {
				t.Errorf("service sets user:, want none; the server starts as root to drop its media children " +
					"to uid 2001 (ADR 0033)")
			}
		}},
		{name: "drops every capability", check: func(t *testing.T) {
			if !slices.Contains(composeCapNames(svc.CapDrop), "ALL") {
				t.Errorf("cap_drop = %q, want ALL among them; the server runs as root and must hold only "+
					"the capabilities cap_add gives back (issue #897)", svc.CapDrop)
			}
		}},
		{name: "adds back only SETUID, SETGID and KILL", check: func(t *testing.T) {
			// Kept sorted: composeCapNames sorts and deduplicates before slices.Equal compares.
			want := []string{"KILL", "SETGID", "SETUID"}
			if got := composeCapNames(svc.CapAdd); !slices.Equal(got, want) {
				t.Errorf("cap_add = %q (normalised %q), want exactly %q: SETUID and SETGID let the root server "+
					"start each ffprobe/ffmpeg child as uid 2001 with no supplementary groups (ADR 0033, the "+
					"Credential in internal/media childCmd); KILL lets it SIGKILL the uid-2001 child's process "+
					"group (#779), since root signalling another uid needs CAP_KILL; the memlimit trampoline "+
					"only lowers RLIMIT_AS and needs nothing", svc.CapAdd, got, want)
			}
		}},
		{name: "sets no-new-privileges and weakens no confinement", check: func(t *testing.T) {
			for _, problem := range composeSecurityOptProblems(svc.SecurityOpt) {
				t.Error(problem)
			}
		}},
		{name: "not privileged", check: func(t *testing.T) {
			if problem := composePrivilegedProblem(svc.Privileged); problem != "" {
				t.Error(problem)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.check)
	}
}

// TestComposeConfigLoads pins scenario 8: the config file the Compose service
// mounts is one the server accepts, and every library it declares is inside
// the library mount, so a fresh `docker compose up` scans what was mounted.
func TestComposeConfigLoads(t *testing.T) {
	t.Parallel()

	svc := loadComposeService(t)
	library := composeLibraryMount(t, svc)
	source := composeConfigMount(t, svc).Source
	file := filepath.Join(svc.DeployDir, filepath.FromSlash(source))

	noEnv := func(string) (string, bool) { return "", false }
	cfg, err := config.Load([]string{"--config", file}, noEnv, io.Discard)
	if err != nil {
		t.Fatalf("config.Load(--config %s) = %v, want the mounted config accepted", source, err)
	}

	tests := []composeCheck{
		{name: "declares at least one library", check: func(t *testing.T) {
			if len(cfg.Libraries) == 0 {
				t.Errorf("%s declares no libraries; a scan would index nothing", source)
			}
		}},
		{name: "every library sits under the library mount", check: func(t *testing.T) {
			for _, lib := range cfg.Libraries {
				if !composeUnder(lib.Path, library.Target) {
					t.Errorf("library %q has path %q, want it at or under the library mount %q",
						lib.Name, lib.Path, library.Target)
				}
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.check)
	}
}

// TestComposeSecurityOptProblems pins scenario 13: the verdict scenario 11
// applies passes the safe security_opt lists and reports each entry that
// unsets no-new-privileges or unconfines seccomp, AppArmor or SELinux, so a
// bad Compose file is caught without one being written.
func TestComposeSecurityOptProblems(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// opts is the security_opt list judged.
		opts []string
		// want are the entries the problems must name, one problem each; the
		// empty string stands for the missing-no-new-privileges problem.
		want []string
	}{
		{name: "no-new-privileges:true passes", opts: []string{"no-new-privileges:true"}},
		{name: "bare no-new-privileges passes", opts: []string{"no-new-privileges"}},
		{name: "no-new-privileges=true passes", opts: []string{"no-new-privileges=true"}},
		{name: "systempaths=unconfined fails",
			opts: []string{"no-new-privileges:true", "systempaths=unconfined"}, want: []string{"systempaths=unconfined"}},
		{name: "an unrelated option beside it passes",
			opts: []string{"no-new-privileges:true", "seccomp:/etc/docker/seccomp.json"}},
		{name: "no entries lacks no-new-privileges", opts: nil, want: []string{""}},
		{name: "no-new-privileges:false alone fails twice",
			opts: []string{"no-new-privileges:false"}, want: []string{"", "no-new-privileges:false"}},
		{name: "no-new-privileges:false beside true fails",
			opts: []string{"no-new-privileges:true", "no-new-privileges:false"}, want: []string{"no-new-privileges:false"}},
		{name: "no-new-privileges=false beside true fails",
			opts: []string{"no-new-privileges:true", "no-new-privileges=false"}, want: []string{"no-new-privileges=false"}},
		{name: "seccomp:unconfined fails",
			opts: []string{"no-new-privileges:true", "seccomp:unconfined"}, want: []string{"seccomp:unconfined"}},
		{name: "seccomp=unconfined fails",
			opts: []string{"no-new-privileges:true", "seccomp=unconfined"}, want: []string{"seccomp=unconfined"}},
		{name: "apparmor:unconfined fails",
			opts: []string{"no-new-privileges:true", "apparmor:unconfined"}, want: []string{"apparmor:unconfined"}},
		{name: "apparmor=unconfined fails",
			opts: []string{"no-new-privileges:true", "apparmor=unconfined"}, want: []string{"apparmor=unconfined"}},
		{name: "label:disable fails",
			opts: []string{"no-new-privileges:true", "label:disable"}, want: []string{"label:disable"}},
		{name: "label=disable fails",
			opts: []string{"no-new-privileges:true", "label=disable"}, want: []string{"label=disable"}},
		{name: "every offender is reported",
			opts: []string{"no-new-privileges", "seccomp=unconfined", "apparmor:unconfined", "label:disable"},
			want: []string{"seccomp=unconfined", "apparmor:unconfined", "label:disable"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Attributes: the number of problems, and the entry each one quotes.
			got := composeSecurityOptProblems(tt.opts)
			if len(got) != len(tt.want) {
				t.Fatalf("composeSecurityOptProblems(%q) = %d problems %q, want %d", tt.opts, len(got), got, len(tt.want))
			}
			for i, entry := range tt.want {
				if entry == "" {
					if !strings.Contains(got[i], "want no-new-privileges:true") {
						t.Errorf("problem %d = %q, want the missing no-new-privileges problem", i, got[i])
					}
					continue
				}
				if !strings.Contains(got[i], strconv.Quote(entry)) {
					t.Errorf("problem %d = %q, want it to name %q", i, got[i], entry)
				}
			}
		})
	}
}

// TestComposePrivilegedProblem pins scenario 14: the verdict scenario 12
// applies passes an absent or false `privileged` and fails one that is true
// or not a bool, each node parsed from YAML as the Compose file's would be.
func TestComposePrivilegedProblem(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// service is the YAML of a service mapping holding the key, if any.
		service string
		// want is text the problem must contain, "" for no problem.
		want string
	}{
		{name: "absent passes", service: "image: mediaplayer:dev\n"},
		{name: "false passes", service: "privileged: false\n"},
		{name: "true fails", service: "privileged: true\n", want: "lifts seccomp and AppArmor"},
		{name: "yes fails, decoded as true", service: "privileged: yes\n", want: "lifts seccomp and AppArmor"},
		{name: "a quoted string fails as not a bool", service: "privileged: \"on please\"\n", want: "is not a bool"},
		{name: "a mapping fails as not a bool", service: "privileged:\n  enabled: true\n", want: "is not a bool"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var raw map[string]yaml.Node
			if err := yaml.Unmarshal([]byte(tt.service), &raw); err != nil {
				t.Fatalf("parse %q: %v", tt.service, err)
			}
			// Attribute: the problem composePrivilegedProblem returns, if any.
			got := composePrivilegedProblem(raw["privileged"])
			if tt.want == "" && got != "" {
				t.Errorf("composePrivilegedProblem(%q) = %q, want no problem", tt.service, got)
			}
			if tt.want != "" && !strings.Contains(got, tt.want) {
				t.Errorf("composePrivilegedProblem(%q) = %q, want a problem containing %q", tt.service, got, tt.want)
			}
		})
	}
}
