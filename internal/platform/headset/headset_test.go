package headset

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ujjwal313/boombrick/internal/player"
)

// fakePlayer plays and pauses as asked, and counts what it is asked. With
// fading set, the next Toggle plays on and ends the sleep timer, as during
// the timer's fade. Next and Prev start the song they move to, except Next on
// the last song (atEnd), which does nothing, as the player's does.
type fakePlayer struct {
	mu                    sync.Mutex
	st                    player.State
	fading, atEnd         bool
	sleep                 player.Sleep
	resumed               []player.Sleep
	toggled, nexts, prevs int
}

func (f *fakePlayer) State() player.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st
}

func (f *fakePlayer) Toggle() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.toggled++
	switch {
	case f.fading:
		f.sleep = player.Sleep{}
	case f.st.Queued:
		f.st.Playing = !f.st.Playing
	}
	f.fading = false
}

func (f *fakePlayer) Next() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nexts++
	if f.st.Queued && !f.atEnd {
		f.st.Playing = true
	}
}

func (f *fakePlayer) Prev() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prevs++
	if f.st.Queued {
		f.st.Playing = true
	}
}

func (f *fakePlayer) Sleep() player.Sleep {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sleep
}

func (f *fakePlayer) ResumeSleep(s player.Sleep) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sleep, f.resumed = s, append(f.resumed, s)
}

// set changes what the player plays, as the next song does.
func (f *fakePlayer) set(s player.State) { f.mu.Lock(); f.st = s; f.mu.Unlock() }

func (f *fakePlayer) counts() (toggled, nexts, prevs int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.toggled, f.nexts, f.prevs
}

// syncBuffer is a log the controls' goroutines may write to at once.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// clock is a time the test moves on by hand.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

var (
	playing = player.State{Queued: true, Playing: true, Count: 3}
	paused  = player.State{Queued: true, Count: 3}
)

func controls(p *fakePlayer, log *syncBuffer, clk *clock) *Controls {
	return newControls(p, slog.New(slog.NewTextHandler(log, nil)), clk.now)
}

func TestCommands(t *testing.T) {
	for _, c := range []struct {
		name                  string
		st                    player.State
		cmd                   Command
		toggled, nexts, prevs int
		did                   string
	}{
		{"play while paused", paused, Play, 1, 0, 0, "played"},
		{"play while playing", playing, Play, 0, 0, 0, "ignored"},
		{"pause while playing", playing, Pause, 1, 0, 0, "paused"},
		{"pause while paused", paused, Pause, 0, 0, 0, "ignored"},
		{"stop while playing", playing, Stop, 1, 0, 0, "paused"},
		{"toggle while playing", playing, PlayPause, 1, 0, 0, "paused"},
		{"toggle while paused", paused, PlayPause, 1, 0, 0, "played"},
		{"next", paused, Next, 0, 1, 0, "next"},
		{"previous", playing, Previous, 0, 0, 1, "previous"},
		{"nothing queued", player.State{}, PlayPause, 0, 0, 0, "ignored"},
		{"nothing queued, next", player.State{}, Next, 0, 0, 0, "ignored"},
		{"fast forward", playing, Command("FastForward"), 0, 0, 0, "ignored"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := &fakePlayer{st: c.st}
			var log syncBuffer
			controls(p, &log, &clock{t: time.Unix(1000, 0)}).Do(c.cmd, "bluez")
			if toggled, nexts, prevs := p.counts(); toggled != c.toggled || nexts != c.nexts || prevs != c.prevs {
				t.Errorf("toggled %d, next %d, previous %d; want %d, %d, %d", toggled, nexts, prevs, c.toggled, c.nexts, c.prevs)
			}
			s := log.String()
			if !strings.Contains(s, "did="+c.did) || !strings.Contains(s, "via=bluez") || !strings.Contains(s, "headphone button") {
				t.Errorf("the log says %q, want did=%s via bluez", s, c.did)
			}
		})
	}
}

// The same press coming both ways, from BlueZ's player and as a key, is done
// once; two presses the same way are two, however quick.
func TestTheSamePressBothWaysCountsOnce(t *testing.T) {
	p := &fakePlayer{st: playing}
	var log syncBuffer
	clk := &clock{t: time.Unix(1000, 0)}
	c := controls(p, &log, clk)
	c.Do(PlayPause, "bluez")
	clk.add(100 * time.Millisecond)
	c.Do(PlayPause, "keys")
	if toggled, _, _ := p.counts(); toggled != 1 {
		t.Fatalf("toggled %d times for one press both ways", toggled)
	}
	clk.add(400 * time.Millisecond)
	c.Do(PlayPause, "keys")
	if toggled, _, _ := p.counts(); toggled != 2 {
		t.Fatalf("toggled %d times, want a second press counted", toggled)
	}
	c.Do(Next, "bluez")
	clk.add(50 * time.Millisecond)
	c.Do(Next, "bluez")
	if _, nexts, _ := p.counts(); nexts != 2 {
		t.Fatalf("next %d times for two quick presses", nexts)
	}
}

// An echo does not restart the window: a press that came both ways, then the
// next press the same way, is two presses even when the echo fell between.
func TestEchoDoesNotRestartTheWindow(t *testing.T) {
	p := &fakePlayer{st: playing}
	var log syncBuffer
	clk := &clock{t: time.Unix(1000, 0)}
	c := controls(p, &log, clk)
	c.Do(PlayPause, "bluez")
	clk.add(10 * time.Millisecond)
	c.Do(PlayPause, "keys")
	clk.add(190 * time.Millisecond)
	c.Do(PlayPause, "bluez")
	clk.add(10 * time.Millisecond)
	c.Do(PlayPause, "keys")
	if toggled, _, _ := p.counts(); toggled != 2 {
		t.Fatalf("toggled %d times, want 2 presses", toggled)
	}
}

// A Pause during the sleep timer's fade, as from an earbud coming out,
// pauses, and the timer the fade's end took away is set again. Play/pause
// there plays on, as A does, and keeps no pause.
func TestAPauseDuringTheSleepFadePauses(t *testing.T) {
	timer := player.Sleep{Mode: player.Sleep30, At: time.Unix(2000, 0)}
	p := &fakePlayer{st: playing, fading: true, sleep: timer}
	var log syncBuffer
	clk := &clock{t: time.Unix(1000, 0)}
	c := controls(p, &log, clk)
	c.Do(Pause, "bluez")
	if p.State().Playing || !c.Paused().Equal(clk.now()) {
		t.Fatalf("playing %v, paused at %v; want paused at %v", p.State().Playing, c.Paused(), clk.now())
	}
	if p.Sleep() != timer {
		t.Fatalf("sleep timer %+v, want %+v set again", p.Sleep(), timer)
	}

	p = &fakePlayer{st: playing, fading: true, sleep: timer}
	c = controls(p, &log, clk)
	c.Do(PlayPause, "bluez")
	if !p.State().Playing || !c.Paused().IsZero() {
		t.Fatalf("play/pause during the fade: playing %v, paused at %v; want it playing on, no pause kept", p.State().Playing, c.Paused())
	}
}

// Next on the last song plays nothing, so the headphones' pause still stands.
func TestNextOnTheLastSongKeepsThePause(t *testing.T) {
	p := &fakePlayer{st: playing, atEnd: true}
	var log syncBuffer
	clk := &clock{t: time.Unix(1000, 0)}
	c := controls(p, &log, clk)
	c.Do(Pause, "bluez")
	at := c.Paused()
	clk.add(time.Second)
	c.Do(Next, "bluez")
	if !c.Paused().Equal(at) || p.State().Playing {
		t.Fatalf("after Next on the last song: paused at %v, playing %v; want the pause at %v to stand", c.Paused(), p.State().Playing, at)
	}
}

// The headphones' pause stands until they play the music again: Play, Next or
// Previous ends it, so a stop after them isn't taken for theirs.
func TestAPauseStandsUntilAPlay(t *testing.T) {
	var log syncBuffer
	clk := &clock{t: time.Unix(1000, 0)}
	for _, cmd := range []Command{Play, PlayPause, Next, Previous} {
		p := &fakePlayer{st: playing}
		c := controls(p, &log, clk)
		if !c.Paused().IsZero() {
			t.Fatal("a pause kept before any command")
		}
		c.Do(Pause, "bluez")
		if !c.Paused().Equal(clk.now()) {
			t.Fatalf("paused at %v, want %v", c.Paused(), clk.now())
		}
		clk.add(time.Second)
		c.Do(cmd, "bluez")
		if !c.Paused().IsZero() {
			t.Errorf("after %s the pause still stands, at %v", cmd, c.Paused())
		}
	}
}

// Closed, the controls do nothing, as for a call from BlueZ that came just as
// they closed.
func TestNothingIsDoneAfterClose(t *testing.T) {
	p := &fakePlayer{st: playing}
	var log syncBuffer
	c := start(p, Options{Sys: t.TempDir(), Input: t.TempDir(), Log: logger(&log)}, quick)
	c.Close()
	c.Do(PlayPause, "bluez")
	if toggled, _, _ := p.counts(); toggled != 0 {
		t.Fatalf("toggled %d times after Close", toggled)
	}
	if s := log.String(); s != "" {
		t.Fatalf("the log says %q after Close", s)
	}
}

// Hold keeps commands from being carried out until it returns.
func TestHoldHoldsOffCommands(t *testing.T) {
	p := &fakePlayer{st: playing}
	var log syncBuffer
	c := controls(p, &log, &clock{t: time.Unix(1000, 0)})
	held, let := make(chan struct{}), make(chan struct{})
	go c.Hold(func() { close(held); <-let })
	<-held
	pressed := make(chan struct{})
	go func() { c.Do(Pause, "bluez"); close(pressed) }()
	select {
	case <-pressed:
		t.Fatal("a command was carried out during Hold")
	case <-time.After(50 * time.Millisecond):
	}
	close(let)
	<-pressed
	if toggled, _, _ := p.counts(); toggled != 1 {
		t.Fatalf("toggled %d times once Hold returned, want 1", toggled)
	}
}
