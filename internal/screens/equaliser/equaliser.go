// Package equaliser is the Equaliser page: the curve of the output in use,
// band by band, and its presets. It opens from Settings and the quick menu.
package equaliser

import (
	"strconv"
	"time"

	"github.com/ujjwal313/boombrick/internal/audio"
	"github.com/ujjwal313/boombrick/internal/eq"
	"github.com/ujjwal313/boombrick/internal/platform"
	"github.com/ujjwal313/boombrick/internal/platform/input"
	"github.com/ujjwal313/boombrick/internal/screens"
	"github.com/ujjwal313/boombrick/internal/theme"
	"github.com/ujjwal313/boombrick/internal/ui"
	"github.com/ujjwal313/boombrick/internal/ui/anim"
	"github.com/ujjwal313/boombrick/internal/ui/gfx"
	"github.com/ujjwal313/boombrick/internal/ui/raster"
	"github.com/ujjwal313/boombrick/internal/ui/text"
	"github.com/ujjwal313/boombrick/internal/ui/widgets"
)

// Control is the equaliser as the page changes it. *eq.Control is one.
type Control interface {
	Output() (platform.Output, string)
	Setting() eq.Setting
	Set(out platform.Output, s eq.Setting)
	Version() uint64
}

// Layout, in design pixels: a full screen, padding 40, the preset's row under
// the header, then a column per band.
const (
	side   = 40
	rowH   = 40 // the preset's row
	trackW = 6
	trackH = 280
	knob   = 28
	// A knob at either end reaches half its size past the track, so the gain
	// above and the band below keep clear of it.
	knobRoom = knob/2 + 4
)

var (
	labelText  = text.Style{Face: text.Figtree, Size: 22}
	presetText = text.Style{Face: text.Figtree, Size: 28}
	gainText   = text.Style{Face: text.Figtree, Size: 22, Tabular: true}
	bandText   = text.Style{Face: text.Figtree, Size: 20, Tabular: true}

	bandNames = [len(audio.Bands)]string{"31", "62", "125", "250", "500", "1k", "2k", "4k", "8k", "16k"}
	icons     = map[platform.Output]string{platform.OutputSpeaker: "speaker", platform.OutputHeadphones: "headphones",
		platform.OutputBluetooth: "bluetooth"}
	hints = []widgets.Hint{{Key: "◀ ▶", Label: "Band"}, {Key: "▲ ▼", Label: "Gain"}, {Key: "L2/R2", Label: "Preset"},
		{Key: "B", Label: "Back"}}
)

// Page is the Equaliser page. Each change is heard at once and saved as it is
// made.
type Page struct {
	c       Control
	toast   func(msg string)
	focus   int
	k       [len(audio.Bands)]anim.Value
	set     eq.Setting  // the setting shown
	curve   audio.Curve // and the curve it plays
	gains   [len(audio.Bands)]string
	out     platform.Output
	name    string // the output's name, as the header shows it
	version uint64 // the output's version as last read
}

// New returns the page; toast shows a message, as when the output changes
// while the page is open.
func New(c Control, toast func(msg string)) *Page {
	p := &Page{c: c, toast: toast}
	p.Opened()
	return p
}

// Opened starts the page afresh each time it opens: focus on the first band,
// the output and its curve read again.
func (p *Page) Opened() {
	p.focus = 0
	for i := range p.k {
		p.k[i].Set(0)
	}
	p.k[0].Set(1)
	p.version = p.c.Version()
	p.out, p.name = p.c.Output()
	p.read(p.c.Setting())
}

// read shows s.
func (p *Page) read(s eq.Setting) {
	p.set, p.curve = s, s.Curve()
	for i, g := range p.curve {
		switch {
		case g > 0:
			p.gains[i] = "+" + strconv.Itoa(g)
		case g < 0:
			p.gains[i] = "−" + strconv.Itoa(-g)
		default:
			p.gains[i] = "0"
		}
	}
}

// Preset is the preset of the output in use, for the rows that open the page.
func (p *Page) Preset() string { return p.c.Setting().Preset }

// Handle picks a band with ◀ ▶, moves it with ▲ ▼, and steps through the
// presets with L2 and R2.
func (p *Page) Handle(ev input.Event, now time.Time) bool {
	if ev.Kind == input.Release {
		return false
	}
	switch ev.Button {
	case input.Left, input.Right:
		next := p.focus + 1
		if ev.Button == input.Left {
			next = p.focus - 1
		}
		if next < 0 || next >= len(p.k) {
			return false
		}
		p.k[p.focus].To(0, now, anim.Focus, anim.EaseOutCubic)
		p.focus = next
		p.k[next].To(1, now, anim.Focus, anim.EaseOutCubic)
		return true
	case input.Up, input.Down:
		step := 1
		if ev.Button == input.Down {
			step = -1
		}
		s, ok := p.set.WithBand(p.focus, step)
		if !ok {
			return false
		}
		p.c.Set(p.out, s)
		p.read(s)
		return true
	case input.L2, input.R2:
		if ev.Kind != input.Press {
			return false
		}
		step := 1
		if ev.Button == input.L2 {
			step = -1
		}
		s := p.set.Step(step)
		p.c.Set(p.out, s)
		p.read(s)
		return true
	}
	return false
}

// Animating reports whether focus is moving.
func (p *Page) Animating(now time.Time) bool {
	for i := range p.k {
		if !p.k[i].Done(now) {
			return true
		}
	}
	return false
}

// follow reads the output and its curve again when the output in use has
// changed, and says so.
func (p *Page) follow() {
	v := p.c.Version()
	if v == p.version {
		return
	}
	p.version = v
	p.out, p.name = p.c.Output()
	p.read(p.c.Setting())
	if p.toast != nil {
		p.toast("Now editing " + p.name)
	}
}

// Draw renders the page; its focus is gold, whatever the accent.
func (p *Page) Draw(u *ui.Context) {
	acc := u.Accent
	u.Accent = theme.Fallback()
	defer func() { u.Accent = acc }()
	p.follow()
	widgets.DrawBackground(u, widgets.FlatGround)
	widgets.StatusBar(u)

	// The header, with the output in use at its right.
	top := float32(widgets.StatusHeight + 12)
	lh := u.LineHeight(text.Title)
	u.Text("Equaliser", text.Title, side, top, theme.Paper)
	x := theme.ScreenW - side - u.TextWidth(p.name, labelText)
	u.Text(p.name, labelText, x, u.CenterY(labelText, top, lh), theme.Ink2)
	u.Icon(icons[p.out], 26, 2, false, x-10-26, top+(lh-26)/2, theme.Ink2)

	// The preset, between the signs for L2 and R2.
	y := top + lh + 12
	u.Text("Preset", labelText, side, u.CenterY(labelText, y, rowH), theme.Ink3)
	x = side + u.TextWidth("Preset", labelText) + 16
	u.Icon("left", 20, 2, false, x, y+(rowH-20)/2, theme.Ink3)
	x += 20 + 10
	u.Text(p.set.Preset, presetText, x, u.CenterY(presetText, y, rowH), theme.Gold)
	x += u.TextWidth(p.set.Preset, presetText) + 10
	u.Icon("right", 20, 2, false, x, y+(rowH-20)/2, theme.Ink3)

	// A column per band: the gain, the track with its fill and knob, the band.
	y += rowH + 16
	gh, bh := u.LineHeight(gainText), u.LineHeight(bandText)
	trackTop := y + 10 + gh + knobRoom
	th := min(float32(trackH), screens.ContentBot-8-bh-knobRoom-trackTop)
	zero, per := trackTop+th/2, th/2/audio.MaxGain
	colW := (theme.ScreenW - 2*side) / float32(len(p.k))
	u.Fill(gfx.Rect{X: side + 8, Y: zero, W: theme.ScreenW - 2*side - 16, H: 1}, theme.PaperA(0.14))
	for i := range p.k {
		x0 := side + float32(i)*colW
		cx := x0 + colW/2
		widgets.SettingFocus(u, gfx.Rect{X: x0 + 4, Y: y, W: colW - 8, H: trackTop + th + knobRoom + bh + 8 - y},
			float32(p.k[i].At(u.Now)))
		knobCol, fillCol, gainCol := theme.Paper, theme.PaperA(0.45), theme.Ink2
		if i == p.focus {
			knobCol, fillCol, gainCol = theme.Gold, theme.Gold, theme.Gold
		}
		u.Text(p.gains[i], gainText, cx-u.TextWidth(p.gains[i], gainText)/2, y+10, gainCol)
		u.Shape(raster.Shape{W: trackW, H: int(th), Radius: trackW / 2, Kind: raster.Fill},
			gfx.Rect{X: cx - trackW/2, Y: trackTop, W: trackW, H: th}, theme.PaperA(0.20))
		ky := zero - float32(p.curve[i])*per
		u.Fill(gfx.Rect{X: cx - trackW/2, Y: min(ky, zero), W: trackW, H: max(ky, zero) - min(ky, zero)}, fillCol)
		u.Shape(raster.Shape{W: knob, H: knob, Radius: knob / 2, Kind: raster.Fill},
			gfx.Rect{X: cx - knob/2, Y: ky - knob/2, W: knob, H: knob}, knobCol)
		u.Text(bandNames[i], bandText, cx-u.TextWidth(bandNames[i], bandText)/2, trackTop+th+knobRoom, theme.Ink3)
	}
	widgets.HintBar(u, hints)
}
