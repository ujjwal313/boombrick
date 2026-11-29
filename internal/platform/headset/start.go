package headset

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Options says where the controls look, and where they log.
type Options struct {
	Sys   string // the sysfs tree adapters are listed in, normally "/sys"
	Input string // the input devices' folder, normally "/dev/input"
	Log   *slog.Logger
}

// timing is how often the controls look and pass things on; tests shorten it.
type timing struct {
	follow   time.Duration // what plays is passed on to BlueZ
	rescan   time.Duration // the adapters and BlueZ are looked at again
	retryBus time.Duration // a system bus that failed is tried again
	keys     time.Duration // the input devices are looked through
}

var defaults = timing{follow: 500 * time.Millisecond, rescan: 15 * time.Second, retryBus: time.Minute, keys: 3 * time.Second}

// closeWait is how long Close waits for the bus and the keys to let go.
const closeWait = 2 * time.Second

// Start takes the headphones' commands for p until Close: from BlueZ, which
// is told what p plays, and from the media keys BlueZ types. Nothing is asked
// while o.Sys lists no Bluetooth adapter.
func Start(p Player, o Options) *Controls { return start(p, o, defaults) }

func start(p Player, o Options, t timing) *Controls {
	c := newControls(p, o.Log, time.Now)
	ctx, stop := context.WithCancel(context.Background())
	c.stop, c.done = stop, make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() { runBluez(ctx, c, o.Sys, t) })
	wg.Go(func() { runKeys(ctx, c, o.Sys, o.Input, t.keys) })
	go func() { wg.Wait(); close(c.done) }()
	return c
}

// Close stops taking commands: the player leaves BlueZ as its connection
// closes, and the keys are let go. A command being carried out is finished
// first, and none is after. It waits up to closeWait for the bus and the
// keys, and may be called more than once: a Close made while another waits
// waits with it, and the wait is said to have run out only once.
func (c *Controls) Close() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.stop()
	c.closing.Do(func() {
		select {
		case <-c.done:
		case <-time.After(closeWait):
			c.log.Warn("headphone controls didn't stop in time")
		}
	})
}
