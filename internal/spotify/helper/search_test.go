package helper

import (
	"encoding/json"
	"reflect"
	"testing"

	librespot "github.com/devgianlu/go-librespot"
	connectpb "github.com/devgianlu/go-librespot/proto/spotify/connectstate"
	metadatapb "github.com/devgianlu/go-librespot/proto/spotify/metadata"
	"google.golang.org/protobuf/proto"

	"github.com/ujjwal313/boombrick/internal/spotify"
)

// searchAnswer is a search context as spclient resolves it, cut to four
// entries: an episode among the tracks, and the first track again.
const searchAnswer = `{"pages":[{"tracks":[{"uri":"spotify:track:7lQXS7U5oVVlIYNzSTyumy"},` +
	`{"uri":"spotify:track:70LcF31zb1H0PyJoS1Sx1r"},{"uri":"spotify:episode:512ojhOuo1ktJprKbVcKyQ"},` +
	`{"uri":"spotify:track:7lQXS7U5oVVlIYNzSTyumy"}]}],"uri":"spotify:search:drill+ep+radiohead",` +
	`"url":"context://spotify:search:drill+ep+radiohead"}`

// gid is a 16-byte ID ending in n.
func gid(n byte) []byte {
	g := make([]byte, 16)
	g[15] = n
	return g
}

func uriOf(typ librespot.SpotifyIdType, n byte) string {
	return librespot.SpotifyIdFromGid(typ, gid(n)).Uri()
}

func TestSearchURIs(t *testing.T) {
	got, err := searchURIs([]byte(searchAnswer))
	want := []string{"spotify:track:7lQXS7U5oVVlIYNzSTyumy", "spotify:track:70LcF31zb1H0PyJoS1Sx1r"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("uris %v, %v", got, err)
	}
	// Tracks named by GID count as their URIs, and a long answer stops at
	// searchMax.
	c := &connectpb.Context{Uri: "spotify:search:x", Pages: []*connectpb.ContextPage{{}, {}}}
	for i := range 25 {
		c.Pages[i%2].Tracks = append(c.Pages[i%2].Tracks, &connectpb.ContextTrack{Gid: gid(byte(i))})
	}
	body, _ := json.Marshal(c)
	got, err = searchURIs(body)
	if err != nil || len(got) != searchMax || got[0] != uriOf(librespot.SpotifyIdTypeTrack, 0) {
		t.Fatalf("%d uris, first %v, %v", len(got), got[:min(1, len(got))], err)
	}
	if _, err := searchURIs([]byte("<html>")); err == nil {
		t.Fatal("an answer that isn't JSON read as no songs")
	}
	for _, bad := range []string{`{"error":"x"}`, `null`, `{"pages":[{}],"uri":"spotify:user:x:collection"}`} {
		if _, err := searchURIs([]byte(bad)); err == nil {
			t.Errorf("%s read as an answer", bad)
		}
	}
	if got, err := searchURIs([]byte(`{"pages":[{}],"uri":"spotify:search:x"}`)); err != nil || len(got) != 0 {
		t.Errorf("no songs on a page: %v, %v", got, err)
	}
	// Pages that only point to their songs can't be read here.
	lazy, _ := json.Marshal(&connectpb.Context{Uri: "spotify:search:x", Pages: []*connectpb.ContextPage{{PageUrl: "hm://x"}}})
	if got, err := searchURIs(lazy); err == nil {
		t.Errorf("pages that only point to their songs read as no songs: %v", got)
	}
	// An empty page linking to a next one found nothing.
	paged, _ := json.Marshal(&connectpb.Context{Uri: "spotify:search:x", Pages: []*connectpb.ContextPage{{NextPageUrl: "hm://x?page=2"}}})
	if got, err := searchURIs(paged); err != nil || len(got) != 0 {
		t.Errorf("an empty page with a next page: %v, %v", got, err)
	}
}

// Songs found whose metadata all failed are an error, not an empty answer,
// which would be kept as "No songs found" for ten minutes.
func TestFoundWithoutMetadataFails(t *testing.T) {
	creep := uriOf(librespot.SpotifyIdTypeTrack, 20)
	if r, err := found([]string{creep}, map[string]*metadatapb.Track{}); err == nil {
		t.Fatalf("no metadata read as an answer: %+v", r)
	}
	if r, err := found(nil, nil); err != nil || len(r.Tracks) != 0 {
		t.Fatalf("no songs: %+v, %v", r, err)
	}
}

// An artist's photo comes from their portrait group, or else their portrait,
// in search answers as on their page.
func TestArtistPhoto(t *testing.T) {
	img := []*metadatapb.Image{{FileId: []byte{7}, Size: metadatapb.Image_LARGE.Enum()}}
	if got := artistPhoto(&metadatapb.Artist{Portrait: img}); got != imageURL+"07" {
		t.Fatalf("portrait only: %q", got)
	}
	if got := artistPhoto(&metadatapb.Artist{PortraitGroup: &metadatapb.ImageGroup{Image: img}}); got != imageURL+"07" {
		t.Fatalf("portrait group: %q", got)
	}
	if got := artistPhoto(&metadatapb.Artist{}); got != "" {
		t.Fatalf("no photo: %q", got)
	}
}

// album is an album's metadata as it comes inside a track's, or on its own.
func album(n byte, name string, typ metadatapb.Album_Type, year int32, artists ...string) *metadatapb.Album {
	a := &metadatapb.Album{Gid: gid(n), Name: proto.String(name), Type: typ.Enum(), Date: &metadatapb.Date{Year: proto.Int32(year)},
		CoverGroup: &metadatapb.ImageGroup{Image: []*metadatapb.Image{{FileId: []byte{n}, Size: metadatapb.Image_LARGE.Enum()}}}}
	for _, ar := range artists {
		a.Artist = append(a.Artist, &metadatapb.Artist{Name: proto.String(ar)})
	}
	return a
}

func artist(n byte, name string) *metadatapb.Artist {
	return &metadatapb.Artist{Gid: gid(n), Name: proto.String(name)}
}

// The songs come in Spotify's order; their albums and artists follow, each
// once, in the order they first appear.
func TestFoundCollectsAlbumsAndArtists(t *testing.T) {
	honey := album(1, "Pablo Honey", metadatapb.Album_ALBUM, 1993, "Radiohead")
	drill := album(2, "Drill EP", metadatapb.Album_EP, 1992, "Radiohead")
	rh, dido := artist(10, "Radiohead"), artist(11, "Dido")
	creep, you, prove := uriOf(librespot.SpotifyIdTypeTrack, 20), uriOf(librespot.SpotifyIdTypeTrack, 21), uriOf(librespot.SpotifyIdTypeTrack, 22)
	meta := map[string]*metadatapb.Track{
		creep: {Name: proto.String("Creep"), Duration: proto.Int32(238640), Album: honey, Artist: []*metadatapb.Artist{rh}},
		prove: {Name: proto.String("Prove Yourself"), Album: drill, Artist: []*metadatapb.Artist{rh, dido}},
		you:   {Name: proto.String("You"), Album: honey, Artist: []*metadatapb.Artist{rh}},
	}
	missing := uriOf(librespot.SpotifyIdTypeTrack, 23) // its metadata didn't come
	r, err := found([]string{creep, missing, prove, you}, meta)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, tr := range r.Tracks {
		titles = append(titles, tr.Title)
	}
	if !reflect.DeepEqual(titles, []string{"Creep", "Prove Yourself", "You"}) || r.Tracks[0].Duration != 238640 {
		t.Fatalf("songs %v", r.Tracks)
	}
	wantAlbums := []spotify.Album{
		{URI: uriOf(librespot.SpotifyIdTypeAlbum, 1), Name: "Pablo Honey", Artist: "Radiohead", Year: 1993, Type: "Album", Cover: imageURL + "01"},
		{URI: uriOf(librespot.SpotifyIdTypeAlbum, 2), Name: "Drill EP", Artist: "Radiohead", Year: 1992, Type: "EP", Cover: imageURL + "02"},
	}
	if !reflect.DeepEqual(r.Albums, wantAlbums) {
		t.Fatalf("albums\n got %+v\nwant %+v", r.Albums, wantAlbums)
	}
	wantArtists := []spotify.Artist{{URI: uriOf(librespot.SpotifyIdTypeArtist, 10), Name: "Radiohead"},
		{URI: uriOf(librespot.SpotifyIdTypeArtist, 11), Name: "Dido"}}
	if !reflect.DeepEqual(r.Artists, wantArtists) {
		t.Fatalf("artists %+v", r.Artists)
	}
}

func TestAlbumTypes(t *testing.T) {
	for typ, want := range map[metadatapb.Album_Type]string{metadatapb.Album_ALBUM: "Album", metadatapb.Album_SINGLE: "Single",
		metadatapb.Album_EP: "EP", metadatapb.Album_COMPILATION: "Compilation", metadatapb.Album_PODCAST: "Album"} {
		if got := albumType(typ); got != want {
			t.Errorf("%v is %q, want %q", typ, got, want)
		}
	}
}

// An artist's page lists the top songs of the account's country, or else of
// the first listed, and their releases newest first.
func TestArtistPage(t *testing.T) {
	a := &metadatapb.Artist{Name: proto.String("Radiohead"),
		PortraitGroup: &metadatapb.ImageGroup{Image: []*metadatapb.Image{{FileId: []byte{0xab}, Size: metadatapb.Image_DEFAULT.Enum()}}},
		TopTrack: []*metadatapb.TopTracks{
			{Country: proto.String("US"), Track: []*metadatapb.Track{{Gid: gid(30)}}},
			{Country: proto.String("IN"), Track: []*metadatapb.Track{{Gid: gid(31)}, {Gid: gid(32)}}},
		},
		// Each group is one release, its editions after the first.
		AlbumGroup: []*metadatapb.AlbumGroup{
			{Album: []*metadatapb.Album{{Gid: gid(1)}, {Gid: gid(9)}}},
			{Album: []*metadatapb.Album{{Gid: gid(2)}}},
			{Album: []*metadatapb.Album{{Gid: gid(3)}}},
		},
		SingleGroup: []*metadatapb.AlbumGroup{{Album: []*metadatapb.Album{{Gid: gid(4)}}}},
	}
	if got := topTracks(a, "IN"); !reflect.DeepEqual(got, []string{uriOf(librespot.SpotifyIdTypeTrack, 31), uriOf(librespot.SpotifyIdTypeTrack, 32)}) {
		t.Fatalf("top in IN %v", got)
	}
	if got := topTracks(a, "SE"); !reflect.DeepEqual(got, []string{uriOf(librespot.SpotifyIdTypeTrack, 30)}) {
		t.Fatalf("top where none are listed %v", got)
	}
	albums, singles := releaseURIs(a.GetAlbumGroup()), releaseURIs(a.GetSingleGroup())
	if len(albums) != 3 || albums[0] != uriOf(librespot.SpotifyIdTypeAlbum, 1) {
		t.Fatalf("albums %v", albums)
	}
	top := topTracks(a, "IN")
	tracks := map[string]*metadatapb.Track{top[0]: {Name: proto.String("Creep")}} // the second's didn't come
	rels := map[string]*metadatapb.Album{
		albums[0]:  album(1, "Pablo Honey", metadatapb.Album_ALBUM, 1993),
		albums[1]:  album(2, "Hail to the Thief (Live Recordings 2003-2009)", metadatapb.Album_ALBUM, 2025),
		singles[0]: album(4, "Drill EP", metadatapb.Album_EP, 1992),
		// albums[2]'s didn't come
	}
	pg := artistPage("spotify:artist:4Z8W4fKeB5YxbusRsdQVPb", a, top, tracks, albums, singles, rels)
	if pg.Name != "Radiohead" || pg.Photo != imageURL+"ab" || len(pg.Top) != 1 || pg.Top[0].Title != "Creep" {
		t.Fatalf("page %+v", pg)
	}
	if len(pg.Albums) != 2 || pg.Albums[0].Year != 2025 || pg.Albums[1].Name != "Pablo Honey" {
		t.Fatalf("albums not newest first: %+v", pg.Albums)
	}
	if len(pg.Singles) != 1 || pg.Singles[0].Type != "EP" {
		t.Fatalf("singles %+v", pg.Singles)
	}
}

// An artist with more releases than releasesMax lists the newest only, as
// Spotify lists them newest first.
func TestReleasesAreCapped(t *testing.T) {
	var gs []*metadatapb.AlbumGroup
	for i := range releasesMax + 10 {
		gs = append(gs, &metadatapb.AlbumGroup{Album: []*metadatapb.Album{{Gid: gid(byte(i))}}})
	}
	if got := releaseURIs(gs); len(got) != releasesMax || got[0] != uriOf(librespot.SpotifyIdTypeAlbum, 0) {
		t.Fatalf("%d releases", len(got))
	}
}
