package config

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// Environment variable names. Each mirrors the YAML path it overrides, so the
// add-on's run.sh can translate one into the other without a lookup table.
const (
	// EnvConfig names the configuration file to read.
	EnvConfig = "MEDIAPLAYER_CONFIG"
	// EnvHTTPAddr overrides http.addr.
	EnvHTTPAddr = "MEDIAPLAYER_HTTP_ADDR"
	// EnvHTTPMaxConnections overrides http.maxConnections. No flag
	// counterpart, for Runtime.MemoryLimitMiB's reason: this is a deployment
	// tuning value rather than something worth passing per invocation. Parsed
	// and blank-tolerant the same way — see EnvRuntimeMemoryLimitMiB's doc.
	EnvHTTPMaxConnections = "MEDIAPLAYER_HTTP_MAX_CONNECTIONS"
	// EnvHTTPMaxConnectionsPerAddress overrides http.maxConnectionsPerAddress,
	// on EnvHTTPMaxConnections' own terms.
	EnvHTTPMaxConnectionsPerAddress = "MEDIAPLAYER_HTTP_MAX_CONNECTIONS_PER_ADDRESS"
	// EnvHTTPMaxConnectionsPerAddressGroup overrides
	// http.maxConnectionsPerAddressGroup, on EnvHTTPMaxConnections' own terms.
	EnvHTTPMaxConnectionsPerAddressGroup = "MEDIAPLAYER_HTTP_MAX_CONNECTIONS_PER_ADDRESS_GROUP"
	// EnvHTTPAllowedHosts overrides http.allowedHosts with a comma-separated
	// list, replacing the file's list rather than adding to it. The one list a
	// variable can set: unlike scan.extensions, which names the containers this
	// server can play and is the same everywhere, this names whatever the
	// household's own router hands out, so it belongs on the add-on's options
	// form. A host name cannot contain a comma, so the split is unambiguous.
	// Entries are trimmed and empty ones dropped; a value that leaves nothing
	// falls through to the file, on EnvRuntimeMemoryLimitMiB's terms. No flag.
	EnvHTTPAllowedHosts = "MEDIAPLAYER_HTTP_ALLOWED_HOSTS"
	// EnvHTTPTrustedProxies overrides http.trustedProxies with a
	// comma-separated list, on EnvHTTPAllowedHosts' exact terms: it replaces
	// the file's list, entries are trimmed and empty ones dropped, a value
	// that leaves nothing falls through to the file, and there is no flag. It
	// is a variable for the same reason that one is: the proxy in front of
	// the server is a fact about the deployment, so it belongs on the add-on's
	// options form. Neither an address nor a CIDR prefix can contain a comma.
	EnvHTTPTrustedProxies = "MEDIAPLAYER_HTTP_TRUSTED_PROXIES"
	// EnvHTTPTrustedHops overrides http.trustedHops with a comma-separated
	// list, on EnvHTTPTrustedProxies' exact terms and for the same reason.
	EnvHTTPTrustedHops = "MEDIAPLAYER_HTTP_TRUSTED_HOPS"
	// EnvHTTPIdentityProxies overrides http.identityProxies with a
	// comma-separated list, on EnvHTTPTrustedProxies' exact terms and for the
	// same reason: which proxy authenticates the user is a fact about the
	// deployment.
	EnvHTTPIdentityProxies = "MEDIAPLAYER_HTTP_IDENTITY_PROXIES"
	// EnvDataDir overrides data.dir.
	EnvDataDir = "MEDIAPLAYER_DATA_DIR"
	// EnvLogLevel overrides log.level.
	EnvLogLevel = "MEDIAPLAYER_LOG_LEVEL"
	// EnvLogFormat overrides log.format.
	EnvLogFormat = "MEDIAPLAYER_LOG_FORMAT"
	// EnvSigningKey overrides streaming.signingKey. It has no flag counterpart:
	// a command line is readable by every user on the machine.
	EnvSigningKey = "MEDIAPLAYER_STREAMING_SIGNING_KEY"
	// EnvStreamingLifetime overrides streaming.lifetime. No flag counterpart,
	// for Runtime.MemoryLimitMiB's reason: a deployment tuning value, not a
	// per-invocation override. Parsed with time.ParseDuration rather than
	// passed through, and blank-tolerant the same way — see
	// EnvRuntimeMemoryLimitMiB's doc.
	//
	// Blank-tolerant is as far as that goes. A value that parses but exceeds
	// maxStreamLifetime is refused rather than clamped, and so fails the boot
	// the blank case exists to protect — the same treatment
	// runtime.memoryLimitMiB's own upper bound gets, and the reason
	// Streaming.Lifetime states the cap where an operator will read it.
	EnvStreamingLifetime = "MEDIAPLAYER_STREAMING_LIFETIME"
	// EnvStreamingIdleTimeout overrides streaming.idleTimeout, on
	// EnvStreamingLifetime's own terms, cap included: a value past
	// maxStreamIdleTimeout is refused rather than clamped, because a stalled
	// stream holds a connection-cap slot for the whole idle window. What
	// also fails the boot is text time.ParseDuration cannot read, and a
	// negative duration, which Validate refuses for the reason
	// Streaming.IdleTimeout gives.
	EnvStreamingIdleTimeout = "MEDIAPLAYER_STREAMING_IDLE_TIMEOUT"
	// EnvAdminToken overrides admin.token. It has no flag counterpart either,
	// and for the same reason.
	EnvAdminToken = "MEDIAPLAYER_ADMIN_TOKEN"
	// EnvRuntimeMemoryLimitMiB overrides runtime.memoryLimitMiB. It has no flag
	// counterpart: it is a once-per-deployment hardware tuning value, not a
	// per-invocation override. Its value is parsed rather than passed through —
	// it has to be a whole number of MiB — and Load fails rather than ignoring a
	// value that is not, once whitespace is trimmed off. The three connection caps
	// and the two streaming durations are the only others parsed this way. Of
	// what is left, only MEDIAPLAYER_LOG_LEVEL is converted at all, and not on
	// these terms — see the end of this comment; every other variable here
	// reaches Config as the string it arrived as.
	//
	// A value that is blank, or blank once trimmed, is treated as though the
	// variable were unset rather than as a parse failure: it falls through to
	// whatever the file or the default already set, the same "legal, not
	// refused" treatment this package gives an empty admin token or signing
	// key (see the package doc's "What is deliberately permissive" section).
	// The add-on supervisor restarts a container that exits, so an operator
	// leaving this field blank on the options form must not boot-loop the
	// server; unset is also already this field's own zero-value default, so
	// falling through to it costs nothing. This is why parseLevel trims
	// MEDIAPLAYER_LOG_LEVEL rather than blanket-permitting it blank: a blank
	// log level has no such natural fallback to be equivalent to, since "" is
	// not a valid slog.Level name the way 0 is a valid, meaningful memory
	// limit.
	EnvRuntimeMemoryLimitMiB = "MEDIAPLAYER_RUNTIME_MEMORY_LIMIT_MIB"
	// EnvRuntimeChildUID overrides runtime.childUid. No flag counterpart, for
	// EnvRuntimeMemoryLimitMiB's reason, and parsed on the same terms: a whole
	// number, trimmed, with a blank value falling through to the file. A value
	// that is not a number fails the boot. Whether the number is a usable uid is
	// Config.Validate's decision, so the error is the same whichever source set it.
	EnvRuntimeChildUID = "MEDIAPLAYER_RUNTIME_CHILD_UID"
	// EnvRuntimeChildGID overrides runtime.childGid, on EnvRuntimeChildUID's
	// terms.
	EnvRuntimeChildGID = "MEDIAPLAYER_RUNTIME_CHILD_GID"
	// EnvRuntimeChildUIDCount overrides runtime.childUidCount, on
	// EnvRuntimeChildUID's terms.
	EnvRuntimeChildUIDCount = "MEDIAPLAYER_RUNTIME_CHILD_UID_COUNT"
	// EnvScanOnStartup overrides scan.onStartup. No flag counterpart, for
	// EnvRuntimeMemoryLimitMiB's reason. Its value is trimmed and parsed with
	// strconv.ParseBool, so true, false, 1 and 0 work; a value that is blank
	// once trimmed falls through to the file, and anything else fails the boot.
	EnvScanOnStartup = "MEDIAPLAYER_SCAN_ON_STARTUP"
	// EnvScanSchedule overrides scan.schedule. No flag counterpart, for
	// EnvRuntimeMemoryLimitMiB's reason. A value that is blank once trimmed
	// falls through to the file or the nightly default, like every parsed
	// variable here, so turning the schedule off from the environment takes
	// the word "off". Anything else is Config.Validate's to accept or refuse,
	// so the error names scan.schedule whichever source set it.
	EnvScanSchedule = "MEDIAPLAYER_SCAN_SCHEDULE"
)

// ErrVersionRequested is returned by Load when --version was passed. It is a
// sentinel rather than a flag on Config because it is not configuration: the
// caller prints a version and exits successfully, and there is nothing to
// validate.
var ErrVersionRequested = errors.New("config: version requested")

// file is the YAML document's shape.
//
// It is separate from Config, and every field is a pointer, for two reasons.
// A pointer distinguishes "the file set this to the zero value" from "the file
// did not mention it", which is what lets the file override defaults without
// erasing settings it says nothing about. And the fields that are enums in
// Config are plain strings here, because yaml/v3 does not consult
// encoding.TextUnmarshaler — decoding straight into a slog.Level would fail,
// and decoding into library.Type would accept any string at all. Converting
// them here is also where a bad value gets an error naming the YAML path the
// human actually typed.
type file struct {
	// HTTP is the http: block, nil when the document has none.
	HTTP *struct {
		// Addr overrides HTTP.Addr.
		Addr *string `yaml:"addr"`
		// MaxConnections overrides HTTP.MaxConnections.
		MaxConnections *int `yaml:"maxConnections"`
		// MaxConnectionsPerAddress overrides HTTP.MaxConnectionsPerAddress.
		MaxConnectionsPerAddress *int `yaml:"maxConnectionsPerAddress"`
		// MaxConnectionsPerAddressGroup overrides
		// HTTP.MaxConnectionsPerAddressGroup.
		MaxConnectionsPerAddressGroup *int `yaml:"maxConnectionsPerAddressGroup"`
		// AllowedHosts replaces HTTP.AllowedHosts.
		AllowedHosts *[]string `yaml:"allowedHosts"`
		// TrustedProxies replaces HTTP.TrustedProxies.
		TrustedProxies *[]string `yaml:"trustedProxies"`
		// TrustedHops replaces HTTP.TrustedHops.
		TrustedHops *[]string `yaml:"trustedHops"`
		// IdentityProxies replaces HTTP.IdentityProxies.
		IdentityProxies *[]string `yaml:"identityProxies"`
	} `yaml:"http"`
	// Data is the data: block, nil when the document has none.
	Data *struct {
		// Dir overrides Data.Dir.
		Dir *string `yaml:"dir"`
	} `yaml:"data"`
	// Log is the log: block, nil when the document has none.
	Log *struct {
		// Level overrides Log.Level. It is a string rather than a slog.Level
		// because yaml/v3 does not consult encoding.TextUnmarshaler, so the
		// name is parsed by applyFile, where a bad value can be reported
		// against the YAML path the human typed.
		Level *string `yaml:"level"`
		// Format overrides Log.Format. A string for the same reason as Level;
		// its validity is decided by Config.Validate rather than here, so the
		// error is the same whichever source supplied it.
		Format *string `yaml:"format"`
	} `yaml:"log"`
	// Scan is the scan: block, nil when the document has none.
	Scan *struct {
		// Extensions replaces Scan.Extensions outright rather than adding to
		// the default set, so a document that lists one extension gets one.
		Extensions *[]string `yaml:"extensions"`
		// OnStartup overrides Scan.OnStartup.
		OnStartup *bool `yaml:"onStartup"`
		// Schedule overrides Scan.Schedule. Unlike a blank variable, an empty
		// string here is a value: it turns the scheduled scan off, as "off" does.
		Schedule *string `yaml:"schedule"`
	} `yaml:"scan"`
	// Streaming is the streaming: block, nil when the document has none.
	Streaming *struct {
		// SigningKey overrides Streaming.SigningKey. It is the one setting a
		// file should not normally carry: the environment is where a
		// credential belongs.
		SigningKey *string `yaml:"signingKey"`
		// Lifetime overrides Streaming.Lifetime. A Go duration string
		// ("30s", "5m", "1h") rather than a bare number, so a value written
		// into a form or a file states its own unit. Whether the duration is
		// one this server will accept is decided by Config.Validate, which
		// holds it to the contract's cap; applyFile only refuses text
		// time.ParseDuration cannot read.
		Lifetime *string `yaml:"lifetime"`
		// IdleTimeout overrides Streaming.IdleTimeout, on Lifetime's own
		// terms: Config.Validate holds it to its own hour cap, and applyFile
		// only refuses text time.ParseDuration cannot read.
		IdleTimeout *string `yaml:"idleTimeout"`
	} `yaml:"streaming"`
	// Admin is the admin: block, nil when the document has none.
	Admin *struct {
		// Token overrides Admin.Token. Like the signing key, this is a setting a
		// file should not normally carry: the environment is where a credential
		// belongs.
		Token *string `yaml:"token"`
	} `yaml:"admin"`
	// Runtime is the runtime: block, nil when the document has none.
	Runtime *struct {
		// MemoryLimitMiB overrides Runtime.MemoryLimitMiB.
		MemoryLimitMiB *int `yaml:"memoryLimitMiB"`
		// ChildUID overrides Runtime.ChildUID.
		ChildUID *int `yaml:"childUid"`
		// ChildGID overrides Runtime.ChildGID.
		ChildGID *int `yaml:"childGid"`
		// ChildUIDCount overrides Runtime.ChildUIDCount.
		ChildUIDCount *int `yaml:"childUidCount"`
	} `yaml:"runtime"`
	// Libraries is the libraries: block. Nil means the document said nothing
	// and the roots are left alone; an empty list means it said "none", which
	// is a legal configuration with nothing to index.
	Libraries *[]struct {
		// Name is the root's display name. Not a pointer: a list entry is
		// present or absent as a whole, so there is no "unset" to distinguish.
		Name string `yaml:"name"`
		// Type is the root's declared kind, converted to library.Type by
		// applyFile and rejected by Config.Validate if it is neither movie nor
		// series. Decoding straight into library.Type would accept any string.
		Type string `yaml:"type"`
		// Path is the root's mount point, required to be absolute by
		// Config.Validate.
		Path string `yaml:"path"`
		// NumberingOverrides forces the numbering mode for named series and
		// seasons, converted to config.SeriesNumberingOverride by applyFile
		// and validated by Config.Validate the same way Type is.
		NumberingOverrides []struct {
			// Series is the series' folder name.
			Series string `yaml:"series"`
			// Mode overrides every season the entry's Seasons does not name.
			Mode string `yaml:"mode"`
			// Seasons overrides one season specifically, by number.
			Seasons []struct {
				// Number is the season number.
				Number int `yaml:"number"`
				// Mode is the forced mode.
				Mode string `yaml:"mode"`
			} `yaml:"seasons"`
		} `yaml:"numberingOverrides"`
		// BareSeasonFolders opts the root into bare-number season folders,
		// copied to Library.BareSeasonFolders by applyFile and refused on a
		// movie root by Config.Validate. Not a pointer, as Name is not: an
		// absent key and false both mean the default, off, so there is no
		// "unset" to tell apart from it.
		BareSeasonFolders bool `yaml:"bareSeasonFolders"`
	} `yaml:"libraries"`
}

// flags holds the values the command line parsed, alongside the flag set that
// records which of them were actually present.
//
// Every value field below holds its zero value unless the corresponding flag
// was passed: parseFlags declares them with zero defaults rather than the real
// ones, so reading a field without first checking set.Visit says nothing about
// what the user asked for. The real defaults come from Defaults.
type flags struct {
	// set is the parsed flag set. Its Visit method is what distinguishes a flag
	// that was passed from one that merely has a default.
	set *flag.FlagSet
	// configPath is --config: the YAML file to read.
	configPath string
	// httpAddr is --http-addr.
	httpAddr string
	// dataDir is --data-dir.
	dataDir string
	// logLevel is --log-level.
	logLevel string
	// logFormat is --log-format.
	logFormat string
	// version is --version.
	version bool
}

// Load resolves the configuration from defaults, an optional YAML file, the
// environment and the command line, in that order of increasing precedence.
//
// args is the argument list without the program name, and lookupEnv reads the
// environment; both are parameters rather than reads of os.Args and os.Getenv
// so that the whole precedence chain can be exercised without a test having to
// mutate process-wide state. usage receives the flag package's help output.
//
// It returns ErrVersionRequested, and nothing else, when --version was passed.
func Load(args []string, lookupEnv func(string) (string, bool), usage io.Writer) (Config, error) {
	f, err := parseFlags(args, usage)
	if err != nil {
		return Config{}, err
	}
	if f.version {
		return Config{}, ErrVersionRequested
	}

	cfg := Defaults()

	// The file has to be located before it can be read, and locating it obeys
	// the same precedence as everything else: a flag beats the environment.
	// Nothing at all means no file, which is what keeps a bare `make run`
	// working; a path that was given and is missing is an error, because
	// starting on defaults after a typo produces a server that looks healthy
	// while serving nothing.
	path, source := "", ""
	if v, ok := lookupEnv(EnvConfig); ok {
		path, source = v, EnvConfig
	}
	if visited(f.set, "config") {
		path, source = f.configPath, "--config"
	}
	switch {
	case path != "":
		if err := applyFile(&cfg, path); err != nil {
			return Config{}, err
		}
	case source != "":
		// Asked for a file and named none. Treated the same whichever source
		// said it: an empty MEDIAPLAYER_CONFIG used to mean "no file" while an
		// empty --config was an error, and one of those had to be wrong.
		return Config{}, fmt.Errorf("%s: must name a file", source)
	}

	if err := applyEnv(&cfg, lookupEnv); err != nil {
		return Config{}, err
	}
	if err := applyFlags(&cfg, f); err != nil {
		return Config{}, err
	}

	cfg.normalize()
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// parseFlags declares the command line and parses args.
//
// Every flag is declared with its zero value rather than its real default. The
// flag package cannot distinguish "not passed" from "passed a value equal to
// the default", so a flag declared with the real default would override the
// configuration file on every run, whether or not anyone passed it. The real
// defaults come from Defaults, and applyFlags consults Visit to apply only what
// was actually on the command line.
func parseFlags(args []string, usage io.Writer) (flags, error) {
	var f flags
	f.set = flag.NewFlagSet("mediaserver", flag.ContinueOnError)
	f.set.SetOutput(usage)

	f.set.StringVar(&f.configPath, "config", "", "path to the YAML configuration file")
	f.set.StringVar(&f.httpAddr, "http-addr", "", "address to listen on (default \":8080\")")
	f.set.StringVar(&f.dataDir, "data-dir", "", "directory for the index (default \"data\")")
	f.set.StringVar(&f.logLevel, "log-level", "", "debug, info, warn or error (default \"info\")")
	f.set.StringVar(&f.logFormat, "log-format", "", "text or json (default \"text\")")
	f.set.BoolVar(&f.version, "version", false, "print the version and exit")

	if err := f.set.Parse(args); err != nil {
		// flag has already written the problem and the usage text to usage;
		// wrapping it again would print it twice.
		return flags{}, fmt.Errorf("parsing flags: %w", err)
	}
	if f.set.NArg() > 0 {
		return flags{}, fmt.Errorf("unexpected argument %q: this server takes flags only", f.set.Arg(0))
	}
	return f, nil
}

// visited reports whether name was present on the command line, as opposed to
// merely declared. flag.FlagSet offers no direct lookup for this, only Visit
// over everything that was set.
func visited(set *flag.FlagSet, name string) bool {
	found := false
	set.Visit(func(fl *flag.Flag) {
		if fl.Name == name {
			found = true
		}
	})
	return found
}

// applyFile reads the YAML document at path and applies whatever it specifies.
func applyFile(cfg *Config, path string) error {
	data, err := os.ReadFile(path) //nolint:gosec // the operator names this file on the command line or in the environment; reading it is the point
	if err != nil {
		return fmt.Errorf("reading configuration file: %w", err)
	}
	if err := checkLineBreaks(data); err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}

	var doc file
	dec := yaml.NewDecoder(bytes.NewReader(data))
	// An unknown key is an error rather than something to ignore. A typo in a
	// setting that is silently dropped leaves a server running with a value the
	// person who configured it believes they changed.
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("reading %s: %w", path, err)
	}

	// Each section is guarded once; within it, a key the document left out
	// leaves its field alone. The lists are taken as decoded, not copied, and a
	// key that converts, parses or wraps its value keeps its own guard.
	if doc.HTTP != nil {
		copyIfSet(&cfg.HTTP.Addr, doc.HTTP.Addr)
		copyIfSet(&cfg.HTTP.MaxConnections, doc.HTTP.MaxConnections)
		copyIfSet(&cfg.HTTP.MaxConnectionsPerAddress, doc.HTTP.MaxConnectionsPerAddress)
		copyIfSet(&cfg.HTTP.MaxConnectionsPerAddressGroup, doc.HTTP.MaxConnectionsPerAddressGroup)
		copyIfSet(&cfg.HTTP.AllowedHosts, doc.HTTP.AllowedHosts)
		copyIfSet(&cfg.HTTP.TrustedProxies, doc.HTTP.TrustedProxies)
		copyIfSet(&cfg.HTTP.TrustedHops, doc.HTTP.TrustedHops)
		copyIfSet(&cfg.HTTP.IdentityProxies, doc.HTTP.IdentityProxies)
	}
	if doc.Data != nil {
		copyIfSet(&cfg.Data.Dir, doc.Data.Dir)
	}
	if doc.Log != nil {
		if doc.Log.Level != nil {
			level, err := parseLevel(*doc.Log.Level)
			if err != nil {
				return fmt.Errorf("%s: log.level: %w", path, err)
			}
			cfg.Log.Level = level
		}
		if doc.Log.Format != nil {
			cfg.Log.Format = Format(*doc.Log.Format)
		}
	}
	if doc.Scan != nil {
		copyIfSet(&cfg.Scan.Extensions, doc.Scan.Extensions)
		copyIfSet(&cfg.Scan.OnStartup, doc.Scan.OnStartup)
		copyIfSet(&cfg.Scan.Schedule, doc.Scan.Schedule)
	}
	if doc.Streaming != nil {
		if doc.Streaming.SigningKey != nil {
			cfg.Streaming.SigningKey = Secret(*doc.Streaming.SigningKey)
		}
		if err := applyDurationFile(path, "streaming.lifetime",
			doc.Streaming.Lifetime, &cfg.Streaming.Lifetime); err != nil {
			return err
		}
		if err := applyDurationFile(path, "streaming.idleTimeout",
			doc.Streaming.IdleTimeout, &cfg.Streaming.IdleTimeout); err != nil {
			return err
		}
	}
	if doc.Admin != nil {
		if doc.Admin.Token != nil {
			cfg.Admin.Token = Secret(*doc.Admin.Token)
		}
	}
	if doc.Runtime != nil {
		copyIfSet(&cfg.Runtime.MemoryLimitMiB, doc.Runtime.MemoryLimitMiB)
		copyIfSet(&cfg.Runtime.ChildUID, doc.Runtime.ChildUID)
		copyIfSet(&cfg.Runtime.ChildGID, doc.Runtime.ChildGID)
		copyIfSet(&cfg.Runtime.ChildUIDCount, doc.Runtime.ChildUIDCount)
	}
	if doc.Libraries != nil {
		cfg.Libraries = make([]Library, 0, len(*doc.Libraries))
		for _, entry := range *doc.Libraries {
			lib := Library{
				Name:              entry.Name,
				Type:              library.Type(entry.Type),
				Path:              entry.Path,
				BareSeasonFolders: entry.BareSeasonFolders,
			}
			for _, series := range entry.NumberingOverrides {
				override := SeriesNumberingOverride{
					Series: series.Series,
					Mode:   library.NumberingMode(series.Mode),
				}
				for _, season := range series.Seasons {
					override.Seasons = append(override.Seasons, SeasonNumberingOverride{
						Number: season.Number,
						Mode:   library.NumberingMode(season.Mode),
					})
				}
				lib.NumberingOverrides = append(lib.NumberingOverrides, override)
			}
			cfg.Libraries = append(cfg.Libraries, lib)
		}
	}
	return nil
}

// copyIfSet copies the file's value src into dst when the document set it, and
// leaves dst alone when src is nil, which is how file says a key was absent.
// It is a plain assignment, so a slice is taken as decoded rather than copied:
// an empty list stays empty, and dst shares src's backing array.
func copyIfSet[T any](dst, src *T) {
	if src != nil {
		*dst = *src
	}
}

// yamlOnlyLineBreaks names the three characters YAML 1.1, and so yaml/v3,
// reads as line breaks although JSON treats them as ordinary text, keyed by
// the rune with the name an error message gives it.
var yamlOnlyLineBreaks = map[rune]string{
	// Written as numbers, not '\u' escapes or the characters themselves: a raw
	// U+2028 or U+2029 in source is invisible in review and in a diff.
	0x0085: "next line",
	0x2028: "line separator",
	0x2029: "paragraph separator",
}

// checkLineBreaks refuses a document that holds any character of
// yamlOnlyLineBreaks as a raw character, anywhere in it, comments included.
//
// The add-on's jq filter writes JSON, and jq leaves these three unescaped.
// yaml/v3 then folds them inside a quoted scalar, so an option value would
// load different from what was typed, with no error. `jq -a` is no way out:
// it escapes astral characters as surrogate pairs, which yaml/v3 refuses.
// Refusing is safer than loading a changed admin token or library path. A
// person who really means one of these characters can write it as a YAML
// escape in a double-quoted scalar: a backslash, a u, and the four hex digits.
// The scan reads raw bytes only, so the escape is never refused.
//
// The line it reports is 1-based and counts only '\n', the way an editor
// does. yaml/v3's own line numbers count these characters as breaks too.
func checkLineBreaks(data []byte) error {
	line := 1
	for _, r := range string(data) {
		if r == '\n' {
			line++
			continue
		}
		if name, ok := yamlOnlyLineBreaks[r]; ok {
			return fmt.Errorf("line %d: U+%04X (%s) is not allowed: YAML reads it as a line break, "+
				"which would change the value it sits in", line, r, name)
		}
	}
	return nil
}

// parseIntEnv parses v, the value of the whole-number variable name, as a
// whole number: one of the three connection caps, EnvRuntimeChildUID,
// EnvRuntimeChildGID, EnvRuntimeChildUIDCount or EnvRuntimeMemoryLimitMiB. set
// is false when v is blank once trimmed: that falls through to the file or the
// default, on EnvRuntimeMemoryLimitMiB's own reasoning — an operator leaving
// the field blank on the add-on's options form must not boot-loop the server.
// Unlike the memory limit, a cap's default is not its zero value, so falling
// through keeps the shipped cap rather than lifting it. The returned error
// names the variable and quotes v as given; unit, empty or " of MiB", follows
// "number" in it, so each variable's message reads as it did before they
// shared this.
//
// One function for all seven so their parsing cannot drift apart; for the caps
// that is what load_test.go's connectionCaps table would otherwise have to
// catch, and for the memory limit its own rows there pin the wording (#803).
func parseIntEnv(name, v, unit string) (n int, set bool, err error) {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" {
		return 0, false, nil
	}
	n, err = strconv.Atoi(trimmed)
	if errors.Is(err, strconv.ErrRange) {
		return 0, false, fmt.Errorf("%s: %q is too large a number%s", name, v, unit)
	}
	if err != nil {
		return 0, false, fmt.Errorf("%s: %q is not a whole number%s", name, v, unit)
	}
	return n, true, nil
}

// durationExample is the hint every streaming-duration parse error offers, so
// an operator who typed "300" or "5 minutes" is shown the form
// time.ParseDuration wants. One constant, so the environment's and the file's
// errors cannot drift apart.
//
// INVARIANT: every example must be within maxStreamLifetime and
// maxStreamIdleTimeout, or the hint names a value Validate refuses — #368 had
// to fix "1h30m" by hand in two copies of this text when the idle cap arrived.
const durationExample = `such as "5m" or "1h"`

// parseDurationEnv parses v, the value of the streaming-duration variable
// name, with time.ParseDuration. set is false when v is blank once trimmed:
// that falls through to the file or the default, on EnvRuntimeMemoryLimitMiB's
// own reasoning — both durations default to zero, which already means
// "unset", so there is nothing a blank export would usefully change. The value
// is trimmed before parsing, but the error quotes v as given and wraps the
// parse error.
//
// It is parseIntEnv's counterpart: one function for both durations so their
// parsing cannot drift apart, which load_test.go's streamingDurations table
// pins.
func parseDurationEnv(name, v string) (d time.Duration, set bool, err error) {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" {
		return 0, false, nil
	}
	d, err = time.ParseDuration(trimmed)
	if err != nil {
		return 0, false, fmt.Errorf("%s: %q is not a duration "+durationExample+": %w", name, v, err)
	}
	return d, true, nil
}

// applyDurationFile parses v, the file's value at YAML path key, into dst,
// leaving dst alone when v is nil. Unlike parseDurationEnv it is not
// blank-tolerant: the pointer already expresses "absent", and no options form
// can leave a file's key set-but-empty by accident, so "" is refused like any
// other text time.ParseDuration cannot read. The error names the file at path
// and key, and wraps the parse error.
func applyDurationFile(path, key string, v *string, dst *time.Duration) error {
	if v == nil {
		return nil
	}
	d, err := time.ParseDuration(*v)
	if err != nil {
		return fmt.Errorf("%s: %s: not a duration "+durationExample+": %w", path, key, err)
	}
	*dst = d
	return nil
}

// splitListEnv splits a comma-separated variable into its entries, trimming
// each and dropping the empty ones, so "a, b," is two entries. A value that is
// blank, or only commas and spaces, yields none.
func splitListEnv(v string) []string {
	var entries []string
	for entry := range strings.SplitSeq(v, ",") {
		if entry = strings.TrimSpace(entry); entry != "" {
			entries = append(entries, entry)
		}
	}
	return entries
}

// applyEnv applies the environment variables that are present. An unset
// variable is left alone rather than read as an empty string, so exporting
// nothing is the same as saying nothing. The parsed variables —
// EnvRuntimeMemoryLimitMiB, the three connection caps, the child uid, gid and
// uid count, the two streaming durations, EnvScanOnStartup and EnvScanSchedule
// — go further, treating one that is exported but blank the same as one that
// was never exported at all; see EnvRuntimeMemoryLimitMiB's doc comment for
// why, which the others follow. EnvHTTPAllowedHosts, EnvHTTPTrustedProxies,
// EnvHTTPTrustedHops and EnvHTTPIdentityProxies do the same for a list that
// splits into no entries.
func applyEnv(cfg *Config, lookupEnv func(string) (string, bool)) error {
	if v, ok := lookupEnv(EnvHTTPAddr); ok {
		cfg.HTTP.Addr = v
	}
	// The child identity parses on the caps' terms: a whole number, blank falls
	// through. Unlike a cap, its zero is meaningful (no identity): "0" in both
	// variables lifts a pair the file set, as EnvRuntimeMemoryLimitMiB's "0"
	// lifts the file's limit, and "0" in one alone leaves a half-set pair
	// Validate refuses.
	for _, c := range []struct {
		name string
		dst  *int
	}{
		{EnvHTTPMaxConnections, &cfg.HTTP.MaxConnections},
		{EnvHTTPMaxConnectionsPerAddress, &cfg.HTTP.MaxConnectionsPerAddress},
		{EnvHTTPMaxConnectionsPerAddressGroup, &cfg.HTTP.MaxConnectionsPerAddressGroup},
		{EnvRuntimeChildUID, &cfg.Runtime.ChildUID},
		{EnvRuntimeChildGID, &cfg.Runtime.ChildGID},
		{EnvRuntimeChildUIDCount, &cfg.Runtime.ChildUIDCount},
	} {
		v, ok := lookupEnv(c.name)
		if !ok {
			continue
		}
		n, set, err := parseIntEnv(c.name, v, "")
		if err != nil {
			return err
		}
		if set {
			*c.dst = n
		}
	}
	for _, c := range []struct {
		name string
		dst  *[]string
	}{
		{EnvHTTPAllowedHosts, &cfg.HTTP.AllowedHosts},
		{EnvHTTPTrustedProxies, &cfg.HTTP.TrustedProxies},
		{EnvHTTPTrustedHops, &cfg.HTTP.TrustedHops},
		{EnvHTTPIdentityProxies, &cfg.HTTP.IdentityProxies},
	} {
		v, ok := lookupEnv(c.name)
		if !ok {
			continue
		}
		if entries := splitListEnv(v); len(entries) > 0 {
			*c.dst = entries
		}
	}
	if v, ok := lookupEnv(EnvDataDir); ok {
		cfg.Data.Dir = v
	}
	if v, ok := lookupEnv(EnvLogLevel); ok {
		level, err := parseLevel(v)
		if err != nil {
			return fmt.Errorf("%s: %w", EnvLogLevel, err)
		}
		cfg.Log.Level = level
	}
	if v, ok := lookupEnv(EnvLogFormat); ok {
		cfg.Log.Format = Format(v)
	}
	if v, ok := lookupEnv(EnvSigningKey); ok {
		cfg.Streaming.SigningKey = Secret(v)
	}
	for _, d := range []struct {
		name string
		dst  *time.Duration
	}{
		{EnvStreamingLifetime, &cfg.Streaming.Lifetime},
		{EnvStreamingIdleTimeout, &cfg.Streaming.IdleTimeout},
	} {
		v, ok := lookupEnv(d.name)
		if !ok {
			continue
		}
		duration, set, err := parseDurationEnv(d.name, v)
		if err != nil {
			return err
		}
		if set {
			*d.dst = duration
		}
	}
	if v, ok := lookupEnv(EnvAdminToken); ok {
		cfg.Admin.Token = Secret(v)
	}
	if v, ok := lookupEnv(EnvRuntimeMemoryLimitMiB); ok {
		// Blank once trimmed is left alone rather than parsed — see
		// EnvRuntimeMemoryLimitMiB's doc for why this variable falls through
		// to the file or default instead of failing to boot — and surrounding
		// whitespace on an otherwise-numeric value is trimmed, so a value
		// copied with a trailing newline or a leading space still parses.
		limit, set, err := parseIntEnv(EnvRuntimeMemoryLimitMiB, v, " of MiB")
		if err != nil {
			return err
		}
		if set {
			cfg.Runtime.MemoryLimitMiB = limit
		}
	}
	if v, ok := lookupEnv(EnvScanOnStartup); ok {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			onStartup, err := strconv.ParseBool(trimmed)
			if err != nil {
				return fmt.Errorf("%s: %q is not a boolean (true, false, 1 or 0)", EnvScanOnStartup, v)
			}
			cfg.Scan.OnStartup = onStartup
		}
	}
	if v, ok := lookupEnv(EnvScanSchedule); ok {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			cfg.Scan.Schedule = trimmed
		}
	}
	return nil
}

// applyFlags applies the flags that were present on the command line, which is
// the last and highest-precedence source.
func applyFlags(cfg *Config, f flags) error {
	var err error
	f.set.Visit(func(fl *flag.Flag) {
		switch fl.Name {
		case "http-addr":
			cfg.HTTP.Addr = f.httpAddr
		case "data-dir":
			cfg.Data.Dir = f.dataDir
		case "log-level":
			level, parseErr := parseLevel(f.logLevel)
			if parseErr != nil {
				err = errors.Join(err, fmt.Errorf("--log-level: %w", parseErr))
				return
			}
			cfg.Log.Level = level
		case "log-format":
			cfg.Log.Format = Format(f.logFormat)
		}
	})
	return err
}

// parseLevel converts a configured level name into a slog.Level.
//
// slog.Level.UnmarshalText does the work, including the offset forms such as
// "warn+1"; this wrapper exists to accept the lowercase names a configuration
// file would naturally use and to produce an error that lists the valid values
// rather than repeating the input back.
func parseLevel(s string) (slog.Level, error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(strings.ToUpper(strings.TrimSpace(s)))); err != nil {
		return 0, fmt.Errorf("%q is not one of debug, info, warn, error", s)
	}
	return level, nil
}
