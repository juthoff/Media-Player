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
//  233. OwningLibraries names the root of every file a cached name belongs to
//     (#639) — checks, per row: the error WebVTTs().OwningLibraries returns and
//     the exact, sorted set of library identifiers it names. The rows: a live
//     embedded track, a retired one, a tombstoned file's track and a sidecar,
//     each naming its file's root; one name on two files of one root, naming it
//     once; one name under two roots, naming both; and a name no row carries,
//     naming none
//  234. OwningLibraries against a closed index reports the pool rather than an
//     unowned file (#639) — checks: that the error from
//     WebVTTs().OwningLibraries is non-nil, that its message names the lookup
//     step and the closed pool, and that no roots are returned alongside it
//
// Out of scope: when the scanner converts and which names it sweeps, which is
// internal/scanner's; and the shape of a name, which is internal/library's.
package storage_test

import (
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// germanText is a second, text subtitle track beside forcedSubs.
func germanText() library.SubtitleTrack {
	return library.SubtitleTrack{Index: 4, Codec: new("mov_text"), Language: new("de"), Default: true}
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
		bitmap.Index, bitmap.Codec = 5, new("hdmv_pgs_subtitle")
		bitmap.UnsupportedReason = new("unsupported subtitle codec: hdmv_pgs_subtitle")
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
		named.WebVTTName = new("sb_c0ffee")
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

		failed := new("conversion failed: ffmpeg exited with status 3")
		err := db.SubtitleTracks().RecordConversions(t.Context(), []library.TrackConversion{
			{MediaFileID: manitu.ID, StreamIndex: 4, WebVTTName: new("sb_c0ffee")},
			{MediaFileID: metropolis.ID, StreamIndex: 3, UnsupportedReason: failed},
		})
		if err != nil {
			t.Fatalf("RecordConversions() = %v, want nil", err)
		}

		german := germanText()
		german.WebVTTName = new("sb_c0ffee")
		assertTracks(t, "Manitu", mustGetFile(t, db, manitu.ID), nil, []library.SubtitleTrack{forcedSubs(), german})
		refused := forcedSubs()
		refused.UnsupportedReason = failed
		assertTracks(t, "Metropolis", mustGetFile(t, db, metropolis.ID), nil, []library.SubtitleTrack{refused})

		// A later success — the file changed and converted — replaces the
		// failure, and both columns move together.
		err = db.SubtitleTracks().RecordConversions(t.Context(), []library.TrackConversion{
			{MediaFileID: metropolis.ID, StreamIndex: 3, WebVTTName: new("sb_decade")},
		})
		if err != nil {
			t.Fatalf("the second RecordConversions() = %v, want nil", err)
		}
		forced := forcedSubs()
		forced.WebVTTName = new("sb_decade")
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

// namedTrack records a WebVTT name against one embedded track of a file,
// through the conversion pass's own writer.
func namedTrack(t *testing.T, db *storage.DB, mediaFileID string, streamIndex int, name string) {
	t.Helper()

	err := db.SubtitleTracks().RecordConversions(t.Context(), []library.TrackConversion{
		{MediaFileID: mediaFileID, StreamIndex: streamIndex, WebVTTName: new(name)},
	})
	if err != nil {
		t.Fatalf("SubtitleTracks().RecordConversions() = %v, want nil", err)
	}
}

// namedSidecar applies a sidecar and records name as its conversion, through
// the discovery pass's writer and then the conversion pass's.
func namedSidecar(t *testing.T, db *storage.DB, sidecar library.SidecarSubtitle, name string) {
	t.Helper()

	mustApply(t, db, []library.SidecarSubtitle{sidecar}, nil)
	sidecar.WebVTTName = new(name)
	if err := db.SidecarSubtitles().RecordConversions(t.Context(), []library.SidecarSubtitle{sidecar}); err != nil {
		t.Fatalf("SidecarSubtitles().RecordConversions() = %v, want nil", err)
	}
}

// TestWebVTTOwningLibraries checks which roots OwningLibraries says a cached
// subtitle belongs to (#639), and what it reports when the index cannot answer.
// See the file header's scenarios 233 and 234.
//
// getSubtitle asks this before it opens a file, and refuses one every owner of
// which is a root the boot was not configured with. Unlike ReferencedNames,
// every row counts: a retired track and a tombstoned file's still decide whose
// file it is, since nothing else does until the sweep or the reap.
func TestWebVTTOwningLibraries(t *testing.T) {
	t.Parallel()

	// cached is the name every row asks about.
	const cached = "sb_owned"

	cases := []struct {
		// name is the claim the row makes.
		name string
		// seed stages the index under two fresh film roots.
		seed func(t *testing.T, db *storage.DB, films, archive library.Library)
		// asked is the name asked about; empty means cached.
		asked string
		// want returns the library identifiers OwningLibraries must name, in any
		// order.
		want func(films, archive library.Library) []string
	}{
		{
			name: "a live embedded track's name belongs to its file's root",
			seed: func(t *testing.T, db *storage.DB, films, _ library.Library) {
				manitu := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"), nil, []library.SubtitleTrack{forcedSubs()})
				namedTrack(t, db, manitu.ID, 3, cached)
			},
			want: func(films, _ library.Library) []string { return []string{films.ID} },
		},
		{
			name: "a retired embedded track's name still belongs to its file's root",
			seed: func(t *testing.T, db *storage.DB, films, _ library.Library) {
				manitu := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"),
					nil, []library.SubtitleTrack{forcedSubs(), germanText()})
				namedTrack(t, db, manitu.ID, 4, cached)
				// A re-probe that no longer lists stream 4 retires its row.
				withTracks(t, db, manitu, nil, []library.SubtitleTrack{forcedSubs()})
			},
			want: func(films, _ library.Library) []string { return []string{films.ID} },
		},
		{
			name: "a tombstoned file's track name still belongs to its root",
			seed: func(t *testing.T, db *storage.DB, films, _ library.Library) {
				gone := withTracks(t, db, seedProbedFile(t, db, films.ID, "Weg.mp4"), nil, []library.SubtitleTrack{forcedSubs()})
				namedTrack(t, db, gone.ID, 3, cached)
				if err := db.MediaFiles().TombstoneMany(t.Context(), []string{gone.ID}); err != nil {
					t.Fatalf("TombstoneMany() = %v, want nil", err)
				}
			},
			want: func(films, _ library.Library) []string { return []string{films.ID} },
		},
		{
			name: "a sidecar's name belongs to its file's root",
			seed: func(t *testing.T, db *storage.DB, _, archive library.Library) {
				manitu := seedProbedFile(t, db, archive.ID, "Manitu.mp4")
				namedSidecar(t, db, englishSRT(manitu.ID), cached)
			},
			want: func(_, archive library.Library) []string { return []string{archive.ID} },
		},
		{
			// Two identical sidecars share a name, since it is derived from the
			// converted bytes.
			name: "a name on a track and a sidecar of one root names it once",
			seed: func(t *testing.T, db *storage.DB, films, _ library.Library) {
				manitu := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"), nil, []library.SubtitleTrack{forcedSubs()})
				namedTrack(t, db, manitu.ID, 3, cached)
				namedSidecar(t, db, plainVTT(manitu.ID), cached)
			},
			want: func(films, _ library.Library) []string { return []string{films.ID} },
		},
		{
			name: "a name carried under two roots names both",
			seed: func(t *testing.T, db *storage.DB, films, archive library.Library) {
				manitu := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"), nil, []library.SubtitleTrack{forcedSubs()})
				namedTrack(t, db, manitu.ID, 3, cached)
				brazil := seedProbedFile(t, db, archive.ID, "Brazil.mp4")
				namedSidecar(t, db, englishSRT(brazil.ID), cached)
			},
			want: func(films, archive library.Library) []string { return []string{films.ID, archive.ID} },
		},
		{
			// Other rows carry other names, so an implementation ignoring the
			// name would answer roots here.
			name: "a name no row carries names no root",
			seed: func(t *testing.T, db *storage.DB, films, archive library.Library) {
				manitu := withTracks(t, db, seedProbedFile(t, db, films.ID, "Manitu.mp4"), nil, []library.SubtitleTrack{forcedSubs()})
				namedTrack(t, db, manitu.ID, 3, cached)
				brazil := seedProbedFile(t, db, archive.ID, "Brazil.mp4")
				namedSidecar(t, db, englishSRT(brazil.ID), cached)
			},
			asked: "sb_unknown",
			want:  func(_, _ library.Library) []string { return nil },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error OwningLibraries returns and the
			// exact, sorted set of library identifiers it names.
			t.Parallel()

			db := openIndex(t)
			films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			archive := seedRoot(t, db, "Archiv", "/media/archiv", library.TypeMovie)
			tc.seed(t, db, films, archive)
			asked := tc.asked
			if asked == "" {
				asked = cached
			}

			got, err := db.WebVTTs().OwningLibraries(t.Context(), asked)
			if err != nil {
				t.Fatalf("WebVTTs().OwningLibraries(%q) = %v, want the roots of its files", asked, err)
			}
			got = slices.Sorted(slices.Values(got))
			want := slices.Sorted(slices.Values(tc.want(films, archive)))
			// slices.Equal treats nil and empty alike, which is the contract for
			// a name no row carries.
			if !slices.Equal(got, want) {
				t.Errorf("OwningLibraries(%q) = %v, want %v — getSubtitle refuses a file none of whose "+
					"owners is configured", asked, got, want)
			}
		})
	}

	t.Run("a closed index reports the pool rather than an unowned file", func(t *testing.T) {
		// Attributes checked: the error, its message naming the lookup step
		// and the closed pool, and the roots returned alongside it.
		t.Parallel()

		// getSubtitle serves a file no row names, so a failed lookup that came
		// back as nil, nil would serve a dropped root's subtitle.
		owners, err := closedIndex(t).WebVTTs().OwningLibraries(t.Context(), cached)

		if err == nil {
			t.Fatalf("WebVTTs().OwningLibraries() against a closed index = nil, want an error: no "+
				"owners reads as a file no root holds, which getSubtitle serves; it returned %v", owners)
		}
		if want := "reading the libraries a subtitle belongs to"; !strings.Contains(err.Error(), want) {
			t.Errorf("OwningLibraries() = %v, want the message to carry %q", err, want)
		}
		if want := "closed"; !strings.Contains(err.Error(), want) {
			t.Errorf("OwningLibraries() = %v, want the message to say the pool was %q", err, want)
		}
		if owners != nil {
			t.Errorf("OwningLibraries() returned %v alongside %v, want no roots", owners, err)
		}
	})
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
