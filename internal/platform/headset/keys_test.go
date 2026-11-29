package headset

import (
	"encoding/binary"
	"testing"
)

// event is an input_event of size bytes: its time, then type, code and value.
func event(size int, typ, code uint16, value int32) []byte {
	ev := make([]byte, size)
	binary.LittleEndian.PutUint16(ev[size-8:], typ)
	binary.LittleEndian.PutUint16(ev[size-6:], code)
	binary.LittleEndian.PutUint32(ev[size-4:], uint32(value))
	return ev
}

func TestKeyCommand(t *testing.T) {
	for _, size := range []int{16, 24} { // 32-bit and 64-bit systems
		for _, c := range []struct {
			typ, code uint16
			value     int32
			want      Command
			ok        bool
		}{
			{evKey, 164, 1, PlayPause, true},
			{evKey, 163, 1, Next, true},
			{evKey, 165, 1, Previous, true},
			{evKey, 200, 1, Play, true},
			{evKey, 207, 1, Play, true},
			{evKey, 201, 1, Pause, true},
			{evKey, 166, 1, Stop, true},
			{evKey, 164, 0, "", false}, // let go
			{evKey, 164, 2, "", false}, // repeating
			{evKey, 208, 1, "", false}, // fast forward
			{evKey, 30, 1, "", false},  // a letter
			{0, 0, 0, "", false},       // the end of a report
		} {
			got, ok := keyCommand(event(size, c.typ, c.code, c.value))
			if got != c.want || ok != c.ok {
				t.Errorf("%d bytes, type %d code %d value %d: %q, %v; want %q, %v", size, c.typ, c.code, c.value, got, ok, c.want, c.ok)
			}
		}
	}
	if _, ok := keyCommand(make([]byte, 4)); ok {
		t.Error("a short event read as a key")
	}
}

func TestHasKey(t *testing.T) {
	bits := make([]byte, 96)
	bits[164/8] = 1 << (164 % 8) // KEY_PLAYPAUSE
	if !hasKey(bits, 164) {
		t.Error("KEY_PLAYPAUSE not found")
	}
	for _, code := range []int{0, 163, 165, 767} {
		if hasKey(bits, code) {
			t.Errorf("key %d found, but only 164 is set", code)
		}
	}
	if hasKey(bits[:16], 164) || hasKey(nil, 164) || hasKey(bits, -1) {
		t.Error("a key found past the bitmap")
	}
}

func TestHasMediaKey(t *testing.T) {
	with := func(code int) []byte {
		bits := make([]byte, 96)
		bits[code/8] = 1 << (code % 8)
		return bits
	}
	for _, c := range []struct {
		name string
		bits []byte
		want bool
	}{
		{"KEY_PLAYCD, as BlueZ's device has it", with(200), true},
		{"KEY_PLAYPAUSE", with(164), true},
		{"BTN_SOUTH, a gamepad", with(0x130), false},
		{"no keys, as motion sensors have", make([]byte, 96), false},
		{"no bitmap", nil, false},
	} {
		if got := hasMediaKey(c.bits); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
