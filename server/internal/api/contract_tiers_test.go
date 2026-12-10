// Tests that the routes the server lets a Home Assistant identity reach, and
// the routes it puts under the pairing rate limit, are exactly what
// contracts/openapi.yaml says they are (#1562).
//
// Three hand-kept lists were kept in step by hand alone. approverPatterns
// (ingress.go), together with the requireDevice tier, is what the server lets
// a Home Assistant user identified through Ingress reach; the contract says the
// same thing as every operation whose security names ingressAuth. limitedPatterns
// (auth.go) is what the server counts against the pairing budget; the contract
// says it as every operation declaring a 429. And authenticate's
// requireApprover case assumes every approver route is a limited one, so the
// JSON-only check and the pairing limit have already run when the identity is
// believed. Nothing compared any of the three: a route dropped from one list
// would leave the generated clients told one thing while the server did
// another, or an approver route neither throttled nor CSRF-safe.
//
// Package api_test, from outside the package, for the reason
// contract_auth_test.go gives: each server-side set is observed by sending
// requests through the real handler, never by reading the unexported maps. A
// helper that borrowed them would agree with whatever they said. The contract
// is read with contracttest.Load and parseDocument, as contract_auth_test.go
// reads it.
//
// Scenarios:
//  1. specIngressRoutes reads the operations granting ingressAuth out of a
//     document — checks, per inline document: the exact set of "METHOD /path"
//     keys returned, covering an operation inheriting a global pair that names
//     ingressAuth, an override listing adminAuth and ingressAuth as
//     alternatives, an override naming adminAuth alone, an override of
//     `security: []`, a global block without ingressAuth, a document with no
//     global block, two methods on one path, and non-method keys under a path
//     item.
//  2. specLimitedRoutes reads the operations declaring a 429 out of a document
//     — checks, per inline document: the exact set of "METHOD /path" keys
//     returned, covering a quoted '429' key, an unquoted 429 key, a 429 written
//     as a $ref, responses with neighbouring statuses and a 4XX range but no
//     429, two methods on one path, and non-method keys under a path item.
//  3. the routes a Home Assistant identity reaches on the server are the
//     operations the contract grants ingressAuth — checks: that both sets are
//     non-empty, and the two set differences between the routes that answer
//     401 from the identity proxy with no identity and anything but 401 with
//     only the identity, and the contract's ingressAuth operations.
//  4. the routes the server rate-limits are the operations the contract
//     declares a 429 on — checks: that POST /api/v1/pairing reaches 429 within
//     a bounded number of attempts, that both sets are non-empty, and the two
//     set differences between the routes answering 429 from that spent address
//     and the contract's 429 operations.
//  5. every administration route the identity reaches is rate limited —
//     checks: that at least one route in the server's ingress set sits under
//     /api/v1/admin, and that each such route is in the server's limited set.
//
// Out of scope:
//   - Which scheme each operation declares, and that an adminAuth operation sits
//     under /api/v1/admin. server/contract_test.go (scenarios 4 and 5) holds the
//     contract to its own allowlist and to the admin prefix.
//   - What a request the identity reaches then does. ingress_device_test.go and
//     pairing_approver_test.go drive the device and approver routes with it.
//   - The pairing budget's size, window and per-address keying.
//     ratelimit_test.go and pairing_test.go own those; scenario 4 only spends
//     one address's budget to see which routes share it.
package api_test

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/contracttest"
)

const (
	// ingressScheme is the contract's name for the Home Assistant identity
	// delivered through Ingress (ADR 0038).
	ingressScheme = "ingressAuth"
	// tooManyRequestsKey is the responses key a rate-limited operation
	// declares. YAML decodes both the quoted and the unquoted spelling to it.
	tooManyRequestsKey = "429"
	// pairingAttemptLimit bounds how many requests scenario 4 sends to spend
	// one address's pairing budget: ten times what the server allows, so a
	// budget that grew a little still runs out, and one that never does fails
	// instead of looping.
	pairingAttemptLimit = 10 * pairingBurst
	// adminPathPrefix is the path every administration route sits under,
	// restated rather than read from the package for the reason openRoutes is.
	adminPathPrefix = "/api/v1/admin"
)

// TestSpecIngressRoutes checks how specIngressRoutes reads an operation's
// effective security — scenario 1. Every row expects at least one route, so a
// helper that returned nothing would fail every row rather than pass the ones
// whose point is an exclusion.
func TestSpecIngressRoutes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		doc  string
		want []string
	}{
		{
			name: "an operation with no override inherits a global pair naming ingressAuth",
			doc: `
security:
  - bearerAuth: []
  - ingressAuth: []
paths:
  /api/v1/movies:
    get:
      operationId: listMovies
`,
			want: []string{"GET /api/v1/movies"},
		},
		{
			name: "an override listing adminAuth and ingressAuth as alternatives grants the identity",
			doc: `
security:
  - bearerAuth: []
paths:
  /api/v1/admin/pairing/approve:
    post:
      security:
        - adminAuth: []
        - ingressAuth: []
`,
			want: []string{"POST /api/v1/admin/pairing/approve"},
		},
		{
			name: "an override naming adminAuth alone replaces a global pair and does not grant the identity",
			doc: `
security:
  - bearerAuth: []
  - ingressAuth: []
paths:
  /api/v1/movies:
    get:
      operationId: listMovies
  /api/v1/admin/devices:
    get:
      security:
        - adminAuth: []
`,
			want: []string{"GET /api/v1/movies"},
		},
		{
			name: "an override of an empty list replaces a global pair and does not grant the identity",
			doc: `
security:
  - bearerAuth: []
  - ingressAuth: []
paths:
  /healthz:
    get:
      security: []
  /api/v1/movies:
    get:
      operationId: listMovies
`,
			want: []string{"GET /api/v1/movies"},
		},
		{
			name: "an operation inheriting a global block without ingressAuth does not grant the identity",
			doc: `
security:
  - bearerAuth: []
paths:
  /api/v1/movies:
    get:
      operationId: listMovies
  /api/v1/admin/pairing/preview:
    post:
      security:
        - adminAuth: []
        - ingressAuth: []
`,
			want: []string{"POST /api/v1/admin/pairing/preview"},
		},
		{
			name: "an operation in a document with no global block inherits nothing",
			doc: `
paths:
  /api/v1/movies:
    get:
      operationId: listMovies
  /api/v1/series:
    get:
      security:
        - ingressAuth: []
`,
			want: []string{"GET /api/v1/series"},
		},
		{
			name: "two methods on one path are judged separately",
			doc: `
security:
  - bearerAuth: []
  - ingressAuth: []
paths:
  /api/v1/progress/{id}:
    get:
      operationId: getProgress
    put:
      security:
        - bearerAuth: []
`,
			want: []string{"GET /api/v1/progress/{id}"},
		},
		{
			name: "non-method keys under a path item are not operations",
			doc: `
security:
  - bearerAuth: []
paths:
  /api/v1/subtitles/{id}:
    summary: A subtitle track
    parameters:
      - name: id
        in: path
        required: true
        security:
          - ingressAuth: []
    get:
      security:
        - ingressAuth: []
`,
			want: []string{"GET /api/v1/subtitles/{id}"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the exact set of "METHOD /path" keys returned.
			t.Parallel()

			got := specIngressRoutes(t, parseDocument(t, tc.doc))

			want := setOf(tc.want)
			if extra := missingFrom(got, want); len(extra) > 0 {
				t.Errorf("specIngressRoutes returned %q, which the document does not grant %s", extra, ingressScheme)
			}
			if missing := missingFrom(want, got); len(missing) > 0 {
				t.Errorf("specIngressRoutes did not return %q, which the document grants %s", missing, ingressScheme)
			}
		})
	}
}

// TestSpecLimitedRoutes checks how specLimitedRoutes finds the operations
// declaring a 429 — scenario 2. Every row expects at least one route, for the
// reason TestSpecIngressRoutes gives.
func TestSpecLimitedRoutes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		doc  string
		want []string
	}{
		{
			name: "a quoted 429 key marks the operation limited",
			doc: `
paths:
  /api/v1/pairing:
    post:
      responses:
        "201":
          description: Created.
        '429':
          description: Too many.
  /api/v1/movies:
    get:
      responses:
        "200":
          description: OK.
`,
			want: []string{"POST /api/v1/pairing"},
		},
		{
			name: "an unquoted 429 key marks the operation limited",
			doc: `
paths:
  /api/v1/pairing/claim:
    post:
      responses:
        200:
          description: OK.
        429:
          description: Too many.
`,
			want: []string{"POST /api/v1/pairing/claim"},
		},
		{
			name: "a 429 written as a reference is still a 429",
			doc: `
paths:
  /api/v1/admin/pairing/approve:
    post:
      responses:
        "429":
          $ref: "#/components/responses/TooManyRequests"
`,
			want: []string{"POST /api/v1/admin/pairing/approve"},
		},
		{
			name: "neighbouring statuses and a 4XX range are not a 429",
			doc: `
paths:
  /api/v1/admin/pairing:
    post:
      responses:
        "428":
          description: Precondition required.
        "4XX":
          description: Any client error.
        "4290":
          description: Not a status.
        default:
          description: Anything else.
  /api/v1/admin/pairing/preview:
    post:
      responses:
        "429":
          description: Too many.
`,
			want: []string{"POST /api/v1/admin/pairing/preview"},
		},
		{
			name: "two methods on one path are judged separately",
			doc: `
paths:
  /api/v1/progress/{id}:
    get:
      responses:
        "200":
          description: OK.
    put:
      responses:
        "429":
          description: Too many.
`,
			want: []string{"PUT /api/v1/progress/{id}"},
		},
		{
			name: "non-method keys under a path item are not operations",
			doc: `
paths:
  /api/v1/pairing:
    summary: Pairing
    parameters:
      - name: x
        in: query
        responses:
          "429":
            description: Not an operation's.
    post:
      responses:
        "429":
          description: Too many.
`,
			want: []string{"POST /api/v1/pairing"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the exact set of "METHOD /path" keys returned.
			t.Parallel()

			got := specLimitedRoutes(t, parseDocument(t, tc.doc))

			want := setOf(tc.want)
			if extra := missingFrom(got, want); len(extra) > 0 {
				t.Errorf("specLimitedRoutes returned %q, which the document does not declare a 429 on", extra)
			}
			if missing := missingFrom(want, got); len(missing) > 0 {
				t.Errorf("specLimitedRoutes did not return %q, which the document declares a 429 on", missing)
			}
		})
	}
}

// TestIngressRoutesMatchContract checks that the routes a Home Assistant
// identity reaches on the server are exactly the operations the contract
// grants ingressAuth — scenario 3.
//
// A route the server opens to the identity that the contract does not is a
// widening of what every household member reaches through the sidebar that
// no client was told about; an operation the contract grants the identity that
// the server refuses is one the web client calls through Ingress and is told
// 401.
func TestIngressRoutesMatchContract(t *testing.T) {
	// Attributes checked: that the contract's ingressAuth set and the server's
	// ingress set are each non-empty, and the two set differences between them.
	t.Parallel()

	spec := specIngressRoutes(t, contracttest.Load(t))
	if len(spec) == 0 {
		t.Fatal("contracts/openapi.yaml grants ingressAuth on no operation, want at least the " +
			"device operations — either the contract lost the scheme or specIngressRoutes cannot read it")
	}
	server := serverIngressRoutes(t)

	if extra := missingFrom(server, spec); len(extra) > 0 {
		t.Errorf("reachable with a Home Assistant identity on the server but not in "+
			"contracts/openapi.yaml: %q — the server lets a user through Ingress reach these while "+
			"every generated client is told %s does not apply", extra, ingressScheme)
	}
	if missing := missingFrom(spec, server); len(missing) > 0 {
		t.Errorf("%s in contracts/openapi.yaml but not on the server: %q — the contract tells "+
			"clients a user through Ingress may call these and the server answers 401",
			ingressScheme, missing)
	}
}

// TestLimitedRoutesMatchContract checks that the routes the server counts
// against the pairing budget are exactly the operations the contract declares
// a 429 on — scenario 4.
//
// A route the server limits that the contract does not is a 429 no generated
// client has a branch for; an operation the contract limits that the server
// does not is a bound on guessing a code or the admin token that bounds
// nothing.
func TestLimitedRoutesMatchContract(t *testing.T) {
	// Attributes checked: that the contract's 429 set and the server's limited
	// set are each non-empty, and the two set differences between them.
	t.Parallel()

	spec := specLimitedRoutes(t, contracttest.Load(t))
	if len(spec) == 0 {
		t.Fatal("contracts/openapi.yaml declares a 429 on no operation, want at least the two " +
			"pairing operations — either the contract lost them or specLimitedRoutes cannot read them")
	}
	server := serverLimitedRoutes(t)

	if extra := missingFrom(server, spec); len(extra) > 0 {
		t.Errorf("rate-limited on the server but not in contracts/openapi.yaml: %q — the server "+
			"answers these with 429 and no generated client has a branch for it", extra)
	}
	if missing := missingFrom(spec, server); len(missing) > 0 {
		t.Errorf("declaring a 429 in contracts/openapi.yaml but not limited on the server: %q — "+
			"the contract promises a bound on guessing there that the server does not apply", missing)
	}
}

// TestApproverRoutesAreLimited checks that every administration route the
// identity reaches is under the pairing rate limit — scenario 5.
//
// authenticate's requireApprover case lets the identity through without
// checking the body's type or counting the request, because it relies on the
// limited-route checks having run first. An approver route missing from the
// limited set would therefore be neither throttled nor refused a text/plain
// body, which is the CSRF defence for a credential riding an ambient cookie.
func TestApproverRoutesAreLimited(t *testing.T) {
	// Attributes checked: the number of server ingress routes under
	// /api/v1/admin, and the membership of each in the server's limited set.
	t.Parallel()

	ingress := serverIngressRoutes(t)
	limited := serverLimitedRoutes(t)

	var approvers int
	// Sorted so the failures list routes the same way every run.
	for _, route := range slices.Sorted(maps.Keys(ingress)) {
		_, path, _ := strings.Cut(route, " ")
		if path != adminPathPrefix && !strings.HasPrefix(path, adminPathPrefix+"/") {
			continue
		}
		approvers++
		if !limited[route] {
			t.Errorf("%s accepts a Home Assistant identity in place of the admin token but is not "+
				"rate-limited — authenticate assumes the JSON-only check and the pairing limit ran "+
				"before it believed the identity, so this route is neither throttled nor CSRF-safe", route)
		}
	}
	if approvers == 0 {
		t.Fatal("the identity reaches no route under " + adminPathPrefix + ", so this scenario " +
			"asserted nothing — want at least approvePairing")
	}
}

// specIngressRoutes returns every operation whose effective security grants
// the Home Assistant identity, as the "METHOD /path" pattern the generated
// table registers it under.
//
// The effective security is the operation's own `security` override when it
// has one — an empty list included, which grants nothing — and the document's
// global block otherwise. It grants the identity when one of its requirements
// names ingressAuth: a requirement list is alternatives, so any one of them
// naming the scheme is a way in with the identity.
func specIngressRoutes(t *testing.T, root *yaml.Node) map[string]bool {
	t.Helper()

	global := contracttest.Field(root, "security")
	granted := map[string]bool{}
	eachOperation(t, root, func(route string, operation *yaml.Node) {
		security := contracttest.Field(operation, "security")
		if security == nil {
			security = global
		}
		if namesScheme(security, ingressScheme) {
			granted[route] = true
		}
	})
	return granted
}

// namesScheme reports whether any requirement in a `security` list names
// scheme. A nil list, or anything but a list, names nothing.
func namesScheme(security *yaml.Node, scheme string) bool {
	if security == nil || security.Kind != yaml.SequenceNode {
		return false
	}
	for _, requirement := range security.Content {
		if contracttest.Field(requirement, scheme) != nil {
			return true
		}
	}
	return false
}

// specLimitedRoutes returns every operation that declares a 429 among its
// responses, as the "METHOD /path" pattern the generated table registers it
// under.
func specLimitedRoutes(t *testing.T, root *yaml.Node) map[string]bool {
	t.Helper()

	limited := map[string]bool{}
	eachOperation(t, root, func(route string, operation *yaml.Node) {
		if contracttest.Field(contracttest.Field(operation, "responses"), tooManyRequestsKey) != nil {
			limited[route] = true
		}
	})
	return limited
}

// eachOperation calls visit with every operation in the document and the
// "METHOD /path" pattern it registers under, skipping the keys of a path item
// that are not methods. A document with no `paths` mapping fails the test,
// since it describes no routes to compare.
func eachOperation(t *testing.T, root *yaml.Node, visit func(route string, operation *yaml.Node)) {
	t.Helper()

	paths := contracttest.Field(root, "paths")
	if paths == nil || paths.Kind != yaml.MappingNode {
		t.Fatal("the document has no `paths` mapping, so it describes no operation")
	}
	for i := 0; i+1 < len(paths.Content); i += 2 {
		path, item := paths.Content[i].Value, paths.Content[i+1]
		if item.Kind != yaml.MappingNode {
			continue
		}
		for j := 0; j+1 < len(item.Content); j += 2 {
			method, operation := item.Content[j].Value, item.Content[j+1]
			if operationMethods[method] {
				visit(strings.ToUpper(method)+" "+path, operation)
			}
		}
	}
}

// serverIngressRoutes returns every generated route the server lets a Home
// Assistant identity reach, observed through a fresh handler configured with
// hopOptions().
//
// A route is in the set when, from the identity proxy, it answers 401 with no
// identity and anything but 401 with only the identity: the identity is then
// what let it through. An open route answers the first request too, and an
// admin-only one refuses the second, so neither is counted.
//
// Every request comes from the one proxy address with no X-Forwarded-For, so
// the limited routes among them share one pairing budget: one request to each
// open pairing route and two to each approver route, six in all, stay well
// under its twenty.
func serverIngressRoutes(t *testing.T) map[string]bool {
	t.Helper()

	handler := newHandler(t, hopOptions())
	reached := map[string]bool{}
	for _, pattern := range generatedRoutes(t) {
		method, target := requestFor(pattern)
		body := walkBody(method)

		bare := sendWithHeaders(t, handler, method, target, body, bodyContentType(body), proxyAddr, nil)
		if bare.Code != http.StatusUnauthorized {
			continue
		}
		if rec := asIngressUser(t, handler, method, target, body); rec.Code != http.StatusUnauthorized {
			reached[pattern] = true
		}
	}
	if len(reached) == 0 {
		t.Fatal("the server lets a Home Assistant identity reach no route, so the comparison " +
			"would assert nothing — want at least the device routes")
	}
	return reached
}

// serverLimitedRoutes returns every generated route the server counts against
// the pairing budget, observed through a fresh handler with no proxy
// configured.
//
// One address spends its budget on POST /api/v1/pairing until it is answered
// 429, then sends every generated route with no credential through
// doUncredentialled, a POST carrying the body walkBody gives: the budget is one
// across every limited route and is checked before the credential, so exactly
// the limited routes answer 429.
func serverLimitedRoutes(t *testing.T) map[string]bool {
	t.Helper()

	// The clock is pinned: the limit counts over a one-minute window, and one
	// that reopened between the spending and the walk would let limited routes
	// read as unlimited.
	now := time.Now()
	handler := newHandler(t, api.Options{Now: func() time.Time { return now }})
	// The body `{}` is counted, then refused 400 for its missing name. A valid
	// body would open attempts, and the open-attempt cap (pairing.go) answers
	// the same 429 after four of them, with the budget unspent.
	for attempt := 1; ; attempt++ {
		if attempt > pairingAttemptLimit {
			t.Fatalf("POST /api/v1/pairing was not answered %d after %d attempts from one address, "+
				"so the pairing budget could not be spent", http.StatusTooManyRequests, pairingAttemptLimit)
		}
		if rec := sendAs(t, handler, http.MethodPost, "/api/v1/pairing", `{}`, ""); rec.Code == http.StatusTooManyRequests {
			break
		}
	}

	limited := map[string]bool{}
	for _, pattern := range generatedRoutes(t) {
		if rec := doUncredentialled(t, handler, pattern); rec.Code == http.StatusTooManyRequests {
			limited[pattern] = true
		}
	}
	if len(limited) == 0 {
		t.Fatal("no route answered 429 from an address whose pairing budget was spent, so the " +
			"comparison would assert nothing")
	}
	return limited
}

// walkBody is the body the route walks send with method: an empty JSON object
// for a POST, and nothing otherwise — the body doUncredentialled sends, which
// serverLimitedRoutes uses.
//
// The limited routes refuse a POST with no body, and one not declared JSON,
// with 400 before they look at a credential or count the request (#1565,
// #359). Without a body every limited route would read as one needing no
// credential in serverIngressRoutes, and as one that is not limited in
// serverLimitedRoutes.
func walkBody(method string) string {
	if method == http.MethodPost {
		return `{}`
	}
	return ""
}

// setOf returns routes as a set, for missingFrom.
func setOf(routes []string) map[string]bool {
	set := make(map[string]bool, len(routes))
	for _, route := range routes {
		set[route] = true
	}
	return set
}
