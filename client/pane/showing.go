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
// from that grid's row and its selection, and a crumb standing for a link
// shows its target. strip is the templates grid while a + menu's strip shows
// it, else "": shown, with the target of every link on it. A parked level's
// tree is off screen and is not shown. leaf resolves a place to its grid id,
// "" when it cannot yet; tiles is a grid's cached rows, nil when it is not
// cached. previewed is the shown grids whose tiles' previews are drawn: a
// laid-out pane's grid, a door's child grid on its screen and the strip,
// never the grid a pane in a content tile stands on nor a crumb's.
func Showing(t *Tree, levels *Levels, laidOut map[string]Rect, leaf func(anchor string, path []string) string, tiles func(grid string) map[string]*gridwellv1.Tile, strip string) (grids, targets, previewed []string) {
	link := func(n *gridwellv1.Tile) {
		if n != nil && rpc.LeafLink(n) {
			targets = append(targets, n.LinkTargetId)
		}
	}
	for _, nc := range levels.NavChain(t.FocusedPane()) {
		if id, anchor, path, ok := nc.SelectTarget(); ok {
			if g := leaf(anchor, path); g != "" {
				grids = append(grids, g)
				link(tiles(g)[id])
			}
		}
	}
	if strip != "" {
		grids, previewed = append(grids, strip), append(previewed, strip)
		for _, n := range tiles(strip) {
			link(n)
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
			link(tiles(g)[c])
			return
		}
		previewed = append(previewed, g)
		ps, ok := p.Screen(r)
		if !ok {
			return
		}
		for _, n := range tiles(g) {
			if !ps.Shows(float64(n.X), float64(n.Y), float64(n.W), float64(n.H)) {
				continue
			}
			link(n)
			if rpc.IsDoorKind(n.Kind) && n.ChildGridId != "" {
				grids, previewed = append(grids, n.ChildGridId), append(previewed, n.ChildGridId)
			}
		}
	})
	slices.Sort(grids)
	slices.Sort(targets)
	slices.Sort(previewed)
	return slices.Compact(grids), slices.Compact(targets), slices.Compact(previewed)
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
