// Tests for requireAffected, the check every conditional write in the identity
// repositories runs on its statement's result: DeviceRepo.Revoke's delete, and
// PairingRepo.Approve's and Claim's guarded updates.
//
// Placement note: this file is `package storage` rather than `package
// storage_test`, for translate_test.go's reason. The subject is unexported, and
// one of its two decisions is unreachable from the exported surface:
// modernc.org/sqlite's result returns the count it captured at Exec time with a
// nil error on every path, so no index state makes RowsAffected fail. A fake
// sql.Result handed to the helper directly is the only way to put that branch
// under test without making the driver substitutable in production code.
//
// Scenarios:
//  1. a RowsAffected error comes back as it was, not as the miss — checks: the
//     returned error by identity, and that errors.Is against the miss does not
//     hold
//  2. no row affected is the caller's miss — checks: the returned error against
//     the miss by identity, for ErrNotFound and for ErrConflict
//  3. a row affected is success — checks: the returned error against nil, for
//     one row and for several
//  4. a count of zero alongside an error is the error — checks: the returned
//     error by identity, and that errors.Is against the miss does not hold
//
// Out of scope:
//   - Whether each of the three call sites routes through this helper. Their
//     miss answers are what pairing_test.go and identity_failures_test.go
//     already pin — revoking an unknown device is ErrNotFound,
//     a raced approval is ErrConflict, a claim against a device paired first is
//     ErrNotFound — and a site that dropped the helper would have to re-derive
//     each of those to stay green.
//   - The RowsAffected reads in series_repo.go, season_repo.go and
//     mediafile_repo.go. Those use the count itself rather than turning zero into
//     a sentinel; catalog_failures_test.go explains why the first two return
//     their error on a path the suite already takes.
package storage

import (
	"errors"
	"testing"
)

// fakeResult is a sql.Result whose RowsAffected answers whatever the scenario
// stages, error included — the answer the real driver never gives.
type fakeResult struct {
	// affected is the count RowsAffected reports.
	affected int64
	// err is the error RowsAffected reports alongside it.
	err error
}

// LastInsertId is never consulted by requireAffected, and fails loudly in case
// that ever changes without this fake being revisited.
func (r fakeResult) LastInsertId() (int64, error) {
	return 0, errors.New("fakeResult: LastInsertId is not staged")
}

// RowsAffected reports the staged count and error.
func (r fakeResult) RowsAffected() (int64, error) {
	return r.affected, r.err
}

// TestRequireAffected covers both of requireAffected's decisions and the order
// they are taken in. See the file header for the scenario list and for why this
// test is in-package.
func TestRequireAffected(t *testing.T) {
	t.Parallel()

	// errUnreadable stands in for the RowsAffected failure the real driver never
	// produces.
	errUnreadable := errors.New("staged: the affected row count cannot be read")

	t.Run("a RowsAffected error comes back as it was, not as the miss", func(t *testing.T) {
		// Attributes checked: the returned error by identity, and errors.Is against
		// the miss.
		t.Parallel()

		got := requireAffected(fakeResult{affected: 1, err: errUnreadable}, ErrNotFound)

		if got != errUnreadable {
			t.Errorf("requireAffected(a failing result) = %v, want the result's own error "+
				"back: a count that could not be read establishes nothing, and Revoke wraps "+
				"whatever this returns", got)
		}
		if errors.Is(got, ErrNotFound) {
			t.Errorf("requireAffected(a failing result) = %v, want it not to answer the miss: "+
				"a handler renders ErrNotFound as an unknown device, which would hide a "+
				"broken index", got)
		}
	})

	t.Run("no row affected is the caller's miss", func(t *testing.T) {
		// Attributes checked: the returned error against the miss by identity.
		t.Parallel()

		cases := []struct {
			name string
			// miss is the sentinel the call site hands in for zero rows.
			miss error
		}{
			{name: "ErrNotFound, as Revoke and Claim pass it", miss: ErrNotFound},
			{name: "ErrConflict, as Approve passes it", miss: ErrConflict},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the returned error against the miss by identity.
				t.Parallel()

				// Identity rather than errors.Is: each caller wraps or translates the
				// result itself, and a sentinel already wrapped here would be wrapped
				// twice by the time it reached a handler.
				if got := requireAffected(fakeResult{affected: 0}, tc.miss); got != tc.miss {
					t.Errorf("requireAffected(no rows, %v) = %v, want the miss itself", tc.miss, got)
				}
			})
		}
	})

	t.Run("a row affected is success", func(t *testing.T) {
		// Attributes checked: the returned error against nil.
		t.Parallel()

		cases := []struct {
			name string
			// affected is the count staged on the result.
			affected int64
		}{
			{name: "one row, as every caller's keyed statement affects", affected: 1},
			{name: "several rows", affected: 3},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the returned error against nil.
				t.Parallel()

				if got := requireAffected(fakeResult{affected: tc.affected}, ErrNotFound); got != nil {
					t.Errorf("requireAffected(%d rows) = %v, want nil", tc.affected, got)
				}
			})
		}
	})

	t.Run("a count of zero alongside an error is the error", func(t *testing.T) {
		// Attributes checked: the returned error by identity, and errors.Is against
		// the miss.
		t.Parallel()

		// The order of the two checks, pinned. A failing RowsAffected may still
		// hand back a zero count, and reading that zero first would report the
		// failure as a miss.
		got := requireAffected(fakeResult{affected: 0, err: errUnreadable}, ErrConflict)

		if got != errUnreadable {
			t.Errorf("requireAffected(zero rows and an error) = %v, want the error: the "+
				"count is meaningless when it could not be read", got)
		}
		if errors.Is(got, ErrConflict) {
			t.Errorf("requireAffected(zero rows and an error) = %v, want it not to answer "+
				"the miss", got)
		}
	})
}
