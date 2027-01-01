package shellconn

import (
	"testing"

	"github.com/josephburnett/gridwell/client/contentzoom"
)

// What each key types, in the normal and the application cursor mode, as
// xterm types it for a keyboard's.
func TestPadData(t *testing.T) {
	want := map[string][2]string{
		"ctrl-r": {"\x12", "\x12"}, "ctrl-z": {"\x1a", "\x1a"}, "ctrl-d": {"\x04", "\x04"}, "ctrl-c": {"\x03", "\x03"},
		"esc": {"\x1b", "\x1b"}, "tab": {"\t", "\t"}, "shift-tab": {"\x1b[Z", "\x1b[Z"},
		"up": {"\x1b[A", "\x1bOA"}, "down": {"\x1b[B", "\x1bOB"}, "right": {"\x1b[C", "\x1bOC"}, "left": {"\x1b[D", "\x1bOD"},
		"zoom-in": {}, "zoom-out": {}, "": {},
	}
	zooms := map[string]string{"zoom-in": contentzoom.KeyIn, "zoom-out": contentzoom.KeyOut}
	seen := map[string]bool{}
	for _, row := range Pad {
		for _, k := range row {
			w, ok := want[k.ID]
			if !ok || (seen[k.ID] && k.ID != "") {
				t.Errorf("key %q is unknown or offered twice", k.ID)
			}
			seen[k.ID] = true
			if got := [2]string{k.Data(false), k.Data(true)}; got != w {
				t.Errorf("%q types %q, want %q", k.ID, got, w)
			}
			if k.Zoom != zooms[k.ID] {
				t.Errorf("%q zooms %q, want %q", k.ID, k.Zoom, zooms[k.ID])
			}
			if (k.ID == "") != (k.Label == "") {
				t.Errorf("%q is labelled %q", k.ID, k.Label)
			}
		}
	}
	for id := range want {
		if !seen[id] {
			t.Errorf("the pad has no %q", id)
		}
	}
}

// The pad fits a 320 px window and the height a soft keyboard leaves, its
// right end at the button's where the window is wide enough.
func TestPadAt(t *testing.T) {
	if PadW > 320 || PadH > 160 {
		t.Errorf("the pad is %v by %v", PadW, PadH)
	}
	for _, c := range []struct{ right, bottom, winW, x, y float64 }{
		{340, 600, 390, 340 - PadW, 600 - PadGapPx - PadH},
		{200, 600, 320, 0, 600 - PadGapPx - PadH},
		{900, 100, 390, 390 - PadW, 0},
	} {
		if x, y := PadAt(c.right, c.bottom, c.winW); x != c.x || y != c.y {
			t.Errorf("PadAt(%v, %v, %v) = %v, %v, want %v, %v", c.right, c.bottom, c.winW, x, y, c.x, c.y)
		}
	}
}
