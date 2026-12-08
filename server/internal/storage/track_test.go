// Tests for per-file tracks (#605): 0012_media_file_tracks.sql, the
// audio_track and subtitle_track tables it adds, and MediaFileRepo writing a
// probed file's tracks beside its row and reading the live ones back.
//
// Every scenario runs against a real, migrated index, for the reason
// repository_test.go gives. What a soft delete left behind is read through a
// raw connection, because the repository only ever returns live tracks.
//
// Scenarios:
//  200. the track tables hang off media_file and go with it — checks: the
//     table, columns and ON DELETE action of each foreign key, that
//     schema_migration records 0012, and that reaping the file leaves no track
//     row behind
//  201. a probed file's tracks round-trip in stream order — checks: every
//     field of AudioTracks and SubtitleTracks and TracksProbed from
//     GetWithTracks, and that Get and MediaFileByLocation load neither list
//  202. a re-probe updates a track in place — checks: the changed fields from
//     Get, and that the row's created_at survives
//  203. a track the re-probe no longer finds is retired, not dropped — checks:
//     Get's lists, and the retired row's deleted_at in the table
//  204. a track that comes back is resurrected, and one still missing keeps the
//     instant it first went — checks: deleted_at and created_at of each row
//  205. writing the same probe twice changes nothing — checks: one row per
//     stream, none retired, created_at unchanged
//  206. a write that does not carry a probe's tracks leaves them alone —
//     checks: the lists after writing back a row read through Get and an
//     unprobed row
//  207. a cached WebVTT name survives a re-probe — checks: webvtt_name in the
//     table and SubtitleTrack.WebVTTName from Get
//  208. tombstoning and resurrecting the file leave its tracks alone — checks:
//     every row's deleted_at after TombstoneMany and after ClearTombstones
//  209. two files' tracks never collide, and a file with none left reads nil —
//     checks: each file's lists from Get, nil told apart from empty
//  210. a subtitle track's unsupported reason round-trips and follows the
//     re-probe of a changed file — checks: that schema_migration records 0014,
//     SubtitleTrack.UnsupportedReason from GetWithTracks after the first write
//     and after a changed re-probe that drops it, and that a recorded
//     conversion failure survives an unchanged re-probe and goes with a
//     changed one (#607)
//  211. a changed file clears its cached WebVTT names; an unchanged re-probe
//     keeps them — checks: SubtitleTrack.WebVTTName from GetWithTracks after a
//     re-upsert with a changed size, with a changed modification time, with
//     the same pair, and after the file was tombstoned and came back with the
//     same pair (#607)
//  212. a hearing-impaired subtitle track round-trips and a re-probe clears it
//     — checks: that schema_migration records 0017,
//     SubtitleTrack.HearingImpaired from GetWithTracks and from
//     SubtitleTracks().ListByLibrary beside a forced track that is not, the
//     flag after a re-probe that clears it, and a row inserted without the
//     column reading false (#630)
//
// Out of scope: how the probe reads a stream, which is internal/media's; and
// when the scanner re-probes, which is internal/scanner's.
package storage_test

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// trackRows returns every row a track table holds for a file, retired ones
// included, as "stream_index|created_at|deleted_at" in stream order, with an
// empty deleted_at for a live row.
//
// table is one of the two literal track table names, never anything else, so
// it is the one part of the query spliced in rather than bound.
func trackRows(t *testing.T, path, table, fileID string) []string {
	t.Helper()

	query := `SELECT stream_index || '|' || created_at || '|' || coalesce(deleted_at, '') FROM ` + table +
		` WHERE media_file_id = ? ORDER BY stream_index`
	rows, err := openEnforcing(t, path).Query(query, fileID)
	if err != nil {
		t.Fatalf("reading %s: %v", table, err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var row string
		if err := rows.Scan(&row); err != nil {
			t.Fatalf("reading %s: %v", table, err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("reading %s: %v", table, err)
	}
	return out
}

// isLiveRow reports whether a trackRows entry is a live track: its trailing
// deleted_at field is empty.
func isLiveRow(row string) bool {
	return strings.HasSuffix(row, "|")
}

// stereoAAC is the first audio track every scenario's file carries.
func stereoAAC() library.AudioTrack {
	return library.AudioTrack{
		Index: 1, Codec: new("aac"), Language: new("de"), Title: new("Stereo"),
		Default: true, Channels: new(2), Playable: true,
	}
}

// surroundAC3 is the second, unplayable audio track.
func surroundAC3() library.AudioTrack {
	return library.AudioTrack{
		Index: 2, Codec: new("ac3"), Language: new("en"), Forced: true,
		Channels: new(6), PlayabilityReason: new("audio codec ac3 is not supported"),
	}
}

// forcedSubs is the subtitle track every scenario's file carries.
func forcedSubs() library.SubtitleTrack {
	return library.SubtitleTrack{
		Index: 3, Codec: new("mov_text"), Language: new("de"), Title: new("Forced"),
		Forced: true,
	}
}

// withTracks re-upserts a probed file carrying the given tracks as its whole
// set, the way the scanner writes one, and returns it as stored.
func withTracks(t *testing.T, db *storage.DB, file library.MediaFile,
	audio []library.AudioTrack, subs []library.SubtitleTrack) library.MediaFile {
	t.Helper()

	file.AudioTracks = audio
	file.SubtitleTracks = subs
	file.TracksProbed = true
	stored, err := storagetest.UpsertMediaFile(t.Context(), db, file)
	if err != nil {
		t.Fatalf("Upsert() with tracks = %v, want nil", err)
	}
	return stored
}

// mustGetFile reads a file and its live tracks back by identifier, failing the
// test on an error.
func mustGetFile(t *testing.T, db *storage.DB, id string) library.MediaFile {
	t.Helper()

	file, err := db.MediaFiles().GetWithTracks(t.Context(), id)
	if err != nil {
		t.Fatalf("MediaFiles().GetWithTracks(%q) = %v, want nil", id, err)
	}
	return file
}

// assertTracks fails the test unless file carries exactly audio and subs, nil
// told apart from empty.
func assertTracks(t *testing.T, what string, file library.MediaFile,
	audio []library.AudioTrack, subs []library.SubtitleTrack) {
	t.Helper()

	if !reflect.DeepEqual(file.AudioTracks, audio) {
		t.Errorf("%s: AudioTracks = %s, want %s", what, showTracks(file.AudioTracks), showTracks(audio))
	}
	if !reflect.DeepEqual(file.SubtitleTracks, subs) {
		t.Errorf("%s: SubtitleTracks = %s, want %s", what, showTracks(file.SubtitleTracks), showTracks(subs))
	}
}

// showTracks renders a track list with its pointers followed, so a failure
// names the values rather than their addresses.
func showTracks[T any](tracks []T) string {
	if tracks == nil {
		return "nil"
	}
	parts := make([]string, 0, len(tracks))
	for _, track := range tracks {
		v := reflect.ValueOf(track)
		fields := make([]string, 0, v.NumField())
		for i := range v.NumField() {
			field := v.Field(i)
			value := any("nil")
			if field.Kind() != reflect.Pointer {
				value = field.Interface()
			} else if !field.IsNil() {
				value = field.Elem().Interface()
			}
			fields = append(fields, fmt.Sprintf("%s:%v", v.Type().Field(i).Name, value))
		}
		parts = append(parts, "{"+strings.Join(fields, " ")+"}")
	}
	return "[" + strings.Join(parts, " ") + "]"
}

// TestMediaFileTracks checks the track tables and MediaFileRepo's handling of
// them. See the file header for the scenario list.
func TestMediaFileTracks(t *testing.T) {
	t.Parallel()

	t.Run("the track tables hang off media_file and go with it", func(t *testing.T) {
		// Attributes checked: each foreign key's table, columns and ON DELETE
		// action, the 0012 version row, and the row counts after a reap.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		raw := openEnforcing(t, path)
		for table, want := range map[string]string{
			"audio_track":    "media_file(media_file_id>id) CASCADE",
			"subtitle_track": "media_file(media_file_id>id) CASCADE",
		} {
			// foreign_key_list: id|seq|table|from|to|on_update|on_delete|match.
			var keys []string
			for _, row := range pragmaRows(t, raw, `PRAGMA foreign_key_list(`+table+`)`) {
				fields := strings.Split(row, "|")
				keys = append(keys, fields[2]+"("+fields[3]+">"+fields[4]+") "+fields[6])
			}
			if !slices.Equal(keys, []string{want}) {
				t.Errorf("foreign keys on %s = %v, want [%s]", table, keys, want)
			}
		}
		if versions := pragmaRows(t, raw, `SELECT version FROM schema_migration WHERE version LIKE '0012%'`); len(versions) != 1 {
			t.Errorf("schema_migration rows for 0012 = %v, want one", versions)
		}

		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"),
			[]library.AudioTrack{stereoAAC()}, []library.SubtitleTrack{forcedSubs()})
		if err := db.MediaFiles().Tombstone(t.Context(), file.ID); err != nil {
			t.Fatalf("Tombstone() = %v, want nil", err)
		}
		if _, err := db.MediaFiles().ReapTombstonedIDs(t.Context(), films.ID, []string{file.ID}); err != nil {
			t.Fatalf("ReapTombstonedIDs() = %v, want nil", err)
		}
		for _, table := range []string{"audio_track", "subtitle_track"} {
			if got := countRows(t, path, table); got != 0 {
				t.Errorf("%s holds %d rows after its file was reaped, want 0", table, got)
			}
		}
	})

	t.Run("a probed file's tracks round-trip in stream order", func(t *testing.T) {
		// Attributes checked: every field of both lists and TracksProbed from
		// GetWithTracks, written out of stream order; and that Get and
		// MediaFileByLocation load neither list.
		t.Parallel()

		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"),
			[]library.AudioTrack{surroundAC3(), stereoAAC()}, []library.SubtitleTrack{forcedSubs()})

		withTracksRead := mustGetFile(t, db, file.ID)
		assertTracks(t, "GetWithTracks", withTracksRead,
			[]library.AudioTrack{stereoAAC(), surroundAC3()}, []library.SubtitleTrack{forcedSubs()})
		if !withTracksRead.TracksProbed {
			t.Error("GetWithTracks: TracksProbed = false, want true")
		}

		plain, err := db.MediaFiles().Get(t.Context(), file.ID)
		if err != nil {
			t.Fatalf("Get() = %v, want nil", err)
		}
		byLocation, err := storagetest.MediaFileByLocation(t.Context(), db, films.ID, "Manitu.mp4")
		if err != nil {
			t.Fatalf("MediaFileByLocation() = %v, want nil", err)
		}
		for what, read := range map[string]library.MediaFile{"Get": plain, "MediaFileByLocation": byLocation} {
			assertTracks(t, what, read, nil, nil)
			if read.TracksProbed {
				t.Errorf("%s: TracksProbed = true, want false", what)
			}
		}
	})

	t.Run("a re-probe updates a track in place", func(t *testing.T) {
		// Attributes checked: the changed fields from Get, and created_at.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"),
			[]library.AudioTrack{stereoAAC()}, []library.SubtitleTrack{forcedSubs()})
		runDirect(t, path,
			`UPDATE audio_track SET created_at = '2026-01-01T00:00:00Z'`,
			`UPDATE subtitle_track SET created_at = '2026-01-01T00:00:00Z'`)

		audio := stereoAAC()
		audio.Codec, audio.Title, audio.Language = new("eac3"), new("Kommentar"), new("en")
		audio.Playable, audio.PlayabilityReason = false, new("audio codec eac3 is not supported")
		subs := forcedSubs()
		subs.Title, subs.Default, subs.Forced = nil, true, false
		withTracks(t, db, file, []library.AudioTrack{audio}, []library.SubtitleTrack{subs})

		assertTracks(t, "Get", mustGetFile(t, db, file.ID), []library.AudioTrack{audio}, []library.SubtitleTrack{subs})
		for _, table := range []string{"audio_track", "subtitle_track"} {
			rows := trackRows(t, path, table, file.ID)
			if len(rows) != 1 || !strings.Contains(rows[0], "|2026-01-01T00:00:00Z|") {
				t.Errorf("%s rows = %v, want one keeping created_at 2026-01-01T00:00:00Z", table, rows)
			}
		}
	})

	t.Run("a hearing-impaired subtitle track round-trips and a re-probe clears it", func(t *testing.T) {
		// Attributes checked: the 0017 version row, HearingImpaired from
		// GetWithTracks and ListByLibrary, the flag after a clearing re-probe,
		// and the column's default for a row that names it not.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		if versions := pragmaRows(t, openEnforcing(t, path),
			`SELECT version FROM schema_migration WHERE version LIKE '0017%'`); len(versions) != 1 {
			t.Errorf("schema_migration rows for 0017 = %v, want one", versions)
		}
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		// The forced track beside it is not hearing-impaired, and this one is
		// not forced, so the two flags swapped anywhere between the column list
		// and the scan cannot pass.
		sdh := library.SubtitleTrack{
			Index: 4, Codec: new("subrip"), Language: new("en"), Title: new("SDH"),
			HearingImpaired: true,
		}
		file := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"),
			nil, []library.SubtitleTrack{forcedSubs(), sdh})

		want := []library.SubtitleTrack{forcedSubs(), sdh}
		assertTracks(t, "GetWithTracks", mustGetFile(t, db, file.ID), nil, want)
		byFile, err := db.SubtitleTracks().ListByLibrary(t.Context(), films.ID)
		if err != nil {
			t.Fatalf("SubtitleTracks().ListByLibrary() = %v, want nil", err)
		}
		if !reflect.DeepEqual(byFile[file.ID], want) {
			t.Errorf("ListByLibrary() = %s, want %s", showTracks(byFile[file.ID]), showTracks(want))
		}

		// A remux that drops the disposition writes the flag back off, not
		// just on.
		cleared := sdh
		cleared.HearingImpaired = false
		withTracks(t, db, file, nil, []library.SubtitleTrack{forcedSubs(), cleared})
		assertTracks(t, "GetWithTracks after a clearing re-probe", mustGetFile(t, db, file.ID),
			nil, []library.SubtitleTrack{forcedSubs(), cleared})

		// A row that does not name the column, as every row 0012's schema held,
		// reads as not hearing-impaired: the DEFAULT 0 that 0017 also gives the
		// rows already there.
		if _, err := openEnforcing(t, path).Exec(`INSERT INTO subtitle_track (media_file_id, stream_index, codec,
			is_default, forced, created_at, updated_at)
			VALUES (?, 9, 'mov_text', 0, 0, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, file.ID); err != nil {
			t.Fatalf("inserting a row without hearing_impaired: %v", err)
		}
		// Found rather than assumed, so a row the read drops fails here
		// instead of passing for want of anything to check.
		subs := mustGetFile(t, db, file.ID).SubtitleTracks
		i := slices.IndexFunc(subs, func(track library.SubtitleTrack) bool { return track.Index == 9 })
		switch {
		case i < 0:
			t.Errorf("SubtitleTracks = %s, want one at index 9", showTracks(subs))
		case subs[i].HearingImpaired:
			t.Error("a row written without hearing_impaired reads HearingImpaired = true, want false")
		}
	})

	t.Run("a track the re-probe no longer finds is retired, not dropped", func(t *testing.T) {
		// Attributes checked: Get's lists, and each row's deleted_at.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"),
			[]library.AudioTrack{stereoAAC(), surroundAC3()}, []library.SubtitleTrack{forcedSubs()})

		withTracks(t, db, file, []library.AudioTrack{stereoAAC()}, []library.SubtitleTrack{forcedSubs()})

		assertTracks(t, "Get", mustGetFile(t, db, file.ID),
			[]library.AudioTrack{stereoAAC()}, []library.SubtitleTrack{forcedSubs()})
		rows := trackRows(t, path, "audio_track", file.ID)
		if len(rows) != 2 || !isLiveRow(rows[0]) || isLiveRow(rows[1]) {
			t.Errorf("audio_track rows = %v, want stream 1 live and stream 2 retired", rows)
		}
	})

	t.Run("a track that comes back is resurrected, and one still missing keeps the instant it first went", func(t *testing.T) {
		// Attributes checked: deleted_at and created_at of each audio row.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"),
			[]library.AudioTrack{stereoAAC(), surroundAC3()}, nil)
		third := surroundAC3()
		third.Index = 4
		withTracks(t, db, file, []library.AudioTrack{third}, nil)
		runDirect(t, path,
			`UPDATE audio_track SET created_at = '2026-01-01T00:00:00Z', deleted_at = '2026-01-02T00:00:00Z' WHERE deleted_at IS NOT NULL`)

		withTracks(t, db, file, []library.AudioTrack{stereoAAC(), third}, nil)

		want := []string{
			"1|2026-01-01T00:00:00Z|",
			"2|2026-01-01T00:00:00Z|2026-01-02T00:00:00Z",
		}
		if rows := trackRows(t, path, "audio_track", file.ID); len(rows) != 3 || !slices.Equal(rows[:2], want) ||
			!isLiveRow(rows[2]) {
			t.Errorf("audio_track rows = %v, want %v then stream 4 live", rows, want)
		}
		assertTracks(t, "Get", mustGetFile(t, db, file.ID), []library.AudioTrack{stereoAAC(), third}, nil)
	})

	t.Run("writing the same probe twice changes nothing", func(t *testing.T) {
		// Attributes checked: row count, deleted_at and created_at per row.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := seedProbedFile(t, db, films.ID, "Manitu.mp4")
		file.AudioTracks = []library.AudioTrack{stereoAAC(), surroundAC3()}
		file.SubtitleTracks = []library.SubtitleTrack{forcedSubs()}
		file.TracksProbed = true
		if _, err := db.MediaFiles().UpsertMany(t.Context(), []library.MediaFile{file}); err != nil {
			t.Fatalf("first UpsertMany() = %v, want nil", err)
		}
		runDirect(t, path, `UPDATE audio_track SET created_at = '2026-01-01T00:00:00Z'`)
		if _, err := db.MediaFiles().UpsertMany(t.Context(), []library.MediaFile{file}); err != nil {
			t.Fatalf("second UpsertMany() = %v, want nil", err)
		}

		want := []string{"1|2026-01-01T00:00:00Z|", "2|2026-01-01T00:00:00Z|"}
		if rows := trackRows(t, path, "audio_track", file.ID); !slices.Equal(rows, want) {
			t.Errorf("audio_track rows = %v, want %v", rows, want)
		}
		if rows := trackRows(t, path, "subtitle_track", file.ID); len(rows) != 1 || !isLiveRow(rows[0]) {
			t.Errorf("subtitle_track rows = %v, want one live row", rows)
		}
	})

	t.Run("a write that does not carry a probe's tracks leaves them alone", func(t *testing.T) {
		// Attributes checked: GetWithTracks' lists after writing back a row
		// read through Get (ProbedAt set, tracks not loaded) and an unprobed
		// one.
		t.Parallel()

		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"),
			[]library.AudioTrack{stereoAAC()}, []library.SubtitleTrack{forcedSubs()})

		readBack, err := db.MediaFiles().Get(t.Context(), file.ID)
		if err != nil {
			t.Fatalf("Get() = %v, want nil", err)
		}
		walked := readBack
		walked.ProbedAt = nil
		for what, row := range map[string]library.MediaFile{"a row read through Get": readBack, "an unprobed row": walked} {
			if _, err := storagetest.UpsertMediaFile(t.Context(), db, row); err != nil {
				t.Fatalf("Upsert() of %s = %v, want nil", what, err)
			}
			assertTracks(t, "after writing back "+what, mustGetFile(t, db, file.ID),
				[]library.AudioTrack{stereoAAC()}, []library.SubtitleTrack{forcedSubs()})
		}
	})

	t.Run("a cached WebVTT name survives a re-probe", func(t *testing.T) {
		// Attributes checked: SubtitleTrack.WebVTTName from Get after the
		// re-probe.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"),
			nil, []library.SubtitleTrack{forcedSubs()})
		runDirect(t, path, `UPDATE subtitle_track SET webvtt_name = 'c0ffee.vtt'`)

		withTracks(t, db, file, nil, []library.SubtitleTrack{forcedSubs()})

		want := forcedSubs()
		want.WebVTTName = new("c0ffee.vtt")
		assertTracks(t, "Get", mustGetFile(t, db, file.ID), nil, []library.SubtitleTrack{want})
	})

	t.Run("tombstoning and resurrecting the file leave its tracks alone", func(t *testing.T) {
		// Attributes checked: every row's deleted_at after each call.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"),
			[]library.AudioTrack{stereoAAC()}, []library.SubtitleTrack{forcedSubs()})

		allLive := func(when string) {
			t.Helper()
			for _, table := range []string{"audio_track", "subtitle_track"} {
				rows := trackRows(t, path, table, file.ID)
				if len(rows) != 1 || !isLiveRow(rows[0]) {
					t.Errorf("%s: %s rows = %v, want one live row", when, table, rows)
				}
			}
		}
		if err := db.MediaFiles().TombstoneMany(t.Context(), []string{file.ID}); err != nil {
			t.Fatalf("TombstoneMany() = %v, want nil", err)
		}
		allLive("after TombstoneMany")
		if err := db.MediaFiles().ClearTombstones(t.Context(), []string{file.ID}); err != nil {
			t.Fatalf("ClearTombstones() = %v, want nil", err)
		}
		allLive("after ClearTombstones")
	})

	t.Run("two files' tracks never collide, and a file with none left reads nil", func(t *testing.T) {
		// Attributes checked: each file's lists from Get.
		t.Parallel()

		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		first := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"),
			[]library.AudioTrack{stereoAAC()}, []library.SubtitleTrack{forcedSubs()})
		second := withTracks(t, db, seedProbedFile(t, db, films.ID, "Metropolis.mp4"),
			[]library.AudioTrack{stereoAAC()}, []library.SubtitleTrack{forcedSubs()})

		withTracks(t, db, second, []library.AudioTrack{stereoAAC()}, nil)

		assertTracks(t, "first", mustGetFile(t, db, first.ID),
			[]library.AudioTrack{stereoAAC()}, []library.SubtitleTrack{forcedSubs()})
		assertTracks(t, "second", mustGetFile(t, db, second.ID), []library.AudioTrack{stereoAAC()}, nil)
	})

	t.Run("a subtitle track's unsupported reason round-trips and follows the re-probe", func(t *testing.T) {
		// Attributes checked: the 0014 version row, and UnsupportedReason from
		// GetWithTracks after the first write and after a re-probe without it.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		if versions := pragmaRows(t, openEnforcing(t, path), `SELECT version FROM schema_migration WHERE version LIKE '0014%'`); len(versions) != 1 {
			t.Errorf("schema_migration rows for 0014 = %v, want one", versions)
		}

		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		bitmap := forcedSubs()
		bitmap.Codec, bitmap.UnsupportedReason = new("hdmv_pgs_subtitle"), new("unsupported subtitle codec: hdmv_pgs_subtitle")
		file := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"), nil, []library.SubtitleTrack{bitmap})
		assertTracks(t, "GetWithTracks", mustGetFile(t, db, file.ID), nil, []library.SubtitleTrack{bitmap})

		// A re-encode that turned the bitmap track into text clears the reason:
		// it is a probe fact, rewritten with the rest of the row once the file
		// changed.
		file.SizeBytes++
		withTracks(t, db, file, nil, []library.SubtitleTrack{forcedSubs()})
		assertTracks(t, "GetWithTracks after a changed re-probe", mustGetFile(t, db, file.ID), nil, []library.SubtitleTrack{forcedSubs()})

		// A failure the conversion recorded is kept by a re-probe of the same
		// file — a full scan is no reason to retry — and replaced once the
		// file's fingerprint moves.
		runDirect(t, path, `UPDATE subtitle_track SET unsupported_reason = 'conversion failed: ffmpeg exited with status 3'`)
		withTracks(t, db, file, nil, []library.SubtitleTrack{forcedSubs()})
		failed := forcedSubs()
		failed.UnsupportedReason = new("conversion failed: ffmpeg exited with status 3")
		assertTracks(t, "GetWithTracks after an unchanged re-probe", mustGetFile(t, db, file.ID), nil, []library.SubtitleTrack{failed})
		file.SizeBytes++
		withTracks(t, db, file, nil, []library.SubtitleTrack{forcedSubs()})
		assertTracks(t, "GetWithTracks after the file changed", mustGetFile(t, db, file.ID), nil, []library.SubtitleTrack{forcedSubs()})
	})

	t.Run("a changed file clears its cached WebVTT names; an unchanged re-probe keeps them", func(t *testing.T) {
		t.Parallel()

		// The name points at a conversion of the file as it was; once the file's
		// size or modification time moves, that conversion is of something else.
		// A full scan re-probes untouched files too, and must not cost them a
		// reconversion, so the pair is what decides and not the re-probe itself.
		tests := []struct {
			name   string
			change func(file *library.MediaFile)
			keeps  bool
		}{
			{name: "a changed size", change: func(file *library.MediaFile) { file.SizeBytes++ }},
			{name: "a changed modification time", change: func(file *library.MediaFile) { file.ModTime = file.ModTime.Add(time.Second) }},
			{name: "the same size and modification time", change: func(*library.MediaFile) {}, keeps: true},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: WebVTTName from GetWithTracks after the
				// re-upsert.
				t.Parallel()

				path := filepath.Join(t.TempDir(), "index.db")
				db := openIndexAt(t, path)
				films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
				file := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"), nil, []library.SubtitleTrack{forcedSubs()})
				runDirect(t, path, `UPDATE subtitle_track SET webvtt_name = 'sb_c0ffee'`)

				tc.change(&file)
				withTracks(t, db, file, nil, []library.SubtitleTrack{forcedSubs()})

				want := forcedSubs()
				if tc.keeps {
					want.WebVTTName = new("sb_c0ffee")
				}
				assertTracks(t, "GetWithTracks", mustGetFile(t, db, file.ID), nil, []library.SubtitleTrack{want})
			})
		}

		t.Run("a tombstoned file that comes back unchanged", func(t *testing.T) {
			// Attributes checked: WebVTTName from GetWithTracks after the file
			// was tombstoned and re-upserted with the same pair.
			t.Parallel()

			path := filepath.Join(t.TempDir(), "index.db")
			db := openIndexAt(t, path)
			films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			file := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"), nil, []library.SubtitleTrack{forcedSubs()})
			runDirect(t, path, `UPDATE subtitle_track SET webvtt_name = 'sb_c0ffee'`)
			if err := db.MediaFiles().TombstoneMany(t.Context(), []string{file.ID}); err != nil {
				t.Fatalf("TombstoneMany() = %v, want nil", err)
			}

			withTracks(t, db, file, nil, []library.SubtitleTrack{forcedSubs()})

			want := forcedSubs()
			want.WebVTTName = new("sb_c0ffee")
			assertTracks(t, "GetWithTracks", mustGetFile(t, db, file.ID), nil, []library.SubtitleTrack{want})
		})
	})
}
