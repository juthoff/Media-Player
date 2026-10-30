# 0001. The server does not run on the NAS

## Status

Accepted, 2026-08-14. Taken during planning and first recorded in the project
README; transcribed here in full.
Extended 2026-10-29 by [0016](0016-metadata-comes-from-sidecars-not-the-network.md), which settles
where a title's descriptive text may come from given that the share is read-only.

## Context

The video library lives on a Synology DS223j. The obvious place to run a media
server is the machine that already holds the files: no second device, no network
hop, no mount to configure.

The DS223j does not allow it. It is a j-series unit built on a Realtek RTD1619B
with 1 GB of RAM, and Synology does not offer Container Manager — their Docker
package — for that class of hardware. Without containers, the only options left
on the NAS are Synology's own packages and whatever can be coaxed onto DSM by
hand, which is unsupported and breaks on DSM upgrades. The RAM ceiling would
also be a problem: 1 GB is shared with DSM itself, its indexer, and SMB.

## Decision

The NAS stays a plain file store. It exports the library over SMB and nothing
else runs on it. The media server runs on separate hardware and mounts the
library read-only.

## Alternatives considered and rejected

- **Docker on the NAS.** Not available. Container Manager is not offered for
  j-series models, so this is not a trade-off but a hard block.
- **A hand-installed binary on DSM.** Technically possible via SSH, but outside
  the package system: no supervision, no upgrade path, and liable to be wiped or
  broken by a DSM update. The library is the one thing in this system that is
  not reproducible, so the machine holding it should run as little as possible.
- **Replacing the NAS with a model that supports containers.** Solves the
  problem by spending money on hardware whose only deficiency is the inability to
  run one small service that another machine on the network can run for free.

## Consequences

- Every byte crosses the network twice: NAS to server, then server to client.
  On the Pi's single gigabit NIC this caps throughput at roughly 30 concurrent
  1080p streams — far beyond household demand, so the cost is theoretical.
- The server depends on an SMB mount being present and healthy. A mount failure
  is a class of error the scanner and the streaming path both have to handle.
- The mount is read-only, so nothing the server derives from the library — the
  SQLite index, thumbnails — can be stored next to the media. It lives on the
  server's own disk instead (see [0002](0002-run-as-a-home-assistant-add-on.md)).
- The NAS keeps doing the one job it is good at, and its upgrades cannot break
  the media server.
