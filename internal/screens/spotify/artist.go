package spotify

import (
	"strconv"
	"time"

	"github.com/ujjwal313/boombrick/internal/platform/input"
	"github.com/ujjwal313/boombrick/internal/player"
	"github.com/ujjwal313/boombrick/internal/screens"
	"github.com/ujjwal313/boombrick/internal/spotify"
	"github.com/ujjwal313/boombrick/internal/theme"
	"github.com/ujjwal313/boombrick/internal/ui"
	"github.com/ujjwal313/boombrick/internal/ui/anim"
	"github.com/ujjwal313/boombrick/internal/ui/focus"
	"github.com/ujjwal313/boombrick/internal/ui/gfx"
	"github.com/ujjwal313/boombrick/internal/ui/text"
	"github.com/ujjwal313/boombrick/internal/ui/widgets"
)

// The artist's page scrolls as a whole: the photo and name, then the
// Popular songs, then the Albums and the Singles and EPs in the album grid.
const (
	photoSize  = 120
	sectionGap = 24 // above a section's heading
	popularMax = 5
	pageViewH  = screens.ContentBot - screens.ContentTop
)

// slot is a place focus can be on the artist's page: a song row or a
// release's card, where it sits on the page before scrolling.
type slot struct {
	box  gfx.Rect
	song int     // the song's index in top, or -1 for a release
	rel  int     // the release's index in rels, or -1 for a song
	top  float32 // the page position to keep in view above it: its section's heading on a section's first row
}

// heading is a section's heading on the page.
type heading struct {
	title string
	y     float32
}

// ArtistPage shows a Spotify artist found by a search: their photo and name,
// their most played songs, and their albums and singles. A plays a song or
// opens a release.
type ArtistPage struct {
	e      *Env
	a      spotify.Artist // the result it opened from
	have   bool
	err    error
	photo  widgets.ArtSpec
	tracks []spotify.Track // the Popular songs
	top    []player.Track  // the same, to play
	rows   []widgets.Row
	arts   []widgets.ArtSpec
	rels   []spotify.Album // albums, then singles and EPs
	albums int             // how many of rels are albums
	cards  []widgets.CardItem
	slots  []slot // top to bottom, left to right
	heads  []heading
	focus  int
	k      map[int]*anim.Value // the focus strength of the slots drawn so far, and the first
	scroll anim.Value
	laid   bool
	msg    widgets.Wrapped
	hints  [2][]widgets.Hint // on a song, without and with importing; made on the first frame

	version uint64
	asked   time.Time
}

// NewArtistPage opens artist a.
func NewArtistPage(e *Env, a spotify.Artist) *ArtistPage {
	pg := &ArtistPage{e: e, a: a, photo: art(a.Name, a.Photo), k: map[int]*anim.Value{}}
	pg.strength(0).Set(1)
	return pg
}

// load takes the page once it has come, asking as the other pages do.
func (pg *ArtistPage) load(now time.Time) {
	if pg.have {
		return
	}
	if v := pg.e.Src.Version(); v != pg.version || now.Sub(pg.asked) >= time.Second {
		pg.version, pg.asked = v, now
		page, have, err := pg.e.Src.Artist(pg.a.URI)
		pg.err = err
		if !have {
			return
		}
		pg.have = true
		if page.Photo != "" && pg.a.Photo == "" {
			pg.photo = art(pg.a.Name, page.Photo)
		}
		pg.tracks = page.Top[:min(len(page.Top), popularMax)]
		pg.top = Tracks(pg.tracks)
		pg.rows, pg.arts = songRows(pg.e, pg.tracks)
		pg.rels = append(append([]spotify.Album{}, page.Albums...), page.Singles...)
		pg.cards = make([]widgets.CardItem, len(pg.rels))
		for i, a := range pg.rels {
			pg.cards[i] = widgets.CardItem{Title: a.Name, Art: art(a.Name, a.Cover)}
			if a.Year > 0 {
				pg.cards[i].Subtitle = strconv.Itoa(a.Year)
			}
		}
		pg.albums = len(page.Albums)
	}
}

// layout places the headings, songs and cards on the page, once the page
// has come and the fonts can be measured.
func (pg *ArtistPage) layout(u *ui.Context) {
	pg.laid = true
	headH := u.LineHeight(text.Heading)
	y := float32(screens.Pad + photoSize)
	section := func(title string) {
		y += sectionGap
		pg.heads = append(pg.heads, heading{title, y})
		y += headH + screens.Pad
	}
	if len(pg.rows) > 0 {
		section("Popular")
		for i := range pg.rows {
			pg.slots = append(pg.slots, slot{box: gfx.Rect{X: screens.Side, Y: y, W: theme.ScreenW - 2*screens.Side,
				H: widgets.RowHeight}, song: i, rel: -1, top: y - screens.Pad})
			y += widgets.RowHeight
		}
	}
	cardH := widgets.CardHeight(u, screens.GridArt)
	grid := func(title string, from, to int) {
		if from == to {
			return
		}
		section(title)
		headY := pg.heads[len(pg.heads)-1].y
		for i := from; i < to; i++ {
			col := (i - from) % 3
			if col == 0 && i > from {
				y += cardH + screens.GridGapY
			}
			x := screens.GridX + float32(col)*(screens.GridArt+screens.GridGapX)
			above := y - screens.Pad
			if i < from+3 {
				above = headY - screens.Pad
			}
			pg.slots = append(pg.slots, slot{box: gfx.Rect{X: x, Y: y, W: screens.GridArt, H: cardH}, song: -1, rel: i, top: above})
		}
		y += cardH
	}
	grid("Albums", 0, pg.albums)
	grid("Singles and EPs", pg.albums, len(pg.rels))
	if len(pg.slots) > 0 && pg.slots[0].song < 0 {
		pg.scroll.Set(pg.target(0))
	}
}

// target is where the page scrolls to when focus moves onto slot i. The first
// song shows the header with it; any other slot on the first row keeps its
// bottom in view with as much of the header as fits; a release on a
// section's first row also brings the heading into view.
func (pg *ArtistPage) target(i int) float64 {
	s := pg.slots[i]
	bottom := float64(s.box.Y + s.box.H + screens.Pad)
	switch {
	case i == 0 && s.song >= 0:
		return 0
	case s.box.Y == pg.slots[0].box.Y:
		return max(0, bottom-pageViewH)
	}
	return focus.Scroll(pg.scroll.Target(), float64(s.top), bottom, pageViewH)
}

// Handle moves through the songs and the releases, plays a song or opens a
// release with A, queues a song with Y and imports it with X, or asks again
// for a page that couldn't be had.
func (pg *ArtistPage) Handle(ev input.Event, now time.Time) bool {
	if ev.Kind == input.Release {
		return false
	}
	pg.load(now)
	if !pg.have || len(pg.slots) == 0 {
		if ev.Kind == input.Press && ev.Button == input.X && !pg.have && pg.err != nil {
			pg.e.Src.Retry()
			pg.asked = time.Time{}
			return true
		}
		return false
	}
	s := pg.slots[pg.focus]
	if ev.Kind == input.Press {
		switch ev.Button {
		case input.A:
			if s.song >= 0 {
				return play(pg.e, pg.top, s.song)
			}
			pg.e.Nav.Push(NewAlbumPage(pg.e, pg.rels[s.rel]))
			return true
		case input.Y:
			return s.song >= 0 && enqueue(pg.e, pg.top[s.song])
		case input.X:
			return s.song >= 0 && importSong(pg.e, pg.tracks[s.song])
		}
	}
	next := pg.next(ev.Button)
	if next < 0 {
		return false
	}
	pg.strength(pg.focus).To(0, now, anim.Focus, anim.EaseOutCubic)
	pg.focus = next
	pg.strength(next).To(1, now, anim.Focus, anim.EaseOutCubic)
	pg.scroll.To(pg.target(next), now, anim.Focus, anim.EaseOutCubic)
	return true
}

// next is the slot b moves focus to, or -1: along a row of cards, or to the
// nearest row above or below, onto its card nearest across, or from a song
// onto the row's first.
func (pg *ArtistPage) next(b input.Button) int {
	cur := pg.slots[pg.focus]
	switch b {
	case input.Left:
		if pg.focus > 0 && pg.slots[pg.focus-1].box.Y == cur.box.Y {
			return pg.focus - 1
		}
	case input.Right:
		if pg.focus+1 < len(pg.slots) && pg.slots[pg.focus+1].box.Y == cur.box.Y {
			return pg.focus + 1
		}
	case input.Up, input.Down:
		row := float32(-1)
		for _, s := range pg.slots {
			if b == input.Down && s.box.Y > cur.box.Y && (row < 0 || s.box.Y < row) ||
				b == input.Up && s.box.Y < cur.box.Y && (row < 0 || s.box.Y > row) {
				row = s.box.Y
			}
		}
		cx := cur.box.X + cur.box.W/2
		if cur.song >= 0 {
			cx = 0
		}
		best := -1
		for i, s := range pg.slots {
			if s.box.Y == row && (best < 0 || dist(s.box, cx) < dist(pg.slots[best].box, cx)) {
				best = i
			}
		}
		return best
	}
	return -1
}

// dist is how far across box's centre is from x.
func dist(box gfx.Rect, x float32) float32 {
	d := box.X + box.W/2 - x
	if d < 0 {
		return -d
	}
	return d
}

func (pg *ArtistPage) strength(i int) *anim.Value {
	v, ok := pg.k[i]
	if !ok {
		v = &anim.Value{}
		pg.k[i] = v
	}
	return v
}

// Animating reports whether focus or the page is moving.
func (pg *ArtistPage) Animating(now time.Time) bool {
	if !pg.scroll.Done(now) {
		return true
	}
	for _, v := range pg.k {
		if !v.Done(now) {
			return true
		}
	}
	return false
}

// Draw renders the frame.
func (pg *ArtistPage) Draw(u *ui.Context) {
	pg.load(u.Now)
	if pg.have && !pg.laid {
		pg.layout(u)
	}
	if pg.hints[0] == nil {
		pg.hints[0] = fitHints(u, []widgets.Hint{playHint, queueHint, backHint, tabsHint})
		pg.hints[1] = fitHints(u, []widgets.Hint{playHint, queueHint, songImportHint, backHint, tabsHint})
	}
	widgets.DrawBackground(u, widgets.TabGround)
	off := float32(pg.scroll.At(u.Now))
	top := float32(screens.ContentTop) - off // the page's top on the screen
	u.PushClip(screens.Below(screens.ContentTop))
	pg.drawHeader(u, top)
	for _, h := range pg.heads {
		// A heading partly under the tab row is left out, as the header's
		// lines are.
		if y := top + h.y; y < screens.ContentBot && y >= screens.ContentTop {
			u.Text(h.title, text.Heading, screens.Side, y, theme.Paper)
		}
	}
	u.PopClip()
	switch {
	case len(pg.slots) > 0:
		pg.drawSlots(u, top)
	default:
		s := "Loading…"
		switch {
		case pg.have:
			s = "Nothing to show for this artist."
		case pg.err != nil:
			s = failText(pg.err)
		}
		y := float32(screens.ContentTop + screens.Pad + photoSize)
		screens.Message(u, &pg.msg, s, gfx.Rect{X: screens.Side, Y: y, W: theme.ScreenW - 2*screens.Side, H: screens.ContentBot - y})
	}
	widgets.StatusBar(u)
	widgets.Tabs(u, tab)
	widgets.HintBar(u, pg.barHints())
}

// drawHeader draws the photo, round, with the name over "Artist" beside it. A
// line of text partly under the tab row is left out, so no stray ascender or
// descender shows beneath it.
func (pg *ArtistPage) drawHeader(u *ui.Context, top float32) {
	y := top + screens.Pad
	if y+photoSize < screens.ContentTop {
		return
	}
	widgets.Art(u, pg.photo, photoSize, photoSize/2, gfx.Rect{X: screens.Side, Y: y, W: photoSize, H: photoSize})
	x := float32(screens.Side + photoSize + 24)
	w := theme.ScreenW - screens.Side - x
	th := u.LineHeight(text.Heading) + u.LineHeight(text.Meta)
	ty := y + (photoSize-th)/2
	if ty >= screens.ContentTop {
		u.Text(u.Fit(pg.a.Name, text.Heading, w), text.Heading, x, ty, theme.Paper)
	}
	if ty += u.LineHeight(text.Heading); ty >= screens.ContentTop {
		u.Text("Artist", text.Meta, x, ty, theme.Ink3)
	}
}

// drawSlots draws the songs and cards in view, the focused one last, so its
// ring and glow sit on top.
func (pg *ArtistPage) drawSlots(u *ui.Context, top float32) {
	playing := pg.e.Player.State().Track
	draw := func(i int) {
		s := pg.slots[i]
		box := s.box
		box.Y += top
		if box.Y > screens.ContentBot || box.Y+box.H < screens.ContentTop-screens.Pad {
			return
		}
		k := float32(pg.strength(i).At(u.Now))
		if s.song >= 0 {
			drawSong(u, pg.e, pg.rows[s.song], pg.tracks[s.song].ID, box, k, playing, screens.ContentTop)
			return
		}
		widgets.CardGlow(u, box.X, box.Y, screens.GridArt, k)
		u.PushClip(screens.Below(screens.ContentTop))
		widgets.Card(u, pg.cards[s.rel], box.X, box.Y, screens.GridArt, k, true)
		u.PopClip()
	}
	u.PushClip(screens.GlowArea)
	for i := range pg.slots {
		if i != pg.focus {
			draw(i)
		}
	}
	draw(pg.focus)
	u.PopClip()
}

// The page's hints with nothing to act on, kept so that no frame builds
// them; a card's, with A Open.
var (
	artistWaitHints  = []widgets.Hint{backHint, tabsHint}
	artistRetryHints = []widgets.Hint{{Key: "X", Label: "Retry"}, backHint, tabsHint}
	cardHints        = []widgets.Hint{openHint, backHint, tabsHint}
)

func (pg *ArtistPage) barHints() []widgets.Hint {
	switch {
	case !pg.have && pg.err != nil:
		return artistRetryHints
	case len(pg.slots) == 0:
		return artistWaitHints
	case pg.slots[pg.focus].rel >= 0:
		return cardHints
	case pg.e.CanImport():
		return pg.hints[1]
	}
	return pg.hints[0]
}
