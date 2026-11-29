//go:build live

package spotify_test

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ujjwal313/boombrick/internal/spotify"
	"github.com/ujjwal313/boombrick/internal/store"
)

// Searches Spotify through the helper and the library, as the search screens
// do, then opens the first artist's page and an album found.
//
//	BOOMBRICK_SPOTIFY_HELPER=dist/desktop/bin/boombrick-spotify \
//	BOOMBRICK_SPOTIFY_DIR=<a data dir's spotify/> go test -tags live -run LiveSearch -v ./internal/spotify
func TestLiveSearch(t *testing.T) {
	path, dir := os.Getenv("BOOMBRICK_SPOTIFY_HELPER"), os.Getenv("BOOMBRICK_SPOTIFY_DIR")
	if path == "" || dir == "" {
		t.Skip("BOOMBRICK_SPOTIFY_HELPER and BOOMBRICK_SPOTIFY_DIR aren't set")
	}
	h := spotify.NewHelper(path, dir, slog.New(slog.NewTextHandler(os.Stderr, nil)), os.Stderr)
	defer h.Close()
	s, err := store.Open(filepath.Join(t.TempDir(), "boombrick.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	lib := spotify.NewLibrary(h, s.DB, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer lib.Close()

	found := func(q string) spotify.Results {
		t.Helper()
		start := time.Now()
		wait(t, 40*time.Second, "the answer for "+q, func() bool { _, have, _ := lib.Search(q); return have })
		r, _, err := lib.Search(q)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		t.Logf("%q: %d songs, %d albums, %d artists in %v", q, len(r.Tracks), len(r.Albums), len(r.Artists),
			time.Since(start).Round(time.Millisecond))
		return r
	}

	r := found("radiohead")
	if len(r.Tracks) < 10 || !slices.Contains(r.Tracks[0].Artists, "Radiohead") || len(r.Albums) == 0 {
		t.Fatalf("radiohead: %+v", r)
	}
	if len(r.Artists) == 0 || r.Artists[0].Name != "Radiohead" || r.Artists[0].Photo == "" {
		t.Fatalf("radiohead's artists: %+v", r.Artists)
	}
	if r := found("तुम ही हो"); len(r.Tracks) == 0 || !strings.Contains(r.Tracks[0].Title, "Tum Hi Ho") {
		t.Errorf("तुम ही हो: %+v", r.Tracks[:min(1, len(r.Tracks))])
	}

	uri := r.Artists[0].URI
	wait(t, 40*time.Second, "the artist's page", func() bool { _, have, _ := lib.Artist(uri); return have })
	pg, _, err := lib.Artist(uri)
	if err != nil || len(pg.Top) < 5 || len(pg.Albums) < 5 || len(pg.Singles) == 0 {
		t.Fatalf("artist: %d top songs, %d albums, %d singles, %v", len(pg.Top), len(pg.Albums), len(pg.Singles), err)
	}
	for i := 1; i < len(pg.Albums); i++ {
		if pg.Albums[i].Year > pg.Albums[i-1].Year {
			t.Fatalf("albums not newest first: %d after %d", pg.Albums[i].Year, pg.Albums[i-1].Year)
		}
	}
	t.Logf("%s: %q first of %d top songs; newest album %q (%d)", pg.Name, pg.Top[0].Title, len(pg.Top),
		pg.Albums[0].Name, pg.Albums[0].Year)

	a := r.Albums[0]
	wait(t, 30*time.Second, "the album's songs", func() bool { _, have, _ := lib.Tracks(a.URI); return have })
	if ts, _, err := lib.Tracks(a.URI); err != nil || len(ts) == 0 {
		t.Fatalf("album %s: %d songs, %v", a.Name, len(ts), err)
	}
}
