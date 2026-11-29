package headset

import "encoding/binary"

// evKey is the type of an input event that is a key.
const evKey = 1

// The media keys BlueZ types for AVRCP commands, by Linux's key codes. Fast
// forward and rewind are left out.
var keyCommands = map[uint16]Command{
	163: Next,      // KEY_NEXTSONG
	164: PlayPause, // KEY_PLAYPAUSE
	165: Previous,  // KEY_PREVIOUSSONG
	166: Stop,      // KEY_STOPCD
	200: Play,      // KEY_PLAYCD
	201: Pause,     // KEY_PAUSECD
	207: Play,      // KEY_PLAY
}

// keyCommand is the command of one input_event, if it is a media key being
// pressed. Its type, code and value are the event's last 8 bytes, after its
// time, whose size differs between 32-bit and 64-bit systems.
func keyCommand(ev []byte) (Command, bool) {
	if len(ev) < 8 {
		return "", false
	}
	tail := ev[len(ev)-8:]
	typ := binary.LittleEndian.Uint16(tail[0:])
	code := binary.LittleEndian.Uint16(tail[2:])
	value := int32(binary.LittleEndian.Uint32(tail[4:]))
	if typ != evKey || value != 1 { // pressed, not let go or repeating
		return "", false
	}
	cmd, ok := keyCommands[code]
	return cmd, ok
}

// hasKey reports whether bits, the bitmap of keys an input device says it has
// (a bit for each key code, from the first byte's lowest bit on), has code.
func hasKey(bits []byte, code int) bool {
	return code >= 0 && code/8 < len(bits) && bits[code/8]&(1<<(code%8)) != 0
}

// hasMediaKey reports whether bits, the bitmap of keys an input device says
// it has, has any of the keys that make a command.
func hasMediaKey(bits []byte) bool {
	for code := range keyCommands {
		if hasKey(bits, int(code)) {
			return true
		}
	}
	return false
}
