// Tests for sidecar subtitles (#606): 0013_sidecar_subtitles.sql, the
// sidecar_subtitle table it adds, the forced and hearing_impaired columns
// 0016_sidecar_subtitle_flags.sql adds to it (#625), and SidecarSubtitleRepo
// writing and reading the subtitle files a scan found beside a video.
//
// Every scenario runs against a real, migrated index, for the reason
// repository_test.go gives.
//
// Scenarios:
//  220. the table hangs off media_file and goes with it — checks: the foreign
//     key's table, columns and ON DELETE action, that schema_migration records
//     0013, and that reaping the file leaves no row behind
//  221. an applied sidecar round-trips — checks: every field of the
//     SidecarSubtitle ListByFile and ListByLibrary return, in path order, keyed
//     by file in the second, and nothing for another root's files
//  222. a re-applied sidecar is updated in place and loses its cached name —
//     checks: the changed size, modification time, codec and language, that
//     created_at survives, and that webvtt_name is cleared, since the
//     conversion it named was of the file as it was (#607)
//  223. a deleted sidecar is gone, not retired — checks: ListByFile and the
//     table's row count
//  224. an empty Apply does nothing and opens no transaction — checks: nil from
//     Apply on a closed index
//  225. a re-probe of the video leaves its sidecars alone — checks: ListByFile
//     after the file is written back carrying a probe's whole track set
//  226. RecordConversions names a sidecar's cached file, or records why it has
//     none, and nothing else — checks: WebVTTName, UnsupportedReason and every
//     other field from ListByFile after naming one of two sidecars and
//     refusing the other, that updated_at moved on both, that a re-applied
//     changed sidecar loses the recorded failure, and nil from an empty call
//     on a closed index
//  227. a sidecar's forced and hearing-impaired flags round-trip, an upsert
//     overwrites them, and a row written before 0016 reads both as false
//     (#625) — checks: Forced and HearingImpaired from ListByFile and
//     ListByLibrary for all four combinations, after a flipping re-apply, and
//     for a row inserted without the columns
//
// Out of scope: which files are sidecars and when a scan applies them, which
// is internal/scanner's.
package storage_test

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// englishSRT is the sidecar most scenarios apply to a file.
func englishSRT(fileID string) library.SidecarSubtitle {
	return library.SidecarSubtitle{
		MediaFileID:  fileID,
		RelativePath: "Manitu.en.srt",
		Codec:        "subrip",
		Language:     new("en"),
		SizeBytes:    1234,
		ModTime:      time.Date(2024, 3, 1, 12, 30, 0, 123456789, time.UTC),
	}
}

// plainVTT is a second, unsuffixed sidecar of the same file.
func plainVTT(fileID string) library.SidecarSubtitle {
	return library.SidecarSubtitle{
		MediaFileID:  fileID,
		RelativePath: "Manitu.vtt",
		Codec:        "webvtt",
		SizeBytes:    99,
		ModTime:      time.Date(2024, 3, 2, 8, 0, 0, 0, time.UTC),
	}
}

// mustApply applies upserts and deletes, failing the test on an error.
func mustApply(t *testing.T, db *storage.DB, upserts, deletes []library.SidecarSubtitle) {
	t.Helper()

	if err := db.SidecarSubtitles().Apply(t.Context(), upserts, deletes); err != nil {
		t.Fatalf("SidecarSubtitles().Apply() = %v, want nil", err)
	}
}

// mustListByFile reads a file's sidecars, failing the test on an error.
func mustListByFile(t *testing.T, db *storage.DB, fileID string) []library.SidecarSubtitle {
	t.Helper()

	subs, err := db.SidecarSubtitles().ListByFile(t.Context(), fileID)
	if err != nil {
		t.Fatalf("SidecarSubtitles().ListByFile(%q) = %v, want nil", fileID, err)
	}
	return subs
}

// withoutStamps returns subs with CreatedAt and UpdatedAt zeroed, so a
// comparison is about what was applied rather than when.
func withoutStamps(subs []library.SidecarSubtitle) []library.SidecarSubtitle {
	out := slices.Clone(subs)
	for i := range out {
		out[i].CreatedAt, out[i].UpdatedAt = time.Time{}, time.Time{}
	}
	return out
}

// TestSidecarSubtitles checks the sidecar_subtitle table and its repository.
// See the file header for the scenario list.
func TestSidecarSubtitles(t *testing.T) {
	t.Parallel()

	t.Run("the table hangs off media_file and goes with it", func(t *testing.T) {
		// Attributes checked: the foreign key, the 0013 version row, and the row
		// count after a reap.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		raw := openEnforcing(t, path)
		var keys []string
		for _, row := range pragmaRows(t, raw, `PRAGMA foreign_key_list(sidecar_subtitle)`) {
			fields := strings.Split(row, "|")
			keys = append(keys, fields[2]+"("+fields[3]+">"+fields[4]+") "+fields[6])
		}
		if want := []string{"media_file(media_file_id>id) CASCADE"}; !slices.Equal(keys, want) {
			t.Errorf("foreign keys on sidecar_subtitle = %v, want %v", keys, want)
		}
		if versions := pragmaRows(t, raw, `SELECT version FROM schema_migration WHERE version LIKE '0013%'`); len(versions) != 1 {
			t.Errorf("schema_migration rows for 0013 = %v, want one", versions)
		}

		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := seedProbedFile(t, db, films.ID, "Manitu.mp4")
		mustApply(t, db, []library.SidecarSubtitle{englishSRT(file.ID)}, nil)
		if err := db.MediaFiles().Tombstone(t.Context(), file.ID); err != nil {
			t.Fatalf("Tombstone() = %v, want nil", err)
		}
		if _, err := db.MediaFiles().ReapTombstonedIDs(t.Context(), films.ID, []string{file.ID}); err != nil {
			t.Fatalf("ReapTombstonedIDs() = %v, want nil", err)
		}
		if got := countRows(t, path, "sidecar_subtitle"); got != 0 {
			t.Errorf("sidecar_subtitle holds %d rows after its file was reaped, want 0", got)
		}
	})

	t.Run("an applied sidecar round-trips", func(t *testing.T) {
		// Attributes checked: every field from ListByFile and ListByLibrary.
		t.Parallel()

		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		other := seedRoot(t, db, "Andere", "/media/andere", library.TypeMovie)
		file := seedProbedFile(t, db, films.ID, "Manitu.mp4")
		elsewhere := seedProbedFile(t, db, other.ID, "Brazil.mp4")
		mustApply(t, db, []library.SidecarSubtitle{plainVTT(file.ID), englishSRT(file.ID), {
			MediaFileID: elsewhere.ID, RelativePath: "Brazil.srt", Codec: "subrip",
			ModTime: time.Unix(0, 0).UTC(),
		}}, nil)

		want := []library.SidecarSubtitle{englishSRT(file.ID), plainVTT(file.ID)}
		got := mustListByFile(t, db, file.ID)
		if !reflect.DeepEqual(withoutStamps(got), want) {
			t.Errorf("ListByFile() = %s, want %s", showTracks(got), showTracks(want))
		}
		for _, sub := range got {
			if sub.CreatedAt.IsZero() || !sub.UpdatedAt.Equal(sub.CreatedAt) {
				t.Errorf("ListByFile() stamps %v / %v on %s, want both set and equal on a new row",
					sub.CreatedAt, sub.UpdatedAt, sub.RelativePath)
			}
		}

		byFile, err := db.SidecarSubtitles().ListByLibrary(t.Context(), films.ID)
		if err != nil {
			t.Fatalf("ListByLibrary() = %v, want nil", err)
		}
		if len(byFile) != 1 || !reflect.DeepEqual(withoutStamps(byFile[file.ID]), want) {
			t.Errorf("ListByLibrary() = %v, want only %s's sidecars %s", byFile, file.ID, showTracks(want))
		}
	})

	t.Run("a re-applied sidecar is updated in place and loses its cached name", func(t *testing.T) {
		// Attributes checked: the updated fields, created_at and webvtt_name.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := seedProbedFile(t, db, films.ID, "Manitu.mp4")
		mustApply(t, db, []library.SidecarSubtitle{englishSRT(file.ID)}, nil)
		runDirect(t, path, `UPDATE sidecar_subtitle SET created_at = '2026-01-01T00:00:00Z', webvtt_name = 'c0ffee.vtt'`)

		changed := englishSRT(file.ID)
		changed.SizeBytes, changed.ModTime = 4321, time.Date(2025, 5, 5, 5, 5, 5, 5, time.UTC)
		changed.Codec, changed.Language = "ass", nil
		mustApply(t, db, []library.SidecarSubtitle{changed}, nil)

		// An upsert is a new or changed sidecar, or a full scan's relabel of an
		// unchanged one; either way Apply clears the cached name with the write,
		// and the conversion names the row again.
		got := mustListByFile(t, db, file.ID)
		want := changed
		if len(got) != 1 || !reflect.DeepEqual(withoutStamps(got)[0], want) {
			t.Fatalf("ListByFile() = %s, want %s", showTracks(got), showTracks([]library.SidecarSubtitle{want}))
		}
		if !got[0].CreatedAt.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
			t.Errorf("CreatedAt = %v after an update, want the row's original 2026-01-01", got[0].CreatedAt)
		}
	})

	t.Run("a deleted sidecar is gone, not retired", func(t *testing.T) {
		// Attributes checked: ListByFile and the row count.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := seedProbedFile(t, db, films.ID, "Manitu.mp4")
		mustApply(t, db, []library.SidecarSubtitle{englishSRT(file.ID), plainVTT(file.ID)}, nil)

		mustApply(t, db, nil, []library.SidecarSubtitle{{MediaFileID: file.ID, RelativePath: "Manitu.en.srt"}})

		if got := mustListByFile(t, db, file.ID); !reflect.DeepEqual(withoutStamps(got), []library.SidecarSubtitle{plainVTT(file.ID)}) {
			t.Errorf("ListByFile() = %s, want only the .vtt", showTracks(got))
		}
		if got := countRows(t, path, "sidecar_subtitle"); got != 1 {
			t.Errorf("sidecar_subtitle holds %d rows, want 1 — a vanished sidecar is deleted outright", got)
		}
	})

	t.Run("an empty Apply does nothing and opens no transaction", func(t *testing.T) {
		// Attributes checked: Apply's error on a closed index.
		t.Parallel()

		db := openIndex(t)
		if err := db.Close(); err != nil {
			t.Fatalf("Close() = %v, want nil", err)
		}
		if err := db.SidecarSubtitles().Apply(t.Context(), nil, nil); err != nil {
			t.Errorf("Apply(nil, nil) on a closed index = %v, want nil — an unchanged rescan must "+
				"not reach the writer at all", err)
		}
	})

	t.Run("a re-probe of the video leaves its sidecars alone", func(t *testing.T) {
		// Attributes checked: ListByFile after a write carrying the probe's tracks.
		t.Parallel()

		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := seedProbedFile(t, db, films.ID, "Manitu.mp4")
		mustApply(t, db, []library.SidecarSubtitle{englishSRT(file.ID)}, nil)

		withTracks(t, db, file, []library.AudioTrack{stereoAAC()}, []library.SubtitleTrack{forcedSubs()})

		if got := mustListByFile(t, db, file.ID); !reflect.DeepEqual(withoutStamps(got), []library.SidecarSubtitle{englishSRT(file.ID)}) {
			t.Errorf("ListByFile() after a re-probe = %s, want the sidecar untouched", showTracks(got))
		}
	})

	t.Run("RecordConversions names a sidecar's cached file, or records why it has none, and nothing else", func(t *testing.T) {
		// Attributes checked: every field from ListByFile after the write,
		// updated_at on both rows, the failure after a changed re-apply, and
		// the empty call's error on a closed index.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := seedProbedFile(t, db, films.ID, "Manitu.mp4")
		mustApply(t, db, []library.SidecarSubtitle{englishSRT(file.ID), plainVTT(file.ID)}, nil)
		runDirect(t, path, `UPDATE sidecar_subtitle SET updated_at = '2026-01-01T00:00:00Z'`)

		// Only the key and the two result fields are read: the size and codec
		// here are deliberately wrong, and must not reach the row.
		failed := new("conversion failed: ffmpeg exited with status 3")
		results := []library.SidecarSubtitle{
			{MediaFileID: file.ID, RelativePath: "Manitu.en.srt", Codec: "ass", SizeBytes: 1, WebVTTName: new("sb_c0ffee")},
			{MediaFileID: file.ID, RelativePath: "Manitu.vtt", UnsupportedReason: failed},
		}
		if err := db.SidecarSubtitles().RecordConversions(t.Context(), results); err != nil {
			t.Fatalf("RecordConversions() = %v, want nil", err)
		}

		got := mustListByFile(t, db, file.ID)
		wantSRT, wantVTT := englishSRT(file.ID), plainVTT(file.ID)
		wantSRT.WebVTTName, wantVTT.UnsupportedReason = new("sb_c0ffee"), failed
		if want := []library.SidecarSubtitle{wantSRT, wantVTT}; !reflect.DeepEqual(withoutStamps(got), want) {
			t.Fatalf("ListByFile() = %s, want %s", showTracks(got), showTracks(want))
		}
		stale := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		for _, sub := range got {
			if !sub.UpdatedAt.After(stale) {
				t.Errorf("UpdatedAt of %s = %v, want it moved past %v", sub.RelativePath, sub.UpdatedAt, stale)
			}
		}

		// A changed file is a new conversion to try: Apply clears the failure
		// with the name, as the fingerprint moves.
		changed := plainVTT(file.ID)
		changed.SizeBytes++
		mustApply(t, db, []library.SidecarSubtitle{changed}, nil)
		if again := mustListByFile(t, db, file.ID); again[1].UnsupportedReason != nil || again[1].WebVTTName != nil {
			t.Errorf("after a changed re-apply the row is %s, want its reason and name both cleared",
				showTracks(again[1:]))
		}

		if err := db.Close(); err != nil {
			t.Fatalf("Close() = %v, want nil", err)
		}
		if err := db.SidecarSubtitles().RecordConversions(t.Context(), nil); err != nil {
			t.Errorf("RecordConversions(nil) on a closed index = %v, want nil — a root with nothing converted "+
				"must not reach the writer", err)
		}
	})

	t.Run("a sidecar's forced and hearing-impaired flags round-trip", func(t *testing.T) {
		// Attributes checked: Forced and HearingImpaired from ListByFile and
		// ListByLibrary, after a flipping re-apply, and on a row written
		// without the columns.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := seedProbedFile(t, db, films.ID, "Manitu.mp4")
		flagged := func(name string, forced, hi bool) library.SidecarSubtitle {
			sub := englishSRT(file.ID)
			sub.RelativePath, sub.Forced, sub.HearingImpaired = name, forced, hi
			return sub
		}
		want := []library.SidecarSubtitle{
			flagged("Manitu.en.forced.sdh.srt", true, true),
			flagged("Manitu.en.forced.srt", true, false),
			flagged("Manitu.en.sdh.srt", false, true),
			flagged("Manitu.en.srt", false, false),
		}
		mustApply(t, db, want, nil)

		if got := mustListByFile(t, db, file.ID); !reflect.DeepEqual(withoutStamps(got), want) {
			t.Errorf("ListByFile() = %s, want %s", showTracks(got), showTracks(want))
		}
		byFile, err := db.SidecarSubtitles().ListByLibrary(t.Context(), films.ID)
		if err != nil {
			t.Fatalf("ListByLibrary() = %v, want nil", err)
		}
		if !reflect.DeepEqual(withoutStamps(byFile[file.ID]), want) {
			t.Errorf("ListByLibrary() = %s, want %s", showTracks(byFile[file.ID]), showTracks(want))
		}

		// A full scan relabelling a row writes both flags back, whichever way
		// they move.
		flipped := []library.SidecarSubtitle{
			flagged("Manitu.en.forced.sdh.srt", false, false),
			flagged("Manitu.en.srt", true, true),
		}
		mustApply(t, db, flipped, nil)
		got := mustListByFile(t, db, file.ID)
		if len(got) != 4 || got[0].Forced || got[0].HearingImpaired || !got[3].Forced || !got[3].HearingImpaired {
			t.Errorf("ListByFile() after a flipping re-apply = %s, want the first row cleared and the last set",
				showTracks(got))
		}

		// A row inserted without the flag columns, as every row 0013's schema
		// held was, reads as neither: the columns' DEFAULT 0, which is also
		// what 0016 gives the rows already there. It is inserted after every
		// migration, so it checks the default, not the upgrade of a populated
		// table.
		runDirect(t, path, `INSERT INTO sidecar_subtitle (media_file_id, relative_path, codec, size_bytes,
			mtime_unix_nano, created_at, updated_at)
			VALUES ('`+file.ID+`', 'Manitu.vtt', 'webvtt', 1, 0, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`)
		for _, sub := range mustListByFile(t, db, file.ID) {
			if sub.RelativePath == "Manitu.vtt" && (sub.Forced || sub.HearingImpaired) {
				t.Errorf("a row written without the flags reads forced=%t hi=%t, want both false",
					sub.Forced, sub.HearingImpaired)
			}
		}
	})
}
