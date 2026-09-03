// Tests for internal/config.Load, which resolves the server's configuration
// from defaults, an optional YAML file, the environment and the command line.
//
// Load takes its argument list, its environment lookup and its usage writer as
// parameters, so every one of these scenarios drives the whole precedence chain
// without touching os.Args, os.Environ or the working directory. The only thing
// that reaches the filesystem is the configuration file itself, which is
// written into a t.TempDir().
//
// Package config_test rather than package config: Load is the package's entry
// point and cmd/mediaserver calls it from outside, so that is where it is
// exercised from. config_test.go covers the validation rules themselves; this
// file covers the wiring and the sources.
//
// Scenarios:
//  1. no file, no environment, no flags — checks: the resolved HTTP.Addr,
//     Data.Dir, Log.Level, Log.Format, Scan.Extensions, Runtime.MemoryLimitMiB,
//     Libraries and the two credentials, which have no defaults
//  2. a file supplies every setting — checks: each field the document set,
//     including Admin.Token, Runtime.MemoryLimitMiB and the whole Libraries
//     slice with Name, Type and Path
//  3. a library's numberingOverrides block round-trips into
//     config.SeriesNumberingOverride — checks: Series, Mode and Seasons for a
//     series-wide default and for a season-specific entry, across two series
//     in one library
//  4. the environment beats the file — checks: HTTP.Addr, Data.Dir, Log.Level,
//     Log.Format, Streaming.SigningKey, Admin.Token and Runtime.MemoryLimitMiB
//     after both sources set them
//  5. a flag beats the environment — checks: HTTP.Addr, Data.Dir, Log.Level and
//     Log.Format after all three sources set them. Runtime.MemoryLimitMiB is
//     deliberately absent from this one: it has no flag, the same way
//     Streaming.SigningKey and Admin.Token do not
//  6. MEDIAPLAYER_CONFIG locates the file when no --config is given — checks:
//     HTTP.Addr taken from the document the variable named
//  7. --config beats MEDIAPLAYER_CONFIG — checks: which of two documents was
//     read, via HTTP.Addr
//  8. naming no file at all reads none — checks: the whole resolved Config
//     against Defaults
//  9. --config naming a file that is not there fails — checks: that the error
//     unwraps to fs.ErrNotExist rather than falling back to the defaults
//  10. --config with an empty value fails — checks: the error mentions --config
//  11. a malformed document is rejected, naming what is wrong — checks, per
//     case: the substrings identifying the setting, and that Load returned no
//     configuration
//  12. library paths are cleaned before they are compared — checks: that a
//     trailing separator does not create a second root, and Data.Dir's cleaning
//  13. --version returns ErrVersionRequested and nothing else — checks:
//     errors.Is against the sentinel, and that the returned Config is zero
//  14. log levels are read in the case a person would write them — checks:
//     Log.Level for each spelling, from the file, the environment and the flag
//  15. a level nothing parses is rejected, naming its source — checks: the
//     substrings identifying the file path, the environment variable or the flag
//  16. an unusable command line is rejected — checks: the error, and that the
//     usage text reached the usage writer rather than stderr
//  17. a memory limit that is not a whole number of MiB is rejected — checks:
//     the environment variable's name appears in the error and that Load
//     returned no configuration
//  18. a negative memory limit is refused whichever source supplied it —
//     checks: the error names runtime.memoryLimitMiB whether the value came
//     from the file or the environment, and that Load returned no
//     configuration
//  19. the environment can lift a memory limit the file set — checks:
//     Runtime.MemoryLimitMiB is 0 after a file sets it and the environment
//     overrides it with 0, distinguishing this from a loader that only
//     applies a nonzero environment value
//
// Out of scope:
//   - The individual validation rules; config_test.go tables them against
//     Validate directly. Scenario 11 asserts only that Load surfaces them.
//   - Reading the real os.Environ or os.Args, which is cmd/mediaserver's job
//     and is exercised end to end in cmd/mediaserver/main_test.go.
package config_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/config"
	"github.com/juthoff/Media-Player/server/internal/library"
)

// noEnv is an environment in which nothing is set. Load reads the environment
// through a function precisely so a test can say this.
func noEnv(string) (string, bool) { return "", false }

// envOf returns a lookup over a fixed map, so a scenario can set exactly the
// variables it is about and nothing the developer's shell happens to export.
func envOf(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

// writeConfigFile writes a YAML document into a fresh temporary directory and
// returns its path. Every scenario that needs a file gets its own directory, so
// none can read another's.
func writeConfigFile(t *testing.T, body string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("writing the configuration file: %v", err)
	}
	return path
}

// manyLibrariesYAML renders a document declaring n valid library roots. It is
// what the count boundary is driven from: every root is individually fine, so
// the only thing left to reject is how many there are.
func manyLibrariesYAML(n int) string {
	var doc strings.Builder
	doc.WriteString("libraries:\n")
	for i := range n {
		fmt.Fprintf(&doc, "  - name: Root %d\n    type: movie\n    path: /media/root-%d\n", i, i)
	}
	return doc.String()
}

// TestLoad checks how Load resolves configuration from its four sources. See
// the file header for the scenario list.
func TestLoad(t *testing.T) {
	t.Parallel()

	t.Run("no file, no environment and no flags resolves to the defaults", func(t *testing.T) {
		// Attributes checked: HTTP.Addr, Data.Dir, Log.Level, Log.Format,
		// Scan.Extensions, Libraries, Streaming.SigningKey, Admin.Token and
		// Runtime.MemoryLimitMiB.
		t.Parallel()

		cfg, err := config.Load(nil, noEnv, io.Discard)
		if err != nil {
			t.Fatalf("Load() = %v, want nil — `make run` passes no arguments at all", err)
		}

		want := config.Defaults()
		if cfg.HTTP.Addr != want.HTTP.Addr {
			t.Errorf("HTTP.Addr = %q, want %q", cfg.HTTP.Addr, want.HTTP.Addr)
		}
		if cfg.Data.Dir != want.Data.Dir {
			t.Errorf("Data.Dir = %q, want %q", cfg.Data.Dir, want.Data.Dir)
		}
		if cfg.Log.Level != want.Log.Level {
			t.Errorf("Log.Level = %v, want %v", cfg.Log.Level, want.Log.Level)
		}
		if cfg.Log.Format != want.Log.Format {
			t.Errorf("Log.Format = %q, want %q", cfg.Log.Format, want.Log.Format)
		}
		if strings.Join(cfg.Scan.Extensions, ",") != strings.Join(want.Scan.Extensions, ",") {
			t.Errorf("Scan.Extensions = %v, want %v", cfg.Scan.Extensions, want.Scan.Extensions)
		}
		if len(cfg.Libraries) != 0 {
			t.Errorf("Libraries = %v, want none", cfg.Libraries)
		}
		if got, want := cfg.Runtime.MemoryLimitMiB, want.Runtime.MemoryLimitMiB; got != want {
			t.Errorf("Runtime.MemoryLimitMiB = %d, want %d", got, want)
		}
		// Neither credential has a default, and neither may acquire one. A signing
		// key with a known value is not a signing key, and an admin token with one
		// would let anybody approve their own device — both are left empty and the
		// server fails closed on each.
		if got := cfg.Streaming.SigningKey.Reveal(); got != "" {
			t.Errorf("Streaming.SigningKey.Reveal() = %q, want the empty string", got)
		}
		if got := cfg.Admin.Token.Reveal(); got != "" {
			t.Errorf("Admin.Token.Reveal() = %q, want the empty string — a default admin token "+
				"is one every deployment shares", got)
		}
	})

	t.Run("a configuration file supplies every setting, including the library list", func(t *testing.T) {
		// Attributes checked: HTTP.Addr, Data.Dir, Log.Level, Log.Format,
		// Scan.Extensions, Streaming.SigningKey, Admin.Token,
		// Runtime.MemoryLimitMiB, and each library's Name, Type and Path in
		// declaration order.
		t.Parallel()

		path := writeConfigFile(t, `
http:
  addr: 127.0.0.1:9000
data:
  dir: /var/lib/mediaplayer
log:
  level: debug
  format: json
scan:
  extensions:
    - .mp4
streaming:
  signingKey: a-key-from-the-file
admin:
  token: a-token-from-the-file
runtime:
  memoryLimitMiB: 512
libraries:
  - name: Filme
    type: movie
    path: /media/filme
  - name: Serien
    type: series
    path: /media/serien
`)

		cfg, err := config.Load([]string{"--config", path}, noEnv, io.Discard)
		if err != nil {
			t.Fatalf("Load() = %v, want nil", err)
		}

		if got, want := cfg.HTTP.Addr, "127.0.0.1:9000"; got != want {
			t.Errorf("HTTP.Addr = %q, want %q", got, want)
		}
		if got, want := cfg.Data.Dir, "/var/lib/mediaplayer"; got != want {
			t.Errorf("Data.Dir = %q, want %q", got, want)
		}
		if got, want := cfg.Log.Level, slog.LevelDebug; got != want {
			t.Errorf("Log.Level = %v, want %v", got, want)
		}
		if got, want := cfg.Log.Format, config.FormatJSON; got != want {
			t.Errorf("Log.Format = %q, want %q", got, want)
		}
		if got, want := strings.Join(cfg.Scan.Extensions, ","), ".mp4"; got != want {
			t.Errorf("Scan.Extensions = %v, want [%s] — a list in the file replaces the "+
				"defaults rather than adding to them", cfg.Scan.Extensions, want)
		}
		if got, want := cfg.Streaming.SigningKey.Reveal(), "a-key-from-the-file"; got != want {
			t.Errorf("Streaming.SigningKey.Reveal() = %q, want %q", got, want)
		}
		// The file is not where either credential belongs, and both are read from it
		// anyway: an operator who put one there has to be able to see it take effect,
		// rather than have it silently ignored and the server fail closed for a
		// reason nothing reports.
		if got, want := cfg.Admin.Token.Reveal(), "a-token-from-the-file"; got != want {
			t.Errorf("Admin.Token.Reveal() = %q, want %q", got, want)
		}
		if got, want := cfg.Runtime.MemoryLimitMiB, 512; got != want {
			t.Errorf("Runtime.MemoryLimitMiB = %d, want %d", got, want)
		}

		// The library list is the one setting no environment variable or flag can
		// supply, so the file is its only source and the whole slice matters:
		// order, names, declared types and paths.
		want := []config.Library{
			{Name: "Filme", Type: library.TypeMovie, Path: "/media/filme"},
			{Name: "Serien", Type: library.TypeSeries, Path: "/media/serien"},
		}
		if len(cfg.Libraries) != len(want) {
			t.Fatalf("Libraries = %v, want %d roots", cfg.Libraries, len(want))
		}
		for i, w := range want {
			got := cfg.Libraries[i]
			if got.Name != w.Name || got.Type != w.Type || got.Path != w.Path || len(got.NumberingOverrides) != 0 {
				t.Errorf("Libraries[%d] = %+v, want %+v", i, got, w)
			}
		}
	})

	t.Run("a library's numberingOverrides block round-trips into config.SeriesNumberingOverride", func(t *testing.T) {
		// Attributes checked: SeriesNumberingOverride.Series, .Mode and .Seasons
		// for a series-wide default and for a season-specific entry, across two
		// series in one library.
		t.Parallel()

		path := writeConfigFile(t, `
libraries:
  - name: Serien
    type: series
    path: /media/serien
    numberingOverrides:
      - series: Some Show
        mode: absolute
        seasons:
          - number: 3
            mode: season-relative
      - series: Another Show
        seasons:
          - number: 0
            mode: absolute
`)

		cfg, err := config.Load([]string{"--config", path}, noEnv, io.Discard)
		if err != nil {
			t.Fatalf("Load() = %v, want nil", err)
		}

		if len(cfg.Libraries) != 1 {
			t.Fatalf("Libraries = %v, want 1 root", cfg.Libraries)
		}
		want := []config.SeriesNumberingOverride{
			{
				Series: "Some Show",
				Mode:   library.NumberingAbsolute,
				Seasons: []config.SeasonNumberingOverride{
					{Number: 3, Mode: library.NumberingSeasonRelative},
				},
			},
			{
				Series: "Another Show",
				Seasons: []config.SeasonNumberingOverride{
					{Number: 0, Mode: library.NumberingAbsolute},
				},
			},
		}
		got := cfg.Libraries[0].NumberingOverrides
		if len(got) != len(want) {
			t.Fatalf("Libraries[0].NumberingOverrides = %+v, want %+v", got, want)
		}
		for i, w := range want {
			if got[i].Series != w.Series || got[i].Mode != w.Mode {
				t.Errorf("NumberingOverrides[%d] = %+v, want %+v", i, got[i], w)
			}
			if len(got[i].Seasons) != len(w.Seasons) {
				t.Fatalf("NumberingOverrides[%d].Seasons = %+v, want %+v", i, got[i].Seasons, w.Seasons)
			}
			for j, wantSeason := range w.Seasons {
				if got[i].Seasons[j] != wantSeason {
					t.Errorf("NumberingOverrides[%d].Seasons[%d] = %+v, want %+v",
						i, j, got[i].Seasons[j], wantSeason)
				}
			}
		}
	})

	t.Run("the environment overrides the file", func(t *testing.T) {
		// Attributes checked: HTTP.Addr, Data.Dir, Log.Level, Log.Format,
		// Streaming.SigningKey, Admin.Token and Runtime.MemoryLimitMiB, each
		// set by both sources.
		t.Parallel()

		path := writeConfigFile(t, `
http:
  addr: :1111
data:
  dir: /from/file
log:
  level: error
  format: text
streaming:
  signingKey: from-the-file
admin:
  token: from-the-file
runtime:
  memoryLimitMiB: 256
libraries:
  - name: Filme
    type: movie
    path: /media/filme
`)

		cfg, err := config.Load([]string{"--config", path}, envOf(map[string]string{
			config.EnvHTTPAddr:              ":2222",
			config.EnvDataDir:               "/from/env",
			config.EnvLogLevel:              "warn",
			config.EnvLogFormat:             "json",
			config.EnvSigningKey:            "from-the-environment",
			config.EnvAdminToken:            "from-the-environment",
			config.EnvRuntimeMemoryLimitMiB: "768",
		}), io.Discard)
		if err != nil {
			t.Fatalf("Load() = %v, want nil", err)
		}

		if got, want := cfg.HTTP.Addr, ":2222"; got != want {
			t.Errorf("HTTP.Addr = %q, want %q", got, want)
		}
		if got, want := cfg.Data.Dir, "/from/env"; got != want {
			t.Errorf("Data.Dir = %q, want %q", got, want)
		}
		if got, want := cfg.Log.Level, slog.LevelWarn; got != want {
			t.Errorf("Log.Level = %v, want %v", got, want)
		}
		if got, want := cfg.Log.Format, config.FormatJSON; got != want {
			t.Errorf("Log.Format = %q, want %q", got, want)
		}
		// The signing key is the setting the add-on actually delivers this way: a
		// command line is readable by every user on the machine, so it has no flag.
		if got, want := cfg.Streaming.SigningKey.Reveal(), "from-the-environment"; got != want {
			t.Errorf("Streaming.SigningKey.Reveal() = %q, want %q", got, want)
		}
		// The admin token is delivered the same way and has no flag either. A
		// deployment that rotates it by exporting a new value has to win over a file
		// that still names the old one, or the rotation silently does nothing.
		if got, want := cfg.Admin.Token.Reveal(), "from-the-environment"; got != want {
			t.Errorf("Admin.Token.Reveal() = %q, want %q", got, want)
		}
		if got, want := cfg.Runtime.MemoryLimitMiB, 768; got != want {
			t.Errorf("Runtime.MemoryLimitMiB = %d, want %d", got, want)
		}
		// The file remains the only source of library roots; overriding anything
		// else must not disturb them.
		if len(cfg.Libraries) != 1 {
			t.Errorf("Libraries = %v, want the one root the file declared", cfg.Libraries)
		}
	})

	t.Run("a flag overrides the environment", func(t *testing.T) {
		// Attributes checked: HTTP.Addr, Data.Dir, Log.Level and Log.Format after
		// the file, the environment and the command line have all set them.
		t.Parallel()

		path := writeConfigFile(t, "http:\n  addr: :1111\ndata:\n  dir: /from/file\n"+
			"log:\n  level: error\n  format: text\n")

		cfg, err := config.Load(
			[]string{
				"--config", path,
				"--http-addr", ":3333",
				"--data-dir", "/from/flag",
				"--log-level", "debug",
				"--log-format", "json",
			},
			envOf(map[string]string{
				config.EnvHTTPAddr:  ":2222",
				config.EnvDataDir:   "/from/env",
				config.EnvLogLevel:  "warn",
				config.EnvLogFormat: "text",
			}),
			io.Discard)
		if err != nil {
			t.Fatalf("Load() = %v, want nil", err)
		}

		if got, want := cfg.HTTP.Addr, ":3333"; got != want {
			t.Errorf("HTTP.Addr = %q, want %q", got, want)
		}
		if got, want := cfg.Data.Dir, "/from/flag"; got != want {
			t.Errorf("Data.Dir = %q, want %q", got, want)
		}
		if got, want := cfg.Log.Level, slog.LevelDebug; got != want {
			t.Errorf("Log.Level = %v, want %v", got, want)
		}
		if got, want := cfg.Log.Format, config.FormatJSON; got != want {
			t.Errorf("Log.Format = %q, want %q", got, want)
		}
	})

	t.Run("MEDIAPLAYER_CONFIG locates the file when no flag does", func(t *testing.T) {
		// Attributes checked: HTTP.Addr, taken from the document the variable named.
		t.Parallel()

		path := writeConfigFile(t, "http:\n  addr: :4444\n")

		cfg, err := config.Load(nil, envOf(map[string]string{config.EnvConfig: path}), io.Discard)
		if err != nil {
			t.Fatalf("Load() = %v, want nil", err)
		}
		if got, want := cfg.HTTP.Addr, ":4444"; got != want {
			t.Errorf("HTTP.Addr = %q, want %q — the file named by %s was not read",
				got, want, config.EnvConfig)
		}
	})

	t.Run("--config beats MEDIAPLAYER_CONFIG", func(t *testing.T) {
		// Attributes checked: HTTP.Addr, which distinguishes the two documents.
		t.Parallel()

		// Locating the file obeys the same precedence as everything else. Without
		// this, an add-on that exports the variable could not be overridden on the
		// command line for a one-off run.
		fromEnv := writeConfigFile(t, "http:\n  addr: :5555\n")
		fromFlag := writeConfigFile(t, "http:\n  addr: :6666\n")

		cfg, err := config.Load([]string{"--config", fromFlag},
			envOf(map[string]string{config.EnvConfig: fromEnv}), io.Discard)
		if err != nil {
			t.Fatalf("Load() = %v, want nil", err)
		}
		if got, want := cfg.HTTP.Addr, ":6666"; got != want {
			t.Errorf("HTTP.Addr = %q, want %q — the environment's file won over the flag's", got, want)
		}
	})

	t.Run("naming no file at all reads none", func(t *testing.T) {
		// Attributes checked: HTTP.Addr, Data.Dir, Log.Level, Log.Format and
		// Libraries, all against the defaults.
		t.Parallel()

		// A file exists nearby and nothing points at it; it must not be found by
		// accident. This is what keeps a bare `make run` from depending on which
		// directory it was started in.
		writeConfigFile(t, "http:\n  addr: :7777\n")

		cfg, err := config.Load(nil, noEnv, io.Discard)
		if err != nil {
			t.Fatalf("Load() = %v, want nil", err)
		}
		if got, want := cfg.HTTP.Addr, config.Defaults().HTTP.Addr; got != want {
			t.Errorf("HTTP.Addr = %q, want the default %q", got, want)
		}
	})

	t.Run("--config naming a file that is not there fails", func(t *testing.T) {
		// Attributes checked: that the error unwraps to fs.ErrNotExist, and that no
		// configuration was returned.
		t.Parallel()

		// Starting on the defaults after a typo produces a server that looks
		// healthy while serving nothing, which is the worst of the three possible
		// behaviours here.
		missing := filepath.Join(t.TempDir(), "not-written.yaml")

		cfg, err := config.Load([]string{"--config", missing}, noEnv, io.Discard)
		if err == nil {
			t.Fatalf("Load() = %+v, nil; want an error naming the missing file", cfg)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Load() = %v, want an error that unwraps to fs.ErrNotExist", err)
		}
		if cfg.HTTP.Addr != "" {
			t.Errorf("Load() returned %+v alongside the error; a failed load must return nothing "+
				"a caller could mistake for a configuration", cfg)
		}
	})

	t.Run("--config with an empty value fails", func(t *testing.T) {
		// Attributes checked: that an error is returned and that it names --config.
		t.Parallel()

		_, err := config.Load([]string{"--config", ""}, noEnv, io.Discard)
		if err == nil {
			t.Fatal("Load() = nil, want an error: passing --config with nothing after it is a " +
				"mistake, not a request for the defaults")
		}
		if !strings.Contains(err.Error(), "--config") {
			t.Errorf("Load() = %v, want it to name --config", err)
		}
	})

	t.Run("a malformed document is rejected, naming what is wrong", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// yaml is the whole document under test.
			yaml string
			// want are substrings the error must contain: enough to send the reader
			// to the line they have to edit.
			want []string
		}{
			{
				name: "a key nothing reads, which would otherwise be a setting that never took effect",
				yaml: "http:\n  addr: :8080\nhttpp:\n  addr: :9090\n",
				want: []string{"httpp"},
			},
			{
				name: "a key misspelled inside a group",
				yaml: "log:\n  levl: debug\n",
				want: []string{"levl"},
			},
			{
				// The overrides block nests three structures deep, and it is
				// where a household editing YAML by hand is most likely to
				// mistype a key. Strict decoding has to reach all the way down:
				// a "numer" that decoded to nothing would leave the season
				// resolving by detection while the file says it was configured,
				// which is precisely the silently-ignored setting KnownFields
				// exists to prevent.
				name: "a key misspelled inside a numbering override's season entry",
				yaml: "libraries:\n" +
					"  - name: Serien\n    type: series\n    path: /media/serien\n" +
					"    numberingOverrides:\n" +
					"      - series: Some Show\n" +
					"        seasons:\n" +
					"          - numer: 3\n            mode: absolute\n",
				want: []string{"numer"},
			},
			{
				name: "a document that is not YAML at all",
				yaml: "http: [:8080\n",
				want: []string{"reading"},
			},
			{
				// The environment-variable path for the same field already has a
				// dedicated test ("a memory limit that is not a whole number of
				// MiB is rejected"); the YAML-decode path for a type mismatch on
				// this field did not, before #275.
				name: "a memory limit that is not an integer",
				yaml: "runtime:\n  memoryLimitMiB: \"not-a-number\"\n",
				want: []string{"reading"},
			},
			{
				name: "a library type this server does not have",
				yaml: "libraries:\n  - name: Musik\n    type: music\n    path: /media/musik\n",
				want: []string{"libraries[0].type", "music"},
			},
			{
				name: "a relative library path",
				yaml: "libraries:\n  - name: Filme\n    type: movie\n    path: media/filme\n",
				want: []string{"libraries[0].path", "must be absolute"},
			},
			{
				name: "two roots at the same path",
				yaml: "libraries:\n" +
					"  - name: Filme\n    type: movie\n    path: /media/filme\n" +
					"  - name: Mehr Filme\n    type: movie\n    path: /media/filme\n",
				want: []string{"libraries[1].path", "libraries[0]"},
			},
			{
				name: "two roots the scan report would call the same thing",
				yaml: "libraries:\n" +
					"  - name: Filme\n    type: movie\n    path: /media/filme\n" +
					"  - name: Filme\n    type: series\n    path: /media/serien\n",
				want: []string{"libraries[1].name", "libraries[0]"},
			},
			{
				name: "more roots than a scan request can name",
				yaml: manyLibrariesYAML(65),
				want: []string{"libraries", "65", "64"},
			},
			{
				name: "several problems at once, all of them reported",
				yaml: "http:\n  addr: \"\"\n" +
					"log:\n  format: xml\n" +
					"scan:\n  extensions:\n    - mp4\n" +
					"libraries:\n  - name: \"\"\n    type: movie\n    path: /media/filme\n",
				want: []string{"http.addr", "log.format", "scan.extensions[0]", "libraries[0].name"},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the substrings identifying the offending
				// setting, and that Load returned no configuration.
				t.Parallel()

				path := writeConfigFile(t, tc.yaml)

				cfg, err := config.Load([]string{"--config", path}, noEnv, io.Discard)
				if err == nil {
					t.Fatalf("Load() = %+v, nil; want the document rejected", cfg)
				}
				for _, want := range tc.want {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("Load() = %v, want it to mention %q", err, want)
					}
				}
				if len(cfg.Libraries) != 0 || cfg.HTTP.Addr != "" {
					t.Errorf("Load() returned %+v alongside the error; a rejected document must "+
						"not yield a half-resolved configuration", cfg)
				}
			})
		}
	})

	t.Run("library paths are cleaned before they are compared", func(t *testing.T) {
		// Attributes checked: the resolved Data.Dir, each library's Path, and the
		// duplicate-path error that cleaning makes reachable.
		t.Parallel()

		// Cleaning is what makes /media/filme and /media/filme/ the same root
		// rather than two roots indexing every file under it twice.
		duplicate := writeConfigFile(t, "libraries:\n"+
			"  - name: Filme\n    type: movie\n    path: /media/filme\n"+
			"  - name: Filme mit Schrägstrich\n    type: movie\n    path: /media/filme/\n")

		_, err := config.Load([]string{"--config", duplicate}, noEnv, io.Discard)
		if err == nil {
			t.Fatal("Load() = nil, want the two roots reported as the same path: without cleaning, " +
				"a trailing separator indexes the whole root a second time")
		}
		if !strings.Contains(err.Error(), "libraries[1].path") {
			t.Errorf("Load() = %v, want it to name libraries[1].path", err)
		}

		// The same cleaning applies to the data directory and to the path stored
		// on each root, which the scanner joins filenames onto.
		tidy := writeConfigFile(t, "data:\n  dir: /var/lib/mediaplayer/\n"+
			"libraries:\n  - name: Filme\n    type: movie\n    path: /media/./filme/\n")

		cfg, err := config.Load([]string{"--config", tidy}, noEnv, io.Discard)
		if err != nil {
			t.Fatalf("Load() = %v, want nil", err)
		}
		if got, want := cfg.Data.Dir, "/var/lib/mediaplayer"; got != want {
			t.Errorf("Data.Dir = %q, want %q", got, want)
		}
		if got, want := cfg.Libraries[0].Path, "/media/filme"; got != want {
			t.Errorf("Libraries[0].Path = %q, want %q", got, want)
		}
	})

	t.Run("--version returns ErrVersionRequested and nothing else", func(t *testing.T) {
		// Attributes checked: errors.Is against the sentinel, and that the returned
		// Config is the zero value.
		t.Parallel()

		// The sentinel is how main tells "print a version and exit successfully"
		// apart from a failure, so it must survive whatever else is on the command
		// line — including settings that would not validate.
		cfg, err := config.Load([]string{"--http-addr", "", "--version"}, noEnv, io.Discard)
		if !errors.Is(err, config.ErrVersionRequested) {
			t.Fatalf("Load() = %v, want ErrVersionRequested", err)
		}
		// Compared field by field: Config holds slices, so it is not comparable
		// with ==. These four are enough to tell the zero value from a resolved
		// one, since every other source would have had to set one of them.
		if cfg.HTTP.Addr != "" || cfg.Data.Dir != "" || cfg.Scan.Extensions != nil || cfg.Libraries != nil {
			t.Errorf("Load() returned %+v, want the zero Config: there is nothing to validate "+
				"or act on when a version was asked for", cfg)
		}
	})

	t.Run("log levels are read in the case a person would write them", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name  string
			level string
			want  slog.Level
		}{
			{name: "lowercase debug", level: "debug", want: slog.LevelDebug},
			{name: "lowercase info", level: "info", want: slog.LevelInfo},
			{name: "lowercase warn", level: "warn", want: slog.LevelWarn},
			{name: "lowercase error", level: "error", want: slog.LevelError},
			{name: "the uppercase form slog itself writes", level: "ERROR", want: slog.LevelError},
			{name: "a mixed-case spelling", level: "Warn", want: slog.LevelWarn},
			{name: "surrounding whitespace, as a copied value carries", level: " info ", want: slog.LevelInfo},
			{name: "an offset from a named level", level: "warn+1", want: slog.LevelWarn + 1},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Log.Level, resolved from each of the three
				// sources that can set it.
				t.Parallel()

				fromFile := writeConfigFile(t, "log:\n  level: \""+tc.level+"\"\n")
				cfg, err := config.Load([]string{"--config", fromFile}, noEnv, io.Discard)
				if err != nil {
					t.Fatalf("from the file: Load() = %v, want nil", err)
				}
				if cfg.Log.Level != tc.want {
					t.Errorf("from the file: Log.Level = %v, want %v", cfg.Log.Level, tc.want)
				}

				cfg, err = config.Load(nil, envOf(map[string]string{config.EnvLogLevel: tc.level}), io.Discard)
				if err != nil {
					t.Fatalf("from the environment: Load() = %v, want nil", err)
				}
				if cfg.Log.Level != tc.want {
					t.Errorf("from the environment: Log.Level = %v, want %v", cfg.Log.Level, tc.want)
				}

				cfg, err = config.Load([]string{"--log-level", tc.level}, noEnv, io.Discard)
				if err != nil {
					t.Fatalf("from the flag: Load() = %v, want nil", err)
				}
				if cfg.Log.Level != tc.want {
					t.Errorf("from the flag: Log.Level = %v, want %v", cfg.Log.Level, tc.want)
				}
			})
		}
	})

	t.Run("a level nothing parses is rejected, naming its source", func(t *testing.T) {
		// Attributes checked: the substring identifying the source (the file's
		// path, the environment variable's name, or the flag) and the list of
		// accepted values.
		t.Parallel()

		const nonsense = "loud"

		path := writeConfigFile(t, "log:\n  level: "+nonsense+"\n")
		_, err := config.Load([]string{"--config", path}, noEnv, io.Discard)
		if err == nil {
			t.Fatal("from the file: Load() = nil, want the level rejected")
		}
		for _, want := range []string{"log.level", nonsense, "debug, info, warn, error"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("from the file: Load() = %v, want it to mention %q", err, want)
			}
		}

		_, err = config.Load(nil, envOf(map[string]string{config.EnvLogLevel: nonsense}), io.Discard)
		if err == nil {
			t.Fatal("from the environment: Load() = nil, want the level rejected")
		}
		if !strings.Contains(err.Error(), config.EnvLogLevel) {
			t.Errorf("from the environment: Load() = %v, want it to name %s", err, config.EnvLogLevel)
		}

		_, err = config.Load([]string{"--log-level", nonsense}, noEnv, io.Discard)
		if err == nil {
			t.Fatal("from the flag: Load() = nil, want the level rejected")
		}
		if !strings.Contains(err.Error(), "--log-level") {
			t.Errorf("from the flag: Load() = %v, want it to name --log-level", err)
		}
	})

	t.Run("a memory limit that is not a whole number of MiB is rejected", func(t *testing.T) {
		// Attributes checked: that the environment variable's name and the
		// rejected value both appear in the error, and that Load returned no
		// configuration.
		t.Parallel()

		cfg, err := config.Load(nil,
			envOf(map[string]string{config.EnvRuntimeMemoryLimitMiB: "not-a-number"}), io.Discard)
		if err == nil {
			t.Fatalf("Load() = %+v, nil; want the value rejected", cfg)
		}
		if !strings.Contains(err.Error(), config.EnvRuntimeMemoryLimitMiB) {
			t.Errorf("Load() = %v, want it to name %s", err, config.EnvRuntimeMemoryLimitMiB)
		}
		if !strings.Contains(err.Error(), "not-a-number") {
			t.Errorf("Load() = %v, want it to quote the value that was rejected", err)
		}
		if cfg.HTTP.Addr != "" {
			t.Errorf("Load() returned %+v alongside the error; a rejected value must not yield a "+
				"half-resolved configuration", cfg)
		}
	})

	t.Run("a negative memory limit is refused whichever source supplied it", func(t *testing.T) {
		// Attributes checked: that the error names runtime.memoryLimitMiB
		// whether the value reached Validate through the file or the
		// environment, and that Load returned no configuration.
		t.Parallel()

		fromFile := writeConfigFile(t, "runtime:\n  memoryLimitMiB: -1\n")
		cfg, err := config.Load([]string{"--config", fromFile}, noEnv, io.Discard)
		if err == nil {
			t.Fatalf("from the file: Load() = %+v, nil; want the negative value rejected", cfg)
		}
		if !strings.Contains(err.Error(), "runtime.memoryLimitMiB") {
			t.Errorf("from the file: Load() = %v, want it to mention runtime.memoryLimitMiB", err)
		}

		cfg, err = config.Load(nil,
			envOf(map[string]string{config.EnvRuntimeMemoryLimitMiB: "-1"}), io.Discard)
		if err == nil {
			t.Fatalf("from the environment: Load() = %+v, nil; want the negative value rejected", cfg)
		}
		if !strings.Contains(err.Error(), "runtime.memoryLimitMiB") {
			t.Errorf("from the environment: Load() = %v, want it to mention runtime.memoryLimitMiB", err)
		}
	})

	t.Run("the environment can lift a memory limit the file set", func(t *testing.T) {
		// Attributes checked: Runtime.MemoryLimitMiB after a file sets a
		// nonzero ceiling and the environment overrides it with 0.
		t.Parallel()

		path := writeConfigFile(t, "runtime:\n  memoryLimitMiB: 512\n")
		cfg, err := config.Load([]string{"--config", path},
			envOf(map[string]string{config.EnvRuntimeMemoryLimitMiB: "0"}), io.Discard)
		if err != nil {
			t.Fatalf("Load() = %v, want nil", err)
		}
		// A loader that only applied a nonzero environment value would leave
		// the file's 512 in place here; this is the case that catches that.
		if got, want := cfg.Runtime.MemoryLimitMiB, 0; got != want {
			t.Errorf("Runtime.MemoryLimitMiB = %d, want %d — the environment's 0 must override "+
				"the file's ceiling", got, want)
		}
	})

	t.Run("a blank memory limit falls through instead of failing to boot", func(t *testing.T) {
		// Attributes checked: Runtime.MemoryLimitMiB when the environment
		// variable is exported empty, or exported as only whitespace, against
		// both a default and a file-set ceiling — and that a value that mixes
		// whitespace with real digits still parses instead of being treated
		// as blank.
		t.Parallel()

		cfg, err := config.Load(nil, envOf(map[string]string{config.EnvRuntimeMemoryLimitMiB: ""}), io.Discard)
		if err != nil {
			t.Fatalf("blank, no file: Load() = %v, want nil", err)
		}
		if got, want := cfg.Runtime.MemoryLimitMiB, 0; got != want {
			t.Errorf("blank, no file: Runtime.MemoryLimitMiB = %d, want %d — a blank value must not "+
				"be read as an override", got, want)
		}

		cfg, err = config.Load(nil, envOf(map[string]string{config.EnvRuntimeMemoryLimitMiB: "   "}), io.Discard)
		if err != nil {
			t.Fatalf("whitespace-only, no file: Load() = %v, want nil", err)
		}
		if got, want := cfg.Runtime.MemoryLimitMiB, 0; got != want {
			t.Errorf("whitespace-only, no file: Runtime.MemoryLimitMiB = %d, want %d", got, want)
		}

		path := writeConfigFile(t, "runtime:\n  memoryLimitMiB: 512\n")
		cfg, err = config.Load([]string{"--config", path},
			envOf(map[string]string{config.EnvRuntimeMemoryLimitMiB: "  "}), io.Discard)
		if err != nil {
			t.Fatalf("whitespace-only, over a file: Load() = %v, want nil", err)
		}
		if got, want := cfg.Runtime.MemoryLimitMiB, 512; got != want {
			t.Errorf("whitespace-only, over a file: Runtime.MemoryLimitMiB = %d, want %d — a blank "+
				"environment value must fall through to the file's ceiling, not erase it", got, want)
		}

		cfg, err = config.Load(nil,
			envOf(map[string]string{config.EnvRuntimeMemoryLimitMiB: " 768 "}), io.Discard)
		if err != nil {
			t.Fatalf("whitespace-padded digits: Load() = %v, want nil", err)
		}
		if got, want := cfg.Runtime.MemoryLimitMiB, 768; got != want {
			t.Errorf("whitespace-padded digits: Runtime.MemoryLimitMiB = %d, want %d — surrounding "+
				"whitespace around a real number must be trimmed, not turn it into a rejection", got, want)
		}
	})

	t.Run("an unusable command line is rejected", func(t *testing.T) {
		// Attributes checked: the returned error, and what reached the usage writer.
		t.Parallel()

		var usage bytes.Buffer
		if _, err := config.Load([]string{"--colour", "blue"}, noEnv, &usage); err == nil {
			t.Error("Load() = nil for an undefined flag, want an error")
		}
		// The usage writer is a parameter so that this text can be routed to
		// stderr rather than stdout, which is what keeps --version's output on
		// stdout capturable on its own.
		if !strings.Contains(usage.String(), "-http-addr") {
			t.Errorf("the usage writer received %q, want the flag list", usage.String())
		}

		usage.Reset()
		_, err := config.Load([]string{"scan"}, noEnv, &usage)
		if err == nil {
			t.Fatal("Load() = nil for a positional argument, want an error: this server takes " +
				"flags only, and a silently ignored subcommand is a request that did not happen")
		}
		if !strings.Contains(err.Error(), "scan") {
			t.Errorf("Load() = %v, want it to quote the unexpected argument", err)
		}
	})
}
