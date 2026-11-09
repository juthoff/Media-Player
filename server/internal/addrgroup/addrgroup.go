// Package addrgroup decides which block of addresses a single caller can
// spread itself over, so a per-address cap can count the block instead of the
// address.
//
// Two caps count by it: the listener's per-address-group connection cap in
// internal/api and the pairing limiter's per-group open-attempt cap in
// internal/storage. The rule lives here so the two cannot drift apart. It is
// a leaf, importing nothing internal, because the
// listener has no business depending on the database package and the
// database package has none depending on the HTTP layer.
//
// # The rule
//
// An IPv6 address is counted by the /64 it sits in. That is the unit a host
// is handed: SLAAC and privacy extensions let one device take any number of
// addresses inside its /64, every one of them a real address a TCP handshake
// completes on, but not outside it. Bounding the literal address would bound
// nothing; a flood simply moves to its next address once one is capped.
// Link-local fe80:: addresses are grouped like any other, their zone dropped
// with the host half, since a host can mint those just as freely.
//
// An IPv4 address is its own group. A home LAN's addresses are one per
// device, and grouping by any shorter prefix would just merge the household.
//
// An IPv4-mapped IPv6 address (::ffff:a.b.c.d) is unmapped first and counted
// as the IPv4 address it represents. Mapping is a second spelling of one
// address, not a block a host can multiply, and net.IP carries IPv4 in its
// 16-byte mapped form as often as not: without the unmap every IPv4 host
// would fold into ::/64 (the ffff marker sits below bit 64, so the mask
// takes it too), and one client seen in both spellings would get two shares
// of the cap.
//
// # Not covered
//
// Turning a caller's own representation into a netip.Addr, and what to do
// when that fails, stays with each caller: a net.Addr that is not TCP and a
// RemoteAddr string that does not parse are different cases with different
// right answers.
package addrgroup

import "net/netip"

// Key returns the group key ip is counted by under a per-address-group cap:
// the canonical /64 prefix of an IPv6 address, such as "2001:db8:1:2::/64",
// and the dotted address itself for IPv4, mapped or not.
//
// The zero netip.Addr has no address to group and keys as "", the same empty
// key api's addrHost gives a nil peer, rather than as the "invalid IP" its
// String would render. Every caller passing one shares that key, so a caller
// should only reach Key after a successful parse, as both current callers do.
func Key(ip netip.Addr) string {
	if !ip.IsValid() {
		return ""
	}
	// INVARIANT: unmap before the Is6 test. A mapped address reports Is6, and
	// would otherwise fold every IPv4 caller into ::/64.
	ip = ip.Unmap()
	if !ip.Is6() {
		return ip.String()
	}
	// 64 is the interface-ID boundary RFC 4291 §2.5.1 fixes for unicast, so it
	// is the block SLAAC (RFC 4862) lets one host draw addresses from.
	prefix, err := ip.Prefix(64)
	if err != nil {
		// Unreachable for an IPv6 address, which always has 64 bits to keep;
		// falling back to the bare address keeps a cap counting per address
		// rather than sharing one empty key across every caller.
		return ip.String()
	}
	return prefix.String()
}
