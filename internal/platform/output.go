package platform

import (
	"encoding/binary"
	"io"
	"os"
)

// Output is where the sound goes, as far as Boombrick can tell.
type Output int

const (
	OutputSpeaker Output = iota
	OutputHeadphones
	OutputBluetooth
)

// Outputs tells which output the sound goes to: Bluetooth while BlueZ reports
// a connected audio device, else headphones while NextUI's settings show the
// jack or an audio sink in use, as the volume is read, else the speaker.
// Without NextUI's settings, as on CrossMix and Knulli, headphones on the jack
// can't be told from the speaker.
type Outputs struct {
	connected func() string // the connected Bluetooth audio device, or ""
	settings  string        // NextUI's settings file, or ""
}

// NewOutputs asks connected for the Bluetooth device, as Bluetooth.Connected
// answers, and reads NextUI's settings from the file at settings, "" for none.
func NewOutputs(connected func() string, settings string) *Outputs {
	return &Outputs{connected: connected, settings: settings}
}

// Current is the output in use, with the Bluetooth device's name when it is
// Bluetooth. It may wait on D-Bus, so it is called off the UI thread.
func (o *Outputs) Current() (Output, string) {
	if name := o.connected(); name != "" {
		return OutputBluetooth, name
	}
	if o.settings != "" {
		// NextUI may make the file again, so it is opened afresh each time.
		if f, err := os.Open(o.settings); err == nil {
			on := nextUIHeadphones(f)
			f.Close()
			if on {
				return OutputHeadphones, ""
			}
		}
	}
	return OutputSpeaker, ""
}

// nextUIHeadphones reports whether NextUI's settings show the headphone jack
// or an audio sink in use, as nextUIVolume picks the headphone level. Settings
// it can't read, or of another version, say no.
func nextUIHeadphones(r io.ReaderAt) bool {
	var raw [settingsFields * 4]byte
	if n, _ := r.ReadAt(raw[:], 0); n < len(raw) {
		return false
	}
	at := func(i int) int32 { return int32(binary.LittleEndian.Uint32(raw[i*4:])) }
	return at(settingsVersion) == settingsV11 && (at(settingsJack) != 0 || at(settingsSink) != 0)
}
