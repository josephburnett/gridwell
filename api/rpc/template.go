package rpc

// The templates grid's slots. Home's templates grid is the + menu's strip:
// five columns of one-cell tiles, filled from the bottom row's rightmost
// cell leftwards and then up a row (Joe, 2026-12-02). A template's slot is
// its own cell, so creating, moving or deleting another never moves it. The
// store refuses a placement that breaks the rule, and the menu draws and
// lands by it.

import gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"

// TemplateCols is the strip's width in slots.
const TemplateCols = 5

// Why a placement on the templates grid is refused.
const (
	TemplateOffStrip = "a template sits in one of the strip's five columns, at or above its bottom row"
	TemplateNoResize = "a template is one cell; it does not resize"
)

// TemplateCell is slot s's cell: slot 0 the bottom row's rightmost, at the
// origin's row.
func TemplateCell(s int) (x, y int64) {
	return int64(TemplateCols - 1 - s%TemplateCols), -int64(s / TemplateCols)
}

// TemplateSlot is the slot at cell (x, y), false off the five columns or
// below row 0.
func TemplateSlot(x, y int64) (int, bool) {
	if x < 0 || x >= TemplateCols || y > 0 {
		return 0, false
	}
	return int(-y)*TemplateCols + TemplateCols - 1 - int(x), true
}

// TemplateFreeSlot is where a new template lands: the lowest slot no tile
// in taken holds.
func TemplateFreeSlot(taken []*gridwellv1.Tile) int {
	held := map[int]bool{}
	for _, t := range taken {
		if s, ok := TemplateSlot(t.GetX(), t.GetY()); ok {
			held[s] = true
		}
	}
	s := 0
	for held[s] {
		s++
	}
	return s
}

// TemplatePlacement is the shape a tile takes at (x, y) on the templates
// grid, and why it is refused there, "" when it lands. A tile entering the
// grid lands one cell whatever its shape was; one already there that asks
// for another shape is a resize.
func TemplatePlacement(entering bool, x, y, w, h int64) (pw, ph int64, why string) {
	if _, ok := TemplateSlot(x, y); !ok {
		return w, h, TemplateOffStrip
	}
	if !entering && (w != 1 || h != 1) {
		return w, h, TemplateNoResize
	}
	return 1, 1, ""
}
