package gesture

import (
	"math"

	"github.com/josephburnett/gridwell/client/pane"
)

// Drag is the drag in flight, by where its pointer acts.
type Drag int

const (
	DragNone Drag = iota
	// DragMove, DragCarry (a right-drag's copy or link) and DragSwap land in
	// the pane they are released over.
	DragMove
	DragCarry
	DragSwap
	// DragPan moves its pane's view by the pointer's travel, DragDivider the
	// split it grabbed, and DragStrip the + menu's strip: none lands in a pane.
	DragPan
	DragDivider
	DragStrip
	// DragTileResize, DragBand and DragSplit act in the pane they were
	// pressed in; a split also in the pane across the border it grabbed.
	DragTileResize
	DragBand
	DragSplit
	dragCount
)

// held is whether a drag is held in the panes it was pressed in, wherever the
// pointer goes (Joe, 2026-12-09: "It should be just constrained to pane in
// which it started."). Each has its case in the e2e held-drags.spec.ts.
var held = [dragCount]bool{DragTileResize: true, DragBand: true, DragSplit: true}

// Held is the point drag d reads for the pointer at (sx, sy): for a held drag
// the nearest point inside one of the panes ids names, the first on a tie, so
// a reader resolving a pane from it finds one of them; for any other, the
// pointer.
func Held(d Drag, rects map[string]pane.Rect, ids []string, sx, sy float64) (float64, float64) {
	if !held[d] {
		return sx, sy
	}
	x, y, best := sx, sy, math.Inf(1)
	for _, id := range ids {
		if r, ok := rects[id]; ok {
			if cx, cy := r.Clamp(sx, sy); math.Hypot(cx-sx, cy-sy) < best {
				x, y, best = cx, cy, math.Hypot(cx-sx, cy-sy)
			}
		}
	}
	return x, y
}
