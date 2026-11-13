# Home Assistant add-on

The package the Home Assistant Supervisor installs and runs on the Raspberry Pi. This is how the
server is actually deployed ([ADR 0002](../../docs/decisions/0002-run-as-a-home-assistant-add-on.md));
everything else in [`../`](../README.md) is development convenience.

**Status: nothing built.** The directory is a placeholder for M4.

## What will be in here

| Path | |
|---|---|
| `config.yaml` | The add-on manifest: name, version, supported architectures, the options schema, port mapping, and the `map:` entries for the library mounts. |
| `Dockerfile` | Builds the image. A base image plus `ffmpeg`, then a `COPY` of `bin/mediaserver-linux-arm64`. |
| `run.sh` *(likely)* | Reads `/data/options.json`, translates it into the server's config, and execs the binary. |
| `options.json` | **Never committed.** Written by the Supervisor at install time; holds the SMB credentials. |
| `/data/stream-signing.key` | **Never committed, and not a file in this directory.** The server generates it into its data directory on first start unless a key is configured. It signs every stream URL and is what image ids are derived from. |

## How it will work

The Supervisor reads `config.yaml`, presents the `options` schema as a form in the Home Assistant
UI, and writes the resolved answers to `/data/options.json` inside the container. Whatever starts
the container reads that file and hands the values to the server.

```
config.yaml  ──schema──►  HA add-on UI  ──user input──►  /data/options.json  ──►  mediaserver
```

The image is a `COPY` rather than a build, because `make build-linux-arm64` has already produced a
static `arm64` binary with no cgo and with the PWA embedded. `ffmpeg` is the only runtime dependency
— `ffprobe` inspects each file once during a scan, and `ffmpeg` extracts thumbnails. Neither is on
the streaming path; the server never transcodes
([ADR 0005](../../docs/decisions/0005-direct-play-only.md)).

## Design

**The options schema must mirror `server/internal/config`.** It is a second declaration of the same
shape, in a different language, that nothing checks. When a config field is added on the Go side, it
has to be added here too or the Supervisor will never offer it. Treat the two as a pair. An
`allowed_hosts` option has to be declared as a list of strings and joined with
commas into `MEDIAPLAYER_HTTP_ALLOWED_HOSTS`; a household reaching the add-on by a router-assigned
name needs it ([ADR 0017](../../docs/decisions/0017-answer-only-to-host-names-public-dns-cannot-produce.md)).

**Behind Ingress, trust the two Ingress hops.** Every Ingress request reaches the server from the
Supervisor's proxy. A `trusted_proxies` option is a list of strings, joined with commas into
`MEDIAPLAYER_HTTP_TRUSTED_PROXIES`. Whenever Ingress is enabled it should default to
`172.30.32.2,172.30.32.1`: the Supervisor, then Core, whose address the Supervisor appends. It must
never be the whole `172.30.32.0/23` network, because every other add-on's container has an address
in it and could then forward for any client it liked. Without the option, the pairing rate limit and the address a pairing claim is bound to see one
address for the whole household
([ADR 0029](../../docs/decisions/0029-attribute-pairing-through-an-explicitly-trusted-proxy.md)).

**Each library root is its own mount.** The library is several independent roots, each declaring its
own type, so each maps to a separate Home Assistant network storage mount and a separate entry in
the options. The scanner never infers movie-versus-series from a path shape because the root already
says — as the default kind of its files, which a file's own embedded MP4 media kind outranks
([ADR 0022](../../docs/decisions/0022-route-titles-by-their-embedded-media-kind.md)).

**Mount the library read-only.** The server indexes and serves; it has no reason to write to the NAS,
and the mount is the cheapest place to guarantee that.

**`options.json` is a credential file.** It is gitignored twice over, denied to `Read` by
`.claude/settings.json`, and refused by `.claude/hooks/guard-local-only-staging.sh`. Do not copy its
contents into an issue, a log or a commit message. It is not the only credential under `/data`; see
the next paragraph.

**A backup of `/data` holds the stream-signing key.** `/data` is the server's data directory, and the
Supervisor puts all of it into every Home Assistant backup by default: `options.json`, the SQLite
index, the thumbnail cache, and `stream-signing.key`, the key the server generates on first start and
keeps (mode `0600`). Whoever has a copy of that backup — a download, an off-site copy, a backup
shared for support — holds a working credential: with it they can sign stream URLs for any file in
the library. Treat a backup the way `options.json` is treated. Restoring an old backup also
silently brings back the key it was taken with. Configuring the key through an add-on option
instead of letting the server generate it changes nothing here, because the option lands in
`options.json`, which is in `/data` too.

The manifest can leave the file out with `backup_exclude: ["stream-signing.key"]`, but that is a
trade-off, not a free fix. Image ids are derived from the signing key
([ADR 0010](../../docs/decisions/0010-image-ids-are-the-capability.md)), and each cached frame is
named by its id ([ADR 0012](../../docs/decisions/0012-keep-the-image-id-as-the-cache-filename.md)).
A restore without the key therefore starts with a fresh key, finds none of the restored frames under
their new names, and re-extracts the whole library with `ffmpeg` on the next scan. Whoever writes
`config.yaml` makes this choice explicitly and records it here. Either way, the key is rotated by
deleting the file and restarting the add-on, which invalidates every stream URL already issued.

## Not covered here

How the binary is produced and why it is static is in [`../README.md`](../README.md) and
[`../../server/README.md`](../../server/README.md). The configuration model — why there are several
roots rather than one — is in the root [`README.md`](../../README.md#configuration).
