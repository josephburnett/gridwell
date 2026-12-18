package pane

import (
	"slices"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/dragdrop"
)

// Showing is the grids this client shows and the targets of the links it
// shows, each sorted, each once: the one owner of what it tells the node it
// shows (SetView's shown_grid_ids and shown_tile_ids). A laid-out pane shows
// the grid it is at, and a pane standing in a content tile shows the grid that
// tile sits in, since Anchor and Path leave the content frame out. A door on a
// pane's screen shows its child grid too, one level deep, because the renderer
// draws that grid as its preview. A leaf link on a pane's screen, or the one a
// pane stands in, shows its target, since it draws the target's content. The
// bar shows the grid each of its tile crumbs sits on, since it draws the crumb
// from that grid's row and its selection. A parked level's tree is off screen
// and is not shown. leaf resolves a place to its grid id, "" when it cannot
// yet; tiles is a grid's cached rows, nil when it is not cached.
func Showing(t *Tree, levels *Levels, laidOut map[string]Rect, leaf func(anchor string, path []string) string, tiles func(grid string) map[string]*gridwellv1.Tile) (grids, targets []string) {
	for _, nc := range levels.NavChain(t.FocusedPane()) {
		if _, anchor, path, ok := nc.SelectTarget(); ok {
			if g := leaf(anchor, path); g != "" {
				grids = append(grids, g)
			}
		}
	}
	t.Walk(func(p *Pane) {
		r, ok := laidOut[p.ID]
		if !ok {
			return
		}
		g := leaf(p.Anchor(), p.Path())
		if g == "" {
			return
		}
		grids = append(grids, g)
		if c := p.ContentID(); c != "" {
			if n := tiles(g)[c]; n != nil && rpc.LeafLink(n) {
				targets = append(targets, n.LinkTargetId)
			}
			return
		}
		ps, ok := p.Screen(r)
		if !ok {
			return
		}
		for _, n := range tiles(g) {
			if !ps.Shows(float64(n.X), float64(n.Y), float64(n.W), float64(n.H)) {
				continue
			}
			switch {
			case rpc.LeafLink(n):
				targets = append(targets, n.LinkTargetId)
			case rpc.IsDoorKind(n.Kind) && n.ChildGridId != "":
				grids = append(grids, n.ChildGridId)
			}
		}
	})
	slices.Sort(grids)
	slices.Sort(targets)
	return slices.Compact(grids), slices.Compact(targets)
}

// Screen is p laid out at r, in the shape dragdrop measures; false when p
// has no view or r no area, so it shows nothing.
func (p *Pane) Screen(r Rect) (dragdrop.Pane, bool) {
	v, ok := p.Live()
	if !ok {
		return dragdrop.Pane{}, false
	}
	return dragdrop.NewPane(r.X, r.Y, r.W, r.H, v, CellPx)
}
