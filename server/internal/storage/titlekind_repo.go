package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// KindChange is one file a scan has indexed as a different kind of title than
// before: a film that is now tagged as an episode, or the reverse (#601).
type KindChange struct {
	// MediaFileID is the file both the old and the new title play from.
	MediaFileID string
	// To is the kind the file now is. Its row is expected to be written
	// already; the other kind's row is the one that goes.
	To library.ItemType
}

// titleTables maps a kind to the table its titles live in. Both names are
// constants, never input, so splicing them into a statement is safe.
var titleTables = map[library.ItemType]string{
	library.ItemMovie:   "movie",
	library.ItemEpisode: "episode",
}

// SettleKinds finishes moving each changed file from its old kind to its new
// one: the playback positions recorded against the old title move onto the
// new one, and the old title's row is deleted.
//
// A position is the one thing a rescan cannot rebuild, so it is carried over
// rather than orphaned the way a deleted title's would be. Where one profile
// already has a position on both rows — it played the new title between the
// scan writing it and this call — the more recently written of the two is
// kept, since that is the one the profile would expect to resume from.
//
// A change whose new row is not there is skipped, old row and positions alike:
// the scan withheld or refused the new title, and the old one keeps the file
// playable until a later scan settles it. So is one whose old row is already
// gone. It returns the changes it applied, in the order given, so the caller
// knows which old titles are gone. The whole batch is one transaction, so a
// failure leaves every change unapplied, and returns none, rather than some
// positions moved and others not. An empty batch opens no transaction.
func (r *MediaFileRepo) SettleKinds(ctx context.Context, changes []KindChange) ([]KindChange, error) {
	if len(changes) == 0 {
		return nil, nil
	}
	var settled []KindChange
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		// Reset rather than accumulated across runs of this closure, for the
		// reason TombstoneMany's remaining is a fresh cursor.
		settled = nil
		for _, change := range changes {
			applied, err := settleKind(ctx, tx, change)
			if err != nil {
				return err
			}
			if applied {
				settled = append(settled, change)
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("moving titles that changed kind: %w", err)
	}
	return settled, nil
}

// settleKind applies one KindChange inside SettleKinds' transaction, and
// reports whether there was anything to apply.
func settleKind(ctx context.Context, tx *sql.Tx, change KindChange) (bool, error) {
	from := library.ItemMovie
	if change.To == library.ItemMovie {
		from = library.ItemEpisode
	}
	toTable, ok := titleTables[change.To]
	if !ok {
		return false, fmt.Errorf("unknown title kind %q", change.To)
	}
	fromTable := titleTables[from]

	newID, found, err := titleOf(ctx, tx, toTable, change.MediaFileID)
	if err != nil || !found {
		return false, err
	}
	oldID, found, err := titleOf(ctx, tx, fromTable, change.MediaFileID)
	if err != nil || !found {
		return false, err
	}

	// A profile with a position on both rows keeps the newer one. The old row's
	// goes first when it is not the newer; one still standing after this is
	// newer, and the REPLACE below lets it overwrite the new row's. updated_at
	// is fixed-width UTC text (formatTime), so comparing it as text compares
	// the times.
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM progress AS o
		 WHERE o.item_type = ? AND o.item_id = ?
		   AND EXISTS (SELECT 1 FROM progress AS n
		                WHERE n.user_id = o.user_id AND n.item_type = ? AND n.item_id = ?
		                  AND n.updated_at >= o.updated_at)`,
		string(from), oldID, string(change.To), newID); err != nil {
		return false, err
	}
	// OR REPLACE resolves a clash on progress' primary key (user_id, item_type,
	// item_id, 0001); a plain UPDATE would abort the whole batch on it.
	if _, err := tx.ExecContext(ctx,
		`UPDATE OR REPLACE progress SET item_type = ?, item_id = ? WHERE item_type = ? AND item_id = ?`,
		string(change.To), newID, string(from), oldID); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM `+fromTable+` WHERE id = ?`, oldID); err != nil { //nolint:gosec // fromTable is one of this package's titleTables names; the id is bound
		return false, err
	}
	return true, nil
}

// titleOf returns the id of the row in table that plays from mediaFileID, and
// whether there is one.
func titleOf(ctx context.Context, tx *sql.Tx, table, mediaFileID string) (string, bool, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT id FROM `+table+` WHERE media_file_id = ?`, mediaFileID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return id, true, nil
}

// DropTitles deletes the movie and episode rows playing from the given files,
// for files a scan found tagged as a kind this server does not index (#601).
//
// The media_file rows stay, so an unchanged file is not probed again on every
// scan only to be skipped again. Positions recorded against a dropped title
// stay too, unreachable through any listing, for ProgressRepo's reason: a
// position is never destroyed because the title it names went away. A season
// or series this empties is left to the scan's own prune.
//
// One transaction, chunked by tombstoneManyChunkSize to stay under SQLite's
// bound-parameter ceiling. An empty mediaFileIDs opens no transaction.
func (r *MediaFileRepo) DropTitles(ctx context.Context, mediaFileIDs []string) error {
	if len(mediaFileIDs) == 0 {
		return nil
	}
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		for start := 0; start < len(mediaFileIDs); start += tombstoneManyChunkSize {
			chunk := mediaFileIDs[start:min(start+tombstoneManyChunkSize, len(mediaFileIDs))]
			args := make([]any, len(chunk))
			for i, id := range chunk {
				args[i] = id
			}
			// Every title table, from the one list SettleKinds reads too; the
			// order is immaterial, since neither table references the other.
			for _, table := range titleTables {
				if _, err := tx.ExecContext(ctx,
					`DELETE FROM `+table+` WHERE media_file_id IN (`+placeholders(len(chunk))+`)`, args...); err != nil { //nolint:gosec // table ranges over titleTables' literal names and placeholders emits only ?s
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("dropping titles of kinds not indexed: %w", err)
	}
	return nil
}
