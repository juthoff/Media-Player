// Tests that what the server leaves open with no credential is exactly what
// contracts/openapi.yaml marks `security: []`.
//
// auth_test.go pins the server's open routes against a list restated by hand,
// and doc.go has long claimed that the contract is held to the same list. Until
// #565 nothing actually compared the two: a sixth operation marked open in the
// contract, or one the server opened without the contract saying so, would
// leave the generated clients and the server disagreeing about which calls need
// a token. This file reads the contract itself and compares it with what the
// real handler answers.
//
// Package api_test, from outside the package, for the reason auth_test.go
// gives: the open set is observed by sending requests through the real chain,
// not by reading the unexported list the middleware consults. The contract is
// parsed into a generic yaml.Node tree, as server/contract_test.go and
// internal/scanner/contract_internal_test.go do, and the small helpers that
// walk it are restated here because a _test.go file cannot be imported across
// packages.
//
// Scenarios:
//  1. specOpenRoutes reads the open operations out of a document — checks, per
//     inline document: the exact set of "METHOD /path" keys returned, covering
//     an operation-level `security: []`, a requirement list holding an empty
//     requirement alone or beside a scheme, a scheme-only override, an
//     operation with no override, two methods on one path, the method key
//     upper-cased in the result, and non-method keys under a path item.
//  2. the routes the server leaves open are the routes the contract marks open
//     — checks: that the contract's global security is a non-empty list with no
//     empty requirement, that the contract's open set is non-empty, the routes
//     answering anything but 401 with no credential that the contract does not
//     mark open, and the operations the contract marks open that answer 401.
package api_test

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/juthoff/Media-Player/server/internal/api"
)

// TestSpecOpenRoutes checks how specOpenRoutes reads an operation's security
// override — scenario 1. Every document carries the global bearer requirement
// the real contract does, and every row expects at least one open operation, so
// a helper that returned nothing would fail every row rather than pass the ones
// whose point is an exclusion.
func TestSpecOpenRoutes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		doc  string
		want []string
	}{
		{
			name: "an operation overriding security with an empty list is open",
			doc: `
security:
  - bearerAuth: []
paths:
  /healthz:
    get:
      security: []
`,
			want: []string{"GET /healthz"},
		},
		{
			name: "an operation whose only requirement is the empty one is open",
			doc: `
security:
  - bearerAuth: []
paths:
  /api/v1/pairing:
    post:
      security:
        - {}
`,
			want: []string{"POST /api/v1/pairing"},
		},
		{
			name: "an empty requirement beside a scheme makes the credential optional, so the operation is open",
			doc: `
security:
  - bearerAuth: []
paths:
  /api/v1/images/{id}:
    get:
      security:
        - {}
        - bearerAuth: []
`,
			want: []string{"GET /api/v1/images/{id}"},
		},
		{
			name: "an override naming only a scheme is not open",
			doc: `
security:
  - bearerAuth: []
paths:
  /healthz:
    get:
      security: []
  /api/v1/admin/devices:
    get:
      security:
        - adminAuth: []
`,
			want: []string{"GET /healthz"},
		},
		{
			name: "an operation with no override inherits the global requirement and is not open",
			doc: `
security:
  - bearerAuth: []
paths:
  /healthz:
    get:
      security: []
  /api/v1/movies:
    get:
      operationId: listMovies
`,
			want: []string{"GET /healthz"},
		},
		{
			name: "two methods on one path are judged separately",
			doc: `
security:
  - bearerAuth: []
paths:
  /api/v1/progress/{id}:
    get:
      security: []
    put:
      operationId: putProgress
`,
			want: []string{"GET /api/v1/progress/{id}"},
		},
		{
			name: "non-method keys under a path item are not operations",
			doc: `
security:
  - bearerAuth: []
paths:
  /stream/{token}:
    summary: The stream endpoint
    description: Range-served bytes.
    parameters:
      - name: token
        in: path
        required: true
        security: []
    get:
      security: []
`,
			want: []string{"GET /stream/{token}"},
		},
		{
			name: "every open operation across several paths is collected",
			doc: `
security:
  - bearerAuth: []
paths:
  /healthz:
    get:
      security: []
  /api/v1/pairing:
    post:
      security: []
  /api/v1/pairing/claim:
    post:
      security: []
  /api/v1/movies:
    get:
      operationId: listMovies
`,
			want: []string{"GET /healthz", "POST /api/v1/pairing", "POST /api/v1/pairing/claim"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the exact set of "METHOD /path" keys returned.
			t.Parallel()

			got := specOpenRoutes(t, parseDocument(t, tc.doc))

			want := make(map[string]bool, len(tc.want))
			for _, route := range tc.want {
				want[route] = true
			}
			if extra := missingFrom(got, want); len(extra) > 0 {
				t.Errorf("specOpenRoutes returned %q, which the document does not mark open", extra)
			}
			if missing := missingFrom(want, got); len(missing) > 0 {
				t.Errorf("specOpenRoutes did not return %q, which the document marks open", missing)
			}
		})
	}
}

// TestOpenRoutesMatchContract checks that the routes the server answers with no
// credential are exactly the operations the contract marks open — scenario 2.
//
// The server's side is observed, not read: every route the generated table
// registers is sent a request carrying no Authorization header, and any answer
// other than 401 means the middleware let it through. A route the server opened
// that the contract does not is a widening nobody declared to the clients; an
// operation the contract opened that the server refuses is one a client will
// call without a token and be told no.
func TestOpenRoutesMatchContract(t *testing.T) {
	// Attributes checked: the shape of the contract's global security, that the
	// contract's open set is non-empty, and the two set differences between the
	// server's open routes and the contract's.
	t.Parallel()

	root := loadContract(t)

	// The comparison below means something only if an operation without an
	// override actually needs a credential. A global requirement that is missing,
	// empty, or holds the empty requirement would make every operation open in
	// the contract's own terms, whatever specOpenRoutes reports.
	global := field(root, "security")
	if global == nil || global.Kind != yaml.SequenceNode || len(global.Content) == 0 {
		t.Fatal("contracts/openapi.yaml: the top-level security is missing or empty, so every " +
			"operation without an override would be open")
	}
	for _, requirement := range global.Content {
		if requirement.Kind != yaml.MappingNode || len(requirement.Content) == 0 {
			t.Fatalf("contracts/openapi.yaml:%d: the top-level security holds an empty "+
				"requirement, which makes the credential optional on every operation", requirement.Line)
		}
	}

	spec := specOpenRoutes(t, root)
	if len(spec) == 0 {
		t.Error("contracts/openapi.yaml marks no operation open, want at least the health probe — " +
			"either the contract lost its `security: []` overrides or specOpenRoutes cannot read them")
	}

	handler := newHandler(t, api.Options{})
	server := make(map[string]bool)
	for _, pattern := range generatedRoutes(t) {
		method, target := requestFor(pattern)
		if rec := doAs(t, handler, method, target, ""); rec.Code != http.StatusUnauthorized {
			server[pattern] = true
		}
	}

	if extra := missingFrom(server, spec); len(extra) > 0 {
		t.Errorf("open on the server but not in contracts/openapi.yaml: %q — the server answers "+
			"these with no credential while every generated client is told they need one", extra)
	}
	if missing := missingFrom(spec, server); len(missing) > 0 {
		t.Errorf("open in contracts/openapi.yaml but not on the server: %q — the contract tells "+
			"clients to call these with no credential and the server answers 401", missing)
	}
}

// missingFrom returns, sorted, the keys of have that are absent from want.
// Sorting keeps the failure message stable from one run to the next.
func missingFrom(have, want map[string]bool) []string {
	var out []string
	for key := range have {
		if !want[key] {
			out = append(out, key)
		}
	}
	slices.Sort(out)
	return out
}

// parseDocument parses an inline YAML document and returns its root mapping,
// the same node loadContract returns for the real contract.
func parseDocument(t *testing.T, body string) *yaml.Node {
	t.Helper()

	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("parse inline document: %v", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		t.Fatal("inline document: expected a single YAML document whose root is a mapping")
	}
	return doc.Content[0]
}

// contractPath locates the checked-in contract by walking up from the test's
// working directory until it finds testdata/openapi.yaml — server/testdata's
// symlink to contracts/openapi.yaml. The contract is opened through that link
// rather than directly because `go test` leaves files opened outside the module
// root out of its cache key, so a direct read would let an edited contract
// pass from the cache (#33); the link's path lies inside the module, and
// os.Stat follows it to the contract's own mtime and size. `go test` runs this
// package from server/internal/api, not the module root. A module checked out
// without the surrounding repository leaves the link dangling, which os.Stat
// does not find, so the caller skips rather than fails.
func contractPath(t *testing.T) string {
	t.Helper()

	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd: %v", err)
	}
	for {
		path := filepath.Join(dir, "testdata", "openapi.yaml")
		if _, err := os.Stat(path); err == nil {
			return path
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Skip("skipping: testdata/openapi.yaml (the link to contracts/openapi.yaml) not found or dangling above this package — " +
				"the server module appears to be checked out without the surrounding repository")
		}
		dir = parent
	}
}

// loadContract parses the contract into a generic node tree and returns its
// root mapping. A missing or unparseable contract is a hard failure rather than
// a skip: contractPath has already established that the file exists, so at
// this point it is expected to parse.
func loadContract(t *testing.T) *yaml.Node {
	t.Helper()

	path := contractPath(t)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(body, &doc); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		t.Fatalf("%s: expected a single YAML document, got %d", path, len(doc.Content))
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		t.Fatalf("%s: expected the document root to be a mapping", path)
	}
	return root
}

// field returns the value stored under one key of a mapping, or nil if the
// node is not a mapping or has no such key. Returning nil rather than a zero
// node keeps the caller's "is it there at all?" check readable.
func field(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// operationMethods are the keys of an OpenAPI path item that name an
// operation. Every other key — summary, description, parameters, servers — is
// shared by the path's operations rather than being one of them.
var operationMethods = map[string]bool{
	"get": true, "put": true, "post": true, "delete": true,
	"options": true, "head": true, "patch": true, "trace": true,
}

// specOpenRoutes returns every operation the document leaves reachable with no
// credential, as the "METHOD /path" pattern the generated table registers it
// under. The contract's only server URL is `/`, so a path key is already the
// full route.
//
// An operation is open when its own `security` override is an empty list, or
// holds an empty requirement: OpenAPI reads a requirement list as alternatives,
// so `[{}, {bearerAuth: []}]` lets a caller with nothing through as surely as
// `[]` does. An operation with no override inherits the global requirement,
// which TestOpenRoutesMatchContract checks is not itself open.
func specOpenRoutes(t *testing.T, root *yaml.Node) map[string]bool {
	t.Helper()

	open := map[string]bool{}
	paths := field(root, "paths")
	if paths == nil || paths.Kind != yaml.MappingNode {
		t.Fatal("the document has no `paths` mapping, so it marks nothing open or closed")
	}
	for i := 0; i+1 < len(paths.Content); i += 2 {
		path, item := paths.Content[i].Value, paths.Content[i+1]
		if item.Kind != yaml.MappingNode {
			continue
		}
		for j := 0; j+1 < len(item.Content); j += 2 {
			method, operation := item.Content[j].Value, item.Content[j+1]
			if !operationMethods[method] {
				continue
			}
			if isOpen(field(operation, "security")) {
				open[strings.ToUpper(method)+" "+path] = true
			}
		}
	}
	return open
}

// isOpen reports whether an operation-level `security` list lets a request
// with no credential through: the list is empty, or one of its alternatives is
// an empty requirement. A nil list is an absent override, which inherits the
// global requirement and so is not open by itself.
func isOpen(security *yaml.Node) bool {
	if security == nil || security.Kind != yaml.SequenceNode {
		return false
	}
	if len(security.Content) == 0 {
		return true
	}
	for _, requirement := range security.Content {
		if requirement.Kind == yaml.MappingNode && len(requirement.Content) == 0 {
			return true
		}
	}
	return false
}
