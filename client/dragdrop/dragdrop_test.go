package dragdrop

import (
	"math"
	"strings"
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// mkPane is NewPane for a layout a test knows is one.
func mkPane(x, y, w, h, cx, cy, zoom, cellPx float64) Pane {
	v, err := rpc.NewFraming(cx, cy, zoom)
	if err != nil {
		panic(err)
	}
	p, ok := NewPane(x, y, w, h, v, cellPx)
	if !ok {
		panic("not a pane")
	}
	return p
}

// A pane with no area or no cell size is no pane, so nothing downstream can
// divide by it.
func TestNewPaneRefusesWhatHasNoCells(t *testing.T) {
	v, _ := rpc.NewFraming(0, 0, 1)
	for _, c := range [][5]float64{
		{0, 0, 0, 600, 64}, {0, 0, 800, 0, 64}, {0, 0, -1, 600, 64},
		{0, 0, 800, 600, 0}, {math.NaN(), 0, 800, 600, 64}, {0, 0, math.Inf(1), 600, 64},
	} {
		if p, ok := NewPane(c[0], c[1], c[2], c[3], v, c[4]); ok {
			t.Errorf("NewPane%v = %+v, want none", c, p)
		}
	}
}

func TestScreenToCellRoundTrip(t *testing.T) {
	p := mkPane(100, 50, 800, 600, 5, 7, 1.5, 64)
	for _, c := range []struct{ x, y float64 }{
		{0, 0}, {-3, 4}, {12.5, -2.25}, {1e3, -1e3},
	} {
		sx, sy := p.CellToScreen(c.x, c.y)
		gx, gy := p.ScreenToCell(sx, sy)
		if !near(gx, c.x) || !near(gy, c.y) {
			t.Errorf("round trip (%v,%v) -> (%v,%v)", c.x, c.y, gx, gy)
		}
	}
}

func TestSnapToCell(t *testing.T) {
	cases := map[float64]int64{
		0: 0, 0.4: 0, 0.5: 1, 0.6: 1, 1.4: 1, 1.5: 2,
		-0.1: 0, -0.5: -1, -0.6: -1, -1.4: -1, -1.5: -2,
	}
	for in, want := range cases {
		if got := SnapToCell(in); got != want {
			t.Errorf("SnapToCell(%v) = %d, want %d", in, got, want)
		}
	}
}

func TestChildPreviewRoundTrip(t *testing.T) {
	parent := mkPane(0, 0, 800, 600, 0, 0, 1.0, 64)
	door := struct {
		X, Y, W, H     int64
		ViewCx, ViewCy float64
	}{X: -1, Y: 2, W: 3, H: 4, ViewCx: 11.5, ViewCy: -3}
	// An unvisited door falls back to a ratio of 1/8, so a 64 px parent
	// cell gives 8 px child cells.
	cp := ChildPreviewFor(parent, door, 1.0/8.0)
	if !near(cp.CellPx, 8) {
		t.Errorf("CellPx = %v, want 8", cp.CellPx)
	}
	// Round-trip child cell coordinates through the screen mapping.
	for _, c := range []struct{ cx, cy float64 }{
		{0, 0}, {10, -5}, {11.5, -4.25}, {-7, 12},
	} {
		sx, sy := cp.CellToScreen(c.cx, c.cy)
		gx, gy := cp.ChildCellAtScreen(sx, sy)
		if !near(gx, c.cx) || !near(gy, c.cy) {
			t.Errorf("round trip (%v,%v) -> (%v,%v)", c.cx, c.cy, gx, gy)
		}
	}
}

func TestChildPreviewCenterAlignsWithViewCenter(t *testing.T) {
	// The preview's view center lands at the door's screen center, which
	// is the calibration zoomtrans relies on.
	parent := mkPane(0, 0, 1000, 1000, 0, 0, 2.0, 64)
	door := struct {
		X, Y, W, H     int64
		ViewCx, ViewCy float64
	}{X: 0, Y: 0, W: 4, H: 4, ViewCx: 2, ViewCy: 2}
	cp := ChildPreviewFor(parent, door, 1.0/8.0)
	doorCenterX, doorCenterY := parent.CellToScreen(2, 2) // center of 4×4 door at (0,0)
	// The door's view center is also (2, 2) in child cells.
	viewCenterScreenX, viewCenterScreenY := cp.CellToScreen(2, 2)
	if !near(viewCenterScreenX, doorCenterX) || !near(viewCenterScreenY, doorCenterY) {
		t.Errorf("view center maps to (%v,%v), want (%v,%v)",
			viewCenterScreenX, viewCenterScreenY, doorCenterX, doorCenterY)
	}
}

func TestTileContainsCell(t *testing.T) {
	cases := []struct {
		x, y, w, h, cx, cy int64
		want               bool
	}{
		{0, 0, 1, 1, 0, 0, true},
		{0, 0, 1, 1, 1, 0, false},
		{0, 0, 1, 1, 0, 1, false},
		{2, 3, 4, 5, 2, 3, true},
		{2, 3, 4, 5, 5, 7, true},
		{2, 3, 4, 5, 6, 7, false},
		{2, 3, 4, 5, 5, 8, false},
		{-2, -3, 2, 2, -2, -3, true},
		{-2, -3, 2, 2, -1, -2, true},
		{-2, -3, 2, 2, 0, -2, false},
	}
	for _, c := range cases {
		got := TileContainsCell(c.x, c.y, c.w, c.h, c.cx, c.cy)
		if got != c.want {
			t.Errorf("TileContainsCell(%d,%d,%d,%d,%d,%d) = %v, want %v",
				c.x, c.y, c.w, c.h, c.cx, c.cy, got, c.want)
		}
	}
}

// SnapToCell would round the lower-right portion forward and miss half of
// every tile.
func TestFloorCellAtCoversWholeCell(t *testing.T) {
	const origin = 100.0
	const cs = 10.0
	// Every case wanting (0, 0) would round elsewhere under SnapToCell.
	cases := []struct {
		sx, sy float64
		wantX  int64
		wantY  int64
	}{
		{100.0, 100.0, 0, 0},   // top-left corner
		{100.5, 100.0, 0, 0},   // just inside left edge
		{104.5, 104.5, 0, 0},   // dead center
		{105.0, 105.0, 0, 0},   // SnapToCell would say (1,1) here
		{107.0, 107.0, 0, 0},   // right-half (SnapToCell: (1,1))
		{109.99, 109.99, 0, 0}, // bottom-right interior
		{110.0, 100.0, 1, 0},   // exact next-cell boundary on X
		{100.0, 110.0, 0, 1},   // exact next-cell boundary on Y
		{99.99, 100.0, -1, 0},  // just outside left → previous cell
		{100.0, 99.99, 0, -1},  // just outside top → previous cell
	}
	for _, c := range cases {
		gotX, gotY := FloorCellAt(origin, origin, cs, c.sx, c.sy)
		if gotX != c.wantX || gotY != c.wantY {
			t.Errorf("FloorCellAt(%.2f, %.2f) = (%d, %d), want (%d, %d)",
				c.sx, c.sy, gotX, gotY, c.wantX, c.wantY)
		}
		// Catch anything that aliases the two functions.
		snapX := SnapToCell((c.sx - origin) / cs)
		snapY := SnapToCell((c.sy - origin) / cs)
		if c.sx == 105.0 && c.sy == 105.0 && snapX == gotX && snapY == gotY {
			t.Error("SnapToCell unexpectedly agrees at the 0.5 midpoint — guard test no longer protective")
		}
	}
}

// A match on anything a copy shares with its source would suppress every
// copy of the dragged tile.
func TestHiddenMatchByTileIDNotLineage(t *testing.T) {
	const sourceID = "5"
	const copyID = "7" // a different row showing the same content
	const otherID = "9"

	src := Carry{{ID: sourceID}}
	if !HiddenMatch(src, "p1", "p1", sourceID) {
		t.Error("dragged source tile should be hidden in its pane")
	}
	if HiddenMatch(src, "p1", "p1", copyID) {
		t.Error("a copy (different row id) must NOT be hidden")
	}
	if HiddenMatch(src, "p1", "p1", otherID) {
		t.Error("an unrelated tile must NOT be hidden")
	}
	if HiddenMatch(src, "p1", "p2", sourceID) {
		t.Error("source tile in a DIFFERENT pane must NOT be hidden")
	}
	if HiddenMatch(nil, "p1", "p1", sourceID) {
		t.Error("no active hide must hide nothing")
	}
	set := Carry{{ID: sourceID}, {ID: otherID}}
	if !HiddenMatch(set, "p1", "p1", otherID) {
		t.Error("every tile a set move carries should be hidden")
	}
}

func TestInTileCenter(t *testing.T) {
	// A 3x3 tile at the origin has a center band of [1, 2] on both axes.
	cases := []struct {
		name         string
		x, y, w, h   int64
		cellX, cellY float64
		wantInCenter bool
	}{
		{"dead center", 0, 0, 3, 3, 1.5, 1.5, true},
		{"on left edge of center band", 0, 0, 3, 3, 1.0, 1.5, true},
		{"on right edge of center band", 0, 0, 3, 3, 2.0, 1.5, true},
		{"just outside left", 0, 0, 3, 3, 0.99, 1.5, false},
		{"just outside top", 0, 0, 3, 3, 1.5, 0.99, false},
		{"1x1 tile, exact center", 5, 5, 1, 1, 5.5, 5.5, true},
		{"1x1 tile, edge", 5, 5, 1, 1, 5.0, 5.0, false},
		{"offset tile", 10, 20, 6, 6, 13, 23, true},
	}
	for _, c := range cases {
		got := InTileCenter(c.x, c.y, c.w, c.h, c.cellX, c.cellY)
		if got != c.wantInCenter {
			t.Errorf("%s: InTileCenter = %v, want %v", c.name, got, c.wantInCenter)
		}
	}
}

func TestRangeFromAnchors(t *testing.T) {
	cases := []struct {
		name         string
		pin, moving  int64
		origRight    bool
		wantS, wantL int64
	}{
		{"moving > pin", 3, 8, true, 3, 5},
		{"moving < pin", 8, 3, true, 3, 5},
		{"degenerate, orig was right of pin", 5, 5, true, 5, 1},
		{"degenerate, orig was left of pin", 5, 5, false, 4, 1},
		{"negative pin", -2, 3, true, -2, 5},
	}
	for _, c := range cases {
		s, l := RangeFromAnchors(c.pin, c.moving, c.origRight)
		if s != c.wantS || l != c.wantL {
			t.Errorf("%s: RangeFromAnchors(%d,%d,%v) = (%d,%d), want (%d,%d)",
				c.name, c.pin, c.moving, c.origRight, s, l, c.wantS, c.wantL)
		}
	}
}

func TestResizeAnchorsAndCursor(t *testing.T) {
	// A tile at (10, 20, 4, 4), clicked in the bottom-right quadrant, pins
	// the top-left corner.
	br := ResizeAnchorsFor(10, 20, 4, 4, 13.7, 23.7)
	if br.PinX != 10 || br.PinY != 20 || br.OrigMovingX != 14 || br.OrigMovingY != 24 {
		t.Errorf("BR quadrant: bad anchors %+v", br)
	}
	if br.ClickCellX != 14 || br.ClickCellY != 24 {
		t.Errorf("BR quadrant: bad click cell %+v", br)
	}
	// No cursor movement leaves the tile alone.
	x, y, w, h := ResizeFromCursor(br, br.ClickCellX, br.ClickCellY)
	if x != 10 || y != 20 || w != 4 || h != 4 {
		t.Errorf("BR + no movement: got (%d,%d,%d,%d), want (10,20,4,4)", x, y, w, h)
	}
	// Two cells right and one down grows the bottom-right corner.
	x, y, w, h = ResizeFromCursor(br, br.ClickCellX+2, br.ClickCellY+1)
	if x != 10 || y != 20 || w != 6 || h != 5 {
		t.Errorf("BR + (+2,+1): got (%d,%d,%d,%d), want (10,20,6,5)", x, y, w, h)
	}
	// Dragging back past the pin puts the cursor cell at PinX-1.
	x, y, w, h = ResizeFromCursor(br, br.PinX-1, br.PinY-1)
	if w < 1 || h < 1 {
		t.Errorf("crossover should keep w,h >= 1; got (%d,%d,%d,%d)", x, y, w, h)
	}

	// A click in the top-left quadrant pins the bottom-right corner.
	tl := ResizeAnchorsFor(10, 20, 4, 4, 10.2, 20.2)
	if tl.PinX != 14 || tl.PinY != 24 || tl.OrigMovingX != 10 || tl.OrigMovingY != 20 {
		t.Errorf("TL quadrant: bad anchors %+v", tl)
	}
	x, y, w, h = ResizeFromCursor(tl, tl.ClickCellX-1, tl.ClickCellY-1)
	if x != 9 || y != 19 || w != 5 || h != 5 {
		t.Errorf("TL + (-1,-1): got (%d,%d,%d,%d), want (9,19,5,5)", x, y, w, h)
	}
}

func TestPaneCellAt(t *testing.T) {
	// A 1000x800 pane centered on cell (0, 0), 64 px cells, zoom 1.
	p := mkPane(0, 0, 1000, 800, 0, 0, 1, 64)
	// The pane center at (500, 400) is cell (0, 0).
	cx, cy := p.CellAt(500, 400)
	if cx != 0 || cy != 0 {
		t.Errorf("center: got (%d,%d), want (0,0)", cx, cy)
	}
	// One cell right of center is cell (1, 0).
	cx, cy = p.CellAt(500+64, 400)
	if cx != 1 || cy != 0 {
		t.Errorf("one cell right: got (%d,%d), want (1,0)", cx, cy)
	}
	// Just inside the next cell.
	cx, cy = p.CellAt(500+0.1, 400)
	if cx != 0 || cy != 0 {
		t.Errorf("just barely positive: got (%d,%d), want (0,0)", cx, cy)
	}
	// The lower-right half of cell (5, 3), where rounding would advance.
	sx, sy := p.CellToScreen(5.8, 3.8)
	cx, cy = p.CellAt(sx, sy)
	if cx != 5 || cy != 3 {
		t.Errorf("lower-right half: got (%d,%d), want (5,3)", cx, cy)
	}
}

// A click lands on what it hits: the verdict never asks which pane had focus,
// so there is no input that makes a bare click focus-only.
func TestDecideDropBareClickAlwaysNavigates(t *testing.T) {
	if got := DecideDrop(DropInput{Started: false, TileID: "u/1"}); got != DropNavigate {
		t.Errorf("bare click = %v, want DropNavigate", got)
	}
	if got := DecideDrop(DropInput{Started: false, SplitNav: true, TileID: "u/1"}); got != DropNavigateSplit {
		t.Errorf("ctrl bare click = %v, want DropNavigateSplit", got)
	}
}

// Rejected before the RPC, so no reconcile notice follows.
func TestDecideDropTargetRefusesTiles(t *testing.T) {
	base := DropInput{Started: true, TileID: "u/1", HasTarget: true, TargetRefusesTiles: true, MovesAsLink: true}
	if got := DecideDrop(base); got != DropRejected {
		t.Errorf("left-drag link onto read-only grid = %v, want DropRejected", got)
	}
	cp := base
	cp.Intent = IntentCopy
	if got := DecideDrop(cp); got != DropRejected {
		t.Errorf("copy onto read-only grid = %v, want DropRejected", got)
	}
	ok := base
	ok.TargetRefusesTiles = false
	if got := DecideDrop(ok); got != DropLink {
		t.Errorf("left-drag link onto writable grid = %v, want DropLink", got)
	}
}

// Read-only gates arrivals, not placement: a same-grid left-drag is a
// rearrangement the node persists on every grid.
func TestDecideDropReadOnlyPlacement(t *testing.T) {
	rearrange := DropInput{Started: true, TileID: "u/1", HasTarget: true,
		TargetRefusesTiles: true, SameGrid: true}
	if got := DecideDrop(rearrange); got != DropMove {
		t.Errorf("same-grid move on read-only grid = %v, want DropMove", got)
	}
	cp := rearrange
	cp.Intent = IntentCopy
	if got := DecideDrop(cp); got != DropRejected {
		t.Errorf("same-grid copy on read-only grid = %v, want DropRejected (creation)", got)
	}
	// A left-drag that moves goes to another grid that takes no new
	// tiles; one that links creates, and is refused.
	across := rearrange
	across.SameGrid = false
	if got := DecideDrop(across); got != DropMove {
		t.Errorf("cross-grid move in one read-only namespace = %v, want DropMove", got)
	}
	across.MovesAsLink = true
	if got := DecideDrop(across); got != DropRejected {
		t.Errorf("a left-drag that links onto a read-only grid = %v, want DropRejected (a link creates)", got)
	}
}

// Grid.moves on both ends decides a move to another grid of one namespace,
// and an end not yet read is the server's to decide.
func TestMoveForbidden(t *testing.T) {
	cases := []struct {
		name               string
		sameGrid           bool
		movesAsLink        bool
		srcMoves, srcKnown bool
		dstMoves, dstKnown bool
		want               bool
	}{
		{"same grid, neither moves", true, false, false, true, false, true, false},
		{"across grids, both move (home, fs)", false, false, true, true, true, true, false},
		{"from a grid that does not move (proc)", false, false, false, true, true, true, true},
		{"to a grid that does not move", false, false, true, true, false, true, true},
		{"neither moves (a mailbox)", false, false, false, true, false, true, true},
		{"to a grid not yet read", false, false, true, true, false, false, false},
		// A left-drag that links is no move, so the stamps are exempt and
		// TargetRefusesTiles gates the destination.
		{"a left-drag that links is not forbidden", false, true, false, true, false, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := MoveForbidden(c.sameGrid, c.movesAsLink, c.srcMoves, c.srcKnown, c.dstMoves, c.dstKnown); got != c.want {
				t.Errorf("MoveForbidden = %v, want %v", got, c.want)
			}
		})
	}
}

// Three call sites branch on this, so a wrong answer lets a copy land on its
// own source or gates a rearrangement a read-only grid should accept.
func TestIntentCreates(t *testing.T) {
	var zero Intent
	if zero != IntentMove {
		t.Errorf("zero Intent = %v, want IntentMove", zero)
	}
	for _, c := range []struct {
		in   Intent
		want bool
	}{
		{IntentMove, false},
		{IntentCopy, true},
		{IntentLink, true},
	} {
		if got := c.in.Creates(); got != c.want {
			t.Errorf("Intent(%d).Creates() = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestDecideDrop(t *testing.T) {
	// base is a started left-drag of a real tile over an empty target
	// cell, the DropMove case. Each row flips only the fields under test.
	base := DropInput{Started: true, TileID: "7", HasTarget: true}

	cases := []struct {
		name string
		in   DropInput
		want DropAction
	}{
		// The happy paths.
		{"clean left drag -> move", base, DropMove},
		{"clean right drag -> copy",
			DropInput{Started: true, TileID: "7", HasTarget: true, Intent: IntentCopy}, DropCopy},

		// Early branches beat everything.
		{"bare click -> navigate (beats all)",
			DropInput{Started: false, FromMenu: true, TileID: "7", OverDelete: true, HasTarget: true}, DropNavigate},
		{"ctrl bare click -> navigate in a split",
			DropInput{Started: false, SplitNav: true, TileID: "7"}, DropNavigateSplit},
		{"ctrl held on a started drag -> still a plain move",
			DropInput{Started: true, SplitNav: true, TileID: "7", HasTarget: true}, DropMove},
		{"menu item -> create (beats pan)",
			DropInput{Started: true, FromMenu: true, TileID: "", HasTarget: true}, DropFromMenu},
		{"pan (tileID \"\") -> panEnd (beats delete and the target check)",
			DropInput{Started: true, TileID: "", OverDelete: true, HasTarget: true}, DropPanEnd},
		{"pan off any pane -> still panEnd",
			DropInput{Started: true, TileID: "", HasTarget: false}, DropPanEnd},
		// A creation needs a destination like every other landing arm. A
		// swatch released over a content descent resolves no target.
		{"menu item with no target -> rejected",
			DropInput{Started: true, FromMenu: true, TileID: "", HasTarget: false}, DropRejected},

		// Delete fires and outranks the placement arms.
		{"over delete button -> delete",
			DropInput{Started: true, TileID: "7", OverDelete: true}, DropDelete},
		{"delete wins over an occupied target (precedence)",
			DropInput{Started: true, TileID: "7", OverDelete: true, HasTarget: true, Occupied: true}, DropDelete},
		{"delete fires even with no target",
			DropInput{Started: true, TileID: "7", OverDelete: true, HasTarget: false}, DropDelete},

		// Rejection cases, one cause each.
		{"no target -> rejected",
			DropInput{Started: true, TileID: "7", HasTarget: false}, DropRejected},
		{"forbidden cross-grid move -> rejected",
			DropInput{Started: true, TileID: "7", HasTarget: true, Forbidden: true}, DropRejected},
		{"same cell -> rejected",
			DropInput{Started: true, TileID: "7", HasTarget: true, SameCell: true}, DropRejected},
		{"occupied -> rejected",
			DropInput{Started: true, TileID: "7", HasTarget: true, Occupied: true}, DropRejected},

		// The copy intent.
		{"copy with a clean target -> copy",
			DropInput{Started: true, TileID: "7", HasTarget: true, Intent: IntentCopy}, DropCopy},
		// SameCell and Occupied still reject a copy.
		{"copy onto occupied -> rejected",
			DropInput{Started: true, TileID: "7", HasTarget: true, Intent: IntentCopy, Occupied: true}, DropRejected},
		{"copy onto same cell -> rejected",
			DropInput{Started: true, TileID: "7", HasTarget: true, Intent: IntentCopy, SameCell: true}, DropRejected},
		// Forbidden is a per-gesture input, and the verdict treats a
		// forbidden copy like a forbidden move.
		{"forbidden copy -> rejected",
			DropInput{Started: true, TileID: "7", HasTarget: true, Intent: IntentCopy, Forbidden: true}, DropRejected},

		// The link intent, ctrl with a right-drag. The gesture asks for a
		// link, so it links inside one namespace too.
		{"ctrl right drag in one namespace -> link",
			DropInput{Started: true, TileID: "7", HasTarget: true, Intent: IntentLink}, DropLink},
		// Where a plain left-drag links, the modifier reaches the same verdict.
		{"ctrl right drag where a move links -> link",
			DropInput{Started: true, TileID: "7", HasTarget: true, Intent: IntentLink, MovesAsLink: true}, DropLink},
		// A link lands a new row, so the source cell is a real neighbor
		// and a read-only grid refuses it.
		{"ctrl right drag onto occupied -> rejected",
			DropInput{Started: true, TileID: "7", HasTarget: true, Intent: IntentLink, Occupied: true}, DropRejected},
		{"ctrl right drag onto same cell -> rejected",
			DropInput{Started: true, TileID: "7", HasTarget: true, Intent: IntentLink, SameCell: true}, DropRejected},
		{"ctrl right drag onto a read-only grid -> rejected",
			DropInput{Started: true, TileID: "7", HasTarget: true, Intent: IntentLink, TargetRefusesTiles: true}, DropRejected},
		{"ctrl right drag in the tile's own read-only grid -> rejected (creation)",
			DropInput{Started: true, TileID: "7", HasTarget: true, Intent: IntentLink, TargetRefusesTiles: true, SameGrid: true}, DropRejected},
		{"ctrl right drag over delete still deletes",
			DropInput{Started: true, TileID: "7", OverDelete: true, Intent: IntentLink}, DropDelete},

		// A left-drag links where rpc.MoveRefusal refuses the move: a file
		// onto a Gridwell grid, anything across a connection.
		{"a left-drag that links -> link",
			DropInput{Started: true, TileID: "7", HasTarget: true, MovesAsLink: true}, DropLink},
		// A left-drag that moves, home's row onto a directory's grid as
		// onto another home grid (CLAUDE.md, 2026-11-08).
		{"a left-drag that moves to another grid -> move",
			DropInput{Started: true, TileID: "7", HasTarget: true}, DropMove},
		{"a right drag where a move links still copies",
			DropInput{Started: true, TileID: "7", HasTarget: true, MovesAsLink: true, Intent: IntentCopy}, DropCopy},
		// A right-drag links where rpc.CopyOf makes a link: a directory's
		// door, a file onto a Gridwell grid, a link (CLAUDE.md, 2026-10-20,
		// 2026-11-08), so the ghost shows the link it lands.
		{"a right drag that copies as a link -> link",
			DropInput{Started: true, TileID: "7", HasTarget: true, Intent: IntentCopy, CopiesAsLink: true}, DropLink},
		{"a left-drag link onto occupied -> rejected",
			DropInput{Started: true, TileID: "7", HasTarget: true, MovesAsLink: true, Occupied: true}, DropRejected},
		{"a left-drag link onto read-only target -> rejected",
			DropInput{Started: true, TileID: "7", HasTarget: true, MovesAsLink: true, TargetRefusesTiles: true}, DropRejected},
		{"a left-drag link over delete still deletes",
			DropInput{Started: true, TileID: "7", OverDelete: true, MovesAsLink: true}, DropDelete},
		{"right drag of anything into a grid that takes no tiles -> rejected",
			DropInput{Started: true, TileID: "7", HasTarget: true, Intent: IntentCopy, TargetRefusesTiles: true}, DropRejected},
	}
	for _, c := range cases {
		if got := DecideDrop(c.in); got != c.want {
			t.Errorf("%s: DecideDrop(%+v) = %v, want %v", c.name, c.in, got, c.want)
		}
	}
}

func TestCarryCopiesAsLink(t *testing.T) {
	door := &gridwellv1.Tile{Kind: rpc.KindDoor, Id: rpc.QualifyID("n", rpc.KeyTileID("/r/d")), ChildGridId: rpc.QualifyID("n", rpc.KeyTileID("/r/d"))}
	link := &gridwellv1.Tile{Kind: rpc.KindDoor, Id: "n/7", ChildGridId: "n/laptop/8", Link: true}
	leafLink := &gridwellv1.Tile{Kind: rpc.KindText, Id: "n/6", LinkTargetId: "n/4"}
	text := &gridwellv1.Tile{Kind: rpc.KindText, Id: "n/4"}
	shell := &gridwellv1.Tile{Kind: rpc.KindShell, Id: "n/5"}
	page := &gridwellv1.Tile{Kind: rpc.KindURL, ServesPage: true, Id: rpc.QualifyID("n", rpc.KeyTileID("/r/p.png"))}
	md := &gridwellv1.Tile{Kind: rpc.KindText, Id: rpc.QualifyID("n", rpc.KeyTileID("/r/notes.md"))}
	txt := &gridwellv1.Tile{Kind: rpc.KindText, Id: rpc.QualifyID("n", rpc.KeyTileID("/r/notes.txt"))}
	const home, far = "n/9", "n/laptop/2"
	dir := rpc.QualifyID("n", rpc.KeyTileID("/r/e"))
	cases := []struct {
		name           string
		rows           []*gridwellv1.Tile
		dest           string
		accepts, known bool
		want           bool
	}{
		{"a source's door", []*gridwellv1.Tile{door}, home, false, true, true},
		{"two source doors", []*gridwellv1.Tile{door, door}, home, false, true, true},
		{"a directory never copies", []*gridwellv1.Tile{door}, far, true, true, true},
		{"a grid not yet read: the server decides", []*gridwellv1.Tile{{Kind: rpc.KindDoor, Id: "n/3", ChildGridId: "n/8"}}, home, false, false, false},
		// A source's text copies its bytes, so a carry holding one is a
		// copy, and the server links the doors in it row by row.
		{"a source door with a source text", []*gridwellv1.Tile{door, text}, far, false, true, false},
		{"a served page, wherever it sits", []*gridwellv1.Tile{page}, home, true, true, true},
		{"a source door with a served page", []*gridwellv1.Tile{door, page}, home, false, true, true},
		{"a markdown file onto a Gridwell grid links", []*gridwellv1.Tile{md}, home, false, true, true},
		{"any other file links", []*gridwellv1.Tile{txt}, home, false, true, true},
		{"a file into a directory of its node copies on disk", []*gridwellv1.Tile{txt}, dir, false, true, false},
		{"a text into a directory copies", []*gridwellv1.Tile{text}, dir, true, true, false},
		{"a link door copies as a link", []*gridwellv1.Tile{link}, far, true, true, true},
		{"a leaf link copies as a link", []*gridwellv1.Tile{leafLink}, far, true, true, true},
		// A tmux lives on the node that started it (CLAUDE.md, 2026-10-01).
		{"a shell across sources links", []*gridwellv1.Tile{shell}, far, true, true, true},
		{"a shell within its source copies", []*gridwellv1.Tile{shell}, home, true, true, false},
		{"a text across sources copies", []*gridwellv1.Tile{text}, far, true, true, false},
		{"nothing carried", nil, far, false, true, false},
	}
	for _, c := range cases {
		if got := CarryCopiesAsLink(c.rows, c.dest, c.accepts, c.known); got != c.want {
			t.Errorf("%s: CarryCopiesAsLink = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestGhostPlanForDrop(t *testing.T) {
	const (
		srcSz = 50.0
		tgtSz = 80.0
	)
	cases := []struct {
		name      string
		action    DropAction
		forbidden bool
		want      GhostPlan
	}{
		{"delete shrinks and fragments", DropDelete, false,
			GhostPlan{TargetCellSize: srcSz * 0.2, Fragmentation: 1.0}},
		{"rejected forbidden cross-grid: no-entry", DropRejected, true,
			GhostPlan{TargetCellSize: srcSz, Forbidden: true, Cursor: "not-allowed"}},
		{"rejected off-canvas: glide back, no badge", DropRejected, false,
			GhostPlan{TargetCellSize: srcSz}},
		{"move snaps to target cell", DropMove, false,
			GhostPlan{TargetCellSize: tgtSz}},
		{"copy snaps to target cell", DropCopy, false,
			GhostPlan{TargetCellSize: tgtSz}},
		// A cross-namespace left-drag previews as a link, or the source's
		// survival after the drop would read as a surprise duplicate.
		{"link snaps to target cell with the chain badge", DropLink, false,
			GhostPlan{TargetCellSize: tgtSz, Link: true}},
		{"paste outlines the shell", DropPaste, false,
			GhostPlan{TargetCellSize: tgtSz, Outline: true}},
		// The copy swatch keeps its size over the tile it copies, which it
		// outlines.
		{"the copy swatch outlines the tile", DropTemplate, false,
			GhostPlan{TargetCellSize: srcSz, Outline: true}},
	}
	for _, c := range cases {
		got := GhostPlanForDrop(c.action, DropInput{Forbidden: c.forbidden}, srcSz, tgtSz)
		if got != c.want {
			t.Errorf("%s: GhostPlanForDrop = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestDropsIntoDoor(t *testing.T) {
	cases := []struct {
		name                               string
		isDoor                             bool
		childGridID, tileID, draggedTileID string
		want                               bool
	}{
		{"open door takes the drop", true, "g9", "t1", "t2", true},
		{"non-door never takes it", false, "g9", "t1", "t2", false},
		{"door with no child never takes it", true, "", "t1", "t2", false},
		{"the dragged door itself never takes it (self-cycle)", true, "g9", "t1", "t1", false},
		{"a door the set carries never takes it", true, "g9", "t3", "t1,t3", false},
		{"no drag in flight still takes it", true, "g9", "t1", "", true},
	}
	for _, c := range cases {
		var carried Carry
		for _, id := range strings.Split(c.draggedTileID, ",") {
			if id != "" {
				carried = append(carried, Member{ID: id})
			}
		}
		if got := DropsIntoDoor(c.isDoor, c.childGridID, c.tileID, carried); got != c.want {
			t.Errorf("%s: DropsIntoDoor = %v, want %v", c.name, got, c.want)
		}
	}
}

// RectsOverlap is the client half of the placement collision contract:
// strict interior intersection, so edge adjacency is not a collision.
func TestRectsOverlap(t *testing.T) {
	cases := []struct {
		name           string
		ax, ay, aw, ah int64
		bx, by, bw, bh int64
		want           bool
	}{
		{"identical", 0, 0, 2, 2, 0, 0, 2, 2, true},
		{"one-cell shift of a 2x2 (the #231 self-cross)", 0, 0, 2, 2, 1, 0, 2, 2, true},
		{"corner touch only", 0, 0, 2, 2, 2, 2, 2, 2, false},
		{"edge adjacent", 0, 0, 2, 2, 2, 0, 2, 2, false},
		{"contained", 0, 0, 4, 4, 1, 1, 1, 1, true},
		{"disjoint", 0, 0, 2, 2, 5, 5, 1, 1, false},
	}
	for _, c := range cases {
		if got := RectsOverlap(c.ax, c.ay, c.aw, c.ah, c.bx, c.by, c.bw, c.bh); got != c.want {
			t.Errorf("%s: RectsOverlap = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestPaneShows(t *testing.T) {
	p := mkPane(0, 0, 640, 640, 0, 0, 1, 64)
	cases := []struct {
		name       string
		x, y, w, h float64
		want       bool
	}{
		{"at the center", 0, 0, 1, 1, true},
		{"straddling the left edge", -6, 0, 2, 1, true},
		{"touching the left edge", -6, 0, 1, 1, true},
		{"past the left edge", -8, 0, 1, 1, false},
		{"past the bottom edge", 0, 6, 1, 1, false},
	}
	for _, c := range cases {
		if got := p.Shows(c.x, c.y, c.w, c.h); got != c.want {
			t.Errorf("%s: Shows = %v, want %v", c.name, got, c.want)
		}
	}
}

// Every rejection names its arm, and nothing else is a rejection, so a dump
// says why a tile snapped back.
func TestWhyRejectedNamesTheArm(t *testing.T) {
	base := DropInput{Started: true, TileID: "u/1", HasTarget: true}
	cases := []struct {
		in   func(DropInput) DropInput
		want string
	}{
		{func(in DropInput) DropInput { in.HasTarget = false; return in }, noTarget},
		{func(in DropInput) DropInput { in.Forbidden = true; return in }, MovesNoTiles},
		{func(in DropInput) DropInput { in.TargetRefusesTiles, in.MovesAsLink = true, true; return in }, TakesNoTiles},
		{func(in DropInput) DropInput { in.SameGrid, in.SameCell = true, true; return in }, sameCell},
		{func(in DropInput) DropInput { in.Occupied = true; return in }, CellTaken},
		{func(in DropInput) DropInput { return in }, ""},
	}
	for _, c := range cases {
		in := c.in(base)
		if got := WhyRejected(in); got != c.want {
			t.Errorf("%+v: why %q, want %q", in, got, c.want)
		}
		if rejected := DecideDrop(in) == DropRejected; rejected != (c.want != "") {
			t.Errorf("%+v: verdict %v disagrees with why %q", in, DecideDrop(in), c.want)
		}
	}
}

// The Gridwell layer is one space over home and every directory of a node, so
// a Gridwell row moves between them; a file onto a Gridwell grid and anything
// across a connection link (rpc.MoveRefusal, CLAUDE.md 2026-11-08).
func TestCarryMovesAsLink(t *testing.T) {
	file := &gridwellv1.Tile{Kind: rpc.KindText, Id: rpc.QualifyID("n", rpc.KeyTileID("/r/a.txt"))}
	dirDoor := &gridwellv1.Tile{Kind: rpc.KindDoor, Id: rpc.QualifyID("n", rpc.KeyTileID("/r/d"))}
	text := &gridwellv1.Tile{Kind: rpc.KindText, Id: "n/4"}
	dir := rpc.QualifyID("n", rpc.KeyTileID("/r/e"))
	const home, far = "n/9", "n/laptop/2"
	cases := []struct {
		name string
		rows []*gridwellv1.Tile
		dest string
		want bool
	}{
		{"a home text onto a directory moves", []*gridwellv1.Tile{text}, dir, false},
		{"a home text onto another home grid moves", []*gridwellv1.Tile{text}, home, false},
		{"a file into another directory moves", []*gridwellv1.Tile{file}, dir, false},
		{"a file onto a Gridwell grid links", []*gridwellv1.Tile{file}, home, true},
		{"a directory onto a Gridwell grid links", []*gridwellv1.Tile{dirDoor}, home, true},
		{"a home text across a connection links", []*gridwellv1.Tile{text}, far, true},
		{"a carry with one file onto home links whole", []*gridwellv1.Tile{text, file}, home, true},
		{"nothing carried", nil, home, false},
	}
	for _, c := range cases {
		if got := CarryMovesAsLink(c.rows, c.dest); got != c.want {
			t.Errorf("%s: CarryMovesAsLink = %v, want %v", c.name, got, c.want)
		}
	}
}

// A finger does not move or delete a file (CLAUDE.md, 2026-11-08): device
// times the side of the row times the target. Every other cell is the mouse's.
func TestFingerDoesNotMoveOrDeleteAFile(t *testing.T) {
	type target struct {
		name string
		in   DropInput
	}
	base := DropInput{Started: true, TileID: "7", HasTarget: true}
	with := func(f func(*DropInput)) DropInput { in := base; f(&in); return in }
	targets := []target{
		{"its own grid", with(func(in *DropInput) { in.SameGrid = true })},
		{"another directory", base},
		{"a Gridwell grid", with(func(in *DropInput) { in.MovesAsLink = true })},
		{"a copy into another directory", with(func(in *DropInput) { in.Intent = IntentCopy })},
		{"the trashcan", DropInput{Started: true, TileID: "7", OverDelete: true}},
	}
	want := map[string][2]DropAction{ // [mouse, touch] for a file; a Gridwell row is always the mouse's
		"its own grid":                  {DropMove, DropMove},
		"another directory":             {DropMove, DropRejected},
		"a Gridwell grid":               {DropLink, DropLink},
		"a copy into another directory": {DropCopy, DropCopy},
		"the trashcan":                  {DropDelete, DropRejected},
	}
	for _, tg := range targets {
		for _, file := range []bool{false, true} {
			for _, touch := range []bool{false, true} {
				in := tg.in
				in.CarriesFile, in.Device = file, map[bool]Device{false: Mouse, true: Touch}[touch]
				w := want[tg.name][0]
				if file && touch {
					w = want[tg.name][1]
				}
				got := DecideDrop(in)
				if got != w {
					t.Errorf("%s, file %v, touch %v: DecideDrop = %v, want %v", tg.name, file, touch, got, w)
				}
				if refused := got == DropRejected; refused != NoEntry(in) || refused != (WhyRejected(in) == FingerNoFile) {
					t.Errorf("%s, file %v, touch %v: refused %v, NoEntry %v, why %q", tg.name, file, touch, refused, NoEntry(in), WhyRejected(in))
				}
			}
		}
	}
	if p := GhostPlanForDrop(DropRejected, DropInput{Forbidden: true}, 10, 0); !p.Forbidden {
		t.Errorf("a refused trashcan drop's ghost = %+v, want the badge", p)
	}
}

// The copy swatch's release copies the tile under it into the templates,
// whatever else is there, and anywhere else does nothing; its ghost shows a
// link when the copy will be one (rpc.CopyOf, as CopiesAsLink reads it).
func TestCopySwatchDrop(t *testing.T) {
	over := DropInput{Started: true, CopySwatch: true, OverTile: true, HasTarget: true}
	if got := DecideDrop(over); got != DropTemplate {
		t.Errorf("over a tile = %v, want DropTemplate", got)
	}
	shell := over
	shell.PasteTarget, shell.OverDelete = true, true
	if got := DecideDrop(shell); got != DropTemplate {
		t.Errorf("over a shell by the trashcan = %v, want DropTemplate: the copy swatch pastes and deletes nothing", got)
	}
	if got, why := DecideDrop(DropInput{Started: true, CopySwatch: true}), WhyRejected(DropInput{Started: true, CopySwatch: true}); got != DropRejected || why != noTile {
		t.Errorf("over no tile = %v %q, want rejected: no tile", got, why)
	}
	if got := DecideDrop(DropInput{CopySwatch: true}); got != DropNavigate {
		t.Errorf("a bare press = %v, want the click's arm", got)
	}
	link := over
	link.CopiesAsLink = true
	if p := GhostPlanForDrop(DropTemplate, link, 48, 80); !p.Link || !p.Outline {
		t.Errorf("a copy that links = %+v, want the link ghost outlining the tile", p)
	}
}

// An ephemeral visit's crumb right-dragged onto a grid moves the visit's row
// there, where any other crumb copies (Joe, 2026-11-19), and across a
// connection the move is refused with its reason; a ctrl + right-drag links
// to it as to any tile (Joe, 2026-11-20).
func TestAVisitCrumbMoves(t *testing.T) {
	base := DropInput{Started: true, TileID: "7", HasTarget: true, Intent: IntentCopy, FromCrumb: true}
	cases := []struct {
		name       string
		in         func(*DropInput)
		row, visit DropAction
		told       string
		rowTold    string
	}{
		{"a right-drag onto a grid", func(in *DropInput) {}, DropCopy, DropMove, "", ""},
		{"a right-drag onto a grid that refuses tiles", func(in *DropInput) { in.TargetRefusesTiles = true }, DropRejected, DropMove, "", TakesNoTiles},
		{"a right-drag onto an occupied cell", func(in *DropInput) { in.Occupied = true }, DropRejected, DropRejected, CellTaken, CellTaken},
		{"a right-drag across a connection", func(in *DropInput) { in.MovesAsLink = true }, DropCopy, DropRejected, EphemeralNoFarMove, ""},
		{"a right-drag across a connection that copies as a link", func(in *DropInput) { in.MovesAsLink, in.CopiesAsLink = true, true }, DropLink, DropRejected, EphemeralNoFarMove, ""},
		{"a right-drag that copies as a link", func(in *DropInput) { in.CopiesAsLink = true }, DropLink, DropMove, "", ""},
		{"a ctrl + right-drag", func(in *DropInput) { in.Intent = IntentLink }, DropLink, DropLink, "", ""},
		{"a ctrl + right-drag across a connection", func(in *DropInput) { in.Intent, in.MovesAsLink, in.CopiesAsLink = IntentLink, true, true }, DropLink, DropLink, "", ""},
		{"a drop on a shell", func(in *DropInput) { in.PasteTarget, in.Intent = true, IntentLink }, DropPaste, DropPaste, "", ""},
		{"a right-drop on a shell", func(in *DropInput) { in.PasteTarget = true }, DropPaste, DropPaste, "", ""},
	}
	for _, c := range cases {
		for _, eph := range []bool{false, true} {
			in := base
			c.in(&in)
			in.CarriesEphemeral = eph
			want, told := c.row, c.rowTold
			if eph {
				want, told = c.visit, c.told
			}
			if got := DecideDrop(in); got != want {
				t.Errorf("%s, ephemeral %v: DecideDrop = %v, want %v", c.name, eph, got, want)
			}
			if NoEntry(in) != (told != "") || Told(in) != told {
				t.Errorf("%s, ephemeral %v: NoEntry %v, told %q, want %q", c.name, eph, NoEntry(in), Told(in), told)
			}
		}
	}
	visit := base
	visit.CarriesEphemeral = true
	if p := GhostPlanForDrop(DropMove, visit, 40, 80); p.Link || p.Forbidden {
		t.Errorf("a visit's move ghost = %+v, want a plain ghost", p)
	}
	if forbid := visit; DecideDrop(forbid) != DropMove {
		t.Errorf("a visit's move = %v, want DropMove", DecideDrop(forbid))
	} else if forbid.Forbidden = true; DecideDrop(forbid) != DropRejected || !NoEntry(forbid) {
		t.Errorf("a visit's move the grids forbid = %v, want refused under the badge as any move", DecideDrop(forbid))
	}
	visit.FromCrumb = false
	if got := DecideDrop(visit); got != DropCopy {
		t.Errorf("a scratch row's right-drag off a grid = %v, want a copy: only a crumb keeps a visit", got)
	}
}

// A visit's crumb right-dragged moves it, and a move reads the row, never
// what a copy of it would become: the verdict is a left-drag's of the same
// row from a grid, whatever the row and wherever it lands (Joe, 2026-11-20:
// "If I drag from a grid, from the menu, or from the nav, the answer should
// be the same."). The one named exception: across a connection a left-drag
// links and a visit's move is refused, since nothing moves across one.
func TestAVisitMovesAsALeftDragDoes(t *testing.T) {
	const home, dir, far = "abcdefg/3", "abcdefg/~L3RtcA", "abcdefg/hijklmn/5"
	rows := []struct {
		name    string
		row     *gridwellv1.Tile
		accepts bool
	}{
		{"a text", &gridwellv1.Tile{Id: "abcdefg/12", Kind: rpc.KindText}, true},
		{"a link", &gridwellv1.Tile{Id: "abcdefg/12", Kind: rpc.KindText, LinkTargetId: "abcdefg/40"}, true},
		{"a door onto a directory", &gridwellv1.Tile{Id: "abcdefg/12", Kind: rpc.KindDoor, Link: true, ChildGridId: dir}, true},
		{"a door whose grid takes no tiles", &gridwellv1.Tile{Id: "abcdefg/12", Kind: rpc.KindDoor, ChildGridId: "abcdefg/41"}, false},
	}
	worlds := []struct {
		name string
		set  func(*DropInput)
	}{
		{"", func(*DropInput) {}},
		{", a taken cell", func(in *DropInput) { in.Occupied = true }},
		{", grids that do not move tiles", func(in *DropInput) { in.Forbidden = true }},
		{", a grid that takes no new tiles", func(in *DropInput) { in.TargetRefusesTiles = true }},
	}
	for _, r := range rows {
		for _, dest := range []string{home, dir, far} {
			for _, w := range worlds {
				carried := []*gridwellv1.Tile{r.row}
				in := DropInput{Started: true, TileID: r.row.Id, HasTarget: true, CarriesEphemeral: true,
					MovesAsLink: CarryMovesAsLink(carried, dest), CopiesAsLink: CarryCopiesAsLink(carried, dest, r.accepts, true)}
				w.set(&in)
				grid, crumb := in, in
				grid.Intent = IntentMove
				crumb.Intent, crumb.FromCrumb = IntentCopy, true
				want, told := DecideDrop(grid), Told(grid)
				if dest == far {
					want, told = DropRejected, EphemeralNoFarMove
				}
				if got := DecideDrop(crumb); got != want || Told(crumb) != told {
					t.Errorf("%s onto %s%s: a visit's crumb = %v %q, want %v %q as a left-drag from a grid",
						r.name, dest, w.name, got, Told(crumb), want, told)
				}
			}
		}
	}
}

// A visit links as the same row does from a grid (Joe, 2026-11-20: chose to
// allow the link, since a closed visit goes to the trash): a ctrl +
// right-drag of its crumb, and any right-drag of it off a grid, answer what
// that drag of a row that is no visit answers, whatever the row and wherever
// it lands. Only a crumb's plain right-drag keeps the visit (KeepsVisit).
func TestAVisitLinksAsAnyTileDoes(t *testing.T) {
	const home, dir, far = "abcdefg/3", "abcdefg/~L3RtcA", "abcdefg/hijklmn/5"
	rows := []struct {
		name    string
		row     *gridwellv1.Tile
		accepts bool
	}{
		{"a text", &gridwellv1.Tile{Id: "abcdefg/12", Kind: rpc.KindText}, true},
		{"a shell", &gridwellv1.Tile{Id: "abcdefg/12", Kind: rpc.KindShell}, true},
		{"a link", &gridwellv1.Tile{Id: "abcdefg/12", Kind: rpc.KindText, LinkTargetId: "abcdefg/40"}, true},
		{"a door", &gridwellv1.Tile{Id: "abcdefg/12", Kind: rpc.KindDoor, ChildGridId: "abcdefg/41"}, true},
		{"a door whose grid takes no tiles", &gridwellv1.Tile{Id: "abcdefg/12", Kind: rpc.KindDoor, ChildGridId: "abcdefg/41"}, false},
	}
	worlds := []struct {
		name string
		set  func(*DropInput)
	}{
		{"", func(*DropInput) {}},
		{", a taken cell", func(in *DropInput) { in.Occupied = true }},
		{", a grid that takes no new tiles", func(in *DropInput) { in.TargetRefusesTiles = true }},
		{", a shell", func(in *DropInput) { in.PasteTarget = true }},
	}
	drags := []struct {
		name   string
		intent Intent
		crumb  bool
	}{
		{"a crumb's ctrl + right-drag", IntentLink, true},
		{"a ctrl + right-drag off a grid", IntentLink, false},
		{"a right-drag off a grid", IntentCopy, false},
	}
	for _, r := range rows {
		for _, dest := range []string{home, dir, far} {
			for _, w := range worlds {
				for _, d := range drags {
					carried := []*gridwellv1.Tile{r.row}
					row := DropInput{Started: true, TileID: r.row.Id, HasTarget: true, Intent: d.intent, FromCrumb: d.crumb,
						MovesAsLink: CarryMovesAsLink(carried, dest), CopiesAsLink: CarryCopiesAsLink(carried, dest, r.accepts, true)}
					w.set(&row)
					visit := row
					visit.CarriesEphemeral = true
					if got, want := DecideDrop(visit), DecideDrop(row); got != want || Told(visit) != Told(row) {
						t.Errorf("%s of %s onto %s%s: a visit = %v %q, want %v %q as the row's",
							d.name, r.name, dest, w.name, got, Told(visit), want, Told(row))
					}
				}
			}
		}
	}
}

// A crumb's tile drags as any tile does, with one arm of its own: nothing is
// deleted from the bar (Joe, 2026-11-19), so its trashcan is refused, a
// visit's as any other's, and the refusal says why: told, and written under
// the no-entry badge.
func TestACrumbIsNotDeleted(t *testing.T) {
	for _, intent := range []Intent{IntentCopy, IntentLink} {
		for _, eph := range []bool{false, true} {
			trash := DropInput{Started: true, TileID: "7", Intent: intent, OverDelete: true, FromCrumb: true, CarriesEphemeral: eph}
			if got := DecideDrop(trash); got != DropRejected || !NoEntry(trash) || Told(trash) != CrumbNoDelete {
				t.Errorf("a crumb's tile on the trashcan, intent %v, ephemeral %v = %v (no entry %v, told %q), want refused with %q",
					intent, eph, got, NoEntry(trash), Told(trash), CrumbNoDelete)
			}
			if p := GhostPlanForDrop(DropRejected, trash, 40, 0); !p.Forbidden || p.Why != CrumbNoDelete {
				t.Errorf("its ghost = %+v, want the no-entry badge over %q", p, CrumbNoDelete)
			}
		}
	}
	for _, c := range []struct {
		in   DropInput
		want DropAction
	}{
		{DropInput{Started: true, TileID: "7", Intent: IntentCopy, HasTarget: true, FromCrumb: true}, DropCopy},
		{DropInput{Started: true, TileID: "7", Intent: IntentCopy, CopiesAsLink: true, HasTarget: true, FromCrumb: true}, DropLink},
		{DropInput{Started: true, TileID: "7", Intent: IntentLink, HasTarget: true, FromCrumb: true}, DropLink},
		{DropInput{Started: true, TileID: "7", Intent: IntentCopy, HasTarget: true, PasteTarget: true, FromCrumb: true}, DropPaste},
	} {
		if got := DecideDrop(c.in); got != c.want {
			t.Errorf("a crumb's tile %+v = %v, want %v as for any tile", c.in, got, c.want)
		}
	}
}

// Every refusal the user is told is written under the ghost's no-entry
// badge, whatever the drag carries; one that is not told writes nothing.
func TestEveryToldRefusalIsWorn(t *testing.T) {
	for _, in := range []DropInput{
		{Started: true, TileID: "7", OverDelete: true, Device: Touch, CarriesFile: true},
		{Started: true, TileID: "7", HasTarget: true, Intent: IntentCopy, FromCrumb: true, CarriesEphemeral: true, MovesAsLink: true},
		{Started: true, TileID: "7", HasTarget: true, PasteTarget: true},
		{Started: true, TileID: "7", HasTarget: true, Intent: IntentCopy, PasteTarget: true, PasteShell: true, Device: Agent},
		{Started: true, TileID: "7", HasTarget: true, Intent: IntentCopy, PasteTarget: true, PasteRefusal: "x takes no edits"},
		{Started: true, TileID: "7", Intent: IntentCopy, OverDelete: true, FromCrumb: true},
		{Started: true, TileID: "7", HasTarget: true, Forbidden: true},
	} {
		p := GhostPlanForDrop(DecideDrop(in), in, 40, 40)
		if p.Why != Told(in) || p.Forbidden != NoEntry(in) {
			t.Errorf("%+v: ghost %+v, want why %q and no entry %v", in, p, Told(in), NoEntry(in))
		}
	}
}

// Every refused drop says why but three, decided silent (Joe, 2026-11-19:
// "any snap-back that is a denial of my request should say why"): a drop
// back on its own cell, a release over no pane and the copy swatch released
// over no tile. The ghost wears each one its input holds; the preview's
// holds no taken cell, which only the release's placement reads.
func TestEveryDenialSaysWhy(t *testing.T) {
	base := DropInput{Started: true, TileID: "7", HasTarget: true}
	for _, c := range []struct {
		name string
		in   func(DropInput) DropInput
		told string
		worn bool
	}{
		{"a taken cell", func(in DropInput) DropInput { in.Occupied = true; return in }, CellTaken, true},
		{"a copy onto a taken cell", func(in DropInput) DropInput { in.Intent, in.Occupied = IntentCopy, true; return in }, CellTaken, true},
		{"a copy onto a grid that takes no new tiles", func(in DropInput) DropInput {
			in.Intent, in.TargetRefusesTiles = IntentCopy, true
			return in
		}, TakesNoTiles, true},
		{"a link onto a grid that takes no new tiles", func(in DropInput) DropInput {
			in.MovesAsLink, in.TargetRefusesTiles = true, true
			return in
		}, TakesNoTiles, true},
		{"a move to or from a grid that does not move tiles", func(in DropInput) DropInput { in.Forbidden = true; return in }, MovesNoTiles, true},
		{"a pane that takes no drop", func(in DropInput) DropInput { in.HasTarget, in.OverContent = false, true; return in }, TakesNoDrop, true},
		{"a swatch over a pane that takes no drop", func(in DropInput) DropInput {
			in.TileID, in.FromMenu, in.HasTarget, in.OverContent = "", true, false, true
			return in
		}, TakesNoDrop, true},
		{"a swatch the menu refuses", func(in DropInput) DropInput {
			in.TileID, in.FromMenu, in.MenuRefusal = "", true, "a file is made in a directory"
			return in
		}, "a file is made in a directory", true},
		{"its own cell", func(in DropInput) DropInput { in.SameGrid, in.SameCell = true, true; return in }, "", false},
		{"no pane at all", func(in DropInput) DropInput { in.HasTarget = false; return in }, "", false},
		{"the copy swatch over no tile", func(in DropInput) DropInput {
			in.TileID, in.CopySwatch, in.HasTarget = "", true, false
			return in
		}, "", false},
	} {
		in := c.in(base)
		if got := DecideDrop(in); got != DropRejected {
			t.Errorf("%s: %v, want refused", c.name, got)
		}
		if Told(in) != c.told || NoEntry(in) != (c.told != "") {
			t.Errorf("%s: told %q (no entry %v), want %q", c.name, Told(in), NoEntry(in), c.told)
		}
		p := GhostPlanForDrop(DropRejected, in, 40, 40)
		if p.Forbidden != c.worn || p.Why != c.told {
			t.Errorf("%s: ghost %+v, want badge %v over %q", c.name, p, c.worn, c.told)
		}
	}
}

// A template's left-drag released over a slot of the strip reorders, its
// ghost keeping the strip's size; the trashcan still deletes, and a press
// that never dragged is the click.
func TestStripDropReorders(t *testing.T) {
	over := DropInput{Started: true, TileID: "n/4", OverStrip: true}
	if got := DecideDrop(over); got != DropReorder {
		t.Errorf("over the strip = %v, want DropReorder", got)
	}
	trash := over
	trash.OverDelete = true
	if got := DecideDrop(trash); got != DropDelete {
		t.Errorf("over the trashcan = %v, want DropDelete", got)
	}
	if got := DecideDrop(DropInput{TileID: "n/4", OverStrip: true}); got != DropNavigate {
		t.Errorf("a bare press = %v, want the click's arm", got)
	}
	if p := GhostPlanForDrop(DropReorder, over, 56, 0); p.TargetCellSize != 56 || p.Forbidden {
		t.Errorf("the reorder ghost = %+v, want the strip's size, no badge", p)
	}
}

// An agent's right-drop onto a shell is refused with its reason, where the
// mouse's pastes; onto a raw text it pastes as the mouse's does, and its
// left-drop is the mouse's refusal.
func TestAnAgentDoesNotPasteIntoAShell(t *testing.T) {
	drop := func(shell bool, d Device, i Intent) DropInput {
		return DropInput{Started: true, TileID: "7", HasTarget: true, Intent: i, PasteTarget: true, PasteShell: shell, Device: d}
	}
	for _, c := range []struct {
		in   DropInput
		want DropAction
		why  string
	}{
		{drop(true, Mouse, IntentCopy), DropPaste, ""},
		{drop(true, Agent, IntentCopy), DropRejected, AgentNoShell},
		{drop(true, Agent, IntentLink), DropRejected, AgentNoShell},
		{drop(false, Agent, IntentCopy), DropPaste, ""},
		{drop(true, Agent, IntentMove), DropRejected, PasteNeedsRight},
	} {
		if got, why := DecideDrop(c.in), Told(c.in); got != c.want || why != c.why {
			t.Errorf("%+v: %v %q, want %v %q", c.in, got, why, c.want, c.why)
		}
	}
}

func TestPadRefusal(t *testing.T) {
	if PadRefusal(Mouse) != "" || PadRefusal(Touch) != "" || PadRefusal(Agent) == "" {
		t.Error("the key pad is refused to an agent alone")
	}
}
