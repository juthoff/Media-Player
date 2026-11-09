// Tests for Key, the one rule both address-group caps count by: the
// listener's per-group connection cap in internal/api and the pairing
// attempt's per-group share in internal/storage.
//
// Package addrgroup_test: Key is the whole surface, and both callers reach it
// from outside, so asserting from outside proves that is enough.
//
// Scenarios:
//  1. a plain IPv4 address is its own group — checks: the returned key for
//     192.0.2.10
//  2. an IPv4-mapped IPv6 address is unmapped before grouping — checks: the
//     returned key for ::ffff:192.0.2.10, against the dotted form
//  3. a mapped address carrying a zone is unmapped and the zone dropped —
//     checks: the returned key for ::ffff:192.0.2.10%eth0
//  4. a global IPv6 address is reduced to its /64 — checks: the returned key,
//     as the prefix string
//  5. a fully populated host half is masked away entirely — checks: the
//     returned key for 2001:db8:1:2:ffff:ffff:ffff:ffff
//  6. a link-local address drops its zone along with its host half — checks:
//     the returned key for fe80::1%eth0
//  7. a unique-local address is grouped like any other IPv6 one — checks: the
//     returned key for an fd00:: address
//  8. two different mapped addresses stay apart — checks: inequality of the
//     two keys, and that neither is the ::/64 they would share as IPv6
//  9. two addresses out of one /64 share a key and the neighbouring /64 does
//     not — checks: equality of the two same-prefix keys, that the shared key
//     is the /64 string, and inequality of the neighbour's
//  10. the zero netip.Addr keys as the empty string — checks: the returned key
//     for netip.Addr{}
//
// Out of scope:
//   - Key's error return from netip.Addr.Prefix(64). It is reached only for an
//     address already unmapped and established as IPv6, so its BitLen is 128
//     and a 64-bit prefix of it cannot be out of range. No input can reach the
//     line; it is a guard against a future widening of the branch above, not a
//     branch of its own.
//   - Turning a net.Addr or a request's remote address into a netip.Addr, and
//     what each caller does with a value that will not parse. That is each
//     caller's own fallback, tested beside it.
package addrgroup_test

import (
	"net/netip"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/addrgroup"
)

// TestKey covers the key every address-group cap counts against. See the file
// header for the scenario list.
func TestKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name, and the row's line in the file header.
		name string
		// why says what the row buys.
		why string
		// addr is the literal handed to parse, zone included where the row
		// is about one.
		addr string
		// want is the exact key Key must return, in netip's canonical
		// spelling.
		want string
	}{
		{
			name: "a plain IPv4 address is its own group",
			why: "an IPv4 host has one address, so there is nothing wider to group by on a " +
				"home LAN — a /24 would make the whole household one group",
			addr: "192.0.2.10",
			want: "192.0.2.10",
		},
		{
			name: "an IPv4-mapped IPv6 address is unmapped before grouping",
			why: "a dual-stack socket reports an IPv4 caller in this spelling, and it is the " +
				"same one address as the dotted form, so the two must share a group",
			addr: "::ffff:192.0.2.10",
			want: "192.0.2.10",
		},
		{
			name: "a mapped address carrying a zone is unmapped and the zone dropped",
			why: "netip.ParseAddr accepts a zone on a mapped literal, and Unmap is what " +
				"discards it — a key that kept it would split one host by interface",
			addr: "::ffff:192.0.2.10%eth0",
			want: "192.0.2.10",
		},
		{
			name: "a global IPv6 address is reduced to its /64",
			why: "a /64 is what one host can draw privacy addresses from without limit, so it " +
				"is the unit a per-host cap has to count once the address itself is free to vary",
			addr: "2001:db8:1:2::abcd",
			want: "2001:db8:1:2::/64",
		},
		{
			name: "a fully populated host half is masked away entirely",
			why: "every bit below the prefix is the host's own choice, so none of them may " +
				"survive into the key — a mask one bit short would split one /64 in two",
			addr: "2001:db8:1:2:ffff:ffff:ffff:ffff",
			want: "2001:db8:1:2::/64",
		},
		{
			name: "a link-local address drops its zone along with its host half",
			why: "one host reached over two interfaces folds into one group rather than two, " +
				"the conservative direction for a cap to err in",
			addr: "fe80::1%eth0",
			want: "fe80::/64",
		},
		{
			name: "a unique-local address is grouped like any other IPv6 one",
			why: "a household LAN is as likely to number itself from fd00::/8 as to be " +
				"delegated a global prefix, and nothing about the cap should depend on which",
			addr: "fd00:1234:5678:9abc::1",
			want: "fd00:1234:5678:9abc::/64",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the string Key returned.
			t.Parallel()

			if got := addrgroup.Key(parse(t, tc.addr)); got != tc.want {
				t.Errorf("Key(%s) = %q, want %q: %s", tc.addr, got, tc.want, tc.why)
			}
		})
	}

	t.Run("two different mapped addresses stay apart", func(t *testing.T) {
		// Attributes checked: inequality of the two keys, and that neither is
		// the ::/64 prefix both would share if grouped as IPv6.
		t.Parallel()

		// Read as IPv6, every IPv4 caller on earth sits in ::/64 — the ffff
		// marker is in bits 80-95, below the mask — and
		// one group for all of them would let any one spend the household's
		// whole share.
		first := addrgroup.Key(parse(t, "::ffff:192.0.2.10"))
		second := addrgroup.Key(parse(t, "::ffff:198.51.100.7"))

		if first == second {
			t.Errorf("Key() = %q for both ::ffff:192.0.2.10 and ::ffff:198.51.100.7, want "+
				"two unrelated IPv4 callers kept apart", first)
		}
		const shared = "::/64"
		if first == shared || second == shared {
			t.Errorf("Key() = %q and %q, want neither to be %s", first, second, shared)
		}
	})

	t.Run("two addresses in one /64 share a key and the neighbouring /64 does not", func(t *testing.T) {
		// Attributes checked: equality of the two same-prefix keys, the shared
		// key against the /64 string, and inequality of the neighbour's.
		t.Parallel()

		// The property the cap is built on, stated directly: a host rotating
		// through privacy addresses inside its /64 stays in one group, and the
		// household one /64 over is not counted against it.
		low := addrgroup.Key(parse(t, "2001:db8:1:2::1"))
		high := addrgroup.Key(parse(t, "2001:db8:1:2:ffff:ffff:ffff:ffff"))
		neighbour := addrgroup.Key(parse(t, "2001:db8:1:3::1"))

		if low != high {
			t.Errorf("Key() = %q and %q for two addresses in one /64, want one key", low, high)
		}
		if want := "2001:db8:1:2::/64"; low != want {
			t.Errorf("Key(2001:db8:1:2::1) = %q, want %q", low, want)
		}
		if low == neighbour {
			t.Errorf("Key() = %q for both 2001:db8:1:2::/64 and 2001:db8:1:3::/64, want "+
				"neighbouring prefixes kept apart", low)
		}
	})

	t.Run("the zero Addr keys as the empty string", func(t *testing.T) {
		// Attributes checked: the returned key for netip.Addr{}.
		t.Parallel()

		// Without the guard this would be "invalid IP" — a key that reads like
		// an address in a log line and is shared by every caller passing one.
		if got := addrgroup.Key(netip.Addr{}); got != "" {
			t.Errorf("Key(netip.Addr{}) = %q, want the empty key", got)
		}
	})
}

// parse is netip.ParseAddr for a literal a scenario wrote itself, failing the
// test rather than returning an error, since a literal that does not parse is
// a mistake in the table rather than a case under test.
func parse(t *testing.T, literal string) netip.Addr {
	t.Helper()

	addr, err := netip.ParseAddr(literal)
	if err != nil {
		t.Fatalf("netip.ParseAddr(%q): %v", literal, err)
	}
	return addr
}
