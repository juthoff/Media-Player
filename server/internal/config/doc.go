// Package config resolves the server's configuration once, at startup, so that
// everything below it is handed values rather than reaching for them. No
// package outside this one reads a flag, an environment variable or a file to
// find out how it should behave, which is what keeps the rest of the server
// indifferent to where its settings came from.
//
// # Precedence
//
// Four sources, each overriding the one before it:
//
//	defaults  <  YAML file  <  environment  <  command-line flags
//
// A source only overrides what it actually specifies. A flag that was not
// passed does not silently reassert its default over the file, and an
// environment variable that is unset does not blank a value — which is why Load
// inspects which flags were visited and which variables are present rather than
// reading their values unconditionally.
//
// # Where each setting can come from
//
// The library roots and Scan.Extensions are file-only. The roots are a list
// of structured entries, and there is no encoding of a list of structs into
// an environment variable or a repeated flag that survives contact with a
// human editing it; Extensions is "only" a list of strings, but a household
// that wants to change it is choosing a fixed, small set once, not something
// worth a second surface for.
//
// HTTP.AllowedHosts is a list of strings too, and the first list a variable
// can set. The difference from Extensions is whose fact it records:
// Extensions names the containers this server can play, which is the same in
// every household, while AllowedHosts names whatever the household's own
// router hands out, which is exactly what belongs on the add-on's options
// form. The variable is comma-separated, which no host name can contain;
// entries are trimmed, empty ones dropped, and the result replaces the file's
// list rather than adding to it.
//
// Every other setting is a scalar and can come from a file or the
// environment; most settings can also come from a flag:
//
//	MEDIAPLAYER_CONFIG                                  --config      path to the YAML file
//	MEDIAPLAYER_HTTP_ADDR                               --http-addr   listen address
//	MEDIAPLAYER_DATA_DIR                                --data-dir    where the index and the key go
//	MEDIAPLAYER_LOG_LEVEL                               --log-level   debug, info, warn, error
//	MEDIAPLAYER_LOG_FORMAT                              --log-format  text or json
//	MEDIAPLAYER_STREAMING_SIGNING_KEY                   (no flag)     HMAC key for stream URLs,
//	                                                                  generated when unset
//	MEDIAPLAYER_STREAMING_LIFETIME                      (no flag)     signed URL lifetime,
//	                                                                  5m by default, 1h at most
//	MEDIAPLAYER_STREAMING_IDLE_TIMEOUT                  (no flag)     stream idle timeout,
//	                                                                  2m by default, 1h at most
//	MEDIAPLAYER_ADMIN_TOKEN                             (no flag)     credential for /api/v1/admin
//	MEDIAPLAYER_RUNTIME_MEMORY_LIMIT_MIB                (no flag)     debug.SetMemoryLimit ceiling,
//	                                                                  unset by default
//	MEDIAPLAYER_HTTP_MAX_CONNECTIONS                    (no flag)     total connection cap,
//	                                                                  256 by default
//	MEDIAPLAYER_HTTP_MAX_CONNECTIONS_PER_ADDRESS        (no flag)     per-address connection cap,
//	                                                                  16 by default
//	MEDIAPLAYER_HTTP_MAX_CONNECTIONS_PER_ADDRESS_GROUP  (no flag)     per-/64 connection cap,
//	                                                                  128 by default
//	MEDIAPLAYER_HTTP_ALLOWED_HOSTS                      (no flag)     further host names answered,
//	                                                                  comma-separated, none by default
//	MEDIAPLAYER_HTTP_TRUSTED_PROXIES                    (no flag)     proxies whose X-Forwarded-For is
//	                                                                  read, comma-separated, none by default
//	MEDIAPLAYER_HTTP_TRUSTED_HOPS                       (no flag)     hops skipped in that header but
//	                                                                  never trusted as the peer,
//	                                                                  comma-separated, none by default
//	MEDIAPLAYER_HTTP_IDENTITY_PROXIES                   (no flag)     proxies whose X-Remote-User-Id
//	                                                                  is believed, comma-separated,
//	                                                                  none by default
//	MEDIAPLAYER_RUNTIME_CHILD_UID                       (no flag)     uid ffprobe and ffmpeg run as,
//	                                                                  0 (the server's own) by default
//	MEDIAPLAYER_RUNTIME_CHILD_GID                       (no flag)     gid ffprobe and ffmpeg run as,
//	                                                                  0 (the server's own) by default
//	MEDIAPLAYER_RUNTIME_CHILD_UID_COUNT                 (no flag)     consecutive uids, from the child
//	                                                                  uid on, concurrent children
//	                                                                  lease one each; 0 (one uid)
//	                                                                  by default
//	MEDIAPLAYER_SCAN_ON_STARTUP                         (no flag)     scan every root at boot,
//	                                                                  false by default
//	MEDIAPLAYER_SCAN_SCHEDULE                           (no flag)     daily rescan time, HH:MM local,
//	                                                                  03:00 by default, off to disable
//
// The variable names are derived mechanically from the YAML paths they mirror,
// so translating one into the other needs no lookup table. That matters because
// the Home Assistant add-on's options schema is a second declaration of this
// same shape, in a different language, and no test compares the two: the more
// mechanical the correspondence, the less room there is for them to drift.
// Adding a setting here means working through the parity checklist in
// deploy/addon/README.md, which lists every key and its add-on option (#44).
//
// Many settings have no flag, for two different reasons. Neither credential
// has one because a flag is visible in the process list to every user on the
// machine, and both of these are secrets. The runtime memory limit, the three
// connection caps, the two streaming durations, the allowed hosts, the trusted
// proxies, the trusted hops, the identity proxies, the child uid, gid and uid
// count, the startup scan and the scan schedule have no flag for an unrelated
// reason: each is a
// once-per-deployment value, a tuning or a fact about the network the server
// sits on, not something worth overriding for a single invocation the way a
// listen address or a log level can be.
//
// # What is deliberately permissive, and why
//
// Every setting has a working default and the configuration file is optional,
// because `make run` passes no arguments and has to produce a running server.
//
// Neither credential is shipped with a default value, and neither can be: a
// signing key with a known value is not a signing key, and an admin token with a
// known value is not a credential. Both are nevertheless permitted to be empty —
// and the signing key to be too short — and all of it is handled at startup
// rather than refused here.
//
// What happens to an empty one differs between them, and the difference is not
// an inconsistency. cmd/mediaserver generates a stream-URL signing key when none
// is configured and keeps it at Config.SigningKeyPath; a generated key is not a
// default, because a default is a value shipped in the source and this one is
// 32 bytes of crypto/rand per install. The admin token gets no such treatment,
// because a signing key is only ever compared by the server against itself while
// an admin token has to be typed by a person — generating one and filing it away
// in the data directory would be a credential nobody can use.
//
// Generation can also half-fail, and the state it lands in is worth knowing
// before an operator has to read a warning about it: if the key cannot be
// written — a read-only data directory, a permissions fault — the server signs
// with one held in memory for that process only. Playback works, and every URL
// it issued stops verifying the next time it restarts.
//
// That is a decision about where a misconfigured deployment fails, not an
// oversight. The add-on supervisor restarts a container that exits, so refusing
// to start over a missing variable would turn one unset value into a restart
// loop. Each fails closed in its own half instead, and only in that half: with a
// signing key too short to sign with, browsing works and playback does not; with
// no admin token, everything already paired keeps working and nothing new can
// pair, because approving is the only route from no credential to a credential.
//
// Note where that leaves the signing key's minimum length. Validate does not
// check it, deliberately: a check here would be a boot failure, which is the
// outcome this whole section exists to avoid. internal/streaming enforces it at
// the point of signing instead, so a key below the floor costs a household its
// playback and not its server.
//
// The same restart-loop concern decides what a blank numeric or duration
// variable does. Six are parsed rather than passed through —
// MEDIAPLAYER_RUNTIME_MEMORY_LIMIT_MIB, the three connection caps and the two
// streaming durations — so they are the six a blank value could fail to boot
// on. An add-on options-form field left empty exports the variable set but
// blank, not unset, so applyEnv trims it and treats what remains as unset
// rather than as a parse failure: it falls through to whatever the file or
// the default already gave that setting, which in each case is a meaningful
// value — no ceiling for the memory limit, each cap's own default, and
// streaming's own defaults for the two durations — rather than a state this
// package has to invent one for. Contrast MEDIAPLAYER_LOG_LEVEL: parseLevel
// trims surrounding whitespace too, but a blank level is still rejected,
// because "" is not a level name and there is no zero-value slog.Level to
// fall through to the way zero is a real memory limit or a real duration.
//
// MEDIAPLAYER_HTTP_ALLOWED_HOSTS is not parsed in that sense, but the same
// form field can leave it blank, so it gets the same treatment: a value that
// splits into no entries — blank, whitespace, or only commas — counts as
// unset and leaves the file's list, or the empty default, in place. An empty
// list is a meaningful value here too: the server answers only the names
// that need no configuration.
//
// MEDIAPLAYER_SCAN_ON_STARTUP is parsed as a boolean on the same terms: blank
// once trimmed falls through to the file or to false, and only a value
// strconv.ParseBool refuses fails the boot. The add-on does not export it, but
// a compose file's empty `VAR:` line does.
//
// MEDIAPLAYER_SCAN_SCHEDULE follows suit: blank once trimmed falls through to
// the file or to the nightly 03:00, so the variable turns the schedule off only
// by saying "off". In the file an empty scan.schedule does turn it off — a key
// written there was written on purpose, where a form field left empty was not.
//
// A configuration file that was asked for and is not there is always an error,
// though. Silently starting with defaults because a path was mistyped is how a
// server ends up serving an empty library and looking healthy while it does it.
//
// # What the file may not contain
//
// The file is refused outright if it holds a raw U+0085, U+2028 or U+2029
// anywhere, comments included. YAML reads each of the three as a line break,
// so inside a quoted value it folds them and the value loads changed, with no
// error. The add-on's jq filter writes JSON, and JSON treats all three as
// ordinary characters, so the hand-off from jq to this loader is where it
// would happen. A value that really needs one of them can write it as a YAML
// escape inside a double-quoted scalar: a backslash, a u, and the four hex
// digits.
package config
