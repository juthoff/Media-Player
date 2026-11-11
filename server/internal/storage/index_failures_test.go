// Tests for the failure paths of the four repositories the catalogue's own
// tests left — MediaFileRepo, ImageRepo, UnmatchedFileRepo and ProgressRepo, in
// mediafile_repo.go, image_repo.go, unmatched_repo.go and progress_repo.go.
//
// These four are what a scan writes and what a household watches: the indexed
// files a rescan compares against, the frames the thumbnail sweep is allowed to
// delete, the files a scan could not place, and the one table in the whole index
// that a rescan cannot rebuild. What each does successfully is already covered —
// repository_test.go drives the walk, the batch write, the batch removal,
// continue-watching and the unmatched report, and image_test.go drives the live
// picture set. What was left uncovered is the other half of nearly every method:
// the branch taken when a statement cannot run, a row read back cannot be
// understood, or a read that began well fails on a later row.
//
// The stakes differ per repository and each scenario says so where it matters.
// A listing that silently comes back short is the expensive shape here: a short
// media_file listing is a scan told the files it did not see have vanished, and
// a short ReferencedIDs is the thumbnail sweep unlinking frames rows still name.
//
// Staging reuses the devices identity_failures_test.go established and
// catalog_failures_test.go refined, unchanged — runDirect for statements no
// repository would issue, queryPlan for the streaming reads whose branch depends
// on the plan, unreadableAdded and unreadableUpdated for a timestamp column that
// parseTime refuses, missingTable for a name ALTER TABLE ... RENAME took away,
// and overflowLiteral in a view for a read that fails on its second row. Two
// additions are this file's, and each is explained where it is declared:
// unreadableProbed, a third distinct bad timestamp for the third timestamp
// column media_file has and no other table here does; and forgeSchema, which is
// what scenario 139 needs and nothing else in the package does.
//
// One scenario below is not a failure at all — 141, an unmatched file recorded
// with an identifier and a sighting of its own. It is here rather than in
// repository_test.go because it is the successful half of the two-way branch the
// scenarios beside it are about: ReplaceForLibrary mints what the caller left
// blank and keeps what the caller supplied, and only a scan report that has
// already been through a round trip carries either.
//
// The numbering continues the rest of the package rather than restarting.
//
// Scenarios:
//  129. writing a file against an index that has lost its media_file table is a
//     fault, not a file nobody has indexed before — checks: the error naming the
//     writing step and the missing table, that it is neither ErrConflict nor
//     ErrNotFound, the zero MediaFile returned, and that nothing was inserted
//  130. re-indexing a file whose stored created_at cannot be read is reported,
//     and the row it would have replaced is left alone — checks: the error
//     naming the writing step and the unreadable value, the zero MediaFile
//     returned, and the size the row still holds afterwards
//  131. each of a file's three timestamps is reported by the value that could not
//     be read — checks: Get's error for a bad probed_at, a bad created_at and a
//     bad updated_at, that none is ErrNotFound, and the zero MediaFile returned
//     with each
//  132. listing a root's files against a closed index reports the pool, not a
//     root whose files have all vanished — checks: the error naming the listing
//     step and the closed pool, and that no files came back
//  133. a file whose stored timestamp cannot be read stops the listing rather
//     than being skipped — checks: the error naming the listing step and the
//     unreadable value, and that no files came back
//  134. a read that fails partway through the file listing is not a short list —
//     checks: the query plan the branch depends on, the error naming the listing
//     step, and that the file read before the failure did not come back alone
//  135. counting a root's files against a closed index reports the pool, not a
//     root holding nothing — checks: the error naming the counting step and the
//     closed pool, and the count returned with it
//  166. summing a root's path bytes against a closed index reports the pool, not
//     a root holding nothing — checks: the error naming the summing step and the
//     closed pool, and the sum returned with it (#524)
//  136. tombstoning a file against a closed index is reported — checks: the error
//     naming the tombstoning step and the closed pool
//  137. a batch of tombstones the index refuses leaves every row live — checks:
//     the error naming the tombstoning step, the error against ErrConflict, and
//     how many rows still read deleted_at IS NULL afterwards
//  138. reading the pictures still in use against a closed index reports the
//     pool, not a cache in which nothing is spoken for — checks: the error
//     naming the reading step and the closed pool, and that no set came back
//  139. a picture identifier that cannot be read stops the sweep rather than
//     narrowing it — checks: the error naming the single-row reading step, and
//     that no set came back
//  140. a row the read cannot evaluate is reported rather than left out of the
//     set — checks: the error naming the reading step, and that no set came back
//  141. an unmatched file recorded with an identifier and a sighting of its own
//     keeps both, and one recorded with neither is given both — checks:
//     UnmatchedFile.ID and UnmatchedFile.SeenAt for each of the two files, and
//     the prefix of the identifier minted for the second
//  142. recording unmatched files against an index that has lost the table is a
//     fault, not a root with nothing unmatched — checks: the error naming the
//     recording step and the missing table, and that nothing was inserted
//  143. listing unmatched files against a closed index reports the pool — checks:
//     the error naming the listing step and the closed pool, and that no files
//     came back
//  144. an unmatched row the listing cannot read stops it rather than reporting
//     the file under a blank path — checks: the error naming the listing step,
//     the column it could not read, and that no files came back
//  145. an unmatched row whose stored sighting cannot be read stops the listing —
//     checks: the error naming the listing step and the unreadable value, and
//     that no files came back
//  146. a read that fails partway through the unmatched listing is not a short
//     list — checks: the query plan, the error naming the listing step, and that
//     the file read before the failure did not come back alone
//  147. listing unfinished titles against a closed index reports the pool, not a
//     household that has watched nothing — checks: the error naming the listing
//     step and the closed pool, and that no positions came back
//  148. a position whose stored timestamp cannot be read stops the unfinished
//     listing — checks: the error naming the listing step and the unreadable
//     value, and that no positions came back
//  149. a read that fails partway through the unfinished listing is not a short
//     list — checks: the query plan, the error naming the listing step, and that
//     the position read before the failure did not come back alone
//  150. listing continue-watching against a closed index reports the pool —
//     checks: the error naming the listing step and the closed pool, and that no
//     rows came back
//  151. a continue-watching row whose title the join cannot supply stops the
//     listing rather than rendering a blank one — checks: the error naming the
//     listing step, that it names the NULL it could not convert, and that no
//     rows came back
//  152. a continue-watching row whose stored timestamp cannot be read stops the
//     listing — checks: the error naming the listing step and the unreadable
//     value, and that no rows came back
//  153. a read that fails partway through the continue-watching listing is not a
//     short list — checks: the query plan, the error naming the listing step,
//     and that the row read before the failure did not come back alone
//
// Out of scope:
//   - RowsAffected failing, Rollback failing and Commit failing, which
//     affected_internal_test.go and tx_test.go cover and identity_failures_test.go
//     explains. None of the four repositories here reads RowsAffected at all.
//   - UpsertMany's per-row error return. It is upsertMediaFileOne's own error,
//     which scenarios 129 and 130 reach through Upsert on the identical code
//     path; repository_test.go's "a batch of files fails together when one
//     belongs to no root" already pins that a batch aborts as one.
//   - DeleteMany's chunk boundary. repository_test.go's "a removal batch
//     spanning more than one chunk still commits as one call" covers both sides
//     of it; scenario 137 stages a failure inside a single chunk, because a
//     failure in the second chunk exercises no branch the first does not.
//   - What the scanner does with any of these answers — the sweep, the removal
//     pass and the scan report all live in internal/scanner.
//   - image_repo.go:74-76, the return after ReferencedIDs' loop when rows.Err()
//     is set. It is unreachable through this package's exported surface, and the
//     reason is the query's own shape rather than a gap in the staging. SQLite
//     runs a compound UNION by collecting every arm into an ephemeral index and
//     yields no row until all of them are in it, and modernc.org/sqlite takes
//     that first step inside Query — so every failure the read can produce
//     arrives at line 61 instead. Measured, not assumed: under this suite's
//     driver `SELECT 'a' UNION SELECT CAST(abs(-9223372036854775808) AS TEXT)`
//     fails from Query, while the same statement with UNION ALL returns one row
//     and then reports the identical failure from rows.Err(). The UNION is
//     deliberate — the repository documents why a set wants it — so this is a
//     branch the code keeps as a guard rather than one a test can drive.
//     Scenario 140 stages the failure anyway and pins where it does surface, so
//     that a future change to UNION ALL, or a driver that stops stepping inside
//     Query, is caught by a scenario that then has to be re-pointed at the other
//     branch.
package storage_test

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// unreadableProbed is a third value the timestamp columns accept and parseTime
// refuses, distinct from unreadableAdded and unreadableUpdated.
//
// media_file is the one table here with three timestamps rather than two —
// probed_at, then created_at, then updated_at, in the order scanMediaFile reads
// them — and scanMediaFile reports the first one it cannot read. time.Parse
// quotes the offending value into its own message, so a third distinct value is
// what lets scenario 131 assert which of the three it reached.
const unreadableProbed = "not-a-timestamp-probed"

// forgeSchema rewrites the stored CREATE TABLE text of a table and bumps the
// schema cookie, so that every other connection open on the index reloads it.
//
// It exists for exactly one scenario, 139, and for a branch nothing else can
// reach. ReferencedIDs filters its NULLs in SQL — that is deliberate and the
// repository documents why — so no row of data can put a NULL in front of the
// scan that would refuse it. What can is a lie about the schema: SQLite drops a
// `WHERE x IS NOT NULL` term when x is declared NOT NULL, because the
// declaration makes the term redundant, and it takes the declaration on trust
// rather than re-deriving it from the rows. Writing the NULL first and adding
// the declaration afterwards therefore leaves a table whose plan is a bare scan
// and whose first row is a NULL the query no longer excludes.
//
// The connection is openRaw's, which is capped at one connection, so the
// writable_schema pragma the rewrite needs is still in force for the UPDATE that
// follows it. The cookie bump is separate and required: SQLite does not raise it
// for a writable_schema write, and without it another connection would go on
// using the schema it had already parsed.
//
// A failure here is a broken test rather than a finding, so it is fatal.
func forgeSchema(t *testing.T, path, table, createSQL string) {
	t.Helper()

	raw := openRaw(t, path)
	var version int
	if err := raw.QueryRow(`PRAGMA schema_version`).Scan(&version); err != nil {
		t.Fatalf("reading the schema version of %s: %v", path, err)
	}
	for _, statement := range []string{
		`PRAGMA writable_schema=ON`,
		`UPDATE sqlite_master SET sql = '` + createSQL +
			`' WHERE type = 'table' AND name = '` + table + `'`,
		`PRAGMA schema_version = ` + strconv.Itoa(version+1),
		`PRAGMA writable_schema=OFF`,
	} {
		if _, err := raw.Exec(statement); err != nil {
			t.Fatalf("forging the stored schema of %s with %q: %v", table, statement, err)
		}
	}
}

// TestMediaFileRepositoryFailures covers what MediaFileRepo answers when a
// statement it issued could not run or a row it read back could not be
// understood. See the file header for the scenario list.
func TestMediaFileRepositoryFailures(t *testing.T) {
	t.Parallel()

	t.Run("writing a file against an index that has lost its media_file table is a fault",
		func(t *testing.T) {
			// Attributes checked: the error naming the writing step and the missing
			// table, the error against ErrConflict and ErrNotFound, the MediaFile
			// returned alongside it, and the rows the table holds afterwards.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			// The whole table, so that the location lookup upsertMediaFileOne performs
			// first is what meets the failure — before anything has been decided about
			// whether this file already has an identifier.
			runDirect(t, path, `ALTER TABLE media_file RENAME TO media_file_hidden`)

			stored, err := db.MediaFiles().Upsert(t.Context(), library.MediaFile{
				LibraryID:    root.ID,
				RelativePath: "Das Boot.mkv",
				SizeBytes:    4096,
				ModTime:      time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC),
			})

			if err == nil {
				t.Fatalf("Upsert() against an index with no media_file table = nil, want an "+
					"error: a scan told the file was indexed goes on to write a title against "+
					"an identifier no row carries; it returned %+v", stored)
			}
			if want := "writing an indexed file"; !strings.Contains(err.Error(), want) {
				t.Errorf("Upsert() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), missingTable) {
				t.Errorf("Upsert() = %v, want the message to say there is %q: without it this "+
					"scenario would pass on any failure at all, including one it did not stage",
					err, missingTable)
			}
			// Neither sentinel: a statement that could not run has established neither
			// that this location is taken nor that it is missing, and a scan that read
			// either would go on as though the library were at fault.
			if errors.Is(err, storage.ErrConflict) || errors.Is(err, storage.ErrNotFound) {
				t.Errorf("Upsert() = %v, want neither ErrConflict nor ErrNotFound", err)
			}
			if stored.ID != "" {
				t.Errorf("Upsert() returned %+v alongside %v, want the zero MediaFile", stored, err)
			}
			if got, want := countRows(t, path, "media_file_hidden"), 0; got != want {
				t.Errorf("the media_file table holds %d rows afterwards, want %d: a write that "+
					"failed on its first lookup must not have minted anything", got, want)
			}
		})

	t.Run("re-indexing a file whose stored created_at cannot be read is reported",
		func(t *testing.T) {
			// Attributes checked: the error naming the writing step and the unreadable
			// value, the MediaFile returned alongside it, and the size the row still
			// holds.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			seedFile(t, db, root.ID, "Das Boot.mkv")
			// The row is found by (library_id, relative_path), so the write takes the
			// branch that reuses the identifier and the creation time already stored —
			// and that creation time is the value it cannot read.
			runDirect(t, path, `UPDATE media_file SET created_at = '`+unreadableAdded+`'`)

			stored, err := db.MediaFiles().Upsert(t.Context(), library.MediaFile{
				LibraryID:    root.ID,
				RelativePath: "Das Boot.mkv",
				SizeBytes:    8192,
				ModTime:      time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC),
			})

			if err == nil {
				t.Fatalf("Upsert() over a row with an unreadable created_at = nil, want an "+
					"error; it returned %+v", stored)
			}
			if want := "writing an indexed file"; !strings.Contains(err.Error(), want) {
				t.Errorf("Upsert() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), unreadableAdded) {
				t.Errorf("Upsert() = %v, want the message to carry the value it could not read, "+
					"%q: the other two timestamps of this row are readable, and an error naming "+
					"one of those would send an operator to the wrong column", err, unreadableAdded)
			}
			if stored.ID != "" {
				t.Errorf("Upsert() returned %+v alongside %v, want the zero MediaFile", stored, err)
			}
			// The damaged row is still the damaged row: the write gave up before its
			// statement, so the size the walk saw last time must be untouched.
			if got, want := countRows(t, path, `media_file WHERE size_bytes = 4096`), 1; got != want {
				t.Errorf("%d rows still carry the original size, want %d: nothing was written, so "+
					"nothing may have changed", got, want)
			}
		})

	t.Run("each of a file's timestamps is reported by the value that could not be read",
		func(t *testing.T) {
			// Attributes checked: Get's error per column, the error against ErrNotFound,
			// and the MediaFile returned alongside it.
			t.Parallel()

			cases := []struct {
				name string
				// probedAt, createdAt and updatedAt are written into the row in the
				// order scanMediaFile reads them, and want is the one of the three the
				// error has to carry.
				probedAt  string
				createdAt string
				updatedAt string
				want      string
			}{
				{
					name:      "the probed_at scanMediaFile reads first",
					probedAt:  unreadableProbed,
					createdAt: storedBase,
					updatedAt: storedBase,
					want:      unreadableProbed,
				},
				{
					name:      "the created_at it reads second",
					probedAt:  storedBase,
					createdAt: unreadableAdded,
					updatedAt: storedBase,
					want:      unreadableAdded,
				},
				{
					name:      "the updated_at it reads third",
					probedAt:  storedBase,
					createdAt: storedBase,
					updatedAt: unreadableUpdated,
					want:      unreadableUpdated,
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					// Attributes checked: the error, the error against ErrNotFound, and
					// MediaFile.ID.
					t.Parallel()

					db, path := openPairingIndex(t)
					root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
					file := seedFile(t, db, root.ID, "Das Boot.mkv")
					runDirect(t, path, `UPDATE media_file SET probed_at = '`+tc.probedAt+
						`', created_at = '`+tc.createdAt+`', updated_at = '`+tc.updatedAt+`'`)

					read, err := db.MediaFiles().Get(t.Context(), file.ID)

					if err == nil {
						t.Fatalf("Get() over a file with an unreadable %s = nil, want an error; it "+
							"returned %+v", tc.name, read)
					}
					if want := "reading an indexed file"; !strings.Contains(err.Error(), want) {
						t.Errorf("Get() = %v, want the message to carry %q", err, want)
					}
					if !strings.Contains(err.Error(), tc.want) {
						t.Errorf("Get() = %v, want the message to carry the value it could not read, "+
							"%q: the other two timestamps of this row are readable", err, tc.want)
					}
					if errors.Is(err, storage.ErrNotFound) {
						t.Errorf("Get() = %v, want it not to answer ErrNotFound: a damaged row is a "+
							"fault to fix, and a scan that read a miss would re-mint an identifier the "+
							"household's progress no longer points at", err)
					}
					if read.ID != "" {
						t.Errorf("Get() returned %+v alongside %v, want the zero MediaFile", read, err)
					}
				})
			}
		})

	t.Run("listing a root's files against a closed index reports the pool", func(t *testing.T) {
		// Attributes checked: the error naming the listing step and the closed pool,
		// and the files returned alongside it.
		t.Parallel()

		files, err := closedIndex(t).MediaFiles().ListByLibrary(t.Context(), "lb_absent")

		if err == nil {
			t.Fatalf("ListByLibrary() against a closed index = nil, want an error: this listing "+
				"is what a scan subtracts the walk from, so an empty one reads as every file "+
				"under the root having vanished; it returned %v", files)
		}
		if want := "listing indexed files"; !strings.Contains(err.Error(), want) {
			t.Errorf("ListByLibrary() = %v, want the message to carry %q", err, want)
		}
		if want := "closed"; !strings.Contains(err.Error(), want) {
			t.Errorf("ListByLibrary() = %v, want the message to say the pool was %q", err, want)
		}
		if files != nil {
			t.Errorf("ListByLibrary() returned %v alongside %v, want no files", files, err)
		}
	})

	t.Run("a file whose stored timestamp cannot be read stops the listing", func(t *testing.T) {
		// Attributes checked: the error naming the listing step and the unreadable
		// value, and the files returned alongside it.
		t.Parallel()

		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		// One good file and one damaged one, so that the assertion below is about the
		// listing refusing to be partial rather than about it having nothing to return.
		seedFile(t, db, root.ID, "Alien.mkv")
		seedFile(t, db, root.ID, "Das Boot.mkv")
		runDirect(t, path,
			`UPDATE media_file SET created_at = '`+unreadableAdded+
				`' WHERE relative_path = 'Das Boot.mkv'`)

		files, err := db.MediaFiles().ListByLibrary(t.Context(), root.ID)

		if err == nil {
			t.Fatalf("ListByLibrary() over an unreadable row = nil, want an error: a file "+
				"silently dropped from this listing is one the removal pass then deletes "+
				"along with the title that played from it; it returned %v", files)
		}
		if want := "listing indexed files"; !strings.Contains(err.Error(), want) {
			t.Errorf("ListByLibrary() = %v, want the message to carry %q", err, want)
		}
		if !strings.Contains(err.Error(), unreadableAdded) {
			t.Errorf("ListByLibrary() = %v, want the message to carry the value it could not "+
				"read, %q", err, unreadableAdded)
		}
		if files != nil {
			t.Errorf("ListByLibrary() returned %v alongside %v, want no files: half a list is "+
				"worse than none, because nothing tells the caller it is half", files, err)
		}
	})

	t.Run("a read that fails partway through the file listing is not a short list",
		func(t *testing.T) {
			// Attributes checked: the query plan the branch depends on, the error naming
			// the listing step, and the files returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			seedFile(t, db, root.ID, "Alien.mkv")
			seedFile(t, db, root.ID, "Das Boot.mkv")
			// The branch under test is the one after the iteration — rows.Err() — which
			// needs a read that starts well and fails on a later row. The view supplies
			// an expression SQLite refuses to evaluate, on the second file only;
			// media_file_location_unique follows the rename and is already in the
			// listing's own order, so SQLite does not sort, and a sort would consume
			// every row before yielding the first and move the failure to the query.
			runDirect(t, path,
				`ALTER TABLE media_file RENAME TO media_file_source`,
				`ALTER TABLE media_file_source ADD COLUMN overflow INTEGER`,
				`UPDATE media_file_source SET overflow = `+overflowLiteral+
					` WHERE relative_path = 'Das Boot.mkv'`,
				`CREATE VIEW media_file AS SELECT
				   id, library_id, relative_path,
				   CASE WHEN overflow < 0 THEN abs(overflow) ELSE size_bytes END AS size_bytes,
				   mtime_unix_nano, container, video_codec, audio_codec, duration_seconds,
				   width, height, pix_fmt, bits_per_raw_sample, video_stream_index,
				   bitrate_bps, faststart, playable, playability_reason, probed_at,
				   created_at, updated_at, deleted_at, tag_title, tag_year, tag_genre,
				   tag_description, tag_show, tag_season, tag_episode, tag_episode_id,
				   tag_media_kind
				 FROM media_file_source`)

			// MediaFileRepo.ListByLibrary's statement, restated with the root the call
			// below binds in place of its one parameter — EXPLAIN QUERY PLAN is issued
			// without arguments, and the literal is the same value. It has to be
			// restated at all because the plan is what decides whether this scenario
			// reaches rows.Err(), and a copy that drifted from the repository's own
			// column list would be asserting about a different query.
			listing := `SELECT id, library_id, relative_path, size_bytes, mtime_unix_nano, ` +
				`container, video_codec, audio_codec, duration_seconds, width, height, pix_fmt, ` +
				`bits_per_raw_sample, video_stream_index, bitrate_bps, faststart, playable, ` +
				`playability_reason, probed_at, created_at, updated_at, deleted_at, tag_title, ` +
				`tag_year, tag_genre, tag_description, tag_show, tag_season, tag_episode, ` +
				`tag_episode_id, tag_media_kind ` +
				`FROM media_file WHERE library_id = '` + root.ID + `' ORDER BY relative_path`
			if plan := queryPlan(t, path, listing); strings.Contains(plan, "TEMP B-TREE") {
				t.Fatalf("the plan for the file listing is %q, which sorts before it yields: this "+
					"scenario would then fail at the query rather than during the iteration, and "+
					"would silently stop covering the branch after the loop", plan)
			}

			files, err := db.MediaFiles().ListByLibrary(t.Context(), root.ID)

			if err == nil {
				t.Fatalf("ListByLibrary() over a read that fails partway = nil, want an error; it "+
					"returned %v", files)
			}
			if want := "listing indexed files"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListByLibrary() = %v, want the message to carry %q", err, want)
			}
			if files != nil {
				t.Errorf("ListByLibrary() returned %v alongside %v, want no files: the first file "+
					"was read before the failure, and handing it back on its own would report "+
					"every later file under the root as gone", files, err)
			}
		})

	t.Run("counting a root's files against a closed index reports the pool", func(t *testing.T) {
		// Attributes checked: the error naming the counting step and the closed pool,
		// and the count returned alongside it.
		t.Parallel()

		count, err := closedIndex(t).MediaFiles().CountByLibrary(t.Context(), "lb_absent")

		if err == nil {
			t.Fatalf("CountByLibrary() against a closed index = nil, want an error: the scanner "+
				"bounds its own read on this count, and a zero it believed would let it skip "+
				"the listing entirely; it returned %d", count)
		}
		if want := "counting indexed files"; !strings.Contains(err.Error(), want) {
			t.Errorf("CountByLibrary() = %v, want the message to carry %q", err, want)
		}
		if want := "closed"; !strings.Contains(err.Error(), want) {
			t.Errorf("CountByLibrary() = %v, want the message to say the pool was %q", err, want)
		}
		if count != 0 {
			t.Errorf("CountByLibrary() returned %d alongside %v, want 0", count, err)
		}
	})

	t.Run("summing a root's path bytes against a closed index reports the pool", func(t *testing.T) {
		// Attributes checked: the error naming the summing step and the closed pool,
		// and the sum returned alongside it.
		t.Parallel()

		bytes, err := closedIndex(t).MediaFiles().PathBytesByLibrary(t.Context(), "lb_absent")

		if err == nil {
			t.Fatalf("PathBytesByLibrary() against a closed index = nil, want an error: the scanner "+
				"bounds its own read on this sum, and a zero it believed would let it list a root "+
				"of any size; it returned %d", bytes)
		}
		// The operation's own wording is a string match, not a sentinel: the
		// wrap adds context around translate's error and exports nothing of its
		// own, the same as every other step this file names.
		if want := "summing indexed path bytes"; !strings.Contains(err.Error(), want) {
			t.Errorf("PathBytesByLibrary() = %v, want the message to carry %q", err, want)
		}
		if want := "closed"; !strings.Contains(err.Error(), want) {
			t.Errorf("PathBytesByLibrary() = %v, want the message to say the pool was %q", err, want)
		}
		if bytes != 0 {
			t.Errorf("PathBytesByLibrary() returned %d alongside %v, want 0", bytes, err)
		}
	})

	t.Run("measuring a root against a closed index reports the pool", func(t *testing.T) {
		// Attributes checked: the error naming the measuring step and the closed
		// pool, and both figures returned alongside it.
		t.Parallel()

		count, bytes, err := closedIndex(t).MediaFiles().MeasureByLibrary(t.Context(), "lb_absent")

		if err == nil {
			t.Fatalf("MeasureByLibrary() against a closed index = nil, want an error: loadRoot "+
				"bounds its read on these figures, and zeros it believed would let it list a root "+
				"of any size; it returned %d, %d", count, bytes)
		}
		if want := "measuring indexed files"; !strings.Contains(err.Error(), want) {
			t.Errorf("MeasureByLibrary() = %v, want the message to carry %q", err, want)
		}
		if want := "closed"; !strings.Contains(err.Error(), want) {
			t.Errorf("MeasureByLibrary() = %v, want the message to say the pool was %q", err, want)
		}
		if count != 0 || bytes != 0 {
			t.Errorf("MeasureByLibrary() returned %d, %d alongside %v, want 0, 0", count, bytes, err)
		}
	})

	t.Run("tombstoning a file against a closed index is reported", func(t *testing.T) {
		// Attributes checked: the error naming the tombstoning step and the closed pool.
		t.Parallel()

		err := closedIndex(t).MediaFiles().Tombstone(t.Context(), "mf_absent")

		if err == nil {
			t.Fatal("Tombstone() against a closed index = nil, want an error: tombstoning a file " +
				"that is not there is deliberately not an error, and a pool that is gone must not " +
				"be reported as that")
		}
		if want := "tombstoning an indexed file"; !strings.Contains(err.Error(), want) {
			t.Errorf("Tombstone() = %v, want the message to carry %q", err, want)
		}
		if want := "closed"; !strings.Contains(err.Error(), want) {
			t.Errorf("Tombstone() = %v, want the message to say the pool was %q", err, want)
		}
	})

	t.Run("a batch of tombstones the index refuses leaves every row live", func(t *testing.T) {
		// Attributes checked: the error naming the tombstoning step, the error against
		// ErrConflict, and how many rows still read deleted_at IS NULL afterwards.
		t.Parallel()

		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		first := seedFile(t, db, root.ID, "Alien.mkv")
		second := seedFile(t, db, root.ID, "Das Boot.mkv")
		// A trigger rather than a missing table, so that the rows are still there to
		// inspect afterwards: the assertion this scenario is for is that the whole
		// batch rolls back, and a renamed-away table would leave nothing to observe.
		//
		// BEFORE UPDATE, not BEFORE DELETE, since issue #98: TombstoneMany issues an
		// UPDATE that sets deleted_at, and a DELETE trigger would never fire for it —
		// the call would succeed and this scenario would assert nothing at all.
		runDirect(t, path,
			`CREATE TRIGGER refuse_the_tombstone BEFORE UPDATE ON media_file
			 BEGIN SELECT RAISE(ABORT, 'staged: the file cannot be tombstoned'); END`)

		err := db.MediaFiles().TombstoneMany(t.Context(), []string{first.ID, second.ID})

		if err == nil {
			t.Fatal("TombstoneMany() with the update refused = nil, want an error: a removal pass " +
				"told the vanished files were tombstoned stops serving titles it never marked")
		}
		if want := "tombstoning indexed files"; !strings.Contains(err.Error(), want) {
			t.Errorf("TombstoneMany() = %v, want the message to carry %q", err, want)
		}
		if !errors.Is(err, storage.ErrConflict) {
			t.Errorf("TombstoneMany() = %v, want ErrConflict: a constraint the schema enforced is "+
				"what this sentinel is for", err)
		}
		// Live rows rather than rows outright: tombstoning never deletes anything, so
		// counting the table would report 2 whether the batch rolled back or committed
		// in full. Both files, not just the one the statement reached: the whole batch
		// is one transaction, and the call is all-or-nothing.
		if got, want := countRows(t, path, "media_file WHERE deleted_at IS NULL"), 2; got != want {
			t.Errorf("%d media_file rows are still live afterwards, want %d: a refused batch "+
				"must leave every row unmarked", got, want)
		}
	})
}

// TestImageRepositoryFailures covers what ImageRepo answers when the set of
// pictures a title still names cannot be read. See the file header for the
// scenario list.
//
// All three scenarios turn on the same consequence: this set is what the
// thumbnail sweep keeps, and everything outside it is what the sweep unlinks. A
// set that came back empty or short because a read failed is a household's
// pictures deleted from under rows that still name them.
func TestImageRepositoryFailures(t *testing.T) {
	t.Parallel()

	t.Run("reading the pictures still in use against a closed index reports the pool",
		func(t *testing.T) {
			// Attributes checked: the error naming the reading step and the closed pool,
			// and the set returned alongside it.
			t.Parallel()

			referenced, err := closedIndex(t).Images().ReferencedIDs(t.Context())

			if err == nil {
				t.Fatalf("ReferencedIDs() against a closed index = nil, want an error: an empty "+
					"set is the sweep's instruction to unlink every frame in the cache; it "+
					"returned %v", referenced)
			}
			if want := "reading the thumbnails still in use"; !strings.Contains(err.Error(), want) {
				t.Errorf("ReferencedIDs() = %v, want the message to carry %q", err, want)
			}
			if want := "closed"; !strings.Contains(err.Error(), want) {
				t.Errorf("ReferencedIDs() = %v, want the message to say the pool was %q", err, want)
			}
			if referenced != nil {
				t.Errorf("ReferencedIDs() returned %v alongside %v, want no set", referenced, err)
			}
		})

	t.Run("a picture identifier that cannot be read stops the sweep rather than narrowing it",
		func(t *testing.T) {
			// Attributes checked: the error naming the single-row reading step, and the
			// set returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			// A live picture on a table this staging does not touch, so that the set the
			// sweep would have got is a real, non-empty one — the assertion is about the
			// read refusing to narrow it, not about there being nothing to narrow.
			live := "im_live"
			seedSeriesImaged(t, db, root.ID, "Tatort", &live)

			// A movie table of this test's own, holding the NULL the repository's own
			// WHERE clause is written to keep away from the scan. See forgeSchema for
			// why the declaration is added after the row rather than before it. The
			// row plays from a live file, since a movie whose file is tombstoned or
			// missing never reaches the scan at all (#374).
			file := seedFile(t, db, root.ID, "Damaged.mp4")
			runDirect(t, path,
				`ALTER TABLE movie RENAME TO movie_source`,
				`CREATE TABLE movie (id TEXT NOT NULL PRIMARY KEY, media_file_id TEXT NOT NULL, image_id TEXT)`,
				`INSERT INTO movie (id, media_file_id, image_id) VALUES ('mv_damaged', '`+file.ID+`', NULL)`)
			forgeSchema(t, path, "movie",
				`CREATE TABLE movie (id TEXT NOT NULL PRIMARY KEY, media_file_id TEXT NOT NULL, image_id TEXT NOT NULL)`)

			referenced, err := db.Images().ReferencedIDs(t.Context())

			if err == nil {
				t.Fatalf("ReferencedIDs() over a row it cannot read = nil, want an error: a set "+
					"quietly missing one identifier is one frame the next sweep unlinks while the "+
					"row that names it is still there; it returned %v", referenced)
			}
			// The singular wrap, which is the one the per-row scan uses. The two around
			// it — "the thumbnails still in use" for the query and "the rest of the
			// thumbnails still in use" for what follows the loop — are deliberately
			// different sentences, so this assertion pins which of the three branches ran.
			if want := "reading a thumbnail still in use"; !strings.Contains(err.Error(), want) {
				t.Errorf("ReferencedIDs() = %v, want the message to carry %q: the query and the "+
					"iteration wrap the same failure differently, and only this one means the row "+
					"itself could not be read", err, want)
			}
			if referenced != nil {
				t.Errorf("ReferencedIDs() returned %v alongside %v, want no set", referenced, err)
			}
		})

	t.Run("a row the read cannot evaluate is reported rather than left out of the set",
		func(t *testing.T) {
			// Attributes checked: the error naming the reading step, and the set returned
			// alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			live := "im_live"
			seedMovieImaged(t, db, root.ID, "Alien", &live)
			poisoned := "im_poisoned"
			seedMovieImaged(t, db, root.ID, "Das Boot", &poisoned)
			// One good identifier and one the read cannot produce, so that the assertion
			// is about the set refusing to come back short rather than about it being
			// empty either way. The refusal is an expression SQLite will not evaluate —
			// abs() of the most negative integer, which has no positive counterpart —
			// taken from a column so nothing can fold it away before the query runs.
			//
			// Which of ReferencedIDs' three branches this reaches is decided by UNION
			// rather than by the staging, and that is why this scenario asserts the
			// query's own wrap rather than the one after the loop. A compound UNION
			// collects every arm into an ephemeral index and yields nothing until all of
			// them are in it, so a row anywhere in the compound fails the first step —
			// and modernc.org/sqlite takes that step inside Query. Measured rather than
			// assumed: the same expression under UNION ALL, which streams, comes back
			// from rows.Err() after one good row instead. See the file header's
			// out-of-scope note for what that leaves uncovered.
			runDirect(t, path,
				`ALTER TABLE movie RENAME TO movie_source`,
				`ALTER TABLE movie_source ADD COLUMN overflow INTEGER`,
				`UPDATE movie_source SET overflow = `+overflowLiteral+
					` WHERE image_id = '`+poisoned+`'`,
				`CREATE VIEW movie (id, media_file_id, image_id) AS SELECT id, media_file_id,
				   CASE WHEN overflow < 0 THEN abs(overflow) ELSE image_id END
				 FROM movie_source`)

			referenced, err := db.Images().ReferencedIDs(t.Context())

			if err == nil {
				t.Fatalf("ReferencedIDs() over a row it cannot evaluate = nil, want an error; it "+
					"returned %v", referenced)
			}
			if want := "reading the thumbnails still in use"; !strings.Contains(
				err.Error(), want) {
				t.Errorf("ReferencedIDs() = %v, want the message to carry %q", err, want)
			}
			if referenced != nil {
				t.Errorf("ReferencedIDs() returned %v alongside %v, want no set: a set holding "+
					"only the identifiers the read got as far as is the sweep's instruction to "+
					"unlink the rest, and the one still on Alien is one of them", referenced, err)
			}
		})
}

// TestUnmatchedFileRepositoryFailures covers what UnmatchedFileRepo does with
// the identifiers and sightings a caller supplies, and what it answers when a
// statement could not run or a row could not be read. See the file header for
// the scenario list.
func TestUnmatchedFileRepositoryFailures(t *testing.T) {
	t.Parallel()

	t.Run("an unmatched file recorded with an identifier and a sighting of its own keeps both",
		func(t *testing.T) {
			// Attributes checked: UnmatchedFile.ID and UnmatchedFile.SeenAt for each of
			// the two files, and the prefix of the identifier minted for the second.
			t.Parallel()

			db := openIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			// A sighting from a scan that ran earlier today rather than now, so that
			// "kept as given" and "stamped at write time" are distinguishable at all.
			seen := time.Date(2026, 2, 14, 21, 5, 30, 0, time.UTC)
			before := time.Now()

			err := db.UnmatchedFiles().ReplaceForLibrary(t.Context(), root.ID,
				[]library.UnmatchedFile{
					{
						ID:     "um_supplied",
						Path:   "Tatort/Extras/Trailer.mkv",
						Reason: "no leading episode number",
						SeenAt: seen,
					},
					{
						Path:   "Tatort/Extras/Sample.avi",
						Reason: "unsupported extension",
					},
				})
			if err != nil {
				t.Fatalf("recording the unmatched files: %v", err)
			}

			listed, err := db.UnmatchedFiles().ListByLibrary(t.Context(), root.ID)
			if err != nil {
				t.Fatalf("listing the unmatched files back: %v", err)
			}
			byPath := make(map[string]library.UnmatchedFile, len(listed))
			for _, file := range listed {
				byPath[file.Path] = file
			}
			if got, want := len(byPath), 2; got != want {
				t.Fatalf("the report holds %d files, want %d: %+v", got, want, listed)
			}

			supplied := byPath["Tatort/Extras/Trailer.mkv"]
			if got, want := supplied.ID, "um_supplied"; got != want {
				t.Errorf("the file recorded with its own identifier came back as %q, want %q: a "+
					"caller that supplied one is replacing a row it already knows about", got, want)
			}
			if got, want := supplied.SeenAt, storedTime(seen); !got.Equal(want) {
				t.Errorf("the file recorded with its own sighting came back seen at %v, want %v: "+
					"a scan that carried the time forward must not have it overwritten with now",
					got, want)
			}

			minted := byPath["Tatort/Extras/Sample.avi"]
			if !strings.HasPrefix(minted.ID, library.PrefixUnmatched+"_") {
				t.Errorf("the file recorded without an identifier came back as %q, want one "+
					"prefixed %q", minted.ID, library.PrefixUnmatched+"_")
			}
			if minted.SeenAt.Before(storedTime(before)) {
				t.Errorf("the file recorded without a sighting came back seen at %v, want it at "+
					"or after %v: a zero time is what a scan leaves when it has nothing to say, "+
					"and the write is what supplies one", minted.SeenAt, storedTime(before))
			}
		})

	t.Run("recording unmatched files against an index that has lost the table is a fault",
		func(t *testing.T) {
			// Attributes checked: the error naming the recording step and the missing
			// table, and the rows the table holds afterwards.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			// The whole table, so that the DELETE the replacement opens with is what
			// meets the failure — before a single row of the new report is written.
			runDirect(t, path, `ALTER TABLE unmatched_file RENAME TO unmatched_file_hidden`)

			err := db.UnmatchedFiles().ReplaceForLibrary(t.Context(), root.ID,
				[]library.UnmatchedFile{
					{Path: "Tatort/Extras/Trailer.mkv", Reason: "no leading episode number"},
				})

			if err == nil {
				t.Fatal("ReplaceForLibrary() against an index with no unmatched_file table = nil, " +
					"want an error: a scan told the report was written shows a household a root " +
					"with nothing wrong in it")
			}
			if want := "recording unmatched files"; !strings.Contains(err.Error(), want) {
				t.Errorf("ReplaceForLibrary() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), missingTable) {
				t.Errorf("ReplaceForLibrary() = %v, want the message to say there is %q", err,
					missingTable)
			}
			if got, want := countRows(t, path, "unmatched_file_hidden"), 0; got != want {
				t.Errorf("the unmatched_file table holds %d rows afterwards, want %d", got, want)
			}
		})

	t.Run("listing unmatched files against a closed index reports the pool", func(t *testing.T) {
		// Attributes checked: the error naming the listing step and the closed pool,
		// and the files returned alongside it.
		t.Parallel()

		files, err := closedIndex(t).UnmatchedFiles().ListByLibrary(t.Context(), "lb_absent")

		if err == nil {
			t.Fatalf("ListByLibrary() against a closed index = nil, want an error: an empty "+
				"report is what a household is shown for a root in which nothing went wrong; it "+
				"returned %v", files)
		}
		if want := "listing unmatched files"; !strings.Contains(err.Error(), want) {
			t.Errorf("ListByLibrary() = %v, want the message to carry %q", err, want)
		}
		if want := "closed"; !strings.Contains(err.Error(), want) {
			t.Errorf("ListByLibrary() = %v, want the message to say the pool was %q", err, want)
		}
		if files != nil {
			t.Errorf("ListByLibrary() returned %v alongside %v, want no files", files, err)
		}
	})

	t.Run("an unmatched row the listing cannot read stops it rather than blanking the path",
		func(t *testing.T) {
			// Attributes checked: the error naming the listing step, the column it could
			// not read, and the files returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			if err := db.UnmatchedFiles().ReplaceForLibrary(t.Context(), root.ID,
				[]library.UnmatchedFile{
					{Path: "Tatort/Extras/Trailer.mkv", Reason: "no leading episode number"},
				}); err != nil {
				t.Fatalf("recording the unmatched file: %v", err)
			}
			// path is NOT NULL on the table, so no row can carry this; a view over the
			// table can, which is what makes the scan's own failure reachable. The point
			// of the branch is that a report entry naming no file at all is worse than
			// no report: it tells the household something is wrong and not what.
			runDirect(t, path,
				`ALTER TABLE unmatched_file RENAME TO unmatched_file_source`,
				`CREATE VIEW unmatched_file (id, library_id, path, reason, seen_at) AS
				   SELECT id, library_id, NULL, reason, seen_at FROM unmatched_file_source`)

			files, err := db.UnmatchedFiles().ListByLibrary(t.Context(), root.ID)

			if err == nil {
				t.Fatalf("ListByLibrary() over a row it cannot read = nil, want an error; it "+
					"returned %v", files)
			}
			if want := "listing unmatched files"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListByLibrary() = %v, want the message to carry %q", err, want)
			}
			// The column, so that this scenario cannot pass on the timestamp failure the
			// scenario below stages or on the query failure above it.
			if want := `"path"`; !strings.Contains(err.Error(), want) {
				t.Errorf("ListByLibrary() = %v, want the message to name the column it could not "+
					"read, %s: the report has five of them and an operator has to be sent to the "+
					"right one", err, want)
			}
			if files != nil {
				t.Errorf("ListByLibrary() returned %v alongside %v, want no files", files, err)
			}
		})

	t.Run("an unmatched row whose stored sighting cannot be read stops the listing",
		func(t *testing.T) {
			// Attributes checked: the error naming the listing step and the unreadable
			// value, and the files returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			if err := db.UnmatchedFiles().ReplaceForLibrary(t.Context(), root.ID,
				[]library.UnmatchedFile{
					{Path: "Tatort/Extras/Sample.avi", Reason: "unsupported extension"},
					{Path: "Tatort/Extras/Trailer.mkv", Reason: "no leading episode number"},
				}); err != nil {
				t.Fatalf("recording the unmatched files: %v", err)
			}
			runDirect(t, path,
				`UPDATE unmatched_file SET seen_at = '`+unreadableAdded+
					`' WHERE path = 'Tatort/Extras/Trailer.mkv'`)

			files, err := db.UnmatchedFiles().ListByLibrary(t.Context(), root.ID)

			if err == nil {
				t.Fatalf("ListByLibrary() over an unreadable sighting = nil, want an error; it "+
					"returned %v", files)
			}
			if want := "listing unmatched files"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListByLibrary() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), unreadableAdded) {
				t.Errorf("ListByLibrary() = %v, want the message to carry the value it could not "+
					"read, %q", err, unreadableAdded)
			}
			if files != nil {
				t.Errorf("ListByLibrary() returned %v alongside %v, want no files", files, err)
			}
		})

	t.Run("a read that fails partway through the unmatched listing is not a short list",
		func(t *testing.T) {
			// Attributes checked: the query plan the branch depends on, the error naming
			// the listing step, and the files returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			// One call, so both rows carry the same seen_at and the listing's secondary
			// key — path, ascending — is what decides which is read second.
			if err := db.UnmatchedFiles().ReplaceForLibrary(t.Context(), root.ID,
				[]library.UnmatchedFile{
					{Path: "Tatort/Extras/Sample.avi", Reason: "unsupported extension"},
					{Path: "Tatort/Extras/Trailer.mkv", Reason: "no leading episode number"},
				}); err != nil {
				t.Fatalf("recording the unmatched files: %v", err)
			}
			// Neither index the schema declares is in the listing's own order — one is
			// (library_id, path) and the other (seen_at DESC) — so this one is built for
			// it, to keep SQLite from sorting; a sort consumes every row before it yields
			// the first and would move the failure to the query.
			runDirect(t, path,
				`ALTER TABLE unmatched_file RENAME TO unmatched_file_source`,
				`ALTER TABLE unmatched_file_source ADD COLUMN overflow INTEGER`,
				`UPDATE unmatched_file_source SET overflow = `+overflowLiteral+
					` WHERE path = 'Tatort/Extras/Trailer.mkv'`,
				`CREATE INDEX unmatched_file_source_listing ON unmatched_file_source
				   (library_id, seen_at DESC, path, id, reason, overflow)`,
				`CREATE VIEW unmatched_file (id, library_id, path, reason, seen_at) AS
				   SELECT id, library_id, path,
				          CASE WHEN overflow < 0 THEN abs(overflow) ELSE reason END,
				          seen_at
				     FROM unmatched_file_source`)

			// UnmatchedFileRepo.ListByLibrary's statement, restated, for the reason
			// scenario 134 gives.
			listing := `SELECT id, library_id, path, reason, seen_at FROM unmatched_file ` +
				`WHERE library_id = '` + root.ID + `' ORDER BY seen_at DESC, path`
			if plan := queryPlan(t, path, listing); strings.Contains(plan, "TEMP B-TREE") {
				t.Fatalf("the plan for the unmatched listing is %q, which sorts before it yields: "+
					"this scenario would then fail at the query rather than during the iteration",
					plan)
			}

			files, err := db.UnmatchedFiles().ListByLibrary(t.Context(), root.ID)

			if err == nil {
				t.Fatalf("ListByLibrary() over a read that fails partway = nil, want an error; it "+
					"returned %v", files)
			}
			if want := "listing unmatched files"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListByLibrary() = %v, want the message to carry %q", err, want)
			}
			if files != nil {
				t.Errorf("ListByLibrary() returned %v alongside %v, want no files: the first file "+
					"was read before the failure, and a report showing one of the two things that "+
					"went wrong is one the household acts on and thinks it is done", files, err)
			}
		})
}

// TestProgressRepositoryFailures covers what ProgressRepo answers when a
// listing's statement could not run or a row it read back could not be
// understood. See the file header for the scenario list.
//
// This is the one repository whose rows a rescan cannot rebuild, and the two
// listings here are the only way the household sees them. A listing that comes
// back empty or short because a read failed is a continue-watching row that has
// disappeared from the home screen while the position behind it is still stored,
// which is indistinguishable to the household from having lost it.
func TestProgressRepositoryFailures(t *testing.T) {
	t.Parallel()

	t.Run("listing unfinished titles against a closed index reports the pool",
		func(t *testing.T) {
			// Attributes checked: the error naming the listing step and the closed pool,
			// and the positions returned alongside it.
			t.Parallel()

			all, err := closedIndex(t).Progress().ListUnfinished(
				t.Context(), library.HouseholdUserID, storage.NoLimit)

			if err == nil {
				t.Fatalf("ListUnfinished() against a closed index = nil, want an error: an empty "+
					"list is what a household that has watched nothing gets; it returned %v", all)
			}
			if want := "listing continue-watching"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListUnfinished() = %v, want the message to carry %q", err, want)
			}
			if want := "closed"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListUnfinished() = %v, want the message to say the pool was %q", err, want)
			}
			if all != nil {
				t.Errorf("ListUnfinished() returned %v alongside %v, want no positions", all, err)
			}
		})

	t.Run("a position whose stored timestamp cannot be read stops the unfinished listing",
		func(t *testing.T) {
			// Attributes checked: the error naming the listing step and the unreadable
			// value, and the positions returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			// Written directly rather than through Upsert, because both rows need a
			// stored updated_at this test chose: one readable and one not, so that the
			// assertion is about the listing refusing to be partial.
			runDirect(t, path,
				`INSERT INTO progress
				   (user_id, item_type, item_id, position_seconds, duration_seconds,
				    completed, updated_at) VALUES
				   ('`+library.HouseholdUserID+`','movie','mv_readable', 60, 5400, 0, '`+
					storedBase+`'),
				   ('`+library.HouseholdUserID+`','movie','mv_damaged', 90, 5400, 0, '`+
					unreadableAdded+`')`)

			all, err := db.Progress().ListUnfinished(t.Context(), library.HouseholdUserID, 0)

			if err == nil {
				t.Fatalf("ListUnfinished() over an unreadable row = nil, want an error; it "+
					"returned %v", all)
			}
			if want := "listing continue-watching"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListUnfinished() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), unreadableAdded) {
				t.Errorf("ListUnfinished() = %v, want the message to carry the value it could not "+
					"read, %q", err, unreadableAdded)
			}
			if all != nil {
				t.Errorf("ListUnfinished() returned %v alongside %v, want no positions", all, err)
			}
		})

	t.Run("a read that fails partway through the unfinished listing is not a short list",
		func(t *testing.T) {
			// Attributes checked: the query plan the branch depends on, the error naming
			// the listing step, and the positions returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			// Two positions with timestamps this test chose, so that the order the
			// listing reads them in is decided here rather than by how fast two Upserts
			// ran: the later one is read first, and the earlier one carries the poison.
			runDirect(t, path,
				`INSERT INTO progress
				   (user_id, item_type, item_id, position_seconds, duration_seconds,
				    completed, updated_at) VALUES
				   ('`+library.HouseholdUserID+`','movie','mv_first', 60, 5400, 0, '`+
					storedLater+`'),
				   ('`+library.HouseholdUserID+`','movie','mv_second', 90, 5400, 0, '`+
					storedBase+`')`,
				`ALTER TABLE progress RENAME TO progress_source`,
				`ALTER TABLE progress_source ADD COLUMN overflow INTEGER`,
				`UPDATE progress_source SET overflow = `+overflowLiteral+
					` WHERE item_id = 'mv_second'`,
				// progress_continue_watching follows the rename and is already in the
				// listing's own order — (user_id, completed, updated_at DESC) — so SQLite
				// does not sort, and a sort would move the failure to the query.
				`CREATE VIEW progress
				   (user_id, item_type, item_id, position_seconds, duration_seconds,
				    completed, updated_at) AS
				   SELECT user_id, item_type, item_id,
				          CASE WHEN overflow < 0 THEN abs(overflow) ELSE position_seconds END,
				          duration_seconds, completed, updated_at
				     FROM progress_source`)

			// ProgressRepo.ListUnfinished's statement, restated, for the reason scenario
			// 134 gives. The limit below is defaultContinueWatchingLimit, which is what
			// the zero the call passes selects.
			const listing = `SELECT user_id, item_type, item_id, position_seconds, ` +
				`duration_seconds, completed, updated_at FROM progress ` +
				`WHERE user_id = '` + library.HouseholdUserID + `' AND completed = 0 ` +
				`ORDER BY updated_at DESC LIMIT 50`
			if plan := queryPlan(t, path, listing); strings.Contains(plan, "TEMP B-TREE") {
				t.Fatalf("the plan for the unfinished listing is %q, which sorts before it "+
					"yields: this scenario would then fail at the query rather than during the "+
					"iteration", plan)
			}

			all, err := db.Progress().ListUnfinished(t.Context(), library.HouseholdUserID, 0)

			if err == nil {
				t.Fatalf("ListUnfinished() over a read that fails partway = nil, want an error; it "+
					"returned %v", all)
			}
			if want := "listing continue-watching"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListUnfinished() = %v, want the message to carry %q", err, want)
			}
			if all != nil {
				t.Errorf("ListUnfinished() returned %v alongside %v, want no positions: the first "+
					"position was read before the failure, and a row handed back on its own is "+
					"the household's history shown as one title", all, err)
			}
		})

	t.Run("listing continue-watching against a closed index reports the pool",
		func(t *testing.T) {
			// Attributes checked: the error naming the listing step and the closed pool,
			// and the rows returned alongside it.
			t.Parallel()

			all, err := closedIndex(t).Progress().ListContinueWatching(
				t.Context(), library.HouseholdUserID, storage.NoLimit)

			if err == nil {
				t.Fatalf("ListContinueWatching() against a closed index = nil, want an error: an "+
					"empty row is what the home screen shows a household that has watched "+
					"nothing; it returned %v", all)
			}
			if want := "listing continue-watching"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListContinueWatching() = %v, want the message to carry %q", err, want)
			}
			if want := "closed"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListContinueWatching() = %v, want the message to say the pool was %q",
					err, want)
			}
			if all != nil {
				t.Errorf("ListContinueWatching() returned %v alongside %v, want no rows", all, err)
			}
		})

	t.Run("a continue-watching row whose title the join cannot supply stops the listing",
		func(t *testing.T) {
			// Attributes checked: the error naming the listing step, that it names the
			// NULL it could not convert, and the rows returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			file := seedFile(t, db, root.ID, "Das Boot.mkv")
			movie := seedMovie(t, db, root.ID, file.ID, "Das Boot")
			seedProgress(t, db, library.ItemMovie, movie.ID, 900, false)
			// movie.title is NOT NULL on the table, so no row can carry this; a view
			// over the table can. The join's WHERE clause still matches — m.id is
			// there — so the row reaches the scan with nothing to call itself, which is
			// the case COALESCE(m.title, e.title) exists to make impossible and the scan
			// has to refuse rather than render blank.
			runDirect(t, path,
				`ALTER TABLE movie RENAME TO movie_source`,
				`CREATE VIEW movie
				   (id, library_id, media_file_id, title, year, duration_seconds, image_id,
				    added_at, updated_at) AS
				   SELECT id, library_id, media_file_id, NULL, year, duration_seconds,
				          image_id, added_at, updated_at
				     FROM movie_source`)

			all, err := db.Progress().ListContinueWatching(
				t.Context(), library.HouseholdUserID, storage.NoLimit)

			if err == nil {
				t.Fatalf("ListContinueWatching() over a row it cannot read = nil, want an error; "+
					"it returned %v", all)
			}
			if want := "listing continue-watching"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListContinueWatching() = %v, want the message to carry %q", err, want)
			}
			// The conversion, so that this scenario cannot pass on the timestamp failure
			// the scenario below stages or on the query failure above it.
			if want := "converting NULL"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListContinueWatching() = %v, want the message to say it was %q: a row "+
					"with no title is a different fault from a row with an unreadable one, and "+
					"they are wrapped identically", err, want)
			}
			if all != nil {
				t.Errorf("ListContinueWatching() returned %v alongside %v, want no rows", all, err)
			}
		})

	t.Run("a continue-watching row whose stored timestamp cannot be read stops the listing",
		func(t *testing.T) {
			// Attributes checked: the error naming the listing step and the unreadable
			// value, and the rows returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			file := seedFile(t, db, root.ID, "Das Boot.mkv")
			movie := seedMovie(t, db, root.ID, file.ID, "Das Boot")
			runDirect(t, path,
				`INSERT INTO progress
				   (user_id, item_type, item_id, position_seconds, duration_seconds,
				    completed, updated_at)
				 VALUES ('`+library.HouseholdUserID+`','movie','`+movie.ID+`', 900, 5400, 0, '`+
					unreadableUpdated+`')`)

			all, err := db.Progress().ListContinueWatching(
				t.Context(), library.HouseholdUserID, storage.NoLimit)

			if err == nil {
				t.Fatalf("ListContinueWatching() over an unreadable timestamp = nil, want an "+
					"error; it returned %v", all)
			}
			if want := "listing continue-watching"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListContinueWatching() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), unreadableUpdated) {
				t.Errorf("ListContinueWatching() = %v, want the message to carry the value it "+
					"could not read, %q", err, unreadableUpdated)
			}
			if all != nil {
				t.Errorf("ListContinueWatching() returned %v alongside %v, want no rows", all, err)
			}
		})

	t.Run("a read that fails partway through the continue-watching listing is not a short list",
		func(t *testing.T) {
			// Attributes checked: the query plan the branch depends on, the error naming
			// the listing step, and the rows returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			firstFile := seedFile(t, db, root.ID, "Alien.mkv")
			first := seedMovie(t, db, root.ID, firstFile.ID, "Alien")
			secondFile := seedFile(t, db, root.ID, "Das Boot.mkv")
			second := seedMovie(t, db, root.ID, secondFile.ID, "Das Boot")
			// The two positions carry timestamps this test chose, so that which title
			// the listing reaches second is decided here; the poison then goes on that
			// one's own row rather than on the progress table, which keeps
			// progress_continue_watching in place and the listing unsorted.
			runDirect(t, path,
				`INSERT INTO progress
				   (user_id, item_type, item_id, position_seconds, duration_seconds,
				    completed, updated_at) VALUES
				   ('`+library.HouseholdUserID+`','movie','`+first.ID+`', 60, 5400, 0, '`+
					storedLater+`'),
				   ('`+library.HouseholdUserID+`','movie','`+second.ID+`', 90, 5400, 0, '`+
					storedBase+`')`,
				`ALTER TABLE movie RENAME TO movie_source`,
				`ALTER TABLE movie_source ADD COLUMN overflow INTEGER`,
				`UPDATE movie_source SET overflow = `+overflowLiteral+` WHERE id = '`+second.ID+`'`,
				`CREATE VIEW movie
				   (id, library_id, media_file_id, title, year, duration_seconds, image_id,
				    added_at, updated_at) AS
				   SELECT id, library_id, media_file_id,
				          CASE WHEN overflow < 0 THEN abs(overflow) ELSE title END,
				          year, duration_seconds, image_id, added_at, updated_at
				     FROM movie_source`)

			// ProgressRepo.ListContinueWatching's statement, restated without its
			// comments, for the reason scenario 134 gives.
			const listing = `SELECT p.item_type, p.item_id, COALESCE(m.title, e.title), s.title, ` +
				`e.season_number, e.episode_number, COALESCE(m.image_id, e.image_id), ` +
				`p.position_seconds, p.duration_seconds, p.updated_at ` +
				`FROM progress p ` +
				`LEFT JOIN movie m ON p.item_type = 'movie' AND m.id = p.item_id ` +
				`LEFT JOIN episode e ON p.item_type = 'episode' AND e.id = p.item_id ` +
				`LEFT JOIN series s ON s.id = e.series_id ` +
				`WHERE p.user_id = '` + library.HouseholdUserID + `' AND p.completed = 0 ` +
				`AND (m.id IS NOT NULL OR e.id IS NOT NULL) ` +
				`ORDER BY p.updated_at DESC LIMIT -1`
			if plan := queryPlan(t, path, listing); strings.Contains(plan, "TEMP B-TREE") {
				t.Fatalf("the plan for the continue-watching listing is %q, which sorts before it "+
					"yields: this scenario would then fail at the query rather than during the "+
					"iteration", plan)
			}

			all, err := db.Progress().ListContinueWatching(
				t.Context(), library.HouseholdUserID, storage.NoLimit)

			if err == nil {
				t.Fatalf("ListContinueWatching() over a read that fails partway = nil, want an "+
					"error; it returned %v", all)
			}
			if want := "listing continue-watching"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListContinueWatching() = %v, want the message to carry %q", err, want)
			}
			if all != nil {
				t.Errorf("ListContinueWatching() returned %v alongside %v, want no rows: the "+
					"first title was read before the failure, and a home screen showing one of "+
					"two half-watched films tells the household the other was finished", all, err)
			}
		})
}
