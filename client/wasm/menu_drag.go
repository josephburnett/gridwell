//go:build js && wasm

package main

import (
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/client/traceevent"
	"math"

	"google.golang.org/protobuf/proto"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/cache"
	"github.com/josephburnett/gridwell/client/caps"
	"github.com/josephburnett/gridwell/client/dragdrop"
	"github.com/josephburnett/gridwell/client/errsurface"
	"github.com/josephburnett/gridwell/client/menu"
	"github.com/josephburnett/gridwell/client/pane"
)

// The + menu swatch as a gesture: arming a menu drag, what a bare click
// does, and what a release over a grid creates. What a swatch shows is
// client/menu's decision, what a click means is menu.ClickOn's, and
// what a release does is menu.DropOn's. The create RPCs are in
// create_tile.go.

// startMenuDrag arms a drag from the i'th menu item, as a regular tile
// drag but with fromMenu=true so the release branches to creation. The
// menu stays open until commit.
func (a *App) startMenuDrag(p *pane.Pane, r pane.Rect, idx int, sx, sy float64) {
	items := a.menuItems(p)
	if idx < 0 || idx >= len(items) {
		return
	}
	item := items[idx]
	if item.template != nil {
		a.startTemplateDrag(p, idx, item.template, sx, sy, dragdrop.IntentMove)
		return
	}
	tx, ty, tw, _ := a.menuTileRect(p, idx)
	if item.copySwatch {
		a.dragging = (&dragState{originPaneID: p.ID, menuPress: true, copySwatch: true, item: item,
			device: a.pressDevice(), cellOffsetX: 0.5, cellOffsetY: 0.5, snapshotTile: menuItemGhostNode(item),
			originScreenX: tx, originScreenY: ty, srcCellSize: tw}).at(sx, sy)
		return
	}
	a.dragging = (&dragState{
		originPaneID: p.ID,
		menuPress:    true,
		fromMenu:     true,
		item:         item,
		// The menu belongs to the pane's node, and the drop rules compare
		// this against the destination's.
		menuNS:        a.paneNodeNS(p),
		cellOffsetX:   0.5,
		cellOffsetY:   0.5,
		snapshotTile:  menuItemGhostNode(item),
		originScreenX: tx,
		originScreenY: ty,
		// The ghost starts at the fixed swatch size and the drop-target
		// machinery lerps it to the destination grid's cell size, the same
		// as dragging a tile across doors.
		srcCellSize: tw,
	}).at(sx, sy)
}

// startTemplateDrag arms the drag of template n, the menu's i'th item, as
// any tile's drag is armed: it carries the template's row from the templates
// grid, so a left-drag moves it out, a right-drag copies and ctrl links, and
// dragdrop.DecideDrop decides as it does for every tile. The strip is only
// where the ghost starts.
func (a *App) startTemplateDrag(p *pane.Pane, i int, n *gridwellv1.Tile, sx, sy float64, intent dragdrop.Intent) {
	if cache.Provisional(n.Id) {
		// Drawn, not pressed: the node has not minted its id.
		return
	}
	r := a.menuLayoutFor(p).TileRect(i)
	a.dragging = (&dragState{
		originPaneID: p.ID,
		menuPress:    true,
		item:         menuItem{template: n},
		intent:       intent,
		device:       a.pressDevice(),
		srcGridID:    a.templates,
		srcCellSize:  pane.SquareCell(min(r.W, r.H), n),
	}).at(sx, sy)
	a.dragging.grabTile(n, float64(n.X)+(sx-r.X)/r.W*float64(max(n.W, 1)), float64(n.Y)+(sy-r.Y)/r.H*float64(max(n.H, 1)), r.X, r.Y)
	a.dragging.carried = a.carryRows(a.templates, n)
}

// commitTemplateCopy copies the tile the copy swatch was released over into
// the templates grid, at its lowest empty slot over the grid as drawn
// (rpc.TemplateFreeSlot), and the ghost flies home to the swatch; the new
// template is drawn in the strip from the release (postCopy).
func (a *App) commitTemplateCopy(d *dragState, t *dropTarget) {
	a.cancelDragSnapBack(d)
	g, ok := a.c.Grid(a.templates)
	if !ok {
		a.reportErr(errsurface.Info, "templates", "the templates are still loading — try again in a moment")
		return
	}
	x, y := rpc.TemplateCell(rpc.TemplateFreeSlot(g.Drawn()))
	a.postCopy(t.tile, a.templates, a.templates, x, y, nil)
}

// commitReorder writes a template's reorder over the strip, each move its
// own MoveTile claiming the placement the one before it left, in
// menu.Reorder's order, since the node refuses a held cell; a refused one
// re-reads the templates (reconcileGrid). The ghost lands in its slot.
func (a *App) commitReorder(d *dragState, sx, sy float64) {
	shifts := a.reorderAt(d, sx, sy)
	mp, _, ok := a.menuPaneForPointer()
	g, held := a.c.Grid(a.templates)
	if len(shifts) == 0 || !ok || !held {
		a.cancelDragSnapBack(d)
		return
	}
	rows := map[string]*gridwellv1.Tile{}
	for _, n := range g.Drawn() {
		rows[n.Id] = proto.CloneOf(n)
	}
	ws := make([]write, 0, len(shifts))
	for _, sh := range shifts {
		row := rows[sh.ID]
		x, y := rpc.TemplateCell(sh.Slot)
		ws = append(ws, a.placementWrite(a.templates, &gridwellv1.MoveTileRequest{TileId: sh.ID, GridId: a.templates,
			X: x, Y: y, W: 1, H: 1, Claim: rpc.PlacementOf(row)}, nil))
		row.X, row.Y, row.W, row.H = x, y, 1, 1
	}
	r := a.menuLayoutFor(mp).SlotRect(shifts[len(shifts)-1].Slot)
	a.landGhost(r.W, r.X, r.Y)
	a.postInOrder(ws)
	a.draw(traceevent.WhyDrop)
}

// menuItemGhostNode synthesizes the 1x1 tile the ghost renderer paints, so
// an in-flight item takes the same draw path as a real tile. A source item
// carries the source's uuid as its id, so the health tint and the
// not-enterable descent guard can name it. Every answer is caller-owned:
// primitives share one ghost apiece, and a caller placing the ghost at a
// cell would otherwise leave those coordinates on the next gesture's swatch.
func menuItemGhostNode(item menuItem) *gridwellv1.Tile {
	switch {
	case item.template != nil:
		return proto.CloneOf(item.template)
	case item.copySwatch:
		return &gridwellv1.Tile{W: 1, H: 1}
	}
	if item.isSwatch {
		t := rpc.SourceDoorTile(item.source)
		t.Id = item.source.Uuid
		return t
	}
	if pr, ok := primitiveFor(item.primitive); ok {
		return proto.CloneOf(pr.ghost)
	}
	return &gridwellv1.Tile{}
}

// clickMenuItem runs the bare-click behavior of the menu item a menu
// drag was armed from. Which behavior is menu.ClickOn's, over the swatch
// alone since a click has no destination. Every swatch has an answer.
func (a *App) clickMenuItem(d *dragState) {
	fp := a.tree.FindPane(d.originPaneID)
	if fp == nil {
		return
	}
	pr, _ := primitiveFor(d.item.primitive)
	switch menu.ClickOn(menu.Swatch{
		IsSwatch:   d.item.isSwatch,
		Visits:     pr.click != nil,
		Template:   d.item.template != nil,
		CopySwatch: d.item.copySwatch,
	}) {
	case menu.ClickCopy:
		a.menu.Close()
		a.visitCopy(fp, d.item.template)
	case menu.ClickEnter:
		// The same descent a link tile takes, through a synthetic link tile
		// at the pane's view center, so ascent lands back exactly here.
		door := menuItemGhostNode(d.item)
		if v, ok := fp.Live(); ok {
			door.X, door.Y = int64(math.Floor(v.Cx()-0.5)), int64(math.Floor(v.Cy()-0.5))
		}
		a.descend(fp, door)
	case menu.ClickVisit:
		pr.click(a, fp)
	case menu.ClickNothing:
	}
}

// visitURLFromMenu is the url swatch's click: the url modal, then a descent
// into a live url tile in the scratch grid. A drag places a real url tile.
func (a *App) visitURLFromMenu(p *pane.Pane) {
	// On a host with no live view the modal would only produce a blank
	// frozen tile, so say why up front.
	if !a.caps.LiveURL {
		a.menu.Close()
		a.reportErr(caps.GoLiveNotice())
		return
	}
	paneID := p.ID
	a.menu.Close()
	// Typing a url into a visit that cannot land would fail only on
	// submit.
	if a.scratchOrReport(p) == "" {
		return
	}
	a.openURLModal(a.urlSuggestCandidates(rpc.UUIDOf(a.gridIDForPane(p))),
		func(url string) {
			if vp := a.tree.FindPane(paneID); vp != nil {
				a.visitEphemeralURL(vp, url)
			}
		}, nil)
}

// visitShellFromMenu is the shell swatch's click. Ascent sends the tile to the
// trash, its tmux running, which the gray border warns about; a drag places a
// persistent tile.
func (a *App) visitShellFromMenu(p *pane.Pane) {
	a.menu.Close()
	a.visitEphemeralShell(p) // reports if there is nowhere to open
}

// menuRelease gathers what menu.DropOn reads at (t, dropX, dropY), the
// target dropInputAt resolved; the preview has no placement, so no cell is
// taken.
func (a *App) menuRelease(d *dragState, t *dropTarget, dropX, dropY int64, placement bool) menu.Release {
	pr, isPrimitive := primitiveFor(d.item.primitive)
	r := menu.Release{Target: t != nil, Disk: !d.item.isSwatch && isPrimitive && pr.disk}
	if d.item.isSwatch {
		r.Door = d.item.source
	}
	if !r.Target {
		return r
	}
	// The target's grid is the open door's child when the cursor went into
	// one, not the pane's own leaf grid.
	if placement {
		r.Occupied = a.occupiedForDrop(t.gridID, dragdrop.Carry{{
			W: max(d.snapshotTile.W, 1), H: max(d.snapshotTile.H, 1)}}, dropX, dropY, false)
	}
	r.SameNode = a.gridNodeNS(t.gridID) == d.menuNS
	r.AcceptsTiles, r.TilesKnown = a.gridAcceptsTiles(t.gridID)
	o := a.offerOn(t.gridID)
	r.Directory, r.DiskWritable = o.Directory, o.Disk()
	return r
}

// commitMenuDrop runs a menu drag's release that dragdrop.DecideDrop did not
// refuse; a refusal menu.DropOn words was told there (DropInput.MenuRefusal).
// The destination is the (t, dropX, dropY) the one gather produced for that
// verdict, so the create lands exactly where it said it may.
func (a *App) commitMenuDrop(d *dragState, t *dropTarget, dropX, dropY int64) {
	pr, isPrimitive := primitiveFor(d.item.primitive)
	verdict, _ := menu.DropOn(a.menuRelease(d, t, dropX, dropY, true))
	switch verdict {
	case menu.DropSnapBack:
		a.cancelDragSnapBack(d)
		return
	case menu.DropLink:
		// A door becomes a door to another namespace link to its root grid, and a
		// connection row drops the same way with its chained root already
		// qualified.
		a.landGhostAtCell(t, dropX, dropY)
		a.createSourceLinkAtCell(t.gridID, d.item.source, dropX, dropY)
	case menu.DropCreate:
		// A Gridwell tile's drop never prompts: whatever a kind needs is
		// asked for on the first descent. A file or a directory is named
		// before it exists, since the name is its address on disk.
		a.landGhostAtCell(t, dropX, dropY)
		if isPrimitive {
			pr.create(a, t.gridID, dropX, dropY)
		}
	}
	a.menu.Close()
}

// createSourceLinkAtCell creates a door to another namespace link to the source's qualified
// root grid, seeding its framing from the source's persisted root view so the
// preview shows what descent will show.
func (a *App) createSourceLinkAtCell(gid string, pl *gridwellv1.SourceInfo, cellX, cellY int64) {
	a.createTile("CreateDoor", gid, &gridwellv1.CreateTileRequest{GridId: gid,
		Tile: &gridwellv1.Tile{Kind: rpc.KindDoor, X: cellX, Y: cellY, W: 1, H: 1,
			ChildGridId: pl.RootGridId, AltText: pl.Label,
			ViewCx: pl.RootViewCx, ViewCy: pl.RootViewCy, ViewZoom: pl.RootViewZoom}}, nil)
}
