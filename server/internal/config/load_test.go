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
//  20. a blank memory limit falls through instead of failing to boot — checks:
//     Runtime.MemoryLimitMiB for an empty and a whitespace-only variable, over
//     both the default and a file-set ceiling, and that whitespace-padded
//     digits still parse
//  21. a memory limit too wide for an int is refused as out of range — checks,
//     per case: that the error names MEDIAPLAYER_RUNTIME_MEMORY_LIMIT_MIB,
//     quotes the value, says it is too large rather than not a number, and
//     that Load returned no configuration; plus the neighbouring boundary where
//     the value is a legal int and runtime.memoryLimitMiB's own ceiling is what
//     refuses it
//  22. an unset path stays unset rather than becoming the working directory —
//     checks: that an empty data.dir and an empty library path are reported as
//     empty, quoting neither "." nor the working directory, whichever source
//     left them blank
//  23. each connection cap resolves from the default, the file and the
//     environment — checks, per cap: HTTP.MaxConnections,
//     HTTP.MaxConnectionsPerAddress or HTTP.MaxConnectionsPerAddressGroup with
//     nothing set, with a file setting it, with a variable setting it, and with
//     the variable set over the file
//  24. a file can set every connection cap at once — checks:
//     HTTP.MaxConnections, HTTP.MaxConnectionsPerAddress,
//     HTTP.MaxConnectionsPerAddressGroup and HTTP.Addr from one http: block,
//     so no key can be read into another's field
//  25. the environment can lift a connection cap the file set — checks, per
//     cap: the resolved value is 0 after a file sets a ceiling and the
//     environment overrides it with 0
//  26. a blank connection cap falls through instead of failing to boot —
//     checks, per cap: the resolved value for an empty and a whitespace-only
//     variable, over both the default and a file-set ceiling, and that
//     whitespace-padded digits still parse
//  27. a connection cap that is not a whole number is rejected — checks, per
//     cap: that the error names the variable and quotes the value, and that
//     Load returned no configuration
//  28. a connection cap too wide for an int is refused as out of range —
//     checks, per cap and value: that the error names the variable, quotes the
//     value and says it is too large rather than unparseable, plus the
//     boundary where math.MaxInt parses and is applied
//  29. a negative connection cap is refused whichever source supplied it —
//     checks, per cap: that the error carries "<setting>: must not be negative"
//     whether the value came from the file or the environment, and that Load
//     returned no configuration
//  30. no connection cap has a flag — checks: that Load rejects
//     --http-max-connections, --http-max-connections-per-address and
//     --http-max-connections-per-address-group as undefined, and that the
//     usage text reached the usage writer
//  31. each streaming duration resolves from the default, the file and the
//     environment — checks, per duration: Streaming.Lifetime or
//     Streaming.IdleTimeout with nothing set, with a file setting it, with a
//     variable setting it, and with the variable set over the file
//  32. a file can set both streaming durations at once — checks:
//     Streaming.Lifetime, Streaming.IdleTimeout and Streaming.SigningKey from
//     one streaming: block, at two different durations, so neither key can be
//     read into the other's field
//  33. the environment can lift a streaming duration the file set — checks,
//     per duration: the resolved value is 0 after a file sets one and the
//     environment overrides it with "0s"
//  34. a blank streaming duration falls through instead of failing to boot —
//     checks, per duration: the resolved value for an empty and a
//     whitespace-only variable, over both the default and a file-set value,
//     and that a whitespace-padded duration still parses
//  35. a streaming duration the clock cannot read is rejected — checks, per
//     duration and value: that the error names the variable, quotes the value
//     and says it is not a duration, and that Load returned no configuration
//  36. a file whose streaming duration nothing parses is rejected, naming the
//     YAML path — checks, per duration: the substrings identifying the setting
//     and the file, and that a bare number written without a unit is refused
//     rather than read as nanoseconds
//  37. a negative streaming duration is refused whichever source supplied it —
//     checks, per duration: that the error carries "<setting>: must not be
//     negative" whether the value came from the file or the environment, and
//     that Load returned no configuration
//  38. both streaming durations are capped at an hour — checks:
//     Streaming.Lifetime at exactly streaming.MaxLifetime, the error naming
//     streaming.lifetime and quoting the cap one minute past it, then
//     Streaming.IdleTimeout at exactly its own hour cap and the error naming
//     streaming.idleTimeout and quoting that cap for a value of a year, and
//     that Load returned no configuration alongside either error
//  39. neither streaming duration has a flag — checks: that Load rejects
//     --streaming-lifetime and --streaming-idle-timeout as undefined, and that
//     the usage text reached the usage writer
//  40. a realistic base64 signing key round-trips verbatim — checks: that the
//     fixture is the shape openssl rand -base64 32 prints (44 characters,
//     carrying +, / and =, decoding to 32 bytes), and that
//     Streaming.SigningKey is byte-for-byte that value when it came from a
//     plain, a double-quoted or a single-quoted YAML scalar, or from
//     MEDIAPLAYER_STREAMING_SIGNING_KEY
//  41. the allowed hosts resolve from the file and the environment — checks:
//     HTTP.AllowedHosts normalised from the file, replaced by a comma-separated
//     variable with stray whitespace and an empty entry, left to the file by a
//     blank variable; that a malformed entry is refused by its index; the whole
//     error text for an entry outside ASCII, which quotes it with only its
//     ASCII letters lowercased — a Kelvin sign kept, each byte that is not
//     UTF-8 as a replacement character — and for an entry with a leading dot,
//     which names the three zones that need none; that the snake_case key is
//     unknown, and that there is no flag
//  42. the trusted proxies resolve from the file and the environment, on the
//     allowed hosts' terms (#85) — checks: HTTP.TrustedProxies trimmed from the
//     file; replaced by a comma-separated MEDIAPLAYER_HTTP_TRUSTED_PROXIES
//     with stray whitespace and an empty entry; left to the file by an empty, a
//     whitespace-only and a commas-only variable; that a malformed entry from
//     the variable or the file is refused naming http.trustedProxies[i]; and
//     that there is no flag
//  43. the trusted hops resolve from the file and the environment, on the
//     trusted proxies' terms (#765) — checks: config.EnvHTTPTrustedHops is
//     MEDIAPLAYER_HTTP_TRUSTED_HOPS; HTTP.TrustedHops trimmed from the file
//     with HTTP.TrustedProxies kept apart; replaced by a comma-separated
//     variable with stray whitespace and an empty entry; left to the file by an
//     empty and a commas-only variable; and that a malformed entry from the
//     variable or the file is refused naming http.trustedHops[i]
//  44. the child identity resolves from the file and the environment (#717) —
//     checks: config.EnvRuntimeChildUID and config.EnvRuntimeChildGID are
//     MEDIAPLAYER_RUNTIME_CHILD_UID and MEDIAPLAYER_RUNTIME_CHILD_GID;
//     Runtime.ChildUID and Runtime.ChildGID with nothing set, from
//     runtime.childUid/childGid beside an untouched runtime.memoryLimitMiB,
//     from the variables, the variables over the file, zeros lifting the
//     file's pair, blank variables falling through, padded digits parsing; and
//     per refusal, that the error names the variable and quotes a non-number,
//     names both keys for a uid set alone in the file, and names
//     runtime.childGid for a negative gid, with no configuration returned.
//     Its uid-count rows (#1153) check: config.EnvRuntimeChildUIDCount is
//     MEDIAPLAYER_RUNTIME_CHILD_UID_COUNT; Runtime.ChildUIDCount is 0 on every
//     row that sets none, read from runtime.childUidCount, from the variable,
//     the variable over the file, a blank variable falling through, padded
//     digits parsing; and that a non-number variable is refused naming it and
//     quoting the value, and a count alone in the file or a negative count
//     from the variable is refused naming runtime.childUidCount
//  45. a raw U+0085, U+2028 or U+2029 anywhere in the file is refused (#718) —
//     checks, per rune: that the error names the code point as U+XXXX and the
//     1-based line, for the rune inside a JSON string as jq writes it (line 1),
//     in a plain YAML scalar (line 2), on line 4, and in a YAML comment; and
//     that Load returned no configuration
//  46. what #718 does not refuse still loads — checks: Admin.Token.Reveal() is
//     the real rune for each YAML \uXXXX escape of the three, and
//     Libraries[0].Name and Admin.Token.Reveal() keep accented letters and an
//     emoji, from YAML and from JSON
//  47. every streaming-duration parse error carries an example and wraps
//     time.ParseDuration's own error (#588) — checks, per duration and source
//     (environment, file) and value: that the error text holds
//     `such as "5m" or "1h"`, and that some error down its errors.Unwrap chain
//     reads exactly as the error time.ParseDuration returns for that value
//  48. a whitespace-padded streaming duration in the environment is trimmed
//     before parsing but quoted untrimmed (#588) — checks, per duration: the
//     resolved value for " 90s\n"; for " bogus\n", that the error holds
//     strconv.Quote of the raw value and that the wrapped time.ParseDuration
//     error is the one for the trimmed value
//  49. an explicit empty streaming duration in the file is refused, unlike a
//     blank variable (#588) — checks, per duration: that the error names the
//     setting's YAML path and the file, and that Load returned no
//     configuration
//  50. the environment can set both streaming durations at once (#588) —
//     checks: Streaming.Lifetime and Streaming.IdleTimeout from the two
//     variables at two different durations, so neither variable can be read
//     into the other's field (scenario 32 is the file's counterpart)
//  51. the startup scan resolves from the file and the environment (#899) —
//     checks: config.EnvScanOnStartup is MEDIAPLAYER_SCAN_ON_STARTUP;
//     Scan.OnStartup with nothing set, from scan.onStartup true and false, with
//     Scan.Extensions untouched beside it or set alongside it; from every
//     strconv.ParseBool spelling in the variable, padded with whitespace, over
//     the file in both directions; blank variables falling through to the file
//     and the default; and per refusal, that an unparsable variable is named in
//     the error, that a non-boolean file value names the file, that there is no
//     flag, and that Load returned no configuration
//  52. the identity proxies resolve from the file and the environment, on the
//     trusted proxies' terms (#1584; run beside scenarios 42 and 43) — checks:
//     config.EnvHTTPIdentityProxies is MEDIAPLAYER_HTTP_IDENTITY_PROXIES;
//     HTTP.IdentityProxies empty with nothing set; trimmed from the file with
//     HTTP.TrustedProxies and HTTP.TrustedHops kept apart; replaced by a
//     comma-separated variable with stray whitespace and an empty entry; left
//     to the file by an empty, a whitespace-only and a commas-only variable;
//     that a malformed entry from the variable or the file is refused naming
//     http.identityProxies[i]; and that there is no flag
//  53. the scan schedule resolves from the file and the environment (#44) —
//     checks: config.EnvScanSchedule is MEDIAPLAYER_SCAN_SCHEDULE;
//     Scan.Schedule and both results of Scan.DailyAt with nothing set
//     (03:00), from scan.schedule quoted and unquoted, beside extensions and
//     onStartup, turned off by off (quoted, unquoted, in capitals) and by the
//     empty string, and trimmed; from the variable, over the file in both
//     directions, trimmed, off in any case; blank variables falling through
//     to the file and the default; with Scan.Extensions and Scan.OnStartup
//     untouched beside it; and per refusal, that a file value or variable no
//     clock reads is refused naming scan.schedule and quoting the value, that
//     there is no flag, and that Load returned no configuration
//
// Out of scope:
//   - The individual validation rules; config_test.go tables them against
//     Validate directly. Scenario 11 asserts only that Load surfaces them.
//   - Reading the real os.Environ or os.Args, which is cmd/mediaserver's job
//     and is exercised end to end in cmd/mediaserver/main_test.go.
//   - yaml/v3's own wording for a value of the wrong type. Scenario 36's
//     unquoted-number case asserts that such a document is refused and names
//     the file, and nothing about the sentence the decoder chose.
//   - A signing key containing " #", which a plain YAML scalar would cut at the
//     comment marker. Scenario 40's key is base64, which has no spaces, so the
//     key the documentation tells an operator to generate cannot be cut there.
//   - That a configured lifetime reaches the Streamer that issues URLs with it.
//     Load resolves a value; whether cmd/mediaserver hands it on is that
//     package's wiring, and main_test.go asserts it against a real grant.
package config_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/config"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/schedule"
	"github.com/juthoff/Media-Player/server/internal/streaming"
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

// base64SigningKey is shaped exactly like the output of openssl rand -base64 32,
// the key the documentation tells an operator to generate, and carries all
// three characters a parser might treat specially: +, / and the = padding.
// The configured bytes are the signing key as-is, so a loader that dropped
// even the padding would sign quietly under a key the operator never set, and
// one that cut at + or / could fall below streaming.MinSigningKeyBytes and
// refuse to sign at all. It is a test fixture and nothing else: being public,
// it must never be configured as a real server's key.
const base64SigningKey = "95uUcP/jFhJQDwK+qPkRlfZrOaeWiMyW/zp4r5FWpwQ="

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

// connectionCap is one of the three connection ceilings, described well enough
// for a scenario to drive it through all three sources without naming any
// setting twice.
//
// The three are deliberately identical in every respect a loader can see — the
// same blank-tolerant parse, the same "zero means no cap", the same absence of
// a flag — so the scenarios below are written once and run against each. A
// change that reached only some of them is what these tables exist to catch.
type connectionCap struct {
	// name is how a scenario names the setting in its subtest.
	name string
	// env is the environment variable that overrides it.
	env string
	// yaml renders a whole document setting it to v.
	yaml func(v int) string
	// setting is the path Validate reports a problem with it against.
	setting string
	// get reads the resolved value out of a Config, so the assertions below
	// need no reflection to say which field they mean.
	get func(config.Config) int
	// wantDefault is the value Defaults declares. Written out rather than read
	// back from Defaults so that this file states the wiring's own expectation;
	// config_test.go pins the same numbers as the policy they are.
	wantDefault int
}

// connectionCaps returns the three ceilings, in the order internal/config
// declares them.
func connectionCaps() []connectionCap {
	return []connectionCap{
		{
			name:        "the total connection cap",
			env:         config.EnvHTTPMaxConnections,
			yaml:        func(v int) string { return fmt.Sprintf("http:\n  maxConnections: %d\n", v) },
			setting:     "http.maxConnections",
			get:         func(c config.Config) int { return c.HTTP.MaxConnections },
			wantDefault: 256,
		},
		{
			name:        "the per-address connection cap",
			env:         config.EnvHTTPMaxConnectionsPerAddress,
			yaml:        func(v int) string { return fmt.Sprintf("http:\n  maxConnectionsPerAddress: %d\n", v) },
			setting:     "http.maxConnectionsPerAddress",
			get:         func(c config.Config) int { return c.HTTP.MaxConnectionsPerAddress },
			wantDefault: 16,
		},
		{
			name:        "the per-address-group connection cap",
			env:         config.EnvHTTPMaxConnectionsPerAddressGroup,
			yaml:        func(v int) string { return fmt.Sprintf("http:\n  maxConnectionsPerAddressGroup: %d\n", v) },
			setting:     "http.maxConnectionsPerAddressGroup",
			get:         func(c config.Config) int { return c.HTTP.MaxConnectionsPerAddressGroup },
			wantDefault: 128,
		},
	}
}

// streamingDuration is one of the two streaming durations, described well
// enough for a scenario to drive it through every source without naming either
// setting twice. It is connectionCap's counterpart for a value written as a Go
// duration string rather than as a number, and the two are deliberately alike:
// the same blank-tolerant parse, the same "zero means the default", the same
// absence of a flag.
//
// One difference is worth stating rather than leaving to be inferred from the
// zero below. wantDefault is 0 for both of these, and 0 is the default rather
// than the absence of one: internal/streaming reads a zero Lifetime as
// streaming.DefaultLifetime and a zero IdleTimeout as its own, so
// config.Defaults sets neither on purpose — where it ships 256, 16 and 128 for
// the caps because those numbers are this package's own policy. A scenario asserting
// "nothing overrode the default" therefore asserts 0 here and a positive number
// there, and a scenario overriding a file's value with 0 is asserting that an
// explicit "use the package default" wins over the file rather than reading as
// unset.
type streamingDuration struct {
	// name is how a scenario names the setting in its subtest.
	name string
	// env is the environment variable that overrides it.
	env string
	// yaml renders a whole document setting it to v.
	//
	// v is the document's own text rather than a time.Duration, so that a case
	// can supply something time.ParseDuration will refuse — which is most of
	// what there is to get wrong about a setting written by hand.
	yaml func(v string) string
	// setting is the path Validate reports a problem with it against.
	setting string
	// get reads the resolved value out of a Config, so the assertions below
	// need no reflection to say which field they mean.
	get func(config.Config) time.Duration
	// wantDefault is the value Defaults leaves this at. See the type's own doc
	// for why it is zero and why that is not the same statement connectionCap's
	// wantDefault makes.
	wantDefault time.Duration
}

// streamingDurations returns the two durations, in the order internal/config
// declares them.
func streamingDurations() []streamingDuration {
	return []streamingDuration{
		{
			name:        "the stream-URL lifetime",
			env:         config.EnvStreamingLifetime,
			yaml:        func(v string) string { return fmt.Sprintf("streaming:\n  lifetime: %s\n", v) },
			setting:     "streaming.lifetime",
			get:         func(c config.Config) time.Duration { return c.Streaming.Lifetime },
			wantDefault: 0,
		},
		{
			name:        "the stream idle timeout",
			env:         config.EnvStreamingIdleTimeout,
			yaml:        func(v string) string { return fmt.Sprintf("streaming:\n  idleTimeout: %s\n", v) },
			setting:     "streaming.idleTimeout",
			get:         func(c config.Config) time.Duration { return c.Streaming.IdleTimeout },
			wantDefault: 0,
		},
	}
}

// durationExample is the example every streaming-duration parse error offers,
// so an operator who typed a bare number is shown the form the field wants.
const durationExample = `such as "5m" or "1h"`

// parseDurationErr returns the error time.ParseDuration gives for v, failing
// the test if v parses: a scenario that compares against that error needs a
// value the clock cannot read.
func parseDurationErr(t *testing.T, v string) error {
	t.Helper()
	d, err := time.ParseDuration(v)
	if err == nil {
		t.Fatalf("time.ParseDuration(%q) = %s, nil; the scenario needs a value it refuses", v, d)
	}
	return err
}

// unwrapsToText reports whether an error strictly below err on its
// errors.Unwrap chain reads exactly as want. err itself is not considered, so
// a loader that formatted the parse error into its own text with %v rather
// than wrapping it with %w does not pass.
func unwrapsToText(err error, want string) bool {
	for inner := errors.Unwrap(err); inner != nil; inner = errors.Unwrap(inner) {
		if inner.Error() == want {
			return true
		}
	}
	return false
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

	t.Run("a series library opts into bare season folders", func(t *testing.T) {
		// Attributes checked: Library.BareSeasonFolders for a root that sets it
		// and for one that leaves it out, which stays off (#613).
		t.Parallel()

		path := writeConfigFile(t, `
libraries:
  - name: Serien
    type: series
    path: /media/serien
    bareSeasonFolders: true
  - name: Kinderserien
    type: series
    path: /media/kinderserien
`)

		cfg, err := config.Load([]string{"--config", path}, noEnv, io.Discard)
		if err != nil {
			t.Fatalf("Load() = %v, want nil", err)
		}

		if len(cfg.Libraries) != 2 {
			t.Fatalf("Libraries = %v, want 2 roots", cfg.Libraries)
		}
		if !cfg.Libraries[0].BareSeasonFolders {
			t.Errorf("Libraries[0].BareSeasonFolders = false, want true — the file set it")
		}
		if cfg.Libraries[1].BareSeasonFolders {
			t.Errorf("Libraries[1].BareSeasonFolders = true, want false — the shape is opt-in, so a " +
				"root that says nothing must index exactly as before")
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

	t.Run("a memory limit too wide for an int is refused as out of range", func(t *testing.T) {
		t.Parallel()

		// strconv.Atoi fails two distinguishable ways, and the loader says which:
		// a value that is not digits at all is "not a whole number of MiB"
		// (scenario 17), while digits that overflow an int are "too large a number
		// of MiB". The distinction is the whole point — an operator who typed one
		// zero too many is told the number is too big, not that it is not a number.
		tests := []struct {
			name  string
			value string
		}{
			{name: "more digits than any int can hold", value: "99999999999999999999"},
			{name: "one past the largest int64", value: "9223372036854775808"},
			// Overflow in the other direction has to be refused rather than
			// wrapped: a wrapped negative would land back inside Validate's
			// accepted range on some magnitudes, and a wrapped positive would be
			// applied as a real ceiling nobody asked for.
			{name: "the same magnitude negative", value: "-99999999999999999999"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that the error names the environment
				// variable, quotes the rejected value and reports it as too large
				// rather than as unparseable, and that Load returned no
				// configuration.
				t.Parallel()

				cfg, err := config.Load(nil,
					envOf(map[string]string{config.EnvRuntimeMemoryLimitMiB: tc.value}), io.Discard)
				if err == nil {
					t.Fatalf("Load() = %+v, nil; want the out-of-range value rejected", cfg)
				}
				if !strings.Contains(err.Error(), config.EnvRuntimeMemoryLimitMiB) {
					t.Errorf("Load() = %v, want it to name %s", err, config.EnvRuntimeMemoryLimitMiB)
				}
				if !strings.Contains(err.Error(), tc.value) {
					t.Errorf("Load() = %v, want it to quote the value that was rejected", err)
				}
				if !strings.Contains(err.Error(), "too large") {
					t.Errorf("Load() = %v, want it to report the number as too large rather than as "+
						"unparseable: the operator typed digits, just too many of them", err)
				}
				if cfg.HTTP.Addr != "" {
					t.Errorf("Load() returned %+v alongside the error; a rejected value must not "+
						"yield a half-resolved configuration", cfg)
				}
			})
		}

		t.Run("a legal int past the conversion ceiling is refused by validation instead", func(t *testing.T) {
			// Attributes checked: that the error names runtime.memoryLimitMiB
			// rather than the environment variable's parse failure, and that Load
			// returned no configuration.
			t.Parallel()

			// The boundary partner of the cases above. math.MaxInt parses cleanly —
			// it is exactly what an int holds — so the environment layer passes it
			// through and Validate's own ceiling (math.MaxInt >> 20, the largest
			// value that survives applyMemoryLimit's shift into bytes) is what
			// refuses it. Two different rejections, two different messages.
			cfg, err := config.Load(nil,
				envOf(map[string]string{config.EnvRuntimeMemoryLimitMiB: fmt.Sprint(math.MaxInt)}), io.Discard)
			if err == nil {
				t.Fatalf("Load() = %+v, nil; want the value refused by validation", cfg)
			}
			if !strings.Contains(err.Error(), "runtime.memoryLimitMiB") {
				t.Errorf("Load() = %v, want it to name runtime.memoryLimitMiB: this value parsed, "+
					"it is the conversion to bytes that it does not survive", err)
			}
			if strings.Contains(err.Error(), "is not a whole number of MiB") {
				t.Errorf("Load() = %v, want it not to claim the value is unparseable", err)
			}
			if cfg.Runtime.MemoryLimitMiB != 0 {
				t.Errorf("Load() returned %+v alongside the error, want the zero Config", cfg)
			}
		})
	})

	t.Run("an unset path stays unset rather than becoming the working directory", func(t *testing.T) {
		t.Parallel()

		// filepath.Clean("") is ".", a real and valid path, so cleaning an unset
		// value would silently put the index wherever the process happened to
		// start and report a blank library root as `"." must be absolute` instead
		// of as the omission it is. Preserving the empty string is what keeps "not
		// configured" reportable as itself, and each case below asserts on both
		// halves: the setting is named as empty, and "." is nowhere in the error.
		tests := []struct {
			name string
			args func(t *testing.T) []string
			env  map[string]string
			want string
		}{
			{
				name: "data.dir blanked by the environment",
				args: func(*testing.T) []string { return nil },
				env:  map[string]string{config.EnvDataDir: ""},
				want: "data.dir: must not be empty",
			},
			{
				name: "data.dir blanked by the file",
				args: func(t *testing.T) []string {
					return []string{"--config", writeConfigFile(t, "data:\n  dir: \"\"\n")}
				},
				want: "data.dir: must not be empty",
			},
			{
				name: "data.dir blanked by the flag",
				args: func(*testing.T) []string { return []string{"--data-dir", ""} },
				want: "data.dir: must not be empty",
			},
			{
				name: "a library root with no path at all",
				args: func(t *testing.T) []string {
					return []string{"--config", writeConfigFile(t,
						"libraries:\n  - name: Filme\n    type: movie\n    path: \"\"\n")}
				},
				want: "libraries[0].path: must not be empty",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the error names the setting as empty, the
				// error never quotes ".", and Load returned no configuration.
				t.Parallel()

				lookup := noEnv
				if tc.env != nil {
					lookup = envOf(tc.env)
				}

				cfg, err := config.Load(tc.args(t), lookup, io.Discard)
				if err == nil {
					t.Fatalf("Load() = %+v, nil; want the blank path reported", cfg)
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Errorf("Load() = %v, want it to say %q", err, tc.want)
				}
				if strings.Contains(err.Error(), `"."`) {
					t.Errorf("Load() = %v, want it not to quote \".\": an unset path that was cleaned "+
						"into the working directory is a server that writes its index wherever it "+
						"happened to start", err)
				}
				if cfg.Data.Dir != "" {
					t.Errorf("Load() returned %+v alongside the error, want the zero Config", cfg)
				}
			})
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

	t.Run("each connection cap resolves from the default, the file and the environment", func(t *testing.T) {
		t.Parallel()

		// The whole precedence chain for one setting, run against each cap.
		// A household that never touches one gets its default; an add-on
		// that writes a file gets the file; a deployment that exports a
		// variable gets the variable, whatever the file said.
		for _, cap := range connectionCaps() {
			t.Run(cap.name, func(t *testing.T) {
				// Attributes checked: HTTP.MaxConnections,
				// HTTP.MaxConnectionsPerAddress or
				// HTTP.MaxConnectionsPerAddressGroup after nothing sets it, after a
				// file sets it, and after the environment sets it over that
				// file.
				t.Parallel()

				cfg, err := config.Load(nil, noEnv, io.Discard)
				if err != nil {
					t.Fatalf("no source at all: Load() = %v, want nil", err)
				}
				if got := cap.get(cfg); got != cap.wantDefault {
					t.Errorf("no source at all: %s = %d, want the default %d", cap.setting, got, cap.wantDefault)
				}

				path := writeConfigFile(t, cap.yaml(12))
				cfg, err = config.Load([]string{"--config", path}, noEnv, io.Discard)
				if err != nil {
					t.Fatalf("from the file: Load() = %v, want nil", err)
				}
				if got := cap.get(cfg); got != 12 {
					t.Errorf("from the file: %s = %d, want 12", cap.setting, got)
				}

				cfg, err = config.Load(nil, envOf(map[string]string{cap.env: "34"}), io.Discard)
				if err != nil {
					t.Fatalf("from the environment: Load() = %v, want nil", err)
				}
				if got := cap.get(cfg); got != 34 {
					t.Errorf("from the environment: %s = %d, want 34", cap.setting, got)
				}

				cfg, err = config.Load([]string{"--config", path},
					envOf(map[string]string{cap.env: "34"}), io.Discard)
				if err != nil {
					t.Fatalf("the environment over the file: Load() = %v, want nil", err)
				}
				if got := cap.get(cfg); got != 34 {
					t.Errorf("the environment over the file: %s = %d, want 34 — the add-on delivers "+
						"this setting as a variable, so a file that still names the old value must "+
						"not win", cap.setting, got)
				}
			})
		}
	})

	t.Run("a file can set every connection cap at once", func(t *testing.T) {
		// Attributes checked: HTTP.MaxConnections,
		// HTTP.MaxConnectionsPerAddress and HTTP.MaxConnectionsPerAddressGroup
		// from one http: block.
		t.Parallel()

		// The three live in the same YAML block, which is the arrangement where
		// a loader that read one key into another's field would still look
		// right in each single-setting scenario above. Three different values,
		// so no field can pass by holding a neighbour's.
		path := writeConfigFile(t, "http:\n  addr: 127.0.0.1:9000\n"+
			"  maxConnections: 128\n  maxConnectionsPerAddress: 16\n"+
			"  maxConnectionsPerAddressGroup: 40\n")

		cfg, err := config.Load([]string{"--config", path}, noEnv, io.Discard)
		if err != nil {
			t.Fatalf("Load() = %v, want nil", err)
		}
		if got, want := cfg.HTTP.MaxConnections, 128; got != want {
			t.Errorf("HTTP.MaxConnections = %d, want %d", got, want)
		}
		if got, want := cfg.HTTP.MaxConnectionsPerAddress, 16; got != want {
			t.Errorf("HTTP.MaxConnectionsPerAddress = %d, want %d", got, want)
		}
		if got, want := cfg.HTTP.MaxConnectionsPerAddressGroup, 40; got != want {
			t.Errorf("HTTP.MaxConnectionsPerAddressGroup = %d, want %d", got, want)
		}
		// The neighbouring key in the same block, so a document that sets all
		// four is proof none of them displaced another.
		if got, want := cfg.HTTP.Addr, "127.0.0.1:9000"; got != want {
			t.Errorf("HTTP.Addr = %q, want %q", got, want)
		}
	})

	t.Run("the environment can lift a connection cap the file set", func(t *testing.T) {
		t.Parallel()

		for _, cap := range connectionCaps() {
			t.Run(cap.name, func(t *testing.T) {
				// Attributes checked: the resolved cap after a file sets a
				// ceiling and the environment overrides it with 0.
				t.Parallel()

				// Zero means no cap, so this is how a household on a machine
				// that is not a Pi turns the ceiling off without editing the
				// file the add-on wrote. A loader that only applied a nonzero
				// environment value would leave the file's 8 in place.
				path := writeConfigFile(t, cap.yaml(8))
				cfg, err := config.Load([]string{"--config", path},
					envOf(map[string]string{cap.env: "0"}), io.Discard)
				if err != nil {
					t.Fatalf("Load() = %v, want nil", err)
				}
				if got := cap.get(cfg); got != 0 {
					t.Errorf("%s = %d, want 0 — the environment's 0 must override the file's "+
						"ceiling rather than read as unset", cap.setting, got)
				}
			})
		}
	})

	t.Run("a blank connection cap falls through instead of failing to boot", func(t *testing.T) {
		t.Parallel()

		for _, cap := range connectionCaps() {
			t.Run(cap.name, func(t *testing.T) {
				// Attributes checked: the resolved cap when the variable is
				// exported empty and when it is exported as whitespace, over
				// both the default and a file-set ceiling, and that
				// whitespace-padded digits still parse.
				t.Parallel()

				// The add-on supervisor restarts a container that exits, so an
				// operator who leaves this field blank on the options form must
				// not boot-loop the server — the same treatment
				// MEDIAPLAYER_RUNTIME_MEMORY_LIMIT_MIB gets.
				cfg, err := config.Load(nil, envOf(map[string]string{cap.env: ""}), io.Discard)
				if err != nil {
					t.Fatalf("blank, no file: Load() = %v, want nil", err)
				}
				if got := cap.get(cfg); got != cap.wantDefault {
					t.Errorf("blank, no file: %s = %d, want the default %d — a blank value must not "+
						"be read as an override", cap.setting, got, cap.wantDefault)
				}

				cfg, err = config.Load(nil, envOf(map[string]string{cap.env: "   "}), io.Discard)
				if err != nil {
					t.Fatalf("whitespace-only, no file: Load() = %v, want nil", err)
				}
				if got := cap.get(cfg); got != cap.wantDefault {
					t.Errorf("whitespace-only, no file: %s = %d, want the default %d",
						cap.setting, got, cap.wantDefault)
				}

				path := writeConfigFile(t, cap.yaml(8))
				cfg, err = config.Load([]string{"--config", path},
					envOf(map[string]string{cap.env: "  "}), io.Discard)
				if err != nil {
					t.Fatalf("whitespace-only, over a file: Load() = %v, want nil", err)
				}
				if got := cap.get(cfg); got != 8 {
					t.Errorf("whitespace-only, over a file: %s = %d, want 8 — a blank environment "+
						"value must fall through to the file's ceiling, not erase it", cap.setting, got)
				}

				cfg, err = config.Load(nil, envOf(map[string]string{cap.env: " 48 "}), io.Discard)
				if err != nil {
					t.Fatalf("whitespace-padded digits: Load() = %v, want nil", err)
				}
				if got := cap.get(cfg); got != 48 {
					t.Errorf("whitespace-padded digits: %s = %d, want 48 — whitespace around a real "+
						"number is trimmed, not turned into a rejection", cap.setting, got)
				}
			})
		}
	})

	t.Run("a connection cap that is not a whole number is rejected", func(t *testing.T) {
		t.Parallel()

		for _, cap := range connectionCaps() {
			t.Run(cap.name, func(t *testing.T) {
				// Attributes checked: that the error names the environment
				// variable that carried the value, quotes the value, and that
				// Load returned no configuration.
				t.Parallel()

				cfg, err := config.Load(nil,
					envOf(map[string]string{cap.env: "sixty-four"}), io.Discard)
				if err == nil {
					t.Fatalf("Load() = %+v, nil; want the value rejected", cfg)
				}
				// The variable's name followed by its colon rather than the
				// name alone: each cap's variable is a prefix of the next one's
				// (_PER_ADDRESS, then _PER_ADDRESS_GROUP), so a bare substring
				// match would pass on an error about another cap.
				if !strings.Contains(err.Error(), cap.env+": ") {
					t.Errorf("Load() = %v, want it to name %s", err, cap.env)
				}
				if !strings.Contains(err.Error(), "sixty-four") {
					t.Errorf("Load() = %v, want it to quote the value that was rejected", err)
				}
				if cfg.HTTP.Addr != "" {
					t.Errorf("Load() returned %+v alongside the error; a rejected value must not "+
						"yield a half-resolved configuration", cfg)
				}
			})
		}
	})

	t.Run("a connection cap too wide for an int is refused as out of range", func(t *testing.T) {
		t.Parallel()

		// strconv.Atoi fails two distinguishable ways and the loader says
		// which, exactly as it does for the memory limit: digits that overflow
		// an int are "too large a number", not "not a whole number". An
		// operator who typed one zero too many is told the number is too big.
		values := []struct {
			name  string
			value string
		}{
			{name: "more digits than any int can hold", value: "99999999999999999999"},
			{name: "one past the largest int64", value: "9223372036854775808"},
			// Overflow the other way has to be refused rather than wrapped: a
			// wrapped positive would become a cap nobody asked for, and a
			// wrapped negative would be refused with the wrong reason.
			{name: "the same magnitude negative", value: "-99999999999999999999"},
		}

		for _, cap := range connectionCaps() {
			for _, tc := range values {
				t.Run(cap.name+", "+tc.name, func(t *testing.T) {
					// Attributes checked: that the error names the environment
					// variable, quotes the value, says it is too large rather
					// than unparseable, and that Load returned no
					// configuration.
					t.Parallel()

					cfg, err := config.Load(nil,
						envOf(map[string]string{cap.env: tc.value}), io.Discard)
					if err == nil {
						t.Fatalf("Load() = %+v, nil; want the out-of-range value rejected", cfg)
					}
					if !strings.Contains(err.Error(), cap.env+": ") {
						t.Errorf("Load() = %v, want it to name %s", err, cap.env)
					}
					if !strings.Contains(err.Error(), tc.value) {
						t.Errorf("Load() = %v, want it to quote the value that was rejected", err)
					}
					if !strings.Contains(err.Error(), "too large") {
						t.Errorf("Load() = %v, want it to report the number as too large rather "+
							"than as unparseable: the operator typed digits, just too many of "+
							"them", err)
					}
					if cfg.HTTP.Addr != "" {
						t.Errorf("Load() returned %+v alongside the error; a rejected value must "+
							"not yield a half-resolved configuration", cfg)
					}
				})
			}

			t.Run(cap.name+", the largest int an operator can express is accepted", func(t *testing.T) {
				// Attributes checked: the resolved cap for math.MaxInt, which
				// is the boundary partner of the rows above.
				t.Parallel()

				// Unlike the memory limit, this value is never converted into
				// bytes, so there is no second ceiling behind Atoi's: the
				// largest int parses and is applied. A cap this size is
				// indistinguishable from no cap at all in practice, which is
				// the operator's business rather than the loader's.
				cfg, err := config.Load(nil,
					envOf(map[string]string{cap.env: fmt.Sprint(math.MaxInt)}), io.Discard)
				if err != nil {
					t.Fatalf("Load() = %v, want nil", err)
				}
				if got := cap.get(cfg); got != math.MaxInt {
					t.Errorf("%s = %d, want %d", cap.setting, got, math.MaxInt)
				}
			})
		}
	})

	t.Run("a negative connection cap is refused whichever source supplied it", func(t *testing.T) {
		t.Parallel()

		for _, cap := range connectionCaps() {
			t.Run(cap.name, func(t *testing.T) {
				// Attributes checked: that the error names the YAML path of the
				// setting whether the value came from the file or the
				// environment, and that Load returned no configuration.
				t.Parallel()

				// The message is asserted whole — "http.maxConnections" is a
				// prefix of "http.maxConnectionsPerAddress", which is a prefix
				// of "http.maxConnectionsPerAddressGroup", so a bare substring
				// would be satisfied by a complaint about another cap.
				want := cap.setting + ": must not be negative"

				fromFile := writeConfigFile(t, cap.yaml(-1))
				cfg, err := config.Load([]string{"--config", fromFile}, noEnv, io.Discard)
				if err == nil {
					t.Fatalf("from the file: Load() = %+v, nil; want the negative value rejected", cfg)
				}
				if !strings.Contains(err.Error(), want) {
					t.Errorf("from the file: Load() = %v, want it to say %q", err, want)
				}

				cfg, err = config.Load(nil, envOf(map[string]string{cap.env: "-1"}), io.Discard)
				if err == nil {
					t.Fatalf("from the environment: Load() = %+v, nil; want the negative value "+
						"rejected", cfg)
				}
				if !strings.Contains(err.Error(), want) {
					t.Errorf("from the environment: Load() = %v, want it to say %q", err, want)
				}
				if cfg.HTTP.Addr != "" {
					t.Errorf("Load() returned %+v alongside the error, want the zero Config", cfg)
				}
			})
		}
	})

	t.Run("no connection cap has a flag", func(t *testing.T) {
		t.Parallel()

		// Deliberate, and the same decision runtime.memoryLimitMiB got: these
		// are once-per-deployment tuning values rather than per-invocation
		// overrides. A flag that quietly appeared would be a fourth source
		// with its own precedence rule, so the absence is worth pinning.
		for _, name := range []string{
			"--http-max-connections",
			"--http-max-connections-per-address",
			"--http-max-connections-per-address-group",
		} {
			t.Run(name, func(t *testing.T) {
				// Attributes checked: that Load rejects the flag and names it.
				t.Parallel()

				var usage bytes.Buffer
				cfg, err := config.Load([]string{name, "8"}, noEnv, &usage)
				if err == nil {
					t.Fatalf("Load(%s) = %+v, nil; want the undefined flag rejected", name, cfg)
				}
				if !strings.Contains(usage.String(), "-http-addr") {
					t.Errorf("the usage writer received %q, want the flag list", usage.String())
				}
			})
		}
	})

	t.Run("each streaming duration resolves from the default, the file and the environment", func(t *testing.T) {
		t.Parallel()

		// The whole precedence chain for one setting, run against both
		// durations — the same shape the connection caps get above, and the
		// same guarantee: a household that touches neither keeps streaming's
		// own defaults, a file gets the file, a variable gets the variable.
		for _, dur := range streamingDurations() {
			t.Run(dur.name, func(t *testing.T) {
				// Attributes checked: Streaming.Lifetime or
				// Streaming.IdleTimeout after nothing sets it, after a file
				// sets it, after the environment sets it, and after the
				// environment sets it over that file.
				t.Parallel()

				cfg, err := config.Load(nil, noEnv, io.Discard)
				if err != nil {
					t.Fatalf("no source at all: Load() = %v, want nil", err)
				}
				if got := dur.get(cfg); got != dur.wantDefault {
					t.Errorf("no source at all: %s = %s, want the default %s — zero is what "+
						"defers to streaming's own value", dur.setting, got, dur.wantDefault)
				}

				path := writeConfigFile(t, dur.yaml("45s"))
				cfg, err = config.Load([]string{"--config", path}, noEnv, io.Discard)
				if err != nil {
					t.Fatalf("from the file: Load() = %v, want nil", err)
				}
				if got, want := dur.get(cfg), 45*time.Second; got != want {
					t.Errorf("from the file: %s = %s, want %s", dur.setting, got, want)
				}

				// A compound form, because that is the half of
				// time.ParseDuration a bare number of seconds would never
				// exercise: a loader that read the digits and ignored the units
				// would still pass the "45s" case above. Under an hour so that
				// one value serves both durations — the lifetime's own cap is
				// scenario 38's subject, not this one's.
				const compound = 12*time.Minute + 30*time.Second
				env := envOf(map[string]string{dur.env: "12m30s"})
				cfg, err = config.Load(nil, env, io.Discard)
				if err != nil {
					t.Fatalf("from the environment: Load() = %v, want nil", err)
				}
				if got := dur.get(cfg); got != compound {
					t.Errorf("from the environment: %s = %s, want %s", dur.setting, got, compound)
				}

				cfg, err = config.Load([]string{"--config", path}, env, io.Discard)
				if err != nil {
					t.Fatalf("the environment over the file: Load() = %v, want nil", err)
				}
				if got := dur.get(cfg); got != compound {
					t.Errorf("the environment over the file: %s = %s, want %s — the add-on "+
						"delivers this setting as a variable, so a file that still names the "+
						"old value must not win", dur.setting, got, compound)
				}
			})
		}
	})

	t.Run("a file can set both streaming durations at once", func(t *testing.T) {
		// Attributes checked: Streaming.Lifetime, Streaming.IdleTimeout and
		// Streaming.SigningKey from one streaming: block.
		t.Parallel()

		// The three live in the same YAML block, which is the arrangement where
		// a loader that read one key into another's field would still look
		// right in either single-setting scenario above. The two durations are
		// deliberately different from each other: equal values would make a
		// swap invisible.
		const key = "0123456789abcdef0123456789abcdef"
		path := writeConfigFile(t, "streaming:\n  signingKey: "+key+
			"\n  lifetime: 45s\n  idleTimeout: 90s\n")

		cfg, err := config.Load([]string{"--config", path}, noEnv, io.Discard)
		if err != nil {
			t.Fatalf("Load() = %v, want nil", err)
		}
		if got, want := cfg.Streaming.Lifetime, 45*time.Second; got != want {
			t.Errorf("Streaming.Lifetime = %s, want %s", got, want)
		}
		if got, want := cfg.Streaming.IdleTimeout, 90*time.Second; got != want {
			t.Errorf("Streaming.IdleTimeout = %s, want %s — a value of %s would mean the "+
				"lifetime was read into this field", got, want, 45*time.Second)
		}
		// The neighbouring key in the same block, so a document that sets all
		// three is proof none of them displaced another. Compared rather than
		// rendered: Reveal is the one way at a Secret, and a mismatch reports
		// that it differed rather than what it was.
		if cfg.Streaming.SigningKey.Reveal() != key {
			t.Error("Streaming.SigningKey is not the value the same block set; a duration key " +
				"was read into the credential's field or the other way round")
		}
	})

	t.Run("the environment can set both streaming durations at once", func(t *testing.T) {
		// Attributes checked: Streaming.Lifetime and Streaming.IdleTimeout when
		// both variables are exported together.
		t.Parallel()

		// Scenario 32 is the file's half of this. applyEnv reads both
		// variables through one table loop, so the risk is in its rows: two
		// rows swapped, or one pointing at the other's field, or the loop
		// stopping after the first row it applies. Exporting both at
		// different values makes any of those visible in the fields.
		cfg, err := config.Load(nil, envOf(map[string]string{
			config.EnvStreamingLifetime:    "45s",
			config.EnvStreamingIdleTimeout: "90s",
		}), io.Discard)
		if err != nil {
			t.Fatalf("Load() = %v, want nil", err)
		}
		if got, want := cfg.Streaming.Lifetime, 45*time.Second; got != want {
			t.Errorf("Streaming.Lifetime = %s, want %s", got, want)
		}
		if got, want := cfg.Streaming.IdleTimeout, 90*time.Second; got != want {
			t.Errorf("Streaming.IdleTimeout = %s, want %s — a value of %s would mean %s was "+
				"read into this field", got, want, 45*time.Second, config.EnvStreamingLifetime)
		}
	})

	t.Run("a realistic base64 signing key round-trips verbatim", func(t *testing.T) {
		t.Parallel()

		t.Run("the fixture is what openssl rand -base64 32 prints", func(t *testing.T) {
			// Attributes checked: the fixture's length, its +, / and =, and that
			// it decodes to 32 bytes.
			t.Parallel()

			// Without this a later edit could swap the fixture for something
			// tamer and every case below would still pass, proving nothing.
			if got := len(base64SigningKey); got != 44 {
				t.Errorf("len(base64SigningKey) = %d, want 44", got)
			}
			for _, c := range []string{"+", "/", "="} {
				if !strings.Contains(base64SigningKey, c) {
					t.Errorf("base64SigningKey has no %q; it must carry each character a parser might mangle", c)
				}
			}
			// 32 is openssl's byte count, not streaming.MinSigningKeyBytes: the server
			// never decodes the key, and that floor is measured on the 44-character text.
			raw, err := base64.StdEncoding.DecodeString(base64SigningKey)
			if err != nil {
				t.Fatalf("base64SigningKey is not standard base64: %v", err)
			}
			if got := len(raw); got != 32 {
				t.Errorf("base64SigningKey decodes to %d bytes, want 32", got)
			}
		})

		// An operator pastes the key bare, or wraps it in whichever quotes
		// they reach for first; all three must yield the same bytes.
		for _, tc := range []struct {
			name   string
			scalar string
		}{
			{name: "from a plain YAML scalar", scalar: base64SigningKey},
			{name: "from a double-quoted YAML scalar", scalar: `"` + base64SigningKey + `"`},
			{name: "from a single-quoted YAML scalar", scalar: `'` + base64SigningKey + `'`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Streaming.SigningKey, byte for byte.
				t.Parallel()

				path := writeConfigFile(t, "streaming:\n  signingKey: "+tc.scalar+"\n")
				cfg, err := config.Load([]string{"--config", path}, noEnv, io.Discard)
				if err != nil {
					t.Fatalf("Load() = %v, want nil", err)
				}
				// Compared rather than rendered, as in the scenario above: a
				// mismatch says the key changed, never what it became.
				if cfg.Streaming.SigningKey.Reveal() != base64SigningKey {
					t.Error("Streaming.SigningKey differs from the base64 key the file set; " +
						"the loader truncated or rewrote it")
				}
			})
		}

		t.Run("from the environment", func(t *testing.T) {
			// Attributes checked: Streaming.SigningKey, byte for byte.
			t.Parallel()

			cfg, err := config.Load(nil,
				envOf(map[string]string{config.EnvSigningKey: base64SigningKey}), io.Discard)
			if err != nil {
				t.Fatalf("Load() = %v, want nil", err)
			}
			if cfg.Streaming.SigningKey.Reveal() != base64SigningKey {
				t.Errorf("Streaming.SigningKey differs from the base64 key %s set; "+
					"the loader truncated or rewrote it", config.EnvSigningKey)
			}
		})
	})

	t.Run("the environment can lift a streaming duration the file set", func(t *testing.T) {
		t.Parallel()

		for _, dur := range streamingDurations() {
			t.Run(dur.name, func(t *testing.T) {
				// Attributes checked: the resolved duration after a file sets a
				// value and the environment overrides it with "0s".
				t.Parallel()

				// Zero means "use streaming's own default", so this is how a
				// household returns to it without editing the file the add-on
				// wrote. A loader that only applied a nonzero environment value
				// would leave the file's 45s in place.
				path := writeConfigFile(t, dur.yaml("45s"))
				cfg, err := config.Load([]string{"--config", path},
					envOf(map[string]string{dur.env: "0s"}), io.Discard)
				if err != nil {
					t.Fatalf("Load() = %v, want nil", err)
				}
				if got := dur.get(cfg); got != 0 {
					t.Errorf("%s = %s, want 0 — the environment's 0s must override the file's "+
						"value rather than read as unset", dur.setting, got)
				}
			})
		}
	})

	t.Run("a blank streaming duration falls through instead of failing to boot", func(t *testing.T) {
		t.Parallel()

		for _, dur := range streamingDurations() {
			t.Run(dur.name, func(t *testing.T) {
				// Attributes checked: the resolved duration when the variable is
				// exported empty and when it is exported as whitespace, over
				// both the default and a file-set value, and that a
				// whitespace-padded duration still parses.
				t.Parallel()

				// The add-on supervisor restarts a container that exits, so an
				// operator who leaves this field blank on the options form must
				// not boot-loop the server — the same treatment
				// MEDIAPLAYER_RUNTIME_MEMORY_LIMIT_MIB and the connection caps get.
				cfg, err := config.Load(nil, envOf(map[string]string{dur.env: ""}), io.Discard)
				if err != nil {
					t.Fatalf("blank, no file: Load() = %v, want nil", err)
				}
				if got := dur.get(cfg); got != dur.wantDefault {
					t.Errorf("blank, no file: %s = %s, want the default %s — a blank value must "+
						"not be read as an override", dur.setting, got, dur.wantDefault)
				}

				cfg, err = config.Load(nil, envOf(map[string]string{dur.env: "   "}), io.Discard)
				if err != nil {
					t.Fatalf("whitespace-only, no file: Load() = %v, want nil", err)
				}
				if got := dur.get(cfg); got != dur.wantDefault {
					t.Errorf("whitespace-only, no file: %s = %s, want the default %s",
						dur.setting, got, dur.wantDefault)
				}

				path := writeConfigFile(t, dur.yaml("45s"))
				cfg, err = config.Load([]string{"--config", path},
					envOf(map[string]string{dur.env: "  "}), io.Discard)
				if err != nil {
					t.Fatalf("whitespace-only, over a file: Load() = %v, want nil", err)
				}
				if got, want := dur.get(cfg), 45*time.Second; got != want {
					t.Errorf("whitespace-only, over a file: %s = %s, want %s — a blank "+
						"environment value must fall through to the file's value, not erase it",
						dur.setting, got, want)
				}

				cfg, err = config.Load(nil, envOf(map[string]string{dur.env: " 5m "}), io.Discard)
				if err != nil {
					t.Fatalf("whitespace-padded duration: Load() = %v, want nil", err)
				}
				if got, want := dur.get(cfg), 5*time.Minute; got != want {
					t.Errorf("whitespace-padded duration: %s = %s, want %s — whitespace around a "+
						"real duration is trimmed, not turned into a rejection", dur.setting, got, want)
				}
			})
		}
	})

	t.Run("a streaming duration the clock cannot read is rejected", func(t *testing.T) {
		t.Parallel()

		// Every one of these is something an operator plausibly types into a
		// settings form, and none of them is a Go duration. The bare number is
		// the one that matters most: time.ParseDuration refuses it for want of
		// a unit, which is exactly why the setting is carried as a string —
		// a numeric field would have accepted 300 and quietly meant 300
		// nanoseconds.
		values := []struct {
			name  string
			value string
		}{
			{name: "a word", value: "bogus"},
			{name: "a unit written out in full", value: "5 minutes"},
			{name: "a bare number with no unit", value: "300"},
			{name: "a unit with no number", value: "m"},
		}

		for _, dur := range streamingDurations() {
			for _, tc := range values {
				t.Run(dur.name+", "+tc.name, func(t *testing.T) {
					// Attributes checked: that the error names the environment
					// variable, quotes the value, says it is not a duration, and
					// that Load returned no configuration.
					t.Parallel()

					cfg, err := config.Load(nil,
						envOf(map[string]string{dur.env: tc.value}), io.Discard)
					if err == nil {
						t.Fatalf("Load() = %+v, nil; want the value rejected", cfg)
					}
					// The variable's name followed by its colon rather than the
					// name alone, on the connection caps' own reasoning: a bare
					// substring match would be satisfied by an error about a
					// neighbouring variable.
					if !strings.Contains(err.Error(), dur.env+": ") {
						t.Errorf("Load() = %v, want it to name %s", err, dur.env)
					}
					if !strings.Contains(err.Error(), tc.value) {
						t.Errorf("Load() = %v, want it to quote the value that was rejected", err)
					}
					if !strings.Contains(err.Error(), "is not a duration") {
						t.Errorf("Load() = %v, want it to say the value is not a duration: the "+
							"operator has to be told the field wants \"5m\" rather than a number", err)
					}
					if cfg.HTTP.Addr != "" {
						t.Errorf("Load() returned %+v alongside the error; a rejected value must "+
							"not yield a half-resolved configuration", cfg)
					}
				})
			}
		}
	})

	t.Run("a file whose streaming duration nothing parses is rejected, naming the YAML path", func(t *testing.T) {
		t.Parallel()

		for _, dur := range streamingDurations() {
			t.Run(dur.name, func(t *testing.T) {
				// Attributes checked: that the error names the setting's YAML
				// path and the file it came from, that an unquoted bare number
				// is refused too, and that Load returned no configuration in
				// either case.
				t.Parallel()

				path := writeConfigFile(t, dur.yaml("bogus"))
				cfg, err := config.Load([]string{"--config", path}, noEnv, io.Discard)
				if err == nil {
					t.Fatalf("Load() = %+v, nil; want the value rejected", cfg)
				}
				if !strings.Contains(err.Error(), dur.setting+": ") {
					t.Errorf("Load() = %v, want it to name %s — a file is edited by hand, so the "+
						"error has to name the key that was typed", err, dur.setting)
				}
				if !strings.Contains(err.Error(), path) {
					t.Errorf("Load() = %v, want it to name the file at %s", err, path)
				}
				if cfg.HTTP.Addr != "" {
					t.Errorf("Load() returned %+v alongside the error, want the zero Config", cfg)
				}

				// Unquoted, so YAML hands the decoder an integer rather than a
				// string. The value is refused either way, which is the
				// guarantee the *string field buys: an operator who writes
				// "300" meaning five minutes is told, rather than served a
				// lifetime of 300 nanoseconds that expires every URL before the
				// client can use it. The decoder's own wording is not asserted
				// — only that the document was refused and the file named.
				bare := writeConfigFile(t, dur.yaml("300"))
				cfg, err = config.Load([]string{"--config", bare}, noEnv, io.Discard)
				if err == nil {
					t.Fatalf("a bare number: Load() = %+v, nil; want it refused rather than read "+
						"as nanoseconds", cfg)
				}
				if !strings.Contains(err.Error(), bare) {
					t.Errorf("a bare number: Load() = %v, want it to name the file at %s", err, bare)
				}
			})
		}
	})

	t.Run("every streaming-duration parse error offers an example and wraps the clock's own error", func(t *testing.T) {
		t.Parallel()

		// Quoted in the YAML so the document hands the decoder a string and the
		// refusal is time.ParseDuration's, not yaml/v3's — scenario 36's bare
		// number is the decoder's case.
		values := []struct {
			name  string
			value string
		}{
			{name: "a word", value: "bogus"},
			{name: "a bare number with no unit", value: "300"},
		}
		sources := []struct {
			name string
			load func(t *testing.T, dur streamingDuration, v string) (config.Config, error)
		}{
			{
				name: "from the environment",
				load: func(_ *testing.T, dur streamingDuration, v string) (config.Config, error) {
					return config.Load(nil, envOf(map[string]string{dur.env: v}), io.Discard)
				},
			},
			{
				name: "from the file",
				load: func(t *testing.T, dur streamingDuration, v string) (config.Config, error) {
					path := writeConfigFile(t, dur.yaml(strconv.Quote(v)))
					return config.Load([]string{"--config", path}, noEnv, io.Discard)
				},
			},
		}

		for _, dur := range streamingDurations() {
			for _, src := range sources {
				for _, tc := range values {
					t.Run(dur.name+", "+src.name+", "+tc.name, func(t *testing.T) {
						// Attributes checked: that the error text holds the
						// example, and that its errors.Unwrap chain reaches an
						// error reading exactly as time.ParseDuration's own.
						t.Parallel()

						cfg, err := src.load(t, dur, tc.value)
						if err == nil {
							t.Fatalf("Load() = %+v, nil; want the value rejected", cfg)
						}
						if !strings.Contains(err.Error(), durationExample) {
							t.Errorf("Load() = %v, want it to offer the example %s", err, durationExample)
						}
						want := parseDurationErr(t, tc.value).Error()
						if !unwrapsToText(err, want) {
							t.Errorf("Load() = %v, want its errors.Unwrap chain to reach %q — the "+
								"parse error is wrapped with %%w, not flattened into the text", err, want)
						}
					})
				}
			}
		}
	})

	t.Run("a padded streaming duration in the environment is trimmed to parse but quoted as given", func(t *testing.T) {
		t.Parallel()

		for _, dur := range streamingDurations() {
			t.Run(dur.name, func(t *testing.T) {
				// Attributes checked: the resolved duration for " 90s\n"; for
				// " bogus\n", that the error holds strconv.Quote of the raw
				// value and that the wrapped parse error is the trimmed value's.
				t.Parallel()

				// A trailing newline is what a value pasted from a terminal
				// carries; scenario 34 covers spaces alone.
				cfg, err := config.Load(nil, envOf(map[string]string{dur.env: " 90s\n"}), io.Discard)
				if err != nil {
					t.Fatalf("padded duration: Load() = %v, want nil", err)
				}
				if got, want := dur.get(cfg), 90*time.Second; got != want {
					t.Errorf("padded duration: %s = %s, want %s", dur.setting, got, want)
				}

				const raw = " bogus\n"
				cfg, err = config.Load(nil, envOf(map[string]string{dur.env: raw}), io.Discard)
				if err == nil {
					t.Fatalf("padded bad value: Load() = %+v, nil; want the value rejected", cfg)
				}
				// Quoted as given, so the operator sees the stray whitespace
				// that came with the value rather than a tidied copy of it.
				if quoted := strconv.Quote(raw); !strings.Contains(err.Error(), quoted) {
					t.Errorf("padded bad value: Load() = %v, want it to quote the raw value as %s",
						err, quoted)
				}
				// The parse itself saw the trimmed text, so the wrapped error
				// names "bogus" without its padding.
				want := parseDurationErr(t, strings.TrimSpace(raw)).Error()
				if !unwrapsToText(err, want) {
					t.Errorf("padded bad value: Load() = %v, want its errors.Unwrap chain to reach %q",
						err, want)
				}
			})
		}
	})

	t.Run("an empty streaming duration in the file is refused, unlike a blank variable", func(t *testing.T) {
		t.Parallel()

		for _, dur := range streamingDurations() {
			t.Run(dur.name, func(t *testing.T) {
				// Attributes checked: that the error names the setting's YAML
				// path and the file, and that Load returned no configuration.
				t.Parallel()

				// Deliberately not blank-tolerant the way the variable is: the
				// key being present at all is the operator's choice, and no
				// options form writes it empty by accident.
				path := writeConfigFile(t, dur.yaml(`""`))
				cfg, err := config.Load([]string{"--config", path}, noEnv, io.Discard)
				if err == nil {
					t.Fatalf("Load() = %+v, nil; want the empty value refused", cfg)
				}
				if !strings.Contains(err.Error(), dur.setting+": ") {
					t.Errorf("Load() = %v, want it to name %s", err, dur.setting)
				}
				if !strings.Contains(err.Error(), path) {
					t.Errorf("Load() = %v, want it to name the file at %s", err, path)
				}
				if cfg.HTTP.Addr != "" {
					t.Errorf("Load() returned %+v alongside the error, want the zero Config", cfg)
				}
			})
		}
	})

	t.Run("a negative streaming duration is refused whichever source supplied it", func(t *testing.T) {
		t.Parallel()

		for _, dur := range streamingDurations() {
			t.Run(dur.name, func(t *testing.T) {
				// Attributes checked: that the error names the YAML path of the
				// setting whether the value came from the file or the
				// environment, that it does not name the other duration, and
				// that Load returned no configuration.
				t.Parallel()

				// Refused here rather than at streaming.New, which refuses it
				// too: a constructor that fails is a boot loop under the add-on
				// supervisor, where this is one of several problems reported
				// together and fixable in one restart.
				want := dur.setting + ": must not be negative"

				fromFile := writeConfigFile(t, dur.yaml("-1s"))
				cfg, err := config.Load([]string{"--config", fromFile}, noEnv, io.Discard)
				if err == nil {
					t.Fatalf("from the file: Load() = %+v, nil; want the negative value rejected", cfg)
				}
				if !strings.Contains(err.Error(), want) {
					t.Errorf("from the file: Load() = %v, want it to say %q", err, want)
				}

				cfg, err = config.Load(nil, envOf(map[string]string{dur.env: "-1s"}), io.Discard)
				if err == nil {
					t.Fatalf("from the environment: Load() = %+v, nil; want the negative value "+
						"rejected", cfg)
				}
				if !strings.Contains(err.Error(), want) {
					t.Errorf("from the environment: Load() = %v, want it to say %q", err, want)
				}
				if cfg.HTTP.Addr != "" {
					t.Errorf("Load() returned %+v alongside the error, want the zero Config", cfg)
				}
			})
		}
	})

	t.Run("both streaming durations are capped at an hour", func(t *testing.T) {
		// Attributes checked: Streaming.Lifetime at exactly streaming.MaxLifetime
		// and the error and its substrings one minute past it; then
		// Streaming.IdleTimeout at exactly its own hour cap and the error and
		// its substrings far beyond it.
		t.Parallel()

		// The two caps are the same hour but come from different places, which
		// is why this scenario is written out rather than run over the table:
		// the lifetime's bounds how long an observed URL keeps working on a
		// plain-HTTP LAN and is the contract's, while the idle timeout's bounds
		// how long a stalled connection may hold a connection-cap slot and is
		// this package's own.
		cfg, err := config.Load(nil,
			envOf(map[string]string{config.EnvStreamingLifetime: streaming.MaxLifetime.String()}),
			io.Discard)
		if err != nil {
			t.Fatalf("exactly the cap: Load() = %v, want nil — streaming.New accepts this "+
				"boundary, so refusing it here would be a configuration one package takes and "+
				"the other does not", err)
		}
		if got := cfg.Streaming.Lifetime; got != streaming.MaxLifetime {
			t.Errorf("exactly the cap: Streaming.Lifetime = %s, want %s", got, streaming.MaxLifetime)
		}

		over := (streaming.MaxLifetime + time.Minute).String()
		cfg, err = config.Load(nil,
			envOf(map[string]string{config.EnvStreamingLifetime: over}), io.Discard)
		if err == nil {
			t.Fatalf("past the cap: Load() = %+v, nil; want the value refused", cfg)
		}
		if !strings.Contains(err.Error(), "streaming.lifetime: ") {
			t.Errorf("past the cap: Load() = %v, want it to name streaming.lifetime", err)
		}
		if !strings.Contains(err.Error(), streaming.MaxLifetime.String()) {
			t.Errorf("past the cap: Load() = %v, want it to quote the %s cap, which is the "+
				"number the operator has to come back under", err, streaming.MaxLifetime)
		}
		if cfg.HTTP.Addr != "" {
			t.Errorf("past the cap: Load() returned %+v alongside the error, want the zero "+
				"Config", cfg)
		}

		// The idle timeout's cap is unexported and not the contract's, so the
		// literal hour stands in for it here.
		cfg, err = config.Load(nil,
			envOf(map[string]string{config.EnvStreamingIdleTimeout: "1h"}), io.Discard)
		if err != nil {
			t.Fatalf("exactly the idle cap: Load() = %v, want nil", err)
		}
		if got := cfg.Streaming.IdleTimeout; got != time.Hour {
			t.Errorf("exactly the idle cap: Streaming.IdleTimeout = %s, want %s", got, time.Hour)
		}

		// A year held a connection-cap slot for a year before the cap; it is
		// now the value that proves the idle timeout has a bound of its own.
		cfg, err = config.Load(nil,
			envOf(map[string]string{config.EnvStreamingIdleTimeout: "8760h"}), io.Discard)
		if err == nil {
			t.Fatalf("past the idle cap: Load() = %+v, nil; want the value refused", cfg)
		}
		if !strings.Contains(err.Error(), "streaming.idleTimeout: ") {
			t.Errorf("past the idle cap: Load() = %v, want it to name streaming.idleTimeout", err)
		}
		if !strings.Contains(err.Error(), time.Hour.String()) {
			t.Errorf("past the idle cap: Load() = %v, want it to quote the %s cap, which is the "+
				"number the operator has to come back under", err, time.Hour)
		}
		if cfg.HTTP.Addr != "" {
			t.Errorf("past the idle cap: Load() returned %+v alongside the error, want the zero "+
				"Config", cfg)
		}
	})

	t.Run("neither streaming duration has a flag", func(t *testing.T) {
		t.Parallel()

		// Deliberate, and the same decision the connection caps and
		// runtime.memoryLimitMiB got: these are once-per-deployment tuning
		// values rather than per-invocation overrides. A flag that quietly
		// appeared would be a fourth source with its own precedence rule, so
		// the absence is worth pinning.
		for _, name := range []string{"--streaming-lifetime", "--streaming-idle-timeout"} {
			t.Run(name, func(t *testing.T) {
				// Attributes checked: that Load rejects the flag, and that the
				// usage text reached the usage writer.
				t.Parallel()

				var usage bytes.Buffer
				cfg, err := config.Load([]string{name, "5m"}, noEnv, &usage)
				if err == nil {
					t.Fatalf("Load(%s) = %+v, nil; want the undefined flag rejected", name, cfg)
				}
				if !strings.Contains(usage.String(), "-http-addr") {
					t.Errorf("the usage writer received %q, want the flag list", usage.String())
				}
			})
		}
	})

	t.Run("the allowed hosts resolve from the file and the environment", func(t *testing.T) {
		t.Parallel()

		// allowedHostsYAML is a document listing hosts under http.allowedHosts.
		const allowedHostsYAML = "http:\n  allowedHosts:\n    - Media.Fritz.Box.\n    - nas\n"

		t.Run("the file's list is read and normalised", func(t *testing.T) {
			// Attributes checked: HTTP.AllowedHosts, lowercased and without the
			// trailing dot, in the order the file listed them.
			t.Parallel()

			cfg, err := config.Load([]string{"--config", writeConfigFile(t, allowedHostsYAML)}, noEnv, io.Discard)
			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if got, want := strings.Join(cfg.HTTP.AllowedHosts, ","), "media.fritz.box,nas"; got != want {
				t.Errorf("HTTP.AllowedHosts = %v, want [%s] — a browser sends the name in lowercase "+
					"and without the root dot, so that is the spelling it is matched against",
					cfg.HTTP.AllowedHosts, want)
			}
		})

		t.Run("the environment's list replaces the file's", func(t *testing.T) {
			// Attributes checked: HTTP.AllowedHosts after a variable listing two
			// names with stray whitespace and an empty entry.
			t.Parallel()

			cfg, err := config.Load([]string{"--config", writeConfigFile(t, allowedHostsYAML)},
				envOf(map[string]string{config.EnvHTTPAllowedHosts: " a.lan , B.lan,"}), io.Discard)
			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if got, want := strings.Join(cfg.HTTP.AllowedHosts, ","), "a.lan,b.lan"; got != want {
				t.Errorf("HTTP.AllowedHosts = %v, want [%s] — the add-on form hands over one "+
					"comma-separated line, and a list from it replaces the file's rather than adding to it",
					cfg.HTTP.AllowedHosts, want)
			}
		})

		t.Run("a blank variable falls through to the file", func(t *testing.T) {
			// Attributes checked: HTTP.AllowedHosts for an empty and a
			// whitespace-only variable over a file that lists two names.
			t.Parallel()

			path := writeConfigFile(t, allowedHostsYAML)
			for _, blank := range []string{"", "   "} {
				cfg, err := config.Load([]string{"--config", path},
					envOf(map[string]string{config.EnvHTTPAllowedHosts: blank}), io.Discard)
				if err != nil {
					t.Fatalf("Load() with %s=%q = %v; an empty form field must not stop the server booting",
						config.EnvHTTPAllowedHosts, blank, err)
				}
				if got, want := strings.Join(cfg.HTTP.AllowedHosts, ","), "media.fritz.box,nas"; got != want {
					t.Errorf("HTTP.AllowedHosts with %s=%q = %v, want [%s]",
						config.EnvHTTPAllowedHosts, blank, cfg.HTTP.AllowedHosts, want)
				}
			}
		})

		t.Run("a malformed name is refused, naming where it came from", func(t *testing.T) {
			// Attributes checked: that Load returns an error naming
			// http.allowedHosts[1] for a name with a port, from the variable.
			t.Parallel()

			_, err := config.Load(nil, envOf(map[string]string{config.EnvHTTPAllowedHosts: "a.lan,nas:8080"}), io.Discard)
			if err == nil || !strings.Contains(err.Error(), "http.allowedHosts[1]") {
				t.Fatalf("Load() = %v, want an error naming http.allowedHosts[1]", err)
			}
		})

		t.Run("only the ASCII letters of an entry are lowercased", func(t *testing.T) {
			// Attributes checked: the whole text of the error Load returns for an
			// entry outside ASCII, which quotes the entry as normalising left it.
			t.Parallel()

			// Built from their code points, so the source holds no character an
			// editor could swap for a lookalike: U+212A KELVIN SIGN, U+00C9 LATIN
			// CAPITAL LETTER E WITH ACUTE and U+FFFD REPLACEMENT CHARACTER.
			kelvin, eAcute, replacement := string(rune(0x212A)), string(rune(0x00C9)), string(rune(0xFFFD))

			for _, tc := range []struct {
				name string
				// entry is the variable's value.
				entry string
				// want is the entry as the error must quote it.
				want string
			}{
				{
					// Unicode case mapping would turn the sign into k and the
					// entry into an ASCII name no browser sends.
					name:  "a Kelvin sign is not folded to k",
					entry: kelvin + "ODI.Fritz.Box",
					want:  kelvin + "odi.fritz.box",
				},
				{
					name:  "an uppercase letter outside ASCII is left alone",
					entry: " " + eAcute + "COLE.LAN. ",
					want:  eAcute + "cole.lan",
				},
				{
					name:  "each byte that is not UTF-8 is quoted as a replacement character",
					entry: "A\xff\xfeB.LAN",
					want:  "a" + replacement + replacement + "b.lan",
				},
				{
					name:  "a byte that is not UTF-8 in an entry already in lowercase",
					entry: "a\xffb.lan",
					want:  "a" + replacement + "b.lan",
				},
			} {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()

					_, err := config.Load(nil, envOf(map[string]string{config.EnvHTTPAllowedHosts: tc.entry}), io.Discard)
					want := fmt.Sprintf("http.allowedHosts[0]: %q is not ASCII; write an internationalised name "+
						"in its xn-- form, which is what a browser sends", tc.want)
					if err == nil || err.Error() != want {
						t.Fatalf("Load() with %s=%q = %v, want the error %s",
							config.EnvHTTPAllowedHosts, tc.entry, err, want)
					}
				})
			}
		})

		t.Run("a suffix entry is refused, naming the zones that need none", func(t *testing.T) {
			// Attributes checked: the whole text of the error Load returns for an
			// entry with a leading dot, which lists the three zones the server
			// answers without configuration.
			t.Parallel()

			_, err := config.Load(nil, envOf(map[string]string{config.EnvHTTPAllowedHosts: ".Fritz.Box"}), io.Discard)
			const want = `http.allowedHosts[0]: ".fritz.box" starts with a dot; entries match exactly ` +
				"— names under .local, .home.arpa and .internal need no entry"
			if err == nil || err.Error() != want {
				t.Fatalf("Load() = %v, want the error %s", err, want)
			}
		})

		t.Run("the snake_case spelling is an unknown key", func(t *testing.T) {
			// Attributes checked: that a document spelling the key allowed_hosts
			// is refused rather than silently ignored, which would leave the
			// household locked out by the very name they meant to add.
			t.Parallel()

			path := writeConfigFile(t, "http:\n  allowed_hosts:\n    - nas.lan\n")
			if _, err := config.Load([]string{"--config", path}, noEnv, io.Discard); err == nil {
				t.Fatal("Load() = nil error for http.allowed_hosts, want the unknown key refused")
			}
		})

		t.Run("there is no flag", func(t *testing.T) {
			// Attributes checked: that Load rejects --http-allowed-hosts as
			// undefined. The same decision the connection caps got: a
			// once-per-deployment setting, not a per-invocation override.
			t.Parallel()

			var usage bytes.Buffer
			if cfg, err := config.Load([]string{"--http-allowed-hosts", "nas.lan"}, noEnv, &usage); err == nil {
				t.Fatalf("Load(--http-allowed-hosts) = %+v, nil; want the undefined flag rejected", cfg)
			}
		})
	})

	t.Run("the trusted proxies resolve from the file and the environment", func(t *testing.T) {
		t.Parallel()

		// trustedProxiesYAML lists two proxies under http.trustedProxies, the
		// first quoted so the whitespace around it survives YAML and reaches
		// normalize.
		const trustedProxiesYAML = "http:\n  trustedProxies:\n    - ' 172.30.32.0/23 '\n    - fd00::1\n"

		t.Run("the file's list is read and trimmed", func(t *testing.T) {
			// Attributes checked: HTTP.TrustedProxies, trimmed, in the order the
			// file listed them.
			t.Parallel()

			cfg, err := config.Load([]string{"--config", writeConfigFile(t, trustedProxiesYAML)}, noEnv, io.Discard)
			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if got, want := strings.Join(cfg.HTTP.TrustedProxies, ","), "172.30.32.0/23,fd00::1"; got != want {
				t.Errorf("HTTP.TrustedProxies = %q, want [%s]", cfg.HTTP.TrustedProxies, want)
			}
		})

		t.Run("the environment's list replaces the file's", func(t *testing.T) {
			// Attributes checked: HTTP.TrustedProxies after a variable listing two
			// entries with stray whitespace and an empty entry.
			t.Parallel()

			cfg, err := config.Load([]string{"--config", writeConfigFile(t, trustedProxiesYAML)},
				envOf(map[string]string{config.EnvHTTPTrustedProxies: " 10.0.0.1 , 192.168.0.0/16,"}), io.Discard)
			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if got, want := strings.Join(cfg.HTTP.TrustedProxies, ","), "10.0.0.1,192.168.0.0/16"; got != want {
				t.Errorf("HTTP.TrustedProxies = %q, want [%s] — the add-on form hands over one "+
					"comma-separated line, and a list from it replaces the file's rather than adding to it",
					cfg.HTTP.TrustedProxies, want)
			}
		})

		t.Run("a variable that lists nothing falls through to the file", func(t *testing.T) {
			// Attributes checked: HTTP.TrustedProxies for an empty, a
			// whitespace-only and a commas-only variable over a file listing two.
			t.Parallel()

			path := writeConfigFile(t, trustedProxiesYAML)
			for _, blank := range []string{"", "   ", " , ,"} {
				cfg, err := config.Load([]string{"--config", path},
					envOf(map[string]string{config.EnvHTTPTrustedProxies: blank}), io.Discard)
				if err != nil {
					t.Fatalf("Load() with %s=%q = %v; an empty form field must not stop the server booting",
						config.EnvHTTPTrustedProxies, blank, err)
				}
				if got, want := strings.Join(cfg.HTTP.TrustedProxies, ","), "172.30.32.0/23,fd00::1"; got != want {
					t.Errorf("HTTP.TrustedProxies with %s=%q = %q, want [%s]",
						config.EnvHTTPTrustedProxies, blank, cfg.HTTP.TrustedProxies, want)
				}
			}
		})

		t.Run("a malformed entry is refused by its index, from either source", func(t *testing.T) {
			t.Parallel()

			tests := []struct {
				name string
				args []string
				env  map[string]string
				want string
			}{
				{
					name: "from the variable",
					env:  map[string]string{config.EnvHTTPTrustedProxies: "10.0.0.1,10.0.0.0/33"},
					want: "http.trustedProxies[1]: ",
				},
				{
					name: "from the file",
					args: []string{"--config", writeConfigFile(t, "http:\n  trustedProxies:\n    - not-an-ip\n")},
					want: "http.trustedProxies[0]: ",
				},
			}
			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					// Attributes checked: that Load returns an error containing the
					// entry's http.trustedProxies[i] path, and no configuration.
					t.Parallel()

					cfg, err := config.Load(tc.args, envOf(tc.env), io.Discard)
					if err == nil || !strings.Contains(err.Error(), tc.want) {
						t.Fatalf("Load() = %v, want an error naming %q", err, tc.want)
					}
					if got := cfg.HTTP.TrustedProxies; got != nil {
						t.Errorf("Load() returned HTTP.TrustedProxies = %q alongside its error, want "+
							"no configuration", got)
					}
				})
			}
		})

		t.Run("there is no flag", func(t *testing.T) {
			// Attributes checked: that Load rejects --http-trusted-proxies as
			// undefined, the same decision the allowed hosts got.
			t.Parallel()

			var usage bytes.Buffer
			if cfg, err := config.Load([]string{"--http-trusted-proxies", "10.0.0.1"}, noEnv, &usage); err == nil {
				t.Fatalf("Load(--http-trusted-proxies) = %+v, nil; want the undefined flag rejected", cfg)
			}
		})
	})

	t.Run("the trusted hops resolve from the file and the environment", func(t *testing.T) {
		t.Parallel()

		// trustedHopsYAML lists one proxy and two hops, the first hop quoted so
		// the whitespace around it survives YAML and reaches normalize. The
		// proxy is there so a hop read into the proxy list, or the other way
		// round, fails the row.
		const trustedHopsYAML = "http:\n  trustedProxies:\n    - 172.30.32.2\n" +
			"  trustedHops:\n    - ' 172.30.32.1 '\n    - fd00::1\n"

		t.Run("the environment variable is named on the trusted proxies' pattern", func(t *testing.T) {
			// Attributes checked: the value of config.EnvHTTPTrustedHops.
			t.Parallel()

			if got, want := config.EnvHTTPTrustedHops, "MEDIAPLAYER_HTTP_TRUSTED_HOPS"; got != want {
				t.Errorf("config.EnvHTTPTrustedHops = %q, want %q", got, want)
			}
		})

		t.Run("the file's list is read and trimmed, apart from the proxies", func(t *testing.T) {
			// Attributes checked: HTTP.TrustedHops, trimmed, in the order the
			// file listed them, and HTTP.TrustedProxies untouched by them.
			t.Parallel()

			cfg, err := config.Load([]string{"--config", writeConfigFile(t, trustedHopsYAML)}, noEnv, io.Discard)
			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if got, want := strings.Join(cfg.HTTP.TrustedHops, ","), "172.30.32.1,fd00::1"; got != want {
				t.Errorf("HTTP.TrustedHops = %q, want [%s]", cfg.HTTP.TrustedHops, want)
			}
			if got, want := strings.Join(cfg.HTTP.TrustedProxies, ","), "172.30.32.2"; got != want {
				t.Errorf("HTTP.TrustedProxies = %q, want [%s]", cfg.HTTP.TrustedProxies, want)
			}
		})

		t.Run("the environment's list replaces the file's", func(t *testing.T) {
			// Attributes checked: HTTP.TrustedHops after a variable listing two
			// entries with stray whitespace and an empty entry.
			t.Parallel()

			cfg, err := config.Load([]string{"--config", writeConfigFile(t, trustedHopsYAML)},
				envOf(map[string]string{config.EnvHTTPTrustedHops: " 10.0.0.1 , 192.168.0.0/16,"}), io.Discard)
			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if got, want := strings.Join(cfg.HTTP.TrustedHops, ","), "10.0.0.1,192.168.0.0/16"; got != want {
				t.Errorf("HTTP.TrustedHops = %q, want [%s]", cfg.HTTP.TrustedHops, want)
			}
		})

		t.Run("a variable that lists nothing falls through to the file", func(t *testing.T) {
			// Attributes checked: HTTP.TrustedHops for an empty and a
			// commas-only variable over a file listing two.
			t.Parallel()

			path := writeConfigFile(t, trustedHopsYAML)
			for _, blank := range []string{"", " , ,"} {
				cfg, err := config.Load([]string{"--config", path},
					envOf(map[string]string{config.EnvHTTPTrustedHops: blank}), io.Discard)
				if err != nil {
					t.Fatalf("Load() with %s=%q = %v", config.EnvHTTPTrustedHops, blank, err)
				}
				if got, want := strings.Join(cfg.HTTP.TrustedHops, ","), "172.30.32.1,fd00::1"; got != want {
					t.Errorf("HTTP.TrustedHops with %s=%q = %q, want [%s]",
						config.EnvHTTPTrustedHops, blank, cfg.HTTP.TrustedHops, want)
				}
			}
		})

		t.Run("a malformed entry is refused by its index, from either source", func(t *testing.T) {
			t.Parallel()

			tests := []struct {
				name string
				args []string
				env  map[string]string
				want string
			}{
				{
					name: "from the variable",
					env:  map[string]string{config.EnvHTTPTrustedHops: "10.0.0.1,10.0.0.0/33"},
					want: "http.trustedHops[1]: ",
				},
				{
					name: "from the file",
					args: []string{"--config", writeConfigFile(t, "http:\n  trustedHops:\n    - not-an-ip\n")},
					want: "http.trustedHops[0]: ",
				},
			}
			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					// Attributes checked: that Load returns an error containing the
					// entry's http.trustedHops[i] path, and no configuration.
					t.Parallel()

					cfg, err := config.Load(tc.args, envOf(tc.env), io.Discard)
					if err == nil || !strings.Contains(err.Error(), tc.want) {
						t.Fatalf("Load() = %v, want an error naming %q", err, tc.want)
					}
					if got := cfg.HTTP.TrustedHops; got != nil {
						t.Errorf("Load() returned HTTP.TrustedHops = %q alongside its error, want "+
							"no configuration", got)
					}
				})
			}
		})
	})

	t.Run("the identity proxies resolve from the file and the environment", func(t *testing.T) {
		t.Parallel()

		// identityProxiesYAML lists one trusted proxy, one hop and two identity
		// proxies, the first quoted so the whitespace around it survives YAML
		// and reaches normalize. The other two lists are there, each holding an
		// address of its own, so an entry read into the wrong list fails the row.
		const identityProxiesYAML = "http:\n  trustedProxies:\n    - 10.0.0.9\n" +
			"  trustedHops:\n    - 172.30.32.1\n" +
			"  identityProxies:\n    - ' 172.30.32.2 '\n    - fd00::1\n"

		t.Run("the environment variable is named on the trusted proxies' pattern", func(t *testing.T) {
			// Attributes checked: the value of config.EnvHTTPIdentityProxies.
			t.Parallel()

			if got, want := config.EnvHTTPIdentityProxies, "MEDIAPLAYER_HTTP_IDENTITY_PROXIES"; got != want {
				t.Errorf("config.EnvHTTPIdentityProxies = %q, want %q", got, want)
			}
		})

		t.Run("nothing set believes no identity", func(t *testing.T) {
			// Attributes checked: HTTP.IdentityProxies with no file, no
			// environment and no flags.
			t.Parallel()

			cfg, err := config.Load(nil, noEnv, io.Discard)
			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if got := cfg.HTTP.IdentityProxies; len(got) != 0 {
				t.Errorf("HTTP.IdentityProxies = %q, want none — only a deployment that knows its "+
					"proxy rewrites X-Remote-User-Id may name one", got)
			}
		})

		t.Run("the file's list is read and trimmed, apart from the other two lists", func(t *testing.T) {
			// Attributes checked: HTTP.IdentityProxies, trimmed, in the order the
			// file listed them, and HTTP.TrustedProxies and HTTP.TrustedHops
			// untouched by them.
			t.Parallel()

			cfg, err := config.Load([]string{"--config", writeConfigFile(t, identityProxiesYAML)}, noEnv, io.Discard)
			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if got, want := strings.Join(cfg.HTTP.IdentityProxies, ","), "172.30.32.2,fd00::1"; got != want {
				t.Errorf("HTTP.IdentityProxies = %q, want [%s]", cfg.HTTP.IdentityProxies, want)
			}
			if got, want := strings.Join(cfg.HTTP.TrustedProxies, ","), "10.0.0.9"; got != want {
				t.Errorf("HTTP.TrustedProxies = %q, want [%s]", cfg.HTTP.TrustedProxies, want)
			}
			if got, want := strings.Join(cfg.HTTP.TrustedHops, ","), "172.30.32.1"; got != want {
				t.Errorf("HTTP.TrustedHops = %q, want [%s]", cfg.HTTP.TrustedHops, want)
			}
		})

		t.Run("the environment's list replaces the file's", func(t *testing.T) {
			// Attributes checked: HTTP.IdentityProxies after a variable listing
			// two entries with stray whitespace and an empty entry.
			t.Parallel()

			cfg, err := config.Load([]string{"--config", writeConfigFile(t, identityProxiesYAML)},
				envOf(map[string]string{config.EnvHTTPIdentityProxies: " 10.0.0.1 , 192.168.0.0/16,"}), io.Discard)
			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if got, want := strings.Join(cfg.HTTP.IdentityProxies, ","), "10.0.0.1,192.168.0.0/16"; got != want {
				t.Errorf("HTTP.IdentityProxies = %q, want [%s]", cfg.HTTP.IdentityProxies, want)
			}
		})

		t.Run("a variable that lists nothing falls through to the file", func(t *testing.T) {
			// Attributes checked: HTTP.IdentityProxies for an empty, a
			// whitespace-only and a commas-only variable over a file listing two.
			t.Parallel()

			path := writeConfigFile(t, identityProxiesYAML)
			for _, blank := range []string{"", "   ", " , ,"} {
				cfg, err := config.Load([]string{"--config", path},
					envOf(map[string]string{config.EnvHTTPIdentityProxies: blank}), io.Discard)
				if err != nil {
					t.Fatalf("Load() with %s=%q = %v", config.EnvHTTPIdentityProxies, blank, err)
				}
				if got, want := strings.Join(cfg.HTTP.IdentityProxies, ","), "172.30.32.2,fd00::1"; got != want {
					t.Errorf("HTTP.IdentityProxies with %s=%q = %q, want [%s]",
						config.EnvHTTPIdentityProxies, blank, cfg.HTTP.IdentityProxies, want)
				}
			}
		})

		t.Run("a malformed entry is refused by its index, from either source", func(t *testing.T) {
			t.Parallel()

			tests := []struct {
				name string
				args []string
				env  map[string]string
				want string
			}{
				{
					name: "from the variable",
					env:  map[string]string{config.EnvHTTPIdentityProxies: "10.0.0.1,10.0.0.0/33"},
					want: "http.identityProxies[1]: ",
				},
				{
					name: "from the file",
					args: []string{"--config", writeConfigFile(t, "http:\n  identityProxies:\n    - not-an-ip\n")},
					want: "http.identityProxies[0]: ",
				},
			}
			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					// Attributes checked: that Load returns an error containing the
					// entry's http.identityProxies[i] path, and no configuration.
					t.Parallel()

					cfg, err := config.Load(tc.args, envOf(tc.env), io.Discard)
					if err == nil || !strings.Contains(err.Error(), tc.want) {
						t.Fatalf("Load() = %v, want an error naming %q", err, tc.want)
					}
					if got := cfg.HTTP.IdentityProxies; got != nil {
						t.Errorf("Load() returned HTTP.IdentityProxies = %q alongside its error, want "+
							"no configuration", got)
					}
				})
			}
		})

		t.Run("there is no flag", func(t *testing.T) {
			// Attributes checked: that Load rejects --http-identity-proxies as
			// undefined, the same decision the other two lists got.
			t.Parallel()

			var usage bytes.Buffer
			if cfg, err := config.Load([]string{"--http-identity-proxies", "10.0.0.1"}, noEnv, &usage); err == nil {
				t.Fatalf("Load(--http-identity-proxies) = %+v, nil; want the undefined flag rejected", cfg)
			}
		})
	})

	t.Run("the child identity resolves from the file and the environment", func(t *testing.T) {
		t.Parallel()

		// childIdentityYAML sets the pair beside runtime.memoryLimitMiB, at
		// three different numbers, so no key can pass by being read into a
		// neighbour's field.
		const childIdentityYAML = "runtime:\n  memoryLimitMiB: 512\n  childUid: 2001\n  childGid: 2002\n"

		t.Run("the environment variables are named on the runtime section's pattern", func(t *testing.T) {
			// Attributes checked: the values of config.EnvRuntimeChildUID and
			// config.EnvRuntimeChildGID.
			t.Parallel()

			if got, want := config.EnvRuntimeChildUID, "MEDIAPLAYER_RUNTIME_CHILD_UID"; got != want {
				t.Errorf("config.EnvRuntimeChildUID = %q, want %q", got, want)
			}
			if got, want := config.EnvRuntimeChildGID, "MEDIAPLAYER_RUNTIME_CHILD_GID"; got != want {
				t.Errorf("config.EnvRuntimeChildGID = %q, want %q", got, want)
			}
			if got, want := config.EnvRuntimeChildUIDCount, "MEDIAPLAYER_RUNTIME_CHILD_UID_COUNT"; got != want {
				t.Errorf("config.EnvRuntimeChildUIDCount = %q, want %q", got, want)
			}
		})

		// childRangeYAML is childIdentityYAML with runtime.childUidCount added,
		// at a fourth distinct number, so the count cannot pass by being read
		// into the uid, the gid or the memory limit (#1153).
		const childRangeYAML = childIdentityYAML + "  childUidCount: 3\n"

		tests := []struct {
			// name is the subtest's name.
			name string
			// yaml is the document to load, or empty for no file.
			yaml string
			// env is the environment Load sees.
			env map[string]string
			// wantUID and wantGID are the resolved Runtime.ChildUID and ChildGID.
			wantUID, wantGID int
			// wantCount is the resolved Runtime.ChildUIDCount.
			wantCount int
		}{
			{
				name: "nothing set leaves both at zero",
			},
			{
				name:    "the file sets both, apart from the memory limit",
				yaml:    childIdentityYAML,
				wantUID: 2001,
				wantGID: 2002,
			},
			{
				name: "the environment sets both",
				env: map[string]string{
					config.EnvRuntimeChildUID: "3001",
					config.EnvRuntimeChildGID: "3002",
				},
				wantUID: 3001,
				wantGID: 3002,
			},
			{
				name: "the environment beats the file",
				yaml: childIdentityYAML,
				env: map[string]string{
					config.EnvRuntimeChildUID: "3001",
					config.EnvRuntimeChildGID: "3002",
				},
				wantUID: 3001,
				wantGID: 3002,
			},
			{
				// The same zero-means-unset lift the memory limit gets.
				name: "the environment can lift the file's pair with zeros",
				yaml: childIdentityYAML,
				env: map[string]string{
					config.EnvRuntimeChildUID: "0",
					config.EnvRuntimeChildGID: "0",
				},
				wantUID: 0,
				wantGID: 0,
			},
			{
				// An empty add-on form field must not boot-loop the server.
				name: "blank variables fall through to the file",
				yaml: childIdentityYAML,
				env: map[string]string{
					config.EnvRuntimeChildUID: "",
					config.EnvRuntimeChildGID: "   ",
				},
				wantUID: 2001,
				wantGID: 2002,
			},
			{
				name: "whitespace-padded digits still parse",
				env: map[string]string{
					config.EnvRuntimeChildUID: " 3001 ",
					config.EnvRuntimeChildGID: " 3002 ",
				},
				wantUID: 3001,
				wantGID: 3002,
			},
			{
				name:      "the file sets a uid count beside the pair",
				yaml:      childRangeYAML,
				wantUID:   2001,
				wantGID:   2002,
				wantCount: 3,
			},
			{
				name: "the environment sets a uid count beside the pair",
				env: map[string]string{
					config.EnvRuntimeChildUID:      "3001",
					config.EnvRuntimeChildGID:      "3002",
					config.EnvRuntimeChildUIDCount: "4",
				},
				wantUID:   3001,
				wantGID:   3002,
				wantCount: 4,
			},
			{
				name: "the uid count variable beats the file",
				yaml: childRangeYAML,
				env: map[string]string{
					config.EnvRuntimeChildUIDCount: "4",
				},
				wantUID:   2001,
				wantGID:   2002,
				wantCount: 4,
			},
			{
				// An empty add-on form field must not boot-loop the server.
				name: "a blank uid count variable falls through to the file",
				yaml: childRangeYAML,
				env: map[string]string{
					config.EnvRuntimeChildUIDCount: "   ",
				},
				wantUID:   2001,
				wantGID:   2002,
				wantCount: 3,
			},
			{
				name: "a whitespace-padded uid count still parses",
				yaml: childIdentityYAML,
				env: map[string]string{
					config.EnvRuntimeChildUIDCount: " 4 ",
				},
				wantUID:   2001,
				wantGID:   2002,
				wantCount: 4,
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Runtime.ChildUID, Runtime.ChildGID and
				// Runtime.ChildUIDCount, and Runtime.MemoryLimitMiB untouched when
				// the file set it too.
				t.Parallel()

				var args []string
				if tc.yaml != "" {
					args = []string{"--config", writeConfigFile(t, tc.yaml)}
				}
				cfg, err := config.Load(args, envOf(tc.env), io.Discard)
				if err != nil {
					t.Fatalf("Load() = %v, want nil", err)
				}
				if got := cfg.Runtime.ChildUID; got != tc.wantUID {
					t.Errorf("Runtime.ChildUID = %d, want %d", got, tc.wantUID)
				}
				if got := cfg.Runtime.ChildGID; got != tc.wantGID {
					t.Errorf("Runtime.ChildGID = %d, want %d", got, tc.wantGID)
				}
				if got := cfg.Runtime.ChildUIDCount; got != tc.wantCount {
					t.Errorf("Runtime.ChildUIDCount = %d, want %d", got, tc.wantCount)
				}
				if tc.yaml != "" && cfg.Runtime.MemoryLimitMiB != 512 {
					t.Errorf("Runtime.MemoryLimitMiB = %d, want 512 — a child-identity key was read "+
						"into its neighbour", cfg.Runtime.MemoryLimitMiB)
				}
			})
		}

		refusals := []struct {
			// name is the subtest's name.
			name string
			// yaml is the document to load, or empty for no file.
			yaml string
			// env is the environment Load sees.
			env map[string]string
			// want are substrings the error must carry.
			want []string
		}{
			{
				name: "a uid variable that is not a whole number",
				env: map[string]string{
					config.EnvRuntimeChildUID: "mediachild",
					config.EnvRuntimeChildGID: "2001",
				},
				want: []string{config.EnvRuntimeChildUID, `"mediachild"`},
			},
			{
				name: "a gid variable that is not a whole number",
				env: map[string]string{
					config.EnvRuntimeChildUID: "2001",
					config.EnvRuntimeChildGID: "2001.5",
				},
				want: []string{config.EnvRuntimeChildGID, `"2001.5"`},
			},
			{
				// Validate's pairing rule reaches Load: one half set is refused,
				// whichever source set it.
				name: "the file sets a uid alone",
				yaml: "runtime:\n  childUid: 2001\n",
				want: []string{"runtime.childUid", "runtime.childGid"},
			},
			{
				name: "the environment sets a negative gid",
				env: map[string]string{
					config.EnvRuntimeChildUID: "2001",
					config.EnvRuntimeChildGID: "-1",
				},
				want: []string{"runtime.childGid"},
			},
			{
				name: "a uid count variable that is not a whole number",
				env: map[string]string{
					config.EnvRuntimeChildUID:      "2001",
					config.EnvRuntimeChildGID:      "2001",
					config.EnvRuntimeChildUIDCount: "four",
				},
				want: []string{config.EnvRuntimeChildUIDCount, `"four"`},
			},
			{
				// Validate's rule reaches Load: a count with no uid to start
				// from means nothing.
				name: "the file sets a uid count alone",
				yaml: "runtime:\n  childUidCount: 4\n",
				want: []string{"runtime.childUidCount"},
			},
			{
				name: "the environment sets a negative uid count",
				env: map[string]string{
					config.EnvRuntimeChildUID:      "2001",
					config.EnvRuntimeChildGID:      "2001",
					config.EnvRuntimeChildUIDCount: "-1",
				},
				want: []string{"runtime.childUidCount"},
			},
		}
		for _, tc := range refusals {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that Load's error carries every substring
				// in want, and that it returned no configuration.
				t.Parallel()

				var args []string
				if tc.yaml != "" {
					args = []string{"--config", writeConfigFile(t, tc.yaml)}
				}
				cfg, err := config.Load(args, envOf(tc.env), io.Discard)
				if err == nil {
					t.Fatalf("Load() = %+v, nil; want the child identity refused", cfg)
				}
				for _, want := range tc.want {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("Load() = %v, want it to contain %q", err, want)
					}
				}
				if cfg.HTTP.Addr != "" {
					t.Errorf("Load() returned %+v alongside the error, want the zero Config", cfg)
				}
			})
		}
	})

	t.Run("the startup scan resolves from the file and the environment", func(t *testing.T) {
		t.Parallel()

		// onStartupYAML and offStartupYAML set the option alone in a scan:
		// block, so a loader that rebuilt the block from the new key would
		// reset Scan.Extensions — which every row below checks.
		const (
			onStartupYAML  = "scan:\n  onStartup: true\n"
			offStartupYAML = "scan:\n  onStartup: false\n"
		)
		// defaultExtensions is Scan.Extensions as Defaults declares it, joined.
		const defaultExtensions = ".mp4,.m4v"

		t.Run("the environment variable is named on the scan section's pattern", func(t *testing.T) {
			// Attributes checked: the value of config.EnvScanOnStartup.
			t.Parallel()

			if got, want := config.EnvScanOnStartup, "MEDIAPLAYER_SCAN_ON_STARTUP"; got != want {
				t.Errorf("config.EnvScanOnStartup = %q, want %q", got, want)
			}
		})

		tests := []struct {
			// name is the subtest's name.
			name string
			// yaml is the document to load, or empty for no file.
			yaml string
			// env is the environment Load sees.
			env map[string]string
			// want is the resolved Scan.OnStartup.
			want bool
			// wantExtensions is the resolved Scan.Extensions, joined with commas.
			wantExtensions string
		}{
			{
				// Opt-in: a library large enough to matter must not be walked on
				// every restart unless someone asked for it.
				name:           "nothing set leaves it off",
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the file turns it on without touching the extensions",
				yaml:           onStartupYAML,
				want:           true,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the file can say off explicitly",
				yaml:           offStartupYAML,
				want:           false,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the file sets it beside the extensions",
				yaml:           "scan:\n  extensions:\n    - .mp4\n  onStartup: true\n",
				want:           true,
				wantExtensions: ".mp4",
			},
			{
				name:           "the environment turns it on with true",
				env:            map[string]string{config.EnvScanOnStartup: "true"},
				want:           true,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the environment turns it on with 1",
				env:            map[string]string{config.EnvScanOnStartup: "1"},
				want:           true,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the environment reads TRUE as strconv.ParseBool does",
				env:            map[string]string{config.EnvScanOnStartup: "TRUE"},
				want:           true,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the environment beats the file with false",
				yaml:           onStartupYAML,
				env:            map[string]string{config.EnvScanOnStartup: "false"},
				want:           false,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the environment beats the file with 0",
				yaml:           onStartupYAML,
				env:            map[string]string{config.EnvScanOnStartup: "0"},
				want:           false,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the environment beats a file that said off",
				yaml:           offStartupYAML,
				env:            map[string]string{config.EnvScanOnStartup: "true"},
				want:           true,
				wantExtensions: defaultExtensions,
			},
			{
				// A value copied with a trailing newline must still parse.
				name:           "whitespace around the value is trimmed",
				env:            map[string]string{config.EnvScanOnStartup: " true\n"},
				want:           true,
				wantExtensions: defaultExtensions,
			},
			{
				// An empty add-on form field must not boot-loop the server, nor
				// switch off what the file asked for.
				name:           "an empty variable falls through to the file",
				yaml:           onStartupYAML,
				env:            map[string]string{config.EnvScanOnStartup: ""},
				want:           true,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "a whitespace-only variable falls through to the file",
				yaml:           onStartupYAML,
				env:            map[string]string{config.EnvScanOnStartup: "  \t"},
				want:           true,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "a blank variable with no file falls through to the default",
				env:            map[string]string{config.EnvScanOnStartup: "   "},
				want:           false,
				wantExtensions: defaultExtensions,
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Scan.OnStartup, and Scan.Extensions beside it.
				t.Parallel()

				var args []string
				if tc.yaml != "" {
					args = []string{"--config", writeConfigFile(t, tc.yaml)}
				}
				cfg, err := config.Load(args, envOf(tc.env), io.Discard)
				if err != nil {
					t.Fatalf("Load() = %v, want nil", err)
				}
				if got := cfg.Scan.OnStartup; got != tc.want {
					t.Errorf("Scan.OnStartup = %t, want %t", got, tc.want)
				}
				if got := strings.Join(cfg.Scan.Extensions, ","); got != tc.wantExtensions {
					t.Errorf("Scan.Extensions = %v, want [%s] — scan.onStartup must not disturb "+
						"the list beside it", cfg.Scan.Extensions, tc.wantExtensions)
				}
			})
		}

		refusals := []struct {
			// name is the subtest's name.
			name string
			// args is the command line, beyond any --config the yaml adds.
			args []string
			// yaml is the document to load, or empty for no file.
			yaml string
			// env is the environment Load sees.
			env map[string]string
			// want are substrings the error must carry. A "{path}" entry stands
			// for the configuration file's path.
			want []string
		}{
			{
				// Refused rather than read as false: an operator who wrote "yes"
				// meant on, and silently booting without the scan would hide it.
				name: "a variable reading yes",
				env:  map[string]string{config.EnvScanOnStartup: "yes"},
				want: []string{"MEDIAPLAYER_SCAN_ON_STARTUP"},
			},
			{
				name: "a variable reading on",
				env:  map[string]string{config.EnvScanOnStartup: "on"},
				want: []string{"MEDIAPLAYER_SCAN_ON_STARTUP"},
			},
			{
				name: "a file value that is not a boolean",
				yaml: "scan:\n  onStartup: sometimes\n",
				want: []string{"{path}"},
			},
			{
				// Like every other deployment setting added since the flags, it
				// is set once per install, not per invocation.
				name: "a flag, which does not exist",
				args: []string{"--scan-on-startup"},
				want: []string{"scan-on-startup"},
			},
		}
		for _, tc := range refusals {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that Load's error carries every substring
				// in want, and that it returned no configuration.
				t.Parallel()

				args := tc.args
				path := ""
				if tc.yaml != "" {
					path = writeConfigFile(t, tc.yaml)
					args = append([]string{"--config", path}, args...)
				}
				cfg, err := config.Load(args, envOf(tc.env), io.Discard)
				if err == nil {
					t.Fatalf("Load() = %+v, nil; want the startup-scan setting refused", cfg)
				}
				for _, want := range tc.want {
					if want == "{path}" {
						want = path
					}
					if !strings.Contains(err.Error(), want) {
						t.Errorf("Load() = %v, want it to contain %q", err, want)
					}
				}
				if cfg.HTTP.Addr != "" {
					t.Errorf("Load() returned %+v alongside the error, want the zero Config", cfg)
				}
			})
		}
	})

	t.Run("the scan schedule resolves from the file and the environment", func(t *testing.T) {
		t.Parallel()

		// at0200YAML sets the schedule alone in a scan: block, so a loader that
		// rebuilt the block from the new key would reset Scan.Extensions and
		// Scan.OnStartup — which every row below checks.
		const at0200YAML = "scan:\n  schedule: \"02:00\"\n"
		// defaultExtensions is Scan.Extensions as Defaults declares it, joined.
		const defaultExtensions = ".mp4,.m4v"

		t.Run("the environment variable is named on the scan section's pattern", func(t *testing.T) {
			// Attributes checked: the value of config.EnvScanSchedule.
			t.Parallel()

			if got, want := config.EnvScanSchedule, "MEDIAPLAYER_SCAN_SCHEDULE"; got != want {
				t.Errorf("config.EnvScanSchedule = %q, want %q", got, want)
			}
		})

		tests := []struct {
			// name is the subtest's name.
			name string
			// yaml is the document to load, or empty for no file.
			yaml string
			// env is the environment Load sees.
			env map[string]string
			// wantSchedule is the resolved Scan.Schedule.
			wantSchedule string
			// wantDaily is what Scan.DailyAt returns when wantOn is true.
			wantDaily schedule.Daily
			// wantOn is Scan.DailyAt's second result.
			wantOn bool
			// wantExtensions is the resolved Scan.Extensions, joined with commas.
			wantExtensions string
			// wantOnStartup is the resolved Scan.OnStartup.
			wantOnStartup bool
		}{
			{
				// Nightly unless someone says otherwise (#44).
				name:           "nothing set rescans nightly at 03:00",
				wantSchedule:   "03:00",
				wantDaily:      schedule.Daily{Hour: 3, Minute: 0},
				wantOn:         true,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the file sets a time without touching the rest of the block",
				yaml:           "scan:\n  schedule: \"04:30\"\n",
				wantSchedule:   "04:30",
				wantDaily:      schedule.Daily{Hour: 4, Minute: 30},
				wantOn:         true,
				wantExtensions: defaultExtensions,
			},
			{
				// An operator writes a time unquoted; YAML must not read it as
				// anything but the text it is.
				name:           "the file sets a time unquoted",
				yaml:           "scan:\n  schedule: 04:30\n",
				wantSchedule:   "04:30",
				wantDaily:      schedule.Daily{Hour: 4, Minute: 30},
				wantOn:         true,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the file sets it beside the extensions and the startup scan",
				yaml:           "scan:\n  extensions:\n    - .mp4\n  onStartup: true\n  schedule: \"22:15\"\n",
				wantSchedule:   "22:15",
				wantDaily:      schedule.Daily{Hour: 22, Minute: 15},
				wantOn:         true,
				wantExtensions: ".mp4",
				wantOnStartup:  true,
			},
			{
				name:           "the file turns it off",
				yaml:           "scan:\n  schedule: \"off\"\n",
				wantSchedule:   "off",
				wantExtensions: defaultExtensions,
			},
			{
				// YAML 1.1 reads a bare off as a boolean; into this string it
				// has to stay the word an operator wrote.
				name:           "the file turns it off unquoted",
				yaml:           "scan:\n  schedule: off\n",
				wantSchedule:   "off",
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the file turns it off in capitals",
				yaml:           "scan:\n  schedule: \"OFF\"\n",
				wantSchedule:   "off",
				wantExtensions: defaultExtensions,
			},
			{
				// The file's other way of saying off: unlike the variable, a
				// key set to "" was written on purpose.
				name:           "the file turns it off with an empty string",
				yaml:           "scan:\n  schedule: \"\"\n",
				wantSchedule:   "",
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the file's value is trimmed",
				yaml:           "scan:\n  schedule: \" 04:30 \"\n",
				wantSchedule:   "04:30",
				wantDaily:      schedule.Daily{Hour: 4, Minute: 30},
				wantOn:         true,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the environment sets a time",
				env:            map[string]string{config.EnvScanSchedule: "04:30"},
				wantSchedule:   "04:30",
				wantDaily:      schedule.Daily{Hour: 4, Minute: 30},
				wantOn:         true,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the environment beats the file",
				yaml:           at0200YAML,
				env:            map[string]string{config.EnvScanSchedule: "04:30"},
				wantSchedule:   "04:30",
				wantDaily:      schedule.Daily{Hour: 4, Minute: 30},
				wantOn:         true,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the environment beats a file that said off",
				yaml:           "scan:\n  schedule: \"off\"\n",
				env:            map[string]string{config.EnvScanSchedule: "04:30"},
				wantSchedule:   "04:30",
				wantDaily:      schedule.Daily{Hour: 4, Minute: 30},
				wantOn:         true,
				wantExtensions: defaultExtensions,
			},
			{
				// A value copied with a trailing newline must still parse.
				name:           "whitespace around the variable is trimmed",
				env:            map[string]string{config.EnvScanSchedule: " 04:30\n"},
				wantSchedule:   "04:30",
				wantDaily:      schedule.Daily{Hour: 4, Minute: 30},
				wantOn:         true,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the environment turns off the file's time",
				yaml:           at0200YAML,
				env:            map[string]string{config.EnvScanSchedule: "off"},
				wantSchedule:   "off",
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the environment turns off the default, padded",
				env:            map[string]string{config.EnvScanSchedule: " off "},
				wantSchedule:   "off",
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the environment reads off in any case",
				yaml:           at0200YAML,
				env:            map[string]string{config.EnvScanSchedule: "OFF"},
				wantSchedule:   "off",
				wantExtensions: defaultExtensions,
			},
			{
				name:           "the environment reads Off in mixed case",
				env:            map[string]string{config.EnvScanSchedule: "Off"},
				wantSchedule:   "off",
				wantExtensions: defaultExtensions,
			},
			{
				// An empty add-on form field must not boot-loop the server, nor
				// switch off what the file asked for.
				name:           "an empty variable falls through to the file",
				yaml:           at0200YAML,
				env:            map[string]string{config.EnvScanSchedule: ""},
				wantSchedule:   "02:00",
				wantDaily:      schedule.Daily{Hour: 2, Minute: 0},
				wantOn:         true,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "a whitespace-only variable falls through to the file",
				yaml:           at0200YAML,
				env:            map[string]string{config.EnvScanSchedule: "  \t"},
				wantSchedule:   "02:00",
				wantDaily:      schedule.Daily{Hour: 2, Minute: 0},
				wantOn:         true,
				wantExtensions: defaultExtensions,
			},
			{
				name:           "a blank variable with no file falls through to the default",
				env:            map[string]string{config.EnvScanSchedule: "   "},
				wantSchedule:   "03:00",
				wantDaily:      schedule.Daily{Hour: 3, Minute: 0},
				wantOn:         true,
				wantExtensions: defaultExtensions,
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Scan.Schedule, both results of
				// Scan.DailyAt, and Scan.Extensions and Scan.OnStartup beside
				// them.
				t.Parallel()

				var args []string
				if tc.yaml != "" {
					args = []string{"--config", writeConfigFile(t, tc.yaml)}
				}
				cfg, err := config.Load(args, envOf(tc.env), io.Discard)
				if err != nil {
					t.Fatalf("Load() = %v, want nil", err)
				}
				if got := cfg.Scan.Schedule; got != tc.wantSchedule {
					t.Errorf("Scan.Schedule = %q, want %q", got, tc.wantSchedule)
				}
				daily, on := cfg.Scan.DailyAt()
				if on != tc.wantOn {
					t.Errorf("Scan.DailyAt() reports %t, want %t", on, tc.wantOn)
				}
				if on && tc.wantOn && daily != tc.wantDaily {
					t.Errorf("Scan.DailyAt() = %+v, want %+v", daily, tc.wantDaily)
				}
				if got := strings.Join(cfg.Scan.Extensions, ","); got != tc.wantExtensions {
					t.Errorf("Scan.Extensions = %v, want [%s] — scan.schedule must not disturb "+
						"the list beside it", cfg.Scan.Extensions, tc.wantExtensions)
				}
				if got := cfg.Scan.OnStartup; got != tc.wantOnStartup {
					t.Errorf("Scan.OnStartup = %t, want %t — scan.schedule must not disturb "+
						"the option beside it", got, tc.wantOnStartup)
				}
			})
		}

		refusals := []struct {
			// name is the subtest's name.
			name string
			// args is the command line, beyond any --config the yaml adds.
			args []string
			// yaml is the document to load, or empty for no file.
			yaml string
			// env is the environment Load sees.
			env map[string]string
			// want are substrings the error must carry.
			want []string
		}{
			{
				// Refused rather than read as off: an operator who typed a time
				// meant a scan, and silently booting without one would hide it.
				name: "a file value past the last hour",
				yaml: "scan:\n  schedule: \"25:00\"\n",
				want: []string{"scan.schedule", `"25:00"`},
			},
			{
				name: "a file value on a twelve-hour clock",
				yaml: "scan:\n  schedule: \"3pm\"\n",
				want: []string{"scan.schedule", `"3pm"`},
			},
			{
				name: "a variable on a twelve-hour clock",
				env:  map[string]string{config.EnvScanSchedule: "3pm"},
				want: []string{"scan.schedule", `"3pm"`},
			},
			{
				name: "a variable past the last hour",
				env:  map[string]string{config.EnvScanSchedule: "25:00"},
				want: []string{"scan.schedule", `"25:00"`},
			},
			{
				// No off-like spelling but off itself: "no" or "false" might as
				// well be a typo for a time.
				name: "a variable reading false",
				env:  map[string]string{config.EnvScanSchedule: "false"},
				want: []string{"scan.schedule", `"false"`},
			},
			{
				// Set once per install, not per invocation, like the startup scan.
				name: "a flag, which does not exist",
				args: []string{"--scan-schedule", "04:30"},
				want: []string{"scan-schedule"},
			},
		}
		for _, tc := range refusals {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that Load's error carries every substring
				// in want, and that it returned no configuration.
				t.Parallel()

				args := tc.args
				if tc.yaml != "" {
					args = append([]string{"--config", writeConfigFile(t, tc.yaml)}, args...)
				}
				cfg, err := config.Load(args, envOf(tc.env), io.Discard)
				if err == nil {
					t.Fatalf("Load() = %+v, nil; want the scan schedule refused", cfg)
				}
				for _, want := range tc.want {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("Load() = %v, want it to contain %q", err, want)
					}
				}
				if cfg.HTTP.Addr != "" {
					t.Errorf("Load() returned %+v alongside the error, want the zero Config", cfg)
				}
			})
		}
	})
}

// lineSeparator is one of the three code points yaml/v3 reads as a line break
// although JSON, and so the add-on's jq filter, writes it raw inside a string.
type lineSeparator struct {
	// name is how a subtest names the code point.
	name string
	// raw is the code point itself, built from its number so the source shows
	// which one it is and holds no invisible character.
	raw string
	// codePoint is how Load's error must name it.
	codePoint string
}

// lineSeparators returns NEL, LINE SEPARATOR and PARAGRAPH SEPARATOR, the three
// runes #718 refuses.
func lineSeparators() []lineSeparator {
	return []lineSeparator{
		{name: "NEL", raw: string(rune(0x0085)), codePoint: "U+0085"},
		{name: "LINE SEPARATOR", raw: string(rune(0x2028)), codePoint: "U+2028"},
		{name: "PARAGRAPH SEPARATOR", raw: string(rune(0x2029)), codePoint: "U+2029"},
	}
}

// TestLoadLineSeparators checks that a configuration file carrying a raw U+0085,
// U+2028 or U+2029 is refused rather than read with the rune folded into a line
// break (#718), while the escaped form and other non-ASCII text load unchanged.
// See the file header's scenarios 45 and 46.
func TestLoadLineSeparators(t *testing.T) {
	t.Parallel()

	t.Run("a raw line separator anywhere in the file is refused, naming the code point and line", func(t *testing.T) {
		t.Parallel()

		type refusal struct {
			// name says where the rune sits.
			name string
			// body is the whole file.
			body string
			// codePoint is the U+XXXX the error must carry.
			codePoint string
			// line is the "line N" the error must carry.
			line string
		}
		var refusals []refusal
		for _, sep := range lineSeparators() {
			refusals = append(refusals,
				refusal{
					name:      sep.name + " inside a JSON string, as jq writes it",
					body:      "{\"admin\":{\"token\":\"a" + sep.raw + "b\"}}\n",
					codePoint: sep.codePoint,
					line:      "line 1",
				},
				refusal{
					name:      sep.name + " inside a plain YAML scalar",
					body:      "data:\n  dir: /a" + sep.raw + "b\n",
					codePoint: sep.codePoint,
					line:      "line 2",
				},
				refusal{
					name:      sep.name + " on the fourth line",
					body:      "http:\n  addr: :8080\nadmin:\n  token: a" + sep.raw + "b\n",
					codePoint: sep.codePoint,
					line:      "line 4",
				},
				refusal{
					name:      sep.name + " inside a YAML comment",
					body:      "http:\n  addr: :8080 # note" + sep.raw + "\n",
					codePoint: sep.codePoint,
					line:      "line 2",
				},
			)
		}

		for _, tc := range refusals {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that Load's error carries the code point
				// and the 1-based line, and that it returned no configuration.
				t.Parallel()

				path := writeConfigFile(t, tc.body)
				cfg, err := config.Load(nil, envOf(map[string]string{config.EnvConfig: path}), io.Discard)
				if err == nil {
					t.Fatalf("Load() = %+v, nil; want the file refused — yaml/v3 folds a raw %s into a "+
						"line break, so the value read is not the value written", cfg, tc.codePoint)
				}
				for _, want := range []string{tc.codePoint, tc.line} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("Load() = %v, want it to contain %q", err, want)
					}
				}
				if cfg.HTTP.Addr != "" {
					t.Errorf("Load() returned %+v alongside the error, want the zero Config", cfg)
				}
			})
		}
	})

	t.Run("the escaped form of a line separator loads as the rune itself", func(t *testing.T) {
		t.Parallel()

		for _, sep := range lineSeparators() {
			t.Run(sep.name, func(t *testing.T) {
				// Attributes checked: Admin.Token.Reveal() is the real rune
				// between a and b, read from a YAML double-quoted \uXXXX escape.
				t.Parallel()

				escape := `\u` + strings.TrimPrefix(sep.codePoint, "U+")
				path := writeConfigFile(t, "admin:\n  token: \"a"+escape+"b\"\n")
				cfg, err := config.Load([]string{"--config", path}, noEnv, io.Discard)
				if err != nil {
					t.Fatalf("Load() = %v, want nil — an escape is six ASCII characters, not a raw %s",
						err, sep.codePoint)
				}
				if got, want := cfg.Admin.Token.Reveal(), "a"+sep.raw+"b"; got != want {
					t.Errorf("Admin.Token.Reveal() = %q, want %q", got, want)
				}
			})
		}
	})

	t.Run("other non-ASCII text loads unchanged", func(t *testing.T) {
		// Attributes checked: Libraries[0].Name and Admin.Token.Reveal(), both
		// carrying accented letters and an emoji, from YAML and from JSON.
		t.Parallel()

		const (
			name  = "Filme é ü 🎬"
			token = "tök€n-🎬"
		)
		documents := []struct {
			// name says which syntax the document uses.
			name string
			// body is the whole file.
			body string
		}{
			{
				name: "YAML",
				body: "admin:\n  token: " + token + "\n" +
					"libraries:\n  - name: " + name + "\n    type: movie\n    path: /media/filme\n",
			},
			{
				name: "JSON, as jq writes it",
				body: "{\"admin\":{\"token\":\"" + token + "\"}," +
					"\"libraries\":[{\"name\":\"" + name + "\",\"type\":\"movie\",\"path\":\"/media/filme\"}]}\n",
			},
		}
		for _, doc := range documents {
			t.Run(doc.name, func(t *testing.T) {
				t.Parallel()

				path := writeConfigFile(t, doc.body)
				cfg, err := config.Load([]string{"--config", path}, noEnv, io.Discard)
				if err != nil {
					t.Fatalf("Load() = %v, want nil — only the three line separators are refused", err)
				}
				if len(cfg.Libraries) != 1 {
					t.Fatalf("Libraries = %v, want 1 root", cfg.Libraries)
				}
				if got := cfg.Libraries[0].Name; got != name {
					t.Errorf("Libraries[0].Name = %q, want %q", got, name)
				}
				if got := cfg.Admin.Token.Reveal(); got != token {
					t.Errorf("Admin.Token.Reveal() = %q, want %q", got, token)
				}
			})
		}
	})
}
