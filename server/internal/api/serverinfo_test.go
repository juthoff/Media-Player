// Tests for the two operations that report on the process itself: GetHealth,
// which anything that can reach the port may read, and GetServerInfo, which
// only the admin token reaches.
//
// Package api_test and every scenario drives the real handler, for the reason
// api_test.go's header gives: what a request reaches is decided by the
// generated routing table and the middleware in front of it, and a direct call
// to either method would assert the one part of that which cannot go wrong.
//
// The harness — newHandler, do, doAs, harness, openIndex and decodeJSON —
// lives in api_test.go.
//
// This file is the follow-up half of issue #30 (issue #90). api_test.go
// already pins what /healthz discloses, that the uptime counts from the start
// time, that the version is omitted when there is none, that the build detail
// needs the admin token, and what streamingUnsigned reports. What it does not
// pin, and what is here instead, is the *whole* key set of the info body, the
// admin classification of every non-canonical spelling of the info path, and
// that neither operation depends on the index it is documented not to touch.
//
// Scenarios:
//  1. every non-canonical spelling of the info path is classified as the
//     administration route it cleans to — checks, per spelling: the status code
//     for no credential, for a device token and for the admin token, the
//     Location header where the router answers with a redirect, and the absence
//     of `uptimeSeconds`, `streamingUnsigned` and `version` from every body
//     answered to a caller not holding the admin token
//  2. both process endpoints answer while the index is closed — checks: the
//     status of a library operation as proof the index really is unusable, the
//     status and exact key set of the health body, and the status,
//     `uptimeSeconds`, `streamingUnsigned` and `version` of the info body
//  3. the info body carries exactly the fields the contract declares — checks:
//     the complete key set of the decoded response object for a build with no
//     version and for one the release pipeline stamped
//  4. a clock stepped backward past the start time reports zero rather than a
//     negative uptime — checks, per size of step: the status code, the decoded
//     ServerInfo.UptimeSeconds, and the raw `uptimeSeconds` number on the wire
//  5. a server given a clock and no start time measures its uptime from that
//     clock alone — checks: the status code and ServerInfo.UptimeSeconds of a
//     first request on the unmoved clock (exactly 0) and of a second one after
//     the clock is advanced 90 seconds (exactly 90)
//
// Out of scope:
//   - Which credential the contract declares for getServerInfo, and the
//     property/required split of the ServerInfo schema. Those are statements
//     about contracts/openapi.yaml rather than about this server, and
//     server/contract_test.go makes both.
//   - Non-canonical spellings of the *device* routes. auth_test.go's "a
//     non-canonical path fails closed" covers a doubled separator on
//     /api/v1/movies; the spellings below are here because the admin prefix is
//     what requirementFor classifies on, so a spelling that routed one way and
//     read another would be a way past the admin check rather than past the
//     device one.
//   - Stepping the host's own clock. A running server whose StartedAt carries
//     a monotonic reading is immune to that — scenario 4 instead hands the
//     handler a fixed clock through Options.Now and a StartedAt placed relative
//     to it, which reproduces the negative subtraction a *stripped* monotonic
//     reading would eventually produce without root or a container of its
//     own, and without any row depending on how much real time the request
//     takes (issue #747). See scenario 4's own comment for why those are the
//     same number reached by different routes rather than the same state.
//   - Whether a closed index is a state a running server actually reaches. It
//     is not, ordinarily — run holds the index open for the life of the
//     process. It is used here as the only way to prove a negative the
//     contract, health.go and server.go all assert in prose: that these two
//     operations read the process and nothing else.
package api_test

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
)

// infoPath is the canonical spelling of the operation under test, and the path
// every spelling in scenario 1 is a variation of.
const infoPath = "/api/v1/admin/info"

// buildDetail names the three fields the info body may carry. They are the
// whole of what issue #30 moved behind the admin token, so a body answered to
// anyone else must contain none of them.
//
// Searched for as text in the raw body rather than looked up in a decoded
// object, because half the responses in scenario 1 are not JSON at all: a
// redirect's body is the HTML net/http writes, and a decode that failed would
// quietly assert nothing.
var buildDetail = []string{"uptimeSeconds", "streamingUnsigned", "version"}

// assertNoBuildDetail fails when a response body carries any of the three
// fields the admin token exists to gate.
func assertNoBuildDetail(t *testing.T, rec *httptest.ResponseRecorder, target, who string) {
	t.Helper()

	for _, field := range buildDetail {
		if strings.Contains(rec.Body.String(), field) {
			t.Errorf("GET %s %s answered a body carrying %q (%s); the build, the uptime and "+
				"whether this server can sign a stream are readable with the admin token and "+
				"with nothing else",
				target, who, field, rec.Body.String())
		}
	}
}

// TestServerInfo checks the operation behind the admin token and the health
// probe beside it. See the file header for the scenario list.
func TestServerInfo(t *testing.T) {
	t.Parallel()

	t.Run("every non-canonical spelling of the info path is classified as the administration route it cleans to", func(t *testing.T) {
		t.Parallel()

		// The middleware does not read the path. It asks the mux which route
		// will match and classifies on the pattern that comes back, so the
		// classifier and the router run one matcher over one request and cannot
		// disagree — which is the property this scenario exists to hold to,
		// spelled out on getServerInfo specifically because /api/v1/admin is
		// what requirementFor keys on. A spelling that routed to the handler
		// while reading as something other than an admin path would not be a
		// mislabelled log line; it would be the build string and the uptime
		// answered to whoever asked.
		//
		// Each spelling lands in one of two consistent outcomes, and both are
		// stated exactly rather than as "not 200". Either the mux cleans the
		// path and reports the node it cleaned to — so the request is
		// classified exactly as the canonical path is, and the caller then gets
		// the refusal or the redirect that classification implies — or it
		// matches no registered route at all and the server's own fallback
		// answers 404 to everyone. What would be a failure is any third
		// outcome: a spelling that reached the handler for a caller holding
		// less than the admin token.
		handler := newHandler(t, api.Options{
			Version:   "1.2.3",
			StartedAt: time.Now().Add(-90 * time.Second),
		})
		device := "Bearer " + harness(t, handler).deviceToken
		admin := "Bearer " + testAdminToken

		tests := []struct {
			name   string
			target string
			// wantNone and wantDevice are the statuses for a request carrying no
			// credential and one carrying a paired device's token.
			wantNone, wantDevice int
			// wantAdmin is the status the admin token gets. It is only read when
			// redirectsTo is empty; a redirect's exact 3xx is net/http's to
			// choose, so the Location is what is pinned instead.
			wantAdmin int
			// redirectsTo is the path the router redirects the admin token to,
			// or empty when it answers rather than redirects.
			redirectsTo string
			// servesInfo records whether the admin token actually reaches the
			// handler, which is what says the spelling is served rather than
			// merely refused consistently.
			servesInfo bool
			// why explains what the spelling is and why its outcome is the safe
			// one, so a failure reads as the property rather than as a status.
			why string
		}{
			{
				name:        "a doubled separator",
				target:      "/api/v1//admin/info",
				wantNone:    http.StatusUnauthorized,
				wantDevice:  http.StatusForbidden,
				redirectsTo: infoPath,
				why: "ServeMux cleans the doubled separator away and reports the node the " +
					"cleaned path matched, so this classifies exactly as the canonical path " +
					"does and the handler that runs is the redirect",
			},
			{
				name:        "a dot segment",
				target:      "/api/v1/./admin/info",
				wantNone:    http.StatusUnauthorized,
				wantDevice:  http.StatusForbidden,
				redirectsTo: infoPath,
				why: "a dot segment is removed by the same cleaning as the doubled separator, " +
					"so the same reasoning applies: classified as the path it cleans to, " +
					"answered with a redirect to it",
			},
			{
				name:   "a percent-encoded segment",
				target: "/api/v1/%61dmin/info",
				// %61 is "a", so this is the admin path written so that a
				// classifier comparing raw text would not see the prefix. The
				// mux unescapes each segment before matching it, so the request
				// routes to the handler — and because the middleware classifies
				// on that same match rather than on the text, it is behind the
				// admin token exactly as the canonical spelling is.
				wantNone:   http.StatusUnauthorized,
				wantDevice: http.StatusForbidden,
				wantAdmin:  http.StatusOK,
				servesInfo: true,
				why: "the segment unescapes to `admin` before it is matched, so this reaches " +
					"the handler — and must reach it behind the same credential",
			},
			{
				name:   "a trailing slash",
				target: infoPath + "/",
				// Not the same path to ServeMux: nothing is registered at it, so
				// the server's own "/" fallback answers, which is the 404 an
				// unrouted path gets. Every caller gets the same answer, which is
				// consistent in the other available way.
				wantNone:   http.StatusNotFound,
				wantDevice: http.StatusNotFound,
				wantAdmin:  http.StatusNotFound,
				why: "no route is registered at the trailing-slash spelling, so the fallback " +
					"answers it the way it answers any path that matches nothing",
			},
			{
				name:   "a case variation",
				target: "/api/v1/ADMIN/info",
				// Literal segments are matched case-sensitively, so this matches
				// nothing. The failure mode worth naming is the opposite one: a
				// router that folded case while isAdminPath did not would serve
				// the handler on a path the classifier read as a device route.
				wantNone:   http.StatusNotFound,
				wantDevice: http.StatusNotFound,
				wantAdmin:  http.StatusNotFound,
				why: "route matching is case-sensitive, so this matches no route at all; a " +
					"router that folded case here while the admin-prefix test did not would " +
					"put the handler behind a device token",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code for no credential, for a
				// device token and for the admin token, the Location header on a
				// redirect, and the absence of uptimeSeconds, streamingUnsigned
				// and version from the first two bodies.
				t.Parallel()

				none := doAs(t, handler, http.MethodGet, tc.target, "")
				if none.Code != tc.wantNone {
					t.Errorf("GET %s with no credential = %d, want %d (body: %s) — %s",
						tc.target, none.Code, tc.wantNone, none.Body, tc.why)
				}
				assertNoBuildDetail(t, none, tc.target, "with no credential")

				withDevice := doAs(t, handler, http.MethodGet, tc.target, device)
				if withDevice.Code != tc.wantDevice {
					t.Errorf("GET %s with a device token = %d, want %d (body: %s) — %s",
						tc.target, withDevice.Code, tc.wantDevice, withDevice.Body, tc.why)
				}
				assertNoBuildDetail(t, withDevice, tc.target, "with a device token")

				withAdmin := doAs(t, handler, http.MethodGet, tc.target, admin)
				switch {
				case tc.redirectsTo != "":
					if withAdmin.Code < 300 || withAdmin.Code > 399 {
						t.Fatalf("GET %s with the admin token = %d, want a redirect (body: %s) — %s",
							tc.target, withAdmin.Code, withAdmin.Body, tc.why)
					}
					if got := withAdmin.Header().Get("Location"); got != tc.redirectsTo {
						t.Errorf("GET %s with the admin token redirects to %q, want %q",
							tc.target, got, tc.redirectsTo)
					}
				case withAdmin.Code != tc.wantAdmin:
					t.Fatalf("GET %s with the admin token = %d, want %d (body: %s) — %s",
						tc.target, withAdmin.Code, tc.wantAdmin, withAdmin.Body, tc.why)
				}

				// The other direction of the same property: a spelling the
				// router serves has to serve the real thing to the operator, or
				// "consistent with the canonical path" would be satisfied by a
				// server that refused every spelling including the right one.
				if !tc.servesInfo {
					assertNoBuildDetail(t, withAdmin, tc.target, "with the admin token")
					return
				}
				var info gen.ServerInfo
				decodeJSON(t, withAdmin, &info)
				if info.UptimeSeconds < 90 {
					t.Errorf("GET %s with the admin token reports UptimeSeconds = %d, want at "+
						"least 90 — this server was started 90 seconds ago, so a smaller number "+
						"means the spelling reached something other than the handler",
						tc.target, info.UptimeSeconds)
				}
			})
		}
	})

	t.Run("both process endpoints answer while the index is closed", func(t *testing.T) {
		// Attributes checked: the status of a library operation as proof the
		// index is unusable, the status and exact key set of the health body,
		// and the status, uptimeSeconds, streamingUnsigned and version of the
		// info body.
		t.Parallel()

		// The contract, health.go and server.go all say these two read the
		// process and touch neither the index nor the mount, and nothing held
		// them to it. Closing the index is the only way to state that as a test:
		// a server whose index is gone still answers both, so neither can be
		// reading it.
		//
		// The index is closed rather than made slow because the property is
		// about reach rather than latency, and because the supervisor's probe is
		// the reason it matters — an answer that depended on a query would turn
		// a NAS reboot or a wedged disk into a restart loop.
		//
		// Closed after newHandler, not before: the harness pairs a real device
		// through the index, and that has to happen while there is one. The
		// second Close in openIndex's own cleanup is a no-op, database/sql
		// returning nil for an already-closed pool.
		db := openIndex(t)
		handler := newHandler(t, api.Options{
			DB:        db,
			Version:   "1.2.3",
			StartedAt: time.Now().Add(-90 * time.Second),
		})
		device := "Bearer " + harness(t, handler).deviceToken
		if err := db.Close(); err != nil {
			t.Fatalf("closing the index: %v", err)
		}

		// The floor first. Everything below is a claim that two endpoints answer
		// without the index, and a stale handle that still worked would satisfy
		// all of it while proving nothing.
		//
		// The refusal comes from the credential lookup rather than from a
		// library operation: the device token is itself resolved through the
		// index (auth.Service.Device looks it up), so authenticate answers 500
		// before GetMovies is ever reached — either way the index is what is
		// unusable, which is what this proves. A weaker check than an exact
		// status (== 200) would accept a mistyped path's 404 just as readily,
		// leaving both claims below resting on nothing.
		if rec := doAs(t, handler, http.MethodGet, "/api/v1/movies", device); rec.Code != http.StatusInternalServerError {
			t.Fatalf("GET /api/v1/movies = %d on a closed index (body: %s), want %d; the index is "+
				"still usable, so nothing below would be evidence that these two endpoints avoid it",
				rec.Code, rec.Body, http.StatusInternalServerError)
		}

		health := doAs(t, handler, http.MethodGet, "/healthz", "")
		if health.Code != http.StatusOK {
			t.Fatalf("GET /healthz on a closed index = %d, want %d (body: %s) — the supervisor "+
				"restarts a container whose probe fails, so a health answer that depended on "+
				"the index would make a slow or unmounted disk a restart loop",
				health.Code, http.StatusOK, health.Body)
		}
		var healthBody map[string]any
		decodeJSON(t, health, &healthBody)
		if got, want := slices.Sorted(maps.Keys(healthBody)), []string{"status"}; !slices.Equal(got, want) {
			t.Errorf("the health body carries %v, want exactly %v", got, want)
		}
		if got, want := healthBody["status"], string(gen.Ok); got != want {
			t.Errorf("health status = %v, want %q — an index that cannot be read is not a "+
				"statement about whether this process is serving", got, want)
		}

		info := doAs(t, handler, http.MethodGet, infoPath, "Bearer "+testAdminToken)
		if info.Code != http.StatusOK {
			t.Fatalf("GET %s on a closed index = %d, want %d (body: %s) — the admin token is "+
				"checked against a configured value rather than looked up, and the three "+
				"fields it answers with are all read from the process",
				infoPath, info.Code, http.StatusOK, info.Body)
		}
		var reported gen.ServerInfo
		decodeJSON(t, info, &reported)
		if reported.UptimeSeconds < 90 {
			t.Errorf("ServerInfo.UptimeSeconds = %d on a closed index, want at least 90 — this "+
				"server was started 90 seconds ago", reported.UptimeSeconds)
		}
		if reported.StreamingUnsigned {
			t.Error("ServerInfo.StreamingUnsigned = true on a closed index, want false — the " +
				"signing key is held by the streamer and an index that cannot be read says " +
				"nothing about it")
		}
		if reported.Version == nil || *reported.Version != "1.2.3" {
			t.Errorf("ServerInfo.Version = %v on a closed index, want the configured %q — the "+
				"build string is a field of the process", reported.Version, "1.2.3")
		}
	})

	t.Run("the info body carries exactly the fields the contract declares", func(t *testing.T) {
		t.Parallel()

		// The counterpart of what /healthz already has: its body is pinned to
		// exactly {status}, so a field added to it fails rather than leaking to
		// whoever can reach the port. This body is answered to the operator
		// alone, so the risk is different but the silence is the same — a key
		// added to ServerInfo would be served by this handler with nothing
		// noticing, and no client generated from the contract would know what to
		// do with it.
		//
		// Asserted against the raw object rather than the decoded struct, which
		// cannot see a key it has no field for — the same reason the health
		// body is checked this way.
		tests := []struct {
			name string
			opts api.Options
			// want is the complete key set the body may carry, sorted.
			want []string
		}{
			{
				name: "a build made outside a release pipeline",
				opts: api.Options{},
				want: []string{"streamingUnsigned", "uptimeSeconds"},
			},
			{
				name: "a build the release pipeline stamped",
				opts: api.Options{Version: "1.2.3"},
				want: []string{"streamingUnsigned", "uptimeSeconds", "version"},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the complete key set of the decoded
				// response object.
				t.Parallel()

				// do() attaches no credential of its own: credentialFor
				// (api_test.go) keys the admin token off the "/api/v1/admin/"
				// prefix infoPath carries.
				rec := do(t, newHandler(t, tc.opts), http.MethodGet, infoPath)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET %s = %d, want %d (body: %s)",
						infoPath, rec.Code, http.StatusOK, rec.Body)
				}

				var body map[string]any
				decodeJSON(t, rec, &body)
				if got := slices.Sorted(maps.Keys(body)); !slices.Equal(got, tc.want) {
					t.Errorf("the info body carries %v, want exactly %v — the contract declares "+
						"three properties and this operation answers with all of them it has; "+
						"a fourth key is a disclosure decision that should fail here until "+
						"somebody writes down what it is",
						got, tc.want)
				}
			})
		}
	})

	t.Run("a clock stepped backward past the start time reports zero rather than a negative uptime", func(t *testing.T) {
		t.Parallel()

		// The uptime subtraction is immune to the wall clock stepping, the
		// running server's own startedAt always carrying a monotonic reading —
		// see connLimiterClockStart's doc in connlimit.go, which records the
		// same guarantee for the same target hardware. What this floor actually
		// guards is Options.StartedAt losing that reading before it reaches
		// here: it is exported, and a Time decoded from JSON or YAML, or one
		// that has been through UTC, Round or Truncate, carries none, which
		// hands the subtraction back to the wall clock and makes a real step
		// visible again. Nothing is broken when the subtraction goes negative:
		// the clock moved, the process did not get younger. But issue #92
		// settled that the contract declares uptimeSeconds non-negative, so
		// what a client is handed has to be floored at zero rather than handed
		// a value its own generated type calls out of range for a duration.
		//
		// The handler measures uptime against Options.Now, so this test
		// supplies a clock that always answers the same instant and places
		// StartedAt relative to it. A start time *after* that instant
		// reproduces a negative subtraction without needing a StartedAt
		// stripped of its monotonic reading, root, or a container whose
		// CLOCK_REALTIME this test may step: neither side carries a monotonic
		// reading, so the subtraction is exactly as negative as offset says —
		// the same number a stripped StartedAt's wall-clock-only subtraction
		// would reach by a different route, not the state a real backward step
		// leaves a monotonic-bearing StartedAt in, which it never can.
		//
		// The fixed clock is also what makes every row exact. Measured against
		// the real clock, the half-second row reported 1 rather than 0 whenever
		// more than half a second passed between building StartedAt and
		// answering the request, which -race on a loaded machine made visible
		// (issue #747).
		//
		// The first row is the other arm of the same floor, kept in the table
		// rather than left to the scenarios above: a floor that clamped every
		// reading to zero would satisfy every other row here.
		at := time.Date(2026, 3, 14, 21, 30, 0, 0, time.UTC)
		tests := []struct {
			name string
			// offset places StartedAt relative to the fixed clock's instant.
			// Negative is a server that really has been up that long; positive
			// reproduces the negative subtraction a stripped-monotonic StartedAt
			// would eventually reach, not a state a real backward clock step can
			// leave a running server in — see this test's own comment above for
			// why.
			offset time.Duration
			// want is the exact uptime the handler reports. Exact for every row,
			// because the clock it is measured against does not move during the
			// request.
			want int64
			// why explains what the row is, so a failure reads as the property
			// rather than as two numbers.
			why string
		}{
			{
				name:   "a clock that never stepped",
				offset: -90 * time.Second,
				want:   90,
				why: "this server really has been up 90 seconds, and a floor that clamped a " +
					"genuine reading would report an appliance that is permanently zero seconds old",
			},
			{
				name:   "a start time of exactly now",
				offset: 0,
				want:   0,
				why: "the boundary between the two arms: the subtraction is exactly zero, " +
					"which neither the floor nor the truncation changes",
			},
			{
				name:   "a step of half a second",
				offset: 500 * time.Millisecond,
				want:   0,
				why: "a sub-second negative subtraction truncates to zero on its way to an " +
					"int64 before the floor is reached, so this pins that the truncation " +
					"rounds towards zero rather than away from it",
			},
			{
				name:   "an offset of five seconds",
				offset: 5 * time.Second,
				want:   0,
				why: "the smallest offset here that reaches the floor with a whole negative " +
					"second in hand: unfloored this reports -5",
			},
			{
				name:   "an offset of an hour",
				offset: time.Hour,
				want:   0,
				why: "the size a stripped-monotonic StartedAt reaching wall-clock drift " +
					"between an unsynced boot and the first NTP correction could plausibly " +
					"produce; unfloored this reports -3600",
			},
			{
				name:   "an offset of ten years",
				offset: 10 * 365 * 24 * time.Hour,
				want:   0,
				why: "far beyond any plausible clock drift, so the floor is shown to hold " +
					"regardless of how large the negative subtraction gets",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, the decoded
				// ServerInfo.UptimeSeconds, and the raw `uptimeSeconds` number
				// of the response body.
				t.Parallel()

				handler := newHandler(t, api.Options{
					Now:       func() time.Time { return at },
					StartedAt: at.Add(tc.offset),
				})
				rec := do(t, handler, http.MethodGet, infoPath)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET %s = %d, want %d (body: %s) — a clock that stepped is not an "+
						"error to report, it is a number to floor",
						infoPath, rec.Code, http.StatusOK, rec.Body)
				}

				var info gen.ServerInfo
				decodeJSON(t, rec, &info)
				if info.UptimeSeconds != tc.want {
					t.Errorf("ServerInfo.UptimeSeconds = %d for a start time %s from the "+
						"clock's now, want %d — %s",
						info.UptimeSeconds, tc.offset, tc.want, tc.why)
				}

				// Read off the wire as well as out of the struct. The generated
				// Go type is a plain int64 and decodes a negative as readily as
				// a positive, so it is the serialized number that says what a
				// client whose own type honours the contract's `minimum: 0` is
				// actually handed.
				var raw map[string]any
				decodeJSON(t, rec, &raw)
				wire, ok := raw["uptimeSeconds"].(float64)
				if !ok {
					t.Fatalf("the info body carries uptimeSeconds = %v (%[1]T), want a number",
						raw["uptimeSeconds"])
				}
				if wire < 0 {
					t.Errorf("the serialized uptimeSeconds is %v, want a non-negative number — "+
						"the contract declares the field with `minimum: 0`, so a client "+
						"generated from it rejects the response rather than reading a "+
						"clock step as a negative duration", wire)
				}
				if int64(wire) != info.UptimeSeconds {
					t.Errorf("the serialized uptimeSeconds is %v but decodes to %d; the wire "+
						"value and the struct field are the same field",
						wire, info.UptimeSeconds)
				}
			})
		}
	})

	t.Run("a server given a clock and no start time measures its uptime from that clock alone", func(t *testing.T) {
		// Attributes checked: the status code and ServerInfo.UptimeSeconds of a
		// request on the unmoved clock, and of a second request after the clock
		// has been advanced 90 seconds.
		t.Parallel()

		// Scenario 4 always passes StartedAt, so it never reaches New's default.
		// This one leaves StartedAt zero, which New fills from Options.Now — the
		// same clock GetServerInfo subtracts it from (issue #747). Defaulted from
		// the real clock instead, the start time and the reading would be
		// measured on two different clocks, and the uptime would be the distance
		// between them.
		//
		// The injected instant is far in the *future* on purpose. A past one
		// would hide a real-clock default: the subtraction would come out
		// negative and the floor would turn it into the 0 the first request
		// expects. A future one turns that same mistake into an uptime of
		// decades. The second request, after the clock moves, is what catches
		// the other half — an uptime read from the real clock rather than from
		// Options.Now does not move when only the injected clock does.
		//
		// The handler newHandler returns builds its server on the first request
		// (see newHandler in api_test.go), which is when the start time is
		// read, so the clock is advanced between the two requests rather than
		// before the first. It is atomic so the reads on whichever goroutine
		// serves a request and the write here never race, whatever the harness
		// does with goroutines.
		at := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
		var elapsed atomic.Int64
		handler := newHandler(t, api.Options{
			Now: func() time.Time { return at.Add(time.Duration(elapsed.Load())) },
		})

		steps := []struct {
			// advance is how far the clock is moved before this request.
			advance time.Duration
			// want is the exact uptime this request reports.
			want int64
			// why explains what the step proves.
			why string
		}{
			{
				advance: 0,
				want:    0,
				why: "the start time defaulted to the injected clock's own now, so nothing " +
					"has elapsed on it yet; any other number is the distance to a second clock",
			},
			{
				advance: 90 * time.Second,
				want:    90,
				why: "the injected clock moved 90 seconds since the start time was read from " +
					"it, so the uptime must be read from that clock as well",
			},
		}
		for _, step := range steps {
			elapsed.Add(int64(step.advance))

			rec := do(t, handler, http.MethodGet, infoPath)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want %d (body: %s)",
					infoPath, rec.Code, http.StatusOK, rec.Body)
			}
			var info gen.ServerInfo
			decodeJSON(t, rec, &info)
			if info.UptimeSeconds != step.want {
				t.Errorf("ServerInfo.UptimeSeconds = %d with the injected clock %s past its "+
					"first reading and no StartedAt, want %d — %s",
					info.UptimeSeconds, time.Duration(elapsed.Load()), step.want, step.why)
			}
		}
	})
}
