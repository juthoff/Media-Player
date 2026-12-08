// Tests for the host check in front of the routing table: which names in a
// request's Host header the server answers to, and what everything else gets.
//
// The check exists because of DNS rebinding (#372). A page served from a name
// its owner controls can re-point that name at the server's LAN address, and a
// browser then treats every request the page sends there as same-origin —
// reading responses included. The only thing such a request cannot change is
// the name it carries, so the server refuses every name that public DNS could
// have handed the browser, before it looks at the route or the credential.
//
// Every scenario drives the real handler through newHandler, for the reason
// api_test.go gives. httptest.NewRequest writes Host: example.com, which public
// DNS can resolve, so the harness allows it by default (harnessHost); a
// scenario about the zero-configuration rule passes an empty AllowedHosts.
//
// Scenarios:
//  1. a request naming a host a rebinding page could carry is refused before
//     anything else looks at it — checks, for /healthz, a path no route
//     matches, a device route sent without a credential and a stream route: the
//     status code, the Content-Type and the decoded Error.Code
//  2. a refused pairing request costs the caller nothing — checks: the status
//     of many more refused POST /api/v1/pairing requests than any limit allows,
//     and that one from an allowed host afterwards still opens a pairing
//  3. every name that cannot come from public DNS is answered — checks: the
//     status of /healthz for IP literals with and without a port and an IPv6
//     zone, localhost in any case and with a trailing dot, a single-label name,
//     names under .local, .home.arpa and .internal, and a configured name
//     matched in another case with a port
//  4. every other name is refused — checks: the status of /healthz for public
//     names, names that merely contain an allowed one, a subdomain of a
//     configured name, an empty Host, example.com on a server that configured
//     nothing, and an absolute-form request line naming a public host
//  5. a refusal is logged with the name it refused and nothing secret — checks:
//     the number of records naming the host, that the one naming it is the
//     request line, its level and status, and that the request's credential
//     appears nowhere in the log
//  6. the configured names are copied and normalised — checks: that changing
//     the caller's slice after New changes nothing, and that a configured name
//     written in mixed case with a trailing dot matches its plain spelling
//  7. a configured name is lowercased in ASCII only — checks: that a name
//     configured with a Kelvin sign and uppercase ASCII letters answers its
//     own lowercase spelling and refuses the one with an ASCII k
//
// Out of scope:
//   - The parsing helpers on their own. hostcheck_internal_test.go has the edge
//     cases no Host header a client sends would reach.
//   - Whether the configured names are well formed. internal/config validates
//     them before a server is ever built with them.
//   - The Origin header. A rebinding page is same-origin, so it carries the bad
//     name in Host on every request; a cross-origin simple request is #359's.
package api_test

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
)

// rebindingHost is a name public DNS can resolve, standing in for the one a
// rebinding page was served from.
const rebindingHost = "evil.example"

// hostRequest builds a credentialled request for target that names host in its
// Host header. An empty host sends none, as an HTTP/1.0 client may.
func hostRequest(handler http.Handler, method, target, body, host string) *http.Request {
	r := newRequest(handler, method, target, body, bodyContentType(body))
	r.Host = host
	return r
}

// serveHost sends one credentialled request naming host and returns the
// recorded response.
func serveHost(t *testing.T, handler http.Handler, method, target, body, host string) *httptest.ResponseRecorder {
	t.Helper()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, hostRequest(handler, method, target, body, host))
	return rec
}

// wantMisdirected fails the test unless rec is the contract's 421.
func wantMisdirected(t *testing.T, rec *httptest.ResponseRecorder, what string) {
	t.Helper()

	if rec.Code != http.StatusMisdirectedRequest {
		t.Fatalf("%s = %d, want %d (body: %s) — a page that rebound its own name to this "+
			"server would read the answer as same-origin", what, rec.Code, http.StatusMisdirectedRequest, rec.Body)
	}
	var body gen.Error
	decodeJSON(t, rec, &body)
	if body.Code != "misdirected_request" {
		t.Errorf("%s: Error.Code = %q, want %q", what, body.Code, "misdirected_request")
	}
}

// TestHostCheck checks which Host names the server answers to. See the file
// header for the scenario list.
func TestHostCheck(t *testing.T) {
	t.Parallel()

	t.Run("a request naming a host a rebinding page could carry is refused first", func(t *testing.T) {
		// Attributes checked, per target: the status code, the Content-Type and
		// the decoded Error.Code. Each target is one a different later check
		// would otherwise answer — the health probe, the fallback 404, the 401
		// for a missing credential and the stream token check — so a 421 on
		// all four is what says the host check runs ahead of every one of them.
		t.Parallel()

		handler := newHandler(t, api.Options{})

		for _, tc := range []struct {
			name, method, target, authorization string
		}{
			{name: "the health probe", method: http.MethodGet, target: "/healthz"},
			{name: "a path no route matches", method: http.MethodGet, target: "/no/such/route"},
			{name: "a device route without a credential", method: http.MethodGet, target: "/api/v1/movies"},
			{name: "a stream route", method: http.MethodGet, target: "/stream/not-a-real-token"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := httptest.NewRequest(tc.method, tc.target, nil)
				r.Host = rebindingHost
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, r)
				wantMisdirected(t, rec, tc.method+" "+tc.target)
			})
		}
	})

	t.Run("a refused pairing request costs the caller nothing", func(t *testing.T) {
		// Attributes checked: the status of each refused request, and the
		// status of an allowed one sent after them from the same address.
		// Far more refusals than the pairing limit allows in a window, so a
		// refusal that still counted against it would leave the allowed
		// request answered 429.
		t.Parallel()

		handler := newHandler(t, api.Options{})
		const refusals = 100
		body := `{"deviceName":"Living room"}`

		for range refusals {
			rec := serveHost(t, handler, http.MethodPost, "/api/v1/pairing", body, rebindingHost)
			if rec.Code != http.StatusMisdirectedRequest {
				t.Fatalf("POST /api/v1/pairing from %s = %d, want %d", rebindingHost, rec.Code, http.StatusMisdirectedRequest)
			}
		}

		rec := serveHost(t, handler, http.MethodPost, "/api/v1/pairing", body, "example.com")
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST /api/v1/pairing from an allowed host after %d refusals = %d, want %d (body: %s) — "+
				"a page this server never answered has spent the address's pairing budget",
				refusals, rec.Code, http.StatusCreated, rec.Body)
		}
	})

	t.Run("every name that cannot come from public DNS is answered", func(t *testing.T) {
		// Attributes checked: the status of /healthz for each Host.
		t.Parallel()

		handler := newHandler(t, api.Options{AllowedHosts: []string{"media.fritz.box"}})

		for _, host := range []string{
			"192.168.1.10",
			"192.168.1.10:8080",
			"[::1]",
			"[::1]:8080",
			"[fe80::1%25eth0]:8080",
			"localhost",
			"LOCALHOST:8080",
			"localhost.",
			"mediaserver",
			"mediaserver:8080",
			"mediaserver.local",
			"MediaServer.Local.",
			"pi.home.arpa",
			"pi.internal",
			"media.fritz.box",
			"Media.Fritz.Box:8080",
		} {
			t.Run(host, func(t *testing.T) {
				rec := serveHost(t, handler, http.MethodGet, "/healthz", "", host)
				if rec.Code != http.StatusOK {
					t.Errorf("GET /healthz with Host %q = %d, want %d (body: %s)",
						host, rec.Code, http.StatusOK, rec.Body)
				}
			})
		}
	})

	t.Run("every other name is refused", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code of /healthz for
		// each Host.
		t.Parallel()

		configured := newHandler(t, api.Options{AllowedHosts: []string{"media.fritz.box"}})
		zeroConfig := newHandler(t, api.Options{AllowedHosts: []string{}})

		for _, tc := range []struct {
			name    string
			handler http.Handler
			host    string
		}{
			{name: "a public name", handler: configured, host: rebindingHost},
			{name: "a public name with a port", handler: configured, host: rebindingHost + ":8080"},
			{name: "a public name starting with localhost", handler: configured, host: "localhost.evil.example"},
			{name: "a public name containing .local", handler: configured, host: "pi.local.evil.example"},
			{name: "a public name spelling out an address", handler: configured, host: "192.168.1.10.nip.io"},
			{name: "a subdomain of a configured name", handler: configured, host: "sub.media.fritz.box"},
			{name: "a configured name's parent", handler: configured, host: "fritz.box"},
			{name: "no host at all", handler: configured, host: ""},
			{name: "a public name on a server that configured nothing", handler: zeroConfig, host: "example.com"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rec := serveHost(t, tc.handler, http.MethodGet, "/healthz", "", tc.host)
				wantMisdirected(t, rec, "GET /healthz with Host "+tc.host)
			})
		}

		t.Run("an absolute-form request line naming a public host", func(t *testing.T) {
			// net/http takes the host from the request line when it is in
			// absolute form, whatever the Host header says, so the name it
			// carries is the one the check must judge.
			r := httptest.NewRequest(http.MethodGet, "http://"+rebindingHost+"/healthz", nil)
			r.Header.Set("Host", "192.168.1.10")
			rec := httptest.NewRecorder()
			configured.ServeHTTP(rec, r)
			wantMisdirected(t, rec, "GET http://"+rebindingHost+"/healthz")
		})
	})

	t.Run("a refusal is logged with the name it refused and nothing secret", func(t *testing.T) {
		// Attributes checked: how many records carry host=evil.example, the
		// status on the request line, and that the device token the request
		// presented appears nowhere in the log.
		t.Parallel()

		logger, logged := capturingLogger()
		handler := newHandler(t, api.Options{Logger: logger})
		token := harness(t, handler).deviceToken

		rec := serveHost(t, handler, http.MethodGet, "/api/v1/movies", "", rebindingHost)
		if rec.Code != http.StatusMisdirectedRequest {
			t.Fatalf("GET /api/v1/movies with Host %s = %d, want %d", rebindingHost, rec.Code, http.StatusMisdirectedRequest)
		}

		var naming, requestLines int
		scanner := bufio.NewScanner(strings.NewReader(logged.String()))
		for scanner.Scan() {
			var record map[string]any
			if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
				t.Fatalf("a log line is not JSON: %q: %v", scanner.Text(), err)
			}
			if record["host"] == rebindingHost {
				naming++
				if record["level"] != "WARN" {
					t.Errorf("the refusal was logged at %v, want WARN", record["level"])
				}
				if record["msg"] != "request" {
					t.Errorf("the host was named by a %q record, want the request line — a second "+
						"record per refusal doubles what a page looping on fetch costs the log", record["msg"])
				}
			}
			if record["msg"] == "request" {
				requestLines++
				if status, _ := record["status"].(float64); int(status) != http.StatusMisdirectedRequest {
					t.Errorf("the request line records status %v, want %d", record["status"], http.StatusMisdirectedRequest)
				}
			}
		}
		if naming != 1 {
			t.Errorf("%d records name host %s, want exactly 1 — an operator locked out by a name "+
				"they meant to use has to be able to see which one (log: %s)", naming, rebindingHost, logged)
		}
		if requestLines != 1 {
			t.Errorf("%d request lines, want 1 (log: %s)", requestLines, logged)
		}
		if strings.Contains(logged.String(), token) {
			t.Error("the device token the refused request carried was written to the log")
		}
	})

	t.Run("the configured names are copied and normalised", func(t *testing.T) {
		// Attributes checked: the status of /healthz for the configured name
		// after the caller overwrote its slice, and for the plain spelling of a
		// name configured in mixed case with a trailing dot.
		t.Parallel()

		// LibraryIDs set, so the harness builds the server now rather than on
		// the first request: a lazy build would be handed the slice after it
		// was overwritten, and the scenario would test the harness instead.
		allowed := []string{"Media.Fritz.Box.", "kodi.fritz.box"}
		handler := newHandler(t, api.Options{AllowedHosts: allowed, LibraryIDs: []string{}})
		allowed[1] = rebindingHost

		for _, tc := range []struct {
			host string
			want int
		}{
			{host: "media.fritz.box", want: http.StatusOK},
			{host: "kodi.fritz.box", want: http.StatusOK},
			{host: rebindingHost, want: http.StatusMisdirectedRequest},
		} {
			if rec := serveHost(t, handler, http.MethodGet, "/healthz", "", tc.host); rec.Code != tc.want {
				t.Errorf("GET /healthz with Host %q = %d, want %d", tc.host, rec.Code, tc.want)
			}
		}
	})

	t.Run("a configured name is lowercased in ASCII only", func(t *testing.T) {
		// Attributes checked: the status of /healthz for a name configured
		// with a Kelvin sign and uppercase ASCII letters, asked for in its own
		// lowercase spelling and in the spelling Unicode case folding gives it.
		t.Parallel()

		// U+212A KELVIN SIGN, built from its code point so the source holds no
		// character an editor could swap for the K it looks like.
		kelvin := string(rune(0x212A))
		handler := newHandler(t, api.Options{AllowedHosts: []string{kelvin + "ODI.Fritz.Box."}})

		for _, tc := range []struct {
			host string
			want int
		}{
			{host: kelvin + "odi.fritz.box", want: http.StatusOK},
			// What strings.ToLower would have stored. A resolver looks up a
			// different name for it, so it is not the one configured.
			{host: "kodi.fritz.box", want: http.StatusMisdirectedRequest},
		} {
			if rec := serveHost(t, handler, http.MethodGet, "/healthz", "", tc.host); rec.Code != tc.want {
				t.Errorf("GET /healthz with Host %q = %d, want %d", tc.host, rec.Code, tc.want)
			}
		}
	})
}
