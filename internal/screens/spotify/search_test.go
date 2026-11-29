package spotify

import (
	"image"
	"slices"
	"strconv"
	"testing"

	"github.com/ujjwal313/boombrick/internal/fixture"
	"github.com/ujjwal313/boombrick/internal/platform/input"
	"github.com/ujjwal313/boombrick/internal/screens"
	"github.com/ujjwal313/boombrick/internal/spotify"
	"github.com/ujjwal313/boombrick/internal/theme"
	"github.com/ujjwal313/boombrick/internal/ui/anim"
	"github.com/ujjwal313/boombrick/internal/ui/uitest"
	"github.com/ujjwal313/boombrick/internal/ui/widgets"
)

var (
	honey   = spotify.Album{URI: "spotify:album:3gBVdu4a1MMJVMy6vwPEb8", Name: "Pablo Honey", Artist: "Radiohead", Year: 1993, Type: "Album", Cover: cover + "ph"}
	drill   = spotify.Album{URI: "spotify:album:2EUUCdjvEujOc0E3X6yAEr", Name: "Drill EP", Artist: "Radiohead", Year: 1992, Type: "EP", Cover: cover + "dr"}
	kidA    = spotify.Album{URI: "spotify:album:6GjwtEZcfenmOf6l18N7T7", Name: "Kid A", Artist: "Radiohead", Year: 2000, Type: "Album", Cover: cover + "ka"}
	rh      = spotify.Artist{URI: "spotify:artist:4Z8W4fKeB5YxbusRsdQVPb", Name: "Radiohead", Photo: cover + "rh"}
	monkeys = spotify.Artist{URI: "spotify:artist:7Ln80lUS6He07XvHI8qqHH", Name: "Arctic Monkeys"}
	songsRH = []spotify.Track{
		{ID: "70LcF31zb1H0PyJoS1Sx1r", Title: "Creep", Artists: []string{"Radiohead"}, Album: "Pablo Honey", Duration: 238640, Cover: cover + "ph"},
		{ID: "2fuYa3Lx06QQJAm0MjztKr", Title: "Let Down", Artists: []string{"Radiohead"}, Album: "OK Computer", Duration: 299000, Cover: cover + "ok"},
		{ID: "10nyNJ6zNy2YVYLrcwLccB", Title: "No Surprises", Artists: []string{"Radiohead"}, Album: "OK Computer", Duration: 229000, Cover: cover + "ok"},
		{ID: "73CKjW3vsUXRpy3NnX4H7F", Title: "Fake Plastic Trees", Artists: []string{"Radiohead"}, Album: "The Bends", Duration: 290000, Cover: cover + "tb"},
		{ID: "0z1o5L7HJx562xZSATcIpY", Title: "Exit Music (For A Film)", Artists: []string{"Radiohead"}, Album: "OK Computer", Duration: 264000, Cover: cover + "ok"},
		{ID: "6N6oVGA9zBx1rYSJdNm7jd", Title: "Everything In Its Right Place", Artists: []string{"Radiohead"}, Album: "Kid A", Duration: 251000, Cover: cover + "ka"},
	}
	foundRH = spotify.Results{Tracks: songsRH, Albums: []spotify.Album{honey, kidA}, Artists: []spotify.Artist{rh, monkeys}}
	pageRH  = spotify.ArtistPage{Artist: rh, Top: songsRH, Albums: []spotify.Album{kidA, honey}, Singles: []spotify.Album{drill}}
)

func searching() *fakeSource {
	src := signedIn()
	src.results = map[string]spotify.Results{"radiohead": foundRH}
	src.pages = map[string]spotify.ArtistPage{rh.URI: pageRH}
	src.tracks[honey.URI] = songsRH[:1]
	return src
}

// X on the library opens search; the hints say so.
func TestTabXOpensSearch(t *testing.T) {
	nav := &fakeNav{}
	tab := NewTab(&Env{Nav: nav, Src: signedIn(), Player: &fakePlayer{}})
	render(t, tab)
	if !slices.Contains(libraryHints, searchHint) || !slices.Contains(importHints, searchHint) {
		t.Fatal("the library's hints don't offer X Search")
	}
	tab.Handle(press(input.X), t0)
	if len(nav.pushed) != 1 {
		t.Fatalf("X pushed %d pages", len(nav.pushed))
	}
	if _, ok := nav.pushed[0].(*Search); !ok {
		t.Fatalf("X opened %T", nav.pushed[0])
	}
}

// The top five songs come in beside the keyboard; A on one plays all the
// songs found from it, Y queues it, X imports it.
func TestSearchShowsTheTopSongs(t *testing.T) {
	nav, p := &fakeNav{}, &fakePlayer{}
	e, _, _ := importEnv(nav, searching())
	e.Player = p
	s := NewSearch(e)
	s.query = "radiohead"
	uitest.Golden(t, "spotify-search", render(t, s))
	if len(s.rows) != topResults || len(s.queue) != len(songsRH) {
		t.Fatalf("%d rows for %d songs", len(s.rows), len(s.queue))
	}
	s.Handle(press(input.Y), t0) // to the results
	s.Handle(press(input.Down), t0)
	s.Handle(press(input.A), t0)
	s.Handle(press(input.Y), t0)
	if !slices.Equal(p.played, []string{songsRH[1].ID + "@1"}) || len(p.queued) != 1 || p.queued[0][0] != songsRH[1].ID {
		t.Fatalf("played %v, queued %v", p.played, p.queued)
	}
	s.Handle(press(input.X), t0)
	if r, ok := nav.pushed[len(nav.pushed)-1].(*Review); !ok || r.pls[0].URI != "spotify:track:"+songsRH[1].ID {
		t.Fatalf("X opened %T", nav.pushed[len(nav.pushed)-1])
	}
	s.Handle(press(input.B), t0) // back to the keyboard
	s.Handle(press(input.Start), t0)
	if r, ok := nav.pushed[len(nav.pushed)-1].(*Results); !ok || r.query != "radiohead" {
		t.Fatalf("Start opened %T", nav.pushed[len(nav.pushed)-1])
	}
}

// A new answer under the keyboard puts Y on its first song, whatever row the
// last answer was left on; emptying the field drops the search waiting.
func TestSearchNewAnswerStartsAtTheTop(t *testing.T) {
	src := searching()
	src.results["abba"] = spotify.Results{Tracks: songsRH[:2]}
	s := NewSearch(&Env{Nav: &fakeNav{}, Src: src, Player: &fakePlayer{}})
	s.query = "radiohead"
	render(t, s)
	s.Handle(press(input.Y), t0)
	for range 3 {
		s.Handle(press(input.Down), t0)
	}
	s.Handle(press(input.B), t0) // back to the keyboard
	s.query = "abba"
	render(t, s)
	s.Handle(press(input.Y), t0)
	if f := s.list.Focus(); f != 0 {
		t.Fatalf("Y on a new answer landed on row %d", f)
	}
	s.Handle(press(input.B), t0)
	s.query = ""
	render(t, s)
	if got := src.searched[len(src.searched)-1]; got != "" {
		t.Fatalf("emptying the field last asked for %q, not the empty search that drops the waiting one", got)
	}
}

// Before anything is typed, while searching, after a failure and offline,
// the right column says so; B with nothing typed goes back to the tab.
func TestSearchStates(t *testing.T) {
	nav := &fakeNav{}
	src := searching()
	s := NewSearch(&Env{Nav: nav, Src: src, Player: &fakePlayer{}})
	nav.pushed = append(nav.pushed, s)
	render(t, s)
	if got := s.emptyText(); got != typeText {
		t.Fatalf("with nothing typed: %q", got)
	}
	s.query = "zzz"
	render(t, s)
	if got := s.emptyText(); got != "Searching…" {
		t.Fatalf("searching: %q", got)
	}
	src.findErr = spotify.ErrOffline
	src.version++
	render(t, s)
	if got := s.emptyText(); got != searchFailed {
		t.Fatalf("failed: %q", got)
	}
	s.query = ""
	s.Handle(press(input.B), t0)
	if len(nav.pushed) != 0 {
		t.Fatal("B with nothing typed didn't go back")
	}
}

// The results list the songs, albums and artists found under their filters;
// an album opens as a playlist's page does, an artist on their own page.
func TestResults(t *testing.T) {
	nav, p := &fakeNav{}, &fakePlayer{}
	r := newResults(&Env{Nav: nav, Src: searching(), Player: p}, "radiohead")
	uitest.Golden(t, "spotify-results", render(t, r))
	r.Handle(press(input.Down), t0)
	r.Handle(press(input.A), t0)
	if !slices.Equal(p.played, []string{songsRH[1].ID + "@1"}) {
		t.Fatalf("played %v", p.played)
	}
	r.Handle(press(input.R2), t0)
	uitest.Golden(t, "spotify-results-albums", render(t, r))
	r.Handle(press(input.A), t0)
	if pg, ok := nav.pushed[0].(*PlaylistPage); !ok || !pg.album || pg.pl.URI != honey.URI || pg.who != "Radiohead · 1993" {
		t.Fatalf("A on an album opened %+v", nav.pushed[0])
	}
	r.Handle(press(input.R2), t0)
	uitest.Golden(t, "spotify-results-artists", render(t, r))
	r.Handle(press(input.A), t0)
	if pg, ok := nav.pushed[1].(*ArtistPage); !ok || pg.a.URI != rh.URI {
		t.Fatalf("A on an artist opened %T", nav.pushed[1])
	}
	u, _ := uitest.NewContext(t, theme.DeviceW, theme.DeviceH)
	for f, h := range r.hintsBy {
		if w := widgets.HintsWidth(u, h); w > widgets.MaxHintsWidth {
			t.Errorf("filter %d's hints are %.1f wide", f, w)
		}
	}
}

// A search that failed says so, and X asks again.
func TestResultsRetry(t *testing.T) {
	src := searching()
	src.findErr = spotify.ErrOffline
	r := newResults(&Env{Nav: &fakeNav{}, Src: src, Player: &fakePlayer{}}, "nothing")
	render(t, r)
	if r.note() != searchFailed {
		t.Fatalf("says %q", r.note())
	}
	r.Handle(press(input.X), t0)
	if src.retries != 1 {
		t.Fatalf("%d retries", src.retries)
	}
}

// An album's page shows its artist and year, and X on its pills imports the
// whole album, as a playlist is imported.
func TestAlbumPageImportsTheAlbum(t *testing.T) {
	nav := &fakeNav{}
	e, _, _ := importEnv(nav, searching())
	pg := NewAlbumPage(e, honey)
	uitest.Golden(t, "spotify-album", render(t, pg))
	if pg.who != "Radiohead · 1993" {
		t.Fatalf("the album's line is %q", pg.who)
	}
	pg.Handle(press(input.X), t0)
	if r, ok := nav.pushed[0].(*Review); !ok || r.pls[0].URI != honey.URI || r.pls[0].Name != "Pablo Honey" {
		t.Fatalf("X opened %+v", nav.pushed[0])
	}
}

// The artist's page moves from the songs into the grid and back; A plays a
// song or opens a release.
func TestArtistPage(t *testing.T) {
	nav, p := &fakeNav{}, &fakePlayer{}
	pg := NewArtistPage(&Env{Nav: nav, Src: searching(), Player: p}, rh)
	uitest.Golden(t, "spotify-artist", render(t, pg))
	if len(pg.slots) != popularMax+3 {
		t.Fatalf("%d places for focus", len(pg.slots))
	}
	for range popularMax {
		pg.Handle(press(input.Down), t0)
	}
	if pg.slots[pg.focus].rel != 0 {
		t.Fatalf("five down from the first song, focus is on %+v", pg.slots[pg.focus])
	}
	pg.Handle(press(input.Right), t0)
	pg.Handle(press(input.A), t0)
	if a, ok := nav.pushed[0].(*PlaylistPage); !ok || a.pl.URI != honey.URI {
		t.Fatalf("A on the second album opened %+v", nav.pushed[0])
	}
	pg.Handle(press(input.Down), t0) // the singles' row
	if pg.slots[pg.focus].rel != 2 {
		t.Fatalf("down from the albums, focus is on %+v", pg.slots[pg.focus])
	}
	uitest.Golden(t, "spotify-artist-scrolled", render(t, pg))
	pg.Handle(press(input.Up), t0)
	pg.Handle(press(input.Up), t0)
	if pg.slots[pg.focus].song != popularMax-1 {
		t.Fatalf("up from the albums, focus is on %+v", pg.slots[pg.focus])
	}
	pg.Handle(press(input.A), t0)
	if !slices.Equal(p.played, []string{songsRH[popularMax-1].ID + "@4"}) {
		t.Fatalf("played %v", p.played)
	}
}

// albumsN is n albums by an artist, for pages with many releases.
func albumsN(n int) []spotify.Album {
	var out []spotify.Album
	for i := range n {
		a := honey
		a.URI += strconv.Itoa(i)
		a.Name = "Album " + strconv.Itoa(i+1)
		out = append(out, a)
	}
	return out
}

// An artist with no Popular songs starts on a card: the first row's captions
// stay clear of the hint bar, and moving along the row doesn't move the page.
func TestArtistPageWithoutSongs(t *testing.T) {
	src := searching()
	src.pages[monkeys.URI] = spotify.ArtistPage{Artist: monkeys, Albums: albumsN(6)}
	pg := NewArtistPage(&Env{Nav: &fakeNav{}, Src: src, Player: &fakePlayer{}}, monkeys)
	img := render(t, pg)
	uitest.Golden(t, "spotify-artist-nosongs", img)
	if pg.slots[0].song >= 0 || len(pg.slots) != 6 {
		t.Fatalf("slots %+v", pg.slots)
	}
	landed := pg.scroll.Target()
	b := pg.slots[0].box
	if bot := float64(screens.ContentTop) + float64(b.Y+b.H) - landed; bot > screens.ContentBot {
		t.Fatalf("the first card's caption ends at %v, under the hint bar at %v", bot, screens.ContentBot)
	}
	pg.Handle(press(input.Right), t0)
	pg.Handle(press(input.Left), t0)
	if got := pg.scroll.Target(); got != landed {
		t.Fatalf("scroll was %v on landing, %v after right and left", landed, got)
	}
	pg.Handle(press(input.Down), t0)
	pg.Handle(press(input.Up), t0)
	if got := pg.scroll.Target(); got != landed {
		t.Fatalf("scroll was %v on landing, %v after down and up", landed, got)
	}
	u, _ := uitest.NewContext(t, theme.DeviceW, theme.DeviceH)
	u.BeginFrame(t0.Add(anim.ArtFade))
	if n := testing.AllocsPerRun(20, func() { pg.Draw(u) }); n != 0 {
		t.Fatalf("%v allocations a frame", n)
	}
}

// Moving up onto a section's first row shows its heading.
func TestArtistPageUpShowsTheHeading(t *testing.T) {
	src := searching()
	src.pages[rh.URI] = spotify.ArtistPage{Artist: rh, Top: songsRH[:5], Albums: albumsN(7)}
	pg := NewArtistPage(&Env{Nav: &fakeNav{}, Src: src, Player: &fakePlayer{}}, rh)
	render(t, pg)
	for range 5 { // the last song, then the albums' first row
		pg.Handle(press(input.Down), t0)
	}
	pg.Handle(press(input.Down), t0) // a4, the second row
	if pg.slots[pg.focus].rel != 3 {
		t.Fatalf("focus is on %+v", pg.slots[pg.focus])
	}
	pg.Handle(press(input.Up), t0)
	if pg.slots[pg.focus].rel != 0 {
		t.Fatalf("up from a4, focus is on %+v", pg.slots[pg.focus])
	}
	var y float64
	for _, h := range pg.heads {
		if h.title == "Albums" {
			y = float64(h.y)
		}
	}
	if off := pg.scroll.Target(); y < off || y > off+pageViewH {
		t.Fatalf("the Albums heading is at %v with the page scrolled to %v", y, off)
	}
}

// A page that couldn't be had says why, and X asks again.
func TestArtistPageRetry(t *testing.T) {
	src := searching()
	src.findErr = spotify.ErrOffline
	pg := NewArtistPage(&Env{Nav: &fakeNav{}, Src: src, Player: &fakePlayer{}}, monkeys)
	render(t, pg)
	pg.Handle(press(input.X), t0)
	if src.retries != 1 {
		t.Fatalf("%d retries", src.retries)
	}
}

// renderOffline draws s as render does, with the device off Wi-Fi.
func renderOffline(t *testing.T, s screens.Screen) *image.NRGBA {
	t.Helper()
	u, off := uitest.NewContext(t, theme.DeviceW, theme.DeviceH)
	uitest.WithCovers(u)
	u.Accent = theme.Derive(35, 0.12)
	u.Status = fixture.Status()
	u.Status.Online = false
	u.BeginFrame(t0)
	s.Draw(u)
	u.BeginFrame(t0.Add(anim.ArtFade))
	s.Draw(u)
	return off.Image()
}

// Results already found stay listed offline: A plays, Y queues, X doesn't
// import. With nothing found, the screen says it needs Wi-Fi.
func TestResultsOffline(t *testing.T) {
	nav, p := &fakeNav{}, &fakePlayer{}
	e, _, _ := importEnv(nav, searching())
	e.Player = p
	r := newResults(e, "radiohead")
	render(t, r)
	online := true
	e.Online = func() bool { return online }
	online = false
	uitest.Golden(t, "spotify-results-offline", renderOffline(t, r))
	if !r.have || len(r.rows[songsFilter]) == 0 {
		t.Fatal("the results were lost offline")
	}
	for _, h := range r.hints() {
		if h == songImportHint {
			t.Fatal("offline results offer an import")
		}
	}
	r.Handle(press(input.Down), t0)
	r.Handle(press(input.A), t0)
	r.Handle(press(input.Y), t0)
	r.Handle(press(input.X), t0)
	if !slices.Equal(p.played, []string{songsRH[1].ID + "@1"}) || len(p.queued) != 1 || len(nav.pushed) != 0 {
		t.Fatalf("played %v, queued %v, pushed %d", p.played, p.queued, len(nav.pushed))
	}

	fresh := newResults(&Env{Nav: &fakeNav{}, Src: searching(), Player: &fakePlayer{}}, "radiohead")
	renderOffline(t, fresh)
	if fresh.have {
		t.Fatal("an answer appeared offline")
	}
	defer screens.SetDownloads(screens.DownloadsOn())
	screens.SetDownloads(true)
	if h := fresh.hints(); len(h) == 0 || h[0].Label != "Open Downloads" || !slices.Contains(h, editSearchHint) {
		t.Fatalf("offline, Downloads on: hints %v", h)
	}
	screens.SetDownloads(false)
	if h := fresh.hints(); !slices.Equal(h, []widgets.Hint{editSearchHint}) {
		t.Fatalf("offline, Downloads off: hints %v", h)
	}
}
