// Tests for internal/config.Secret, the wrapper that keeps a credential out of
// everything that renders a value.
//
// Two settings are Secrets: the stream-URL signing key and the admin token. The
// scenarios below are generic over the type rather than over the settings, since
// what protects either is the four methods on Secret and not anything at the
// field — so a third credential of this type is covered the day it is declared.
// The two that exist are set together in the scenarios that render a whole
// Config, which is the realistic accident: nobody prints a key on its own, they
// print the configuration while debugging startup.
//
// The type exists because remembering at each call site that this particular
// string is a credential fails exactly once and then sits in a log file for as
// long as that file is kept. So the assertion in every scenario below is the
// same pair: the rendering contains [REDACTED], and it does not contain the
// secret — the second half being the one that actually matters, since a
// rendering could carry both.
//
// Five rendering paths are covered because five different mechanisms are
// involved, and covering one proves nothing about the others: fmt's Stringer
// for %v/%s/%q, fmt's GoStringer for %#v, encoding.TextMarshaler for
// encoding/json, slog.LogValuer for log/slog, and yaml.Marshaler for
// go.yaml.in/yaml/v3. A type implementing only String is redacted under fmt and
// leaks under all four of the rest.
//
// Scenarios:
//  1. every fmt verb renders the placeholder — checks: the output of %v, %s,
//     %q, %+v and %#v for the value, a pointer to it, and a Config holding one
//     in each of its two credential fields
//  2. encoding/json marshals the placeholder — checks: the JSON of the value,
//     of the Streaming group that holds it, and of a Config holding both
//  3. slog records the placeholder — checks: the rendered record from the text
//     and JSON handlers, for the value passed directly and as a group attribute
//  4. Reveal returns the value unchanged — checks: the returned string
//  5. the zero value is redacted too — checks: the rendering of Secret("") and
//     that Reveal still reports it as empty
//  6. go.yaml.in/yaml/v3 marshals the placeholder — checks: the YAML of the value,
//     of the Streaming group that holds it, and of a Config holding both
//
// Out of scope:
//   - Whether callers use Reveal responsibly. That is what makes Reveal a
//     greppable name rather than a lack of protection, and it is a review
//     question rather than a testable one.
package config_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/juthoff/Media-Player/server/internal/config"
)

// theSecret is the value every scenario hides. It is deliberately distinctive
// so that a substring search for it cannot match by accident.
const theSecret = "hunter2-signing-key-9f3c"

// redactedPlaceholder is what a Secret must render as. Spelled out here rather
// than imported, because the package constant is unexported and because a test
// that took its expectation from the implementation would pass whatever the
// implementation happened to produce — including the secret itself.
const redactedPlaceholder = "[REDACTED]"

// assertRedacted fails when a rendering does not carry the placeholder, or when
// it carries the secret anywhere in it.
func assertRedacted(t *testing.T, what, rendered string) {
	t.Helper()

	if strings.Contains(rendered, theSecret) {
		t.Errorf("%s rendered as %s, which contains the signing key; the LAN runs plain HTTP "+
			"and a log file outlives a key by a wide margin", what, rendered)
	}
	if !strings.Contains(rendered, redactedPlaceholder) {
		t.Errorf("%s rendered as %s, want it to contain %s", what, rendered, redactedPlaceholder)
	}
}

// TestSecret checks that a Secret is unreadable through every rendering path
// and readable through exactly one. See the file header for the scenario list.
func TestSecret(t *testing.T) {
	t.Parallel()

	secret := config.Secret(theSecret)

	t.Run("every fmt verb renders the placeholder", func(t *testing.T) {
		// Attributes checked: the output of %v, %s, %q, %+v and %#v, for the value
		// itself, a pointer to it, and a struct field holding one.
		t.Parallel()

		// %v and %s reach String; %q reaches it too, because fmt consults a
		// Stringer for the string verbs. %#v is the one String does not cover —
		// it prints the Go-syntax form, which is the underlying literal unless
		// GoString intervenes.
		for _, verb := range []string{"%v", "%s", "%q", "%+v", "%#v"} {
			assertRedacted(t, "fmt.Sprintf("+verb+", secret)", fmt.Sprintf(verb, secret))
			assertRedacted(t, "fmt.Sprintf("+verb+", &secret)", fmt.Sprintf(verb, &secret))
		}

		// The realistic accident is not printing the key on its own; it is
		// printing the configuration that holds it while debugging startup. Both
		// credentials carry the same value here, so a field that rendered its own
		// contents would be caught whichever of the two it was.
		cfg := config.Defaults()
		cfg.Streaming.SigningKey = secret
		cfg.Admin.Token = secret
		assertRedacted(t, "fmt.Sprintf(\"%+v\", cfg)", fmt.Sprintf("%+v", cfg))
		assertRedacted(t, "fmt.Sprint(cfg.Admin)", fmt.Sprint(cfg.Admin))
		assertRedacted(t, "fmt.Sprintf(\"%#v\", cfg)", fmt.Sprintf("%#v", cfg))
		assertRedacted(t, "fmt.Sprint(cfg.Streaming)", fmt.Sprint(cfg.Streaming))
	})

	t.Run("encoding/json marshals the placeholder", func(t *testing.T) {
		// Attributes checked: the JSON produced for the value and for the
		// Streaming group holding it.
		t.Parallel()

		// json.Marshal ignores String and GoString entirely; MarshalText is the
		// only thing standing between a serialised configuration and the key.
		body, err := json.Marshal(secret)
		if err != nil {
			t.Fatalf("json.Marshal(secret) = %v, want nil", err)
		}
		assertRedacted(t, "json.Marshal(secret)", string(body))

		cfg := config.Defaults()
		cfg.Streaming.SigningKey = secret
		cfg.Admin.Token = secret
		body, err = json.Marshal(cfg)
		if err != nil {
			t.Fatalf("json.Marshal(cfg) = %v, want nil", err)
		}
		assertRedacted(t, "json.Marshal(cfg)", string(body))
	})

	t.Run("go.yaml.in/yaml/v3 marshals the placeholder", func(t *testing.T) {
		// Attributes checked: the YAML produced for the value, for the Streaming
		// group that holds it, and for a Config holding both credentials.
		t.Parallel()

		// yaml/v3 consults none of the four mechanisms above — not String, not
		// GoString, and, unlike encoding/json, not encoding.TextMarshaler either.
		// MarshalYAML is the only thing between a marshalled configuration and the
		// key, and YAML is the serializer this package itself imports, which makes
		// it the likeliest one reached for when dumping configuration.
		body, err := yaml.Marshal(secret)
		if err != nil {
			t.Fatalf("yaml.Marshal(secret) = %v, want nil", err)
		}
		assertRedacted(t, "yaml.Marshal(secret)", string(body))

		cfg := config.Defaults()
		cfg.Streaming.SigningKey = secret
		cfg.Admin.Token = secret

		body, err = yaml.Marshal(cfg.Streaming)
		if err != nil {
			t.Fatalf("yaml.Marshal(cfg.Streaming) = %v, want nil", err)
		}
		assertRedacted(t, "yaml.Marshal(cfg.Streaming)", string(body))

		// The whole document is the realistic case: a diagnostic dump or a fixture
		// written out by hand, where the key is nested two levels down and nobody
		// is thinking about it.
		body, err = yaml.Marshal(cfg)
		if err != nil {
			t.Fatalf("yaml.Marshal(cfg) = %v, want nil", err)
		}
		assertRedacted(t, "yaml.Marshal(cfg)", string(body))

		// Both credentials carry the same value, so the assertion above cannot tell
		// which field leaked. Marshalling the admin token on its own is what makes
		// each of the two independently accountable.
		body, err = yaml.Marshal(cfg.Admin)
		if err != nil {
			t.Fatalf("yaml.Marshal(cfg.Admin) = %v, want nil", err)
		}
		assertRedacted(t, "yaml.Marshal(cfg.Admin)", string(body))
	})

	t.Run("slog records the placeholder", func(t *testing.T) {
		// Attributes checked: the rendered record from the text handler and the
		// JSON handler, for the secret logged directly and inside a group.
		t.Parallel()

		// slog resolves a LogValuer before anything else, so this is the path that
		// decides what a request or startup log line carries. Both handlers are
		// exercised because the configuration chooses between them at runtime.
		handlers := map[string]func(*bytes.Buffer) slog.Handler{
			"text": func(buf *bytes.Buffer) slog.Handler {
				return slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})
			},
			"json": func(buf *bytes.Buffer) slog.Handler {
				return slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})
			},
		}

		for name, newHandler := range handlers {
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				var buf bytes.Buffer
				logger := slog.New(newHandler(&buf))

				logger.Info("starting", "signingKey", secret)
				logger.Info("starting", slog.Group("streaming", slog.Any("signingKey", secret)))
				logger.Info("starting", "config", fmt.Sprintf("%+v", config.Streaming{SigningKey: secret}))

				assertRedacted(t, "the "+name+" handler's output", buf.String())
			})
		}
	})

	t.Run("Reveal returns the value unchanged", func(t *testing.T) {
		// Attributes checked: the string Reveal returns.
		t.Parallel()

		// The one way through. Its value is that every use is a single greppable
		// name in a diff, not that the value is unreachable.
		if got := secret.Reveal(); got != theSecret {
			t.Errorf("Reveal() = %q, want the configured key back verbatim", got)
		}
	})

	t.Run("the zero value is redacted too", func(t *testing.T) {
		// Attributes checked: the rendering of an unset Secret, and Reveal's result
		// for it.
		t.Parallel()

		// An unset key is the default, and the startup warning about it is written
		// from the same code paths that would print a real one. Rendering it as
		// [REDACTED] rather than as empty keeps that one code path.
		var unset config.Secret
		if got, want := fmt.Sprintf("%v", unset), redactedPlaceholder; got != want {
			t.Errorf("fmt.Sprintf(\"%%v\", Secret(\"\")) = %q, want %q", got, want)
		}
		// cmd/mediaserver decides whether to warn by calling Reveal, so an unset
		// key has to be distinguishable there and nowhere else.
		if got := unset.Reveal(); got != "" {
			t.Errorf("Secret(\"\").Reveal() = %q, want the empty string", got)
		}
	})
}
