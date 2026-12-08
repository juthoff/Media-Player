// Tests for what startPairing does to PairingRequest.deviceName before it
// bounds it and before it stores it: textsafe.StripControlAndBidi runs first, so
// the name an approver reads carries no control or bidi-formatting character,
// then strings.Fields collapses whatever whitespace survives — including an
// interior tab or forced line break, which the strip alone leaves standing —
// to a single space with none at either end. Both of the contract's bounds
// are measured on what comes out of that, not on what arrived (#79), and the
// lower one is asked as textsafe.VisiblyEmpty rather than as a test for "", so a
// name of nothing but runes the strip keeps that draw nothing — a kept joiner,
// a Hangul filler, a braille pattern blank — is refused as missing too (#369).
//
// Package api_test, and every scenario drives the real handler with a real
// authenticator over a real index, the same as pairing_test.go. That matters
// more here than usual: what is under test is the value that reaches the
// database, and the only honest way to read it back is the way an operator
// does — approve the attempt and look at the device the approval minted. A stub
// authenticator would answer with whatever the scenario handed it and would say
// nothing about what was persisted.
//
// The stripping is deliberately ordered ahead of both bounds, and each half of
// that ordering has a scenario. Ahead of the emptiness check, so a name of
// nothing but control characters is refused with the same "a device name is
// required" the contract promises for one that arrived empty, rather than being
// stored as an empty string an approval screen renders as nothing. Ahead of the
// length check, so the sixty-four characters this server enforces are the
// sixty-four an approver will actually see — a name is never refused for length
// it loses on the way in. The reverse ordering would bound the received payload
// instead, which is not this bound's job: readBody's own http.MaxBytesReader
// already caps what may arrive.
//
// Every character with no glyph a keyboard produces is either a package-level
// name built from its code point — rightToLeftOverride, bellCharacter,
// threeControlChars and the rest — or, where Go supplies an escape for it, that
// escape written directly, \t or \n; no scenario embeds the byte itself (#432).
// The whole subject here is characters that render as nothing, or as
// something other than what they are, which is exactly the property that
// makes an embedded byte a poor way to record most of them: a diff, an editor
// or this comment's own rendering can silently reorder or hide one, the same
// failure this file exists to catch in the code under test. A table row's
// scenario name says what is really there when the value itself cannot.
//
// The harness — newHandler, newAuth, openIndex, sendAs, doAs and decodeJSON —
// lives in api_test.go and handlers_test.go; startPairing,
// approvePairing and assertAbsent live in pairing_test.go, as does
// deviceNameMaxLength.
//
// Scenarios, all in TestStartPairingStripsDeviceName:
//  1. an ordinary name is stored exactly as it was sent — checks: the status
//     code and the stored Device.Name
//  2. a name padded with ordinary spaces at both ends is trimmed — checks: the
//     status code and the stored Device.Name
//  3. a doubled interior space is collapsed to one — checks: the status code
//     and the stored Device.Name
//  4. a right-to-left override is stripped rather than refused — checks: the
//     status code and the stored Device.Name
//  5. a control character between two words is stripped — checks: the status
//     code and the stored Device.Name
//  6. a tab inside a name is collapsed to a space, because StripControlAndBidi
//     keeps it but the handler's own collapse does not — checks: the status
//     code and the stored Device.Name
//  7. a zero-width joiner survives, because it is content in the scripts that
//     rely on it — checks: the status code and the stored Device.Name
//  8. a forced line break inside a name is collapsed the same way a tab is —
//     checks: the status code and the stored Device.Name
//  9. a name of nothing but control characters is refused as required, not
//     stored empty — checks: the status code, Error.Code, Error.Message and
//     Error.Details
//  10. a name of nothing but bidi-formatting characters is refused the same
//     way — checks: the same four
//  11. a name of zero-width characters around a space is refused as required —
//     checks: the same four
//  12. a soft hyphen alone is refused as required — checks: the same four
//  13. tab and newline alone are refused as required, which is where the
//     whitespace carve-out meets the emptiness check — checks: the same four
//  14. a name over the cap only while its format characters are counted is
//     accepted — checks: the status code and the stored Device.Name
//  15. a name of exactly the cap once stripped is accepted — checks: the status
//     code and the stored Device.Name
//  16. a name one character past the cap once stripped is refused as too long —
//     checks: the status code, Error.Code, Error.Message and Error.Details
//  17. no U+202E survives into either response an approver reads, as either the
//     rune or the escape encoding/json would emit for it — checks: the raw
//     bytes of the approval and of the device list
//  18. a refused name opens no pairing attempt — checks: the status code and
//     Error.Message of the refusal, the absence of either code from its body,
//     and the status code of the pairing that follows it
//  19. a zero-width joiner alone is refused as required: StripControlAndBidi
//     keeps it and strings.Fields does not see it, so only a test for what
//     renders catches it (#369) — checks: the status code, Error.Code,
//     Error.Message and Error.Details
//  20. a zero-width non-joiner alone is refused the same way — checks: the
//     same four
//  21. a joiner, a space and a non-joiner — what the collapse leaves is two
//     joiners around a space, still nothing drawn — checks: the same four
//  22. a braille pattern blank alone, a symbol whose glyph is empty by design,
//     is refused as required — checks: the same four
//  23. a Hangul filler alone, default-ignorable but neither Cf nor whitespace,
//     is refused as required — checks: the same four
//  24. the two conjoining Hangul fillers together are refused as required —
//     checks: the same four
//  25. a variation selector with nothing to select is refused as required —
//     checks: the same four
//  26. a run of joiners past the cap is refused as required rather than as too
//     long, because what renders as nothing is measured before its length is
//     — checks: the same four
//  27. a letter followed by a variation selector is accepted and stored as
//     sent, since the selector has a glyph to modify — checks: the status code
//     and the stored Device.Name
//
// Out of scope:
//   - Which characters StripControlAndBidi removes and which it keeps, and
//     which of the kept ones VisiblyEmpty counts as drawing nothing.
//     internal/textsafe's subject; scenarios 6, 7 and 19-27 pin only that this
//     call site takes those two functions' answers rather than carrying a
//     second, drifting implementation of either rule.
//   - A deviceName carrying invalid UTF-8. encoding/json will not decode one
//     into a Go string unchanged, so no such value can reach this handler.
//   - How an approval screen renders a name once it has strong directional
//     characters in it. Stripping removes the explicit override/embedding/
//     isolate controls; it cannot and should not remove a legitimate Hebrew or
//     Arabic character, so the Unicode Bidi Algorithm can still reorder
//     neutrals around the name unless the screen isolates it. #370 tracks that
//     as a rendering requirement, not a server-side one.
package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

const (
	// rightToLeftOverride is U+202E, the character the issue is named for: it
	// reorders every character after it wherever the string is rendered, so a
	// name carrying one reads as something other than what was sent on the very
	// screen an approver decides from.
	rightToLeftOverride = string(rune(0x202E))
	// leftToRightMark is U+200E, a bidi-formatting character with no glyph
	// that, trailing a run of Latin letters as it does here, reorders nothing.
	// It is here for the length scenarios rather than the rendering ones: it is
	// the cheapest way to make a name long without making it look long.
	leftToRightMark = string(rune(0x200E))
	// zeroWidthJoiner is U+200D, the one half of StripControlAndBidi's carve-out
	// this file asserts survives between two letters — category Cf like the
	// rest, and real content in the scripts that rely on it — and asserts is
	// refused as required when nothing else is there for it to join (#369).
	zeroWidthJoiner = string(rune(0x200D))
	// zeroWidthNonJoiner is U+200C, the other half of that carve-out. Kept for
	// the same reason as the joiner, and like it a name of nothing else draws
	// nothing on the approval screen (#369).
	zeroWidthNonJoiner = string(rune(0x200C))
)

// braillePatternBlank is U+2800, the braille cell with no dots raised: a
// symbol, category So, that no strip and no whitespace test reaches, whose
// glyph is empty on purpose — which is what lists of characters for faking an
// empty name offer it for (#369).
const braillePatternBlank = string(rune(0x2800))

// hangulFiller is U+3164 HANGUL FILLER, a default-ignorable letter outside
// category Cf: StripControlAndBidi keeps it, unicode.IsSpace does not know it,
// and every font draws it as a blank of letter width (#369).
const hangulFiller = string(rune(0x3164))

// hangulChoseongFiller and hangulJungseongFiller are U+115F and U+1160, the
// two conjoining-jamo fillers that stand in for a missing initial or medial in
// a decomposed syllable. Alone, with no syllable to fill, each is as blank as
// hangulFiller and default-ignorable for the same reason (#369).
const (
	hangulChoseongFiller  = string(rune(0x115F))
	hangulJungseongFiller = string(rune(0x1160))
)

// variationSelector16 is U+FE0F, the selector that asks for an emoji
// presentation of the character before it. After a letter it modifies a glyph
// and is content; alone it has nothing to select and renders as nothing, which
// is the difference scenarios 25 and 27 pin from either side (#369).
const variationSelector16 = string(rune(0xFE0F))

// lineSeparator is U+2028, a forced line break that survives
// StripControlAndBidi (it is neither Cf nor caught by unicode.IsControl) and
// is a browser-level line break regardless of CSS white-space, unlike a tab.
const lineSeparator = string(rune(0x2028))

// escapedRightToLeftOverride is the six ASCII bytes a backslash, the letter u
// and the four hex digits 2, 0, 2, e spell out — the escape encoding/json
// would emit for rightToLeftOverride, as distinct from the three UTF-8 bytes
// of the rune itself. Built by concatenation rather than written as one
// string literal, because most editors and text tools treat that exact
// six-byte sequence as the escape it names and silently expand it back into
// the rune — which would make the scenario that checks for this string
// indistinguishable from the one that checks for the rune.
const escapedRightToLeftOverride = `\` + "u202e"

// bellCharacter is U+0007, the C0 control ASCII names BEL: audible on a
// terminal, invisible everywhere else, and neither Cf nor whitespace, so
// StripControlAndBidi drops it outright rather than keeping it the way it
// keeps a tab.
const bellCharacter = string(rune(0x07))

// threeControlChars is U+0001, U+0002 and U+0003 back to back — three C0
// controls with no assigned meaning here at all, standing in for "a name of
// nothing but control characters" without any one of them needing its own
// name.
const threeControlChars = string(rune(0x01)) + string(rune(0x02)) + string(rune(0x03))

// fiveBidiFormatters is U+202A through U+202E in order — every explicit
// embedding and override LRE/RLE/PDF/LRO/RLO the Unicode Bidi Algorithm
// defines, run together as "a name of nothing but bidi-formatting
// characters" rather than singling out rightToLeftOverride's own U+202E a
// second time.
const fiveBidiFormatters = string(rune(0x202A)) + string(rune(0x202B)) + string(rune(0x202C)) +
	string(rune(0x202D)) + string(rune(0x202E))

// zeroWidthSpaceAroundJoiner is U+200B ZERO WIDTH SPACE, an ordinary space
// and U+2060 WORD JOINER: both zero-width characters are category Cf and go,
// leaving only the space between them — which the emptiness check after the
// collapse then refuses on its own.
const zeroWidthSpaceAroundJoiner = string(rune(0x200B)) + " " + string(rune(0x2060))

// softHyphen is U+00AD, category Cf, invisible unless a renderer breaks a
// line at it — never on its own, since there is nothing on either side of it
// here to hyphenate.
const softHyphen = string(rune(0x00AD))

// embedThenZeroWidthSpace is U+202A LEFT-TO-RIGHT EMBEDDING followed by
// U+200B ZERO WIDTH SPACE: two different reasons to strip a character
// (bidi-formatting, then Cf-but-not-bidi) chained in the two-request scenario
// that confirms a refused name opens no pairing attempt.
const embedThenZeroWidthSpace = string(rune(0x202A)) + string(rune(0x200B))

// deviceNameBody renders a pairing request carrying name.
//
// pairing_test.go's quote cannot express these scenarios: a C0 control
// character is not legal raw inside a JSON string, so a body built by escaping
// only the quote and the backslash would be refused by the decoder before
// StartPairing ever saw it — and the scenario would then be passing for having
// sent something malformed rather than for anything about stripping. Everything
// at or above U+0020 is written out as itself, which is what keeps the
// bidi-formatting cases honest: those arrive as the literal characters a client
// would send, not as an escape the decoder had to expand first.
func deviceNameBody(name string) string {
	var b strings.Builder
	b.WriteString(`{"deviceName":"`)
	for _, r := range name {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteString(`"}`)
	return b.String()
}

// storedDeviceName approves the attempt behind session and returns the device
// name the server recorded for it.
//
// Read back twice, from the approval and then from the admin device list, and
// asserted to agree. The approval response alone would leave one reading open
// that these scenarios have to close: a handler that stripped the name on its
// way into the response while storing the raw one would satisfy every assertion
// against the approval and none against the list, and it is the list an
// operator actually reads when deciding which device to revoke.
func storedDeviceName(t *testing.T, handler http.Handler, session gen.PairingSession) string {
	t.Helper()

	approval := approvePairing(t, handler, session.UserCode)
	if approval.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/admin/pairing/approve = %d, want %d (body: %s)",
			approval.Code, http.StatusOK, approval.Body)
	}
	var approved gen.Device
	decodeJSON(t, approval, &approved)

	listed := doAs(t, handler, http.MethodGet, "/api/v1/admin/devices", "Bearer "+testAdminToken)
	if listed.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/admin/devices = %d, want %d (body: %s)",
			listed.Code, http.StatusOK, listed.Body)
	}
	var list gen.DeviceList
	decodeJSON(t, listed, &list)

	for _, device := range list.Items {
		if device.Id != approved.Id {
			continue
		}
		if device.Name != approved.Name {
			t.Errorf("the device list reports Device.Name = %q where the approval reported %q; "+
				"the name an operator reads has to be the one that was stored",
				device.Name, approved.Name)
		}
		return device.Name
	}

	t.Fatalf("the device list carries no device with Id %q, want the one the approval minted",
		approved.Id)
	return ""
}

// wantRequired and wantTooLong are the two sentences startPairing refuses a
// device name with.
//
// Restated rather than asserted as "some 400", because the difference between
// them is the whole point of the ordering under test: a name that scrubs away to
// nothing has to read as missing rather than as overlong, and a name that is
// still too long once scrubbed has to read as overlong rather than as missing.
const (
	wantRequired = "a device name is required"
	wantTooLong  = "the device name is too long"
)

// TestStartPairingStripsDeviceName checks that startPairing strips control and
// bidi-formatting characters out of a device name before bounding it and before
// storing it, and refuses as required a name that renders as nothing once
// stripped and collapsed, not only one that is empty (#369). See the file
// header for the scenario list.
func TestStartPairingStripsDeviceName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// sent is the deviceName as it arrives.
		sent string
		// wantStored is the name the server must record, checked only where the
		// pairing is accepted.
		wantStored string
		// wantMessage is the refusal, empty where the pairing is accepted.
		wantMessage string
	}{
		{
			name:       "an ordinary name, which nothing here may touch",
			sent:       "Kitchen tablet",
			wantStored: "Kitchen tablet",
		},
		{
			name: "a name padded with ordinary spaces at both ends, trimmed rather than stored with them",
			// The contract promises "a single space between words with none at
			// either end" — this is the end half. A regression that swapped the
			// collapse for a bare TrimSpace would still pass this row, which is why
			// the next one exists too.
			sent:       "  Kitchen tablet  ",
			wantStored: "Kitchen tablet",
		},
		{
			name: "a doubled interior space, collapsed to one",
			// The word half of the same contract promise. TrimSpace alone leaves an
			// interior run of spaces untouched; only Fields/Join collapses it, which
			// is what this row is for that the previous one is not.
			sent:       "Kitchen   tablet",
			wantStored: "Kitchen tablet",
		},
		{
			name: "a right-to-left override, which reorders everything after it wherever it is shown",
			// The case the issue names: an approver reading this off a screen sees
			// something other than what was sent, and approves it.
			sent:       "Kitchen " + rightToLeftOverride + "tablet",
			wantStored: "Kitchen tablet",
		},
		{
			name:       "a bell between two words, which renders as nothing and may ring a terminal",
			sent:       "Kitchen" + bellCharacter + " tablet",
			wantStored: "Kitchen tablet",
		},
		{
			name: "a tab, which StripControlAndBidi keeps but the handler's own collapse does not",
			// StripControlAndBidi leaves it alone because it is also whitespace, and
			// dropping it there would weld the two words either side of it together
			// with nothing left to signal a break. But that carve-out assumes a
			// caller runs strings.Fields afterward, the way every caller inside
			// internal/naming does — a tab is a forced line break's smaller cousin,
			// and either one left standing could still misrepresent how the name
			// lays out on the one screen that matters (#79). internal/scanner also
			// calls StripControlAndBidi from outside internal/naming (#310), on
			// display text of its own, and takes the same collapse there (#371);
			// this file is only this handler's subject.
			sent:       "Kitchen\ttablet",
			wantStored: "Kitchen tablet",
		},
		{
			name: "a zero-width joiner, which is ordinary content in the scripts that use it",
			// The other carve-out, and the one where over-stripping would corrupt a
			// name a household meant to type rather than defend against one.
			sent:       "Zimmer" + zeroWidthJoiner + "fernseher",
			wantStored: "Zimmer" + zeroWidthJoiner + "fernseher",
		},
		{
			name: "a forced line break inside a name, collapsed the same way a tab is",
			// U+2028 is neither Cf nor caught by unicode.IsControl, so
			// StripControlAndBidi leaves it standing; unlike a tab, a browser
			// breaks the line for it regardless of any white-space rule an
			// approval screen sets. Left uncollapsed, a name could still detach
			// its second line from the field it belongs to and read as part of
			// the screen's own chrome rather than as what the device called
			// itself (#79).
			sent:       "Kitchen" + lineSeparator + lineSeparator + "already approved",
			wantStored: "Kitchen already approved",
		},
		{
			name:        "a name of nothing but control characters, which would otherwise be stored empty",
			sent:        threeControlChars,
			wantMessage: wantRequired,
		},
		{
			name:        "a name of nothing but bidi-formatting characters",
			sent:        fiveBidiFormatters,
			wantMessage: wantRequired,
		},
		{
			name:        "a name of zero-width characters around a space, which reads as empty once stripped",
			sent:        zeroWidthSpaceAroundJoiner,
			wantMessage: wantRequired,
		},
		{
			name:        "a soft hyphen alone, which renders as nothing at all",
			sent:        softHyphen,
			wantMessage: wantRequired,
		},
		{
			name: "a tab and a newline alone, which survive the strip and are still not a name",
			// Where the whitespace carve-out meets the emptiness check: these are
			// kept by the strip and refused by the strings.Fields collapse after it.
			sent:        "\t\n",
			wantMessage: wantRequired,
		},
		{
			name: "a name past the cap only while its format characters are counted",
			// Seventy characters arrive and sixty are stored. Refusing this would
			// refuse a name for length it does not have by the time anybody sees it,
			// which is what the strip running first buys.
			sent:       strings.Repeat("a", 60) + strings.Repeat(leftToRightMark, 10),
			wantStored: strings.Repeat("a", 60),
		},
		{
			name:       "a name of exactly the cap once its format characters are gone",
			sent:       strings.Repeat("a", deviceNameMaxLength) + strings.Repeat(rightToLeftOverride, 5),
			wantStored: strings.Repeat("a", deviceNameMaxLength),
		},
		{
			name: "a name one character past the cap once stripped, which the strip cannot rescue",
			// The half of the ordering that still refuses: stripping shortens a
			// name, it does not exempt one.
			sent:        strings.Repeat("a", deviceNameMaxLength+1) + strings.Repeat(rightToLeftOverride, 5),
			wantMessage: wantTooLong,
		},
		{
			name: "a zero-width joiner alone, kept by the strip and invisible to the collapse",
			// The issue's own repro (#369). The joiner is content between two
			// letters — the row above that keeps "Zimmer"+ZWJ+"fernseher" intact
			// is why StripControlAndBidi never drops it — but with no letter on
			// either side it joins nothing, and a Go string that is not "" is still
			// a Device.Name that draws nothing on the one screen an approver
			// decides from. Only a test for what renders, not for what is left,
			// can tell the two apart.
			sent:        zeroWidthJoiner,
			wantMessage: wantRequired,
		},
		{
			name:        "a zero-width non-joiner alone, the other kept joiner",
			sent:        zeroWidthNonJoiner,
			wantMessage: wantRequired,
		},
		{
			name: "a joiner, a space and a non-joiner, which the collapse leaves as two joiners around a space",
			// strings.Fields sees two non-space runs and keeps the space between
			// them, so what reaches the emptiness test is three runes long and
			// renders as nothing at all.
			sent:        zeroWidthJoiner + " " + zeroWidthNonJoiner,
			wantMessage: wantRequired,
		},
		{
			name:        "a braille pattern blank alone, a symbol whose glyph is empty by design",
			sent:        braillePatternBlank,
			wantMessage: wantRequired,
		},
		{
			name:        "a Hangul filler alone, default-ignorable but neither Cf nor whitespace",
			sent:        hangulFiller,
			wantMessage: wantRequired,
		},
		{
			name:        "the two conjoining Hangul fillers together, with no syllable to fill",
			sent:        hangulChoseongFiller + hangulJungseongFiller,
			wantMessage: wantRequired,
		},
		{
			name:        "a variation selector alone, with nothing to select",
			sent:        variationSelector16,
			wantMessage: wantRequired,
		},
		{
			name: "a run of joiners past the cap, refused as required rather than as too long",
			// The same ordering scenario 16 pins from the other side: the
			// "required" test runs before the length test, so a name that renders
			// as nothing reads as missing however many runes it took to render it.
			sent:        strings.Repeat(zeroWidthJoiner, deviceNameMaxLength+1),
			wantMessage: wantRequired,
		},
		{
			name: "a letter followed by a variation selector, which has a glyph to modify",
			// The selector is kept as content here for the same reason the joiner is
			// kept between two letters: the test is for a name that draws nothing,
			// not for one that carries an invisible rune.
			sent:       "A" + variationSelector16,
			wantStored: "A" + variationSelector16,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the status code, the stored Device.Name, and on a
			// refusal Error.Code, Error.Message and Error.Details.
			t.Parallel()

			// A handler per case rather than one shared across the table: each
			// accepted case opens an attempt and approves it, and the pairing routes
			// carry both a per-address rate limit and a cap on how many attempts may
			// be open at once. Sharing one would make a later case's answer depend on
			// how many earlier ones happened to run.
			handler := newHandler(t, api.Options{})
			rec := sendAs(t, handler, http.MethodPost, "/api/v1/pairing", deviceNameBody(tc.sent), "")

			if tc.wantMessage != "" {
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("POST /api/v1/pairing = %d, want %d (body: %s)",
						rec.Code, http.StatusBadRequest, rec.Body)
				}
				var body gen.Error
				decodeJSON(t, rec, &body)
				if got, want := body.Code, "invalid_request"; got != want {
					t.Errorf("Error.Code = %q, want %q", got, want)
				}
				if got := body.Message; got != tc.wantMessage {
					t.Errorf("Error.Message = %q, want %q — the two refusals are what this ordering "+
						"decides between", got, tc.wantMessage)
				}
				if body.Details == nil || *body.Details != "deviceName" {
					t.Errorf("Error.Details = %v, want %q", body.Details, "deviceName")
				}
				return
			}

			if rec.Code != http.StatusCreated {
				t.Fatalf("POST /api/v1/pairing with %q = %d, want %d (body: %s)",
					tc.sent, rec.Code, http.StatusCreated, rec.Body)
			}
			var session gen.PairingSession
			decodeJSON(t, rec, &session)

			if got := storedDeviceName(t, handler, session); got != tc.wantStored {
				t.Errorf("the stored Device.Name = %q, want %q — an approver decides what to let "+
					"into the house by reading this string", got, tc.wantStored)
			}
			// The bound the household was promised, measured on what was stored
			// rather than on what arrived. This guards the scenario as much as the
			// server: an expectation past the cap would be asserting that the
			// handler stores something it is supposed to refuse.
			if n := utf8.RuneCountInString(tc.wantStored); n > deviceNameMaxLength {
				t.Errorf("the scenario expects a stored name of %d characters, which is past the "+
					"contract's bound of %d", n, deviceNameMaxLength)
			}
		})
	}

	t.Run("no override reaches either screen an approver reads", func(t *testing.T) {
		// Attributes checked: the status code, and the raw bytes of the approval
		// and device-list bodies.
		t.Parallel()

		// The decoded name is asserted in the table above; this asserts the bytes.
		// A stripped Device.Name that still shipped the override somewhere else in
		// the response — echoed into another field, or re-added on the way out —
		// would reorder the rendering of whatever sits next to it just the same,
		// and decoding into a generated struct would never show it.
		handler := newHandler(t, api.Options{})
		rec := sendAs(t, handler, http.MethodPost, "/api/v1/pairing",
			deviceNameBody("Kitchen "+rightToLeftOverride+"tablet"), "")
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST /api/v1/pairing = %d, want %d (body: %s)",
				rec.Code, http.StatusCreated, rec.Body)
		}
		var session gen.PairingSession
		decodeJSON(t, rec, &session)

		approval := approvePairing(t, handler, session.UserCode)
		if approval.Code != http.StatusOK {
			t.Fatalf("POST /api/v1/admin/pairing/approve = %d, want %d (body: %s)",
				approval.Code, http.StatusOK, approval.Body)
		}
		listed := doAs(t, handler, http.MethodGet, "/api/v1/admin/devices", "Bearer "+testAdminToken)
		if listed.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/admin/devices = %d, want %d (body: %s)",
				listed.Code, http.StatusOK, listed.Body)
		}

		// Both the literal character and the \u escape encoding/json could emit
		// for it, since a client parsing the response arrives at the override
		// either way.
		for _, response := range []struct {
			what string
			body string
		}{
			{what: "the approval", body: approval.Body.String()},
			{what: "the device list", body: listed.Body.String()},
		} {
			if strings.Contains(response.body, rightToLeftOverride) {
				t.Errorf("%s carries a literal U+202E: %s", response.what, response.body)
			}
			if strings.Contains(strings.ToLower(response.body), escapedRightToLeftOverride) {
				t.Errorf("%s carries an escaped U+202E: %s", response.what, response.body)
			}
		}
	})

	t.Run("a name refused after stripping opens no pairing attempt", func(t *testing.T) {
		// Attributes checked: the status code and Error.Message of the refusal,
		// the absence of either code from its body, and the status code of the
		// pairing that follows it.
		t.Parallel()

		// The side effect the refusal must not have. A name that scrubbed away to
		// nothing and still opened an attempt would hold one of the household's
		// slots against a device that was told to go away, and nothing in the
		// refusal would say so. The cap is set to one so that a single following
		// request shows it: with a slot leaked, the honest pairing below comes
		// back 429 rather than opened.
		//
		// The per-address share is switched off for the reason pairing_test.go's
		// crowded-server scenario switches it off — every request here comes from
		// the one RemoteAddr httptest writes, and leaving both bounds in force
		// would leave the answer ambiguous about which produced it.
		db := openIndex(t)
		credentials := newAuth(t, db, storagetest.DiscardLogger(), auth.Options{
			AdminToken:                     testAdminToken,
			MaxOpenAttempts:                1,
			MaxOpenAttemptsPerAddressGroup: -1,
		})
		handler := newHandler(t, api.Options{DB: db, Auth: credentials})

		refused := sendAs(t, handler, http.MethodPost, "/api/v1/pairing",
			deviceNameBody(embedThenZeroWidthSpace), "")
		if refused.Code != http.StatusBadRequest {
			t.Fatalf("POST /api/v1/pairing with a name of nothing but stripped characters = %d, "+
				"want %d (body: %s)", refused.Code, http.StatusBadRequest, refused.Body)
		}
		var body gen.Error
		decodeJSON(t, refused, &body)
		if got := body.Message; got != wantRequired {
			t.Errorf("Error.Message = %q, want %q", got, wantRequired)
		}
		// A refusal that still handed out codes would leave the device polling a
		// pair nothing in the index is waiting for.
		assertAbsent(t, refused, "userCode", "deviceCode", "expiresAt")

		if next := startPairing(t, handler, "Kitchen tablet"); next.Code != http.StatusCreated {
			t.Errorf("the pairing after the refusal = %d, want %d (body: %s) — the refused name "+
				"took one of the household's open-attempt slots with it",
				next.Code, http.StatusCreated, next.Body)
		}
	})
}
