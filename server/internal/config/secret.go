package config

import "log/slog"

// redacted is what a Secret renders as everywhere except Reveal. It is a
// constant so that a grep for it finds every place a secret could surface.
const redacted = "[REDACTED]"

// Secret is a configuration value that must never be rendered.
//
// It exists because the alternative — remembering, at every call site, that
// this particular string is a credential — fails exactly once and then sits in
// a log file for as long as that file is kept. Wrapping the value moves the
// decision from the call site to the type, where it cannot be forgotten.
type Secret string

// String renders the secret as [REDACTED]. This covers %s, %v and any code
// that calls String directly, which is most of what would otherwise print it.
func (s Secret) String() string { return redacted }

// GoString renders the secret as [REDACTED] under %#v. String does not cover
// this: %#v uses the Go-syntax representation, which would otherwise print the
// underlying string literal in full.
func (s Secret) GoString() string { return `"` + redacted + `"` }

// MarshalText renders the secret as [REDACTED] for encoding/json and every
// other encoder that looks for a TextMarshaler. Neither String nor GoString
// covers this: json.Marshal ignores both.
func (s Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// LogValue renders the secret as [REDACTED] for log/slog. Neither String nor
// MarshalText covers this reliably: slog resolves a LogValuer first and would
// otherwise store the raw string in the record.
func (s Secret) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalYAML renders the secret as [REDACTED] for go.yaml.in/yaml/v3. None of
// the four above covers it: yaml/v3 does not consult encoding.TextMarshaler, so
// marshalling a Config — a diagnostic dump, a test fixture — would otherwise
// write the key out in full. YAML is the one serializer this package actually
// imports, which makes it the likeliest to be reached for.
func (s Secret) MarshalYAML() (any, error) { return redacted, nil }

// Reveal returns the underlying value. It is the one way to get at it, named so
// that every use is obvious in a diff and findable with a single grep.
func (s Secret) Reveal() string { return string(s) }
