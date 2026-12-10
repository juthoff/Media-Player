// Tests for the failure paths of the three repositories that answer who is
// asking — DeviceRepo, UserRepo and PairingRepo — in device_repo.go,
// export_test.go and pairing_repo.go. UserRepo is test support since #1475:
// the server names library.HouseholdUserID and never reads the profile row,
// so the repository lives in export_test.go, where the scenarios that check
// the row the first migration inserts read it through. Its failure path stays
// covered here because those scenarios lean on what it answers.
//
// Everything these three do successfully is already covered: pairing_test.go
// drives the whole pairing lifecycle and repository_test.go the profile read.
// What was left uncovered is the other half of every one of their methods — the
// branch taken when a statement fails, a stored row cannot be read back, or a
// conditional write matches nothing. Those branches are what stands between a
// damaged index and a caller told that a device was revoked, a code was unknown
// or a list was empty when none of that is true, so each is worth a scenario.
//
// Staging them needs the index to misbehave, and this file does that from
// outside the package the way the rest of these tests read it: through a
// connection of the test's own, opened on the same file with openRaw. Four
// devices are used, in rising order of violence, and each scenario says which
// one it is using and why:
//
//   - A malformed row. The columns holding timestamps are plain TEXT, so a
//     direct INSERT can put a value in one that parseTime refuses. This is the
//     only device that stages nothing artificial at all: it is the row a botched
//     restore, a hand-edited index or an older writer leaves behind.
//   - A hidden table or column. ALTER TABLE ... RENAME takes the name a
//     repository's SQL is written against out from under it, so the statement
//     naming it fails while the statements around it still work. That is what
//     makes it possible to say *which* statement of a multi-statement
//     transaction failed.
//   - A trigger. The schema declares none, so any trigger here is the test's:
//     RAISE(ABORT) makes one named statement fail, and a trigger that writes
//     stages the race a conditional write exists to lose — something else
//     approving or pairing between two statements of the same transaction.
//   - A table swapped for a view over it. Scenarios 72 and 78 need a read that
//     fails on one row and not another, which no row of data can express on its
//     own: the refusal is an expression in the view, and which statements meet it
//     is decided by the plan. Both assert on that plan for exactly that reason —
//     if SQLite ever stops seeking where they expect a seek, they say so rather
//     than quietly covering a different branch.
//
// The numbering continues the rest of the package rather than restarting.
//
// Scenarios:
//  70. listing devices against a closed index reports the pool, not an empty
//     library — checks: the error naming the listing step and the closed pool,
//     and that no devices came back
//  71. a device whose stored timestamp cannot be read stops the listing rather
//     than being skipped — checks: the error naming the listing step and the
//     unreadable value, that it is not ErrNotFound, and that no devices came
//     back
//  72. a read that fails partway through the device list is not reported as a
//     short list — checks: the query plan the branch depends on, the error
//     naming the listing step, and that the row read before the failure did not
//     come back on its own
//  73. each of a device's three timestamps is reported by the value that could
//     not be read — checks: ByToken's error for a bad created_at, paired_at and
//     last_seen_at, that none of them is ErrNotFound, and the zero Device
//     returned with each
//  74. revoking against an index that has lost its device table is reported as a
//     fault, not as a missing device — checks: the error naming the revoking
//     step and the table, and that it is not ErrNotFound
//  75. recording a device's last request against a lost device table is reported
//     — checks: the error naming the step and the table
//  76. a profile whose created_at cannot be read is reported — checks: the error
//     naming the profile read and the unreadable value, that it is not
//     ErrNotFound, and the zero User returned with it
//  77. opening an attempt when the purge cannot run is reported as a fault —
//     checks: the error naming the opening step and the table, that it is
//     neither ErrCodeTaken nor ErrTooManyAttempts, and the zero attempt returned
//     with it
//     77a. issuing an attempt with no address is refused the way opening one is
//     — checks: the error naming the missing address, that it is neither
//     ErrCodeTaken nor ErrTooManyAttempts, the zero attempt and Device
//     returned with it, and that neither a pairing_attempt nor a device row
//     was written
//  78. a limit count that cannot run is reported rather than treated as a limit
//     that was reached, at either of the two places Open counts, over two
//     scenarios — "a cap the reader pool cannot count is not a cap that was
//     reached" covers the pre-check ahead of the transaction and checks the
//     error naming the opening step, that it is neither ErrTooManyAttempts nor
//     ErrCodeTaken, the zero attempt returned, and that nothing was written;
//     "an open cap that cannot be counted is not a cap that was reached" covers
//     the authoritative count inside the transaction and checks the query plans
//     the branch depends on, the same error properties, and that the expired
//     attempt the purge had deleted is back while the row its trigger wrote is
//     not
//  79. approving when the purge cannot run is reported — checks: the error
//     naming the approving step and the table, and that it is not ErrNotFound
//  80. approving a user code the index cannot look up is reported as a fault —
//     checks: the error naming the approving step and the missing column, that
//     it is not ErrNotFound, and that no device was minted
//  81. approving an attempt whose stored timestamp cannot be read is reported —
//     checks: the error naming the approving step and the unreadable value, and
//     that no device was minted
//  82. approving a code no attempt holds is a miss — checks: Approve's error
//     against ErrNotFound, the zero Device returned, and that no device was
//     minted
//  83. approving a code more than one attempt holds is refused outright —
//     checks: Approve's error against ErrAmbiguousCode, that no device was
//     minted, and that neither attempt was approved
//  84. approving when the device cannot be minted mints nothing and approves
//     nothing — checks: the error naming the approving step and carrying the
//     staged message, the zero Device returned, that no device row exists, and
//     that the attempt is still unapproved
//  85. approving when the attempt cannot be marked approved takes the device
//     with it — checks: the error against ErrConflict, and that no device row
//     survived the rollback
//  86. approving an attempt something else approved first is a conflict —
//     checks: the error against ErrConflict, the zero Device returned, that no
//     device row survived, and that the attempt is unapproved again
//  87. claiming against an index that has lost its pairing_attempt table is a
//     fault, not an unknown code — checks: the error naming the claiming step
//     and the table, and that it is not ErrNotFound
//  88. claiming when the device cannot be paired puts the consumed attempt back
//     — checks: the error against ErrConflict, and that the attempt is still
//     there and still approved
//  89. claiming a device something else paired first is a miss — checks: Claim's
//     error against ErrNotFound, and the zero Device returned
//  90. a miss whose attempt carries an unreadable expiry is reported rather than
//     answered — checks: the error naming the claiming step and the unreadable
//     value, and that it is neither ErrNotFound nor ErrPendingApproval
//  91. a miss whose attempt carries no expiry at all is reported rather than
//     answered — checks: the error naming the claiming step and the null it
//     could not read, and that it is neither ErrNotFound nor ErrPendingApproval
//  92. each of a pending attempt's two timestamps is reported by the value that
//     could not be read — checks: Pending's error for a bad created_at and a bad
//     expires_at, that neither is ErrNotFound, and the zero attempt returned
//     with each
//  93. a miss whose attempt carries an unreadable creation time is reported
//     rather than answered — checks: the error naming the claiming step and the
//     unreadable value, that it is neither ErrNotFound nor ErrPendingApproval,
//     and the zero Device returned
//
// Out of scope:
//   - RowsAffected failing in Revoke, Approve or Claim. sql.Result is a
//     driverResult that forwards straight to the driver, and this driver's
//     implementation — result.RowsAffected in modernc.org/sqlite@v1.64.0 — returns a
//     count it captured at Exec time with a nil error on every path, including
//     the nil-receiver one, so no index state reaches that branch. All three
//     methods read the count through requireAffected, whose error branch
//     affected_internal_test.go covers with a staged sql.Result instead.
//   - Rollback failing, and Commit failing, which tx_test.go covers and explains.
//   - Hashing. This layer stores and matches whatever string it is handed;
//     internal/auth is where the digests are asserted.
package storage_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/storage"
)

// storedBase is pairingBase as the index stores it: what formatTime writes, and
// what parseTime reads back. Scenarios that seed rows directly need the literal,
// because they are writing SQL rather than calling a repository.
const storedBase = "2026-03-01T20:15:00Z"

// storedLater is a stored timestamp after storedBase, used as the expiry of an
// attempt that must survive the purge every write in pairing_repo.go begins with.
const storedLater = "2026-03-01T20:20:00Z"

// unreadableTime is a value the columns holding timestamps accept and parseTime
// refuses. It is text, so a STRICT table takes it, and it sorts above storedBase
// so that a row carrying it is still on the near side of every `expires_at > ?`
// this package writes — which is what lets a scenario reach the code that reads
// it rather than a WHERE clause that skipped the row.
const unreadableTime = "not a timestamp"

// runDirect executes statements against the index through a connection of the
// test's own, bypassing every repository.
//
// This is how the scenarios below stage what no caller can ask for: a row whose
// timestamp cannot be parsed, a table renamed out from under the SQL that names
// it, a trigger the schema does not declare. The connection is openRaw's, so it
// carries none of this package's pragmas — foreign keys are off, which is what
// makes renaming a referenced table possible at all.
//
// Statements run in order and each must succeed; a failure here is a broken
// test rather than a finding, so it is fatal.
func runDirect(t *testing.T, path string, statements ...string) {
	t.Helper()

	raw := openRaw(t, path)
	for _, statement := range statements {
		if _, err := raw.Exec(statement); err != nil {
			t.Fatalf("staging the index with %q: %v", statement, err)
		}
	}
}

// queryPlan returns SQLite's plan for a statement, one line per step, read
// through a connection of the test's own.
//
// Scenarios 72 and 78 need it because the branch each covers depends on the plan
// and not only on the data: see there.
func queryPlan(t *testing.T, path, statement string) string {
	t.Helper()

	rows, err := openRaw(t, path).Query(`EXPLAIN QUERY PLAN ` + statement)
	if err != nil {
		t.Fatalf("explaining %q: %v", statement, err)
	}
	defer rows.Close()

	var plan []string
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatalf("explaining %q: %v", statement, err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("explaining %q: %v", statement, err)
	}
	return strings.Join(plan, "; ")
}

// TestDeviceRepositoryFailures covers what DeviceRepo answers when the index
// cannot give it what it asked for. See the file header for the scenario list.
func TestDeviceRepositoryFailures(t *testing.T) {
	t.Parallel()

	t.Run("listing devices against a closed index reports the pool", func(t *testing.T) {
		// Attributes checked: the error naming the listing step and the closed pool,
		// and the devices returned alongside it.
		t.Parallel()

		devices, err := closedIndex(t).Devices().List(t.Context())

		if err == nil {
			t.Fatalf("List() against a closed index = nil, want an error: an operator shown an "+
				"empty device list would revoke nothing and conclude the household has no "+
				"paired devices; it returned %v", devices)
		}
		if want := "listing devices"; !strings.Contains(err.Error(), want) {
			t.Errorf("List() = %v, want the message to carry %q", err, want)
		}
		if want := "closed"; !strings.Contains(err.Error(), want) {
			t.Errorf("List() = %v, want the message to say the pool was %q", err, want)
		}
		if devices != nil {
			t.Errorf("List() returned %v alongside %v, want no devices", devices, err)
		}
	})

	t.Run("a device whose stored timestamp cannot be read stops the listing", func(t *testing.T) {
		// Attributes checked: the error naming the listing step and the unreadable
		// value, the error against ErrNotFound, and the devices returned alongside it.
		t.Parallel()

		db, path := openPairingIndex(t)
		// One good row and one unreadable one, so that the assertion below is about
		// the listing refusing to be partial rather than about it having nothing to
		// return in the first place.
		runDirect(t, path,
			`INSERT INTO device (id, name, token_hash, created_at, paired_at, last_seen_at)
			 VALUES ('dev_good','Wohnzimmer','hash-good','`+storedBase+`',NULL,NULL),
			        ('dev_bad','Küche','hash-bad','`+unreadableTime+`',NULL,NULL)`)

		devices, err := db.Devices().List(t.Context())

		if err == nil {
			t.Fatalf("List() over an unreadable row = nil, want an error: a row silently "+
				"dropped is a device an operator cannot revoke; it returned %v", devices)
		}
		if want := "listing devices"; !strings.Contains(err.Error(), want) {
			t.Errorf("List() = %v, want the message to carry %q", err, want)
		}
		if want := unreadableTime; !strings.Contains(err.Error(), want) {
			t.Errorf("List() = %v, want the message to carry the value it could not read, %q",
				err, want)
		}
		if errors.Is(err, storage.ErrNotFound) {
			t.Errorf("List() = %v, want it not to answer ErrNotFound: a damaged row is a fault "+
				"to fix, and a caller that renders a miss would hide it", err)
		}
		if devices != nil {
			t.Errorf("List() returned %v alongside %v, want no devices: half a list is worse "+
				"than none, because nothing tells the caller it is half", devices, err)
		}
	})

	t.Run("a read that fails partway through the device list is not a short list", func(t *testing.T) {
		// Attributes checked: the query plan the branch depends on, the error naming
		// the listing step, and the devices returned alongside it.
		t.Parallel()

		db, path := openPairingIndex(t)

		// The branch under test is the one after the iteration — rows.Err() — which
		// needs a read that starts well and fails on a later row. Staging that takes
		// two things. A view over the real columns supplies an expression SQLite
		// refuses to evaluate: abs() of the most negative integer has no positive
		// counterpart, and it is taken from a column so that nothing can fold it away
		// before the query runs. The covering index in the list's own order supplies
		// the rest: without it SQLite sorts, a sort consumes every row before it
		// yields the first, and the failure would arrive at QueryContext instead —
		// a different branch, one scenario 70 already covers.
		runDirect(t, path,
			`ALTER TABLE device RENAME TO device_source`,
			`ALTER TABLE device_source ADD COLUMN overflow INTEGER`,
			`INSERT INTO device_source (id, name, token_hash, created_at, overflow) VALUES
			   ('dev_first','Wohnzimmer','hash-first','`+storedBase+`',0),
			   ('dev_second','Küche','hash-second','2026-03-01T20:14:00Z',-9223372036854775808)`,
			// 0020's approver columns are in the index and the view too (#1295):
			// the listing selects them, and an index that did not cover them would
			// leave the plan free to sort.
			`CREATE INDEX device_source_listing ON device_source
			   (created_at DESC, id DESC, name, overflow, token_hash, paired_at, last_seen_at,
			    approver_user_id, approver_name)`,
			`CREATE VIEW device (id, name, token_hash, created_at, paired_at, last_seen_at,
			                     approver_user_id, approver_name) AS
			   SELECT id, CASE WHEN overflow < 0 THEN abs(overflow) ELSE name END,
			          token_hash, created_at, paired_at, last_seen_at,
			          approver_user_id, approver_name
			     FROM device_source`)

		// DeviceRepo.List's statement, restated. It has to be: the plan is what
		// decides whether this scenario reaches rows.Err() at all, and a copy that
		// drifted from deviceColumns would be asserting about a different query.
		const listing = `SELECT id, name, created_at, paired_at, last_seen_at, ` +
			`approver_user_id, approver_name ` +
			`FROM device ORDER BY created_at DESC, id DESC`
		if plan := queryPlan(t, path, listing); strings.Contains(plan, "TEMP B-TREE") {
			t.Fatalf("the plan for the device listing is %q, which sorts before it yields: this "+
				"scenario would then fail at the query rather than during the iteration, and "+
				"would silently stop covering the branch after the loop", plan)
		}

		devices, err := db.Devices().List(t.Context())

		if err == nil {
			t.Fatalf("List() over a read that fails partway = nil, want an error; it returned %v",
				devices)
		}
		if want := "listing devices"; !strings.Contains(err.Error(), want) {
			t.Errorf("List() = %v, want the message to carry %q", err, want)
		}
		if devices != nil {
			t.Errorf("List() returned %v alongside %v, want no devices: the first row was read "+
				"before the failure, and handing it back on its own would report the household's "+
				"other devices as gone", devices, err)
		}
	})

	t.Run("each of a device's timestamps is reported by the value that could not be read",
		func(t *testing.T) {
			// Attributes checked: ByToken's error per column, the error against
			// ErrNotFound, and the Device returned alongside it.
			t.Parallel()

			cases := []struct {
				name string
				// values is created_at, paired_at and last_seen_at, in that order, as
				// the INSERT below writes them.
				values string
			}{
				{
					name:   "the created_at every device has",
					values: `'` + unreadableTime + `', NULL, NULL`,
				},
				{
					name:   "the paired_at a claimed device has",
					values: `'` + storedBase + `', '` + unreadableTime + `', NULL`,
				},
				{
					name:   "the last_seen_at a device that has made a request has",
					values: `'` + storedBase + `', NULL, '` + unreadableTime + `'`,
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					// Attributes checked: the error, the error against ErrNotFound, and
					// Device.ID.
					t.Parallel()

					db, path := openPairingIndex(t)
					runDirect(t, path,
						`INSERT INTO device (id, name, token_hash, created_at, paired_at, last_seen_at)
						 VALUES ('dev_x','Küche','hash-x',`+tc.values+`)`)

					device, err := db.Devices().ByToken(t.Context(), "hash-x")

					if err == nil {
						t.Fatalf("ByToken() over a row with an unreadable %s = nil, want an error; "+
							"it returned %+v", tc.name, device)
					}
					if want := "reading a device"; !strings.Contains(err.Error(), want) {
						t.Errorf("ByToken() = %v, want the message to carry %q", err, want)
					}
					if want := unreadableTime; !strings.Contains(err.Error(), want) {
						t.Errorf("ByToken() = %v, want the message to carry the value it could not "+
							"read, %q", err, want)
					}
					if errors.Is(err, storage.ErrNotFound) {
						t.Errorf("ByToken() = %v, want it not to answer ErrNotFound: a token that "+
							"authenticates a damaged row must not read as a token nobody holds, "+
							"which is the answer that would send the device back to pairing", err)
					}
					if device.ID != "" {
						t.Errorf("ByToken() returned %+v alongside %v, want the zero Device", device, err)
					}
				})
			}
		})

	t.Run("revoking against an index that has lost its device table is a fault", func(t *testing.T) {
		// Attributes checked: the error naming the revoking step and the table, and
		// the error against ErrNotFound.
		t.Parallel()

		db, path := openPairingIndex(t)
		runDirect(t, path, `ALTER TABLE device RENAME TO device_hidden`)

		err := db.Devices().Revoke(t.Context(), "dev_whatever")

		if err == nil {
			t.Fatal("Revoke() against an index with no device table = nil, want an error: an " +
				"operator told a device was revoked stops looking for it")
		}
		if want := "revoking a device"; !strings.Contains(err.Error(), want) {
			t.Errorf("Revoke() = %v, want the message to carry %q", err, want)
		}
		if want := "device"; !strings.Contains(err.Error(), want) {
			t.Errorf("Revoke() = %v, want the message to name the table it could not reach, %q",
				err, want)
		}
		if errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Revoke() = %v, want it not to answer ErrNotFound: this method answers that "+
				"for a device the index does not hold, and a statement that never ran must not "+
				"be reported as a row that is not there", err)
		}
	})

	t.Run("recording a device's last request against a lost device table is reported",
		func(t *testing.T) {
			// Attributes checked: the error naming the step and the table.
			t.Parallel()

			db, path := openPairingIndex(t)
			runDirect(t, path, `ALTER TABLE device RENAME TO device_hidden`)

			err := db.Devices().Seen(t.Context(), "dev_whatever", pairingBase)

			if err == nil {
				t.Fatal("Seen() against an index with no device table = nil, want an error: this " +
					"method tolerates updating nothing, which is a revoked device, but not a " +
					"statement that could not run")
			}
			if want := "recording a device's last request"; !strings.Contains(err.Error(), want) {
				t.Errorf("Seen() = %v, want the message to carry %q", err, want)
			}
			if want := "device"; !strings.Contains(err.Error(), want) {
				t.Errorf("Seen() = %v, want the message to name the table it could not reach, %q",
					err, want)
			}
		})
}

// TestUserRepositoryFailures covers what UserRepo answers when the profile row
// cannot be read back. See the file header for the scenario list.
func TestUserRepositoryFailures(t *testing.T) {
	t.Parallel()

	t.Run("a profile whose created_at cannot be read is reported", func(t *testing.T) {
		// Attributes checked: the error naming the profile read and the unreadable
		// value, the error against ErrNotFound, and the User returned alongside it.
		t.Parallel()

		db, path := openPairingIndex(t)
		// The household profile is inserted by the first migration, so this damages
		// the row rather than adding one. Household delegates to Get, which is where
		// the branch lives.
		runDirect(t, path, `UPDATE user SET created_at = '`+unreadableTime+`'`)

		user, err := db.Users().Household(t.Context())

		if err == nil {
			t.Fatalf("Household() over an unreadable created_at = nil, want an error; it "+
				"returned %+v", user)
		}
		if want := "reading a profile"; !strings.Contains(err.Error(), want) {
			t.Errorf("Household() = %v, want the message to carry %q", err, want)
		}
		if want := unreadableTime; !strings.Contains(err.Error(), want) {
			t.Errorf("Household() = %v, want the message to carry the value it could not read, %q",
				err, want)
		}
		if errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Household() = %v, want it not to answer ErrNotFound: the profile every "+
				"progress row points at exists, and reporting it missing would look like a "+
				"schema that never migrated", err)
		}
		if user.ID != "" {
			t.Errorf("Household() returned %+v alongside %v, want the zero User", user, err)
		}
	})
}

// TestPairingRepositoryFailures covers what PairingRepo answers when a statement
// in one of its transactions fails, or when the state it wrote against changed
// under it. See the file header for the scenario list.
func TestPairingRepositoryFailures(t *testing.T) {
	t.Parallel()

	t.Run("opening an attempt when the purge cannot run is a fault", func(t *testing.T) {
		// Attributes checked: the error naming the opening step and the table, the
		// error against ErrCodeTaken and ErrTooManyAttempts, and the attempt returned
		// alongside it.
		t.Parallel()

		db, path := openPairingIndex(t)
		runDirect(t, path, `ALTER TABLE pairing_attempt RENAME TO pairing_attempt_hidden`)

		// OpenAddr is set on every opening in this file. Open refuses an empty one
		// before it opens a transaction at all, so an opening that left it blank
		// would never reach the statement whose failure is under test.
		//
		// Both limits are left unbounded for the same reason, and it is load
		// bearing rather than incidental: since issue #84 Open runs its limit
		// count on the reader pool *before* the transaction, and against an index
		// with no pairing_attempt table that count fails too. A bounded limit here
		// would make the pre-check the first statement to fail and this scenario
		// would silently stop being about the purge at all. Unbounded, the count
		// returns without issuing a query and the purge is the first statement to
		// meet the missing table. Scenario 78a is where the pre-check's own
		// failure is asserted.
		attempt, err := db.PairingAttempts().Open(t.Context(), storage.NewPairingAttempt{
			DeviceName:     "Wohnzimmer",
			UserCodeHash:   "user-code-hash",
			DeviceCodeHash: "device-code-hash",
			Lifetime:       pairingLifetime,
			OpenAddr:       pairingOpenAddr,
		}, storage.OpenLimits{}, pairingBase)

		if err == nil {
			t.Fatalf("Open() against an index with no pairing_attempt table = nil, want an "+
				"error; it returned %+v", attempt)
		}
		if want := "opening a pairing attempt"; !strings.Contains(err.Error(), want) {
			t.Errorf("Open() = %v, want the message to carry %q", err, want)
		}
		if want := "pairing_attempt"; !strings.Contains(err.Error(), want) {
			t.Errorf("Open() = %v, want the message to name the table it could not reach, %q",
				err, want)
		}
		// The two answers this method reserves for conditions rather than faults. A
		// caller reading either would retry for ever: ErrCodeTaken means generate
		// another code and call again, and neither would ever succeed here.
		if errors.Is(err, storage.ErrCodeTaken) || errors.Is(err, storage.ErrTooManyAttempts) {
			t.Errorf("Open() = %v, want neither ErrCodeTaken nor ErrTooManyAttempts: both tell "+
				"the caller to try again, and nothing about this index will change if it does",
				err)
		}
		if attempt.ID != "" {
			t.Errorf("Open() returned %+v alongside %v, want the zero attempt", attempt, err)
		}
	})

	t.Run("an attempt cannot be issued without an address to record", func(t *testing.T) {
		// Attributes checked: Issue's error and the condition its message names,
		// the error against ErrCodeTaken and ErrTooManyAttempts, the attempt and
		// Device returned alongside it, and the rows in pairing_attempt and device
		// afterwards.
		t.Parallel()

		// An issued attempt binds nothing to the address it records, but '' is
		// still the value 0005 reserves for rows that predate it, and a caller
		// with no address to offer has a bug rather than a request. Issue refuses
		// it the way Open does. It mints a device as well as an attempt, so the
		// refusal has to leave neither behind: a device row with no attempt
		// pointing at it is an entry in the operator's list no claim can pair.
		db, path := openPairingIndex(t)

		attempt, device, err := db.PairingAttempts().Issue(t.Context(), storage.NewPairingAttempt{
			DeviceName:     "Wohnzimmer",
			UserCodeHash:   "user-code-hash-addressless",
			DeviceCodeHash: "device-code-hash-addressless",
			Lifetime:       pairingLifetime,
		}, pairingBase)

		if err == nil {
			t.Fatalf("Issue() with no address = nil, want an error; it returned %+v and %+v",
				attempt, device)
		}
		if want := "no opening address"; !strings.Contains(err.Error(), want) {
			t.Errorf("Issue() = %v, want the message to carry %q, the refusal Open gives the "+
				"same value", err, want)
		}
		if errors.Is(err, storage.ErrCodeTaken) || errors.Is(err, storage.ErrTooManyAttempts) {
			t.Errorf("Issue() = %v, want neither ErrCodeTaken nor ErrTooManyAttempts: both tell "+
				"the caller to try again, and a missing address will still be missing", err)
		}
		if attempt.ID != "" {
			t.Errorf("Issue() returned %+v alongside %v, want the zero attempt", attempt, err)
		}
		if device.ID != "" {
			t.Errorf("Issue() returned %+v alongside %v, want the zero Device", device, err)
		}
		if got, want := countRows(t, path, "pairing_attempt"), 0; got != want {
			t.Errorf("pairing_attempt holds %d rows afterwards, want %d", got, want)
		}
		if got, want := countRows(t, path, "device"), 0; got != want {
			t.Errorf("device holds %d rows afterwards, want %d — the refusal must not mint the "+
				"device it would have issued to", got, want)
		}
	})

	t.Run("a cap the reader pool cannot count is not a cap that was reached",
		func(t *testing.T) {
			// Attributes checked: the error naming the opening step, the error
			// against ErrTooManyAttempts and ErrCodeTaken, the attempt returned
			// alongside it, and the rows in pairing_attempt afterwards.
			t.Parallel()

			// Since issue #84 Open counts the open attempts twice: once on the
			// reader pool before it takes the single writer connection, so a flood
			// already past a limit is refused for free, and once inside the
			// transaction where the answer is authoritative. This is the first of
			// the two, and it is reached by taking the table away — the pre-check
			// is the first statement Open issues once either limit is set, so
			// nothing else can fail ahead of it.
			db, path := openPairingIndex(t)
			runDirect(t, path, `ALTER TABLE pairing_attempt RENAME TO pairing_attempt_hidden`)

			attempt, err := db.PairingAttempts().Open(t.Context(), storage.NewPairingAttempt{
				DeviceName:     "Wohnzimmer",
				UserCodeHash:   "user-code-hash-new",
				DeviceCodeHash: "device-code-hash-new",
				Lifetime:       pairingLifetime,
				OpenAddr:       pairingOpenAddr,
			}, storage.OpenLimits{Global: 5, PerAddressGroup: 4}, pairingBase)

			if err == nil {
				t.Fatalf("Open() with a pre-check that cannot run = nil, want an error; it "+
					"returned %+v", attempt)
			}
			// Every other error Open returns carries this prefix, and the reason it
			// has to is that this one is indistinguishable without it: a bare
			// driver error naming a missing table says nothing about which of the
			// server's operations was trying to reach it, and the pairing routes
			// are the ones an operator reads a log for.
			if want := "opening a pairing attempt"; !strings.Contains(err.Error(), want) {
				t.Errorf("Open() = %v, want the message to carry %q — the refusal from the "+
					"reader-pool pre-check is returned to the same caller as every other "+
					"failure here and has to name the same operation", err, want)
			}
			// The pre-check exists to refuse early, and a caller told the cap was
			// reached would wait out attempts that were never counted.
			if errors.Is(err, storage.ErrTooManyAttempts) || errors.Is(err, storage.ErrCodeTaken) {
				t.Errorf("Open() = %v, want neither ErrTooManyAttempts nor ErrCodeTaken: a count "+
					"that could not run has established neither how many attempts are open nor "+
					"that this code is one of them", err)
			}
			if attempt.ID != "" {
				t.Errorf("Open() returned %+v alongside %v, want the zero attempt", attempt, err)
			}
			if got, want := countRows(t, path, "pairing_attempt_hidden"), 0; got != want {
				t.Errorf("pairing_attempt holds %d rows afterwards, want %d — a pre-check that "+
					"failed must not have let the insert through behind it", got, want)
			}
		})

	t.Run("an open cap that cannot be counted is not a cap that was reached",
		func(t *testing.T) {
			// Attributes checked: the query plans the branch depends on, the error naming
			// the opening step, the error against ErrTooManyAttempts and ErrCodeTaken, the
			// attempt returned alongside it, and the rows behind the view afterwards.
			t.Parallel()

			db, path := openPairingIndex(t)
			// Open's transaction issues three statements against pairing_attempt, and the
			// branch here belongs to the second of them. Telling one from the next takes a
			// table that answers the purge and refuses the count, which is what this view
			// is: the rows live in attempt_source, and the view's own WHERE evaluates abs()
			// of the most negative integer — which SQLite refuses, because there is no
			// positive counterpart.
			//
			// Since issue #84 the poison cannot simply sit on a stored row. The same
			// count now runs on the reader pool before the transaction opens, so a
			// row that refuses to be read would fail there and this scenario would
			// quietly move to the pre-check's branch, which the scenario above
			// covers. The trigger is what puts the poison in *during* the
			// transaction instead: it is what makes the view deletable, it deletes
			// the row the purge selected — so the purge does real work and its
			// rollback is observable — and it writes one unreadable row in its
			// place, dated far enough ahead that the purge that fired it cannot
			// select it back.
			//
			// The purge names expires_at and the index below turns it into a seek, so it
			// reaches the expired row and never evaluates the poison. The count in the
			// transaction selects every unexpired row, which is where the poison is, and
			// that is where the refusal lands.
			runDirect(t, path,
				`ALTER TABLE pairing_attempt RENAME TO attempt_source`,
				`ALTER TABLE attempt_source ADD COLUMN overflow INTEGER`,
				`INSERT INTO attempt_source
				   (id, device_name, user_code_hash, device_code_hash, device_id,
				    created_at, expires_at, open_addr, overflow)
				 VALUES ('pair_expired','Küche','user-code-hash-old','device-code-hash-old',NULL,
				         '2026-03-01T20:00:00Z','2026-03-01T20:10:00Z','`+pairingOpenAddr+`',0),
				        ('pair_live','Bad','user-code-hash-live','device-code-hash-live',NULL,
				         '`+storedBase+`','`+storedLater+`','`+otherOpenAddr+`',0)`,
				`CREATE INDEX attempt_source_expiry ON attempt_source (expires_at)`,
				`CREATE VIEW pairing_attempt AS
				   SELECT id, device_name, user_code_hash, device_code_hash, device_id,
				          created_at, expires_at, open_addr
				     FROM attempt_source WHERE abs(overflow) >= 0`,
				`CREATE TRIGGER purge_through_the_view INSTEAD OF DELETE ON pairing_attempt
				 BEGIN
				   DELETE FROM attempt_source WHERE id = OLD.id;
				   INSERT INTO attempt_source
				     (id, device_name, user_code_hash, device_code_hash, device_id,
				      created_at, expires_at, open_addr, overflow)
				   VALUES ('pair_poison','Keller','user-code-hash-poison',
				           'device-code-hash-poison',NULL,'`+storedBase+`','`+storedLater+`',
				           '`+pairingOpenAddr+`',-9223372036854775808);
				 END`)

			// purgeExpired's statement and Open's limit count, restated with the bound
			// expiry written out. The plans are what put the failure on the second of them
			// rather than the first, so they are asserted rather than assumed: a purge
			// that stopped seeking would fail on the same row and this scenario would
			// quietly move to a branch scenario 77 already covers.
			const purge = `DELETE FROM pairing_attempt WHERE expires_at <= '` + storedBase + `'`
			if plan := queryPlan(t, path, purge); !strings.Contains(plan, "attempt_source_expiry") {
				t.Fatalf("the plan for the purge is %q, and it no longer seeks by expiry: it now "+
					"reads the row this scenario relies on being skipped, which moves the failure "+
					"to the statement before the one under test", plan)
			}
			const count = `SELECT open_addr FROM pairing_attempt WHERE expires_at > '` + storedBase + `'`
			if plan := queryPlan(t, path, count); !strings.Contains(plan, "attempt_source") {
				t.Fatalf("the plan for the limit count is %q, and it no longer walks the rows: the "+
					"count would then never meet the row it is supposed to fail on", plan)
			}

			attempt, err := db.PairingAttempts().Open(t.Context(), storage.NewPairingAttempt{
				DeviceName:     "Wohnzimmer",
				UserCodeHash:   "user-code-hash-new",
				DeviceCodeHash: "device-code-hash-new",
				Lifetime:       pairingLifetime,
				OpenAddr:       pairingOpenAddr,
			}, storage.OpenLimits{Global: 5, PerAddressGroup: 4}, pairingBase)

			if err == nil {
				t.Fatalf("Open() with a cap count that cannot run = nil, want an error; it "+
					"returned %+v", attempt)
			}
			if want := "opening a pairing attempt"; !strings.Contains(err.Error(), want) {
				t.Errorf("Open() = %v, want the message to carry %q", err, want)
			}
			// The cap is the one thing this statement is for, and reporting it as reached
			// would tell a household to wait for attempts to expire that never existed.
			if errors.Is(err, storage.ErrTooManyAttempts) || errors.Is(err, storage.ErrCodeTaken) {
				t.Errorf("Open() = %v, want neither ErrTooManyAttempts nor ErrCodeTaken: a count "+
					"that could not run has established neither how many attempts are open nor "+
					"that this code is one of them", err)
			}
			if attempt.ID != "" {
				t.Errorf("Open() returned %+v alongside %v, want the zero attempt: an attempt "+
					"handed back would be a user code the household reads aloud against a row "+
					"that was never written", attempt, err)
			}
			// The purge is a write like any other, so the transaction takes it back with
			// everything else. Named rows rather than a count, because the trigger
			// swapped one row for another: a count of two would be satisfied just as
			// well by a rollback that never happened, with the poison still there and
			// the expired attempt still gone.
			if got, want := countRows(t, path, "attempt_source WHERE id = 'pair_expired'"), 1; got != want {
				t.Errorf("attempt_source holds %d rows with id 'pair_expired' afterwards, want %d: "+
					"the purge ran inside the transaction that failed, so the expired attempt it "+
					"deleted has to be back", got, want)
			}
			if got, want := countRows(t, path, "attempt_source WHERE id = 'pair_poison'"), 0; got != want {
				t.Errorf("attempt_source holds %d rows with id 'pair_poison' afterwards, want %d: "+
					"the row the purge's trigger wrote is part of the same transaction and goes "+
					"back with it", got, want)
			}
			if got, want := countRows(t, path, "attempt_source"), 2; got != want {
				t.Errorf("attempt_source holds %d rows afterwards, want %d", got, want)
			}
		})

	t.Run("approving when the purge cannot run is a fault", func(t *testing.T) {
		// Attributes checked: the error naming the approving step and the table, and
		// the error against ErrNotFound.
		t.Parallel()

		db, path := openPairingIndex(t)
		runDirect(t, path, `ALTER TABLE pairing_attempt RENAME TO pairing_attempt_hidden`)

		device, err := db.PairingAttempts().Approve(t.Context(), "user-code-hash", pairingBase)

		if err == nil {
			t.Fatalf("Approve() against an index with no pairing_attempt table = nil, want an "+
				"error; it returned %+v", device)
		}
		if want := "approving a pairing attempt"; !strings.Contains(err.Error(), want) {
			t.Errorf("Approve() = %v, want the message to carry %q", err, want)
		}
		if want := "pairing_attempt"; !strings.Contains(err.Error(), want) {
			t.Errorf("Approve() = %v, want the message to name the table it could not reach, %q",
				err, want)
		}
		if errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Approve() = %v, want it not to answer ErrNotFound: that is what an unknown "+
				"or expired code gets, and the household would retype a code that was never "+
				"the problem", err)
		}
	})

	t.Run("approving a user code the index cannot look up is a fault", func(t *testing.T) {
		// Attributes checked: the error naming the approving step and the missing
		// column, the error against ErrNotFound, and the rows in device afterwards.
		t.Parallel()

		db, path := openPairingIndex(t)
		newAttempt(t, db, "wohnzimmer", pairingBase)
		// The column the lookup filters on, and only that one: the purge ahead of it
		// names expires_at and still runs, so the failure is the read of the attempts
		// rather than the delete that precedes it.
		runDirect(t, path,
			`ALTER TABLE pairing_attempt RENAME COLUMN user_code_hash TO user_code_hash_hidden`)

		device, err := db.PairingAttempts().Approve(
			t.Context(), "user-code-hash-wohnzimmer", pairingBase)

		if err == nil {
			t.Fatalf("Approve() against an index with no user_code_hash column = nil, want an "+
				"error; it returned %+v", device)
		}
		if want := "approving a pairing attempt"; !strings.Contains(err.Error(), want) {
			t.Errorf("Approve() = %v, want the message to carry %q", err, want)
		}
		if want := "user_code_hash"; !strings.Contains(err.Error(), want) {
			t.Errorf("Approve() = %v, want the message to name the column it could not read, %q",
				err, want)
		}
		if errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Approve() = %v, want it not to answer ErrNotFound: a lookup that could not "+
				"run has not established that the code names nothing", err)
		}
		if got, want := countRows(t, path, "device"), 0; got != want {
			t.Errorf("device holds %d rows afterwards, want %d: a failed approval mints nothing",
				got, want)
		}
	})

	t.Run("approving an attempt whose stored timestamp cannot be read is reported",
		func(t *testing.T) {
			// Attributes checked: the error naming the approving step and the unreadable
			// value, and the rows in device afterwards.
			t.Parallel()

			db, path := openPairingIndex(t)
			// Expiring after the base clock, so the purge at the top of Approve leaves it
			// alone and the read that follows is what meets it.
			runDirect(t, path,
				`INSERT INTO pairing_attempt
				   (id, device_name, user_code_hash, device_code_hash, device_id, created_at, expires_at)
				 VALUES ('pair_bad','Küche','user-code-hash','device-code-hash',NULL,
				         '`+unreadableTime+`','`+storedLater+`')`)

			device, err := db.PairingAttempts().Approve(t.Context(), "user-code-hash", pairingBase)

			if err == nil {
				t.Fatalf("Approve() over an attempt with an unreadable created_at = nil, want an "+
					"error; it returned %+v", device)
			}
			if want := "approving a pairing attempt"; !strings.Contains(err.Error(), want) {
				t.Errorf("Approve() = %v, want the message to carry %q", err, want)
			}
			if want := unreadableTime; !strings.Contains(err.Error(), want) {
				t.Errorf("Approve() = %v, want the message to carry the value it could not read, %q",
					err, want)
			}
			if got, want := countRows(t, path, "device"), 0; got != want {
				t.Errorf("device holds %d rows afterwards, want %d", got, want)
			}
		})

	t.Run("approving a code no attempt holds is a miss", func(t *testing.T) {
		// Attributes checked: Approve's error against ErrNotFound, the Device returned
		// alongside it, and the rows in device afterwards.
		t.Parallel()

		db, path := openPairingIndex(t)
		// One open attempt holding a different code, so that the miss is the code and
		// not an empty table.
		newAttempt(t, db, "wohnzimmer", pairingBase)

		device, err := db.PairingAttempts().Approve(
			t.Context(), "user-code-hash-nobody-typed", pairingBase)

		if !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("Approve() with a code no attempt holds = %v, want ErrNotFound: the "+
				"contract folds unknown and expired into one 404, and this is the answer that "+
				"carries it", err)
		}
		if device.ID != "" {
			t.Errorf("Approve() returned %+v alongside %v, want the zero Device", device, err)
		}
		if got, want := countRows(t, path, "device"), 0; got != want {
			t.Errorf("device holds %d rows afterwards, want %d: a mistyped code must not mint a "+
				"credential", got, want)
		}
	})

	t.Run("approving a code more than one attempt holds is refused outright", func(t *testing.T) {
		// Attributes checked: Approve's error against ErrAmbiguousCode, the rows in
		// device afterwards, and the approval state of both attempts.
		t.Parallel()

		db, path := openPairingIndex(t)
		// The unique index is what makes this state unreachable, so the scenario drops
		// it: this is the future migration ErrAmbiguousCode was written for, staged
		// rather than waited for. Both attempts outlive the purge, so both are found.
		runDirect(t, path,
			`DROP INDEX pairing_attempt_user_code_unique`,
			`INSERT INTO pairing_attempt
			   (id, device_name, user_code_hash, device_code_hash, device_id, created_at, expires_at)
			 VALUES ('pair_one','Wohnzimmer','shared-user-code-hash','device-code-hash-one',NULL,
			         '`+storedBase+`','`+storedLater+`'),
			        ('pair_two','Küche','shared-user-code-hash','device-code-hash-two',NULL,
			         '`+storedBase+`','`+storedLater+`')`)

		device, err := db.PairingAttempts().Approve(
			t.Context(), "shared-user-code-hash", pairingBase)

		if !errors.Is(err, storage.ErrAmbiguousCode) {
			t.Fatalf("Approve() with a code two attempts hold = %v, want ErrAmbiguousCode: "+
				"picking one of them would hand the household's approval to whichever device "+
				"the query happened to return first", err)
		}
		if device.ID != "" {
			t.Errorf("Approve() returned %+v alongside %v, want the zero Device", device, err)
		}
		if got, want := countRows(t, path, "device"), 0; got != want {
			t.Errorf("device holds %d rows afterwards, want %d", got, want)
		}
		if got, want := countRows(t, path, "pairing_attempt WHERE device_id IS NOT NULL"), 0; got != want {
			t.Errorf("%d of the two attempts are approved afterwards, want %d: refusing means "+
				"neither of them was", got, want)
		}
	})

	t.Run("approving when the device cannot be minted approves nothing", func(t *testing.T) {
		// Attributes checked: the error naming the approving step and carrying the
		// staged message, the Device returned, the rows in device, and the approval
		// state of the attempt afterwards.
		t.Parallel()

		db, path := openPairingIndex(t)
		newAttempt(t, db, "wohnzimmer", pairingBase)
		// A trigger on the one statement under test: the insert that mints the
		// device. The purge's DELETE FROM device and the lookup still run, so the
		// insert is what fails — a hidden device table would stop the purge first.
		runDirect(t, path,
			`CREATE TRIGGER refuse_the_device BEFORE INSERT ON device
			 BEGIN SELECT RAISE(ABORT, 'staged: the device cannot be minted'); END`)

		device, err := db.PairingAttempts().Approve(
			t.Context(), "user-code-hash-wohnzimmer", pairingBase)

		if err == nil {
			t.Fatalf("Approve() with the device insert refused = nil, want an error; it "+
				"returned %+v", device)
		}
		if want := "approving a pairing attempt"; !strings.Contains(err.Error(), want) {
			t.Errorf("Approve() = %v, want the message to carry %q", err, want)
		}
		if want := "staged: the device cannot be minted"; !strings.Contains(err.Error(), want) {
			t.Errorf("Approve() = %v, want the message to carry %q: anything else failed "+
				"before the insert was reached", err, want)
		}
		if device.ID != "" {
			t.Errorf("Approve() returned %+v alongside %v, want the zero Device", device, err)
		}
		if got, want := countRows(t, path, "device"), 0; got != want {
			t.Errorf("device holds %d rows afterwards, want %d", got, want)
		}
		// The two writes are one fact, and this is the half that can be observed:
		// an attempt marked approved with no device to point at is the state nothing
		// else in the package expects.
		if got, want := countRows(t, path, "pairing_attempt WHERE device_id IS NOT NULL"), 0; got != want {
			t.Errorf("%d attempts are approved afterwards, want %d", got, want)
		}
	})

	t.Run("approving when the attempt cannot be marked approved takes the device with it",
		func(t *testing.T) {
			// Attributes checked: the error against ErrConflict, and the rows in device
			// afterwards.
			t.Parallel()

			db, path := openPairingIndex(t)
			newAttempt(t, db, "wohnzimmer", pairingBase)
			// A trigger on the one statement under test — the update that records the
			// approval — so that everything before it succeeds and the device insert has
			// something to be rolled back from.
			runDirect(t, path,
				`CREATE TRIGGER refuse_the_approval BEFORE UPDATE OF device_id ON pairing_attempt
				 BEGIN SELECT RAISE(ABORT, 'staged: the approval cannot be recorded'); END`)

			device, err := db.PairingAttempts().Approve(
				t.Context(), "user-code-hash-wohnzimmer", pairingBase)

			if !errors.Is(err, storage.ErrConflict) {
				t.Fatalf("Approve() with the approving update refused = %v, want ErrConflict: a "+
					"constraint the schema enforced is what this sentinel is for", err)
			}
			if device.ID != "" {
				t.Errorf("Approve() returned %+v alongside %v, want the zero Device", device, err)
			}
			if got, want := countRows(t, path, "device"), 0; got != want {
				t.Errorf("device holds %d rows afterwards, want %d: the device was minted inside "+
					"the transaction that failed, and a credential nothing points at is one "+
					"nobody can revoke", got, want)
			}
		})

	t.Run("approving an attempt something else approved first is a conflict", func(t *testing.T) {
		// Attributes checked: the error against ErrConflict, the Device returned
		// alongside it, the rows in device afterwards, and the approval state of the
		// attempt.
		t.Parallel()

		db, path := openPairingIndex(t)
		newAttempt(t, db, "wohnzimmer", pairingBase)
		// The race the conditional update exists to lose, staged so that it is not a
		// race at all: the approval lands between this transaction's own two
		// statements, which is exactly where two concurrent approvals would put it.
		// NEW.id rather than a made-up identifier, so the row it writes is one the
		// foreign key accepts and the update is refused for having nothing to match
		// rather than for pointing nowhere.
		runDirect(t, path,
			`CREATE TRIGGER approve_it_first AFTER INSERT ON device
			 BEGIN UPDATE pairing_attempt SET device_id = NEW.id WHERE device_id IS NULL; END`)

		device, err := db.PairingAttempts().Approve(
			t.Context(), "user-code-hash-wohnzimmer", pairingBase)

		if !errors.Is(err, storage.ErrConflict) {
			t.Fatalf("Approve() of an attempt approved between its own two statements = %v, "+
				"want ErrConflict: the second approval must not mint a second device for one "+
				"code", err)
		}
		if device.ID != "" {
			t.Errorf("Approve() returned %+v alongside %v, want the zero Device", device, err)
		}
		if got, want := countRows(t, path, "device"), 0; got != want {
			t.Errorf("device holds %d rows afterwards, want %d", got, want)
		}
		if got, want := countRows(t, path, "pairing_attempt WHERE device_id IS NOT NULL"), 0; got != want {
			t.Errorf("%d attempts are approved afterwards, want %d: the approval the trigger "+
				"staged is part of the same transaction, so it goes back too", got, want)
		}
	})

	t.Run("claiming against an index that has lost its pairing_attempt table is a fault",
		func(t *testing.T) {
			// Attributes checked: the error naming the claiming step and the table, and
			// the error against ErrNotFound.
			t.Parallel()

			db, path := openPairingIndex(t)
			runDirect(t, path, `ALTER TABLE pairing_attempt RENAME TO pairing_attempt_hidden`)

			device, err := db.PairingAttempts().Claim(t.Context(), storage.ClaimAttempt{
				DeviceCodeHash: "device-code-hash", TokenHash: "token-hash", Addr: pairingOpenAddr,
			}, pairingBase)

			if err == nil {
				t.Fatalf("Claim() against an index with no pairing_attempt table = nil, want an "+
					"error; it returned %+v", device)
			}
			if want := "claiming a pairing attempt"; !strings.Contains(err.Error(), want) {
				t.Errorf("Claim() = %v, want the message to carry %q", err, want)
			}
			if want := "pairing_attempt"; !strings.Contains(err.Error(), want) {
				t.Errorf("Claim() = %v, want the message to name the table it could not reach, %q",
					err, want)
			}
			if errors.Is(err, storage.ErrNotFound) {
				t.Errorf("Claim() = %v, want it not to answer ErrNotFound: that is what a device "+
					"polling with an unknown code gets, and it would end a polling loop that "+
					"should have kept going", err)
			}
		})

	t.Run("claiming when the device cannot be paired puts the attempt back", func(t *testing.T) {
		// Attributes checked: the error against ErrConflict, and the rows in
		// pairing_attempt afterwards, with their approval state.
		t.Parallel()

		db, path := openPairingIndex(t)
		newAttempt(t, db, "wohnzimmer", pairingBase)
		if _, err := db.PairingAttempts().Approve(
			t.Context(), "user-code-hash-wohnzimmer", pairingBase); err != nil {
			t.Fatalf("approving the attempt to be claimed: %v", err)
		}
		// A trigger on the pairing update alone, so the delete that consumes the
		// attempt has already succeeded when it fires. What that leaves is the state
		// worth asserting on: an attempt consumed by a claim that did not happen.
		runDirect(t, path,
			`CREATE TRIGGER refuse_the_pairing BEFORE UPDATE OF token_hash ON device
			 BEGIN SELECT RAISE(ABORT, 'staged: the device cannot be paired'); END`)

		device, err := db.PairingAttempts().Claim(t.Context(), storage.ClaimAttempt{
			DeviceCodeHash: "device-code-hash-wohnzimmer", TokenHash: "token-hash", Addr: pairingOpenAddr,
		}, pairingBase)

		if !errors.Is(err, storage.ErrConflict) {
			t.Fatalf("Claim() with the pairing update refused = %v, want ErrConflict", err)
		}
		if device.ID != "" {
			t.Errorf("Claim() returned %+v alongside %v, want the zero Device", device, err)
		}
		if got, want := countRows(t, path, "pairing_attempt WHERE device_id IS NOT NULL"), 1; got != want {
			t.Errorf("%d approved attempts are left afterwards, want %d: the delete that "+
				"consumed it is inside the transaction that failed, so the device may poll "+
				"again rather than being sent back to a household that already approved it",
				got, want)
		}
	})

	t.Run("claiming a device something else paired first is a miss", func(t *testing.T) {
		// Attributes checked: Claim's error against ErrNotFound, and the Device
		// returned alongside it.
		t.Parallel()

		db, path := openPairingIndex(t)
		newAttempt(t, db, "wohnzimmer", pairingBase)
		if _, err := db.PairingAttempts().Approve(
			t.Context(), "user-code-hash-wohnzimmer", pairingBase); err != nil {
			t.Fatalf("approving the attempt to be claimed: %v", err)
		}
		// The other race the conditional writes exist to lose: the device is paired
		// between the delete that consumes the attempt and the update that pairs it.
		// A second token on the same device is what a stolen device code would ask
		// for, and the update refuses to overwrite the first.
		runDirect(t, path,
			`CREATE TRIGGER pair_it_first AFTER DELETE ON pairing_attempt
			 BEGIN UPDATE device SET token_hash = 'someone-elses-token-hash'
			        WHERE id = OLD.device_id; END`)

		device, err := db.PairingAttempts().Claim(t.Context(), storage.ClaimAttempt{
			DeviceCodeHash: "device-code-hash-wohnzimmer", TokenHash: "token-hash", Addr: pairingOpenAddr,
		}, pairingBase)

		if !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("Claim() of a device paired between its own two statements = %v, want "+
				"ErrNotFound: two tokens for one device is the outcome that leaves a stolen "+
				"code working while the real device works too", err)
		}
		if device.ID != "" {
			t.Errorf("Claim() returned %+v alongside %v, want the zero Device", device, err)
		}
	})

	t.Run("a miss whose attempt carries an unreadable expiry is reported", func(t *testing.T) {
		// Attributes checked: the error naming the claiming step and the unreadable
		// value, and the error against ErrNotFound and ErrPendingApproval.
		t.Parallel()

		db, path := openPairingIndex(t)
		// Unapproved, so the conditional delete matches nothing and the miss has to be
		// told apart — which is the read that meets the value it cannot parse. The
		// address the claim presents is beside the point for the same reason: the
		// delete's device_id condition has already excluded this row, so open_addr
		// never decides anything here.
		runDirect(t, path,
			`INSERT INTO pairing_attempt
			   (id, device_name, user_code_hash, device_code_hash, device_id, created_at, expires_at)
			 VALUES ('pair_bad','Küche','user-code-hash','device-code-hash',NULL,
			         '`+storedBase+`','`+unreadableTime+`')`)

		device, err := db.PairingAttempts().Claim(t.Context(), storage.ClaimAttempt{
			DeviceCodeHash: "device-code-hash", TokenHash: "token-hash", Addr: pairingOpenAddr,
		}, pairingBase)

		if err == nil {
			t.Fatalf("Claim() over an attempt with an unreadable expiry = nil, want an error; "+
				"it returned %+v", device)
		}
		if want := "claiming a pairing attempt"; !strings.Contains(err.Error(), want) {
			t.Errorf("Claim() = %v, want the message to carry %q", err, want)
		}
		if want := unreadableTime; !strings.Contains(err.Error(), want) {
			t.Errorf("Claim() = %v, want the message to carry the value it could not read, %q",
				err, want)
		}
		// Expiry is the whole of the distinction between the two answers a miss can
		// have, so an expiry that cannot be read must produce neither.
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrPendingApproval) {
			t.Errorf("Claim() = %v, want neither ErrNotFound nor ErrPendingApproval: the "+
				"deadline that tells them apart is the value it could not read", err)
		}
	})

	t.Run("a miss whose attempt carries an unreadable creation time is reported", func(t *testing.T) {
		// Attributes checked: the error naming the claiming step and the unreadable
		// value, the error against ErrNotFound and ErrPendingApproval, and the
		// Device returned alongside it.
		t.Parallel()

		db, path := openPairingIndex(t)
		// Unapproved, so the conditional delete matches nothing and claimMiss reads
		// the row. The expiry is readable and still ahead, so the only value standing
		// between this miss and ErrPendingApproval is the creation time a clock gone
		// backwards is judged by (#594, #674).
		runDirect(t, path,
			`INSERT INTO pairing_attempt
			   (id, device_name, user_code_hash, device_code_hash, device_id, created_at, expires_at)
			 VALUES ('pair_bad','Küche','user-code-hash','device-code-hash',NULL,
			         '`+unreadableTime+`','`+storedLater+`')`)

		device, err := db.PairingAttempts().Claim(t.Context(), storage.ClaimAttempt{
			DeviceCodeHash: "device-code-hash", TokenHash: "token-hash", Addr: pairingOpenAddr,
		}, pairingBase)

		if err == nil {
			t.Fatalf("Claim() over an attempt with an unreadable created_at = nil, want an "+
				"error; it returned %+v", device)
		}
		if want := "claiming a pairing attempt"; !strings.Contains(err.Error(), want) {
			t.Errorf("Claim() = %v, want the message to carry %q", err, want)
		}
		if want := unreadableTime; !strings.Contains(err.Error(), want) {
			t.Errorf("Claim() = %v, want the message to carry the value it could not read, %q",
				err, want)
		}
		// A creation time that cannot be read cannot rule out an attempt minted
		// ahead of the clock, so answering pending would revive exactly what #594
		// refuses, and answering not-found would hide a damaged row as a miss.
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrPendingApproval) {
			t.Errorf("Claim() = %v, want neither ErrNotFound nor ErrPendingApproval: the "+
				"creation time that decides between them is the value it could not read", err)
		}
		if device.ID != "" {
			t.Errorf("Claim() returned %+v alongside %v, want the zero Device", device, err)
		}
	})

	t.Run("a miss whose attempt carries no expiry at all is reported", func(t *testing.T) {
		// Attributes checked: the error naming the claiming step and the null it could
		// not read, and the error against ErrNotFound and ErrPendingApproval.
		t.Parallel()

		db, path := openPairingIndex(t)
		// The schema forbids this row, so the scenario relaxes the schema: the table is
		// rebuilt exactly as 0002 and 0005 declare it but for expires_at, which loses
		// its NOT NULL. The indexes are not rebuilt with it — both statements a claim
		// issues find their row by device_code_hash either way, and what is under test
		// is the read of a column, not the plan that reached it. This is the shape a
		// migration that widened the column, or a restore from a schema that predates
		// it, would leave behind.
		//
		// open_addr and 0007's admin_issued are carried over unchanged, including
		// their defaults. Dropping either would make the claim's conditional delete
		// fail on a missing column instead, which is a different fault and would
		// take this scenario off the branch it is here for.
		runDirect(t, path,
			`DROP TABLE pairing_attempt`,
			`CREATE TABLE pairing_attempt (
			   id               TEXT NOT NULL PRIMARY KEY,
			   device_name      TEXT NOT NULL,
			   user_code_hash   TEXT NOT NULL,
			   device_code_hash TEXT NOT NULL,
			   device_id        TEXT REFERENCES device (id) ON DELETE CASCADE,
			   created_at       TEXT NOT NULL,
			   expires_at       TEXT,
			   open_addr        TEXT NOT NULL DEFAULT '',
			   admin_issued     INTEGER NOT NULL DEFAULT 0 CHECK (admin_issued IN (0, 1))
			 ) STRICT`,
			`INSERT INTO pairing_attempt
			   (id, device_name, user_code_hash, device_code_hash, device_id, created_at, expires_at)
			 VALUES ('pair_null','Küche','user-code-hash','device-code-hash',NULL,
			         '`+storedBase+`',NULL)`)

		device, err := db.PairingAttempts().Claim(t.Context(), storage.ClaimAttempt{
			DeviceCodeHash: "device-code-hash", TokenHash: "token-hash", Addr: pairingOpenAddr,
		}, pairingBase)

		if err == nil {
			t.Fatalf("Claim() over an attempt with no expiry = nil, want an error; it "+
				"returned %+v", device)
		}
		if want := "claiming a pairing attempt"; !strings.Contains(err.Error(), want) {
			t.Errorf("Claim() = %v, want the message to carry %q", err, want)
		}
		if want := "expires_at"; !strings.Contains(err.Error(), want) {
			t.Errorf("Claim() = %v, want the message to name the column it could not read, %q",
				err, want)
		}
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrPendingApproval) {
			t.Errorf("Claim() = %v, want neither ErrNotFound nor ErrPendingApproval: a row it "+
				"could not read says nothing about whether the attempt is waiting or gone", err)
		}
	})

	t.Run("each of a pending attempt's timestamps is reported by the value that could not be read",
		func(t *testing.T) {
			// Attributes checked: Pending's error per column, the error against
			// ErrNotFound, and the attempt returned alongside it.
			t.Parallel()

			cases := []struct {
				name string
				// values is created_at and expires_at, in that order, as the INSERT below
				// writes them. An unreadable expiry sorts above the base clock, so the row
				// is still on the near side of the `expires_at > ?` this query carries and
				// the scan is reached.
				values string
			}{
				{
					name:   "the created_at the attempt was opened at",
					values: `'` + unreadableTime + `', '` + storedLater + `'`,
				},
				{
					name:   "the expires_at the device is polling against",
					values: `'` + storedBase + `', '` + unreadableTime + `'`,
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					// Attributes checked: the error, the error against ErrNotFound, and
					// PairingAttempt.ID.
					t.Parallel()

					db, path := openPairingIndex(t)
					runDirect(t, path,
						`INSERT INTO pairing_attempt
						   (id, device_name, user_code_hash, device_code_hash, device_id,
						    created_at, expires_at)
						 VALUES ('pair_x','Küche','user-code-hash','device-code-hash',NULL,`+
							tc.values+`)`)

					attempt, err := db.PairingAttempts().Pending(
						t.Context(), "device-code-hash", pairingBase)

					if err == nil {
						t.Fatalf("Pending() over an attempt with an unreadable %s = nil, want an "+
							"error; it returned %+v", tc.name, attempt)
					}
					if want := "reading a pairing attempt"; !strings.Contains(err.Error(), want) {
						t.Errorf("Pending() = %v, want the message to carry %q", err, want)
					}
					if want := unreadableTime; !strings.Contains(err.Error(), want) {
						t.Errorf("Pending() = %v, want the message to carry the value it could not "+
							"read, %q", err, want)
					}
					if errors.Is(err, storage.ErrNotFound) {
						t.Errorf("Pending() = %v, want it not to answer ErrNotFound: a device told "+
							"its attempt is gone stops polling and starts pairing again", err)
					}
					if attempt.ID != "" {
						t.Errorf("Pending() returned %+v alongside %v, want the zero attempt",
							attempt, err)
					}
				})
			}
		})
}
