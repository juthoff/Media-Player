// Tests for the tracks a scan stores per file (#605): every audio and subtitle
// stream the probe lists, written beside the file's row, rewritten when the
// file is re-probed, and retired when a re-probe no longer finds one.
//
// Every scenario runs a real scan over a real tree with the fake ffprobe and
// reads the result back through MediaFiles().GetWithTracks, which is the read
// that returns a file's live tracks.
//
// Scenarios:
//  1. a scan stores every audio and subtitle track — checks: each field of
//     AudioTracks and SubtitleTracks, the AC-3 track's verdict and reason
//  2. a rescan of an untouched file leaves its tracks as they were — checks:
//     both lists, though the fake would now print a different document
//  3. a changed file whose probe drops the subtitle retires it — checks:
//     SubtitleTracks nil and AudioTracks unchanged
//  4. a full scan fills the tracks of a file stored without them — checks:
//     both lists before and after Request{Full: true}
//
// Out of scope: how a stream is read and judged, which is internal/media's;
// how a retired row is kept, which is internal/storage's track_test.go.
package scanner_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

const (
	// germanAACStream is aacStream with a language and a title.
	germanAACStream = `{"index":1,"codec_type":"audio","codec_name":"aac","codec_tag_string":"mp4a",` +
		`"channels":2,"duration":"1500.000000","tags":{"language":"deu","title":"Stereo"},` +
		`"disposition":{"default":1,"forced":0,"attached_pic":0,"still_image":0}}`
	// surroundAC3Stream is a 5.1 AC-3 track, which a browser will not play.
	surroundAC3Stream = `{"index":2,"codec_type":"audio","codec_name":"ac3","codec_tag_string":"ac-3",` +
		`"channels":6,"duration":"1500.000000","tags":{"language":"eng"},` +
		`"disposition":{"default":0,"forced":0,"attached_pic":0,"still_image":0}}`
	// forcedSubtitleStream is a forced German mov_text track.
	forcedSubtitleStream = `{"index":3,"codec_type":"subtitle","codec_name":"mov_text","codec_tag_string":"tx3g",` +
		`"duration":"1500.000000","tags":{"language":"ger","title":"Forced"},` +
		`"disposition":{"default":0,"forced":1,"attached_pic":0,"still_image":0}}`
)

// fileOfOnlyMovie reads back the media file behind the one film a root holds,
// with its live tracks.
func fileOfOnlyMovie(t *testing.T, db *storage.DB, libraryID string) library.MediaFile {
	t.Helper()

	file, err := db.MediaFiles().GetWithTracks(t.Context(), onlyMovie(t, db, libraryID).MediaFileID)
	if err != nil {
		t.Fatalf("MediaFiles().GetWithTracks() = %v, want nil", err)
	}
	return file
}

// trackedDocument is a playable MP4 carrying both audio tracks and the
// subtitle.
func trackedDocument() string {
	return probeJSON(mp4Format(defaultDuration), h264Stream, germanAACStream, surroundAC3Stream, forcedSubtitleStream)
}

// TestScanStoresTracks covers scenarios 1 to 3. See the file header.
func TestScanStoresTracks(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)
	films := writeTree(t, "Casablanca.mp4")
	fake.printsDocumentFor(t, "Casablanca.mp4", trackedDocument())
	roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
	s := newScanner(t, db, fake)
	scanCompleted(t, s)

	stored := fileOfOnlyMovie(t, db, roots[0].ID)
	if len(stored.AudioTracks) != 2 || len(stored.SubtitleTracks) != 1 {
		t.Fatalf("after the first scan, %d audio and %d subtitle tracks are stored, want 2 and 1",
			len(stored.AudioTracks), len(stored.SubtitleTracks))
	}

	t.Run("a scan stores every audio and subtitle track", func(t *testing.T) {
		// Attributes checked: each track's fields, and the AC-3 verdict.
		stereo, surround, subs := stored.AudioTracks[0], stored.AudioTracks[1], stored.SubtitleTracks[0]
		if stereo.Index != 1 || show(stereo.Codec) != "aac" || show(stereo.Language) != "deu" ||
			show(stereo.Title) != "Stereo" || !stereo.Default || stereo.Forced || show(stereo.Channels) != "2" ||
			!stereo.Playable || stereo.PlayabilityReason != nil {
			t.Errorf("AudioTracks[0] = %+v, want the playable German AAC track at index 1", stereo)
		}
		if surround.Index != 2 || show(surround.Codec) != "ac3" || show(surround.Language) != "eng" ||
			surround.Default || show(surround.Channels) != "6" || surround.Playable || surround.PlayabilityReason == nil {
			t.Errorf("AudioTracks[1] = %+v, want the unplayable AC-3 track at index 2 with a reason", surround)
		}
		// German is "deu" above and "ger" here: ISO 639-2 has a /T and a /B code
		// for it, and the probe keeps whichever the file carries rather than unifying.
		if subs.Index != 3 || show(subs.Codec) != "mov_text" || show(subs.Language) != "ger" ||
			show(subs.Title) != "Forced" || subs.Default || !subs.Forced || subs.WebVTTName != nil {
			t.Errorf("SubtitleTracks[0] = %+v, want the forced German mov_text track at index 3", subs)
		}
	})

	t.Run("an untouched file keeps its tracks, and a changed one that lost its subtitle retires it", func(t *testing.T) {
		// Attributes checked: both lists after each scan.
		fake.printsDocumentFor(t, "Casablanca.mp4",
			probeJSON(mp4Format(defaultDuration), h264Stream, germanAACStream, surroundAC3Stream))
		scanCompleted(t, s)
		untouched := fileOfOnlyMovie(t, db, roots[0].ID)
		if !reflect.DeepEqual(untouched.AudioTracks, stored.AudioTracks) ||
			!reflect.DeepEqual(untouched.SubtitleTracks, stored.SubtitleTracks) {
			t.Errorf("a rescan of an untouched file changed its tracks: %+v / %+v",
				untouched.AudioTracks, untouched.SubtitleTracks)
		}

		// Change detection is size + mtime, so a new mtime is what makes the next
		// scan re-probe the file and read the fake's new document.
		moved := time.Now().Add(time.Hour)
		if err := os.Chtimes(filepath.Join(films, "Casablanca.mp4"), moved, moved); err != nil {
			t.Fatalf("moving the file's mtime: %v", err)
		}
		scanCompleted(t, s)
		changed := fileOfOnlyMovie(t, db, roots[0].ID)
		if changed.SubtitleTracks != nil {
			t.Errorf("after the re-probe, SubtitleTracks = %+v, want nil", changed.SubtitleTracks)
		}
		if !reflect.DeepEqual(changed.AudioTracks, stored.AudioTracks) {
			t.Errorf("after the re-probe, AudioTracks = %+v, want them unchanged", changed.AudioTracks)
		}
	})
}

// TestFullScanFillsTracks covers scenario 4. See the file header.
func TestFullScanFillsTracks(t *testing.T) {
	// Attributes checked: both lists after an ordinary scan and after a full
	// one.
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)
	films := writeTree(t, "Casablanca.mp4")
	fake.printsDocumentFor(t, "Casablanca.mp4", probeJSON(mp4Format(defaultDuration), h264Stream))
	roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
	s := newScanner(t, db, fake)
	scanCompleted(t, s)

	fake.printsDocumentFor(t, "Casablanca.mp4", trackedDocument())
	scanCompleted(t, s)
	if before := fileOfOnlyMovie(t, db, roots[0].ID); before.AudioTracks != nil || before.SubtitleTracks != nil {
		t.Fatalf("an ordinary rescan re-probed an untouched file: %+v / %+v", before.AudioTracks, before.SubtitleTracks)
	}

	if status := runScan(t, s, scanner.Request{Full: true}); status.State != scanner.StateCompleted {
		t.Fatalf("full scan Status.State = %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
	}
	after := fileOfOnlyMovie(t, db, roots[0].ID)
	if len(after.AudioTracks) != 2 || len(after.SubtitleTracks) != 1 {
		t.Errorf("after a full scan, %d audio and %d subtitle tracks are stored, want 2 and 1",
			len(after.AudioTracks), len(after.SubtitleTracks))
	}
}
