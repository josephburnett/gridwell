package rpc

import (
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
)

// TestTemplateSlotsFillTopRowRightToLeft pins the fill order: slot 0 the top
// row's rightmost, the row filled leftwards up to the copy swatch's cell,
// which is no slot, then each row below, five slots each.
func TestTemplateSlotsFillTopRowRightToLeft(t *testing.T) {
	want := [][2]int64{{4, 0}, {3, 0}, {2, 0}, {1, 0}, {4, 1}, {3, 1}, {2, 1}, {1, 1}, {0, 1}, {4, 2}}
	for s, c := range want {
		if x, y := TemplateCell(s); x != c[0] || y != c[1] {
			t.Errorf("TemplateCell(%d) = (%d,%d), want (%d,%d)", s, x, y, c[0], c[1])
		}
	}
	for s := range 21 {
		x, y := TemplateCell(s)
		if got, ok := TemplateSlot(x, y); !ok || got != s {
			t.Errorf("TemplateSlot(%d,%d) = %d,%v, want %d", x, y, got, ok, s)
		}
	}
	for _, c := range [][2]int64{{0, 0}, {-1, 0}, {5, 0}, {4, -1}, {0, -1}} {
		if _, ok := TemplateSlot(c[0], c[1]); ok {
			t.Errorf("(%d,%d) is a slot; it is not one of the strip's", c[0], c[1])
		}
	}
}

// TestTemplateFreeSlotIsTheLowestEmpty pins that a new template takes the
// lowest empty slot, so a hole a delete left is filled first and no
// template moves.
func TestTemplateFreeSlotIsTheLowestEmpty(t *testing.T) {
	at := func(s int) *gridwellv1.Tile {
		x, y := TemplateCell(s)
		return &gridwellv1.Tile{X: x, Y: y, W: 1, H: 1}
	}
	if s := TemplateFreeSlot(nil); s != 0 {
		t.Errorf("an empty grid lands at %d, want 0", s)
	}
	if s := TemplateFreeSlot([]*gridwellv1.Tile{at(0), at(1), at(3)}); s != 2 {
		t.Errorf("lands at %d, want the hole at 2", s)
	}
	if s := TemplateFreeSlot([]*gridwellv1.Tile{at(0), at(1), at(2), at(3)}); s != 4 {
		t.Errorf("a full top row lands at %d, want 4, the row below", s)
	}
}

// TestTemplatePlacementIsOneCellInTheStrip pins the node's rule: a tile
// entering lands one cell, a resize there is refused, and a cell off the
// strip is refused.
func TestTemplatePlacementIsOneCellInTheStrip(t *testing.T) {
	if w, h, why := TemplatePlacement(true, 4, 0, 3, 2); why != "" || w != 1 || h != 1 {
		t.Errorf("entering 3x2 = %dx%d %q, want 1x1 landing", w, h, why)
	}
	if _, _, why := TemplatePlacement(false, 4, 0, 2, 1); why != TemplateNoResize {
		t.Errorf("a resize = %q, want %q", why, TemplateNoResize)
	}
	if _, _, why := TemplatePlacement(false, 3, 2, 1, 1); why != "" {
		t.Errorf("a move within the strip = %q, want it to land", why)
	}
	for _, c := range [][2]int64{{5, 0}, {0, 0}, {4, -1}, {-1, 1}} {
		if _, _, why := TemplatePlacement(true, c[0], c[1], 1, 1); why != TemplateOffStrip {
			t.Errorf("(%d,%d) = %q, want %q", c[0], c[1], why, TemplateOffStrip)
		}
	}
}
