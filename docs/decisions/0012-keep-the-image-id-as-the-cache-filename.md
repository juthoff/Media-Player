# 0012. Keep the image id as the cached frame's filename

## Status

Accepted 2026-09-08, for [#354](https://github.com/juthoff/Media-Player-archive/issues/354).
Extends [0010](0010-image-ids-are-the-capability.md), which stands: the id is
still the capability, and this record settles what follows from the id also
being the name the cached frame is stored under. Extended by
[0043](0043-read-season-posters-and-compose-them-into-covers.md): the cache
also holds covers the server composes from a season's poster file, still
JPEGs of its own making under the same names, modes and checks.

## Context

A cached frame has been stored as `<image-id>.jpg` since the cache existed
([#8](https://github.com/juthoff/Media-Player-archive/issues/8)):
`server/internal/scanner/thumbnail.go`'s `thumbnailPath` joins the id and the
extension onto the cache directory, and nothing else — no table, no second
name — records where a frame lives. `server/migrations/README.md` records that
as a decision rather than an omission, and it is what makes a rescan nearly
free: whether a frame is already cached is one `stat` against a name computed
from a row the scanner already holds. `getImage` reads the file back the same
way, joining the id it was given onto the same directory with no index lookup
in between.

That was harmless while the id was only a name. 0010 made it a credential: a
keyed HMAC whose key no API response discloses is the whole of what stands
between an unauthenticated LAN request and a thumbnail. The filename did not
change when the id's meaning did, so a listing of `<data.dir>/thumbnails/`
now yields every live capability in the library at once, with no key. The
[#202](https://github.com/juthoff/Media-Player-archive/issues/202) work that set the
cache's modes — a 0750 directory, 0640 frames, and `tightenThumbnailDir`
narrowing a directory that arrived wider — was about a *writer*: someone with
access to the cache could replace a frame under a name they could derive. It
predates the name being worth reading, and its text said nothing about a
reader. The security review of 0010 flagged that gap as #354.

Who can list that directory, and what does each of them already hold? The
data directory is 0750 on purpose — `server/internal/storage/storage.go`'s
`dataDirMode` spells out that the group is admitted so that a backup or an
operator account can list the directory *without* being able to open the index
or the signing key beside it, both of which are held at 0600. The thumbnail
directory is 0750 on the same floor, and the frames in it are 0640. So the
readers of the cache's names sort into exactly two groups:

- **Whoever can read the index or the key.** The owner, root, the add-on
  supervisor, and anyone holding a backup of the data directory. The index
  carries every image id in the `image_id` column of `movie`, `series` and
  `episode` — the very columns `ImageRepo.ReferencedIDs` reads to decide what
  the sweep may collect — and the key, through `library.DeriveImageIDKey`,
  mints every id there is or will be. This group held the complete set before
  the filename ever mattered. The listing tells them nothing new.
- **The 0750 group and nobody else.** An account that may list the data
  directory but may not open the index or the key. This is the one persona
  the filenames *add* to — and the same 0640 that lets the group read the
  frames lets this account open every one of them.

An image id is a capability to one thing: the frame it names. `getImage`
serves nothing else — `openThumbnail` opens a regular file inside the cache
directory through `os.Root`, refuses everything that is not one — including a
regular file with more than one hard link, which a writer could otherwise link
in from elsewhere on the same device (#363) — and consults no other state. So
what the second group gains from the listing is the ability to turn "a file I
can copy" into "a URL on the LAN for a file I can copy". That is a change of
form, not a new grant.

The channels that reach further than the directory already withhold the id.
`server/internal/api/middleware.go`'s `redactPath` collapses
`/api/v1/images/{id}` in the request log; `api` and `scanner` each carry a
`withoutPath` that strips the id-derived basename from any filesystem error
they log, and the scanner's strips the temporary name a rename error carries
as well; the sweep logs counts and never names; and the 404 a miss answers is
a fixed string that does not echo what was asked.

## Decision

The cached frame keeps the image id as its filename. The exposure #354
describes is accepted, on the argument above: every reader of the names is,
by construction, either a holder of the key or the index, or a reader of the
frames themselves. The mitigation is the one #202 already put in place —
`thumbnailDirMode`, `thumbnailFileMode`, and `tightenThumbnailDir` clearing
`thumbnailDirTightenMask` on every scan so that "anyone else" is never a
reader — together with the redaction of the id from every channel that
reaches beyond the directory.

The acceptance rests on a coupling, and the coupling is stated rather than
left implicit: the frames stay group-readable for as long as the directory
admits the group. `thumbnailFileMode`'s own comment and the test that pins it
say so. Narrowing the frames to owner-only while the directory stays 0750
would make the group a reader of names who is not a reader of frames, and at
that point this record's argument no longer holds and #354 is open again.

## Alternatives considered and rejected

- **A second, undisclosed on-disk name.** Derive a filename from the id under
  a distinct HKDF info string, so that a listing yields nothing an unkeyed
  reader can use, while the index keeps the real id. It is the fix the issue
  leads with, and it is a real one — but every reader it would defeat is one
  that can already copy the frame. The cost is not small: `library` would
  gain a second derived key and a name function; `scanner` would thread it
  through `thumbnailPath`, the sweep's comparison of directory entries
  against `ReferencedIDs`, the litter glob, and `protectIndexed` and
  `protectSurvivors`; `api.Server` would need a key it does not hold today,
  for the one route that currently needs nothing but a directory; and every
  existing install would find its whole cache missing under the new names
  and re-extract it, one frame at a time, on a Pi that may be serving a film.
  Rejected as cost without a beneficiary. It is the move to make if the
  coupling in Decision is ever broken, or if `getImage` ever serves anything
  but the frame.
- **Owner-only frames and a 0700 cache directory.** Withholds the names and
  the frames from the group, but breaks `dataDirMode`'s reasoning for the
  cache alone — the group is admitted to that directory so that a backup or
  an operator account can see what is there — and does nothing about the
  first group of readers, who hold the key.
- **Rename the frames but keep them group-readable.** Withholds only the URL
  form from a reader who still copies the frame. Pure cost.

## Consequences

- A backup of the data directory copies every image id twice — once in the
  index's rows and once as the cache's filenames — as well as the key that
  mints them. That was already true before this record; what the record adds
  is that it is said. `docs/architecture.md` no longer calls the key the one
  credential in there.
- `thumbnailFileMode` and `thumbnailDirMode` are now coupled by argument and
  not merely by value. A change to either is a change to this record, and
  the comment on each says which way the dependency runs.
- `tightenThumbnailDir`'s warning names both things a directory that stood
  open exposed: a writer could have replaced a frame under its derivable
  name (#202), and a reader could have listed every id in the library (#354).
- Nothing changes on the wire, in the contract, in the schema or in the
  sweep. No install re-extracts anything.
