// Tests for the helpers behind the host check: reading a name out of a Host
// header, and deciding whether public DNS could have produced it.
//
// Placement note: package api rather than api_test, because the subjects are
// unexported and several of these inputs never arrive through a real request —
// net/http refuses some malformed Host headers before any handler runs, and
// httptest offers no way to send a request it would refuse. hostcheck_test.go
// asserts the rule through the whole chain; this file pins the edges of the
// parsing it rests on.
//
// Scenarios:
//  1. a Host header is reduced to the name it carries — checks, per header:
//     whether hostName accepted it and the name it returned, covering ports,
//     brackets, case, one trailing dot and the shapes it refuses — brackets
//     around anything but an IPv6 address, and a zone outside brackets
//  2. a name is LAN-only when public DNS could not have produced it — checks,
//     per name: lanOnlyName's answer, including names that end in an allowed
//     suffix without being under it and Unicode lookalikes of localhost
//  3. a configured name matches only its own ASCII spelling — checks:
//     answersTo for a configured name in another case, and for a spelling that
//     only Unicode case folding would turn into it
package api

import "testing"

// TestHostName checks how a Host header is reduced to the name it carries.
func TestHostName(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		header string
		want   string
		ok     bool
	}{
		{header: "media.lan", want: "media.lan", ok: true},
		{header: "Media.LAN:8080", want: "media.lan", ok: true},
		{header: "media.lan.", want: "media.lan", ok: true},
		{header: "media.lan.:8080", want: "media.lan", ok: true},
		{header: "192.168.1.10:8080", want: "192.168.1.10", ok: true},
		{header: "[::1]", want: "::1", ok: true},
		{header: "[::1]:8080", want: "::1", ok: true},
		{header: "[FE80::1%25eth0]:8080", want: "fe80::1%25eth0", ok: true},
		{header: "", ok: false},
		{header: ":8080", ok: false},
		{header: ".", ok: false},
		{header: "media.lan..", ok: false},
		{header: ".local", ok: false},
		{header: "a..b.local", ok: false},
		{header: "[::1", ok: false},
		{header: "::1]", ok: false},
		{header: "[]:8080", ok: false},
		{header: "::1", want: "::1", ok: true},
		{header: "[mediaserver]", ok: false},
		{header: "[pi.local]:8080", ok: false},
		{header: "[192.168.1.10]", ok: false},
		{header: "127.0.0.1%25x", ok: false},
		{header: "evil.example%.local", ok: false},
	} {
		t.Run(tc.header, func(t *testing.T) {
			t.Parallel()

			got, ok := hostName(tc.header)
			if ok != tc.ok || got != tc.want {
				t.Errorf("hostName(%q) = %q, %t; want %q, %t", tc.header, got, ok, tc.want, tc.ok)
			}
		})
	}
}

// TestLANOnlyName checks which names count as ones public DNS could not have
// produced.
func TestLANOnlyName(t *testing.T) {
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
		{name: "ｌocalhost.example", want: false},
		{name: "pi.ｌocal", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := lanOnlyName(tc.name); got != tc.want {
				t.Errorf("lanOnlyName(%q) = %t, want %t", tc.name, got, tc.want)
			}
		})
	}
}

// TestAnswersTo checks that a configured name matches only its own ASCII
// spelling.
func TestAnswersTo(t *testing.T) {
	t.Parallel()

	server, _ := testServer(t)
	server.allowedHosts = map[string]struct{}{"kodi.fritz.box": {}}

	for _, tc := range []struct {
		name, header string
		want         bool
	}{
		{name: "the configured name", header: "kodi.fritz.box", want: true},
		{name: "in another case with a port", header: "KODI.Fritz.Box:8080", want: true},
		// U+212A KELVIN SIGN folds to k under Unicode simple case folding, so
		// strings.EqualFold would call this the configured name. It is not:
		// it is a different name, and a resolver will look up a different one.
		{name: "with a Kelvin sign for its k", header: "Kodi.fritz.box", want: false},
		{name: "a name it does not hold", header: "media.fritz.box", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := server.answersTo(tc.header); got != tc.want {
				t.Errorf("answersTo(%q) = %t, want %t", tc.header, got, tc.want)
			}
		})
	}
}
