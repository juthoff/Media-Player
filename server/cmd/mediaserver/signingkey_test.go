// Tests for cmd/mediaserver's signing-key provisioning: resolveSigningKey, and
// through it the file loadOrCreateSigningKey loads or creates behind an unset
// setting.
//
// Placement note: this file is `package main`, which is forced rather than
// chosen — a main package cannot be imported, so an external test package in
// this directory could reach none of these functions. main_test.go records the
// same constraint for run.
//
// Everything below asserts on lengths, on equality booleans and on whether
// internal/streaming will build a signer over a value. None of it ever renders
// a key into a failure message, and that is a rule rather than a habit: a
// t.Errorf carrying a live signing key puts a working credential into CI output,
// where it outlives the process that generated it by however long the log is
// kept. signable() exists so that "is this key usable" can be asserted without
// anything having to look at the key.
//
// Scenarios:
//  1. a configured key of usable length is returned unchanged and no file is
//     written — checks: that the returned bytes equal the configured text, that
//     nothing at all was logged, and that neither the key file nor the data
//     directory was created
//  2. a configured key below the floor is returned as configured, warning, and
//     no key is generated behind it — checks: the warning text, including that
//     it names the thumbnails withheld with playback, the bytes and minimum
//     attributes it carries, that the returned bytes are still the
//     configured ones, that no key file exists, and that the configured value
//     appears nowhere in the log. Its sibling covers the other end of the same
//     family: a configured key that is nothing but whitespace, which trims to
//     empty and is therefore provisioned rather than refused — checks: that the
//     returned key is usable, that one was generated and persisted, that the log
//     names the value as whitespace only, and that the too-short warning was not
//     the one issued
//  3. an unset key is generated, persisted with owner-only permissions, and
//     logged once by path — checks: the info record and the path attribute on
//     it, the file's permission bits, that the file's contents are what was
//     returned, and that the returned text base64-decodes to exactly
//     signingKeyBytes bytes
//  4. a generated key clears the floor internal/streaming refuses below —
//     checks: len(key) against streaming.MinSigningKeyBytes and that
//     streaming.NewSigner accepts it, for one provisioned key and for a sample
//     large enough to catch a whitespace-dependent regression
//  5. a persisted key is loaded on the next call rather than regenerated —
//     checks: byte equality between the two calls, and that the "generated"
//     info record appears exactly once
//  6. surrounding whitespace in a persisted key is trimmed — checks: that the
//     returned bytes equal the trimmed file contents, that no key was
//     generated, and that the file was left as it was
//  7. a key file that cannot be read leaves it untouched and signs with an
//     in-memory key for this process — checks: the warning text and its path
//     attribute, that streaming.NewSigner accepts the returned key, that
//     nothing was generated, and that the staged entry is still a directory
//  8. a key file too short to sign with is reported rather than overwritten —
//     checks: the warning text and its path, bytes and minimum attributes, that
//     the file's contents and permission bits are unchanged, and that the
//     returned key is a usable one the file does not hold
//  9. an empty key file is treated as an absent one and replaced — checks, for
//     a zero-length file and a whitespace-only one: the info record, that the
//     file now holds what was returned, that streaming.NewSigner accepts it,
//     and the file's permission bits
//  10. a key file readable beyond its owner is reported and tightened — checks:
//     the warning text and its mode attribute, the file's permission bits
//     afterwards, that its contents are unchanged, and that those contents are
//     what was returned
//
// Out of scope:
//   - A data directory that cannot be written, which needs a mode the test
//     process must not already be able to ignore. It is in
//     signingkey_unix_test.go, behind a build tag and a root check.
//   - The distribution of generateSigningKey's output. crypto/rand is not this
//     package's to test; scenario 4 asserts the one property this package adds
//     to it, which is that the encoding cannot produce a value the floor
//     refuses.
//   - What a Streamer does with the key afterwards. internal/streaming's own
//     tests own signing and verification; main_test.go owns the end-to-end
//     assertion that the file this package writes is the key the server signs
//     with.
//   - The two failures openSigningKey can only meet after the open has already
//     succeeded: the fstat (file.Stat) and the bounded read (io.ReadAll over
//     an io.LimitReader). Both act on a descriptor this function has just
//     opened on a regular file it has just proved it owns, so reaching either
//     needs a syscall failure — an fstat that fails on a valid descriptor, or
//     a read that answers EIO — which no portable staging can produce and which
//     openSigningKey offers no seam to inject. Named rather than left silent.
//   - The four writes between os.CreateTemp and os.Rename inside
//     writeSigningKey, for the same reason. writesigningkey_test.go names those
//     lines and drives everything around them.
package main

import (
	"bytes"
	"encoding/base64"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/config"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// storedSigningKey stands in for a key that is already on disk, or already in
// the configuration. It is 44 bytes — the length `openssl rand -base64 32`
// produces and the length this server generates — so a scenario that writes it
// is writing the shape the server would have found there.
//
// A repeated character rather than something random: the scenarios using it
// assert that it came back unchanged, and a value with no structure to it makes
// clear that nothing is being decoded.
var storedSigningKey = strings.Repeat("s", 44)

// shortStoredKey is what an operator types, or leaves in a file, when they read
// the setting as a password rather than as a key. It shares no substring with
// the warnings that report it, which is what makes the redaction assertion in
// scenario 2 mean anything: a value of "short" would be "found" inside "too
// short to sign with" and the check would pass on a server that had logged the
// key in full. mediabinaries_test.go reuses it as the key newThumbnailer must
// refuse to resolve ffmpeg under.
const shortStoredKey = "zu-kurz"

// generatedKeyRecord is the message loadOrCreateSigningKey logs when it has
// created and persisted a key. Scenarios assert both on its presence and on its
// absence, so it is written out once here rather than restated at each.
const generatedKeyRecord = "generated a stream-URL signing key"

// signingKeyLogger returns a logger writing into a buffer the caller reads back,
// at a level that keeps info records.
//
// Info matters here: the ordinary first run reports itself at info rather than
// at warn, so a test that captured only warnings could not tell a generated key
// from a loaded one — which is the distinction half the scenarios below are
// about.
//
// A plain bytes.Buffer rather than main_test.go's syncBuffer, because
// resolveSigningKey logs from the goroutine that called it and starts none of
// its own. There is no second writer to race with.
func signingKeyLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	handler := slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})
	return slog.New(handler), &buf
}

// signingKeyConfig builds a configuration whose data directory is a path inside
// a fresh temporary directory and does not exist yet.
//
// Not existing is the point rather than an oversight. It is what a fresh
// install looks like, and it is what makes "no file was written" a real
// assertion: nothing is there to begin with, so the scenarios that expect the
// key to be left alone can check the directory itself as well as the file.
func signingKeyConfig(t *testing.T, configured string) config.Config {
	t.Helper()

	cfg := config.Defaults()
	cfg.Data.Dir = filepath.Join(t.TempDir(), "data")
	cfg.Streaming.SigningKey = config.Secret(configured)
	return cfg
}

// signable reports what internal/streaming would say about key.
//
// It is the only assertion worth making about a key's value, and the only one
// that can be made without looking at it. Every scenario that ends in an
// in-memory key uses this rather than inspecting what came back: a key the
// server cannot sign with is the failure, and a key it can sign with is the
// guarantee.
func signable(key []byte) error {
	_, err := streaming.NewSigner(key, nil)
	return err
}

// stageKeyFile writes contents to path with mode, creating the data directory
// on the way.
//
// The explicit Chmod after the write is not redundant. os.WriteFile applies the
// process umask to the mode it is given, so a developer or a CI runner with a
// umask of 077 would turn the 0644 scenario 10 needs into the 0600 it is
// asserting is wrong — and the scenario would pass while testing nothing.
func stageKeyFile(t *testing.T, path, contents string, mode fs.FileMode) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), dataDirMode); err != nil {
		t.Fatalf("creating the data directory: %v", err)
	}
	if err := os.WriteFile(path, []byte(contents), mode); err != nil {
		t.Fatalf("staging the key file: %v", err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("setting the staged key file to %#o: %v", mode, err)
	}
}

// readKeyFile returns what is at path, failing the test if nothing is.
func readKeyFile(t *testing.T, path string) []byte {
	t.Helper()

	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the key file back: %v", err)
	}
	return stored
}

// keyFileMode returns the permission bits at path, failing the test if there is
// nothing there.
func keyFileMode(t *testing.T, path string) fs.FileMode {
	t.Helper()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("os.Stat(%s) = %v, want the key file to be there", path, err)
	}
	return info.Mode().Perm()
}

// TestResolveSigningKey covers how the server comes by the text it signs stream
// URLs with. See the file header for the scenario list and for why nothing here
// prints a key.
func TestResolveSigningKey(t *testing.T) {
	t.Parallel()

	t.Run("a configured key of usable length is returned unchanged and no file is written", func(t *testing.T) {
		// Attributes checked: that the returned bytes equal the configured text,
		// that nothing was logged, and that neither the key file nor the data
		// directory was created.
		t.Parallel()

		// An operator who supplies a key owns it. Reading the file would be
		// pointless and writing one would be worse — it would leave a second,
		// unused credential on disk for somebody to find later and wonder about.
		logger, logged := signingKeyLogger()
		cfg := signingKeyConfig(t, storedSigningKey)

		key := resolveSigningKey(t.Context(), logger, cfg)

		if !bytes.Equal(key, []byte(storedSigningKey)) {
			t.Errorf("resolveSigningKey() returned %d bytes, want the %d configured ones unchanged",
				len(key), len(storedSigningKey))
		}
		if got := logged.String(); got != "" {
			t.Errorf("the log is %s, want nothing: a usable configured key is not news", got)
		}
		if _, err := os.Stat(cfg.SigningKeyPath()); err == nil {
			t.Error("a key file was written behind a configured key; the operator's value is the key")
		}
		if _, err := os.Stat(cfg.Data.Dir); err == nil {
			t.Errorf("resolveSigningKey() created %s; it has nothing to put there", cfg.Data.Dir)
		}
	})

	t.Run("a configured key below the floor is returned as configured, warning, and no key is generated behind it", func(t *testing.T) {
		// Attributes checked: the warning text and its thumbnail clause, its bytes
		// and minimum attributes, the returned bytes, that no key file exists, and
		// that the configured value appears nowhere in the log.
		t.Parallel()

		// This is the load-bearing scenario of the whole change. Generating a key
		// behind a short configured one would make the deployment work while the
		// setting meant nothing, which is the same failure the floor exists to
		// prevent, one level up: an operator who believes their own value is in use
		// and is wrong has no way to discover it. So the short value is handed on
		// exactly as configured, internal/streaming refuses it, and playback and
		// new thumbnails stop until somebody reads this warning.
		logger, logged := signingKeyLogger()
		cfg := signingKeyConfig(t, shortStoredKey)

		key := resolveSigningKey(t.Context(), logger, cfg)

		if !bytes.Equal(key, []byte(shortStoredKey)) {
			t.Errorf("resolveSigningKey() returned %d bytes, want the %d configured ones: a short key "+
				"must reach internal/streaming and be refused there, not be replaced here",
				len(key), len(shortStoredKey))
		}

		// The lengths are the actionable part, and they are safe to report where
		// the key is not: they say what was configured and what it has to reach
		// without narrowing what it is.
		// The thumbnail clause is there because the same key also derives every
		// image id, and run withholds the thumbnailer below the floor for that
		// reason: an operator told only about playback would not know the
		// pictures stopped too, or why.
		wants := []string{
			"too short to sign with",
			"no new thumbnails will be generated",
			"bytes=" + strconv.Itoa(len(shortStoredKey)),
			"minimum=" + strconv.Itoa(streaming.MinSigningKeyBytes),
		}
		for _, want := range wants {
			if !strings.Contains(logged.String(), want) {
				t.Errorf("the log is %s, want it to mention %q", logged.String(), want)
			}
		}
		if strings.Contains(logged.String(), shortStoredKey) {
			t.Errorf("the log is %s, want it not to carry the configured signing key: this one is "+
				"weak enough that reading it is the whole attack", logged.String())
		}
		if _, err := os.Stat(cfg.SigningKeyPath()); err == nil {
			t.Error("a key file was generated behind a short configured key; the server would then be " +
				"signing with something the operator never chose and cannot see")
		}
	})

	t.Run("a configured key that is nothing but whitespace is treated as unset, and says so", func(t *testing.T) {
		// Attributes checked: that a key was generated and persisted, the warning
		// naming the value as whitespace only, and that the too-short warning was
		// not the one issued.
		t.Parallel()

		// The trim that measures every other configured value takes this one to
		// zero, so it reaches the generated path rather than the refusal — which
		// is right, because there is no key material in it to refuse. What would
		// be wrong is doing that silently: somebody wrote the setting, and a
		// secret store that injected an empty value produces exactly this. The
		// warning is the only thing standing between that and an operator who
		// believes their own key is in use.
		logger, logged := signingKeyLogger()
		cfg := signingKeyConfig(t, "   \t\n ")

		key := resolveSigningKey(t.Context(), logger, cfg)

		if err := signable(key); err != nil {
			t.Errorf("the key returned for a whitespace-only setting is unusable: %v", err)
		}
		if !strings.Contains(logged.String(), "whitespace only") {
			t.Errorf("the log is %s, want it to report that the configured key was whitespace only",
				logged.String())
		}
		if !strings.Contains(logged.String(), generatedKeyRecord) {
			t.Errorf("the log is %s, want it to record %q", logged.String(), generatedKeyRecord)
		}
		// A whitespace-only value is not a short key, and telling an operator it
		// is one sends them looking for characters they never typed.
		if strings.Contains(logged.String(), "too short to sign with") {
			t.Errorf("the log is %s, want no too-short warning: the value carries no key material at all",
				logged.String())
		}
	})

	t.Run("an unset key is generated, persisted with owner-only permissions, and logged once by path", func(t *testing.T) {
		// Attributes checked: the info record and its path attribute, the file's
		// permission bits, that the file holds what was returned, and that the
		// returned text base64-decodes to exactly signingKeyBytes bytes.
		t.Parallel()

		logger, logged := signingKeyLogger()
		cfg := signingKeyConfig(t, "")

		key := resolveSigningKey(t.Context(), logger, cfg)

		if !strings.Contains(logged.String(), generatedKeyRecord) {
			t.Errorf("the log is %s, want it to record %q", logged.String(), generatedKeyRecord)
		}
		// The path is there so that an operator who wants to back the key up, or
		// copy it into their own secret store, knows where to look without having
		// to know how the data directory is laid out.
		if !strings.Contains(logged.String(), cfg.SigningKeyPath()) {
			t.Errorf("the log is %s, want it to name %s", logged.String(), cfg.SigningKeyPath())
		}

		// Owner-only, exactly. The data directory is 0750 and lets a group in; the
		// key is a credential and must not be readable by whoever that group turns
		// out to be on the host.
		if got := keyFileMode(t, cfg.SigningKeyPath()); got != signingKeyFileMode {
			t.Errorf("the key file is mode %#o, want %#o", got, fs.FileMode(signingKeyFileMode))
		}
		if !bytes.Equal(readKeyFile(t, cfg.SigningKeyPath()), key) {
			t.Error("the key on disk is not the key that was returned; the next start would sign " +
				"with something this one does not")
		}

		// Decoded rather than measured, because the length alone would be satisfied
		// by 44 bytes of anything. This is the assertion that the 256 bits are
		// actually there.
		decoded, err := base64.StdEncoding.DecodeString(string(key))
		if err != nil {
			t.Fatalf("the generated key does not decode as standard base64: %v — the README tells an "+
				"operator to paste it into the setting, which derives the same HMAC key only if the "+
				"file is the same shape `openssl rand -base64 32` produces", err)
		}
		if len(decoded) != signingKeyBytes {
			t.Errorf("the generated key carries %d bytes of entropy, want %d", len(decoded), signingKeyBytes)
		}
	})

	t.Run("a generated key clears the floor internal/streaming refuses below", func(t *testing.T) {
		// Attributes checked: len(key) against streaming.MinSigningKeyBytes, and
		// the error from streaming.NewSigner, for one provisioned key and for a
		// sample of freshly generated ones.
		t.Parallel()

		// This is the drift guard between signingKeyBytes and
		// streaming.MinSigningKeyBytes, which are deliberately separate constants
		// counting different things, and it is also the regression test for a real
		// trap. NewSigner trims surrounding whitespace *before* it measures the key
		// against its floor, and six of the 256 byte values are whitespace — so a
		// generated key made of raw random bytes rather than their encoding would
		// begin or end in one roughly one time in twenty-two, trim to 31 bytes, and
		// be refused by the very floor it was generated to clear. That failure
		// would be intermittent and would happen at install time, which is the
		// worst combination available.
		//
		// A single sample would catch that regression less than five times in a
		// hundred, which is no guard at all. The loop below is what makes it a
		// certainty: at this many samples a raw-bytes implementation fails here
		// every time.
		logger, _ := signingKeyLogger()
		cfg := signingKeyConfig(t, "")

		provisioned := resolveSigningKey(t.Context(), logger, cfg)
		if len(provisioned) < streaming.MinSigningKeyBytes {
			t.Errorf("the provisioned key is %d bytes, below the %d-byte floor internal/streaming "+
				"refuses: the server generated a key it will not sign with",
				len(provisioned), streaming.MinSigningKeyBytes)
		}
		if err := signable(provisioned); err != nil {
			t.Errorf("streaming.NewSigner(the provisioned key) = %v, want a signer", err)
		}

		const samples = 256
		for i := range samples {
			key := generateSigningKey()
			if len(bytes.TrimSpace(key)) < streaming.MinSigningKeyBytes {
				t.Fatalf("generated key %d of %d trims to %d bytes, below the %d-byte floor",
					i, samples, len(bytes.TrimSpace(key)), streaming.MinSigningKeyBytes)
			}
			if err := signable(key); err != nil {
				t.Fatalf("streaming.NewSigner(generated key %d of %d) = %v, want a signer", i, samples, err)
			}
		}
	})

	t.Run("a persisted key is loaded on the next call rather than regenerated", func(t *testing.T) {
		// Attributes checked: byte equality between the two calls, and the number
		// of times the "generated" info record appears.
		t.Parallel()

		// A key regenerated on every start is not a persisted key: every restart
		// would invalidate every URL already handed out, which is the exact failure
		// persisting one is meant to remove.
		logger, logged := signingKeyLogger()
		cfg := signingKeyConfig(t, "")

		first := resolveSigningKey(t.Context(), logger, cfg)
		second := resolveSigningKey(t.Context(), logger, cfg)

		if !bytes.Equal(first, second) {
			t.Error("the second call returned a different key; a restart would invalidate every URL " +
				"already issued")
		}
		if got := strings.Count(logged.String(), generatedKeyRecord); got != 1 {
			t.Errorf("the log records %q %d times, want exactly 1: the second call loaded a key, "+
				"it did not create one", generatedKeyRecord, got)
		}
	})

	t.Run("surrounding whitespace in a persisted key is trimmed", func(t *testing.T) {
		// Attributes checked: that the returned bytes equal the trimmed file
		// contents, that no key was generated, and that the file was not rewritten.
		t.Parallel()

		// A file edited by hand ends in a newline, because that is what an editor
		// does. It has to be the same key as the one without, or an operator who
		// opened the file to look at it would find every issued URL dead
		// afterwards — and would have no way to connect the two events.
		logger, logged := signingKeyLogger()
		cfg := signingKeyConfig(t, "")
		hand := "  " + storedSigningKey + "\n"
		stageKeyFile(t, cfg.SigningKeyPath(), hand, signingKeyFileMode)

		key := resolveSigningKey(t.Context(), logger, cfg)

		if !bytes.Equal(key, []byte(storedSigningKey)) {
			t.Errorf("resolveSigningKey() returned %d bytes, want the %d the file holds once trimmed",
				len(key), len(storedSigningKey))
		}
		if strings.Contains(logged.String(), generatedKeyRecord) {
			t.Errorf("the log is %s, want no key generated: the file held a usable one", logged.String())
		}
		// Left as written, whitespace and all. Rewriting it trimmed would be a
		// write nobody asked for against a file holding a live credential.
		if got := readKeyFile(t, cfg.SigningKeyPath()); !bytes.Equal(got, []byte(hand)) {
			t.Errorf("the key file is %d bytes after the read, want the %d it was staged with",
				len(got), len(hand))
		}
	})

	t.Run("a key file that cannot be read leaves it untouched and signs with an in-memory key for this process", func(t *testing.T) {
		// Attributes checked: the warning text and its path attribute, that
		// streaming.NewSigner accepts the returned key, that nothing was generated,
		// and that the staged entry is still a directory afterwards.
		t.Parallel()

		// A directory standing where the key file should be, because it reaches this
		// branch on every supported platform without the test needing to be root — a
		// mode of 0000 would be ignored by a root CI runner, and the scenario would
		// silently become the ordinary first run.
		//
		// It is not the read that fails: openSigningKey stats what it opened and
		// answers errNotRegularFile before io.ReadAll is ever reached, which is why
		// the branch is broader than "could not be read" and covers a directory, a
		// device node and a pipe as well.
		//
		// What is being asserted is the judgement, not which of the two refused it:
		// a file that cannot be read may be a perfectly good key behind bad
		// ownership after a restore, so overwriting it would destroy a live secret
		// to work around a fault that a chown fixes.
		logger, logged := signingKeyLogger()
		cfg := signingKeyConfig(t, "")
		if err := os.MkdirAll(cfg.SigningKeyPath(), dataDirMode); err != nil {
			t.Fatalf("staging a directory at the key path: %v", err)
		}

		key := resolveSigningKey(t.Context(), logger, cfg)

		if !strings.Contains(logged.String(), "could not be read") {
			t.Errorf("the log is %s, want it to report a key it could not read", logged.String())
		}
		if !strings.Contains(logged.String(), cfg.SigningKeyPath()) {
			t.Errorf("the log is %s, want it to name %s", logged.String(), cfg.SigningKeyPath())
		}
		if strings.Contains(logged.String(), generatedKeyRecord) {
			t.Errorf("the log is %s, want no key persisted: what is at that path was left alone",
				logged.String())
		}
		// Playback still works for as long as this process lives, which is the
		// whole reason the failure degrades rather than exits.
		if err := signable(key); err != nil {
			t.Errorf("streaming.NewSigner(the in-memory key) = %v, want a signer: an unreadable file "+
				"must cost the household a restart's worth of URLs, not playback", err)
		}

		info, err := os.Stat(cfg.SigningKeyPath())
		if err != nil {
			t.Fatalf("os.Stat(%s) = %v, want the staged entry still there", cfg.SigningKeyPath(), err)
		}
		if !info.IsDir() {
			t.Error("the staged directory was replaced; an unreadable key must be left exactly as it is")
		}
	})

	t.Run("a key file too short to sign with is reported rather than overwritten", func(t *testing.T) {
		// Attributes checked: the warning text and its path, bytes and minimum
		// attributes; the file's contents and permission bits afterwards; and that
		// the returned key is a usable one the file does not hold.
		t.Parallel()

		// A file holding something too short was put there by a person, and
		// correcting it silently would throw away whatever they meant by it. The
		// warning says to delete the file to have one generated, which makes
		// replacing it a decision somebody takes rather than one the server takes
		// for them.
		logger, logged := signingKeyLogger()
		cfg := signingKeyConfig(t, "")
		stageKeyFile(t, cfg.SigningKeyPath(), shortStoredKey, signingKeyFileMode)

		key := resolveSigningKey(t.Context(), logger, cfg)

		wants := []string{
			"too short to sign with",
			cfg.SigningKeyPath(),
			"bytes=" + strconv.Itoa(len(shortStoredKey)),
			"minimum=" + strconv.Itoa(streaming.MinSigningKeyBytes),
		}
		for _, want := range wants {
			if !strings.Contains(logged.String(), want) {
				t.Errorf("the log is %s, want it to mention %q", logged.String(), want)
			}
		}

		if got := readKeyFile(t, cfg.SigningKeyPath()); !bytes.Equal(got, []byte(shortStoredKey)) {
			t.Errorf("the key file is %d bytes afterwards, want the %d it was staged with: a short "+
				"stored key is reported, never corrected", len(got), len(shortStoredKey))
		}
		if got := keyFileMode(t, cfg.SigningKeyPath()); got != signingKeyFileMode {
			t.Errorf("the key file is mode %#o afterwards, want the %#o it was staged with",
				got, fs.FileMode(signingKeyFileMode))
		}
		if bytes.Equal(key, []byte(shortStoredKey)) {
			t.Error("resolveSigningKey() returned the file's own contents, which internal/streaming " +
				"refuses; playback would stop rather than degrade to this process")
		}
		if err := signable(key); err != nil {
			t.Errorf("streaming.NewSigner(the in-memory key) = %v, want a signer", err)
		}
	})

	t.Run("an empty key file is treated as an absent one and replaced", func(t *testing.T) {
		t.Parallel()

		// Both spellings reach the same branch, because the stored value is trimmed
		// before it is measured. Neither is a key and neither ever was, so replacing
		// one destroys nothing — and writeSigningKey's rename is meant to rule the
		// first out entirely, which makes healing it what keeps a machine that
		// reached it some other way from needing a person.
		tests := []struct {
			name     string
			contents string
		}{
			{name: "a zero-length file", contents: ""},
			{name: "a file of nothing but whitespace", contents: " \n\t\n"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the info record, that the file now holds what
				// was returned, that streaming.NewSigner accepts it, and the file's
				// permission bits.
				t.Parallel()

				logger, logged := signingKeyLogger()
				cfg := signingKeyConfig(t, "")
				stageKeyFile(t, cfg.SigningKeyPath(), tc.contents, signingKeyFileMode)

				key := resolveSigningKey(t.Context(), logger, cfg)

				if !strings.Contains(logged.String(), generatedKeyRecord) {
					t.Errorf("the log is %s, want it to record %q", logged.String(), generatedKeyRecord)
				}
				if !bytes.Equal(readKeyFile(t, cfg.SigningKeyPath()), key) {
					t.Error("the file does not hold the key that was returned; the next start would " +
						"sign with something this one does not")
				}
				if err := signable(key); err != nil {
					t.Errorf("streaming.NewSigner(the replacement key) = %v, want a signer", err)
				}
				if got := keyFileMode(t, cfg.SigningKeyPath()); got != signingKeyFileMode {
					t.Errorf("the replacement key file is mode %#o, want %#o",
						got, fs.FileMode(signingKeyFileMode))
				}
			})
		}
	})

	t.Run("a key file readable beyond its owner is reported and tightened", func(t *testing.T) {
		// Attributes checked: the warning text and its mode attribute, the file's
		// permission bits afterwards, that its contents are unchanged, and that
		// those contents are what was returned.
		t.Parallel()

		// Reporting comes first and is the point. Repairing the mode in silence
		// would hide that the file has been sitting readable — possibly since the
		// install, possibly read already — behind a server that now looks correct.
		// Whoever reads this line is the only one who can judge whether the key
		// needs replacing, so the assertion is on the warning as much as on the
		// bits.
		const staged fs.FileMode = 0o644
		logger, logged := signingKeyLogger()
		cfg := signingKeyConfig(t, "")
		stageKeyFile(t, cfg.SigningKeyPath(), storedSigningKey, staged)

		key := resolveSigningKey(t.Context(), logger, cfg)

		if !strings.Contains(logged.String(), "readable beyond its owner") {
			t.Errorf("the log is %s, want it to report a key readable beyond its owner", logged.String())
		}
		// The mode as it was found, not as it will be: an operator needs to know
		// what the exposure was to decide whether the key is still theirs.
		if want := "mode=0644"; !strings.Contains(logged.String(), want) {
			t.Errorf("the log is %s, want it to carry %q", logged.String(), want)
		}
		if got := keyFileMode(t, cfg.SigningKeyPath()); got != signingKeyFileMode {
			t.Errorf("the key file is mode %#o afterwards, want %#o", got, fs.FileMode(signingKeyFileMode))
		}
		// Tightened, not rotated. Replacing the key would break every URL already
		// issued to fix a permission bit, and the decision to replace an exposed
		// key belongs to whoever read the warning.
		if got := readKeyFile(t, cfg.SigningKeyPath()); !bytes.Equal(got, []byte(storedSigningKey)) {
			t.Errorf("the key file is %d bytes afterwards, want the %d it was staged with",
				len(got), len(storedSigningKey))
		}
		if !bytes.Equal(key, []byte(storedSigningKey)) {
			t.Errorf("resolveSigningKey() returned %d bytes, want the %d the file holds",
				len(key), len(storedSigningKey))
		}
	})
}
