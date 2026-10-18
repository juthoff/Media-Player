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
//     an ordinary rune and a space beside ordinary text — is pinned together,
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
//     space, a non-bidi format character, and ordinary runes with a space
//     between them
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
// folder can be absent from what the guard looks at. The two predicates are
// kept in step by hand, as visiblyEmpty's doc admits, and the table in
// TestMarkControlAndBidiMarksJoiners pins named runes only; this is what turns
// the hand-sync into a failing test when someone widens visiblyEmpty for a new
// class of blank rune (#369 is the standing candidate) and forgets the marking.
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

// TestTrimCoversEverythingVisiblyEmpty pins the second hand-synced relation
// trimTitle's cutset rests on: every rune visiblyEmpty discounts — the two kept
// zero-width joiners and every unicode.IsSpace rune — is also a rune trimTitle
// removes, so a string of nothing but such runes trims to "" regardless of how
// many there are or how they interleave (#387, #391). Five comments across this
// package call a visiblyEmpty call downstream of trimTitle a pure backstop on
// the strength of that inclusion holding; nothing but prose held it before this
// test, which is exactly the hand-sync visiblyEmpty's own doc admits and the
// shape TestMarkingCoversEverythingInvisible already guards for
// markControlAndBidi. Widen visiblyEmpty for a new class of blank rune (#369 is
// the standing candidate) without widening trimTitle to match, and this is what
// fails rather than five stale comments going undetected.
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
