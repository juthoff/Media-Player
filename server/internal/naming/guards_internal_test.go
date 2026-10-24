// Tests for the unexported rules in this package that no exported entry point
// can reach — boundedNumber's conversion failure and seasonGroup.resolve's
// empty-folder answer — and for one that, until #382, could not be:
// markControlAndBidi's treatment of the two zero-width joiners. Each is a
// documented rule its own source comment states outright, and each is asserted
// here rather than through ParseMovie or ParseSeries because no input to either
// arrives at it, or because the input that does arrives at one shape at a time.
//
// Package naming, not naming_test, and deliberately so: naming_test.go's header
// says nothing unexported is reached for, and that stays true of the three
// external files, which drive the whole package through its two entry points.
// This file is the exception those three cannot be, one function at a time,
// with the reason it is unreachable from outside recorded per scenario rather
// than as a blanket claim:
//
//   - boundedNumber's strconv.Atoi failure needs a maxDigits argument larger
//     than an int can represent. Both call sites pass a constant 4
//     (maxEpisodeDigits, maxSeasonDigits), and four digits always convert, so
//     no filename or folder name reaches it. Scenario 2 is the standing proof
//     of that, so this file says why the branch is dormant instead of only
//     that it exists.
//   - markControlAndBidi is only ever called, from seriesTitle, on a series
//     folder whose name yielded nothing that renders through either earlier
//     stage. Since #382 that includes a folder of nothing but U+200C and
//     U+200D, which StripControlAndBidi keeps and strings.Fields does not
//     collapse, so season_test.go drives the joiner rows end to end. The table
//     here stays because it is the one place the rune-for-rune rule — joiners,
//     an override, both ends of the control range, whitespace of every kind
//     whether it is a control character or not, a non-joiner format character,
//     the default-ignorables outside category Cf (#420), a blank glyph
//     (#451), an ordinary rune and
//     a space beside ordinary text — is pinned together,
//     where the end-to-end rows cover one shape at a time.
//   - seasonGroup.resolve's empty-folder answer needs a group with no files,
//     and groupBySeason creates a group only in the statement immediately
//     before it appends the file that caused it (naming.go's bySeason map).
//     The one group with no files is withholdSeason's, and ParseSeries never
//     calls resolve on a withheld group, so resolve never meets one.
//
// Scenarios:
//  1. a digit run that no longer converts once the bound is raised past what an
//     int holds — checks: boundedNumber's returned number and ok, against the
//     same bound accepting the largest run that does convert
//  2. the two bounds this package actually passes leave that branch dormant —
//     checks: boundedNumber's returned number and ok for a full-width run at
//     maxEpisodeDigits and at maxSeasonDigits
//  3. the marking fallback marks the two zero-width joiners along with
//     everything else it recognises, with no carve-out — checks:
//     markControlAndBidi's returned string, rune for rune, over the joiners,
//     a directional override, the C0 and C1 ends of the control range, a
//     whitespace control character, a non-control space, an ideographic
//     space, a non-bidi format character, a Hangul filler, a combining
//     grapheme joiner and a supplementary variation selector (#420), a
//     braille pattern blank (#451), and ordinary runes with a space between
//     them
//  4. a season folder that collected no file yields no season — checks: the
//     *ParsedSeason and the []Unmatched seasonGroup.resolve returns, with and
//     without an anchor and a forced mode
//  5. the two predicates seriesTitle's fallback chain rests on stay in step:
//     every rune visiblyEmpty discounts, and every rune StripControlAndBidi
//     drops, is one markControlAndBidi marks — checks: markControlAndBidi's
//     returned string for every single-rune string across the whole code
//     space that either predicate counts as invisible, so that widening one
//     predicate without the other fails here rather than in a blank tile (#386)
//  6. the season folder's separator skip takes every listed separator and
//     every whitespace rune, and never a kept joiner or a digit — checks:
//     isNumberSeparator's verdict for every rune in numberSeparators, for every
//     rune across the code space that unicode.IsSpace reports, that
//     isKeptJoiner accepts, or that cutLeadingDigits reads as a digit (#400)
//  7. a variation selector at a title's right edge stays with the rune it
//     modifies and goes with it only when that rune is trimmed, and goes on
//     its own at the left edge (#420) — checks: trimTitle's returned string
//     for "A" plus the selector, "A -" plus it and it plus "A", and
//     isVariationSelector's verdict, for every Variation_Selector rune, and
//     how many the sweep found
//  8. every other default-ignorable rune outside category Cf comes off either
//     edge of a title and is left alone between two letters (#420) — checks:
//     trimTitle's returned string for the rune before "A", after "A" and
//     between "A" and "B", and drawsNothing's verdict, for every rune
//     ignorableBeyondFormat accepts that isVariationSelector does not, and how
//     many the sweep found
//  9. a prepended concatenation mark is kept in a title though it is category
//     Cf, because it draws, while the Cf runes beside it that draw nothing are
//     still dropped (#421) — checks: isPrependedConcatenationMark's,
//     dropsFromTitle's, drawsNothing's and visiblyEmpty's verdicts,
//     StripControlAndBidi's returned string between two letters and trimTitle's
//     with the mark leading digits, for every Prepended_Concatenation_Mark rune,
//     and how many the sweep found; and dropsFromTitle's and
//     isPrependedConcatenationMark's verdicts and StripControlAndBidi's
//     returned string for the interlinear annotation controls and the Egyptian
//     hieroglyph format controls
//  10. a real extension followed by a rune that draws nothing, or that every
//     title drops, is still read as that extension, while one followed by
//     whitespace or a rune that draws stays charged for it (#452) — checks:
//     scrubExtensionBoundary's returned string for "mp4" plus every rune
//     across the code space. ParseMovie and ParseSeries reach the boundary
//     end to end too, one rune at a time; this sweep is the one place the
//     whole set is held against drawsNothing
//
// Out of scope: two blocks this file used to list as unreachable are reached
// end to end since #419, and so are asserted there rather than here:
//
//   - seasonGroup.resolve's final "no episode survived" return, the
//     len(episodes) == 0 test after its per-file loop (naming.go). The
//     duplicate check alone still cannot empty a season, but a slot whose
//     winning file has a lookalike is withheld whole, and a season folder
//     whose every slot is withheld comes back nil with all its files reported.
//   - ParseSeries' "this group produced no season" path, the season != nil
//     test in its loop over groups (naming.go), which then skips the season
//     but still anchors the next one off the group's highest.
//
// Both are driven by numbering_test.go's "files that render the same claiming
// one episode slot" — the rows for a season whose every slot is withheld, on
// a whole and a truncated call, a fully withheld season zero, and a series
// whose only season is withheld.
package naming

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// TestBoundedNumberConversionGuard drives boundedNumber past the point where a
// digit run still converts, which needs a bound larger than either constant
// this package passes it. The guard's own comment calls the branch unreachable
// at four digits and says it is there so that raising a bound fails as a
// refused name rather than as a silent zero — this is that promise, asserted.
func TestBoundedNumberConversionGuard(t *testing.T) {
	t.Parallel()

	// The largest run that converts, and the same run with one more digit on
	// the end, which is that value multiplied by ten and so out of range on
	// any platform. Built from math.MaxInt rather than written out, because a
	// literal would be the 64-bit answer asserted on a 32-bit int.
	converts := strconv.Itoa(math.MaxInt)
	overflows := converts + "0"

	// One bound for both, wide enough that the length test cannot be what
	// refuses either of them: that is the whole point of the pairing, since a
	// case that only asserted the refusal would pass just as well if
	// boundedNumber had rejected the run for being too long.
	bound := len(overflows)

	t.Run("a run one digit past what an int holds", func(t *testing.T) {
		// Attributes checked: boundedNumber's returned number and ok.
		t.Parallel()

		number, ok := boundedNumber(overflows, bound)
		if ok {
			t.Errorf("boundedNumber(%q, %d) = %d, true — want a refusal: a run this long is "+
				"still short enough for the bound, so the conversion is the only thing that "+
				"can catch it, and accepting it would store whatever Atoi left behind",
				overflows, bound, number)
		}
		if number != 0 {
			t.Errorf("boundedNumber(%q, %d) returned %d alongside its refusal, want 0 — a "+
				"refused run has no number, and a caller that reads the value anyway must not "+
				"find half a conversion in it", overflows, bound, number)
		}
	})

	t.Run("the largest run that still converts, at the same bound", func(t *testing.T) {
		// Attributes checked: boundedNumber's returned number and ok.
		t.Parallel()

		number, ok := boundedNumber(converts, bound)
		if !ok || number != math.MaxInt {
			t.Errorf("boundedNumber(%q, %d) = %d, %t, want %d, true — the case above has to be "+
				"refused by the conversion rather than by the length test, and this is what says "+
				"the length test let a run of this size through", converts, bound, number, ok,
				math.MaxInt)
		}
	})
}

// TestBoundedNumberAtItsRealBounds is why the branch above is unreachable in
// production rather than merely untested: neither bound this package passes
// admits a run long enough to fail conversion. It is a regression guard on the
// constants as much as on the function — raising either one past what an int
// holds makes the case above live, and this is the test that stops that
// happening silently.
func TestBoundedNumberAtItsRealBounds(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		maxDigit int
	}{
		{name: "the episode bound leadingNumber passes", maxDigit: maxEpisodeDigits},
		{name: "the season bound parseSeasonFolder passes", maxDigit: maxSeasonDigits},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: boundedNumber's returned number and ok for a
			// run of the widest shape the bound admits.
			t.Parallel()

			digits := strings.Repeat("9", tc.maxDigit)

			number, ok := boundedNumber(digits, tc.maxDigit)
			if !ok {
				t.Fatalf("boundedNumber(%q, %d) refused the widest run its own bound admits — "+
					"every run this bound accepts has to convert, or a folder or filename this "+
					"package claimed to recognise comes back as a failure instead",
					digits, tc.maxDigit)
			}

			want, err := strconv.Atoi(digits)
			if err != nil {
				t.Fatalf("the test's own fixture %q does not convert at bound %d — the bound has "+
					"been raised past what an int holds, which makes "+
					"TestBoundedNumberConversionGuard's branch reachable from a real filename",
					digits, tc.maxDigit)
			}
			if number != want {
				t.Errorf("boundedNumber(%q, %d) = %d, want %d", digits, tc.maxDigit, number, want)
			}
		})
	}
}

// TestMarkControlAndBidiMarksJoiners drives the last-resort title fallback
// directly. seriesTitle reaches it only for a folder name that yielded nothing
// that renders through both earlier fallbacks, and since #382 a folder of
// nothing but joiners is one of those: StripControlAndBidi keeps the joiner
// and strings.Fields does not treat it as whitespace, so it arrives here
// intact and is marked along with everything else, there being no letter
// left for it to join. season_test.go pins that end to end; this table pins
// the rune-for-rune rule in one place, so that a carve-out reintroduced here
// — by value or by neighbourhood — fails beside the shapes it would not
// affect rather than only in the one it would.
func TestMarkControlAndBidiMarksJoiners(t *testing.T) {
	t.Parallel()

	// Named the same way naming_test.go names its own, and separately from it:
	// these are in-package constants for an in-package file, and neither set
	// can see the other.
	const (
		zeroWidthNonJoiner        = string(rune(0x200C))
		zeroWidthJoiner           = string(rune(0x200D))
		bidiOverride              = string(rune(0x202E))
		formatZeroWidthSpace      = string(rune(0x200B))
		controlStartOfHeading     = string(rune(0x0001))
		controlSequenceIntroducer = string(rune(0x009B))
		controlTab                = string(rune(0x0009))
		noBreakSpace              = string(rune(0x00A0))
		ideographicSpace          = string(rune(0x3000))
		replacementChar           = string(rune(0xFFFD))
		// hangulFiller is U+3164, a letter (Lo) by category that draws
		// nothing of its own (#420).
		hangulFiller = string(rune(0x3164))
		// combiningGraphemeJoiner is U+034F, category Mn and
		// default-ignorable.
		combiningGraphemeJoiner = string(rune(0x034F))
		// variationSelector17 is U+E0100, a supplementary variation selector.
		variationSelector17 = string(rune(0xE0100))
		// braillePatternBlank is U+2800, a symbol (So) by category and not
		// default-ignorable, yet drawn as a blank (#451).
		braillePatternBlank = string(rune(0x2800))
	)

	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "a zero-width non-joiner on its own",
			in:   zeroWidthNonJoiner,
			want: replacementChar,
		},
		{
			name: "a zero-width joiner on its own",
			in:   zeroWidthJoiner,
			want: replacementChar,
		},
		{
			// No carve-out by rune and none by neighbourhood: the override and
			// the two joiners around it are marked alike, in one pass over one
			// string.
			name: "a joiner beside a directional override",
			in:   zeroWidthJoiner + bidiOverride + zeroWidthNonJoiner,
			want: replacementChar + replacementChar + replacementChar,
		},
		{
			name: "both ends of the control range",
			in:   controlStartOfHeading + controlSequenceIntroducer,
			want: replacementChar + replacementChar,
		},
		{
			// The tab parts company with dropsFromTitle for a reason older than
			// the joiners — the scrub keeps it, since it is how two words end up
			// separated, and this marks it, since by the time this runs there
			// are no words left for it to separate — but it is no longer the one
			// class where the two rules differ, nor a class of its own: since
			// #386 every whitespace rune is marked, and the tab is marked as one
			// of them rather than for being a control character that happens
			// also to be a space.
			name: "a whitespace control character",
			in:   controlTab,
			want: replacementChar,
		},
		{
			// Neither a control character nor category Cf, so nothing else in
			// this package removes it and nothing here would mark it but the
			// unicode.IsSpace test (#386). A folder named in one alone is the
			// blank tile the fallback exists to avoid.
			name: "a non-control space",
			in:   noBreakSpace,
			want: replacementChar,
		},
		{
			// The same, one Unicode block out: Zs, neither control nor Cf, and
			// marked because the predicate asks unicode.IsSpace rather than
			// carrying a list of the spaces that sit low in the code space
			// (#386).
			name: "an ideographic space",
			in:   ideographicSpace,
			want: replacementChar,
		},
		{
			// Category Cf without being a bidi control, the same as the two
			// joiners are — marked the same way they are, now that this
			// function draws no line inside the category.
			name: "a format character that is not a joiner",
			in:   formatZeroWidthSpace,
			want: replacementChar,
		},
		{
			// Neither control, Cf nor whitespace: a letter by category, marked
			// only because drawsNothing names it. A folder of one used to pass
			// straight through this function as the blank it draws as (#420).
			name: "a Hangul filler",
			in:   hangulFiller,
			want: replacementChar,
		},
		{
			// Category Mn, the default-ignorable that is not a filler (#420).
			name: "a combining grapheme joiner",
			in:   combiningGraphemeJoiner,
			want: replacementChar,
		},
		{
			// A variation selector outside the Basic Multilingual Plane, with
			// nothing in front of it to select (#420).
			name: "a supplementary variation selector",
			in:   variationSelector17,
			want: replacementChar,
		},
		{
			// Outside Default_Ignorable_Code_Point altogether, so no ignorable
			// test reaches it: marked only because drawsNothing names the blank
			// glyphs. A folder of one used to come back as the blank (#451).
			name: "a braille pattern blank",
			in:   braillePatternBlank,
			want: replacementChar,
		},
		{
			// The predicate on its own, both ways at once: an ordinary rune
			// passes through untouched and the space between two of them does
			// not. This is not a shape ParseSeries ever produces — the function
			// is only ever handed a folder in which nothing renders, which its
			// own doc states as a precondition rather than a property, so it is
			// never given text with words in it to separate. The row exists so
			// that a carve-out reintroduced for a space beside a letter fails
			// here, where the folder-shaped rows above could not catch it (#386).
			name: "ordinary text and a space",
			in:   "Dark 2017",
			want: "Dark" + replacementChar + "2017",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: markControlAndBidi's returned string.
			t.Parallel()

			if got := markControlAndBidi(tc.in); got != tc.want {
				t.Errorf("markControlAndBidi(%q) = %q, want %q — this is the one title fallback "+
					"that may not come back empty, so what it keeps and what it marks is the "+
					"whole of the rule", tc.in, got, tc.want)
			}
		})
	}
}

// TestMarkingCoversEverythingInvisible pins the relation the fallback chain in
// seriesTitle rests on rather than any one rune: the guard that routes a folder
// to markControlAndBidi asks visiblyEmpty of the folder scrubbed and collapsed,
// so a rune has to be markable if visiblyEmpty discounts it, or if
// StripControlAndBidi drops it — those are the only two ways a rune of the
// folder can be absent from what the guard looks at. Since #420 the
// visiblyEmpty half is shared code — both read drawsNothing — but the
// StripControlAndBidi half is still kept in step by hand, as visiblyEmpty's
// doc admits, and the table in TestMarkControlAndBidiMarksJoiners pins named
// runes only; this is what turns the hand-sync into a failing test when
// someone widens what the scrub drops and forgets the marking, or splits the
// shared predicate apart again. A widening of the visiblyEmpty half has
// happened twice already: #420 added the default-ignorables outside category Cf — the
// Hangul fillers, U+034F and the variation selectors — through drawsNothing,
// and #451 the blank glyphs isBlankGlyph names, and this sweep is what held
// the two together across both changes.
//
// The whole code space is swept rather than a sample, because the cost is a
// few million cheap calls and the alternative is guessing which block the next
// invisible rune lives in. Surrogates are skipped: string(rune) turns them into
// U+FFFD, which is a different question and one StripControlAndBidi's own doc
// already answers.
func TestMarkingCoversEverythingInvisible(t *testing.T) {
	t.Parallel()

	const replacementChar = string(rune(0xFFFD))

	// Attributes checked: markControlAndBidi's returned string for every
	// single-rune string that visiblyEmpty discounts or StripControlAndBidi
	// drops.
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}

		s := string(r)
		if !visiblyEmpty(s) && StripControlAndBidi(s) != "" {
			continue
		}

		if got := markControlAndBidi(s); got != replacementChar {
			t.Errorf("markControlAndBidi(%U) = %q, want %q — the fallback guard already counts "+
				"this rune as invisible, so a series folder named in it alone would pass the "+
				"guard and come back from the marking still rendering as nothing", r, got,
				replacementChar)
		}
	}
}

// TestTrimCoversEverythingVisiblyEmpty pins the second relation trimTitle's
// cutset rests on: every rune visiblyEmpty discounts — the two kept
// zero-width joiners, every unicode.IsSpace rune, since #420 every
// default-ignorable rune outside category Cf and since #451 the blank glyphs
// isBlankGlyph names — is also a rune trimTitle removes, so a string of
// nothing but such runes trims to "" regardless of how many there are or how
// they interleave (#387, #391, #420, #451). Five comments across this package
// call a visiblyEmpty call downstream of trimTitle a pure backstop on the
// strength of that inclusion holding; nothing but prose held it before this
// test, the same shape TestMarkingCoversEverythingInvisible guards for
// markControlAndBidi. Both now read drawsNothing, so the inclusion is shared
// code rather than a hand-sync, but the trim reaches it through a right edge
// with a rule of its own and could be split from it again. Widen visiblyEmpty
// or narrow the trim without the other following, and this is what fails
// rather than five stale comments going undetected. #420 and #451 were such
// widenings, and the variation selectors are the one place the two do not
// share a predicate outright: a
// selector at the right edge comes off only with the rune before it, so a
// lone selector here is taken by the left pass, and the right edge's own rule
// is pinned by TestTrimKeepsAVariationSelectorWithItsBase.
//
// The whole code space is swept rather than a sample, for the same reason
// TestMarkingCoversEverythingInvisible sweeps it: the cost is a few million
// cheap calls, and the alternative is guessing which block the next discounted
// rune lives in. Surrogates are skipped for the same reason too — string(rune)
// turns them into U+FFFD, a different question already answered elsewhere.
func TestTrimCoversEverythingVisiblyEmpty(t *testing.T) {
	t.Parallel()

	// Attributes checked: trimTitle's returned string for every single-rune
	// string that visiblyEmpty discounts.
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}

		s := string(r)
		if !visiblyEmpty(s) {
			continue
		}

		if got := trimTitle(s); got != "" {
			t.Errorf("trimTitle(%U) = %q, want %q — visiblyEmpty already counts this rune as "+
				"invisible, so a title of nothing but it has to trim away to nothing, or the "+
				"visiblyEmpty call downstream of every trimTitle site stops being the backstop "+
				"its comment says it is", r, got, "")
		}
	}
}

// TestExtensionBoundaryDiscountsWhatDrawsNothing pins the set of runes a
// trailing "mp4" survives at no charge (#452): everything dropsFromTitle
// drops, an invalid byte's U+FFFD, and every rune drawsNothing names except
// whitespace, which #339's space test has to keep seeing. The expected set is
// spelled out from drawsNothing here rather than read through
// uncountedAtBoundary, so a helper narrowed to fewer clauses fails this sweep
// instead of quietly shrinking what it checks. The whole code space is swept,
// surrogates skipped, for the reasons TestTrimCoversEverythingVisiblyEmpty
// gives.
func TestExtensionBoundaryDiscountsWhatDrawsNothing(t *testing.T) {
	t.Parallel()

	// Attributes checked: scrubExtensionBoundary's returned string for "mp4"
	// followed by every single rune.
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}

		discounted := r == utf8.RuneError || dropsFromTitle(r) || (drawsNothing(r) && !unicode.IsSpace(r))
		got := scrubExtensionBoundary("mp4" + string(r))
		if discounted && got != "mp4" {
			t.Errorf("scrubExtensionBoundary(%q + %U) = %q, want %q — the rune draws nothing or is "+
				"dropped from every title, so it must not be charged against maxExtensionLength", "mp4", r, got, "mp4")
		}
		if !discounted && got == "mp4" {
			t.Errorf("scrubExtensionBoundary(%q + %U) = %q, want the rune kept — it draws, or is "+
				"whitespace the space test has to see", "mp4", r, got)
		}
	}
}

// TestTrimKeepsAVariationSelectorWithItsBase pins the one asymmetry in
// trimTitle's cutset (#420): a variation selector draws nothing, but after a
// rune that stays it is content — "Herz ❤" plus U+FE0F is the heart's emoji
// form, a kanji plus U+E0100 picks its glyph — so the right edge takes it only
// together with the rune it modifies, and only when that rune is coming off
// anyway. With nothing in front of it, at the left edge, it selects nothing
// and goes like any other rune that draws nothing.
//
// Every Variation_Selector rune is swept rather than the three named in the
// end-to-end rows, because the property spans three blocks — the Mongolian
// free variation selectors, U+FE00 to U+FE0F and the supplementary range from
// U+E0100 — and a rule written against one block would pass a sample drawn
// from another. The set is read off unicode.Variation_Selector directly rather
// than through isVariationSelector, so a helper narrowed to one block fails
// here instead of quietly shrinking the set the sweep runs over.
func TestTrimKeepsAVariationSelectorWithItsBase(t *testing.T) {
	t.Parallel()

	// Counted so the sweep cannot pass by finding nothing: U+180B to U+180D,
	// U+180F, U+FE00 to U+FE0F and U+E0100 to U+E01EF.
	const wantSelectors = 3 + 1 + 16 + 240
	var selectors int

	// Attributes checked: trimTitle's returned string for "A" followed by the
	// selector, for "A -" followed by it, and for the selector followed by "A";
	// isVariationSelector's verdict for the selector; and how many selectors
	// the sweep found.
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if !unicode.Is(unicode.Variation_Selector, r) {
			continue
		}
		selectors++

		vs := string(r)

		if !isVariationSelector(r) {
			t.Errorf("isVariationSelector(%U) = false, want true — it is a Variation_Selector, so "+
				"the right edge would take it off on its own rather than with the rune it modifies", r)
		}

		if in, got := "A"+vs, trimTitle("A"+vs); got != in {
			t.Errorf("trimTitle(%q) = %q, want it unchanged — the selector modifies the letter in "+
				"front of it, which stays, so it is content rather than an invisible edge", in, got)
		}
		if in, got := "A -"+vs, trimTitle("A -"+vs); got != "A" {
			t.Errorf("trimTitle(%q) = %q, want %q — the dash in front of the selector is a dangling "+
				"separator, so the two come off together, and a selector left behind would shield it",
				in, got, "A")
		}
		if in, got := vs+"A", trimTitle(vs+"A"); got != "A" {
			t.Errorf("trimTitle(%q) = %q, want %q — at the left edge the selector has nothing in "+
				"front of it to select, so it draws nothing and comes off", in, got, "A")
		}
		if in, got := "A -"+vs+vs, trimTitle("A -"+vs+vs); got != "A" {
			t.Errorf("trimTitle(%q) = %q, want %q — a run of selectors goes as one with the "+
				"dangling dash they all sit behind", in, got, "A")
		}
		if in, got := "A"+string(rune(0x3164))+vs, trimTitle("A"+string(rune(0x3164))+vs); got != "A" {
			t.Errorf("trimTitle(%q) = %q, want %q — the selector's base is a Hangul filler, which "+
				"draws nothing and comes off, so the selector goes with it", in, got, "A")
		}
		if in, got := "A "+vs+"-"+vs, trimTitle("A "+vs+"-"+vs); got != "A" {
			t.Errorf("trimTitle(%q) = %q, want %q — selectors interleaved through a trimmed tail "+
				"each go with the rune in front of them", in, got, "A")
		}
	}

	// A mismatch here with no change to this package means the toolchain's
	// Unicode tables moved, not that the trim did.
	if selectors != wantSelectors {
		t.Errorf("the sweep found %d Variation_Selector runes under Unicode %s, want %d — either the "+
			"assertions above ran over a different set than the three blocks trimTitle's doc names, "+
			"or a Go upgrade changed the property and wantSelectors needs recounting",
			selectors, unicode.Version, wantSelectors)
	}
}

// TestTrimTakesEdgeIgnorables pins the other half of #420's widening of the
// cutset: every default-ignorable rune outside category Cf that is not a
// variation selector — U+034F COMBINING GRAPHEME JOINER, the Hangul fillers,
// the Khmer inherent vowels and the reserved ignorable ranges — comes off
// either edge of a title as any separator would, and is left untouched
// between two letters, where no trim reaches. The variation selectors are the
// exception TestTrimKeepsAVariationSelectorWithItsBase pins.
//
// The whole code space is swept rather than a sample, for the reason
// TestMarkingCoversEverythingInvisible gives, and the set is read off the
// predicates drawsNothing is built from, so a rune added to ignorableBeyondFormat
// is swept here the moment it is added. Every rune of the set is checked
// against isVariationSelector rather than against the stdlib table, so that
// the split between this test and the one above is the split trimTitle itself
// makes.
func TestTrimTakesEdgeIgnorables(t *testing.T) {
	t.Parallel()

	// Counted so the sweep cannot pass by finding nothing: every run of
	// Other_Default_Ignorable_Code_Point — U+034F, U+115F to U+1160, U+17B4 to
	// U+17B5, U+2065, U+3164, U+FFA0, U+FFF0 to U+FFF8, U+E0000, U+E0002 to
	// U+E001F, U+E0080 to U+E00FF and U+E01F0 to U+E0FFF.
	const wantIgnorables = 1 + 2 + 2 + 1 + 1 + 1 + 9 + 1 + 30 + 128 + 3600
	var ignorables int

	// Attributes checked: trimTitle's returned string for the rune before
	// "A", after "A", and between "A" and "B"; drawsNothing's verdict for the
	// rune; and how many such runes the sweep found.
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}
		if !ignorableBeyondFormat(r) || isVariationSelector(r) {
			continue
		}
		ignorables++

		s := string(r)

		if !drawsNothing(r) {
			t.Errorf("drawsNothing(%U) = false, want true — ignorableBeyondFormat names it, so "+
				"visiblyEmpty, the trim and the marking all have to count it as drawing nothing", r)
		}

		if in, got := s+"A", trimTitle(s+"A"); got != "A" {
			t.Errorf("trimTitle(%q) = %q, want %q — the rune draws nothing, so at the left edge "+
				"it would shield any separator behind it from the trim", in, got, "A")
		}
		if in, got := "A"+s, trimTitle("A"+s); got != "A" {
			t.Errorf("trimTitle(%q) = %q, want %q — the rune draws nothing, so at the right edge "+
				"it would shield any separator in front of it from the trim", in, got, "A")
		}
		if in, got := "A"+s+"B", trimTitle("A"+s+"B"); got != in {
			t.Errorf("trimTitle(%q) = %q, want it unchanged — only the edges are trimmed, and "+
				"the interior of a title is never touched", in, got)
		}
	}

	// Unlike the selector sweep, this set is chosen through the code under
	// test, so the count also catches ignorableBeyondFormat narrowing. It is
	// still tied to the toolchain's tables: a reserved code point assigned in
	// a later Unicode version can leave the property.
	if ignorables != wantIgnorables {
		t.Errorf("the sweep found %d ignorables outside category Cf that are not variation "+
			"selectors under Unicode %s, want %d — either ignorableBeyondFormat or "+
			"isVariationSelector changed, or a Go upgrade changed "+
			"Other_Default_Ignorable_Code_Point and wantIgnorables needs recounting",
			ignorables, unicode.Version, wantIgnorables)
	}
}

// TestDropsFromTitleKeepsVisibleFormatCharacters pins the carve-out #421 added
// to dropsFromTitle: a rune with Unicode's Prepended_Concatenation_Mark
// property — U+0600 ARABIC NUMBER SIGN, U+06DD ARABIC END OF AYAH and the
// eleven others — is category Cf, yet draws a sign spanning the digits after
// it, so a title keeps it rather than losing a mark the household can see. It
// is the other half of the same line that the rest of the category falls on:
// the interlinear annotation controls and the Egyptian hieroglyph format
// controls are Cf too and sit close to the marks in spirit — both shape how
// neighbouring text is laid out — but neither draws anything of its own, so
// both are still dropped.
//
// The whole code space is swept rather than the thirteen runes named, for the
// reason TestMarkingCoversEverythingInvisible gives, and the set is read off
// unicode.Prepended_Concatenation_Mark directly rather than through
// isPrependedConcatenationMark, so a helper narrowed to the Arabic block fails
// here instead of quietly shrinking the set the sweep runs over. Surrogates
// are skipped because string(rune) turns them into U+FFFD.
func TestDropsFromTitleKeepsVisibleFormatCharacters(t *testing.T) {
	t.Parallel()

	t.Run("every prepended concatenation mark is kept", func(t *testing.T) {
		// Attributes checked: isPrependedConcatenationMark's, dropsFromTitle's,
		// drawsNothing's and visiblyEmpty's verdicts, StripControlAndBidi's
		// returned string for the mark between two letters, trimTitle's for
		// the mark in front of digits, and how many marks the sweep found.
		t.Parallel()

		// Counted so the sweep cannot pass by finding nothing: U+0600 to
		// U+0605, U+06DD, U+070F, U+0890 to U+0891, U+08E2, U+110BD and
		// U+110CD.
		const wantMarks = 6 + 1 + 1 + 2 + 1 + 1 + 1
		var marks int

		for r := rune(0); r <= utf8.MaxRune; r++ {
			if r >= 0xD800 && r <= 0xDFFF {
				continue
			}
			if !unicode.Is(unicode.Prepended_Concatenation_Mark, r) {
				continue
			}
			marks++

			mark := string(r)

			if !isPrependedConcatenationMark(r) {
				t.Errorf("isPrependedConcatenationMark(%U) = false, want true — it has the "+
					"property, so dropsFromTitle would drop a mark that draws", r)
			}
			if dropsFromTitle(r) {
				t.Errorf("dropsFromTitle(%U) = true, want false — the mark draws a visible sign, so "+
					"dropping it changes what the title shows, and renderedName would call two "+
					"names lookalikes that render differently", r)
			}
			if in, got := "A"+mark+"B", StripControlAndBidi("A"+mark+"B"); got != in {
				t.Errorf("StripControlAndBidi(%q) = %q, want it unchanged — the mark is title "+
					"content the household can see, not formatting noise", in, got)
			}
			if drawsNothing(r) {
				t.Errorf("drawsNothing(%U) = true, want false — the mark draws, so the trim would "+
					"take it off a title's edge and visiblyEmpty would refuse a title made of it", r)
			}
			if visiblyEmpty(mark) {
				t.Errorf("visiblyEmpty(%q) = true, want false — a title of one mark draws that "+
					"mark, so it is a title rather than nothing", mark)
			}
			// The mark sits in front of the digits it spans, which puts it at a
			// title's left edge whenever the digits open the title.
			if in, got := mark+"12", trimTitle(mark+"12"); got != in {
				t.Errorf("trimTitle(%q) = %q, want it unchanged — the mark leads the digits it "+
					"spans, and a trim that took it would store the bare number instead", in, got)
			}
		}

		// A mismatch here with no change to this package means the toolchain's
		// Unicode tables moved, not that the carve-out did.
		if marks != wantMarks {
			t.Errorf("the sweep found %d Prepended_Concatenation_Mark runes under Unicode %s, want "+
				"%d — either the assertions above ran over a different set than the one "+
				"isPrependedConcatenationMark's doc names, or a Go upgrade changed the property "+
				"and wantMarks, along with the docs that list the marks, needs recounting",
				marks, unicode.Version, wantMarks)
		}
	})

	t.Run("every other format character is dropped", func(t *testing.T) {
		// Attributes checked: dropsFromTitle's verdict for every category Cf
		// rune, against the two carve-outs it is allowed.
		t.Parallel()

		// The two named ranges below document intent; this sweep is what
		// catches a carve-out widened to any other Cf rune at all.
		for r := rune(0); r <= utf8.MaxRune; r++ {
			if !unicode.Is(unicode.Cf, r) {
				continue
			}

			want := !isKeptJoiner(r) && !unicode.Is(unicode.Prepended_Concatenation_Mark, r)
			if got := dropsFromTitle(r); got != want {
				t.Errorf("dropsFromTitle(%U) = %t, want %t: the joiners and the prepended "+
					"concatenation marks are the only Cf runes a title keeps", r, got, want)
			}
		}
	})

	// Two Cf ranges deliberately left out of the carve-out, one row each so a
	// carve-out widened to either fails by name.
	tests := []struct {
		name     string
		from, to rune
	}{
		{
			// U+FFF9 INTERLINEAR ANNOTATION ANCHOR, U+FFFA SEPARATOR and U+FFFB
			// TERMINATOR delimit ruby text a plain-text renderer does not draw.
			name: "the interlinear annotation controls",
			from: 0xFFF9,
			to:   0xFFFB,
		},
		{
			// U+13430 to U+1343F arrange hieroglyphs into quadrats; they shape
			// the layout of the signs around them and draw nothing themselves.
			name: "the Egyptian hieroglyph format controls",
			from: 0x13430,
			to:   0x1343F,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name+" are still dropped", func(t *testing.T) {
			// Attributes checked: dropsFromTitle's and
			// isPrependedConcatenationMark's verdicts and StripControlAndBidi's
			// returned string for the rune between two letters, for every rune
			// of the range.
			t.Parallel()

			for r := tc.from; r <= tc.to; r++ {
				if isPrependedConcatenationMark(r) {
					t.Errorf("isPrependedConcatenationMark(%U) = true, want false — it is no "+
						"Prepended_Concatenation_Mark, so the carve-out has been widened past the "+
						"property it is named for", r)
				}
				if !dropsFromTitle(r) {
					t.Errorf("dropsFromTitle(%U) = false, want true — it is category Cf and draws "+
						"nothing, so a title that kept it would compare unequal to its plain twin "+
						"while rendering identically", r)
				}
				if in, got := "A"+string(r)+"B", StripControlAndBidi("A"+string(r)+"B"); got != "AB" {
					t.Errorf("StripControlAndBidi(%q) = %q, want %q — the rune carries nothing of "+
						"the title and is removed like every other Cf rune that draws nothing", in, got, "AB")
				}
			}
		})
	}
}

// TestNumberSeparatorSkipsOnlySeparators pins what isNumberSeparator may and
// may not skip between a season word and its digits, as relations rather than
// as a list: it takes everything numberSeparators names and every rune
// unicode.IsSpace reports (#395), and it takes neither of the two joiners
// isKeptJoiner keeps nor any rune cutLeadingDigits would read as a digit. The
// first half is what lets "Season 4" read alike whatever stands in the gap;
// the second is the carve-out isNumberSeparator's doc calls the point rather
// than drift — trimTitle's cutset takes the joiners, and copying that clause
// across would read a folder parseSeasonFolder is meant to decline — and the
// floor under the whole skip, since a separator set that took a digit would
// eat the season number before cutLeadingDigits saw it (#400). season_test.go
// drives single shapes of each end to end; this is the one place the rule is
// held for every rune at once.
//
// The whole code space is swept rather than a sample, for the reason
// TestMarkingCoversEverythingInvisible gives: a few million cheap calls, against
// guessing which block the next whitespace rune lives in. Surrogates are
// skipped because string(rune) turns them into U+FFFD, which cutLeadingDigits
// would be asked about instead of the rune itself.
func TestNumberSeparatorSkipsOnlySeparators(t *testing.T) {
	t.Parallel()

	t.Run("every rune numberSeparators lists", func(t *testing.T) {
		// Attributes checked: isNumberSeparator's verdict for each rune of
		// numberSeparators, multi-byte dashes included.
		t.Parallel()

		for _, r := range numberSeparators {
			if !isNumberSeparator(r) {
				t.Errorf("isNumberSeparator(%U) = false, want true — numberSeparators lists it, "+
					"so a folder with it between the word and the digits has to read as a season",
					r)
			}
		}
	})

	t.Run("every rune unicode.IsSpace reports", func(t *testing.T) {
		// Attributes checked: isNumberSeparator's verdict for every rune
		// unicode.IsSpace reports, across the whole code space.
		t.Parallel()

		for r := rune(0); r <= utf8.MaxRune; r++ {
			if !unicode.IsSpace(r) {
				continue
			}

			if !isNumberSeparator(r) {
				t.Errorf("isNumberSeparator(%U) = false, want true — whitespace of any kind "+
					"between the word and the digits is skipped (#395), or a no-break space "+
					"there drops the folder as a season entirely", r)
			}
		}
	})

	t.Run("no kept joiner and no digit cutLeadingDigits reads", func(t *testing.T) {
		// Attributes checked: isNumberSeparator's verdict for every rune
		// isKeptJoiner accepts and every rune cutLeadingDigits reads as a
		// digit, and how many of each the sweep found.
		t.Parallel()

		// Counted so the sweep cannot pass by finding nothing: a predicate
		// renamed or narrowed to accept no rune at all would otherwise leave
		// this subtest asserting over an empty set.
		const (
			wantJoiners = 2
			wantDigits  = 10
		)
		var joiners, digits int

		for r := rune(0); r <= utf8.MaxRune; r++ {
			if r >= 0xD800 && r <= 0xDFFF {
				continue
			}

			if isKeptJoiner(r) {
				joiners++
				if isNumberSeparator(r) {
					t.Errorf("isNumberSeparator(%U) = true, want false — a zero-width joiner "+
						"between the word and the digits is deliberately not skipped, so the "+
						"folder is declined rather than read as a season it may not be", r)
				}
			}

			if run, _ := cutLeadingDigits(string(r)); run != "" {
				digits++
				if isNumberSeparator(r) {
					t.Errorf("isNumberSeparator(%U) = true, want false — cutLeadingDigits reads it "+
						"as a digit, so skipping it would eat the season number before "+
						"cutLeadingDigits saw it", r)
				}
			}
		}

		if joiners != wantJoiners {
			t.Errorf("the sweep found %d runes isKeptJoiner accepts, want %d — the joiner "+
				"assertions above ran over a different set than the two zero-width joiners",
				joiners, wantJoiners)
		}
		if digits != wantDigits {
			t.Errorf("the sweep found %d runes cutLeadingDigits reads as a digit, want %d — the "+
				"digit assertions above ran over a different set than ASCII 0 to 9",
				digits, wantDigits)
		}
	})
}

// TestResolveEmptySeasonGroup drives seasonGroup.resolve on a folder that
// collected no file. ParseSeries never builds one — groupBySeason creates a
// group only to append the file that caused it — so this is the contract of a
// function whose caller has to cope with nil, asserted where it can be.
func TestResolveEmptySeasonGroup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		prevMax int
		forced  library.NumberingMode
	}{
		{
			name:    "with no anchor and no forced mode",
			prevMax: 0,
			forced:  "",
		},
		{
			// Neither an anchor to continue from nor an operator forcing the
			// mode conjures a season out of a folder with nothing in it: there
			// is no episode for either to apply to.
			name:    "with an anchor and a forced mode",
			prevMax: 12,
			forced:  library.NumberingAbsolute,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the *ParsedSeason, the withheld slots and the
			// []Unmatched seasonGroup.resolve returns.
			t.Parallel()

			group := &seasonGroup{number: 1, folderName: "Staffel 01"}

			season, withheld, unmatched := group.resolve(tc.prevMax, tc.forced)
			if len(withheld) != 0 {
				t.Errorf("(&seasonGroup{}).resolve(%d, %q) withheld slots %v, want none — "+
					"there was no file to claim one", tc.prevMax, tc.forced, withheld)
			}
			if season != nil {
				t.Errorf("(&seasonGroup{}).resolve(%d, %q) returned season %+v, want nil — a "+
					"season with nothing in it is not a fact worth a row, and emitting one "+
					"would put a folder in the index that no episode can be shown under",
					tc.prevMax, tc.forced, *season)
			}
			if len(unmatched) != 0 {
				t.Errorf("(&seasonGroup{}).resolve(%d, %q) reported %d unmatched files %v, want "+
					"none — there was no file to report", tc.prevMax, tc.forced,
					len(unmatched), unmatched)
			}
		})
	}
}
