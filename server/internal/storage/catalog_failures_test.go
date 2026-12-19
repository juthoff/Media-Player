// Tests for the failure paths of the five repositories that hold the catalogue —
// LibraryRepo, MovieRepo, SeriesRepo, SeasonRepo and EpisodeRepo, in
// library_repo.go, movie_repo.go, series_repo.go, season_repo.go and
// episode_repo.go.
//
// What these five do successfully is already covered: repository_test.go drives
// the whole library -> series -> season -> episode chain, and tx_test.go covers
// the transaction every write in the package opens. What was left uncovered is
// the other half of nearly every method — the branch taken when a statement
// cannot run, a stored row cannot be read back, or a row that is already there
// carries a timestamp nothing can parse. Those branches are what stands between
// a damaged index and a household shown an empty film list, a season silently
// missing from a series, or a scan told it wrote an episode it did not, so each
// is worth a scenario.
//
// Staging them uses the devices identity_failures_test.go established, and its
// helpers unchanged — runDirect for statements no repository would issue, and
// queryPlan for the two-row streaming reads whose branch depends on the plan:
//
//   - A malformed row. Every timestamp column is plain TEXT, so a direct INSERT
//     or UPDATE can put a value in one that parseTime refuses. Nothing
//     artificial about it: this is the row a botched restore, a hand-edited
//     index or an older writer leaves behind.
//   - A hidden table. ALTER TABLE ... RENAME takes the name a repository's SQL is
//     written against out from under it, so the one statement naming it fails
//     while everything around it still works.
//   - A trigger. The schema declares none, so any trigger here is the test's;
//     RAISE(ABORT) makes one named statement fail with a constraint violation.
//   - A table swapped for a view over it. Five scenarios need a read that starts
//     well and fails on a later row, which no row of data can express on its own:
//     the refusal is an expression in the view — abs() of the most negative
//     integer, which has no positive counterpart — and a covering index in the
//     listing's own order is what keeps SQLite from sorting, since a sort
//     consumes every row before it yields the first and would move the failure to
//     the query instead. Each of those five asserts the plan for exactly that
//     reason. One more, scenario 121, uses a view to hand back a season number
//     that is not a number, which STRICT forbids storing.
//
// openPairingIndex is reused rather than copied under a catalogue name: it opens
// a migrated index and returns it with the path, and nothing about it is specific
// to pairing.
//
// Two of the scenarios below are not failures at all — 105 and 122, a series and
// an episode written twice. They are here rather than in repository_test.go
// because each is the successful half of the same two-way branch the scenario
// beside it damages: the row that is already there, whose stored added_at is read
// back and reused. Stating both together is what makes the pair legible.
//
// The numbering continues the rest of the package rather than restarting.
//
// Scenarios:
//  93. reconciling against an index that has lost its library table is a fault,
//     not a root nobody has seen before — checks: the error naming the
//     reconciliation step and the missing table, that it is neither ErrConflict
//     nor ErrNotFound, that no roots came back, and that nothing was inserted
//  94. a root the index refuses to insert is reported and leaves the table empty
//     — checks: the error against ErrConflict, that no roots came back, and the
//     rows the table holds afterwards
//  95. each of a root's two timestamps is reported by the value that could not be
//     read — checks: Get's error for a bad created_at and a bad updated_at, that
//     neither is ErrNotFound, and the zero Library returned with each
//  96. listing roots against a closed index reports the pool, not a collection
//     with no roots — checks: the error naming the listing step and the closed
//     pool, and that no roots came back
//  97. a root whose stored timestamp cannot be read stops the listing rather than
//     being skipped — checks: the error naming the listing step and the
//     unreadable value, and that no roots came back
//  98. a read that fails partway through the root listing is not a short list —
//     checks: the query plan the branch depends on, the error naming the listing
//     step, and that the root read before the failure did not come back alone
//  99. writing a film against an index that has lost its movie table is a fault —
//     checks: the error naming the writing step and the missing table, that it is
//     neither ErrConflict nor ErrNotFound, and the zero Movie returned
//  100. re-writing a film whose stored added_at cannot be read is reported, and
//     the row it would have replaced is left alone — checks: the error naming the
//     writing step and the unreadable value, the zero Movie returned, and the
//     title the row still holds afterwards
//  101. each of a film's two timestamps is reported by the value that could not be
//     read — checks: Get's error for a bad added_at and a bad updated_at, that
//     neither is ErrNotFound, and the zero Movie returned with each
//  102. listing films against a closed index reports the pool — checks: the error
//     naming the listing step and the closed pool, and that no films came back
//  103. a film whose stored timestamp cannot be read stops the listing — checks:
//     the error naming the listing step and the unreadable value, and that no
//     films came back
//  104. a read that fails partway through the film listing is not a short list —
//     checks: the query plan, the error naming the listing step, and that the
//     film read before the failure did not come back alone
//  105. a series written twice keeps its identifier and the time it was first seen
//     — checks: Series.ID and Series.AddedAt across the two writes, the Title the
//     second write set, and the rows the table holds afterwards
//  106. writing a series against an index that has lost its series table is a
//     fault — checks: the error naming the writing step and the missing table,
//     that it is neither ErrConflict nor ErrNotFound, and the zero Series returned
//  107. re-writing a series whose stored added_at cannot be read is reported, and
//     the row it would have replaced is left alone — checks: the error naming the
//     writing step and the unreadable value, the zero Series returned, and the
//     title the row still holds afterwards
//  108. stamping a series against a closed index is reported — checks: the error
//     naming the stamping step and the closed pool
//  109. pruning empty series against an index that has lost its series table is a
//     fault, not a root with nothing to prune — checks: the error naming the
//     pruning step and the missing table, and the count returned with it
//  110. each of a series' two timestamps is reported by the value that could not
//     be read — checks: Get's error for a bad added_at and a bad updated_at, that
//     neither is ErrNotFound, and the zero Series returned with each
//  111. listing series against a closed index reports the pool — checks: the error
//     naming the listing step and the closed pool, and that no series came back
//  112. a series whose stored timestamp cannot be read stops the listing — checks:
//     the error naming the listing step and the unreadable value, and that no
//     series came back
//  113. a read that fails partway through the series listing is not a short list —
//     checks: the query plan, the error naming the listing step, and that the
//     series read before the failure did not come back alone
//  114. writing a season against an index that has lost its season table is a
//     fault — checks: the error naming the writing step and the missing table,
//     that it is neither ErrConflict nor ErrNotFound, and the zero Season returned
//  115. re-writing a season whose stored added_at cannot be read is reported, and
//     the row it would have replaced is left alone — checks: the error naming the
//     writing step and the unreadable value, the zero Season returned, and the
//     folder name the row still holds afterwards
//  116. pruning empty seasons against an index that has lost its season table is a
//     fault — checks: the error naming the pruning step and the missing table,
//     and the count returned with it
//  117. each of a season's two timestamps is reported by the value that could not
//     be read — checks: Get's error for a bad added_at and a bad updated_at, that
//     neither is ErrNotFound, and the zero Season returned with each
//  118. listing seasons against a closed index reports the pool — checks: the
//     error naming the listing step and the closed pool, and that no seasons came
//     back
//  119. a season whose stored timestamp cannot be read stops the listing — checks:
//     the error naming the listing step and the unreadable value, and that no
//     seasons came back
//  120. a read that fails partway through the season listing is not a short list —
//     checks: the query plan, the error naming the listing step, and that the
//     season read before the failure did not come back alone
//  121. the lean season listing reports a row it cannot read rather than returning
//     it blank — checks: ListByLibraryLean's error for a season number that is
//     not a number, for a bad added_at and for a bad updated_at, and that no
//     seasons came back with any of them
//  122. an episode written twice keeps its identifier and the time it was first
//     seen — checks: Episode.ID and Episode.AddedAt across the two writes, the
//     Title the second write set, and the rows the table holds afterwards
//  123. a batch whose failure is not a taken slot abandons the whole batch —
//     checks: the error naming the writing step and the missing table, that it is
//     not ErrConflict, that no results came back, and that nothing was written
//  124. re-writing an episode whose stored added_at cannot be read is reported,
//     and the row it would have replaced is left alone — checks: the error naming
//     the writing step and the unreadable value, the zero Episode returned, and
//     the title the row still holds afterwards
//  125. each of an episode's two timestamps is reported by the value that could
//     not be read — checks: Get's error for a bad added_at and a bad updated_at,
//     that neither is ErrNotFound, and the zero Episode returned with each
//  126. listing episodes against a closed index reports the pool — checks: the
//     error naming the listing step and the closed pool, and that no episodes
//     came back
//  127. an episode whose stored timestamp cannot be read stops the listing —
//     checks: the error naming the listing step and the unreadable value, and
//     that no episodes came back
//  128. a read that fails partway through the episode listing is not a short list
//     — checks: the query plan, the error naming the listing step, and that the
//     episode read before the failure did not come back alone
//  195. listing a root's seasons after library_id has moved off series is a fault,
//     not every root's seasons — checks: the error naming the listing step and the
//     missing column, and that no seasons came back
//  196. the lean season listing fails the same way — checks: the same three as
//     195
//  197. listing a root's episodes after the move is a fault, not every root's
//     episodes — checks: the error naming the listing step and the missing column,
//     and that no episodes came back
//  198. pruning a root's empty seasons after the move is a fault that prunes
//     nothing — checks: the error naming the pruning step and the missing column,
//     the count returned with it, and that another root's empty season survives
//  199. pruning a root's empty series after the move is a fault — checks: the
//     error naming the pruning step and the missing column, and the count returned
//     with it. Unlike 195 to 198 this already held before the by-library
//     subqueries were qualified: the statement is a top-level DELETE with no outer
//     row to fall back on, and is pinned so that it keeps holding
//
// Out of scope:
//   - RowsAffected failing. Neither DeleteEmptyForLibrary has an unreached branch
//     there: both return that error on the path a successful prune already takes,
//     which repository_test.go scenarios 17 and 18 cover.
//   - Rollback failing, and Commit failing, which tx_test.go covers and explains.
//   - The name of the root that failed surviving in the message. That is
//     tx_test.go scenario 55's to check; scenario 94 here reaches the same wrap
//     through the insert rather than the update, and deliberately asserts only
//     the sentinel and the rollback, not the message, so there is exactly one
//     place that pins the wording.
package storage_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// unreadableAdded and unreadableUpdated are two values the timestamp columns
// accept and parseTime refuses, kept distinct from each other on purpose.
//
// Every scan helper in these five files reads two timestamps in a fixed order —
// created_at or added_at first, updated_at second — and reports the first one it
// cannot read. time.Parse quotes the offending value into its own message, so
// two different values are what let a scenario assert *which* of the two
// timestamps it reached rather than only that one of them failed.
const (
	unreadableAdded   = "not-a-timestamp-added"
	unreadableUpdated = "not-a-timestamp-updated"
)

// missingTable is the fragment SQLite puts in front of a name a statement asked
// for and the schema no longer has.
//
// Asserted rather than assumed, in every scenario that renames a table away,
// because the alternative is vacuous: each of these methods already names its
// own table in its step prefix — "writing a movie", "removing empty seasons" —
// so a check that the message mentions the table would pass whatever went wrong.
// This one only passes if the staged cause is the cause.
const missingTable = "no such table"

// missingColumn is missingTable's counterpart for a column a statement named and
// the schema no longer has, asserted for the same reason.
const missingColumn = "no such column"

// overflowLiteral is the most negative 64-bit integer, which SQLite's abs() has
// no positive counterpart for and refuses to compute.
//
// It is what the five streaming-read scenarios poison one row with: taken from a
// column so that nothing can fold it away before the query runs, and reached only
// on the second row so that the listing yields one good row first.
const overflowLiteral = "-9223372036854775808"

// TestLibraryRepositoryFailures covers what LibraryRepo answers when the index
// cannot give it what it asked for. See the file header for the scenario list.
func TestLibraryRepositoryFailures(t *testing.T) {
	t.Parallel()

	t.Run("reconciling against an index that has lost its library table is a fault",
		func(t *testing.T) {
			// Attributes checked: the error naming the reconciliation step and the
			// missing table, the error against ErrConflict and ErrNotFound, the roots
			// returned alongside it, and the rows the table holds afterwards.
			t.Parallel()

			db, path := openPairingIndex(t)
			// The whole table, so that findRoot's first lookup is what meets the
			// failure — before anything has been decided about whether this root is new.
			runDirect(t, path, `ALTER TABLE library RENAME TO library_hidden`)

			synced, err := db.Libraries().Sync(t.Context(), configuredRoots())

			if err == nil {
				t.Fatalf("Sync() against an index with no library table = nil, want an error: a "+
					"server told its roots were reconciled goes on to scan against an index that "+
					"recorded nothing; it returned %v", synced)
			}
			if want := "reconciling library roots"; !strings.Contains(err.Error(), want) {
				t.Errorf("Sync() = %v, want the message to carry %q: this error surfaces at "+
					"startup, where the step that failed is the whole of the diagnosis", err, want)
			}
			if !strings.Contains(err.Error(), missingTable) {
				t.Errorf("Sync() = %v, want the message to say there is %q: without it this "+
					"scenario would pass on any failure at all, including one it did not stage",
					err, missingTable)
			}
			// Neither sentinel, because both would be read as a condition in the
			// configuration rather than a broken index — and an operator sent to check
			// their add-on options would find nothing wrong with them.
			if errors.Is(err, storage.ErrConflict) || errors.Is(err, storage.ErrNotFound) {
				t.Errorf("Sync() = %v, want neither ErrConflict nor ErrNotFound: a statement that "+
					"could not run has established neither that a root collides nor that one is "+
					"missing", err)
			}
			if synced != nil {
				t.Errorf("Sync() returned %v alongside %v, want no roots", synced, err)
			}
			if got, want := countRows(t, path, "library_hidden"), 0; got != want {
				t.Errorf("the library table holds %d rows afterwards, want %d: a reconciliation "+
					"that failed on its first lookup must not have minted anything", got, want)
			}
		})

	t.Run("a root the index refuses to insert leaves the table empty", func(t *testing.T) {
		// Attributes checked: the error against ErrConflict, the roots returned
		// alongside it, and the rows the table holds afterwards.
		t.Parallel()

		db, path := openPairingIndex(t)
		// findRoot's two lookups both run and both miss — the table is there and
		// empty — so the root is new and the insert is what fails. A trigger rather
		// than a unique index because the index can only refuse a name or path
		// something else already holds, which is the update path tx_test.go
		// scenario 55 already covers.
		runDirect(t, path,
			`CREATE TRIGGER refuse_the_root BEFORE INSERT ON library
			 BEGIN SELECT RAISE(ABORT, 'staged: the root cannot be inserted'); END`)

		synced, err := db.Libraries().Sync(t.Context(), configuredRoots())

		if !errors.Is(err, storage.ErrConflict) {
			t.Fatalf("Sync() with the insert refused = %v, want ErrConflict: a constraint the "+
				"schema enforced is what this sentinel is for", err)
		}
		if synced != nil {
			t.Errorf("Sync() returned %v alongside %v, want no roots: a caller handed a root "+
				"back would scan against an identifier no row carries", synced, err)
		}
		// Both roots, not just the one that failed: the first insert is what the
		// trigger refused, the second was never attempted, and the transaction takes
		// the whole call back either way.
		if got, want := countRows(t, path, "library"), 0; got != want {
			t.Errorf("the library table holds %d rows afterwards, want %d", got, want)
		}
	})

	t.Run("each of a root's timestamps is reported by the value that could not be read",
		func(t *testing.T) {
			// Attributes checked: Get's error per column, the error against ErrNotFound,
			// and the Library returned alongside it.
			t.Parallel()

			cases := []struct {
				name string
				// createdAt and updatedAt are written into the row in that order, and
				// want is the one of them the error has to carry.
				createdAt string
				updatedAt string
				want      string
			}{
				{
					name:      "the created_at scanLibrary reads first",
					createdAt: unreadableAdded,
					updatedAt: storedBase,
					want:      unreadableAdded,
				},
				{
					name:      "the updated_at it reads second",
					createdAt: storedBase,
					updatedAt: unreadableUpdated,
					want:      unreadableUpdated,
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					// Attributes checked: the error, the error against ErrNotFound, and
					// Library.ID.
					t.Parallel()

					db, path := openPairingIndex(t)
					runDirect(t, path,
						`INSERT INTO library (id, name, type, path, created_at, updated_at)
						 VALUES ('lib_x','Filme','movie','/media/filme','`+tc.createdAt+`','`+
							tc.updatedAt+`')`)

					root, err := db.Libraries().Get(t.Context(), "lib_x")

					if err == nil {
						t.Fatalf("Get() over a root with an unreadable %s = nil, want an error; it "+
							"returned %+v", tc.name, root)
					}
					if want := "reading a library root"; !strings.Contains(err.Error(), want) {
						t.Errorf("Get() = %v, want the message to carry %q", err, want)
					}
					if !strings.Contains(err.Error(), tc.want) {
						t.Errorf("Get() = %v, want the message to carry the value it could not read, "+
							"%q: the other timestamp of this row is readable, and an error naming it "+
							"would send an operator to the wrong column", err, tc.want)
					}
					if errors.Is(err, storage.ErrNotFound) {
						t.Errorf("Get() = %v, want it not to answer ErrNotFound: a damaged root is a "+
							"fault to fix, and a caller that renders a miss would report a configured "+
							"root as one the server never had", err)
					}
					if root.ID != "" {
						t.Errorf("Get() returned %+v alongside %v, want the zero Library", root, err)
					}
				})
			}
		})

	t.Run("listing roots against a closed index reports the pool", func(t *testing.T) {
		// Attributes checked: the error naming the listing step and the closed pool,
		// and the roots returned alongside it.
		t.Parallel()

		roots, err := closedIndex(t).Libraries().List(t.Context())

		if err == nil {
			t.Fatalf("List() against a closed index = nil, want an error: a collection shown "+
				"with no roots looks like one nobody has configured; it returned %v", roots)
		}
		if want := "listing library roots"; !strings.Contains(err.Error(), want) {
			t.Errorf("List() = %v, want the message to carry %q", err, want)
		}
		if want := "closed"; !strings.Contains(err.Error(), want) {
			t.Errorf("List() = %v, want the message to say the pool was %q", err, want)
		}
		if roots != nil {
			t.Errorf("List() returned %v alongside %v, want no roots", roots, err)
		}
	})

	t.Run("a root whose stored timestamp cannot be read stops the listing", func(t *testing.T) {
		// Attributes checked: the error naming the listing step and the unreadable
		// value, and the roots returned alongside it.
		t.Parallel()

		db, path := openPairingIndex(t)
		// One good root and one damaged one, so that the assertion below is about the
		// listing refusing to be partial rather than about it having nothing to return.
		runDirect(t, path,
			`INSERT INTO library (id, name, type, path, created_at, updated_at) VALUES
			   ('lib_good','Filme','movie','/media/filme','`+storedBase+`','`+storedBase+`'),
			   ('lib_bad','Serien','series','/media/serien','`+unreadableAdded+`','`+storedBase+`')`)

		roots, err := db.Libraries().List(t.Context())

		if err == nil {
			t.Fatalf("List() over an unreadable row = nil, want an error: a root silently "+
				"dropped is a whole branch of the collection nobody can scan; it returned %v",
				roots)
		}
		if want := "listing library roots"; !strings.Contains(err.Error(), want) {
			t.Errorf("List() = %v, want the message to carry %q", err, want)
		}
		if !strings.Contains(err.Error(), unreadableAdded) {
			t.Errorf("List() = %v, want the message to carry the value it could not read, %q",
				err, unreadableAdded)
		}
		if roots != nil {
			t.Errorf("List() returned %v alongside %v, want no roots: half a list is worse than "+
				"none, because nothing tells the caller it is half", roots, err)
		}
	})

	t.Run("a read that fails partway through the root listing is not a short list",
		func(t *testing.T) {
			// Attributes checked: the query plan the branch depends on, the error naming
			// the listing step, and the roots returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			// The branch under test is the one after the iteration — rows.Err() — which
			// needs a read that starts well and fails on a later row. The view supplies
			// an expression SQLite refuses to evaluate, on the second root only; the
			// covering index in the listing's own order supplies the rest, because
			// without it SQLite sorts and a sort would move the failure to the query.
			runDirect(t, path,
				`ALTER TABLE library RENAME TO library_source`,
				`ALTER TABLE library_source ADD COLUMN overflow INTEGER`,
				`INSERT INTO library_source
				   (id, name, type, path, created_at, updated_at, overflow) VALUES
				   ('lib_first','Filme','movie','/media/filme','`+storedBase+`','`+storedBase+`',0),
				   ('lib_second','Serien','series','/media/serien','`+storedBase+`','`+storedBase+`',`+
					overflowLiteral+`)`,
				`CREATE INDEX library_source_listing ON library_source
				   (name, id, type, path, created_at, updated_at, overflow)`,
				`CREATE VIEW library (id, name, type, path, created_at, updated_at) AS
				   SELECT id, name, type,
				          CASE WHEN overflow < 0 THEN abs(overflow) ELSE path END,
				          created_at, updated_at
				     FROM library_source`)

			// LibraryRepo.List's statement, restated. It has to be: the plan is what
			// decides whether this scenario reaches rows.Err() at all, and a copy that
			// drifted from the repository's own column list would be asserting about a
			// different query.
			const listing = `SELECT id, name, type, path, created_at, updated_at ` +
				`FROM library ORDER BY name`
			if plan := queryPlan(t, path, listing); strings.Contains(plan, "TEMP B-TREE") {
				t.Fatalf("the plan for the root listing is %q, which sorts before it yields: this "+
					"scenario would then fail at the query rather than during the iteration, and "+
					"would silently stop covering the branch after the loop", plan)
			}

			roots, err := db.Libraries().List(t.Context())

			if err == nil {
				t.Fatalf("List() over a read that fails partway = nil, want an error; it returned %v",
					roots)
			}
			if want := "listing library roots"; !strings.Contains(err.Error(), want) {
				t.Errorf("List() = %v, want the message to carry %q", err, want)
			}
			if roots != nil {
				t.Errorf("List() returned %v alongside %v, want no roots: the first root was read "+
					"before the failure, and handing it back on its own would report the "+
					"collection's other roots as gone", roots, err)
			}
		})
}

// TestMovieRepositoryFailures covers what MovieRepo answers when a statement it
// issued could not run or a row it read back could not be understood. See the
// file header for the scenario list.
func TestMovieRepositoryFailures(t *testing.T) {
	t.Parallel()

	t.Run("writing a film against an index that has lost its movie table is a fault",
		func(t *testing.T) {
			// Attributes checked: the error naming the writing step and the missing table,
			// the error against ErrConflict and ErrNotFound, and the Movie returned.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			file := seedFile(t, db, root.ID, "Das Boot.mkv")
			runDirect(t, path, `ALTER TABLE movie RENAME TO movie_hidden`)

			movie, err := db.Movies().Upsert(t.Context(), library.Movie{
				LibraryID:   root.ID,
				MediaFileID: file.ID,
				Title:       "Das Boot",
			})

			if err == nil {
				t.Fatalf("Upsert() against an index with no movie table = nil, want an error; it "+
					"returned %+v", movie)
			}
			if want := "writing a movie"; !strings.Contains(err.Error(), want) {
				t.Errorf("Upsert() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), missingTable) {
				t.Errorf("Upsert() = %v, want the message to say there is %q", err, missingTable)
			}
			// The lookup that failed is the one deciding whether this film is already
			// indexed. Reported as either sentinel it would read as an answer to that
			// question, which it is not.
			if errors.Is(err, storage.ErrConflict) || errors.Is(err, storage.ErrNotFound) {
				t.Errorf("Upsert() = %v, want neither ErrConflict nor ErrNotFound: a scan that "+
					"recorded this against the file would blame the library for a broken index", err)
			}
			if movie.ID != "" {
				t.Errorf("Upsert() returned %+v alongside %v, want the zero Movie", movie, err)
			}
		})

	t.Run("re-writing a film whose stored added_at cannot be read is reported",
		func(t *testing.T) {
			// Attributes checked: the error naming the writing step and the unreadable
			// value, the Movie returned alongside it, and the title the row still holds.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			file := seedFile(t, db, root.ID, "Das Boot.mkv")
			seedMovie(t, db, root.ID, file.ID, "Das Boot")
			// The row is found, so the write takes the branch that reuses what is
			// already stored — and that is the value it cannot read.
			runDirect(t, path, `UPDATE movie SET added_at = '`+unreadableAdded+`'`)

			movie, err := db.Movies().Upsert(t.Context(), library.Movie{
				LibraryID:   root.ID,
				MediaFileID: file.ID,
				Title:       "Das Boot (1981)",
			})

			if err == nil {
				t.Fatalf("Upsert() over a row with an unreadable added_at = nil, want an error; it "+
					"returned %+v", movie)
			}
			if want := "writing a movie"; !strings.Contains(err.Error(), want) {
				t.Errorf("Upsert() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), unreadableAdded) {
				t.Errorf("Upsert() = %v, want the message to carry the value it could not read, %q",
					err, unreadableAdded)
			}
			if movie.ID != "" {
				t.Errorf("Upsert() returned %+v alongside %v, want the zero Movie", movie, err)
			}
			// The damaged row is still the damaged row: a write that gave up before the
			// statement must not have half-applied the new title.
			if got, want := countRows(t, path, `movie WHERE title = 'Das Boot'`), 1; got != want {
				t.Errorf("%d rows still carry the original title, want %d: nothing was written, so "+
					"nothing may have changed", got, want)
			}
		})

	t.Run("each of a film's timestamps is reported by the value that could not be read",
		func(t *testing.T) {
			// Attributes checked: Get's error per column, the error against ErrNotFound,
			// and the Movie returned alongside it.
			t.Parallel()

			cases := []struct {
				name string
				// addedAt and updatedAt are written into the row in that order, and want
				// is the one of them the error has to carry.
				addedAt   string
				updatedAt string
				want      string
			}{
				{
					name:      "the added_at scanMovie reads first",
					addedAt:   unreadableAdded,
					updatedAt: storedBase,
					want:      unreadableAdded,
				},
				{
					name:      "the updated_at it reads second",
					addedAt:   storedBase,
					updatedAt: unreadableUpdated,
					want:      unreadableUpdated,
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					// Attributes checked: the error, the error against ErrNotFound, and
					// Movie.ID.
					t.Parallel()

					db, path := openPairingIndex(t)
					root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
					file := seedFile(t, db, root.ID, "Das Boot.mkv")
					movie := seedMovie(t, db, root.ID, file.ID, "Das Boot")
					runDirect(t, path, `UPDATE movie SET added_at = '`+tc.addedAt+
						`', updated_at = '`+tc.updatedAt+`'`)

					read, err := db.Movies().Get(t.Context(), movie.ID)

					if err == nil {
						t.Fatalf("Get() over a film with an unreadable %s = nil, want an error; it "+
							"returned %+v", tc.name, read)
					}
					if want := "reading a movie"; !strings.Contains(err.Error(), want) {
						t.Errorf("Get() = %v, want the message to carry %q", err, want)
					}
					if !strings.Contains(err.Error(), tc.want) {
						t.Errorf("Get() = %v, want the message to carry the value it could not read, %q",
							err, tc.want)
					}
					if errors.Is(err, storage.ErrNotFound) {
						t.Errorf("Get() = %v, want it not to answer ErrNotFound: the API renders that "+
							"as a 404, and a film the household can see in a listing would answer one",
							err)
					}
					if read.ID != "" {
						t.Errorf("Get() returned %+v alongside %v, want the zero Movie", read, err)
					}
				})
			}
		})

	t.Run("listing films against a closed index reports the pool", func(t *testing.T) {
		// Attributes checked: the error naming the listing step and the closed pool,
		// and the films returned alongside it.
		t.Parallel()

		movies, err := closedIndex(t).Movies().List(t.Context(), "")

		if err == nil {
			t.Fatalf("List() against a closed index = nil, want an error: an empty film list "+
				"is what a household sees when the collection is gone; it returned %v", movies)
		}
		if want := "listing movies"; !strings.Contains(err.Error(), want) {
			t.Errorf("List() = %v, want the message to carry %q", err, want)
		}
		if want := "closed"; !strings.Contains(err.Error(), want) {
			t.Errorf("List() = %v, want the message to say the pool was %q", err, want)
		}
		if movies != nil {
			t.Errorf("List() returned %v alongside %v, want no films", movies, err)
		}
	})

	t.Run("a film whose stored timestamp cannot be read stops the listing", func(t *testing.T) {
		// Attributes checked: the error naming the listing step and the unreadable
		// value, and the films returned alongside it.
		t.Parallel()

		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		good := seedFile(t, db, root.ID, "Amelie.mkv")
		bad := seedFile(t, db, root.ID, "Brazil.mkv")
		seedMovie(t, db, root.ID, good.ID, "Amelie")
		seedMovie(t, db, root.ID, bad.ID, "Brazil")
		// Only the second film in title order, so that the listing has read one row
		// successfully before it meets the one it cannot read.
		runDirect(t, path, `UPDATE movie SET added_at = '`+unreadableAdded+
			`' WHERE title = 'Brazil'`)

		movies, err := db.Movies().List(t.Context(), "")

		if err == nil {
			t.Fatalf("List() over an unreadable row = nil, want an error; it returned %v", movies)
		}
		if want := "listing movies"; !strings.Contains(err.Error(), want) {
			t.Errorf("List() = %v, want the message to carry %q", err, want)
		}
		if !strings.Contains(err.Error(), unreadableAdded) {
			t.Errorf("List() = %v, want the message to carry the value it could not read, %q",
				err, unreadableAdded)
		}
		if movies != nil {
			t.Errorf("List() returned %v alongside %v, want no films: a listing that dropped the "+
				"damaged row would tell the household that film is gone", movies, err)
		}
	})

	t.Run("a read that fails partway through the film listing is not a short list",
		func(t *testing.T) {
			// Attributes checked: the query plan the branch depends on, the error naming
			// the listing step, and the films returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			// The same shape as the root listing above: a view that refuses one row, and
			// a covering index in the listing's own order so that SQLite streams rather
			// than sorts. media_file_id carries the refusal because title and id are what
			// the ordering is built on.
			//
			// The two media_file rows are new since issue #98: MovieRepo.List now joins
			// media_file to exclude a film whose file is tombstoned, so without a live
			// row at each media_file_id the join would match nothing, the listing would
			// come back empty and succeed, and the row that refuses to be read would
			// never be reached at all. Both are written with deleted_at null — the
			// tombstone filter is not what this scenario is about.
			runDirect(t, path,
				`ALTER TABLE movie RENAME TO movie_source`,
				`ALTER TABLE movie_source ADD COLUMN overflow INTEGER`,
				`INSERT INTO media_file
				   (id, library_id, relative_path, size_bytes, mtime_unix_nano, playable,
				    created_at, updated_at, deleted_at) VALUES
				   ('mf_first','lib_x','Amelie.mkv',1,0,1,'`+storedBase+`','`+storedBase+`',NULL),
				   ('mf_second','lib_x','Brazil.mkv',1,0,1,'`+storedBase+`','`+storedBase+`',NULL)`,
				`INSERT INTO movie_source
				   (id, library_id, media_file_id, title, year, duration_seconds, image_id,
				    added_at, updated_at, overflow) VALUES
				   ('mov_first','lib_x','mf_first','Amelie',NULL,NULL,NULL,
				    '`+storedBase+`','`+storedBase+`',0),
				   ('mov_second','lib_x','mf_second','Brazil',NULL,NULL,NULL,
				    '`+storedBase+`','`+storedBase+`',`+overflowLiteral+`)`,
				`CREATE INDEX movie_source_listing ON movie_source
				   (title, id, library_id, media_file_id, year, duration_seconds, image_id,
				    added_at, updated_at, overflow)`,
				`CREATE VIEW movie (id, library_id, media_file_id, title, year, duration_seconds,
				                    image_id, description, added_at, updated_at) AS
				   SELECT id, library_id,
				          CASE WHEN overflow < 0 THEN abs(overflow) ELSE media_file_id END,
				          title, year, duration_seconds, image_id, description, added_at, updated_at
				     FROM movie_source`)

			// MovieRepo.List's statement for an empty libraryID, restated — including
			// the media_file join it gained in #98, since a plan asserted against the
			// pre-join statement would say nothing about the query that actually runs.
			// See the root listing above for why the plan is asserted rather than
			// assumed.
			const listing = `SELECT m.id, m.library_id, m.media_file_id, m.title, m.year, ` +
				`m.duration_seconds, m.image_id, m.description, m.added_at, m.updated_at FROM movie m ` +
				`JOIN media_file mf ON mf.id = m.media_file_id AND mf.deleted_at IS NULL ` +
				`ORDER BY m.title, m.id`
			if plan := queryPlan(t, path, listing); strings.Contains(plan, "TEMP B-TREE") {
				t.Fatalf("the plan for the film listing is %q, which sorts before it yields: the "+
					"failure would then arrive at the query rather than during the iteration", plan)
			}

			movies, err := db.Movies().List(t.Context(), "")

			if err == nil {
				t.Fatalf("List() over a read that fails partway = nil, want an error; it returned %v",
					movies)
			}
			if want := "listing movies"; !strings.Contains(err.Error(), want) {
				t.Errorf("List() = %v, want the message to carry %q", err, want)
			}
			if movies != nil {
				t.Errorf("List() returned %v alongside %v, want no films: the first film was read "+
					"before the failure, and a one-film library is not what this collection holds",
					movies, err)
			}
		})
}

// TestSeriesRepositoryFailures covers SeriesRepo's existing-row branch and what
// it answers when a statement could not run. See the file header for the
// scenario list.
func TestSeriesRepositoryFailures(t *testing.T) {
	t.Parallel()

	t.Run("a series written twice keeps its identifier and the time it was first seen",
		func(t *testing.T) {
			// Attributes checked: Series.ID and Series.AddedAt across the two writes, the
			// Title the second write set, and the rows the table holds afterwards.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)

			first, err := db.Series().Upsert(t.Context(), library.Series{
				LibraryID:  root.ID,
				FolderName: "Dark",
				Title:      "Dark",
			})
			if err != nil {
				t.Fatalf("writing the series the first time: %v", err)
			}

			// The same folder under the same root, which is the key: a re-parse that
			// improved the title must reach the row that is already there rather than
			// standing a second series beside it.
			second, err := db.Series().Upsert(t.Context(), library.Series{
				LibraryID:  root.ID,
				FolderName: "Dark",
				Title:      "Dark (2017)",
			})
			if err != nil {
				t.Fatalf("writing the series the second time: %v", err)
			}

			if second.ID != first.ID {
				t.Errorf("Upsert() returned ID %q the second time, want %q: every season and "+
					"episode row already points at the first one", second.ID, first.ID)
			}
			// The stored added_at read back and reused, which is the branch this pins:
			// a second write must not report the series as newly discovered.
			if !second.AddedAt.Equal(first.AddedAt) {
				t.Errorf("Upsert() returned AddedAt %v the second time, want %v: a re-parse is "+
					"not a discovery", second.AddedAt, first.AddedAt)
			}
			if want := "Dark (2017)"; second.Title != want {
				t.Errorf("Upsert() returned Title %q, want %q", second.Title, want)
			}
			if got, want := countRows(t, path, "series"), 1; got != want {
				t.Errorf("the series table holds %d rows afterwards, want %d", got, want)
			}
		})

	t.Run("writing a series against an index that has lost its series table is a fault",
		func(t *testing.T) {
			// Attributes checked: the error naming the writing step and the missing table,
			// the error against ErrConflict and ErrNotFound, and the Series returned.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			runDirect(t, path, `ALTER TABLE series RENAME TO series_hidden`)

			series, err := db.Series().Upsert(t.Context(), library.Series{
				LibraryID:  root.ID,
				FolderName: "Dark",
				Title:      "Dark",
			})

			if err == nil {
				t.Fatalf("Upsert() against an index with no series table = nil, want an error; it "+
					"returned %+v", series)
			}
			if want := "writing a series"; !strings.Contains(err.Error(), want) {
				t.Errorf("Upsert() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), missingTable) {
				t.Errorf("Upsert() = %v, want the message to say there is %q", err, missingTable)
			}
			if errors.Is(err, storage.ErrConflict) || errors.Is(err, storage.ErrNotFound) {
				t.Errorf("Upsert() = %v, want neither ErrConflict nor ErrNotFound: the scanner "+
					"records a conflict against the folder and carries on, which here would bury a "+
					"broken index in a scan report", err)
			}
			if series.ID != "" {
				t.Errorf("Upsert() returned %+v alongside %v, want the zero Series", series, err)
			}
		})

	t.Run("re-writing a series whose stored added_at cannot be read is reported",
		func(t *testing.T) {
			// Attributes checked: the error naming the writing step and the unreadable
			// value, the Series returned alongside it, and the title the row still holds.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			seedSeries(t, db, root.ID, "Dark")
			runDirect(t, path, `UPDATE series SET added_at = '`+unreadableAdded+`'`)

			series, err := db.Series().Upsert(t.Context(), library.Series{
				LibraryID:  root.ID,
				FolderName: "Dark",
				Title:      "Dark (2017)",
			})

			if err == nil {
				t.Fatalf("Upsert() over a row with an unreadable added_at = nil, want an error; it "+
					"returned %+v", series)
			}
			if want := "writing a series"; !strings.Contains(err.Error(), want) {
				t.Errorf("Upsert() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), unreadableAdded) {
				t.Errorf("Upsert() = %v, want the message to carry the value it could not read, %q",
					err, unreadableAdded)
			}
			if series.ID != "" {
				t.Errorf("Upsert() returned %+v alongside %v, want the zero Series", series, err)
			}
			if got, want := countRows(t, path, `series WHERE title = 'Dark'`), 1; got != want {
				t.Errorf("%d rows still carry the original title, want %d", got, want)
			}
		})

	t.Run("stamping a series against a closed index is reported", func(t *testing.T) {
		// Attributes checked: the error naming the stamping step and the closed pool.
		t.Parallel()

		// Touch tolerates updating nothing, which is a series that vanished under the
		// scanner, but not a statement that could not run at all — and this is the
		// only way to tell those two apart from outside.
		err := closedIndex(t).Series().Touch(t.Context(), "ser_whatever", storedTime(pairingBase))

		if err == nil {
			t.Fatal("Touch() against a closed index = nil, want an error: a client polling " +
				"UpdatedAt to notice a new episode would never see one, and nothing would say why")
		}
		if want := "stamping a series as changed"; !strings.Contains(err.Error(), want) {
			t.Errorf("Touch() = %v, want the message to carry %q", err, want)
		}
		if want := "closed"; !strings.Contains(err.Error(), want) {
			t.Errorf("Touch() = %v, want the message to say the pool was %q", err, want)
		}
	})

	t.Run("pruning empty series against an index that has lost its series table is a fault",
		func(t *testing.T) {
			// Attributes checked: the error naming the pruning step and the missing table,
			// and the count returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			runDirect(t, path, `ALTER TABLE series RENAME TO series_hidden`)

			removed, err := db.Series().DeleteEmptyForLibrary(t.Context(), root.ID)

			if err == nil {
				t.Fatalf("DeleteEmptyForLibrary() against an index with no series table = nil, "+
					"want an error: a scan report saying nothing was pruned is indistinguishable "+
					"from a root with nothing to prune; it returned %d", removed)
			}
			if want := "removing empty series"; !strings.Contains(err.Error(), want) {
				t.Errorf("DeleteEmptyForLibrary() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), missingTable) {
				t.Errorf("DeleteEmptyForLibrary() = %v, want the message to say there is %q",
					err, missingTable)
			}
			if removed != 0 {
				t.Errorf("DeleteEmptyForLibrary() returned %d alongside %v, want 0: a count from a "+
					"statement that never ran would be added straight into a scan report", removed, err)
			}
		})

	t.Run("each of a series' timestamps is reported by the value that could not be read",
		func(t *testing.T) {
			// Attributes checked: Get's error per column, the error against ErrNotFound,
			// and the Series returned alongside it.
			t.Parallel()

			cases := []struct {
				name string
				// addedAt and updatedAt are written into the row in that order, and want
				// is the one of them the error has to carry.
				addedAt   string
				updatedAt string
				want      string
			}{
				{
					name:      "the added_at scanSeries reads first",
					addedAt:   unreadableAdded,
					updatedAt: storedBase,
					want:      unreadableAdded,
				},
				{
					name:      "the updated_at it reads second",
					addedAt:   storedBase,
					updatedAt: unreadableUpdated,
					want:      unreadableUpdated,
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					// Attributes checked: the error, the error against ErrNotFound, and
					// Series.ID.
					t.Parallel()

					db, path := openPairingIndex(t)
					root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
					series := seedSeries(t, db, root.ID, "Dark")
					// A season and one live episode, so the row under test looks like
					// an ordinary populated series rather than the one case
					// SeriesRepo.Get's filter treats specially: a series with no
					// episode row at all is kept, exactly as it always was (see
					// liveEpisodeExists) — only one whose episode rows are all
					// tombstoned is what issue #98 taught Get to exclude, and a bare
					// series row would reach the unreadable timestamp here just as
					// well without this fixture.
					season := seedSeason(t, db, series.ID, 1)
					seedEpisode(t, db, root.ID, series.ID, season.ID, 1, 1, "Geheimnisse")
					runDirect(t, path, `UPDATE series SET added_at = '`+tc.addedAt+
						`', updated_at = '`+tc.updatedAt+`'`)

					read, err := db.Series().Get(t.Context(), series.ID)

					if err == nil {
						t.Fatalf("Get() over a series with an unreadable %s = nil, want an error; it "+
							"returned %+v", tc.name, read)
					}
					if want := "reading a series"; !strings.Contains(err.Error(), want) {
						t.Errorf("Get() = %v, want the message to carry %q", err, want)
					}
					if !strings.Contains(err.Error(), tc.want) {
						t.Errorf("Get() = %v, want the message to carry the value it could not read, %q",
							err, tc.want)
					}
					if errors.Is(err, storage.ErrNotFound) {
						t.Errorf("Get() = %v, want it not to answer ErrNotFound", err)
					}
					if read.ID != "" {
						t.Errorf("Get() returned %+v alongside %v, want the zero Series", read, err)
					}
				})
			}
		})

	t.Run("listing series against a closed index reports the pool", func(t *testing.T) {
		// Attributes checked: the error naming the listing step and the closed pool,
		// and the series returned alongside it.
		t.Parallel()

		all, err := closedIndex(t).Series().List(t.Context(), "")

		if err == nil {
			t.Fatalf("List() against a closed index = nil, want an error; it returned %v", all)
		}
		if want := "listing series"; !strings.Contains(err.Error(), want) {
			t.Errorf("List() = %v, want the message to carry %q", err, want)
		}
		if want := "closed"; !strings.Contains(err.Error(), want) {
			t.Errorf("List() = %v, want the message to say the pool was %q", err, want)
		}
		if all != nil {
			t.Errorf("List() returned %v alongside %v, want no series", all, err)
		}
	})

	t.Run("a series whose stored timestamp cannot be read stops the listing", func(t *testing.T) {
		// Attributes checked: the error naming the listing step and the unreadable
		// value, and the series returned alongside it.
		t.Parallel()

		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		// One live episode under each, so both rows look like ordinary
		// populated series rather than the one case SeriesRepo.List's filter
		// treats specially — a series with no episode row at all is kept, the
		// same as the Get scenario above notes, and only one whose episode
		// rows are all tombstoned is excluded (#98) — so two bare series rows
		// would still reach the one this scenario cannot read.
		for _, folder := range []string{"Dark", "Tatort"} {
			series := seedSeries(t, db, root.ID, folder)
			season := seedSeason(t, db, series.ID, 1)
			seedEpisode(t, db, root.ID, series.ID, season.ID, 1, 1, folder+" S01E01")
		}
		// Only the second in title order, so one row is read before the failure.
		runDirect(t, path, `UPDATE series SET added_at = '`+unreadableAdded+
			`' WHERE folder_name = 'Tatort'`)

		all, err := db.Series().List(t.Context(), "")

		if err == nil {
			t.Fatalf("List() over an unreadable row = nil, want an error; it returned %v", all)
		}
		if want := "listing series"; !strings.Contains(err.Error(), want) {
			t.Errorf("List() = %v, want the message to carry %q", err, want)
		}
		if !strings.Contains(err.Error(), unreadableAdded) {
			t.Errorf("List() = %v, want the message to carry the value it could not read, %q",
				err, unreadableAdded)
		}
		if all != nil {
			t.Errorf("List() returned %v alongside %v, want no series", all, err)
		}
	})

	t.Run("a read that fails partway through the series listing is not a short list",
		func(t *testing.T) {
			// Attributes checked: the query plan the branch depends on, the error naming
			// the listing step, and the series returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			// folder_name carries the refusal: title and id are what the ordering is
			// built on, and the two correlated counts read other tables entirely.
			//
			// The media_file, season and episode rows are new since issue #98:
			// SeriesRepo.List now only returns a series that has an episode whose
			// media file is live, and both counts filter the same way. Without one
			// live episode apiece the listing matches nothing, succeeds, and never
			// reaches the row that refuses to be read. Written directly rather than
			// through the repositories because series has been replaced by a view by
			// this point and the foreign keys these rows would need are off here.
			runDirect(t, path,
				`ALTER TABLE series RENAME TO series_source`,
				`ALTER TABLE series_source ADD COLUMN overflow INTEGER`,
				`INSERT INTO series_source
				   (id, library_id, folder_name, title, year, image_id, added_at, updated_at,
				    overflow) VALUES
				   ('ser_first','lib_x','Dark','Dark',NULL,NULL,
				    '`+storedBase+`','`+storedBase+`',0),
				   ('ser_second','lib_x','Tatort','Tatort',NULL,NULL,
				    '`+storedBase+`','`+storedBase+`',`+overflowLiteral+`)`,
				`INSERT INTO media_file
				   (id, library_id, relative_path, size_bytes, mtime_unix_nano, playable,
				    created_at, updated_at, deleted_at) VALUES
				   ('mf_first','lib_x','Dark/S01E01.mkv',1,0,1,
				    '`+storedBase+`','`+storedBase+`',NULL),
				   ('mf_second','lib_x','Tatort/S01E01.mkv',1,0,1,
				    '`+storedBase+`','`+storedBase+`',NULL)`,
				`INSERT INTO season
				   (id, series_id, number, folder_name, title, numbering_mode, added_at, updated_at)
				   VALUES
				   ('sea_first','ser_first',1,'Staffel 01',NULL,'season-relative',
				    '`+storedBase+`','`+storedBase+`'),
				   ('sea_second','ser_second',1,'Staffel 01',NULL,'season-relative',
				    '`+storedBase+`','`+storedBase+`')`,
				`INSERT INTO episode
				   (id, series_id, season_id, media_file_id, season_number, episode_number,
				    absolute_number, title, duration_seconds, image_id, added_at, updated_at)
				   VALUES
				   ('epi_first','ser_first','sea_first','mf_first',1,1,NULL,'Geheimnisse',
				    NULL,NULL,'`+storedBase+`','`+storedBase+`'),
				   ('epi_second','ser_second','sea_second','mf_second',1,1,NULL,'Der Fluch',
				    NULL,NULL,'`+storedBase+`','`+storedBase+`')`,
				`CREATE INDEX series_source_listing ON series_source
				   (title, id, library_id, folder_name, year, image_id, added_at, updated_at,
				    overflow)`,
				`CREATE VIEW series (id, library_id, folder_name, title, year, image_id,
				                     description, added_at, updated_at) AS
				   SELECT id, library_id,
				          CASE WHEN overflow < 0 THEN abs(overflow) ELSE folder_name END,
				          title, year, image_id, description, added_at, updated_at
				     FROM series_source`)

			// SeriesRepo.List's statement for an empty libraryID, restated with its two
			// correlated counts and the live-episode filter they all gained in #98; see
			// the root listing above for why the plan is asserted.
			const liveEpisode = `EXISTS (SELECT 1 FROM episode ` +
				`JOIN media_file mf ON mf.id = episode.media_file_id AND mf.deleted_at IS NULL ` +
				`WHERE episode.series_id = s.id)`
			const listing = `SELECT s.id, s.library_id, s.folder_name, s.title, s.year, ` +
				`s.image_id, s.description, s.added_at, s.updated_at, ` +
				`(SELECT count(*) FROM season WHERE season.series_id = s.id AND EXISTS (` +
				`SELECT 1 FROM episode JOIN media_file mf ON mf.id = episode.media_file_id ` +
				`AND mf.deleted_at IS NULL WHERE episode.season_id = season.id)) AS season_count, ` +
				`(SELECT count(*) FROM episode ` +
				`JOIN media_file mf ON mf.id = episode.media_file_id AND mf.deleted_at IS NULL ` +
				`WHERE episode.series_id = s.id) AS episode_count ` +
				`FROM series s WHERE ` + liveEpisode + ` ORDER BY s.title, s.id`
			if plan := queryPlan(t, path, listing); strings.Contains(plan, "TEMP B-TREE") {
				t.Fatalf("the plan for the series listing is %q, which sorts before it yields: the "+
					"failure would then arrive at the query rather than during the iteration", plan)
			}

			all, err := db.Series().List(t.Context(), "")

			if err == nil {
				t.Fatalf("List() over a read that fails partway = nil, want an error; it returned %v",
					all)
			}
			if want := "listing series"; !strings.Contains(err.Error(), want) {
				t.Errorf("List() = %v, want the message to carry %q", err, want)
			}
			if all != nil {
				t.Errorf("List() returned %v alongside %v, want no series: the first series was "+
					"read before the failure, and handing it back alone would report the rest of "+
					"the collection as gone", all, err)
			}
		})
}

// TestSeasonRepositoryFailures covers what SeasonRepo answers when a statement it
// issued could not run or a row it read back could not be understood, including
// the lean scan ListByLibraryLean is the only caller of. See the file header for
// the scenario list.
func TestSeasonRepositoryFailures(t *testing.T) {
	t.Parallel()

	t.Run("writing a season against an index that has lost its season table is a fault",
		func(t *testing.T) {
			// Attributes checked: the error naming the writing step and the missing table,
			// the error against ErrConflict and ErrNotFound, and the Season returned.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			series := seedSeries(t, db, root.ID, "Dark")
			runDirect(t, path, `ALTER TABLE season RENAME TO season_hidden`)

			season, err := db.Seasons().Upsert(t.Context(), library.Season{
				SeriesID:      series.ID,
				Number:        1,
				FolderName:    "Staffel 1",
				NumberingMode: library.NumberingSeasonRelative,
			})

			if err == nil {
				t.Fatalf("Upsert() against an index with no season table = nil, want an error; it "+
					"returned %+v", season)
			}
			if want := "writing a season"; !strings.Contains(err.Error(), want) {
				t.Errorf("Upsert() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), missingTable) {
				t.Errorf("Upsert() = %v, want the message to say there is %q", err, missingTable)
			}
			if errors.Is(err, storage.ErrConflict) || errors.Is(err, storage.ErrNotFound) {
				t.Errorf("Upsert() = %v, want neither ErrConflict nor ErrNotFound: a conflict here "+
					"means two folders claim the same season, which is a condition on the mount "+
					"and not a statement that could not run", err)
			}
			if season.ID != "" {
				t.Errorf("Upsert() returned %+v alongside %v, want the zero Season", season, err)
			}
		})

	t.Run("re-writing a season whose stored added_at cannot be read is reported",
		func(t *testing.T) {
			// Attributes checked: the error naming the writing step and the unreadable
			// value, the Season returned alongside it, and the folder name the row holds.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			series := seedSeries(t, db, root.ID, "Dark")
			seedSeason(t, db, series.ID, 1)
			runDirect(t, path, `UPDATE season SET added_at = '`+unreadableAdded+`'`)

			// The same number under the same series, which is the key: a renamed folder
			// reaches the row that is already there.
			season, err := db.Seasons().Upsert(t.Context(), library.Season{
				SeriesID:      series.ID,
				Number:        1,
				FolderName:    "Season 01",
				NumberingMode: library.NumberingSeasonRelative,
			})

			if err == nil {
				t.Fatalf("Upsert() over a row with an unreadable added_at = nil, want an error; it "+
					"returned %+v", season)
			}
			if want := "writing a season"; !strings.Contains(err.Error(), want) {
				t.Errorf("Upsert() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), unreadableAdded) {
				t.Errorf("Upsert() = %v, want the message to carry the value it could not read, %q",
					err, unreadableAdded)
			}
			if season.ID != "" {
				t.Errorf("Upsert() returned %+v alongside %v, want the zero Season", season, err)
			}
			if got, want := countRows(t, path, `season WHERE folder_name = 'Staffel 1'`), 1; got != want {
				t.Errorf("%d rows still carry the original folder name, want %d", got, want)
			}
		})

	t.Run("pruning empty seasons against an index that has lost its season table is a fault",
		func(t *testing.T) {
			// Attributes checked: the error naming the pruning step and the missing table,
			// and the count returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			runDirect(t, path, `ALTER TABLE season RENAME TO season_hidden`)

			removed, err := db.Seasons().DeleteEmptyForLibrary(t.Context(), root.ID)

			if err == nil {
				t.Fatalf("DeleteEmptyForLibrary() against an index with no season table = nil, "+
					"want an error: this call carries an obligation the caller has already "+
					"discharged, and a silent zero would let the series prune above it run on a "+
					"root nothing was reconciled for; it returned %d", removed)
			}
			if want := "removing empty seasons"; !strings.Contains(err.Error(), want) {
				t.Errorf("DeleteEmptyForLibrary() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), missingTable) {
				t.Errorf("DeleteEmptyForLibrary() = %v, want the message to say there is %q",
					err, missingTable)
			}
			if removed != 0 {
				t.Errorf("DeleteEmptyForLibrary() returned %d alongside %v, want 0", removed, err)
			}
		})

	t.Run("each of a season's timestamps is reported by the value that could not be read",
		func(t *testing.T) {
			// Attributes checked: Get's error per column, the error against ErrNotFound,
			// and the Season returned alongside it.
			t.Parallel()

			cases := []struct {
				name string
				// addedAt and updatedAt are written into the row in that order, and want
				// is the one of them the error has to carry.
				addedAt   string
				updatedAt string
				want      string
			}{
				{
					name:      "the added_at scanSeason reads first",
					addedAt:   unreadableAdded,
					updatedAt: storedBase,
					want:      unreadableAdded,
				},
				{
					name:      "the updated_at it reads second",
					addedAt:   storedBase,
					updatedAt: unreadableUpdated,
					want:      unreadableUpdated,
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					// Attributes checked: the error, the error against ErrNotFound, and
					// Season.ID.
					t.Parallel()

					db, path := openPairingIndex(t)
					root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
					series := seedSeries(t, db, root.ID, "Dark")
					season := seedSeason(t, db, series.ID, 1)
					runDirect(t, path, `UPDATE season SET added_at = '`+tc.addedAt+
						`', updated_at = '`+tc.updatedAt+`'`)

					read, err := db.Seasons().Get(t.Context(), season.ID)

					if err == nil {
						t.Fatalf("Get() over a season with an unreadable %s = nil, want an error; it "+
							"returned %+v", tc.name, read)
					}
					if want := "reading a season"; !strings.Contains(err.Error(), want) {
						t.Errorf("Get() = %v, want the message to carry %q", err, want)
					}
					if !strings.Contains(err.Error(), tc.want) {
						t.Errorf("Get() = %v, want the message to carry the value it could not read, %q",
							err, tc.want)
					}
					if errors.Is(err, storage.ErrNotFound) {
						t.Errorf("Get() = %v, want it not to answer ErrNotFound", err)
					}
					if read.ID != "" {
						t.Errorf("Get() returned %+v alongside %v, want the zero Season", read, err)
					}
				})
			}
		})

	t.Run("listing seasons against a closed index reports the pool", func(t *testing.T) {
		// Attributes checked: the error naming the listing step and the closed pool,
		// and the seasons returned alongside it.
		t.Parallel()

		seasons, err := closedIndex(t).Seasons().ListBySeries(t.Context(), "ser_whatever")

		if err == nil {
			t.Fatalf("ListBySeries() against a closed index = nil, want an error: a series "+
				"rendered with no seasons is one the household cannot open; it returned %v",
				seasons)
		}
		if want := "listing seasons"; !strings.Contains(err.Error(), want) {
			t.Errorf("ListBySeries() = %v, want the message to carry %q", err, want)
		}
		if want := "closed"; !strings.Contains(err.Error(), want) {
			t.Errorf("ListBySeries() = %v, want the message to say the pool was %q", err, want)
		}
		if seasons != nil {
			t.Errorf("ListBySeries() returned %v alongside %v, want no seasons", seasons, err)
		}
	})

	t.Run("a season whose stored timestamp cannot be read stops the listing", func(t *testing.T) {
		// Attributes checked: the error naming the listing step and the unreadable
		// value, and the seasons returned alongside it.
		t.Parallel()

		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		series := seedSeries(t, db, root.ID, "Dark")
		first := seedSeason(t, db, series.ID, 1)
		second := seedSeason(t, db, series.ID, 2)
		// One live episode apiece, so both rows look like ordinary populated
		// seasons rather than the one case SeasonRepo.ListBySeries' filter
		// treats specially — a season with no episode row at all is kept, and
		// only one whose episode rows are all tombstoned is excluded (#98) —
		// so two bare season rows would still reach the one this scenario
		// cannot read.
		seedEpisode(t, db, root.ID, series.ID, first.ID, 1, 1, "Geheimnisse")
		seedEpisode(t, db, root.ID, series.ID, second.ID, 2, 1, "Anfänge")
		// Only the second season, so one row is read before the failure.
		runDirect(t, path, `UPDATE season SET added_at = '`+unreadableAdded+`' WHERE number = 2`)

		seasons, err := db.Seasons().ListBySeries(t.Context(), series.ID)

		if err == nil {
			t.Fatalf("ListBySeries() over an unreadable row = nil, want an error; it returned %v",
				seasons)
		}
		if want := "listing seasons"; !strings.Contains(err.Error(), want) {
			t.Errorf("ListBySeries() = %v, want the message to carry %q", err, want)
		}
		if !strings.Contains(err.Error(), unreadableAdded) {
			t.Errorf("ListBySeries() = %v, want the message to carry the value it could not "+
				"read, %q", err, unreadableAdded)
		}
		if seasons != nil {
			t.Errorf("ListBySeries() returned %v alongside %v, want no seasons: a series short "+
				"one season reads as a season that was never indexed", seasons, err)
		}
	})

	t.Run("a read that fails partway through the season listing is not a short list",
		func(t *testing.T) {
			// Attributes checked: the query plan the branch depends on, the error naming
			// the listing step, and the seasons returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			// folder_name carries the refusal: series_id and number are what the seek and
			// the ordering are built on.
			//
			// The media_file and episode rows are new since issue #98, so both
			// season rows look ordinary rather than the one case the filter
			// treats specially — a season with no episode row at all is kept,
			// and only one whose episode rows are all tombstoned is what
			// ListBySeries and the episode_count subquery both learned to
			// exclude. Without them the listing still matches and still
			// reaches the row that refuses to be read; they are here so the
			// fixture is not mistaken for that edge case.
			runDirect(t, path,
				`ALTER TABLE season RENAME TO season_source`,
				`ALTER TABLE season_source ADD COLUMN overflow INTEGER`,
				`INSERT INTO season_source
				   (id, series_id, number, folder_name, title, numbering_mode, added_at,
				    updated_at, overflow) VALUES
				   ('sea_first','ser_x',1,'Staffel 1',NULL,'season-relative',
				    '`+storedBase+`','`+storedBase+`',0),
				   ('sea_second','ser_x',2,'Staffel 2',NULL,'season-relative',
				    '`+storedBase+`','`+storedBase+`',`+overflowLiteral+`)`,
				`INSERT INTO media_file
				   (id, library_id, relative_path, size_bytes, mtime_unix_nano, playable,
				    created_at, updated_at, deleted_at) VALUES
				   ('mf_first','lib_x','Dark/Staffel 1/E01.mkv',1,0,1,
				    '`+storedBase+`','`+storedBase+`',NULL),
				   ('mf_second','lib_x','Dark/Staffel 2/E01.mkv',1,0,1,
				    '`+storedBase+`','`+storedBase+`',NULL)`,
				`INSERT INTO episode
				   (id, series_id, season_id, media_file_id, season_number, episode_number,
				    absolute_number, title, duration_seconds, image_id, added_at, updated_at)
				   VALUES
				   ('epi_first','ser_x','sea_first','mf_first',1,1,NULL,'Geheimnisse',
				    NULL,NULL,'`+storedBase+`','`+storedBase+`'),
				   ('epi_second','ser_x','sea_second','mf_second',2,1,NULL,'Anfänge',
				    NULL,NULL,'`+storedBase+`','`+storedBase+`')`,
				`CREATE INDEX season_source_listing ON season_source
				   (series_id, number, id, folder_name, title, numbering_mode, added_at,
				    updated_at, overflow)`,
				`CREATE VIEW season (id, series_id, number, folder_name, title, numbering_mode,
				                     description, added_at, updated_at, image_id) AS
				   SELECT id, series_id, number,
				          CASE WHEN overflow < 0 THEN abs(overflow) ELSE folder_name END,
				          title, numbering_mode, description, added_at, updated_at, image_id
				     FROM season_source`)

			// SeasonRepo.ListBySeries' statement, restated with the bound series
			// written out and with the live-episode filter it and its count gained in
			// #98; see the root listing above for why the plan is asserted.
			const listing = `SELECT s.id, s.series_id, s.number, s.folder_name, s.title, ` +
				`s.numbering_mode, s.description, s.added_at, s.updated_at, s.image_id, ` +
				`(SELECT count(*) FROM episode ` +
				`JOIN media_file mf ON mf.id = episode.media_file_id AND mf.deleted_at IS NULL ` +
				`WHERE episode.season_id = s.id) AS episode_count ` +
				`FROM season s WHERE s.series_id = 'ser_x' AND EXISTS (` +
				`SELECT 1 FROM episode ` +
				`JOIN media_file mf ON mf.id = episode.media_file_id AND mf.deleted_at IS NULL ` +
				`WHERE episode.season_id = s.id) ORDER BY s.number`
			if plan := queryPlan(t, path, listing); strings.Contains(plan, "TEMP B-TREE") {
				t.Fatalf("the plan for the season listing is %q, which sorts before it yields: the "+
					"failure would then arrive at the query rather than during the iteration", plan)
			}

			seasons, err := db.Seasons().ListBySeries(t.Context(), "ser_x")

			if err == nil {
				t.Fatalf("ListBySeries() over a read that fails partway = nil, want an error; it "+
					"returned %v", seasons)
			}
			if want := "listing seasons"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListBySeries() = %v, want the message to carry %q", err, want)
			}
			if seasons != nil {
				t.Errorf("ListBySeries() returned %v alongside %v, want no seasons: the first "+
					"season was read before the failure, and a series with only its first season "+
					"is not what this index holds", seasons, err)
			}
		})

	t.Run("the lean season listing reports a row it cannot read", func(t *testing.T) {
		// Attributes checked: ListByLibraryLean's error per damaged column, and the
		// seasons returned alongside each.
		t.Parallel()

		// scanSeasonLean is reached from exactly one method, so its three failure
		// branches have no Get to be provoked through — every one of them has to
		// arrive during a listing. The number case needs a view: season.number is
		// INTEGER under STRICT, so no direct write can put a word in it, and a view
		// is not a table and is not checked.
		cases := []struct {
			name string
			// stage is run after the seasons are seeded, and damages the row the
			// listing is about to read.
			stage []string
			// want is what the error has to carry.
			want string
		}{
			{
				name: "a season number that is not a number",
				stage: []string{
					`ALTER TABLE season RENAME TO season_source`,
					`CREATE VIEW season AS
					   SELECT id, series_id, 'Staffel' AS number, folder_name, title,
					          numbering_mode, description, added_at, updated_at, image_id, poster_id
					     FROM season_source`,
				},
				want: "Staffel",
			},
			{
				name: "the added_at scanSeasonLean reads first",
				stage: []string{
					`UPDATE season SET added_at = '` + unreadableAdded + `'`,
				},
				want: unreadableAdded,
			},
			{
				name: "the updated_at it reads second",
				stage: []string{
					`UPDATE season SET updated_at = '` + unreadableUpdated + `'`,
				},
				want: unreadableUpdated,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the error and the seasons returned alongside it.
				t.Parallel()

				db, path := openPairingIndex(t)
				root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
				series := seedSeries(t, db, root.ID, "Dark")
				seedSeason(t, db, series.ID, 1)
				runDirect(t, path, tc.stage...)

				seasons, err := db.Seasons().ListByLibraryLean(t.Context(), root.ID)

				if err == nil {
					t.Fatalf("ListByLibraryLean() over a row with %s = nil, want an error: this is "+
						"the scanner's own read of what a root already holds, and a season it does "+
						"not see is one it will index again; it returned %v", tc.name, seasons)
				}
				if want := "listing seasons"; !strings.Contains(err.Error(), want) {
					t.Errorf("ListByLibraryLean() = %v, want the message to carry %q", err, want)
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Errorf("ListByLibraryLean() = %v, want the message to carry the value it could "+
						"not read, %q", err, tc.want)
				}
				if seasons != nil {
					t.Errorf("ListByLibraryLean() returned %v alongside %v, want no seasons",
						seasons, err)
				}
			})
		}
	})
}

// TestEpisodeRepositoryFailures covers upsertOne's existing-row branch and what
// the two write paths and the shared listing answer when the index cannot give
// them what they asked for. See the file header for the scenario list.
func TestEpisodeRepositoryFailures(t *testing.T) {
	t.Parallel()

	t.Run("an episode written twice keeps its identifier and the time it was first seen",
		func(t *testing.T) {
			// Attributes checked: Episode.ID and Episode.AddedAt across the two writes,
			// the Title the second write set, and the rows the table holds afterwards.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			series := seedSeries(t, db, root.ID, "Dark")
			season := seedSeason(t, db, series.ID, 1)
			first := seedEpisode(t, db, root.ID, series.ID, season.ID, 1, 1, "Geheimnisse")

			// The same media file, which is the key: a re-parse that improved the title
			// must reach the row that is already there rather than standing a second
			// episode beside it in the same slot.
			second, err := storagetest.UpsertEpisode(t.Context(), db, library.Episode{
				SeriesID:      series.ID,
				SeasonID:      season.ID,
				MediaFileID:   first.MediaFileID,
				SeasonNumber:  1,
				EpisodeNumber: 1,
				Title:         "Geheimnisse (2017)",
			})
			if err != nil {
				t.Fatalf("writing the episode the second time: %v", err)
			}

			if second.ID != first.ID {
				t.Errorf("Upsert() returned ID %q the second time, want %q: the household's "+
					"progress is recorded against the first one", second.ID, first.ID)
			}
			// The stored added_at read back and reused, which is the branch this pins.
			if !second.AddedAt.Equal(first.AddedAt) {
				t.Errorf("Upsert() returned AddedAt %v the second time, want %v: a re-parse is "+
					"not a discovery", second.AddedAt, first.AddedAt)
			}
			if want := "Geheimnisse (2017)"; second.Title != want {
				t.Errorf("Upsert() returned Title %q, want %q", second.Title, want)
			}
			if got, want := countRows(t, path, "episode"), 1; got != want {
				t.Errorf("the episode table holds %d rows afterwards, want %d", got, want)
			}
		})

	t.Run("a batch whose failure is not a taken slot abandons the whole batch",
		func(t *testing.T) {
			// Attributes checked: the error naming the writing step and the missing table,
			// the error against ErrConflict, the results returned alongside it, and the
			// rows the table holds afterwards.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			series := seedSeries(t, db, root.ID, "Dark")
			season := seedSeason(t, db, series.ID, 1)
			files := []library.MediaFile{
				seedFile(t, db, root.ID, "Dark/Staffel 1/101 Geheimnisse.mkv"),
				seedFile(t, db, root.ID, "Dark/Staffel 1/102 Lügen.mkv"),
			}
			// A missing table rather than a constraint, because the distinction is the
			// whole point of this branch: UpsertMany keeps going past a taken slot and
			// must not keep going past anything else.
			runDirect(t, path, `ALTER TABLE episode RENAME TO episode_hidden`)

			results, err := db.Episodes().UpsertMany(t.Context(), []library.Episode{
				{
					SeriesID: series.ID, SeasonID: season.ID, MediaFileID: files[0].ID,
					SeasonNumber: 1, EpisodeNumber: 1, Title: "Geheimnisse",
				},
				{
					SeriesID: series.ID, SeasonID: season.ID, MediaFileID: files[1].ID,
					SeasonNumber: 1, EpisodeNumber: 2, Title: "Lügen",
				},
			})

			if err == nil {
				t.Fatalf("UpsertMany() against an index with no episode table = nil, want an "+
					"error; it returned %v", results)
			}
			if want := "writing episodes"; !strings.Contains(err.Error(), want) {
				t.Errorf("UpsertMany() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), missingTable) {
				t.Errorf("UpsertMany() = %v, want the message to say there is %q", err, missingTable)
			}
			// The sentinel this batch swallows per row. Answering it for the whole call
			// would tell the scanner to record every episode of the series as a file
			// whose slot was taken, and the scan report would name the library.
			if errors.Is(err, storage.ErrConflict) {
				t.Errorf("UpsertMany() = %v, want it not to answer ErrConflict: a taken slot is "+
					"kept per row and never returned for the call, so this sentinel here would "+
					"mean the batch confused a broken index for a duplicate episode", err)
			}
			if results != nil {
				t.Errorf("UpsertMany() returned %v alongside %v, want no results: a caller reads "+
					"outcomes back onto its own queue by index, and an abandoned batch has none",
					results, err)
			}
			if got, want := countRows(t, path, "episode_hidden"), 0; got != want {
				t.Errorf("the episode table holds %d rows afterwards, want %d: the batch commits "+
					"once, and a failure that is not a conflict takes all of it back", got, want)
			}
		})

	t.Run("re-writing an episode whose stored added_at cannot be read is reported",
		func(t *testing.T) {
			// Attributes checked: the error naming the writing step and the unreadable
			// value, the Episode returned alongside it, and the title the row still holds.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			series := seedSeries(t, db, root.ID, "Dark")
			season := seedSeason(t, db, series.ID, 1)
			stored := seedEpisode(t, db, root.ID, series.ID, season.ID, 1, 1, "Geheimnisse")
			runDirect(t, path, `UPDATE episode SET added_at = '`+unreadableAdded+`'`)

			episode, err := storagetest.UpsertEpisode(t.Context(), db, library.Episode{
				SeriesID:      series.ID,
				SeasonID:      season.ID,
				MediaFileID:   stored.MediaFileID,
				SeasonNumber:  1,
				EpisodeNumber: 1,
				Title:         "Geheimnisse (2017)",
			})

			if err == nil {
				t.Fatalf("Upsert() over a row with an unreadable added_at = nil, want an error; it "+
					"returned %+v", episode)
			}
			if want := "writing episodes"; !strings.Contains(err.Error(), want) {
				t.Errorf("Upsert() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), unreadableAdded) {
				t.Errorf("Upsert() = %v, want the message to carry the value it could not read, %q",
					err, unreadableAdded)
			}
			if episode.ID != "" {
				t.Errorf("Upsert() returned %+v alongside %v, want the zero Episode", episode, err)
			}
			if got, want := countRows(t, path, `episode WHERE title = 'Geheimnisse'`), 1; got != want {
				t.Errorf("%d rows still carry the original title, want %d", got, want)
			}
		})

	t.Run("each of an episode's timestamps is reported by the value that could not be read",
		func(t *testing.T) {
			// Attributes checked: Get's error per column, the error against ErrNotFound,
			// and the Episode returned alongside it.
			t.Parallel()

			cases := []struct {
				name string
				// addedAt and updatedAt are written into the row in that order, and want
				// is the one of them the error has to carry.
				addedAt   string
				updatedAt string
				want      string
			}{
				{
					name:      "the added_at scanEpisode reads first",
					addedAt:   unreadableAdded,
					updatedAt: storedBase,
					want:      unreadableAdded,
				},
				{
					name:      "the updated_at it reads second",
					addedAt:   storedBase,
					updatedAt: unreadableUpdated,
					want:      unreadableUpdated,
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					// Attributes checked: the error, the error against ErrNotFound, and
					// Episode.ID.
					t.Parallel()

					db, path := openPairingIndex(t)
					root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
					series := seedSeries(t, db, root.ID, "Dark")
					season := seedSeason(t, db, series.ID, 1)
					episode := seedEpisode(t, db, root.ID, series.ID, season.ID, 1, 1, "Geheimnisse")
					runDirect(t, path, `UPDATE episode SET added_at = '`+tc.addedAt+
						`', updated_at = '`+tc.updatedAt+`'`)

					read, err := db.Episodes().Get(t.Context(), episode.ID)

					if err == nil {
						t.Fatalf("Get() over an episode with an unreadable %s = nil, want an error; it "+
							"returned %+v", tc.name, read)
					}
					if want := "reading an episode"; !strings.Contains(err.Error(), want) {
						t.Errorf("Get() = %v, want the message to carry %q", err, want)
					}
					if !strings.Contains(err.Error(), tc.want) {
						t.Errorf("Get() = %v, want the message to carry the value it could not read, %q",
							err, tc.want)
					}
					if errors.Is(err, storage.ErrNotFound) {
						t.Errorf("Get() = %v, want it not to answer ErrNotFound: the API renders that "+
							"as a 404, and an episode the household is part-way through would answer "+
							"one", err)
					}
					if read.ID != "" {
						t.Errorf("Get() returned %+v alongside %v, want the zero Episode", read, err)
					}
				})
			}
		})

	t.Run("listing episodes against a closed index reports the pool", func(t *testing.T) {
		// Attributes checked: the error naming the listing step and the closed pool,
		// and the episodes returned alongside it.
		t.Parallel()

		episodes, err := closedIndex(t).Episodes().ListBySeason(t.Context(), "sea_whatever")

		if err == nil {
			t.Fatalf("ListBySeason() against a closed index = nil, want an error; it returned %v",
				episodes)
		}
		if want := "listing episodes"; !strings.Contains(err.Error(), want) {
			t.Errorf("ListBySeason() = %v, want the message to carry %q", err, want)
		}
		if want := "closed"; !strings.Contains(err.Error(), want) {
			t.Errorf("ListBySeason() = %v, want the message to say the pool was %q", err, want)
		}
		if episodes != nil {
			t.Errorf("ListBySeason() returned %v alongside %v, want no episodes", episodes, err)
		}
	})

	t.Run("an episode whose stored timestamp cannot be read stops the listing",
		func(t *testing.T) {
			// Attributes checked: the error naming the listing step and the unreadable
			// value, and the episodes returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			series := seedSeries(t, db, root.ID, "Dark")
			season := seedSeason(t, db, series.ID, 1)
			seedEpisode(t, db, root.ID, series.ID, season.ID, 1, 1, "Geheimnisse")
			seedEpisode(t, db, root.ID, series.ID, season.ID, 1, 2, "Lügen")
			// Only the second episode, so one row is read before the failure.
			runDirect(t, path, `UPDATE episode SET added_at = '`+unreadableAdded+
				`' WHERE episode_number = 2`)

			episodes, err := db.Episodes().ListBySeason(t.Context(), season.ID)

			if err == nil {
				t.Fatalf("ListBySeason() over an unreadable row = nil, want an error; it returned %v",
					episodes)
			}
			if want := "listing episodes"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListBySeason() = %v, want the message to carry %q", err, want)
			}
			if !strings.Contains(err.Error(), unreadableAdded) {
				t.Errorf("ListBySeason() = %v, want the message to carry the value it could not "+
					"read, %q", err, unreadableAdded)
			}
			if episodes != nil {
				t.Errorf("ListBySeason() returned %v alongside %v, want no episodes: a season "+
					"missing an episode is what a household reports as a file that never indexed",
					episodes, err)
			}
		})

	t.Run("a read that fails partway through the episode listing is not a short list",
		func(t *testing.T) {
			// Attributes checked: the query plan the branch depends on, the error naming
			// the listing step, and the episodes returned alongside it.
			t.Parallel()

			db, path := openPairingIndex(t)
			// title carries the refusal: season_id and episode_number are what the seek
			// and the ordering are built on.
			runDirect(t, path,
				`ALTER TABLE episode RENAME TO episode_source`,
				`ALTER TABLE episode_source ADD COLUMN overflow INTEGER`,
				// New since issue #98, for the reason the film listing's own staging
				// gives: ListBySeason joins media_file, so without a live row at each
				// media_file_id the listing matches nothing, succeeds, and never
				// reaches the row that refuses to be read.
				`INSERT INTO media_file
				   (id, library_id, relative_path, size_bytes, mtime_unix_nano, playable,
				    created_at, updated_at, deleted_at) VALUES
				   ('mf_first','lib_x','Dark/S01E01.mkv',1,0,1,
				    '`+storedBase+`','`+storedBase+`',NULL),
				   ('mf_second','lib_x','Dark/S01E02.mkv',1,0,1,
				    '`+storedBase+`','`+storedBase+`',NULL)`,
				`INSERT INTO episode_source
				   (id, series_id, season_id, media_file_id, season_number, episode_number,
				    absolute_number, title, duration_seconds, image_id, added_at, updated_at,
				    overflow) VALUES
				   ('epi_first','ser_x','sea_x','mf_first',1,1,NULL,'Geheimnisse',NULL,NULL,
				    '`+storedBase+`','`+storedBase+`',0),
				   ('epi_second','ser_x','sea_x','mf_second',1,2,NULL,'Lügen',NULL,NULL,
				    '`+storedBase+`','`+storedBase+`',`+overflowLiteral+`)`,
				`CREATE INDEX episode_source_listing ON episode_source
				   (season_id, episode_number, id, series_id, media_file_id, season_number,
				    absolute_number, title, duration_seconds, image_id, added_at, updated_at,
				    overflow)`,
				`CREATE VIEW episode (id, series_id, season_id, media_file_id, season_number,
				                      episode_number, absolute_number, title, duration_seconds,
				                      image_id, description, added_at, updated_at) AS
				   SELECT id, series_id, season_id, media_file_id, season_number, episode_number,
				          absolute_number,
				          CASE WHEN overflow < 0 THEN abs(overflow) ELSE title END,
				          duration_seconds, image_id, description, added_at, updated_at
				     FROM episode_source`)

			// EpisodeRepo.ListBySeason's statement, restated with the bound season
			// written out and with the media_file join it gained in #98; see the root
			// listing above for why the plan is asserted.
			const listing = `SELECT e.id, e.series_id, e.season_id, e.media_file_id, ` +
				`e.season_number, e.episode_number, e.absolute_number, e.title, ` +
				`e.duration_seconds, e.image_id, e.description, e.added_at, e.updated_at FROM episode e ` +
				`JOIN media_file mf ON mf.id = e.media_file_id AND mf.deleted_at IS NULL ` +
				`WHERE e.season_id = 'sea_x' ORDER BY e.episode_number`
			if plan := queryPlan(t, path, listing); strings.Contains(plan, "TEMP B-TREE") {
				t.Fatalf("the plan for the episode listing is %q, which sorts before it yields: the "+
					"failure would then arrive at the query rather than during the iteration", plan)
			}

			episodes, err := db.Episodes().ListBySeason(t.Context(), "sea_x")

			if err == nil {
				t.Fatalf("ListBySeason() over a read that fails partway = nil, want an error; it "+
					"returned %v", episodes)
			}
			if want := "listing episodes"; !strings.Contains(err.Error(), want) {
				t.Errorf("ListBySeason() = %v, want the message to carry %q", err, want)
			}
			if episodes != nil {
				t.Errorf("ListBySeason() returned %v alongside %v, want no episodes: the first "+
					"episode was read before the failure, and a season with only its first "+
					"episode is not what this index holds", episodes, err)
			}
		})
}

// TestByLibraryQueriesFailClosed covers what the by-library reads and prunes do
// once library_id is no longer a column of series — the move issue #322 guards
// against. See the file header, scenarios 195 to 199.
//
// The staging is the dangerous form of that move, not merely its absence: series
// loses the column, and season and episode each gain one holding the queried
// root. A subquery that names library_id unqualified would then resolve it
// against the outer row instead, match every series, and hand back or prune
// another root's rows with no error at all.
func TestByLibraryQueriesFailClosed(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		// step is the prefix the method's own error carries.
		step string
		// call runs the method against root and reports how many rows it
		// returned or removed alongside its error.
		call func(t *testing.T, db *storage.DB, root string) (int, error)
		// prunes marks a call that deletes, after which the other root's empty
		// season must still be there.
		prunes bool
	}{
		{
			name: "listing a root's seasons",
			step: "listing seasons",
			call: func(t *testing.T, db *storage.DB, root string) (int, error) {
				seasons, err := db.Seasons().ListByLibrary(t.Context(), root)
				return len(seasons), err
			},
		},
		{
			name: "listing a root's seasons lean",
			step: "listing seasons",
			call: func(t *testing.T, db *storage.DB, root string) (int, error) {
				seasons, err := db.Seasons().ListByLibraryLean(t.Context(), root)
				return len(seasons), err
			},
		},
		{
			name: "listing a root's episodes",
			step: "listing episodes",
			call: func(t *testing.T, db *storage.DB, root string) (int, error) {
				episodes, err := db.Episodes().ListByLibraryIncludingTombstoned(t.Context(), root)
				return len(episodes), err
			},
		},
		{
			name: "pruning a root's empty seasons",
			step: "removing empty seasons",
			call: func(t *testing.T, db *storage.DB, root string) (int, error) {
				return db.Seasons().DeleteEmptyForLibrary(t.Context(), root)
			},
			prunes: true,
		},
		{
			name: "pruning a root's empty series",
			step: "removing empty series",
			call: func(t *testing.T, db *storage.DB, root string) (int, error) {
				return db.Series().DeleteEmptyForLibrary(t.Context(), root)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+" after library_id has moved off series is a fault", func(t *testing.T) {
			// Attributes checked: the error naming the step and the missing column, the
			// count returned alongside it, and for a prune, the other root's row.
			t.Parallel()

			staged := stageMovedLibraryColumn(t)

			got, err := tc.call(t, staged.db, staged.root)

			if err == nil {
				t.Fatalf("%s = nil after library_id moved off series, want an error; it came back "+
					"with %d rows, which is the library boundary failing open", tc.step, got)
			}
			if !strings.Contains(err.Error(), tc.step) {
				t.Errorf("%s: error %v, want the message to carry %q", tc.step, err, tc.step)
			}
			if !strings.Contains(err.Error(), missingColumn) {
				t.Errorf("%s: error %v, want the message to say there is %q", tc.step, err, missingColumn)
			}
			if got != 0 {
				t.Errorf("%s returned %d rows alongside %v, want 0", tc.step, got, err)
			}
			if tc.prunes {
				id := staged.otherEmptySeason
				var count int
				if err := openRaw(t, staged.path).QueryRow(
					`SELECT count(*) FROM season WHERE id = ?`, id).Scan(&count); err != nil {
					t.Fatalf("reading back season %s: %v", id, err)
				}
				if count != 1 {
					t.Errorf("season %s under the other root is gone, want it kept: a prune of one "+
						"root reached another", id)
				}
			}
		})
	}
}

// movedLibraryColumn is the index stageMovedLibraryColumn leaves behind.
type movedLibraryColumn struct {
	// db is the open index.
	db *storage.DB
	// path is the index file, for a direct read afterwards.
	path string
	// root is the root every scenario queries.
	root string
	// otherEmptySeason is a season with no episodes under the other root, which
	// a prune scoped to root must leave alone.
	otherEmptySeason string
}

// stageMovedLibraryColumn seeds two series roots — each a series with an
// episode, the other also holding an empty season — and then moves library_id
// off series and onto season and episode, filled with the first root's
// identifier. See TestByLibraryQueriesFailClosed for why the outer tables gain
// the column rather than nothing gaining it.
func stageMovedLibraryColumn(t *testing.T) movedLibraryColumn {
	t.Helper()

	db, path := openPairingIndex(t)
	root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
	other := seedRoot(t, db, "Kinderserien", "/media/kinderserien", library.TypeSeries)

	series := seedSeries(t, db, root.ID, "Dark")
	season := seedSeason(t, db, series.ID, 1)
	seedEpisode(t, db, root.ID, series.ID, season.ID, 1, 1, "Dark S01E01")

	otherSeries := seedSeries(t, db, other.ID, "Bluey")
	otherSeason := seedSeason(t, db, otherSeries.ID, 1)
	seedEpisode(t, db, other.ID, otherSeries.ID, otherSeason.ID, 1, 1, "Bluey S01E01")
	otherEmpty := seedSeason(t, db, otherSeries.ID, 2)

	// RENAME rather than DROP: SQLite refuses to drop a column an index names, and
	// series_location_unique covers library_id. Either way series.library_id is gone.
	runDirect(t, path,
		`ALTER TABLE series RENAME COLUMN library_id TO root_id`,
		`ALTER TABLE season ADD COLUMN library_id TEXT`,
		`ALTER TABLE episode ADD COLUMN library_id TEXT`,
		`UPDATE season SET library_id = '`+root.ID+`'`,
		`UPDATE episode SET library_id = '`+root.ID+`'`)

	return movedLibraryColumn{db: db, path: path, root: root.ID, otherEmptySeason: otherEmpty.ID}
}
