package storage

import (
	"context"
	"fmt"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// UserRepo reads the profiles playback progress belongs to.
//
// It has no write method, and that is not an omission. The one profile that
// exists is inserted by the first migration, precisely so that nothing has to
// create it at startup and progress has a referent from the moment the schema
// does. Creating profiles becomes possible when there is a way to tell them
// apart, which is device pairing.
type UserRepo struct {
	// db is the open index.
	db *DB
}

// Household returns the single profile every paired device shares today.
//
// Callers use this rather than the constant directly, so that the day a token
// resolves to a chosen profile there is one function to change instead of every
// call site that needed to know whose progress it was writing.
func (r *UserRepo) Household(ctx context.Context) (library.User, error) {
	return r.Get(ctx, library.HouseholdUserID)
}

// Get returns one profile by identifier, or ErrNotFound.
func (r *UserRepo) Get(ctx context.Context, id string) (library.User, error) {
	var (
		user      library.User
		createdAt string
	)
	err := r.db.reader.QueryRowContext(ctx,
		`SELECT id, name, created_at FROM user WHERE id = ?`, id).
		Scan(&user.ID, &user.Name, &createdAt)
	if err != nil {
		return library.User{}, fmt.Errorf("reading a profile: %w", translate(err))
	}

	if user.CreatedAt, err = parseTime(createdAt); err != nil {
		return library.User{}, fmt.Errorf("reading a profile: %w", err)
	}
	return user, nil
}
