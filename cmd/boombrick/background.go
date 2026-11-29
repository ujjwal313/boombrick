package main

import (
	"context"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"

	"github.com/ujjwal313/boombrick/internal/background"
	"github.com/ujjwal313/boombrick/internal/logx"
	"github.com/ujjwal313/boombrick/internal/netx"
	"github.com/ujjwal313/boombrick/internal/perf"
	"github.com/ujjwal313/boombrick/internal/platform"
	"github.com/ujjwal313/boombrick/internal/platform/headset"
	"github.com/ujjwal313/boombrick/internal/player"
	"github.com/ujjwal313/boombrick/internal/radio"
	"github.com/ujjwal313/boombrick/internal/resume"
	"github.com/ujjwal313/boombrick/internal/settings"
	"github.com/ujjwal313/boombrick/internal/store"
)

// runBackground is Boombrick's background player: the saved queue, played
// with no screen until Boombrick takes the music back or it stops by itself.
// It has no art, lyrics, downloads or scans; songs that wait for a download
// are skipped.
func runBackground() error {
	started := time.Now()
	debug.SetMemoryLimit(48 << 20)
	ready := background.Readier() // before anything is started that could inherit it
	closeInherited()
	signal.Ignore(syscall.SIGHUP)
	dir := programDir()
	prof := platform.Detect(dir)
	paths := prof.Paths
	logPath := filepath.Join(paths.Logs, "Boombrick.txt")
	logFile, err := logx.Open(logPath, 1<<20, 1)
	if err != nil {
		return err
	}
	defer logFile.Close()
	// Nobody reads this process's output: a panic goes to the log, and the
	// crash file the launcher truncates is never written.
	if err := logToStd(logPath); err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(logFile, nil)).With("from", "background")
	lock, err := background.Acquire(prof.PlayerLock())
	if err != nil {
		return err
	}
	defer lock.Release()
	log.Info("playing in the background")
	// Perf mode logs the memory and CPU the player uses every 10 s.
	if perf.Enabled(dir) {
		rec := perf.Start(log, started, 10*time.Second)
		defer rec.Close()
	}

	db, err := store.Open(filepath.Join(paths.Data, "boombrick.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	prefs, err := settings.Load(db.DB, log)
	if err != nil {
		return err
	}
	defer prefs.Close()
	sp := newHelper(dir, paths, log, logFile)
	defer sp.Close()
	// The equaliser follows the output here too: headphones plugged in while
	// Boombrick is left get their own curve.
	bt := platform.NewBluetooth("/sys")
	defer bt.Close()
	p := newPlayer(db.DB, prefs, sp, radio.NewClient(netx.NewClient(), net.DefaultResolver), online, log,
		func(n player.Notice) { log.Info("streaming", "notice", int(n.Kind)) })
	defer closePlayer(p, log)
	eqc := newEqualiser(prefs, prof, bt, p)
	defer eqc.Close()

	snap, ok, err := resume.Load(db.DB)
	if err != nil {
		return err
	}
	if !ok {
		log.Info("nothing queued to play")
		return nil
	}
	if !p.Restore(snap) {
		log.Info("the saved queue can't be played")
		return nil
	}
	// The headphones' buttons work here too, from once Run has started the
	// music, and Run waits after a pause from them. They stop before the
	// player.
	var hs *headset.Controls
	defer func() {
		if hs != nil {
			hs.Close()
		}
	}()
	h, err := resume.LoadHandover(db.DB)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	saver := resume.NewSaver(db.DB)
	opts := background.Options{
		Player:     p,
		Save:       saver.Save,
		Handover:   func(h resume.Handover) error { return resume.SaveHandover(db.DB, h) },
		Sleep:      h.Sleep,
		StayAwake:  prof.StayAwake(),
		Ready:      ready,
		Log:        log,
		Every:      time.Second,
		SaveEvery:  5 * time.Second,
		StallLimit: 2 * time.Minute,
		SoundUsers: func() []string { return platform.SoundUsers("/proc") },
	}
	// Off a device the host's Bluetooth is left to the host.
	if paths.OnDevice {
		opts.Begun = func() {
			hs = headset.Start(p, headset.Options{Sys: "/sys", Input: "/dev/input", Log: log})
		}
		// Taken back, the headphones let go before Run reads the player and
		// fades it out, so a press can't change what it hands back.
		opts.Ending = func() { hs.Close() }
		opts.HeadsetPaused = func() time.Time { return hs.Paused() }
		opts.HeadsetHold = func(f func()) { hs.Hold(f) }
	}
	err = background.Run(ctx, opts)
	log.Info("background play ended", "err", err)
	return err
}

// logToStd points the standard output and error at the log, appended to.
func logToStd(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	for _, fd := range []int{1, 2} {
		if err := syscall.Dup3(int(f.Fd()), fd, 0); err != nil {
			return err
		}
	}
	return nil
}

// closeInherited closes the descriptors the program that started this one
// left open: Go's exec passes on any not marked close-on-exec, and the
// screen's C libraries (SDL, the GPU, the input devices, the sound card) may
// have opened theirs that way. Held for a whole game, they would keep the
// display, the input and the sound from the program that runs it. Go marks
// the ones it opens, and Readier the one it keeps, so what lacks the mark is
// exactly what was inherited.
func closeInherited() {
	d, err := os.Open("/proc/self/fd")
	if err != nil {
		return
	}
	names, _ := d.Readdirnames(-1)
	d.Close() // its own descriptor is gone before the others are looked at
	for _, name := range names {
		fd, err := strconv.Atoi(name)
		if err != nil || fd <= 2 {
			continue
		}
		flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
		if errno == 0 && flags&syscall.FD_CLOEXEC == 0 {
			syscall.Close(fd)
		}
	}
}
