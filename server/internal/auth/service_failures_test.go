// Tests for the branches of auth.Service that ordinary use cannot reach: the
// index failing underneath it, every user code it mints colliding, and the first
// request a restarted process serves.
//
// Package auth_test, from outside the package like service_test.go. These are
// the same exported methods, asked what they answer when the thing they are
// built on will not answer them. Nothing here mocks the index: it is embedded,
// so the way to make it misbehave is to make it misbehave — a pool that has been
// closed, a trigger the schema does not declare, a uniqueness rule dropped out
// from under a lookup. That is the set of devices
// internal/storage/identity_failures_test.go established, used here for a
// different question. Storage's tests ask what the repository reports; these ask
// what Service does with it.
//
// The distinction every scenario below turns on is between a refusal and a
// fault. Each of these methods reserves a sentinel for a caller's mistake, and
// internal/api renders each as a status: ErrUnknownAttempt is the 404 that sends
// a household back to the start of pairing, ErrUnauthenticated is the 401 that
// sends a device back to the pairing screen, ErrUnknownDevice tells an operator
// that a device they wanted gone is already gone. An index that could not be read
// has established none of those, and answering one of them would turn a database
// fault into every device in the household re-pairing. So each scenario asserts
// not only that an error came back, but that it is not the refusal that method
// reserves.
//
// The numbering continues service_test.go rather than restarting.
//
// Scenarios:
//  18. an index that cannot be reached is a fault and never a refusal — checks,
//     per method: that an error came back, that it is none of the sentinels that
//     method answers a caller's mistake with, and the zero value returned beside
//     it
//  19. every user code the server mints colliding is given up on rather than
//     retried for ever — checks: Start's error and the attempt count its message
//     carries, that it is not ErrTooManyAttempts, the zero Session returned, and
//     the rows in pairing_attempt afterwards
//  20. a colliding user code is regenerated and the pairing still succeeds —
//     checks: how many of 256 Starts returned a session, against what a single
//     un-retried attempt could have produced; that at least one gave up; and that
//     a session one of them returned still approves and claims
//  21. a user code two attempts hold is refused outright rather than resolved —
//     checks: Approve's error against ErrAmbiguousCode, that it is neither
//     ErrUnknownAttempt nor ErrAlreadyResolved, the zero Device returned, the
//     rows in device afterwards, and the approval state of both attempts
//  22. a last-seen write that fails does not fail the request that authenticated
//     — checks: Device's error and the Device.ID it returned, the stored
//     last_seen_at afterwards, and the logged line, including that it carries
//     neither the token nor its hash
//  23. the first request after a restart honours the timestamp the index already
//     holds — checks: the stored last_seen_at after a request inside the interval
//     and after one past it, against a Service whose tracker has written nothing
//
// Out of scope:
//   - What storage's messages say about each fault. Those are asserted in
//     internal/storage/identity_failures_test.go, against the step and the table
//     each names. What this package owes is narrower and is what is checked here:
//     that the fault reaches the caller as a fault.
//   - A deterministic collide-then-succeed schedule. The three Opens one Start
//     issues are three transactions, and a rolled-back one leaves nothing behind
//     for the next to see, so no trigger can count them: there is no committed
//     state to count. Scenario 20 stages the collision with a probability
//     instead, and the bound it asserts is chosen so that a Start which did not
//     retry could not meet it.
//   - The RowsAffected and Commit branches beneath these methods, which belong to
//     storage and are argued there.
package auth_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// runDirect executes statements against the index through a connection of the
// test's own, bypassing Service and every repository under it.
//
// This is how the scenarios below stage what no caller can ask for: a trigger
// that refuses one named statement, a unique index dropped so that the state it
// forbids can exist. The connection carries none of storage's pragmas, which is
// what makes dropping an index on a referenced table possible at all.
//
// Statements run in order and each must succeed; a failure here is a broken test
// rather than a finding, so it is fatal.
func runDirect(t *testing.T, path string, statements ...string) {
	t.Helper()

	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("opening %s directly: %v", path, err)
	}
	defer db.Close()

	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("staging the index with %q: %v", statement, err)
		}
	}
}

// storedLastSeen returns a device's last_seen_at exactly as the index holds it,
// or the empty string when the column is null.
//
// Text rather than a time, because what scenarios 22 and 23 have to tell apart
// is "written again" from "left alone", and the stored string is the value that
// either changed or did not. Reading it through List would work as well and
// would go through a parse first, which is one more thing between the assertion
// and the fact.
func storedLastSeen(t *testing.T, path, id string) string {
	t.Helper()

	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("opening %s directly: %v", path, err)
	}
	defer db.Close()

	var lastSeen sql.NullString
	if err := db.QueryRow(
		`SELECT last_seen_at FROM device WHERE id = ?`, id).Scan(&lastSeen); err != nil {
		t.Fatalf("reading last_seen_at for %q: %v", id, err)
	}
	return lastSeen.String
}

// closedService builds a Service over a migrated index and then closes that
// index, which is the cheapest way to make every statement any of its methods
// issues fail for a reason that is not the caller's.
//
// database/sql answers a closed pool with sql.ErrConnDone at BeginTx and "sql:
// database is closed" from a query. Neither is a sentinel storage translates, so
// what reaches Service is a plain error — exactly the shape a NAS that went away
// mid-request produces, and the one every scenario 18 case is about.
//
// It opens the index itself rather than through openIndex, because that helper
// registers a cleanup which closes the handle and reports a failure, and this
// one is closed already.
func closedService(t *testing.T) *auth.Service {
	t.Helper()

	db, err := storage.Open(t.Context(), storage.Options{
		Path:   filepath.Join(t.TempDir(), "index.db"),
		Logger: discardLogger(),
	})
	if err != nil {
		t.Fatalf("opening the index: %v", err)
	}

	service, err := auth.New(auth.Options{
		DB:         db,
		Logger:     discardLogger(),
		AdminToken: testAdminToken,
		Now:        newClock().now,
	})
	if err != nil {
		t.Fatalf("auth.New() = %v, want a service", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("closing the index to stage an unreachable one: %v", err)
	}
	return service
}

// reopenService builds a second Service over an index that already exists.
//
// That is what a restart is, in the one respect this package can be made to care
// about: the same rows, and a seenTracker with no memory of having written any
// of them. Scenario 23 is the only caller.
func reopenService(t *testing.T, path string, now func() time.Time) *auth.Service {
	t.Helper()

	db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("reopening the index at %s: %v", path, err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the reopened index: %v", err)
		}
	})

	service, err := auth.New(auth.Options{
		DB:         db,
		Logger:     discardLogger(),
		AdminToken: testAdminToken,
		Now:        now,
	})
	if err != nil {
		t.Fatalf("auth.New() over the reopened index = %v, want a service", err)
	}
	return service
}

// recordingLogger returns a logger and a function reading back everything it has
// been given. Scenario 22 is the one place in this package where the log line is
// the observable effect, because the failure it records is deliberately not
// reported to the caller.
func recordingLogger() (*slog.Logger, func() string) {
	var recorded bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&recorded, nil))
	return logger, recorded.String
}

// TestServiceIndexFailures covers what Service answers when the index it is
// built on will not answer it, and the two states no caller can put it into. See
// the file header for the scenario list.
func TestServiceIndexFailures(t *testing.T) {
	t.Parallel()

	t.Run("an index that cannot be reached is a fault and never a refusal", func(t *testing.T) {
		t.Parallel()

		// Every method here has two ways to end badly and one sentinel for only one
		// of them. Handing back the sentinel for the other is the failure worth
		// pinning: a household told its code is unknown retypes a code that was
		// never the problem, and a device told its token is not accepted throws that
		// token away and asks to pair again — which is unrecoverable in the way a
		// database being briefly unreachable is not.
		faults := []struct {
			name string
			// call runs one method and reports what came back beside the error,
			// failing the test itself if that was not the method's zero value.
			call func(*testing.T, context.Context, *auth.Service) error
			// refusals are the answers this method reserves for a caller's mistake.
			// None of them may be given for an index that could not be read.
			refusals []error
		}{
			{
				name: "Start, which would otherwise report a cap nothing counted",
				call: func(t *testing.T, ctx context.Context, s *auth.Service) error {
					session, err := s.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
					if session != (auth.Session{}) {
						t.Errorf("Start() returned %+v alongside the error, want the zero Session — "+
							"a session handed back is a code a household reads aloud against a row "+
							"that was never written", session)
					}
					return err
				},
				refusals: []error{auth.ErrTooManyAttempts},
			},
			{
				name: "Pending, which would otherwise end a device's polling loop",
				call: func(t *testing.T, ctx context.Context, s *auth.Service) error {
					pending, err := s.Pending(ctx, "any-device-code")
					if pending != (auth.Pending{}) {
						t.Errorf("Pending() returned %+v alongside the error, want the zero Pending",
							pending)
					}
					return err
				},
				refusals: []error{auth.ErrUnknownAttempt},
			},
			{
				name: "Claim, which would otherwise report an approved attempt as spent",
				call: func(t *testing.T, ctx context.Context, s *auth.Service) error {
					token, device, err := s.Claim(ctx, auth.ClaimRequest{DeviceCode: "any-device-code", Addr: testDeviceAddr})
					if token != "" {
						t.Errorf("Claim() returned the token %q alongside the error, want none", token)
					}
					if device != (library.Device{}) {
						t.Errorf("Claim() returned %+v alongside the error, want the zero Device", device)
					}
					return err
				},
				refusals: []error{auth.ErrUnknownAttempt, auth.ErrPendingApproval},
			},
			{
				name: "Approve, which would otherwise send a household back to a fresh code",
				call: func(t *testing.T, ctx context.Context, s *auth.Service) error {
					device, err := s.Approve(ctx, "ZZZZ-ZZZZ")
					if device != (library.Device{}) {
						t.Errorf("Approve() returned %+v alongside the error, want the zero Device",
							device)
					}
					return err
				},
				refusals: []error{
					auth.ErrUnknownAttempt, auth.ErrAmbiguousCode, auth.ErrAlreadyResolved,
				},
			},
			{
				name: "List, which would otherwise show a household no paired devices at all",
				call: func(t *testing.T, ctx context.Context, s *auth.Service) error {
					devices, err := s.List(ctx)
					if devices != nil {
						t.Errorf("List() returned %v alongside the error, want no devices — an "+
							"operator shown an empty list concludes there is nothing to revoke",
							devices)
					}
					return err
				},
				refusals: nil,
			},
			{
				name: "Revoke, which would otherwise report a device as already gone",
				call: func(t *testing.T, ctx context.Context, s *auth.Service) error {
					return s.Revoke(ctx, "dv_whatever")
				},
				refusals: []error{auth.ErrUnknownDevice},
			},
			{
				name: "Device, which would otherwise unauthenticate every request at once",
				call: func(t *testing.T, ctx context.Context, s *auth.Service) error {
					device, err := s.Device(ctx, "any-token")
					if device != (library.Device{}) {
						t.Errorf("Device() returned %+v alongside the error, want the zero Device",
							device)
					}
					return err
				},
				refusals: []error{auth.ErrUnauthenticated},
			},
		}

		for _, tc := range faults {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that an error came back, that it is none of the
				// sentinels this method reserves for a caller's mistake, and the value
				// returned beside it.
				t.Parallel()

				err := tc.call(t, t.Context(), closedService(t))

				if err == nil {
					t.Fatal("the method returned nil against an index that cannot be reached, " +
						"want an error")
				}
				for _, refusal := range tc.refusals {
					if errors.Is(err, refusal) {
						t.Errorf("the method answered %v against an unreachable index, want a "+
							"fault instead: that sentinel says something about the caller, and a "+
							"pool that is closed has established nothing about them", refusal)
					}
				}
			})
		}
	})

	t.Run("every user code the server mints colliding is given up on", func(t *testing.T) {
		// Attributes checked: Start's error and the attempt count in its message, the
		// error against ErrTooManyAttempts and ErrUnknownAttempt, the Session returned
		// beside it, and the rows in pairing_attempt afterwards.
		t.Parallel()

		// A trigger refusing every insert, which reaches Service as the collision the
		// unique index would report: storage answers any constraint violation on this
		// insert with ErrCodeTaken, whichever column collided. Three of those is the
		// whole retry budget, and the branch under test is what happens when it runs
		// out — a loop that fell off its end returning a zero Session and no error
		// would hand a device two empty codes and call it a pairing.
		service, _, path := newService(t, auth.Options{})
		runDirect(t, path,
			`CREATE TRIGGER refuse_every_attempt BEFORE INSERT ON pairing_attempt
			 BEGIN SELECT RAISE(ABORT, 'staged: every generated user code collides'); END`)

		session, err := service.Start(t.Context(), auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})

		if err == nil {
			t.Fatalf("Start() with every code colliding = nil, want an error; it returned %+v",
				session)
		}
		// The count and the cap are what say what happened. Naming a code instead
		// would put a live credential in a log, which is the one thing this path is
		// most tempted to do.
		if want := "3"; !strings.Contains(err.Error(), want) {
			t.Errorf("Start() = %v, want the message to carry how many codes it tried, %q",
				err, want)
		}
		if errors.Is(err, auth.ErrTooManyAttempts) || errors.Is(err, auth.ErrUnknownAttempt) {
			t.Errorf("Start() = %v, want neither ErrTooManyAttempts nor ErrUnknownAttempt: the "+
				"cap was never reached and no code was ever looked up, and both would tell a "+
				"household to wait for something that is not happening", err)
		}
		if session != (auth.Session{}) {
			t.Errorf("Start() returned %+v alongside %v, want the zero Session", session, err)
		}
		if got, want := countRows(t, path, "pairing_attempt"), 0; got != want {
			t.Errorf("pairing_attempt holds %d rows afterwards, want %d — a Start that reported "+
				"failure must not have left an attempt open against the cap", got, want)
		}
	})

	t.Run("a colliding user code is regenerated and the pairing still succeeds", func(t *testing.T) {
		// Attributes checked: how many of 256 Starts returned a session, how many gave
		// up, and that a session one of them returned still approves and claims.
		t.Parallel()

		// The contract requires generation to retry on collision, and the retry is the
		// only thing standing between a household and a pairing that fails for a
		// reason nobody can see. Staging it takes a collision that is not certain:
		// the three Opens a Start issues are three transactions, and a rolled-back one
		// leaves no committed state a trigger could count, so the trigger refuses a
		// code by what its hash begins with instead. A hex digest's first character is
		// uniform over sixteen values, and eight of them are below '8', so exactly
		// half the codes collide.
		//
		// That turns the retry into something arithmetic can see. A Start that retries
		// gives up only when all three of its codes collide, one time in eight; a
		// Start that did not retry would fail one time in two. The bound below sits
		// far above what the second could reach and far below what the first is
		// expected to.
		// Both caps unbounded, not just the household's. The 256 Starts below all
		// come from testDeviceAddr and each successful one leaves an attempt open,
		// so a per-address share left at its default of four would refuse every
		// Start after the fourth — with ErrTooManyAttempts, which the loop treats
		// as a fatal miscount rather than a collision, and the retry this scenario
		// exists to measure would never be exercised at all.
		service, _, path := newService(t, auth.Options{
			MaxOpenAttempts:                -1,
			MaxOpenAttemptsPerAddressGroup: -1,
		})
		ctx := t.Context()
		runDirect(t, path,
			`CREATE TRIGGER refuse_half_the_codes BEFORE INSERT ON pairing_attempt
			 WHEN substr(NEW.user_code_hash, 1, 1) < '8'
			 BEGIN SELECT RAISE(ABORT, 'staged: this user code collides'); END`)

		const (
			draws = 256
			// 224 successes are expected of a Start that retries and 128 of one that
			// does not. Both are more than ten standard deviations from this.
			leastSuccesses = 180
		)
		var (
			succeeded auth.Session
			successes int
			gaveUp    int
		)
		for range draws {
			session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
			switch {
			case err == nil:
				successes++
				succeeded = session
			case errors.Is(err, auth.ErrTooManyAttempts):
				t.Fatalf("Start() = %v, want either a session or an exhausted retry budget — "+
					"the cap is unbounded in this scenario", err)
			default:
				gaveUp++
			}
		}

		if successes < leastSuccesses {
			t.Errorf("%d of %d Starts returned a session, want at least %d — half the codes "+
				"collide here, so a generator that reported the first collision instead of "+
				"minting another would land near %d", successes, draws, leastSuccesses, draws/2)
		}
		// The other half of the same claim: the budget is three, not unlimited. A
		// retry loop with no end would never produce one of these.
		if gaveUp == 0 {
			t.Errorf("none of %d Starts gave up, want at least one — with half the codes "+
				"colliding, one Start in eight should exhaust its three attempts, and a loop "+
				"that never exhausts is one that retries for ever", draws)
		}

		// A session minted after a collision has to be a working one, not merely a
		// non-error: the retry writes a different user code from the one that failed,
		// and the hash stored has to be of the code that was returned.
		if succeeded == (auth.Session{}) {
			t.Fatal("no Start returned a session, so there is nothing to approve")
		}
		approved, err := service.Approve(ctx, succeeded.UserCode)
		if err != nil {
			t.Fatalf("Approve() of a session minted under collisions = %v, want the device it "+
				"approved", err)
		}
		_, claimed, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: succeeded.DeviceCode, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Claim() of a session minted under collisions = %v, want a token", err)
		}
		if got, want := claimed.ID, approved.ID; got != want {
			t.Errorf("the token went to device %q, want %q", got, want)
		}
	})

	t.Run("a user code two attempts hold is refused outright", func(t *testing.T) {
		// Attributes checked: Approve's error against ErrAmbiguousCode, the error
		// against ErrUnknownAttempt and ErrAlreadyResolved, the Device returned beside
		// it, the rows in device afterwards, and the approval state of both attempts.
		t.Parallel()

		// The unique index makes this state unreachable, so the scenario drops it:
		// this is the future migration ErrAmbiguousCode was written for, staged rather
		// than waited for. The duplicate is copied from a real attempt rather than
		// written by hand, because the hash Approve looks up is of the code Start
		// returned and nothing outside the package can compute it.
		service, _, path := newService(t, auth.Options{})
		ctx := t.Context()

		session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}
		runDirect(t, path,
			`DROP INDEX pairing_attempt_user_code_unique`,
			`INSERT INTO pairing_attempt
			   (id, device_name, user_code_hash, device_code_hash, device_id, created_at, expires_at)
			 SELECT 'pair_duplicate', 'Küche', user_code_hash, 'device-code-hash-duplicate',
			        NULL, created_at, expires_at
			   FROM pairing_attempt`)

		device, err := service.Approve(ctx, session.UserCode)

		if !errors.Is(err, auth.ErrAmbiguousCode) {
			t.Fatalf("Approve() of a code two attempts hold = %v, want ErrAmbiguousCode — "+
				"picking one of them would hand the household's approval to whichever device the "+
				"query happened to return first", err)
		}
		// Both would be wrong for different reasons: a 404 tells the household to
		// retype a code that is perfectly good, and a 409 tells them somebody has
		// already approved it when nobody has.
		if errors.Is(err, auth.ErrUnknownAttempt) || errors.Is(err, auth.ErrAlreadyResolved) {
			t.Errorf("Approve() = %v, want neither ErrUnknownAttempt nor ErrAlreadyResolved", err)
		}
		if device != (library.Device{}) {
			t.Errorf("Approve() returned %+v alongside %v, want the zero Device", device, err)
		}
		if got, want := countRows(t, path, "device"), 0; got != want {
			t.Errorf("device holds %d rows afterwards, want %d — refusing means no credential "+
				"was minted for either device", got, want)
		}
		if got, want := countRows(t, path, "pairing_attempt WHERE device_id IS NOT NULL"), 0; got != want {
			t.Errorf("%d of the two attempts are approved afterwards, want %d", got, want)
		}
	})

	t.Run("a last-seen write that fails does not fail the request", func(t *testing.T) {
		// Attributes checked: Device's error and the Device.ID it returned, the stored
		// last_seen_at afterwards, and the logged line, including that it carries
		// neither the token nor its hash.
		t.Parallel()

		// last_seen_at exists so an operator can spot a device that has gone quiet. It
		// is worth nothing next to the request it rides on, which has already been
		// authenticated by the time this write is attempted — failing that request
		// because a timestamp could not be stored would turn a busy writer, or a
		// single wedged statement, into an outage for a household that can still
		// play everything it owns.
		logger, recorded := recordingLogger()
		service, _, path := newService(t, auth.Options{Logger: logger})
		ctx := t.Context()

		token, id := pair(t, service, testDeviceName)
		// Created after the pairing, so the claim's own update of token_hash and
		// paired_at is not what this refuses. The trigger names last_seen_at and
		// therefore fires on exactly one statement in the package.
		runDirect(t, path,
			`CREATE TRIGGER refuse_the_last_seen_write BEFORE UPDATE OF last_seen_at ON device
			 BEGIN SELECT RAISE(ABORT, 'staged: the last-seen write cannot land'); END`)

		device, err := service.Device(ctx, token)

		if err != nil {
			t.Fatalf("Device() with the last-seen write refused = %v, want the device the token "+
				"was issued to — the request was authentic before this write was attempted, and "+
				"stays authentic whether or not it lands", err)
		}
		if got, want := device.ID, id; got != want {
			t.Errorf("Device() resolved to %q, want %q", got, want)
		}
		if got := storedLastSeen(t, path, id); got != "" {
			t.Errorf("last_seen_at = %q afterwards, want it still unwritten — this scenario "+
				"asserts nothing if the write it staged a failure for succeeded", got)
		}

		// The write is best-effort, which means the only record that it did not happen
		// is this line. Silently dropping it would leave an operator reading a
		// timestamp that stopped moving with no way to know why.
		log := recorded()
		if want := "could not record a device's last request"; !strings.Contains(log, want) {
			t.Errorf("the log holds %q, want a line carrying %q", log, want)
		}
		if !strings.Contains(log, id) {
			t.Errorf("the log holds %q, want it to name the device %q, which is the identifier "+
				"an operator would look the row up by", log, id)
		}
		// The identifier is safe to log and the credential is not. This is the one
		// path in the package that logs an error from a call it made with a hash of
		// the token in hand.
		if strings.Contains(log, token) {
			t.Error("the log carries the device's token, which the contract forbids anywhere " +
				"outside the response that issued it")
		}
	})

	t.Run("the first request after a restart honours the stored timestamp", func(t *testing.T) {
		// Attributes checked: the stored last_seen_at after a request inside the
		// interval and after one past it, served by a Service whose tracker has
		// written nothing.
		t.Parallel()

		// The throttle lives in memory, so a restart forgets it. What it must not
		// forget is the timestamp in the index: a process that ignored it would write
		// on the first request after every restart, and on a supervisor that restarts
		// a container the write-per-request this exists to avoid comes straight back.
		service, clock, path := newService(t, auth.Options{})
		ctx := t.Context()

		token, id := pair(t, service, testDeviceName)
		if _, err := service.Device(ctx, token); err != nil {
			t.Fatalf("the first Device() = %v, want the paired device", err)
		}
		written := storedLastSeen(t, path, id)
		if written == "" {
			t.Fatal("last_seen_at is still unwritten after the device's first authenticated " +
				"request, so this scenario has no stored timestamp to restart against")
		}

		clock.advance(time.Minute)
		restarted := reopenService(t, path, clock.now)

		if _, err := restarted.Device(ctx, token); err != nil {
			t.Fatalf("Device() after the restart = %v, want the paired device", err)
		}
		if got := storedLastSeen(t, path, id); got != written {
			t.Errorf("last_seen_at = %q one minute after the restart, want it unchanged at %q — "+
				"the stored value is what the throttle falls back on, and a process that wrote "+
				"anyway would write once per restart per device", got, written)
		}

		// Past the interval measured from the stored value, not from the restart. The
		// timestamp is throttled, not frozen, and a fallback that never expired would
		// freeze it for as long as the process ran.
		clock.advance(seenInterval - time.Minute + time.Second)
		if _, err := restarted.Device(ctx, token); err != nil {
			t.Fatalf("Device() past the interval = %v, want the paired device", err)
		}
		if got := storedLastSeen(t, path, id); got == written {
			t.Errorf("last_seen_at = %q past the interval, want it moved on from %q", got, written)
		}
	})
}
