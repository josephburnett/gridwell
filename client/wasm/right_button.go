//go:build js && wasm

package main

import (
	"context"
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"math"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/dragdrop"
	"github.com/josephburnett/gridwell/client/gesture"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/client/textedit"
	"github.com/josephburnett/gridwell/client/traceevent"
)

// resizeBandPx is the band near each pane edge where a drag grabs a divider.
const resizeBandPx = 10.0

// rightDragKind is decided at mousedown and never changes mid-gesture.
type rightDragKind int

const (
	rightDragNone rightDragKind = iota
	rightDragSwap
	rightDragSplit
	// rightDragTileCenter is armed on a right-down in the inner 1/3 by 1/3 of a
	// tile: the copy/link grab handle, where a bare release is a no-op.
	rightDragTileCenter
	// rightDragTileResize is armed outside that center. The pin is the corner
	// diagonally opposite the click quadrant; the cursor may cross it.
	rightDragTileResize
	// rightDragCarry is armed on a right-down on a template in the + menu's
	// strip or a visit's crumb in the bar: the copy or link drag of its row,
	// a.dragging; a bare release is a no-op, as on a tile's center.
	rightDragCarry
)

type rightDragState struct {
	kind           rightDragKind
	startX, startY float64
	curX, curY     float64

	// forward is the main forward that armed it, 0 for a drag the canvas
	// started. On macOS only the page learns a forwarded drag's release, so
	// main follows the view until setRightDrag tells it the drag is gone.
	forward int

	// originPaneID is the pane pressed in, and acrossPaneID the pane across
	// the border a split grabbed: the two it may split (gesture.Held).
	originPaneID string
	acrossPaneID string

	// Split-only. The axis is fixed by the grabbed border; the side and the host
	// pane follow the drag, so the direction can flip until release.
	splitAxis pane.Direction

	// Tile-only. splitNav is gesture.SplitNav at the press and dragged that
	// the cursor crossed dragThreshold since; see gesture.RightClickIsSplitNav.
	splitNav  bool
	dragged   bool
	tileNode  *gridwellv1.Tile
	tilePane  *pane.Pane // for path/grid lookups at commit time
	tilePaneR pane.Rect  // pane rect at right-down (for cell mapping)

	// rightDragTileCenter-only. cursorInCenter lets the preview disable when
	// the cursor leaves the center zone and re-engage when it comes back.
	cursorInCenter bool

	// rightDragTileResize-only. The moving corner starts at the tile's other
	// diagonal corner and translates by (cursor cell - click cell), so a
	// right-down with no movement leaves the tile unchanged.
	resize             dragdrop.ResizeAnchors
	tileNewX, tileNewY int64
	tileNewW, tileNewH int64
}

// at starts rd at the press point, with the cursor there.
func (rd *rightDragState) at(sx, sy float64) *rightDragState {
	rd.startX, rd.startY, rd.curX, rd.curY = sx, sy, sx, sy
	return rd
}

// setRightDrag is the one writer of a.rightDrag, so a forwarded drag tells main
// it ended however it is dropped: released, cancelled or replaced.
func (a *App) setRightDrag(rd *rightDragState) {
	if old := a.rightDrag; old != nil && old != rd && old.forward != 0 {
		a.bridgeRightForwardEnded(old.forward)
	}
	a.rightDrag = rd
}

// rightDragIntent reads the press's modifier: ctrl flips the right button from
// copy to link. It is the one place that reading lives, and the intent is fixed
// at the press, so letting the key go mid-drag changes nothing.
func rightDragIntent(ctrl bool) dragdrop.Intent {
	if ctrl {
		return dragdrop.IntentLink
	}
	return dragdrop.IntentCopy
}

// onRightDown arms the matching gesture state. No tree or store edits happen
// here; those wait for release, or the next move tick for a pane resize. intent
// and splitNav reach only the tile arms: the pane gestures have no destination.
func (a *App) onRightDown(p *pane.Pane, r pane.Rect, sx, sy float64, intent dragdrop.Intent, splitNav bool) {
	// Pure reads, held so the arming switch below reuses them.
	in := gesture.Input{
		InGridView: p.ContentID() == "",
		Region:     pane.ClassifyRegion(r, resizeBandPx, sx, sy),
	}

	// A press on the workspace tile outline lies outside r and is never over a tile.
	var tile *gridwellv1.Tile
	if in.InGridView && r.Contains(sx, sy) {
		tile = a.tileAtScreen(p, r, sx, sy)
		in.OverTile = tile != nil
		if tile != nil {
			in.InTileCenter = inTileCenter(tile, p, r, sx, sy)
		}
	}

	switch gesture.Classify(in) {
	case gesture.TileCenter, gesture.TileResize:
		a.armTileGesture(p, r, tile, sx, sy, intent, splitNav)
	case gesture.Swap:
		a.setRightDrag((&rightDragState{
			kind:         rightDragSwap,
			originPaneID: p.ID,
		}).at(sx, sy))
	case gesture.Split:
		side := in.Region.Side()
		across, _ := pane.Across(a.layoutPanes(), r, side, sx, sy)
		a.setRightDrag((&rightDragState{
			kind:         rightDragSplit,
			splitAxis:    side.Direction(),
			originPaneID: p.ID,
			acrossPaneID: across,
		}).at(sx, sy))
	}
}

// viewPress is a press main heard on a live url view: the pane the view
// serves, whether it has a point, which a touch's press does not carry, and
// the pointer it reports.
type viewPress struct {
	paneID string
	at     bool
	pointerReport
}

// onViewPress lands a press main heard on a live url view, from any frame of
// its page, which the canvas never sees. A left press arms a boundary resize,
// since the grab band's inner half sits on the view; a middle press ascends;
// a right press waits for the view to say it became a drag.
func (a *App) onViewPress(vp viewPress, button int) {
	a.emit(traceevent.Press(vp.paneID, button, traceevent.Mods{}, true))
	defer a.tellGesture()
	if vp.known {
		a.recover(gesture.RecoverPress(button, vp.buttons, a.armed()), vp.sx, vp.sy, "live view press")
	}
	armed := a.armed()
	act := gesture.Press(a.trans.Any(), armed)
	if act == gesture.PressNothing {
		a.emit(traceevent.PressDropped(vp.paneID, button, armed.Held()))
		return
	}
	a.endInput()
	defer a.applyKeyboard(true)
	a.viewRight = nil
	p := a.tree.FindPane(vp.paneID)
	if p == nil {
		a.emit(traceevent.PressDropped(vp.paneID, button, ""))
		return
	}
	a.focusToPane(p)
	switch {
	case act == gesture.PressFocuses:
	case button == 0 && vp.at:
		a.armLeftResize(a.leftResizeAxes(a.paneRect(p.ID), vp.sx, vp.sy), vp.sx, vp.sy)
	case button == 1:
		a.menu.Close()
		a.ascendPane(p)
	case button == 2:
		a.viewRight = &vp
	}
}

// onForwardedRightDown begins the right-button pane gesture the last right
// press over a live url view became, at that press; the view keeps the rest of
// the drag, which main forwards too. Main hears once that forward id is over:
// when the gesture it armed is dropped, or now when it armed none. at is the
// pointer as the view last reported it, which can be its release: the page
// says a press became a drag only after main has heard what followed it.
func (a *App) onForwardedRightDown(id int, at pointerReport) {
	defer a.tellGesture()
	vp := a.viewRight
	a.viewRight = nil
	before := a.rightDrag
	if vp != nil && gesture.Press(a.trans.Any(), a.armed()) != gesture.PressNothing {
		if p := a.tree.FindPane(vp.paneID); p != nil {
			// IntentCopy: a content descent can only arm pane gestures, which ignore it.
			a.onRightDown(p, a.paneRect(p.ID), vp.sx, vp.sy, dragdrop.IntentCopy, false)
			a.draw(traceevent.WhyPress)
		}
	}
	if rd := a.rightDrag; rd != nil && rd != before {
		rd.forward = id
		if at.known {
			a.pointerAt(at.sx, at.sy, at.buttons, "live view")
		}
		return
	}
	a.bridgeRightForwardEnded(id)
}

// pointerReport is the pointer as a surface main hears reported it, buttons
// known only when the report says what is held.
type pointerReport struct {
	sx, sy  float64
	buttons int
	known   bool
}

// onRightMove is the only path that mutates the tree mid-drag; the rest preview.
func (a *App) onRightMove(sx, sy float64) {
	rd := a.rightDrag
	if rd == nil {
		return
	}
	rd.curX = sx
	rd.curY = sy
	if math.Hypot(sx-rd.startX, sy-rd.startY) >= dragThreshold {
		rd.dragged = true
	}
	switch rd.kind {
	case rightDragTileCenter:
		rd.cursorInCenter = inTileCenter(rd.tileNode, rd.tilePane, rd.tilePaneR, sx, sy)
		a.advanceCopyDrag(sx, sy)
	case rightDragCarry:
		a.advanceCopyDrag(sx, sy)
	case rightDragTileResize:
		rd.tileNewX, rd.tileNewY, rd.tileNewW, rd.tileNewH = tileResizeFromPin(rd, sx, sy)
	}
	a.scheduleDraw(traceevent.WhyPointer)
}

func (a *App) tileAtScreen(p *pane.Pane, r pane.Rect, sx, sy float64) *gridwellv1.Tile {
	cellX, cellY, ok := cellAtScreen(p, r, sx, sy)
	if !ok {
		return nil
	}
	return a.tileAtCell(p, cellX, cellY)
}

// armTileGesture arms the same model for every tile kind: the center 1/3 by 1/3
// copies or links through a.dragging past the threshold, and everything outside
// resizes, which has no destination and so ignores the intent.
func (a *App) armTileGesture(p *pane.Pane, r pane.Rect, n *gridwellv1.Tile, sx, sy float64, intent dragdrop.Intent, splitNav bool) {
	ps, ok := p.Screen(r)
	if !ok {
		return
	}
	common := rightDragState{
		splitNav:     splitNav,
		originPaneID: p.ID,
		tileNode:     n,
		tilePane:     p,
		tilePaneR:    r,
	}
	common.at(sx, sy)
	if inTileCenter(n, p, r, sx, sy) {
		common.kind = rightDragTileCenter
		common.cursorInCenter = true
		a.setRightDrag(&common)
		a.armRightCopy(p, r, n, sx, sy, intent)
	} else {
		common.kind = rightDragTileResize
		cxF, cyF := ps.ScreenToCell(sx, sy)
		common.resize = dragdrop.ResizeAnchorsFor(n.X, n.Y, n.W, n.H, cxF, cyF)
		common.tileNewX = n.X
		common.tileNewY = n.Y
		common.tileNewW = n.W
		common.tileNewH = n.H
		a.setRightDrag(&common)
	}
	a.draw(traceevent.WhyPress)
}

func inTileCenter(n *gridwellv1.Tile, p *pane.Pane, r pane.Rect, sx, sy float64) bool {
	ps, ok := p.Screen(r)
	if !ok {
		return false
	}
	cx, cy := ps.ScreenToCell(sx, sy)
	return dragdrop.InTileCenter(n.X, n.Y, n.W, n.H, cx, cy)
}

func tileResizeFromPin(rd *rightDragState, sx, sy float64) (int64, int64, int64, int64) {
	ps, ok := rd.tilePane.Screen(rd.tilePaneR)
	if !ok {
		return rd.tileNode.X, rd.tileNode.Y, rd.tileNode.W, rd.tileNode.H
	}
	cxF, cyF := ps.ScreenToCell(sx, sy)
	return dragdrop.ResizeFromCursor(rd.resize, int64(math.Round(cxF)), int64(math.Round(cyF)))
}

func (a *App) finishRightDrag(sx, sy float64) {
	rd := a.rightDrag
	if rd == nil {
		return
	}
	a.setRightDrag(nil)

	tile := rd.kind == rightDragTileCenter || rd.kind == rightDragTileResize
	switch {
	case tile && gesture.RightClickIsSplitNav(rd.splitNav, rd.dragged):
		a.dragging = nil
		a.ghost = nil
		if p := a.tree.FindPane(rd.originPaneID); p != nil {
			a.attemptDescentOrAscent(p, a.paneRect(p.ID), rd.startX, rd.startY, true)
		}
	case rd.kind == rightDragSwap:
		a.commitSwap(rd, sx, sy)
	case rd.kind == rightDragSplit:
		a.commitSplit(rd, sx, sy)
	case rd.kind == rightDragTileCenter, rd.kind == rightDragCarry:
		a.commitTileCenter(sx, sy)
	case rd.kind == rightDragTileResize:
		a.commitTileResize(rd)
	}
	a.draw(traceevent.WhyPress)
	a.scheduleURLUpdate()
}

// advanceCopyDrag runs the one ghost start the left-drag path runs.
func (a *App) advanceCopyDrag(sx, sy float64) {
	d := a.dragging
	if d == nil {
		return
	}
	if !a.advanceDragGhost(d, sx, sy) {
		d.curScreenX = sx
		d.curScreenY = sy
		return
	}
	if a.ghost != nil {
		// The same DecideDrop verdict commitRightCopy uses, off the same
		// d.intent, so preview and commit cannot diverge.
		a.previewDrop(d, sx, sy)
	}
	d.curScreenX = sx
	d.curScreenY = sy
}

// armRightCopy primes a.dragging for a drag out of tile n's center zone. The
// ghost materializes only past dragThreshold, and the original stays visible,
// because both intents create.
func (a *App) armRightCopy(p *pane.Pane, r pane.Rect, n *gridwellv1.Tile, sx, sy float64, intent dragdrop.Intent) {
	ps, ok := p.Screen(r)
	if !ok {
		return
	}
	cxF, cyF := ps.ScreenToCell(sx, sy)
	tlX, tlY := ps.CellToScreen(float64(n.X), float64(n.Y))
	a.dragging = (&dragState{
		originPaneID: p.ID,
		intent:       intent,
		touch:        a.fingerPress,
		srcGridID:    a.gridIDForPane(p),
		srcCellSize:  ps.Cell(),
	}).at(sx, sy)
	a.dragging.grabTile(n, cxF, cyF, tlX, tlY)
	a.dragging.carried = a.carryRows(a.dragging.srcGridID, n)
}

// commitTileCenter no-ops on a bare release: the center is a grab handle.
func (a *App) commitTileCenter(sx, sy float64) {
	d := a.dragging
	a.dragging = nil
	if d == nil || !d.started {
		a.ghost = nil
		if d != nil && d.crumb != nil {
			a.crumbBare(d)
			return
		}
		a.draw(traceevent.WhyPress)
		return
	}
	a.commitRightCopy(d, sx, sy)
}

// commitRightCopy deletes, copies, links, moves a visit, or snaps the ghost
// back.
func (a *App) commitRightCopy(d *dragState, sx, sy float64) {
	// The same gatherer as the left-drag commit, so preview and commit share
	// one decision off d.intent.
	in, t, dropX, dropY := a.dropInputAt(d, sx, sy, true /* placement */)

	verdict := a.commitVerdict(in, d, t, dropX, dropY)
	if a.commitShared(verdict, d, t, dropX, dropY) {
		return
	}
	a.landGhostAtCell(t, dropX, dropY)
	if verdict == dragdrop.DropMove {
		a.commitMove(d, t, dropX, dropY)
		return
	}

	// DropCopy: one CopyTile per carried tile at its offset; a refused one
	// flies home alone, as in commitMove.
	gh := a.ghost
	to := d.carry().At(dropX, dropY)
	for i, row := range d.carried {
		a.postCopy(row, d.srcGridID, t.gridID, to[i].X, to[i].Y, func() { a.snapBackMember(gh, d, i) })
	}
}

// postCopy is the one CopyTile: row onto dest at (x, y), drawn from the
// release as dragdrop.CopyDrawn says over the accepts of src, the grid row
// sits on, as the ghost read them; undo is the caller's animation of a
// refusal. A copy that reads row's bytes (CopyDrawn's readsBytes) rides
// row's save chain behind the content this client still owes it and, for a
// row live in a pane, the page that view shows, so the copy is of the row as
// the user left it at the release.
func (a *App) postCopy(row *gridwellv1.Tile, src, dest string, x, y int64, undo func()) {
	accepts, known := a.gridAcceptsTiles(row.GetGridId())
	req := &gridwellv1.CopyTileRequest{TileId: row.Id, DestGridId: dest, X: x, Y: y}
	drawn, readsBytes := dragdrop.CopyDrawn(row, dest, accepts, known, x, y)
	w := a.pendWrite("CopyTile", src, drawn,
		func(ctx context.Context) (*gridwellv1.Tile, error) { return a.cl.CopyTile(ctx, req) }, nil, undo)
	if readsBytes {
		a.flushTileContent(row.Id)
		for _, pl := range a.locals {
			if v := pl.urlView; v != nil && v.tileID == row.Id {
				a.snapshotURLView(v)
				break
			}
		}
		w.chain, w.afterHolds = textedit.SaveQueueKey(row.Id, rpc.ContentID(row)), true
	}
	a.post(w)
}

// runDeleteTile deletes every carried tile, each its own DeleteTile. No
// snapback: the row leaves the grid at the drop (cache.Remove), so a failed
// delete putting it back on screen is the reconcile.
func (a *App) runDeleteTile(d *dragState) {
	for _, src := range d.carried {
		// It claims the row as the press saw it: a tile edited or moved since
		// is refused and its grid re-read, never deleted blind.
		req := &gridwellv1.DeleteTileRequest{TileId: src.Id,
			ClaimVersion: src.Version, Claim: rpc.PlacementOf(src)}
		// The row is moving to the trash or going for good, and its tmux
		// goes with the last row naming it, so its cached verdict is stale
		// either way.
		a.forgetShellAlive(src.Id)
		gone := a.c.Remove(src.Id)
		a.post(write{
			label: "DeleteTile", gid: d.srcGridID, optimistic: gone != nil,
			call: a.deleteCall(req),
			then: func() { gone.Landed(nil) },
			undo: func() {
				gone.Failed()
				a.refetchGrid(d.srcGridID)
				a.scheduleDraw(traceevent.WhyDrag)
			},
		})
	}
}

// commitTileResize goes through postPlacement, the one placement writeback.
func (a *App) commitTileResize(rd *rightDragState) {
	n := rd.tileNode
	if rd.tileNewX == n.X && rd.tileNewY == n.Y && rd.tileNewW == n.W && rd.tileNewH == n.H {
		return
	}
	p := a.tree.FindPane(rd.originPaneID)
	if p == nil {
		return
	}
	a.postPlacement(a.gridIDForPane(p), &gridwellv1.MoveTileRequest{
		TileId: n.Id,
		GridId: n.GridId,
		X:      rd.tileNewX,
		Y:      rd.tileNewY,
		W:      rd.tileNewW,
		H:      rd.tileNewH,
		Claim:  rpc.PlacementOf(n),
	}, nil)
}

// flushDroppedSubtree runs before a split collapse removes the subtree.
func (a *App) flushDroppedSubtree(n pane.TreeNode) {
	pane.WalkLeaves(n, func(p *pane.Pane) {
		a.flushPaneBeforeDrop(p)
	})
}

// flushPaneBeforeDrop persists a pane's descended state before the pane goes:
// text edits and framing, a freeze for a live URL or shell stream.
func (a *App) flushPaneBeforeDrop(p *pane.Pane) {
	if p.ContentID() != "" {
		if g, ok := a.c.Grid(a.gridIDForPane(p)); ok {
			if file, ok := g.Tiles[p.ContentID()]; ok {
				a.saveTextBeforeAscent(p, file)
			}
		}
	}
	// The dropped pane never reaches the ascent save path or the settle
	// persister again, so flush its grid framing here.
	a.persistPaneFraming(p)
	// forgetPane closes the live streams, so nothing outlives the pane id.
	a.forgetPane(p.ID)
}

// leftResizeAxis is one armed divider inside a left-button resize.
type leftResizeAxis struct {
	targetSplit *pane.Split
	splitDir    pane.Direction
	// crush is the close-threshold plan. The red preview and the release both
	// read crush.Red(), so there is one verdict.
	crush pane.CrushPlan
}

// leftResizeState owns closing too: crushing a side past the wall and releasing
// collapses it. A press grabs at most one divider per axis (pane.GrabDividers),
// so a corner is two ordinary resizes sharing one press, not a gesture of its own.
type leftResizeState struct {
	axes []leftResizeAxis
	// curX/curY is read by both the preview and the release, so the red warning
	// cannot mark a side the release does not collapse. At zero a bare click
	// would read (0,0), past the wall, and close a pane, so it arms to the press.
	curX, curY float64
	// press is the tree's ratios at the press, which a cancel restores, and
	// planted every grid's view there, which each move reframes from.
	press   pane.Ratios
	planted pane.Planted
}

// leftResizeAxes is one resize per axis a left press at (sx, sy) grabs, none
// off a divider.
func (a *App) leftResizeAxes(r pane.Rect, sx, sy float64) []leftResizeAxis {
	grab, divs := a.dividerGrab(r, sx, sy)
	// dividerResizeCursor shares this gating, so the cursor cannot disagree.
	if arm, _ := gesture.ResizeAffordance(grab); !arm {
		return nil
	}
	var axes []leftResizeAxis
	add := func(d pane.Divider) {
		crush, ok := pane.PlanCrush(a.tree.Root, a.rootLayoutRect(), d.Split, pane.MinPanePx)
		if !ok {
			return
		}
		axes = append(axes, leftResizeAxis{targetSplit: d.Split, splitDir: d.Dir, crush: crush})
	}
	if grab.HasHoriz {
		add(divs[grab.Horiz])
	}
	if grab.HasVert {
		add(divs[grab.Vert])
	}
	return axes
}

// armLeftResize arms the resizes of axes, if any.
func (a *App) armLeftResize(axes []leftResizeAxis, sx, sy float64) {
	if len(axes) == 0 {
		return
	}
	a.leftResize = &leftResizeState{axes: axes, curX: sx, curY: sy,
		press: pane.RatiosOf(a.tree.Root), planted: a.tree.Plant(a.rootLayoutRect())}
	// Park live surfaces now; canvasGesture reads leftResize. Half the
	// grab band can sit over a view that would eat the next mousemove.
	a.draw(traceevent.WhyPress)
}

// dividerResizeCursor goes through the same gesture.ResizeAffordance
// armLeftResize does, so the cursor appears exactly where a left-drag would
// resize, which is what makes the 10px band over a 1px line discoverable.
func (a *App) dividerResizeCursor(sx, sy float64) string {
	_, r, ok := a.paneAtScreen(sx, sy)
	if !ok {
		return ""
	}
	grab, _ := a.dividerGrab(r, sx, sy)
	_, cursor := gesture.ResizeAffordance(grab)
	return cursor
}

// onLeftResizeMove applies the move one armed axis at a time, so a corner grab
// moves both from the one cursor. The cascade compresses the adjacent pane to
// its minimum first, then the next, so the move itself never closes a pane.
func (a *App) onLeftResizeMove(sx, sy float64) {
	lr := a.leftResize
	if lr == nil {
		return
	}
	lr.curX, lr.curY = sx, sy
	// Each axis re-reads the tree, so the second sees the first's ratios.
	for i := range lr.axes {
		ax := &lr.axes[i]
		cursor := sx
		if ax.splitDir == pane.Horizontal {
			cursor = sy
		}
		// Fold the move into the red state before the layout follows the cursor:
		// the pre-move layout tells a deeper press from a back-off.
		ax.crush.Update(a.tree.Root, a.rootLayoutRect(), ax.targetSplit, pane.MinPanePx, cursor)
		// Walled at the pane minimum: the drag never collapses, the release does.
		pane.ResizeThrough(a.tree.Root, a.rootLayoutRect(), ax.targetSplit, cursor, pane.MinPanePx)
	}
	a.tree.Reframe(lr.planted, a.rootLayoutRect())
	a.scheduleDraw(traceevent.WhyPointer)
}

// finishLeftResize closes what the drag pressed, reading the same stored red
// state the preview drew. A corner grab can red a segment that lies inside one
// the other axis closes, so a segment already gone is skipped.
func (a *App) finishLeftResize() {
	lr := a.leftResize
	a.leftResize = nil
	if lr == nil {
		return
	}
	for i := range lr.axes {
		for _, seg := range lr.axes[i].crush.Red() {
			if !pane.HasSegment(a.tree.Root, seg) {
				continue
			}
			a.flushDroppedSubtree(seg)
			var closed []string
			pane.WalkLeaves(seg, func(p *pane.Pane) { closed = append(closed, p.ID) })
			if !a.tree.RemoveSegment(seg) {
				break
			}
			a.emit(traceevent.PaneClose(closed))
		}
	}
	a.tree.Reframe(lr.planted, a.rootLayoutRect())
	a.draw(traceevent.WhyPress)
	a.scheduleURLUpdate()
}

// commitSwap no-ops on a same-pane or off-canvas release.
func (a *App) commitSwap(rd *rightDragState, sx, sy float64) {
	destPane, _, ok := a.paneAtScreen(sx, sy)
	if !ok || destPane.ID == rd.originPaneID {
		return
	}
	if a.tree.Swap(rd.originPaneID, destPane.ID) == nil {
		a.emit(traceevent.PaneSwap(rd.originPaneID, destPane.ID))
	}
	_ = a.tree.SetFocus(rd.originPaneID)
}

// commitSplit opens the new pane on whichever side of the border the cursor
// traveled to, in the pane it is in at release, which gesture.Held keeps to
// the two the border lies between. A sub-threshold drag or a
// position that would leave a child under pane.MinPanePx cancels silently.
func (a *App) commitSplit(rd *rightDragState, sx, sy float64) {
	side, active := gesture.SplitSideFromDrag(rd.splitAxis, rd.startX, rd.startY, sx, sy)
	if !active {
		return
	}
	p, r, ok := a.paneAtScreen(sx, sy)
	if !ok {
		return
	}
	ratio, ok := gesture.SplitOutcome(side, r, sx, sy)
	if !ok {
		return
	}
	_ = a.tree.SetFocus(p.ID)
	planted := a.tree.Plant(a.rootLayoutRect())
	np, err := a.tree.SplitOnSideAt(side, ratio)
	if err != nil {
		return
	}
	a.tree.Reframe(planted, a.rootLayoutRect())
	a.emit(traceevent.PaneSplit(np.ID, p.ID))
	// A new pane is a copy of the source, deliberately: a split means another
	// view of where I am, Reframe showing it the part of the source's view its
	// rect covers. A content frame is the exception, because there is one native
	// view or PTY attachment per tile and pane, so it ascends one level and lands
	// as any ascent does.
	if np != nil && np.ContentID() != "" {
		a.ascend(np, 1, true)
	}
}

// dividerGrab returns the divider slice too, so the caller can resolve the
// grab's indices. r must be the rect layoutPanes gave: a second copy would drift
// by the bar's height and GrabDividers' adjacency match would never fire.
func (a *App) dividerGrab(r pane.Rect, sx, sy float64) (pane.DividerGrab, []pane.Divider) {
	divs := pane.Dividers(a.tree, a.rootLayoutRect(), resizeBandPx)
	return pane.GrabDividers(divs, r, resizeBandPx, sx, sy), divs
}
