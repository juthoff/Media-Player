// Tests for auth.Service: the pairing flow that issues a device token, the
// checks that accept one back, and the admin credential beside it.
//
// Package auth_test, from outside the package. New, Start, Pending, Claim,
// Approve, List, Revoke, Device and Admin are the whole surface internal/api
// touches, and every scenario below is reachable through it — which is the point
// of asserting from out here: what is pinned is what a caller can be shown to
// get, not how it is assembled. The pieces underneath are unexported and are
// covered in codes_test.go, which says why it lives inside the package.
//
// Every scenario runs against a real, migrated SQLite index in a t.TempDir().
// The flow's safety properties are constraints — the unique index on the user
// code, the conditional write that consumes an attempt, the NULL token hash on a
// device that has been approved and has not polled — and a fake repository would
// assert that the fake returned what the test put in it. Two scenarios read the
// index back through a connection of their own, because "the row is gone" and
// "the row is refused" are different facts and only one of them is what the
// contract asks for.
//
// The clock is injected. Every expiry in this package is minted and checked
// against Options.Now, so an attempt is expired by advancing a variable rather
// than by sleeping through five minutes, and the boundary second is assertable
// rather than approximate.
//
// Scenarios:
//  1. New refuses a service it could not run and fills in what it may — checks,
//     per case: the returned error and that no Service came back with it, a
//     lifetime under a second and a fractional one among the refusals (issue
//     #692); for a lifetime of one second and of MaxLifetime, that New returns
//     a Service and no error; and, for the defaults, Session.PollInterval and
//     Session.ExpiresAt
//  2. a device pairs and its token authenticates — checks: Session.UserCode
//     against the contract's pattern, Session.DeviceCode, Session.ExpiresAt,
//     Session.PollInterval; Device.Name, Device.ID and a null Device.PairedAt on
//     approval; the token Claim returns and the non-null PairedAt with it; and
//     the Device.ID that token resolves to
//  3. a device polling before approval is told to keep polling — checks: that
//     Claim returns ErrPendingApproval, and Pending.ExpiresAt and
//     Pending.PollInterval alongside it
//  4. a token is collected exactly once — checks: the error from the second
//     Claim, and that the first token still authenticates afterwards
//  5. an expired attempt is unknown to both halves of the flow — checks:
//     Claim's and Approve's errors at the expiry second and past it, and that
//     both are the same error an unknown code gets
//  6. approving twice is refused rather than repeated — checks: the second
//     Approve's error, and that the first approval's device is unaffected
//  7. a code nobody issued is refused — checks: Approve's and Claim's errors,
//     and Pending's
//  8. a code typed the way a person types it still approves — checks: the
//     Device.ID returned for a lower-case, space-separated retyping
//  9. the two ceilings on open attempts refuse rather than evict, over three
//     scenarios — "the global cap refuses rather than evicts" checks the third
//     Start's error and that both earlier attempts are still approvable and
//     claimable; "one address's share of the ceiling is spent without closing
//     pairing for the house" checks the error of the Start past
//     MaxOpenAttemptsPerAddressGroup, that a sibling address in the same IPv6
//     /64 gets the same answer, that an address in another /64 still gets a
//     session while the household ceiling is unbounded, and that the attempts
//     already open are still approvable and claimable; "an unset per-address
//     share takes the documented default" checks that
//     DefaultMaxOpenAttemptsPerAddressGroup Starts from one address all return a
//     session, the error of the one past it, and that a second address still
//     returns a session
//  10. an expired attempt is deleted rather than merely refused — checks: the
//     rows in pairing_attempt after the clock passes an attempt's expiry and
//     another is opened
//  11. a credential that is not a device's is refused — checks: Device's error
//     for an empty token, an unknown one and a revoked one
//  12. an approved device's null token hash matches nothing — checks: Device's
//     error for the empty token and for an arbitrary one while exactly one
//     device row exists with no hash, and that List still reports that device
//  13. revoking reaches an approved device and the attempt waiting on it —
//     checks: Revoke's error for an unknown identifier, that a revoked token
//     stops authenticating, and that the attempt behind a revoked unclaimed
//     device is no longer claimable
//  14. List reports every device, newest first — checks: the order of
//     Device.ID, and that a device with a null PairedAt is among them
//  15. the admin token is checked, and refuses everything when unset — checks:
//     Admin's error for the configured token, a wrong one, an empty one, and
//     for all three against a service configured with no token at all
//  16. a device's last request is recorded at most once an interval — checks:
//     Device.LastSeenAt read back after a first call, an immediate second, and
//     one past the interval
//  17. a claim from an address the pairing was not started from is refused —
//     checks: Claim's error from a second address against ErrUnknownAttempt and
//     against ErrPendingApproval, the token and Device returned beside it, that
//     Pending still reports the attempt is not waiting, the token and Device.ID
//     a later claim from the starting address returns, and that that token
//     authenticates
//
// Issued pairings — TestServiceIssue, issue #362. The operator, holding the
// admin token, issues a pairing that is approved from the start and bound to no
// address, so a household whose shared /64 is full can still pair. Scenarios
// 18 to 23 are service_failures_test.go's, so the numbering resumes after them:
//  24. an operator issues a pairing while Start is refused on the same /64 —
//     checks: the fifth Start's error, Issued.DeviceCode against the contract's
//     pattern, Issued.ExpiresAt, Issued.Device.Name, ID and PairedAt, and that
//     List carries that device
//  25. issued pairings hold no slot under either cap — checks: that Start
//     returns a session after three Issues under a household ceiling of one,
//     and the error of the Start after it
//  26. the issued code is claimed from an address it was not issued from —
//     checks: the token Claim returns, Device.ID, Name and PairedAt beside it,
//     and the Device.ID that token resolves to
//  27. an issued code is collected exactly once — checks: the second Claim's
//     error and token, and that the first token still resolves afterwards
//  28. an issued code is unknown once its lifetime is over — checks, one second
//     before the expiry and at it: Claim's error
//
// Request names — TestServiceRequestNames, issue #672:
//  29. the name a pairing is opened under is the one its device carries, for
//     Start once approved and for Issue — checks: Issued.Device.Name for Issue,
//     and Device.Name on the device Claim returns for both, against a
//     StartRequest or IssueRequest whose DeviceName and Addr are unlike
//
// A clock stepped backwards — TestServiceClockBackwards, issue #674. An attempt
// is a miss once now lies before the second it was started, whatever lifetime
// it was started with, and keeps that lifetime whatever the service is later
// configured with:
//  30. a backward step past the start of a five-minute attempt makes it
//     unknown — checks, a minute after Start stepped back six: Pending's error
//     for an unapproved attempt and Claim's for an approved one
//  31. an attempt started under a longer lifetime keeps it across a restart
//     configured with a shorter one — checks, twenty minutes into an attempt
//     started for thirty, through a second Service over the same index
//     configured for five: Pending's error and Pending.ExpiresAt
//
// One cap on a pairing lifetime — TestMaxLifetime, issue #688:
//  32. the longest lifetime New accepts is the longest storage records —
//     checks: auth.MaxLifetime against storage.MaxPairingLifetime
//
// Out of scope:
//   - Which HTTP status each refusal becomes. internal/api decides that by
//     matching on these sentinels, and api/pairing_test.go asserts the mapping.
//   - The rate limit. It is per-address and therefore lives where the address
//     is, which is internal/api; the two caps on how many attempts may be open
//     at once are here, in scenario 9.
//   - How an address is grouped — that an IPv6 /64 is one group and an IPv4
//     address its own. Scenario 9 pins the wiring, that Start hands its addr
//     through unaltered and a sibling in the same block counts against the same
//     share; the grouping rule itself is internal/addrgroup's, tested there,
//     and storage's pairing_test.go, scenario 15, runs the address shapes
//     end to end through Open.
//   - Storage failing mid-flow, which needs a broken index rather than a
//     fixture and is therefore staged rather than driven: service_failures_test.go
//     covers it, scenarios 18 to 23, along with the two states — every generated
//     code colliding, and a tracker that has just restarted — no caller can put
//     this package into either. The sentinels storage reports on the way are
//     asserted in storage's own tests.
//   - Where the address in scenario 17 comes from. This package is handed one
//     and never reads a request, so what internal/api derives it from — the host
//     half of RemoteAddr, by way of clientAddr — is asserted there, in
//     ratelimit_test.go for the derivation and pairing_test.go for the threading.
package auth_test

import (
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	// The pure-Go SQLite driver, imported for its side effect: two scenarios
	// open a connection of their own to count rows the package's repositories
	// have no reason to expose a count of.
	_ "modernc.org/sqlite"

	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

const (
	// testAdminToken is what a service in these scenarios is configured with. A
	// fixed value, because it is configured rather than issued and is only ever
	// checked here.
	testAdminToken = "test-admin-token-of-a-reasonable-length"
	// testDeviceName is what a pairing device calls itself.
	testDeviceName = "Living room iPad"
	// testDeviceAddr is the address every pairing below is started from, and
	// therefore the one its claim has to present back. Documentation example
	// space (RFC 5737 TEST-NET-1), which routes nowhere, so no scenario can come
	// to depend on it being a real host.
	//
	// One constant rather than a literal per call, because the property Start and
	// Claim now share is that the two strings are equal: two spellings of the same
	// address would pass for the wrong reason, and a typo in one would look like
	// the refusal scenario 17 is about.
	testDeviceAddr = "192.0.2.10"
	// otherDeviceAddr is a second address, for the scenario that wants the two to
	// differ. TEST-NET-2, so the two cannot be confused at a glance in a failure
	// message.
	otherDeviceAddr = "198.51.100.7"
	// seenInterval is how stale a device's last-seen timestamp may get before it
	// is written again. Restated here because the package's own constant is
	// unexported and these scenarios assert from outside it — which is the point:
	// a throttle only the package knows about is not one a caller can be shown to
	// get.
	seenInterval = 5 * time.Minute
)

// contractUserCode is the pattern the contract puts on PairingApproval.userCode.
// A displayed code that did not match it would be one this server could not be
// given back.
var contractUserCode = regexp.MustCompile(`^[A-Za-z0-9 -]{8,32}$`)

// contractDeviceCode is the pattern the contract puts on PairingClaim.deviceCode.
var contractDeviceCode = regexp.MustCompile(`^[A-Za-z0-9_-]{22,256}$`)

// baseTime is when every scenario that cares about the clock starts. A whole
// second in UTC, because storage truncates what it stores to the second and an
// expectation carrying more precision would not compare equal to itself.
var baseTime = time.Date(2026, 3, 1, 20, 15, 0, 0, time.UTC)

// testClock is an injected clock a scenario moves by hand.
//
// Guarded by a mutex because Service reads it from whichever goroutine is
// serving a request, and one scenario claims from two at once.
type testClock struct {
	// mu guards at.
	mu sync.Mutex
	// at is the instant the clock currently reports.
	at time.Time
}

// newClock returns a clock reading baseTime.
func newClock() *testClock { return &testClock{at: baseTime} }

// now reports the current instant. It is what is passed as auth.Options.Now.
func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.at
}

// advance moves the clock by d: forward, or backward when d is negative, which
// is how a clock step is staged (#674).
func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.at = c.at.Add(d)
}

// discardLogger is a logger that records nothing. New requires one, and no
// scenario here is about what it says.
func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// openIndex opens a migrated, empty index in the test's own temporary directory
// and returns it with the path it lives at.
//
// The path is returned because two scenarios read the file back through a
// connection of their own. Cleanup is registered with t.Cleanup, since this
// helper returns long before the test does.
func openIndex(t *testing.T) (*storage.DB, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "index.db")
	db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("opening the index: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the index: %v", err)
		}
	})
	return db, path
}

// newService builds a Service over a fresh index, filling in whatever opts
// leaves unset: the index, a discarding logger and testAdminToken.
//
// It returns the service, the clock it reads and the path of the index, so a
// scenario can move time forward and, where it matters, look at the rows behind
// the answers.
func newService(t *testing.T, opts auth.Options) (*auth.Service, *testClock, string) {
	t.Helper()

	db, path := openIndex(t)
	clock := newClock()

	if opts.DB == nil {
		opts.DB = db
	}
	if opts.Logger == nil {
		opts.Logger = discardLogger()
	}
	if opts.AdminToken == "" {
		opts.AdminToken = testAdminToken
	}
	if opts.Now == nil {
		opts.Now = clock.now
	}

	service, err := auth.New(opts)
	if err != nil {
		t.Fatalf("auth.New() = %v, want a service", err)
	}
	return service, clock, path
}

// countRows returns how many rows a table holds, read through a connection of
// this test's own.
//
// It is how a scenario tells "the row was deleted" from "the row was refused",
// which the repositories deliberately give no way to ask: both look identical
// through the service, and only one of them is what the contract requires of an
// expired attempt.
func countRows(t *testing.T, path, table string) int {
	t.Helper()

	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("opening %s directly: %v", path, err)
	}
	defer db.Close()

	var count int
	if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil {
		t.Fatalf("counting %s: %v", table, err)
	}
	return count
}

// pair runs a whole pairing through service and returns the issued token and the
// device holding it. Most scenarios need a paired device rather than the pairing
// itself, and driving the real flow is what makes that device one the flow can
// actually produce.
//
// Start and Claim are given the same address, which is what an honest device
// does: the attempt is bound to the address that opened it, so a helper that
// varied them would fail every pairing it ran.
func pair(t *testing.T, service *auth.Service, name string) (string, string) {
	t.Helper()

	session, err := service.Start(t.Context(), auth.StartRequest{DeviceName: name, Addr: testDeviceAddr})
	if err != nil {
		t.Fatalf("Start() = %v, want a session", err)
	}
	if _, err := service.Approve(t.Context(), session.UserCode); err != nil {
		t.Fatalf("Approve() = %v, want the device it approved", err)
	}
	token, device, err := service.Claim(t.Context(), auth.ClaimRequest{DeviceCode: session.DeviceCode, Addr: testDeviceAddr})
	if err != nil {
		t.Fatalf("Claim() = %v, want a token", err)
	}
	return token, device.ID
}

// TestService checks the credential lifecycle end to end. See the file header
// for the scenario list.
func TestService(t *testing.T) {
	t.Parallel()

	t.Run("New refuses a service it could not run and fills in what it may", func(t *testing.T) {
		t.Parallel()

		db, _ := openIndex(t)

		refusals := []struct {
			name string
			opts auth.Options
			// want is the part of the message that has to name what is wrong, so an
			// operator reading a startup failure knows which setting to look at.
			want string
		}{
			{
				name: "no index, which every credential is stored in",
				opts: auth.Options{Logger: discardLogger()},
				want: "index",
			},
			{
				name: "no logger, which would silence every approval and revocation",
				opts: auth.Options{DB: db},
				want: "logger",
			},
			{
				name: "a lifetime past the cap, which stops being the short-lived thing the flow rests on",
				opts: auth.Options{DB: db, Logger: discardLogger(), Lifetime: auth.MaxLifetime + time.Second},
				want: "lifetime",
			},
			{
				name: "a negative lifetime, which would mint attempts that were never claimable",
				opts: auth.Options{DB: db, Logger: discardLogger(), Lifetime: -time.Minute},
				want: "lifetime",
			},
			// Issue #692: expires_at is stored to the second, so a lifetime under one
			// could mint an attempt that expires the second it is created, and a
			// fractional one would be truncated short of what was configured.
			{
				name: "a lifetime under a second, which could expire the attempt as it is opened",
				opts: auth.Options{DB: db, Logger: discardLogger(), Lifetime: 500 * time.Millisecond},
				want: "lifetime",
			},
			{
				name: "a lifetime that is not a whole number of seconds, which would be truncated short",
				opts: auth.Options{DB: db, Logger: discardLogger(), Lifetime: 1500 * time.Millisecond},
				want: "lifetime",
			},
			{
				name: "a negative poll interval, which a device would be told to wait",
				opts: auth.Options{DB: db, Logger: discardLogger(), PollInterval: -time.Second},
				want: "poll interval",
			},
		}

		for _, tc := range refusals {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the returned error and its message, and that no
				// Service came back with it.
				t.Parallel()

				service, err := auth.New(tc.opts)
				if err == nil {
					t.Fatal("New() = nil, want an error")
				}
				if service != nil {
					t.Error("New() returned a service alongside the error")
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Errorf("New() = %v, want the message to mention %q", err, tc.want)
				}
			})
		}

		t.Run("a whole-second lifetime at either end of the range is accepted", func(t *testing.T) {
			t.Parallel()

			accepted := []struct {
				// name says which end of the range the lifetime sits at.
				name string
				// lifetime is the Options.Lifetime New is handed.
				lifetime time.Duration
			}{
				{name: "one second, the smallest whole lifetime", lifetime: time.Second},
				{name: "MaxLifetime, the cap itself", lifetime: auth.MaxLifetime},
			}

			for _, tc := range accepted {
				t.Run(tc.name, func(t *testing.T) {
					// Attributes checked: the error New returns, and that a Service
					// came back with it.
					t.Parallel()

					service, err := auth.New(auth.Options{DB: db, Logger: discardLogger(), Lifetime: tc.lifetime})
					if err != nil {
						t.Fatalf("New() with a lifetime of %s = %v, want a service", tc.lifetime, err)
					}
					if service == nil {
						t.Errorf("New() with a lifetime of %s returned no service and no error", tc.lifetime)
					}
				})
			}
		})

		t.Run("an unset lifetime and poll interval take the documented defaults", func(t *testing.T) {
			// Attributes checked: Session.PollInterval and Session.ExpiresAt against
			// DefaultPollInterval and DefaultLifetime.
			t.Parallel()

			// The defaults are not decoration: the poll interval is reported to the
			// device and is what the rate limit is sized against, and the lifetime is
			// how long an unauthenticated route to a token stays open.
			service, _, _ := newService(t, auth.Options{})

			session, err := service.Start(t.Context(), auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
			if err != nil {
				t.Fatalf("Start() = %v, want a session", err)
			}
			if got, want := session.PollInterval, auth.DefaultPollInterval; got != want {
				t.Errorf("Session.PollInterval = %s, want %s", got, want)
			}
			if got, want := session.ExpiresAt, baseTime.Add(auth.DefaultLifetime); !got.Equal(want) {
				t.Errorf("Session.ExpiresAt = %s, want %s", got, want)
			}
		})

		t.Run("a negative attempt cap means unbounded, which is for tests", func(t *testing.T) {
			// Attributes checked: that DefaultMaxOpenAttempts+1 Starts in a row all
			// return a session, under both caps set negative.
			t.Parallel()

			// Both caps, because leaving either at its default would leave this
			// scenario passing on the default rather than on the unbounded value:
			// every Start below comes from one address, so a per-group cap left at
			// DefaultMaxOpenAttemptsPerAddressGroup would refuse the fifth.
			service, _, _ := newService(t, auth.Options{
				MaxOpenAttempts:                -1,
				MaxOpenAttemptsPerAddressGroup: -1,
			})

			// Past both defaults rather than merely past three, so an unbounded cap
			// that quietly fell back to either of them is a failure here rather
			// than a scenario that never reached the number it was about.
			for i := range auth.DefaultMaxOpenAttempts + 1 {
				if _, err := service.Start(t.Context(), auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr}); err != nil {
					t.Fatalf("Start() number %d = %v, want a session under unbounded caps — %d is "+
						"past DefaultMaxOpenAttempts (%d) and DefaultMaxOpenAttemptsPerAddressGroup "+
						"(%d), so either default still in force refuses it", i+1, err, i+1,
						auth.DefaultMaxOpenAttempts, auth.DefaultMaxOpenAttemptsPerAddressGroup)
				}
			}
		})
	})

	t.Run("a device pairs and its token authenticates", func(t *testing.T) {
		// Attributes checked: Session.UserCode, DeviceCode, ExpiresAt and
		// PollInterval; Device.Name, ID and PairedAt on approval and on the claim;
		// the token Claim returns; and the device that token resolves to.
		t.Parallel()

		const lifetime = 4 * time.Minute
		service, _, _ := newService(t, auth.Options{Lifetime: lifetime, PollInterval: 7 * time.Second})
		ctx := t.Context()

		session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}
		if !contractUserCode.MatchString(session.UserCode) {
			t.Errorf("Session.UserCode = %q, which the contract's userCode pattern refuses — the "+
				"code this server displays has to be one it will accept back", session.UserCode)
		}
		if !contractDeviceCode.MatchString(session.DeviceCode) {
			t.Errorf("Session.DeviceCode = %q, which the contract's deviceCode pattern refuses",
				session.DeviceCode)
		}
		if session.UserCode == session.DeviceCode {
			t.Error("Session.UserCode and Session.DeviceCode are the same value; the flow issues " +
				"two codes precisely so the string read aloud is not the string that mints the token")
		}
		if got, want := session.ExpiresAt, baseTime.Add(lifetime); !got.Equal(want) {
			t.Errorf("Session.ExpiresAt = %s, want %s — expiry is minted against this server's "+
				"clock and nothing else", got, want)
		}
		if got, want := session.PollInterval, 7*time.Second; got != want {
			t.Errorf("Session.PollInterval = %s, want %s", got, want)
		}

		approved, err := service.Approve(ctx, session.UserCode)
		if err != nil {
			t.Fatalf("Approve() = %v, want the device it approved", err)
		}
		if got, want := approved.Name, testDeviceName; got != want {
			t.Errorf("Device.Name = %q, want %q — it is the only thing an approver knows about "+
				"what they are letting in", got, want)
		}
		if approved.ID == "" {
			t.Error("Device.ID is empty; it is the identifier a mis-approval is revoked by")
		}
		// Null until the token is collected. Dating it at approval would make a
		// device that has not polled indistinguishable from one that really paired.
		if approved.PairedAt != nil {
			t.Errorf("Device.PairedAt = %s on approval, want nil until the token is collected",
				approved.PairedAt)
		}

		token, claimed, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: session.DeviceCode, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Claim() = %v, want a token", err)
		}
		if !contractDeviceCode.MatchString(token) {
			t.Errorf("the issued token is %q, which the contract's own bound on a credential of "+
				"this kind refuses", token)
		}
		if token == session.DeviceCode {
			t.Error("the issued token is the device code; the code is a one-time redemption and " +
				"the token is permanent, so reusing it would leave a spent code working for ever")
		}
		if got, want := claimed.ID, approved.ID; got != want {
			t.Errorf("Claim returned device %q, want %q — the approval is what mints the device "+
				"the token is issued to", got, want)
		}
		if claimed.PairedAt == nil {
			t.Error("Device.PairedAt is nil after the token was collected, so a paired device " +
				"reads as one still waiting")
		}

		resolved, err := service.Device(ctx, token)
		if err != nil {
			t.Fatalf("Device() = %v, want the device the token was issued to", err)
		}
		if got, want := resolved.ID, approved.ID; got != want {
			t.Errorf("Device() resolved to %q, want %q", got, want)
		}
	})

	t.Run("a device polling before approval is told to keep polling", func(t *testing.T) {
		// Attributes checked: Claim's error, and Pending.ExpiresAt and
		// Pending.PollInterval.
		t.Parallel()

		service, _, _ := newService(t, auth.Options{Lifetime: 3 * time.Minute})
		ctx := t.Context()

		session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}

		// Not a refusal. Answering this as one would end the device's polling loop
		// before the person at the other end could ever approve it.
		if _, _, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: session.DeviceCode, Addr: testDeviceAddr}); !errors.Is(err, auth.ErrPendingApproval) {
			t.Fatalf("Claim() before approval = %v, want ErrPendingApproval", err)
		}

		// Not address-bound either, before approval: the binding takes effect
		// where the token is handed over, so a claim from otherDeviceAddr gets
		// the identical pending answer rather than ErrUnknownAttempt.
		if _, _, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: session.DeviceCode, Addr: otherDeviceAddr}); !errors.Is(err, auth.ErrPendingApproval) {
			t.Fatalf("Claim() before approval from a different address = %v, want ErrPendingApproval", err)
		}

		pending, err := service.Pending(ctx, session.DeviceCode)
		if err != nil {
			t.Fatalf("Pending() = %v, want the attempt's deadline", err)
		}
		if got, want := pending.ExpiresAt, session.ExpiresAt; !got.Equal(want) {
			t.Errorf("Pending.ExpiresAt = %s, want %s — the deadline does not move because the "+
				"device polled", got, want)
		}
		if got, want := pending.PollInterval, session.PollInterval; got != want {
			t.Errorf("Pending.PollInterval = %s, want %s", got, want)
		}

		// An approved attempt is claimed rather than reported on, so it is not this
		// caller's business any more.
		if _, err := service.Approve(ctx, session.UserCode); err != nil {
			t.Fatalf("Approve() = %v, want the device it approved", err)
		}
		if _, err := service.Pending(ctx, session.DeviceCode); !errors.Is(err, auth.ErrUnknownAttempt) {
			t.Errorf("Pending() after approval = %v, want ErrUnknownAttempt", err)
		}
	})

	t.Run("a token is collected exactly once", func(t *testing.T) {
		// Attributes checked: the second Claim's error, and that the first token
		// still resolves to its device afterwards.
		t.Parallel()

		service, _, _ := newService(t, auth.Options{})
		ctx := t.Context()

		session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}
		if _, err := service.Approve(ctx, session.UserCode); err != nil {
			t.Fatalf("Approve() = %v, want the device it approved", err)
		}
		token, device, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: session.DeviceCode, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("the first Claim() = %v, want a token", err)
		}

		// The attempt is consumed by the write that succeeded. A second claim of a
		// code somebody else copied has to find nothing, and must not be told that
		// it was close.
		if _, _, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: session.DeviceCode, Addr: testDeviceAddr}); !errors.Is(err, auth.ErrUnknownAttempt) {
			t.Errorf("the second Claim() = %v, want ErrUnknownAttempt — the code is spent, and "+
				"a second token minted from it would be one nobody approved", err)
		}

		resolved, err := service.Device(ctx, token)
		if err != nil {
			t.Fatalf("Device() after the refused second claim = %v, want the paired device", err)
		}
		if got, want := resolved.ID, device.ID; got != want {
			t.Errorf("Device() resolved to %q, want %q — a refused second claim must not disturb "+
				"the credential the first one issued", got, want)
		}
	})

	t.Run("an expired attempt is unknown to both halves of the flow", func(t *testing.T) {
		t.Parallel()

		const lifetime = 5 * time.Minute

		t.Run("a claim at the expiry second is already too late", func(t *testing.T) {
			// Attributes checked: Claim's error one second before the expiry and at
			// the expiry second itself.
			t.Parallel()

			service, clock, _ := newService(t, auth.Options{Lifetime: lifetime})
			ctx := t.Context()

			session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
			if err != nil {
				t.Fatalf("Start() = %v, want a session", err)
			}
			if _, err := service.Approve(ctx, session.UserCode); err != nil {
				t.Fatalf("Approve() = %v, want the device it approved", err)
			}

			// One second short of the deadline the device was given. Still good, or
			// the deadline in the response was a lie.
			clock.advance(lifetime - time.Second)
			if _, _, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: session.DeviceCode, Addr: testDeviceAddr}); err != nil {
				t.Fatalf("Claim() one second before the expiry = %v, want a token", err)
			}
		})

		t.Run("a claim past the expiry is refused as an unknown code", func(t *testing.T) {
			// Attributes checked: Claim's error at the expiry second.
			t.Parallel()

			service, clock, _ := newService(t, auth.Options{Lifetime: lifetime})
			ctx := t.Context()

			session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
			if err != nil {
				t.Fatalf("Start() = %v, want a session", err)
			}
			if _, err := service.Approve(ctx, session.UserCode); err != nil {
				t.Fatalf("Approve() = %v, want the device it approved", err)
			}

			clock.advance(lifetime)
			if _, _, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: session.DeviceCode, Addr: testDeviceAddr}); !errors.Is(err, auth.ErrUnknownAttempt) {
				t.Errorf("Claim() at the expiry second = %v, want ErrUnknownAttempt — expired, "+
					"unknown and already claimed are one answer so that a wrong guess yields nothing", err)
			}
		})

		t.Run("an approval past the expiry is refused the same way", func(t *testing.T) {
			// Attributes checked: Approve's error past the expiry, and Claim's for the
			// same attempt afterwards.
			t.Parallel()

			service, clock, _ := newService(t, auth.Options{Lifetime: lifetime})
			ctx := t.Context()

			session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
			if err != nil {
				t.Fatalf("Start() = %v, want a session", err)
			}

			clock.advance(lifetime + time.Second)
			if _, err := service.Approve(ctx, session.UserCode); !errors.Is(err, auth.ErrUnknownAttempt) {
				t.Errorf("Approve() past the expiry = %v, want ErrUnknownAttempt — an attempt "+
					"nobody approved in time is an unauthenticated route to a token if it survives", err)
			}
			if _, _, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: session.DeviceCode, Addr: testDeviceAddr}); !errors.Is(err, auth.ErrUnknownAttempt) {
				t.Errorf("Claim() after the refused approval = %v, want ErrUnknownAttempt", err)
			}
		})
	})

	t.Run("approving twice is refused rather than repeated", func(t *testing.T) {
		// Attributes checked: the second Approve's error, and the Device.ID the
		// attempt is still bound to afterwards.
		t.Parallel()

		// The second approval is likelier to be a second device showing a colliding
		// code than the same person clicking twice, so it is refused rather than
		// treated as idempotent.
		service, _, _ := newService(t, auth.Options{})
		ctx := t.Context()

		session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}
		first, err := service.Approve(ctx, session.UserCode)
		if err != nil {
			t.Fatalf("the first Approve() = %v, want the device it approved", err)
		}

		if _, err := service.Approve(ctx, session.UserCode); !errors.Is(err, auth.ErrAlreadyResolved) {
			t.Errorf("the second Approve() = %v, want ErrAlreadyResolved — the caller is "+
				"authenticated and is being told about their own action rather than probing", err)
		}

		_, claimed, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: session.DeviceCode, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Claim() after the refused second approval = %v, want a token", err)
		}
		if got, want := claimed.ID, first.ID; got != want {
			t.Errorf("the claim issued a token to device %q, want %q — a refused second approval "+
				"must not have minted a second device", got, want)
		}
	})

	t.Run("a code nobody issued is refused", func(t *testing.T) {
		// Attributes checked: Approve's, Claim's and Pending's errors for codes
		// that name nothing.
		t.Parallel()

		service, _, _ := newService(t, auth.Options{})
		ctx := t.Context()

		if _, err := service.Approve(ctx, "ZZZZ-ZZZZ"); !errors.Is(err, auth.ErrUnknownAttempt) {
			t.Errorf("Approve() with an unissued code = %v, want ErrUnknownAttempt", err)
		}
		if _, err := service.Approve(ctx, ""); !errors.Is(err, auth.ErrUnknownAttempt) {
			t.Errorf("Approve(\"\") = %v, want ErrUnknownAttempt — an empty code must not match "+
				"an attempt, whatever hashing an empty string produces", err)
		}
		if _, _, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: "not-a-device-code", Addr: testDeviceAddr}); !errors.Is(
			err, auth.ErrUnknownAttempt) {
			t.Errorf("Claim() with an unissued code = %v, want ErrUnknownAttempt", err)
		}
		if _, err := service.Pending(ctx, ""); !errors.Is(err, auth.ErrUnknownAttempt) {
			t.Errorf("Pending(\"\") = %v, want ErrUnknownAttempt", err)
		}
	})

	t.Run("a code typed the way a person types it still approves", func(t *testing.T) {
		// Attributes checked: the Device.ID Approve returns for a retyped code.
		t.Parallel()

		// The person approving read the code off a screen across a room. Lower case
		// and spaces instead of hyphens is what they will type, and refusing it
		// would fail a pairing for a reason nobody could see.
		service, _, _ := newService(t, auth.Options{})
		ctx := t.Context()

		session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}

		retyped := strings.ToLower(strings.ReplaceAll(session.UserCode, "-", " "))
		if retyped == session.UserCode {
			t.Fatalf("the displayed code %q is unchanged by lower-casing and respacing, so this "+
				"scenario is asserting nothing", session.UserCode)
		}

		device, err := service.Approve(ctx, retyped)
		if err != nil {
			t.Fatalf("Approve(%q) = %v, want the device it approved", retyped, err)
		}
		if device.ID == "" {
			t.Error("Approve returned a device with no identifier")
		}
	})

	t.Run("the global cap refuses rather than evicts", func(t *testing.T) {
		// Attributes checked: the third Start's error, and that both earlier
		// attempts are still approvable and claimable afterwards.
		t.Parallel()

		// Evicting the oldest would let a flood push out the pairing a person is
		// standing in front of, which is the attack the cap exists to stop. So what
		// matters is not only that the third is refused but that the first two
		// survive intact.
		//
		// The per-address bound is switched off, and that is what keeps this
		// scenario about the household's ceiling: all three Starts come from
		// testDeviceAddr, so a per-address bound of two would refuse the third for
		// a reason this scenario is not about, through the same sentinel, and the
		// global count would never be the thing under test. The per-address bound
		// has its own scenario below.
		service, _, _ := newService(t, auth.Options{
			MaxOpenAttempts:                2,
			MaxOpenAttemptsPerAddressGroup: -1,
		})
		ctx := t.Context()

		first, err := service.Start(ctx, auth.StartRequest{DeviceName: "First device", Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("the first Start() = %v, want a session", err)
		}
		second, err := service.Start(ctx, auth.StartRequest{DeviceName: "Second device", Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("the second Start() = %v, want a session", err)
		}

		if _, err := service.Start(ctx, auth.StartRequest{DeviceName: "Third device", Addr: testDeviceAddr}); !errors.Is(
			err, auth.ErrTooManyAttempts) {
			t.Fatalf("the third Start() = %v, want ErrTooManyAttempts", err)
		}

		for _, session := range []struct {
			name    string
			session auth.Session
		}{
			{name: "First device", session: first},
			{name: "Second device", session: second},
		} {
			if _, err := service.Approve(ctx, session.session.UserCode); err != nil {
				t.Fatalf("Approve() for %s = %v, want the device it approved — the refused third "+
					"attempt must not have evicted it", session.name, err)
			}
			_, device, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: session.session.DeviceCode, Addr: testDeviceAddr})
			if err != nil {
				t.Fatalf("Claim() for %s = %v, want a token", session.name, err)
			}
			if got, want := device.Name, session.name; got != want {
				t.Errorf("the token went to a device called %q, want %q", got, want)
			}
		}
	})

	t.Run("one address's share of the ceiling is spent without closing pairing for the house", func(t *testing.T) {
		// Attributes checked: the error of the Start past
		// MaxOpenAttemptsPerAddressGroup from one address, that a Start from a
		// second address still returns a session, that a sibling address in the
		// same IPv6 /64 does not, and that the attempts already open are still
		// approvable and claimable.
		t.Parallel()

		// Issue #84. The household's own ceiling is not a defence on a LAN: one
		// machine holds every address in its /64 by SLAAC and needs nobody's
		// cooperation to open sixteen attempts, which would leave the rest of the
		// house unable to pair anything. What is asserted here is both halves —
		// that a caller past its own share is refused, and that the refusal
		// reaches nobody else.
		const (
			// Two addresses out of one /64, which is one caller's block however
			// many addresses it spends.
			flooder = "2001:db8:1::1"
			sibling = "2001:db8:1::2"
			// A different /64, which is a different household member.
			neighbour = "2001:db8:2::1"
		)
		service, _, _ := newService(t, auth.Options{
			MaxOpenAttempts:                -1,
			MaxOpenAttemptsPerAddressGroup: 2,
		})
		ctx := t.Context()

		first, err := service.Start(ctx, auth.StartRequest{DeviceName: "First device", Addr: flooder})
		if err != nil {
			t.Fatalf("the first Start() from %s = %v, want a session", flooder, err)
		}
		second, err := service.Start(ctx, auth.StartRequest{DeviceName: "Second device", Addr: flooder})
		if err != nil {
			t.Fatalf("the second Start() from %s = %v, want a session", flooder, err)
		}

		// The household ceiling is unbounded here, so nothing but the per-address
		// bound can produce this.
		if _, err := service.Start(ctx, auth.StartRequest{DeviceName: "Third device", Addr: flooder}); !errors.Is(
			err, auth.ErrTooManyAttempts) {
			t.Fatalf("the third Start() from %s = %v, want ErrTooManyAttempts — the household "+
				"ceiling is unbounded in this scenario, so only the address's own share can "+
				"refuse it", flooder, err)
		}
		// The whole point of grouping by /64 rather than by address: moving to
		// the next address in the same block buys nothing.
		if _, err := service.Start(ctx, auth.StartRequest{DeviceName: "Third device again", Addr: sibling}); !errors.Is(
			err, auth.ErrTooManyAttempts) {
			t.Fatalf("Start() from %s = %v, want ErrTooManyAttempts — %s is the same /64, and a "+
				"bound one host steps around by picking its next SLAAC address is not a bound",
				sibling, err, flooder)
		}

		// The half a global-only ceiling could not deliver.
		if _, err := service.Start(ctx, auth.StartRequest{DeviceName: "Kitchen tablet", Addr: neighbour}); err != nil {
			t.Fatalf("Start() from %s = %v, want a session — one caller spending its own share "+
				"must not close pairing for the rest of the house", neighbour, err)
		}

		// Refused rather than evicted, exactly as the household ceiling is: a
		// flood that pushed out the pairing somebody is standing in front of
		// would be the attack rather than the defence.
		for _, opened := range []struct {
			name    string
			session auth.Session
		}{
			{name: "First device", session: first},
			{name: "Second device", session: second},
		} {
			if _, err := service.Approve(ctx, opened.session.UserCode); err != nil {
				t.Fatalf("Approve() for %s = %v, want the device it approved — the refused Starts "+
					"must not have evicted it", opened.name, err)
			}
			if _, _, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: opened.session.DeviceCode, Addr: flooder}); err != nil {
				t.Fatalf("Claim() for %s = %v, want a token", opened.name, err)
			}
		}
	})

	t.Run("an unset per-address share takes the documented default", func(t *testing.T) {
		// Attributes checked: that DefaultMaxOpenAttemptsPerAddressGroup Starts
		// from one address all return a session, the error of the one past it, and
		// that a second address still returns a session.
		t.Parallel()

		// The default is what a deployment actually runs with, and it is the
		// number every other scenario in this package now has to keep clear of:
		// four is far below DefaultMaxOpenAttempts, which is the property that
		// stops one host reaching the household ceiling on its own.
		service, _, _ := newService(t, auth.Options{})
		ctx := t.Context()

		for i := range auth.DefaultMaxOpenAttemptsPerAddressGroup {
			if _, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr}); err != nil {
				t.Fatalf("Start() number %d of %d = %v, want a session — a household pairs a "+
					"television, a phone and a tablet from one segment close together, and the "+
					"default has to leave room for that", i+1, auth.DefaultMaxOpenAttemptsPerAddressGroup, err)
			}
		}

		if _, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr}); !errors.Is(
			err, auth.ErrTooManyAttempts) {
			t.Errorf("Start() number %d from one address = %v, want ErrTooManyAttempts — the "+
				"default share is %d and the household ceiling is %d, so this is the address's "+
				"own bound and not the household's",
				auth.DefaultMaxOpenAttemptsPerAddressGroup+1, err,
				auth.DefaultMaxOpenAttemptsPerAddressGroup, auth.DefaultMaxOpenAttempts)
		}
		if _, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: otherDeviceAddr}); err != nil {
			t.Errorf("Start() from %s = %v, want a session — %d of the household's %d slots are "+
				"taken, so nothing here should refuse a second address",
				otherDeviceAddr, err, auth.DefaultMaxOpenAttemptsPerAddressGroup,
				auth.DefaultMaxOpenAttempts)
		}
	})

	t.Run("an expired attempt is deleted rather than merely refused", func(t *testing.T) {
		// Attributes checked: the rows in pairing_attempt after the clock passes an
		// attempt's expiry and another attempt is opened.
		t.Parallel()

		// Refusing an expired attempt at read time would leave its row — and with it
		// its user code — held against the uniqueness rule for ever, and would let
		// the global cap fill up with pairings nobody is waiting on. The count is
		// the only way to tell the two designs apart.
		const lifetime = 5 * time.Minute
		service, clock, path := newService(t, auth.Options{Lifetime: lifetime})
		ctx := t.Context()

		if _, err := service.Start(ctx, auth.StartRequest{DeviceName: "Abandoned device", Addr: testDeviceAddr}); err != nil {
			t.Fatalf("the first Start() = %v, want a session", err)
		}
		if got, want := countRows(t, path, "pairing_attempt"), 1; got != want {
			t.Fatalf("pairing_attempt holds %d rows after one Start, want %d", got, want)
		}

		clock.advance(lifetime + time.Second)
		if _, err := service.Start(ctx, auth.StartRequest{DeviceName: "Later device", Addr: testDeviceAddr}); err != nil {
			t.Fatalf("the second Start() = %v, want a session", err)
		}

		if got, want := countRows(t, path, "pairing_attempt"), 1; got != want {
			t.Errorf("pairing_attempt holds %d rows, want %d — the expired attempt was refused "+
				"rather than purged, so its user code stays taken and the cap stays spent", got, want)
		}
	})

	t.Run("a credential that is not a device's is refused", func(t *testing.T) {
		// Attributes checked: Device's error for an empty token, an unknown one and
		// a revoked one.
		t.Parallel()

		service, _, _ := newService(t, auth.Options{})
		ctx := t.Context()

		token, id := pair(t, service, testDeviceName)

		if _, err := service.Device(ctx, ""); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("Device(\"\") = %v, want ErrUnauthenticated", err)
		}
		if _, err := service.Device(ctx, "not-a-token"); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("Device() with an unknown token = %v, want ErrUnauthenticated", err)
		}

		if err := service.Revoke(ctx, id); err != nil {
			t.Fatalf("Revoke() = %v, want nil", err)
		}
		// The whole point of revocation: the next request that presents it is
		// refused, without the device being told which of the four reasons it was.
		if _, err := service.Device(ctx, token); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("Device() with a revoked token = %v, want ErrUnauthenticated", err)
		}
	})

	t.Run("an approved device's null token hash matches nothing", func(t *testing.T) {
		// Attributes checked: Device's error for the empty token and for an
		// arbitrary one while the only device row has no hash, and that List still
		// reports that device.
		t.Parallel()

		// This is the one that matters. A device approved and not yet claimed has a
		// NULL token_hash, and a lookup that compared a presented value against NULL
		// the wrong way — or that treated "no rows" as "matched the empty one" —
		// would hand that device's identity to anyone sending an empty header.
		service, _, _ := newService(t, auth.Options{})
		ctx := t.Context()

		session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}
		approved, err := service.Approve(ctx, session.UserCode)
		if err != nil {
			t.Fatalf("Approve() = %v, want the device it approved", err)
		}

		for _, presented := range []string{"", " ", "null", "NULL"} {
			if _, err := service.Device(ctx, presented); !errors.Is(err, auth.ErrUnauthenticated) {
				t.Errorf("Device(%q) = %v, want ErrUnauthenticated — a device that has been "+
					"approved and has not collected its token holds no credential yet", presented, err)
			}
		}

		// The refusals above have to be because the hash is null rather than
		// because there is no device at all, or the scenario asserts nothing.
		devices, err := service.List(ctx)
		if err != nil {
			t.Fatalf("List() = %v, want the approved device", err)
		}
		if len(devices) != 1 || devices[0].ID != approved.ID {
			t.Fatalf("List() = %v, want exactly the approved device %q", devices, approved.ID)
		}
		if devices[0].PairedAt != nil {
			t.Errorf("Device.PairedAt = %s, want nil for a device that has not claimed",
				devices[0].PairedAt)
		}
	})

	t.Run("revoking reaches an approved device and the attempt waiting on it", func(t *testing.T) {
		// Attributes checked: Revoke's error for an unknown identifier, and Claim's
		// error for the attempt behind a revoked but unclaimed device.
		t.Parallel()

		service, _, _ := newService(t, auth.Options{})
		ctx := t.Context()

		if err := service.Revoke(ctx, "dv_nosuchdevice"); !errors.Is(err, auth.ErrUnknownDevice) {
			t.Errorf("Revoke() with an unknown identifier = %v, want ErrUnknownDevice — reporting "+
				"success would tell an operator that a device they still want gone has been dealt with", err)
		}

		session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}
		approved, err := service.Approve(ctx, session.UserCode)
		if err != nil {
			t.Fatalf("Approve() = %v, want the device it approved", err)
		}

		// Undoing a mis-approval before the device it approved ever polls. An undo
		// that left the attempt claimable would undo nothing.
		if err := service.Revoke(ctx, approved.ID); err != nil {
			t.Fatalf("Revoke() on an approved, unclaimed device = %v, want nil", err)
		}
		if _, _, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: session.DeviceCode, Addr: testDeviceAddr}); !errors.Is(err, auth.ErrUnknownAttempt) {
			t.Errorf("Claim() after the approval was revoked = %v, want ErrUnknownAttempt — the "+
				"attempt has to go with the device, or the undo left a token still collectable", err)
		}
	})

	t.Run("List reports every device, newest first", func(t *testing.T) {
		// Attributes checked: the order of Device.ID, and the presence of a device
		// with a null PairedAt.
		t.Parallel()

		service, clock, _ := newService(t, auth.Options{})
		ctx := t.Context()

		// A second apart, because the index stores timestamps to the second and two
		// devices minted in the same second have no order to assert.
		_, oldest := pair(t, service, "Oldest device")
		clock.advance(time.Second)
		_, middle := pair(t, service, "Middle device")
		clock.advance(time.Second)

		session, err := service.Start(ctx, auth.StartRequest{DeviceName: "Approved but unclaimed", Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}
		newest, err := service.Approve(ctx, session.UserCode)
		if err != nil {
			t.Fatalf("Approve() = %v, want the device it approved", err)
		}

		devices, err := service.List(ctx)
		if err != nil {
			t.Fatalf("List() = %v, want three devices", err)
		}

		var ids []string
		for _, device := range devices {
			ids = append(ids, device.ID)
		}
		want := []string{newest.ID, middle, oldest}
		if len(ids) != len(want) {
			t.Fatalf("List() returned %d devices, want %d", len(ids), len(want))
		}
		for i := range want {
			if ids[i] != want[i] {
				t.Errorf("List()[%d] = %q, want %q — newest first, including the row an operator "+
					"is looking for after a mis-approval", i, ids[i], want[i])
			}
		}
		if devices[0].PairedAt != nil {
			t.Error("the approved but unclaimed device reports a PairedAt, so an operator cannot " +
				"tell it from one that really paired")
		}
	})

	t.Run("the admin token is checked, and refuses everything when unset", func(t *testing.T) {
		t.Parallel()

		t.Run("a configured token is accepted and nothing else is", func(t *testing.T) {
			// Attributes checked: Admin's error for the configured token, for a wrong
			// one and for an empty one.
			t.Parallel()

			service, _, _ := newService(t, auth.Options{AdminToken: testAdminToken})

			if err := service.Admin(testAdminToken); err != nil {
				t.Errorf("Admin() with the configured token = %v, want nil", err)
			}
			for _, presented := range []string{"", "wrong", testAdminToken + "x", testAdminToken[:10]} {
				if err := service.Admin(presented); !errors.Is(err, auth.ErrUnauthenticated) {
					t.Errorf("Admin(%q) = %v, want ErrUnauthenticated", presented, err)
				}
			}
		})

		t.Run("no configured token refuses every request, the empty one included", func(t *testing.T) {
			// Attributes checked: Admin's error for an empty presented token and for a
			// non-empty one, against a service configured with none.
			t.Parallel()

			// The fail-closed half of New's decision to start without one. An empty
			// configured value compared against an empty presented one would be
			// satisfied by any request at all carrying a bearer header the server
			// never looks at closely — which is the whole administration surface,
			// including the operation that approves a pairing.
			//
			// Built through auth.New directly, because newService fills an unset
			// token in with testAdminToken and this scenario is about the one
			// deployment that has none.
			db, _ := openIndex(t)
			blank, err := auth.New(auth.Options{DB: db, Logger: discardLogger()})
			if err != nil {
				t.Fatalf("auth.New() with no admin token = %v, want a service — the add-on "+
					"supervisor restarts a container that exits, so a missing variable must not "+
					"become a restart loop", err)
			}

			for _, presented := range []string{"", " ", "anything", testAdminToken} {
				if err := blank.Admin(presented); !errors.Is(err, auth.ErrNoAdminToken) {
					t.Errorf("Admin(%q) against an unconfigured service = %v, want ErrNoAdminToken",
						presented, err)
				}
			}
		})
	})

	t.Run("a device's last request is recorded at most once an interval", func(t *testing.T) {
		// Attributes checked: Device.LastSeenAt read back after a first call, an
		// immediate second, and one past the interval.
		t.Parallel()

		// The index has a single writer connection and a scan can hold it, so a
		// write per authenticated request would put every page load behind whatever
		// the scanner is doing. Five minutes of staleness is what that buys, and the
		// field's purpose — spotting a device that has gone quiet for days — pays it
		// easily.
		service, clock, _ := newService(t, auth.Options{})
		ctx := t.Context()

		token, id := pair(t, service, testDeviceName)

		// lastSeen reads the stored timestamp back through List, which is the only
		// place it is visible; Device returns the row as it stood before its own
		// write.
		lastSeen := func() *time.Time {
			t.Helper()

			devices, err := service.List(ctx)
			if err != nil {
				t.Fatalf("List() = %v, want the paired device", err)
			}
			for _, device := range devices {
				if device.ID == id {
					return device.LastSeenAt
				}
			}
			t.Fatalf("List() no longer holds device %q", id)
			return nil
		}

		if got := lastSeen(); got != nil {
			t.Errorf("Device.LastSeenAt = %s before the device made a request, want nil", got)
		}

		if _, err := service.Device(ctx, token); err != nil {
			t.Fatalf("the first Device() = %v, want the paired device", err)
		}
		first := lastSeen()
		if first == nil {
			t.Fatal("Device.LastSeenAt is still nil after the device's first authenticated " +
				"request; an operator has no way to tell which device went quiet")
		}
		if !first.Equal(baseTime) {
			t.Errorf("Device.LastSeenAt = %s, want %s — the timestamp is this server's clock", first, baseTime)
		}

		clock.advance(seenInterval - time.Second)
		if _, err := service.Device(ctx, token); err != nil {
			t.Fatalf("the second Device() = %v, want the paired device", err)
		}
		second := lastSeen()
		if second == nil || !second.Equal(*first) {
			t.Errorf("Device.LastSeenAt = %s after a request one second inside the interval, "+
				"want it unchanged at %s — a write per request is what the throttle exists to avoid",
				second, first)
		}

		clock.advance(2 * time.Second)
		if _, err := service.Device(ctx, token); err != nil {
			t.Fatalf("the third Device() = %v, want the paired device", err)
		}
		third, want := lastSeen(), baseTime.Add(seenInterval+time.Second)
		if third == nil || !third.Equal(want) {
			t.Errorf("Device.LastSeenAt = %s after a request past the interval, want %s — the "+
				"timestamp is throttled, not frozen", third, want)
		}
	})

	t.Run("a claim from an address the pairing was not started from is refused", func(t *testing.T) {
		// Attributes checked: Claim's error from the second address against
		// ErrUnknownAttempt and ErrPendingApproval, the token and Device beside it,
		// Pending's error afterwards, the token and Device.ID a claim from the
		// starting address then returns, and that that token authenticates.
		t.Parallel()

		// The replay window issue #83 closes. The device code is in the clear exactly
		// once, in the response Start's caller writes, over the plain HTTP LAN ADR
		// 0006 accepts. Whoever captures it can wait for the household to approve and
		// claim first; the real device then gets the same 404 an expired attempt
		// gets, follows the contract's advice and pairs again, and the theft is
		// indistinguishable from a glitch. Requiring the claim to come from the
		// address that opened the attempt is what makes the captured code worth
		// nothing anywhere else.
		//
		// The cost is stated and accepted rather than worked around: a device that
		// changes address between Start and Claim — WiFi to Ethernet, a lease
		// renewal — has to start again. That is the rarer and cheaper failure.
		service, _, _ := newService(t, auth.Options{})
		ctx := t.Context()

		session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}
		approved, err := service.Approve(ctx, session.UserCode)
		if err != nil {
			t.Fatalf("Approve() = %v, want the device it approved", err)
		}

		token, device, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: session.DeviceCode, Addr: otherDeviceAddr})

		if !errors.Is(err, auth.ErrUnknownAttempt) {
			t.Fatalf("Claim() from %q of an attempt started at %q = %v, want ErrUnknownAttempt — "+
				"a wrong address is folded in with unknown, expired and already claimed so that "+
				"a captured code answers the same nothing however it is presented",
				otherDeviceAddr, testDeviceAddr, err)
		}
		// ErrPendingApproval is the one answer that would still be worth something to
		// whoever holds the code: it says an attempt under it is real and live.
		if errors.Is(err, auth.ErrPendingApproval) {
			t.Errorf("Claim() from the wrong address = %v, want it not to answer "+
				"ErrPendingApproval — that would confirm the code names a live attempt, and "+
				"would also tell the caller to keep polling until it expired", err)
		}
		if token != "" {
			t.Errorf("Claim() returned the token %q alongside %v, want none", token, err)
		}
		if device != (library.Device{}) {
			t.Errorf("Claim() returned %+v alongside %v, want the zero Device", device, err)
		}
		// Pending is the other half of the same answer. An approved attempt is
		// claimed rather than reported on, so the refused claim must not have made it
		// visible here either — a caller told to wait would learn that the code is
		// live by a second route.
		if _, err := service.Pending(ctx, session.DeviceCode); !errors.Is(err, auth.ErrUnknownAttempt) {
			t.Errorf("Pending() after the refused claim = %v, want ErrUnknownAttempt", err)
		}

		// The refusal consumed nothing, so the device that actually started the
		// pairing still completes it. Without this the scenario would pass equally
		// against a Claim that had simply stopped working.
		realToken, claimed, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: session.DeviceCode, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Claim() from the address the pairing was started at = %v, want a token — "+
				"a refusal that spent the attempt would leave the household re-pairing anyway, "+
				"which is most of what the captured code was worth", err)
		}
		if got, want := claimed.ID, approved.ID; got != want {
			t.Errorf("Claim returned device %q, want %q", got, want)
		}
		if realToken == "" {
			t.Fatal("Claim() returned an empty token for the device that started the pairing")
		}
		resolved, err := service.Device(ctx, realToken)
		if err != nil {
			t.Fatalf("Device() = %v, want the device the surviving claim paired", err)
		}
		if got, want := resolved.ID, approved.ID; got != want {
			t.Errorf("Device() resolved to %q, want %q", got, want)
		}
	})
}

// issuedDeviceName is what the operator names a device they issue a pairing
// for. Different from testDeviceName, so a device minted by Start can never be
// mistaken for the issued one in a failure message.
const issuedDeviceName = "Hallway display"

// TestServiceIssue checks the pairing an operator issues around both caps on
// open attempts. See the file header, scenarios 24 to 28.
func TestServiceIssue(t *testing.T) {
	t.Parallel()

	t.Run("an operator issues a pairing while Start is refused on the same /64", func(t *testing.T) {
		// Attributes checked: the fifth Start's error, Issued.DeviceCode,
		// ExpiresAt, Device.Name, Device.ID and Device.PairedAt, and the IDs List
		// returns.
		t.Parallel()

		// The household #362 is about: every device shares one delegated /64, and
		// four attempts from it — a flooding host's, or simply four devices'
		// — spend DefaultMaxOpenAttemptsPerAddressGroup for all of them. Defaults
		// throughout, because that is the deployment the residual exists in.
		service, _, _ := newService(t, auth.Options{})
		ctx := t.Context()

		for _, addr := range []string{"2001:db8:1::a1", "2001:db8:1::a2", "2001:db8:1::a3", "2001:db8:1::a4"} {
			if _, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: addr}); err != nil {
				t.Fatalf("Start() from %s = %v, want a session", addr, err)
			}
		}
		if _, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: "2001:db8:1::b"}); !errors.Is(err, auth.ErrTooManyAttempts) {
			t.Fatalf("Start() from a fifth address in the /64 = %v, want ErrTooManyAttempts — the "+
				"scenario needs the group's share spent", err)
		}

		issued, err := service.Issue(ctx, auth.IssueRequest{DeviceName: issuedDeviceName, Addr: "2001:db8:1::c"})
		if err != nil {
			t.Fatalf("Issue() from inside the full /64 = %v, want a pairing — the operator's path "+
				"is the one neither cap applies to", err)
		}
		if !contractDeviceCode.MatchString(issued.DeviceCode) {
			t.Errorf("Issued.DeviceCode = %q, which the contract's deviceCode pattern refuses — "+
				"claimPairing would turn it away at the edge", issued.DeviceCode)
		}
		// The same lifetime an ordinary attempt gets. An issued code is a bearer
		// capability until it is claimed, which makes its expiry the main thing
		// bounding what a copy of it is worth.
		if got, want := issued.ExpiresAt, baseTime.Add(auth.DefaultLifetime); !got.Equal(want) {
			t.Errorf("Issued.ExpiresAt = %s, want %s", got, want)
		}
		if got, want := issued.Device.Name, issuedDeviceName; got != want {
			t.Errorf("Issued.Device.Name = %q, want %q", got, want)
		}
		if issued.Device.ID == "" {
			t.Error("Issued.Device.ID is empty; it is how the operator revokes a code they " +
				"handed to the wrong device")
		}
		if issued.Device.PairedAt != nil {
			t.Errorf("Issued.Device.PairedAt = %s, want nil until the code is claimed",
				issued.Device.PairedAt)
		}

		devices, err := service.List(ctx)
		if err != nil {
			t.Fatalf("List() = %v, want the issued device among the rest", err)
		}
		var listed bool
		for _, device := range devices {
			if device.ID == issued.Device.ID {
				listed = true
			}
		}
		if !listed {
			t.Errorf("List() = %v, want it to carry the issued device %q", devices, issued.Device.ID)
		}
	})

	t.Run("issued pairings hold no slot under either cap", func(t *testing.T) {
		// Attributes checked: that Start returns a session after three Issues
		// under a household ceiling of one, and the error of the Start after it.
		t.Parallel()

		// A ceiling of one, so a single issued pairing that counted would close
		// ordinary pairing outright.
		service, _, _ := newService(t, auth.Options{
			MaxOpenAttempts:                1,
			MaxOpenAttemptsPerAddressGroup: 1,
		})
		ctx := t.Context()

		for i := range 3 {
			if _, err := service.Issue(ctx, auth.IssueRequest{DeviceName: issuedDeviceName, Addr: testDeviceAddr}); err != nil {
				t.Fatalf("Issue() number %d = %v, want a pairing — issuance has no cap", i+1, err)
			}
		}
		if _, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr}); err != nil {
			t.Fatalf("Start() after three issued pairings = %v, want a session — an issued "+
				"pairing that counted would spend the household's allowance on the operator's "+
				"behalf", err)
		}
		// The control: the ceiling is still one for ordinary attempts.
		if _, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: otherDeviceAddr}); !errors.Is(err, auth.ErrTooManyAttempts) {
			t.Errorf("a second Start() under a ceiling of one = %v, want ErrTooManyAttempts", err)
		}
	})

	t.Run("the issued code is claimed from an address it was not issued from", func(t *testing.T) {
		// Attributes checked: the token Claim returns, Device.ID, Name and
		// PairedAt, and the Device.ID that token resolves to.
		t.Parallel()

		// The operator issues from their own machine and hands the code to the
		// new device, which claims from wherever it is. Binding the claim to the
		// issuer's address, as #83 binds an ordinary one, would make the code
		// unusable by the one device it is for.
		service, _, _ := newService(t, auth.Options{})
		ctx := t.Context()

		issued, err := service.Issue(ctx, auth.IssueRequest{DeviceName: issuedDeviceName, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Issue() = %v, want a pairing", err)
		}

		token, device, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: issued.DeviceCode, Addr: otherDeviceAddr})
		if err != nil {
			t.Fatalf("Claim() of an issued code from %s = %v, want a token", otherDeviceAddr, err)
		}
		if token == "" {
			t.Fatal("Claim() returned an empty token")
		}
		if got, want := device.ID, issued.Device.ID; got != want {
			t.Errorf("Claim returned device %q, want %q — the issued device is the one the token "+
				"goes to", got, want)
		}
		if got, want := device.Name, issuedDeviceName; got != want {
			t.Errorf("Device.Name = %q, want %q", got, want)
		}
		if device.PairedAt == nil {
			t.Error("Device.PairedAt is nil after the token was collected")
		}

		resolved, err := service.Device(ctx, token)
		if err != nil {
			t.Fatalf("Device() = %v, want the device the issued code paired", err)
		}
		if got, want := resolved.ID, issued.Device.ID; got != want {
			t.Errorf("Device() resolved to %q, want %q", got, want)
		}
	})

	t.Run("an issued code is collected exactly once", func(t *testing.T) {
		// Attributes checked: the second Claim's error and token, and the Device.ID
		// the first token resolves to afterwards.
		t.Parallel()

		// Bound to no address, the code's single use is most of what limits a
		// copy of it: whoever claims second gets nothing, and gets the same
		// nothing an unknown code gets.
		service, _, _ := newService(t, auth.Options{})
		ctx := t.Context()

		issued, err := service.Issue(ctx, auth.IssueRequest{DeviceName: issuedDeviceName, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Issue() = %v, want a pairing", err)
		}
		token, _, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: issued.DeviceCode, Addr: otherDeviceAddr})
		if err != nil {
			t.Fatalf("the first Claim() = %v, want a token", err)
		}

		second, _, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: issued.DeviceCode, Addr: testDeviceAddr})
		if !errors.Is(err, auth.ErrUnknownAttempt) {
			t.Errorf("the second Claim() of an issued code = %v, want ErrUnknownAttempt", err)
		}
		if second != "" {
			t.Errorf("the second Claim() returned the token %q, want none", second)
		}

		resolved, err := service.Device(ctx, token)
		if err != nil {
			t.Fatalf("Device() after the refused second claim = %v, want the paired device", err)
		}
		if got, want := resolved.ID, issued.Device.ID; got != want {
			t.Errorf("Device() resolved to %q, want %q", got, want)
		}
	})

	t.Run("an issued code is unknown once its lifetime is over", func(t *testing.T) {
		t.Parallel()

		const lifetime = 5 * time.Minute

		tests := []struct {
			name string
			// elapsed is how far the clock moves between Issue and Claim.
			elapsed time.Duration
			// wantErr is the error Claim answers, nil for a token.
			wantErr error
		}{
			{name: "one second before the expiry", elapsed: lifetime - time.Second},
			{name: "at the expiry second", elapsed: lifetime, wantErr: auth.ErrUnknownAttempt},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Claim's error.
				t.Parallel()

				service, clock, _ := newService(t, auth.Options{Lifetime: lifetime})
				ctx := t.Context()

				issued, err := service.Issue(ctx, auth.IssueRequest{DeviceName: issuedDeviceName, Addr: testDeviceAddr})
				if err != nil {
					t.Fatalf("Issue() = %v, want a pairing", err)
				}

				clock.advance(tc.elapsed)
				_, _, err = service.Claim(ctx, auth.ClaimRequest{DeviceCode: issued.DeviceCode, Addr: otherDeviceAddr})
				switch {
				case tc.wantErr == nil && err != nil:
					t.Errorf("Claim() %s = %v, want a token — the deadline the operator was "+
						"shown has not passed", tc.name, err)
				case tc.wantErr != nil && !errors.Is(err, tc.wantErr):
					t.Errorf("Claim() %s = %v, want %v — expired, unknown and already "+
						"claimed are one answer", tc.name, err, tc.wantErr)
				}
			})
		}
	})
}

// TestServiceRequestNames checks that the name a pairing is opened under is the
// name the claimed device carries, for both ways of opening one. See the file
// header, scenario 29.
//
// Start and Issue each take a device name and an address, two strings side by
// side; issue #672 keys them in a request struct so a caller cannot hand them
// over the wrong way round. The name and address below are deliberately unlike
// each other, so a swap anywhere between the request and the device row shows
// up as the address in Device.Name rather than passing unnoticed.
func TestServiceRequestNames(t *testing.T) {
	t.Parallel()

	const (
		// deviceName is what the pairing device calls itself, and nothing like an
		// address.
		deviceName = "Bedroom television"
		// deviceAddr is where it pairs from, and nothing like a name.
		deviceAddr = testDeviceAddr
	)

	tests := []struct {
		name string
		// open opens a pairing for deviceName from deviceAddr, approved by the
		// time it returns, checks whatever device the opening call itself hands
		// back, and returns the device code to claim it with.
		open func(t *testing.T, service *auth.Service) (deviceCode string)
	}{
		{
			name: "Start, once approved",
			open: func(t *testing.T, service *auth.Service) string {
				session, err := service.Start(t.Context(), auth.StartRequest{DeviceName: deviceName, Addr: deviceAddr})
				if err != nil {
					t.Fatalf("Start() = %v, want a session", err)
				}
				if _, err := service.Approve(t.Context(), session.UserCode); err != nil {
					t.Fatalf("Approve() = %v, want the device it approved", err)
				}
				return session.DeviceCode
			},
		},
		{
			name: "Issue",
			open: func(t *testing.T, service *auth.Service) string {
				req := auth.IssueRequest{DeviceName: deviceName, Addr: deviceAddr}
				issued, err := service.Issue(t.Context(), req)
				if err != nil {
					t.Fatalf("Issue() = %v, want a pairing", err)
				}
				if issued.Device.Name != req.DeviceName {
					t.Errorf("Issued.Device.Name = %q, want %q — the request's DeviceName, not its Addr %q",
						issued.Device.Name, req.DeviceName, req.Addr)
				}
				return issued.DeviceCode
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: Issued.Device.Name inside open for Issue, and
			// Device.Name on the device Claim returns for both.
			t.Parallel()

			service, _, _ := newService(t, auth.Options{})

			deviceCode := tc.open(t, service)

			_, claimed, err := service.Claim(t.Context(), auth.ClaimRequest{DeviceCode: deviceCode, Addr: deviceAddr})
			if err != nil {
				t.Fatalf("Claim() = %v, want a token", err)
			}
			if got, want := claimed.Name, deviceName; got != want {
				t.Errorf("the claimed Device.Name = %q, want %q — the request's DeviceName, not its Addr %q",
					got, want, deviceAddr)
			}
		})
	}
}

// TestServiceClockBackwards checks that a pairing attempt is bounded by its own
// lifetime against a clock that moves backwards, and keeps that lifetime across
// a restart that configures a shorter one. See the file header, scenarios 30
// and 31.
//
// Issue #674: the miss used to be decided by one shared ceiling on how far
// ahead an expiry may lie, so a five-minute attempt survived a backward step of
// up to twenty-five minutes. The rule now is the attempt's own start: a clock
// reading before it is a clock that moved.
func TestServiceClockBackwards(t *testing.T) {
	t.Parallel()

	t.Run("a backward step past the start of a five-minute attempt makes it unknown", func(t *testing.T) {
		// Attributes checked: Pending's error for the unapproved attempt and
		// Claim's error for the approved one, a minute after Start stepped back
		// six.
		t.Parallel()

		const lifetime = 5 * time.Minute

		service, clock, _ := newService(t, auth.Options{Lifetime: lifetime})
		ctx := t.Context()

		polling, err := service.Start(ctx, auth.StartRequest{DeviceName: "polling", Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}
		approved, err := service.Start(ctx, auth.StartRequest{DeviceName: "approved", Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}
		if _, err := service.Approve(ctx, approved.UserCode); err != nil {
			t.Fatalf("Approve() = %v, want the device it approved", err)
		}

		// A minute in, the clock is corrected six minutes back: to a moment
		// before either attempt was started, with both expiries ten minutes
		// ahead of it.
		clock.advance(time.Minute)
		clock.advance(-6 * time.Minute)

		if _, err := service.Pending(ctx, polling.DeviceCode); !errors.Is(err, auth.ErrUnknownAttempt) {
			t.Errorf("Pending() at %s of an attempt started at %s = %v, want ErrUnknownAttempt — "+
				"the clock now reads before the attempt existed", clock.now(), baseTime, err)
		}
		if _, _, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: approved.DeviceCode, Addr: testDeviceAddr}); !errors.Is(
			err, auth.ErrUnknownAttempt) {
			t.Errorf("Claim() at %s of an approved attempt started at %s = %v, want ErrUnknownAttempt — "+
				"a rewound clock must not hand out a token", clock.now(), baseTime, err)
		}
	})

	t.Run("an attempt started under a longer lifetime keeps it across a restart", func(t *testing.T) {
		// Attributes checked: Pending's error and Pending.ExpiresAt, twenty
		// minutes into a thirty-minute attempt, through a second Service over
		// the same index configured for five.
		t.Parallel()

		const (
			// before is the lifetime the first service starts the attempt with.
			before = 30 * time.Minute
			// after is the lifetime the restarted service is configured with.
			after = 5 * time.Minute
		)

		db, _ := openIndex(t)
		clock := newClock()

		first, err := auth.New(auth.Options{
			DB: db, Logger: discardLogger(), AdminToken: testAdminToken, Lifetime: before, Now: clock.now,
		})
		if err != nil {
			t.Fatalf("auth.New() for the first service = %v, want a service", err)
		}
		session, err := first.Start(t.Context(), auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}

		restarted, err := auth.New(auth.Options{
			DB: db, Logger: discardLogger(), AdminToken: testAdminToken, Lifetime: after, Now: clock.now,
		})
		if err != nil {
			t.Fatalf("auth.New() for the restarted service = %v, want a service", err)
		}

		clock.advance(20 * time.Minute)

		pending, err := restarted.Pending(t.Context(), session.DeviceCode)
		if err != nil {
			t.Fatalf("Pending() twenty minutes into a %s attempt, after a restart configured for %s, "+
				"= %v, want the attempt — it keeps the lifetime it was started with", before, after, err)
		}
		if got, want := pending.ExpiresAt, baseTime.Add(before); !got.Equal(want) {
			t.Errorf("Pending.ExpiresAt = %s, want %s — the deadline the device was given", got, want)
		}
	})
}

// TestMaxLifetime checks that the cap New enforces on Options.Lifetime is the
// cap storage enforces on every attempt it records. See the file header,
// scenario 32.
//
// Issue #688 moves the refusal of an out-of-range lifetime down into
// storage.PairingRepo, so the two bounds are one bound: were they to drift, a
// service New had accepted would have every Start and Issue refused by the
// layer below it, at request time rather than at startup.
func TestMaxLifetime(t *testing.T) {
	t.Parallel()

	t.Run("the longest lifetime New accepts is the longest storage records", func(t *testing.T) {
		// Attributes checked: auth.MaxLifetime against storage.MaxPairingLifetime.
		t.Parallel()

		if got, want := auth.MaxLifetime, storage.MaxPairingLifetime; got != want {
			t.Errorf("auth.MaxLifetime = %s, want storage.MaxPairingLifetime, %s", got, want)
		}
	})
}
