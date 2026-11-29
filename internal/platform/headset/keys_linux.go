//go:build linux

package headset

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/ujjwal313/boombrick/internal/platform"
)

// eventSize is the size of an input_event here: its time, then 8 bytes.
var eventSize = int(unsafe.Sizeof(syscall.Timeval{})) + 8

const (
	// busBluetooth is the bus BlueZ's input devices say they are on.
	busBluetooth = 0x05
	// eviocgid asks an input device its bus, vendor, product and version.
	eviocgid = 0x80084502
	// eviocgbitKey asks an input device which keys it has: a bitmap of
	// keyBytes, a bit for each code up to KEY_MAX (0x2ff).
	eviocgbitKey = 0x80000000 | keyBytes<<16 | 'E'<<8 | (0x20 + evKey)
	keyBytes     = 96
)

// runKeys reads the media keys of the Bluetooth input devices in dir, looking
// for new ones every so often while sys lists an adapter, until ctx ends.
func runKeys(ctx context.Context, c *Controls, sys, dir string, every time.Duration) {
	k := newKeys(c, dir, openBluetooth)
	defer k.close()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if platform.HasBluetooth(sys) {
			k.scan()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// keys is the input devices being read, and those found not to be Bluetooth.
type keys struct {
	c     *Controls
	dir   string
	probe func(path string) (io.ReadCloser, bool)
	other map[string]int64 // not Bluetooth, by when the node was last changed
	wg    sync.WaitGroup

	mu   sync.Mutex
	open map[string]io.Closer
}

func newKeys(c *Controls, dir string, probe func(string) (io.ReadCloser, bool)) *keys {
	return &keys{c: c, dir: dir, probe: probe, other: map[string]int64{}, open: map[string]io.Closer{}}
}

// scan starts reading each Bluetooth device in dir not being read. A node
// found not to be one isn't opened again until it changes, as a node made
// again for new headphones has.
func (k *keys) scan() {
	paths, _ := filepath.Glob(filepath.Join(k.dir, "event*"))
	here := make(map[string]bool, len(paths))
	for _, path := range paths {
		here[path] = true
		fi, err := os.Stat(path)
		if err != nil {
			continue
		}
		changed := fi.ModTime().UnixNano()
		k.mu.Lock()
		_, reading := k.open[path]
		k.mu.Unlock()
		if reading {
			continue
		}
		if was, ok := k.other[path]; ok && was == changed {
			continue
		}
		f, ok := k.probe(path)
		if !ok {
			k.other[path] = changed
			continue
		}
		delete(k.other, path)
		k.mu.Lock()
		k.open[path] = f
		k.mu.Unlock()
		k.c.log.Info("reading headphone keys", "node", filepath.Base(path))
		k.wg.Go(func() {
			readKeys(f, k.c)
			f.Close()
			k.mu.Lock()
			delete(k.open, path)
			k.mu.Unlock()
		})
	}
	for path := range k.other {
		if !here[path] {
			delete(k.other, path)
		}
	}
}

// close lets go of the devices and waits for their readers.
func (k *keys) close() {
	k.mu.Lock()
	for _, f := range k.open {
		f.Close() // which ends its reader
	}
	k.mu.Unlock()
	k.wg.Wait()
}

// readKeys reads r's key presses until it fails, as when the headphones
// disconnect or r is closed. A read gives whole events.
func readKeys(r io.Reader, c *Controls) {
	buf := make([]byte, eventSize*16)
	for {
		n, err := r.Read(buf)
		for i := 0; i+eventSize <= n; i += eventSize {
			if cmd, ok := keyCommand(buf[i : i+eventSize]); ok {
				c.Do(cmd, "keys")
			}
		}
		if err != nil {
			return
		}
	}
}

// openBluetooth opens the input device at path if it is on Bluetooth and has
// a media key, as BlueZ's device for the headphones has (it types KEY_PLAYCD
// and KEY_PAUSECD for play and pause). A game controller on Bluetooth has
// only buttons, and its motion sensors, sending hundreds of events a second,
// no keys at all, and would keep a reader awake. The ioctls go through SyscallConn, not Fd, which would put
// the file in blocking mode, and Close could then no longer end a Read.
func openBluetooth(path string) (io.ReadCloser, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	var id [4]uint16 // bus, vendor, product, version
	var bits [keyBytes]byte
	var errno syscall.Errno
	rc, err := f.SyscallConn()
	if err == nil {
		err = rc.Control(func(fd uintptr) {
			_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, eviocgid, uintptr(unsafe.Pointer(&id[0])))
			if errno == 0 && id[0] == busBluetooth {
				_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, eviocgbitKey, uintptr(unsafe.Pointer(&bits[0])))
			}
		})
	}
	if err != nil || errno != 0 || id[0] != busBluetooth || !hasMediaKey(bits[:]) {
		f.Close()
		return nil, false
	}
	return f, true
}
