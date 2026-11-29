package headset

import (
	"bufio"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/ujjwal313/boombrick/internal/player"
)

var song = player.State{Queued: true, Playing: true, Index: 2, Count: 5, Elapsed: 30 * time.Second, Duration: 3 * time.Minute,
	Repeat: player.RepeatAll, Track: player.Track{Path: "/m/lumen.flac", Title: "Lumen", Artist: "Kite", Album: "Paper Sky"}}

func TestProperties(t *testing.T) {
	props := properties(song)
	for name, want := range map[string]any{
		"PlaybackStatus": "Playing", "LoopStatus": "Playlist", "Shuffle": false, "Position": int64(30_000_000),
		"CanPlay": true, "CanPause": true, "CanGoNext": true, "CanGoPrevious": true, "CanSeek": false, "CanControl": true,
	} {
		if got := props[name].Value(); got != want {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	if _, ok := props["Volume"]; ok {
		t.Error("a Volume property: BlueZ may take it for the headphones' own volume")
	}
	meta := props["Metadata"].Value().(map[string]dbus.Variant)
	for key, want := range map[string]any{
		"mpris:trackid": dbus.ObjectPath("/org/boombrick/track/2"), "xesam:title": "Lumen", "xesam:album": "Paper Sky",
		"mpris:length": int64(180_000_000), "xesam:trackNumber": int32(3),
	} {
		if got := meta[key].Value(); got != want {
			t.Errorf("%s = %v, want %v", key, got, want)
		}
	}
	if got, _ := meta["xesam:artist"].Value().([]string); len(got) != 1 || got[0] != "Kite" {
		t.Errorf("xesam:artist = %v, want [Kite]", got)
	}

	// A station shows what it says is playing, and has no length.
	station := player.State{Queued: true, Playing: true, Count: 1, LiveTitle: "Kite - Ember",
		Track: player.Track{Title: "Radio Paper", Stream: "http://radio.example/live", StationID: "abc"}}
	meta = properties(station)["Metadata"].Value().(map[string]dbus.Variant)
	if got := meta["xesam:title"].Value(); got != "Kite - Ember" {
		t.Errorf("a station's title = %v, want what it says is playing", got)
	}
	if _, ok := meta["mpris:length"]; ok {
		t.Error("a station has a length")
	}

	// Nothing queued is stopped, with no track and nothing to do.
	props = properties(player.State{})
	if props["PlaybackStatus"].Value() != "Stopped" || props["CanPlay"].Value() != false || props["CanGoNext"].Value() != false {
		t.Errorf("nothing queued: %v, can play %v, can go next %v", props["PlaybackStatus"].Value(), props["CanPlay"].Value(), props["CanGoNext"].Value())
	}
	meta = props["Metadata"].Value().(map[string]dbus.Variant)
	if len(meta) != 1 || meta["mpris:trackid"].Value() != noTrack {
		t.Errorf("nothing queued: metadata %v", meta)
	}
}

// BlueZ reads the properties, and can change none of them.
func TestPlayerProps(t *testing.T) {
	p := &playerProps{all: properties(song)}
	if v, err := p.Get(playerIface, "PlaybackStatus"); err != nil || v.Value() != "Playing" {
		t.Errorf("PlaybackStatus = %v, %v", v, err)
	}
	if all, err := p.GetAll(playerIface); err != nil || len(all) != 14 || all["Shuffle"].Value() != false {
		t.Errorf("all the properties: %v, %v", all, err)
	}
	_, noVolume := p.Get(playerIface, "Volume")
	_, other := p.Get("org.example.Other", "PlaybackStatus")
	_, otherAll := p.GetAll("org.example.Other")
	for _, c := range []struct {
		err  *dbus.Error
		want string
	}{
		{noVolume, "org.freedesktop.DBus.Error.UnknownProperty"},
		{other, "org.freedesktop.DBus.Error.UnknownInterface"},
		{otherAll, "org.freedesktop.DBus.Error.UnknownInterface"},
		{p.Set(playerIface, "Shuffle", dbus.MakeVariant(true)), "org.freedesktop.DBus.Error.PropertyReadOnly"},
		{p.Set(playerIface, "Volume", dbus.MakeVariant(1.0)), "org.freedesktop.DBus.Error.UnknownProperty"},
		{p.Set("org.example.Other", "Shuffle", dbus.MakeVariant(true)), "org.freedesktop.DBus.Error.UnknownInterface"},
	} {
		if c.err == nil || c.err.Name != c.want {
			t.Errorf("got %v, want %s", c.err, c.want)
		}
	}
}

func TestChanged(t *testing.T) {
	was := shownOf(song)
	if got := changed(was, was); len(got) != 0 {
		t.Errorf("nothing changed, yet %v", got)
	}
	pausedSong := song
	pausedSong.Playing = false
	if got := changed(was, shownOf(pausedSong)); !slices.Equal(got, []string{"PlaybackStatus"}) {
		t.Errorf("paused: %v", got)
	}
	next := song
	next.Index, next.Track.Title = 3, "Ember"
	if got := changed(was, shownOf(next)); !slices.Equal(got, []string{"Metadata"}) {
		t.Errorf("the next song: %v", got)
	}
	retitled := song
	retitled.LiveTitle = "Kite - Ember"
	if got := changed(was, shownOf(retitled)); !slices.Equal(got, []string{"Metadata"}) {
		t.Errorf("a station's new title: %v", got)
	}
	want := []string{"PlaybackStatus", "LoopStatus", "CanPlay", "CanPause", "CanGoNext", "CanGoPrevious", "Metadata"}
	if got := changed(was, shownOf(player.State{})); !slices.Equal(got, want) {
		t.Errorf("the queue emptied: %v, want %v", got, want)
	}
}

func TestJumped(t *testing.T) {
	at := time.Unix(1000, 0)
	told := position{elapsed: 30 * time.Second, at: at, playing: true}
	s := song
	s.Elapsed = 40 * time.Second
	if told.jumped(s, at.Add(10*time.Second)) {
		t.Error("playing on as BlueZ counts it is a jump")
	}
	s.Elapsed = 90 * time.Second
	if !told.jumped(s, at.Add(10*time.Second)) {
		t.Error("a seek forward isn't a jump")
	}
	still := position{elapsed: 30 * time.Second, at: at}
	s.Elapsed = 30*time.Second + 500*time.Millisecond
	if still.jumped(s, at.Add(time.Minute)) {
		t.Error("paused, BlueZ doesn't count on, yet it jumped")
	}
	s.Elapsed = 0
	if !still.jumped(s, at.Add(time.Minute)) {
		t.Error("back to the start isn't a jump")
	}
}

// withAdapter is a sysfs tree that lists a Bluetooth adapter.
func withAdapter(t *testing.T) string {
	sys := t.TempDir()
	if err := os.MkdirAll(filepath.Join(sys, "class", "bluetooth", "hci0"), 0o755); err != nil {
		t.Fatal(err)
	}
	return sys
}

var quick = timing{follow: 10 * time.Millisecond, rescan: 20 * time.Millisecond, retryBus: 20 * time.Millisecond, keys: 20 * time.Millisecond}

func logger(b *syncBuffer) *slog.Logger { return slog.New(slog.NewTextHandler(b, nil)) }

// With no adapter listed, as with Bluetooth off, nothing is asked.
func TestNoAdapterAsksNothing(t *testing.T) {
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path="+filepath.Join(t.TempDir(), "no-bus"))
	var log syncBuffer
	c := start(&fakePlayer{st: song}, Options{Sys: t.TempDir(), Input: t.TempDir(), Log: logger(&log)}, quick)
	time.Sleep(150 * time.Millisecond)
	c.Close()
	if s := log.String(); s != "" {
		t.Fatalf("logged %q with no adapter", s)
	}
}

// Without a system bus the controls say so once, however often they try.
func TestNoBusIsSaidOnce(t *testing.T) {
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path="+filepath.Join(t.TempDir(), "no-bus"))
	var log syncBuffer
	c := start(&fakePlayer{st: song}, Options{Sys: withAdapter(t), Input: t.TempDir(), Log: logger(&log)}, quick)
	time.Sleep(150 * time.Millisecond)
	c.Close()
	if n := strings.Count(log.String(), "headphone controls: no system bus"); n != 1 {
		t.Fatalf("said %d times there is no bus: %q", n, log.String())
	}
}

// startBus starts a private bus as the test's system bus, and returns its
// address and what kills it. It needs dbus-daemon.
func startBus(t *testing.T) (string, func()) {
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon")
	}
	addr := "unix:path=" + filepath.Join(t.TempDir(), "bus")
	cmd := exec.Command(daemon, "--session", "--nofork", "--nopidfile", "--print-address", "--address="+addr)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	kill := func() { cmd.Process.Kill(); cmd.Wait() }
	t.Cleanup(kill)
	if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
		t.Fatalf("dbus-daemon didn't start: %v", err)
	}
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", addr)
	return addr, kill
}

// fakeBluez is BlueZ as the controls see it: one adapter, whose media service
// keeps the players registered with it. Like BlueZ, it refuses a second
// registration of the same player with AlreadyExists.
type fakeBluez struct {
	conn *dbus.Conn
	mu   sync.Mutex
	regs []registration  // every registration it took
	held map[string]bool // the players it holds, by sender and path
}

type registration struct {
	sender dbus.Sender
	path   dbus.ObjectPath
	props  map[string]dbus.Variant
}

// objectManager lists the adapter.
type objectManager struct{}

func (objectManager) GetManagedObjects() (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, *dbus.Error) {
	return map[dbus.ObjectPath]map[string]map[string]dbus.Variant{
		"/org/bluez/hci0": {"org.bluez.Adapter1": {}, "org.bluez.Media1": {}},
	}, nil
}

// media is the adapter's media service.
type media struct{ b *fakeBluez }

func (m media) RegisterPlayer(sender dbus.Sender, path dbus.ObjectPath, props map[string]dbus.Variant) *dbus.Error {
	m.b.mu.Lock()
	defer m.b.mu.Unlock()
	key := string(sender) + string(path)
	if m.b.held[key] {
		return dbus.NewError("org.bluez.Error.AlreadyExists", []any{"Already Exists"})
	}
	m.b.held[key] = true
	m.b.regs = append(m.b.regs, registration{sender, path, props})
	return nil
}

// newFakeBluez connects to the bus at addr and takes BlueZ's name.
func newFakeBluez(t *testing.T, addr string) *fakeBluez {
	conn, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	b := &fakeBluez{conn: conn, held: map[string]bool{}}
	if err := conn.Export(objectManager{}, "/", "org.freedesktop.DBus.ObjectManager"); err != nil {
		t.Fatal(err)
	}
	if err := conn.Export(media{b}, "/org/bluez/hci0", mediaIface); err != nil {
		t.Fatal(err)
	}
	if reply, err := conn.RequestName("org.bluez", dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("take BlueZ's name: %v, %v", reply, err)
	}
	return b
}

func (b *fakeBluez) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.regs)
}

// forget lets go of every player, as BlueZ does for an adapter that goes.
func (b *fakeBluez) forget() {
	b.mu.Lock()
	defer b.mu.Unlock()
	clear(b.held)
}

// registered waits for the controls to register, and returns the first
// registration.
func (b *fakeBluez) registered(t *testing.T) registration {
	t.Helper()
	return b.nth(t, 1)
}

// nth waits for the nth registration BlueZ takes, and returns it.
func (b *fakeBluez) nth(t *testing.T, n int) registration {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		b.mu.Lock()
		if len(b.regs) >= n {
			r := b.regs[n-1]
			b.mu.Unlock()
			return r
		}
		b.mu.Unlock()
	}
	t.Fatalf("the controls registered with BlueZ %d times, want %d", b.count(), n)
	return registration{}
}

// listen has BlueZ hear the signals of the player sender serves.
func (b *fakeBluez) listen(t *testing.T, sender dbus.Sender) <-chan *dbus.Signal {
	t.Helper()
	signals := make(chan *dbus.Signal, 32)
	b.conn.Signal(signals)
	if err := b.conn.AddMatchSignal(dbus.WithMatchSender(string(sender)), dbus.WithMatchObjectPath(playerPath)); err != nil {
		t.Fatal(err)
	}
	return signals
}

// nextChange waits for the next properties BlueZ hears change, and returns
// them.
func nextChange(t *testing.T, signals <-chan *dbus.Signal) map[string]dbus.Variant {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case s := <-signals:
			if s.Name != "org.freedesktop.DBus.Properties.PropertiesChanged" || len(s.Body) < 2 {
				continue
			}
			if props, ok := s.Body[1].(map[string]dbus.Variant); ok {
				return props
			}
		case <-timeout:
			t.Fatal("BlueZ heard nothing change")
		}
	}
}

// noChange fails if BlueZ hears anything change within d.
func noChange(t *testing.T, signals <-chan *dbus.Signal, d time.Duration) {
	t.Helper()
	timeout := time.After(d)
	for {
		select {
		case s := <-signals:
			if s.Name == "org.freedesktop.DBus.Properties.PropertiesChanged" {
				t.Fatalf("then BlueZ heard %v", s.Body)
			}
		case <-timeout:
			return
		}
	}
}

// waitLog waits for the log to say want n times.
func waitLog(t *testing.T, log *syncBuffer, want string, n int) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); strings.Count(log.String(), want) < n; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the log says %q", log.String())
		}
	}
}

// waitFor waits for BlueZ to hear property name change to want.
func waitFor(t *testing.T, signals <-chan *dbus.Signal, name string, want any) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case s := <-signals:
			if s.Name != "org.freedesktop.DBus.Properties.PropertiesChanged" || len(s.Body) < 2 {
				continue
			}
			if props, ok := s.Body[1].(map[string]dbus.Variant); ok && props[name].Value() == want {
				return
			}
		case <-timeout:
			t.Fatalf("BlueZ never heard %s become %v", name, want)
		}
	}
}

// The controls register with BlueZ once, BlueZ's calls drive the player and
// it hears what changes, and an adapter that came back, or BlueZ started
// again, gets a registration of its own.
func TestRegistersWithBlueZ(t *testing.T) {
	addr, _ := startBus(t)
	bz := newFakeBluez(t, addr)
	pausedSong := song
	pausedSong.Playing = false
	p := &fakePlayer{st: pausedSong}
	var log syncBuffer
	c := start(p, Options{Sys: withAdapter(t), Input: t.TempDir(), Log: logger(&log)}, quick)
	defer c.Close()

	reg := bz.registered(t)
	if reg.path != playerPath {
		t.Fatalf("registered %s, want %s", reg.path, playerPath)
	}
	if got := reg.props["PlaybackStatus"].Value(); got != "Paused" {
		t.Fatalf("registered as %v, want Paused", got)
	}
	if meta, _ := reg.props["Metadata"].Value().(map[string]dbus.Variant); meta["xesam:title"].Value() != "Lumen" {
		t.Fatalf("registered with metadata %v", meta)
	}
	if _, ok := reg.props["Volume"]; ok {
		t.Fatal("registered with a Volume")
	}
	// The line is logged once BlueZ has replied, a moment after it has
	// recorded the registration.
	waitLog(t, &log, "headphone controls registered with BlueZ", 1)

	signals := bz.listen(t, reg.sender)
	obj := bz.conn.Object(string(reg.sender), playerPath)
	if err := obj.Call(playerIface+".Play", 0).Err; err != nil {
		t.Fatal(err)
	}
	if toggled, _, _ := p.counts(); toggled != 1 {
		t.Fatalf("Play toggled %d times", toggled)
	}
	waitFor(t, signals, "PlaybackStatus", "Playing")
	if v, err := obj.GetProperty(playerIface + ".PlaybackStatus"); err != nil || v.Value() != "Playing" {
		t.Fatalf("BlueZ reads PlaybackStatus %v, %v", v, err)
	}
	if err := obj.Call(playerIface+".Next", 0).Err; err != nil {
		t.Fatal(err)
	}
	if _, nexts, _ := p.counts(); nexts != 1 {
		t.Fatalf("Next went on %d times", nexts)
	}
	if !strings.Contains(log.String(), "via=bluez") {
		t.Fatalf("the log says %q", log.String())
	}

	// Each look asks again, and BlueZ says it has the player already.
	time.Sleep(100 * time.Millisecond)
	if n := bz.count(); n != 1 {
		t.Fatalf("registered %d times with BlueZ staying", n)
	}
	if s := log.String(); strings.Count(s, "headphone controls registered with BlueZ") != 1 || strings.Contains(s, "level=WARN") {
		t.Fatalf("the log says %q", s)
	}

	// An adapter gone and back between two looks has forgotten the player,
	// though BlueZ kept running.
	bz.forget()
	bz.nth(t, 2)
	waitLog(t, &log, "headphone controls registered with BlueZ", 2)

	// BlueZ started again has forgotten every player.
	if _, err := bz.conn.ReleaseName("org.bluez"); err != nil {
		t.Fatal(err)
	}
	again := newFakeBluez(t, addr)
	again.registered(t)

	began := time.Now()
	c.Close()
	if d := time.Since(began); d > closeWait {
		t.Fatalf("Close took %v", d)
	}
	if s := log.String(); strings.Contains(s, "no system bus") {
		t.Fatalf("closing said there is no bus: %q", s)
	}
}

// A new track's details replace the last one's whole, and its position
// follows in a signal of its own; playing or pausing doesn't send the
// position.
func TestBlueZHearsEachTrackWhole(t *testing.T) {
	addr, _ := startBus(t)
	bz := newFakeBluez(t, addr)
	pausedSong := song
	pausedSong.Playing = false
	p := &fakePlayer{st: pausedSong}
	var log syncBuffer
	c := start(p, Options{Sys: withAdapter(t), Input: t.TempDir(), Log: logger(&log)}, quick)
	defer c.Close()
	signals := bz.listenAll(t)
	waitFor(t, signals, "Position", int64(30_000_000)) // from registering

	// The next song has no artist or album.
	bare := pausedSong
	bare.Index, bare.Elapsed, bare.Track = 3, 5*time.Second, player.Track{Path: "/m/untitled.flac", Title: "Untitled"}
	p.set(bare)
	first := nextChange(t, signals)
	meta, _ := first["Metadata"].Value().(map[string]dbus.Variant)
	if meta["xesam:title"].Value() != "Untitled" {
		t.Fatalf("BlueZ heard %v, want the new track", first)
	}
	for _, key := range []string{"xesam:artist", "xesam:album"} {
		if v, ok := meta[key]; ok {
			t.Errorf("the last track's %s %v kept", key, v)
		}
	}
	if _, ok := first["Position"]; ok {
		t.Errorf("the position came with the new track: %v", first)
	}
	if then := nextChange(t, signals); len(then) != 1 || then["Position"].Value() != int64(5_000_000) {
		t.Fatalf("after the new track BlueZ heard %v, want its position alone", then)
	}

	for _, want := range []string{"Playing", "Paused"} {
		p.Toggle()
		if got := nextChange(t, signals); got["PlaybackStatus"].Value() != want || len(got) != 1 {
			t.Fatalf("%s, BlueZ heard %v", want, got)
		}
		noChange(t, signals, 100*time.Millisecond) // a few looks at the player
	}
}

// The bus going away ends the serving, without a crash, and the log says so.
func TestTheBusGoingAway(t *testing.T) {
	addr, kill := startBus(t)
	bz := newFakeBluez(t, addr)
	p := &fakePlayer{st: song}
	var log syncBuffer
	// BlueZ is looked at once: the bus is seen gone as it goes, not at a look.
	slow := timing{follow: 10 * time.Millisecond, rescan: time.Hour, retryBus: time.Hour, keys: time.Hour}
	c := start(p, Options{Sys: withAdapter(t), Input: t.TempDir(), Log: logger(&log)}, slow)
	defer c.Close()
	bz.registered(t)

	kill()
	<-bz.conn.Context().Done() // BlueZ has seen it go
	p.Toggle()                 // paused: a change to pass on
	waitLog(t, &log, "headphone controls: no system bus", 1)
}

// listenAll has BlueZ hear the signals of every player, so none is missed
// between a registration and the listening for what follows it.
func (b *fakeBluez) listenAll(t *testing.T) <-chan *dbus.Signal {
	t.Helper()
	signals := make(chan *dbus.Signal, 32)
	b.conn.Signal(signals)
	if err := b.conn.AddMatchSignal(dbus.WithMatchObjectPath(playerPath)); err != nil {
		t.Fatal(err)
	}
	return signals
}

// A registration is followed by the position in a signal of its own, as
// BlueZ may have taken it as 0 with the track's details.
func TestBlueZHearsThePositionAfterRegistering(t *testing.T) {
	addr, _ := startBus(t)
	bz := newFakeBluez(t, addr)
	signals := bz.listenAll(t)
	pausedSong := song
	pausedSong.Playing = false
	var log syncBuffer
	c := start(&fakePlayer{st: pausedSong}, Options{Sys: withAdapter(t), Input: t.TempDir(), Log: logger(&log)}, quick)
	defer c.Close()

	if got := nextChange(t, signals); len(got) != 1 || got["Position"].Value() != int64(30_000_000) {
		t.Fatalf("after registering BlueZ heard %v, want the position alone", got)
	}
}

// A track that starts at 0 needs no position, as BlueZ counts from 0 with its
// details; one restored part-way does, after them.
func TestBlueZHearsAPositionOnlyAwayFromTheStart(t *testing.T) {
	addr, _ := startBus(t)
	bz := newFakeBluez(t, addr)
	signals := bz.listenAll(t)
	pausedSong := song
	pausedSong.Playing = false
	p := &fakePlayer{st: pausedSong}
	var log syncBuffer
	c := start(p, Options{Sys: withAdapter(t), Input: t.TempDir(), Log: logger(&log)}, quick)
	defer c.Close()
	waitFor(t, signals, "Position", int64(30_000_000)) // from registering

	fresh := pausedSong
	fresh.Index, fresh.Elapsed, fresh.Track = 3, 0, player.Track{Path: "/m/ember.flac", Title: "Ember"}
	p.set(fresh)
	if got := nextChange(t, signals); got["Metadata"].Value() == nil || len(got) != 1 {
		t.Fatalf("a track from the start: BlueZ heard %v, want its details alone", got)
	}
	noChange(t, signals, 100*time.Millisecond) // a few looks at the player

	restored := pausedSong
	restored.Index, restored.Elapsed, restored.Track = 4, 60*time.Second, player.Track{Path: "/m/paper.flac", Title: "Paper"}
	p.set(restored)
	if got := nextChange(t, signals); got["Metadata"].Value() == nil || len(got) != 1 {
		t.Fatalf("a track restored 60 s in: BlueZ heard %v, want its details first", got)
	}
	if got := nextChange(t, signals); len(got) != 1 || got["Position"].Value() != int64(60_000_000) {
		t.Fatalf("then BlueZ heard %v, want the position alone", got)
	}
}
