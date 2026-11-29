// Package headset takes play, pause and skip from Bluetooth headphones and
// speakers, as the AVRCP commands their buttons send reach BlueZ, and gives
// them to the player.
//
// BlueZ hands a command to the media player registered with it, so Boombrick
// registers one (bluez.go) and keeps it told what plays: headphones send Play
// or Pause by that, and pause by themselves when an earbud comes out only
// while they know something plays. A command no player takes, BlueZ types as
// a media key on an input device it makes for the headphones, which keys.go
// reads.
package headset

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/ujjwal313/boombrick/internal/player"
)

// Player is what the headphones drive. *player.Player is one.
type Player interface {
	State() player.State
	Toggle()
	Next()
	Prev()
	Sleep() player.Sleep
	ResumeSleep(s player.Sleep)
}

var _ Player = (*player.Player)(nil)

// Command is a command headphones send, named as BlueZ's player is called.
type Command string

const (
	Play      Command = "Play"
	Pause     Command = "Pause"
	PlayPause Command = "PlayPause"
	Stop      Command = "Stop"
	Next      Command = "Next"
	Previous  Command = "Previous"
)

// echo is how soon the same command coming the other way, from BlueZ's player
// and as a key, counts as the same press.
const echo = 300 * time.Millisecond

// Controls gives the headphones' commands to a player, and keeps when they
// last paused it. Its methods are safe to call from any goroutine.
type Controls struct {
	p   Player
	log *slog.Logger
	now func() time.Time

	// Set by Start: stop ends the listening, and done closes once it has.
	stop    context.CancelFunc
	done    chan struct{}
	closing sync.Once // Close's wait for done

	mu      sync.Mutex
	last    Command // the last command, the way it came, and when
	lastVia string
	lastAt  time.Time
	paused  time.Time
	closed  bool // Close has begun
}

func newControls(p Player, log *slog.Logger, now func() time.Time) *Controls {
	return &Controls{p: p, log: log, now: now}
}

// Do carries out cmd, which came via "bluez" or "keys", and logs it. Play and
// Pause go by the player's state, so a Pause while paused does nothing; with
// nothing queued nothing is done. The same command coming the other way
// within echo is the same press, done once; an echo leaves the last press as
// it was, so it cannot make a later press look like one. Once Close has begun
// Do does nothing: BlueZ's calls each run on a goroutine of their own, and
// one may come in as the bus connection closes.
func (c *Controls) Do(cmd Command, via string) {
	now := c.now()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	again := cmd == c.last && via != c.lastVia && now.Sub(c.lastAt) < echo
	did := "ignored"
	if !again {
		c.last, c.lastVia, c.lastAt = cmd, via, now
		// Carried out under the lock, so that Close waits for it.
		did = c.do(cmd)
	}
	c.mu.Unlock()
	c.log.Info("headphone button", "command", string(cmd), "via", via, "did", did)
}

// Hold runs f with the headphones' commands held off: none is carried out
// while f runs, so f finds the player as the last command left it. f must not
// call the controls' own methods.
func (c *Controls) Hold(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f()
}

// do carries out cmd, with c.mu held.
func (c *Controls) do(cmd Command) string {
	s := c.p.State()
	if !s.Queued {
		return "ignored"
	}
	switch cmd {
	case Play:
		if !s.Playing {
			return c.play()
		}
	case Pause, Stop:
		if s.Playing {
			return c.pause()
		}
	case PlayPause:
		if !s.Playing {
			return c.play()
		}
		// As A does: during the sleep timer's fade a toggle only ends it.
		c.p.Toggle()
		if c.p.State().Playing {
			return "played"
		}
		c.paused = c.now()
		return "paused"
	case Next:
		c.p.Next()
		c.played()
		return "next"
	case Previous:
		c.p.Prev()
		c.played()
		return "previous"
	}
	return "ignored"
}

// played ends the headphones' pause, with c.mu held, if the music plays now:
// Next on the last song plays nothing, and the pause still stands.
func (c *Controls) played() {
	if c.p.State().Playing {
		c.paused = time.Time{}
	}
}

// play plays the player, with c.mu held. A pause the headphones made no
// longer stands, so a stop after this isn't taken for theirs.
func (c *Controls) play() string {
	c.p.Toggle()
	c.paused = time.Time{}
	return "played"
}

// pause pauses the player, with c.mu held, and keeps when. A Pause, as from
// an earbud coming out, always pauses: during the sleep timer's fade the first
// toggle only ends the fade, so a second one pauses, and a timer the first
// ended is set again.
func (c *Controls) pause() string {
	sleep := c.p.Sleep()
	c.p.Toggle()
	if c.p.State().Playing {
		c.p.Toggle()
	}
	if c.p.Sleep() != sleep {
		c.p.ResumeSleep(sleep)
	}
	c.paused = c.now()
	return "paused"
}

// Paused is when the headphones paused the player, while that pause stands:
// zero if they never have, or have played it since.
func (c *Controls) Paused() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.paused
}
