// Tests for internal/config's resolved Config value: the defaults a bare
// `make run` starts on, the index path it derives, and the rules Validate
// enforces.
//
// This file is about the rules themselves, exercised by calling Validate
// directly on a hand-built value. load_test.go is about the wiring — that a
// YAML file, an environment variable and a flag each reach the right field and
// that Load refuses to return a configuration Validate rejected. Splitting them
// that way keeps the rule matrix here readable as a table instead of as sixteen
// YAML documents, and keeps load_test.go about precedence.
//
// Package config_test rather than package config: everything under test is
// exported, and asserting from outside proves the package is usable the way
// cmd/mediaserver uses it.
//
// Scenarios:
//  1. the defaults are a configuration the server can start on — checks:
//     HTTP.Addr, HTTP.MaxConnections, HTTP.MaxConnectionsPerAddress,
//     HTTP.MaxConnectionsPerAddressGroup and that per-address < group < total,
//     HTTP.AllowedHosts, Data.Dir, Log.Level, Log.Format,
//     Scan.Extensions, Streaming.SigningKey, Streaming.Lifetime,
//     Streaming.IdleTimeout, Runtime.MemoryLimitMiB, Libraries, and that
//     Validate accepts the result
//  2. IndexPath places the index inside the data directory — checks: the
//     returned path for the default data directory and for a configured one
//  3. SigningKeyPath places the key file inside the data directory — checks:
//     the returned path for the default data directory and for a configured
//     one, and that it is not the index's own path
//  4. ThumbnailDir places the thumbnail cache inside the data directory —
//     checks: the returned path for the default data directory and for a
//     configured one, and that it collides with neither the index nor the key
//  5. Format accepts only the two rendered forms — checks: Format.Valid for
//     text, json, the empty string, an uppercase spelling and an unknown one
//  6. Validate accepts a well-formed configuration with library roots — checks:
//     that Validate returns nil when every rule is satisfied
//  7. Validate names each malformed setting — checks, per case: the number of
//     problems the joined error carries, the substrings identifying the setting
//     and the index of the offending library, and that unrelated settings are
//     not mentioned
//  8. Validate reports every problem at once — checks: the count of joined
//     problems and that all six expected substrings appear in one error
//  9. the contract's cap on a signed URL's life is an hour — checks:
//     streaming.MaxLifetime against the literal duration the contract states,
//     which is the bound scenario 7's lifetime rows are written against
//  10. SubtitleDir places the subtitle cache inside the data directory —
//     checks: the returned path for the default data directory and for a
//     configured one, and that it collides with none of the other three
//     paths, the thumbnail cache above all (#607)
//  11. the defaults trust no proxy (#85) — checks: HTTP.TrustedProxies and
//     HTTP.TrustedProxyPrefixes() on Defaults()
//  12. TrustedProxyPrefixes turns each entry into the prefix it names (#85) —
//     checks, per list: the String() of every returned netip.Prefix, in order,
//     for a bare IPv4 and IPv6 address (a single-address prefix), a network
//     written with host bits set (masked), a canonical network, an IPv4-mapped
//     address and network (unmapped to IPv4, the network 96 bits shorter,
//     from /128 down to /96), nil and an empty list
//  13. the defaults skip no hop (#765) — checks: HTTP.TrustedHops and
//     HTTP.TrustedHopPrefixes() on Defaults()
//  14. TrustedHopPrefixes parses entries as TrustedProxyPrefixes does (#765) —
//     checks, per list: the count and String() of every returned prefix, in
//     order, for a bare address beside a network, a masked network, an
//     IPv4-mapped address and nil, with TrustedProxies set to something else
//  15. PriorStatePaths names the server's own state beside the index (#736) —
//     checks, for the default data directory and for a configured one: that it
//     returns exactly SigningKeyPath, ThumbnailDir and SubtitleDir in that
//     order, and that IndexPath is not among them
//  16. the defaults believe no identity (#1584) — checks: HTTP.IdentityProxies
//     and HTTP.IdentityProxyPrefixes() on Defaults()
//  17. IdentityProxyPrefixes parses entries as TrustedProxyPrefixes does
//     (#1584) — checks, per list: the count and String() of every returned
//     prefix, in order, for a bare IPv4 address beside a network, a bare IPv6
//     address, a masked network, an IPv4-mapped address and network, and nil,
//     with TrustedProxies and TrustedHops set to something else
//  18. Scan.DailyAt reads the scheduled scan's time of day (#44) — checks, per
//     Scan.Schedule: both results of DailyAt, for 03:00, 04:30, 4:30 and
//     00:00 (on, with the Daily) and for off, the empty string and an
//     unparseable 25:00 (off)
//
// Scenario 1 also checks Scan.Schedule defaults to "03:00", nightly (#44).
// Scenario 7 carries the scan-schedule rows (#44): 25:00, 3pm and 03:00:00
// are each one problem naming scan.schedule and quoting the value, and off,
// the empty string, 23:59 and 4:30 are accepted; scenario 8 adds a
// scan.schedule problem to the ones it joins.
//
// Scenario 7 carries the trusted-proxy rows (#85): the four accepted shapes
// and the IPv4-mapped ones down to /96, and per bad entry — not an address, a
// prefix too long for its family, an empty entry, an address with a port, a
// mapped prefix shorter than /96, a zoned address — the problem count and
// "http.trustedProxies[i]: " naming its index, plus several bad entries joined
// with an unrelated problem. It carries the trusted-hop rows too (#765): the
// accepted shapes, and two bad entries counted and named
// "http.trustedHops[i]: " with no http.trustedProxies in the message. It
// carries the identity-proxy rows (#1584): the accepted shapes, an IPv4-mapped
// address among them, and two bad entries counted and named
// "http.identityProxies[i]: " in the other lists' wording, with neither other
// list in the message. And it
// carries the child-identity rows (#717): a uid and gid set together, at 2001
// and at the uint32 maximum, are accepted; one without the other is one
// problem naming both runtime.childUid and runtime.childGid; a negative or
// past-uint32 value on either side is one problem naming that side alone.
// It carries the child-uid-count rows (#1153): a count of 4 or 0 beside a
// configured pair is accepted, and a range ending exactly at 4294967294 is
// accepted; a negative count, a count with no uid or gid, and a range ending
// one past 4294967294 are each one problem naming runtime.childUidCount, and a
// count beside an out-of-range uid adds nothing to that uid's own problem.
// Scenario 1 also checks Runtime.ChildUID, Runtime.ChildGID and
// Runtime.ChildUIDCount default to 0.
//
// Out of scope:
//   - normalize, which is unexported and observable only through Load; its one
//     externally visible consequence — that /media/x and /media/x/ are the same
//     root — is asserted in load_test.go.
//   - What TrustedProxyPrefixes returns for an entry Validate refuses. Load
//     never hands such a configuration back, so no caller can reach it.
//   - Whether a configured library path exists on disk. Validate deliberately
//     does not look: the mount can be down at startup and the server still has
//     to come up. cmd/mediaserver warns about it instead, which main_test.go
//     asserts.
package config_test

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/config"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/schedule"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// movieRoot builds a library root that satisfies every rule, so a test case can
// break exactly one thing and assert that only that thing is reported.
func movieRoot(name, path string) config.Library {
	return config.Library{Name: name, Type: library.TypeMovie, Path: path}
}

// seriesRoot builds a library root that satisfies every rule, the series
// counterpart to movieRoot — NumberingOverrides is only meaningful on this
// type, so its own test cases need a root of it rather than movieRoot's.
func seriesRoot(name, path string) config.Library {
	return config.Library{Name: name, Type: library.TypeSeries, Path: path}
}

// problemCount reports how many problems a joined error carries.
//
// errors.Join returns an error whose Unwrap returns a slice, which is the only
// way to count them without splitting the rendered message on newlines. A
// non-joined error counts as one, so a case expecting several fails loudly
// rather than reading as satisfied.
func problemCount(t *testing.T, err error) int {
	t.Helper()

	if err == nil {
		return 0
	}
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return 1
	}
	return len(joined.Unwrap())
}

// maxUint32 is the largest value syscall.Credential can carry, held in a
// variable rather than written as a constant conversion so that int(maxUint32)
// compiles on a build where int is 32 bits (where it wraps, and the rows using
// it are meaningless, but the add-on only ships 64-bit binaries). It is
// (uid_t)-1, which the kernel refuses as an id, so Validate refuses it too.
var maxUint32 uint64 = math.MaxUint32

// pastMaxUint32 is one past maxUint32: a child uid or gid Validate must refuse
// because it does not fit a uint32 at all.
var pastMaxUint32 = maxUint32 + 1

// manyRoots builds n distinct, individually valid library roots. It is what the
// maxLibraries boundary case is built from: every root is well formed, so the
// only thing left for Validate to complain about is how many there are.
func manyRoots(n int) []config.Library {
	roots := make([]config.Library, 0, n)
	for i := range n {
		roots = append(roots, movieRoot(
			fmt.Sprintf("Root %d", i),
			fmt.Sprintf("/media/root-%d", i)))
	}
	return roots
}

// TestConfig checks the Config value's defaults, its derived index path and the
// rules Validate enforces. See the file header for the scenario list.
func TestConfig(t *testing.T) {
	t.Parallel()

	t.Run("the defaults are a configuration the server can start on", func(t *testing.T) {
		// Attributes checked: HTTP.Addr, the three HTTP connection caps and
		// their ordering, HTTP.AllowedHosts, Data.Dir, Log.Level, Log.Format,
		// Scan.Extensions, Streaming.SigningKey, Runtime.MemoryLimitMiB,
		// Libraries, and Validate's result.
		t.Parallel()

		cfg := config.Defaults()

		if got, want := cfg.HTTP.Addr, ":8080"; got != want {
			t.Errorf("HTTP.Addr = %q, want %q", got, want)
		}
		// The total and per-address caps are stated as literals rather than
		// derived, because the numbers are the policy: 256 is the low hundreds
		// a household's browsers and players never come close to, and 16
		// keeps the number of distinct addresses a flood needs to exhaust it
		// in the tens rather than the low single digits. Neither is zero,
		// which would ship the server uncapped.
		if got, want := cfg.HTTP.MaxConnections, 256; got != want {
			t.Errorf("HTTP.MaxConnections = %d, want %d — a Pi's memory is finite and nothing "+
				"upstream of the listener bounds how many connections one host may hold", got, want)
		}
		if got, want := cfg.HTTP.MaxConnectionsPerAddress, 16; got != want {
			t.Errorf("HTTP.MaxConnectionsPerAddress = %d, want %d — the total cap alone would let "+
				"one misbehaving host claim a disproportionate share of it", got, want)
		}
		if cfg.HTTP.MaxConnectionsPerAddress >= cfg.HTTP.MaxConnections {
			t.Errorf("HTTP.MaxConnectionsPerAddress = %d is not below HTTP.MaxConnections = %d; "+
				"a per-address cap at or above the total never binds, so one address could "+
				"still starve the rest of the household",
				cfg.HTTP.MaxConnectionsPerAddress, cfg.HTTP.MaxConnections)
		}
		// 128 is eight hosts' worth of the per-address default: room for a
		// household's devices that share one /64, so a flooder among them
		// needs eight addresses to fill it, and still only half the total, so
		// one IPv6 host rotating through privacy addresses can no longer claim
		// every connection the server has.
		if got, want := cfg.HTTP.MaxConnectionsPerAddressGroup, 128; got != want {
			t.Errorf("HTTP.MaxConnectionsPerAddressGroup = %d, want %d — without it an IPv6 host "+
				"draws as many addresses from its /64 as it likes and the per-address cap "+
				"counts it once per address", got, want)
		}
		if cfg.HTTP.MaxConnectionsPerAddressGroup <= cfg.HTTP.MaxConnectionsPerAddress {
			t.Errorf("HTTP.MaxConnectionsPerAddressGroup = %d is not above "+
				"HTTP.MaxConnectionsPerAddress = %d; a group cap at or below the per-address one "+
				"lets one device in a /64 lock out every other device sharing it",
				cfg.HTTP.MaxConnectionsPerAddressGroup, cfg.HTTP.MaxConnectionsPerAddress)
		}
		if cfg.HTTP.MaxConnectionsPerAddressGroup >= cfg.HTTP.MaxConnections {
			t.Errorf("HTTP.MaxConnectionsPerAddressGroup = %d is not below HTTP.MaxConnections = "+
				"%d; a group cap at or above the total never binds",
				cfg.HTTP.MaxConnectionsPerAddressGroup, cfg.HTTP.MaxConnections)
		}
		// No extra names by default: the names nobody has to configure — an
		// address, localhost, a single label, a .local name — are what a fresh
		// checkout is reached by, and any other name is one this household
		// chose and has to say so.
		if got := cfg.HTTP.AllowedHosts; len(got) != 0 {
			t.Errorf("HTTP.AllowedHosts = %v, want none — a default name would be one a "+
				"rebinding page might own", got)
		}
		if got, want := cfg.Data.Dir, "data"; got != want {
			t.Errorf("Data.Dir = %q, want %q", got, want)
		}
		if got, want := cfg.Log.Level.String(), "INFO"; got != want {
			t.Errorf("Log.Level = %q, want %q", got, want)
		}
		if got, want := cfg.Log.Format, config.FormatText; got != want {
			t.Errorf("Log.Format = %q, want %q — the add-on log pane is read by a human", got, want)
		}
		if got, want := strings.Join(cfg.Scan.Extensions, ","), ".mp4,.m4v"; got != want {
			t.Errorf("Scan.Extensions = %v, want [%s] — this server never transcodes, so the "+
				"list is the set of containers it can play directly", cfg.Scan.Extensions, want)
		}
		// Nightly by default (#44): a library that changes on the NAS shows up
		// by the next morning without anyone posting to the admin scan route,
		// at an hour nobody is watching.
		if got, want := cfg.Scan.Schedule, "03:00"; got != want {
			t.Errorf("Scan.Schedule = %q, want %q — the library is rescanned nightly unless an "+
				"operator turns it off", got, want)
		}
		// No default is the point: a signing key with a known value is not a
		// signing key.
		if got := cfg.Streaming.SigningKey.Reveal(); got != "" {
			t.Errorf("Streaming.SigningKey is set by default; a shipped default key signs nothing")
		}
		// Zero for both streaming durations, and zero is the meaningful value
		// rather than a placeholder waiting for a real one — which is what
		// makes this assertion different from the three connection caps above.
		// internal/streaming reads a zero Lifetime as streaming.DefaultLifetime
		// and a zero IdleTimeout as its own, so naming either number here would
		// be declaring streaming's policy from a second place, where the two
		// copies could drift with nothing to notice.
		if got := cfg.Streaming.Lifetime; got != 0 {
			t.Errorf("Streaming.Lifetime = %s, want 0 — a value here overrides "+
				"streaming.DefaultLifetime rather than restating it", got)
		}
		if got := cfg.Streaming.IdleTimeout; got != 0 {
			t.Errorf("Streaming.IdleTimeout = %s, want 0 — a value here overrides streaming's "+
				"own idle timeout rather than restating it", got)
		}
		if got := len(cfg.Libraries); got != 0 {
			t.Errorf("len(Libraries) = %d, want 0", got)
		}
		// Zero means unset: cmd/mediaserver never calls debug.SetMemoryLimit
		// unless an operator opts in.
		if got := cfg.Runtime.MemoryLimitMiB; got != 0 {
			t.Errorf("Runtime.MemoryLimitMiB = %d, want 0 — the runtime must be unbounded "+
				"unless an operator asks for a ceiling", got)
		}
		// Zero means no drop (#717): a fresh checkout runs its ffprobe and
		// ffmpeg children as whoever it runs as, since no development machine
		// has the add-on's dedicated child user.
		if got := cfg.Runtime.ChildUID; got != 0 {
			t.Errorf("Runtime.ChildUID = %d, want 0 — no child identity unless one is configured", got)
		}
		if got := cfg.Runtime.ChildGID; got != 0 {
			t.Errorf("Runtime.ChildGID = %d, want 0 — no child identity unless one is configured", got)
		}
		// Zero means one uid (#1153): the count only widens a drop that is
		// already configured.
		if got := cfg.Runtime.ChildUIDCount; got != 0 {
			t.Errorf("Runtime.ChildUIDCount = %d, want 0 — one child uid unless more are configured", got)
		}

		// The whole point of the defaults: `make run` passes no arguments, so a
		// default that does not validate is a fresh checkout that cannot start.
		if err := cfg.Validate(); err != nil {
			t.Errorf("Defaults().Validate() = %v, want nil", err)
		}
	})

	t.Run("IndexPath places the index inside the data directory", func(t *testing.T) {
		// Attributes checked: the path returned by IndexPath for the default data
		// directory and for a configured one.
		t.Parallel()

		if got, want := config.Defaults().IndexPath(), filepath.Join("data", "index.db"); got != want {
			t.Errorf("Defaults().IndexPath() = %q, want %q", got, want)
		}

		cfg := config.Defaults()
		cfg.Data.Dir = filepath.Join("/var", "lib", "mediaplayer")
		if got, want := cfg.IndexPath(), filepath.Join("/var", "lib", "mediaplayer", "index.db"); got != want {
			t.Errorf("IndexPath() = %q, want %q", got, want)
		}
	})

	t.Run("SigningKeyPath places the key file inside the data directory", func(t *testing.T) {
		// Attributes checked: the path returned by SigningKeyPath for the default
		// data directory and for a configured one, and that it differs from
		// IndexPath.
		t.Parallel()

		// The name is asserted rather than derived, because it is the one thing a
		// household ever has to know about this file: it is the credential to back
		// up, and the path is what the server logs when it generates one. The .key
		// suffix is load-bearing besides — three separate lists in this repository
		// refuse a path by that pattern.
		if got, want := config.Defaults().SigningKeyPath(),
			filepath.Join("data", "stream-signing.key"); got != want {
			t.Errorf("Defaults().SigningKeyPath() = %q, want %q", got, want)
		}

		cfg := config.Defaults()
		cfg.Data.Dir = filepath.Join("/var", "lib", "mediaplayer")
		want := filepath.Join("/var", "lib", "mediaplayer", "stream-signing.key")
		if got := cfg.SigningKeyPath(); got != want {
			t.Errorf("SigningKeyPath() = %q, want %q", got, want)
		}
		// A key written over the index, or an index written over the key, would
		// each be a data directory with one usable file in it.
		if cfg.SigningKeyPath() == cfg.IndexPath() {
			t.Errorf("SigningKeyPath() and IndexPath() are both %q", cfg.IndexPath())
		}
	})

	t.Run("ThumbnailDir places the thumbnail cache inside the data directory", func(t *testing.T) {
		// Attributes checked: the path returned by ThumbnailDir for the default
		// data directory and for a configured one, and that it differs from
		// IndexPath and from SigningKeyPath.
		t.Parallel()

		// Beside the index and the key rather than on the mount, and that placement
		// is the decision worth pinning: a thumbnail is derived state that the Pi
		// regenerates, and writing it onto the NAS would spin up a household's disks
		// and litter their library with files they did not put there.
		if got, want := config.Defaults().ThumbnailDir(),
			filepath.Join("data", "thumbnails"); got != want {
			t.Errorf("Defaults().ThumbnailDir() = %q, want %q", got, want)
		}

		cfg := config.Defaults()
		cfg.Data.Dir = filepath.Join("/var", "lib", "mediaplayer")
		want := filepath.Join("/var", "lib", "mediaplayer", "thumbnails")
		if got := cfg.ThumbnailDir(); got != want {
			t.Errorf("ThumbnailDir() = %q, want %q", got, want)
		}
		// A cache directory sharing a name with either file would make the data
		// directory hold one usable thing instead of three.
		if cfg.ThumbnailDir() == cfg.IndexPath() || cfg.ThumbnailDir() == cfg.SigningKeyPath() {
			t.Errorf("ThumbnailDir() = %q, which collides with the index at %q or the signing "+
				"key at %q", cfg.ThumbnailDir(), cfg.IndexPath(), cfg.SigningKeyPath())
		}
	})

	t.Run("SubtitleDir places the subtitle cache inside the data directory", func(t *testing.T) {
		// Attributes checked: the path returned by SubtitleDir for the default
		// data directory and for a configured one, and that it differs from the
		// other three paths.
		t.Parallel()

		// Its own directory beside the thumbnail cache rather than inside it: ADR
		// 0019 keeps the two apart so that each sweep deletes only names of the
		// shape it mints, and so that a subtitle id and an image id never share
		// a listing.
		if got, want := config.Defaults().SubtitleDir(),
			filepath.Join("data", "subtitles"); got != want {
			t.Errorf("Defaults().SubtitleDir() = %q, want %q", got, want)
		}

		cfg := config.Defaults()
		cfg.Data.Dir = filepath.Join("/var", "lib", "mediaplayer")
		want := filepath.Join("/var", "lib", "mediaplayer", "subtitles")
		if got := cfg.SubtitleDir(); got != want {
			t.Errorf("SubtitleDir() = %q, want %q", got, want)
		}
		for name, other := range map[string]string{
			"the index": cfg.IndexPath(), "the signing key": cfg.SigningKeyPath(), "the thumbnail cache": cfg.ThumbnailDir(),
		} {
			if cfg.SubtitleDir() == other {
				t.Errorf("SubtitleDir() = %q, which collides with %s", cfg.SubtitleDir(), name)
			}
		}
	})

	t.Run("PriorStatePaths names the server's own state beside the index", func(t *testing.T) {
		// Attributes checked: the slice PriorStatePaths returns, element by element
		// and in order, for the default data directory and for a configured one,
		// and that IndexPath is not among them.
		t.Parallel()

		// storage.Open reads these to decide whether a start is the first one
		// (#736): an index deleted beside a surviving signing key or cache is a
		// data directory that has been in use, and its exposure is a warning. The
		// index itself is left out because Open already looks at every index name.
		tests := []struct {
			name string
			cfg  func() config.Config
		}{
			{name: "the default data directory", cfg: config.Defaults},
			{name: "a configured data directory", cfg: func() config.Config {
				cfg := config.Defaults()
				cfg.Data.Dir = filepath.Join("/var", "lib", "mediaplayer")
				return cfg
			}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				cfg := tt.cfg()
				got := cfg.PriorStatePaths()
				want := []string{cfg.SigningKeyPath(), cfg.ThumbnailDir(), cfg.SubtitleDir()}
				if !slices.Equal(got, want) {
					t.Errorf("PriorStatePaths() = %q, want %q", got, want)
				}
				if slices.Contains(got, cfg.IndexPath()) {
					t.Errorf("PriorStatePaths() = %q, want it without the index at %q: Open already "+
						"looks at every index name", got, cfg.IndexPath())
				}
			})
		}
	})

	t.Run("Format accepts only the two rendered forms", func(t *testing.T) {
		// Attributes checked: Format.Valid for each spelling.
		t.Parallel()

		tests := []struct {
			name   string
			format config.Format
			want   bool
		}{
			{name: "text", format: config.FormatText, want: true},
			{name: "json", format: config.FormatJSON, want: true},
			{name: "the empty string is not a format", format: "", want: false},
			{name: "the uppercase spelling is not accepted", format: "TEXT", want: false},
			{name: "an unknown renderer is rejected", format: "logfmt", want: false},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				if got := tc.format.Valid(); got != tc.want {
					t.Errorf("Format(%q).Valid() = %t, want %t", tc.format, got, tc.want)
				}
			})
		}
	})

	t.Run("Validate accepts a well-formed configuration with library roots", func(t *testing.T) {
		// Attributes checked: Validate's result for a configuration that satisfies
		// every rule, including two roots of different types.
		t.Parallel()

		cfg := config.Defaults()
		cfg.Libraries = []config.Library{
			movieRoot("Films", "/media/films"),
			{Name: "Shows", Type: library.TypeSeries, Path: "/media/shows"},
		}
		// A positive value is an operator opting in to a heap ceiling, not a
		// malformed setting.
		cfg.Runtime.MemoryLimitMiB = 512
		// A name under a router's own zone, a single label, an address — which
		// needs no entry but is no mistake either — and a label with an
		// underscore, which some routers hand out from a device's own name.
		cfg.HTTP.AllowedHosts = []string{"media.fritz.box", "nas", "192.168.1.10", "under_score.lan", "xn--strae-oqa.lan"}

		if err := cfg.Validate(); err != nil {
			t.Errorf("Validate() = %v, want nil", err)
		}
	})

	t.Run("Validate names each malformed setting", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// mutate breaks exactly one thing on a copy of the defaults. It is a
			// function rather than a literal Config so that every case starts from
			// the same known-good value and no case can share a slice with another.
			mutate func(*config.Config)
			// wantProblems is how many problems the joined error must carry. Each
			// case below breaks one rule, so anything other than 1 means a rule is
			// firing twice or a second rule is firing as collateral.
			wantProblems int
			// want are substrings that must appear: the setting's path, and the
			// index of the offending library where there is one.
			want []string
			// unwanted are substrings that must not appear, so that a case which
			// breaks one library cannot pass by reporting all of them.
			unwanted []string
		}{
			{
				name:         "an empty listen address",
				mutate:       func(c *config.Config) { c.HTTP.Addr = "" },
				wantProblems: 1,
				want:         []string{"http.addr"},
			},
			{
				// "http.maxConnections" is a prefix of
				// "http.maxConnectionsPerAddress", so both halves of this pair
				// assert on the message with its colon attached: a bare
				// substring would be satisfied by a complaint about the other
				// cap, and the unwanted list would then never fire.
				name:         "a negative total connection cap, which no listener could enforce",
				mutate:       func(c *config.Config) { c.HTTP.MaxConnections = -1 },
				wantProblems: 1,
				want:         []string{"http.maxConnections: must not be negative"},
				unwanted:     []string{"http.maxConnectionsPerAddress"},
			},
			{
				name:         "a negative per-address connection cap",
				mutate:       func(c *config.Config) { c.HTTP.MaxConnectionsPerAddress = -1 },
				wantProblems: 1,
				want:         []string{"http.maxConnectionsPerAddress: must not be negative"},
				unwanted:     []string{"http.maxConnections: ", "http.maxConnectionsPerAddressGroup"},
			},
			{
				// "http.maxConnectionsPerAddress" is in turn a prefix of this
				// setting's path, so the same colon-attached matching applies:
				// the unwanted list names both neighbours with their colons.
				name:         "a negative per-address-group connection cap",
				mutate:       func(c *config.Config) { c.HTTP.MaxConnectionsPerAddressGroup = -1 },
				wantProblems: 1,
				want:         []string{"http.maxConnectionsPerAddressGroup: must not be negative"},
				unwanted:     []string{"http.maxConnections: ", "http.maxConnectionsPerAddress: "},
			},
			{
				// Zero turns the group cap off on its own, the same as zero
				// for the other two, and must not be refused either.
				name:         "a per-address-group cap of zero, which means no group cap",
				mutate:       func(c *config.Config) { c.HTTP.MaxConnectionsPerAddressGroup = 0 },
				wantProblems: 0,
			},
			{
				// Both at once, because the two checks are separate ifs over
				// separate fields: a validator that reported one and returned,
				// or that read one field twice, still passes each single-cap
				// case above.
				name: "both connection caps negative, each reported on its own",
				mutate: func(c *config.Config) {
					c.HTTP.MaxConnections = -1
					c.HTTP.MaxConnectionsPerAddress = -8
				},
				wantProblems: 2,
				want: []string{
					"http.maxConnections: must not be negative",
					"http.maxConnectionsPerAddress: must not be negative",
				},
			},
			{
				// Zero is not a malformed cap but the documented way to turn
				// one off: cmd/mediaserver wraps the listener only when the
				// value is positive, so a validator that refused zero would
				// make "no cap" unreachable.
				name: "connection caps of zero, which mean no cap at all",
				mutate: func(c *config.Config) {
					c.HTTP.MaxConnections = 0
					c.HTTP.MaxConnectionsPerAddress = 0
				},
				wantProblems: 0,
			},
			{
				// The boundary between "off" and "on", the same one the
				// smallest memory limit covers below: 1 is the smallest value
				// that makes cmd/mediaserver wrap the listener at all.
				name: "the smallest enabled connection caps are accepted",
				mutate: func(c *config.Config) {
					c.HTTP.MaxConnections = 1
					c.HTTP.MaxConnectionsPerAddress = 1
				},
				wantProblems: 0,
			},
			{
				// Nothing bounds any connection cap from above: unlike the
				// memory limit, none of them is ever converted into bytes, so
				// there is no overflow for a ceiling to guard against.
				name: "the largest int either connection cap can hold is accepted",
				mutate: func(c *config.Config) {
					c.HTTP.MaxConnections = math.MaxInt
					c.HTTP.MaxConnectionsPerAddress = math.MaxInt
				},
				wantProblems: 0,
			},
			{
				// A per-address cap above the total is legal and harmless: the
				// total is enforced by the outer listener regardless, so the
				// per-address one simply never binds. Refusing it would mean
				// the two settings could not be edited one at a time.
				name: "a per-address cap larger than the total, which simply never binds",
				mutate: func(c *config.Config) {
					c.HTTP.MaxConnections = 4
					c.HTTP.MaxConnectionsPerAddress = 64
				},
				wantProblems: 0,
			},
			{
				// A negative lifetime would reach streaming.New, which refuses
				// it — and refusing at the constructor is a boot loop under the
				// add-on supervisor rather than a problem an operator is shown
				// alongside their other typos. The "exceeds" half of the same
				// switch must not fire as collateral: a negative number is not
				// also too large, and reporting both would send the reader
				// looking for a second mistake they did not make.
				name:         "a negative stream-URL lifetime",
				mutate:       func(c *config.Config) { c.Streaming.Lifetime = -time.Second },
				wantProblems: 1,
				want:         []string{"streaming.lifetime: must not be negative"},
				unwanted:     []string{"streaming.idleTimeout", "exceeds"},
			},
			{
				// Zero is not a malformed lifetime but the documented way to
				// ask for streaming.DefaultLifetime, so a validator that
				// refused it would make the default unreachable — the same
				// reading zero has for every connection cap above, for a
				// different downstream reason.
				name:         "a stream-URL lifetime of zero, which asks for streaming's own default",
				mutate:       func(c *config.Config) { c.Streaming.Lifetime = 0 },
				wantProblems: 0,
			},
			{
				// The boundary between "use the package default" and "use my
				// number": one nanosecond is the smallest lifetime that is not
				// zero, and it is accepted rather than rounded or refused.
				// Absurd as a setting, and that is the point — nothing here
				// judges plausibility, only the two bounds the contract states.
				name:         "the smallest lifetime that is not the default is accepted",
				mutate:       func(c *config.Config) { c.Streaming.Lifetime = time.Nanosecond },
				wantProblems: 0,
			},
			{
				// Exactly the contract's cap. Asserted as accepted rather than
				// refused because streaming.New applies the same bound with the
				// same comparison, so a boundary that disagreed between the two
				// would be a configuration this package passes and that one
				// rejects — which is the boot loop the check here exists to
				// prevent.
				name:         "a lifetime of exactly the contract's cap is accepted",
				mutate:       func(c *config.Config) { c.Streaming.Lifetime = streaming.MaxLifetime },
				wantProblems: 0,
			},
			{
				name: "a lifetime one nanosecond past the contract's cap",
				mutate: func(c *config.Config) {
					c.Streaming.Lifetime = streaming.MaxLifetime + time.Nanosecond
				},
				wantProblems: 1,
				want:         []string{"streaming.lifetime", "exceeds"},
				unwanted:     []string{"must not be negative"},
			},
			{
				name:         "a negative idle timeout",
				mutate:       func(c *config.Config) { c.Streaming.IdleTimeout = -time.Second },
				wantProblems: 1,
				want:         []string{"streaming.idleTimeout: must not be negative"},
				unwanted:     []string{"streaming.lifetime"},
			},
			{
				name:         "an idle timeout of zero, which asks for streaming's own default",
				mutate:       func(c *config.Config) { c.Streaming.IdleTimeout = 0 },
				wantProblems: 0,
			},
			{
				// The idle-timeout cap is this package's own policy rather
				// than a contract bound, so streaming exports no constant to
				// name here and the literal hour stands in for it. An idle
				// connection holds a connection-cap slot for the whole window,
				// which is why the bound exists at all.
				name:         "an idle timeout of exactly the cap is accepted",
				mutate:       func(c *config.Config) { c.Streaming.IdleTimeout = time.Hour },
				wantProblems: 0,
			},
			{
				name: "an idle timeout one nanosecond past the cap",
				mutate: func(c *config.Config) {
					c.Streaming.IdleTimeout = time.Hour + time.Nanosecond
				},
				wantProblems: 1,
				want:         []string{"streaming.idleTimeout", "exceeds"},
				unwanted:     []string{"must not be negative", "streaming.lifetime"},
			},
			{
				// The quoted cap is asserted too: the message is the operator's
				// only pointer to the value they have to come down to.
				name:         "an idle timeout of a year, which the cap refuses",
				mutate:       func(c *config.Config) { c.Streaming.IdleTimeout = 365 * 24 * time.Hour },
				wantProblems: 1,
				want:         []string{"streaming.idleTimeout", "exceeds", time.Hour.String()},
				unwanted:     []string{"must not be negative", "streaming.lifetime"},
			},
			{
				// Both over their caps at once, for the same reason as the
				// both-negative case below: two separate switches, each of
				// which must still fire when the other one does.
				name: "both streaming durations past their caps, each reported on its own",
				mutate: func(c *config.Config) {
					c.Streaming.Lifetime = streaming.MaxLifetime + time.Minute
					c.Streaming.IdleTimeout = time.Hour + time.Minute
				},
				wantProblems: 2,
				want:         []string{"streaming.lifetime", "streaming.idleTimeout", "exceeds"},
				unwanted:     []string{"must not be negative"},
			},
			{
				// Both at once, for the reason the paired connection-cap case
				// above gives: the lifetime and the idle timeout are checked by
				// two separate switches, so a validator that folded both into
				// one switch, which stops at its first match, or read one field
				// twice would still pass each single-setting case.
				name: "both streaming durations negative, each reported on its own",
				mutate: func(c *config.Config) {
					c.Streaming.Lifetime = -time.Second
					c.Streaming.IdleTimeout = -time.Minute
				},
				wantProblems: 2,
				want: []string{
					"streaming.lifetime: must not be negative",
					"streaming.idleTimeout: must not be negative",
				},
			},
			{
				name:         "an empty data directory",
				mutate:       func(c *config.Config) { c.Data.Dir = "" },
				wantProblems: 1,
				want:         []string{"data.dir"},
			},
			{
				name:         "a log format nothing renders",
				mutate:       func(c *config.Config) { c.Log.Format = "xml" },
				wantProblems: 1,
				want:         []string{"log.format", "xml", "text, json"},
			},
			{
				name:         "no extensions at all, which would index nothing",
				mutate:       func(c *config.Config) { c.Scan.Extensions = nil },
				wantProblems: 1,
				want:         []string{"scan.extensions"},
			},
			{
				name:         "an extension without its leading dot",
				mutate:       func(c *config.Config) { c.Scan.Extensions = []string{".mp4", "m4v"} },
				wantProblems: 1,
				want:         []string{"scan.extensions[1]", "m4v"},
				unwanted:     []string{"scan.extensions[0]"},
			},
			{
				name:         "an extension in the wrong case, which would never match a walked file",
				mutate:       func(c *config.Config) { c.Scan.Extensions = []string{".MP4"} },
				wantProblems: 1,
				want:         []string{"scan.extensions[0]", "lowercase"},
			},
			{
				name: "an extension outside the thumbnail allowlist, which ffprobe would accept " +
					"but would never get a thumbnail (#199)",
				mutate:       func(c *config.Config) { c.Scan.Extensions = []string{".mp4", ".mov"} },
				wantProblems: 1,
				want:         []string{"scan.extensions[1]", ".mov", "thumbnails"},
				unwanted:     []string{"scan.extensions[0]"},
			},
			{
				// #44: a schedule nothing can parse is refused rather than read as
				// "off", which would silently stop the nightly rescan.
				name:         "a scan schedule past the last hour of the day",
				mutate:       func(c *config.Config) { c.Scan.Schedule = "25:00" },
				wantProblems: 1,
				want:         []string{"scan.schedule", `"25:00"`},
				unwanted:     []string{"scan.extensions"},
			},
			{
				name:         "a scan schedule on a twelve-hour clock",
				mutate:       func(c *config.Config) { c.Scan.Schedule = "3pm" },
				wantProblems: 1,
				want:         []string{"scan.schedule", `"3pm"`},
			},
			{
				name:         "a scan schedule with seconds",
				mutate:       func(c *config.Config) { c.Scan.Schedule = "03:00:00" },
				wantProblems: 1,
				want:         []string{"scan.schedule", `"03:00:00"`},
			},
			{
				name:         "a scan schedule turned off",
				mutate:       func(c *config.Config) { c.Scan.Schedule = "off" },
				wantProblems: 0,
			},
			{
				// The YAML file's other way of saying off.
				name:         "an empty scan schedule",
				mutate:       func(c *config.Config) { c.Scan.Schedule = "" },
				wantProblems: 0,
			},
			{
				name:         "a scan schedule at the last minute of the day",
				mutate:       func(c *config.Config) { c.Scan.Schedule = "23:59" },
				wantProblems: 0,
			},
			{
				name:         "a scan schedule with a one-digit hour",
				mutate:       func(c *config.Config) { c.Scan.Schedule = "4:30" },
				wantProblems: 0,
			},
			{
				name:         "an empty allowed host, which no request could ever name",
				mutate:       func(c *config.Config) { c.HTTP.AllowedHosts = []string{"media.lan", ""} },
				wantProblems: 1,
				want:         []string{"http.allowedHosts[1]: must not be empty"},
				unwanted:     []string{"http.allowedHosts[0]"},
			},
			{
				name: "an allowed host with a leading dot, which reads as a suffix but would " +
					"match nothing",
				mutate:       func(c *config.Config) { c.HTTP.AllowedHosts = []string{".fritz.box"} },
				wantProblems: 1,
				want:         []string{"http.allowedHosts[0]", ".fritz.box", "exactly"},
			},
			{
				name:         "an allowed host with a port",
				mutate:       func(c *config.Config) { c.HTTP.AllowedHosts = []string{"nas:8080"} },
				wantProblems: 1,
				want:         []string{"http.allowedHosts[0]", "nas:8080", "host name alone"},
			},
			{
				name:         "an allowed host written as a URL",
				mutate:       func(c *config.Config) { c.HTTP.AllowedHosts = []string{"http://nas"} },
				wantProblems: 1,
				want:         []string{"http.allowedHosts[0]", "http://nas", "host name alone"},
			},
			{
				name:         "an allowed host with a path",
				mutate:       func(c *config.Config) { c.HTTP.AllowedHosts = []string{"nas/x"} },
				wantProblems: 1,
				want:         []string{"http.allowedHosts[0]", "nas/x", "host name alone"},
			},
			{
				name:         "an allowed host written as a wildcard",
				mutate:       func(c *config.Config) { c.HTTP.AllowedHosts = []string{"*.lan"} },
				wantProblems: 1,
				want:         []string{"http.allowedHosts[0]", "*.lan", "host name alone"},
			},
			{
				name:         "a bracketed IPv6 address, which needs no entry and is not a host name",
				mutate:       func(c *config.Config) { c.HTTP.AllowedHosts = []string{"[::1]"} },
				wantProblems: 1,
				want:         []string{"http.allowedHosts[0]", "[::1]", "host name alone"},
			},
			{
				name:         "a bare IPv6 address, which reads as a name with a port",
				mutate:       func(c *config.Config) { c.HTTP.AllowedHosts = []string{"fe80::1"} },
				wantProblems: 1,
				want:         []string{"http.allowedHosts[0]", "fe80::1", "host name alone"},
			},
			{
				name: "an allowed host outside ASCII, which a browser would send in its " +
					"punycode form and so never match",
				mutate:       func(c *config.Config) { c.HTTP.AllowedHosts = []string{"straße.lan"} },
				wantProblems: 1,
				want:         []string{"http.allowedHosts[0]", "straße.lan", "xn--"},
			},
			{
				name: "an allowed host with a label longer than DNS allows",
				mutate: func(c *config.Config) {
					c.HTTP.AllowedHosts = []string{strings.Repeat("a", 64) + ".lan"}
				},
				wantProblems: 1,
				want:         []string{"http.allowedHosts[0]", "not a valid host name"},
			},
			{
				name:         "an allowed host with a trailing dot left over after normalising",
				mutate:       func(c *config.Config) { c.HTTP.AllowedHosts = []string{"media.lan."} },
				wantProblems: 1,
				want:         []string{"http.allowedHosts[0]", "not a valid host name"},
			},
			{
				name:         "an allowed host with an empty label",
				mutate:       func(c *config.Config) { c.HTTP.AllowedHosts = []string{"media..lan"} },
				wantProblems: 1,
				want:         []string{"http.allowedHosts[0]", "not a valid host name"},
			},
			{
				// Issue #85: each of the four shapes an operator may write — a
				// proxy's own address or its network, in either family — is a
				// trusted proxy, not a problem.
				name: "trusted proxies as IPv4 and IPv6 addresses and networks are accepted",
				mutate: func(c *config.Config) {
					c.HTTP.TrustedProxies = []string{"172.30.32.1", "172.30.32.0/23", "fd00::1", "fd00::/8"}
				},
				wantProblems: 0,
			},
			{
				// A typo here is a proxy never trusted, which silently leaves every
				// household device behind it sharing one pairing budget.
				name:         "a trusted proxy that is not an address",
				mutate:       func(c *config.Config) { c.HTTP.TrustedProxies = []string{"172.30.32.0/23", "not-an-ip"} },
				wantProblems: 1,
				want:         []string{"http.trustedProxies[1]: "},
				unwanted:     []string{"http.trustedProxies[0]"},
			},
			{
				name:         "a trusted network with a prefix longer than its family has bits",
				mutate:       func(c *config.Config) { c.HTTP.TrustedProxies = []string{"10.0.0.0/33"} },
				wantProblems: 1,
				want:         []string{"http.trustedProxies[0]: "},
			},
			{
				name:         "a trusted IPv6 network with a prefix past 128 bits",
				mutate:       func(c *config.Config) { c.HTTP.TrustedProxies = []string{"fd00::/129"} },
				wantProblems: 1,
				want:         []string{"http.trustedProxies[0]: "},
			},
			{
				name:         "an empty trusted proxy",
				mutate:       func(c *config.Config) { c.HTTP.TrustedProxies = []string{"10.0.0.1", ""} },
				wantProblems: 1,
				want:         []string{"http.trustedProxies[1]: "},
				unwanted:     []string{"http.trustedProxies[0]"},
			},
			{
				// A port names a connection, not a peer; the server compares the
				// peer's address alone.
				name:         "a trusted proxy written with a port",
				mutate:       func(c *config.Config) { c.HTTP.TrustedProxies = []string{"172.30.32.1:8080"} },
				wantProblems: 1,
				want:         []string{"http.trustedProxies[0]: "},
			},
			{
				// An IPv4-mapped entry is read as the IPv4 address or network it
				// maps, so it is a proxy rather than a problem; /96 is the shortest
				// mapped prefix that still maps an IPv4 one.
				name: "IPv4-mapped trusted proxies down to a /96 are accepted",
				mutate: func(c *config.Config) {
					c.HTTP.TrustedProxies = []string{"::ffff:172.30.32.2", "::ffff:172.30.32.0/119", "::ffff:0.0.0.0/96"}
				},
				wantProblems: 0,
			},
			{
				// One bit short of /96 reaches into the ::ffff marker itself and
				// maps no single IPv4 network.
				name:         "an IPv4-mapped trusted network shorter than /96",
				mutate:       func(c *config.Config) { c.HTTP.TrustedProxies = []string{"10.0.0.1", "::ffff:0.0.0.0/95"} },
				wantProblems: 1,
				want:         []string{"http.trustedProxies[1]: "},
				unwanted:     []string{"http.trustedProxies[0]"},
			},
			{
				// A zoned address never matches a prefix, so the entry would trust
				// nothing while looking as though it trusted fe80::1.
				name:         "a trusted proxy carrying an IPv6 zone",
				mutate:       func(c *config.Config) { c.HTTP.TrustedProxies = []string{"fe80::1%eth0"} },
				wantProblems: 1,
				want:         []string{"http.trustedProxies[0]: "},
			},
			{
				// One problem per bad entry, joined with whatever else is wrong, so
				// an add-on form with three typos is one round trip rather than
				// three.
				name: "every bad trusted proxy is reported, alongside other problems",
				mutate: func(c *config.Config) {
					c.HTTP.Addr = ""
					c.HTTP.TrustedProxies = []string{"garbage", "10.0.0.1", "10.0.0.0/40"}
				},
				wantProblems: 3,
				want:         []string{"http.addr", "http.trustedProxies[0]: ", "http.trustedProxies[2]: "},
				unwanted:     []string{"http.trustedProxies[1]"},
			},
			{
				// Issue #765: trusted hops take the trusted proxies' shapes.
				name: "trusted hops as IPv4 and IPv6 addresses and networks are accepted",
				mutate: func(c *config.Config) {
					c.HTTP.TrustedHops = []string{"172.30.32.1", "172.30.32.0/23", "fd00::1", "::ffff:172.30.32.1"}
				},
				wantProblems: 0,
			},
			{
				// The hop list is checked under its own name, so the message
				// points at the entry the operator actually wrote.
				name: "every bad trusted hop is reported under http.trustedHops",
				mutate: func(c *config.Config) {
					c.HTTP.TrustedHops = []string{"not-an-ip", "172.30.32.1", "172.30.32.1:8080"}
				},
				wantProblems: 2,
				want:         []string{"http.trustedHops[0]: ", "http.trustedHops[2]: "},
				unwanted:     []string{"http.trustedHops[1]", "http.trustedProxies"},
			},
			{
				// Issue #1584: identity proxies take the trusted proxies' shapes.
				name: "identity proxies as IPv4 and IPv6 addresses and networks are accepted",
				mutate: func(c *config.Config) {
					c.HTTP.IdentityProxies = []string{"172.30.32.2", "172.30.32.0/23", "fd00::1", "fd00::/8",
						"::ffff:172.30.32.2"}
				},
				wantProblems: 0,
			},
			{
				// Checked under its own name, in the message the other two lists
				// get, so the operator is pointed at the entry they wrote — and a
				// typo here is a Supervisor whose identity is silently never
				// believed.
				name: "every bad identity proxy is reported under http.identityProxies",
				mutate: func(c *config.Config) {
					c.HTTP.IdentityProxies = []string{"not-an-ip", "172.30.32.2", "172.30.32.2:8080"}
				},
				wantProblems: 2,
				want: []string{
					`http.identityProxies[0]: "not-an-ip" is not an IP address or a CIDR prefix such as 192.0.2.0/24`,
					`http.identityProxies[2]: "172.30.32.2:8080" is not an IP address or a CIDR prefix`,
				},
				unwanted: []string{"http.identityProxies[1]", "http.trustedProxies", "http.trustedHops"},
			},
			{
				name: "a negative memory limit, which debug.SetMemoryLimit would silently leave " +
					"unchanged rather than reject",
				mutate:       func(c *config.Config) { c.Runtime.MemoryLimitMiB = -1 },
				wantProblems: 1,
				want:         []string{"runtime.memoryLimitMiB"},
			},
			{
				name: "a memory limit past what converts to bytes without overflowing",
				mutate: func(c *config.Config) {
					c.Runtime.MemoryLimitMiB = math.MaxInt>>20 + 1
				},
				wantProblems: 1,
				want:         []string{"runtime.memoryLimitMiB"},
			},
			{
				name: "exactly the largest memory limit that converts to bytes without " +
					"overflowing is accepted",
				mutate:       func(c *config.Config) { c.Runtime.MemoryLimitMiB = math.MaxInt >> 20 },
				wantProblems: 0,
			},
			{
				// The smallest value that means "enabled" at all — 0 is the
				// disabled default, so 1 is the boundary between them, distinct
				// from the "negative is rejected" and "too large overflows" cases
				// above, neither of which exercises it.
				name:         "the smallest enabled memory limit is accepted",
				mutate:       func(c *config.Config) { c.Runtime.MemoryLimitMiB = 1 },
				wantProblems: 0,
			},
			{
				// Issue #717: the add-on's own pair, both set, is the ordinary
				// enabled case.
				name: "a child uid and gid set together are accepted",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = 2001
					c.Runtime.ChildGID = 2001
				},
				wantProblems: 0,
			},
			{
				// A uid with no gid would leave the children in root's group,
				// which is half a drop that looks like a whole one.
				name:         "a child uid without a child gid",
				mutate:       func(c *config.Config) { c.Runtime.ChildUID = 2001 },
				wantProblems: 1,
				want:         []string{"runtime.childUid", "runtime.childGid"},
			},
			{
				name:         "a child gid without a child uid",
				mutate:       func(c *config.Config) { c.Runtime.ChildGID = 2001 },
				wantProblems: 1,
				want:         []string{"runtime.childUid", "runtime.childGid"},
			},
			{
				// The other half is set, so the only thing wrong is the sign.
				name: "a negative child uid",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = -1
					c.Runtime.ChildGID = 2001
				},
				wantProblems: 1,
				want:         []string{"runtime.childUid"},
				unwanted:     []string{"runtime.childGid"},
			},
			{
				name: "a negative child gid",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = 2001
					c.Runtime.ChildGID = -1
				},
				wantProblems: 1,
				want:         []string{"runtime.childGid"},
				unwanted:     []string{"runtime.childUid"},
			},
			{
				// syscall.Credential carries a uint32; a larger value would wrap
				// to some other user's id rather than fail.
				name: "a child uid past what a uint32 holds",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = int(pastMaxUint32)
					c.Runtime.ChildGID = 2001
				},
				wantProblems: 1,
				want:         []string{"runtime.childUid"},
				unwanted:     []string{"runtime.childGid"},
			},
			{
				name: "a child gid past what a uint32 holds",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = 2001
					c.Runtime.ChildGID = int(pastMaxUint32)
				},
				wantProblems: 1,
				want:         []string{"runtime.childGid"},
				unwanted:     []string{"runtime.childUid"},
			},
			{
				// (uid_t)-1: setuid reads it as "leave unchanged" and fails with
				// EINVAL, so it would only surface as a self-check failure.
				name: "the uint32 maximum, (uid_t)-1, is refused for the uid",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = int(maxUint32)
					c.Runtime.ChildGID = 2001
				},
				wantProblems: 1,
				want:         []string{"runtime.childUid"},
				unwanted:     []string{"runtime.childGid"},
			},
			{
				name: "the uint32 maximum, (gid_t)-1, is refused for the gid",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = 2001
					c.Runtime.ChildGID = int(maxUint32)
				},
				wantProblems: 1,
				want:         []string{"runtime.childGid"},
				unwanted:     []string{"runtime.childUid"},
			},
			{
				name: "one below the uint32 maximum is accepted for both",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = int(maxUint32 - 1)
					c.Runtime.ChildGID = int(maxUint32 - 1)
				},
				wantProblems: 0,
			},
			{
				// Issue #1153: the add-on's own range, 2001 through 2004.
				name: "a child uid count beside a child uid and gid is accepted",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = 2001
					c.Runtime.ChildGID = 2001
					c.Runtime.ChildUIDCount = 4
				},
				wantProblems: 0,
			},
			{
				// Zero is the unset default and means one uid, so it is valid
				// beside a configured pair as well as beside none.
				name: "a zero child uid count beside a child uid and gid is accepted",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = 2001
					c.Runtime.ChildGID = 2001
					c.Runtime.ChildUIDCount = 0
				},
				wantProblems: 0,
			},
			{
				// runtime.childUidCount contains runtime.childUid as a substring,
				// so only childGid can be checked as unwanted.
				name: "a negative child uid count",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = 2001
					c.Runtime.ChildGID = 2001
					c.Runtime.ChildUIDCount = -1
				},
				wantProblems: 1,
				want:         []string{"runtime.childUidCount"},
				unwanted:     []string{"runtime.childGid"},
			},
			{
				// A count with no uid to start from means nothing; refusing it
				// names the slip rather than silently running unconfined.
				name:         "a child uid count with neither a child uid nor a child gid",
				mutate:       func(c *config.Config) { c.Runtime.ChildUIDCount = 4 },
				wantProblems: 1,
				want:         []string{"runtime.childUidCount"},
				unwanted:     []string{"runtime.childGid"},
			},
			{
				// The last uid of the range is 4294967291+4-1 = 4294967294, the
				// largest id Linux accepts.
				name: "a child uid range ending exactly at the largest usable uid is accepted",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = int(maxUint32 - 4)
					c.Runtime.ChildGID = 2001
					c.Runtime.ChildUIDCount = 4
				},
				wantProblems: 0,
			},
			{
				// One more and the range ends at (uid_t)-1, which setuid refuses.
				name: "a child uid range ending one past the largest usable uid",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = int(maxUint32 - 4)
					c.Runtime.ChildGID = 2001
					c.Runtime.ChildUIDCount = 5
				},
				wantProblems: 1,
				want:         []string{"runtime.childUidCount"},
				unwanted:     []string{"runtime.childGid"},
			},
			{
				// Issue #1208: the cap itself is allowed, so a range of exactly
				// the maximum is usable.
				name: "a child uid count at the cap is accepted",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = 2001
					c.Runtime.ChildGID = 2001
					c.Runtime.ChildUIDCount = 64
				},
				wantProblems: 0,
			},
			{
				// Issue #1208: one past the cap is refused by name.
				name: "a child uid count one above the cap",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = 2001
					c.Runtime.ChildGID = 2001
					c.Runtime.ChildUIDCount = 65
				},
				wantProblems: 1,
				want:         []string{"runtime.childUidCount", "64"},
				unwanted:     []string{"runtime.childGid"},
			},
			{
				// Issue #1208: a typo such as 200000000 must fail validation, not
				// allocate gigabytes or fork millions of processes at boot.
				name: "an absurd child uid count",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = 2001
					c.Runtime.ChildGID = 2001
					c.Runtime.ChildUIDCount = 200000000
				},
				wantProblems: 1,
				want:         []string{"runtime.childUidCount", "64"},
				unwanted:     []string{"runtime.childGid"},
			},
			{
				// Issue #1208: a count that is both above the cap and past the top
				// of the uid space is one problem, not two.
				name: "a child uid count above the cap that also runs past the largest uid",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = int(maxUint32 - 4)
					c.Runtime.ChildGID = 2001
					c.Runtime.ChildUIDCount = 65
				},
				wantProblems: 1,
				want:         []string{"runtime.childUidCount"},
			},
			{
				// An out-of-range uid is reported once, under its own key: the
				// range check starts only from a uid that is itself usable.
				name: "a child uid count beside an out-of-range child uid adds no second problem",
				mutate: func(c *config.Config) {
					c.Runtime.ChildUID = int(maxUint32)
					c.Runtime.ChildGID = 2001
					c.Runtime.ChildUIDCount = 4
				},
				wantProblems: 1,
				want:         []string{"exceeds"},
				unwanted:     []string{"runtime.childUidCount", "runtime.childGid"},
			},
			{
				name: "a library root with no name",
				mutate: func(c *config.Config) {
					c.Libraries = []config.Library{movieRoot("", "/media/films")}
				},
				wantProblems: 1,
				want:         []string{"libraries[0].name"},
			},
			{
				name: "a library root whose type is not one this server has",
				mutate: func(c *config.Config) {
					c.Libraries = []config.Library{{Name: "Music", Type: "music", Path: "/media/music"}}
				},
				wantProblems: 1,
				want:         []string{"libraries[0].type", "music", "movie, series"},
			},
			{
				name: "a library root with no path",
				mutate: func(c *config.Config) {
					c.Libraries = []config.Library{movieRoot("Films", "")}
				},
				wantProblems: 1,
				want:         []string{"libraries[0].path"},
			},
			{
				name: "a relative library path, which resolves against a directory nobody can see",
				mutate: func(c *config.Config) {
					c.Libraries = []config.Library{movieRoot("Films", "media/films")}
				},
				wantProblems: 1,
				want:         []string{"libraries[0].path", "must be absolute"},
			},
			{
				name: "two roots pointing at the same directory",
				mutate: func(c *config.Config) {
					c.Libraries = []config.Library{
						movieRoot("Films", "/media/films"),
						movieRoot("More films", "/media/films"),
					}
				},
				wantProblems: 1,
				// The report names both ends of the collision, because a duplicate
				// is only actionable if you know what it duplicates.
				want:     []string{"libraries[1].path", "/media/films", "libraries[0]"},
				unwanted: []string{"libraries[1].name"},
			},
			{
				name: "two roots the scan report would call the same thing",
				mutate: func(c *config.Config) {
					c.Libraries = []config.Library{
						movieRoot("Films", "/media/films"),
						movieRoot("Films", "/media/more-films"),
					}
				},
				wantProblems: 1,
				want:         []string{"libraries[1].name", "libraries[0]"},
				unwanted:     []string{"libraries[1].path"},
			},
			{
				name:         "exactly the largest supported number of roots is accepted",
				mutate:       func(c *config.Config) { c.Libraries = manyRoots(64) },
				wantProblems: 0,
			},
			{
				name:   "one root more than the scan request can name",
				mutate: func(c *config.Config) { c.Libraries = manyRoots(65) },
				// Only the count is wrong: all 65 roots are individually valid, so
				// a second problem here would mean a rule misfiring at scale.
				wantProblems: 1,
				want:         []string{"libraries", "65", "64"},
			},
			{
				name: "a numbering override on a movie root, which has no series to name one for",
				mutate: func(c *config.Config) {
					root := movieRoot("Films", "/media/films")
					root.NumberingOverrides = []config.SeriesNumberingOverride{
						{Series: "Some Show", Mode: library.NumberingAbsolute},
					}
					c.Libraries = []config.Library{root}
				},
				wantProblems: 1,
				want:         []string{"libraries[0].numberingOverrides", "movie"},
			},
			{
				name: "bare season folders on a movie root, which has no season folders to read",
				mutate: func(c *config.Config) {
					root := movieRoot("Films", "/media/films")
					root.BareSeasonFolders = true
					c.Libraries = []config.Library{root}
				},
				wantProblems: 1,
				want:         []string{"libraries[0].bareSeasonFolders", "movie"},
			},
			{
				name: "bare season folders on a series root",
				mutate: func(c *config.Config) {
					root := seriesRoot("Shows", "/media/shows")
					root.BareSeasonFolders = true
					c.Libraries = []config.Library{root}
				},
				wantProblems: 0,
			},
			{
				name: "a numbering override with no series name",
				mutate: func(c *config.Config) {
					root := seriesRoot("Shows", "/media/shows")
					root.NumberingOverrides = []config.SeriesNumberingOverride{
						{Series: "", Mode: library.NumberingAbsolute},
					}
					c.Libraries = []config.Library{root}
				},
				wantProblems: 1,
				want:         []string{"libraries[0].numberingOverrides[0].series"},
			},
			{
				name: "a numbering override whose series name contains a path separator",
				mutate: func(c *config.Config) {
					root := seriesRoot("Shows", "/media/shows")
					root.NumberingOverrides = []config.SeriesNumberingOverride{
						{Series: "Some Show/Specials", Mode: library.NumberingAbsolute},
					}
					c.Libraries = []config.Library{root}
				},
				// The scanner's lookup key is a single path segment (strings.Cut on
				// "/"), so a series name containing one can never match a real
				// folder — the same silent-no-match #308 exists to catch here
				// rather than at scan time.
				wantProblems: 1,
				want:         []string{"libraries[0].numberingOverrides[0].series", "Some Show/Specials"},
			},
			{
				name: "a numbering override whose series name has leading or trailing whitespace",
				mutate: func(c *config.Config) {
					root := seriesRoot("Shows", "/media/shows")
					root.NumberingOverrides = []config.SeriesNumberingOverride{
						{Series: " Some Show ", Mode: library.NumberingAbsolute},
					}
					c.Libraries = []config.Library{root}
				},
				// The scanner compares the configured name literally against the
				// raw, uncleaned folder segment it walked, so padding this entry
				// can never match a folder typed without the same padding.
				wantProblems: 1,
				want:         []string{"libraries[0].numberingOverrides[0].series", "Some Show"},
			},
			{
				name: "two numbering overrides naming the same series",
				mutate: func(c *config.Config) {
					root := seriesRoot("Shows", "/media/shows")
					root.NumberingOverrides = []config.SeriesNumberingOverride{
						{Series: "Some Show", Mode: library.NumberingAbsolute},
						{Series: "Some Show", Mode: library.NumberingSeasonRelative},
					}
					c.Libraries = []config.Library{root}
				},
				wantProblems: 1,
				want: []string{
					"libraries[0].numberingOverrides[1].series", "Some Show",
					"libraries[0].numberingOverrides[0]",
				},
			},
			{
				name: "a numbering override with neither a mode nor a season, so it forces nothing",
				mutate: func(c *config.Config) {
					root := seriesRoot("Shows", "/media/shows")
					root.NumberingOverrides = []config.SeriesNumberingOverride{{Series: "Some Show"}}
					c.Libraries = []config.Library{root}
				},
				wantProblems: 1,
				want:         []string{"libraries[0].numberingOverrides[0]", "Some Show"},
			},
			{
				name: "a numbering override whose series-level mode is not a resolved reading",
				mutate: func(c *config.Config) {
					root := seriesRoot("Shows", "/media/shows")
					root.NumberingOverrides = []config.SeriesNumberingOverride{
						{Series: "Some Show", Mode: library.NumberingAmbiguous},
					}
					c.Libraries = []config.Library{root}
				},
				wantProblems: 1,
				want: []string{
					"libraries[0].numberingOverrides[0].mode", "ambiguous",
					"season-relative, absolute",
				},
			},
			{
				name: "a negative season number, which no season folder can carry",
				mutate: func(c *config.Config) {
					root := seriesRoot("Shows", "/media/shows")
					root.NumberingOverrides = []config.SeriesNumberingOverride{{
						Series:  "Some Show",
						Seasons: []config.SeasonNumberingOverride{{Number: -1, Mode: library.NumberingAbsolute}},
					}}
					c.Libraries = []config.Library{root}
				},
				wantProblems: 1,
				want:         []string{"libraries[0].numberingOverrides[0].seasons[0].number"},
			},
			{
				name: "two season overrides naming the same season number",
				mutate: func(c *config.Config) {
					root := seriesRoot("Shows", "/media/shows")
					root.NumberingOverrides = []config.SeriesNumberingOverride{{
						Series: "Some Show",
						Seasons: []config.SeasonNumberingOverride{
							{Number: 2, Mode: library.NumberingAbsolute},
							{Number: 2, Mode: library.NumberingSeasonRelative},
						},
					}}
					c.Libraries = []config.Library{root}
				},
				wantProblems: 1,
				want: []string{
					"libraries[0].numberingOverrides[0].seasons[1].number", "2",
					"libraries[0].numberingOverrides[0].seasons[0]",
				},
			},
			{
				name: "a season override with no mode, which has nothing to force",
				mutate: func(c *config.Config) {
					root := seriesRoot("Shows", "/media/shows")
					root.NumberingOverrides = []config.SeriesNumberingOverride{{
						Series:  "Some Show",
						Seasons: []config.SeasonNumberingOverride{{Number: 2}},
					}}
					c.Libraries = []config.Library{root}
				},
				wantProblems: 1,
				want:         []string{"libraries[0].numberingOverrides[0].seasons[0].mode"},
			},
			{
				name: "a season override forcing ambiguous, which is a detection result and not a reading",
				mutate: func(c *config.Config) {
					root := seriesRoot("Shows", "/media/shows")
					root.NumberingOverrides = []config.SeriesNumberingOverride{{
						Series: "Some Show",
						Seasons: []config.SeasonNumberingOverride{
							{Number: 2, Mode: library.NumberingAmbiguous},
						},
					}}
					c.Libraries = []config.Library{root}
				},
				wantProblems: 1,
				want: []string{
					"libraries[0].numberingOverrides[0].seasons[0].mode", "ambiguous",
					"season-relative, absolute",
				},
			},
			{
				name: "one series name overridden in two roots, and one season number in two series " +
					"of one root — neither is a duplicate",
				mutate: func(c *config.Config) {
					// A season number is unique within a series and a series
					// folder within a root, and no further than that: two
					// households' worth of shows can each have a "Season 2", and
					// two roots can each hold a folder called "Some Show". Both
					// duplicate checks are therefore scoped — one map per root,
					// one per series entry — and hoisting either out of its loop
					// would reject a configuration that is fine, which no
					// rejection case above would notice.
					first := seriesRoot("Shows", "/media/shows")
					first.NumberingOverrides = []config.SeriesNumberingOverride{
						{
							Series: "Some Show",
							Seasons: []config.SeasonNumberingOverride{
								{Number: 2, Mode: library.NumberingAbsolute},
							},
						},
						{
							Series: "Another Show",
							Seasons: []config.SeasonNumberingOverride{
								{Number: 2, Mode: library.NumberingSeasonRelative},
							},
						},
					}
					second := seriesRoot("More Shows", "/media/more-shows")
					second.NumberingOverrides = []config.SeriesNumberingOverride{
						{Series: "Some Show", Mode: library.NumberingSeasonRelative},
					}
					c.Libraries = []config.Library{first, second}
				},
				wantProblems: 0,
			},
			{
				name: "a well-formed series-wide default, a well-formed season override, and season " +
					"zero for specials — all accepted at once",
				mutate: func(c *config.Config) {
					root := seriesRoot("Shows", "/media/shows")
					root.NumberingOverrides = []config.SeriesNumberingOverride{{
						Series: "Some Show",
						Mode:   library.NumberingAbsolute,
						Seasons: []config.SeasonNumberingOverride{
							{Number: 0, Mode: library.NumberingSeasonRelative},
							{Number: 3, Mode: library.NumberingSeasonRelative},
						},
					}}
					c.Libraries = []config.Library{root}
				},
				wantProblems: 0,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the number of problems in the joined error and
				// the substrings naming the setting at fault.
				t.Parallel()

				cfg := config.Defaults()
				tc.mutate(&cfg)

				err := cfg.Validate()
				if tc.wantProblems == 0 {
					if err != nil {
						t.Fatalf("Validate() = %v, want nil", err)
					}
					return
				}
				if err == nil {
					t.Fatal("Validate() = nil, want a problem reported")
				}

				if got := problemCount(t, err); got != tc.wantProblems {
					t.Errorf("Validate() reported %d problem(s), want %d: %v", got, tc.wantProblems, err)
				}
				for _, want := range tc.want {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("Validate() = %v, want it to mention %q", err, want)
					}
				}
				for _, unwanted := range tc.unwanted {
					if strings.Contains(err.Error(), unwanted) {
						t.Errorf("Validate() = %v, want it not to mention %q — pointing at a "+
							"setting that is fine sends the reader to fix the wrong thing", err, unwanted)
					}
				}
			})
		}
	})

	t.Run("Validate reports every problem at once", func(t *testing.T) {
		// Attributes checked: the number of problems in the joined error, and that
		// all seven expected substrings appear in the single returned error.
		t.Parallel()

		// This configuration is edited through an add-on form and read back on a
		// machine somebody has to SSH into. A validator that stopped at the first
		// problem would turn five typos into five restarts, so the guarantee worth
		// pinning is that one run surfaces all of them.
		cfg := config.Defaults()
		cfg.HTTP.Addr = ""
		cfg.Log.Format = "xml"
		cfg.Scan.Extensions = []string{"mp4"}
		cfg.Scan.Schedule = "25:00"
		cfg.Libraries = []config.Library{
			movieRoot("", "relative/path"),
			{Name: "Shows", Type: "documentary", Path: "/media/shows"},
		}

		err := cfg.Validate()
		if err == nil {
			t.Fatal("Validate() = nil, want several problems reported")
		}

		want := []string{
			"http.addr",
			"log.format",
			"scan.extensions[0]",
			"scan.schedule",
			"libraries[0].name",
			"libraries[0].path",
			"libraries[1].type",
		}
		if got := problemCount(t, err); got != len(want) {
			t.Errorf("Validate() reported %d problem(s), want %d — every problem has to reach "+
				"the operator in one restart: %v", got, len(want), err)
		}
		for _, w := range want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("Validate() = %v, want it to mention %q", err, w)
			}
		}

		// errors.Join's rendering is one problem per line; a reader on the console
		// gets a list rather than a run-on sentence.
		if got := len(strings.Split(strings.TrimSpace(err.Error()), "\n")); got != len(want) {
			t.Errorf("the joined error renders on %d line(s), want %d", got, len(want))
		}
		if errors.Unwrap(err) != nil {
			t.Error("errors.Unwrap returned a single error; a joined error unwraps to a slice, " +
				"and code that assumes otherwise would see only one problem")
		}
	})

	t.Run("the contract's cap on a signed URL's life is an hour", func(t *testing.T) {
		// Attributes checked: streaming.MaxLifetime against the literal the
		// contract states.
		t.Parallel()

		// The lifetime rows above are written against streaming.MaxLifetime
		// rather than against a number, so that config and streaming can never
		// disagree about where the boundary is. That symbolic form has one gap
		// this closes: widening MaxLifetime would silently widen what this
		// package accepts, with every one of those rows still passing. The
		// contract says a server "must not extend it beyond an hour", so the
		// hour is pinned once, here, as the policy it is.
		if got, want := streaming.MaxLifetime, time.Hour; got != want {
			t.Errorf("streaming.MaxLifetime = %s, want %s — this server runs on plain HTTP per "+
				"ADR 0006, so the cap is the window an observed URL keeps working, and the "+
				"contract states it as an hour", got, want)
		}
	})
}

// TestScanDailyAt checks the daily time Scan.DailyAt reads out of
// Scan.Schedule, and that "off", the empty string and a value it cannot parse
// turn the scheduled scan off (#44). See the file header, scenario 18.
func TestScanDailyAt(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		// name is the subtest's name.
		name string
		// value is Scan.Schedule.
		value string
		// want is the Daily DailyAt must return when wantOn is true.
		want schedule.Daily
		// wantOn is DailyAt's second result.
		wantOn bool
	}{
		{name: "the nightly default", value: "03:00", want: schedule.Daily{Hour: 3, Minute: 0}, wantOn: true},
		{name: "a configured time", value: "04:30", want: schedule.Daily{Hour: 4, Minute: 30}, wantOn: true},
		{name: "a one-digit hour", value: "4:30", want: schedule.Daily{Hour: 4, Minute: 30}, wantOn: true},
		{name: "midnight", value: "00:00", want: schedule.Daily{Hour: 0, Minute: 0}, wantOn: true},
		{name: "off", value: "off", wantOn: false},
		{name: "the empty string", value: "", wantOn: false},
		// Validate refuses this before DailyAt is ever reached; DailyAt reports
		// what it cannot parse as off rather than a zero Daily that would fire
		// at midnight.
		{name: "an unparseable time, hour 25", value: "25:00", wantOn: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: both results of DailyAt.
			t.Parallel()

			got, on := config.Scan{Schedule: tc.value}.DailyAt()
			if on != tc.wantOn {
				t.Fatalf("Scan{Schedule: %q}.DailyAt() reports %t, want %t", tc.value, on, tc.wantOn)
			}
			if on && got != tc.want {
				t.Errorf("Scan{Schedule: %q}.DailyAt() = %+v, want %+v", tc.value, got, tc.want)
			}
		})
	}
}

// prefixStrings renders each prefix with its String method, so a list of
// netip.Prefix compares as one readable string.
func prefixStrings[P fmt.Stringer](prefixes []P) string {
	rendered := make([]string, len(prefixes))
	for i, p := range prefixes {
		rendered[i] = p.String()
	}
	return strings.Join(rendered, ",")
}

// TestTrustedProxies checks the trusted-proxy setting's default and the
// prefixes it resolves to (issue #85). See the file header, scenarios 11 and
// 12; Validate's rows for it are in scenario 7.
func TestTrustedProxies(t *testing.T) {
	t.Parallel()

	t.Run("the defaults trust no proxy", func(t *testing.T) {
		// Attributes checked: HTTP.TrustedProxies and the length of
		// HTTP.TrustedProxyPrefixes() on Defaults().
		t.Parallel()

		// A default proxy would be an address whose X-Forwarded-For the server
		// believes on a LAN where nobody configured one — any caller there could
		// then pick the address it is rate limited and bound as.
		cfg := config.Defaults()
		if got := cfg.HTTP.TrustedProxies; len(got) != 0 {
			t.Errorf("HTTP.TrustedProxies = %v, want none", got)
		}
		if got := cfg.HTTP.TrustedProxyPrefixes(); len(got) != 0 {
			t.Errorf("HTTP.TrustedProxyPrefixes() = %v, want none", got)
		}
	})

	t.Run("TrustedProxyPrefixes turns each entry into the prefix it names", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name    string
			entries []string
			// want is the String() of every returned prefix, comma-joined.
			want string
		}{
			{
				// A proxy's own address is a prefix holding that address alone,
				// so a neighbour on the same network is not trusted with it.
				name:    "a bare IPv4 address is a /32",
				entries: []string{"172.30.32.1"},
				want:    "172.30.32.1/32",
			},
			{
				name:    "a bare IPv6 address is a /128",
				entries: []string{"fd00::1"},
				want:    "fd00::1/128",
			},
			{
				name:    "a canonical IPv4 network is kept as written",
				entries: []string{"172.30.32.0/23"},
				want:    "172.30.32.0/23",
			},
			{
				// Written the way an operator copies it off a router's status
				// page: the router's own address with its mask. Masked, so a
				// comparison against the network's addresses is what it says.
				name:    "an IPv4 network written with host bits set is masked",
				entries: []string{"172.30.33.9/23"},
				want:    "172.30.32.0/23",
			},
			{
				name:    "an IPv6 network written with host bits set is masked",
				entries: []string{"2001:db8:1::5/48"},
				want:    "2001:db8:1::/48",
			},
			{
				name:    "several entries keep their order",
				entries: []string{"fd00::/8", "10.0.0.7", "172.30.32.0/23"},
				want:    "fd00::/8,10.0.0.7/32,172.30.32.0/23",
			},
			{
				// internal/api decides trust on the unmapped peer, and an IPv6
				// prefix never contains an IPv4 address: kept as written, this
				// entry would trust nothing.
				name:    "a bare IPv4-mapped address is its IPv4 /32",
				entries: []string{"::ffff:172.30.32.2"},
				want:    "172.30.32.2/32",
			},
			{
				// 119 - 96 = 23: the mapped bits past the ::ffff marker.
				name:    "an IPv4-mapped network is its IPv4 network, 96 bits shorter",
				entries: []string{"::ffff:172.30.32.0/119"},
				want:    "172.30.32.0/23",
			},
			{
				name:    "an IPv4-mapped network with host bits set is masked after unmapping",
				entries: []string{"::ffff:172.30.33.9/119"},
				want:    "172.30.32.0/23",
			},
			{
				name:    "a mapped /128 is an IPv4 /32",
				entries: []string{"::ffff:172.30.32.2/128"},
				want:    "172.30.32.2/32",
			},
			{
				// The shortest mapped prefix accepted: the ::ffff marker alone,
				// which is every IPv4 address.
				name:    "a mapped /96 is the whole IPv4 space",
				entries: []string{"::ffff:0.0.0.0/96"},
				want:    "0.0.0.0/0",
			},
			{
				name:    "nil is no prefix",
				entries: nil,
				want:    "",
			},
			{
				name:    "an empty list is no prefix",
				entries: []string{},
				want:    "",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the number of prefixes TrustedProxyPrefixes
				// returns, and the String() of each, in order.
				t.Parallel()

				h := config.HTTP{TrustedProxies: tc.entries}
				got := h.TrustedProxyPrefixes()
				if wantLen := len(tc.entries); len(got) != wantLen {
					t.Errorf("TrustedProxyPrefixes() for %q returned %d prefixes, want %d",
						tc.entries, len(got), wantLen)
				}
				if rendered := prefixStrings(got); rendered != tc.want {
					t.Errorf("TrustedProxyPrefixes() for %q = [%s], want [%s]",
						tc.entries, rendered, tc.want)
				}
			})
		}
	})
}

// TestTrustedHops checks the trusted-hop setting's default and the prefixes it
// resolves to (issue #765). See the file header, scenarios 13 and 14;
// Validate's rows for it are in scenario 7.
func TestTrustedHops(t *testing.T) {
	t.Parallel()

	t.Run("the defaults skip no hop", func(t *testing.T) {
		// Attributes checked: HTTP.TrustedHops and the length of
		// HTTP.TrustedHopPrefixes() on Defaults().
		t.Parallel()

		cfg := config.Defaults()
		if got := cfg.HTTP.TrustedHops; len(got) != 0 {
			t.Errorf("HTTP.TrustedHops = %v, want none", got)
		}
		if got := cfg.HTTP.TrustedHopPrefixes(); len(got) != 0 {
			t.Errorf("HTTP.TrustedHopPrefixes() = %v, want none", got)
		}
	})

	t.Run("TrustedHopPrefixes parses entries as TrustedProxyPrefixes does", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name    string
			entries []string
			// want is the String() of every returned prefix, comma-joined.
			want string
		}{
			{
				name:    "a bare address is a single-address prefix, in order with a network",
				entries: []string{"172.30.32.1", "fd00::/8"},
				want:    "172.30.32.1/32,fd00::/8",
			},
			{
				name:    "a network with host bits set is masked",
				entries: []string{"172.30.33.9/23"},
				want:    "172.30.32.0/23",
			},
			{
				name:    "an IPv4-mapped address is its IPv4 /32",
				entries: []string{"::ffff:172.30.32.1"},
				want:    "172.30.32.1/32",
			},
			{
				name:    "nil is no prefix",
				entries: nil,
				want:    "",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the number of prefixes TrustedHopPrefixes
				// returns, and the String() of each, in order.
				t.Parallel()

				// TrustedProxies is set to something else so a hop list read from
				// the proxy field instead fails the row.
				h := config.HTTP{TrustedHops: tc.entries, TrustedProxies: []string{"10.9.9.9"}}
				got := h.TrustedHopPrefixes()
				if wantLen := len(tc.entries); len(got) != wantLen {
					t.Errorf("TrustedHopPrefixes() for %q returned %d prefixes, want %d",
						tc.entries, len(got), wantLen)
				}
				if rendered := prefixStrings(got); rendered != tc.want {
					t.Errorf("TrustedHopPrefixes() for %q = [%s], want [%s]",
						tc.entries, rendered, tc.want)
				}
			})
		}
	})
}

// TestIdentityProxies checks the identity-proxy setting's default and the
// prefixes it resolves to (issue #1584). See the file header, scenarios 16 and
// 17; Validate's rows for it are in scenario 7.
func TestIdentityProxies(t *testing.T) {
	t.Parallel()

	t.Run("the defaults believe no identity", func(t *testing.T) {
		// Attributes checked: HTTP.IdentityProxies and the length of
		// HTTP.IdentityProxyPrefixes() on Defaults().
		t.Parallel()

		// A default identity proxy would be an address whose X-Remote-User-Id
		// the server believes on a LAN where nobody configured one — any caller
		// arriving from it could name itself any Home Assistant user.
		cfg := config.Defaults()
		if got := cfg.HTTP.IdentityProxies; len(got) != 0 {
			t.Errorf("HTTP.IdentityProxies = %v, want none", got)
		}
		if got := cfg.HTTP.IdentityProxyPrefixes(); len(got) != 0 {
			t.Errorf("HTTP.IdentityProxyPrefixes() = %v, want none", got)
		}
	})

	t.Run("IdentityProxyPrefixes parses entries as TrustedProxyPrefixes does", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name    string
			entries []string
			// want is the String() of every returned prefix, comma-joined.
			want string
		}{
			{
				name:    "a bare IPv4 address is a /32, in order with a network",
				entries: []string{"172.30.32.2", "fd00::/8"},
				want:    "172.30.32.2/32,fd00::/8",
			},
			{
				name:    "a bare IPv6 address is a /128",
				entries: []string{"fd00::1"},
				want:    "fd00::1/128",
			},
			{
				name:    "a network with host bits set is masked",
				entries: []string{"172.30.33.9/23"},
				want:    "172.30.32.0/23",
			},
			{
				name:    "an IPv4-mapped address is its IPv4 /32",
				entries: []string{"::ffff:172.30.32.2"},
				want:    "172.30.32.2/32",
			},
			{
				name:    "an IPv4-mapped network is its IPv4 network, 96 bits shorter",
				entries: []string{"::ffff:172.30.32.0/119"},
				want:    "172.30.32.0/23",
			},
			{
				name:    "nil is no prefix",
				entries: nil,
				want:    "",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the number of prefixes IdentityProxyPrefixes
				// returns, and the String() of each, in order.
				t.Parallel()

				// The other two lists are set to something else so an identity
				// list read from either of their fields instead fails the row.
				h := config.HTTP{
					IdentityProxies: tc.entries,
					TrustedProxies:  []string{"10.9.9.9"},
					TrustedHops:     []string{"10.8.8.8"},
				}
				got := h.IdentityProxyPrefixes()
				if wantLen := len(tc.entries); len(got) != wantLen {
					t.Errorf("IdentityProxyPrefixes() for %q returned %d prefixes, want %d",
						tc.entries, len(got), wantLen)
				}
				if rendered := prefixStrings(got); rendered != tc.want {
					t.Errorf("IdentityProxyPrefixes() for %q = [%s], want [%s]",
						tc.entries, rendered, tc.want)
				}
			})
		}
	})
}
