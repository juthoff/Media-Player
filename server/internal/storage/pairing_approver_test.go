// Tests for recording who approved a device — PairingRepo.ApproveBy and the
// approver every device read returns, issue #1295, ADR 0038, over migration
// 0020's two nullable columns, device.approver_user_id and device.approver_name.
//
// Package storage_test, against a real migrated index, for the reasons
// pairing_test.go gives. The approver is handed in already validated: which
// requests carry one and what its name is reduced to is internal/api's.
//
// Scenarios:
//  1. ApproveBy records the approver on the device it mints — checks:
//     Device.Approver as ApproveBy returns it and as List returns it, and the
//     approver_user_id and approver_name stored in the row
//  2. the approver outlives the claim — checks: Device.Approver as Claim
//     returns it, as ByToken returns it for the claimed token, and as List
//     returns it afterwards
//  3. a device nobody approved through Home Assistant has no approver — checks:
//     Device.Approver as Approve and Issue return it and as List returns each,
//     beside one ApproveBy approved, and both columns NULL in their rows
//  4. ApproveBy refuses what Approve refuses — checks: its error for a code no
//     attempt holds (ErrNotFound) and for one already approved (ErrConflict),
//     and that the refused second approval minted no device
//  5. a row's approver columns are read as no approver unless the id is set —
//     checks, per pair of stored columns (an empty id beside a name, a NULL id
//     beside a name, an id beside a NULL name, an id beside an empty name):
//     Device.Approver as List returns it
//  6. ApproveBy when the device cannot be minted approves nothing — checks: its
//     error carries the staged INSERT failure, the Device returned is the zero
//     one, device holds no row, and the attempt is still unapproved
//  7. ApproveBy with an empty UserID approves nothing, issue #1563 — checks:
//     its error is neither ErrNotFound nor ErrConflict and names the missing
//     user id, the Device returned is the zero one, device holds no row, the
//     attempt is still unapproved, and a later ApproveBy with a user id
//     approves it and records that approver
//
// Out of scope:
//   - The column list itself, which pairing_test.go's scenario 1 pins with the
//     rest of the device table.
//   - A read that fails partway through the list, which identity_failures_test.go
//     stages over a view that restates these columns.
package storage_test

import (
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// pairingApprover is the Home Assistant user the scenarios approve as. Its
// name is outside ASCII so a column that mangled it would show.
var pairingApprover = library.HomeAssistantUser{UserID: "4c1d6e0b9a2f47b8a3e5d7c9f1b2a4e6", Name: "Zoë"}

// listedDeviceApprover returns the Approver List reports for the device id,
// failing the test when List does not carry it.
func listedDeviceApprover(t *testing.T, db *storage.DB, id string) *library.HomeAssistantUser {
	t.Helper()

	devices, err := db.Devices().List(t.Context())
	if err != nil {
		t.Fatalf("List() = %v, want the devices", err)
	}
	for _, device := range devices {
		if device.ID == id {
			return device.Approver
		}
	}
	t.Fatalf("List() does not carry device %q", id)
	return nil
}

// checkApprover checks that got is the approver want, naming where got was
// read from in the failure.
func checkApprover(t *testing.T, where string, got *library.HomeAssistantUser, want library.HomeAssistantUser) {
	t.Helper()

	if got == nil {
		t.Errorf("%s: Device.Approver = nil, want %+v", where, want)
		return
	}
	if *got != want {
		t.Errorf("%s: Device.Approver = %+v, want %+v", where, *got, want)
	}
}

// storedApprover reads a device row's two approver columns as the index holds
// them, through a connection of the test's own, so a value the repository
// derived on the way out is told apart from one that was written.
func storedApprover(t *testing.T, path, id string) (userID, name sql.NullString) {
	t.Helper()

	if err := openRaw(t, path).QueryRow(
		`SELECT approver_user_id, approver_name FROM device WHERE id = ?`, id).Scan(&userID, &name); err != nil {
		t.Fatalf("reading the approver columns of device %q: %v", id, err)
	}
	return userID, name
}

// TestPairingApprover checks ApproveBy and the approver every device read
// returns. See the file header for the scenario list.
func TestPairingApprover(t *testing.T) {
	t.Parallel()

	t.Run("ApproveBy records the approver on the device it mints", func(t *testing.T) {
		// Attributes checked: Device.Approver from ApproveBy and List, and the two
		// stored columns.
		t.Parallel()

		db, path := openPairingIndex(t)
		newAttempt(t, db, "living-room", pairingBase)

		approved, err := db.PairingAttempts().ApproveBy(t.Context(), "user-code-hash-living-room",
			pairingApprover, pairingBase)
		if err != nil {
			t.Fatalf("ApproveBy() = %v, want the device it minted", err)
		}
		checkApprover(t, "ApproveBy", approved.Approver, pairingApprover)
		checkApprover(t, "List", listedDeviceApprover(t, db, approved.ID), pairingApprover)

		userID, name := storedApprover(t, path, approved.ID)
		if !userID.Valid || userID.String != pairingApprover.UserID {
			t.Errorf("approver_user_id = %+v, want %q", userID, pairingApprover.UserID)
		}
		if !name.Valid || name.String != pairingApprover.Name {
			t.Errorf("approver_name = %+v, want %q", name, pairingApprover.Name)
		}
	})

	t.Run("the approver outlives the claim", func(t *testing.T) {
		// Attributes checked: Device.Approver from Claim, ByToken and List.
		t.Parallel()

		db, _ := openPairingIndex(t)
		ctx := t.Context()
		newAttempt(t, db, "living-room", pairingBase)

		approved, err := db.PairingAttempts().ApproveBy(ctx, "user-code-hash-living-room",
			pairingApprover, pairingBase)
		if err != nil {
			t.Fatalf("ApproveBy() = %v, want the device it minted", err)
		}

		// Claim reads the row back; the UPDATE it makes names the token columns
		// only, and an approver lost there would vanish from every later read.
		claimed, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
			DeviceCodeHash: "device-code-hash-living-room",
			TokenHash:      "token-hash-living-room",
			Addr:           pairingOpenAddr,
		}, pairingBase.Add(time.Minute))
		if err != nil {
			t.Fatalf("Claim() = %v, want the paired device", err)
		}
		checkApprover(t, "Claim", claimed.Approver, pairingApprover)

		resolved, err := db.Devices().ByToken(ctx, "token-hash-living-room")
		if err != nil {
			t.Fatalf("ByToken() = %v, want the device the claim paired", err)
		}
		checkApprover(t, "ByToken", resolved.Approver, pairingApprover)
		checkApprover(t, "List", listedDeviceApprover(t, db, approved.ID), pairingApprover)
	})

	t.Run("a device nobody approved through Home Assistant has no approver", func(t *testing.T) {
		// Attributes checked: Device.Approver from Approve, Issue and List, beside
		// one ApproveBy approved, and both columns NULL in their rows.
		t.Parallel()

		db, path := openPairingIndex(t)
		ctx := t.Context()
		newAttempt(t, db, "by-admin", pairingBase)
		newAttempt(t, db, "by-user", pairingBase)

		admin, err := db.PairingAttempts().Approve(ctx, "user-code-hash-by-admin", pairingBase)
		if err != nil {
			t.Fatalf("Approve() = %v, want the device it minted", err)
		}
		_, issued, err := db.PairingAttempts().Issue(ctx,
			labelledAttempt("issued", otherOpenAddr, pairingLifetime), pairingBase)
		if err != nil {
			t.Fatalf("Issue() = %v, want the device it minted", err)
		}
		// Approved last, so an approver written onto every row rather than the
		// one minted would show on the two above.
		user, err := db.PairingAttempts().ApproveBy(ctx, "user-code-hash-by-user", pairingApprover, pairingBase)
		if err != nil {
			t.Fatalf("ApproveBy() = %v, want the device it minted", err)
		}

		for _, unapproved := range []struct {
			name   string
			device library.Device
		}{
			{name: "Approve", device: admin},
			{name: "Issue", device: issued},
		} {
			if unapproved.device.Approver != nil {
				t.Errorf("%s: Device.Approver = %+v, want nil", unapproved.name, *unapproved.device.Approver)
			}
			if got := listedDeviceApprover(t, db, unapproved.device.ID); got != nil {
				t.Errorf("List: the device %s minted has Approver = %+v, want nil", unapproved.name, *got)
			}
			userID, name := storedApprover(t, path, unapproved.device.ID)
			if userID.Valid || name.Valid {
				t.Errorf("the device %s minted stores approver_user_id = %+v and approver_name = %+v, "+
					"want both NULL", unapproved.name, userID, name)
			}
		}
		checkApprover(t, "List", listedDeviceApprover(t, db, user.ID), pairingApprover)
	})

	t.Run("ApproveBy refuses what Approve refuses", func(t *testing.T) {
		// Attributes checked: ApproveBy's error for an unknown code and for an
		// approved one, and the rows in device after the second.
		t.Parallel()

		db, path := openPairingIndex(t)
		ctx := t.Context()

		if _, err := db.PairingAttempts().ApproveBy(ctx, "user-code-hash-nobody", pairingApprover,
			pairingBase); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("ApproveBy() of a code no attempt holds = %v, want ErrNotFound", err)
		}

		newAttempt(t, db, "living-room", pairingBase)
		if _, err := db.PairingAttempts().Approve(ctx, "user-code-hash-living-room", pairingBase); err != nil {
			t.Fatalf("Approve() = %v, want the device it minted", err)
		}
		if _, err := db.PairingAttempts().ApproveBy(ctx, "user-code-hash-living-room", pairingApprover,
			pairingBase); !errors.Is(err, storage.ErrConflict) {
			t.Errorf("ApproveBy() of an approved attempt = %v, want ErrConflict", err)
		}
		if got, want := countRows(t, path, "device"), 1; got != want {
			t.Errorf("device holds %d rows after the refused approval, want %d", got, want)
		}
	})

	t.Run("a row's approver columns are read as no approver unless the id is set", func(t *testing.T) {
		t.Parallel()

		// mintDevice writes both columns or neither, so none of these rows is one
		// this package writes. They are what a hand edit or a later writer could
		// leave, and the read decides from the id alone: a name nobody's id backs
		// is no approver, and an id with no name is shown by its id.
		tests := []struct {
			name string
			// userID and userName are the approver_user_id and approver_name
			// stored in the row.
			userID, userName sql.NullString
			// want is the Device.Approver List returns, nil for none.
			want *library.HomeAssistantUser
		}{
			{
				name:     "an empty id beside a name",
				userID:   sql.NullString{String: "", Valid: true},
				userName: sql.NullString{String: pairingApprover.Name, Valid: true},
				want:     nil,
			},
			{
				name:     "a NULL id beside a name",
				userName: sql.NullString{String: pairingApprover.Name, Valid: true},
				want:     nil,
			},
			{
				name:   "an id beside a NULL name, so the id stands in",
				userID: sql.NullString{String: pairingApprover.UserID, Valid: true},
				want:   &library.HomeAssistantUser{UserID: pairingApprover.UserID, Name: pairingApprover.UserID},
			},
			{
				name:     "an id beside an empty name, so the id stands in",
				userID:   sql.NullString{String: pairingApprover.UserID, Valid: true},
				userName: sql.NullString{String: "", Valid: true},
				want:     &library.HomeAssistantUser{UserID: pairingApprover.UserID, Name: pairingApprover.UserID},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Device.Approver from List.
				t.Parallel()

				db, path := openPairingIndex(t)
				newAttempt(t, db, "living-room", pairingBase)
				device, err := db.PairingAttempts().Approve(t.Context(), "user-code-hash-living-room", pairingBase)
				if err != nil {
					t.Fatalf("Approve() = %v, want the device it minted", err)
				}
				if _, err := openRaw(t, path).Exec(
					`UPDATE device SET approver_user_id = ?, approver_name = ? WHERE id = ?`,
					tc.userID, tc.userName, device.ID); err != nil {
					t.Fatalf("writing the approver columns of device %q: %v", device.ID, err)
				}

				got := listedDeviceApprover(t, db, device.ID)
				if tc.want == nil {
					if got != nil {
						t.Errorf("List: Device.Approver = %+v, want nil", *got)
					}
					return
				}
				checkApprover(t, "List", got, *tc.want)
			})
		}
	})

	t.Run("ApproveBy when the device cannot be minted approves nothing", func(t *testing.T) {
		// Attributes checked: ApproveBy's error, the Device it returns, the rows in
		// device, and the approval state of the attempt.
		t.Parallel()

		db, path := openPairingIndex(t)
		newAttempt(t, db, "living-room", pairingBase)
		// A trigger on the one statement under test: the insert that writes the
		// device and its approver. Everything before it — the purge, the lookup —
		// still runs, so this is the step that fails.
		runDirect(t, path,
			`CREATE TRIGGER refuse_the_device BEFORE INSERT ON device
			 BEGIN SELECT RAISE(ABORT, 'staged: the device cannot be minted'); END`)

		device, err := db.PairingAttempts().ApproveBy(t.Context(), "user-code-hash-living-room",
			pairingApprover, pairingBase)
		if err == nil {
			t.Fatalf("ApproveBy() with the device insert refused = nil, want an error; it returned %+v", device)
		}
		if want := "staged: the device cannot be minted"; !strings.Contains(err.Error(), want) {
			t.Errorf("ApproveBy() = %v, want the message to carry %q", err, want)
		}
		if device.ID != "" || device.Approver != nil {
			t.Errorf("ApproveBy() returned %+v alongside %v, want the zero Device", device, err)
		}
		if got, want := countRows(t, path, "device"), 0; got != want {
			t.Errorf("device holds %d rows afterwards, want %d", got, want)
		}
		if got, want := countRows(t, path, "pairing_attempt WHERE device_id IS NOT NULL"), 0; got != want {
			t.Errorf("%d attempts are approved afterwards, want %d", got, want)
		}
	})

	t.Run("ApproveBy with an empty UserID approves nothing", func(t *testing.T) {
		// Attributes checked: ApproveBy's error, the Device it returns, the rows in
		// device, the approval state of the attempt, and Device.Approver from a
		// later ApproveBy of the same attempt.
		t.Parallel()

		db, path := openPairingIndex(t)
		ctx := t.Context()
		newAttempt(t, db, "living-room", pairingBase)

		// A name with no id behind it is what a request whose Home Assistant
		// identity lost its user id would hand over; the read side would show
		// such a device as unapproved, so the write must not mint one.
		noUserID := library.HomeAssistantUser{UserID: "", Name: pairingApprover.Name}
		device, err := db.PairingAttempts().ApproveBy(ctx, "user-code-hash-living-room", noUserID, pairingBase)
		if err == nil {
			t.Fatalf("ApproveBy() with an empty UserID = nil, want an error; it returned %+v", device)
		}
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrConflict) {
			t.Errorf("ApproveBy() with an empty UserID = %v, want neither ErrNotFound nor ErrConflict", err)
		}
		for _, want := range []string{"approving a pairing attempt", "approver has no user id"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("ApproveBy() = %v, want the message to carry %q", err, want)
			}
		}
		if device.ID != "" || device.Approver != nil {
			t.Errorf("ApproveBy() returned %+v alongside %v, want the zero Device", device, err)
		}
		if got, want := countRows(t, path, "device"), 0; got != want {
			t.Errorf("device holds %d rows afterwards, want %d", got, want)
		}
		if got, want := countRows(t, path, "pairing_attempt WHERE device_id IS NOT NULL"), 0; got != want {
			t.Errorf("%d attempts are approved afterwards, want %d", got, want)
		}

		// The refusal left the attempt open, so the approver it was meant for can
		// still approve it.
		approved, err := db.PairingAttempts().ApproveBy(ctx, "user-code-hash-living-room", pairingApprover, pairingBase)
		if err != nil {
			t.Fatalf("ApproveBy() after the refused approval = %v, want the device it minted", err)
		}
		checkApprover(t, "ApproveBy", approved.Approver, pairingApprover)
	})
}
