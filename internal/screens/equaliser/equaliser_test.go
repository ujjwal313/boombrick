package equaliser

import (
	"image"
	"testing"
	"time"

	"github.com/ujjwal313/boombrick/internal/audio"
	"github.com/ujjwal313/boombrick/internal/eq"
	"github.com/ujjwal313/boombrick/internal/fixture"
	"github.com/ujjwal313/boombrick/internal/platform"
	"github.com/ujjwal313/boombrick/internal/platform/input"
	"github.com/ujjwal313/boombrick/internal/theme"
	"github.com/ujjwal313/boombrick/internal/ui/anim"
	"github.com/ujjwal313/boombrick/internal/ui/uitest"
)

func TestMain(m *testing.M) { uitest.Main(m) }

var t0 = time.Unix(0, 0)

// control is an equaliser that keeps what it is set to.
type control struct {
	out     platform.Output
	name    string
	set     eq.Setting
	version uint64
	sets    []eq.Setting
	setOut  platform.Output
}

func (c *control) Output() (platform.Output, string) { return c.out, c.name }
func (c *control) Setting() eq.Setting               { return c.set }
func (c *control) Set(out platform.Output, s eq.Setting) {
	c.set, c.setOut = s, out
	c.sets = append(c.sets, s)
}
func (c *control) Version() uint64 { return c.version }

func press(b input.Button) input.Event { return input.Event{Button: b, Kind: input.Press} }

func render(t *testing.T, p *Page, now time.Time) *image.NRGBA {
	t.Helper()
	u, off := uitest.NewContext(t, theme.DeviceW, theme.DeviceH)
	u.Status = fixture.Status()
	u.BeginFrame(now)
	p.Draw(u)
	return off.Image()
}

func TestThePage(t *testing.T) {
	c := &control{name: "Speaker", set: eq.Setting{Preset: "Bass"}}
	uitest.Golden(t, "equaliser", render(t, New(c, nil), t0))

	c = &control{out: platform.OutputBluetooth, name: "WH-1000XM4",
		set: eq.Setting{Preset: eq.Custom, Custom: audio.Curve{12, 6, 3, 0, -2, -4, -12, 1, 2, 5}}}
	p := New(c, nil)
	for range 6 {
		p.Handle(press(input.Right), t0)
	}
	uitest.Golden(t, "equaliser-custom", render(t, p, t0.Add(anim.Focus)))
}

func TestMovingABand(t *testing.T) {
	c := &control{out: platform.OutputHeadphones, name: "Headphones", set: eq.Setting{Preset: "Bass"}}
	p := New(c, nil)
	if p.Handle(press(input.Left), t0) {
		t.Fatal("Left from the first band moved")
	}
	p.Handle(press(input.Right), t0)
	p.Handle(input.Event{Button: input.Right, Kind: input.Repeat}, t0)
	if p.focus != 2 {
		t.Fatalf("a Right and a repeat reached band %d, want 2", p.focus)
	}
	p.Handle(press(input.Up), t0)
	want := eq.Setting{Preset: eq.Custom, Custom: audio.Curve{6, 5, 5, 2}}
	if len(c.sets) != 1 || c.sets[0] != want {
		t.Fatalf("Up on 125 Hz set %+v, want %+v", c.sets, want)
	}
	if c.setOut != platform.OutputHeadphones {
		t.Fatalf("Up saved under output %v, want the page's Headphones", c.setOut)
	}
	if p.gains[2] != "+5" {
		t.Fatalf("the band shows %q", p.gains[2])
	}
	for range 30 {
		p.Handle(press(input.Down), t0)
	}
	if got := c.set.Custom[2]; got != -audio.MaxGain || p.gains[2] != "−12" {
		t.Fatalf("held down, the band stopped at %d (%q)", got, p.gains[2])
	}
	if p.Handle(press(input.Down), t0) {
		t.Fatal("a band at the bottom moved")
	}
	for range 9 {
		p.Handle(press(input.Right), t0)
	}
	if p.focus != len(audio.Bands)-1 {
		t.Fatalf("focus at %d, want the last band", p.focus)
	}
}

func TestSteppingThePresets(t *testing.T) {
	c := &control{name: "Speaker", set: eq.Setting{Preset: "Flat", Custom: audio.Curve{1}}}
	p := New(c, nil)
	p.Handle(press(input.R2), t0)
	if c.set.Preset != "Bass" || c.set.Custom != (audio.Curve{1}) {
		t.Fatalf("R2 from Flat set %+v", c.set)
	}
	p.Handle(press(input.L2), t0)
	p.Handle(press(input.L2), t0)
	if c.set.Preset != eq.Custom || p.curve != (audio.Curve{1}) {
		t.Fatalf("L2 twice from Bass set %+v, showing %v", c.set, p.curve)
	}
	if p.Handle(input.Event{Button: input.R2, Kind: input.Release}, t0) {
		t.Fatal("letting go of R2 stepped")
	}
}

func TestThePageFollowsTheOutput(t *testing.T) {
	var toasts []string
	c := &control{name: "Speaker", set: eq.Setting{Preset: "Bass"}, version: 1}
	p := New(c, func(m string) { toasts = append(toasts, m) })
	render(t, p, t0)
	c.out, c.name, c.set, c.version = platform.OutputHeadphones, "Headphones", eq.Setting{Preset: "Vocal"}, 2
	render(t, p, t0)
	if p.name != "Headphones" || p.set.Preset != "Vocal" {
		t.Fatalf("after the output changed the page shows %q, %q", p.name, p.set.Preset)
	}
	if len(toasts) != 1 || toasts[0] != "Now editing Headphones" {
		t.Fatalf("toasts %q", toasts)
	}
	render(t, p, t0)
	if len(toasts) != 1 {
		t.Fatal("the same output was toasted again")
	}
	// Opening the page again reads the output without a toast.
	c.version = 3
	p.Opened()
	render(t, p, t0)
	if len(toasts) != 1 {
		t.Fatal("opening the page toasted")
	}
}

func TestFramesDrawnAgainAllocateNothing(t *testing.T) {
	u, _ := uitest.NewContext(t, theme.DeviceW, theme.DeviceH)
	u.Status = fixture.Status()
	u.Now = t0
	p := New(&control{name: "Speaker", set: eq.Setting{Preset: "Rock"}}, nil)
	p.Draw(u)
	if n := testing.AllocsPerRun(10, func() { p.Draw(u) }); n != 0 {
		t.Errorf("a frame allocates %v times", n)
	}
}
