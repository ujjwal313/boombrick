package eq

import (
	"testing"

	"github.com/ujjwal313/boombrick/internal/audio"
	"github.com/ujjwal313/boombrick/internal/platform"
)

func TestPresets(t *testing.T) {
	want := []string{"Flat", "Bass", "Treble", "Vocal", "Loudness", "Rock", "Pop", "Electronic", "Jazz", "Classical"}
	if len(Presets) != len(want) {
		t.Fatalf("%d presets, want %d", len(Presets), len(want))
	}
	for i, p := range Presets {
		if p.Name != want[i] {
			t.Errorf("preset %d is %q, want %q", i, p.Name, want[i])
		}
		for b, g := range p.Curve {
			if g < -audio.MaxGain || g > audio.MaxGain {
				t.Errorf("%s band %d at %d dB", p.Name, b, g)
			}
		}
	}
	if Presets[0].Curve != (audio.Curve{}) {
		t.Error("Flat isn't flat")
	}
	if got := (Setting{Preset: "Bass"}).Curve(); got != (audio.Curve{6, 5, 4, 2, 0, 0, 0, 0, 0, 0}) {
		t.Errorf("Bass plays %v", got)
	}
}

func TestParseAndString(t *testing.T) {
	custom := Setting{Preset: Custom, Custom: audio.Curve{0, 0, 3, 0, 0, 0, 0, 0, 0, -12}}
	for _, c := range []struct {
		s    Setting
		text string
	}{
		{Setting{Preset: "Flat"}, "Flat"},
		{Setting{Preset: "Bass"}, "Bass"},
		{custom, "Custom;0,0,3,0,0,0,0,0,0,-12"},
		{Setting{Preset: "Rock", Custom: custom.Custom}, "Rock;0,0,3,0,0,0,0,0,0,-12"},
	} {
		if got := c.s.String(); got != c.text {
			t.Errorf("%+v.String() = %q, want %q", c.s, got, c.text)
		}
		if got := Parse(c.text); got != c.s {
			t.Errorf("Parse(%q) = %+v, want %+v", c.text, got, c.s)
		}
	}
	for text, want := range map[string]Setting{
		"":                              {Preset: "Flat"},
		"Loud!":                         {Preset: "Flat"},
		"Custom;1,2":                    {Preset: Custom},
		"Custom;1,2,x,0,0,0,0,0,0,0":    {Preset: Custom},
		"Custom;40,0,0,0,0,0,0,0,0,-40": {Preset: Custom, Custom: audio.Curve{12, 0, 0, 0, 0, 0, 0, 0, 0, -12}},
	} {
		if got := Parse(text); got != want {
			t.Errorf("Parse(%q) = %+v, want %+v", text, got, want)
		}
	}
	if (Setting{Preset: Custom}).Curve() != (audio.Curve{}) {
		t.Error("a flat Custom curve plays something")
	}
}

func TestStepWraps(t *testing.T) {
	for _, c := range []struct {
		from string
		step int
		want string
	}{
		{"Flat", 1, "Bass"},
		{"Bass", 1, "Treble"},
		{"Classical", 1, Custom},
		{Custom, 1, "Flat"},
		{"Flat", -1, Custom},
		{Custom, -1, "Classical"},
	} {
		s := Setting{Preset: c.from, Custom: audio.Curve{1}}
		got := s.Step(c.step)
		if got.Preset != c.want || got.Custom != s.Custom {
			t.Errorf("%s stepped %d: %+v, want %s keeping the Custom curve", c.from, c.step, got, c.want)
		}
	}
}

func TestWithBand(t *testing.T) {
	old := audio.Curve{9, 9, 9}
	got, ok := Setting{Preset: "Bass", Custom: old}.WithBand(4, 1)
	want := Setting{Preset: Custom, Custom: audio.Curve{6, 5, 4, 2, 1, 0, 0, 0, 0, 0}}
	if !ok || got != want {
		t.Errorf("Bass with 500 Hz up: %+v, %v; want %+v", got, ok, want)
	}
	top := Setting{Preset: Custom, Custom: audio.Curve{audio.MaxGain}}
	if got, ok := top.WithBand(0, 1); ok || got != top {
		t.Errorf("a band at the top moved up: %+v, %v", got, ok)
	}
	if got, ok := top.WithBand(0, -1); !ok || got.Custom[0] != audio.MaxGain-1 {
		t.Errorf("a band at the top moved down: %+v, %v", got, ok)
	}
}

func TestKeysAndNames(t *testing.T) {
	if Key(platform.OutputSpeaker) != "eq.speaker" || Key(platform.OutputHeadphones) != "eq.headphones" ||
		Key(platform.OutputBluetooth) != "eq.bluetooth" {
		t.Error("the outputs' keys")
	}
	for _, c := range []struct {
		o      platform.Output
		device string
		want   string
	}{
		{platform.OutputSpeaker, "", "Speaker"},
		{platform.OutputHeadphones, "", "Headphones"},
		{platform.OutputBluetooth, "WH-1000XM4", "WH-1000XM4"},
		{platform.OutputBluetooth, "", "Bluetooth"},
	} {
		if got := Name(c.o, c.device); got != c.want {
			t.Errorf("Name(%v, %q) = %q, want %q", c.o, c.device, got, c.want)
		}
	}
}
