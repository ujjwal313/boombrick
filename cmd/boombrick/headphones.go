package main

import "sync"

// closer is what headphones starts: *headset.Controls is one.
type closer interface{ Close() }

// headphones runs the Bluetooth headphone controls while this process has the
// music: not while it is handed over, and never again once Boombrick quits.
type headphones struct {
	start func() closer // nil where there are none to run

	mu      sync.Mutex
	c       closer
	allowed bool // the take-back at launch left no background player
	handing bool // the music is being handed over
	ended   bool
}

// allow starts the controls once the take-back at launch has left no
// background player: until then nothing starts them, as one that wouldn't
// stop may still have its own.
func (h *headphones) allow() {
	h.mu.Lock()
	h.allowed = true
	h.mu.Unlock()
	h.on()
}

// on starts the controls, unless they run, aren't allowed yet, the music is
// being handed over or Boombrick is quitting.
func (h *headphones) on() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.c == nil && h.allowed && !h.handing && !h.ended && h.start != nil {
		h.c = h.start()
	}
}

// handOver stops the controls as the music is handed over. Nothing starts
// them again until handedBack, so a take-back finishing late can't.
func (h *headphones) handOver() {
	h.mu.Lock()
	h.handing = true
	h.mu.Unlock()
	h.off()
}

// handedBack starts the controls again after a hand-over that failed.
func (h *headphones) handedBack() {
	h.mu.Lock()
	h.handing = false
	h.mu.Unlock()
	h.on()
}

// end stops the controls for good, as Boombrick quits.
func (h *headphones) end() {
	h.mu.Lock()
	h.ended = true
	h.mu.Unlock()
	h.off()
}

// off stops the controls and waits for them.
func (h *headphones) off() {
	h.mu.Lock()
	c := h.c
	h.c = nil
	h.mu.Unlock()
	if c != nil {
		c.Close()
	}
}
