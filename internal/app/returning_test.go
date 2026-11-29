package app

import (
	"testing"

	"github.com/ujjwal313/boombrick/internal/platform/input"
)

// The Equaliser, opened from the quick menu over Now Playing, goes back to it;
// opened over a tab, B closes it.
func TestAReturningOverlayGoesBackToWhereItOpened(t *testing.T) {
	s, _, np := testShell()
	eq := &page{name: "equaliser"}
	r := &returning{Screen: eq, shell: s, from: -1}
	at := s.add(overlay{button: input.None, screen: r})

	s.handle(press(input.Start), t0) // Now Playing
	r.open(at, t0)
	if s.open != at {
		t.Fatal("the overlay didn't open")
	}
	r.open(at, t0) // the quick menu opened it again, over itself
	s.handle(press(input.B), t0)
	if s.open != 0 {
		t.Fatalf("B went to overlay %d, want Now Playing", s.open)
	}
	if len(np.got) != 0 {
		t.Fatal("Now Playing heard B")
	}

	s.handle(press(input.B), t0) // closes Now Playing
	r.open(at, t0)
	s.handle(press(input.B), t0)
	if s.open >= 0 {
		t.Fatalf("opened over the tab, B left overlay %d open", s.open)
	}
}

// holder is an overlay that counts being opened afresh and being returned to.
type holder struct {
	page
	opened, returned int
}

func (h *holder) Opened()   { h.opened++ }
func (h *holder) Returned() { h.returned++ }

// B back to an overlay that starts afresh when opened doesn't start it again.
func TestAReturningOverlayLeavesWhereItWentBackToAsItWas(t *testing.T) {
	s, _, _ := testShell()
	h := &holder{}
	under := s.add(overlay{button: input.None, screen: h})
	r := &returning{Screen: &page{name: "equaliser"}, shell: s, from: -1}
	at := s.add(overlay{button: input.None, screen: r})

	s.openOverlay(under, t0)
	r.open(at, t0)
	s.handle(press(input.B), t0)
	if s.open != under {
		t.Fatalf("B went to overlay %d, want %d", s.open, under)
	}
	if h.opened != 1 || h.returned != 1 {
		t.Fatalf("opened %d times, returned %d; want 1 and 1", h.opened, h.returned)
	}
}
