// Tests for auth.Service.ApproveAs: approving a pairing on behalf of a Home
// Assistant user and recording who it was — issue #1295, ADR 0038.
//
// Package auth_test, over a real index, for the reasons service_test.go gives.
// The api package decides whether a request's identity is believed and reduces
// the name to one line; this layer is handed an approver and only has to carry
// it onto the device and back out through every read.
//
// Scenarios:
//  1. ApproveAs records the approver — checks: Device.Approver on the device
//     ApproveAs returns, on the matching List entry, and on the device Claim
//     returns and Device resolves the claimed token to
//  2. Approve records none — checks: Device.Approver on the device Approve
//     returns and on its List entry, beside a device ApproveAs approved
//  3. ApproveAs refuses what Approve refuses — checks: ApproveAs's error for a
//     code nobody issued (ErrUnknownAttempt) and for one already approved
//     (ErrAlreadyResolved), and the zero Device returned with each
//
// Out of scope:
//   - Which requests carry an approver and what its name is reduced to. That is
//     the api package's, in pairing_approver_test.go.
//   - The stored columns. storage's pairing_approver_test.go reads them back.
package auth_test

import (
	"errors"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/library"
)

// testApprover is the Home Assistant user the scenarios approve as. A name
// outside ASCII, so a layer that mangled it on the way through would show.
var testApprover = library.HomeAssistantUser{UserID: "4c1d6e0b9a2f47b8a3e5d7c9f1b2a4e6", Name: "Zoë"}

// listedApprover returns the Approver List reports for the device id, failing
// the test when List does not carry that device.
func listedApprover(t *testing.T, service *auth.Service, id string) *library.HomeAssistantUser {
	t.Helper()

	devices, err := service.List(t.Context())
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

// assertApprover checks that got is the approver want, naming where got was
// read from in the failure.
func assertApprover(t *testing.T, where string, got *library.HomeAssistantUser, want library.HomeAssistantUser) {
	t.Helper()

	if got == nil {
		t.Errorf("%s: Device.Approver = nil, want %+v — the approver is what an administrator "+
			"reads before revoking", where, want)
		return
	}
	if *got != want {
		t.Errorf("%s: Device.Approver = %+v, want %+v", where, *got, want)
	}
}

// TestServiceApproveAs checks ApproveAs. See the file header for the scenario
// list.
func TestServiceApproveAs(t *testing.T) {
	t.Parallel()

	t.Run("ApproveAs records the approver", func(t *testing.T) {
		// Attributes checked: Device.Approver from ApproveAs, from List, from
		// Claim, and from Device for the claimed token.
		t.Parallel()

		service, _, _ := newService(t, auth.Options{})
		ctx := t.Context()

		session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}

		approved, err := service.ApproveAs(ctx, session.UserCode, testApprover)
		if err != nil {
			t.Fatalf("ApproveAs() = %v, want the device it approved", err)
		}
		assertApprover(t, "ApproveAs", approved.Approver, testApprover)
		assertApprover(t, "List", listedApprover(t, service, approved.ID), testApprover)

		token, claimed, err := service.Claim(ctx, auth.ClaimRequest{DeviceCode: session.DeviceCode, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Claim() = %v, want a token", err)
		}
		// Collecting the token does not erase who let the device in.
		assertApprover(t, "Claim", claimed.Approver, testApprover)

		resolved, err := service.Device(ctx, token)
		if err != nil {
			t.Fatalf("Device() = %v, want the device the token was issued to", err)
		}
		assertApprover(t, "Device", resolved.Approver, testApprover)
	})

	t.Run("Approve records none", func(t *testing.T) {
		// Attributes checked: Device.Approver from Approve and from List, beside
		// a device ApproveAs approved.
		t.Parallel()

		service, _, _ := newService(t, auth.Options{})
		ctx := t.Context()

		byAdmin, err := service.Start(ctx, auth.StartRequest{DeviceName: "By the admin token", Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}
		byUser, err := service.Start(ctx, auth.StartRequest{DeviceName: "By a user", Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}

		admin, err := service.Approve(ctx, byAdmin.UserCode)
		if err != nil {
			t.Fatalf("Approve() = %v, want the device it approved", err)
		}
		if admin.Approver != nil {
			t.Errorf("Approve: Device.Approver = %+v, want nil — the admin token is no Home Assistant user",
				*admin.Approver)
		}

		// Approved second, so a recorded approver leaking onto every row would
		// show on the admin's device below.
		user, err := service.ApproveAs(ctx, byUser.UserCode, testApprover)
		if err != nil {
			t.Fatalf("ApproveAs() = %v, want the device it approved", err)
		}

		if got := listedApprover(t, service, admin.ID); got != nil {
			t.Errorf("List: the admin-approved device has Approver = %+v, want nil", *got)
		}
		assertApprover(t, "List", listedApprover(t, service, user.ID), testApprover)
	})

	t.Run("ApproveAs refuses what Approve refuses", func(t *testing.T) {
		// Attributes checked: ApproveAs's error for an unissued code and for an
		// approved one, and the zero Device returned with each.
		t.Parallel()

		service, _, _ := newService(t, auth.Options{})
		ctx := t.Context()

		device, err := service.ApproveAs(ctx, "ZZZZ-ZZZZ", testApprover)
		if !errors.Is(err, auth.ErrUnknownAttempt) {
			t.Errorf("ApproveAs() of an unissued code = %v, want ErrUnknownAttempt", err)
		}
		if device != (library.Device{}) {
			t.Errorf("ApproveAs() of an unissued code returned %+v, want the zero Device", device)
		}

		session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}
		if _, err := service.Approve(ctx, session.UserCode); err != nil {
			t.Fatalf("Approve() = %v, want the device it approved", err)
		}
		device, err = service.ApproveAs(ctx, session.UserCode, testApprover)
		if !errors.Is(err, auth.ErrAlreadyResolved) {
			t.Errorf("ApproveAs() of an approved code = %v, want ErrAlreadyResolved", err)
		}
		if device != (library.Device{}) {
			t.Errorf("ApproveAs() of an approved code returned %+v, want the zero Device", device)
		}
	})
}
