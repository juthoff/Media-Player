// Tests for warnAboutConfiguration, the boot-time report on settings that are
// legal, that the server will happily run on, and that a household probably did
// not mean or should know the cost of.
//
// Placement note: this file is `package main`, which is forced rather than
// chosen — a main package cannot be imported, so an external test package in
// this directory could reach none of these functions. main_test.go records the
// same constraint for run.
//
// Every scenario asserts on what reached the log and, where a credential or a
// mount layout is involved, on what did not. That second half is the point of
// several of them: this function is the one thing in the boot path that renders
// configuration into a line an add-on keeps, so "the admin token is not in the
// log" and "the library path is not in the log" are guarantees rather than
// stylistic preferences.
//
// A file of its own, numbered from 1 rather than continuing main_test.go's
// sequence, for the reason umask_test.go and withoutpath_test.go already give:
// the subject decides the sequence, and this is a subject of its own.
//
// Scenarios:
//  1. an unset admin token is reported with the consequence spelled out —
//     checks: the warning text and that it names what stops working (approval
//     and pairing), and that the shorter-than-recommended warning was not the
//     one issued
//  2. an admin token shorter than the recommendation is reported with the
//     recommendation but not its own length — checks: the warning text, its
//     recommended attribute, that no bytes attribute is present, and that the
//     token itself appears nowhere in the log
//  3. an admin token of exactly minAdminTokenBytes is reported as nothing —
//     checks: that neither admin-token warning appears, on the boundary value
//  4. no library roots at all is reported — checks: the warning text
//  5. a readable directory root is reported as nothing — checks: that no
//     library warning was issued for a root that is exactly what it should be
//  6. a library root that is not there is named rather than pathed — checks: the
//     warning text, its library attribute, that the errno survived into the
//     error attribute, and that the root's own path is nowhere in the log
//  7. a library root that is a file rather than a directory says so — checks:
//     the warning text, its library attribute, and that the unreadable warning
//     was not the one issued
//  8. every configured root is examined, not only the first — checks: that one
//     good, one missing and one non-directory root each produce exactly the line
//     they should, named by library
//  9. the per-address-group connection cap is reported when it is zero, at or
//     above the total, or at or below the per-address cap, and not when the cap
//     it would be compared against is disabled — checks: that exactly the
//     expected group warning, or none, reached the log
//  10. a stream lifetime raised above the default is reported with the replay
//     consequence — checks: the warning text, that it says revoking a device
//     does not withdraw an issued URL but rotating the signing key does, and its
//     lifetime and default attributes
//  11. a stream lifetime at or below the default is reported as nothing —
//     checks: that no stream-lifetime warning appears for an unset lifetime, for
//     exactly streaming.DefaultLifetime, and for a lowered one
//  12. ffprobe and ffmpeg left running as root are reported (#717) — through
//     warnAboutChildIdentity, which takes the effective uid and GOOS as
//     parameters: checks that a WARN line naming runtime.childUid, and only
//     that line, is logged for euid 0 on linux with no child identity, and
//     that nothing is logged with a child identity, for a non-root euid, or
//     off linux
//  13. a memory limit set but below minPlausibleMemoryLimitMiB is reported
//     (#273), and an unset one or one at or above the threshold is not —
//     checks: the warning text and its limitMiB and recommendedMinMiB
//     attributes for 1 and 63 MiB, and that no limitMiB attribute appears for
//     0, 64 and 512 MiB
//  14. an allowed host under a public top-level domain is reported, one line
//     per such entry — through warnAboutAllowedHosts: checks the whole warning
//     text and its host attribute for each of two public names, that the
//     entries under a private label, a LAN-only zone, a single label and an
//     address draw no line, and that every zone the text recommends is one the
//     warning stays quiet about
//
// Out of scope:
//   - The signing key, which used to be reported here and now belongs to
//     resolveSigningKey — the function that also provisions it. signingkey_test.go
//     owns those scenarios.
//   - An os.Stat failure that is not an *fs.PathError, which is the implicit
//     other half of the unwrap in the unreadable-root branch. os.Stat's
//     documented error type is *fs.PathError on every path, so no staging
//     reaches it and there is no statement behind it to reach.
package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/config"
	"github.com/juthoff/Media-Player/server/internal/hostname"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// warningLogger returns a logger writing into a buffer the caller reads back.
//
// At warn level and no lower: every record this function emits is a warning, so
// a handler that also kept info would only make an assertion about absence
// weaker by giving it more text to be accidentally satisfied by.
//
// A plain bytes.Buffer rather than main_test.go's syncBuffer, because
// warnAboutConfiguration logs from the goroutine that called it and starts none
// of its own. There is no second writer to race with.
func warningLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	handler := slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})
	return slog.New(handler), &buf
}

// warnConfig builds a configuration carrying admin token and roots and nothing
// else that this function looks at.
//
// It starts from config.Defaults so that a field warnAboutConfiguration grows an
// opinion about later is populated the way a real boot would populate it, rather
// than left at a zero value no configuration can actually produce.
func warnConfig(token string, libraries ...config.Library) config.Config {
	cfg := config.Defaults()
	cfg.Admin.Token = config.Secret(token)
	cfg.Libraries = libraries
	return cfg
}

// usableAdminToken is long enough that scenarios about the roots are not also
// quietly asserting about the token. It is exactly minAdminTokenBytes, which
// makes it scenario 3's boundary value as well.
var usableAdminToken = strings.Repeat("a", minAdminTokenBytes)

// TestWarnAboutConfiguration covers what the server says at boot about a
// configuration it will run on regardless. See the file header for the scenario
// list.
func TestWarnAboutConfiguration(t *testing.T) {
	t.Parallel()

	t.Run("an unset admin token is reported with the consequence spelled out", func(t *testing.T) {
		// Attributes checked: the warning text, that it names the consequence,
		// and that the too-short warning was not the one issued.
		t.Parallel()

		logger, logged := warningLogger()

		warnAboutConfiguration(t.Context(), logger, warnConfig(""))

		got := logged.String()
		// The consequence rather than the setting name is what an operator can
		// act on: somebody who reads "no admin token" and shrugs will not connect
		// it to a device that cannot be approved half an hour later.
		for _, want := range []string{"no admin token is configured", "nothing can pair"} {
			if !strings.Contains(got, want) {
				t.Errorf("the log is %s, want it to mention %q", got, want)
			}
		}
		if unwanted := "shorter than recommended"; strings.Contains(got, unwanted) {
			t.Errorf("the log is %s, want no %q line: an unset token is a different problem from a "+
				"weak one and the instruction for it is different", got, unwanted)
		}
	})

	t.Run("an admin token shorter than the recommendation is reported without its own length", func(t *testing.T) {
		// Attributes checked: the warning text, its recommended attribute, that
		// no bytes attribute is present, and that the token is nowhere in the log.
		t.Parallel()

		// The value shares no substring with the warning that reports it, which
		// is what makes the redaction assertion below mean anything: a token of
		// "short" would be "found" inside "shorter than recommended" and the
		// check would pass on a server that had logged the credential in full.
		const token = "zu-kurz-zum-genehmigen"
		logger, logged := warningLogger()

		warnAboutConfiguration(t.Context(), logger, warnConfig(token))

		got := logged.String()
		wants := []string{
			"shorter than recommended",
			"recommended=" + strconv.Itoa(minAdminTokenBytes),
		}
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("the log is %s, want it to mention %q", got, want)
			}
		}
		// Unlike the recommendation, which is a fixed constant, the token's own
		// length is a fact about a credential still accepted for every admin
		// request — narrowing an online guess for anyone who can read the log —
		// so it must not appear even as a number.
		if unwanted := "bytes="; strings.Contains(got, unwanted) {
			t.Errorf("the log is %s, want no %q attribute: the configured token's own length must not "+
				"be disclosed while the token is still accepted", got, unwanted)
		}
		// The token itself must appear nowhere either: a warning about a weak
		// credential must not be the thing that publishes it.
		if strings.Contains(got, token) {
			t.Error("the log contains the configured admin token; a warning about a weak credential " +
				"must not be the thing that publishes it")
		}
	})

	t.Run("an admin token of exactly the recommended length is reported as nothing", func(t *testing.T) {
		// Attributes checked: that neither admin-token warning appears, at the
		// boundary the comparison is written against.
		t.Parallel()

		// minAdminTokenBytes exactly. The comparison is `<`, so this is the first
		// value that must pass and the one an off-by-one would fail.
		logger, logged := warningLogger()

		warnAboutConfiguration(t.Context(), logger, warnConfig(usableAdminToken))

		got := logged.String()
		for _, unwanted := range []string{"no admin token is configured", "shorter than recommended"} {
			if strings.Contains(got, unwanted) {
				t.Errorf("the log is %s, want no %q line for a token of exactly %d bytes",
					got, unwanted, minAdminTokenBytes)
			}
		}
	})

	t.Run("no library roots at all is reported", func(t *testing.T) {
		// Attributes checked: the warning text.
		t.Parallel()

		logger, logged := warningLogger()

		warnAboutConfiguration(t.Context(), logger, warnConfig(usableAdminToken))

		if want := "no library roots are configured"; !strings.Contains(logged.String(), want) {
			t.Errorf("the log is %s, want it to mention %q", logged.String(), want)
		}
	})

	t.Run("a readable directory root is reported as nothing", func(t *testing.T) {
		// Attributes checked: that no library warning at all was issued for a
		// root that is exactly what a root should be.
		t.Parallel()

		root := t.TempDir()
		logger, logged := warningLogger()
		cfg := warnConfig(usableAdminToken, config.Library{
			Name: "Filme",
			Type: library.TypeMovie,
			Path: root,
		})
		// A child identity, as the add-on configures: warnAboutConfiguration
		// reads the real os.Geteuid() and runtime.GOOS, so without one this
		// "nothing at all" assertion would fail for a test run as root on
		// linux, which scenario 12's warning rightly addresses.
		cfg.Runtime.ChildUID, cfg.Runtime.ChildGID = 2001, 2001

		warnAboutConfiguration(t.Context(), logger, cfg)

		if got := logged.String(); got != "" {
			t.Errorf("the log is %s, want nothing: a configuration with a usable token and a "+
				"readable directory root has nothing worth telling a household about", got)
		}
	})

	t.Run("a library root that is not there is named rather than pathed", func(t *testing.T) {
		// Attributes checked: the warning text, its library attribute, that the
		// errno reached the error attribute, and that the path did not.
		t.Parallel()

		// A missing mount is the common case this branch exists for — a NAS that
		// has not come back yet — so it is also the case that would put the whole
		// mount layout into the add-on log on every boot if the *fs.PathError
		// were logged as it arrives. The name is what identifies the root in the
		// add-on's own configuration form anyway.
		missing := filepath.Join(t.TempDir(), "nicht-gemountet")
		logger, logged := warningLogger()

		warnAboutConfiguration(t.Context(), logger, warnConfig(usableAdminToken, config.Library{
			Name: "Serien",
			Type: library.TypeSeries,
			Path: missing,
		}))

		got := logged.String()
		for _, want := range []string{"a configured library root is unreadable", "library=Serien"} {
			if !strings.Contains(got, want) {
				t.Errorf("the log is %s, want it to mention %q", got, want)
			}
		}
		// The unwrapped errno is what survives, and it is the half that says what
		// went wrong. Losing it would leave a line that names a root and nothing
		// else about it.
		if want := "no such file or directory"; !strings.Contains(got, want) {
			t.Errorf("the log is %s, want the unwrapped cause %q — the errno is what says whether "+
				"the mount is missing or merely unreadable", got, want)
		}
		if strings.Contains(got, missing) {
			t.Errorf("the log is %s, want it not to carry %s: os.Stat fails with an *fs.PathError "+
				"whose message embeds the absolute path, and logging it as it arrives would put the "+
				"mount layout in the add-on log on every boot with a missing mount", got, missing)
		}
	})

	t.Run("a library root that is a file rather than a directory says so", func(t *testing.T) {
		// Attributes checked: the warning text, its library attribute, and that
		// the unreadable warning was not the one issued.
		t.Parallel()

		// A path that resolves perfectly well and holds no library. os.Stat
		// succeeds, so this is a different branch from the one above and needs a
		// different sentence: "unreadable" would send an operator looking at
		// permissions on a file that is readable.
		file := filepath.Join(t.TempDir(), "filme.mp4")
		if err := os.WriteFile(file, []byte("not a library"), 0o600); err != nil {
			t.Fatalf("staging a file where a root should be: %v", err)
		}
		logger, logged := warningLogger()

		warnAboutConfiguration(t.Context(), logger, warnConfig(usableAdminToken, config.Library{
			Name: "Filme",
			Type: library.TypeMovie,
			Path: file,
		}))

		got := logged.String()
		for _, want := range []string{"a configured library root is not a directory", "library=Filme"} {
			if !strings.Contains(got, want) {
				t.Errorf("the log is %s, want it to mention %q", got, want)
			}
		}
		if unwanted := "is unreadable"; strings.Contains(got, unwanted) {
			t.Errorf("the log is %s, want no %q line: the stat succeeded, and reporting a "+
				"permission problem would send an operator to the wrong place", got, unwanted)
		}
	})

	t.Run("every configured root is examined, not only the first", func(t *testing.T) {
		// Attributes checked: one line per faulty root, each carrying its own
		// library attribute, and no line for the healthy one.
		t.Parallel()

		// The loop is the whole subject here. A household with three mounts and a
		// report that stopped at the first would be told about one problem per
		// restart, which is the same failure config.Validate's join exists to
		// avoid one layer up.
		good := t.TempDir()
		missing := filepath.Join(t.TempDir(), "weg")
		file := filepath.Join(t.TempDir(), "datei")
		if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
			t.Fatalf("staging a file where a root should be: %v", err)
		}

		logger, logged := warningLogger()

		warnAboutConfiguration(t.Context(), logger, warnConfig(usableAdminToken,
			config.Library{Name: "Gut", Type: library.TypeMovie, Path: good},
			config.Library{Name: "Fehlt", Type: library.TypeMovie, Path: missing},
			config.Library{Name: "Datei", Type: library.TypeSeries, Path: file},
		))

		got := logged.String()
		if want := "library=Fehlt"; !strings.Contains(got, want) {
			t.Errorf("the log is %s, want it to name %q — the second root is the one a loop that "+
				"stopped early would lose", got, want)
		}
		if want := "library=Datei"; !strings.Contains(got, want) {
			t.Errorf("the log is %s, want it to name %q — the third root is the one a loop that "+
				"stopped at the first fault would lose", got, want)
		}
		if unwanted := "library=Gut"; strings.Contains(got, unwanted) {
			t.Errorf("the log is %s, want no line for %q: a readable directory root is not worth "+
				"a warning, and one issued per root would drown the two that are", got, unwanted)
		}
		if got, want := strings.Count(got, "a configured library root"), 2; got != want {
			t.Errorf("the log carries %d library warnings, want %d — one per faulty root and none "+
				"for the healthy one", got, want)
		}
	})

	// groupWarnings are the three lines the per-address-group cap can draw,
	// listed together so each scenario below can assert that only its own fired.
	groupWarnings := []string{
		"no per-address-group connection cap is configured",
		"the per-address-group connection cap is not below the total",
		"the per-address-group connection cap is not above the per-address cap",
	}

	tests := []struct {
		name string
		// mutate adjusts the caps of an otherwise default configuration.
		mutate func(*config.Config)
		// want is the group warning expected, empty for none.
		want string
	}{
		{
			name:   "the default caps draw no group warning",
			mutate: func(*config.Config) {},
		},
		{
			name:   "a group cap of zero is reported",
			mutate: func(c *config.Config) { c.HTTP.MaxConnectionsPerAddressGroup = 0 },
			want:   groupWarnings[0],
		},
		{
			name: "a group cap at the total is reported",
			mutate: func(c *config.Config) {
				c.HTTP.MaxConnectionsPerAddressGroup = c.HTTP.MaxConnections
			},
			want: groupWarnings[1],
		},
		{
			name: "a group cap at the per-address cap is reported",
			mutate: func(c *config.Config) {
				c.HTTP.MaxConnectionsPerAddressGroup = c.HTTP.MaxConnectionsPerAddress
			},
			want: groupWarnings[2],
		},
		{
			// With no total cap there is nothing for the group cap to sit below,
			// so the at-or-above-the-total check must not fire on a zero total.
			name: "a group cap with no total cap draws no total warning",
			mutate: func(c *config.Config) {
				c.HTTP.MaxConnections = 0
			},
		},
		{
			// With no per-address cap a group cap of any size is the only
			// per-host bound there is, not one squeezed under another.
			name: "a group cap with no per-address cap draws no per-address warning",
			mutate: func(c *config.Config) {
				c.HTTP.MaxConnectionsPerAddress = 0
				c.HTTP.MaxConnectionsPerAddressGroup = 1
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: that exactly the expected group warning, or
			// none, reached the log.
			t.Parallel()

			cfg := warnConfig(usableAdminToken)
			tt.mutate(&cfg)
			logger, logged := warningLogger()

			warnAboutConfiguration(t.Context(), logger, cfg)

			got := logged.String()
			for _, line := range groupWarnings {
				if line == tt.want && !strings.Contains(got, line) {
					t.Errorf("the log is %s, want it to mention %q", got, line)
				}
				if line != tt.want && strings.Contains(got, line) {
					t.Errorf("the log is %s, want no %q line", got, line)
				}
			}
		})
	}

	t.Run("a stream lifetime raised above the default is reported with the replay consequence", func(t *testing.T) {
		// Attributes checked: the warning text, that it says revoking a device
		// does not withdraw an issued URL, and its lifetime and default attributes.
		t.Parallel()

		// An hour is the longest Validate accepts, so it is the most a household
		// can raise the window to and the case ADR 0006's trade-off weighs worst:
		// a URL seen once on plain HTTP replays for the whole of it.
		cfg := warnConfig(usableAdminToken)
		cfg.Streaming.Lifetime = time.Hour
		logger, logged := warningLogger()

		warnAboutConfiguration(t.Context(), logger, cfg)

		got := logged.String()
		if want := "stream URL lifetime is raised above the default"; !strings.Contains(got, want) {
			t.Errorf("the log is %s, want it to mention %q: a lifetime above the default widens the "+
				"replay window of every signed URL, and the boot log is the one place a household is told",
				got, want)
		}
		// Both halves: that revoking a device is no remedy, and that rotating
		// the key is — "cannot be revoked" alone would tell an operator there is
		// nothing to be done when there is.
		for _, want := range []string{"revoking a device does not withdraw one", "only rotating the signing key does"} {
			if !strings.Contains(got, want) {
				t.Errorf("the log is %s, want it to mention %q: the consequence an operator can weigh is that "+
					"an issued URL stays valid for the whole window, and what still closes it", got, want)
			}
		}
		// The values themselves, so the line says how far the window was raised
		// and from what, without the reader having to know the default by heart.
		for _, want := range []string{"lifetime=1h0m0s", "default=" + streaming.DefaultLifetime.String()} {
			if !strings.Contains(got, want) {
				t.Errorf("the log is %s, want it to carry the attribute %q", got, want)
			}
		}
	})

	lifetimes := []struct {
		name     string
		lifetime time.Duration
	}{
		// Zero is unset, which the streamer resolves to the default itself.
		{name: "an unset stream lifetime draws no lifetime warning", lifetime: 0},
		// The comparison is `>`, so the default itself is the last value that
		// must stay quiet and the one an off-by-one would report.
		{name: "a stream lifetime of exactly the default draws no lifetime warning", lifetime: streaming.DefaultLifetime},
		{name: "a lowered stream lifetime draws no lifetime warning", lifetime: time.Minute},
	}
	for _, tt := range lifetimes {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: that no stream-lifetime warning reached the log.
			t.Parallel()

			cfg := warnConfig(usableAdminToken)
			cfg.Streaming.Lifetime = tt.lifetime
			logger, logged := warningLogger()

			warnAboutConfiguration(t.Context(), logger, cfg)

			// This literal has to stay a substring of the raised-lifetime warning
			// in main.go: reword that line without it and every case here passes
			// without testing anything.
			if got, unwanted := logged.String(), "stream URL lifetime"; strings.Contains(got, unwanted) {
				t.Errorf("the log is %s, want no %q line for a lifetime of %s: a window no wider than the "+
					"default is the trade-off ADR 0006 already accepts, and warning about it would teach a "+
					"household to ignore the line that matters", got, unwanted, tt.lifetime)
			}
		})
	}

	memoryLimits := []struct {
		// name is the subtest's name.
		name string
		// limitMiB is the configured runtime.memoryLimitMiB.
		limitMiB int
		// wantWarning is whether the implausibly-low warning must appear.
		wantWarning bool
	}{
		// Zero is unset: debug.SetMemoryLimit is never called, so there is no
		// limit to be implausible about.
		{name: "an unset memory limit draws no memory-limit warning", limitMiB: 0},
		{name: "a memory limit of 1 MiB is reported", limitMiB: 1, wantWarning: true},
		// The comparison is `<`, so 63 is the last value that must warn and 64
		// the first that must stay quiet — the pair an off-by-one would split.
		{name: "a memory limit just below the threshold is reported", limitMiB: 63, wantWarning: true},
		{name: "a memory limit of exactly the threshold draws no memory-limit warning", limitMiB: 64},
		{name: "a typical memory limit draws no memory-limit warning", limitMiB: 512},
	}
	for _, tt := range memoryLimits {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the warning text and its limitMiB and
			// recommendedMinMiB attributes when it is due, and the absence of
			// any limitMiB attribute when it is not.
			t.Parallel()

			cfg := warnConfig(usableAdminToken)
			cfg.Runtime.MemoryLimitMiB = tt.limitMiB
			logger, logged := warningLogger()

			warnAboutConfiguration(t.Context(), logger, cfg)

			got := logged.String()
			if !tt.wantWarning {
				if unwanted := "limitMiB="; strings.Contains(got, unwanted) {
					t.Errorf("the log is %s, want no %q attribute for a limit of %d MiB", got, unwanted, tt.limitMiB)
				}
				return
			}
			// The literal 64 rather than the constant, so the expectation pins
			// the decided threshold instead of whatever the constant says.
			wants := []string{
				"runtime.memoryLimitMiB is implausibly low",
				"limitMiB=" + strconv.Itoa(tt.limitMiB),
				"recommendedMinMiB=64",
			}
			for _, want := range wants {
				if !strings.Contains(got, want) {
					t.Errorf("the log is %s, want it to mention %q: a limit this low leaves the runtime "+
						"collecting garbage near-continuously, and is most likely a MiB/GiB slip", got, want)
				}
			}
		})
	}
}

// publicTLDWarning is the whole message of the boot warning about an allowed
// host under a public top-level domain, advice included.
const publicTLDWarning = "an allowed host name sits under a top-level domain that exists in public DNS; " +
	"whoever controls that zone can publish the same name and rebind a browser to this " +
	"server through it — prefer the address or a name under .lan, .home.arpa or .local"

// TestWarnAboutAllowedHosts covers scenario 14 in the file header.
func TestWarnAboutAllowedHosts(t *testing.T) {
	t.Parallel()

	t.Run("each entry under a public top-level domain is reported, and no other", func(t *testing.T) {
		// Attributes checked: the whole text and host attribute of the line for
		// each public name, and that those two lines are the whole log.
		t.Parallel()

		cfg := warnConfig(usableAdminToken)
		cfg.HTTP.AllowedHosts = []string{
			"media.fritz.box", "nas.lan", "pi.home.arpa", "pi.local", "pi.internal", "nas", "192.168.1.10",
			"kodi.example.com",
		}
		logger, logged := warningLogger()

		warnAboutAllowedHosts(t.Context(), logger, cfg)

		got := logged.String()
		for _, host := range []string{"media.fritz.box", "kodi.example.com"} {
			if want := `level=WARN msg="` + publicTLDWarning + `" host=` + host + "\n"; !strings.Contains(got, want) {
				t.Errorf("the log is %s, want it to carry the line %s", got, want)
			}
		}
		if n := strings.Count(got, "\n"); n != 2 {
			t.Errorf("the log carries %d lines, want exactly 2, one per public name: %s", n, got)
		}
	})

	t.Run("every zone the warning recommends is one it stays quiet about", func(t *testing.T) {
		// Attributes checked: the zones the text names, and
		// hostname.UnderPublicTLD's answer for a name under each.
		t.Parallel()

		zones := regexp.MustCompile(`\.[a-z]+(?:\.[a-z]+)*`).FindAllString(publicTLDWarning, -1)
		if want := []string{".lan", ".home.arpa", ".local"}; !slices.Equal(zones, want) {
			t.Fatalf("the warning names the zones %q, want %q", zones, want)
		}
		for _, zone := range zones {
			if hostname.UnderPublicTLD("nas" + zone) {
				t.Errorf("hostname.UnderPublicTLD(%q) = true: the warning recommends a zone it would warn about",
					"nas"+zone)
			}
		}
	})
}

// childAsRootWarning is a substring the boot warning about ffprobe and ffmpeg
// running as root must carry: the setting that fixes it, so an operator reading
// the add-on log knows what to set.
const childAsRootWarning = "runtime.childUid"

// TestWarnAboutChildIdentity covers scenario 12 in the file header (#717).
//
// A function of its own rather than a case of TestWarnAboutConfiguration:
// whether the server is root and on linux is a fact about the process, which
// warnAboutChildIdentity takes as euid and goos so a test that is neither can
// still drive the branch.
func TestWarnAboutChildIdentity(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// rt is the runtime configuration.
		rt config.Runtime
		// euid and goos stand in for os.Geteuid() and runtime.GOOS.
		euid int
		goos string
		// wantWarning is whether the root-children warning must appear.
		wantWarning bool
	}{
		{
			// The add-on before #717, or an image whose options drop the pair:
			// every child parsing bytes from the library runs as root.
			name:        "root on linux with no child identity is reported",
			rt:          config.Runtime{},
			euid:        0,
			goos:        "linux",
			wantWarning: true,
		},
		{
			name: "root on linux with a child identity is reported as nothing",
			rt:   config.Runtime{ChildUID: 2001, ChildGID: 2001},
			euid: 0,
			goos: "linux",
		},
		{
			// An unprivileged server has nothing to drop to and nothing to
			// lose; a developer's `make run` must stay quiet.
			name: "an unprivileged server on linux is reported as nothing",
			rt:   config.Runtime{},
			euid: 1000,
			goos: "linux",
		},
		{
			name: "root off linux is reported as nothing",
			rt:   config.Runtime{},
			euid: 0,
			goos: "darwin",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: whether the log carries childAsRootWarning,
			// and that it is the only line when it does.
			t.Parallel()

			logger, logged := warningLogger()

			warnAboutChildIdentity(t.Context(), logger, tt.rt, tt.euid, tt.goos)

			got := logged.String()
			if !tt.wantWarning {
				if got != "" {
					t.Errorf("the log is %s, want nothing", got)
				}
				return
			}
			if !strings.Contains(got, childAsRootWarning) {
				t.Errorf("the log is %s, want a warning naming %q: ffprobe and ffmpeg parse files "+
					"nobody here wrote, and as root a decoder bug owns the machine", got, childAsRootWarning)
			}
			if !strings.Contains(got, "level=WARN") {
				t.Errorf("the log is %s, want the line at WARN", got)
			}
			if n := strings.Count(got, "\n"); n != 1 {
				t.Errorf("the log carries %d lines, want exactly 1", n)
			}
		})
	}
}
