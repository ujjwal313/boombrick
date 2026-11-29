package main

import "testing"

type closeFn func()

func (f closeFn) Close() { f() }

// The controls start once the take-back allows them, run once at a time, stop
// for a hand-over and stay stopped through it, start again if it fails, and
// never start again once Boombrick quits.
func TestHeadphones(t *testing.T) {
	starts, closes := 0, 0
	h := &headphones{start: func() closer { starts++; return closeFn(func() { closes++ }) }}
	h.on()
	if starts != 0 {
		t.Fatal("started before the take-back allowed it")
	}
	h.allow()
	h.on()
	if starts != 1 {
		t.Fatalf("started %d times, want once", starts)
	}
	h.handOver()
	h.handOver()
	if closes != 1 {
		t.Fatalf("closed %d times, want once", closes)
	}
	h.on() // a late start during the hand-over
	if starts != 1 {
		t.Fatal("started during a hand-over")
	}
	h.handedBack() // the hand-over failed
	if starts != 2 {
		t.Fatalf("started %d times, want again after a failed hand-over", starts)
	}
	h.end()
	if closes != 2 {
		t.Fatalf("closed %d times, want on quitting", closes)
	}
	h.on()
	if starts != 2 {
		t.Fatal("started again after quitting")
	}
}

// A hand-over that fails before the take-back has allowed the controls, or
// after it found a background player that wouldn't stop, starts nothing.
func TestHeadphonesWaitForTheTakeBack(t *testing.T) {
	starts := 0
	h := &headphones{start: func() closer { starts++; return closeFn(func() {}) }}
	h.handOver()
	h.handedBack()
	if starts != 0 {
		t.Fatal("a failed hand-over started the controls before the take-back allowed them")
	}
}

// With nothing to start, as off a device, the holder does nothing.
func TestHeadphonesWithNothingToStart(t *testing.T) {
	h := &headphones{}
	h.allow()
	h.handOver()
	h.handedBack()
	h.end()
}
