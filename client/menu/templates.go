package menu

// The templates: the tiles on home's templates grid, drawn in the strip's
// slots before the swatches, the copy swatch in the upper left cell. A
// template's slot is its own cell (rpc.TemplateSlot), so nothing but its own
// move moves it.

import (
	"cmp"
	"slices"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/cache"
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

// Shift is one MoveTile a reorder writes: the template and the slot it
// lands in.
type Shift struct {
	ID   string
	Slot int
}

// Reorder is the moves that put template id into slot to, in the order
// they are written, each landing on a slot the moves before it left, since
// the node refuses a cell that is held. A drop on an empty slot moves id
// alone. A drop on a held slot slides the templates from to towards id's
// old slot one slot over, up to the first empty slot, so a template beyond
// a hole stays; when none is empty before the old slot the shift is a
// rotation, and id first steps aside to the lowest empty slot. held maps
// every slot to its template; a drop on id's own slot moves nothing, and
// so does one that would slide a template the node has not minted an id for
// (cache.Provisional), which no move can name yet.
func Reorder(held map[int]string, id string, to int) []Shift {
	from := -1
	for s, t := range held {
		if t == id {
			from = s
		}
	}
	if from < 0 || to == from || to < 0 {
		return nil
	}
	if held[to] == "" {
		return []Shift{{id, to}}
	}
	dir := 1
	if to > from {
		dir = -1
	}
	var chain []int
	end := to
	for end != from && held[end] != "" {
		chain = append(chain, end)
		end += dir
	}
	var out []Shift
	if end == from {
		aside := 0
		for held[aside] != "" {
			aside++
		}
		out = append(out, Shift{id, aside})
	}
	for i := len(chain) - 1; i >= 0; i-- {
		if cache.Provisional(held[chain[i]]) {
			return nil
		}
		out = append(out, Shift{held[chain[i]], chain[i] + dir})
	}
	return append(out, Shift{id, to})
}

// Landed is the slot each template ends in after shifts, the last move of
// each, which is what the strip draws while a drag hovers.
func Landed(shifts []Shift) map[string]int {
	out := make(map[string]int, len(shifts))
	for _, s := range shifts {
		out[s.ID] = s.Slot
	}
	return out
}
