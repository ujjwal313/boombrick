package settings

import (
	"testing"
	"time"

	"github.com/ujjwal313/boombrick/internal/platform/input"
	"github.com/ujjwal313/boombrick/internal/ui"
)

// eqPage is an Equaliser page that records what reaches it.
type eqPage struct {
	preset        string
	opened, drawn int
	got           []input.Button
}

func (p *eqPage) Handle(ev input.Event, now time.Time) bool {
	p.got = append(p.got, ev.Button)
	return true
}
func (p *eqPage) Draw(u *ui.Context)       { p.drawn++ }
func (p *eqPage) Animating(time.Time) bool { return false }
func (p *eqPage) Opened()                  { p.opened++ }
func (p *eqPage) Preset() string           { return p.preset }

func TestTheEqualiserRow(t *testing.T) {
	e := newEnv(false)
	if e.s.shown(rowEqualiser) {
		t.Fatal("an Equaliser row with no Equaliser")
	}
	page := &eqPage{preset: "Bass"}
	opts := e.s.opts
	opts.Equaliser = page
	e.s = New(opts)
	if r := e.s.rows[rowEqualiser]; !e.s.shown(rowEqualiser) || r.Value != "Bass" || !r.Chevron {
		t.Fatalf("the row: shown %v, %+v", e.s.shown(rowEqualiser), r)
	}
	for e.s.focus != rowEqualiser {
		if !e.s.Handle(press(input.Down), t0) {
			t.Fatal("Down never reached the Equaliser row")
		}
	}
	if h := e.s.hint(); h[0].Label != "Open" {
		t.Fatalf("hints %+v", h)
	}
	e.s.Handle(press(input.A), t0)
	if page.opened != 1 || !e.s.eq {
		t.Fatal("A didn't open the page")
	}
	e.s.Handle(press(input.Up), t0)
	if len(page.got) != 1 || page.got[0] != input.Up {
		t.Fatalf("the page got %v", page.got)
	}
	render(t, e, t0)
	if page.drawn != 1 {
		t.Fatal("Settings didn't draw the page")
	}
	if _, ok := e.s.Due(t0); ok {
		t.Fatal("the sleep row ticks under the page")
	}
	page.preset = "Rock"
	if !e.s.Back() || e.s.eq || e.s.rows[rowEqualiser].Value != "Rock" {
		t.Fatalf("Back: page shown %v, the row says %q", e.s.eq, e.s.rows[rowEqualiser].Value)
	}
	if e.s.focus != rowEqualiser {
		t.Fatal("coming back, focus left the row")
	}
	e.s.Handle(press(input.A), t0)
	e.s.Opened()
	if e.s.eq {
		t.Fatal("opening Settings again showed the page")
	}
}

func TestReturnedReadsTheEqualiserPresetAndKeepsFocus(t *testing.T) {
	e := newEnv(false)
	page := &eqPage{preset: "Flat"}
	opts := e.s.opts
	opts.Equaliser = page
	e.s = New(opts)
	for e.s.focus != rowEqualiser {
		e.s.Handle(press(input.Down), t0)
	}
	page.preset = "Rock"
	e.s.Returned()
	if v := e.s.rows[rowEqualiser].Value; v != "Rock" {
		t.Fatalf("the row shows %q, want Rock", v)
	}
	if e.s.focus != rowEqualiser {
		t.Fatal("Returned moved the focus")
	}
}
