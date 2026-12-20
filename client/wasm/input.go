//go:build js && wasm

package main

import (
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"syscall/js"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/anim"
	"github.com/josephburnett/gridwell/client/dragdrop"
	"github.com/josephburnett/gridwell/client/errsurface"
	"github.com/josephburnett/gridwell/client/gesture"
	"github.com/josephburnett/gridwell/client/nav"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/client/traceevent"
	"github.com/josephburnett/gridwell/client/wsbar"
	"github.com/josephburnett/gridwell/client/zoomtrans"
)

// The canvas pointer event flow, in the order the events arrive. It gathers the
// impure facts and hands them to the pure deciders in client/gesture,
// client/dragdrop, client/zoomtrans and client/pane.

// installCanvasInput attaches presses and the wheel on the canvas, where a
// gesture can only start, and move and release at the window. Navigation is
// mouse-only: there are no navigation keybindings.
func (a *App) installCanvasInput() {
	a.canvas.Call("addEventListener", "wheel", js.FuncOf(a.onWheel))
	a.canvas.Call("addEventListener", "mousedown", js.FuncOf(a.onMouseDown))
	// At the window, in the capture phase, so a gesture keeps tracking whatever
	// the pointer crosses: a canvas listener would hear neither once a fast drag
	// jumped into a DOM overlay, and capture beats an overlay's stopPropagation.
	// With no gesture armed, non-canvas events are ignored.
	captureOpts := js.ValueOf(map[string]any{"capture": true})
	a.win.Call("addEventListener", "mousemove", js.FuncOf(func(this js.Value, args []js.Value) any {
		if !a.gestureInFlight() && !args[0].Get("target").Equal(a.canvas) {
			return nil
		}
		return a.onMouseMove(this, args)
	}), captureOpts)
	a.win.Call("addEventListener", "mouseup", js.FuncOf(func(this js.Value, args []js.Value) any {
		if !a.gestureInFlight() && !args[0].Get("target").Equal(a.canvas) {
			return nil
		}
		return a.onMouseUp(this, args)
	}), captureOpts)
	// Right-click is the copy/resize gesture stem, not a menu.
	a.canvas.Call("addEventListener", "contextmenu", js.FuncOf(func(this js.Value, args []js.Value) any {
		args[0].Call("preventDefault")
		return nil
	}))
	// Window-level so the content-zoom chord is caught wherever focus sits.
	a.win.Call("addEventListener", "keydown", js.FuncOf(a.onKeyDown))
	// In the capture phase, ahead of every overlay's own Esc: a drag in flight
	// owns the key wherever DOM focus sits. With none, Esc while the canvas is
	// the keyboard's owner clears the focused grid's selection, and anywhere
	// else goes on as before.
	a.win.Call("addEventListener", "keydown", js.FuncOf(func(this js.Value, args []js.Value) any {
		if args[0].Get("key").String() == "Escape" &&
			a.cancelGesture(false, a.keyboardOwner().Kind == gesture.OwnerCanvas) {
			args[0].Call("preventDefault")
			args[0].Call("stopPropagation")
		}
		return nil
	}), captureOpts)
	// Single-finger touch becomes the same mouse gestures; see touch.go.
	a.installTouchInput()
	a.installKeyboard()
}

// onKeyDown owns the content-zoom chord. Esc on a drag in flight, or on the
// canvas with a selection, is cancelGesture's; overlays own every other key.
func (a *App) onKeyDown(_ js.Value, args []js.Value) any {
	if len(args) == 0 {
		return nil
	}
	// Checked first so Electron's built-in page zoom never double-fires.
	a.handleContentZoomKey(args[0])
	return nil
}

// gestureInFlight is the routing gate for the window-level move and up.
func (a *App) gestureInFlight() bool { return a.armed().InFlight() }

// armed reports the gesture states to the verdicts in client/gesture.
func (a *App) armed() gesture.Armed {
	d := a.dragging
	return gesture.Armed{
		LeftResize:  a.leftResize != nil,
		RightDrag:   a.rightDrag != nil,
		Drag:        d != nil,
		DragCreates: d != nil && d.intent.Creates(),
		Pan:         d != nil && d.pans(),
		Band:        a.band != nil,
		StripScroll: a.stripScroll != nil,
	}
}

// cancelGesture runs gesture.Escape's verdict: it lets go of every armed
// gesture and puts back what it names, or with none armed clears the focused
// grid's selection; false when Esc is not its to take. relayed is a key a
// parked live view handed on, onCanvas one while the canvas owns the keyboard.
func (a *App) cancelGesture(relayed, onCanvas bool) bool {
	u, ok := gesture.Escape(a.armed(), a.escapeIdle(onCanvas))
	if !ok {
		return false
	}
	if u.ClearSelection {
		a.clearSelection()
		return true
	}
	lr, d := a.leftResize, a.dragging
	a.setRightDrag(nil)
	a.leftResize, a.dragging, a.band, a.stripScroll = nil, nil, nil, nil
	// Every press focuses its pane before it arms anything.
	a.emit(traceevent.Cancel(a.tree.Focus, relayed))
	if u.Dividers {
		lr.press.Restore()
		a.tree.Reframe(lr.planted, a.rootLayoutRect())
	}
	if u.View {
		if p := a.tree.FindPane(d.originPaneID); p != nil {
			p.View = d.pressView
		}
	}
	a.canvas.Get("style").Set("cursor", "")
	if u.Ghost {
		a.cancelDragSnapBack(d)
	}
	a.draw(traceevent.WhyPress)
	return true
}

// finishRelease runs the commit path r names for a release learned at
// (sx, sy), a mouseup or a move reporting the button already up
// (gesture.RecoverRelease): every gesture moves there first, so each lands
// where its release was learned. False when r finishes nothing.
func (a *App) finishRelease(r gesture.Recovery, sx, sy float64) bool {
	if r == gesture.FinishNothing {
		return false
	}
	sx, sy = a.held(sx, sy)
	a.moveTo(sx, sy)
	switch r {
	case gesture.FinishLeftResize:
		a.finishLeftResize()
	case gesture.FinishRightDrag:
		a.finishRightDrag(sx, sy)
	case gesture.FinishLeftDrag:
		a.finishLeftDrag(sx, sy)
	case gesture.FinishBand:
		a.finishBand(sx, sy)
	case gesture.FinishStripScroll:
		a.stripScroll = nil
	}
	return true
}

// paneIDAt is the pane a press or release record names: the one under the
// pointer, or none over the bar and the notice row.
func (a *App) paneIDAt(sx, sy float64) string {
	if p, _, ok := a.paneAtScreen(sx, sy); ok && p != nil {
		return p.ID
	}
	return ""
}

func modsOf(ev js.Value) traceevent.Mods {
	return traceevent.Mods{Ctrl: ev.Get("ctrlKey").Truthy(), Shift: ev.Get("shiftKey").Truthy(),
		Alt: ev.Get("altKey").Truthy(), Meta: ev.Get("metaKey").Truthy()}
}

// paneAtGutter resolves a press on the workspace tile outline; see pane.GutterPane.
func (a *App) paneAtGutter(sx, sy float64) (*pane.Pane, pane.Rect, bool) {
	rects := a.layoutPanes()
	area := pane.Rect{W: a.width, H: a.paneAreaH()}
	id, ok := pane.GutterPane(rects, a.rootLayoutRect(), area, sx, sy)
	if !ok {
		return nil, pane.Rect{}, false
	}
	return a.tree.FindPane(id), rects[id], true
}

func (a *App) paneAtScreen(sx, sy float64) (*pane.Pane, pane.Rect, bool) {
	rects := a.layoutPanes()
	for id, r := range rects {
		if r.Contains(sx, sy) {
			return a.tree.FindPane(id), r, true
		}
	}
	return nil, pane.Rect{}, false
}

// menuPaneForPointer routes an open menu's pointer events to the menu's own
// pane, never the pane under the cursor: every swatch rect is laid out for the
// menu's pane, so routing by the pointer would move focus out of the menu.
func (a *App) menuPaneForPointer() (*pane.Pane, pane.Rect, bool) {
	mp := a.tree.FindPane(a.menu.PaneID()) // PaneID is "" while closed
	if mp == nil {
		return nil, pane.Rect{}, false
	}
	return mp, a.paneRect(mp.ID), true
}

// cellAtScreen floors: round-half makes clicks in a tile's lower-right miss.
// false when p shows nothing at r.
func cellAtScreen(p *pane.Pane, r pane.Rect, sx, sy float64) (int64, int64, bool) {
	ps, ok := p.Screen(r)
	if !ok {
		return 0, 0, false
	}
	x, y := ps.CellAt(sx, sy)
	return x, y, true
}

// tileAtCell is the tile a press at the cell hits: one of the grid's tiles,
// never a row still pending (cache.Pend), which is drawn but not pressed.
func (a *App) tileAtCell(p *pane.Pane, cellX, cellY int64) *gridwellv1.Tile {
	g, ok := a.c.Grid(a.gridIDForPane(p))
	if !ok {
		return nil
	}
	for _, n := range g.Tiles {
		if dragdrop.TileContainsCell(n.X, n.Y, n.W, n.H, cellX, cellY) {
			return n
		}
	}
	return nil
}

// focusToPane is the single focus-transfer owner; every press path calls it,
// and it is a no-op on the same pane. Its draw closes a menu left on the old
// pane (menu.State.SyncFocus).
func (a *App) focusToPane(p *pane.Pane) bool {
	prev := a.tree.Focus
	_ = a.tree.SetFocus(p.ID)
	if prev == a.tree.Focus {
		return false
	}
	a.emit(traceevent.Focus(prev, a.tree.Focus))
	// The textarea overlay only ever lives over the focused pane, so without
	// this a click on a sibling in text mode strands it.
	a.refreshFileOverlay()
	a.draw(traceevent.WhyPress)
	return true
}

func (a *App) onWheel(this js.Value, args []js.Value) any {
	args[0].Call("preventDefault")
	dy := args[0].Get("deltaY").Float()
	sx, sy := mouseXY(args[0], a.canvas)
	alt := args[0].Get("altKey").Truthy()
	if mp, _, ok := a.menuPaneForPointer(); ok && gesture.ClassifyWheel(gesture.WheelInput{
		OverMenu: a.pointInMenu(mp, sx, sy), Alt: alt}) == gesture.WheelScrollMenu {
		if a.menu.ScrollStrip(dy, a.menuLayoutFor(mp)) {
			a.scheduleDraw(traceevent.WhyWheel)
		}
		return nil
	}
	// The band is under no pane, so a wheel there is classified for the
	// focused pane; gesture.ClassifyWheel owns what it does.
	if bx, top, bw, barOK := a.bottomBarRect(); barOK {
		if zone := wsbar.Where(sx, sy, bx, top, bw); zone != wsbar.ZoneOutside {
			fp := a.tree.FocusedPane()
			if fp != nil && gesture.ClassifyWheel(gesture.WheelInput{Zone: zone, TextFocused: fp.ContentID() != "", Alt: alt}) == gesture.WheelZoomFocused {
				fr := a.paneRect(fp.ID)
				a.wheelZoomPaneAt(fp, fr, dy, fr.X+fr.W/2, fr.Y+fr.H/2)
			}
			return nil
		}
	}
	p, r, ok := a.paneAtScreen(sx, sy)
	// gesture.ClassifyWheel routes; this handler only resolves the impure facts.
	in := gesture.WheelInput{OffPane: !ok, Alt: alt}
	var hoverDoor *gridwellv1.Tile
	if ok {
		if _, shown := p.Screen(r); shown && p.ContentID() == "" {
			if t := a.tileAtScreen(p, r, sx, sy); t != nil && rpc.IsDoorKind(t.Kind) && t.ChildGridId != "" {
				hoverDoor = t
			}
		}
		in.TextFocused, in.URLDescent = p.ContentID() != "", a.isURLDescent(p)
		in.LiveURLView, in.InContentBox = a.urlViewFor(p.ID) != nil, pointInPaneContent(r, sx, sy)
		in.TextModeRendered, in.OverEnterableDoor = p.TextMode == rpc.TextModeRendered, hoverDoor != nil
	}
	switch gesture.ClassifyWheel(in) {
	case gesture.WheelSwallow:
		// A live URL view scrolls itself; a stray wheel must not zoom the pane.
		args[0].Call("preventDefault")
		return nil
	case gesture.WheelScrollDoc:
		// A text tile has a fixed scale, so the wheel scrolls the rendered
		// window. In text mode the textarea scrolls itself.
		a.scrollText(p, p.TextScrollX, p.TextScrollY+dy)
		return nil
	case gesture.WheelIgnore:
		return nil
	case gesture.WheelZoomDoor:
		// The settle persister posts one framing write per tile at flush.
		ps, _ := p.Screen(r)
		x0, y0 := ps.CellToScreen(float64(hoverDoor.X), float64(hoverDoor.Y))
		x1, _ := ps.CellToScreen(float64(hoverDoor.X)+1, float64(hoverDoor.Y))
		parentCell := x1 - x0
		wpx := float64(hoverDoor.W) * parentCell
		hpx := float64(hoverDoor.H) * parentCell
		zw := zoomtrans.DoorOf(hoverDoor)
		// The float center accumulates across the burst: the first notch seeds
		// from the same Center the preview was drawn with, and later notches
		// feed the drift back in.
		cx0, cy0 := zw.Center()
		if st, ok := a.persist.doorWheelPending[hoverDoor.Id]; ok {
			cx0, cy0 = st.cx, st.cy
		}
		cx1, cy1, ratio, changed := zoomtrans.DoorWheelView(dy, zw, parentCell,
			sx-(x0+wpx/2), sy-(y0+hpx/2), cx0, cy0, zoomFactor, doorZoomRatioMin, doorZoomRatioMax)
		if !changed {
			return nil
		}
		a.c.PatchTile(hoverDoor, func(t *gridwellv1.Tile) {
			t.ViewCx, t.ViewCy, t.ViewZoom = cx1, cy1, ratio
		})
		a.persist.doorWheelPending[hoverDoor.Id] = doorWheelDrift{
			gridID: a.gridIDForPane(p), cx: cx1, cy: cy1,
			ratio: ratio, version: hoverDoor.Version,
		}
		a.scheduleDraw(traceevent.WhyWheel)
		return nil
	}
	// WheelZoomPane — smooth zoom centered on the cursor.
	a.wheelZoomPaneAt(p, r, dy, sx, sy)
	return nil
}

// scrollText is every scroll of a text descent: the wheel's and either
// overlay's own. See pane.Frame.ScrollText.
func (a *App) scrollText(p *pane.Pane, x, y float64) {
	if p.ScrollText(x, y) {
		a.scheduleDraw(traceevent.WhyWheel)
	}
}

// wheelZoomPaneAt keeps the world point under (sx, sy) under it after the zoom,
// map-style. The bar-band wheel passes the pane's center.
func (a *App) wheelZoomPaneAt(p *pane.Pane, r pane.Rect, dy, sx, sy float64) {
	ps, ok := p.Screen(r)
	if !ok {
		return
	}
	v := ps.View()
	cellX, cellY := ps.ScreenToCell(sx, sy)
	if z, cx, cy, ok := zoomtrans.WheelZoom(dy, v.Zoom(), v.Cx(), v.Cy(), cellX, cellY, zoomFactor, zoomMin, zoomMax); ok {
		p.Steer(cx, cy, z)
	}
	a.scheduleDraw(traceevent.WhyWheel)
	a.scheduleURLUpdate()
}

// grabTile records what the ghost and the commit read. The cursor offset is in
// the tile's own cell units, so the grab point tracks the cursor at any zoom,
// and every arm records the same six fields the same way.
func (d *dragState) grabTile(n *gridwellv1.Tile, cursorCellX, cursorCellY, tlX, tlY float64) {
	d.tileID = n.Id
	d.snapshotTile = n
	d.cellOffsetX = cursorCellX - float64(n.X)
	d.cellOffsetY = cursorCellY - float64(n.Y)
	d.originScreenX = tlX
	d.originScreenY = tlY
}

// pressSite is a press's facts and what they were read from, which its route
// acts on.
type pressSite struct {
	in           gesture.PressInput
	menu         *pane.Pane
	menuRect     pane.Rect
	template     *gridwellv1.Tile
	item         int
	p            *pane.Pane
	r            pane.Rect
	cellX, cellY int64
	tile         *gridwellv1.Tile
	resize       []leftResizeAxis
}

// pressSite resolves the facts gesture.RoutePress reads at (sx, sy), for a
// mouse's press and a finger's Select alike.
func (a *App) pressSite(sx, sy float64, button int, mods traceevent.Mods) pressSite {
	s := pressSite{item: -1, in: gesture.PressInput{Button: button, Shift: mods.Shift, Ctrl: mods.Ctrl, Meta: mods.Meta}}
	noticesH := errsurface.NoticesHeight(a.errs.Len())
	s.in.OverNotices = noticesH > 0 && sy >= a.height-noticesH
	if bx, top, bw, ok := a.bottomBarRect(); ok {
		s.in.Bar = wsbar.Where(sx, sy, bx, top, bw)
	}
	if mp, mr, ok := a.menuPaneForPointer(); ok {
		s.menu, s.menuRect = mp, mr
		s.template, s.item = a.menuTemplateAt(mp, sx, sy)
		s.in.OverTemplate = s.template != nil
		s.in.InMenu = a.pointInMenu(mp, sx, sy)
		s.in.OverMenuToggle = a.pointInMenuToggle(mp, sx, sy)
		if s.template == nil {
			s.item = a.menuTileIndexAt(mp, sx, sy)
		}
		s.in.OverSwatch = s.item >= 0
		s.in.OverStrip = a.menuLayoutFor(mp).StripRect().Contains(sx, sy)
	}
	var ok bool
	s.p, s.r, ok = a.paneAtScreen(sx, sy)
	if !ok && button == 2 {
		s.p, s.r, ok = a.paneAtGutter(sx, sy)
	}
	s.in.OverPane = ok
	if !ok || button != 0 {
		return s
	}
	s.resize = a.leftResizeAxes(s.r, sx, sy)
	s.in.OnDivider = len(s.resize) > 0
	s.in.Content = s.p.ContentID() != ""
	if ps, shown := s.p.Screen(s.r); shown {
		s.in.Shown = true
		s.cellX, s.cellY = ps.CellAt(sx, sy)
		s.tile = a.tileAtCell(s.p, s.cellX, s.cellY)
		s.in.OverTile = s.tile != nil
	}
	return s
}

// onMouseDown gathers the press's facts and does what gesture.RoutePress
// routes it to.
func (a *App) onMouseDown(this js.Value, args []js.Value) any {
	ev := args[0]
	sx, sy := mouseXY(ev, a.canvas)
	button, mods := ev.Get("button").Int(), modsOf(ev)
	a.emit(traceevent.Press(a.paneIDAt(sx, sy), button, mods, false))
	defer a.tellGesture()
	a.recover(gesture.RecoverPress(button, gesture.Report{Buttons: ev.Get("buttons").Int(), Known: true}, a.armed()), sx, sy, "press")
	s := a.pressSite(sx, sy, button, mods)
	armed := a.armed()
	s.in.Act = gesture.Press(a.trans.Any(), armed)
	if s.in.Act == gesture.PressNothing {
		a.emit(traceevent.PressDropped(a.paneIDAt(sx, sy), button, armed.Held()))
	}
	// A landing ghost parks every live surface, and its drop has already
	// committed, so a press ends the landing rather than missing a surface.
	if s.in.Act == gesture.PressStarts {
		a.ghost = nil
	}
	p, route := s.p, gesture.RoutePress(s.in)
	switch route {
	case gesture.RouteNothing:
		return nil
	case gesture.RouteFocus:
		if !a.bottomBarClick(sx, sy, button, mods, false) && p != nil {
			a.focusToPane(p)
		}
		return nil
	case gesture.RouteNotice, gesture.RouteNoticeDismiss:
		// errsurface owns the row's geometry and says what the press did.
		press := a.errs.PressAt(sx, sy, a.height-errsurface.NoticesHeight(a.errs.Len()), a.width)
		if route == gesture.RouteNotice {
			switch press.Action {
			case errsurface.Reload:
				a.reloadPage()
			case errsurface.Disable:
				go a.disableSource(press.Source)
			}
		}
		if press.Dismissed {
			a.emit(traceevent.NoticeClear(press.Source, traceevent.ClearDismiss))
			a.draw(traceevent.WhyPress)
		}
		return nil
	case gesture.RouteBar:
		a.bottomBarClick(sx, sy, button, mods, true)
		ev.Call("preventDefault")
		return nil
	case gesture.RouteTemplate:
		ev.Call("preventDefault")
		a.setRightDrag((&rightDragState{kind: rightDragCarry}).at(sx, sy))
		a.startTemplateDrag(s.menu, s.item, s.template, sx, sy, rightDragIntent(mods.Ctrl))
		return nil
	case gesture.RouteMenuToggle:
		// The templates are read for an open strip alone: nothing for nobody.
		if a.menu.ToggleStrip() {
			a.runGesture(nav.Gesture{Kind: nav.GestureShowStrip, GridID: a.templates})
		}
		a.draw(traceevent.WhyPress)
		return nil
	case gesture.RouteMenuSwatch:
		a.startMenuDrag(s.menu, s.menuRect, s.item, sx, sy)
		return nil
	case gesture.RouteMenuStrip:
		a.stripScroll = &sy
		return nil
	case gesture.RouteMenuSwallow:
		return nil
	}
	a.focusToPane(p)
	switch route {
	case gesture.RouteRight:
		ev.Call("preventDefault")
		// The modifiers are read at the press and never again; see
		// rightDragIntent and gesture.RightClickIsSplitNav.
		a.onRightDown(p, s.r, sx, sy, rightDragIntent(mods.Ctrl), gesture.SplitNav(mods.Ctrl, mods.Meta))
		return nil
	case gesture.RouteAscend:
		// preventDefault suppresses the browser's middle-click autoscroll.
		ev.Call("preventDefault")
		a.menu.Close()
		a.ascendPane(p)
		return nil
	case gesture.RouteLeftResize:
		// preventDefault because native selection engages past the OS drag
		// threshold and steals the pointer; that steal is invisible to
		// synthetic input, so the e2e pins the prevented flag instead.
		ev.Call("preventDefault")
		a.armLeftResize(s.resize, sx, sy)
		return nil
	}
	if a.menu.OpenOn(p.ID) {
		a.menu.Close()
		a.draw(traceevent.WhyPress)
	}
	switch route {
	case gesture.RouteLand:
		// Held off so the canvas does not take the keyboard from the surface
		// the press lands on; see applyKeyboard.
		ev.Call("preventDefault")
		a.draw(traceevent.WhyPress) // un-parks the surface the press lands on
		a.landPress(p, s.r, sx, sy, ev)
	case gesture.RouteSelectToggle:
		a.toggleSelected(p, s.tile)
	case gesture.RouteSelectBand:
		a.armBand(p, s.cellX, s.cellY)
	case gesture.RouteDrag:
		a.armLeftDrag(s, sx, sy, mods)
	}
	return nil
}

// armLeftDrag arms a left drag from the press s: the tile under it, or a child
// preview tile inside a door there, or with neither a pan.
func (a *App) armLeftDrag(s pressSite, sx, sy float64, mods traceevent.Mods) {
	p, r, n := s.p, s.r, s.tile
	ps, _ := p.Screen(r)
	a.dragging = (&dragState{
		originPaneID: p.ID,
		splitNav:     gesture.SplitNav(mods.Ctrl, mods.Meta),
		device:       a.pressDevice(),
		// Overridden below if the drag lands on a child preview tile.
		srcGridID:    a.gridIDForPane(p),
		srcCellSize:  ps.Cell(),
		snapshotTile: &gridwellv1.Tile{},
		pressView:    p.View,
	}).at(sx, sy)
	if n == nil {
		return
	}
	// Pull out of door: when a child preview tile sits at the cursor, that
	// is the drag source, not the door.
	if child := a.childTileAtScreen(p, r, n, sx, sy); child != nil {
		cp := doorPreviewFor(ps, n)
		cxF, cyF := cp.ChildCellAtScreen(sx, sy)
		tlX, tlY := cp.CellToScreen(float64(child.X), float64(child.Y))
		a.dragging.grabTile(child, cxF, cyF, tlX, tlY)
		a.dragging.srcGridID = n.ChildGridId
		a.dragging.srcCellSize = cp.CellPx
		a.dragging.carried = a.carryRows(n.ChildGridId, child)
		return
	}
	cx, cy := ps.ScreenToCell(sx, sy)
	tlX, tlY := ps.CellToScreen(float64(n.X), float64(n.Y))
	a.dragging.grabTile(n, cx, cy, tlX, tlY)
	a.dragging.carried = a.carryRows(a.dragging.srcGridID, n)
}

func (a *App) onMouseMove(this js.Value, args []js.Value) any {
	if !a.hearsPointer(args[0].Get("isTrusted").Bool()) {
		return nil
	}
	sx, sy := mouseXY(args[0], a.canvas)
	a.pointerAt(sx, sy, gesture.Report{Buttons: args[0].Get("buttons").Int(), Known: true}, "canvas")
	return nil
}

// pointerAt is a report of the pointer at (sx, sy) holding held from any
// surface that hears it, via names which: a gesture whose own button it
// reports up ends there, and any other moves there.
func (a *App) pointerAt(sx, sy float64, held gesture.Report, via string) {
	defer a.tellGesture()
	if !a.recover(gesture.RecoverReport(held, a.armed()), sx, sy, via) {
		a.moveTo(sx, sy)
	}
}

// recover finishes r, a release learned late from a report via names, and
// records it; false when r finishes nothing.
func (a *App) recover(r gesture.Recovery, sx, sy float64, via string) bool {
	if r == gesture.FinishNothing {
		return false
	}
	a.emit(traceevent.LateRelease(a.paneIDAt(sx, sy), a.armed().Held(), via))
	return a.finishRelease(r, sx, sy)
}

// tellGesture tells main whether a gesture is in flight, when that changed,
// so main reports every live view's pointer while one is: a view that hears
// the pointer is a surface its release can be learned on.
func (a *App) tellGesture() {
	in := a.armed().InFlight()
	if in == a.gestureTold {
		return
	}
	a.gestureTold = in
	a.bridgeVerb("setGesture", map[string]any{"inFlight": in}, nil, nil)
}

// moveTo moves every armed gesture, and the menu's hover, to (sx, sy), as
// the armed drag reads it (gesture.Held).
func (a *App) moveTo(sx, sy float64) {
	sx, sy = a.held(sx, sy)
	if a.leftResize != nil {
		a.onLeftResizeMove(sx, sy)
		return
	}
	if a.band != nil {
		a.moveBand(sx, sy)
		return
	}
	if a.stripScroll != nil {
		if mp, _, ok := a.menuPaneForPointer(); ok && a.menu.ScrollStrip(*a.stripScroll-sy, a.menuLayoutFor(mp)) {
			a.scheduleDraw(traceevent.WhyPointer)
		}
		*a.stripScroll = sy
		return
	}
	// A move over a live URL view's content box belongs to the page. An in-flight
	// drag parks every live view, so liveViewOwnsPoint answers false then.
	if a.rightDrag == nil && a.dragging == nil {
		if p, r, ok := a.paneAtScreen(sx, sy); ok && a.liveViewOwnsPoint(p, r, sx, sy) {
			// The live view owns its own cursor.
			a.canvas.Get("style").Set("cursor", "")
		} else {
			// The canvas owns this point: a resize cursor over a grabbable
			// split divider, whose band is far wider than the 1px line.
			a.canvas.Get("style").Set("cursor", a.dividerResizeCursor(sx, sy))
		}
	}
	// Right-button gestures take precedence over the left paths below.
	if a.rightDrag != nil {
		a.onRightMove(sx, sy)
		return
	}
	// Menu hover routes through the same resolver the press uses, because
	// the swatches are laid out for the menu's own pane.
	if a.menu.IsOpen() {
		hover := -1
		if mp, _, ok := a.menuPaneForPointer(); ok {
			hover = a.menuTileIndexAt(mp, sx, sy)
		}
		if a.menu.SetHover(hover) {
			a.scheduleDraw(traceevent.WhyPointer)
		}
	}
	if a.dragging == nil {
		return
	}
	d := a.dragging
	// A release moves here first (finishRelease); where the drag already is, it paints nothing.
	if d.started && sx == d.curScreenX && sy == d.curScreenY {
		return
	}
	// The one threshold, shared with the right-button copy drag.
	if !a.advanceDragGhost(d, sx, sy) {
		return
	}
	if d.pans() {
		// A pan drag only arms in grid mode, since a content descent swallows
		// the mousedown, so there is no text-scroll arm here.
		focused := a.tree.FindPane(d.originPaneID)
		if focused != nil {
			if v, ok := focused.Live(); ok {
				cellSize := cellPx * v.Zoom()
				focused.Steer(v.Cx()-(sx-d.curScreenX)/cellSize, v.Cy()-(sy-d.curScreenY)/cellSize, v.Zoom())
			}
		}
	} else if a.ghost != nil {
		// The same dragdrop.DecideDrop verdict onMouseUp commits, so a
		// previewed action cannot differ from the committed one.
		a.previewDrop(d, sx, sy)
	}
	d.curScreenX = sx
	d.curScreenY = sy
	a.scheduleDraw(traceevent.WhyPointer)
}

// advanceDragGhost starts an armed drag past the threshold and materializes
// its ghost, once, for both buttons. A move hides the original by row id,
// because a by-lineage hide would vanish every copy; a creating drag shows
// both, since what lands is new.
func (a *App) advanceDragGhost(d *dragState, sx, sy float64) bool {
	if d.started {
		return true
	}
	dxs := sx - d.startScreenX
	dys := sy - d.startScreenY
	if dxs*dxs+dys*dys < gesture.DragThreshold*gesture.DragThreshold {
		return false
	}
	d.started = true
	if d.pans() {
		return true
	}
	size := d.srcCellSize
	if size <= 0 {
		// A menu drag has no srcCellSize: the menu's lives in screen px,
		// not cells. A right-drag copy keeps the bare cellPx fallback.
		size = cellPx
		if src := a.tree.FindPane(d.originPaneID); src != nil && !d.intent.Creates() {
			if v, ok := src.Live(); ok {
				size = cellPx * v.Zoom()
			}
		}
	}
	a.ghost = &ghost{
		tile:              d.snapshotTile,
		carried:           d.carried,
		Formation:         anim.Formation{Flight: anim.Flight{X: d.originScreenX, Y: d.originScreenY}},
		displayedCellSize: size,
		targetCellSize:    size,
		copySwatch:        d.copySwatch,
	}
	if d.tileID != "" && !d.intent.Creates() {
		a.ghost.hidden = d.carry()
		a.ghost.hiddenPaneID = d.originPaneID
	}
	return true
}

func (a *App) onMouseUp(this js.Value, args []js.Value) any {
	sx, sy := mouseXY(args[0], a.canvas)
	a.emit(traceevent.Release(a.paneIDAt(sx, sy), args[0].Get("button").Int()))
	a.finishRelease(gesture.Release(args[0].Get("button").Int(), a.armed()), sx, sy)
	a.tellGesture()
	return nil
}

// heldDrag is the armed drag and the panes it was pressed in.
func (a *App) heldDrag() (gesture.Drag, []string) {
	switch rd, d := a.rightDrag, a.dragging; {
	case a.leftResize != nil:
		return gesture.DragDivider, nil
	case a.band != nil:
		return gesture.DragBand, []string{a.band.paneID}
	case a.stripScroll != nil:
		return gesture.DragStrip, nil
	case rd != nil:
		return [...]gesture.Drag{rightDragSwap: gesture.DragSwap, rightDragSplit: gesture.DragSplit,
			rightDragTileCenter: gesture.DragCarry, rightDragCarry: gesture.DragCarry,
			rightDragTileResize: gesture.DragTileResize}[rd.kind], []string{rd.originPaneID, rd.acrossPaneID}
	case d != nil && d.pans():
		return gesture.DragPan, nil
	case d != nil:
		return gesture.DragMove, nil
	}
	return gesture.DragNone, nil
}

// held is (sx, sy) as the armed drag reads it.
func (a *App) held(sx, sy float64) (float64, float64) {
	d, ids := a.heldDrag()
	return gesture.Held(d, a.layoutPanes(), ids, sx, sy)
}

// paneRect is the pane's laid-out rect, empty for one not laid out.
func (a *App) paneRect(paneID string) pane.Rect {
	return a.layoutPanes()[paneID]
}

// overDeleteButton takes the drag explicitly, because the commit path clears
// a.dragging before deciding what the drop means. Reading the field would say
// false at release, and the tile would land under the trashcan.
func (a *App) overDeleteButton(d *dragState, sx, sy float64) bool {
	if d == nil || !d.started || d.tileID == "" {
		return false
	}
	return a.pointInPlus(sx, sy)
}

// attemptDescentOrAscent routes a bare left-click, which only ever descends.
// It resolves the tile's facts and obeys gesture.DecideTileClick; inNewPane is
// gesture.SplitNav's ask. Which frame a descent pushes is the tile's declaration;
// see nav.go.
func (a *App) attemptDescentOrAscent(p *pane.Pane, r pane.Rect, sx, sy float64, inNewPane bool) bool {
	if p.ContentID() != "" {
		// Ascent lives on the middle button and the bar's crumb click.
		return false
	}
	hit := a.tileAtScreen(p, r, sx, sy)
	if hit == nil {
		return false
	}
	acceptsTiles, _ := a.gridAcceptsTiles(hit.GridId)
	href, onLink := a.renderedLinkAt(p, hit, sx, sy)
	switch gesture.DecideTileClick(gesture.ClickInput{
		Door:           rpc.IsDoorKind(hit.Kind),
		ContentDescent: rpc.IsContentDescentKind(hit.Kind),
		Workspace:      rpc.IsWorkspaceKind(hit.Kind),
		URL:            rpc.WebContent(hit),
		URLEmpty:       hit.UrlString == "",
		Page:           rpc.PageContent(hit),
		AcceptsTiles:   acceptsTiles,
		LeafLink:       rpc.LeafLink(hit),
		DeadLink:       a.deadLink(hit),
		SplitNav:       inNewPane,
		RenderedLink:   onLink,
	}) {
	case gesture.ClickConfigureURL:
		a.openConfigureURL(p, hit)
		return true
	case gesture.ClickNone:
		return false
	case gesture.ClickDescendSplit:
		target, _ := a.splitBelowForOpen(p)
		a.descend(target, hit)
		return true
	case gesture.ClickOpenRenderedLink:
		a.openLinkBelow(p.ID, href)
		return true
	}
	a.descend(p, hit)
	return true
}

// totalTransitionMs is the same for a descent and an ascent, so they feel
// symmetric. It is a var only for the e2e-only setTransitionMs testhook.
var totalTransitionMs = 350.0

// zoomDistFactor scales log-zoom distance to perceived px so animation time can
// be split between pan and zoom. A zoom by factor e is about 256 px.
const zoomDistFactor = 4.0

// A descent through a link tile, a namespace crossing, lives in descend
// (nav.go), on the same path a plain door takes.

// persistedGridView reads the framing the grid at (anchor, path) was left at
// from the row that owns it. It restores every ascent with no session state,
// where 0,0 at zoom 1 would be a framing the user never set.
func (a *App) persistedGridView(p *pane.Pane, anchor string, path []string) (rpc.Framing, bool) {
	size, ok := a.paneRect(p.ID).Size()
	if !ok {
		return rpc.Framing{}, false
	}
	if len(path) == 0 {
		return a.storedRootView(anchor, size)
	}
	g, found := a.c.Grid(a.gridIDForPathFrom(anchor, path[:len(path)-1]))
	if !found {
		return rpc.Framing{}, false
	}
	t, found := g.Tiles[path[len(path)-1]]
	if !found {
		return rpc.Framing{}, false
	}
	return zoomtrans.StoredView(zoomtrans.DoorOf(t), size, cellPx)
}

// storedRootView is the read side of persistFraming's root arm, the same 1x1
// synthetic door inverted, at pane size s. A root's framing rides its
// SourceInfo; false when it has none.
func (a *App) storedRootView(anchor string, s zoomtrans.Size) (rpc.Framing, bool) {
	pl, found := a.sourceByRoot(anchor)
	if !found {
		return rpc.Framing{}, false
	}
	w := zoomtrans.Door{W: 1, H: 1, View: rpc.ViewOf(pl.RootViewCx, pl.RootViewCy, pl.RootViewZoom)}
	if _, visited := w.View.Framing(); !visited {
		return rpc.Framing{}, false
	}
	return zoomtrans.StoredView(w, s, cellPx)
}

// splitBelowForOpen runs pane.SplitBelowForOpen, the one programmatic split,
// for the focused pane p. The shed ascent is unanimated: no ascent was asked.
// Nobody dragged this boundary, so the pane above recentres (see pane.StayPut).
func (a *App) splitBelowForOpen(p *pane.Pane) (target *pane.Pane, split bool) {
	target, split, shed := a.tree.SplitBelowForOpen(a.paneRect(p.ID))
	if split {
		a.emit(traceevent.PaneSplit(target.ID, p.ID))
	}
	if shed {
		a.ascend(target, 1, false)
	}
	return target, split
}

func mouseXY(ev js.Value, canvas js.Value) (float64, float64) {
	return canvasXY(ev.Get("clientX").Float(), ev.Get("clientY").Float(), canvas)
}

// canvasXY takes a client point to canvas coordinates.
func canvasXY(clientX, clientY float64, canvas js.Value) (float64, float64) {
	rect := canvas.Call("getBoundingClientRect")
	return clientX - rect.Get("left").Float(), clientY - rect.Get("top").Float()
}
