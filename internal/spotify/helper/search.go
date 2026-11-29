package helper

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	librespot "github.com/devgianlu/go-librespot"
	connectpb "github.com/devgianlu/go-librespot/proto/spotify/connectstate"
	extmetadatapb "github.com/devgianlu/go-librespot/proto/spotify/extendedmetadata"
	metadatapb "github.com/devgianlu/go-librespot/proto/spotify/metadata"
	"github.com/devgianlu/go-librespot/spclient"
	"google.golang.org/protobuf/proto"

	"github.com/ujjwal313/boombrick/internal/spotify"
)

const (
	// searchMax is how many songs a search answers: the one page Spotify
	// gives.
	searchMax = 20
	// topMax is how many of an artist's most played songs are listed, and
	// releasesMax how many of their albums, and of their singles.
	topMax      = 10
	releasesMax = 50
	// searchWait is how long a refused search, or a refused metadata batch,
	// waits when Spotify doesn't say.
	searchWait = 30 * time.Second
	// photoWait is how long the artists' photos get; the songs don't wait
	// longer for them.
	photoWait = 3 * time.Second
)

// Search finds songs matching q, and the albums and artists of those songs.
// It resolves the context spotify:search:<q>, as a Connect client playing a
// search would; go-librespot's resolver refuses search contexts before
// asking, so the request is made here.
func (s *Librespot) Search(ctx context.Context, q string) (spotify.Results, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return spotify.Results{}, nil
	}
	sess, err := s.ready(ctx)
	if err != nil {
		return spotify.Results{}, err
	}
	sp := sess.Spclient()
	uris, err := searchTracks(ctx, sp, q)
	if err != nil {
		return spotify.Results{}, err
	}
	meta, err := metadata[metadatapb.Track](ctx, sp, uris, extmetadatapb.ExtensionKind_TRACK_V4)
	if err != nil {
		return spotify.Results{}, classify(err)
	}
	r, err := found(uris, meta)
	if err != nil {
		return spotify.Results{}, err
	}
	// The photos tell the artists apart, but the songs are what was asked
	// for: without the photos the answer stands.
	ids := make([]string, len(r.Artists))
	for i, a := range r.Artists {
		ids[i] = a.URI
	}
	pctx, cancel := context.WithTimeout(ctx, photoWait)
	defer cancel()
	photos, err := metadata[metadatapb.Artist](pctx, sp, ids, extmetadatapb.ExtensionKind_ARTIST_V4)
	if err != nil && ctx.Err() == nil {
		s.log.Info("search: artists' photos", "err", err)
	}
	for i, a := range r.Artists {
		if m := photos[a.URI]; m != nil {
			r.Artists[i].Photo = artistPhoto(m)
		}
	}
	return r, nil
}

// searchTracks asks spclient to resolve the search context for q, and
// returns the URIs of the tracks it gives.
func searchTracks(ctx context.Context, sp *spclient.Spclient, q string) ([]string, error) {
	resp, err := sp.RequestOnce(ctx, http.MethodGet, "/context-resolve/v1/spotify:search:"+url.QueryEscape(q), nil, nil, nil)
	if err != nil {
		return nil, classify(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, classify(err)
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		wait := searchWait
		if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && n > 0 {
			wait = time.Duration(n) * time.Second
		}
		return nil, &spotify.Throttled{Wait: wait}
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("search: context resolve answered %s", resp.Status)
	}
	return searchURIs(body)
}

// searchURIs reads a resolved search context: the URIs of the tracks on its
// pages, Spotify's best first, each once, up to searchMax.
func searchURIs(body []byte) ([]string, error) {
	var c connectpb.Context
	if err := json.Unmarshal(body, &c); err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	// An answer in another shape (an error body, null) is not an empty search.
	if len(c.GetPages()) == 0 || !strings.HasPrefix(c.GetUri(), "spotify:search:") {
		return nil, fmt.Errorf("search: unexpected answer")
	}
	var uris []string
	for _, p := range c.GetPages() {
		for _, t := range p.GetTracks() {
			if u := trackURI(librespot.SpotifyIdTypeTrack, t); u != "" && !slices.Contains(uris, u) {
				uris = append(uris, u)
			}
			if len(uris) == searchMax {
				return uris, nil
			}
		}
	}
	// A page whose songs are kept elsewhere is an answer this can't read, not
	// a search that found nothing. An empty page that only links to a next
	// one is an empty search.
	if len(uris) == 0 {
		for _, p := range c.GetPages() {
			if p.GetPageUrl() != "" {
				return nil, fmt.Errorf("search: unexpected answer")
			}
		}
	}
	return uris, nil
}

// found is a search's answer made from its tracks' metadata: the songs in
// Spotify's order, then their albums and their artists, each once, in the
// order they first appear among the songs. Songs found without any metadata
// that could be read are an error, not an empty answer.
func found(uris []string, meta map[string]*metadatapb.Track) (spotify.Results, error) {
	var r spotify.Results
	seen := map[string]bool{}
	for _, u := range uris {
		t := meta[u]
		if t == nil {
			continue
		}
		r.Tracks = append(r.Tracks, track(strings.TrimPrefix(u, "spotify:track:"), t))
		if a := t.GetAlbum(); len(a.GetGid()) == 16 {
			uri := librespot.SpotifyIdFromGid(librespot.SpotifyIdTypeAlbum, a.GetGid()).Uri()
			if !seen[uri] {
				seen[uri] = true
				r.Albums = append(r.Albums, release(uri, a))
			}
		}
		for _, a := range t.GetArtist() {
			if len(a.GetGid()) != 16 {
				continue
			}
			uri := librespot.SpotifyIdFromGid(librespot.SpotifyIdTypeArtist, a.GetGid()).Uri()
			if !seen[uri] {
				seen[uri] = true
				r.Artists = append(r.Artists, spotify.Artist{URI: uri, Name: a.GetName()})
			}
		}
	}
	if len(uris) > 0 && len(r.Tracks) == 0 {
		return spotify.Results{}, fmt.Errorf("search: no metadata for the %d songs found", len(uris))
	}
	return r, nil
}

// release is an album's metadata as a search or an artist's page lists it.
func release(uri string, a *metadatapb.Album) spotify.Album {
	out := spotify.Album{URI: uri, Name: a.GetName(), Year: int(a.GetDate().GetYear()), Type: albumType(a.GetType()),
		Cover: cover(a.GetCoverGroup().GetImage())}
	if out.Cover == "" {
		out.Cover = cover(a.GetCover())
	}
	names := make([]string, 0, len(a.GetArtist()))
	for _, ar := range a.GetArtist() {
		names = append(names, ar.GetName())
	}
	out.Artist = strings.Join(names, ", ")
	return out
}

// albumType names an album's type as the screens show it.
func albumType(t metadatapb.Album_Type) string {
	switch t {
	case metadatapb.Album_SINGLE:
		return "Single"
	case metadatapb.Album_EP:
		return "EP"
	case metadatapb.Album_COMPILATION:
		return "Compilation"
	}
	return "Album"
}

// Artist is the page of the artist at uri: their name and photo, their most
// played songs where the account is, and their albums and singles, newest
// first. It reads the artist's metadata, not their context, which lists
// every song they have and takes seconds to read.
func (s *Librespot) Artist(ctx context.Context, uri string) (spotify.ArtistPage, error) {
	if !strings.HasPrefix(uri, "spotify:artist:") {
		return spotify.ArtistPage{}, fmt.Errorf("%w: not an artist: %q", spotify.ErrUnavailable, uri)
	}
	sess, err := s.ready(ctx)
	if err != nil {
		return spotify.ArtistPage{}, err
	}
	sp := sess.Spclient()
	as, err := metadata[metadatapb.Artist](ctx, sp, []string{uri}, extmetadatapb.ExtensionKind_ARTIST_V4)
	if err != nil {
		return spotify.ArtistPage{}, classify(err)
	}
	a := as[uri]
	if a == nil {
		return spotify.ArtistPage{}, fmt.Errorf("%w: no artist %s", spotify.ErrUnavailable, uri)
	}
	s.mu.Lock()
	country := s.country
	s.mu.Unlock()
	top := topTracks(a, country)
	albums, singles := releaseURIs(a.GetAlbumGroup()), releaseURIs(a.GetSingleGroup())
	tracks, err := metadata[metadatapb.Track](ctx, sp, top, extmetadatapb.ExtensionKind_TRACK_V4)
	if err != nil {
		return spotify.ArtistPage{}, classify(err)
	}
	rels, err := metadata[metadatapb.Album](ctx, sp, slices.Concat(albums, singles), extmetadatapb.ExtensionKind_ALBUM_V4)
	if err != nil {
		return spotify.ArtistPage{}, classify(err)
	}
	return artistPage(uri, a, top, tracks, albums, singles, rels), nil
}

// artistPage makes an artist's page from their metadata, their top songs'
// and their releases'.
func artistPage(uri string, a *metadatapb.Artist, top []string, tracks map[string]*metadatapb.Track,
	albums, singles []string, rels map[string]*metadatapb.Album) spotify.ArtistPage {
	pg := spotify.ArtistPage{Artist: spotify.Artist{URI: uri, Name: a.GetName(), Photo: artistPhoto(a)}}
	for _, u := range top {
		if t := tracks[u]; t != nil {
			pg.Top = append(pg.Top, track(strings.TrimPrefix(u, "spotify:track:"), t))
		}
	}
	pg.Albums, pg.Singles = newest(albums, rels), newest(singles, rels)
	return pg
}

// artistPhoto is an artist's photo: from their portrait group, or else their
// portrait.
func artistPhoto(a *metadatapb.Artist) string {
	if p := cover(a.GetPortraitGroup().GetImage()); p != "" {
		return p
	}
	return cover(a.GetPortrait())
}

// topTracks are the URIs of an artist's most played songs in country, or in
// the first country listed when country isn't, up to topMax.
func topTracks(a *metadatapb.Artist, country string) []string {
	groups := a.GetTopTrack()
	if len(groups) == 0 {
		return nil
	}
	g := groups[0]
	for _, tg := range groups {
		if tg.GetCountry() == country {
			g = tg
			break
		}
	}
	var uris []string
	for _, t := range g.GetTrack() {
		if len(t.GetGid()) == 16 {
			uris = append(uris, librespot.SpotifyIdFromGid(librespot.SpotifyIdTypeTrack, t.GetGid()).Uri())
		}
		if len(uris) == topMax {
			break
		}
	}
	return uris
}

// releaseURIs are the URIs of the releases in groups, one per group, the
// first of its editions, up to releasesMax. Spotify lists the newest first.
func releaseURIs(groups []*metadatapb.AlbumGroup) []string {
	var uris []string
	for _, g := range groups {
		if as := g.GetAlbum(); len(as) > 0 && len(as[0].GetGid()) == 16 {
			uris = append(uris, librespot.SpotifyIdFromGid(librespot.SpotifyIdTypeAlbum, as[0].GetGid()).Uri())
		}
		if len(uris) == releasesMax {
			break
		}
	}
	return uris
}

// newest lists the releases at uris whose metadata came, newest first;
// those of the same date keep their order.
func newest(uris []string, rels map[string]*metadatapb.Album) []spotify.Album {
	type dated struct {
		a    spotify.Album
		date int
	}
	var ds []dated
	for _, u := range uris {
		if m := rels[u]; m != nil {
			d := m.GetDate()
			ds = append(ds, dated{release(u, m), int(d.GetYear())*10000 + int(d.GetMonth())*100 + int(d.GetDay())})
		}
	}
	slices.SortStableFunc(ds, func(x, y dated) int { return cmp.Compare(y.date, x.date) })
	out := make([]spotify.Album, len(ds))
	for i, d := range ds {
		out[i] = d.a
	}
	return out
}

// metadata asks for kind's metadata of uris, metaBatch at a time, and
// returns each answer that came, unpacked, by URI.
func metadata[T any, P interface {
	*T
	proto.Message
}](ctx context.Context, sp *spclient.Spclient, uris []string, kind extmetadatapb.ExtensionKind) (map[string]P, error) {
	out := make(map[string]P, len(uris))
	for batch := range slices.Chunk(uris, metaBatch) {
		req := &extmetadatapb.BatchedEntityRequest{}
		for _, u := range batch {
			req.EntityRequest = append(req.EntityRequest, &extmetadatapb.EntityRequest{
				EntityUri: u,
				Query:     []*extmetadatapb.ExtensionQuery{{ExtensionKind: kind}},
			})
		}
		resp, err := sp.ExtendedMetadata(ctx, req)
		if status := (*librespot.HTTPStatusError)(nil); errors.As(err, &status) && status.StatusCode == http.StatusTooManyRequests {
			return nil, &spotify.Throttled{Wait: searchWait} // it says nothing of how long
		}
		if err != nil {
			return nil, err
		}
		for _, item := range resp.GetExtendedMetadata() {
			for _, d := range item.GetExtensionData() {
				if d.GetHeader().GetStatusCode() != 200 || d.GetExtensionData() == nil {
					continue
				}
				m := P(new(T))
				if d.GetExtensionData().UnmarshalTo(m) == nil {
					out[d.GetEntityUri()] = m
				}
			}
		}
	}
	return out, nil
}
