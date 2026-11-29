package spotify

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ujjwal313/boombrick/internal/platform/input"
	"github.com/ujjwal313/boombrick/internal/player"
	"github.com/ujjwal313/boombrick/internal/screens"
	"github.com/ujjwal313/boombrick/internal/spotify"
	"github.com/ujjwal313/boombrick/internal/theme"
	"github.com/ujjwal313/boombrick/internal/ui"
	"github.com/ujjwal313/boombrick/internal/ui/gfx"
	"github.com/ujjwal313/boombrick/internal/ui/text"
	"github.com/ujjwal313/boombrick/internal/ui/views"
	"github.com/ujjwal313/boombrick/internal/ui/widgets"
)

// The typing screen, laid out as YouTube's: the keyboard on the left, the top
// songs on the right under their label. Five rows of 76 px, the shortest a
// list row may be, are what fit under the label.
const (
	kbX        = screens.Side
	kbY        = screens.ContentTop + screens.Pad
	topX       = kbX + widgets.KeyboardW + 28
	topW       = theme.ScreenW - screens.Side - topX
	topList    = kbY + 30 // under the label
	topRowH    = 76
	topResults = 5
	maxQuery   = 80 // runes
)

var labelText = text.Style{Face: text.Figtree, Size: 20}

const (
	typeText    = "Search Spotify for songs, albums and artists."
	offlineText = "Spotify needs Wi-Fi or a hotspot — your downloads still play."
)

// Search is Spotify search's typing screen, the page X opens on the tab: a
// query typed on the keyboard while the top songs come in beside it.
type Search struct {
	e         *Env
	kb        widgets.Keyboard
	query     string
	onResults bool // focus is on the songs rather than the keyboard
	offline   bool // as last drawn
	tracks    []spotify.Track
	queue     []player.Track // all the songs found, to play
	shownFor  string         // the query the songs listed answer
	done      bool           // the answer for the query asked has come
	err       error          // the last asking's failure
	rows      []widgets.Row
	arts      []widgets.ArtSpec
	list      views.Grid
	msg       widgets.Wrapped
	offMsg    widgets.Wrapped
	top       [2][]widgets.Hint // on the songs, without and with importing; made on the first frame

	// The search as last asked: after the query changes, the library
	// changes, or a second on, as asking is what has the library send a
	// search that has stood for its pause.
	askedFor string
	version  uint64
	asked    time.Time
}

// NewSearch returns the typing screen, with focus on the keyboard's "a".
func NewSearch(e *Env) *Search {
	return &Search{e: e, kb: widgets.NewKeyboard(), list: topGrid()}
}

// topGrid is the top results' column, focus on its first row.
func topGrid() views.Grid {
	return views.Grid{Cols: 1, CellW: topW, CellH: topRowH, Pad: screens.Pad, ViewH: screens.ContentBot - topList}
}

// Handle types, deletes and searches on the keyboard, and plays, queues and
// imports the top songs.
func (s *Search) Handle(ev input.Event, now time.Time) bool {
	if ev.Kind == input.Release {
		return false
	}
	if s.onResults {
		return s.handleResults(ev, now)
	}
	if ev.Kind == input.Press {
		switch ev.Button {
		case input.A:
			switch act, r := s.kb.Press(); act {
			case widgets.TypeKey:
				s.typeRune(r)
			case widgets.SpaceKey:
				s.space()
			case widgets.BackspaceKey:
				s.backspace()
			case widgets.SearchKey:
				s.submit()
			}
			return true
		case input.B:
			if s.query == "" {
				s.e.Nav.Pop()
				return true
			}
			return s.backspace()
		case input.X:
			return s.space()
		case input.Y:
			return s.toResults(now)
		case input.Start:
			return s.submit()
		}
	}
	if s.kb.Move(ev.Button, now) {
		return true
	}
	return ev.Button == input.Right && s.toResults(now)
}

// handleResults plays all the songs found from the one focused, and queues
// and imports it.
func (s *Search) handleResults(ev input.Event, now time.Time) bool {
	if ev.Kind == input.Press {
		f := s.list.Focus()
		switch ev.Button {
		case input.A:
			return play(s.e, s.queue, f)
		case input.Y:
			return enqueue(s.e, s.queue[f])
		case input.X:
			return importSong(s.e, s.tracks[f])
		case input.B:
			s.toKeyboard(now)
			return true
		}
	}
	if s.list.Move(ev.Button, now) {
		return true
	}
	if ev.Button == input.Left {
		s.toKeyboard(now)
		return true
	}
	return false
}

func (s *Search) typeRune(r rune) {
	if utf8.RuneCountInString(s.query) < maxQuery {
		s.query += string(r)
	}
}

// space adds a space between words: never a leading one or two together.
func (s *Search) space() bool {
	if s.query == "" || strings.HasSuffix(s.query, " ") {
		return false
	}
	s.typeRune(' ')
	return true
}

func (s *Search) backspace() bool {
	if s.query == "" {
		return false
	}
	_, n := utf8.DecodeLastRuneInString(s.query)
	s.query = s.query[:len(s.query)-n]
	return true
}

// submit opens the query's results, when there is a query and Spotify can be
// reached.
func (s *Search) submit() bool {
	q := strings.TrimSpace(s.query)
	if q == "" || s.offline {
		return false
	}
	s.e.Nav.Push(newResults(s.e, q))
	return true
}

// toResults moves focus to the top songs, when there are some.
func (s *Search) toResults(now time.Time) bool {
	if len(s.rows) == 0 || s.offline {
		return false
	}
	s.onResults = true
	s.kb.SetActive(false, now)
	s.list.SetActive(true, now)
	return true
}

func (s *Search) toKeyboard(now time.Time) {
	s.onResults = false
	s.list.SetActive(false, now)
	s.kb.SetActive(true, now)
}

// Claims takes B, which deletes, goes back to the keyboard or, with nothing
// to delete, back to the tab, and Start while there is a query and the
// keyboard has focus: here it searches rather than opening Now Playing.
func (s *Search) Claims(b input.Button) bool {
	switch b {
	case input.B:
		return true
	case input.Start:
		return !s.offline && !s.onResults && strings.TrimSpace(s.query) != ""
	}
	return false
}

// Animating reports whether focus is moving.
func (s *Search) Animating(now time.Time) bool {
	return s.kb.Animating(now) || s.list.Animating(now)
}

// refresh takes the query's songs as they now stand, keeping the last ones
// until the answer for the query comes. Offline, Spotify isn't asked.
func (s *Search) refresh(now time.Time) {
	q := strings.TrimSpace(s.query)
	if q == "" {
		if s.askedFor != "" {
			s.e.Src.Search("") // drops the search waiting for typing to pause
		}
		s.askedFor, s.done, s.err = "", false, nil
		s.show(nil, "")
		return
	}
	if s.offline {
		if s.onResults {
			s.toKeyboard(now)
		}
		return
	}
	if v := s.e.Src.Version(); q != s.askedFor || v != s.version || now.Sub(s.asked) >= time.Second {
		s.askedFor, s.version, s.asked = q, v, now
		r, have, err := s.e.Src.Search(q)
		s.done, s.err = have, err
		switch {
		case have:
			s.show(r.Tracks, q)
		case err != nil:
			// The query failed: the last query's songs aren't its.
			s.show(nil, q)
		}
	}
}

// show lists the top songs of ts, the answer for q, unless they are already
// listed.
func (s *Search) show(ts []spotify.Track, q string) {
	if q == s.shownFor && slices.EqualFunc(ts, s.tracks, func(a, b spotify.Track) bool { return a.ID == b.ID }) {
		return
	}
	s.shownFor, s.tracks, s.queue = q, ts, Tracks(ts)
	top := ts[:min(len(ts), topResults)]
	s.arts = make([]widgets.ArtSpec, len(top))
	s.rows = make([]widgets.Row, len(top))
	for i, t := range top {
		s.arts[i] = art(t.Album, t.Cover)
		s.rows[i] = widgets.Row{Art: &s.arts[i], Title: t.Title, Subtitle: "Song · " + strings.Join(t.Artists, ", ")}
		if s.e.Import != nil {
			s.rows[i].Trail = copyCircle
		}
	}
	if !s.onResults {
		// A new answer under the keyboard: Y goes to its first song, not the
		// row the last answer was left on. One coming while the songs have
		// focus keeps the place.
		s.list = topGrid()
	}
	s.list.SetCount(len(s.rows))
	switch {
	case len(s.rows) == 0 && s.onResults:
		s.onResults = false
		s.kb.SetActive(true, time.Time{})
	case !s.onResults:
		s.list.SetActive(false, time.Time{})
	}
}

// emptyText says why there are no songs.
func (s *Search) emptyText() string {
	switch {
	case strings.TrimSpace(s.query) == "":
		return typeText
	case s.err != nil && !s.done:
		return searchFailed
	case !s.done:
		return "Searching…"
	}
	return "No songs found"
}

// Draw renders the frame.
func (s *Search) Draw(u *ui.Context) {
	s.offline = !u.Status.Online
	s.refresh(u.Now)
	if s.top[0] == nil {
		back := widgets.Hint{Key: "B", Label: "Keyboard"}
		s.top[0] = fitHints(u, []widgets.Hint{playHint, queueHint, back, tabsHint})
		s.top[1] = fitHints(u, []widgets.Hint{playHint, queueHint, songImportHint, back, tabsHint})
	}
	if s.offline {
		widgets.DrawBackground(u, widgets.StateGround)
	} else {
		widgets.DrawBackground(u, widgets.TabGround)
	}
	s.kb.Draw(u, kbX, kbY, s.query)
	switch {
	case s.offline:
		widgets.OfflineStateIn(u, &s.offMsg, offlineText, gfx.Rect{X: topX, Y: kbY, W: topW, H: screens.ContentBot - kbY})
	case len(s.rows) > 0:
		u.Text("TOP RESULTS", labelText, topX, kbY, theme.Ink3)
		s.drawSongs(u)
	default:
		u.Text("TOP RESULTS", labelText, topX, kbY, theme.Ink3)
		screens.Message(u, &s.msg, s.emptyText(), gfx.Rect{X: topX, Y: topList, W: topW, H: screens.ContentBot - topList})
	}
	widgets.StatusBar(u)
	widgets.Tabs(u, tab)
	widgets.HintBar(u, s.hints())
}

func (s *Search) drawSongs(u *ui.Context) {
	playing := s.e.Player.State().Track
	u.PushClip(screens.GlowArea)
	s.list.Draw(u.Now, topX, topList, func(i int, x, y, k float32) {
		box := gfx.Rect{X: x, Y: y, W: topW, H: topRowH}
		drawSong(u, s.e, s.rows[i], s.tracks[i].ID, box, k, playing, topList)
	})
	u.PopClip()
}

// The keyboard's hints, kept so that no frame builds them: with songs to go
// to, or without, or offline, with nothing to search.
var (
	typingHints = []widgets.Hint{{Key: "A", Label: "Type"}, {Key: "B", Label: "Delete"}, {Key: "X", Label: "Space"},
		{Key: "Y", Label: "To results"}, {Key: "Start", Label: "Search"}}
	typingAloneHints = []widgets.Hint{{Key: "A", Label: "Type"}, {Key: "B", Label: "Delete"}, {Key: "X", Label: "Space"},
		{Key: "Start", Label: "Search"}}
	offlineTypingHints = []widgets.Hint{{Key: "A", Label: "Type"}, {Key: "B", Label: "Delete"}, {Key: "X", Label: "Space"}}
)

func (s *Search) hints() []widgets.Hint {
	switch {
	case s.offline:
		return offlineTypingHints
	case s.onResults && s.e.CanImport():
		return s.top[1]
	case s.onResults:
		return s.top[0]
	case len(s.rows) > 0:
		return typingHints
	}
	return typingAloneHints
}
