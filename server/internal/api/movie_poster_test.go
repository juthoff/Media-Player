// Tests for the portrait picture internal/api's listMovies and getMovie put on
// a film: `posterImageId`, the 2:3 portrait a scan composes from the film's
// poster file and stores as library.Movie.PosterID (#109, ADR 0047). `imageId`
// stays the film's own frame either way.
//
// Every scenario seeds a fresh, migrated SQLite index through the repository
// the scanner writes with, and asserts on the keys of the decoded wire object,
// so that an absent key is checked rather than read as an empty string. Each
// image id is minted the way a scan mints one, and the frame and the poster
// are distinct, so a failure says which of the two came back.
//
// TestMoviePosterImage, per row: the `posterImageId` and the `imageId` of the
// film's listMovies item and of its getMovie body, and that list and detail
// agree:
//  1. a film with a poster and a frame — `posterImageId` is the poster,
//     `imageId` the frame
//  2. a film with a frame and no poster — `posterImageId` absent, `imageId`
//     the frame (guard: passes today)
//  3. a film with a poster and no frame — `posterImageId` is the poster,
//     `imageId` absent: the poster never stands in for the frame
//  4. two films, one with a poster and one without, in one list — each film's
//     own `posterImageId`, so a listing that copied one row's poster onto the
//     next is caught
//
// Out of scope:
//   - Which file is a film's poster, and when a scan composes it: the
//     scanner's poster tests.
//   - getImage serving the portrait: image_test.go covers serving any cached
//     id, and storage's image_test.go that a film's poster_id is owned by its
//     root.
//   - Storage failing mid-request: catalog_test.go owns the 500 paths of both
//     operations, and the poster adds no read of its own.
package api_test

import (
	"net/http"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// listedMovie returns the listMovies item for one film, decoded, failing the
// test when the film is not in the list.
func listedMovie(t *testing.T, handler http.Handler, movieID string) map[string]any {
	t.Helper()

	rec := do(t, handler, http.MethodGet, "/api/v1/movies")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/movies = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	for _, raw := range arrayAt(t, decodeObject(t, rec), "items") {
		item, isObject := raw.(map[string]any)
		if !isObject {
			t.Fatalf("a listMovies item is %#v, want an object", raw)
		}
		if item["id"] == movieID {
			return item
		}
	}
	t.Fatalf("listMovies does not carry the film %q", movieID)
	return nil
}

// detailMovie returns the getMovie body for one film, decoded.
func detailMovie(t *testing.T, handler http.Handler, movieID string) map[string]any {
	t.Helper()

	rec := do(t, handler, http.MethodGet, "/api/v1/movies/"+movieID)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/movies/%s = %d, want %d (body: %s)", movieID, rec.Code, http.StatusOK, rec.Body.String())
	}
	return decodeObject(t, rec)
}

// assertMovieKey checks that listMovies and getMovie both serve want under key
// for the film, "" meaning the key is absent, and that the two agree.
func assertMovieKey(t *testing.T, handler http.Handler, movie library.Movie, key, want string) {
	t.Helper()

	listed := stringKeyOf(t, listedMovie(t, handler, movie.ID), key, "the listMovies item")
	detail := stringKeyOf(t, detailMovie(t, handler, movie.ID), key, "the getMovie body")
	if listed != want {
		t.Errorf("listMovies serves %q with %s %q, want %q (\"\" is no key at all)", movie.Title, key, listed, want)
	}
	if detail != want {
		t.Errorf("getMovie serves %q with %s %q, want %q (\"\" is no key at all)", movie.Title, key, detail, want)
	}
	if listed != detail {
		t.Errorf("listMovies serves %q with %s %q and getMovie with %q; the two must agree",
			movie.Title, key, listed, detail)
	}
}

// TestMoviePosterImage checks which portrait picture and which frame a film is
// served with (#109). See the file header for the scenario list.
func TestMoviePosterImage(t *testing.T) {
	t.Parallel()

	rows := []struct {
		// name is the scenario, as the file header lists it.
		name string
		// frame is whether the film row carries a frame (ImageID).
		frame bool
		// poster is whether the film row carries a portrait (PosterID).
		poster bool
	}{
		{name: "a film with a poster and a frame carries both", frame: true, poster: true},
		{name: "a film with a frame and no poster carries no posterImageId", frame: true},
		{name: "a film with a poster and no frame carries the poster and no imageId", poster: true},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			// Attributes checked: `posterImageId` and `imageId` of the
			// listMovies item and the getMovie body, and that they agree.
			t.Parallel()

			handler, db := newIndexedHandler(t)
			films := seedRoot(t, db, "Filme", library.TypeMovie)
			movie := library.Movie{Title: "Casablanca"}
			var wantFrame, wantPoster string
			if row.frame {
				wantFrame = mintedImageID(t)
				movie.ImageID = new(wantFrame)
			}
			if row.poster {
				wantPoster = mintedImageID(t)
				movie.PosterID = new(wantPoster)
			}
			stored := seedMovie(t, db, films, movie)

			assertMovieKey(t, handler, stored, posterKey, wantPoster)
			assertMovieKey(t, handler, stored, "imageId", wantFrame)
		})
	}

	t.Run("two films in one list each carry their own posterImageId", func(t *testing.T) {
		// Attributes checked: `posterImageId` of each film's listMovies item
		// and getMovie body.
		t.Parallel()

		handler, db := newIndexedHandler(t)
		films := seedRoot(t, db, "Filme", library.TypeMovie)
		poster := mintedImageID(t)
		postered := seedMovie(t, db, films, library.Movie{
			Title: "Casablanca", ImageID: new(mintedImageID(t)), PosterID: new(poster),
		})
		bare := seedMovie(t, db, films, library.Movie{Title: "Metropolis", ImageID: new(mintedImageID(t))})

		assertMovieKey(t, handler, postered, posterKey, poster)
		assertMovieKey(t, handler, bare, posterKey, "")
	})
}
