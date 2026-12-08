// Tests for the rules a request's name is held to: the spelling names are
// compared in, the zones public DNS cannot answer for, and which configured
// names sit under a top-level domain it can.
//
// Package hostname_test: the exported functions are the whole surface, and
// internal/api, internal/config and cmd/mediaserver all reach it from outside,
// so asserting from outside proves that is enough. The two unexported tables
// are pinned through the functions that read them.
//
// Scenarios:
//  1. only the ASCII letters of a name are lowercased — checks, per input:
//     Lower's result, for upper, mixed and lower case, the bytes either side
//     of A to Z, a Kelvin sign, uppercase letters outside ASCII, and a byte
//     that is not UTF-8
//  2. a name is normalised to lowercase without one trailing dot — checks, per
//     input: Normalize's result, for case, one and two trailing dots, a lone
//     dot, surrounding space, a port, and a Kelvin sign
//  3. the LAN-only zones are listed in a fixed order, as a copy — checks: the
//     returned list, and that overwriting it changes neither the next list nor
//     LANOnly's answer
//  4. a name is LAN-only when public DNS could not have produced it — checks,
//     per name: LANOnly's answer, including names that end in a zone's letters
//     without being under it, a zone's own apex, a name still carrying its
//     root dot, and Unicode lookalikes of localhost and .local
//  5. an IPv6 literal loses its zone and nothing else does — checks, per
//     input: WithoutZone's result
//  6. a configured name is under a public top-level domain unless it is an
//     address, a single label, under a LAN-only zone or under a private label
//     — checks, per host: UnderPublicTLD's answer
//  7. no zone the host check answers is one the boot warning reports — checks,
//     for a name under each of LANOnlySuffixes: that LANOnly accepts it and
//     UnderPublicTLD does not report it
//
// Out of scope:
//   - Taking a name out of a Host header. That is internal/api's hostName,
//     tested beside it.
//   - Whether a configured entry is a well-formed name. internal/config
//     validates that, and its tests hold the messages.
package hostname_test

import (
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/hostname"
)

// kelvin is U+212A KELVIN SIGN, which Unicode case mapping lowercases to an
// ASCII k. Built from its code point so the source holds no character an
// editor could swap for the K it looks like.
var kelvin = string(rune(0x212A))

// fullwidthL is U+FF4C FULLWIDTH LATIN SMALL LETTER L, a lookalike of the l in
// localhost and .local. Built from its code point for kelvin's reason.
var fullwidthL = string(rune(0xFF4C))

// TestLower checks that only the ASCII letters of a name are lowercased, and
// every other byte is returned as it came.
func TestLower(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{name: "the empty string", in: "", want: ""},
		{name: "a name already in lowercase", in: "media.fritz.box", want: "media.fritz.box"},
		{name: "a name in uppercase", in: "MEDIA.FRITZ.BOX", want: "media.fritz.box"},
		{name: "a name in mixed case", in: "Media.Fritz.Box", want: "media.fritz.box"},
		{name: "the first and last letters of the alphabet", in: "AZaz", want: "azaz"},
		{name: "the bytes either side of the uppercase letters", in: "@[`{", want: "@[`{"},
		{name: "digits, a hyphen, an underscore and a trailing dot", in: "NAS-01_A.LAN.", want: "nas-01_a.lan."},
		{name: "a Kelvin sign is not folded to k", in: kelvin + "ODI.Fritz.Box", want: kelvin + "odi.fritz.box"},
		{name: "a Kelvin sign in a name already in lowercase", in: kelvin + "odi", want: kelvin + "odi"},
		{
			name: "an uppercase letter outside ASCII is left alone",
			in:   string(rune(0x00C9)) + "COLE.LAN",
			want: string(rune(0x00C9)) + "cole.lan",
		},
		{
			name: "a dotted capital I is left alone",
			in:   string(rune(0x0130)) + "STANBUL",
			want: string(rune(0x0130)) + "stanbul",
		},
		{name: "a byte that is not UTF-8 is kept as that byte", in: "A\xffB.LAN", want: "a\xffb.lan"},
		{name: "a byte that is not UTF-8 in a name already in lowercase", in: "a\xffb", want: "a\xffb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := hostname.Lower(tc.in); got != tc.want {
				t.Errorf("Lower(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestNormalize checks the spelling a configured name is stored and looked up
// in.
func TestNormalize(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{name: "the empty string", in: "", want: ""},
		{name: "a name already normalised", in: "media.fritz.box", want: "media.fritz.box"},
		{name: "a name in mixed case", in: "Media.Fritz.Box", want: "media.fritz.box"},
		{name: "a trailing root dot is dropped", in: "media.fritz.box.", want: "media.fritz.box"},
		{name: "mixed case with a trailing dot", in: "Media.Fritz.Box.", want: "media.fritz.box"},
		{name: "only one of two trailing dots is dropped", in: "MEDIA.LAN..", want: "media.lan."},
		{name: "a lone dot is dropped", in: ".", want: ""},
		{name: "a leading dot is kept", in: ".Fritz.Box", want: ".fritz.box"},
		{name: "a single label", in: "NAS", want: "nas"},
		{name: "surrounding space is the caller's to trim", in: " NAS.lan. ", want: " nas.lan. "},
		{name: "a port is the caller's to refuse", in: "NAS.lan.:8080", want: "nas.lan.:8080"},
		{name: "a Kelvin sign is not folded to k", in: kelvin + "ODI.Fritz.Box.", want: kelvin + "odi.fritz.box"},
		{name: "a byte that is not UTF-8 is kept as that byte", in: "A\xffB.LAN.", want: "a\xffb.lan"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := hostname.Normalize(tc.in); got != tc.want {
				t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestLANOnlySuffixes checks the list of zones and that a caller holds a copy
// of it.
func TestLANOnlySuffixes(t *testing.T) {
	t.Parallel()

	t.Run("the three zones, each with its leading dot, in a fixed order", func(t *testing.T) {
		t.Parallel()

		// The literal rather than a second call: internal/config's advice
		// renders this list as ".local, .home.arpa and .internal", so the
		// order and the count are part of a message.
		want := []string{".local", ".home.arpa", ".internal"}
		if got := hostname.LANOnlySuffixes(); !slices.Equal(got, want) {
			t.Errorf("LANOnlySuffixes() = %q, want %q", got, want)
		}
	})

	t.Run("overwriting the returned list changes nothing for anyone else", func(t *testing.T) {
		t.Parallel()

		mine := hostname.LANOnlySuffixes()
		for i := range mine {
			mine[i] = ".example"
		}

		want := []string{".local", ".home.arpa", ".internal"}
		if got := hostname.LANOnlySuffixes(); !slices.Equal(got, want) {
			t.Errorf("LANOnlySuffixes() after a caller overwrote its copy = %q, want %q", got, want)
		}
		if hostname.LANOnly("evil.example") {
			t.Error(`LANOnly("evil.example") = true after a caller overwrote its copy of the zones`)
		}
		if !hostname.LANOnly("pi.local") {
			t.Error(`LANOnly("pi.local") = false after a caller overwrote its copy of the zones`)
		}
	})
}

// TestLANOnly checks which names count as ones public DNS could not have
// produced.
func TestLANOnly(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		want bool
	}{
		{name: "192.168.1.10", want: true},
		{name: "::1", want: true},
		{name: "fe80::1%25eth0", want: true},
		{name: "fe80::1%eth0", want: true},
		{name: "localhost", want: true},
		{name: "mediaserver", want: true},
		{name: "pi.local", want: true},
		{name: "pi.home.arpa", want: true},
		{name: "pi.internal", want: true},
		{name: "a.b.local", want: true},
		{name: "evil.example", want: false},
		{name: "local", want: true},
		{name: "evillocal", want: true},
		{name: "evil.notlocal", want: false},
		{name: "evil.xhome.arpa", want: false},
		{name: "home.arpa", want: false},
		{name: "localhost.evil.example", want: false},
		{name: "192.168.1.10.nip.io", want: false},
		{name: fullwidthL + "ocalhost.example", want: false},
		{name: "pi." + fullwidthL + "ocal", want: false},
		// A root dot is the caller's to drop; a name still carrying one is
		// under no zone.
		{name: "pi.local.", want: false},
		{name: "pi.home.arpa.", want: false},
		{name: "pi.internal.", want: false},
		{name: "evil.notinternal", want: false},
		{name: "internal", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := hostname.LANOnly(tc.name); got != tc.want {
				t.Errorf("LANOnly(%q) = %t, want %t", tc.name, got, tc.want)
			}
		})
	}
}

// TestWithoutZone checks that an IPv6 literal loses its zone and no other
// name loses anything.
func TestWithoutZone(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{name: "an IPv6 literal with a zone", in: "fe80::1%eth0", want: "fe80::1"},
		{name: "an IPv6 literal with a percent-encoded zone", in: "fe80::1%25eth0", want: "fe80::1"},
		{name: "an IPv6 literal with an empty zone", in: "fe80::1%", want: "fe80::1"},
		{name: "an IPv6 literal without a zone", in: "::1", want: "::1"},
		{name: "an IPv4 address", in: "192.168.1.10", want: "192.168.1.10"},
		{name: "a name with a percent sign and no colon", in: "evil.example%.local", want: "evil.example%.local"},
		{name: "a plain name", in: "pi.local", want: "pi.local"},
		{name: "the empty string", in: "", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := hostname.WithoutZone(tc.in); got != tc.want {
				t.Errorf("WithoutZone(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestUnderPublicTLD checks which allowed-host entries are reported as sitting
// under a top-level domain someone outside the household can publish names in.
func TestUnderPublicTLD(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		host string
		want bool
	}{
		{host: "media.fritz.box", want: true},
		{host: "nas.example.com", want: true},
		{host: "pi.in-addr.arpa", want: true},
		{host: "nas.lan", want: false},
		{host: "nas.home", want: false},
		{host: "nas.localdomain", want: false},
		{host: "pi.home.arpa", want: false},
		{host: "pi.local", want: false},
		{host: "pi.internal", want: false},
		{host: "nas", want: false},
		{host: "192.168.1.10", want: false},
		{host: "::1", want: false},
		{host: "fe80::1%eth0", want: false},
		{host: "a.b.local", want: false},
		{host: "a.b.home.arpa", want: false},
		{host: "a.b.internal", want: false},
		// The zone's own apex is under arpa and not under the zone.
		{host: "home.arpa", want: true},
		{host: "evil.xhome.arpa", want: true},
		{host: "evil.notlocal", want: true},
		{host: "evil.notinternal", want: true},
		{host: "local", want: false},
		{host: "nas.test", want: false},
		{host: "nas.localhost", want: false},
		// A root dot is internal/config's to drop; with one left on, the last
		// label is empty and no private label matches it.
		{host: "pi.local.", want: true},
		{host: "nas.lan.", want: true},
	} {
		t.Run(tc.host, func(t *testing.T) {
			t.Parallel()

			if got := hostname.UnderPublicTLD(tc.host); got != tc.want {
				t.Errorf("UnderPublicTLD(%q) = %t, want %t", tc.host, got, tc.want)
			}
		})
	}
}

// TestLANOnlyZonesAreNotPublic checks that the host check and the boot warning
// agree on every LAN-only zone: a name the server answers without an entry is
// never one it then warns about having been given.
func TestLANOnlyZonesAreNotPublic(t *testing.T) {
	t.Parallel()

	for _, zone := range hostname.LANOnlySuffixes() {
		t.Run(zone, func(t *testing.T) {
			t.Parallel()

			name := "pi" + zone
			if !hostname.LANOnly(name) {
				t.Errorf("LANOnly(%q) = false, want a name under a listed zone answered", name)
			}
			if hostname.UnderPublicTLD(name) {
				t.Errorf("UnderPublicTLD(%q) = true, want a name under a listed zone left unreported", name)
			}
		})
	}
}
