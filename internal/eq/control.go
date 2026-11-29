package eq

import (
	"sync"
	"time"

	"github.com/ujjwal313/boombrick/internal/audio"
	"github.com/ujjwal313/boombrick/internal/platform"
)

// every is how often Control asks which output is in use.
const every = 2 * time.Second

// Prefs keeps the settings. *settings.Settings is one.
type Prefs interface {
	String(key string) string
	Set(key, value string)
}

// Control keeps the player's equaliser on the curve of the output in use. It
// asks which output that is at once and then every 2 s, on a goroutine of its
// own, and applies that output's curve when it changes. Its methods are safe
// to call from any goroutine.
type Control struct {
	prefs  Prefs
	detect func() (platform.Output, string)
	apply  func(*audio.EQ)
	ready  chan struct{}
	stop   chan struct{}
	done   chan struct{}
	once   sync.Once

	mu      sync.Mutex
	out     platform.Output
	device  string
	known   bool // the output has been asked once
	version uint64
}

// NewControl starts watching the output with detect, as Outputs.Current
// answers, and hands each curve to apply, as Player.SetEQ takes it. Until
// the first answer nothing is applied, and the speaker's setting is shown.
func NewControl(prefs Prefs, detect func() (platform.Output, string), apply func(*audio.EQ)) *Control {
	return newControl(prefs, detect, apply, every)
}

func newControl(prefs Prefs, detect func() (platform.Output, string), apply func(*audio.EQ), every time.Duration) *Control {
	c := &Control{prefs: prefs, detect: detect, apply: apply,
		ready: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	go c.watch(every)
	return c
}

func (c *Control) watch(every time.Duration) {
	defer close(c.done)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		c.follow(c.detect())
		select {
		case <-c.stop:
			return
		case <-t.C:
		}
	}
}

// follow moves to output out, applying its curve, if it isn't the output
// already in use.
func (c *Control) follow(out platform.Output, device string) {
	c.mu.Lock()
	if c.known && out == c.out && device == c.device {
		c.mu.Unlock()
		return
	}
	c.out, c.device, c.known = out, device, true
	c.version++
	c.apply(audio.NewEQ(Parse(c.prefs.String(Key(out))).Curve()))
	c.mu.Unlock()
	select {
	case c.ready <- struct{}{}:
	default: // one is waiting already
	}
}

// Output is the output in use and how it is called on screen.
func (c *Control) Output() (platform.Output, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.out, Name(c.out, c.device)
}

// Setting is the equaliser of the output in use.
func (c *Control) Setting() Setting {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Parse(c.prefs.String(Key(c.out)))
}

// Set changes the equaliser of output out, the one the caller read its
// setting from. It is saved under that output; only when out is the output in
// use is it heard, from the engine's next chunk. Neither the version nor Ready
// change: only a change of output does.
func (c *Control) Set(out platform.Output, s Setting) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.prefs.Set(Key(out), s.String())
	if out == c.out {
		c.apply(audio.NewEQ(s.Curve()))
	}
}

// Version changes each time the output in use does.
func (c *Control) Version() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.version
}

// Ready receives a value when the output in use has changed.
func (c *Control) Ready() <-chan struct{} { return c.ready }

// Close stops the watching and waits for it.
func (c *Control) Close() {
	c.once.Do(func() { close(c.stop) })
	<-c.done
}
