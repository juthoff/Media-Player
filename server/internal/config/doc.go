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
// The library roots are file-only. They are a list of structured entries, and
// there is no encoding of a list of structs into an environment variable or a
// repeated flag that survives contact with a human editing it. Every other
// setting is a scalar and can come from any of the four sources:
//
//	MEDIAPLAYER_CONFIG                 --config       path to the YAML file
//	MEDIAPLAYER_HTTP_ADDR              --http-addr    listen address
//	MEDIAPLAYER_DATA_DIR               --data-dir     where the index is written
//	MEDIAPLAYER_LOG_LEVEL              --log-level    debug, info, warn, error
//	MEDIAPLAYER_LOG_FORMAT             --log-format   text or json
//	MEDIAPLAYER_STREAMING_SIGNING_KEY  (no flag)      HMAC key for stream URLs
//	MEDIAPLAYER_ADMIN_TOKEN            (no flag)      credential for /api/v1/admin
//
// The variable names are derived mechanically from the YAML paths they mirror,
// so translating one into the other needs no lookup table. That matters because
// the Home Assistant add-on's options schema is a second declaration of this
// same shape, in a different language, and nothing checks that the two agree:
// the more mechanical the correspondence, the less room there is for them to
// drift. Adding a setting here means adding it there.
//
// Neither credential has a flag, on purpose. A flag is visible in the process
// list to every user on the machine, and both of these are secrets.
//
// # What is deliberately permissive, and why
//
// Every setting has a working default and the configuration file is optional,
// because `make run` passes no arguments and has to produce a running server.
//
// The two credentials are the settings with no default, and neither can have
// one: a signing key with a known value is not a signing key, and an admin token
// with a known value is not a credential. Both are nevertheless permitted to be
// empty — and the signing key to be too short — and all of it is warned about at
// startup rather than refused here.
//
// That is a decision about where a misconfigured deployment fails, not an
// oversight. The add-on supervisor restarts a container that exits, so refusing
// to start over a missing variable would turn one unset value into a restart
// loop. Each fails closed in its own half instead, and only in that half: with
// no signing key, browsing works and playback does not; with no admin token,
// everything already paired keeps working and nothing new can pair, because
// approving is the only route from no credential to a credential.
//
// Note where that leaves the signing key's minimum length. Validate does not
// check it, deliberately: a check here would be a boot failure, which is the
// outcome this whole section exists to avoid. internal/streaming enforces it at
// the point of signing instead, so a key below the floor costs a household its
// playback and not its server.
//
// A configuration file that was asked for and is not there is always an error,
// though. Silently starting with defaults because a path was mistyped is how a
// server ends up serving an empty library and looking healthy while it does it.
package config
