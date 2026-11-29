package spotify

import (
	"time"

	"github.com/ujjwal313/boombrick/internal/platform/input"
	"github.com/ujjwal313/boombrick/internal/player"
	"github.com/ujjwal313/boombrick/internal/screens"
	"github.com/ujjwal313/boombrick/internal/spotify"
	"github.com/ujjwal313/boombrick/internal/theme"
	"github.com/ujjwal313/boombrick/internal/ui"
	"github.com/ujjwal313/boombrick/internal/ui/gfx"
	"github.com/ujjwal313/boombrick/internal/ui/views"
	"github.com/ujjwal313/boombrick/internal/ui/widgets"
)

// The results' filters, switched with L2 and R2.
const (
	songsFilter = iota
	albumsFilter
	artistsFilter
	filterCount
)

var filterNames = []string{"Songs", "Albums", "Artists"}

// The results screen: the query pill and the filters in a row across the
// top, the rows under them; songs are 80 high, as on a playlist's page,
// albums and artists 84.
const (
	resultsTop = screens.ContentTop + widgets.FiltersHeight
	resultH    = 84
)

// Results is what a Spotify search found, under each filter in turn. B goes
// back to the typing screen, through the shell.
type Results struct {
	e      *Env
	query  string
	filter int
	r      spotify.Results
	have   bool
	err    error
	queue  []player.Track // the songs found, to play
	views  [filterCount]views.Grid
	rows   [filterCount][]widgets.Row
	arts   [filterCount][]widgets.ArtSpec

	placed  bool // whether the top row and the hints have been measured
	fx      float32
	shown   string // the query as the pill shows it
	pillW   float32
	online  bool // as last drawn
	msg     widgets.Wrapped
	offMsg  widgets.Wrapped
	hintsBy [filterCount + 1][]widgets.Hint // by filter, the last for songs with importing

	version uint64
	asked   time.Time
}

// newResults shows what Spotify found for query, under Songs first.
func newResults(e *Env, query string) *Results {
	r := &Results{e: e, query: query, online: true}
	for f := range r.views {
		h := float32(resultH)
		if f == songsFilter {
			h = widgets.RowHeight
		}
		r.views[f] = views.Grid{Cols: 1, CellW: theme.ScreenW - 2*screens.Side, CellH: h, Pad: screens.Pad,
			ViewH: screens.ContentBot - resultsTop}
	}
	return r
}

// refresh takes the answer once it has come, asking as the typing screen
// does. Offline, Spotify isn't asked.
func (r *Results) refresh(now time.Time) {
	if !r.online || r.have {
		return
	}
	if v := r.e.Src.Version(); v != r.version || now.Sub(r.asked) >= time.Second {
		r.version, r.asked = v, now
		res, have, err := r.e.Src.Search(r.query)
		r.err = err
		if have {
			r.take(res)
		}
	}
}

// take makes the rows of each filter from the answer.
func (r *Results) take(res spotify.Results) {
	r.r, r.have, r.queue = res, true, Tracks(res.Tracks)
	r.rows[songsFilter], r.arts[songsFilter] = songRows(r.e, res.Tracks)
	r.arts[albumsFilter] = make([]widgets.ArtSpec, len(res.Albums))
	r.rows[albumsFilter] = make([]widgets.Row, len(res.Albums))
	for i, a := range res.Albums {
		r.arts[albumsFilter][i] = art(a.Name, a.Cover)
		r.rows[albumsFilter][i] = widgets.Row{Art: &r.arts[albumsFilter][i], Title: a.Name, Subtitle: releaseLine(a)}
	}
	r.arts[artistsFilter] = make([]widgets.ArtSpec, len(res.Artists))
	r.rows[artistsFilter] = make([]widgets.Row, len(res.Artists))
	for i, a := range res.Artists {
		r.arts[artistsFilter][i] = art(a.Name, a.Photo)
		r.rows[artistsFilter][i] = widgets.Row{Art: &r.arts[artistsFilter][i], Round: true, Title: a.Name}
	}
	for f := range r.views {
		r.views[f].SetCount(len(r.rows[f]))
	}
}

// Handle switches filters with L2 and R2 and moves with the D-pad. A plays
// the songs from the one focused, or opens an album or an artist; Y queues a
// song and X imports it, or asks again for a search that failed.
func (r *Results) Handle(ev input.Event, now time.Time) bool {
	if ev.Kind == input.Release {
		return false
	}
	if !r.online && !r.have {
		return ev.Kind == input.Press && ev.Button == input.A && screens.OpenDownloads(r.e.Nav)
	}
	g := &r.views[r.filter]
	if ev.Kind == input.Press {
		switch ev.Button {
		case input.L2, input.R2:
			f := r.filter - 1
			if ev.Button == input.R2 {
				f = r.filter + 1
			}
			if f < 0 || f >= filterCount {
				return false
			}
			r.filter = f
			return true
		case input.A:
			if g.Count() == 0 {
				return false
			}
			switch r.filter {
			case songsFilter:
				return play(r.e, r.queue, g.Focus())
			case albumsFilter:
				r.e.Nav.Push(NewAlbumPage(r.e, r.r.Albums[g.Focus()]))
			default:
				r.e.Nav.Push(NewArtistPage(r.e, r.r.Artists[g.Focus()]))
			}
			return true
		case input.Y:
			return r.filter == songsFilter && g.Count() > 0 && enqueue(r.e, r.queue[g.Focus()])
		case input.X:
			switch {
			case !r.have && r.err != nil:
				r.e.Src.Retry()
				r.asked = time.Time{}
				return true
			case r.filter == songsFilter && g.Count() > 0 && r.e.CanImport():
				return importSong(r.e, r.r.Tracks[g.Focus()])
			}
			return false
		}
	}
	return g.Move(ev.Button, now)
}

// Animating reports whether focus or the list is moving.
func (r *Results) Animating(now time.Time) bool { return r.views[r.filter].Animating(now) }

// place measures the top row, which only the query changes, and makes the
// hints.
func (r *Results) place(u *ui.Context) {
	r.fx = theme.ScreenW - screens.Side - widgets.FiltersWidth(u, filterNames, nil)
	r.shown, r.pillW = screens.FitQuery(u, r.query, r.fx-16-screens.Side)
	r.hintsBy[songsFilter] = fitHints(u, []widgets.Hint{playHint, queueHint, filterHint, editSearchHint, tabsHint})
	r.hintsBy[filterCount] = fitHints(u, []widgets.Hint{playHint, queueHint, songImportHint, filterHint, editSearchHint, tabsHint})
	open := fitHints(u, []widgets.Hint{openHint, filterHint, editSearchHint, tabsHint})
	r.hintsBy[albumsFilter], r.hintsBy[artistsFilter] = open, open
	r.placed = true
}

// note says why the filter has no rows.
func (r *Results) note() string {
	switch {
	case r.have && r.filter == albumsFilter:
		return "No albums"
	case r.have && r.filter == artistsFilter:
		return "No artists"
	case r.have:
		return "No songs found"
	case r.err != nil:
		return searchFailed
	}
	return "Searching…"
}

// Draw renders the frame.
func (r *Results) Draw(u *ui.Context) {
	if !r.placed {
		r.place(u)
	}
	r.online = u.Status.Online
	r.refresh(u.Now)
	if r.online || r.have {
		widgets.DrawBackground(u, widgets.TabGround)
	} else {
		widgets.DrawBackground(u, widgets.StateGround)
	}
	widgets.Filters(u, filterNames, nil, r.filter, r.fx, screens.ContentTop)
	screens.QueryPill(u, r.shown, r.pillW, screens.Side, screens.ContentTop+(widgets.FiltersHeight-screens.QueryH)/2)
	switch {
	case !r.online && !r.have:
		widgets.OfflineStateBelow(u, &r.offMsg, offlineText, screens.DownloadsOn(), resultsTop)
	case len(r.rows[r.filter]) > 0:
		r.drawList(u)
	default:
		screens.Message(u, &r.msg, r.note(), gfx.Rect{X: screens.Side, Y: resultsTop, W: theme.ScreenW - 2*screens.Side,
			H: screens.ContentBot - resultsTop})
	}
	widgets.StatusBar(u)
	widgets.Tabs(u, tab)
	widgets.HintBar(u, r.hints())
}

func (r *Results) drawList(u *ui.Context) {
	g := &r.views[r.filter]
	rows := r.rows[r.filter]
	playing := r.e.Player.State().Track
	u.PushClip(screens.GlowArea)
	g.Draw(u.Now, screens.Side, resultsTop, func(i int, x, y, k float32) {
		box := gfx.Rect{X: x, Y: y, W: g.CellW, H: g.CellH}
		if r.filter == songsFilter {
			drawSong(u, r.e, rows[i], r.r.Tracks[i].ID, box, k, playing, resultsTop)
			return
		}
		widgets.RowGlow(u, box, widgets.RowRadius, k)
		u.PushClip(screens.Below(resultsTop))
		widgets.ListRow(u, rows[i], box, k)
		u.PopClip()
	})
	u.PopClip()
}

// The hints with nothing to act on: while searching, or with nothing under
// the filter; after a failure, with X Retry.
var (
	noResultHints    = []widgets.Hint{filterHint, editSearchHint, tabsHint}
	retrySearchHints = []widgets.Hint{{Key: "X", Label: "Retry"}, editSearchHint, tabsHint}
	offlineEdit      = []widgets.Hint{editSearchHint}
	offlineBack      = []widgets.Hint{{Key: "A", Label: "Open Downloads"}, editSearchHint, tabsHint}
)

func (r *Results) hints() []widgets.Hint {
	switch {
	case !r.online && !r.have && screens.DownloadsOn():
		return offlineBack
	case !r.online && !r.have:
		return offlineEdit
	case !r.have && r.err != nil:
		return retrySearchHints
	case len(r.rows[r.filter]) == 0:
		return noResultHints
	case r.filter == songsFilter && r.e.CanImport():
		return r.hintsBy[filterCount]
	}
	return r.hintsBy[r.filter]
}
