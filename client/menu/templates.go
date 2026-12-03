package menu

// The templates: the tiles on home's templates grid, drawn in the strip's
// slots before the swatches, the copy swatch beside them. A template's slot
// is its own cell (rpc.TemplateSlot), so nothing but its own move moves it.

import (
	"cmp"
	"slices"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
)

// Templates is the grid's drawn rows that sit in a slot, by slot.
func Templates(tiles []*gridwellv1.Tile) []*gridwellv1.Tile {
	out := make([]*gridwellv1.Tile, 0, len(tiles))
	for _, t := range tiles {
		if _, ok := rpc.TemplateSlot(t.X, t.Y); ok {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b *gridwellv1.Tile) int {
		sa, _ := rpc.TemplateSlot(a.X, a.Y)
		sb, _ := rpc.TemplateSlot(b.X, b.Y)
		return cmp.Or(cmp.Compare(sa, sb), cmp.Compare(a.Id, b.Id))
	})
	return out
}
