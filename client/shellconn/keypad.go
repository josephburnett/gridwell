package shellconn

import "github.com/josephburnett/gridwell/client/contentzoom"

// The key pad: the keys a phone's keyboard has not, over a live shell (Joe,
// 2027-01-01: "send commands difficult with phone keyboard").

// PadKey is one key of the pad; the zero PadKey is a gap.
type PadKey struct {
	ID, Label string
	// Zoom is the content-zoom chord's key, for a key that sends nothing.
	Zoom string
	// data is what the key types, and appData what it types while the
	// terminal is in application cursor mode, "" where that changes nothing.
	data, appData string
}

// Pad is the pad's rows, top to bottom, the keys he named first nearest the
// thumb.
var Pad = [3][5]PadKey{
	{{ID: "ctrl-r", Label: "^R", data: "\x12"}, {ID: "ctrl-z", Label: "^Z", data: "\x1a"}, {ID: "ctrl-d", Label: "^D", data: "\x04"},
		{ID: "zoom-out", Label: "A\u2212", Zoom: contentzoom.KeyOut}, {ID: "zoom-in", Label: "A+", Zoom: contentzoom.KeyIn}},
	{{ID: "shift-tab", Label: "\u21e7Tab", data: "\x1b[Z"}, {ID: "tab", Label: "Tab", data: "\t"}, {},
		{ID: "up", Label: "\u2191", data: "\x1b[A", appData: "\x1bOA"}, {}},
	{{ID: "esc", Label: "Esc", data: "\x1b"}, {ID: "ctrl-c", Label: "^C", data: "\x03"},
		{ID: "left", Label: "\u2190", data: "\x1b[D", appData: "\x1bOD"}, {ID: "down", Label: "\u2193", data: "\x1b[B", appData: "\x1bOB"},
		{ID: "right", Label: "\u2192", data: "\x1b[C", appData: "\x1bOC"}},
}

// Data is what k types, "" for a gap or a zoom; appCursor is the terminal's
// application cursor mode (xterm's applicationCursorKeysMode).
func (k PadKey) Data(appCursor bool) string {
	if appCursor && k.appData != "" {
		return k.appData
	}
	return k.data
}

// The pad's box in px: a key a thumb hits, and the gap round each.
const (
	PadKeyPx = 44.0
	PadGapPx = 4.0
	PadW     = float64(len(Pad[0]))*(PadKeyPx+PadGapPx) + PadGapPx
	PadH     = float64(len(Pad))*(PadKeyPx+PadGapPx) + PadGapPx
)

// PadAt is the pad's top left: its right end at right and its foot a gap
// above bottom, held inside a window winW wide.
func PadAt(right, bottom, winW float64) (x, y float64) {
	return max(0, min(right, winW)-PadW), max(0, bottom-PadGapPx-PadH)
}
