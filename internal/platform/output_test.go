package platform

import (
	"path/filepath"
	"testing"
)

func TestOutputs(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "SharedSettings")
	none := func() string { return "" }
	buds := func() string { return "WH-1000XM4" }
	cases := []struct {
		name      string
		connected func() string
		fields    map[int]int32 // nil: no file
		settings  string
		want      Output
		wantName  string
	}{
		{"speaker", none, map[int]int32{settingsVersion: 11}, path, OutputSpeaker, ""},
		{"jack", none, map[int]int32{settingsVersion: 11, settingsJack: 1}, path, OutputHeadphones, ""},
		{"a sink", none, map[int]int32{settingsVersion: 11, settingsSink: 2}, path, OutputHeadphones, ""},
		{"bluetooth first", buds, map[int]int32{settingsVersion: 11, settingsJack: 1}, path, OutputBluetooth, "WH-1000XM4"},
		{"another version", none, map[int]int32{settingsVersion: 10, settingsJack: 1}, path, OutputSpeaker, ""},
		{"no file", none, nil, path, OutputSpeaker, ""},
		{"no settings, as on CrossMix", none, nil, "", OutputSpeaker, ""},
		{"no settings, bluetooth", buds, nil, "", OutputBluetooth, "WH-1000XM4"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.fields != nil {
				settingsFile(t, path, settingsFields, c.fields)
			} else {
				settingsFile(t, path, 2, nil) // too short to read
			}
			got, name := NewOutputs(c.connected, c.settings).Current()
			if got != c.want || name != c.wantName {
				t.Fatalf("Current() = %v %q, want %v %q", got, name, c.want, c.wantName)
			}
		})
	}
}
