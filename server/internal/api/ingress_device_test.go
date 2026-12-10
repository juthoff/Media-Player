// Tests for the device operations reached by a Home Assistant user through
// Ingress — the ingressAuth scheme on every bearerAuth operation, issue #1560,
// ADR 0038.
//
// A request the Supervisor's proxy delivers carries the logged-in user's
// X-Remote-User-Id, and that identity alone authorises it: no device token, and
// no device row behind it. The peer test is the one ingressUser already applies
// to approvePairing — the connecting peer must be inside
// Options.IdentityProxies, which since #1584 is a list apart from
// Options.TrustedProxies — and the identity is believed or not exactly as it
// is there. What a device
// operation does with the identity is that of any client: a position goes to
// the one household profile, and a signed stream URL names the user, prefixed
// `homeassistant:`, in its holder slot.
//
// Package api_test, through the real handler, authenticator, streamer and
// index, for the reason pairing_test.go gives. Every scenario configures
// hopOptions() — the ingress proxy (172.30.32.2) trusted as a peer and listed
// as the one identity proxy, the bridge gateway (172.30.32.1) only as a hop —
// unless it is about a server configured otherwise. Requests that carry the harness's device token are the household's
// other clients, and read back what the identity's requests wrote.
//
// Every refusal ends with a control: the same request through the proxy with
// the valid identity, which is answered. Without it, a server that ignored the
// headers everywhere would pass every "refused" case.
//
// Scenarios:
//  1. a library read through the proxy needs no device token — checks, per
//     operation (listMovies, listContinueWatching): the status code; and for
//     listMovies, MovieList.Total, the id of its one item, and that listDevices
//     afterwards holds only the harness device (no device row for the user)
//  2. the identity is believed from no peer but an identity proxy — checks, per
//     peer (a LAN client, the trusted hop, a LAN client naming the proxy in
//     X-Forwarded-For): the status code and Error.Code of listMovies, and the
//     control
//  3. with no trusted proxy configured, the Supervisor's address carries no
//     identity — checks: the status code and Error.Code of listMovies, and that
//     the harness's device token is still answered on the same handler
//  4. an identity the server will not believe authorises nothing — checks, per
//     identity (X-Remote-User-Id twice, an id with a space): the status code and
//     Error.Code of listMovies, and the control
//  5. the identity still reaches no administration — checks, per operation
//     (listDevices, issuePairing, revokeDevice, getServerInfo, startScan,
//     getScanStatus): the status code and Error.Code; that the scanner was
//     asked for no scan; and, as the control, that the same identity approves a
//     pairing on the same handler
//  6. a position written through the proxy is the household's — checks: the
//     status code and Progress.PositionSeconds of upsertProgress, then
//     ContinueWatchingItem.ItemId and .PositionSeconds read with a device token
//  7. a position declared as text is refused and records nothing — checks: the
//     status code and Error.Code of the text/plain write, that continue-watching
//     read with a device token is then empty, and the status code of the same
//     write as JSON
//  8. a stream URL minted through the proxy names the Home Assistant user —
//     checks: the status code and Cache-Control (exactly no-store, #1585) of
//     createStreamUrl and Claims.Holder of the token it signed, with the
//     identity alone and with the identity beside the harness's valid device
//     token; and the status code of playing the URL
//  9. an identity beside a device token nobody holds is still answered —
//     checks: the status code of listMovies, and that the same token alone,
//     from a LAN peer, is refused with 401
//  10. every device operation answers the identity with the title it named —
//     checks, per operation (getMovie, listSeries, getSeries, getEpisode,
//     createStreamUrl and upsertProgress for an episode): the status code, and
//     the response's id (the first item's, for listSeries) or itemId
//  11. no device route refuses a believed identity — checks, per generated
//     route neither open nor under /api/v1/admin: the status code with only the
//     identity (anything but 401), and the same request from the proxy with no
//     identity (401)
//  12. no route the identity reaches changes state on a request a cross-origin
//     page can send — the CSRF guard over the route table: checks, per
//     credentialled POST route, the status code with only the identity for a
//     text/plain body and for no body (never 2xx), that at least one route was
//     walked, and the control (listMovies with the identity, 200)
//  13. an identity with no name still authorises and is attributed by its id —
//     checks, per name header (absent, empty): the status code of
//     createStreamUrl and Claims.Holder of the token it signed
//  14. the identity proxy's address in IPv4-mapped IPv6 form is believed —
//     checks: the status code of listMovies
//  15. a valid device token beside the identity is not marked as seen —
//     checks: Device.lastSeenAt in listDevices before any request (null), after
//     a request carrying both (null), and after one carrying the token alone
//     (set)
//  16. a trusted proxy that is not an identity proxy carries no identity
//     (#1584) — checks: the status code and Error.Code of listMovies with the
//     identity from the trusted proxy, and the status code of the same read
//     with the harness's device token on the same handler
//  17. an identity proxy is believed although it is not a trusted proxy
//     (#1584) — checks, per configuration (no trusted proxy at all, a trusted
//     proxy elsewhere): the status code of listMovies with only the identity,
//     Claims.Holder of a stream URL minted with it, and the status code and
//     Error.Code of listMovies from the same peer with no identity
//
// Out of scope:
//   - How the identity is parsed and bounded. pairing_approver_test.go
//     (scenarios 2 to 5, 12 and 13) drives ingressUser through every edge; the
//     cases scenarios 4, 13 and 14 repeat show only that a device operation
//     consults the same rule.
//   - getSubtitle with a real subtitle. Seeding a cached WebVTT file is
//     subtitle_test.go's business; scenario 11 sends it the identity, which it
//     accepts (404 for an id naming no track).
//   - The web fallback and the open routes. They need no credential, so the
//     identity changes nothing about them: auth_test.go (scenarios 1 and 7)
//     and webui_test.go drive them with none.
//   - Which of a wrong admin token and a valid identity wins on approvePairing.
//     pairing_approver_test.go owns that route.
package api_test

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

const (
	// listMoviesTarget is listMovies' path, the library read most scenarios
	// below drive.
	listMoviesTarget = "/api/v1/movies"
	// continueWatchingTarget is listContinueWatching's path.
	continueWatchingTarget = "/api/v1/continue-watching"
	// ingressHolderPrefix is what createStreamUrl writes before the Home
	// Assistant user id in a stream token's holder slot, so a log line about
	// playback names the person rather than a device that does not exist.
	//
	// Restated rather than read from the package: homeAssistantHolderPrefix in
	// ingress.go is unexported, and ADR 0039 fixes the value it must match.
	ingressHolderPrefix = "homeassistant:"
)

// ingressFixture is a handler configured with the add-on's proxy split over an
// index holding one film and one series of one episode, each with real bytes
// behind it.
type ingressFixture struct {
	// handler is the server's real handler, with the harness's device paired
	// into it.
	handler http.Handler
	// movie is the indexed film.
	movie library.Movie
	// series is the indexed series, the one episode's.
	series library.Series
	// episode is the indexed episode, the first of series' first season.
	episode library.Episode
	// scans is the scanner the server was built with, so a scenario can tell
	// whether a refused startScan reached it.
	scans *stubScanner
}

// newIngressFixture indexes one film and one series of one episode, writes
// their bytes under two real roots, and builds a handler over them from opts —
// hopOptions() unless a scenario is about another configuration. The files are
// real because createStreamUrl stats one before signing, and both roots are
// synced before the streamer is built, since it reads its roots then.
func newIngressFixture(t *testing.T, opts api.Options) ingressFixture {
	t.Helper()

	db := openIndex(t)
	dir := t.TempDir()
	films := seedRootAt(t, db, "Filme", library.TypeMovie, dir)
	// seedMovie names the file after the title, so the bytes go where it said.
	movie := seedMovie(t, db, films, library.Movie{Title: "Casablanca"})
	if err := os.WriteFile(filepath.Join(dir, "Casablanca.mp4"), fixtureBody(), 0o644); err != nil {
		t.Fatalf("writing the film the stream URL will serve: %v", err)
	}

	seriesDir := t.TempDir()
	shows := seedRootAt(t, db, "Serien", library.TypeSeries, seriesDir)
	series := seedSeries(t, db, shows, "Dark")
	season := seedSeason(t, db, series, 1, library.NumberingSeasonRelative)
	episode := seedEpisode(t, db, shows, season, library.Episode{EpisodeNumber: 1, Title: "Geheimnisse"})
	// seedEpisode names the file series/season/number title, as the walk would
	// find it, and seedSeason names the season folder "Staffel 01".
	seasonDir := filepath.Join(seriesDir, "Dark", "Staffel 01")
	if err := os.MkdirAll(seasonDir, 0o755); err != nil {
		t.Fatalf("creating the season folder the episode lives in: %v", err)
	}
	if err := os.WriteFile(filepath.Join(seasonDir, "001 Geheimnisse.mp4"), fixtureBody(), 0o644); err != nil {
		t.Fatalf("writing the episode the stream URL will serve: %v", err)
	}

	scans := &stubScanner{current: scanner.Status{State: scanner.StateIdle}}
	opts.DB = db
	opts.Scanner = scans
	opts.Streamer = newStreamer(t, db, testSigningKey, nil, nil)
	return ingressFixture{
		handler: newHandler(t, opts),
		movie:   movie,
		series:  series,
		episode: episode,
		scans:   scans,
	}
}

// fixtureTarget turns a registered route pattern into a method and a target
// naming the fixture's own titles rather than placeholders: {type} becomes
// movie, an {id} after /episodes/ the episode, after /series/ the series, and
// any other parameter the film.
//
// Real identifiers rather than requestFor's, because the walks below ask what
// a route does once a handler runs, and a handler given an id that names
// nothing answers 404 before it reads a body — which would let a route pass a
// walk for a reason that has nothing to do with what the walk checks. A route
// keyed on some other kind of title still gets the film's id and answers 404;
// that is the walk's known blind spot, named in its doc.
func fixtureTarget(pattern string, f ingressFixture) (method, target string) {
	method, path, _ := strings.Cut(pattern, " ")
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		if !routeParameter.MatchString(segment) {
			continue
		}
		previous := ""
		if i > 0 {
			previous = segments[i-1]
		}
		switch {
		case segment == "{type}":
			segments[i] = "movie"
		case previous == "episodes":
			segments[i] = f.episode.ID
		case previous == "series":
			segments[i] = f.series.ID
		default:
			segments[i] = f.movie.ID
		}
	}
	return method, strings.Join(segments, "/")
}

// isDeviceRoute reports whether a registered pattern is one this file expects
// to require a device token or a Home Assistant identity: neither on
// auth_test.go's open list nor under /api/v1/admin.
//
// Deliberately cruder than the server's own classifier, for the reason
// credentialFor gives: a helper sharing requirementFor would agree with
// whatever it said.
//
// INVARIANT: keep in step with requirementFor's requireDevice tier (auth.go).
// Scenario 11 catches a route wrongly included; one left out goes unwalked.
func isDeviceRoute(pattern string) bool {
	_, path, _ := strings.Cut(pattern, " ")
	return !openRoutes[pattern] && path != "/api/v1/admin" && !strings.HasPrefix(path, "/api/v1/admin/")
}

// asIngressUser sends one request through the trusted proxy carrying the valid
// identity and nothing else — no Authorization header — with body declared as
// JSON when there is one.
func asIngressUser(t *testing.T, handler http.Handler, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()

	return sendWithHeaders(t, handler, method, target, body, bodyContentType(body),
		proxyAddr, identity(haUserID, haUserName))
}

// sendHeaderLines sends one GET for target from remoteAddr carrying one header
// line per entry of lines, each a name and a value, added rather than set so a
// name may repeat. sendWithHeaders cannot say that: a map holds one value per
// header.
func sendHeaderLines(
	t *testing.T,
	handler http.Handler,
	target, remoteAddr string,
	lines [][2]string,
) *httptest.ResponseRecorder {
	t.Helper()

	r := newBodyRequest(http.MethodGet, target, "", "")
	r.RemoteAddr = remoteAddr
	for _, line := range lines {
		r.Header.Add(line[0], line[1])
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec
}

// assertAnswered checks that rec is a 200, naming what was asked in the
// failure so a refusal reads as the missing behaviour it is.
func assertAnswered(t *testing.T, rec *httptest.ResponseRecorder, what string) {
	t.Helper()

	if rec.Code != http.StatusOK {
		t.Fatalf("%s = %d, want %d (body: %s)", what, rec.Code, http.StatusOK, rec.Body)
	}
}

// continueWatching reads listContinueWatching with the harness's device token,
// as another of the household's clients would.
func continueWatching(t *testing.T, handler http.Handler) gen.ContinueWatchingList {
	t.Helper()

	rec := do(t, handler, http.MethodGet, continueWatchingTarget)
	assertAnswered(t, rec, "listContinueWatching with a device token")
	var list gen.ContinueWatchingList
	decodeJSON(t, rec, &list)
	return list
}

// streamHolder verifies the token in a createStreamUrl response with the key
// the fixture signs with, and returns the holder slot it carries and the URL
// the response issued.
func streamHolder(t *testing.T, rec *httptest.ResponseRecorder) (string, string) {
	t.Helper()

	var issued gen.StreamUrl
	decodeJSON(t, rec, &issued)
	signer, err := streaming.NewSigner([]byte(testSigningKey), nil)
	if err != nil {
		t.Fatalf("streaming.NewSigner() = %v, want a signer", err)
	}
	claims, err := signer.Verify(strings.TrimPrefix(issued.Url, "/stream/"))
	if err != nil {
		t.Fatalf("verifying the issued token: %v", err)
	}
	return claims.Holder, issued.Url
}

// TestDeviceOperationsAsHomeAssistantUser checks the ingressAuth scheme on the
// device operations. See the file header for the scenario list.
func TestDeviceOperationsAsHomeAssistantUser(t *testing.T) {
	t.Parallel()

	t.Run("a library read through the proxy needs no device token", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name   string
			target string
		}{
			{name: "listMovies", target: listMoviesTarget},
			{name: "listContinueWatching", target: continueWatchingTarget},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code.
				t.Parallel()

				fixture := newIngressFixture(t, hopOptions())
				assertAnswered(t, asIngressUser(t, fixture.handler, http.MethodGet, tc.target, ""),
					tc.name+" with only a Home Assistant identity")
			})
		}

		t.Run("listMovies answers with the library", func(t *testing.T) {
			// Attributes checked: the status code, MovieList.Total and the id of
			// its one item.
			t.Parallel()

			// A 200 with an empty body would pass the rows above; this is the
			// library the household's devices see.
			fixture := newIngressFixture(t, hopOptions())
			rec := asIngressUser(t, fixture.handler, http.MethodGet, listMoviesTarget, "")
			assertAnswered(t, rec, "listMovies with only a Home Assistant identity")

			var list gen.MovieList
			decodeJSON(t, rec, &list)
			if list.Total != 1 || len(list.Items) != 1 || list.Items[0].Id != fixture.movie.ID {
				t.Errorf("MovieList = %+v, want exactly the film %q", list, fixture.movie.ID)
			}

			// No device stands behind an Ingress request, so none is created for
			// it: an administrator's list holds only the harness's own.
			devices := listedDevices(t, fixture.handler).Items
			if len(devices) != 1 || devices[0].Id != harness(t, fixture.handler).device.ID {
				t.Errorf("listDevices = %+v after an Ingress read, want only the harness device", devices)
			}
		})
	})

	t.Run("the identity is believed from no peer but an identity proxy", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name       string
			remoteAddr string
			// forwardedFor is an X-Forwarded-For value the peer writes, empty
			// for none.
			forwardedFor string
		}{
			{
				// The add-on's published port: a LAN client writes these headers
				// exactly as it likes.
				name:       "a LAN client on the published port",
				remoteAddr: directAddr,
			},
			{
				// A hop is skipped in a header, never trusted as the peer.
				name:       "the bridge gateway, a trusted hop only",
				remoteAddr: gatewayAddr,
			},
			{
				// The identity belongs to the connection, not to an address a
				// header names.
				name:         "a LAN client naming the proxy in X-Forwarded-For",
				remoteAddr:   directAddr,
				forwardedFor: "172.30.32.2",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and Error.Code, and the
				// control.
				t.Parallel()

				fixture := newIngressFixture(t, hopOptions())

				headers := identity(haUserID, haUserName)
				if tc.forwardedFor != "" {
					headers["X-Forwarded-For"] = tc.forwardedFor
				}
				assertRefused(t, sendWithHeaders(t, fixture.handler, http.MethodGet, listMoviesTarget,
					"", "", tc.remoteAddr, headers), http.StatusUnauthorized, "unauthorized")

				// The control: the same headers from the proxy are answered, so the
				// peer is the only thing that differed.
				assertAnswered(t, asIngressUser(t, fixture.handler, http.MethodGet, listMoviesTarget, ""),
					"the control, listMovies with the same identity through the proxy")
			})
		}
	})

	t.Run("with no trusted proxy configured, the Supervisor's address carries no identity", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code of listMovies, and the
		// status code of the same read with a device token.
		t.Parallel()

		// The server's default: 172.30.32.2 is then a peer like any other.
		fixture := newIngressFixture(t, api.Options{})

		assertRefused(t, asIngressUser(t, fixture.handler, http.MethodGet, listMoviesTarget, ""),
			http.StatusUnauthorized, "unauthorized")

		// The handler serves the route at all: a device token is answered.
		assertAnswered(t, do(t, fixture.handler, http.MethodGet, listMoviesTarget),
			"listMovies with the harness's device token")
	})

	t.Run("an identity the server will not believe authorises nothing", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name  string
			lines [][2]string
		}{
			{
				// The Supervisor replaces the header with one value of its own, so
				// a second one is a client's, appended.
				name: "X-Remote-User-Id twice",
				lines: [][2]string{
					{userIDHeader, haUserID},
					{userIDHeader, "0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f"},
					{userNameHeader, haUserName},
				},
			},
			{
				name: "an id containing a space",
				lines: [][2]string{
					{userIDHeader, "4c1d6e0b 9a2f47b8"},
					{userNameHeader, haUserName},
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and Error.Code, and the
				// control.
				t.Parallel()

				fixture := newIngressFixture(t, hopOptions())

				assertRefused(t, sendHeaderLines(t, fixture.handler, listMoviesTarget, proxyAddr, tc.lines),
					http.StatusUnauthorized, "unauthorized")

				assertAnswered(t, asIngressUser(t, fixture.handler, http.MethodGet, listMoviesTarget, ""),
					"the control, listMovies with a believable identity through the proxy")
			})
		}
	})

	t.Run("the identity still reaches no administration", func(t *testing.T) {
		// Attributes checked: per operation, the status code and Error.Code; the
		// scans the scanner was asked for; and, as the control, the status code
		// and Device.approvedBy of an approval by the same identity.
		t.Parallel()

		// Widening the identity to the device operations widens it no further:
		// a household member who can open the sidebar is not thereby trusted to
		// list, issue or revoke devices, read the build, or start a scan.
		fixture := newIngressFixture(t, hopOptions())

		// The control first, through an operation the identity already reaches,
		// so each refusal below is of an identity this server believes.
		session := startSession(t, fixture.handler, "Kitchen tablet")
		approved := assertApprovedBy(t,
			approveWith(t, fixture.handler, session.UserCode, proxyAddr, identity(haUserID, haUserName)),
			haUserID, haUserName)

		tests := []struct {
			name   string
			method string
			target string
			body   string
		}{
			{name: "listDevices", method: http.MethodGet, target: "/api/v1/admin/devices"},
			{
				name: "issuePairing", method: http.MethodPost, target: "/api/v1/admin/pairing",
				body: `{"deviceName":"Smuggled device"}`,
			},
			{name: "revokeDevice", method: http.MethodDelete, target: "/api/v1/admin/devices/" + approved.Id},
			{name: "getServerInfo", method: http.MethodGet, target: "/api/v1/admin/info"},
			{name: "startScan", method: http.MethodPost, target: "/api/v1/admin/scan"},
			{name: "getScanStatus", method: http.MethodGet, target: "/api/v1/admin/scan/status"},
		}

		for _, tc := range tests {
			// Not parallel: every case shares the one handler and scanner the
			// assertions after the loop read.
			rec := asIngressUser(t, fixture.handler, tc.method, tc.target, tc.body)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s with only a Home Assistant identity = %d, want %d (body: %s)",
					tc.name, rec.Code, http.StatusUnauthorized, rec.Body)
				continue
			}
			var body gen.Error
			decodeJSON(t, rec, &body)
			if got, want := body.Code, "unauthorized"; got != want {
				t.Errorf("%s: Error.Code = %q, want %q", tc.name, got, want)
			}
		}

		if asked := fixture.scans.asked(); len(asked) != 0 {
			t.Errorf("the scanner was asked for %d scan(s) by a refused startScan, want none", len(asked))
		}
	})

	t.Run("a position written through the proxy is the household's", func(t *testing.T) {
		// Attributes checked: the status code and Progress.PositionSeconds of
		// upsertProgress, then ContinueWatchingItem.ItemId and .PositionSeconds
		// read with a device token.
		t.Parallel()

		// There is one household profile, and every client writes to it: a
		// title started in the Home Assistant sidebar resumes on the television.
		fixture := newIngressFixture(t, hopOptions())

		rec := asIngressUser(t, fixture.handler, http.MethodPut,
			"/api/v1/progress/movie/"+fixture.movie.ID, `{"positionSeconds":600}`)
		assertAnswered(t, rec, "upsertProgress with only a Home Assistant identity")
		var stored gen.Progress
		decodeJSON(t, rec, &stored)
		if stored.PositionSeconds != 600 {
			t.Errorf("Progress.PositionSeconds = %v, want 600", stored.PositionSeconds)
		}

		list := continueWatching(t, fixture.handler)
		if len(list.Items) != 1 || list.Items[0].ItemId != fixture.movie.ID {
			t.Fatalf("continue-watching read by a device holds %+v, want the film the Home Assistant "+
				"user started", list.Items)
		}
		if got := list.Items[0].PositionSeconds; got != 600 {
			t.Errorf("ContinueWatchingItem.PositionSeconds = %v, want 600", got)
		}
	})

	t.Run("a position declared as text is refused and records nothing", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code of the text/plain
		// write, continue-watching afterwards, and the status code of the same
		// write as JSON.
		t.Parallel()

		// The identity rides Home Assistant's ambient Ingress cookie, so a
		// cross-origin page can send it; a JSON body needs a preflight the
		// server never grants, and text/plain needs none (ADR 0038,
		// Consequences).
		fixture := newIngressFixture(t, hopOptions())
		target := "/api/v1/progress/movie/" + fixture.movie.ID
		body := `{"positionSeconds":600}`

		refused := sendWithHeaders(t, fixture.handler, http.MethodPut, target, body, "text/plain",
			proxyAddr, identity(haUserID, haUserName))
		assertRefused(t, refused, http.StatusBadRequest, "invalid_request")

		if list := continueWatching(t, fixture.handler); len(list.Items) != 0 {
			t.Errorf("continue-watching holds %+v after a refused write, want nothing", list.Items)
		}

		// The control: the same write as JSON is recorded.
		assertAnswered(t, asIngressUser(t, fixture.handler, http.MethodPut, target, body),
			"the control, upsertProgress as JSON with the same identity")
	})

	t.Run("a stream URL minted through the proxy names the Home Assistant user", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// withDeviceToken adds the harness's valid device token beside the
			// identity, which still wins.
			withDeviceToken bool
		}{
			{name: "the identity alone"},
			{name: "the identity beside a valid device token", withDeviceToken: true},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and Cache-Control of
				// createStreamUrl, the Claims.Holder of the token it signed, and
				// the status code of playing the URL.
				t.Parallel()

				fixture := newIngressFixture(t, hopOptions())
				headers := identity(haUserID, haUserName)
				if tc.withDeviceToken {
					headers["Authorization"] = "Bearer " + harness(t, fixture.handler).deviceToken
				}

				rec := sendWithHeaders(t, fixture.handler, http.MethodGet,
					"/api/v1/items/movie/"+fixture.movie.ID+"/stream-url", "", "", proxyAddr, headers)
				assertAnswered(t, rec, "createStreamUrl with a Home Assistant identity")

				// The identity alone needs no Authorization header, and without
				// one RFC 9111 section 3.5 does not keep the response out of a
				// shared cache; only the server's own directive does.
				if got := rec.Header().Get("Cache-Control"); got != "no-store" {
					t.Errorf("createStreamUrl's Cache-Control = %q, want %q — a signed URL minted "+
						"through Ingress must stay out of every cache", got, "no-store")
				}

				// Attribution, not authorisation: the token is a capability on its
				// own, and the holder slot is what a log line about playback reads.
				holder, url := streamHolder(t, rec)
				if want := ingressHolderPrefix + haUserID; holder != want {
					t.Errorf("Claims.Holder = %q, want %q — the Home Assistant user who asked, "+
						"not a device", holder, want)
				}

				played := sendWithHeaders(t, fixture.handler, http.MethodGet, url, "", "", proxyAddr, nil)
				if played.Code != http.StatusOK {
					t.Errorf("playing the issued URL = %d, want %d", played.Code, http.StatusOK)
				}
			})
		}
	})

	t.Run("an identity beside a device token nobody holds is still answered", func(t *testing.T) {
		// Attributes checked: the status code of listMovies with both, and the
		// status code and Error.Code of the token alone from a LAN peer.
		t.Parallel()

		// A request the Supervisor delivered is the Home Assistant user's,
		// whatever the page beside it also sent — as on approvePairing.
		fixture := newIngressFixture(t, hopOptions())
		const unknownToken = "not-a-token-any-device-holds"

		headers := identity(haUserID, haUserName)
		headers["Authorization"] = "Bearer " + unknownToken
		assertAnswered(t, sendWithHeaders(t, fixture.handler, http.MethodGet, listMoviesTarget,
			"", "", proxyAddr, headers), "listMovies with an identity beside an unknown device token")

		// The token on its own is no credential, so the 200 above was the
		// identity's.
		assertRefused(t, sendWithHeaders(t, fixture.handler, http.MethodGet, listMoviesTarget,
			"", "", directAddr, map[string]string{"Authorization": "Bearer " + unknownToken}),
			http.StatusUnauthorized, "unauthorized")
	})

	t.Run("every device operation answers the identity with the title it named", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name   string
			method string
			target func(ingressFixture) string
			// body is sent as JSON when it is not empty.
			body string
			// field is the response member naming the title, read from the
			// first of `items` when inItems is set.
			field   string
			inItems bool
			// want is the identifier field must carry.
			want func(ingressFixture) string
		}{
			{
				name: "getMovie", method: http.MethodGet,
				target: func(f ingressFixture) string { return "/api/v1/movies/" + f.movie.ID },
				field:  "id", want: func(f ingressFixture) string { return f.movie.ID },
			},
			{
				name: "listSeries", method: http.MethodGet,
				target: func(ingressFixture) string { return "/api/v1/series" },
				field:  "id", inItems: true, want: func(f ingressFixture) string { return f.series.ID },
			},
			{
				name: "getSeries", method: http.MethodGet,
				target: func(f ingressFixture) string { return "/api/v1/series/" + f.series.ID },
				field:  "id", want: func(f ingressFixture) string { return f.series.ID },
			},
			{
				name: "getEpisode", method: http.MethodGet,
				target: func(f ingressFixture) string { return "/api/v1/episodes/" + f.episode.ID },
				field:  "id", want: func(f ingressFixture) string { return f.episode.ID },
			},
			{
				name: "createStreamUrl for an episode", method: http.MethodGet,
				target: func(f ingressFixture) string {
					return "/api/v1/items/episode/" + f.episode.ID + "/stream-url"
				},
				field: "itemId", want: func(f ingressFixture) string { return f.episode.ID },
			},
			{
				name: "upsertProgress for an episode", method: http.MethodPut,
				target: func(f ingressFixture) string { return "/api/v1/progress/episode/" + f.episode.ID },
				body:   `{"positionSeconds":600}`,
				field:  "itemId", want: func(f ingressFixture) string { return f.episode.ID },
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, and the response member
				// naming the title asked for.
				t.Parallel()

				// A 200 alone could be any answer; the id is the one asked for, so
				// the identity reached the handler that reads it.
				fixture := newIngressFixture(t, hopOptions())
				rec := asIngressUser(t, fixture.handler, tc.method, tc.target(fixture), tc.body)
				assertAnswered(t, rec, tc.name+" with only a Home Assistant identity")

				object := decodeObject(t, rec)
				if tc.inItems {
					items := arrayAt(t, object, "items")
					if len(items) != 1 {
						t.Fatalf("%s holds %d items, want exactly the fixture's one", tc.name, len(items))
					}
					item, isObject := items[0].(map[string]any)
					if !isObject {
						t.Fatalf("%s's first item is %#v, want an object", tc.name, items[0])
					}
					object = item
				}
				if got, want := object[tc.field], tc.want(fixture); got != want {
					t.Errorf("%s: %s = %#v, want %q", tc.name, tc.field, got, want)
				}
			})
		}
	})

	t.Run("no device route refuses a believed identity", func(t *testing.T) {
		// Attributes checked: per route the walk treats as a device route, the
		// status code with only the identity (anything but 401), and the status
		// code of the same request from the proxy with no identity (401).
		t.Parallel()

		// A walk rather than a list, so a device operation added to the contract
		// later is checked the moment `make generate` registers it. A route
		// answering 400 or 404 here has let the identity through and refused
		// something else; only 401 says the identity was not accepted.
		fixture := newIngressFixture(t, hopOptions())

		var walked int
		for _, pattern := range generatedRoutes(t) {
			if !isDeviceRoute(pattern) {
				continue
			}
			walked++
			method, target := fixtureTarget(pattern, fixture)

			// Not parallel: every route shares the one fixture.
			rec := asIngressUser(t, fixture.handler, method, target, "")
			if rec.Code == http.StatusUnauthorized {
				t.Errorf("%s (%s %s) with only a Home Assistant identity = %d, want anything but %d "+
					"(body: %s) — every device route accepts the identity in a device's place",
					pattern, method, target, rec.Code, http.StatusUnauthorized, rec.Body)
			}

			// The control: without the identity the route asks for a credential,
			// so the answer above was the identity's doing.
			bare := sendWithHeaders(t, fixture.handler, method, target, "", "", proxyAddr, nil)
			if bare.Code != http.StatusUnauthorized {
				t.Errorf("%s (%s %s) from the proxy with no identity = %d, want %d — the walk takes "+
					"it for a device route, and one of those needs a credential",
					pattern, method, target, bare.Code, http.StatusUnauthorized)
			}
		}
		if walked == 0 {
			t.Fatal("the walk found no device route, so it asserted nothing")
		}
	})

	t.Run("no route the identity reaches changes state on a request a cross-origin page can send", func(t *testing.T) {
		// Attributes checked: per credentialled POST route, the status code with
		// only the identity for a text/plain body and for no body at all (never
		// 2xx); the number of POST routes walked; and, as the control, the
		// status code of listMovies with the same identity.
		t.Parallel()

		// The CSRF guard over the route table (#1560's security review). The
		// identity rides Home Assistant's ambient Ingress cookie, so any page the
		// household has open can make a browser send it. A cross-origin page can
		// send GET, HEAD and POST without a preflight, and a POST only with a
		// text/plain, form or multipart body, or none; every other method, and a
		// JSON body, needs a preflight this server never grants. So every route a
		// believed identity reaches that is not a GET must either use another
		// method — upsertProgress is a PUT, revokeDevice a DELETE — or refuse
		// both a text/plain body and a body-less request when it carries only
		// the identity, as approvePairing and previewPairing do.
		//
		// A POST device route added later fails here until someone decides which
		// of those it is: a body-less "mark as watched" POST, say, answers 2xx to
		// the bare request. Routes the identity does not reach (the admin-token
		// ones) pass by refusing it with 401; that is correct, not vacuous, and
		// the control below shows the identity is believed on this handler.
		//
		// The walk's blind spots: the text/plain body is `{}`, so a route whose
		// handler would refuse `{}` as JSON too passes on that refusal
		// (pairing_approver_test.go scenario 9 sends approvePairing a valid
		// body as text/plain); and a route keyed on a kind of title fixtureTarget
		// does not know is sent the film's id and may 404 first. Open routes are
		// not walked: they need no credential, so a cross-origin page reaches
		// them without the identity's help, and #359 covers their bodies.
		fixture := newIngressFixture(t, hopOptions())

		requests := []struct {
			name        string
			body        string
			contentType string
		}{
			{name: "a text/plain body", body: `{}`, contentType: "text/plain"},
			{name: "no body"},
		}

		var walked int
		for _, pattern := range generatedRoutes(t) {
			method, _, _ := strings.Cut(pattern, " ")
			// GET is safe by contract; every method but POST is preflighted.
			if openRoutes[pattern] || method != http.MethodPost {
				continue
			}
			walked++
			_, target := fixtureTarget(pattern, fixture)

			for _, request := range requests {
				// Not parallel: every route shares the one fixture.
				rec := sendWithHeaders(t, fixture.handler, method, target, request.body,
					request.contentType, proxyAddr, identity(haUserID, haUserName))
				if rec.Code >= 200 && rec.Code <= 299 {
					t.Errorf("%s with only a Home Assistant identity and %s = %d, want a refusal "+
						"(body: %s) — a cross-origin page can send this with the household's "+
						"Ingress cookie; refuse a body that is not JSON, or use a method that "+
						"needs a preflight",
						pattern, request.name, rec.Code, rec.Body)
				}
			}
		}
		if walked == 0 {
			t.Fatal("the walk found no credentialled POST route, so it asserted nothing")
		}

		// The control: the identity is believed on this handler, so a refusal
		// above was not merely a proxy nobody trusts.
		assertAnswered(t, asIngressUser(t, fixture.handler, http.MethodGet, listMoviesTarget, ""),
			"the control, listMovies with the same identity through the proxy")
	})

	t.Run("an identity with no name still authorises and is attributed by its id", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name    string
			headers map[string]string
		}{
			{name: "no X-Remote-User-Name", headers: map[string]string{userIDHeader: haUserID}},
			{name: "an empty X-Remote-User-Name", headers: identity(haUserID, "")},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code of createStreamUrl and
				// Claims.Holder of the token it signed.
				t.Parallel()

				// The id stands in for a missing name, and the name is no part of
				// the attribution either way: the holder slot is the id's.
				fixture := newIngressFixture(t, hopOptions())
				rec := sendWithHeaders(t, fixture.handler, http.MethodGet,
					"/api/v1/items/movie/"+fixture.movie.ID+"/stream-url", "", "", proxyAddr, tc.headers)
				assertAnswered(t, rec, "createStreamUrl with an identity and "+tc.name)

				holder, _ := streamHolder(t, rec)
				if want := ingressHolderPrefix + haUserID; holder != want {
					t.Errorf("Claims.Holder = %q, want %q", holder, want)
				}
			})
		}
	})

	t.Run("the identity proxy's address in IPv4-mapped IPv6 form is believed", func(t *testing.T) {
		// Attributes checked: the status code of listMovies.
		t.Parallel()

		// A dual-stack listener can report the IPv4 proxy in its mapped form;
		// trust is decided on the unmapped address, here as on approvePairing.
		fixture := newIngressFixture(t, hopOptions())
		assertAnswered(t, sendWithHeaders(t, fixture.handler, http.MethodGet, listMoviesTarget,
			"", "", mappedProxyAddr, identity(haUserID, haUserName)),
			"listMovies with the identity from "+mappedProxyAddr)
	})

	t.Run("a valid device token beside the identity is not marked as seen", func(t *testing.T) {
		// Attributes checked: Device.lastSeenAt of the harness device in
		// listDevices before any request, after a request carrying both the
		// identity and its token, and, as the control, after one carrying the
		// token alone.
		t.Parallel()

		// The token beside the identity is not examined, so no device is marked
		// as seen by a request that did not need it. listDevices goes through
		// the admin token, which looks no device up.
		fixture := newIngressFixture(t, hopOptions())
		h := harness(t, fixture.handler)

		if seen := listedDevice(t, fixture.handler, h.device.ID).LastSeenAt; seen != nil {
			t.Fatalf("Device.lastSeenAt = %s before the device made any request, want null", seen)
		}

		headers := identity(haUserID, haUserName)
		headers["Authorization"] = "Bearer " + h.deviceToken
		assertAnswered(t, sendWithHeaders(t, fixture.handler, http.MethodGet, listMoviesTarget,
			"", "", proxyAddr, headers), "listMovies with the identity beside a valid device token")

		if seen := listedDevice(t, fixture.handler, h.device.ID).LastSeenAt; seen != nil {
			t.Errorf("Device.lastSeenAt = %s after a request the identity authorised, want null — "+
				"the token beside it was not what let it in", seen)
		}

		// The control: the token alone marks the device, so the null above was
		// not a stamp this handler never writes.
		assertAnswered(t, do(t, fixture.handler, http.MethodGet, listMoviesTarget),
			"the control, listMovies with the device token alone")
		if listedDevice(t, fixture.handler, h.device.ID).LastSeenAt == nil {
			t.Error("Device.lastSeenAt is still null after the device's own request, want a stamp")
		}
	})

	t.Run("a trusted proxy that is not an identity proxy carries no identity", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code of listMovies with
		// the identity from the trusted proxy, and the status code of the same
		// read with the harness's device token.
		t.Parallel()

		// Issue #1584: trusting a proxy's X-Forwarded-For says nothing about
		// whether it rewrites X-Remote-User-Id. With IdentityProxies empty, the
		// Supervisor's own address is a trusted proxy and still no identity.
		fixture := newIngressFixture(t, api.Options{
			TrustedProxies: hopOptions().TrustedProxies,
			TrustedHops:    hopOptions().TrustedHops,
		})

		assertRefused(t, asIngressUser(t, fixture.handler, http.MethodGet, listMoviesTarget, ""),
			http.StatusUnauthorized, "unauthorized")

		// The handler serves the route at all: a device token is answered.
		assertAnswered(t, do(t, fixture.handler, http.MethodGet, listMoviesTarget),
			"listMovies with the harness's device token")
	})

	t.Run("an identity proxy is believed although it is not a trusted proxy", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// trusted is Options.TrustedProxies, never holding the peer.
			trusted []netip.Prefix
		}{
			{name: "with no trusted proxy at all", trusted: nil},
			{
				name:    "beside a trusted proxy elsewhere",
				trusted: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code of listMovies with only the
				// identity, Claims.Holder of the stream URL minted with it, and
				// the status code and Error.Code of listMovies from the same peer
				// with no identity.
				t.Parallel()

				// The two lists are independent: the peer delivering the identity
				// need not be one whose X-Forwarded-For is read.
				fixture := newIngressFixture(t, api.Options{
					TrustedProxies:  tc.trusted,
					IdentityProxies: []netip.Prefix{netip.MustParsePrefix("172.30.32.2/32")},
				})

				assertAnswered(t, asIngressUser(t, fixture.handler, http.MethodGet, listMoviesTarget, ""),
					"listMovies with only a Home Assistant identity from an identity proxy")

				rec := asIngressUser(t, fixture.handler, http.MethodGet,
					"/api/v1/items/movie/"+fixture.movie.ID+"/stream-url", "")
				assertAnswered(t, rec, "createStreamUrl with only a Home Assistant identity")
				if holder, _ := streamHolder(t, rec); holder != ingressHolderPrefix+haUserID {
					t.Errorf("Claims.Holder = %q, want %q", holder, ingressHolderPrefix+haUserID)
				}

				// The control: the same peer without the identity is asked for a
				// credential, so the answers above were the identity's.
				assertRefused(t, sendWithHeaders(t, fixture.handler, http.MethodGet, listMoviesTarget,
					"", "", proxyAddr, nil), http.StatusUnauthorized, "unauthorized")
			})
		}
	})
}
