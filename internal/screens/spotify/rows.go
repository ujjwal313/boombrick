package spotify

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ujjwal313/boombrick/internal/media"
	"github.com/ujjwal313/boombrick/internal/player"
	"github.com/ujjwal313/boombrick/internal/screens"
	"github.com/ujjwal313/boombrick/internal/spotify"
	"github.com/ujjwal313/boombrick/internal/ui"
	"github.com/ujjwal313/boombrick/internal/ui/gfx"
	"github.com/ujjwal313/boombrick/internal/ui/widgets"
)

// copyCircle is the size of the mark on a song with a file.
const copyCircle = 40

// songRows makes the rows of songs ts as a playlist's page lists them: the
// album's art, "Artists · Album" and the length. With importing, each keeps
// room at its right for the mark of a song with a file.
func songRows(e *Env, ts []spotify.Track) ([]widgets.Row, []widgets.ArtSpec) {
	arts := make([]widgets.ArtSpec, len(ts))
	rows := make([]widgets.Row, len(ts))
	for i, t := range ts {
		arts[i] = art(t.Album, t.Cover)
		sub := strings.Join(t.Artists, ", ")
		if t.Album != "" {
			sub += " · " + t.Album
		}
		rows[i] = widgets.Row{Art: &arts[i], Title: t.Title, Subtitle: sub}
		if e.Import != nil {
			rows[i].Trail = copyCircle
		}
		if t.Duration > 0 {
			rows[i].Duration = screens.Clock(time.Duration(t.Duration) * time.Millisecond)
		}
	}
	return rows, arts
}

// drawSong draws r, the row of Spotify song id, in box with focus k, in a
// list starting at top: the song playing in the accent, one with a file
// marked, and offline one without a file, which won't play, faded.
func drawSong(u *ui.Context, e *Env, r widgets.Row, id string, box gfx.Rect, k float32, playing player.Track, top float32) {
	r.Playing = playing.Streamed() && playing.SpotifyID == id
	have := e.has(id)
	alpha := u.Alpha
	if !have && !e.online() {
		u.Alpha *= 0.45
	}
	widgets.RowGlow(u, box, widgets.RowRadius, k)
	u.PushClip(screens.Below(top))
	widgets.ListRow(u, r, box, k)
	if have {
		tb := widgets.TrailBox(box, copyCircle)
		widgets.DownloadCircle(u, media.Saved, 1, copyCircle, tb.X, box.Y+(box.H-copyCircle)/2)
	}
	u.PopClip()
	u.Alpha = alpha
}

// releaseLine is an album's second line in a list: "Album · Radiohead ·
// 1993", "Single · …" or "EP · …", leaving out what isn't known.
func releaseLine(a spotify.Album) string {
	parts := []string{a.Type, a.Artist}
	if a.Year > 0 {
		parts = append(parts, strconv.Itoa(a.Year))
	}
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
}

// fitHints drops hints from the end, the least useful, until the rest fit
// the hint bar.
func fitHints(u *ui.Context, h []widgets.Hint) []widgets.Hint {
	for len(h) > 1 && widgets.HintsWidth(u, h) > widgets.MaxHintsWidth {
		h = h[:len(h)-1]
	}
	return h
}

// play plays ts from start, in order.
func play(e *Env, ts []player.Track, start int) bool {
	if start < 0 || start >= len(ts) {
		return false
	}
	e.Player.SetShuffle(false)
	e.Player.Play(ts, start)
	return true
}

// enqueue adds t to the queue and says so.
func enqueue(e *Env, t player.Track) bool {
	e.Player.Enqueue([]player.Track{t})
	e.Nav.Toast(screens.AddedToQueue)
	return true
}

// importSong opens the review of song t's import, as its own import, when
// an import may start.
func importSong(e *Env, t spotify.Track) bool {
	if !e.CanImport() {
		return false
	}
	e.Nav.Push(NewSongReview(e, t))
	return true
}

// searchFailed is what the search screens say when Spotify's search fails.
const searchFailed = "Spotify search isn’t answering right now"

// Hints the search screens share.
var (
	searchHint     = widgets.Hint{Key: "X", Label: "Search"}
	playHint       = widgets.Hint{Key: "A", Label: "Play"}
	openHint       = widgets.Hint{Key: "A", Label: "Open"}
	queueHint      = widgets.Hint{Key: "Y", Label: "Add to queue"}
	filterHint     = widgets.Hint{Key: "L2/R2", Label: "Filter"}
	editSearchHint = widgets.Hint{Key: "B", Label: "Edit search"}
)
