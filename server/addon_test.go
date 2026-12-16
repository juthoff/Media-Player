// Tests for the Home Assistant add-on under deploy/addon/ (issue #712) — the
// package the Supervisor installs and runs on the Raspberry Pi, and so the way
// the server is actually deployed (ADR 0002).
//
// Placement note, same as ci_workflow_test.go's: this sits at the server
// module's root rather than in an internal package because its subject is a
// set of repository-level deployment files, not server behaviour, and the
// server module is the only Go module `make test` runs. It reaches outside the
// module for the files under test through makefileRoot, which skips (loudly)
// if the module was extracted without the surrounding repository. Once the
// repository root is found, a missing add-on file is a failure, not a skip.
//
// The manifest is parsed with go.yaml.in/yaml/v3. The options translation is
// exercised end to end: the add-on's jq program turns a fixture options.json
// into a configuration document, and config.Load — the server's own loader,
// with its unknown-key refusal and its validation — reads that document back.
//
// Scenarios:
//  1. Manifest — checks: `arch` is exactly [aarch64]; `ports` maps `8080/tcp`
//     to 8080; `ingress` is true and `ingress_port` is 8080, so Home
//     Assistant's Ingress proxy reaches the same listener the published port
//     does (#762); `init` is present and false; `panel_admin` is present and
//     false, so the sidebar entry, and with it the approval page, is shown to
//     every Home Assistant user of the household, not only administrators (#5);
//     every `map` entry is read-only and the list holds media:ro and share:ro;
//     no `backup_exclude` entry names stream-signing.key; `watchdog` is a
//     string containing `[PORT:8080]` and ending in `/healthz`; `watchdog`
//     starts with `http://[HOST]:`, so the Supervisor puts the container's IP
//     literal there, which ADR 0017's Host check accepts without configuration
//     (a hostname could draw 421 and a restart loop, #591); `slug`, `name`,
//     `version` and `description` are non-empty strings; `image` is exactly
//     `ghcr.io/juthoff/{arch}-addon-mediaplayer`, the package the publish
//     workflow pushes, so the Supervisor pulls instead of building (#776)
//  2. Options schema — checks: every `options` key is declared in `schema`;
//     `schema.libraries` is a one-element list of a map with name, type and
//     path, whose type is `list(movie|series)`; `schema.admin_token` is
//     `password`; `schema.allowed_hosts`, `schema.trusted_proxies` and
//     `schema.trusted_hops` are `[str]` or `[str?]`; `schema.log_level` is
//     `list(debug|info|warn|error)?`; every other setting config accepts and
//     the add-on does not fix is offered (#44): `schema.log_format` is
//     `list(text|json)?`, `schema.max_connections`,
//     `schema.max_connections_per_address`,
//     `schema.max_connections_per_address_group` and `schema.memory_limit_mib`
//     are `int(0,)?`, `schema.stream_lifetime` and `schema.stream_idle_timeout`
//     are `str?`, `schema.signing_key` is `password?`,
//     `schema.scan_schedule` is
//     `match(^(off|([01]?[0-9]|2[0-3]):[0-5][0-9])$)?` (#44, the daily
//     rescan) and `schema.libraries[0].bare_season_folders` is `bool?`; no
//     `numbering_overrides` key is declared at the top level of `schema` or in
//     any `schema.libraries` entry, since overrides are deliberately not
//     offered (#918); the `options`
//     defaults are an empty
//     libraries list, an empty admin_token, an empty allowed_hosts list, a
//     log_level that is absent or a valid level, none of the nine #44 keys
//     nor scan_schedule (absent is the server's default), a trusted_proxies
//     list of
//     exactly the Ingress proxy, 172.30.32.2, and a trusted_hops list of exactly
//     the bridge gateway, 172.30.32.1 (#765), with no entry in either a CIDR
//     prefix, so the default never trusts the whole hassio network (#762);
//     and no key of `options` or `schema` names an identity proxy, since the
//     add-on fixes that list rather than offering it (#1584)
//  3. Options translation, skipped without jq — checks, for a full options
//     file, a minimal one, log_level set to "" and to null, and a library
//     entry carrying an extra key: config.Load accepts the jq output (so an
//     extra library key is dropped, not passed to the unknown-key refusal),
//     and the loaded Config's Libraries (name, type, path), Data.Dir (/data),
//     HTTP.Addr (:8080), Admin.Token, HTTP.AllowedHosts, HTTP.TrustedProxies,
//     HTTP.TrustedHops and Log.Level are the ones the options asked for; a
//     non-empty trusted_proxies list appears in the jq output as
//     http.trustedProxies (#762), and a non-empty trusted_hops list as
//     http.trustedHops (#765); an empty optional option, trusted_hops
//     included, is omitted from the output so its default applies; the #44
//     options reach Log.Format, HTTP.MaxConnections,
//     HTTP.MaxConnectionsPerAddress, HTTP.MaxConnectionsPerAddressGroup,
//     Streaming.Lifetime, Streaming.IdleTimeout, Runtime.MemoryLimitMiB,
//     Streaming.SigningKey and Libraries[i].BareSeasonFolders; scan_schedule
//     reaches Scan.Schedule as scan.schedule, "04:30" and "off" alike, and
//     Scan.Schedule is the server's 03:00 wherever it is unset, empty or
//     null; a cap or memory
//     limit of 0 is written (it means "no cap"), while an empty or null string
//     option and a null number are omitted, scan_schedule included (an empty
//     scan.schedule in the file would mean off), and libraries[i].bareSeasonFolders
//     is written only when true; a section with only some options set
//     (log_format without log_level, stream_idle_timeout alone, beside a set
//     admin_token) carries just those, and a section with none set (admin,
//     log, streaming, scan) is left out whole; and for
//     every case Runtime.ChildUID and Runtime.ChildGID are 2001, the
//     mediachild account's ids, whatever the options say (#717), and
//     Runtime.ChildUIDCount is 4, the range of child uids (#1153); and for
//     every case, trusted_proxies emptied or naming another address included,
//     the jq output's http.identityProxies is exactly ["172.30.32.2"], the
//     Supervisor's Ingress proxy, and HTTP.IdentityProxies loads as that one
//     address (#1584)
//  4. Dockerfile — checks: the only FROM is the multi-arch Debian trixie Home
//     Assistant base, pinned by its exact index digest (#716, #1434); some RUN
//     installs ffmpeg and jq with apt-get, and no apt-get install names an
//     ffmpeg with a version, release or architecture suffix or picks a target
//     release, so ffmpeg floats within trixie on purpose (#716, README.md
//     "The ffmpeg build"); some RUN checks the ffmpeg build for the cc_dec and
//     lavfi pieces at build time; some RUN creates the mediachild system group
//     with `groupadd --system --gid 2001 mediachild` and some RUN the user with
//     `useradd --system --uid 2001 --gid 2001 --no-create-home --shell
//     /usr/sbin/nologin mediachild`, the identity ffprobe and ffmpeg drop to
//     (#717);
//     the image builds from the add-on folder itself as a flat context (#714),
//     so COPYs take mediaserver-linux-arm64 to /usr/bin/mediaserver, run.sh to
//     /run.sh and options-to-config.jq to
//     /usr/share/mediaserver/options-to-config.jq; every COPY/ADD source is a
//     bare name (no `/`, not `..`), and every source but the binary, which
//     `make addon-context` adds, is a file in deploy/addon/; no
//     Dockerfile.dockerignore remains in deploy/addon/, since a root-context
//     allowlist would exclude everything from the flat one; no chmod (RUN chmod or
//     COPY --chmod) sets a setuid, setgid or sticky bit; every COPY sets its
//     mode with --chmod and there is no ADD, since either could bring a source
//     file's setuid bit back after the strip (#960); the last RUN strips
//     every setuid and setgid bit image-wide (`find / -xdev -type f -perm
//     /6000 -exec chmod a-s {} +`) and fails the build if any file with mode
//     /6000 remains (`find / -xdev -type f -perm /6000 -print -exec false
//     {} +`, which also fails on a find error), so no
//     later RUN can bring one back (#778); the last CMD runs /run.sh
//  5. run.sh — checks: the first line is `#!/bin/sh`; the script contains
//     `set -eu`, `umask 077` and `set -C` (noclobber, so the config file is
//     created exclusively rather than written through whatever reappears at
//     its path); it reads /data/options.json through
//     options-to-config.jq; its `jq -f` program path is where the Dockerfile
//     copies options-to-config.jq; it assigns MEDIAPLAYER_CONFIG; the jq
//     redirect target equals the MEDIAPLAYER_CONFIG value; an `rm -f` line
//     removes that same path before the jq line writes it, so a leftover file
//     never keeps a wider mode than the umask gives; its last command line is
//     an `exec` of mediaserver; it never mentions MEDIAPLAYER_ADMIN_TOKEN,
//     since the token travels in the configuration file rather than the
//     environment; it sets its own PATH rather than trusting one inherited
//     from the base image or s6 (#345): an `export PATH=<value>` line exists
//     and its value is exactly /usr/bin:/bin, that line comes before the
//     `rm -f` line and the jq line, the first commands resolved through PATH,
//     every `:`-separated entry of the value is non-empty (an empty entry
//     means the current directory) and starts with `/`, and it is the only
//     non-comment line that assigns PATH (`export PATH=`, a bare `PATH=` or a
//     `PATH=… cmd` prefix), so no later line re-widens it
//  6. make addon-context, skipped without make — checks: the recipe `make -n`
//     prints has a cp into bin/addon/, and the base names it copies include
//     every Dockerfile COPY/ADD source, the binary included, plus Dockerfile,
//     which the Supervisor reads from the same folder (#773); config.yaml is
//     not among them but is placed by a printed sub-make of the
//     `addon-manifest` target (a line with an `addon-manifest` field), so the
//     local folder never carries the manifest's `image` key (#776)
//  7. make addon-manifest, skipped without make — checks: `make
//     BIN_DIR=<temp dir> addon-manifest` succeeds; the deployed manifest has
//     at least one line starting with `image:`; <temp dir>/addon/config.yaml
//     equals deploy/addon/config.yaml line for line with every line starting
//     with `image:` removed, still holds the `version:` line and holds no line
//     starting with `image:`, so a locally pushed add-on is built on the host
//     rather than pulled from ghcr.io (#776)
//  8. make addon-push-release, skipped without make — checks: `make -n
//     addon-push-release HOST=h` prints a line whose fields are exactly
//     `deploy/addon/push.sh --release h 22`; without HOST (none inherited from
//     the environment either) the target exits non-zero and its output names
//     HOST (#956)
//  9. push.sh --release h 22, skipped without sh, with logging stand-ins for
//     ssh, scp, make and go first on PATH — checks: the exit status is 0; scp
//     runs exactly once, its only source (options -O, -o X and -P X and the
//     final target aside) is deploy/addon/config.yaml, which has a line
//     starting with `image:`, and its target is h:/addons/mediaplayer/; exactly
//     one ssh call carries `rm -f`, and its
//     remote command names /addons/mediaplayer/Dockerfile, run.sh,
//     options-to-config.jq and mediaserver-linux-arm64, which a local push
//     left there; neither make nor go is called, so a release push builds
//     nothing (#956)
//  10. push.sh with --release beside --measure, in either order, an unknown
//     flag, --release with no host, --release before a host starting with `-`
//     (such as -oProxyCommand=x), or --release with more than a host and a
//     port, skipped without sh, with the same stand-ins — checks: the exit
//     status is 2, stderr contains `usage:`, and no stand-in is called (#956)
//  11. make addon-push, make addon-push-measure and make addon-push-release,
//     each without HOST (none inherited from the environment either), skipped
//     without make, with logging stand-ins for ssh, scp and go first on PATH —
//     checks: the exit is non-zero, the combined output names HOST and the
//     target, and no stand-in is called (#1073)
//  12. make addon-image, on its own and through addon-publish's sub-make,
//     skipped without make — checks: the recipe `make -n` prints has exactly
//     one line starting with `docker build`; its `--platform`, in either
//     spelling, is exactly linux/arm64, since the base is multi-arch (#1434)
//     and that flag alone selects arm64 on an amd64 runner; and its context
//     operand ends in /bin/addon (#1582)
package server_test

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/juthoff/Media-Player/server/internal/config"
	"github.com/juthoff/Media-Player/server/internal/library"
)

// addonDir is the add-on's directory, relative to the repository root
// makefileRoot finds.
const addonDir = "deploy/addon"

// addonLogLevels are the level names the options form offers, in the order
// schema.log_level lists them.
var addonLogLevels = []string{"debug", "info", "warn", "error"}

// addonDefaultedOptions are the top-level options issue #44 adds, each of
// which the `options` block leaves out so the server's own default applies.
var addonDefaultedOptions = []string{
	"log_format",
	"max_connections",
	"max_connections_per_address",
	"max_connections_per_address_group",
	"stream_lifetime",
	"stream_idle_timeout",
	"memory_limit_mib",
	"signing_key",
	// scan_schedule absent is the server's nightly 03:00 (#44).
	"scan_schedule",
	// bare_season_folders is per library, so it has no top-level default to
	// leave out; the empty libraries default covers it.
}

// addonFilePath returns the absolute path of name inside the add-on directory.
func addonFilePath(t *testing.T, name string) string {
	t.Helper()

	return filepath.Join(makefileRoot(t), filepath.FromSlash(addonDir), name)
}

// readAddonFile reads name from the add-on directory, failing the test if it
// is missing: issue #712 is what puts it there.
func readAddonFile(t *testing.T, name string) []byte {
	t.Helper()

	return []byte(readRepoFile(t, addonDir+"/"+name, "issue #712 needs it there"))
}

// loadAddonManifest parses the add-on's config.yaml into a string-keyed map,
// failing the test if it is missing or is not a YAML mapping.
func loadAddonManifest(t *testing.T) map[string]any {
	t.Helper()

	var manifest map[string]any
	if err := yaml.Unmarshal(readAddonFile(t, "config.yaml"), &manifest); err != nil {
		t.Fatalf("parse %s/config.yaml: %v", addonDir, err)
	}
	if manifest == nil {
		t.Fatalf("%s/config.yaml is empty", addonDir)
	}
	return manifest
}

// addonMapping returns manifest[key] as a string-keyed map, failing the test
// if it is absent or not a mapping.
func addonMapping(t *testing.T, manifest map[string]any, key string) map[string]any {
	t.Helper()

	m, ok := manifest[key].(map[string]any)
	if !ok {
		t.Fatalf("config.yaml: %s is %T (%v), want a mapping", key, manifest[key], manifest[key])
	}
	return m
}

// addonMapEntry renders one `map` entry of the manifest as `<folder>:<mode>`,
// accepting both the string form (`media:ro`) and the object form
// ({type: media, read_only: true}); an object entry counts as read-only only
// when it says so explicitly. ok is false for any other shape.
func addonMapEntry(entry any) (string, bool) {
	switch v := entry.(type) {
	case string:
		return v, true
	case map[string]any:
		folder, ok := v["type"].(string)
		if !ok {
			return "", false
		}
		if readOnly, _ := v["read_only"].(bool); readOnly {
			return folder + ":ro", true
		}
		return folder + ":rw", true
	default:
		return "", false
	}
}

// TestAddonManifestDeclaresThePiDeployment pins scenario 1: the manifest
// describes an arm64-only add-on, reached both directly and through Ingress,
// read-only-mounted, whose
// health the Supervisor watches through /healthz.
func TestAddonManifestDeclaresThePiDeployment(t *testing.T) {
	t.Parallel()

	manifest := loadAddonManifest(t)

	t.Run("arch is aarch64 only", func(t *testing.T) {
		arch, ok := manifest["arch"].([]any)
		if !ok || len(arch) != 1 || arch[0] != "aarch64" {
			t.Errorf("arch = %v, want exactly [aarch64]; the binary is built for linux/arm64 alone", manifest["arch"])
		}
	})

	t.Run("port 8080 is published", func(t *testing.T) {
		ports := addonMapping(t, manifest, "ports")
		value, ok := ports["8080/tcp"]
		if !ok {
			t.Fatalf("ports = %v, want a 8080/tcp key", ports)
		}
		if got := fmt.Sprint(value); got != "8080" {
			t.Errorf("ports[8080/tcp] = %q, want 8080", got)
		}
	})

	t.Run("ingress is on", func(t *testing.T) {
		if value, ok := manifest["ingress"]; !ok || value != true {
			t.Errorf("ingress = %v (present: %v), want true; #762 serves the PWA through Home Assistant's "+
				"Ingress proxy", value, ok)
		}
	})

	t.Run("ingress_port is 8080", func(t *testing.T) {
		value, ok := manifest["ingress_port"]
		if got := fmt.Sprint(value); !ok || got != "8080" {
			t.Errorf("ingress_port = %v (present: %v), want 8080, the port the server listens on", value, ok)
		}
	})

	t.Run("init is false", func(t *testing.T) {
		value, ok := manifest["init"]
		if !ok || value != false {
			t.Errorf("init = %v (present: %v), want false; run.sh is the container's own entrypoint", value, ok)
		}
	})

	t.Run("panel_admin is false", func(t *testing.T) {
		value, ok := manifest["panel_admin"]
		if !ok || value != false {
			t.Errorf("panel_admin = %v (present: %v), want false; every household member approves "+
				"devices from the sidebar, not only Home Assistant administrators (#5)", value, ok)
		}
	})

	t.Run("map entries are read-only", func(t *testing.T) {
		entries, ok := manifest["map"].([]any)
		if !ok {
			t.Fatalf("map = %v (%T), want a list", manifest["map"], manifest["map"])
		}
		var rendered []string
		for i, entry := range entries {
			value, ok := addonMapEntry(entry)
			if !ok {
				t.Errorf("map[%d] = %v (%T), want a string such as media:ro", i, entry, entry)
				continue
			}
			if !strings.HasSuffix(value, ":ro") {
				t.Errorf("map[%d] = %q, want it read-only (:ro); the server never writes to the library", i, value)
			}
			rendered = append(rendered, value)
		}
		for _, want := range []string{"media:ro", "share:ro"} {
			if !slices.Contains(rendered, want) {
				t.Errorf("map = %v, want it to contain %s", rendered, want)
			}
		}
	})

	t.Run("backup keeps the signing key", func(t *testing.T) {
		value, ok := manifest["backup_exclude"]
		if !ok {
			return
		}
		entries, ok := value.([]any)
		if !ok {
			t.Fatalf("backup_exclude = %v (%T), want a list", value, value)
		}
		for i, entry := range entries {
			if strings.Contains(fmt.Sprint(entry), "stream-signing.key") {
				t.Errorf("backup_exclude[%d] = %v; deploy/addon/README.md records keeping the key in the "+
					"backup so a restore does not re-extract every thumbnail", i, entry)
			}
		}
	})

	t.Run("watchdog polls healthz", func(t *testing.T) {
		watchdog, ok := manifest["watchdog"].(string)
		if !ok || !strings.Contains(watchdog, "[PORT:8080]") || !strings.HasSuffix(watchdog, "/healthz") {
			t.Errorf("watchdog = %v, want a URL containing [PORT:8080] and ending in /healthz", manifest["watchdog"])
		}
	})

	t.Run("watchdog addresses the container by [HOST]", func(t *testing.T) {
		watchdog, _ := manifest["watchdog"].(string)
		if !strings.HasPrefix(watchdog, "http://[HOST]:") {
			t.Errorf("watchdog = %v, want it to start with http://[HOST]: so the Supervisor substitutes the "+
				"container's IP literal; ADR 0017's Host check accepts an IP literal without configuration "+
				"but may answer a hostname with 421, which the Supervisor reads as unhealthy and restarts the "+
				"add-on in a loop", manifest["watchdog"])
		}
	})

	t.Run("image names the ghcr.io package", func(t *testing.T) {
		// Attributes checked: manifest["image"]
		const want = "ghcr.io/juthoff/{arch}-addon-mediaplayer"
		if got := manifest["image"]; got != want {
			t.Errorf("image = %v (%T), want exactly %q, the package the publish workflow pushes (#776)",
				got, got, want)
		}
	})

	for _, key := range []string{"slug", "name", "version", "description"} {
		t.Run(key+" is set", func(t *testing.T) {
			value, ok := manifest[key].(string)
			if !ok || strings.TrimSpace(value) == "" {
				t.Errorf("%s = %v (%T), want a non-empty string", key, manifest[key], manifest[key])
			}
		})
	}
}

// TestAddonSchemaMatchesOptions pins scenario 2: the form the Supervisor
// renders declares every option, in the shapes the translation expects, and
// a fresh install starts from empty defaults rather than placeholder values.
func TestAddonSchemaMatchesOptions(t *testing.T) {
	t.Parallel()

	manifest := loadAddonManifest(t)
	options := addonMapping(t, manifest, "options")
	schema := addonMapping(t, manifest, "schema")

	t.Run("every option is declared", func(t *testing.T) {
		for key := range options {
			if _, ok := schema[key]; !ok {
				t.Errorf("options.%s has no schema.%s; the Supervisor refuses an undeclared option", key, key)
			}
		}
	})

	t.Run("libraries is a list of name, type and path", func(t *testing.T) {
		list, ok := schema["libraries"].([]any)
		if !ok || len(list) != 1 {
			t.Fatalf("schema.libraries = %v, want a one-element list", schema["libraries"])
		}
		entry, ok := list[0].(map[string]any)
		if !ok {
			t.Fatalf("schema.libraries[0] = %v (%T), want a mapping", list[0], list[0])
		}
		for _, key := range []string{"name", "type", "path"} {
			if _, ok := entry[key]; !ok {
				t.Errorf("schema.libraries[0] = %v, want a %s key", entry, key)
			}
		}
		if got := entry["type"]; got != "list(movie|series)" {
			t.Errorf("schema.libraries[0].type = %v, want list(movie|series)", got)
		}
	})

	t.Run("libraries offer an optional bare_season_folders", func(t *testing.T) {
		list, _ := schema["libraries"].([]any)
		if len(list) != 1 {
			t.Fatalf("schema.libraries = %v, want a one-element list", schema["libraries"])
		}
		entry, _ := list[0].(map[string]any)
		if got := entry["bare_season_folders"]; got != "bool?" {
			t.Errorf("schema.libraries[0].bare_season_folders = %v (%T), want bool?; config.Library's "+
				"bareSeasonFolders is a per-root setting the form must offer (#44)", got, got)
		}
	})

	t.Run("identity proxies are not offered (#1584)", func(t *testing.T) {
		// Attributes checked: the keys of options and of schema.
		//
		// The add-on fixes http.identityProxies at the Supervisor's address: an
		// option would let an operator believe X-Remote-User-Id from a peer that
		// does not rewrite it, handing that peer the library and pairing
		// approval as any Home Assistant user it names. Matched on the word
		// rather than one spelling, so identity_proxy or ha_identity are caught
		// as well as identity_proxies.
		for _, section := range []struct {
			// name is the manifest block, as the failure message names it.
			name string
			// values is that block's mapping.
			values map[string]any
		}{
			{name: "options", values: options},
			{name: "schema", values: schema},
		} {
			for key, value := range section.values {
				if strings.Contains(strings.ToLower(key), "identity") {
					t.Errorf("%s.%s = %v, want no such key; the identity proxy is fixed by "+
						"options-to-config.jq, not offered on the form", section.name, key, value)
				}
			}
		}
	})

	t.Run("numbering_overrides is not offered (#918)", func(t *testing.T) {
		// Attributes checked: schema keys, schema.libraries[i] keys
		// key is the option the add-on must not declare, in the schema's
		// snake_case spelling of config.Library's numberingOverrides.
		const key = "numbering_overrides"
		// why is the decision the failure message reports.
		const why = "the add-on deliberately does not offer libraries[].numberingOverrides (#918); the " +
			"decision is that an operator who needs overrides runs the server outside the add-on"
		if value, ok := schema[key]; ok {
			t.Errorf("schema.%s = %v (%T), want no such key; %s", key, value, value, why)
		}
		list, _ := schema["libraries"].([]any)
		for i, item := range list {
			entry, _ := item.(map[string]any)
			if value, ok := entry[key]; ok {
				t.Errorf("schema.libraries[%d].%s = %v (%T), want no such key; %s", i, key, value, value, why)
			}
		}
	})

	tests := []struct {
		// name is the subtest name.
		name string
		// key is the schema key under test.
		key string
		// want is the exact schema value, or, when accepts is set, a
		// description of the acceptable values for the failure message.
		want string
		// accepts reports whether the schema value is acceptable; nil means
		// it must equal want exactly.
		accepts func(value any) bool
	}{
		{name: "admin_token is a password", key: "admin_token", want: "password"},
		{
			name: "allowed_hosts is a list of strings",
			key:  "allowed_hosts",
			accepts: func(value any) bool {
				list, ok := value.([]any)
				return ok && len(list) == 1 && (list[0] == "str" || list[0] == "str?")
			},
			want: "[str] or [str?]",
		},
		{
			name: "trusted_proxies is a list of strings",
			key:  "trusted_proxies",
			accepts: func(value any) bool {
				list, ok := value.([]any)
				return ok && len(list) == 1 && (list[0] == "str" || list[0] == "str?")
			},
			want: "[str] or [str?]",
		},
		{
			name: "trusted_hops is a list of strings",
			key:  "trusted_hops",
			accepts: func(value any) bool {
				list, ok := value.([]any)
				return ok && len(list) == 1 && (list[0] == "str" || list[0] == "str?")
			},
			want: "[str] or [str?]",
		},
		{name: "log_level is an optional level", key: "log_level", want: "list(debug|info|warn|error)?"},
		// #44: every remaining setting config accepts and the add-on does not
		// fix. Each is optional, so an operator who leaves it empty gets the
		// server's default; numbers start at 0, which the caps read as "no cap".
		{name: "log_format is an optional format", key: "log_format", want: "list(text|json)?"},
		{name: "max_connections is an optional non-negative int", key: "max_connections", want: "int(0,)?"},
		{
			name: "max_connections_per_address is an optional non-negative int",
			key:  "max_connections_per_address",
			want: "int(0,)?",
		},
		{
			name: "max_connections_per_address_group is an optional non-negative int",
			key:  "max_connections_per_address_group",
			want: "int(0,)?",
		},
		{name: "stream_lifetime is an optional string", key: "stream_lifetime", want: "str?"},
		{name: "stream_idle_timeout is an optional string", key: "stream_idle_timeout", want: "str?"},
		{name: "memory_limit_mib is an optional non-negative int", key: "memory_limit_mib", want: "int(0,)?"},
		{name: "signing_key is an optional password", key: "signing_key", want: "password?"},
		// #44: the daily rescan's time, or off. The form refuses anything
		// else, so a typo is caught on the form instead of in a boot that
		// Load refuses and the Supervisor restarts.
		{
			name: "scan_schedule is an optional time of day or off",
			key:  "scan_schedule",
			want: "match(^(off|([01]?[0-9]|2[0-3]):[0-5][0-9])$)?",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := schema[tt.key]
			ok := value == tt.want
			if tt.accepts != nil {
				ok = tt.accepts(value)
			}
			if !ok {
				t.Errorf("schema.%s = %v (%T), want %s", tt.key, value, value, tt.want)
			}
		})
	}

	t.Run("defaults start empty", func(t *testing.T) {
		if list, ok := options["libraries"].([]any); !ok || len(list) != 0 {
			t.Errorf("options.libraries = %v, want an empty list", options["libraries"])
		}
		if value, ok := options["admin_token"]; !ok || value != "" {
			t.Errorf("options.admin_token = %v (present: %v), want an empty string", value, ok)
		}
		if list, ok := options["allowed_hosts"].([]any); !ok || len(list) != 0 {
			t.Errorf("options.allowed_hosts = %v, want an empty list", options["allowed_hosts"])
		}
		if value, ok := options["log_level"]; ok && !slices.Contains(addonLogLevels, fmt.Sprint(value)) {
			t.Errorf("options.log_level = %v, want it absent or one of %v", value, addonLogLevels)
		}
		// #44: absent is how the form says "the server's default"; a value here
		// would pin today's default into every install and outlive a change to it.
		for _, key := range addonDefaultedOptions {
			if value, ok := options[key]; ok {
				t.Errorf("options.%s = %v, want it absent so the server's default applies", key, value)
			}
		}
	})

	// Issue #765 splits the Supervisor's two addresses: only the Ingress proxy
	// (.2) is believed as the peer; the bridge gateway (.1), which a caller on
	// the published port also arrives from, is only skipped as a hop.
	addressDefaults := []struct {
		// name is the subtest name.
		name string
		// key is the options key under test.
		key string
		// want is the exact default list.
		want []string
		// why says what the default stands for, in the failure message.
		why string
	}{
		{
			name: "trusted_proxies defaults to the Ingress proxy alone",
			key:  "trusted_proxies",
			want: []string{"172.30.32.2"},
			why: "the Supervisor's Ingress proxy; the bridge gateway .1 is also where a published-port " +
				"caller arrives from and must not be believed as the peer (#765)",
		},
		{
			name: "trusted_hops defaults to the bridge gateway alone",
			key:  "trusted_hops",
			want: []string{"172.30.32.1"},
			why:  "the hop the Ingress proxy appends, skipped in X-Forwarded-For but never trusted as the peer (#765)",
		},
	}
	for _, tt := range addressDefaults {
		t.Run(tt.name, func(t *testing.T) {
			list, ok := options[tt.key].([]any)
			var got []string
			for _, entry := range list {
				got = append(got, fmt.Sprint(entry))
			}
			if !ok || !slices.Equal(got, tt.want) {
				t.Errorf("options.%s = %v, want exactly %v, %s", tt.key, options[tt.key], tt.want, tt.why)
			}
			for i, entry := range got {
				if strings.Contains(entry, "/") {
					t.Errorf("options.%s[%d] = %q is a CIDR prefix; the default must name single addresses, "+
						"never the hassio network every add-on shares", tt.key, i, entry)
				}
			}
		})
	}
}

// addonTranslate runs the add-on's jq program over options, written to a
// fixture options.json, and returns the path of a file holding its output.
func addonTranslate(t *testing.T, jq, options string) string {
	t.Helper()

	program := addonFilePath(t, "options-to-config.jq")
	if _, err := os.Stat(program); err != nil {
		t.Fatalf("stat %s/options-to-config.jq: %v — issue #712 needs it there", addonDir, err)
	}

	dir := t.TempDir()
	fixture := filepath.Join(dir, "options.json")
	if err := os.WriteFile(fixture, []byte(options), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	out, err := exec.Command(jq, "-f", program, fixture).Output()
	if err != nil {
		stderr := ""
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			stderr = string(exitErr.Stderr)
		}
		t.Fatalf("jq -f options-to-config.jq %s: %v\nstderr:\n%s", fixture, err, stderr)
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatalf("write translated config: %v", err)
	}
	return path
}

// addonHasPath reports whether the JSON document doc has the dotted path
// path, such as admin.token.
func addonHasPath(doc map[string]any, path string) bool {
	keys := strings.Split(path, ".")
	current := doc
	for i, key := range keys {
		value, ok := current[key]
		if !ok {
			return false
		}
		if i == len(keys)-1 {
			return true
		}
		if current, ok = value.(map[string]any); !ok {
			return false
		}
	}
	return false
}

// TestAddonOptionsTranslateToServerConfig pins scenario 3: what the
// Supervisor writes to /data/options.json becomes a configuration document
// the server loads as the operator meant it, with every empty optional value
// left to its default.
func TestAddonOptionsTranslateToServerConfig(t *testing.T) {
	t.Parallel()

	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Skip("skipping: jq is not on PATH; the add-on image installs it, this host does not have it")
	}

	tests := []struct {
		// name is the subtest name.
		name string
		// options is the options.json fixture.
		options string
		// wantLibraries are the loaded roots, in order.
		wantLibraries []config.Library
		// wantToken is the loaded admin token, revealed.
		wantToken string
		// wantHosts are the loaded allowed hosts; nil and empty compare equal.
		wantHosts []string
		// wantProxies are the loaded trusted proxies; nil and empty compare
		// equal. When non-empty, the translated document must carry
		// http.trustedProxies.
		wantProxies []string
		// wantHops are the loaded trusted hops; nil and empty compare equal.
		// When non-empty, the translated document must carry
		// http.trustedHops (#765).
		wantHops []string
		// wantLevel is the loaded log level.
		wantLevel slog.Level
		// wantFormat is the loaded log format; empty means the server's
		// default, config.FormatText (#44).
		wantFormat config.Format
		// wantMaxConnections is the loaded HTTP.MaxConnections; nil means the
		// server's default, so a pointer to 0 can say "no cap" (#44).
		wantMaxConnections *int
		// wantMaxPerAddress is the loaded HTTP.MaxConnectionsPerAddress; nil
		// means the server's default (#44).
		wantMaxPerAddress *int
		// wantMaxPerAddressGroup is the loaded
		// HTTP.MaxConnectionsPerAddressGroup; nil means the server's default
		// (#44).
		wantMaxPerAddressGroup *int
		// wantLifetime is the loaded Streaming.Lifetime; zero means the
		// server's default (#44).
		wantLifetime time.Duration
		// wantIdleTimeout is the loaded Streaming.IdleTimeout; zero means the
		// server's default (#44).
		wantIdleTimeout time.Duration
		// wantMemoryLimitMiB is the loaded Runtime.MemoryLimitMiB; zero means
		// the server's default, which is also 0, so a written 0 is proved
		// through carries (#44).
		wantMemoryLimitMiB int
		// wantSigningKey is the loaded Streaming.SigningKey, revealed; empty
		// means none is configured and the server generates one (#44).
		wantSigningKey string
		// wantSchedule is the loaded Scan.Schedule; empty means the server's
		// default, nightly at 03:00 (#44).
		wantSchedule string
		// carries are dotted paths the translated document must hold: a
		// value the loaded Config cannot tell apart from an omitted one, or
		// the one key a partly set section must still write.
		carries []string
		// omits are dotted paths the translated document must not carry, so
		// the server's default for each applies.
		omits []string
	}{
		{
			name: "full options",
			options: `{
				"libraries": [
					{"name": "Filme", "type": "movie", "path": "/media/Filme"},
					{"name": "Serien", "type": "series", "path": "/share/Serien", "bare_season_folders": true}
				],
				"admin_token": "correct-horse-battery-staple",
				"allowed_hosts": ["mediaplayer.lan", "pi.lan"],
				"trusted_proxies": ["172.30.32.2"],
				"trusted_hops": ["172.30.32.1"],
				"log_level": "debug",
				"log_format": "json",
				"max_connections": 100,
				"max_connections_per_address": 8,
				"max_connections_per_address_group": 64,
				"stream_lifetime": "10m",
				"stream_idle_timeout": "5m",
				"memory_limit_mib": 900,
				"signing_key": "a-signing-key-of-at-least-thirty-two-bytes",
				"scan_schedule": "04:30"
			}`,
			wantLibraries: []config.Library{
				{Name: "Filme", Type: library.TypeMovie, Path: "/media/Filme"},
				{Name: "Serien", Type: library.TypeSeries, Path: "/share/Serien", BareSeasonFolders: true},
			},
			wantToken:              "correct-horse-battery-staple",
			wantHosts:              []string{"mediaplayer.lan", "pi.lan"},
			wantProxies:            []string{"172.30.32.2"},
			wantHops:               []string{"172.30.32.1"},
			wantLevel:              slog.LevelDebug,
			wantFormat:             config.FormatJSON,
			wantMaxConnections:     new(100),
			wantMaxPerAddress:      new(8),
			wantMaxPerAddressGroup: new(64),
			wantLifetime:           10 * time.Minute,
			wantIdleTimeout:        5 * time.Minute,
			wantMemoryLimitMiB:     900,
			wantSigningKey:         "a-signing-key-of-at-least-thirty-two-bytes",
			wantSchedule:           "04:30",
			carries:                []string{"scan.schedule"},
		},
		{
			// #44: off is a value, not an empty option — it turns the nightly
			// rescan off — so it must reach the server.
			name: "scan_schedule off reaches the server",
			options: `{
				"libraries": [{"name": "Filme", "type": "movie", "path": "/media/Filme"}],
				"admin_token": "",
				"allowed_hosts": [],
				"trusted_proxies": [],
				"scan_schedule": "off"
			}`,
			wantLibraries: []config.Library{
				{Name: "Filme", Type: library.TypeMovie, Path: "/media/Filme"},
			},
			wantLevel:    slog.LevelInfo,
			wantSchedule: "off",
			carries:      []string{"scan.schedule"},
		},
		{
			// #44: 0 is a value, not an empty option — the caps read it as "no
			// cap" and the memory limit as "none" — so it must reach the server.
			name: "zero caps and memory limit reach the server",
			options: `{
				"libraries": [{"name": "Filme", "type": "movie", "path": "/media/Filme"}],
				"admin_token": "",
				"allowed_hosts": [],
				"trusted_proxies": [],
				"max_connections": 0,
				"max_connections_per_address": 0,
				"max_connections_per_address_group": 0,
				"memory_limit_mib": 0
			}`,
			wantLibraries: []config.Library{
				{Name: "Filme", Type: library.TypeMovie, Path: "/media/Filme"},
			},
			wantLevel:              slog.LevelInfo,
			wantMaxConnections:     new(0),
			wantMaxPerAddress:      new(0),
			wantMaxPerAddressGroup: new(0),
			carries: []string{"http.maxConnections", "http.maxConnectionsPerAddress",
				"http.maxConnectionsPerAddressGroup", "runtime.memoryLimitMiB"},
		},
		{
			name: "empty newer options are the defaults",
			options: `{
				"libraries": [{"name": "Serien", "type": "series", "path": "/share/Serien", "bare_season_folders": false}],
				"admin_token": "",
				"allowed_hosts": [],
				"trusted_proxies": [],
				"log_format": "",
				"stream_lifetime": "",
				"stream_idle_timeout": "",
				"signing_key": "",
				"scan_schedule": ""
			}`,
			wantLibraries: []config.Library{
				{Name: "Serien", Type: library.TypeSeries, Path: "/share/Serien"},
			},
			wantLevel: slog.LevelInfo,
			// scan.schedule above all: in the file, "" means off, so an empty
			// form field written through would silently stop the nightly scan.
			omits: []string{"log.format", "streaming.lifetime", "streaming.idleTimeout", "streaming.signingKey",
				"scan.schedule"},
		},
		{
			name: "null newer options are the defaults",
			options: `{
				"libraries": [{"name": "Serien", "type": "series", "path": "/share/Serien", "bare_season_folders": null}],
				"admin_token": "",
				"allowed_hosts": [],
				"trusted_proxies": [],
				"log_format": null,
				"max_connections": null,
				"max_connections_per_address": null,
				"max_connections_per_address_group": null,
				"stream_lifetime": null,
				"stream_idle_timeout": null,
				"memory_limit_mib": null,
				"signing_key": null,
				"scan_schedule": null
			}`,
			wantLibraries: []config.Library{
				{Name: "Serien", Type: library.TypeSeries, Path: "/share/Serien"},
			},
			wantLevel: slog.LevelInfo,
			omits: []string{"log.format", "http.maxConnections", "http.maxConnectionsPerAddress",
				"http.maxConnectionsPerAddressGroup", "streaming.lifetime", "streaming.idleTimeout",
				"runtime.memoryLimitMiB", "streaming.signingKey", "scan.schedule"},
		},
		{
			name: "minimal options leave the defaults",
			options: `{
				"libraries": [{"name": "Filme", "type": "movie", "path": "/media/Filme"}],
				"admin_token": "",
				"allowed_hosts": [],
				"trusted_proxies": [],
				"trusted_hops": []
			}`,
			wantLibraries: []config.Library{
				{Name: "Filme", Type: library.TypeMovie, Path: "/media/Filme"},
			},
			wantLevel: slog.LevelInfo,
			// An empty section is left out whole, not written as {}.
			omits: []string{"admin", "log", "streaming", "scan", "http.allowedHosts", "http.trustedProxies",
				"http.trustedHops",
				"log.level", "log.format", "http.maxConnections", "http.maxConnectionsPerAddress",
				"http.maxConnectionsPerAddressGroup", "streaming.lifetime", "streaming.idleTimeout",
				"runtime.memoryLimitMiB", "streaming.signingKey"},
		},
		{
			// #44: each section is built from whichever of its options are set,
			// so one option alone fills its section and the unset ones beside it
			// stay out — log_format without log_level, one streaming duration
			// without the other or a signing key — and a set admin_token does
			// not depend on either section.
			name: "a section holds only the options that are set",
			options: `{
				"libraries": [{"name": "Filme", "type": "movie", "path": "/media/Filme"}],
				"admin_token": "correct-horse-battery-staple",
				"allowed_hosts": [],
				"trusted_proxies": [],
				"log_format": "json",
				"stream_idle_timeout": "2m"
			}`,
			wantLibraries: []config.Library{
				{Name: "Filme", Type: library.TypeMovie, Path: "/media/Filme"},
			},
			wantToken:       "correct-horse-battery-staple",
			wantLevel:       slog.LevelInfo,
			wantFormat:      config.FormatJSON,
			wantIdleTimeout: 2 * time.Minute,
			carries:         []string{"log.format", "streaming.idleTimeout"},
			omits:           []string{"log.level", "streaming.lifetime", "streaming.signingKey"},
		},
		{
			name: "empty log_level is the default",
			options: `{
				"libraries": [{"name": "Filme", "type": "movie", "path": "/media/Filme"}],
				"admin_token": "",
				"allowed_hosts": [],
				"trusted_proxies": [],
				"log_level": ""
			}`,
			wantLibraries: []config.Library{
				{Name: "Filme", Type: library.TypeMovie, Path: "/media/Filme"},
			},
			wantLevel: slog.LevelInfo,
			omits:     []string{"log.level"},
		},
		{
			name: "null log_level is the default",
			options: `{
				"libraries": [{"name": "Filme", "type": "movie", "path": "/media/Filme"}],
				"admin_token": "",
				"allowed_hosts": [],
				"trusted_proxies": [],
				"log_level": null
			}`,
			wantLibraries: []config.Library{
				{Name: "Filme", Type: library.TypeMovie, Path: "/media/Filme"},
			},
			wantLevel: slog.LevelInfo,
			omits:     []string{"log.level"},
		},
		{
			name: "extra library key is dropped",
			options: `{
				"libraries": [{"name": "Filme", "type": "movie", "path": "/media/Filme", "foo": "bar"}],
				"admin_token": "",
				"allowed_hosts": [],
				"trusted_proxies": []
			}`,
			wantLibraries: []config.Library{
				{Name: "Filme", Type: library.TypeMovie, Path: "/media/Filme"},
			},
			wantLevel: slog.LevelInfo,
		},
		{
			// #1584: an operator who points trusted_proxies at a proxy of their
			// own moves whose X-Forwarded-For is read, not whose identity
			// headers are believed; the identity proxy stays the Supervisor's.
			name: "a trusted proxy elsewhere leaves the identity proxy fixed",
			options: `{
				"libraries": [{"name": "Filme", "type": "movie", "path": "/media/Filme"}],
				"admin_token": "",
				"allowed_hosts": [],
				"trusted_proxies": ["192.168.1.10"],
				"trusted_hops": []
			}`,
			wantLibraries: []config.Library{
				{Name: "Filme", Type: library.TypeMovie, Path: "/media/Filme"},
			},
			wantProxies: []string{"192.168.1.10"},
			wantLevel:   slog.LevelInfo,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := addonTranslate(t, jq, tt.options)

			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read translated config: %v", err)
			}
			var doc map[string]any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatalf("translated config is not one JSON object: %v\n%s", err, raw)
			}
			for _, omitted := range tt.omits {
				if addonHasPath(doc, omitted) {
					t.Errorf("translated config carries %s; an empty option must be left out so the "+
						"server's default applies\n%s", omitted, raw)
				}
			}
			for _, carried := range tt.carries {
				if !addonHasPath(doc, carried) {
					t.Errorf("translated config has no %s; a set option, 0 included, must reach the "+
						"server\n%s", carried, raw)
				}
			}
			// #44: bareSeasonFolders is written only when true, so a false or
			// null on the form leaves the server's default (false) to apply.
			libraries, _ := doc["libraries"].([]any)
			for i, entry := range libraries {
				fields, _ := entry.(map[string]any)
				_, written := fields["bareSeasonFolders"]
				if want := i < len(tt.wantLibraries) && tt.wantLibraries[i].BareSeasonFolders; written != want {
					t.Errorf("translated libraries[%d] carries bareSeasonFolders: %v, want %v\n%s",
						i, written, want, raw)
				}
			}
			if len(tt.wantProxies) > 0 && !addonHasPath(doc, "http.trustedProxies") {
				t.Errorf("translated config has no http.trustedProxies for trusted_proxies %q\n%s",
					tt.wantProxies, raw)
			}
			if len(tt.wantHops) > 0 && !addonHasPath(doc, "http.trustedHops") {
				t.Errorf("translated config has no http.trustedHops for trusted_hops %q\n%s",
					tt.wantHops, raw)
			}
			// #1584: written whatever the options say, as http.addr is, so the
			// Supervisor is the one peer whose identity headers are believed.
			if got := addonIdentityProxies(doc); !slices.Equal(got, []string{addonIdentityProxy}) {
				t.Errorf("translated http.identityProxies = %q, want exactly [%s], the Supervisor's "+
					"Ingress proxy, in every case\n%s", got, addonIdentityProxy, raw)
			}

			lookupEnv := func(name string) (string, bool) {
				if name == config.EnvConfig {
					return path, true
				}
				return "", false
			}
			cfg, err := config.Load(nil, lookupEnv, io.Discard)
			if err != nil {
				t.Fatalf("config.Load rejected the translated options: %v\n%s", err, raw)
			}

			if len(cfg.Libraries) != len(tt.wantLibraries) {
				t.Fatalf("Libraries = %+v, want %+v", cfg.Libraries, tt.wantLibraries)
			}
			for i, want := range tt.wantLibraries {
				got := cfg.Libraries[i]
				if got.Name != want.Name || got.Type != want.Type || got.Path != want.Path {
					t.Errorf("Libraries[%d] = {%s %s %s}, want {%s %s %s}",
						i, got.Name, got.Type, got.Path, want.Name, want.Type, want.Path)
				}
				if got.BareSeasonFolders != want.BareSeasonFolders {
					t.Errorf("Libraries[%d].BareSeasonFolders = %v, want %v", i, got.BareSeasonFolders,
						want.BareSeasonFolders)
				}
			}
			if cfg.Data.Dir != "/data" {
				t.Errorf("Data.Dir = %q, want /data, the directory the Supervisor persists", cfg.Data.Dir)
			}
			if cfg.HTTP.Addr != ":8080" {
				t.Errorf("HTTP.Addr = %q, want :8080, the port the manifest publishes", cfg.HTTP.Addr)
			}
			if got := cfg.Admin.Token.Reveal(); got != tt.wantToken {
				t.Errorf("Admin.Token = %q, want %q", got, tt.wantToken)
			}
			if !slices.Equal(cfg.HTTP.AllowedHosts, tt.wantHosts) {
				t.Errorf("HTTP.AllowedHosts = %q, want %q", cfg.HTTP.AllowedHosts, tt.wantHosts)
			}
			if !slices.Equal(cfg.HTTP.TrustedProxies, tt.wantProxies) {
				t.Errorf("HTTP.TrustedProxies = %q, want %q", cfg.HTTP.TrustedProxies, tt.wantProxies)
			}
			if !slices.Equal(cfg.HTTP.TrustedHops, tt.wantHops) {
				t.Errorf("HTTP.TrustedHops = %q, want %q", cfg.HTTP.TrustedHops, tt.wantHops)
			}
			if want := []string{addonIdentityProxy}; !slices.Equal(cfg.HTTP.IdentityProxies, want) {
				t.Errorf("HTTP.IdentityProxies = %q, want %q, whatever trusted_proxies says (#1584)",
					cfg.HTTP.IdentityProxies, want)
			}
			if cfg.Log.Level != tt.wantLevel {
				t.Errorf("Log.Level = %s, want %s", cfg.Log.Level, tt.wantLevel)
			}

			// #44: a want left at its zero (or nil) stands for the server's
			// default, read from config.Defaults rather than repeated here.
			defaults := config.Defaults()
			wantFormat := cmp.Or(tt.wantFormat, defaults.Log.Format)
			if cfg.Log.Format != wantFormat {
				t.Errorf("Log.Format = %q, want %q\n%s", cfg.Log.Format, wantFormat, raw)
			}
			caps := []struct {
				// field names the loaded field in the failure message.
				field string
				// got is the loaded value.
				got int
				// want is the expected value, nil for the server's default.
				want *int
				// fallback is the server's default.
				fallback int
			}{
				{"HTTP.MaxConnections", cfg.HTTP.MaxConnections, tt.wantMaxConnections,
					defaults.HTTP.MaxConnections},
				{"HTTP.MaxConnectionsPerAddress", cfg.HTTP.MaxConnectionsPerAddress, tt.wantMaxPerAddress,
					defaults.HTTP.MaxConnectionsPerAddress},
				{"HTTP.MaxConnectionsPerAddressGroup", cfg.HTTP.MaxConnectionsPerAddressGroup,
					tt.wantMaxPerAddressGroup, defaults.HTTP.MaxConnectionsPerAddressGroup},
			}
			for _, c := range caps {
				want := c.fallback
				if c.want != nil {
					want = *c.want
				}
				if c.got != want {
					t.Errorf("%s = %d, want %d\n%s", c.field, c.got, want, raw)
				}
			}
			wantLifetime := cmp.Or(tt.wantLifetime, defaults.Streaming.Lifetime)
			if cfg.Streaming.Lifetime != wantLifetime {
				t.Errorf("Streaming.Lifetime = %s, want %s\n%s", cfg.Streaming.Lifetime, wantLifetime, raw)
			}
			wantIdleTimeout := cmp.Or(tt.wantIdleTimeout, defaults.Streaming.IdleTimeout)
			if cfg.Streaming.IdleTimeout != wantIdleTimeout {
				t.Errorf("Streaming.IdleTimeout = %s, want %s\n%s", cfg.Streaming.IdleTimeout, wantIdleTimeout, raw)
			}
			wantMemoryLimitMiB := cmp.Or(tt.wantMemoryLimitMiB, defaults.Runtime.MemoryLimitMiB)
			if cfg.Runtime.MemoryLimitMiB != wantMemoryLimitMiB {
				t.Errorf("Runtime.MemoryLimitMiB = %d, want %d\n%s", cfg.Runtime.MemoryLimitMiB,
					wantMemoryLimitMiB, raw)
			}
			// The key itself is never printed: the failure says only whether it
			// arrived, the way a log line about a credential would.
			if got := cfg.Streaming.SigningKey.Reveal(); got != tt.wantSigningKey {
				t.Errorf("Streaming.SigningKey: got %d bytes, want the %d-byte signing_key option",
					len(got), len(tt.wantSigningKey))
			}
			// #44: the scan_schedule option lands as scan.schedule.
			wantSchedule := cmp.Or(tt.wantSchedule, defaults.Scan.Schedule)
			if cfg.Scan.Schedule != wantSchedule {
				t.Errorf("Scan.Schedule = %q, want %q\n%s", cfg.Scan.Schedule, wantSchedule, raw)
			}
			// #717: whatever the options say, the add-on's children run as the
			// mediachild account the Dockerfile creates. Not an option: an
			// operator who could clear it would put ffprobe back under root.
			if got, want := strconv.Itoa(cfg.Runtime.ChildUID), addonChildID; got != want {
				t.Errorf("Runtime.ChildUID = %s, want %s, the uid the Dockerfile gives %s\n%s",
					got, want, addonChildUser, raw)
			}
			if got, want := strconv.Itoa(cfg.Runtime.ChildGID), addonChildID; got != want {
				t.Errorf("Runtime.ChildGID = %s, want %s, the gid the Dockerfile gives %s\n%s",
					got, want, addonChildUser, raw)
			}
			// #1153: the children run under a range of addonChildUIDCount uids
			// starting at addonChildID, not one shared uid. Not an option either.
			if got, want := cfg.Runtime.ChildUIDCount, addonChildUIDCount; got != want {
				t.Errorf("Runtime.ChildUIDCount = %d, want %d, the uids the add-on's children "+
					"run under\n%s", got, want, raw)
			}
		})
	}
}

// dockerfileInstructions splits a Dockerfile into its instructions, one string
// per instruction with backslash continuations joined and comment and blank
// lines dropped.
func dockerfileInstructions(dockerfile string) []string {
	var instructions []string
	var current strings.Builder
	for line := range strings.SplitSeq(dockerfile, "\n") {
		trimmed := strings.TrimSpace(line)
		if current.Len() == 0 && (trimmed == "" || strings.HasPrefix(trimmed, "#")) {
			continue
		}
		if body, continued := strings.CutSuffix(trimmed, "\\"); continued {
			current.WriteString(body + " ")
			continue
		}
		current.WriteString(trimmed)
		instructions = append(instructions, current.String())
		current.Reset()
	}
	if current.Len() > 0 {
		instructions = append(instructions, current.String())
	}
	return instructions
}

// addonKeyword returns an instruction's upper-cased keyword and the rest of
// it, trimmed.
func addonKeyword(instruction string) (string, string) {
	keyword, rest, _ := strings.Cut(instruction, " ")
	return strings.ToUpper(keyword), strings.TrimSpace(rest)
}

// addonCopyDest returns the destination of the first two-operand COPY whose
// source is src, flags such as --chmod ignored, or "" if there is none.
func addonCopyDest(instructions []string, src string) string {
	for _, instruction := range instructions {
		keyword, rest := addonKeyword(instruction)
		if keyword != "COPY" {
			continue
		}
		var operands []string
		for field := range strings.FieldsSeq(rest) {
			if !strings.HasPrefix(field, "--") {
				operands = append(operands, field)
			}
		}
		if len(operands) == 2 && operands[0] == src {
			return operands[1]
		}
	}
	return ""
}

// addonChildUser is the system account the Dockerfile creates for the server's
// ffprobe and ffmpeg children (#717).
const addonChildUser = "mediachild"

// addonChildID is the uid and gid of addonChildUser, as the Dockerfile writes
// it and as options-to-config.jq hands it to the server in
// runtime.childUid/childGid.
const addonChildID = "2001"

// addonChildUIDCount is how many consecutive uids, starting at addonChildID,
// options-to-config.jq hands the server in runtime.childUidCount (#1153).
const addonChildUIDCount = 4

// addonIdentityProxy is the one address options-to-config.jq hands the server
// in http.identityProxies (#1584): the Supervisor's Ingress proxy, the only
// peer that replaces X-Remote-User-Id with the logged-in user's own.
const addonIdentityProxy = "172.30.32.2"

// addonIdentityProxies returns the translated document's http.identityProxies
// as strings, or nil when the document has no such list — so a missing key and
// a list holding anything but strings both fail a comparison.
func addonIdentityProxies(doc map[string]any) []string {
	section, _ := doc["http"].(map[string]any)
	list, ok := section["identityProxies"].([]any)
	if !ok {
		return nil
	}
	entries := make([]string, 0, len(list))
	for _, entry := range list {
		s, isString := entry.(string)
		if !isString {
			return nil
		}
		entries = append(entries, s)
	}
	return entries
}

// addonBinary is the name of the server binary in the add-on build context,
// the one COPY source `make addon-context` adds rather than deploy/addon/
// holding it.
const addonBinary = "mediaserver-linux-arm64"

// addonCopySources returns the source operands of a COPY or ADD instruction —
// every operand but the last, which is the destination, with flags such as
// --chmod= skipped — or nil for any other instruction.
func addonCopySources(instruction string) []string {
	keyword, rest := addonKeyword(instruction)
	if keyword != "COPY" && keyword != "ADD" {
		return nil
	}
	var operands []string
	for field := range strings.FieldsSeq(rest) {
		if !strings.HasPrefix(field, "--") {
			operands = append(operands, field)
		}
	}
	if len(operands) < 2 {
		return nil
	}
	return operands[:len(operands)-1]
}

// addonFileModeProblems returns one message per instruction that could bring a
// setuid or setgid bit back after the last RUN's strip (#960): a COPY without
// --chmod, which keeps its source's mode, and any ADD, which also unpacks a
// local tar with the modes inside it. Empty when there is none.
func addonFileModeProblems(instructions []string) []string {
	var problems []string
	for _, instruction := range instructions {
		keyword, rest := addonKeyword(instruction)
		switch keyword {
		case "ADD":
			problems = append(problems, fmt.Sprintf("%q is an ADD, want COPY --chmod: an ADD of a local tar keeps "+
				"the modes inside it, so it could bring a setuid bit back after the strip (#960)", instruction))
		case "COPY":
			chmod := false
			for field := range strings.FieldsSeq(rest) {
				if field == "--chmod" || strings.HasPrefix(field, "--chmod=") {
					chmod = true
				}
			}
			if !chmod {
				problems = append(problems, fmt.Sprintf("%q sets no --chmod, want one: a COPY keeps its "+
					"source's mode, so it could bring a setuid bit back after the strip (#960)", instruction))
			}
		}
	}
	return problems
}

// addonChmodMode captures the mode of a `chmod` command (after any of its
// flags) or of a COPY/ADD `--chmod=` flag.
var addonChmodMode = regexp.MustCompile(`(?:\bchmod\s+(?:-\S+\s+)*|--chmod=)(\S+)`)

// addonSpecialSymbolic matches a symbolic chmod mode that adds or sets the
// setuid/setgid bit (`s`) or the sticky bit (`t`), such as u+s or g=rxs.
var addonSpecialSymbolic = regexp.MustCompile(`[+=][rwxXtugo]*[st]`)

// addonSpecialOctal matches an octal chmod mode of four or more digits whose
// special-bits digit is non-zero, such as 4755, 2755 or 02755.
var addonSpecialOctal = regexp.MustCompile(`^0*[1-7][0-7]{3}$`)

// addonBaseDigest matches the content digest an image reference is pinned to,
// such as the sha256:… after the @ in the Dockerfile's FROM.
var addonBaseDigest = regexp.MustCompile(`sha256:[0-9a-f]{64}`)

// TestAddonDockerfileBuildsTheRuntimeImage pins scenario 4: the image is the
// Home Assistant Debian base plus ffmpeg and jq, a copied static binary with
// no special permission bits, and run.sh as its command.
func TestAddonDockerfileBuildsTheRuntimeImage(t *testing.T) {
	t.Parallel()

	instructions := dockerfileInstructions(string(readAddonFile(t, "Dockerfile")))
	runs := func() []string {
		var bodies []string
		for _, instruction := range instructions {
			if keyword, rest := addonKeyword(instruction); keyword == "RUN" {
				bodies = append(bodies, rest)
			}
		}
		return bodies
	}()

	t.Run("the only FROM is the digest-pinned multi-arch Debian trixie base", func(t *testing.T) {
		// One stage only: a later stage would ship from its own FROM, which this
		// exact match would then no longer guard (#716).
		var froms []string
		for _, instruction := range instructions {
			if keyword, _ := addonKeyword(instruction); keyword == "FROM" {
				froms = append(froms, instruction)
			}
		}
		want := "FROM ghcr.io/home-assistant/base-debian:trixie" +
			"@sha256:a7e1db1748f4b3c2d5c01d680f5f85ab32bfd3a0d320d1a9647e6a74e049ed9e"
		if len(froms) != 1 || froms[0] != want {
			t.Errorf("FROM instructions = %q, want exactly [%q]; the memory limits were measured against "+
				"this image, so a bump replaces the digest and never drops it (#716)", froms, want)
		}
	})

	t.Run("the README's measured memory figures name the base digest they were measured on", func(t *testing.T) {
		// The digest is read from the Dockerfile rather than written here, so a
		// Dependabot bump of the FROM fails this until the figures are
		// re-measured on the new base and the README names it (#1056).
		var digest string
		for _, instruction := range instructions {
			if keyword, rest := addonKeyword(instruction); keyword == "FROM" {
				digest = addonBaseDigest.FindString(rest)
			}
		}
		if digest == "" {
			t.Fatalf("no sha256:<64 hex> digest in the Dockerfile's FROM instruction, want one to look for in README.md")
		}
		if readme := string(readAddonFile(t, "README.md")); !strings.Contains(readme, digest) {
			t.Errorf("README.md does not contain the Dockerfile's base digest %s; the memory figures under "+
				"\"The ffmpeg build\" and \"Measured on the Pi\" must name the base they were measured on, so "+
				"re-measure on this base per that section and name its digest there (#1056)", digest)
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
						"trixie's 7.1 on purpose because Debian drops superseded versions from the archive, so "+
						"a pin would break the build (#716, README.md \"The ffmpeg build\")", field)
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
		{name: "apt-get installs ffmpeg and jq", terms: []string{"apt-get install", "ffmpeg", "jq"}},
		{name: "build checks ffmpeg for cc_dec and lavfi", terms: []string{"cc_dec", "lavfi"}},
		{
			// #717: the unprivileged identity ffprobe and ffmpeg drop to. A
			// fixed id rather than one useradd picks, because
			// options-to-config.jq hands the same literal to the server.
			name:  "a system group for the media children is created with gid 2001",
			terms: []string{"groupadd --system --gid " + addonChildID + " " + addonChildUser},
		},
		{
			// No home and no login shell: the account exists to own no files
			// and run nothing but ffprobe and ffmpeg.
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

	copies := []struct {
		// name is the subtest name.
		name string
		// src is the COPY source, relative to the add-on folder, which is
		// the build context.
		src string
		// dest is the path the source must land at in the image.
		dest string
	}{
		{name: "binary is copied to /usr/bin/mediaserver", src: addonBinary, dest: "/usr/bin/mediaserver"},
		{name: "run.sh is copied to /run.sh", src: "run.sh", dest: "/run.sh"},
		{
			name: "options-to-config.jq is copied under /usr/share/mediaserver",
			src:  "options-to-config.jq",
			dest: "/usr/share/mediaserver/options-to-config.jq",
		},
	}
	for _, tt := range copies {
		t.Run(tt.name, func(t *testing.T) {
			if got := addonCopyDest(instructions, tt.src); got != tt.dest {
				t.Errorf("COPY %s lands at %q, want %q", tt.src, got, tt.dest)
			}
		})
	}

	t.Run("every COPY source is a bare name in the add-on folder", func(t *testing.T) {
		for _, instruction := range instructions {
			for _, src := range addonCopySources(instruction) {
				// "." passes os.Stat but copies the whole context, so it is no bare name either.
				if strings.Contains(src, "/") || src == "." || src == ".." {
					t.Errorf("%q copies %q, want a bare name in the add-on folder, which is the build context (#714)",
						instruction, src)
					continue
				}
				if src == addonBinary {
					continue
				}
				if _, err := os.Stat(addonFilePath(t, src)); err != nil {
					t.Errorf("%q copies %q, which is not a file in %s: %v", instruction, src, addonDir, err)
				}
			}
		}
	})

	t.Run("no root-context dockerignore remains", func(t *testing.T) {
		const name = "Dockerfile.dockerignore"
		_, err := os.Stat(addonFilePath(t, name))
		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s/%s exists (stat error: %v); a root-context allowlist would exclude everything "+
				"from the flat add-on context (#714)", addonDir, name, err)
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

	t.Run("every COPY sets its mode and there is no ADD", func(t *testing.T) {
		for _, problem := range addonFileModeProblems(instructions) {
			t.Error(problem)
		}
	})

	t.Run("the last RUN strips every setuid and setgid bit", func(t *testing.T) {
		// #778: ffprobe and ffmpeg run as uid 2001, so a setuid-root binary left
		// in the base image is a path back to root. The trampoline sets
		// no_new_privs since #959, but a child that skips it does not get the
		// bit, so the strip stays.
		// The strip must be the last RUN: a later apt-get install or useradd
		// could install a fresh setuid or setgid file after it.
		// The check is `-exec false`, not `! find … | grep .`: under the base
		// image's pipefail, a find error after printing a match would turn
		// that pipeline's status into 1 and the `!` into a pass. `-exec false
		// {} +` fails find on any match and on any error alike.
		terms := []string{
			"find / -xdev -type f -perm /6000 -exec chmod a-s {} +",
			"find / -xdev -type f -perm /6000 -print -exec false {} +",
		}
		if len(runs) == 0 {
			t.Fatalf("Dockerfile has no RUN instruction")
		}
		if last := runs[len(runs)-1]; !containsAll(last, terms) {
			t.Errorf("last RUN = %q, want it to contain all of %q: children run as uid %s, not always "+
				"with no_new_privs, so a setuid-root binary is a path back to root, and the strip must be the "+
				"last RUN because a later apt-get install or useradd could add a setuid or setgid file "+
				"again (#778)", last, terms, addonChildID)
		}
	})

	t.Run("CMD runs /run.sh", func(t *testing.T) {
		cmd := ""
		for _, instruction := range instructions {
			if keyword, rest := addonKeyword(instruction); keyword == "CMD" {
				cmd = rest
			}
		}
		if cmd == "" {
			t.Fatalf("Dockerfile has no CMD")
		}
		var argv []string
		if strings.HasPrefix(cmd, "[") {
			if err := json.Unmarshal([]byte(cmd), &argv); err != nil {
				t.Fatalf("CMD %s is not a JSON array of strings: %v", cmd, err)
			}
		} else {
			argv = strings.Fields(cmd)
		}
		if len(argv) == 0 || argv[0] != "/run.sh" {
			t.Errorf("CMD = %s, want it to run /run.sh", cmd)
		}
	})
}

// TestAddonFileModeProblems pins the check behind scenario 4's "every COPY sets
// its mode" row against Dockerfiles the real one does not contain (#960):
// addonFileModeProblems must report a COPY without --chmod and every ADD, and
// pass a COPY with --chmod in either spelling. Attributes checked: the number
// of problems reported per instruction list.
func TestAddonFileModeProblems(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// instructions is the Dockerfile, one instruction per element.
		instructions []string
		// want is how many problems must be reported.
		want int
	}{
		{name: "COPY with --chmod= passes", instructions: []string{"COPY --chmod=0755 run.sh /run.sh"}},
		{name: "COPY with --chmod and a space passes", instructions: []string{"COPY --chmod 0644 a.jq /a.jq"}},
		{name: "COPY without --chmod is reported", instructions: []string{"COPY run.sh /run.sh"}, want: 1},
		{
			name:         "COPY with only another flag is reported",
			instructions: []string{"COPY --chown=0:0 run.sh /run.sh"},
			want:         1,
		},
		{name: "lower-case copy without --chmod is reported", instructions: []string{"copy run.sh /run.sh"}, want: 1},
		{name: "ADD is reported even with --chmod", instructions: []string{"ADD --chmod=0644 root.tar /"}, want: 1},
		{
			name:         "every offender is reported",
			instructions: []string{"RUN true", "ADD a.tar /", "COPY b /b", "COPY --chmod=0644 c /c"},
			want:         2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := addonFileModeProblems(tt.instructions); len(got) != tt.want {
				t.Errorf("addonFileModeProblems(%q) = %q, want %d problems", tt.instructions, got, tt.want)
			}
		})
	}
}

// TestAddonContextCopiesEveryCopySource pins scenario 6: a COPY source the
// Makefile forgets to put in the build context fails here, not at image build
// time on the Pi (#773).
func TestAddonContextCopiesEveryCopySource(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("skipping: make is not on PATH")
	}
	// -n prints the recipe with every variable expanded, $(BINARY) included,
	// and runs nothing — the build-linux-arm64 prerequisite is printed too.
	cmd := exec.Command("make", "-n", "addon-context")
	cmd.Dir = makefileRoot(t)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make -n addon-context: %v\noutput:\n%s", err, out)
	}

	copied := map[string]bool{}
	manifestTarget := false
	for line := range strings.Lines(string(out)) {
		fields := strings.Fields(line)
		if slices.Contains(fields, "addon-manifest") {
			manifestTarget = true
		}
		sources, ok := cpIntoDir(fields, "/addon/")
		if !ok {
			continue
		}
		for _, src := range sources {
			copied[filepath.Base(src)] = true
		}
	}
	if len(copied) == 0 {
		t.Fatalf("make -n addon-context printed no cp into bin/addon/:\n%s", out)
	}

	want := []string{"Dockerfile"}
	for _, instruction := range dockerfileInstructions(string(readAddonFile(t, "Dockerfile"))) {
		want = append(want, addonCopySources(instruction)...)
	}
	for _, name := range want {
		t.Run("copies "+name, func(t *testing.T) {
			// Attributes checked: the base names of the cp into bin/addon/
			if !copied[name] {
				t.Errorf("make addon-context does not copy %q into the build context; the image build "+
					"would fail on it (#773)", name)
			}
		})
	}

	t.Run("config.yaml comes from addon-manifest", func(t *testing.T) {
		// Attributes checked: a printed line with an addon-manifest field, and
		// config.yaml's absence from the cp
		if !manifestTarget {
			t.Errorf("make -n addon-context printed no sub-make of addon-manifest; config.yaml must reach "+
				"the build context through it, without its image key (#776):\n%s", out)
		}
		if copied["config.yaml"] {
			t.Errorf("make addon-context copies deploy/addon/config.yaml as it is; its image key would make " +
				"the Supervisor pull from ghcr.io instead of building the local folder (#776)")
		}
	})
}

// TestAddonManifestTargetDropsTheImageKey pins scenario 7: the manifest the
// local add-on folder carries is the deployed one minus its `image` key, so a
// host the folder is pushed to builds it instead of pulling a published image.
func TestAddonManifestTargetDropsTheImageKey(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("skipping: make is not on PATH")
	}
	binDir := t.TempDir()
	cmd := exec.Command("make", "BIN_DIR="+binDir, "addon-manifest")
	cmd.Dir = makefileRoot(t)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make BIN_DIR=%s addon-manifest: %v\noutput:\n%s", binDir, err, out)
	}
	built, err := os.ReadFile(filepath.Join(binDir, "addon", "config.yaml"))
	if err != nil {
		t.Fatalf("read the manifest addon-manifest wrote: %v", err)
	}

	isImage := func(line string) bool { return strings.HasPrefix(line, "image:") }
	deployed := strings.Split(string(readAddonFile(t, "config.yaml")), "\n")
	got := strings.Split(string(built), "\n")
	want := slices.DeleteFunc(slices.Clone(deployed), isImage)

	tests := []struct {
		// name is the subtest name.
		name string
		// ok reports whether the expectation holds.
		ok bool
		// why is the failure message.
		why string
	}{
		{
			name: "the deployed manifest has an image line",
			ok:   slices.ContainsFunc(deployed, isImage),
			why:  "deploy/addon/config.yaml has no line starting with image:, so there is nothing to drop",
		},
		{
			name: "every other line is kept as it is",
			ok:   slices.Equal(got, want),
			why:  "the written manifest is not deploy/addon/config.yaml minus its image: lines",
		},
		{
			name: "the version line is kept",
			ok:   slices.ContainsFunc(got, func(line string) bool { return strings.HasPrefix(line, "version:") }),
			why:  "the written manifest has no version: line",
		},
		{
			name: "no image line is left",
			ok:   !slices.ContainsFunc(got, isImage),
			why:  "the written manifest still has a line starting with image:",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the lines of the deployed and the written manifest
			if !tt.ok {
				t.Errorf("%s (#776)\nwritten:\n%s", tt.why, built)
			}
		})
	}
}

// addonPushScript is push.sh's path relative to the repository root, the
// directory it must run from.
const addonPushScript = addonDir + "/push.sh"

// addonPushDest is the add-on folder push.sh copies to on the host.
const addonPushDest = "/addons/mediaplayer"

// addonPushStubbed are the commands push.sh may reach that the push tests
// replace with logging stand-ins, so no test ever connects to a host, copies
// a file or builds anything.
var addonPushStubbed = []string{"ssh", "scp", "make", "go"}

// addonPushStubs writes a logging stand-in for each of names into a fresh
// temporary directory and returns that directory and the log every stand-in
// appends to: one line per call, the command's name and then each argument,
// tab-separated, so an argument holding spaces (ssh's remote command) stays one
// field. Every stand-in exits 0.
func addonPushStubs(t *testing.T, names ...string) (dir, log string) {
	t.Helper()

	dir = t.TempDir()
	log = filepath.Join(dir, "calls.log")
	for _, name := range names {
		script := "#!/bin/sh\n" +
			"{ printf %s " + name + "; for arg in \"$@\"; do printf '\\t%s' \"$arg\"; done; printf '\\n'; } >>'" +
			log + "'\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatalf("write %s stand-in: %v", name, err)
		}
	}
	return dir, log
}

// addonPushEnv returns the test's environment with stubDir first on PATH (the
// rest of PATH kept, so sh, mktemp and rm still resolve), HOST and PORT
// dropped so neither can leak in from the shell running the tests, and TMPDIR
// pointed at a fresh temporary directory for push.sh's control-socket
// directory, where mktemp honours it (macOS's does not; push.sh removes the
// directory on exit either way).
func addonPushEnv(t *testing.T, stubDir string) []string {
	t.Helper()

	return scrubbedEnv(os.Environ(), []string{"HOST", "PORT"},
		"PATH="+stubDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"TMPDIR="+t.TempDir())
}

// addonPushCalls reads the stand-ins' log, one argv per call with the
// command's name first, or nil when nothing was called.
func addonPushCalls(t *testing.T, log string) [][]string {
	t.Helper()

	raw, err := os.ReadFile(log)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("read stand-in log: %v", err)
	}
	var calls [][]string
	for line := range strings.Lines(string(raw)) {
		calls = append(calls, strings.Split(strings.TrimSuffix(line, "\n"), "\t"))
	}
	return calls
}

// addonPushCallsTo returns the calls in calls made to name.
func addonPushCallsTo(calls [][]string, name string) [][]string {
	var matched [][]string
	for _, call := range calls {
		if call[0] == name {
			matched = append(matched, call)
		}
	}
	return matched
}

// addonPushRun runs push.sh with args from the repository root, with every
// command in addonPushStubbed replaced by a logging stand-in, and returns its
// exit status, its stderr and the calls the stand-ins logged. It skips the
// test when sh is not on PATH.
func addonPushRun(t *testing.T, args ...string) (status int, stderr string, calls [][]string) {
	t.Helper()

	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("skipping: sh is not on PATH")
	}
	stubDir, log := addonPushStubs(t, addonPushStubbed...)
	cmd := exec.Command(sh, append([]string{addonPushScript}, args...)...)
	cmd.Dir = makefileRoot(t)
	cmd.Env = addonPushEnv(t, stubDir)
	var errOut strings.Builder
	cmd.Stderr = &errOut
	err = cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		status = exitErr.ExitCode()
	default:
		t.Fatalf("sh %s %s: %v", addonPushScript, strings.Join(args, " "), err)
	}
	return status, errOut.String(), addonPushCalls(t, log)
}

// addonScpOperands splits an scp call's arguments, its name excluded, into the
// sources and the final target, skipping -O and the -o and -P options with
// their values.
func addonScpOperands(args []string) (sources []string, target string) {
	var operands []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-O":
		case "-o", "-P":
			i++
		default:
			operands = append(operands, args[i])
		}
	}
	if len(operands) == 0 {
		return nil, ""
	}
	return operands[:len(operands)-1], operands[len(operands)-1]
}

// TestAddonPushReleaseTarget pins scenario 8: `make addon-push-release` hands
// HOST and the default port to push.sh --release, and refuses to run without a
// HOST (#956).
func TestAddonPushReleaseTarget(t *testing.T) {
	t.Parallel()

	makePath, err := exec.LookPath("make")
	if err != nil {
		t.Skip("skipping: make is not on PATH")
	}
	root := makefileRoot(t)

	t.Run("make -n prints push.sh --release HOST 22", func(t *testing.T) {
		t.Parallel()

		// Attributes checked: the fields of a printed recipe line
		// make -n runs nothing, so no stand-ins are needed; the environment is
		// still scrubbed so an inherited HOST or PORT cannot change the line.
		cmd := exec.Command(makePath, "-n", "addon-push-release", "HOST=h")
		cmd.Dir = root
		cmd.Env = addonPushEnv(t, t.TempDir())
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("make -n addon-push-release HOST=h: %v\noutput:\n%s", err, out)
		}
		want := []string{addonPushScript, "--release", "h", "22"}
		for line := range strings.Lines(string(out)) {
			if slices.Equal(strings.Fields(line), want) {
				return
			}
		}
		t.Errorf("make -n addon-push-release HOST=h printed no line %q:\n%s", strings.Join(want, " "), out)
	})

	t.Run("without HOST the target fails and names HOST", func(t *testing.T) {
		t.Parallel()

		// Attributes checked: the exit status, the combined output
		// The stand-ins are there in case the guard is missing: push.sh must
		// still reach no host.
		stubDir, _ := addonPushStubs(t, "ssh", "scp", "go")
		cmd := exec.Command(makePath, "addon-push-release")
		cmd.Dir = root
		cmd.Env = addonPushEnv(t, stubDir)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("make addon-push-release without HOST succeeded, want a non-zero exit:\n%s", out)
		}
		if _, ok := errors.AsType[*exec.ExitError](err); !ok {
			t.Fatalf("make addon-push-release: %v", err)
		}
		if !strings.Contains(string(out), "HOST") {
			t.Errorf("make addon-push-release without HOST printed nothing naming HOST:\n%s", out)
		}
	})
}

// TestAddonPushTargetsRequireHost pins scenario 11: each of the three push
// targets refuses to run without a HOST, names HOST and itself in what it
// prints, and reaches no host (#1073).
func TestAddonPushTargetsRequireHost(t *testing.T) {
	t.Parallel()

	makePath, err := exec.LookPath("make")
	if err != nil {
		t.Skip("skipping: make is not on PATH")
	}
	root := makefileRoot(t)

	// targets are the Makefile targets that copy to a Home Assistant host and
	// so must refuse to run without HOST.
	targets := []string{"addon-push", "addon-push-measure", "addon-push-release"}
	for _, target := range targets {
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			// The stand-ins are there in case the guard is missing: push.sh must
			// still reach no host and build nothing. Attributes checked: the exit
			// status, the combined output, the stand-in log.
			stubDir, log := addonPushStubs(t, "ssh", "scp", "go")
			cmd := exec.Command(makePath, target)
			cmd.Dir = root
			cmd.Env = addonPushEnv(t, stubDir)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("make %s without HOST succeeded, want a non-zero exit:\n%s", target, out)
			}
			if _, ok := errors.AsType[*exec.ExitError](err); !ok {
				t.Fatalf("make %s: %v", target, err)
			}
			// make's own "*** [<target>] Error 2" line names the target too,
			// so the guard's message is matched by its own text.
			if want := target + ": set HOST"; !strings.Contains(string(out), want) {
				t.Errorf("make %s without HOST printed no %q:\n%s", target, want, out)
			}
			if calls := addonPushCalls(t, log); len(calls) != 0 {
				t.Errorf("make %s without HOST called stand-ins %q, want none", target, calls)
			}
		})
	}
}

// TestAddonPushReleaseScript pins scenario 9: push.sh --release copies only
// the deployed manifest, image key and all, so the Supervisor pulls the
// published image, removes what a local push left beside it, and builds
// nothing (#956).
func TestAddonPushReleaseScript(t *testing.T) {
	t.Parallel()

	status, stderr, calls := addonPushRun(t, "--release", "h", "22")

	t.Run("exits 0", func(t *testing.T) {
		// Attributes checked: the exit status
		if status != 0 {
			t.Errorf("push.sh --release h 22 exited %d, want 0\nstderr:\n%s", status, stderr)
		}
	})

	t.Run("copies only the deployed manifest", func(t *testing.T) {
		// Attributes checked: the number of scp calls, their sources and target,
		// the source file's image line
		scps := addonPushCallsTo(calls, "scp")
		if len(scps) != 1 {
			t.Fatalf("scp ran %d times (%q), want exactly once", len(scps), scps)
		}
		sources, target := addonScpOperands(scps[0][1:])
		if want := []string{addonDir + "/config.yaml"}; !slices.Equal(sources, want) {
			t.Errorf("scp sources = %q, want exactly %q: the deployed manifest, whose image key makes the "+
				"Supervisor pull the published image", sources, want)
		}
		if want := "h:" + addonPushDest + "/"; target != want {
			t.Errorf("scp target = %q, want %q", target, want)
		}
		isImage := func(line string) bool { return strings.HasPrefix(line, "image:") }
		if lines := strings.Split(string(readAddonFile(t, "config.yaml")), "\n"); !slices.ContainsFunc(lines, isImage) {
			t.Errorf("%s/config.yaml has no line starting with image:, so the copied manifest would make the "+
				"Supervisor build rather than pull", addonDir)
		}
	})

	t.Run("removes the files a local push left", func(t *testing.T) {
		// Attributes checked: the ssh calls carrying rm -f, their remote command
		// The `-O exit` cleanup call never carries rm -f, and the first call
		// carries rm -rf, so selecting on rm -f alone leaves only the removal.
		var removals [][]string
		for _, call := range addonPushCallsTo(calls, "ssh") {
			if slices.ContainsFunc(call[1:], func(arg string) bool { return strings.Contains(arg, "rm -f") }) {
				removals = append(removals, call)
			}
		}
		if len(removals) != 1 {
			t.Fatalf("ssh calls carrying rm -f = %q, want exactly one; every ssh call: %q",
				removals, addonPushCallsTo(calls, "ssh"))
		}
		remote := removals[0][len(removals[0])-1]
		for _, name := range []string{"Dockerfile", "run.sh", "options-to-config.jq", addonBinary} {
			if path := addonPushDest + "/" + name; !strings.Contains(remote, path) {
				t.Errorf("remote command %q does not name %s; a build input a local push left "+
					"would stay in the add-on folder, stale, while the Supervisor pulls the image", remote, path)
			}
		}
	})

	t.Run("builds nothing", func(t *testing.T) {
		// Attributes checked: the number of make and go calls
		for _, name := range []string{"make", "go"} {
			if got := addonPushCallsTo(calls, name); len(got) != 0 {
				t.Errorf("%s ran %q, want no call: a release push copies the manifest alone", name, got)
			}
		}
	})
}

// TestAddonPushRejectsFlagCombos pins scenario 10: --release and --measure
// exclude each other, whichever comes first, an unknown flag or a host starting
// with `-` is a usage error rather than a host name or an ssh option, and a
// missing host or a surplus argument is a usage error too (#956).
func TestAddonPushRejectsFlagCombos(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// args are push.sh's arguments.
		args []string
	}{
		{name: "--release then --measure", args: []string{"--release", "--measure", "h"}},
		{name: "--measure then --release", args: []string{"--measure", "--release", "h"}},
		{name: "an unknown flag", args: []string{"--bogus", "h"}},
		{name: "--release without a host", args: []string{"--release"}},
		{name: "--release then a host starting with -", args: []string{"--release", "-oProxyCommand=x"}},
		{name: "--release with too many arguments", args: []string{"--release", "h", "22", "extra"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Attributes checked: the exit status, stderr, the stand-in calls
			args := strings.Join(tt.args, " ")
			status, stderr, calls := addonPushRun(t, tt.args...)
			if status != 2 {
				t.Errorf("push.sh %s exited %d, want 2\nstderr:\n%s", args, status, stderr)
			}
			if !strings.Contains(stderr, "usage:") {
				t.Errorf("push.sh %s stderr = %q, want it to contain usage:", args, stderr)
			}
			if len(calls) != 0 {
				t.Errorf("push.sh %s called %q, want nothing run before the usage error", args, calls)
			}
		})
	}
}

// TestAddonImageTargetBuildsArm64 pins scenario 12: the add-on image is built
// for linux/arm64 whatever host builds it, both by `make addon-image` and by
// the sub-make of addon-publish, the by-hand release (#1582).
func TestAddonImageTargetBuildsArm64(t *testing.T) {
	t.Parallel()

	version, _ := publishReleaseRef(t)

	tests := []struct {
		// name is the subtest name.
		name string
		// args are the arguments of the dry run, the target last.
		args []string
	}{
		{name: "addon-image", args: []string{"DOCKER=docker", "addon-image"}},
		// make -n still runs a $(MAKE) line, so the sub-make's build line is
		// printed too.
		{name: "addon-publish", args: []string{"DOCKER=docker", "TAG=v" + version, "addon-publish"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Attributes checked: the number of docker build lines, that line's
			// --platform value and its last field
			out := makeDryRun(t, tt.args...)
			var builds []string
			for line := range strings.Lines(out) {
				if lineFieldsPrefix(line, "docker", "build") {
					builds = append(builds, strings.TrimSpace(line))
				}
			}
			if len(builds) != 1 {
				t.Fatalf("make -n %s printed %d `docker build` lines (%q), want exactly one, the add-on image:\n%s",
					strings.Join(tt.args, " "), len(builds), builds, out)
			}
			fields := strings.Fields(builds[0])
			if got := platformFlag(fields); got != "linux/arm64" {
				t.Errorf("%q builds --platform %q, want exactly linux/arm64; the base is multi-arch and the release "+
					"workflow runs on amd64, so an amd64 base with an arm64 binary would be published under the "+
					"aarch64 tag and fail to start on the Pi (#1582)", builds[0], got)
			}
			if context := strings.TrimSuffix(fields[len(fields)-1], "/"); !strings.HasSuffix(context, "/bin/addon") {
				t.Errorf("%q builds context %q, want $(BIN_DIR)/addon, which addon-context assembles",
					builds[0], context)
			}
		})
	}
}

// containsAll reports whether s contains every one of terms.
func containsAll(s string, terms []string) bool {
	for _, term := range terms {
		if !strings.Contains(s, term) {
			return false
		}
	}
	return true
}

// addonConfigAssignment matches an assignment to MEDIAPLAYER_CONFIG, bare or
// exported, at the start of a shell line, capturing the assigned value.
var addonConfigAssignment = regexp.MustCompile(`(?m)^\s*(?:export\s+)?MEDIAPLAYER_CONFIG=(\S+)`)

// addonJqLine matches run.sh's translation line, `jq -f <program> <input> >
// <output>`, capturing the program path and the redirect target.
var addonJqLine = regexp.MustCompile(`^\s*jq\s+-f\s+(\S+)\s+\S+\s*>\s*(\S+)\s*$`)

// addonRemoveLine matches an `rm -f <path>` line, capturing the path.
var addonRemoveLine = regexp.MustCompile(`^\s*rm\s+-f\s+(\S+)\s*$`)

// addonPathExport matches an `export PATH=<value>` line, capturing the value,
// so run.sh's own PATH is what the server's exec.LookPath of ffprobe and
// ffmpeg, and the script's jq and rm, resolve through (#345).
var addonPathExport = regexp.MustCompile(`^\s*export\s+PATH=(\S+)\s*$`)

// addonWantPath is the exact PATH run.sh exports: the two directories the
// Debian base installs ffprobe, ffmpeg, jq and rm into, and nothing an
// inherited environment could add (#345).
const addonWantPath = "/usr/bin:/bin"

// addonPathAssignment matches any line that assigns PATH at its start: an
// `export PATH=`, a bare `PATH=`, or a `PATH=<value> <command>` prefix. A
// comment line starts with `#` and so never matches. Counting its matches
// catches a later line re-widening the PATH run.sh fixed (#345).
var addonPathAssignment = regexp.MustCompile(`^\s*(?:export\s+)?PATH=`)

// TestAddonRunScriptExecsTheServer pins scenario 5: run.sh fails fast,
// writes the translated configuration privately, points the server at it,
// and hands its process over to the server.
func TestAddonRunScriptExecsTheServer(t *testing.T) {
	t.Parallel()

	script := string(readAddonFile(t, "run.sh"))
	lines := strings.Split(script, "\n")

	t.Run("first line is the POSIX shebang", func(t *testing.T) {
		if got := strings.TrimRight(lines[0], "\r"); got != "#!/bin/sh" {
			t.Errorf("first line = %q, want #!/bin/sh", got)
		}
	})

	for _, want := range []string{"set -eu", "umask 077", "set -C", "options-to-config.jq", "/data/options.json"} {
		t.Run("contains "+want, func(t *testing.T) {
			if !strings.Contains(script, want) {
				t.Errorf("run.sh does not contain %q", want)
			}
		})
	}

	configPath := ""
	if match := addonConfigAssignment.FindStringSubmatch(script); match != nil {
		configPath = match[1]
	}
	jqIndex, jqProgram, jqTarget := -1, "", ""
	for i, line := range lines {
		if match := addonJqLine.FindStringSubmatch(line); match != nil {
			jqIndex, jqProgram, jqTarget = i, match[1], match[2]
			break
		}
	}

	t.Run("sets MEDIAPLAYER_CONFIG", func(t *testing.T) {
		if configPath == "" {
			t.Errorf("run.sh never assigns MEDIAPLAYER_CONFIG")
		}
	})

	t.Run("jq writes the file MEDIAPLAYER_CONFIG names", func(t *testing.T) {
		if jqIndex < 0 {
			t.Fatalf("run.sh has no `jq -f <program> <input> > <output>` line")
		}
		if jqTarget != configPath {
			t.Errorf("jq writes %q but MEDIAPLAYER_CONFIG = %q; the server would load a different file",
				jqTarget, configPath)
		}
	})

	t.Run("jq runs the program where the Dockerfile copies it", func(t *testing.T) {
		instructions := dockerfileInstructions(string(readAddonFile(t, "Dockerfile")))
		want := addonCopyDest(instructions, "options-to-config.jq")
		if jqIndex < 0 || want == "" || jqProgram != want {
			t.Errorf("jq -f %q, Dockerfile copies options-to-config.jq to %q; want the same path", jqProgram, want)
		}
	})

	t.Run("removes the config file before jq writes it", func(t *testing.T) {
		if jqIndex < 0 {
			t.Fatalf("run.sh has no `jq -f <program> <input> > <output>` line")
		}
		for _, line := range lines[:jqIndex] {
			if match := addonRemoveLine.FindStringSubmatch(line); match != nil && match[1] == jqTarget {
				return
			}
		}
		t.Errorf("no `rm -f %s` line before the jq line; a leftover file keeps its old mode through >", jqTarget)
	})

	// #345: the server finds ffprobe and ffmpeg with exec.LookPath, so the
	// PATH run.sh hands it decides which binaries run; it must be the
	// script's own, not whatever the base image or s6 left in the environment.
	pathIndex, pathValue := -1, ""
	removeIndex := -1
	for i, line := range lines {
		if match := addonPathExport.FindStringSubmatch(line); match != nil && pathIndex < 0 {
			pathIndex, pathValue = i, match[1]
		}
		if addonRemoveLine.MatchString(line) && removeIndex < 0 {
			removeIndex = i
		}
	}

	t.Run("exports a fixed PATH", func(t *testing.T) {
		if pathIndex < 0 {
			t.Fatalf("run.sh has no `export PATH=<dirs>` line; the server would resolve ffprobe and ffmpeg " +
				"through a PATH inherited from the base image or s6 (#345)")
		}
		if pathValue != addonWantPath {
			t.Errorf("run.sh exports PATH=%s, want PATH=%s (#345)", pathValue, addonWantPath)
		}
	})

	t.Run("sets PATH before the first command", func(t *testing.T) {
		if pathIndex < 0 {
			t.Fatalf("run.sh has no `export PATH=<dirs>` line (#345)")
		}
		if removeIndex < 0 || jqIndex < 0 {
			t.Fatalf("run.sh lacks the `rm -f` line (index %d) or the jq line (index %d)", removeIndex, jqIndex)
		}
		if pathIndex > removeIndex || pathIndex > jqIndex {
			t.Errorf("export PATH is on line %d, after the rm -f line %d or the jq line %d; those would "+
				"resolve through the inherited PATH (#345)", pathIndex+1, removeIndex+1, jqIndex+1)
		}
	})

	t.Run("every PATH entry is absolute", func(t *testing.T) {
		if pathIndex < 0 {
			t.Fatalf("run.sh has no `export PATH=<dirs>` line (#345)")
		}
		for i, entry := range strings.Split(pathValue, ":") {
			if !strings.HasPrefix(entry, "/") {
				t.Errorf("PATH entry %d of %q is %q, want an absolute directory; an empty or relative "+
					"entry resolves against the current directory (#345)", i, pathValue, entry)
			}
		}
	})

	t.Run("assigns PATH exactly once", func(t *testing.T) {
		var assigned []int
		for i, line := range lines {
			if addonPathAssignment.MatchString(line) {
				assigned = append(assigned, i+1)
			}
		}
		if len(assigned) != 1 {
			t.Errorf("run.sh assigns PATH on lines %v, want exactly one assignment; a second one could "+
				"re-widen the fixed PATH for the server or a command (#345)", assigned)
		}
	})

	t.Run("ends by exec-ing mediaserver", func(t *testing.T) {
		last := ""
		for _, line := range lines {
			if trimmed := strings.TrimSpace(line); trimmed != "" && !strings.HasPrefix(trimmed, "#") {
				last = trimmed
			}
		}
		if !strings.HasPrefix(last, "exec ") || !strings.Contains(last, "mediaserver") {
			t.Errorf("last command line = %q, want an exec of mediaserver", last)
		}
	})

	t.Run("never exports the admin token", func(t *testing.T) {
		if strings.Contains(script, config.EnvAdminToken) {
			t.Errorf("run.sh mentions %s; the token travels in the configuration file, "+
				"not the environment", config.EnvAdminToken)
		}
	})
}
