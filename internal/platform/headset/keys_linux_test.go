//go:build linux

package headset

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// A scan reads the presses of the Bluetooth devices, and opens a node found
// not to be one again only once it has changed.
func TestScanReadsBluetoothKeys(t *testing.T) {
	dir := t.TempDir()
	keyboard, buds := filepath.Join(dir, "event0"), filepath.Join(dir, "event1")
	if err := os.WriteFile(keyboard, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var presses []byte
	for _, ev := range [][]byte{
		event(eventSize, evKey, 164, 1), event(eventSize, evKey, 164, 0), // play/pause, pressed and let go
		event(eventSize, 0, 0, 0),
		event(eventSize, evKey, 163, 1), // next
	} {
		presses = append(presses, ev...)
	}
	if err := os.WriteFile(buds, presses, 0o644); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	probed := map[string]int{}
	probe := func(path string) (io.ReadCloser, bool) {
		mu.Lock()
		probed[filepath.Base(path)]++
		mu.Unlock()
		if path != buds {
			return nil, false
		}
		f, err := os.Open(path)
		return f, err == nil
	}
	p := &fakePlayer{st: paused}
	var log syncBuffer
	k := newKeys(controls(p, &log, &clock{t: time.Unix(1000, 0)}), dir, probe)
	defer k.close()

	k.scan()
	k.wg.Wait() // the file ends, as the headphones disconnecting ends a device
	if toggled, nexts, _ := p.counts(); toggled != 1 || nexts != 1 {
		t.Fatalf("toggled %d, next %d; want 1 and 1", toggled, nexts)
	}
	if s := log.String(); !strings.Contains(s, "node=event1") || !strings.Contains(s, "via=keys") {
		t.Fatalf("the log says %q", s)
	}

	k.scan()
	k.wg.Wait()
	if n := probed["event0"]; n != 1 {
		t.Fatalf("the keyboard was opened %d times, unchanged", n)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(keyboard, later, later); err != nil {
		t.Fatal(err)
	}
	k.scan()
	k.wg.Wait()
	if n := probed["event0"]; n != 2 {
		t.Fatalf("the keyboard was opened %d times, want again once it changed", n)
	}
}

// Letting go of the devices ends a reader waiting for a press.
func TestCloseEndsAWaitingRead(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "event0"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var log syncBuffer
	k := newKeys(controls(&fakePlayer{st: paused}, &log, &clock{t: time.Unix(1000, 0)}), dir,
		func(string) (io.ReadCloser, bool) { return r, true })
	k.scan()
	time.Sleep(50 * time.Millisecond) // the reader waits for a press
	closed := make(chan struct{})
	go func() { k.close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("close didn't end the read")
	}
}
