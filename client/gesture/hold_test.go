package gesture

import (
	"testing"

	"github.com/josephburnett/gridwell/client/pane"
)

// Three panes side by side: a drag pressed in left travels over middle to right.
var (
	left   = pane.Rect{X: 0, Y: 0, W: 400, H: 600}
	middle = pane.Rect{X: 400, Y: 0, W: 400, H: 600}
	rects  = map[string]pane.Rect{"left": left, "middle": middle, "right": {X: 800, Y: 0, W: 400, H: 600}}
)

// A drag held in its press's pane reads a pointer anywhere, another pane or
// past the window, as the nearest point inside that pane; a drag that lands
// where it is released reads the pointer as it is.
func TestHeld(t *testing.T) {
	far := [2]float64{1100, 300} // over the right pane
	cases := []struct {
		name   string
		d      Drag
		panes  []string
		sx, sy float64
		want   [2]float64
	}{
		{"tile resize released over another pane", DragTileResize, []string{"left"}, far[0], far[1], [2]float64{399.99999999999994, 300}},
		{"tile resize past the window's corner", DragTileResize, []string{"left"}, -50, -80, [2]float64{0, 0}},
		{"tile resize inside its pane", DragTileResize, []string{"left"}, 120, 40, [2]float64{120, 40}},
		{"band released over another pane", DragBand, []string{"left"}, far[0], far[1], [2]float64{399.99999999999994, 300}},
		{"split over a pane past the one across its border", DragSplit, []string{"left", "middle"}, far[0], far[1], [2]float64{799.9999999999999, 300}},
		{"split across its border", DragSplit, []string{"left", "middle"}, 500, 300, [2]float64{500, 300}},
		{"split above both its panes", DragSplit, []string{"left", "middle"}, 500, -40, [2]float64{500, 0}},
		{"move", DragMove, nil, far[0], far[1], far},
		{"copy", DragCarry, nil, far[0], far[1], far},
		{"swap", DragSwap, nil, far[0], far[1], far},
		{"pan", DragPan, nil, far[0], far[1], far},
		{"divider", DragDivider, nil, far[0], far[1], far},
		{"held drag whose pane is gone", DragTileResize, []string{"gone"}, far[0], far[1], far},
	}
	for _, c := range cases {
		x, y := Held(c.d, rects, c.panes, c.sx, c.sy)
		if [2]float64{x, y} != c.want {
			t.Errorf("%s: Held = (%v, %v), want %v", c.name, x, y, c.want)
		}
	}
}

// The held point is inside the pane, so a reader that resolves a pane from it
// finds the press's pane and no other.
func TestHeldPointIsInsideThePane(t *testing.T) {
	x, y := Held(DragTileResize, rects, []string{"left"}, 1100, 900)
	if !left.Contains(x, y) || middle.Contains(x, y) {
		t.Fatalf("held point (%v, %v) is not inside the press's pane alone", x, y)
	}
}
