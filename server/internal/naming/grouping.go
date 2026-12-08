package naming

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/textsafe"
)

// seasonGroup is one season folder's files, collected before any of them are
// numbered, together with every file whose embedded season places it in that
// season from elsewhere. The numbering rules are per folder, so nothing can be
// resolved until every file below the folder has been seen.
//
// A withheld group is the exception: it stands for a season number rather than
// a folder, spans every folder that claimed the number, and carries nothing but
// number and highest — see withheld.
type seasonGroup struct {
	// number is the season number from the folder name, or from the embedded
	// season of the files groupBySeason placed by their tags — every claiming
	// folder's, for a withheld group, since they all parsed to it.
	number int
	// folderName is the directory name that won the folder for this number.
	// Empty for a withheld group, where no folder won it, and for a season only
	// embedded tags name, where no folder claimed it.
	folderName string
	// title is what that folder name carried beyond the number. Nil wherever
	// folderName is empty.
	title *string
	// files are the files inside it, in the order the caller's paths sorted in,
	// so that every tie is broken the same way on every run. Empty for a
	// withheld group, whose files were all reported instead.
	files []seasonFile
	// highest is the largest number written on one of those files, and the
	// anchor the next season is compared against — except on a truncated call,
	// where no season anchors the next one at all. Zero when none of them
	// yielded a number. For a withheld group, which has no files, it is the
	// largest number written on any file under any claiming folder instead.
	//
	// It counts every file that yielded a number, including one later dropped
	// as a duplicate or withheld as a lookalike — either carries the same
	// written number as a file it competed with, so neither is the reason this
	// value moved unless the whole slot was withheld, and then the anchor still
	// reads as the household wrote it.
	highest int
	// withheld marks a season number whose claiming folders collided under
	// lookalike names (seasonClaim.confusable). Such a group holds no files —
	// each one was reported instead — and survives only so that highest still
	// anchors the next season; ParseSeries resolves nothing from it. highest
	// then spans every claiming folder, not one, so the anchor does not depend
	// on which of them sorted first.
	withheld bool
}

// seasonFile is one file inside a season, with the number and title read off
// its name or out of its own tags.
//
// INVARIANT: every field is derived from path and that path's one Embedded
// entry, so two values are equal exactly when they describe the same file.
// confusableCollision and scriptTwinCollision rely on that to set the winner
// aside by value; a field that could differ between two copies of one file
// would change which claimants they compare.
type seasonFile struct {
	// path is the file's path relative to the library root.
	path string
	// name is the filename as written, the last segment of path and extension
	// included. shownOnShare and shownWithoutExtension render it when two files
	// claim one episode slot; the renderers decide which parts of it count.
	name string
	// written is the number as it appears at the front of the filename, or the
	// file's embedded episode number when tagged is set.
	written int
	// anchor is what the file contributes to its season's highest: the number
	// at the front of the filename whenever there is a usable one, tagged or
	// not, and the embedded episode number only for a name with none. See
	// episodeOf for why the anchor does not follow the tag.
	anchor int
	// title is the title the app shows (ParsedEpisode.Title) — the embedded one
	// when EmbeddedTitle accepts it, otherwise what followed the number — and
	// what shownInApp renders (#429).
	title string
	// tagged is whether written came from the file's embedded episode number.
	// Such a number is season-relative by definition, so resolve neither lets
	// it decide the folder's mode nor transforms it.
	tagged bool
}

// slot is the season-relative number f is stored under and the absolute number
// kept beside it, given the season's anchor and resolved mode: resolveNumber's
// answer for a number read off the filename, and the number untouched with no
// absolute one for an embedded episode number, which is season-relative
// already.
func (f seasonFile) slot(prevMax int, mode library.NumberingMode) (int, *int) {
	if f.tagged {
		return f.written, nil
	}
	return resolveNumber(f.written, prevMax, mode)
}

// shownOnShare is the file as a share listing draws it, extension and all
// (#419). It is one of the views resolve compares a slot's claimants by.
func (f seasonFile) shownOnShare() string {
	return textsafe.RenderedFileName(f.name)
}

// shownWithoutExtension is the file as a share listing that hides extensions
// draws it, with the padding on its number set aside too (#423).
func (f seasonFile) shownWithoutExtension() string {
	return renderedEpisodeName(f.name)
}

// shownInApp is the episode title as the app draws it. Every claimant of one
// slot wrote the same number, so the title is all the app shows that could
// tell them apart; the separator after the number and the punctuation at the
// title's edges are already gone from it (#429). It goes through textsafe.RenderedName
// because the title is neither in NFC nor stripped of every rune that draws
// nothing — the title scrub keeps the two joiners between letters, a combining
// grapheme joiner and a variation selector — so a decomposed or joiner-spliced
// twin still folds here. It is also the title scriptTwinCollision and
// textsafe.MixedScripts read, so the script rules judge exactly what the app would show
// rather than invisible runes a twin could pad its title with (#439).
func (f seasonFile) shownInApp() string {
	return textsafe.RenderedName(f.title)
}

// seasonClaim is a folder's bid to own a season number, kept while the bids are
// still being compared.
type seasonClaim struct {
	// folderName is the directory name that made the bid.
	folderName string
	// title is whatever it carried beyond the number, which is what decides the
	// bid: a folder with no title is the plain form of the season.
	title *string
	// confusable marks a season number whose winning folder has a lookalike: a
	// differently-spelled folder claiming the same number whose name renders the
	// same — see confusableCollision — or, under the script rule, a winning
	// title that another claimant's twins across scripts or that mixes scripts
	// itself — see titleScriptCollision (#502). groupBySeason then reports every file
	// under every folder claiming the number rather than trusting beatsClaim's
	// winner, because a household cannot tell which of two indistinguishable
	// names it actually created, and the tie-break between them is a byte
	// comparison anyone with write access to the share can choose to win (#399).
	confusable bool
}

// groupBySeason sorts every path below a series folder into the season folder
// that owns it, reporting the ones that do not stay below the series folder or
// have no season folder directly above them (both judged by seasonFolderOf),
// whose filename yields no usable number (judged by writtenNumber), whose
// folder lost a season number to another folder, or whose season number is
// claimed under lookalike folder names.
//
// That last case reports every file under the number, the winning folder's
// included, and leaves behind a withheld group carrying only the number's
// anchor; the caller must skip resolving it but still chain off its highest.
// Every number withheld that way also comes back in withheld, ascending — read
// off the claims rather than the groups, since a withheld number whose files
// yield no episode number has no group at all. Each of those rows carries a
// Collision whose Group is the series folder joined to the season folder
// beatsClaim picked, and whose Claimant is the series folder joined to the
// file's own season folder, so every file below one folder shares a claimant.
// Every other row this function reports carries the zero Collision.
//
// allowBare is Override.BareSeasonFolders. It is applied to the series as a
// whole rather than per folder: when any path sits below a folder the word form
// reads, at any depth, no folder is read in the bare form, and a file whose
// folder only the bare form would have read is reported
// ReasonBareSeasonBesideExplicit rather than ReasonNoSeasonFolder, so the
// household sees which rule refused it. When no such path is present but
// truncated is set, the word-form folder may be among the files never handed
// in, so every bare season is withheld instead — its files reported
// ReasonBareSeasonIncomplete, its number in withheld and a withheld group left
// to anchor the next season, exactly as for a lookalike-withheld number.
//
// embedded is Override.Embedded, and each field of a file's entry outranks
// what the path says (#599). An embedded season places the file in that
// season whatever folder it sits in, or none — loose in the series folder,
// nested deeper, below a folder that lost its number or a bare folder turned
// away — and a season no folder claims is grouped with no folder name or
// title. Two scopes no tag can leave or enter: a file inside a folder whose
// season is withheld stays reported with that folder's reason, so a share
// writer cannot tag their way out of a lookalike collision; and a file whose
// tag names a withheld season number is reported with that number's reason —
// ReasonConfusableSeasonFolder, its Collision grouping it with the folder
// beatsClaim picked, or ReasonBareSeasonIncomplete — rather than writing into
// a season this call leaves alone. The episode number and title outrank the
// filename's as episodeOf reads them. A file tagged with a season but no
// episode keeps its filename's number, and that number joins the target
// season's mode detection like any other written there: a stray "05 - x.mp4"
// tagged into an absolutely numbered season can tip its mode, exactly as the
// same file dropped into that season's folder would. A file tagged into a
// different season than its folder's makes no bid for the folder's number
// (claimSeasonFolders).
//
// The groups come back ascending by season number (seasonOrder), which is what
// makes the season order a property of ParseSeries rather than of however the
// disk was walked.
func groupBySeason(seriesFolder string, filePaths []string, truncated, allowBare bool, embedded map[string]Embedded) (groups []*seasonGroup, withheld []int, unmatched []Unmatched) {
	// Sorting up front is what makes the tie-breaks deterministic: the first
	// file to claim an episode number keeps it — unless a lookalike of it
	// claims the number too, see resolve — decided by this order rather than by
	// the order the caller walked the disk in.
	sorted := slices.Sorted(slices.Values(filePaths))

	// One word-form folder anywhere in the series turns every bare one away, so
	// "01 - Extras" beside "Season 01" never competes for the number (#613).
	// Asked of every path's first segment rather than through seasonFolderOf,
	// so a word-form folder with nothing directly inside it — "Season
	// 01/Disc 1/01.mp4" — counts too. Decided once, up front, and handed to
	// claimSeasonFolders and the loop below alike so the two keep reading paths
	// through the same filter (#407).
	explicit := slices.ContainsFunc(sorted, inWordSeasonFolder)

	// A truncated list may have cut off exactly the word-form folder that would
	// have turned the bare ones away — "0" sorts before "S", so it is the bare
	// folders a cap keeps. Rather than guess, every bare season is withheld for
	// the call, leaving what a complete scan indexed for it untouched.
	bare := allowBare && !explicit && !truncated

	claims := claimSeasonFolders(sorted, bare, embedded)

	for number, claim := range claims {
		if claim.confusable {
			withheld = append(withheld, number)
		}
	}

	bySeason := map[int]*seasonGroup{}

	// placedByTag holds the paths whose embedded season places them, in path
	// order, for the pass after this loop: whether the season they name is
	// withheld is only settled once every bare folder has been met below.
	var placedByTag []string

	for _, filePath := range sorted {
		entry := embedded[filePath]
		found, reason, ok := seasonFolderOf(filePath, allowBare)

		// Reported relative to the library root, which is what the index stores
		// and what a scan report shows.
		rooted := path.Join(seriesFolder, found.cleaned)

		if entry.Season != nil && reason != ReasonPathNotRelative && !inWithheldFolder(found, ok, claims, bare, explicit) {
			placedByTag = append(placedByTag, filePath)

			continue
		}

		// A folder only the bare form reads, in a series where that form is off
		// for this call. It says which rule turned it away rather than that it
		// is no season folder at all: the household opted in and needs to know.
		if ok && found.bare && !bare {
			if explicit {
				unmatched = append(unmatched, Unmatched{Path: rooted, Reason: ReasonBareSeasonBesideExplicit})

				continue
			}

			// truncated: withheld like a lookalike season, anchoring the next
			// one from the numbers written on its files all the same.
			unmatched = append(unmatched, Unmatched{Path: rooted, Reason: ReasonBareSeasonIncomplete})
			if !slices.Contains(withheld, found.number) {
				withheld = append(withheld, found.number)
			}
			withholdSeason(bySeason, found.number, found.fileName, entry)

			continue
		}

		if !ok {
			// A path that does not stay below the series folder is reported
			// without one: there is nothing to root it at (ReasonPathNotRelative,
			// #54). found.cleaned is "" here, so rooted would name the series
			// folder itself as the offending path.
			if reason == ReasonPathNotRelative {
				unmatched = append(unmatched, Unmatched{Reason: reason})
			} else {
				unmatched = append(unmatched, Unmatched{Path: rooted, Reason: reason})
			}

			continue
		}

		number, folderName, fileName := found.number, found.folderName, found.fileName

		// Two folders spelling one season number — "Season 1" beside
		// "Staffel 01", or beside "Season 1 extras" — cannot both be indexed,
		// because a series numbers each season once. claimSeasonFolders already
		// picked which one owns the number; everything under the others is
		// reported, since this is a condition to surface rather than one to
		// resolve silently. When the winner has a lookalike, not even the
		// winner is trusted: every claimant is reported, so nothing is written
		// for the number and whatever an earlier scan indexed for it stays as
		// it was.
		// INVARIANT: claims holds every number reached here, since
		// claimSeasonFolders reads paths through the same seasonFolderOf; a
		// zero claim would report every file as a duplicate.
		claim := claims[number]
		if claim.confusable {
			unmatched = append(unmatched, Unmatched{Path: rooted, Reason: ReasonConfusableSeasonFolder, Collision: Collision{
				Group:    path.Join(seriesFolder, claim.folderName),
				Claimant: path.Join(seriesFolder, folderName),
			}})
			withholdSeason(bySeason, number, fileName, entry)

			continue
		}
		if claim.folderName != folderName {
			unmatched = append(unmatched, Unmatched{Path: rooted, Reason: ReasonDuplicateSeasonFolder})

			continue
		}

		file, reason, ok := episodeOf(rooted, fileName, entry)
		if !ok {
			unmatched = append(unmatched, Unmatched{Path: rooted, Reason: reason})

			continue
		}

		addToSeason(bySeason, number, claims, file)
	}

	for _, filePath := range placedByTag {
		entry := embedded[filePath]
		// INVARIANT: only a path cleanRelative accepted is placed by tag, so ok
		// is never false here.
		cleaned, _ := cleanRelative(filePath)
		rooted := path.Join(seriesFolder, cleaned)
		number := *entry.Season

		if slices.Contains(withheld, number) {
			if claim := claims[number]; claim.confusable {
				unmatched = append(unmatched, Unmatched{Path: rooted, Reason: ReasonConfusableSeasonFolder, Collision: Collision{
					Group:    path.Join(seriesFolder, claim.folderName),
					Claimant: rooted,
				}})
			} else {
				unmatched = append(unmatched, Unmatched{Path: rooted, Reason: ReasonBareSeasonIncomplete})
			}
			// Reported, but still part of the season it names, so it raises
			// the withheld season's anchor exactly as a file inside one of its
			// folders would (#407).
			withholdSeason(bySeason, number, path.Base(cleaned), entry)

			continue
		}

		file, reason, ok := episodeOf(rooted, path.Base(cleaned), entry)
		if !ok {
			unmatched = append(unmatched, Unmatched{Path: rooted, Reason: reason})

			continue
		}

		addToSeason(bySeason, number, claims, file)
	}

	// The second pass appended out of path order, and resolve breaks every tie
	// by it. Stable, so a path handed in twice keeps both copies in place.
	if len(placedByTag) > 0 {
		for _, group := range bySeason {
			slices.SortStableFunc(group.files, func(a, b seasonFile) int { return cmp.Compare(a.path, b.path) })
		}
	}

	// Sorted here rather than once the claims are read: a truncated call adds
	// the bare numbers it withholds in path order, inside the loop.
	slices.Sort(withheld)

	return seasonOrder(bySeason), withheld, unmatched
}

// seasonOrder is the groups in bySeason, ascending by season number. Each group
// is keyed by its own number, so no two share one and the order is total.
//
// Mandatory rather than tidy: a map yields its values in an order Go
// randomises, and without this ParseSeries' anchor chain would read the seasons
// in a different order on every run and the modes would vary between scans of
// one unchanged library.
func seasonOrder(bySeason map[int]*seasonGroup) []*seasonGroup {
	return slices.SortedFunc(maps.Values(bySeason), func(a, b *seasonGroup) int { return cmp.Compare(a.number, b.number) })
}

// inWithheldFolder reports whether the season folder a path sits in — found,
// with ok as seasonFolderOf returned them — is one groupBySeason withholds
// whole: a bare folder on a truncated call that saw no word-form folder, or a
// folder claiming a number under a lookalike name. A file there stays reported
// whatever its embedded season says. bare and explicit are groupBySeason's own
// series-wide settings. A bare folder turned away by a word-form one is not
// withheld — it is refused, and a tag is free to place what it holds.
func inWithheldFolder(found seasonPath, ok bool, claims map[int]seasonClaim, bare, explicit bool) bool {
	if !ok {
		return false
	}
	if found.bare && !bare {
		return !explicit
	}
	return claims[found.number].confusable
}

// episodeOf reads one file's episode number and title, each field from the
// file's embedded entry when it carries one and from fileName otherwise, and
// builds the seasonFile groupBySeason places at rooted.
//
// An embedded episode number makes the file's digits irrelevant to its slot,
// so it places a name with none; its title is then whatever the name holds,
// read as though it followed a number. Without one, reason and ok carry
// writtenNumber's contract unchanged.
//
// The anchor is read apart from the slot. A filename's own number stays the
// file's contribution to the next season's anchor even when a tag outranks it
// for the slot, because the anchor is the number as written (see the package
// comment) and the untouched season after it was numbered against exactly
// that: tagging an absolutely numbered season with its season-relative tves
// must not renumber the season that follows. Only a name with no usable
// number anchors on the tag.
func episodeOf(rooted, fileName string, entry Embedded) (seasonFile, string, bool) {
	written, title, reason, ok := writtenNumber(fileName)
	anchor := written
	tagged := entry.Episode != nil
	if tagged {
		// writtenNumber leaves the title empty only for a name with no digits at all;
		// a number it refuses as too large or as zero still reports the title (#382).
		if reason == ReasonNoEpisodeNumber {
			title = titleAfterNumber(stripExtension(fileName))
		}
		if !ok {
			anchor = *entry.Episode
		}
		written, ok = *entry.Episode, true
	}
	if !ok {
		return seasonFile{}, reason, false
	}

	if embeddedTitle := EmbeddedTitle(entry.Title); embeddedTitle != nil {
		title = *embeddedTitle
	}

	return seasonFile{path: rooted, name: fileName, written: written, anchor: anchor, title: title, tagged: tagged}, "", true
}

// addToSeason appends file to the season numbered number, creating the group
// the first time the number is met. A group takes its folder name and title
// from the folder that claimed the number, and has neither when no folder did
// — a season only embedded tags name.
func addToSeason(bySeason map[int]*seasonGroup, number int, claims map[int]seasonClaim, file seasonFile) {
	group, seen := bySeason[number]
	if !seen {
		claim := claims[number]
		group = &seasonGroup{number: number, folderName: claim.folderName, title: claim.title}
		bySeason[number] = group
	}

	group.files = append(group.files, file)
	group.highest = max(group.highest, file.anchor)
}

// inWordSeasonFolder reports whether filePath's first segment is a folder the
// word form reads as a season — "Season 01", "Staffel 2 - Rückkehr" — however
// deep the file sits below it. It is groupBySeason's test for whether a series
// uses the word form at all, which is a question about its folders rather than
// about where its files sit, so unlike seasonFolderOf it accepts a file nested
// below the season folder and refuses only a path that does not clean as
// relative or a file loose in the series folder, which has no folder to ask.
func inWordSeasonFolder(filePath string) bool {
	cleaned, ok := cleanRelative(filePath)
	if !ok {
		return false
	}

	folderName, _, nested := strings.Cut(cleaned, "/")
	if !nested {
		return false
	}

	_, _, ok = parseSeasonFolder(folderName)
	return ok
}

// withholdSeason records a file under a season number whose claimants collided
// confusably: the file itself is already reported, so all it contributes is the
// number written at the front of its name, or its embedded episode number,
// raising the withheld group's highest. That number is read through episodeOf,
// exactly as groupBySeason reads an indexed season's files, so a withheld
// season leaves the same anchor it would have left had it been resolved
// (#407).
//
// A file that yields no number contributes nothing, exactly as it would to a
// season that was resolved — down to not creating the group: a season whose
// files yield no number at all has no group either way, so it leaves the
// anchor where the season before it put it rather than resetting it to zero.
func withholdSeason(bySeason map[int]*seasonGroup, number int, fileName string, entry Embedded) {
	// INVARIANT: this must stay episodeOf, the reading groupBySeason gives an
	// indexed season's files, or withholding a season moves the anchor it
	// leaves. The reason is dropped because the path is already reported, and
	// the path itself because only the number is kept.
	file, _, ok := episodeOf("", fileName, entry)
	if !ok {
		return
	}

	group, seen := bySeason[number]
	if !seen {
		group = &seasonGroup{number: number, withheld: true}
		bySeason[number] = group
	}

	group.highest = max(group.highest, file.anchor)
}

// claimSeasonFolders decides which folder owns each season number, before any
// file is attributed to one.
//
// It is a pass of its own because the answer has to be known for the first file
// as well as the last: assigning files as they arrive and demoting a folder
// later would mean re-reporting files already placed.
//
// beatsClaim picks each number's winner, and the winner is then marked
// confusable when any other folder claiming the number renders the same as it
// (confusableCollision), or when the script rule of an episode slot holds for
// its title (titleScriptCollision, #502), in which case no folder owns the
// number after all. A path counts as a bid only when seasonFolderOf accepts it
// — the filter groupBySeason applies too — so a number absent from the result
// is one that no path below the series folder had as its season folder, and
// groupBySeason never reaches it either. allowBare is passed through to
// seasonFolderOf, and must be the value groupBySeason itself reads with — the
// series-wide one it settles, not the caller's opt-in — for that to hold.
//
// A file whose embedded season names another number is no bid for its
// folder's: the tag takes it out of that season altogether, so a folder holding
// nothing else must not win the number from a folder whose files do belong to
// it, nor lend a season it has no file in its name. embedded is
// Override.Embedded. A tag naming the folder's own number bids as before, so a
// lookalike folder cannot shed its collision by tagging its files with the
// season they already sit in.
func claimSeasonFolders(sortedPaths []string, allowBare bool, embedded map[string]Embedded) map[int]seasonClaim {
	claims := map[int]seasonClaim{}
	folderNames := map[int][]string{}
	// folderTitles holds each name's title beside folderNames, in the same
	// order, for the script check below.
	folderTitles := map[int][]*string{}

	for _, filePath := range sortedPaths {
		// The reason is dropped: groupBySeason reports the same path with it.
		found, _, ok := seasonFolderOf(filePath, allowBare)
		if !ok {
			continue
		}
		if season := embedded[filePath].Season; season != nil && *season != found.number {
			continue
		}

		number, folderName, title := found.number, found.folderName, found.title

		if best, seen := claims[number]; !seen || beatsClaim(folderName, title, best) {
			claims[number] = seasonClaim{folderName: folderName, title: title}
		}

		if !slices.Contains(folderNames[number], folderName) {
			folderNames[number] = append(folderNames[number], folderName)
			folderTitles[number] = append(folderTitles[number], title)
		}
	}

	// A second pass rather than folded into the loop above: the question is
	// asked of beatsClaim's final winner against every name the number saw, and
	// neither is known until the last path has been read — asked mid-loop,
	// whether the collision is even seen would depend on scan order. Only the
	// winner's lookalikes count: a lookalike pair that lost to a plain folder
	// changes nothing about who owns the number, and stays an ordinary
	// duplicate.
	for number, names := range folderNames {
		if confusableCollision(claims[number].folderName, names, textsafe.RenderedName) ||
			titleScriptCollision(claims[number].title, folderTitles[number]) {
			claim := claims[number]
			claim.confusable = true
			claims[number] = claim
		}
	}

	return claims
}

// beatsClaim reports whether a folder should take a season number off the
// folder currently holding it.
//
// A folder carrying no title wins, because that is the plain form of a season
// and a folder carrying one is the sibling that happens to parse — "Season 1
// extras" is season 1 as far as the grammar is concerned, and a household that
// creates one should not lose the season it sits beside. Between two folders of
// the same kind the earlier name wins, which is arbitrary but fixed.
//
// Fixed is not the same as fair: a byte comparison can be won on purpose with a
// name that renders like the folder it beats. This function still names a
// winner in that case; it is claimSeasonFolders that afterwards refuses to
// trust one whose rival looks the same (#399).
func beatsClaim(folderName string, title *string, best seasonClaim) bool {
	if (title == nil) != (best.title == nil) {
		return title == nil
	}

	return folderName < best.folderName
}

// seasonSegments splits a path below a series folder into its season folder and
// its filename, and reports whether it had exactly that shape.
//
// Anything else — a file loose in the series folder, or one buried under an
// extras directory — has no season folder above it.
func seasonSegments(cleaned string) (string, string, bool) {
	folderName, fileName, found := strings.Cut(cleaned, "/")
	if !found || strings.Contains(fileName, "/") {
		return "", "", false
	}

	return folderName, fileName, true
}

// seasonPath is a path below a series folder read as one file directly inside
// one season folder — what seasonFolderOf returns. It lives only for the one
// path being read and is never stored; on a refusal every field but cleaned is
// zero, so nothing half-read can be mistaken for a season.
type seasonPath struct {
	// cleaned is the path as cleanRelative left it, still relative to the series
	// folder. It is set on a ReasonNoSeasonFolder refusal too, so the refusal can
	// still be reported at a path; it is "" only when the path never got past
	// cleanRelative.
	cleaned string
	// folderName is the season folder's segment as it sits in cleaned, outer
	// whitespace and all — untrimmed because claimSeasonFolders tells folders
	// apart by it, and " Season 01 " beside "Season 01" is two folders on the
	// share. "" on a refusal.
	folderName string
	// fileName is the path's last segment, extension included and unscrubbed,
	// which is the form writtenNumber expects. "" on a refusal.
	fileName string
	// number is the season number parseSeasonFolder, or parseBareSeasonFolder
	// when bare is set, read off folderName, padding discounted in the value
	// either way. Zero is a real season (specials) on success and only a
	// placeholder on a refusal, so ok, not number, says which.
	number int
	// title is what folderName carried beyond its number, nil when nothing
	// survived; the nil-versus-text difference is what beatsClaim ranks folders
	// by. Never nil when bare is set, since the bare form requires a title. See
	// parseSeasonFolder and parseBareSeasonFolder.
	title *string
	// bare is whether folderName was read by parseBareSeasonFolder rather than
	// parseSeasonFolder. Only ever true when seasonFolderOf was asked to allow
	// the bare form; false on a refusal.
	bare bool
}

// seasonFolderOf reads a path below a series folder as a file directly inside a
// season folder, and reports why when it is not one.
//
// It is the one filter claimSeasonFolders and groupBySeason share — the path
// must clean as relative, have exactly one folder above the file, and that
// folder must parse as a season — so every season number groupBySeason reaches
// is one claimSeasonFolders claimed (#407). It judges the folder only: whether
// fileName yields an episode number is writtenNumber's question, asked later by
// groupBySeason.
//
// The folder is read in the word form first, and in the bare form only when
// allowBare is set and the word form declined it; bare on the result says
// which. A folder both forms decline is ReasonNoSeasonFolder either way.
//
// When ok is false the reason is ReasonPathNotRelative for a path cleanRelative
// refuses, with every field zero, or ReasonNoSeasonFolder for one with no
// season folder above it, with only cleaned set. The reason is "" when ok is
// true. It never returns ReasonBareSeasonBesideExplicit: whether a word-form
// folder elsewhere in the series turned a bare one away is a series-wide fact
// this per-path filter cannot see, so groupBySeason substitutes that reason
// itself.
func seasonFolderOf(filePath string, allowBare bool) (seasonPath, string, bool) {
	cleaned, ok := cleanRelative(filePath)
	if !ok {
		return seasonPath{}, ReasonPathNotRelative, false
	}

	folderName, fileName, ok := seasonSegments(cleaned)
	if !ok {
		return seasonPath{cleaned: cleaned}, ReasonNoSeasonFolder, false
	}

	if number, title, ok := parseSeasonFolder(folderName); ok {
		return seasonPath{cleaned: cleaned, folderName: folderName, fileName: fileName, number: number, title: title}, "", true
	}

	if allowBare {
		if number, title, ok := parseBareSeasonFolder(folderName); ok {
			return seasonPath{cleaned: cleaned, folderName: folderName, fileName: fileName, number: number, title: title, bare: true}, "", true
		}
	}

	return seasonPath{cleaned: cleaned}, ReasonNoSeasonFolder, false
}

// resolve turns one season folder's collected files into a season, given
// prevMax, the anchor ParseSeries carried from the season before: the highest
// number written there, whether that season was indexed or withheld, and zero
// when there is no such season or the call is truncated. resolve is never
// called on a withheld group itself.
//
// It returns nil when the folder yielded no episodes at all — every slot in it
// withheld as a lookalike — because a season with nothing in it is not a fact
// worth a row. Its files are still reported, and its caller still anchors the
// next season off its highest, just as it does for a withheld season folder.
//
// Two files resolving to one slot are settled by path order, the first one
// winning, unless any other claimant renders the same as the winner
// (confusableCollision) — its name whole, its name with the extension and
// padding set aside, or the title the app shows for it: then every claimant of
// the slot is reported as ReasonConfusableEpisode and none is placed (#419,
// #423, #429). Each such row carries a Collision whose Group is the path of
// the slot's first claimant in path order — the file that would have won —
// and whose Claimant is the row's own path; duplicate losers carry the zero
// Collision. Those slots come back in withheld, ascending by episode number
// and carrying the number their claimants wrote — returned even
// when the season itself is nil, since a caller that indexed the slot earlier
// needs to know it was withheld rather than emptied (#443).
//
// forced, when not the zero value, replaces whatever resolveMode would have
// decided — the caller has already worked out whether an Override applies to
// this season, so this function need only apply the answer. The one exception
// is NumberingAbsolute: resolveNumber's result is only ever at least 1 because
// resolveMode never returns NumberingAbsolute unless lowest exceeds prevMax,
// and a caller-supplied mode has no such guarantee behind it. Honouring a
// forced NumberingAbsolute that would break that invariant would store a
// season-relative number at or below zero, so a forced NumberingAbsolute is
// applied only when the same condition holds, and left unapplied — falling
// back to whatever resolveMode itself decides — otherwise. The other exception
// is a group of nothing but tagged files: it has no filename numbers for any
// mode to transform, so it is season-relative whatever forced says, and its
// tagged numbers are never what decides the mode of a group that has others.
func (g *seasonGroup) resolve(prevMax int, forced library.NumberingMode) (season *ParsedSeason, withheld []EpisodeSlot, unmatched []Unmatched) {
	if len(g.files) == 0 {
		return nil, nil, nil
	}

	// The other half of the pair is g.highest, accumulated while the files were
	// grouped. Both are needed by the rules in the package comment, and they are
	// computed in different places, so a change to what counts toward one has to
	// be made to the other — and they deliberately differ on one point. An
	// embedded episode number is season-relative by definition, so it has no
	// say in whether the folder's own names are numbered absolutely and is left
	// out of lowest. highest takes each file's anchor instead, which is its
	// filename's number whenever it has one, tagged or not — see episodeOf.
	lowest, sawUntagged := 0, false
	for _, file := range g.files {
		if file.tagged {
			continue
		}
		if !sawUntagged || file.written < lowest {
			lowest, sawUntagged = file.written, true
		}
	}

	// A season of nothing but tagged files has no names to detect a mode from,
	// and every number in it is season-relative already — so that is its mode,
	// whatever an override asks for, which would otherwise be applied to numbers
	// it can never transform.
	mode := library.NumberingSeasonRelative
	if sawUntagged {
		mode = resolveMode(lowest, prevMax)
		if forced != "" && (forced != library.NumberingAbsolute || lowest > prevMax) {
			mode = forced
		}
	}

	// Every slot is judged before any file is placed, because whether the
	// first claimant can be trusted depends on the claimants after it. Both
	// loops walk g.files in the same sorted path order, so each slot's first
	// file is the claimant the taken check would otherwise let win.
	// The verdict is taken once per slot rather than per file, which keeps the
	// textsafe.RenderedName calls linear in the number of files.
	claimants := map[int][]seasonFile{}
	for _, file := range g.files {
		// INVARIANT: the same call the placement loop below makes, so a verdict
		// is keyed on exactly the slot that taken and the index's uniqueness key
		// will use.
		number, _ := file.slot(prevMax, mode)
		claimants[number] = append(claimants[number], file)
	}

	// Only the winner's lookalikes withhold a slot, as in claimSeasonFolders'
	// second pass: a lookalike pair behind a plain winner stays two duplicates.
	// A slot with one claimant has nothing to collide with, so it skips the
	// rendering every episode would otherwise pay for on every scan.
	withheldSlot := map[int]bool{}
	for number, files := range claimants {
		// The first check catches a lookalike spelling of the whole filename
		// (#419); the second a twin differing only by its extension, the case of
		// that extension or the padding on its number, which a default Finder or
		// Explorer view shows identically (#423); the third a twin the app shows
		// under the same title, whatever separator follows its number or
		// punctuation sits at the title's edges (#429). Each catches something
		// the others miss: stripExtension keeps a suffix with whitespace in it,
		// so "01 - Pilot.mp4 " is titled "Pilot mp4" and caught only by the
		// first, and renderedEpisodeName's doc gives a pair only the second sees.
		// The fourth catches a title spelled with letters of another script,
		// "02  Lügеn.mp4" with a Cyrillic е and a doubled space that sorts it
		// below "02 - Lügen.mp4", which none of the three sees because
		// textsafe.RenderedName folds no scripts; the fifth asks the winner's title alone
		// whether it is spliced from two scripts, which catches the twin the
		// fourth cannot pair with the winner's — one rune longer, or swapping
		// a letter within Latin as well (#439). Both run last, being the only
		// ones that look a rune up in the script tables, and the fifth asks
		// nothing of the other claimants, so a lookalike pair behind a plain
		// winner is still two duplicates here as well.
		if len(files) > 1 && (confusableCollision(files[0], files, seasonFile.shownOnShare) ||
			confusableCollision(files[0], files, seasonFile.shownWithoutExtension) ||
			confusableCollision(files[0], files, seasonFile.shownInApp) ||
			scriptTwinCollision(files[0], files) ||
			textsafe.MixedScripts(files[0].shownInApp())) {
			withheldSlot[number] = true
			// resolveNumber maps each written number to one slot, so every
			// untagged claimant here wrote the same number, and one of them
			// speaks for the slot. A tagged claimant beside them in an absolute
			// season carries the season-relative number instead, which is the
			// slot's Episode already, so a caller matching a stored tagged row
			// has that to compare against; only a slot whose every claimant is
			// tagged takes the first one's.
			written := files[0].written
			if i := slices.IndexFunc(files, func(f seasonFile) bool { return !f.tagged }); i >= 0 {
				written = files[i].written
			}
			withheld = append(withheld, EpisodeSlot{Season: g.number, Episode: number, Written: written})
		}
	}
	slices.SortFunc(withheld, func(a, b EpisodeSlot) int { return cmp.Compare(a.Episode, b.Episode) })

	var (
		episodes []ParsedEpisode
		taken    = map[int]bool{}
	)

	for _, file := range g.files {
		number, absolute := file.slot(prevMax, mode)

		// A slot whose winner has a lookalike is withheld whole, exactly as
		// claimSeasonFolders withholds a season number: the byte comparison
		// that picks a winner can be won on purpose by a twin that renders the
		// same, so no claimant is trusted and nothing is written for the slot.
		if withheldSlot[number] {
			unmatched = append(unmatched, Unmatched{Path: file.path, Reason: ReasonConfusableEpisode, Collision: Collision{
				Group:    claimants[number][0].path,
				Claimant: file.path,
			}})

			continue
		}

		// The index makes (season, episode number) unique, so a second file
		// resolving to a slot already taken cannot be stored. Deciding it here
		// rather than letting the insert collide keeps the whole series in one
		// answer instead of a half-written transaction. g.files is in sorted
		// path order, so the winner is the file whose path sorts first.
		if taken[number] {
			unmatched = append(unmatched, Unmatched{Path: file.path, Reason: ReasonDuplicateEpisode})

			continue
		}
		taken[number] = true

		episodes = append(episodes, ParsedEpisode{
			Path:           file.path,
			SeasonNumber:   g.number,
			EpisodeNumber:  number,
			AbsoluteNumber: absolute,
			Title:          file.title,
		})
	}

	// Reached when every slot in the folder was withheld: the duplicate check
	// alone can never empty a season, since the first file cannot collide with
	// an empty taken. A season with no episodes is never emitted.
	if len(episodes) == 0 {
		return nil, withheld, unmatched
	}

	// The contract serves a season's episodes ordered by resolved number rather
	// than by filename, which is the order they are watched in.
	slices.SortFunc(episodes, func(a, b ParsedEpisode) int { return cmp.Compare(a.EpisodeNumber, b.EpisodeNumber) })

	return &ParsedSeason{
		Number:        g.number,
		FolderName:    g.folderName,
		Title:         g.title,
		NumberingMode: mode,
		Episodes:      episodes,
	}, withheld, unmatched
}
