// Tests for contracts/openapi.yaml, the contract all three clients are
// generated from.
//
// Placement note: this file sits at the root of the server module for the same
// reason generate_script_test.go does — its subject is a repository artefact
// rather than server behaviour, and the server module is the only Go module in
// the repo and the only thing `make test` runs. It reaches outside the module
// for the contract and skips (loudly) if the module was extracted without the
// surrounding repository.
//
// Unlike the generate.sh test, this one reads the real checked-in contract
// rather than a t.TempDir() copy. The committed document *is* the subject: a
// copy would only prove that the copy is well-formed.
//
// What this adds over `redocly lint`, which the contract already passes: a
// linter checks that the document is a valid OpenAPI document, and the three
// generators check that it is expressible in their target language. Neither
// checks that it describes *this* API, that its prose is complete, or that its
// list responses are shaped so the generators emit usable types. Those three
// rules are the ones that bite silently, so they are asserted here.
//
// Assertions use the standard library only. gopkg.in/yaml.v3 is the module's
// single dependency and is used purely to parse the document under test — it is
// pure Go with no transitive dependencies, so the cgo-free arm64 cross-compile
// is unaffected. The document is deliberately parsed into generic YAML nodes
// rather than typed structs: typed structs would silently drop anything the
// struct does not model, which is exactly where a missing description hides.
//
// Scenarios:
//  1. every endpoint of the v1 surface is present — checks: the path item, the
//     HTTP method under it, and a non-empty operationId on the operation
//  2. operationIds are unique document-wide — checks: the operationId of every
//     path+method pair, and which routes collide when one repeats
//  3. every operation, request body, response, schema, property, parameter,
//     header and security scheme carries a description (ADR 0007) — checks: the
//     `description` field of each, reported as a complete list of file:line
//     locations, behind a floor that fails if the walk found nothing to walk
//  4. only the two intended operations are unauthenticated — checks: each
//     operation's `security` override against a closed allowlist of getHealth
//     and streamMedia, in both directions
//  5. list responses resolve to named schema components — checks: the `$ref` on
//     the 200 application/json schema of listMovies, listSeries and
//     listContinueWatching, and that each referenced component exists
//
// Out of scope:
//   - Structural validity of the document (`redocly lint` in CI owns that) and
//     anything a JSON Schema of the OpenAPI meta-schema would already reject.
//   - Whether `make generate` reproduces the committed generated trees byte for
//     byte: that needs the generators, which land in issue #3, and a test that
//     shells out to them would be a build check wearing a test's clothes.
//   - Handler-to-operation parity. There are no handlers yet; once there are,
//     the generated ServerInterface makes the compiler enforce it.
//   - The prose itself. That every description exists is checkable; that it is
//     any good is a review question.
package server_test

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// contractPath locates the checked-in contract. repoRoot is declared in
// generate_script_test.go — same package, same walk-up-to-the-Makefile problem —
// so it is reused rather than duplicated here.
func contractPath(t *testing.T) string {
	t.Helper()

	return filepath.Join(repoRoot(t), "contracts", "openapi.yaml")
}

// loadContract parses the contract into a generic node tree and returns its root
// mapping. A missing or unparseable contract is a hard failure rather than a
// skip: repoRoot has already established that the repository is present, so at
// this point the contract is expected to exist.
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

// mapEntry is one key/value pair of a YAML mapping, kept as a pair so callers
// can iterate a mapping in document order — yaml.Node stores mappings as a flat
// key, value, key, value slice, and a Go map would throw the order away. Order
// matters because violations are reported in the order they appear in the file.
type mapEntry struct {
	// key is the mapping key's scalar text.
	key string
	// value is the node the key maps to, of whatever kind.
	value *yaml.Node
}

// entries returns the key/value pairs of a mapping in document order. A nil or
// non-mapping node yields nothing rather than panicking: a structurally broken
// document is redocly's finding to report, not this test's to crash on.
func entries(n *yaml.Node) []mapEntry {
	// A YAML anchor reaches its target through an alias node rather than the
	// mapping itself. Nothing in the contract uses anchors today, but without
	// this the walk would treat an aliased schema as empty: no properties
	// descended, and a false "missing description" on a node that has one.
	if n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	pairs := make([]mapEntry, 0, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		pairs = append(pairs, mapEntry{key: n.Content[i].Value, value: n.Content[i+1]})
	}
	return pairs
}

// field returns the value stored under one key of a mapping, or nil if the node
// is not a mapping or has no such key. Returning nil rather than a zero node
// keeps the callers' "is it there at all?" checks readable.
func field(n *yaml.Node, key string) *yaml.Node {
	for _, e := range entries(n) {
		if e.key == key {
			return e.value
		}
	}
	return nil
}

// text returns a scalar node's content, and "" for anything else — including a
// missing node, so `text(field(n, "description"))` reads as "the description, if
// there is one".
func text(n *yaml.Node) string {
	if n == nil || n.Kind != yaml.ScalarNode {
		return ""
	}
	return n.Value
}

// isRef reports whether a node is a reference. In OpenAPI 3.0 a `$ref` replaces
// the node entirely and any sibling keys are ignored, so such a node inherits
// its description from the target and must never be flagged as missing one.
func isRef(n *yaml.Node) bool {
	return field(n, "$ref") != nil
}

// isOptionalSecurity reports whether a `security` list leaves a request able to
// proceed with no credential at all.
//
// The obvious spelling is an empty list, but it is not the only one: OpenAPI
// makes authentication optional through an *empty requirement object* inside the
// list, so `security: [{}]` and `security: [{}, {bearerAuth: []}]` are both open
// too. Checking only for the empty list would bless either of them.
func isOptionalSecurity(list *yaml.Node) bool {
	if list == nil || list.Kind != yaml.SequenceNode {
		return false
	}
	if len(list.Content) == 0 {
		return true
	}
	for _, requirement := range list.Content {
		if requirement.Kind == yaml.MappingNode && len(requirement.Content) == 0 {
			return true
		}
	}
	return false
}

// firstScheme names the security scheme a requirement list demands, or "" if it
// names none. Every list in this document holds exactly one requirement naming
// exactly one scheme; a document that grew alternatives would need this to
// return a set instead, and the scenario that calls it would need to say which
// alternatives it will accept.
func firstScheme(list *yaml.Node) string {
	if list == nil || list.Kind != yaml.SequenceNode {
		return ""
	}
	for _, requirement := range list.Content {
		for _, scheme := range entries(requirement) {
			return scheme.key
		}
	}
	return ""
}

// securityLists returns every operation-level `security` list in the document,
// so a caller can check the schemes they name without re-walking paths.
func securityLists(root *yaml.Node) []*yaml.Node {
	var found []*yaml.Node
	for _, op := range operations(root) {
		if list := field(op.node, "security"); list != nil && list.Kind == yaml.SequenceNode {
			found = append(found, list)
		}
	}
	return found
}

// operationMethods are the path-item keys that hold an operation object.
// Anything else under a path item — `parameters`, `summary`, `servers`, `$ref` —
// is not an operation and must not be walked as one.
var operationMethods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

// operation is one path+method pair lifted out of the document so scenarios can
// look an operation up by route or by id without re-walking `paths`.
type operation struct {
	// method is the HTTP method lowercased, as the document spells it. route()
	// is what uppercases it for display; comparing these directly against a
	// hand-written "GET" will not match.
	method string
	// path is the path-item key, template placeholders and all.
	path string
	// id is the operationId, or "" when the operation declares none. Callers
	// must handle the empty case rather than assume it: one scenario reports it
	// as a defect and the others deliberately skip past it.
	id string
	// node is the operation object itself, for looking up anything else.
	node *yaml.Node
}

// route renders the operation the way the issue and the router spell it, which
// is also how failures read best: "GET /api/v1/movies".
func (o operation) route() string {
	return strings.ToUpper(o.method) + " " + o.path
}

// operations collects every operation in the document, in document order. Keys
// of a path item that are not in operationMethods are skipped, so `parameters`
// and `summary` are not mistaken for operations. The id of each result is
// whatever operationId held, empty string included.
func operations(root *yaml.Node) []operation {
	var found []operation
	for _, pathEntry := range entries(field(root, "paths")) {
		for _, itemEntry := range entries(pathEntry.value) {
			if !slices.Contains(operationMethods, itemEntry.key) {
				continue
			}
			found = append(found, operation{
				method: itemEntry.key,
				path:   pathEntry.key,
				id:     text(field(itemEntry.value, "operationId")),
				node:   itemEntry.value,
			})
		}
	}
	return found
}

// violation is one node that should carry a description and does not. The
// location is a JSON-pointer-ish path into the document and the line is the
// line in contracts/openapi.yaml, so a developer fixing the contract can go
// straight there.
type violation struct {
	// location is a JSON-pointer-ish path into the document. Not RFC 6901: the
	// slashes inside a path template are left unescaped, because the point is to
	// be read by a person rather than resolved by a tool.
	location string
	// line is the 1-based line in contracts/openapi.yaml. For a block mapping
	// yaml.Node reports the line of its first key, so this can land one line
	// below the key named in location — close enough to navigate by.
	line int
}

// descriptions accumulates the nodes that should carry prose and do not. Its
// zero value is ready to use; missingDescriptions drives the walk that fills it.
//
// It collects rather than failing fast, because someone fixing the contract
// wants the whole list rather than one entry per test run. Not safe for
// concurrent use: every method appends to found without a lock, so each
// goroutine that needs one builds its own.
type descriptions struct {
	// found holds one entry per undescribed node, in walk order until
	// missingDescriptions sorts it by line.
	found []violation
}

// require records a violation when the node has no description, or one that is
// only whitespace. Reference nodes are exempt — they inherit the target's prose.
func (d *descriptions) require(n *yaml.Node, location string) {
	if n == nil || isRef(n) {
		return
	}
	if strings.TrimSpace(text(field(n, "description"))) == "" {
		d.found = append(d.found, violation{location: location, line: n.Line})
	}
}

// schema descends a schema object requiring a description on each of its
// properties.
//
// Two things make a naive recursive walk wrong here, and both are guarded:
// `properties` is only treated as a property map when it is a direct child of a
// schema, so a schema legitimately *named* `properties` nested inside another
// schema's property map is not mistaken for one; and composition members
// (`allOf`, `oneOf`, `anyOf`) and array `items` are schemas in their own right
// but are not properties — their prose belongs to the schema that composes them,
// so they are descended into without being required to carry a description of
// their own.
func (d *descriptions) schema(n *yaml.Node, location string) {
	if n == nil || n.Kind != yaml.MappingNode || isRef(n) {
		return
	}

	// The guard the doc comment promises is the absence of generic recursion:
	// this descends only through known schema keywords, never into arbitrary
	// child mappings. That is what stops a property legitimately named
	// "properties" from being read as a property map. Simplifying this into a
	// walk over every child mapping reintroduces the bug silently, as a false
	// positive on a well-formed contract.
	for _, prop := range entries(field(n, "properties")) {
		at := location + "/properties/" + prop.key
		d.require(prop.value, at)
		d.schema(prop.value, at)
	}

	// These two lists together are every subschema-bearing keyword OpenAPI 3.0
	// allows, which is why they look short against modern JSON Schema. Moving
	// the contract to 3.1 legalises prefixItems, propertyNames, $defs and
	// if/then/else, and coverage would shrink here without a single test failing.
	//
	// additionalProperties may be a boolean rather than a schema; schema() is a
	// no-op on anything that is not a mapping, so no type check is needed here.
	for _, key := range []string{"items", "additionalProperties", "not"} {
		if child := field(n, key); child != nil {
			d.schema(child, location+"/"+key)
		}
	}

	for _, key := range []string{"allOf", "oneOf", "anyOf"} {
		list := field(n, key)
		if list == nil || list.Kind != yaml.SequenceNode {
			continue
		}
		for i, member := range list.Content {
			d.schema(member, fmt.Sprintf("%s/%s/%d", location, key, i))
		}
	}
}

// content descends the schemas of a `content` map — a response body or a request
// body. The media-type entries themselves carry no prose in OpenAPI, so only
// their schemas are walked; today they are all references, but an inline schema
// added later must not escape the property check.
func (d *descriptions) content(holder *yaml.Node, location string) {
	for _, media := range entries(field(holder, "content")) {
		if schema := field(media.value, "schema"); schema != nil {
			d.schema(schema, location+"/content/"+media.key+"/schema")
		}
	}
}

// parameters requires a description on each inline parameter of a list.
// References are skipped: those resolve to components.parameters, which is
// checked directly.
func (d *descriptions) parameters(list *yaml.Node, location string) {
	if list == nil || list.Kind != yaml.SequenceNode {
		return
	}
	for i, param := range list.Content {
		at := fmt.Sprintf("%s/parameters/%d", location, i)
		d.require(param, at)
		if schema := field(param, "schema"); schema != nil {
			d.schema(schema, at+"/schema")
		}
	}
}

// headers requires a description on each header of a `headers` map, and on the
// schema beneath it. Response headers are the one part of the document a client
// author reads while implementing conditional requests and range handling, so
// undescribed ones are worth the same failure as an undescribed property.
func (d *descriptions) headers(m *yaml.Node, location string) {
	for _, header := range entries(m) {
		at := location + "/headers/" + header.key
		d.require(header.value, at)
		if schema := field(header.value, "schema"); schema != nil {
			d.schema(schema, at+"/schema")
		}
	}
}

// missingDescriptions runs the whole walk and returns the violations sorted by
// line, so the report reads top to bottom like the file it is about.
func missingDescriptions(root *yaml.Node) []violation {
	var d descriptions

	for _, pathEntry := range entries(field(root, "paths")) {
		// Parameters may be hoisted to the path item and shared by its
		// operations. Nothing does that today, but it is a routine refactor and
		// the hoisted list would otherwise leave the check entirely.
		d.parameters(field(pathEntry.value, "parameters"), "#/paths/"+pathEntry.key)
	}

	for _, op := range operations(root) {
		at := "#/paths/" + op.path + "/" + op.method
		d.require(op.node, at)
		d.parameters(field(op.node, "parameters"), at)

		if body := field(op.node, "requestBody"); body != nil {
			d.require(body, at+"/requestBody")
			d.content(body, at+"/requestBody")
		}
		for _, response := range entries(field(op.node, "responses")) {
			ras := at + "/responses/" + response.key
			d.require(response.value, ras)
			d.content(response.value, ras)
			d.headers(field(response.value, "headers"), ras)
		}
	}

	components := field(root, "components")
	for _, schema := range entries(field(components, "schemas")) {
		at := "#/components/schemas/" + schema.key
		d.require(schema.value, at)
		d.schema(schema.value, at)
	}
	for _, param := range entries(field(components, "parameters")) {
		at := "#/components/parameters/" + param.key
		d.require(param.value, at)
		if schema := field(param.value, "schema"); schema != nil {
			d.schema(schema, at+"/schema")
		}
	}
	for _, response := range entries(field(components, "responses")) {
		at := "#/components/responses/" + response.key
		d.require(response.value, at)
		d.content(response.value, at)
		d.headers(field(response.value, "headers"), at)
	}
	// Nothing declares a reusable request body today. Walked anyway because one
	// carries both a description and a content map, so adding the first would
	// otherwise slip out of the check unnoticed.
	for _, body := range entries(field(components, "requestBodies")) {
		at := "#/components/requestBodies/" + body.key
		d.require(body.value, at)
		d.content(body.value, at)
	}
	// The inline `headers:` maps on the streaming responses are all $refs into
	// here, and require() exempts refs — so this is the only place a header's
	// prose can be checked at all.
	d.headers(field(components, "headers"), "#/components")
	for _, scheme := range entries(field(components, "securitySchemes")) {
		d.require(scheme.value, "#/components/securitySchemes/"+scheme.key)
	}

	slices.SortStableFunc(d.found, func(a, b violation) int {
		return cmp.Compare(a.line, b.line)
	})
	return d.found
}

// TestContract checks contracts/openapi.yaml as committed — the real file, not
// a copy. See the file header for the scenario list and for what is deliberately
// left to redocly and to the generators.
func TestContract(t *testing.T) {
	t.Parallel()

	// Parsed once and shared: the scenarios only read the tree, so they are safe
	// to run in parallel against it, and re-reading the file three times would
	// only slow the suite down.
	//
	// That safety is an invariant on the helpers, not a property of the tree:
	// every one of them reads Kind, Value, Content and Line and nothing else.
	// Memoising anything onto a yaml.Node — a resolved ref, a description index —
	// turns this sharing into a data race across the parallel scenarios, and it
	// would go unnoticed: the Makefile forces CGO_ENABLED=0 for every go
	// invocation, and -race needs cgo.
	root := loadContract(t)

	t.Run("every endpoint of the v1 surface is defined", func(t *testing.T) {
		t.Parallel()

		// The routes the server is specified to expose, from issue #2. This table
		// is the checklist: an endpoint dropped or renamed in the contract fails
		// here rather than surfacing as a 404 in a client months later.
		//
		// It checks one direction only. An endpoint added to the contract but
		// not added here is asserted on by nothing in this scenario, so extend
		// the table in the same commit as the contract.
		wantRoutes := []struct {
			method string
			path   string
		}{
			{"get", "/healthz"},
			{"get", "/api/v1/movies"},
			{"get", "/api/v1/movies/{id}"},
			{"get", "/api/v1/series"},
			{"get", "/api/v1/series/{id}"},
			{"get", "/api/v1/episodes/{id}"},
			{"get", "/api/v1/continue-watching"},
			{"put", "/api/v1/progress/{type}/{id}"},
			{"get", "/api/v1/items/{type}/{id}/stream-url"},
			{"get", "/stream/{token}"},
			{"get", "/api/v1/images/{id}"},
			{"post", "/api/v1/admin/scan"},
			{"get", "/api/v1/admin/scan/status"},
		}

		defined := make(map[string]operation)
		for _, op := range operations(root) {
			defined[op.route()] = op
		}

		for _, want := range wantRoutes {
			// Built through route() rather than by hand: the map above is keyed
			// by it, so spelling the format twice would mean a change to route()
			// turns every lookup into a "not defined in the contract" failure
			// pointing at the wrong cause.
			route := operation{method: want.method, path: want.path}.route()
			t.Run(route, func(t *testing.T) {
				// Attributes checked: the operation's presence under paths, and its
				// operationId.
				t.Parallel()

				op, ok := defined[route]
				if !ok {
					t.Fatalf("%s is not defined in the contract", route)
				}
				if op.id == "" {
					t.Errorf("%s has no operationId; every generator names its method after it", route)
				}
			})
		}
	})

	t.Run("operationIds are unique across the document", func(t *testing.T) {
		// Attributes checked: the operationId of every path+method pair, and the
		// routes sharing one when a duplicate exists.
		t.Parallel()

		routesById := make(map[string][]string)
		var order []string
		for _, op := range operations(root) {
			if op.id == "" {
				continue // absence is the previous scenario's finding, not this one's
			}
			if _, seen := routesById[op.id]; !seen {
				order = append(order, op.id)
			}
			routesById[op.id] = append(routesById[op.id], op.route())
		}

		for _, id := range order {
			if routes := routesById[id]; len(routes) > 1 {
				t.Errorf("operationId %q is used by %d operations (%s); "+
					"generators derive method names from it and would collide",
					id, len(routes), strings.Join(routes, ", "))
			}
		}
	})

	t.Run("every operation, schema, property and response carries a description", func(t *testing.T) {
		// Attributes checked: the `description` field of every operation, response
		// object, component schema, object-schema property, parameter and reusable
		// response.
		t.Parallel()

		// A floor before the real assertion. entries() yields nothing for a
		// missing or renamed key, which is right locally but composes into a
		// silent pass: rename `paths:` or `components:` and the walk finds
		// nothing to check, reports nothing, and this scenario goes green while
		// asserting precisely nothing.
		if got := len(operations(root)); got == 0 {
			t.Fatal("the walk found no operations at all; `paths` is missing or malformed, " +
				"so a clean run here would mean nothing was checked")
		}
		if got := len(entries(field(field(root, "components"), "schemas"))); got == 0 {
			t.Fatal("the walk found no component schemas; `components.schemas` is missing or malformed, " +
				"so a clean run here would mean nothing was checked")
		}
		// Response headers are all $refs into components.headers, and require()
		// exempts refs — so that map is the only place a header's prose is
		// actually asserted. Losing the key would take the header check with it
		// and leave this scenario green.
		if got := len(entries(field(field(root, "components"), "headers"))); got == 0 {
			t.Fatal("the walk found no component headers; `components.headers` is missing or malformed, " +
				"so no response header's description is being checked at all")
		}

		found := missingDescriptions(root)
		if len(found) == 0 {
			return
		}

		var report strings.Builder
		fmt.Fprintf(&report,
			"%d node(s) carry no description. ADR 0007 makes this prose the API reference "+
				"every generated client inherits, so it is required on all of them:",
			len(found))
		for _, v := range found {
			fmt.Fprintf(&report, "\n  contracts/openapi.yaml:%d\t%s", v.line, v.location)
		}
		t.Error(report.String())
	})

	t.Run("every operation carries the security it is supposed to", func(t *testing.T) {
		// Attributes checked: the global `security` block, and each operation's
		// override — whether it is open, and which scheme it names — against a
		// closed allowlist keyed by operationId.
		t.Parallel()

		// The document sets a global requirement and an operation overrides it.
		// Two are entitled to be open: the health probe, which a supervisor calls
		// without a token, and the stream endpoint, which authenticates on its
		// token's signature instead. The two admin operations must name
		// adminAuth rather than inherit the device token, because a device token
		// must not be able to trigger a full rescan or read the scan report.
		//
		// Without this scenario, an operation added with a stray `security: []`
		// passes every other check in this file: it would have a route, an
		// operationId and a description, and it would be wide open.
		const (
			open      = "" // no authentication at all
			deviceTok = "bearerAuth"
			adminTok  = "adminAuth"
		)
		want := map[string]string{
			"getHealth":     open,
			"streamMedia":   open,
			"startScan":     adminTok,
			"getScanStatus": adminTok,
		}

		// The premise first: every operation without an override inherits the
		// global requirement, so if that block goes missing the whole document is
		// open and a scenario that only inspects overrides reports nothing.
		global := field(root, "security")
		if global == nil || global.Kind != yaml.SequenceNode || len(global.Content) == 0 {
			t.Fatal("the document declares no global `security` requirement, so every operation " +
				"without an override is unauthenticated and the per-operation checks below mean nothing")
		}
		if isOptionalSecurity(global) {
			t.Fatal("the global `security` block contains an empty requirement, which makes " +
				"authentication optional document-wide")
		}

		byId := make(map[string]operation, len(want))
		for _, op := range operations(root) {
			byId[op.id] = op

			got := deviceTok // the global default, unless overridden below
			if security := field(op.node, "security"); security != nil {
				if isOptionalSecurity(security) {
					got = open
				} else {
					got = firstScheme(security)
				}
			}

			expected, listed := want[op.id]
			if !listed {
				expected = deviceTok
			}
			if got == expected {
				continue
			}
			switch {
			case got == open:
				t.Errorf("%s (%s) is unauthenticated; only getHealth and streamMedia may be",
					op.route(), op.id)
			case expected == open:
				t.Errorf("%s (%s) is expected to be unauthenticated but requires %q",
					op.route(), op.id, got)
			default:
				t.Errorf("%s (%s) requires %q, want %q — an admin operation that falls back to the "+
					"device token is reachable by any paired device", op.route(), op.id, got, expected)
			}
		}

		// Sorted so a stale allowlist reports in the same order every run.
		for _, id := range slices.Sorted(maps.Keys(want)) {
			if _, ok := byId[id]; !ok {
				t.Errorf("the allowlist names %q, which no longer exists; prune it rather than "+
					"leaving it to bless a future operation of that name", id)
			}
		}

		// A requirement naming a scheme that does not exist is not an error the
		// document can catch on its own: it reads as valid YAML and as a valid
		// security requirement, and it authenticates nothing. `adminAuht: []`
		// would silently open both admin routes.
		defined := field(field(root, "components"), "securitySchemes")
		for _, list := range append(securityLists(root), global) {
			for _, requirement := range list.Content {
				for _, scheme := range entries(requirement) {
					if field(defined, scheme.key) == nil {
						t.Errorf("a security requirement names %q, which is not defined in "+
							"components.securitySchemes", scheme.key)
					}
				}
			}
		}
	})

	t.Run("list responses resolve to named schema components", func(t *testing.T) {
		t.Parallel()

		// An inline object here is the defect from issue #2: all three generators
		// emit an anonymous type for it, which is unusable as a function parameter
		// or a state type in any of the three languages.
		listOperations := []string{"listMovies", "listSeries", "listContinueWatching"}

		byId := make(map[string]operation)
		for _, op := range operations(root) {
			byId[op.id] = op
		}
		schemas := field(field(root, "components"), "schemas")

		for _, id := range listOperations {
			t.Run(id, func(t *testing.T) {
				// Attributes checked: the $ref on the 200 application/json schema,
				// and the existence of the component it names.
				t.Parallel()

				op, ok := byId[id]
				if !ok {
					t.Fatalf("no operation with operationId %q in the contract", id)
				}

				schema := field(field(field(field(op.node, "responses"), "200"), "content"), "application/json")
				schema = field(schema, "schema")
				if schema == nil {
					t.Fatalf("%s: no 200 application/json schema", id)
				}

				ref := text(field(schema, "$ref"))
				const prefix = "#/components/schemas/"
				if !strings.HasPrefix(ref, prefix) {
					t.Fatalf("%s: the 200 response schema is %q, want a $ref into %s — "+
						"an inline list response makes every generator emit an anonymous type",
						id, ref, prefix)
				}

				name := strings.TrimPrefix(ref, prefix)
				if field(schemas, name) == nil {
					t.Errorf("%s references %s, which is not defined in components.schemas", id, ref)
				}
			})
		}
	})
}
