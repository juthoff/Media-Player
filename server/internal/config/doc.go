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
//
// The variable names are derived mechanically from the YAML paths they mirror,
// so translating one into the other needs no lookup table. That matters because
// the Home Assistant add-on's options schema is a second declaration of this
// same shape, in a different language, and nothing checks that the two agree:
// the more mechanical the correspondence, the less room there is for them to
// drift. Adding a setting here means adding it there.
//
// The signing key has no flag on purpose. A flag is visible in the process
// list to every user on the machine, and this one is a credential.
//
// # What is deliberately permissive, and why
//
// Every setting has a working default and the configuration file is optional,
// because `make run` passes no arguments and has to produce a running server.
//
// The stream-URL signing key is the one setting with no default, but an empty
// one is currently permitted — it is warned about at startup rather than
// refused. Nothing signs a URL yet; the endpoint that will is issue #10, and
// that is where an empty key becomes a hard startup failure. Refusing it now
// would mean the server could not start until a key existed for a feature that
// does not.
//
// A configuration file that was asked for and is not there is always an error,
// though. Silently starting with defaults because a path was mistyped is how a
// server ends up serving an empty library and looking healthy while it does it.
package config
