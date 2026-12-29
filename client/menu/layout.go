package menu

// The + menu's geometry. The strip, the templates and then one swatch per
// declared door (Doors), sits above the tile primitives' row, and a chevron
// band folds it away (Show). Layout depends only on the + button's center,
// the item counts and the strip's scroll; the wasm renderer paints into the
// rects.

import (
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/pane"
)

type Rect = pane.Rect

// Config is the tunable layout for the + button and the popover.
type Config struct {
	// PlusRadius fits inside the bottom bar's band (wsbar.RowH) with margin.
	PlusRadius           float64
	TileMinPx, TileMaxPx float64
	GapPx                float64
	CellPx               float64
	// ToggleH is the chevron strip's height. The strip is a control the
	// user presses, not a swatch, so it is not sized as one.
	ToggleH float64
}

// Default is the constants the wasm renderer uses, so a test pins the values
// the user sees.
func Default() Config {
	return Config{
		PlusRadius: 14,
		TileMinPx:  48,
		TileMaxPx:  128,
		GapPx:      8,
		CellPx:     pane.CellPx,
		ToggleH:    18,
	}
}

// RowMax is the most items a row of the popover holds: the strip wraps at it,
// over the five Gridwell primitives.
const RowMax = 5

// StripRowsShown is how many strip rows the popover shows; the rest scroll.
const StripRowsShown = 3

// Layout snapshots one menu's input. Every method is pure.
type Layout struct {
	Cfg          Config
	PlusX, PlusY float64
	NumTiles     int
	// Sections is the strip's item counts, one per section in display order
	// (the templates, then the swatches); the strip holds the first of
	// NumTiles and the primitives the rest. A section wraps at RowMax and
	// never shares a row with another, and an empty one takes no row.
	Sections []int
	// Slots, non-nil when the first section is the templates, is the slot
	// of each of its items after the first, the copy swatch: that section
	// is the templates grid drawn as a grid (rpc.TemplateCell), the copy
	// swatch in its upper left cell.
	Slots []int
	// Toggle is Show's answer. The strip sits above the primitives in either
	// fold state.
	Toggle bool
	// Scroll is how far down the strip is scrolled, in px; read through
	// ClampScroll, so any value is safe.
	Scroll float64
}

// stripRow is one row of the strip: the first item's index, how many, and
// how many columns wide it is drawn. A templates row holds no run of items:
// TileRect places them by slot.
type stripRow struct {
	start, n, cols int
	templates      bool
}

func (l Layout) templated() bool { return l.Slots != nil && len(l.Sections) > 0 && l.Sections[0] > 0 }

// TemplateRows is how many rows the templates take: enough for the highest
// slot held, and one when none is.
func (l Layout) TemplateRows() int {
	top := 0
	for _, s := range l.Slots {
		top = max(top, s)
	}
	_, y := rpc.TemplateCell(top)
	return int(y) + 1
}

func (l Layout) stripRows() []stripRow {
	var rows []stripRow
	start := 0
	for k, n := range l.Sections {
		n = min(n, l.NumTiles-start)
		if k == 0 && l.templated() {
			for range l.TemplateRows() {
				rows = append(rows, stripRow{start, n, rpc.TemplateCols, true})
			}
			start += n
			continue
		}
		for i := 0; i < n; i += RowMax {
			c := min(RowMax, n-i)
			rows = append(rows, stripRow{start + i, c, c, false})
		}
		start += max(n, 0)
	}
	return rows
}

func (l Layout) stripCount() int {
	n := 0
	for i, r := range l.stripRows() {
		if !r.templates || i == 0 {
			n += r.n
		}
	}
	return n
}

func (l Layout) bottomCount() int { return l.NumTiles - l.stripCount() }

func (l Layout) shownStripRows() int { return min(len(l.stripRows()), StripRowsShown) }

func (l Layout) pitch() float64 { return l.TilePx() + l.Cfg.GapPx }

func (l Layout) toggleBand() float64 {
	if !l.Toggle {
		return 0
	}
	return l.Cfg.ToggleH + l.Cfg.GapPx
}

// stripTop is the y of the strip's first row unscrolled.
func (l Layout) stripTop() float64 { return l.PopoverRect().Y + l.Cfg.GapPx }

// rowTop is strip row r's top, scrolled.
func (l Layout) rowTop(r int) float64 {
	return l.stripTop() + float64(r)*l.pitch() - l.ClampScroll(l.Scroll)
}

func (l Layout) bottomY() float64 {
	return l.stripTop() + float64(l.shownStripRows())*l.pitch() + l.toggleBand()
}

func (l Layout) rowWidthPx(n int) float64 {
	return float64(n)*l.TilePx() + float64(n+1)*l.Cfg.GapPx
}

// rowX is the left edge of a row n columns wide, centered in the popover.
func (l Layout) rowX(n int) float64 {
	pop := l.PopoverRect()
	return pop.X + (pop.W-l.rowWidthPx(n))/2
}

// ClampScroll bounds a strip scroll to the rows past the shown ones.
func (l Layout) ClampScroll(s float64) float64 {
	limit := float64(len(l.stripRows())-l.shownStripRows()) * l.pitch()
	return min(max(s, 0), limit)
}

// StripRect is the strip's visible band, half a gap past its rows either
// way, which a templates cell fills: a strip item is drawn clipped to it
// and hit only inside it. The zero rect when the strip shows nothing.
func (l Layout) StripRect() Rect {
	rows := l.shownStripRows()
	if rows == 0 {
		return Rect{}
	}
	pop := l.PopoverRect()
	return Rect{X: pop.X, Y: l.stripTop() - l.Cfg.GapPx/2, W: pop.W, H: float64(rows) * l.pitch()}
}

// TemplatesRect is the templates' grid, every row, scrolled, the copy
// swatch's cell its upper left: the cells are pitch-square and touch, as a
// grid pane's do. The zero rect with no templates section.
func (l Layout) TemplatesRect() Rect {
	if !l.templated() {
		return Rect{}
	}
	p := l.pitch()
	return Rect{X: l.rowX(rpc.TemplateCols) + l.Cfg.GapPx/2, Y: l.rowTop(0) - l.Cfg.GapPx/2,
		W: rpc.TemplateCols * p, H: float64(l.TemplateRows()) * p}
}

// SlotRect is slot s's cell in the templates' grid.
func (l Layout) SlotRect(s int) Rect {
	g, p := l.TemplatesRect(), l.pitch()
	x, y := rpc.TemplateCell(s)
	return Rect{X: g.X + float64(x)*p, Y: g.Y + float64(y)*p, W: p, H: p}
}

// SlotRects is every slot the templates' rows show, by slot: all their cells
// but the copy swatch's.
func (l Layout) SlotRects() []Rect {
	var out []Rect
	for g := l.TemplatesRect(); ; {
		r := l.SlotRect(len(out))
		if r.Y >= g.Y+g.H {
			return out
		}
		out = append(out, r)
	}
}

// SlotAt is the slot under (x, y), false off the templates' grid, on the copy
// swatch's cell or outside the strip's visible band.
func (l Layout) SlotAt(x, y float64) (int, bool) {
	g := l.TemplatesRect()
	if !g.Contains(x, y) || !l.StripRect().Contains(x, y) {
		return 0, false
	}
	p := l.pitch()
	return rpc.TemplateSlot(int64((x-g.X)/p), int64((y-g.Y)/p))
}

func (l Layout) PlusCenter() (cx, cy float64) {
	return l.PlusX, l.PlusY
}

// TilePx is independent of pane zoom, so the menu is the same size wherever it
// opens. The drag ghost resizes to the destination zoom on drop.
func (l Layout) TilePx() float64 {
	return l.Cfg.CellPx * 0.75
}

// PopoverRect is anchored above the + button.
func (l Layout) PopoverRect() Rect {
	w := l.rowWidthPx(l.bottomCount())
	for _, r := range l.stripRows() {
		w = max(w, l.rowWidthPx(r.cols))
	}
	rows := l.shownStripRows()
	if l.bottomCount() > 0 {
		rows++
	}
	h := float64(rows)*l.TilePx() + float64(rows+1)*l.Cfg.GapPx + l.toggleBand()
	cx, cy := l.PlusCenter()
	x := cx + l.Cfg.PlusRadius - w
	y := cy - l.Cfg.PlusRadius - h - 8
	return Rect{X: x, Y: y, W: w, H: h}
}

// TileRect centers each row in the popover, so a short row sits under the
// middle of a wider one. A template is its slot's cell, and the copy swatch
// sits in the templates' upper left one. A strip item's rect is scrolled, and may
// lie outside StripRect.
func (l Layout) TileRect(i int) Rect {
	tile := l.TilePx()
	gap := l.Cfg.GapPx
	if l.templated() && i < l.Sections[0] {
		if i > 0 {
			return l.SlotRect(l.Slots[i-1])
		}
		return Rect{X: l.rowX(rpc.TemplateCols) + gap, Y: l.rowTop(0), W: tile, H: tile}
	}
	y, col, count := l.bottomY(), i-l.stripCount(), l.bottomCount()
	for r, row := range l.stripRows() {
		if !row.templates && i >= row.start && i < row.start+row.n {
			y = l.rowTop(r)
			col, count = i-row.start, row.n
		}
	}
	return Rect{X: l.rowX(count) + gap + float64(col)*(tile+gap), Y: y, W: tile, H: tile}
}

// ToggleRect is the zero rect when the popover has no toggle.
func (l Layout) ToggleRect() Rect {
	if !l.Toggle {
		return Rect{}
	}
	pop := l.PopoverRect()
	gap := l.Cfg.GapPx
	return Rect{
		X: pop.X + gap,
		Y: l.bottomY() - l.toggleBand(),
		W: pop.W - 2*gap,
		H: l.Cfg.ToggleH,
	}
}

// PointInToggle is false with no toggle, so a caller needs no second guard.
func (l Layout) PointInToggle(x, y float64) bool {
	if !l.Toggle {
		return false
	}
	return l.ToggleRect().Contains(x, y)
}

// TileIndexAt is -1 off an item, and off a strip item scrolled out of
// StripRect.
func (l Layout) TileIndexAt(x, y float64) int {
	strip := l.stripCount()
	for i := range l.NumTiles {
		if l.TileRect(i).Contains(x, y) && (i >= strip || l.StripRect().Contains(x, y)) {
			return i
		}
	}
	return -1
}

// PointInPopover: a click that misses a swatch but lands here keeps the menu
// open.
func (l Layout) PointInPopover(x, y float64) bool {
	return l.PopoverRect().Contains(x, y)
}
