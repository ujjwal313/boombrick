package headset

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/ujjwal313/boombrick/internal/platform"
	"github.com/ujjwal313/boombrick/internal/player"
)

// The player Boombrick shows BlueZ: MPRIS's player interface, whose methods
// BlueZ calls for the commands headphones send, and whose properties it reads
// what plays from.
const (
	playerPath  = dbus.ObjectPath("/org/boombrick/player")
	playerIface = "org.mpris.MediaPlayer2.Player"
	mediaIface  = "org.bluez.Media1"
	noTrack     = dbus.ObjectPath("/org/mpris/MediaPlayer2/TrackList/NoTrack")
)

// jumpAfter is how far the position may be from where BlueZ counts it before
// it is told again, as after a seek.
const jumpAfter = 2 * time.Second

// errBusGone is why serving ends when the bus closes the connection.
var errBusGone = errors.New("headset: the system bus went away")

// The errors the player's properties answer with.
var (
	errUnknownInterface = dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", nil)
	errUnknownProperty  = dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", nil)
	errReadOnly         = dbus.NewError("org.freedesktop.DBus.Error.PropertyReadOnly", nil)
)

// mpris is the player's methods, as BlueZ calls them.
type mpris struct{ c *Controls }

func (m mpris) Play() *dbus.Error      { m.c.Do(Play, "bluez"); return nil }
func (m mpris) Pause() *dbus.Error     { m.c.Do(Pause, "bluez"); return nil }
func (m mpris) PlayPause() *dbus.Error { m.c.Do(PlayPause, "bluez"); return nil }
func (m mpris) Stop() *dbus.Error      { m.c.Do(Stop, "bluez"); return nil }
func (m mpris) Next() *dbus.Error      { m.c.Do(Next, "bluez"); return nil }
func (m mpris) Previous() *dbus.Error  { m.c.Do(Previous, "bluez"); return nil }

// playerProps is the player's properties, as BlueZ reads them through
// org.freedesktop.DBus.Properties. They are replaced whole with each change
// and never changed in place, so a reader always gets one whole set.
type playerProps struct {
	mu  sync.Mutex
	all map[string]dbus.Variant
}

func (p *playerProps) set(all map[string]dbus.Variant) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.all = all
}

func (p *playerProps) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	if iface != playerIface {
		return dbus.Variant{}, errUnknownInterface
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	v, ok := p.all[name]
	if !ok {
		return dbus.Variant{}, errUnknownProperty
	}
	return v, nil
}

func (p *playerProps) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	if iface != playerIface {
		return nil, errUnknownInterface
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.all, nil
}

// Set refuses: BlueZ only reads the properties.
func (p *playerProps) Set(iface, name string, _ dbus.Variant) *dbus.Error {
	if iface != playerIface {
		return errUnknownInterface
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.all[name]; !ok {
		return errUnknownProperty
	}
	return errReadOnly
}

// runBluez keeps the player registered with BlueZ while sys lists a Bluetooth
// adapter, until ctx ends. A system bus that fails is tried again after
// retryBus, said in the log the first time.
func runBluez(ctx context.Context, c *Controls, sys string, t timing) {
	said := false
	for ctx.Err() == nil {
		wait := t.rescan
		if platform.HasBluetooth(sys) {
			// Once ctx has ended, an error is only the connection closing
			// with it.
			if err := serveBluez(ctx, c, sys, t); err != nil && ctx.Err() == nil {
				wait = t.retryBus
				if !said {
					said = true
					c.log.Info("headphone controls: no system bus", "err", err)
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

// serveBluez serves the player on a connection of its own until ctx ends or
// sys lists no adapter any more, both nil, or the bus fails.
func serveBluez(ctx context.Context, c *Controls, sys string, t timing) error {
	conn, err := dbus.ConnectSystemBus(dbus.WithContext(ctx))
	if err != nil {
		return err
	}
	defer conn.Close() // which unregisters the player
	if err := conn.Export(mpris{c}, playerPath, playerIface); err != nil {
		return err
	}
	s := c.p.State()
	served := &playerProps{all: properties(s)}
	if err := conn.Export(served, playerPath, "org.freedesktop.DBus.Properties"); err != nil {
		return err
	}
	b := &bluez{conn: conn, log: c.log, warned: map[dbus.ObjectPath]bool{}}
	was, told := shownOf(s), position{s.Elapsed, time.Now(), s.Playing}
	tick := time.NewTicker(t.follow)
	defer tick.Stop()
	var next time.Time
	for {
		if at := time.Now(); !at.Before(next) {
			next = at.Add(t.rescan)
			if !platform.HasBluetooth(sys) {
				return nil // the bus is let go until an adapter is back
			}
			rs := c.p.State()
			if b.register(ctx, rs) {
				// BlueZ counts from 0 or from the position the details came
				// with, whichever it took last, so it is told where it is.
				all := properties(rs)
				served.set(all)
				if err := emit(conn, all, "Position"); err != nil {
					return errBusGone
				}
				told = position{rs.Elapsed, time.Now(), rs.Playing}
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-conn.Context().Done():
			return errBusGone
		case <-tick.C:
		}
		s := c.p.State()
		cur, at := shownOf(s), time.Now()
		names, jumped := changed(was, cur), told.jumped(s, at)
		if len(names) == 0 && !jumped {
			continue
		}
		all := properties(s)
		served.set(all)
		if len(names) > 0 {
			if err := emit(conn, all, names...); err != nil {
				return errBusGone
			}
		}
		if cur.status != was.status {
			// BlueZ holds its count where it had got to as it pauses, and
			// counts on from there as it plays.
			told = position{told.counted(at), at, s.Playing}
		}
		// BlueZ counts the position on by itself, and passes each new one on
		// to the headphones as a seek. A new track's details start its count
		// again at 0, so then it is told the position only if the track is
		// not at the start, as it is after a jump, as from a seek. It goes
		// in a signal of its own, after the track's details: a signal's
		// properties come in any order.
		if slices.Contains(names, "Metadata") {
			told = position{0, at, s.Playing}
			jumped = told.jumped(s, at)
		}
		if jumped {
			if err := emit(conn, all, "Position"); err != nil {
				return errBusGone
			}
			told = position{s.Elapsed, at, s.Playing}
		}
		was = cur
	}
}

// emit tells BlueZ that the properties names have changed to their values in
// all.
func emit(conn *dbus.Conn, all map[string]dbus.Variant, names ...string) error {
	changes := make(map[string]dbus.Variant, len(names))
	for _, name := range names {
		changes[name] = all[name]
	}
	return conn.Emit(playerPath, "org.freedesktop.DBus.Properties.PropertiesChanged", playerIface, changes, []string{})
}

// bluez is the player's registrations with BlueZ's adapters.
type bluez struct {
	conn   *dbus.Conn
	log    *slog.Logger
	owner  string                   // BlueZ's unique name on the bus, which changes when it starts again
	warned map[dbus.ObjectPath]bool // refused, and said so
}

// register registers the player, as s finds it, with each adapter's media
// service, at every look: BlueZ started again has forgotten every
// registration, and an adapter gone and back its own, even between two
// looks. A media service that has the player already says so, which isn't
// logged. It reports whether an adapter took the player just now.
func (b *bluez) register(ctx context.Context, s player.State) (took bool) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var owner string
	if err := b.conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, "org.bluez").Store(&owner); err != nil {
		owner = "" // BlueZ isn't running
	}
	if owner != b.owner {
		b.owner = owner
		clear(b.warned)
	}
	if owner == "" {
		return false
	}
	var objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	if err := b.conn.Object("org.bluez", "/").CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&objects); err != nil {
		return false
	}
	initial := properties(s)
	for _, path := range adapters(objects) {
		err := b.conn.Object("org.bluez", path).CallWithContext(ctx, mediaIface+".RegisterPlayer", 0, playerPath, initial).Err
		var e dbus.Error
		switch {
		case err == nil:
			took = true
			b.log.Info("headphone controls registered with BlueZ", "adapter", string(path))
		case errors.As(err, &e) && e.Name == "org.bluez.Error.AlreadyExists":
			// registered already
		case !b.warned[path]:
			b.warned[path] = true
			b.log.Warn("register headphone controls with BlueZ", "adapter", string(path), "err", err)
		}
	}
	return took
}

// adapters is the paths of the objects with a media service, in order.
func adapters(objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant) []dbus.ObjectPath {
	var out []dbus.ObjectPath
	for path, ifaces := range objects {
		if _, ok := ifaces[mediaIface]; ok {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}

// shown is what the player shows BlueZ but its position, to tell when it
// changes.
type shown struct {
	status, loop    string
	shuffle, queued bool
	track           player.Track
	title           string // what a station says is playing
	duration        time.Duration
	index           int
}

func shownOf(s player.State) shown {
	return shown{status: status(s), loop: loop(s.Repeat), shuffle: s.Shuffle, queued: s.Queued,
		track: s.Track, title: s.LiveTitle, duration: s.Duration, index: s.Index}
}

// changed is the names of the properties that differ between was and now.
func changed(was, now shown) []string {
	var out []string
	if was.status != now.status {
		out = append(out, "PlaybackStatus")
	}
	if was.loop != now.loop {
		out = append(out, "LoopStatus")
	}
	if was.shuffle != now.shuffle {
		out = append(out, "Shuffle")
	}
	if was.queued != now.queued {
		out = append(out, "CanPlay", "CanPause", "CanGoNext", "CanGoPrevious")
	}
	if was.track != now.track || was.title != now.title || was.duration != now.duration || was.index != now.index {
		out = append(out, "Metadata")
	}
	return out
}

// position is what BlueZ counts the position from: where, as it was last told
// or held it, when, and whether it is playing, so counting on.
type position struct {
	elapsed time.Duration
	at      time.Time
	playing bool
}

// counted is where BlueZ, told p, counts the position at now.
func (p position) counted(now time.Time) time.Duration {
	if p.playing {
		return p.elapsed + now.Sub(p.at)
	}
	return p.elapsed
}

// jumped reports whether s's position is more than jumpAfter from where
// BlueZ, told p, counts it at now.
func (p position) jumped(s player.State, now time.Time) bool {
	d := s.Elapsed - p.counted(now)
	return d > jumpAfter || d < -jumpAfter
}

// properties is the player's properties for s. There is no Volume: BlueZ may
// take a player's volume for the headphones' own.
func properties(s player.State) map[string]dbus.Variant {
	v := dbus.MakeVariant
	return map[string]dbus.Variant{
		"PlaybackStatus": v(status(s)),
		"LoopStatus":     v(loop(s.Repeat)),
		"Shuffle":        v(s.Shuffle),
		"Metadata":       v(metadata(s)),
		"Position":       v(s.Elapsed.Microseconds()),
		"Rate":           v(1.0),
		"MinimumRate":    v(1.0),
		"MaximumRate":    v(1.0),
		"CanGoNext":      v(s.Queued),
		"CanGoPrevious":  v(s.Queued),
		"CanPlay":        v(s.Queued),
		"CanPause":       v(s.Queued),
		"CanSeek":        v(false),
		"CanControl":     v(true),
	}
}

func status(s player.State) string {
	switch {
	case !s.Queued:
		return "Stopped"
	case s.Playing:
		return "Playing"
	}
	return "Paused"
}

func loop(r player.Repeat) string {
	switch r {
	case player.RepeatOne:
		return "Track"
	case player.RepeatAll:
		return "Playlist"
	}
	return "None"
}

// metadata is what plays, as MPRIS names it: headphones, car stereos and
// watches show it.
func metadata(s player.State) map[string]dbus.Variant {
	if !s.Queued {
		return map[string]dbus.Variant{"mpris:trackid": dbus.MakeVariant(noTrack)}
	}
	t := s.Track
	m := map[string]dbus.Variant{
		"mpris:trackid":     dbus.MakeVariant(dbus.ObjectPath("/org/boombrick/track/" + strconv.Itoa(max(s.Index, 0)))),
		"xesam:trackNumber": dbus.MakeVariant(int32(s.Index + 1)),
	}
	title := t.Title
	if s.LiveTitle != "" {
		title = s.LiveTitle // what a station says is playing
	}
	if title != "" {
		m["xesam:title"] = dbus.MakeVariant(title)
	}
	if t.Artist != "" {
		m["xesam:artist"] = dbus.MakeVariant([]string{t.Artist})
	}
	if t.Album != "" {
		m["xesam:album"] = dbus.MakeVariant(t.Album)
	}
	if s.Duration > 0 {
		m["mpris:length"] = dbus.MakeVariant(s.Duration.Microseconds())
	}
	return m
}
