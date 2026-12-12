# 0016. Metadata comes from sidecar files, not the network

## Status

Accepted 2026-10-29, for [#583](https://github.com/juthoff/Media-Player-archive/issues/583). Extends
[0001](0001-server-does-not-run-on-the-nas.md) and [0006](0006-lan-only-plain-http.md), which
both stand: the share stays read-only and the server still makes no connection beyond the LAN.
This record settles where a title's descriptive text may come from, given those two.
Superseded in part by [0021](0021-embedded-tags-take-precedence.md): a movie's or an episode's own
embedded tags now outrank its sidecar and its path, field by field.
Superseded in part by [0023](0023-genres-are-a-list-read-from-the-tag-then-the-sidecar.md) as
well: a movie's or an episode's `.nfo` now supplies its `<genre>` elements too, so the plot is no
longer the only field read from a sidecar.

## Context

Until this record the index held nothing descriptive about a title beyond what its path says. The
README stated it as a rule — "there is no metadata scraping" — and the contract repeated it, so
every client could treat every string in a response as filename-derived. The household wants
episode and season plots on the detail pages all the same.

Two facts constrain the answer. The library share is mounted read-only
([0001](0001-server-does-not-run-on-the-nas.md)), so the server can never write text beside a
file for a later run to find. And the server has no route to the internet by design
([0006](0006-lan-only-plain-http.md)): it listens on plain HTTP inside the LAN, carries no
credentials for any outside service, and a dependency on one would make a scan's success depend
on something the household does not operate.

The library did not arrive without metadata, though. It was built with tools that scrape, and
those tools leave what they found on the share: Kodi writes a `<movie>` or `<episodedetails>`
`.nfo` beside each media file and a `tvshow.nfo` in each series folder, and Jellyfin adds a
`season.nfo` in each season folder. Every one of them carries a `<plot>`. That text is already on
the mount, already beside the file it describes, and already editable by anyone in the household
with a text editor.

## Decision

**A title's description is the plot text of the Kodi-style `.nfo` sidecar beside it, read on every
scan; nothing descriptive is ever fetched from the network.**

- Plot only. The sidecar's `<plot>`, falling back to `<outline>`, is the one field read. Titles,
  years and episode numbers keep coming from paths as [0001](0001-server-does-not-run-on-the-nas.md)'s
  layout and the README's numbering rules describe; a sidecar never overrides them.
- The sidecar is the source of truth. It is re-read each scan, bounded at 64 KiB per file, 4000
  characters or 8 KiB of text per description and 32 MiB of text per root, and the row is
  rewritten only when the text differs. A sidecar that has gone, or holds nothing usable, clears
  the description on the next scan rather than leaving the last text in place.
- A sidecar that is there but cannot be read says nothing about its content, so the title keeps
  the text it had. Neither case is a finding against the file or a failed scan.
- The description is served on the movie and series detail, on each season and on each episode
  summary. The list endpoints do not carry it.

## Alternatives considered and rejected

- **Scrape TMDB, TVDB or a similar service from the server.** The richest result, and the one every
  other media server reaches for. Rejected on [0006](0006-lan-only-plain-http.md): it needs an
  outbound connection and an API key, it makes a scan's success depend on an outside service, and
  it sends the household's library titles to a third party as a side effect of indexing them.
- **Read the description embedded in the MP4 itself** (the `desc` and `ldes` atoms ffprobe
  exposes as `format.tags`). Dependency-free and already in the probe output, and it fits the
  probe-only-on-change model better than a per-scan read does. Rejected as the primary route
  because only a movie or an episode has a file to embed into — a series or a season is a folder
  — and because changing the text means rewriting a multi-gigabyte file with a tagging tool,
  where a sidecar is a text file anyone can edit. It remains the natural fallback to add for the
  two kinds of title that have a file, if sidecars turn out to be missing for them.
- **Let a sidecar override titles, years and numbering too.** Kodi's files carry all three.
  Rejected because the path-derived rules are what the README documents and the numbering
  detection depends on; a second source of truth for the same fields would make a disagreement
  between the two a question nobody has settled.
- **Track each sidecar's size and modification time to skip unchanged ones.** Rejected for now: a
  sidecar is a few kilobytes on a share the walk has just listed, and the saving would cost a
  column per table and a write per title. The scanner's own documentation names it as the thing to
  add if rescans of a large library become slow on this pass.

## Consequences

- The household edits a description by editing a file on the share and rescanning. No tool other
  than a text editor is involved, and no server-side editor needs to exist.
- Every scan reads every sidecar. The cost is one bounded read per `.nfo`, sequential, with no
  probe and no database access; the no-op rescan still writes no rows because the comparison
  happens before the write.
- Removing a sidecar removes the description. That is the opposite of how a thumbnail behaves — a
  scan that cannot regenerate a frame keeps the old one — and the asymmetry is deliberate: there is
  no "failed to generate" case for a file that is simply not there. The one case that is carried
  forward is a sidecar that is present but could not be opened or read, which would otherwise
  write the row twice across a flaky mount's two scans.
- A sidecar is as writable by anyone on the share as a filename is, so its text is untrusted input
  on the same terms. The reader bounds the file, refuses a symbolic link in its place through the
  same root-confined open every media file gets, strips control and formatting characters, and
  the contract tells clients to render the description as text.
- The README's "no metadata scraping" became "no *online* metadata scraping". The contract's
  description of its strings widened the same way: every human-readable string still comes from a
  file on the share, but one of them is now a file's content rather than a file's name.
