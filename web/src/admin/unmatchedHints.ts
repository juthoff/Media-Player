/**
 * How to fix each reason a scan gives for a file it could not place: a short,
 * second-person hint the rescan page shows under the server's own reason.
 *
 * The contract calls `UnmatchedFile.reason` prose rather than an enumeration,
 * so this table is a lookup with a quiet miss, never a switch: a reason it does
 * not know shows its text alone. The keys are the exact texts of the `Reason…`
 * constants in `server/internal/naming/reasons.go` and
 * `server/internal/scanner/reasons.go`, each entry named after its constant;
 * `unmatchedHints.test.ts` reads both files and fails when one has no hint
 * here, so a reworded server reason cannot silently lose its hint.
 */

/**
 * What the server appends to a lookalike reason for the claimant the library
 * already plays (the scanner's `…Indexed` reasons).
 */
export const INDEXED_SUFFIX = "; this file is one the library currently plays";

/**
 * How the one reason built at run time starts: ffprobe's own message follows
 * it (the prefix is in `server/internal/media/errors.go`), cut with the rest
 * of the reason at 200 runes (`maxReasonRunes` in
 * `server/internal/scanner/reasons.go`).
 */
export const FFPROBE_PREFIX = "ffprobe rejected the file: ";

/** What a lookalike claimant the library plays should do instead of its base hint. */
const KEEP_THIS_ONE =
  "This is the copy the library plays now: keep it, and delete or rename the other copies the list names under the same reason.";

/** The hint for every fixed reason text, keyed by that exact text. */
const UNMATCHED_HINTS: ReadonlyMap<string, string> = new Map([
  // naming.ReasonNoTitle
  [
    "no title in the filename",
    "Give the file a name with a real title, such as Casablanca (1942).mp4, or set a title tag in the file.",
  ],
  // naming.ReasonNoSeasonFolder
  [
    "no season folder above the file",
    "Episodes must sit directly in a folder named like Season 1 or Staffel 1 inside the series folder; names like 1st Season are not read. Rename or move the folder, or give the file an embedded season tag (season_number).",
  ],
  // naming.ReasonBareSeasonBesideExplicit
  [
    "this series has Season or Staffel folders, so a folder named with a bare number is not read as a season",
    "Rename the numbered folder to Season N like the others, or move it out of the series if it holds extras.",
  ],
  // naming.ReasonBareSeasonIncomplete
  [
    "this series could not be read in full this scan, so a folder named with a bare number is kept as it was until it can be",
    "Fix whatever else this list reports for the series (an unreadable or too-large folder), then rescan.",
  ],
  // naming.ReasonNoEpisodeNumber
  [
    "no leading episode number",
    "Start the file name with its episode number, such as 01 - Pilot.mp4, or give the file an embedded episode tag (episode_sort).",
  ],
  // naming.ReasonEpisodeNumberZero
  [
    "the leading episode number is zero",
    "Episodes count from 1. Renumber the file, or move a recap or trailer out of the season folder.",
  ],
  // naming.ReasonEpisodeNumberTooLarge
  [
    "the leading number is too large to be an episode number",
    "A long number such as a date is not an episode number. Rename the file to start with its episode number.",
  ],
  // naming.ReasonDuplicateEpisode
  [
    "another file in this season already has this episode number",
    "Two files claim the same episode. Renumber or remove one of them.",
  ],
  // naming.ReasonConfusableEpisode
  [
    "more than one file in this season claims this episode number, and at least two of their names look the same or differ only by extension, leading zeros or punctuation around the title, or one of their titles mixes writing systems not normally used together",
    "Several near-identical files claim this episode, so none is shown. Delete or rename the extra copies until one file is left.",
  ],
  // naming.ReasonDuplicateSeasonFolder
  [
    "another folder in this series already has this season number",
    "Two folders claim the same season, such as Season 1 and Staffel 01. Merge them into one folder.",
  ],
  // naming.ReasonConfusableSeasonFolder
  [
    "more than one folder in this series claims this season number, and at least two of their names look the same or one of their titles mixes writing systems not normally used together",
    "Several near-identical folders claim this season, so none is shown. Merge them into one folder, or rename the extra ones.",
  ],
  // naming.ReasonConfusableSeriesFolder
  [
    "this series folder's name looks the same as another series folder's in this library",
    "Two series folders have names that look the same, so neither is shown. Merge them, or rename one.",
  ],
  // naming.ReasonConfusableShow
  [
    "this file's embedded show name looks the same as another show's in this library",
    "The file's show tag looks the same as another show's but is spelled differently. Retag the files so the show name is spelled identically.",
  ],
  // naming.ReasonPathNotRelative
  [
    "the path is not below the library root",
    "Nothing to fix on the share: the server refused a path outside the library. If it keeps appearing, check the library's configured folder.",
  ],
  // scanner.ReasonUnplayableExtension
  [
    "the file's extension is not one this server plays",
    "Convert or remux the file into a format the server plays (such as MP4), or move it off the library.",
  ],
  // scanner.ReasonNotRegularFile
  [
    "not a regular file",
    "Links and special files are not followed. Replace the link with the real file.",
  ],
  // scanner.ReasonUnreadableFile
  [
    "the file could not be read",
    "Check the file's permissions on the share so the server's account can read it, then rescan.",
  ],
  // scanner.ReasonNotReadableByChild
  [
    "the file is not readable by the account the media tools run as",
    "Make the file readable by everyone on the share (for example chmod o+r), or fix its access list, then rescan.",
  ],
  // scanner.ReasonProbeTimedOut
  [
    "the file could not be read within the time allowed",
    "Reading the file took too long, which usually means a slow or stuck network share. Check the share, then rescan.",
  ],
  // scanner.ReasonProbeOutputTooLarge
  [
    "the file's media details were too large to read",
    "Remux the file with fewer streams or less metadata, then rescan.",
  ],
  // scanner.ReasonProbeRefusalUnexplained
  [
    "the file's media details could not be read for a reason ffprobe did not explain",
    "The file is probably too large to inspect, such as very high-resolution video. Re-encode it at a lower resolution.",
  ],
  // scanner.ReasonProbeMemoryCeiling
  [
    "the file needs more memory to read than this server allows",
    "Re-encode or remux the file into something smaller, or with fewer streams.",
  ],
  // scanner.ReasonWalkTruncated
  [
    "the scan stopped early because this library holds more files than one scan will process",
    "Split the library into smaller folders, each configured as its own library, or remove files from it.",
  ],
  // scanner.ReasonPruneBudgetExhausted
  [
    "the scan pruned more of this library than it could individually protect, so nothing was removed from it this run",
    "Fix or remove the unreadable, too-deep or hidden folders this list reports, then rescan.",
  ],
  // scanner.ReasonIrregularEntriesTruncated
  [
    "this library holds more symbolic links, device nodes, sockets or named pipes than one scan will report individually",
    "Remove the links and special files from the library, or replace them with the real files.",
  ],
  // scanner.ReasonSeriesFolderTruncated
  [
    "this series folder holds more files than one scan will number at once",
    "Split the series folder, or remove files from it that are not episodes.",
  ],
  // scanner.ReasonEpisodeSlotHeld
  [
    "the file's resolved episode number is still assigned to another file, which this scan did not or could not renumber",
    "Another file still holds this episode number. Fix what else this list reports for the series, then rescan.",
  ],
  // scanner.ReasonEpisodeSlotHeldTruncated
  [
    "this series folder blocked more files on another file's held episode slot than one scan will report individually",
    "Look for a season folder renamed to a hidden name (starting with a dot) and other findings in this series, fix them, then rescan.",
  ],
  // scanner.ReasonEpisodeSlotHeldRootTruncated
  [
    "this library blocked more files on another file's held episode slot than one scan will report individually; the report stops naming them at this series folder",
    "Fix what this list reports for the series named here, then rescan to see the rest.",
  ],
  // scanner.ReasonSubtreeUnreadable
  [
    "this part of the library could not be read and was left as it was",
    "Check the folder's permissions on the share so the server's account can open it, then rescan.",
  ],
  // scanner.ReasonSubtreeTooDeep
  [
    "this part of the library nests too deep and was left as it was",
    "Move the files up into fewer levels of folders, then rescan.",
  ],
  // scanner.ReasonDirectoryRenamed
  [
    "this part of the library appears to have been renamed to a hidden name and was left as it was",
    "A folder was renamed to start with a dot. Rename it back, or delete it if it was meant to go, then rescan.",
  ],
]);

/** The hint for a reason ffprobe gave in its own words. */
const FFPROBE_HINT =
  "The file looks damaged or is not a video ffprobe understands. Replace it with a good copy, or re-encode it.";

/**
 * Says how to fix what a scan reported, matching the server's reason text
 * exactly (no trimming, no case folding): first as a fixed reason, then as a
 * lookalike reason with {@link INDEXED_SUFFIX}, which keeps the copy the
 * library plays, then by {@link FFPROBE_PREFIX}.
 *
 * @param reason - `UnmatchedFile.reason` as the server sent it.
 * @returns The hint, or undefined for a reason this table does not know.
 *
 * @example
 * ```ts
 * unmatchedHint("no season folder above the file"); // "Episodes must sit directly in …"
 * unmatchedHint("something new"); // undefined
 * ```
 */
export function unmatchedHint(reason: string): string | undefined {
  const fixed = UNMATCHED_HINTS.get(reason);
  if (fixed !== undefined) {
    return fixed;
  }
  if (
    reason.endsWith(INDEXED_SUFFIX) &&
    UNMATCHED_HINTS.has(reason.slice(0, -INDEXED_SUFFIX.length))
  ) {
    return KEEP_THIS_ONE;
  }
  if (reason.startsWith(FFPROBE_PREFIX)) {
    return FFPROBE_HINT;
  }
  return undefined;
}
