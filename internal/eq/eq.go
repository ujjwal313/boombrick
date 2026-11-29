// Package eq holds the equaliser's presets, the setting each output keeps,
// and Control, which keeps the player on the curve of the output in use.
package eq

import (
	"strconv"
	"strings"

	"github.com/ujjwal313/boombrick/internal/audio"
	"github.com/ujjwal313/boombrick/internal/platform"
	"github.com/ujjwal313/boombrick/internal/settings"
)

// Preset is a named curve.
type Preset struct {
	Name  string
	Curve audio.Curve
}

// Presets are the presets in the order L2 and R2 step through them; Custom
// comes after the last.
var Presets = []Preset{
	{"Flat", audio.Curve{}},
	{"Bass", audio.Curve{6, 5, 4, 2, 0, 0, 0, 0, 0, 0}},
	{"Treble", audio.Curve{0, 0, 0, 0, 0, 0, 2, 4, 5, 6}},
	{"Vocal", audio.Curve{-2, -2, -1, 1, 3, 3, 2, 1, 0, -1}},
	{"Loudness", audio.Curve{5, 4, 2, 0, -1, -1, 0, 2, 4, 5}},
	{"Rock", audio.Curve{4, 3, 2, 0, -1, -1, 1, 2, 3, 4}},
	{"Pop", audio.Curve{-1, 0, 2, 3, 3, 2, 0, -1, -1, -1}},
	{"Electronic", audio.Curve{5, 4, 1, 0, -2, -1, 0, 2, 4, 5}},
	{"Jazz", audio.Curve{3, 2, 1, 2, -1, -1, 0, 1, 2, 3}},
	{"Classical", audio.Curve{4, 3, 2, 1, -1, -1, 0, 2, 3, 4}},
}

// Custom is the name of the curve the user set band by band.
const Custom = "Custom"

// Setting is one output's equaliser: the preset in use, or Custom, and the
// Custom curve, which stays while another preset is chosen.
type Setting struct {
	Preset string
	Custom audio.Curve
}

// Curve is the curve the setting plays.
func (s Setting) Curve() audio.Curve {
	if s.Preset == Custom {
		return s.Custom
	}
	if i := presetIndex(s.Preset); i >= 0 {
		return Presets[i].Curve
	}
	return audio.Curve{}
}

func presetIndex(name string) int {
	for i, p := range Presets {
		if p.Name == name {
			return i
		}
	}
	return -1
}

// Parse reads a setting as String writes it: the preset's name, then, when
// the Custom curve isn't flat, a semicolon and its ten gains, as
// "Bass;0,0,3,0,0,0,0,0,0,-2". A name it doesn't know is Flat, and a Custom
// curve it can't read is flat.
func Parse(v string) Setting {
	name, gains, _ := strings.Cut(v, ";")
	s := Setting{Preset: "Flat"}
	if name == Custom || presetIndex(name) >= 0 {
		s.Preset = name
	}
	parts := strings.Split(gains, ",")
	if len(parts) != len(s.Custom) {
		return s
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			s.Custom = audio.Curve{}
			return s
		}
		s.Custom[i] = min(max(n, -audio.MaxGain), audio.MaxGain)
	}
	return s
}

// String writes s for Parse.
func (s Setting) String() string {
	if s.Custom == (audio.Curve{}) {
		return s.Preset
	}
	b := []byte(s.Preset)
	for i, g := range s.Custom {
		if i == 0 {
			b = append(b, ';')
		} else {
			b = append(b, ',')
		}
		b = strconv.AppendInt(b, int64(g), 10)
	}
	return string(b)
}

// Step is s with the preset step places on, wrapping round, Custom after the
// last preset.
func (s Setting) Step(step int) Setting {
	n := len(Presets) + 1
	i := presetIndex(s.Preset)
	if s.Preset == Custom {
		i = len(Presets)
	}
	i = ((i+step)%n + n) % n
	if i == len(Presets) {
		s.Preset = Custom
	} else {
		s.Preset = Presets[i].Name
	}
	return s
}

// WithBand is s with band b moved by step dB, within MaxGain either way,
// from the curve it plays; the result is Custom. ok is false when the band is
// at its limit already, and s is returned as it was.
func (s Setting) WithBand(b, step int) (_ Setting, ok bool) {
	c := s.Curve()
	g := min(max(c[b]+step, -audio.MaxGain), audio.MaxGain)
	if g == c[b] {
		return s, false
	}
	c[b] = g
	return Setting{Preset: Custom, Custom: c}, true
}

// Key is the setting that keeps output o's equaliser.
func Key(o platform.Output) string {
	switch o {
	case platform.OutputHeadphones:
		return settings.EQHeadphones
	case platform.OutputBluetooth:
		return settings.EQBluetooth
	}
	return settings.EQSpeaker
}

// Name is how output o is called on screen: "Speaker", "Headphones", or the
// Bluetooth device's own name, device.
func Name(o platform.Output, device string) string {
	switch {
	case o == platform.OutputHeadphones:
		return "Headphones"
	case o == platform.OutputBluetooth && device != "":
		return device
	case o == platform.OutputBluetooth:
		return "Bluetooth"
	}
	return "Speaker"
}
