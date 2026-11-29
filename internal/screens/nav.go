package screens

import (
	"time"

	"github.com/ujjwal313/boombrick/internal/ui/widgets"
)

// AddedToQueue is the toast shown after something is added to the queue.
const AddedToQueue = "Added to queue"

// Scanning is the toast shown when a rescan is asked for.
const Scanning = "Scanning the SD card"

// Nav lets a screen open and close pages on its tab and show toasts.
type Nav interface {
	// Push opens s on top of the current tab.
	Push(s Screen)
	// Pop closes the current tab's top page.
	Pop()
	// Toast shows msg above the hint bar for a moment.
	Toast(msg string)
}

// Backer is a screen that sometimes uses B itself, as the Queue does to
// cancel a move. Back reports whether it did; if not, B goes back as usual.
type Backer interface {
	Back() bool
}

// DownloadsTab is the Downloads tab's ID.
const DownloadsTab = widgets.TabDownloads

// Tabber is a Nav that can show another tab, as the app's does.
type Tabber interface {
	ShowTab(t int)
}

// OpenDownloads shows the Downloads tab, as the offline screens' Open
// Downloads does; it reports false when nav can't, or YouTube is switched off.
func OpenDownloads(nav Nav) bool {
	t, ok := nav.(Tabber)
	ok = ok && DownloadsOn()
	if ok {
		t.ShowTab(DownloadsTab)
	}
	return ok
}

// Opener is a screen that wants to know each time its overlay opens, to drop
// state left from the last time it was shown.
type Opener interface {
	Opened()
}

// Returner is a screen that wants to know when it is shown again, as another
// overlay closes back onto it, without being opened afresh.
type Returner interface {
	Returned()
}

// Ticking is a screen that shows a time moving on by itself, as the sleep
// timer's time left, even with no music playing. Due reports when what it
// shows next changes after t, so a frame is drawn then.
type Ticking interface {
	Due(t time.Time) (time.Time, bool)
}
