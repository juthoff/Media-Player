// Tests for the two repositories the WebVTT conversion (#607) reads and writes
// through: SubtitleTrackRepo, which lists a root's live embedded subtitle
// tracks and names their cached files, and WebVTTRepo, which answers the sweep's
// one question — which cached names either subtitle table still refers to.
//
// Every scenario runs against a real, migrated index, for the reason
// repository_test.go gives. Retired rows and cached names are staged through a
// raw connection, because nothing in the repositories' own surface retires a
// track or writes a name without a conversion behind it.
//
// Scenarios:
//  230. ListByLibrary returns the live subtitle tracks of a root's live files —
//     checks: the map's keys and each file's list from SubtitleTracks()
//     .ListByLibrary, in stream order, with a retired track, a tombstoned file
//     and another root's file left out, and every field including WebVTTName
//     and UnsupportedReason
//  231. RecordConversions names tracks in one batch and touches nothing else —
//     checks: WebVTTName, UnsupportedReason and every other field from
//     GetWithTracks after recording two of three tracks across two files —
//     one converted, one refused — that a later success clears a recorded
//     failure, and nil from an empty call on a closed index
//  232. ReferencedNames unions both subtitle tables — checks: the set from
//     WebVTTs().ReferencedNames against the names on a live track, a retired
//     track, a sidecar, a tombstoned file's track and sidecar, and rows with
//     no name
//
// Out of scope: when the scanner converts and which names it sweeps, which is
// internal/scanner's; and the shape of a name, which is internal/library's.
package storage_test

import (
	"maps"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// germanText is a second, text subtitle track beside forcedSubs.
func germanText() library.SubtitleTrack {
	return library.SubtitleTrack{Index: 4, Codec: ptr("mov_text"), Language: ptr("de"), Default: true}
}

// TestSubtitleTrackRepo checks SubtitleTrackRepo's root-wide read and its
// batched name write. See the file header for scenarios 230 and 231.
func TestSubtitleTrackRepo(t *testing.T) {
	t.Parallel()

	t.Run("ListByLibrary returns the live subtitle tracks of a root's live files", func(t *testing.T) {
		// Attributes checked: the map's keys and each list, in stream order,
		// with every field.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		other := seedRoot(t, db, "Andere", "/media/andere", library.TypeMovie)

		// Written out of stream order, with a bitmap track carrying its reason;
		// the staged name and the retirement are what the read has to reflect.
		bitmap := forcedSubs()
		bitmap.Index, bitmap.Codec = 5, ptr("hdmv_pgs_subtitle")
		bitmap.UnsupportedReason = ptr("unsupported subtitle codec: hdmv_pgs_subtitle")
		manitu := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"),
			[]library.AudioTrack{stereoAAC()}, []library.SubtitleTrack{germanText(), forcedSubs(), bitmap})
		withTracks(t, db, manitu, nil, []library.SubtitleTrack{germanText(), bitmap})
		runDirect(t, path, `UPDATE subtitle_track SET webvtt_name = 'sb_c0ffee' WHERE stream_index = 4`)
		metropolis := withTracks(t, db, seedProbedFile(t, db, films.ID, "Metropolis.mp4"), nil, []library.SubtitleTrack{forcedSubs()})
		// A file with no subtitle tracks has no entry, and neither does a
		// tombstoned one or one under another root.
		withTracks(t, db, seedProbedFile(t, db, films.ID, "Nosferatu.mp4"), []library.AudioTrack{stereoAAC()}, nil)
		gone := withTracks(t, db, seedProbedFile(t, db, films.ID, "Weg.mp4"), nil, []library.SubtitleTrack{forcedSubs()})
		if err := db.MediaFiles().TombstoneMany(t.Context(), []string{gone.ID}); err != nil {
			t.Fatalf("TombstoneMany() = %v, want nil", err)
		}
		withTracks(t, db, seedProbedFile(t, db, other.ID, "Brazil.mp4"), nil, []library.SubtitleTrack{forcedSubs()})

		got, err := db.SubtitleTracks().ListByLibrary(t.Context(), films.ID)
		if err != nil {
			t.Fatalf("SubtitleTracks().ListByLibrary() = %v, want nil", err)
		}
		named := germanText()
		named.WebVTTName = ptr("sb_c0ffee")
		want := map[string][]library.SubtitleTrack{
			manitu.ID:     {named, bitmap},
			metropolis.ID: {forcedSubs()},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("ListByLibrary() = %v, want %v", showByFile(got), showByFile(want))
		}
	})

	t.Run("RecordConversions names tracks in one batch and touches nothing else", func(t *testing.T) {
		// Attributes checked: every field from GetWithTracks on both files
		// after each write, and the empty call's error on a closed index.
		t.Parallel()

		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		manitu := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"), nil, []library.SubtitleTrack{forcedSubs(), germanText()})
		metropolis := withTracks(t, db, seedProbedFile(t, db, films.ID, "Metropolis.mp4"), nil, []library.SubtitleTrack{forcedSubs()})

		failed := ptr("conversion failed: ffmpeg exited with status 3")
		err := db.SubtitleTracks().RecordConversions(t.Context(), []library.TrackConversion{
			{MediaFileID: manitu.ID, StreamIndex: 4, WebVTTName: ptr("sb_c0ffee")},
			{MediaFileID: metropolis.ID, StreamIndex: 3, UnsupportedReason: failed},
		})
		if err != nil {
			t.Fatalf("RecordConversions() = %v, want nil", err)
		}

		german := germanText()
		german.WebVTTName = ptr("sb_c0ffee")
		assertTracks(t, "Manitu", mustGetFile(t, db, manitu.ID), nil, []library.SubtitleTrack{forcedSubs(), german})
		refused := forcedSubs()
		refused.UnsupportedReason = failed
		assertTracks(t, "Metropolis", mustGetFile(t, db, metropolis.ID), nil, []library.SubtitleTrack{refused})

		// A later success — the file changed and converted — replaces the
		// failure, and both columns move together.
		err = db.SubtitleTracks().RecordConversions(t.Context(), []library.TrackConversion{
			{MediaFileID: metropolis.ID, StreamIndex: 3, WebVTTName: ptr("sb_decade")},
		})
		if err != nil {
			t.Fatalf("the second RecordConversions() = %v, want nil", err)
		}
		forced := forcedSubs()
		forced.WebVTTName = ptr("sb_decade")
		assertTracks(t, "Metropolis after converting", mustGetFile(t, db, metropolis.ID), nil, []library.SubtitleTrack{forced})

		if err := db.Close(); err != nil {
			t.Fatalf("Close() = %v, want nil", err)
		}
		if err := db.SubtitleTracks().RecordConversions(t.Context(), nil); err != nil {
			t.Errorf("RecordConversions(nil) on a closed index = %v, want nil — a root with nothing converted "+
				"must not reach the writer", err)
		}
	})
}

// TestWebVTTReferencedNames checks the sweep's referenced set. See the file
// header's scenario 232.
func TestWebVTTReferencedNames(t *testing.T) {
	// Attributes checked: the set against every staged name.
	t.Parallel()

	path := filepath.Join(t.TempDir(), "index.db")
	db := openIndexAt(t, path)
	films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)

	// Manitu: a live named track, a retired named track, an unnamed track and
	// a named sidecar. Weg: a tombstoned file whose track and sidecar keep
	// their names until the reap takes the rows — the files may come back.
	manitu := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"),
		nil, []library.SubtitleTrack{forcedSubs(), germanText()})
	mustApply(t, db, []library.SidecarSubtitle{englishSRT(manitu.ID), plainVTT(manitu.ID)}, nil)
	runDirect(t, path,
		`UPDATE subtitle_track SET webvtt_name = 'sb_live' WHERE media_file_id = '`+manitu.ID+`' AND stream_index = 3`,
		`UPDATE subtitle_track SET webvtt_name = 'sb_retired' WHERE media_file_id = '`+manitu.ID+`' AND stream_index = 4`,
		`UPDATE sidecar_subtitle SET webvtt_name = 'sb_sidecar' WHERE relative_path = 'Manitu.en.srt'`)
	withTracks(t, db, manitu, nil, []library.SubtitleTrack{forcedSubs()})
	gone := withTracks(t, db, seedProbedFile(t, db, films.ID, "Weg.mp4"), nil, []library.SubtitleTrack{forcedSubs()})
	mustApply(t, db, []library.SidecarSubtitle{{MediaFileID: gone.ID, RelativePath: "Weg.srt", Codec: "subrip"}}, nil)
	runDirect(t, path,
		`UPDATE subtitle_track SET webvtt_name = 'sb_tombstoned' WHERE media_file_id = '`+gone.ID+`'`,
		`UPDATE sidecar_subtitle SET webvtt_name = 'sb_tombstoned_sidecar' WHERE media_file_id = '`+gone.ID+`'`)
	if err := db.MediaFiles().TombstoneMany(t.Context(), []string{gone.ID}); err != nil {
		t.Fatalf("TombstoneMany() = %v, want nil", err)
	}

	got, err := db.WebVTTs().ReferencedNames(t.Context())
	if err != nil {
		t.Fatalf("WebVTTs().ReferencedNames() = %v, want nil", err)
	}
	want := map[string]struct{}{
		"sb_live": {}, "sb_sidecar": {}, "sb_tombstoned": {}, "sb_tombstoned_sidecar": {},
	}
	if !maps.Equal(got, want) {
		t.Errorf("ReferencedNames() = %v, want %v — a retired track's name is not spoken for, "+
			"and a NULL is not a name", got, want)
	}
}

// showByFile renders a per-file track map with its pointers followed, as
// showTracks does for one list.
func showByFile(byFile map[string][]library.SubtitleTrack) string {
	out := "{"
	for id, tracks := range byFile {
		out += id + ":" + showTracks(tracks) + " "
	}
	return out + "}"
}
