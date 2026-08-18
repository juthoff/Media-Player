package config

import (
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// maxLibraries is the largest number of library roots that may be configured.
//
// The bound comes from the API contract rather than from anything here: a scan
// request may name up to 64 library identifiers, so a household with more roots
// than that could not ask for all of them at once. Refusing the configuration
// is better than accepting one the API cannot express.
const maxLibraries = 64

// indexFileName is the SQLite database inside the data directory. The two
// sidecar files SQLite writes beside it in WAL mode, index.db-wal and
// index.db-shm, are named after it and so need no constant of their own.
const indexFileName = "index.db"

// Format is how log records are rendered.
type Format string

const (
	// FormatText is one line per record, aligned key=value pairs. It is the
	// default because the usual reader is a human looking at the Home Assistant
	// add-on log pane, where JSON is unreadable.
	FormatText Format = "text"
	// FormatJSON is one JSON object per record, for anyone piping the log
	// somewhere that parses it.
	FormatJSON Format = "json"
)

// Valid reports whether f is one of the two supported formats.
func (f Format) Valid() bool { return f == FormatText || f == FormatJSON }

// Config is the whole of the server's configuration, resolved.
//
// It is grouped by concern rather than flat, so that a package receiving one
// group is not handed the rest — internal/storage has no business knowing the
// listen address.
type Config struct {
	// HTTP is how the server listens.
	HTTP HTTP
	// Data is where the server writes what it derives.
	Data Data
	// Log is how the server reports what it is doing.
	Log Log
	// Scan is how the scanner decides what to index.
	Scan Scan
	// Streaming is how media URLs are secured.
	Streaming Streaming
	// Admin is the credential the administration routes take.
	Admin Admin
	// Libraries are the configured roots of the collection, in the order they
	// were declared. This is the only setting that cannot come from the
	// environment or a flag.
	Libraries []Library
}

// HTTP is the server's listening configuration.
type HTTP struct {
	// Addr is the host:port to listen on, in the form net.Listen accepts. An
	// empty host means every interface, which is what the add-on needs: the
	// container's address is not knowable from inside it.
	Addr string
}

// Data is where derived state is written.
//
// It is never the media mount. The NAS is mounted read-only on purpose, so
// everything the server derives — the index, and later the thumbnail cache —
// lives on the machine's own disk instead.
type Data struct {
	// Dir is the directory holding the SQLite index. It is created at startup
	// if it does not exist.
	Dir string
}

// Log is how the server reports what it is doing.
type Log struct {
	// Level is the minimum severity that is emitted.
	Level slog.Level
	// Format is how each record is rendered.
	Format Format
}

// Scan is how the scanner decides what to index.
type Scan struct {
	// Extensions are the file extensions that are indexed, lowercase and
	// leading-dot. This server plays files directly and never transcodes, so
	// the list is short by design rather than by omission.
	Extensions []string
}

// Streaming is how media URLs are secured.
type Streaming struct {
	// SigningKey is the HMAC key that signs expiring stream URLs. It has no
	// default: a signing key with a known value is not a signing key.
	//
	// An empty value is permitted and warned about rather than refused, and so
	// is one shorter than streaming.MinSigningKeyBytes, which that package
	// refuses to sign with. The add-on supervisor restarts a container that
	// exits, so a missing or short variable would become a restart loop and take
	// browsing away from a household that could still browse; playback alone
	// fails, and internal/streaming fails it closed at both ends. Validate
	// deliberately checks neither: the refusal belongs at the point of signing,
	// not at boot.
	SigningKey Secret
}

// Admin is the credential the administration routes take.
type Admin struct {
	// Token is the bootstrap credential for everything under /api/v1/admin. It
	// has no default, and no endpoint returns it: unlike a device token it is not
	// issued by this API at all, because the first device to pair has to be
	// approved by someone the server already trusts.
	//
	// An empty value is permitted and warned about rather than refused, for the
	// reason Streaming.SigningKey is: the add-on supervisor restarts a container
	// that exits, so a missing variable must not become a restart loop. It fails
	// closed — every administration route answers 401, so nothing can be approved
	// and therefore nothing can pair, while a household that has already paired
	// keeps browsing and playing.
	Token Secret
}

// Library is one configured root of the collection.
//
// The root declares what it holds, which is the whole point of the shape: the
// scanner never has to infer movie-versus-series from the shape of a path, and
// adding a location is a line of configuration rather than a code change.
type Library struct {
	// Name is the display name, surfaced in scan reports.
	Name string
	// Type is what this root holds: movie or series.
	Type library.Type
	// Path is the absolute mount point of the root.
	Path string
}

// Defaults returns the configuration the server runs with when nothing else is
// specified. Every value here has to be one a fresh checkout can start on,
// because `make run` passes no arguments at all.
func Defaults() Config {
	return Config{
		HTTP: HTTP{Addr: ":8080"},
		Data: Data{Dir: "data"},
		Log: Log{
			Level:  slog.LevelInfo,
			Format: FormatText,
		},
		Scan: Scan{
			// The two containers this server plays directly. Anything else
			// would need transcoding, which it does not do.
			Extensions: []string{".mp4", ".m4v"},
		},
	}
}

// IndexPath returns the path of the SQLite index file.
func (c Config) IndexPath() string {
	return filepath.Join(c.Data.Dir, indexFileName)
}

// Validate reports every problem with the configuration at once, joined into a
// single error.
//
// Reporting them all matters more than it looks: this configuration is edited
// through a Home Assistant add-on form and read back on a machine somebody has
// to SSH into. A loader that surfaces one problem per restart turns three typos
// into three round trips.
func (c Config) Validate() error {
	var problems []error

	if c.HTTP.Addr == "" {
		problems = append(problems, errors.New("http.addr: must not be empty"))
	}
	if c.Data.Dir == "" {
		problems = append(problems, errors.New("data.dir: must not be empty"))
	}
	if !c.Log.Format.Valid() {
		problems = append(problems, fmt.Errorf("log.format: %q is not one of text, json", c.Log.Format))
	}
	if len(c.Scan.Extensions) == 0 {
		problems = append(problems, errors.New("scan.extensions: must list at least one extension"))
	}
	for i, ext := range c.Scan.Extensions {
		if !strings.HasPrefix(ext, ".") || ext != strings.ToLower(ext) {
			problems = append(problems, fmt.Errorf(
				"scan.extensions[%d]: %q must be lowercase and start with a dot", i, ext))
		}
	}

	problems = append(problems, c.validateLibraries()...)

	return errors.Join(problems...)
}

// validateLibraries checks the library roots, which carry most of what a human
// can get wrong here. It is split out of Validate only because that function
// would otherwise be two screens long.
func (c Config) validateLibraries() []error {
	var problems []error

	if len(c.Libraries) > maxLibraries {
		problems = append(problems, fmt.Errorf(
			"libraries: %d roots configured, at most %d are supported", len(c.Libraries), maxLibraries))
	}

	// Duplicate detection is by value rather than by sorting, so that the
	// reported index is the one the human sees in their file.
	seenNames := make(map[string]int, len(c.Libraries))
	seenPaths := make(map[string]int, len(c.Libraries))

	for i, lib := range c.Libraries {
		switch {
		case lib.Name == "":
			problems = append(problems, fmt.Errorf("libraries[%d].name: must not be empty", i))
		default:
			if first, dup := seenNames[lib.Name]; dup {
				problems = append(problems, fmt.Errorf(
					"libraries[%d].name: %q is already used by libraries[%d]", i, lib.Name, first))
			} else {
				seenNames[lib.Name] = i
			}
		}

		if !lib.Type.Valid() {
			problems = append(problems, fmt.Errorf(
				"libraries[%d].type: %q is not one of movie, series", i, lib.Type))
		}

		switch {
		case lib.Path == "":
			problems = append(problems, fmt.Errorf("libraries[%d].path: must not be empty", i))
		case !filepath.IsAbs(lib.Path):
			// A relative root would resolve against whatever directory the
			// process happened to start in, which on the add-on is not a thing
			// anyone configuring it can see.
			problems = append(problems, fmt.Errorf(
				"libraries[%d].path: %q must be absolute", i, lib.Path))
		default:
			if first, dup := seenPaths[lib.Path]; dup {
				problems = append(problems, fmt.Errorf(
					"libraries[%d].path: %q is already used by libraries[%d]", i, lib.Path, first))
			} else {
				seenPaths[lib.Path] = i
			}
		}
	}

	return problems
}

// normalize cleans the values that later code would otherwise have to keep
// re-cleaning: library paths are the ones that matter, because they are joined
// against filenames from the mount and compared against each other to detect
// duplicates. Cleaning before that comparison is what makes /media/movies and
// /media/movies/ the same root rather than two.
func (c *Config) normalize() {
	// An empty path is left empty rather than cleaned. filepath.Clean("")
	// returns ".", so cleaning first would turn "not set" into "the working
	// directory" — silently putting the index wherever the process happened to
	// start, and reporting a blank library root as `"." must be absolute`
	// instead of as the omission it is. Validate needs to see the empty string.
	c.Data.Dir = cleanPath(c.Data.Dir)
	for i := range c.Libraries {
		c.Libraries[i].Path = cleanPath(c.Libraries[i].Path)
	}
	// Cloned before lowercasing: this slice can alias the one the YAML decoder
	// produced, and normalizing must not reach back into the caller's document.
	c.Scan.Extensions = slices.Clone(c.Scan.Extensions)
	for i, ext := range c.Scan.Extensions {
		c.Scan.Extensions[i] = strings.ToLower(strings.TrimSpace(ext))
	}
}

// cleanPath is filepath.Clean, except that it leaves an empty path empty.
//
// filepath.Clean("") is ".", which is a real path and a valid one, so cleaning
// an unset value produces a plausible-looking result that no validation can
// distinguish from a deliberate ".". Preserving the empty string keeps "not
// configured" reportable as itself.
func cleanPath(p string) string {
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
}
