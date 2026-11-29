package app

import (
	"time"

	"github.com/ujjwal313/boombrick/internal/screens"
)

// returning is an overlay the quick menu opens over whatever is shown, which
// B takes back to the overlay it was opened over, if there was one, rather
// than to the tab under it. That overlay is shown as it was left.
type returning struct {
	screens.Screen
	shell *shell
	from  int // the overlay open when it opened, or -1
}

// open opens r, overlay at, remembering the overlay it opens over. Opened
// over itself, it keeps the one it had.
func (r *returning) open(at int, now time.Time) {
	if r.shell.open != at {
		r.from = r.shell.open
	}
	r.shell.openOverlay(at, now)
}

// Opened starts the screen afresh, if it does that.
func (r *returning) Opened() {
	if o, ok := r.Screen.(screens.Opener); ok {
		o.Opened()
	}
}

// Back lets the screen keep B first; otherwise it goes back to the overlay
// r was opened over.
func (r *returning) Back() bool {
	if b, ok := r.Screen.(screens.Backer); ok && b.Back() {
		return true
	}
	if r.from < 0 {
		return false
	}
	r.shell.showOverlay(r.from, time.Now())
	return true
}
