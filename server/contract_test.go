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
// What this adds over `redocly lint`, which `make lint-contract` runs as part
// of `make test` (#32): a linter checks that the document is a valid OpenAPI
// document, and the three generators check that it is expressible in their
// target language. Neither
// checks that it describes *this* API, that its prose is complete, or that its
// list responses are shaped so the generators emit usable types. Those three
// rules are the ones that bite silently, so they are asserted here.
//
// Assertions use the standard library only. go.yaml.in/yaml/v3 is used purely to
// parse the document under test — it is pure Go with no transitive
// dependencies, so the cgo-free arm64 cross-compile is unaffected. The document
// is deliberately parsed into generic YAML nodes rather than typed structs:
// typed structs would silently drop anything the struct does not model, which is
// exactly where a missing description hides.
//
// Scenarios:
//  1. every endpoint of the v1 surface is present, and nothing else is — checks:
//     the path item, the HTTP method under it, and a non-empty operationId on the
//     operation; and, in the other direction, that every operation in the
//     contract is listed in the route table (#78)
//  2. operationIds are unique document-wide — checks: the operationId of every
//     path+method pair, and which routes collide when one repeats
//  3. every operation, request body, response, schema, property, parameter,
//     header and security scheme carries a description (ADR 0007) — checks: the
//     `description` field of each, reported as a complete list of file:line
//     locations, behind a floor that fails if the walk found nothing to walk
//  4. every operation carries the security it is supposed to — checks: that the
//     global `security` block is exactly the alternatives bearerAuth then
//     ingressAuth (ADR 0038, #1560), and each operation's `security` override
//     against a closed allowlist, in both directions: that only getHealth,
//     streamMedia, getImage, startPairing and claimPairing are unauthenticated,
//     that the six admin-only operations under /api/v1/admin name adminAuth
//     rather than inheriting that pair, that approvePairing and previewPairing
//     name adminAuth or ingressAuth, and that every other operation inherits
//     the pair
//  5. an operation that declares the admin token sits where the middleware looks
//     for it — checks: every operation's resolved security scheme against its
//     path, in both directions — that each operation resolving to adminAuth sits
//     under /api/v1/admin, and that each operation under that prefix resolves to
//     adminAuth rather than inheriting the device token; and for an operation
//     whose security is an alternatives list (approvePairing, previewPairing,
//     #1562), that it sits under the prefix if it names adminAuth among its
//     alternatives, and names adminAuth among them if it sits under the prefix
//  6. the unauthenticated health probe discloses nothing but a status — checks:
//     the `$ref` on getHealth's 200 application/json schema, and the
//     `properties` and `required` key sets of the HealthStatus component
//  7. list responses resolve to named schema components — checks: the `$ref` on
//     the 200 application/json schema of listMovies, listSeries,
//     listContinueWatching and listDevices, and that each referenced component
//     exists
//  8. the pairing codes never travel in a path or a query — checks: the
//     `parameters` list of startPairing, claimPairing, approvePairing,
//     previewPairing and issuePairing, the `parameters` hoisted onto their path
//     items, and their path templates
//  9. the rate-limited operations, and only they, declare a 429 — checks, in
//     both directions: the `'429'` entry under the responses of startPairing,
//     claimPairing, approvePairing and previewPairing, and that the response
//     component it references exists; and that no other operation's responses carry a
//     `'429'`, behind a floor that fails if the walk found no operations
//  10. every operation declares a 500 referencing InternalError — checks: the
//     `'500'` entry under every operation's responses, that its `$ref` is
//     exactly `#/components/responses/InternalError` rather than an inline
//     response, and that the component resolves to the `Error` schema
//  11. every request body is closed to unknown fields — checks, for every
//     requestBody in the document: the `$ref` on its media-type schema, the
//     existence of the component it names, and that component's
//     `additionalProperties`, behind a floor that fails if the walk found no
//     request bodies
//  12. each closed request body declares exactly the properties written here —
//     checks: the ordered property set of every request-body schema against a
//     table that must name each one the document uses, and on PairingClaim and
//     PairingApproval that the other operation's code is absent. Because the
//     server binds a field name in any case (#99, ADR 0018), this set is also every name
//     a client may send and have bound
//  13. no closed request body declares two names that differ only in case —
//     checks: every pair of property names within each distinct closed
//     request-body schema under strings.EqualFold, behind a floor that fails if
//     the walk found no closed bodies
//  14. the conditional and range headers a media operation accepts are declared —
//     checks, for streamMedia, getImage and getSubtitle: that a parameter of each named
//     header is declared at all, its `in`, its `required`, and that every
//     reference among their parameters names a component that exists — over the
//     operation's own `parameters` merged with the ones hoisted onto its path
//     item
//  15. the operator-only build detail declares exactly the fields its clients
//     read — checks: the `$ref` on getServerInfo's 200 application/json schema,
//     and the `properties` and `required` key sets of the ServerInfo component.
//     The other half of scenario 6: that one pins what the unauthenticated
//     probe may say, this one pins what the operation the detail moved to must
//     go on saying
//  16. every operation declares a 421 referencing MisdirectedRequest — checks:
//     the `'421'` entry under every operation's responses, that its `$ref` is
//     exactly `#/components/responses/MisdirectedRequest`, and that the
//     component resolves to the `Error` schema. Scenario 10 and this one share
//     a table: the server refuses a host name a DNS-rebinding page could carry
//     before it looks at the route (#372), so every operation can answer it
//  17. getSubtitle answers a WebVTT file and is no longer a stub — checks: that
//     the 200 declares a `text/vtt` content entry, that its `Cache-Control`
//     header is a `$ref` to `#/components/headers/SubtitleCacheControl`, that
//     the operation declares no `'501'`, and that `components.responses` holds
//     no `NotImplemented` component left behind by the stub
//  18. a file's media details list its audio and subtitle tracks — checks: that
//     MediaInfo's `required` names `audioTracks` and `subtitleTracks`, that
//     each property is `type: array`, that its `items` refer to the AudioTrack
//     and SubtitleTrack components respectively, and that both components
//     exist
//  19. schemeAlternatives, the reading scenario 4 applies to an operation
//     granted several credentials, on literal `security` lists — checks: the
//     names and ok it returns for no node, a mapping, an empty list, one and
//     two alternatives in either order, an empty requirement among them, and a
//     requirement naming two schemes alone or after a valid one
//  20. createStreamUrl declares that its 200 is never stored (#1585) — checks:
//     that the 200's `Cache-Control` header is a `$ref` to
//     `#/components/headers/NoStoreCacheControl`, and that
//     `components.headers` holds that component
//
// Out of scope:
//   - Structural validity of the document (`make lint-contract` owns that) and
//     anything a JSON Schema of the OpenAPI meta-schema would already reject.
//   - Whether `make generate` reproduces the committed generated trees byte for
//     byte: that needs the generators, which land in issue #3, and a test that
//     shells out to them would be a build check wearing a test's clothes.
//   - Handler-to-operation parity. The generated ServerInterface makes the
//     compiler enforce it: internal/api asserts it implements that interface,
//     so an operation added here fails the build until a handler exists.
//   - Whether an operation's parameter list is *exactly* what is expected, the
//     way scenario 12 pins a property set. Scenario 14 states a required subset
//     instead: a dropped declaration takes a header out of three generated
//     clients while the server goes on honouring it, whereas an optional one
//     added later is documented and additive, so pinning the whole list would
//     fail on benign edits without guarding anything more.
//   - The `schema` of those header parameters, `maxLength` included. The
//     contract says of RangeHeader's bound that it "describes the contract; it
//     is not self-enforcing" — the server applies its own limit
//     (streaming.MaxRangeLength), so a number asserted here would be one no code
//     reads.
//   - The prose itself. That every description exists is checkable; that it is
//     any good is a review question.
package server_test

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/juthoff/Media-Player/server/internal/contracttest"
)

// contractPath locates the checked-in contract through testdata/openapi.yaml,
// the module's symlink to contracts/openapi.yaml. `go test` leaves files opened
// outside the module root out of its cache key, so reading the contract
// directly would let a bare `go test ./...` report a stale cached pass after a
// contract edit (#33); the link's path lies inside the module, and the cache
// stats it through to the contract's own mtime and size. The path is relative
// because `go test` runs this package from the module root. repoRoot, declared
// in generate_script_test.go, is still called first so that a module checked
// out without the surrounding repository — where the link dangles — skips
// rather than fails.
//
// internal/contracttest.Path reaches the same link for the packages below the
// module root, by walking up to it and skipping where it finds none. This
// package names the link itself instead: with the repository present, a link
// that is missing is a failure here, not a skip.
func contractPath(t *testing.T) string {
	t.Helper()

	repoRoot(t)
	return filepath.Join("testdata", "openapi.yaml")
}

// loadContract parses the contract into a generic node tree and returns its root
// mapping, through contracttest.LoadFile. A missing or unparseable contract is a
// hard failure rather than a skip: repoRoot has already established that the
// repository is present, so at this point the contract is expected to exist.
func loadContract(t *testing.T) *yaml.Node {
	t.Helper()

	return contracttest.LoadFile(t, contractPath(t))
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

// soleScheme names the one security scheme a requirement list demands. ok is
// false if the list does not have that shape — no scheme, or more than one way
// to satisfy it.
//
// The distinction is the whole point rather than pedantry about YAML. A list of
// several requirements is an *alternatives* list in OpenAPI: `security:
// [{adminAuth: []}, {bearerAuth: []}]` on revokeDevice means either credential
// gets in, so a device token would revoke devices. That list is not empty and
// holds no empty requirement, so isOptionalSecurity calls it closed; returning
// the first scheme found would report `adminAuth` and the allowlist would agree
// with itself while the route stood open to any paired device. Two schemes
// inside one requirement are the opposite — both required at once — which this
// document has no use for either.
//
// So a list that is not exactly one requirement naming exactly one scheme is
// reported rather than summarised, and the caller fails on it. A document that
// genuinely wants alternatives has to come back here and say which it accepts.
func soleScheme(list *yaml.Node) (name string, ok bool) {
	if list == nil || list.Kind != yaml.SequenceNode || len(list.Content) != 1 {
		return "", false
	}
	named := entries(list.Content[0])
	if len(named) != 1 {
		return "", false
	}
	return named[0].key, true
}

// schemeAlternatives names, in document order, the schemes an alternatives
// list accepts: one requirement per alternative, each naming exactly one scheme.
// ok is false for any other shape — no list, an empty or optional requirement,
// or a requirement naming several schemes at once — so a caller comparing the
// result against what it expects cannot be satisfied by a list that also opens
// the route or demands a combination nobody listed.
//
// It exists for the operations the allowlist below explicitly grants more than
// one credential, which soleScheme's doc says must "come back here and say
// which it accepts", and since #1560 for the global block itself, which is
// the pair bearerAuth or ingressAuth.
func schemeAlternatives(list *yaml.Node) (names []string, ok bool) {
	if list == nil || list.Kind != yaml.SequenceNode || len(list.Content) == 0 {
		return nil, false
	}
	for _, requirement := range list.Content {
		named := entries(requirement)
		if len(named) != 1 {
			return nil, false
		}
		names = append(names, named[0].key)
	}
	return names, true
}

// effectiveScheme resolves the one security scheme an operation actually
// demands: whatever its own `security` override names, and the inherited
// requirement when it declares no override. An empty name with ok true is an
// operation open to a caller carrying no credential at all.
//
// ok is false for an override soleScheme cannot reduce to a single scheme, and
// the caller must not treat that as any particular scheme — see soleScheme for
// why an alternatives list is reported rather than summarised. Both scenarios
// that care about schemes go through here so that one reading of a `security`
// block serves both: a resolver that disagreed with itself would let one
// scenario bless what the other forbids.
//
// inherited need not name a scheme: scenario 4 passes inheritedPair, the global
// alternatives as one string, which no single-scheme override can equal.
func effectiveScheme(op operation, inherited string) (name string, ok bool) {
	security := field(op.node, "security")
	if security == nil {
		return inherited, true
	}
	if isOptionalSecurity(security) {
		return "", true
	}
	return soleScheme(security)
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

// requestBody is one operation's request body for one media type, resolved to
// the component schema behind it.
type requestBody struct {
	// op is the operation the body belongs to, kept whole so a failure can name
	// the route as well as the schema.
	op operation
	// mediaType is the key under `content`, so that a document which grows a
	// second representation of the same body reports which one is at fault.
	mediaType string
	// ref is the raw `$ref` text on the media type's schema, or "" when the
	// schema is written inline. Inline is a finding in its own right rather than
	// a case to handle: a rule about a named component cannot be stated about a
	// body that has no name.
	ref string
	// name is the component name ref points at, or "" when ref is not a
	// reference into components.schemas.
	name string
	// schema is the component node ref resolves to, or nil when it resolves to
	// nothing — which is a dangling reference and a finding of its own.
	schema *yaml.Node
}

// requestBodies collects every operation request body in the document, one
// entry per media type, in document order.
//
// Only references into `#/components/schemas/` are resolved. That is every
// reference the document uses and the only shape the closure rule is stated
// about; anything else comes back with a nil schema and is reported by the
// caller rather than silently skipped.
//
// Reusable bodies under `components.requestBodies` are not followed. Nothing
// declares one today, and an entry whose `content` sits behind a `$ref` would
// arrive here with no media types at all — so the caller's floor on the total
// count is what would catch the day that changes.
func requestBodies(root *yaml.Node) []requestBody {
	const prefix = "#/components/schemas/"
	schemas := field(field(root, "components"), "schemas")

	var found []requestBody
	for _, op := range operations(root) {
		body := field(op.node, "requestBody")
		if body == nil {
			continue
		}
		for _, media := range entries(field(body, "content")) {
			entry := requestBody{op: op, mediaType: media.key}
			entry.ref = text(field(field(media.value, "schema"), "$ref"))
			if name, isComponent := strings.CutPrefix(entry.ref, prefix); isComponent {
				entry.name = name
				entry.schema = field(schemas, name)
			}
			found = append(found, entry)
		}
	}
	return found
}

// declaredParameter is one parameter that applies to an operation, resolved to
// whatever a `$ref` pointed at.
type declaredParameter struct {
	// name is the parameter's `name` — the header, path or query key as it goes
	// on the wire, and what both generators derive their field and property
	// names from. Empty when ref resolved to nothing.
	name string
	// in is the parameter's location: `header`, `path` or `query`.
	in string
	// required is `required` as the document spells it, and "" when the key is
	// absent. Kept as text rather than as a bool so "absent" and "false" — which
	// mean the same thing to every generator — stay distinguishable from a value
	// that is neither.
	required string
	// ref is the raw `$ref` text, or "" for an inline parameter. Kept so a
	// reference into nothing is reported as the dangling reference it is rather
	// than as a parameter nobody declared.
	ref string
	// resolved is false only for a ref naming no component. An inline parameter
	// is resolved by definition.
	resolved bool
}

// declaredParameters collects every parameter that applies to an operation: the
// ones on the operation object and the ones hoisted onto its path item.
//
// Both, because OpenAPI merges the two and a request carries the result. A
// parameter moved up to the path item still reaches every generated client, so a
// check that read only the operation would report a routine refactor as a
// removed header — the opposite mistake to the one scenario 8 guards against,
// which reads the path item because a parameter hoisted there is on the wire
// exactly like an operation's own.
//
// References are resolved so that a parameter written as a `$ref` and one
// written inline are reported the same way; the contract uses the first spelling
// throughout today, and neither is what any rule here is about.
func declaredParameters(root *yaml.Node, op operation) []declaredParameter {
	const prefix = "#/components/parameters/"
	defined := field(field(root, "components"), "parameters")

	var found []declaredParameter
	// Path item first, operation second: callers de-duplicate by name keeping
	// the last, which is the override precedence OpenAPI 3.0 gives the
	// operation over the path item it sits under.
	for _, list := range []*yaml.Node{
		field(field(field(root, "paths"), op.path), "parameters"),
		field(op.node, "parameters"),
	} {
		if list == nil || list.Kind != yaml.SequenceNode {
			continue
		}
		for _, entry := range list.Content {
			parameter := declaredParameter{ref: text(field(entry, "$ref"))}

			node := entry
			if parameter.ref != "" {
				name, isComponent := strings.CutPrefix(parameter.ref, prefix)
				if node = field(defined, name); !isComponent || node == nil {
					found = append(found, parameter)
					continue
				}
			}

			parameter.resolved = true
			parameter.name = text(field(node, "name"))
			parameter.in = text(field(node, "in"))
			parameter.required = text(field(node, "required"))
			found = append(found, parameter)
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
	// turns this sharing into a data race across the parallel scenarios, and
	// `make test` would not catch it: the Makefile forces CGO_ENABLED=0, so the
	// default suite runs without the detector. `make test-race` is the one target
	// that opts cgo back in.
	root := loadContract(t)

	t.Run("every endpoint of the v1 surface is defined", func(t *testing.T) {
		t.Parallel()

		// The routes the server is specified to expose, from issue #2, for the
		// pairing lifecycle from issue #28, and for the build detail the health
		// probe no longer carries from issue #30. This table is the checklist: an
		// endpoint dropped or renamed in the contract fails here rather than
		// surfacing as a 404 in a client months later.
		//
		// It is checked in both directions: a route listed here must be in the
		// contract, and an operation in the contract must be listed here, so an
		// endpoint added to the contract fails until the table names it too (#78).
		wantRoutes := []struct {
			method string
			path   string
		}{
			{"get", "/healthz"},
			{"post", "/api/v1/pairing"},
			{"post", "/api/v1/pairing/claim"},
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
			// A converted subtitle track's WebVTT file, issue #608.
			{"get", "/api/v1/subtitles/{id}"},
			{"get", "/api/v1/admin/info"},
			{"post", "/api/v1/admin/scan"},
			{"get", "/api/v1/admin/scan/status"},
			{"post", "/api/v1/admin/pairing/approve"},
			// Naming the device a code would approve, before approving it, issue
			// #1295.
			{"post", "/api/v1/admin/pairing/preview"},
			// The operator's way round both caps on open attempts, issue #362.
			{"post", "/api/v1/admin/pairing"},
			{"get", "/api/v1/admin/devices"},
			{"delete", "/api/v1/admin/devices/{id}"},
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

		t.Run("every contract operation is in the table", func(t *testing.T) {
			// Attributes checked: the method and path of every operation under
			// paths, against the routes wantRoutes lists.
			t.Parallel()

			listed := make(map[string]bool, len(wantRoutes))
			for _, want := range wantRoutes {
				listed[operation{method: want.method, path: want.path}.route()] = true
			}
			for _, op := range operations(root) {
				if !listed[op.route()] {
					t.Errorf("%s (operationId %q) is in the contract but not in wantRoutes; "+
						"add it to the table in the same commit as the contract", op.route(), op.id)
				}
			}
		})
	})

	t.Run("operationIds are unique across the document", func(t *testing.T) {
		// Attributes checked: the operationId of every path+method pair, and the
		// routes sharing one when a duplicate exists.
		t.Parallel()

		routesByID := make(map[string][]string)
		var order []string
		for _, op := range operations(root) {
			if op.id == "" {
				continue // absence is the previous scenario's finding, not this one's
			}
			if _, seen := routesByID[op.id]; !seen {
				order = append(order, op.id)
			}
			routesByID[op.id] = append(routesByID[op.id], op.route())
		}

		for _, id := range order {
			if routes := routesByID[id]; len(routes) > 1 {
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
		// The global one is a pair of alternatives, the device token or a Home
		// Assistant user identified through Ingress (ADR 0038, #1560): every
		// device operation is reached either way, so an operation that inherits
		// it is judged as inheriting both, never one of them alone.
		// Five are entitled to be open: the health probe, which a supervisor
		// calls without a token; the stream endpoint, which authenticates on its
		// token's signature instead; the image endpoint, whose content-addressed
		// id is the only capability an <img src> can carry (ADR 0010); and the
		// two pairing operations a device reaches before it has a token, which
		// cannot require the credential they exist to hand out. The admin
		// operations must name adminAuth rather than inherit the device token,
		// because a device token must not be able to trigger a full rescan, read
		// the scan report, learn which build is running, approve another device,
		// issue one a pairing outright or revoke one.
		//
		// Without this scenario, an operation added with a stray `security: []`
		// passes every other check in this file: it would have a route, an
		// operationId and a description, and it would be wide open. The list is
		// closed for that reason — a sixth open operation is a failure here
		// until someone writes down why it is entitled to be one.
		const (
			open      = "" // no authentication at all
			deviceTok = "bearerAuth"
			adminTok  = "adminAuth"
			ingressID = "ingressAuth"
			// inheritedPair stands for the global alternatives in the comparison
			// below, which reduces every operation to one string. It is no scheme
			// name, so an override naming a single scheme can never equal it.
			inheritedPair = deviceTok + " or " + ingressID
		)
		want := map[string]string{
			"getHealth":     open,
			"streamMedia":   open,
			"getImage":      open,
			"startPairing":  open,
			"claimPairing":  open,
			"getServerInfo": adminTok,
			"startScan":     adminTok,
			"getScanStatus": adminTok,
			"issuePairing":  adminTok,
			"listDevices":   adminTok,
			"revokeDevice":  adminTok,
		}
		// The operations granted more than one credential, each alternative
		// named in the order the document lists it. Closed like want, and for the
		// reason soleScheme gives: an alternatives list is guarded by its weakest
		// member, so each one here is a decision someone wrote down. approvePairing
		// accepts a Home Assistant user through Ingress beside the admin token
		// because every Home Assistant user may approve a device (ADR 0038), and
		// previewPairing beside it, so the same user can check the name before
		// approving. Beyond those two and the device operations, which inherit
		// the identity from the global pair (#1560), it reaches no administration:
		// want pins every other admin operation to adminAuth alone.
		//
		// Mirrored by approverPatterns in internal/api/ingress.go, the
		// administration routes the server actually lets the identity reach;
		// internal/api/contract_tiers_test.go compares the routes the running
		// server lets the identity reach with the operations naming ingressAuth
		// (#1562).
		alternatives := map[string][]string{
			"approvePairing": {adminTok, ingressID},
			"previewPairing": {adminTok, ingressID},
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
		// Which schemes it names, in which order, not just that it names some.
		// Everything below compares against inheritedPair as the inherited
		// default, and that default is a constant here rather than a reading of
		// the document — so without this check, renaming or dropping either
		// alternative would leave every unoverridden operation still computing
		// inheritedPair, matching, and passing, while the document actually
		// demanded a different credential. Each alternative is a requirement of
		// its own (ADR 0038, #1560): the device token or the Home Assistant
		// identity, never both at once.
		wantGlobal := []string{deviceTok, ingressID}
		if schemes, ok := schemeAlternatives(global); !ok || !slices.Equal(schemes, wantGlobal) {
			t.Fatalf("the global `security` block names %q, want exactly the alternatives %q, each a "+
				"requirement of its own — the per-operation checks below assume that is what an "+
				"operation inherits", schemes, wantGlobal)
		}

		byID := make(map[string]operation, len(want))
		for _, op := range operations(root) {
			byID[op.id] = op

			// Judged here alone: an entry for the same operation in want as well
			// would never be read, and the stale-entry check below would not notice.
			if accepted, granted := alternatives[op.id]; granted {
				got, ok := schemeAlternatives(field(op.node, "security"))
				if !ok || !slices.Equal(got, accepted) {
					t.Errorf("%s (%s) accepts %q, want exactly the alternatives %q, each a "+
						"requirement of its own", op.route(), op.id, got, accepted)
				}
				continue
			}

			// inheritedPair is what an operation without an override inherits,
			// which the check above has just established is what the global block
			// says. An override naming bearerAuth alone resolves to deviceTok and
			// fails below: the server lets the identity reach every device
			// operation, and a contract withholding it there would be wrong.
			got, resolved := effectiveScheme(op, inheritedPair)
			if !resolved {
				// Reported rather than folded into `got`, because the comparison
				// below cannot express it: an alternatives list satisfied by
				// either credential would match the allowlist on its stricter
				// half while standing open to the weaker one.
				t.Errorf("%s (%s) has a `security` list that is not exactly one "+
					"requirement naming exactly one scheme; several requirements are "+
					"alternatives, so the weakest of them is what actually guards the "+
					"route — say which are intended here before writing one",
					op.route(), op.id)
				continue
			}

			expected, listed := want[op.id]
			if !listed {
				expected = inheritedPair
			}
			if got == expected {
				continue
			}
			switch {
			case got == open:
				t.Errorf("%s (%s) is unauthenticated; only getHealth, streamMedia, getImage, "+
					"startPairing and claimPairing may be",
					op.route(), op.id)
			case expected == open:
				t.Errorf("%s (%s) is expected to be unauthenticated but requires %q",
					op.route(), op.id, got)
			case expected == inheritedPair:
				t.Errorf("%s (%s) requires %q, want it to inherit %q — a device operation accepts "+
					"the Home Assistant identity beside the device token (ADR 0038, #1560), and an "+
					"admin one belongs in the allowlist", op.route(), op.id, got, inheritedPair)
			default:
				t.Errorf("%s (%s) requires %q, want %q — an admin operation that falls back to the "+
					"device token is reachable by any paired device", op.route(), op.id, got, expected)
			}
		}

		// Sorted so a stale allowlist reports in the same order every run.
		for _, id := range slices.Sorted(maps.Keys(want)) {
			if _, ok := byID[id]; !ok {
				t.Errorf("the allowlist names %q, which no longer exists; prune it rather than "+
					"leaving it to bless a future operation of that name", id)
			}
		}
		for _, id := range slices.Sorted(maps.Keys(alternatives)) {
			if _, ok := byID[id]; !ok {
				t.Errorf("the alternatives allowlist names %q, which no longer exists; prune it rather "+
					"than leaving it to bless a future operation of that name", id)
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

	t.Run("an operation that declares the admin token sits under the admin prefix", func(t *testing.T) {
		// Attributes checked: each operation's resolved security scheme, or for
		// an alternatives list whether it names adminAuth, against its path, in
		// both directions.
		t.Parallel()

		// internal/api never reads this document. Its middleware decides what a
		// route requires from the route's *path*: requirementFor sends anything
		// isAdminPath accepts — /api/v1/admin itself, or any path beneath it — to
		// the admin token, and everything else to the device token. So an
		// operation writing `security: [adminAuth]` is not what puts it behind the
		// admin credential; sitting under the prefix is. The two agree today only
		// because every admin operation happens to do both, and until now nothing
		// asserted that they must.
		//
		// Both directions are failures, in opposite ways. An adminAuth operation
		// outside the prefix reads as admin-only in all three generated clients
		// and is served behind a device token, so every paired device reaches it.
		// An operation under the prefix that inherits the device token is the
		// reverse: the middleware demands the admin token, the clients send the
		// device one, and the operation answers 401 to every caller that followed
		// the contract.
		const (
			adminTok = "adminAuth"
			// The same path internal/api/auth.go pins to the constant of that
			// name, and matched the way isAdminPath matches it: the bare prefix
			// as well as anything below it, because a route registered at exactly
			// /api/v1/admin is an administration route too.
			adminPrefix = "/api/v1/admin"
		)

		// Read from the document rather than assumed, so a failure here reports
		// what an operation without an override actually inherits. A global block
		// that is missing or names something unexpected is scenario 4's finding.
		// Read as alternatives, since the global block is the device token or the
		// Home Assistant identity (ADR 0038, #1560), and reported joined.
		inheritedSchemes, _ := schemeAlternatives(field(root, "security"))
		inherited := strings.Join(inheritedSchemes, " or ")

		admin := 0
		for _, op := range operations(root) {
			underPrefix := op.path == adminPrefix || strings.HasPrefix(op.path, adminPrefix+"/")

			scheme, resolved := effectiveScheme(op, inherited)
			if !resolved {
				// An alternatives list — approvePairing and previewPairing accept
				// adminAuth or ingressAuth (ADR 0038) — is judged on whether it
				// names the admin token among its alternatives: the middleware
				// still decides by path, so one that does must sit under the
				// prefix, and one under the prefix must offer the admin token, or a
				// client holding only that is refused. A list that is not
				// alternatives at all is scenario 4's finding.
				alternatives, ok := schemeAlternatives(field(op.node, "security"))
				if !ok {
					continue
				}
				namesAdmin := slices.Contains(alternatives, adminTok)
				switch {
				case namesAdmin && !underPrefix:
					t.Errorf("%s (%s) accepts %q among %q but does not sit under %s; the middleware "+
						"picks the credential from the path, so this route is served behind the device "+
						"token and every paired device reaches an operation documented as needing one of those",
						op.route(), op.id, adminTok, alternatives, adminPrefix)
				case !namesAdmin && underPrefix:
					t.Errorf("%s (%s) sits under %s but accepts only %q; the middleware demands the "+
						"admin token for that path, so a client generated from this document sends the "+
						"wrong credential and the operation refuses every caller that followed the contract",
						op.route(), op.id, adminPrefix, alternatives)
				}
				continue
			}
			if scheme == adminTok {
				admin++
			}

			// Reported instead of the empty string, so that an open operation
			// under the prefix does not fail with an unreadable want/got pair.
			got := scheme
			if got == "" {
				got = "no credential at all"
			}

			switch {
			case scheme == adminTok && !underPrefix:
				t.Errorf("%s (%s) requires %q but does not sit under %s; the middleware picks the "+
					"credential from the path, so this route is served behind the device token and "+
					"every paired device reaches an operation documented as admin-only",
					op.route(), op.id, adminTok, adminPrefix)
			case scheme != adminTok && underPrefix:
				t.Errorf("%s (%s) sits under %s but resolves to %s; the middleware demands the admin "+
					"token for that path, so a client generated from this document sends the wrong "+
					"credential and the operation refuses every caller that followed the contract",
					op.route(), op.id, adminPrefix, got)
			}
		}

		// A floor, because both directions above are satisfied by a document that
		// has no admin operations left at all: rename the prefix and drop the
		// declarations in one change and every comparison passes while nothing is
		// administered behind the admin token.
		if admin == 0 {
			t.Error("no operation in the contract resolves to adminAuth; the rule above holds " +
				"vacuously, so either the admin surface has been removed or its security " +
				"declarations have, and this scenario is checking nothing")
		}
	})

	t.Run("the unauthenticated health probe discloses nothing but a status", func(t *testing.T) {
		// Attributes checked: the `$ref` on getHealth's 200 application/json
		// schema, and the `properties` and `required` key sets of HealthStatus.
		t.Parallel()

		// getHealth is one of the five operations entitled to answer without a
		// credential, so whatever it returns is returned to anything that can
		// reach the port. That is why issue #30 moved the build string and the
		// uptime out of it and behind the admin token in ServerInfo: an exact
		// build is the first step in matching a published advisory to a host, and
		// uptime says how long that build has been sitting there unpatched.
		//
		// Both halves are asserted because either alone can be undone without
		// touching the other. Adding `version` back to HealthStatus needs no
		// change to the operation; pointing the operation at ServerInfo needs no
		// change to HealthStatus. Naming the component and then pinning its fields
		// is what closes both routes back to a disclosing health probe.
		const (
			id     = "getHealth"
			want   = "HealthStatus"
			prefix = "#/components/schemas/"
		)

		byID := make(map[string]operation)
		for _, op := range operations(root) {
			byID[op.id] = op
		}

		op, ok := byID[id]
		if !ok {
			t.Fatalf("no operation with operationId %q in the contract", id)
		}

		schema := field(field(field(field(op.node, "responses"), "200"), "content"), "application/json")
		schema = field(schema, "schema")
		if schema == nil {
			t.Fatalf("%s: no 200 application/json schema", id)
		}
		if ref := text(field(schema, "$ref")); ref != prefix+want {
			t.Fatalf("%s answers with %q, want %q — the liveness body is readable by every caller "+
				"that can reach the port, so it may only name a schema this scenario has pinned "+
				"to a status; build detail belongs in ServerInfo, behind the admin token",
				id, ref, prefix+want)
		}

		component := field(field(field(root, "components"), "schemas"), want)
		if component == nil {
			t.Fatalf("%s references %s, which is not defined in components.schemas", id, prefix+want)
		}

		var properties []string
		for _, property := range entries(field(component, "properties")) {
			properties = append(properties, property.key)
		}
		// slices.Equal is order-sensitive and entries() preserves document order,
		// which is what makes a one-element expectation exact rather than a
		// membership test.
		if !slices.Equal(properties, []string{"status"}) {
			t.Errorf("%s declares %v, want exactly [status] — a field added here is disclosed to "+
				"every unauthenticated caller, and `version`, `uptimeSeconds` and "+
				"`streamingUnsigned` all belong in ServerInfo for that reason", want, properties)
		}

		// Checked alongside the property set because the two say different things
		// to a generated client: properties decide what the type can carry,
		// `required` decides which of them a caller may rely on. A status that
		// stopped being required would make the one field of a liveness body
		// optional in all three clients.
		var required []string
		if list := field(component, "required"); list != nil && list.Kind == yaml.SequenceNode {
			for _, entry := range list.Content {
				required = append(required, entry.Value)
			}
		}
		if !slices.Equal(required, []string{"status"}) {
			t.Errorf("%s requires %v, want exactly [status] — a liveness response whose only field "+
				"is optional tells a client nothing it can branch on", want, required)
		}
	})

	t.Run("list responses resolve to named schema components", func(t *testing.T) {
		t.Parallel()

		// An inline object here is the defect from issue #2: all three generators
		// emit an anonymous type for it, which is unusable as a function parameter
		// or a state type in any of the three languages.
		listOperations := []string{"listMovies", "listSeries", "listContinueWatching", "listDevices"}

		byID := make(map[string]operation)
		for _, op := range operations(root) {
			byID[op.id] = op
		}
		schemas := field(field(root, "components"), "schemas")

		for _, id := range listOperations {
			t.Run(id, func(t *testing.T) {
				// Attributes checked: the $ref on the 200 application/json schema,
				// and the existence of the component it names.
				t.Parallel()

				op, ok := byID[id]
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

	t.Run("the pairing codes never travel in a path or a query", func(t *testing.T) {
		t.Parallel()

		// Every one of these four operations carries a live credential: the long
		// deviceCode that redeems a token — which issuePairing hands out already
		// approved — and the short userCode that names the attempt an approver is
		// about to bless. A path or query parameter is
		// written to an access log, a proxy log and a browser history by default,
		// and this deployment runs plain HTTP over a LAN — so a code that reached a
		// path would outlive the attempt's own expiry in a file nobody rotates.
		// middleware.go's redactPath exists because /stream/{token} made exactly
		// this mistake unavoidable; these three are shaped so it cannot arise.
		//
		// The assertion is "no parameters at all" rather than "no parameter named
		// deviceCode", because the defect this guards against is a parameter added
		// later under a name nobody thought to forbid. A pairing operation that
		// genuinely needs one has to delete this expectation deliberately.
		codeCarrying := []string{"startPairing", "claimPairing", "approvePairing", "previewPairing", "issuePairing"}

		byID := make(map[string]operation)
		for _, op := range operations(root) {
			byID[op.id] = op
		}
		paths := field(root, "paths")

		for _, id := range codeCarrying {
			t.Run(id, func(t *testing.T) {
				// Attributes checked: the operation's `parameters`, the `parameters`
				// hoisted onto its path item, and its path template.
				t.Parallel()

				op, ok := byID[id]
				if !ok {
					t.Fatalf("no operation with operationId %q in the contract", id)
				}

				if list := field(op.node, "parameters"); list != nil && len(list.Content) > 0 {
					var names []string
					for _, param := range list.Content {
						// A parameter is either inline (name) or a $ref, never both, so
						// concatenating yields whichever is present without a branch.
						names = append(names, text(field(param, "name"))+text(field(param, "$ref")))
					}
					t.Errorf("%s (%s) declares %d parameter(s) (%s); the pairing codes are secrets "+
						"and must reach the server in the request body only — a path or query "+
						"parameter is logged verbatim by every proxy on the way",
						op.route(), id, len(list.Content), strings.Join(names, ", "))
				}

				// A parameter hoisted to the path item applies to every operation
				// under it, so a query parameter added there lands on this operation
				// without the operation object changing at all.
				if list := field(field(paths, op.path), "parameters"); list != nil && len(list.Content) > 0 {
					t.Errorf("the path item %s declares %d shared parameter(s), which apply to %s; "+
						"a hoisted parameter reaches the wire exactly like an operation's own",
						op.path, len(list.Content), id)
				}

				// The path template is the other half of the same rule: a code
				// carried as `/api/v1/pairing/claim/{deviceCode}` would need no
				// `parameters` entry to be wrong, only an incomplete one.
				if strings.Contains(op.path, "{") {
					t.Errorf("%s (%s) is templated; a pairing code interpolated into the path is "+
						"the value this scenario exists to keep out of an access log",
						op.route(), id)
				}
			})
		}
	})

	t.Run("the rate-limited operations, and only they, declare a 429", func(t *testing.T) {
		t.Parallel()

		// startPairing and claimPairing are the only route from no credential at
		// all to a device token, which makes them the only unauthenticated place
		// in the API where guessing costs an attacker nothing but time: userCode
		// is short enough to be read across a room, and claimPairing answers one
		// undifferentiated 404 for every refusal precisely so that guessing
		// yields no signal. approvePairing is the third: it sits behind the admin
		// token, so its repeated failures are guesses at that token. A bound on
		// the attempt rate is what makes those choices safe, so a `429` dropped
		// from any of them removes it silently — the document still lints, every
		// generator still emits a client, and no other scenario in this file
		// notices. The list mirrors the scope TooManyRequests' own description
		// states, and the reverse walk below holds the contract to it.
		//
		// Mirrored by limitedPatterns in internal/api/auth.go, the routes the
		// server actually throttles; internal/api/contract_tiers_test.go compares
		// the routes the running server throttles with the operations declaring
		// a 429 (#1562).
		rateLimited := []struct {
			// id is the operationId that must declare a 429.
			id string
			// reason is why that operation is throttled, for the failure message.
			reason string
		}{
			{
				id: "startPairing",
				reason: "it is reachable with no token and mints a pairing, so the rate limit is " +
					"the only bound on an unauthenticated caller churning codes",
			},
			{
				id: "claimPairing",
				reason: "it is reachable with no token, so the rate limit is the only bound on " +
					"guessing a pairing code",
			},
			{
				id: "approvePairing",
				reason: "it is admin-authenticated, so its repeated failures are guesses at the " +
					"admin token and the rate limit is what bounds them",
			},
			{
				id: "previewPairing",
				reason: "it answers the same question about a code that approvePairing does, so " +
					"it shares that budget rather than doubling the rate a code can be guessed at",
			},
		}

		byID := make(map[string]operation)
		for _, op := range operations(root) {
			byID[op.id] = op
		}
		defined := field(field(root, "components"), "responses")

		for _, limit := range rateLimited {
			id := limit.id
			t.Run(id, func(t *testing.T) {
				// Attributes checked: the `'429'` entry under `responses`, and the
				// existence of the response component it references.
				t.Parallel()

				op, ok := byID[id]
				if !ok {
					t.Fatalf("no operation with operationId %q in the contract", id)
				}

				limited := field(field(op.node, "responses"), "429")
				if limited == nil {
					var declared []string
					for _, response := range entries(field(op.node, "responses")) {
						declared = append(declared, response.key)
					}
					t.Fatalf("%s (%s) declares no 429 response (it has %s); %s, and a client "+
						"generated from this document would have no branch for being throttled",
						op.route(), id, strings.Join(declared, ", "), limit.reason)
				}

				// A dangling reference here is a 429 that exists in the document and
				// in no generated client, which is the same outcome as not declaring
				// one.
				ref := text(field(limited, "$ref"))
				if ref == "" {
					return // an inline 429 is unusual but says the same thing
				}
				const prefix = "#/components/responses/"
				name, isComponent := strings.CutPrefix(ref, prefix)
				if !isComponent {
					t.Fatalf("%s: the 429 is %q, want a $ref into %s or an inline response", id, ref, prefix)
				}
				if field(defined, name) == nil {
					t.Errorf("%s references %s, which is not defined in components.responses", id, ref)
				}
			})
		}

		t.Run("no other operation declares a 429", func(t *testing.T) {
			// Attributes checked: the absence of a `'429'` entry under the
			// `responses` of every operation outside the rate-limited list.
			t.Parallel()

			// The same floor the universally-quantified scenarios take: a `paths:`
			// key renamed out from under `operations` would otherwise make this
			// walk run zero times and report nothing wrong.
			ops := operations(root)
			if len(ops) == 0 {
				t.Fatal("the document declares no operations, so this scenario would pass vacuously")
			}

			limitedIDs := make(map[string]bool, len(rateLimited))
			for _, limit := range rateLimited {
				limitedIDs[limit.id] = true
			}

			for _, op := range ops {
				if limitedIDs[op.id] {
					continue
				}
				// A 429 on any other operation tells all three generated clients
				// to expect throttling the server never applies there, and widens
				// TooManyRequests past the scope its description states.
				if field(field(op.node, "responses"), "429") != nil {
					t.Errorf("%s (%s) declares a 429 response; only %d operations are rate-limited, "+
						"the scope components.responses.TooManyRequests documents — widen that "+
						"description and this scenario's list together, or drop the 429",
						op.route(), op.id, len(rateLimited))
				}
			}
		})
	})

	// Scenarios 10 and 16: the responses every operation can give, whatever it
	// does. Required of every operation, unlike the 429 scenario above, which
	// requires its response of a named list and forbids it everywhere else,
	// because neither depends on the handler: a panic recovered from any handler
	// at all renders as the 500, and the host check that answers 421 runs before
	// any handler is chosen.
	universalResponses := []struct {
		// status is the response key every operation must declare.
		status string
		// component is the shared response that key must reference.
		component string
		// missing is what a client generated without the declaration would lack,
		// for the failure message.
		missing string
	}{
		{
			status:    "500",
			component: "InternalError",
			missing:   "branch for an unexpected failure",
		},
		{
			status:    "421",
			component: "MisdirectedRequest",
			missing:   "branch for a host name the server refuses to answer to",
		},
	}

	for _, universal := range universalResponses {
		t.Run("every operation declares a "+universal.status+" referencing "+universal.component, func(t *testing.T) {
			// Attributes checked: the entry under every operation's `responses`,
			// that its `$ref` is exactly the shared component rather than an
			// inline response, that the component exists, and that it resolves
			// to the Error schema.
			t.Parallel()

			// A floor first, on the same defence every other
			// universally-quantified scenario in this file takes: without it, a
			// `paths:` key renamed out from under `operations` would make this
			// loop run zero times and report nothing wrong.
			ops := operations(root)
			if len(ops) == 0 {
				t.Fatal("the document declares no operations, so this scenario would pass vacuously")
			}

			wantRef := "#/components/responses/" + universal.component

			for _, op := range ops {
				t.Run(op.id, func(t *testing.T) {
					t.Parallel()

					declared := field(field(op.node, "responses"), universal.status)
					if declared == nil {
						var keys []string
						for _, response := range entries(field(op.node, "responses")) {
							keys = append(keys, response.key)
						}
						t.Fatalf("%s (%s) declares no %s response (it has %s); a client generated "+
							"from this document would have no %s",
							op.route(), op.id, universal.status, strings.Join(keys, ", "), universal.missing)
					}

					// An inline response is rejected here, unlike the 429
					// scenario's tolerance for one: the whole point of a shared
					// component is that one sentence is inherited by all three
					// generated clients, and an inline one would silently opt one
					// operation out of that.
					ref := text(field(declared, "$ref"))
					if ref != wantRef {
						t.Fatalf("%s (%s): the %s is %q, want a $ref to %s",
							op.route(), op.id, universal.status, ref, wantRef)
					}
				})
			}

			t.Run(universal.component+" resolves to the Error schema", func(t *testing.T) {
				// Without this, every operation above could point at a component
				// whose body drifted to something no generated client can decode
				// as the shared Error type.
				t.Parallel()

				defined := field(field(root, "components"), "responses")
				response := field(defined, universal.component)
				if response == nil {
					t.Fatalf("components.responses.%s is not defined, though every operation references it",
						universal.component)
				}
				schemaRef := text(field(field(field(field(response, "content"), "application/json"), "schema"), "$ref"))
				const wantSchema = "#/components/schemas/Error"
				if schemaRef != wantSchema {
					t.Fatalf("%s's application/json schema is %q, want %q", universal.component, schemaRef, wantSchema)
				}
				if field(field(root, "components"), "schemas") == nil ||
					field(field(field(root, "components"), "schemas"), "Error") == nil {
					t.Fatalf("components.schemas.Error is not defined, though %s references it", universal.component)
				}
			})
		})
	}

	t.Run("every request body is closed to unknown fields", func(t *testing.T) {
		// Attributes checked, per request body in the document: the `$ref` on its
		// media-type schema, the existence of the component it names, and that
		// component's `additionalProperties`.
		t.Parallel()

		// Stated over every request body rather than over a list of names, so that
		// the next operation to take a body inherits the rule instead of needing to
		// be remembered here.
		//
		// An open body is a silent defect: the server ignores what it does not
		// model, so a client sending `{"userCode":"…","deviceCode":"…"}` gets a
		// success and believes both fields were honoured. On the pairing bodies
		// that misunderstanding is the whole flow — see the scenario below — and on
		// ProgressUpdate it is a position silently not recorded. Closing them makes
		// the mistake an error at the boundary rather than a wrong belief about
		// what the server did.
		// Every body this build decodes goes through readBody, which sets
		// DisallowUnknownFields (internal/api/body.go) — this keeps the document,
		// and the three clients generated from it, saying so too.
		bodies := requestBodies(root)
		if len(bodies) == 0 {
			t.Fatal("the walk found no request bodies at all; `paths` or the `requestBody` key is " +
				"missing or malformed, so a clean run here would mean nothing was checked")
		}

		for _, body := range bodies {
			at := fmt.Sprintf("%s (%s) requestBody %s", body.op.route(), body.op.id, body.mediaType)

			if body.name == "" {
				t.Errorf("%s: the schema is %q, want a $ref into #/components/schemas/ — a rule "+
					"about a named component cannot be stated about an inline body, and every "+
					"generator emits an anonymous type for one", at, body.ref)
				continue
			}
			if body.schema == nil {
				t.Errorf("%s references %s, which is not defined in components.schemas", at, body.ref)
				continue
			}

			// Compared as text rather than decoded: `additionalProperties` may hold a
			// schema as well as a boolean, and a schema there is open to anything
			// matching it — which is not closed, and is what has to fail.
			closed := field(body.schema, "additionalProperties")
			if got := text(closed); got != "false" {
				t.Errorf("%s: %s sets additionalProperties to %q, want false — an open request "+
					"body accepts a field the server does not model and answers 2xx, so the "+
					"caller is told a value took effect when it was dropped",
					at, body.name, got)
			}
		}
	})

	t.Run("each closed request body declares exactly the properties written here", func(t *testing.T) {
		t.Parallel()

		// Every request body is pinned, not only the two pairing ones. readBody
		// matches field names case-insensitively (#99, ADR 0018), so the property set is also
		// the set of names a client may send in any case; a field added, dropped or
		// renamed is a change to what a body binds, and should fail here until
		// someone writes down why.
		//
		// The separation between the two codes is the flow, not a detail of it. The
		// short userCode is read aloud and typed in, so it only ever *names* an
		// attempt; the long deviceCode is what redeems one. Let either body accept
		// the other's field and that collapses: a PairingApproval carrying a
		// deviceCode would let an authenticated approver mint a token outright
		// rather than bless one already being asked for, and a PairingClaim
		// carrying a userCode would make the string displayed on a screen in a room
		// sufficient to collect the token.
		//
		// Asserted as an exact property set rather than as the absence of one name.
		// PairingClaim and PairingApproval declare one field each, so any second one
		// changes what a caller may say about a credential — anonymously, on the
		// claim route — and should fail here until someone writes down why.
		tests := []struct {
			// schema names the components.schemas entry a request body references;
			// every one the document uses must have a row.
			schema string
			// want is the complete property set the schema may declare, listed in
			// the order the contract declares it, since the comparison is ordered.
			want []string
			// forbidden is the other pairing operation's code, named separately so
			// the failure reads as the security property rather than as a diff. It
			// is empty for a body with no counterpart to keep out, which is every
			// body but PairingClaim and PairingApproval.
			forbidden string
			// why explains what accepting forbidden would let a caller do, and is
			// empty exactly when forbidden is.
			why string
		}{
			{
				schema: "ProgressUpdate",
				want:   []string{"positionSeconds", "completed", "writtenAt"},
			},
			{
				schema: "ScanRequest",
				want:   []string{"libraryIds", "full", "allowEmptyRoot"},
			},
			{
				schema: "PairingRequest",
				want:   []string{"deviceName"},
			},
			{
				schema:    "PairingClaim",
				want:      []string{"deviceCode"},
				forbidden: "userCode",
				why: "the short code is displayed on the device's screen, so a claim body that " +
					"accepted one would let anyone who read it collect the token",
			},
			{
				schema:    "PairingApproval",
				want:      []string{"userCode"},
				forbidden: "deviceCode",
				why: "an approver never handles the long code, so an approval body that accepted " +
					"one would turn this route into a way to mint a token outright",
			},
		}

		schemas := field(field(root, "components"), "schemas")

		// A body the table does not name would go unpinned, so the next operation to
		// take one has to be added here rather than remembered. An inline body has
		// no name to pin and is reported by the closure scenario above, and a schema
		// serving several operations or media types is reported once.
		pinned := make(map[string]bool, len(tests))
		for _, tc := range tests {
			pinned[tc.schema] = true
		}
		reported := make(map[string]bool)
		for _, body := range requestBodies(root) {
			if body.name == "" || reported[body.name] {
				continue
			}
			if !pinned[body.name] {
				reported[body.name] = true
				t.Errorf("%s (%s) takes a %s body this scenario does not pin; add its exact "+
					"property set to the table", body.op.route(), body.op.id, body.name)
			}
		}

		for _, tc := range tests {
			t.Run(tc.schema, func(t *testing.T) {
				// Attributes checked: the schema's property set, and the named
				// forbidden property within it where there is one.
				t.Parallel()

				schema := field(schemas, tc.schema)
				if schema == nil {
					t.Fatalf("%s is not defined in components.schemas", tc.schema)
				}

				var properties []string
				for _, property := range entries(field(schema, "properties")) {
					properties = append(properties, property.key)
				}
				if len(properties) == 0 {
					t.Fatalf("%s declares no properties; a body that models nothing is not a body "+
						"this scenario can say anything about", tc.schema)
				}

				if tc.forbidden != "" && slices.Contains(properties, tc.forbidden) {
					t.Errorf("%s declares a %q property: %s", tc.schema, tc.forbidden, tc.why)
				}
				// slices.Equal is order-sensitive and entries() preserves document
				// order, so want must list properties in the order the contract
				// declares them.
				if !slices.Equal(properties, tc.want) {
					t.Errorf("%s declares %v, want exactly %v — every name here is one a client "+
						"may send in any case and have bound, and on the claim and approval bodies a field "+
						"added is a change to what a caller may assert about a "+
						"credential", tc.schema, properties, tc.want)
				}
			})
		}
	})

	t.Run("no closed request body declares two names that differ only in case", func(t *testing.T) {
		// Attributes checked, per distinct closed request-body schema: every pair of
		// its property names under case folding.
		t.Parallel()

		// readBody accepts a field name in any case (#99, ADR 0018). That is unambiguous only
		// while no two declared names fold to the same string; two that did would
		// leave one wire key free to bind either field, and which one would be a
		// detail of the decoder rather than anything the contract says.
		// strings.EqualFold is the same simple folding encoding/json applies.
		seen := make(map[string]bool)
		for _, body := range requestBodies(root) {
			if body.schema == nil || seen[body.name] ||
				text(field(body.schema, "additionalProperties")) != "false" {
				continue
			}
			seen[body.name] = true

			var names []string
			for _, property := range entries(field(body.schema, "properties")) {
				names = append(names, property.key)
			}
			for i, name := range names {
				for _, other := range names[i+1:] {
					if strings.EqualFold(name, other) {
						t.Errorf("%s declares both %q and %q, which a case-insensitive decoder "+
							"cannot tell apart — a body sending either name could bind to either "+
							"field", body.name, name, other)
					}
				}
			}
		}
		if len(seen) == 0 {
			t.Fatal("found no closed request bodies; a clean run here would mean nothing was checked")
		}
	})

	t.Run("the conditional and range headers a media operation accepts are declared", func(t *testing.T) {
		t.Parallel()

		// The operations that serve bytes rather than JSON, and the request
		// headers each is specified to honour: seeking on streamMedia is the
		// client varying `Range`, `If-Range` is what makes a resumed transfer safe
		// against a file that changed underneath it, and `If-None-Match` is what
		// earns the `304` both operations declare.
		//
		// Nothing else in this file asserts that an operation declares a
		// parameter at all — scenario 8 asserts the opposite, that three
		// operations declare none. That gap is silent in a particular way:
		// dropping the `$ref` from an operation leaves the component defined and
		// described, so the description walk stays green, the document still
		// lints, and `make generate` reproduces both trees cleanly. What changes
		// is only that the header vanishes from StreamMediaParams and from the
		// TypeScript operation's `parameters.header`, while internal/streaming
		// goes on honouring it — a client losing the typed way to send a header
		// the server still reads, with nothing failing anywhere.
		//
		// A required subset rather than the exact list: see the file header for
		// why an added parameter is not the failure this guards against.
		tests := []struct {
			id string
			// want names the headers as they travel on the wire, which is also how
			// the contract must spell them. Compared case-sensitively for that
			// reason — both generators key a field off `name`, so `if-range` is a
			// different field in gen.go and a different property in schema.ts, and
			// a client written against one spelling sends nothing under the other.
			want []string
		}{
			{id: "streamMedia", want: []string{"Range", "If-Range", "If-None-Match"}},
			{id: "getImage", want: []string{"If-None-Match"}},
			// A cached WebVTT file is named by its bytes, as a thumbnail is, so
			// revalidating it earns a 304 the same way.
			{id: "getSubtitle", want: []string{"If-None-Match"}},
		}

		byID := make(map[string]operation)
		for _, op := range operations(root) {
			byID[op.id] = op
		}

		for _, tc := range tests {
			t.Run(tc.id, func(t *testing.T) {
				// Attributes checked: the `name`, `in` and `required` of each
				// parameter the operation declares — its own and its path item's,
				// resolved through `$ref` — and the existence of the component each
				// reference names.
				t.Parallel()

				op, ok := byID[tc.id]
				if !ok {
					t.Fatalf("no operation with operationId %q in the contract", tc.id)
				}

				declared := declaredParameters(root, op)
				// A floor, on the same defence the walking scenarios above take: an
				// operation whose `parameters` key was renamed or removed whole
				// would otherwise fail below with "declares no Range" three times
				// over, which reads as three findings rather than the one that
				// happened.
				if len(declared) == 0 {
					t.Fatalf("%s (%s) declares no parameters at all, though it is specified to accept "+
						"%s; the whole list is gone rather than one entry of it",
						op.route(), tc.id, strings.Join(tc.want, ", "))
				}

				// Keyed on name alone rather than on (name, in) as OpenAPI itself
				// identifies a parameter: every header this scenario checks for is
				// unique by name across every location on these two operations, and
				// the in check below still catches one moved to the wrong location.
				byName := make(map[string]declaredParameter, len(declared))
				var names []string
				for _, parameter := range declared {
					// A reference into nothing is not a parameter with a missing
					// field, it is a parameter that reaches no generated client at
					// all — the same outcome as never declaring one, arrived at by a
					// typo the document still lints past.
					if !parameter.resolved {
						t.Errorf("%s (%s) declares a parameter as %q, which is not defined in "+
							"components.parameters; a dangling reference generates no parameter in "+
							"any client", op.route(), tc.id, parameter.ref)
						continue
					}
					byName[parameter.name] = parameter
					names = append(names, parameter.name)
				}

				for _, header := range tc.want {
					parameter, declaredHere := byName[header]
					if !declaredHere {
						t.Errorf("%s (%s) declares no %q parameter (it declares %s); the server honours "+
							"the header regardless, so dropping it here removes it from every generated "+
							"client while changing nothing about what is served",
							op.route(), tc.id, header, strings.Join(names, ", "))
						continue
					}

					// Where it travels, not merely that it is named. `In: query`
					// would still generate a parameter of that name in all three
					// clients, and would put a conditional-request validator in a URL
					// that every proxy on the way writes to a log.
					if parameter.in != "header" {
						t.Errorf("%s (%s) declares %q in %q, want `header`",
							op.route(), tc.id, header, parameter.in)
					}

					// Absent and false are the same thing to every generator;
					// anything else is not. A required conditional header would make
					// the field non-pointer in gen.go and mandatory in schema.ts,
					// obliging a client to send a validator on a first request that
					// has none to send.
					if parameter.required != "" && parameter.required != "false" {
						t.Errorf("%s (%s) declares %q with `required: %s`, want false or absent — "+
							"a conditional request header is optional by definition, and requiring one "+
							"makes every generated client demand a validator on a first request",
							op.route(), tc.id, header, parameter.required)
					}
				}
			})
		}
	})

	t.Run("the operator-only build detail declares exactly the fields its clients read", func(t *testing.T) {
		// Attributes checked: the `$ref` on getServerInfo's 200 application/json
		// schema, and the `properties` and `required` key sets of ServerInfo.
		t.Parallel()

		// The other half of scenario 6. That one pins what the unauthenticated
		// probe may disclose; this one pins what the operation issue #30 moved
		// the disclosure *to* must go on saying, and it is checked here rather
		// than left to the server for two reasons the Go build cannot cover.
		//
		// A property added to this schema does not break the Go build at all:
		// internal/api constructs gen.ServerInfo field by field, so a fourth
		// field is simply never set, and the operation answers a body the
		// document promises a key the server never sends. And the
		// required/optional split reaches the other two generators as a type
		// obligation Go has no equivalent of — `version` optional is a *string
		// here and `string | undefined` in schema.ts, while a required
		// `uptimeSeconds` is what lets a client read the field without a
		// presence check. Moving either across that line changes the type in
		// every generated client, and today nothing but a compile error in a
		// language that happens to notice would say so.
		const (
			id     = "getServerInfo"
			want   = "ServerInfo"
			prefix = "#/components/schemas/"
		)

		byID := make(map[string]operation)
		for _, op := range operations(root) {
			byID[op.id] = op
		}

		op, ok := byID[id]
		if !ok {
			t.Fatalf("no operation with operationId %q in the contract", id)
		}

		schema := field(field(field(field(op.node, "responses"), "200"), "content"), "application/json")
		schema = field(schema, "schema")
		if schema == nil {
			t.Fatalf("%s: no 200 application/json schema", id)
		}
		if ref := text(field(schema, "$ref")); ref != prefix+want {
			t.Fatalf("%s answers with %q, want %q — the build detail lives in one named "+
				"component so that all three generators emit one type for it, and so that the "+
				"rules below can be stated about it at all", id, ref, prefix+want)
		}

		component := field(field(field(root, "components"), "schemas"), want)
		if component == nil {
			t.Fatalf("%s references %s, which is not defined in components.schemas", id, prefix+want)
		}

		var properties []string
		for _, property := range entries(field(component, "properties")) {
			properties = append(properties, property.key)
		}
		// slices.Equal is order-sensitive and entries() preserves document order,
		// so this is the property set *and* the order the document declares it
		// in, which is what the health body is pinned to as well.
		if wantProperties := []string{"version", "uptimeSeconds", "streamingUnsigned"}; !slices.Equal(properties, wantProperties) {
			t.Errorf("%s declares %v, want exactly %v — the server sets these three field by "+
				"field, so a fourth property here is a key the document promises and no build "+
				"of this server sends", want, properties, wantProperties)
		}

		var required []string
		if list := field(component, "required"); list != nil && list.Kind == yaml.SequenceNode {
			for _, entry := range list.Content {
				required = append(required, entry.Value)
			}
		}
		// The split is the assertion, not the count. `version` is absent from a
		// build made outside the release pipeline and the server omits the key
		// entirely, so requiring it would make every generated client demand a
		// field the ordinary build does not send; the other two are answered on
		// every response, and leaving either optional would oblige a monitor to
		// treat "cannot stream" and "did not say" as the same thing.
		//
		// Sorted before comparing, unlike properties above: `required` is a set
		// to OpenAPI, and every generator treats it as one, so a reorder of it
		// in the document changes nothing any of the three emits — comparing by
		// document order here would fail on an edit that is not actually a
		// regression.
		wantRequired := []string{"uptimeSeconds", "streamingUnsigned"}
		gotSorted, wantSorted := slices.Clone(required), slices.Clone(wantRequired)
		slices.Sort(gotSorted)
		slices.Sort(wantSorted)
		if !slices.Equal(gotSorted, wantSorted) {
			t.Errorf("%s requires %v, want exactly %v — `version` is omitted by a build with "+
				"none to report, and the other two are on every response a client branches on",
				want, required, wantRequired)
		}
	})

	t.Run("getSubtitle answers a WebVTT file and is no longer a stub", func(t *testing.T) {
		// Attributes checked: the `text/vtt` entry under getSubtitle's 200
		// `content`, the `$ref` on its 200's Cache-Control header, the absence
		// of a `'501'` response, and the absence of the NotImplemented component.
		t.Parallel()

		// A <track> element is handed WebVTT and nothing else, so a 200 declared
		// as JSON would give every generated client a body it cannot use. Its
		// Cache-Control is the subtitle-specific component because the policy is
		// private where a thumbnail's is public: the request carried a device
		// token. The 501 was the stub's answer until #609 served the file, and a
		// client still generated with it would carry a branch the server can no
		// longer take — so it goes, and so does the shared component nothing
		// else referenced.
		const (
			id           = "getSubtitle"
			wantCacheRef = "#/components/headers/SubtitleCacheControl"
		)

		byID := make(map[string]operation)
		for _, op := range operations(root) {
			byID[op.id] = op
		}
		op, ok := byID[id]
		if !ok {
			t.Fatalf("no operation with operationId %q in the contract", id)
		}
		responses := field(op.node, "responses")

		ok200 := field(responses, "200")
		if ok200 == nil {
			t.Fatalf("%s (%s) declares no 200 response", op.route(), id)
		}
		var mediaTypes []string
		for _, media := range entries(field(ok200, "content")) {
			mediaTypes = append(mediaTypes, media.key)
		}
		if !slices.Contains(mediaTypes, "text/vtt") {
			t.Errorf("%s (%s) declares its 200 as %v, want a `text/vtt` entry — a <track> "+
				"element reads WebVTT, and the type is what every generated client decodes by",
				op.route(), id, mediaTypes)
		}

		cacheRef := text(field(field(field(ok200, "headers"), "Cache-Control"), "$ref"))
		if cacheRef != wantCacheRef {
			t.Errorf("%s (%s): the 200's Cache-Control header is %q, want a $ref to %s — the "+
				"policy is private, since the request carried a device token",
				op.route(), id, cacheRef, wantCacheRef)
		}

		if field(responses, "501") != nil {
			t.Errorf("%s (%s) still declares a 501; the operation is served now, and a client "+
				"generated against it would branch on an answer the server never gives",
				op.route(), id)
		}

		if field(field(field(root, "components"), "responses"), "NotImplemented") != nil {
			t.Errorf("components.responses.NotImplemented is still defined; getSubtitle was the " +
				"only operation it was declared for, and an unreferenced response component is " +
				"documentation for a state no operation is in")
		}
	})

	t.Run("createStreamUrl declares that its 200 is never stored", func(t *testing.T) {
		// Attributes checked: the `$ref` on createStreamUrl's 200's Cache-Control
		// header, and the existence of the NoStoreCacheControl component.
		t.Parallel()

		// The body is a signed URL, a credential until it expires. The directive
		// is declared rather than left to RFC 9111's rule for requests carrying
		// an Authorization header, because one authorised by Home Assistant
		// identity through Ingress carries none.
		const (
			id            = "createStreamUrl"
			wantComponent = "NoStoreCacheControl"
			wantCacheRef  = "#/components/headers/" + wantComponent
		)

		byID := make(map[string]operation)
		for _, op := range operations(root) {
			byID[op.id] = op
		}
		op, ok := byID[id]
		if !ok {
			t.Fatalf("no operation with operationId %q in the contract", id)
		}

		ok200 := field(field(op.node, "responses"), "200")
		if ok200 == nil {
			t.Fatalf("%s (%s) declares no 200 response", op.route(), id)
		}

		cacheRef := text(field(field(field(ok200, "headers"), "Cache-Control"), "$ref"))
		if cacheRef != wantCacheRef {
			t.Errorf("%s (%s): the 200's Cache-Control header is %q, want a $ref to %s — the "+
				"body is a credential until it expires, so no cache may keep it",
				op.route(), id, cacheRef, wantCacheRef)
		}

		if field(field(field(root, "components"), "headers"), wantComponent) == nil {
			t.Errorf("components.headers.%s is not defined", wantComponent)
		}
	})

	t.Run("a file's media details list its audio and subtitle tracks", func(t *testing.T) {
		// Attributes checked: MediaInfo's `required` list, the `type` and the
		// `items` `$ref` of its `audioTracks` and `subtitleTracks` properties, and
		// the existence of the AudioTrack and SubtitleTrack components.
		t.Parallel()

		// Required rather than optional, because a file probed before tracks were
		// recorded is answered with empty lists rather than with none: a player
		// reads "no alternative audio" and "not known" the same way, and an
		// optional list would oblige every generated client to branch on a case
		// the server never sends. Items are named components so that all three
		// generators emit one type per track kind rather than an anonymous one.
		const prefix = "#/components/schemas/"
		schemas := field(field(root, "components"), "schemas")
		mediaInfo := field(schemas, "MediaInfo")
		if mediaInfo == nil {
			t.Fatal("components.schemas.MediaInfo is not defined")
		}

		var required []string
		if list := field(mediaInfo, "required"); list != nil && list.Kind == yaml.SequenceNode {
			for _, entry := range list.Content {
				required = append(required, entry.Value)
			}
		}

		for _, tc := range []struct {
			property string
			item     string
		}{
			{property: "audioTracks", item: "AudioTrack"},
			{property: "subtitleTracks", item: "SubtitleTrack"},
		} {
			t.Run(tc.property, func(t *testing.T) {
				// Attributes checked: membership in `required`, the property's
				// `type`, its `items` `$ref`, and that the referenced component
				// exists.
				t.Parallel()

				if !slices.Contains(required, tc.property) {
					t.Errorf("MediaInfo requires %v, want %q among them — the list is always sent, "+
						"empty for a file with no recorded tracks", required, tc.property)
				}
				property := field(field(mediaInfo, "properties"), tc.property)
				if property == nil {
					t.Fatalf("MediaInfo declares no %q property", tc.property)
				}
				if got := text(field(property, "type")); got != "array" {
					t.Errorf("MediaInfo.%s is `type: %s`, want `array`", tc.property, got)
				}
				if ref := text(field(field(property, "items"), "$ref")); ref != prefix+tc.item {
					t.Errorf("MediaInfo.%s items are %q, want a $ref to %s — an inline item "+
						"schema is an anonymous type in every generated client", tc.property, ref, prefix+tc.item)
				}
				if field(schemas, tc.item) == nil {
					t.Errorf("components.schemas.%s is not defined, though MediaInfo.%s needs it",
						tc.item, tc.property)
				}
			})
		}
	})
}

// TestSchemeAlternatives pins scenario 19: schemeAlternatives on literal
// `security` lists, so a shape scenario 4 must refuse is shown to be refused
// rather than summarised into the names it happens to contain.
func TestSchemeAlternatives(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// security is a `security` list's YAML; empty for no node at all.
		security string
		// want is the names schemeAlternatives returns.
		want []string
		// wantOK is its ok.
		wantOK bool
	}{
		{name: "no security node", security: "", want: nil, wantOK: false},
		{name: "a mapping rather than a list", security: "adminAuth: []\n", want: nil, wantOK: false},
		{
			// An empty list is OpenAPI's spelling of "no authentication".
			name: "an empty list", security: "[]\n", want: nil, wantOK: false,
		},
		{name: "one requirement", security: "- adminAuth: []\n", want: []string{"adminAuth"}, wantOK: true},
		{
			name:     "two alternatives, in document order",
			security: "- adminAuth: []\n- ingressAuth: []\n",
			want:     []string{"adminAuth", "ingressAuth"},
			wantOK:   true,
		},
		{
			name:     "the same two alternatives the other way round",
			security: "- ingressAuth: []\n- adminAuth: []\n",
			want:     []string{"ingressAuth", "adminAuth"},
			wantOK:   true,
		},
		{
			// The empty requirement makes the route open whatever else is listed.
			name:     "an empty requirement among the alternatives",
			security: "- {}\n- adminAuth: []\n",
			want:     nil,
			wantOK:   false,
		},
		{
			// Both schemes at once, which is a combination rather than a choice.
			name:     "one requirement naming two schemes",
			security: "- adminAuth: []\n  ingressAuth: []\n",
			want:     nil,
			wantOK:   false,
		},
		{
			name:     "an alternative naming two schemes after a valid one",
			security: "- adminAuth: []\n- adminAuth: []\n  ingressAuth: []\n",
			want:     nil,
			wantOK:   false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the names and ok schemeAlternatives returns.
			t.Parallel()

			var list *yaml.Node
			if tt.security != "" {
				var doc yaml.Node
				if err := yaml.Unmarshal([]byte(tt.security), &doc); err != nil {
					t.Fatalf("decode %q: %v", tt.security, err)
				}
				list = doc.Content[0]
			}
			got, ok := schemeAlternatives(list)
			if ok != tt.wantOK || !slices.Equal(got, tt.want) {
				t.Errorf("schemeAlternatives(%q) = %q, %t, want %q, %t",
					tt.security, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
