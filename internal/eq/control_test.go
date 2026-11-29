package eq

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ujjwal313/boombrick/internal/audio"
	"github.com/ujjwal313/boombrick/internal/platform"
)

// prefs is a settings store in memory.
type prefs struct {
	mu sync.Mutex
	m  map[string]string
}

func (p *prefs) String(key string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if v, ok := p.m[key]; ok {
		return v
	}
	return "Flat"
}

func (p *prefs) Set(key, value string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.m[key] = value
}

// rig is a Control with a fake output and a record of what it applied.
type rig struct {
	mu      sync.Mutex
	out     platform.Output
	device  string
	applied []*audio.EQ
	prefs   *prefs
	c       *Control
}

// newRig starts a Control with output out already plugged in.
func newRig(m map[string]string, out platform.Output) *rig {
	r := &rig{prefs: &prefs{m: m}, out: out}
	r.c = newControl(r.prefs, func() (platform.Output, string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.out, r.device
	}, func(q *audio.EQ) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.applied = append(r.applied, q)
	}, time.Second)
	return r
}

func (r *rig) plug(o platform.Output, device string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.out, r.device = o, device
}

// last is the last curve applied, and how many have been.
func (r *rig) last() (audio.Curve, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.applied) == 0 {
		return audio.Curve{}, 0
	}
	return r.applied[len(r.applied)-1].Curve(), len(r.applied)
}

var bass, treble = Presets[1].Curve, Presets[2].Curve

func TestControlFollowsTheOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(map[string]string{"eq.speaker": "Bass", "eq.headphones": "Treble"}, platform.OutputSpeaker)
		defer r.c.Close()
		synctest.Wait()
		if c, n := r.last(); c != bass || n != 1 {
			t.Fatalf("at start: %d applied, the last %v; want Bass", n, c)
		}
		if o, name := r.c.Output(); o != platform.OutputSpeaker || name != "Speaker" {
			t.Fatalf("Output() = %v %q", o, name)
		}
		select {
		case <-r.c.Ready():
		default:
			t.Fatal("the first answer didn't say so")
		}
		v := r.c.Version()

		time.Sleep(time.Second)
		synctest.Wait()
		if _, n := r.last(); n != 1 || r.c.Version() != v {
			t.Fatal("the same output was applied again")
		}

		r.plug(platform.OutputHeadphones, "")
		time.Sleep(time.Second)
		synctest.Wait()
		if c, _ := r.last(); c != treble || r.c.Version() == v {
			t.Fatalf("after plugging in: %v, version %d", c, r.c.Version())
		}
		if got := r.c.Setting(); got.Preset != "Treble" {
			t.Fatalf("Setting() = %+v, want the headphones'", got)
		}

		r.plug(platform.OutputBluetooth, "Buds")
		time.Sleep(time.Second)
		synctest.Wait()
		if c, _ := r.last(); c != (audio.Curve{}) {
			t.Fatalf("Bluetooth, never set: %v, want flat", c)
		}
		if _, name := r.c.Output(); name != "Buds" {
			t.Fatalf("Bluetooth called %q", name)
		}
	})
}

func TestSetSavesAndApplies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(map[string]string{}, platform.OutputHeadphones)
		defer r.c.Close()
		synctest.Wait()
		s, _ := r.c.Setting().WithBand(2, 3)
		r.c.Set(platform.OutputHeadphones, s)
		if c, _ := r.last(); c != (audio.Curve{0, 0, 3}) {
			t.Fatalf("applied %v", c)
		}
		if got := r.prefs.String("eq.headphones"); got != "Custom;0,0,3,0,0,0,0,0,0,0" {
			t.Fatalf("saved %q", got)
		}
		if got := r.prefs.String("eq.speaker"); got != "Flat" {
			t.Fatalf("the speaker's setting changed: %q", got)
		}
		r.c.Set(platform.OutputHeadphones, Setting{Preset: "Flat", Custom: s.Custom})
		r.mu.Lock()
		last := r.applied[len(r.applied)-1]
		r.mu.Unlock()
		if last != nil {
			t.Fatal("Flat gave filters")
		}
	})
}

func TestSetOfAnotherOutputIsOnlySaved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(map[string]string{}, platform.OutputHeadphones)
		defer r.c.Close()
		synctest.Wait()
		<-r.c.Ready() // the first answer
		_, n := r.last()
		v := r.c.Version()
		r.c.Set(platform.OutputSpeaker, Setting{Preset: "Bass"})
		if got := r.prefs.String("eq.speaker"); got != "Bass" {
			t.Fatalf("the speaker's setting is %q, want Bass", got)
		}
		if got := r.prefs.String("eq.headphones"); got != "Flat" {
			t.Fatalf("the headphones' setting changed: %q", got)
		}
		if _, m := r.last(); m != n {
			t.Fatalf("%d applied, a setting of another output was played", m-n)
		}
		r.c.Set(platform.OutputHeadphones, Setting{Preset: "Rock"})
		if got := r.prefs.String("eq.headphones"); got != "Rock" {
			t.Fatalf("saved %q", got)
		}
		if c, m := r.last(); m != n+1 || c != Presets[5].Curve {
			t.Fatalf("%d applied, the last %v; want Rock", m-n, c)
		}
		if r.c.Version() != v {
			t.Fatal("Set changed the version")
		}
		select {
		case <-r.c.Ready():
			t.Fatal("Set signalled Ready")
		default:
		}
	})
}

func TestCloseStopsAsking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(map[string]string{}, platform.OutputSpeaker)
		synctest.Wait()
		r.c.Close()
		r.c.Close() // twice is fine
		r.plug(platform.OutputHeadphones, "")
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if _, n := r.last(); n != 1 {
			t.Fatalf("%d applied after Close", n)
		}
	})
}
