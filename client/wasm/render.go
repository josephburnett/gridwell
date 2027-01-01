//go:build js && wasm

package main

import (
	"cmp"
	"context"
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"math"
	"strconv"
	"sync/atomic"
	"syscall/js"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/anim"
	"github.com/josephburnett/gridwell/client/cache"
	"github.com/josephburnett/gridwell/client/cadence"
	"github.com/josephburnett/gridwell/client/clientsync"
	"github.com/josephburnett/gridwell/client/contentrow"
	"github.com/josephburnett/gridwell/client/door"
	"github.com/josephburnett/gridwell/client/dragdrop"
	"github.com/josephburnett/gridwell/client/errsurface"
	"github.com/josephburnett/gridwell/client/markdown"
	"github.com/josephburnett/gridwell/client/menu"
	"github.com/josephburnett/gridwell/client/nav"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/client/panebox"
	"github.com/josephburnett/gridwell/client/sight"
	"github.com/josephburnett/gridwell/client/textedit"
	"github.com/josephburnett/gridwell/client/theme"
	"github.com/josephburnett/gridwell/client/traceevent"
	"github.com/josephburnett/gridwell/client/wsbar"
	"github.com/josephburnett/gridwell/client/zoomtrans"
)

const (
	// paneBorderPx is load-bearing: the gap between two live-tile panes is the
	// only surface that can grab the divider, since a WebContentsView eats input.
	paneBorderPx = panebox.LiveViewInsetPx
	// tileBorderPx sits inside the tile rect, clear of the banner and neighbour.
	tileBorderPx = 2.0
)

// canvasStrs holds the canvas's repeated strings (fonts, colours, keywords) as
// JS values: a Go string handed to JS is copied and given a finalizer on
// every call, and a paint of many tiles makes thousands of them. Derived, and
// bounded by wholesale reset.
var canvasStrs = map[string]js.Value{}

func canvasStr(s string) js.Value {
	if v, ok := canvasStrs[s]; ok {
		return v
	}
	if len(canvasStrs) >= 512 {
		canvasStrs = map[string]js.Value{}
	}
	v := js.ValueOf(s)
	canvasStrs[s] = v
	return v
}

// withClip balances save/restore even for a paint that returns early.
func withClip(c js.Value, x, y, w, h float64, paint func()) {
	c.Call("save")
	c.Call("beginPath")
	c.Call("rect", x, y, w, h)
	c.Call("clip")
	paint()
	c.Call("restore")
}

func fillRectC(c js.Value, x, y, w, h float64, color string) {
	c.Set("fillStyle", canvasStr(color))
	c.Call("fillRect", x, y, w, h)
}

// labelOpts is the style drawLabel draws in; zero values are canvas defaults.
type labelOpts struct {
	font     string
	fill     string
	align    string
	baseline string
	maxW     float64
}

// drawLabel paints one label and leaves the canvas as it found it. Every
// fillText goes through here except drawMarkdownText.
func drawLabel(c js.Value, text string, x, y float64, o labelOpts) {
	c.Call("save")
	c.Set("font", canvasStr(o.font))
	c.Set("fillStyle", canvasStr(o.fill))
	c.Set("textAlign", canvasStr(cmp.Or(o.align, "start")))
	c.Set("textBaseline", canvasStr(cmp.Or(o.baseline, "alphabetic")))
	if o.maxW > 0 {
		c.Call("fillText", text, x, y, o.maxW)
	} else {
		c.Call("fillText", text, x, y)
	}
	c.Call("restore")
}

// strokeTileBorder keeps the outline inside (x, y, w, h).
func strokeTileBorder(c js.Value, x, y, w, h float64, color string, borderPx float64) {
	c.Set("strokeStyle", canvasStr(color))
	c.Set("lineWidth", borderPx)
	half := borderPx / 2
	c.Call("strokeRect", x+half, y+half, w-borderPx, h-borderPx)
}

// previewBorderPxFor keeps a child-grid preview's borders proportional.
func previewBorderPxFor(previewCell float64) float64 {
	const ref = cellPx // full-zoom parent-cell reference
	bp := tileBorderPx * previewCell / ref
	if bp > tileBorderPx {
		return tileBorderPx
	}
	if bp < 0.5 {
		return 0.5
	}
	return bp
}

func (a *App) drawFocusedTileOutline(c js.Value, x, y, w, h float64) {
	c.Set("strokeStyle", a.pal.FocusedTile)
	c.Set("lineWidth", 2.0)
	c.Call("strokeRect", x-1, y-1, w+2, h+2)
	c.Set("lineWidth", 1.0)
}

// strokeTileFrame is the coda every full-size tile renderer ends with.
func (a *App) strokeTileFrame(c js.Value, x, y, w, h float64, color string, dashed, selected bool) {
	if dashed {
		setTileDash(c)
	}
	strokeTileBorder(c, x, y, w, h, color, tileBorderPx)
	if dashed {
		clearTileDash(c)
	}
	if selected {
		a.drawFocusedTileOutline(c, x, y, w, h)
	}
}

// drawDeadLink paints over the tile already drawn: a dead link carries the
// news alone.
func (a *App) drawDeadLink(n *gridwellv1.Tile, x, y, w, h float64) {
	if !a.deadLink(n) {
		return
	}
	fillRectC(a.cctx, x, y, w, h, a.pal.DeadLinkVeil)
	a.strokeTileFrame(a.cctx, x, y, w, h, a.pal.DeadLink, true, false)
	a.drawTileBannerLabelIn(a.shownRow(n), x, y, w, h, a.pal.DeadLink)
}

// shownRow is the row n is drawn from (contentrow.Shown): a leaf link's
// target as held, read on a miss, and the link's own row until it lands. A
// dead link's read is latched, so nothing is asked for it.
func (a *App) shownRow(n *gridwellv1.Tile) *gridwellv1.Tile {
	if !rpc.LeafLink(n) {
		return n
	}
	id := n.LinkTargetId
	target, _ := nav.PaintRead(func() (*gridwellv1.Tile, bool) {
		t := a.c.Row(id)
		return t, t != nil
	}, func() { a.fetchLinkTarget(id) })
	return contentrow.Shown(n, target)
}

func (a *App) drawTraceOutline(c js.Value, x, y, w, h, alpha float64) {
	if alpha <= 0 {
		return
	}
	c.Call("save")
	c.Set("globalAlpha", alpha)
	c.Set("strokeStyle", a.pal.Trace)
	c.Set("lineWidth", 3.0)
	c.Call("strokeRect", x-2, y-2, w+4, h+4)
	c.Call("restore")
}

// plusButtonRadius comes from menu.Default(), so canvas and DOM agree.
var plusButtonRadius = menu.Default().PlusRadius

// primitiveKind identifies one built-in tile primitive. Order matters: it is
// the popover layout and the hit-test index.
type primitiveKind int

const (
	primDoor primitiveKind = iota
	primMarkdown
	primURL
	primShell
	// primWorkspace is a stored split-pane layout, created never-arranged.
	primWorkspace
	// primFile and primDirectory make a name on disk (menu.Offer.Disk).
	primFile
	primDirectory
)

// primitive is one row per built-in kind, so a kind cannot be half-added.
type primitive struct {
	kind  primitiveKind
	name  string
	ghost *gridwellv1.Tile
	// glyph is drawn in the colour of the ghost's family (pane.TileFamily).
	glyph func(c js.Value, x, y, w, h float64, color string)
	// create fires into gridID, the drop target's grid, never re-derived here.
	create func(a *App, gridID string, cellX, cellY int64)
	// click is what a bare click on the swatch does. A column, not an arm per
	// kind, so no kind falls through to the canvas behind the popover.
	click func(a *App, p *pane.Pane)
	// disk is a swatch that makes a file or a directory, offered only where
	// menu.Offer.Disk is.
	disk bool
}

// onDisk is the ghost id of a name not yet made on disk: the key form of no
// path, so pane.TileFamily draws the swatch and its ghost as a file.
var onDisk = rpc.KeyTileID("")

// primitives is the menu layout order. It fills in init, because the rows
// close over App methods.
var primitives []primitive

func init() {
	primitives = []primitive{
		{
			kind: primDoor, name: "door",
			ghost:  &gridwellv1.Tile{Kind: rpc.KindDoor, W: 1, H: 1},
			glyph:  drawDoorGlyph,
			create: createAt("CreateDoor", rpc.KindDoor),
		},
		{
			kind: primMarkdown, name: "markdown",
			ghost:  &gridwellv1.Tile{Kind: rpc.KindText, W: 1, H: 1},
			glyph:  drawDocumentGlyph,
			create: func(a *App, gid string, cellX, cellY int64) { a.createTextAtCell(gid, []byte{}, cellX, cellY) },
		},
		{
			kind: primURL, name: "url",
			ghost:  &gridwellv1.Tile{Kind: rpc.KindURL, W: 1, H: 1},
			glyph:  drawGlobeGlyph,
			create: createAt("CreateURL", rpc.KindURL),
			click:  func(a *App, p *pane.Pane) { a.visitURLFromMenu(p) },
		},
		{
			kind: primShell, name: "shell",
			ghost:  &gridwellv1.Tile{Kind: rpc.KindShell, W: 1, H: 1, AltText: "shell"},
			glyph:  drawShellGlyph,
			create: createAt("CreateShell", rpc.KindShell),
			click:  func(a *App, p *pane.Pane) { a.visitShellFromMenu(p) },
		},
		{
			kind: primWorkspace, name: "workspace",
			ghost:  &gridwellv1.Tile{Kind: rpc.KindWorkspace, W: 1, H: 1, AltText: "workspace"},
			glyph:  drawWorkspaceGlyph,
			create: createAt("CreateWorkspace", rpc.KindWorkspace),
		},
		{
			kind: primFile, name: "file", disk: true,
			ghost:  &gridwellv1.Tile{Kind: rpc.KindText, Id: onDisk, W: 1, H: 1},
			glyph:  drawDocumentGlyph,
			create: createOnDisk("CreateFile", "new file", rpc.KindText),
		},
		{
			kind: primDirectory, name: "directory", disk: true,
			ghost:  &gridwellv1.Tile{Kind: rpc.KindDoor, Id: onDisk, W: 1, H: 1},
			glyph:  drawFolderGlyph,
			create: createOnDisk("CreateDirectory", "new directory", rpc.KindDoor),
		},
	}
}

func primitiveFor(k primitiveKind) (primitive, bool) {
	for _, pr := range primitives {
		if pr.kind == k {
			return pr, true
		}
	}
	return primitive{}, false
}

// menuItem is a strip item, the copy swatch, a template or a configured
// source, or a built-in primitive. A strip item is asked for before the
// primitive, whose zero value is a kind.
type menuItem struct {
	// copySwatch is the strip's first item, dragged onto a tile to copy it
	// into the templates grid.
	copySwatch bool
	// template is a row of the templates grid.
	template  *gridwellv1.Tile
	isSwatch  bool
	source    *gridwellv1.SourceInfo // when isSwatch (for a grid's swatch, its pseudo-row)
	primitive primitiveKind          // when no other field is set
	grid      *gridwellv1.SourceGrid
}

// inStrip is an item of the strip, above the primitives.
func (it menuItem) inStrip() bool { return it.copySwatch || it.template != nil || it.isSwatch }

// menuItems returns pane p's declared grids in display order. Every
// consumer reads this one list, so a swatch not shown cannot be clicked.
func (a *App) menuItems(p *pane.Pane) []menuItem {
	items, _ := a.menuView(p)
	return items
}

// menuView returns the items and the section decision; see menu.Show.
func (a *App) menuView(p *pane.Pane) ([]menuItem, menu.Shown) {
	templates, sources, primitives := a.menuGroups(p)
	show := menu.Show(menu.Section{
		Templates:  len(templates),
		Swatches:   len(sources),
		Primitives: len(primitives),
		Expanded:   a.menu.StripOpen(),
	})
	if !show.Strip {
		templates, sources = nil, nil
	}
	return append(append(templates, sources...), primitives...), show
}

// menuGroups is unfiltered by the fold, so menu.Show counts what the
// node declares. The templates are this node's on every menu, a far node's
// included: a copy into them crosses the connection as any copy does.
func (a *App) menuGroups(p *pane.Pane) (templates, sources, prims []menuItem) {
	if a.templates != "" {
		templates = append(templates, menuItem{copySwatch: true})
		if g, ok := a.c.Grid(a.templates); ok {
			for _, t := range menu.Templates(g.Drawn()) {
				templates = append(templates, menuItem{template: t})
			}
		}
	}
	// The menu belongs to the pane's node; "", local or uncached, is the handshake.
	ctx := a.menuCtx(p)
	// menu.Doors owns the composition. Every swatch is a pseudo-source, so
	// every downstream flow is one path.
	sw := menu.Doors(ctx.sources)
	items := make([]menuItem, 0, len(sw))
	for _, s := range sw {
		items = append(items, menuItem{isSwatch: true, source: s.Row, grid: s.Grid})
	}
	prims = make([]menuItem, 0, len(primitives))
	offer := a.offerOn(a.gridIDForPane(p))
	offer.ShellsDisabled = ctx.shellsDisabled
	if offer.Primitives() {
		for _, pr := range primitives {
			if pr.kind == primShell && !offer.Shell() || pr.disk && !offer.Disk() {
				continue
			}
			prims = append(prims, menuItem{primitive: pr.kind})
		}
	}
	return templates, items, prims
}

// offerOn is what grid gid declares to the + menu; the shells policy is
// the context node's, which the caller adds.
func (a *App) offerOn(gid string) menu.Offer {
	g, _ := a.gridMeta(gid)
	return menu.Offer{AcceptsTiles: g.GetAcceptsTiles(), Directory: rpc.IsFilesID(gid), AcceptsFiles: g.GetAcceptsFiles()}
}

// menuSections counts the strip's sections in the item list, in order:
// the templates, then the swatches.
func menuSections(items []menuItem) []int {
	var templates, swatches int
	for _, it := range items {
		switch {
		case it.copySwatch || it.template != nil:
			templates++
		case it.isSwatch:
			swatches++
		}
	}
	return []int{templates, swatches}
}

const ghostSizeLerpAlpha = 0.20

func (a *App) paintFrame() {
	focused := ""
	if p := a.tree.FocusedPane(); p != nil {
		focused = p.ID
	}
	a.menu.SyncFocus(focused)
	a.fetch.bodies.Begin()
	defer func() { a.readBodies(a.fetch.bodies.End()) }()
	if a.ghost != nil {
		ds := a.ghost.displayedCellSize
		ts := a.ghost.targetCellSize
		if ts > 0 && math.Abs(ts-ds) > 0.5 {
			a.ghost.displayedCellSize = ds + (ts-ds)*ghostSizeLerpAlpha
			a.scheduleDraw(traceevent.WhyGhost)
		} else if ts > 0 {
			a.ghost.displayedCellSize = ts
		}
		df := a.ghost.displayedFragmentation
		tf := a.ghost.targetFragmentation
		if math.Abs(tf-df) > 0.01 {
			a.ghost.displayedFragmentation = df + (tf-df)*ghostSizeLerpAlpha
			a.scheduleDraw(traceevent.WhyGhost)
		} else {
			a.ghost.displayedFragmentation = tf
		}
	}

	fillRectC(a.cctx, 0, 0, a.width, a.height, a.pal.Bg)
	a.see(func(e *e2e) { e.ghostPainted = e.ghostPainted[:0] })
	a.sight.Begin(a.width, a.height)
	defer a.sight.End()

	a.adoptPendingViews()
	clear(a.views.previewDraws)
	rects := a.layoutPanes()
	for paneID, r := range rects {
		p := a.tree.FindPane(paneID)
		if p == nil {
			continue
		}
		a.drawPane(p, r)
	}

	if _, ok := rects[a.menu.PaneID()]; ok {
		a.drawMenu(a.tree.FindPane(a.menu.PaneID()))
	}

	if a.rightDrag != nil {
		a.drawRightDragPreview()
	}
	if a.leftResize != nil {
		a.drawLeftResizePreview(a.leftResize)
	}

	// Native views park off-screen during a canvas gesture.
	a.syncTextOverlayPosition()
	a.refreshRenderedOverlay()
	a.refreshFileView()
	a.syncShellOverlayPosition()
	a.syncKeyPad()
	a.syncURLViews()
	a.applyKeyboard(false)
	a.recordState()
	a.tellGesture()
	a.syncMirrors(rects)
	a.syncFresh()
	a.syncView(rects)
	a.drawBottomBar()
	a.drawNotices()
	// Inside a workspace tile, a teal line wraps the window in a reserved gutter.
	if a.ws.Depth() > 0 {
		h := a.paneAreaH()
		a.cctx.Set("strokeStyle", a.pal.WorkspaceBorder)
		a.cctx.Set("lineWidth", wsOutlinePx)
		a.cctx.Call("strokeRect", wsOutlinePx/2, wsOutlinePx/2,
			a.width-wsOutlinePx, h-wsOutlinePx)
		a.cctx.Set("lineWidth", 1.0)
	}
	// The first-descent capture: the workspace tile's preview growing into the outline.
	if e := a.overlays.wsExpand; e != nil {
		t := (nowMs() - e.startMs) / totalTransitionMs
		if t > 1 {
			t = 1
		}
		k := anim.EaseOutCubic(t)
		lerp := func(from, to float64) float64 { return from + (to-from)*k }
		h := a.paneAreaH()
		a.cctx.Set("strokeStyle", a.pal.WorkspaceBorder)
		a.cctx.Set("lineWidth", lerp(tileBorderPx, wsOutlinePx))
		a.cctx.Call("strokeRect",
			lerp(e.x, wsOutlinePx/2), lerp(e.y, wsOutlinePx/2),
			lerp(e.w, a.width-wsOutlinePx), lerp(e.h, h-wsOutlinePx))
		a.cctx.Set("lineWidth", 1.0)
	}
	a.drawGhost()

	// Both persisters derive from the live tree, armed by a fingerprint of what
	// each would write: a draw is not a change, and a live tile repaints on the
	// mirror's cadence.
	a.scheduleWorkspaceSave(pane.LayoutFingerprint(a.tree))
	a.scheduleFramingSave(pane.FramingFingerprint(a.tree))
	if a.views.renderedPrev.EndPaint() {
		a.scheduleDraw(traceevent.WhyRaster)
	}
}

// layoutPanes reserves the notice row, shared with input hit-testing.
func (a *App) layoutPanes() map[string]pane.Rect {
	return pane.Layout(a.tree, a.rootLayoutRect())
}

// wsOutlinePx is the workspace tile outline's width and the gutter panes inset by.
const wsOutlinePx = 3.0

// paneAreaH is the pane tree's height and the bar band's top edge.
func (a *App) paneAreaH() float64 {
	h, _ := wsbar.Band(a.height, errsurface.NoticesHeight(a.errs.Len()))
	return h
}

// rootLayoutRect is one owner: pane.ResizeThrough must see the layout's rect.
func (a *App) rootLayoutRect() pane.Rect {
	r := pane.Rect{X: 0, Y: 0, W: a.width, H: a.paneAreaH()}
	if a.ws.Depth() > 0 {
		r.X += wsOutlinePx
		r.Y += wsOutlinePx
		r.W -= 2 * wsOutlinePx
		r.H -= 2 * wsOutlinePx
	}
	return r
}

// drawNotices takes its geometry from errsurface, shared with the hit test.
func (a *App) drawNotices() {
	notices := a.errs.Notices()
	noticesH := errsurface.NoticesHeight(len(notices))
	if noticesH == 0 {
		return
	}
	top := a.height - noticesH
	for _, row := range errsurface.Rows(notices, top) {
		bg, fg := a.pal.ErrNoticeBg, a.pal.ErrNoticeText
		if row.Notice.Severity == errsurface.Info {
			bg, fg = a.pal.InfoNoticeBg, a.pal.InfoNoticeText
		}
		fillRectC(a.cctx, 0, row.Y, a.width, errsurface.RowH, bg)
		label := errsurface.Label(row.Notice)
		if row.OverflowCount > 0 {
			label += "  (+" + strconv.Itoa(row.OverflowCount) + " more)"
		}
		opts := labelOpts{font: "12px system-ui, sans-serif", fill: fg, baseline: "middle"}
		// The button inverts the row's shades, so it needs no colour of its own.
		bx, by, bw, bh, button := errsurface.ButtonRect(row, a.width)
		if button {
			opts.maxW = bx - 20
		}
		drawLabel(a.cctx, label, 12, row.Y+errsurface.RowH/2, opts)
		seen := sight.Notice{Text: label, Info: row.Notice.Severity == errsurface.Info, Rect: sight.Rect{Y: row.Y, W: a.width, H: errsurface.RowH}}
		if button {
			seen.Button = &sight.Button{Label: errsurface.ButtonLabel(row.Notice.Action), Rect: sight.Rect{X: bx, Y: by, W: bw, H: bh}}
		}
		a.sight.Notice(seen)
		if button {
			fillRectC(a.cctx, bx, by, bw, bh, fg)
			drawLabel(a.cctx, errsurface.ButtonLabel(row.Notice.Action), bx+bw/2, by+bh/2, labelOpts{
				font: "12px system-ui, sans-serif", fill: bg, align: "center", baseline: "middle",
			})
		}
	}
}

// drawPane draws the chrome even when the grid has not loaded, so a stale
// descent path is visible and recoverable.
func (a *App) drawPane(p *pane.Pane, r pane.Rect) {
	gid := a.gridIDForPane(p)
	g, gridOK := a.c.Grid(gid)

	const inset = paneBorderPx
	pscreen, shown := p.Screen(r)
	seen := sight.Pane{ID: p.ID, Rect: sight.Rect(r), Focused: p.ID == a.tree.Focus, Anchor: p.Anchor(),
		Path: p.Path(), Grid: gid, Content: p.ContentID(), Mode: p.TextMode}
	if shown && p.ContentID() == "" {
		x0, y0 := pscreen.CellToScreen(0, 0)
		seen.Cells = &sight.Cells{X: x0, Y: y0, Size: pscreen.Cell()}
	}
	a.sight.Pane(seen)
	withClip(a.cctx, r.X+inset, r.Y+inset, r.W-2*inset, r.H-2*inset, func() {
		// A pane with no view has no cells to draw.
		if !shown {
			fillRectC(a.cctx, r.X, r.Y, r.W, r.H, a.pal.Bg)
			return
		}

		// Grid lines render whether or not the grid loaded; a focused text tile has
		// none.
		if p.ContentID() != "" {
			fillRectC(a.cctx, r.X, r.Y, r.W, r.H, a.pal.Bg)
		} else {
			a.drawGridLines(a.pal.GridLineInterior, pscreen, r)
		}

		if !gridOK && gid != "" && p.ContentID() == "" {
			a.drawGridNotice(r, gid)
		}
		if gridOK {
			cellSize := pscreen.Cell()
			selected := a.selectedFor(p.ID)
			// In a content descent, render in the inner box that matches the textarea.
			if p.ContentID() != "" {
				// descendedTile, not g.Tiles, so an ephemeral url visit renders too.
				if file, ok := a.descendedTile(p); ok {
					switch {
					case rpc.TextDocument(file):
						ix, iy, iw, ih := textInnerBox(r)
						fillRectC(a.cctx, ix, iy, iw, ih, a.pal.FileInnerBg)
						a.drawMarkdownInPane(p, file, ix, iy, iw, ih)
					case rpc.WebContent(file):
						ix, iy, iw, ih := paneContentBox(r)
						a.drawURLTileInPane(file, ix, iy, iw, ih)
					case rpc.DescentOf(file) == rpc.DescentShell:
						ix, iy, iw, ih := paneContentBox(r)
						a.drawShellTileInPane(p, file, ix, iy, iw, ih)
					default:
						ix, iy, iw, ih := textInnerBox(r)
						fillRectC(a.cctx, ix, iy, iw, ih, a.pal.FileInnerBg)
					}
				}
			} else {
				picked := map[string]bool{}
				for _, id := range a.selectionShown(p) {
					picked[id] = true
				}
				var painted []string
				for _, n := range g.Drawn() {
					if dragdrop.HiddenMatch(a.ghostHidden(), a.ghostHiddenPane(), p.ID, n.Id) {
						continue
					}
					if !pscreen.Shows(float64(n.X), float64(n.Y), float64(n.W), float64(n.H)) {
						continue
					}
					left, top := pscreen.CellToScreen(float64(n.X), float64(n.Y))
					w := float64(n.W) * cellSize
					h := float64(n.H) * cellSize
					nn := n
					dashed := isLinkTile(nn)
					a.drawNodeWithPreview(nn, left, top, w, h, cellSize, n.Id == selected, pane.TileFamily(nn), dashed, p.ID)
					a.drawSourceHealthTint(nn, left, top, w, h)
					a.drawDeadLink(nn, left, top, w, h)
					a.sight.Tile(p.ID, sight.Tile{ID: n.Id, Kind: nn.Kind, Name: a.shownRow(nn).GetAltText(),
						X: n.X, Y: n.Y, Rect: sight.Rect{X: left, Y: top, W: w, H: h}, Family: sight.FamilyWord(pane.TileFamily(nn)),
						Selected: picked[n.Id], Focused: n.Id == selected, Link: dashed, Dead: a.deadLink(nn)})
					if picked[n.Id] {
						a.drawSelectionBorder(a.cctx, left, top, w, h)
						painted = append(painted, n.Id)
					}
				}
				a.see(func(e *e2e) { e.selectionPainted[p.ID] = painted })
				a.drawBand(pscreen, p)
				// The fading outline on the tile this pane most recently ascended out of.
				if tr, ok := a.traces[p.ID]; ok {
					if n, ok := g.Tiles[tr.tileID]; ok {
						left, top := pscreen.CellToScreen(float64(n.X), float64(n.Y))
						a.drawTraceOutline(a.cctx, left, top,
							float64(n.W)*cellSize, float64(n.H)*cellSize,
							anim.FadeAlpha(nowMs(), tr.startMs, cadence.TraceFadeMs))
					}
				}
				a.drawEdgeIndicators(g.Tiles, pscreen, r)
				if a.ghost != nil && a.ghost.outlinePane == p.ID {
					if n, ok := g.Tiles[a.ghost.outlineTile]; ok {
						left, top := pscreen.CellToScreen(float64(n.X), float64(n.Y))
						a.drawFocusedTileOutline(a.cctx, left, top, float64(n.W)*cellSize, float64(n.H)*cellSize)
					}
				}
			}
		}
	})

	// Border on top, hued by what the pane descended into, saturated on focus.
	focused := p.ID == a.tree.Focus
	border := a.paneBorderColorFor(p, focused)
	strokeTileBorder(a.cctx, r.X, r.Y, r.W, r.H, border, paneBorderPx)
	if a.ghost != nil && a.ghost.outlinePane == p.ID && a.ghost.outlineTile == p.ContentID() && p.ContentID() != "" {
		a.drawFocusedTileOutline(a.cctx, r.X+2, r.Y+2, r.W-4, r.H-4)
	}

	// The per-mode circle button lives in the bar; see drawBarSlot.
}

func (a *App) drawCircleButtonChrome(cx, cy float64) {
	_, button := a.barTheme()
	a.cctx.Set("fillStyle", button)
	a.cctx.Call("beginPath")
	a.cctx.Call("arc", cx, cy, plusButtonRadius, 0, 2*math.Pi)
	a.cctx.Call("fill")
	a.cctx.Set("strokeStyle", a.pal.CircleRim)
	a.cctx.Set("lineWidth", 1.0)
	a.cctx.Call("stroke")
}

// drawURLBackGlyph runs history.back() on the descended Chromium tab.
func drawURLBackGlyph(c js.Value, cx, cy float64, band string) {
	beginSlotGlyph(c, band)
	c.Call("beginPath")
	c.Call("moveTo", cx+6, cy)
	c.Call("lineTo", cx-6, cy)
	c.Call("moveTo", cx-2, cy-5)
	c.Call("lineTo", cx-6, cy)
	c.Call("lineTo", cx-2, cy+5)
	c.Call("stroke")
	endGlyph(c)
}

// drawFreezeGlyph freezes a live shell descent; once frozen the same circle
// carries the reconnect arrow.
func drawFreezeGlyph(c js.Value, cx, cy float64, band string) {
	beginSlotGlyph(c, band)
	c.Call("beginPath")
	const r = 7.0
	for _, d := range [][2]float64{{0, r}, {r * 0.87, r * 0.5}, {r * 0.87, -r * 0.5}} {
		c.Call("moveTo", cx-d[0], cy-d[1])
		c.Call("lineTo", cx+d[0], cy+d[1])
	}
	c.Call("stroke")
	endGlyph(c)
}

// drawKeyboardGlyph is the key pad's button: a keyboard, two keys and the
// space bar.
func drawKeyboardGlyph(c js.Value, cx, cy float64, band string) {
	beginSlotGlyph(c, band)
	c.Set("lineWidth", 1.5)
	c.Call("strokeRect", cx-8.5, cy-5.5, 17.0, 11.0)
	for _, r := range [][3]float64{{-5, -2.5, 2}, {-1, -2.5, 2}, {3, -2.5, 2}, {-4, 1.5, 8}} {
		fillRectC(c, cx+r[0], cy+r[1], r[2], 2, band)
	}
	endGlyph(c)
}

// drawURLOpenTabGlyph replaces refresh where caps.LiveURL is false: it opens
// the address in a browser tab and the tile stays frozen.
func drawURLOpenTabGlyph(c js.Value, cx, cy float64, band string) {
	c.Set("strokeStyle", band)
	c.Set("lineWidth", 2.0)
	c.Set("lineCap", "round")
	c.Call("strokeRect", cx-7, cy-1, 8.0, 8.0)
	c.Call("beginPath")
	c.Call("moveTo", cx+0, cy+0)
	c.Call("lineTo", cx+7, cy-7)
	c.Call("moveTo", cx+2, cy-7)
	c.Call("lineTo", cx+7, cy-7)
	c.Call("lineTo", cx+7, cy-2)
	c.Call("stroke")
	c.Set("lineWidth", 1.0)
	c.Set("lineCap", "butt")
}

// drawGridLines fades out when cells are tiny, so zoom-out paints no wash.
func (a *App) drawGridLines(color string, ps dragdrop.Pane, r pane.Rect) {
	cellSize := ps.Cell()
	originX, originY := ps.CellToScreen(0, 0)
	drawGridLinesIn(a.cctx, color, r.X, r.Y, r.W, r.H, cellSize, originX, originY)
}

// drawGridLinesIn spaces lines at cellSize with cell (0, 0) at (originX,
// originY). Under 4px cells it draws nothing.
func drawGridLinesIn(c js.Value, color string, clipX, clipY, clipW, clipH, cellSize, originX, originY float64) {
	if cellSize < 4 {
		return
	}
	alpha := (cellSize - 4) / 20
	if alpha > 0.7 {
		alpha = 0.7
	}
	if alpha < 0.05 {
		return
	}
	c.Set("strokeStyle", color)
	c.Set("lineWidth", 1.0)
	c.Set("globalAlpha", alpha)

	kStartX := int64(math.Ceil((clipX - originX) / cellSize))
	kEndX := int64(math.Floor((clipX + clipW - originX) / cellSize))
	kStartY := int64(math.Ceil((clipY - originY) / cellSize))
	kEndY := int64(math.Floor((clipY + clipH - originY) / cellSize))

	c.Call("beginPath")
	for k := kStartX; k <= kEndX; k++ {
		sx := originX + float64(k)*cellSize
		c.Call("moveTo", math.Floor(sx)+0.5, clipY)
		c.Call("lineTo", math.Floor(sx)+0.5, clipY+clipH)
	}
	for k := kStartY; k <= kEndY; k++ {
		sy := originY + float64(k)*cellSize
		c.Call("moveTo", clipX, math.Floor(sy)+0.5)
		c.Call("lineTo", clipX+clipW, math.Floor(sy)+0.5)
	}
	c.Call("stroke")
	c.Set("globalAlpha", 1.0)
}

// drawNodeWithPreview previews a door's child grid at the child's cell scale,
// so the descent zoom crosses no discontinuity.
// fam is the tile's pane.TileFamily, asked once where the tile is met.
func (a *App) drawNodeWithPreview(n *gridwellv1.Tile, x, y, w, h, parentCellSize float64, selected bool, fam theme.Family, dashed bool, paintPaneID string) {
	n = a.shownRow(n)
	if rpc.LeafLink(n) {
		a.see(func(e *e2e) {
			_, picture := a.views.urlPreview.Get(rpc.ContentID(n), n.PreviewBlobId)
			e.drawnAs[n.Id] = map[string]any{"name": n.AltText, "mode": n.TextMode, "scrollY": float64(n.TextY),
				"zoom": n.ContentZoom, "readOnly": a.tileReadOnly(n), "frozen": n.UrlFrozen, "picture": picture,
				"outside": fam == theme.FamilyDirectory}
		})
	}
	k := rpc.KindOf(n.Kind)
	switch {
	case k.Content == rpc.ContentBody:
		if d := a.drawMarkdownNode(n, x, y, w, h, selected, fam, dashed); d != nil && paintPaneID != "" {
			a.views.previewDraws[previewDrawKey(paintPaneID, n.Id)] = *d
		}
		a.drawTileBannerLabel(n, x, y, w, h, fam)
		return
	case k.Live == rpc.DescentURL:
		a.drawURLTile(n, x, y, w, h, selected, fam, dashed)
		a.drawTileBannerLabel(n, x, y, w, h, fam)
		return
	case k.Live == rpc.DescentShell:
		a.drawShellTile(n, x, y, w, h, selected, fam, dashed)
		a.drawTileBannerLabel(n, x, y, w, h, fam)
		return
	case k.Content == rpc.ContentLayout:
		a.drawWorkspacePreview(n, x, y, w, h, selected, fam, dashed)
		return
	case k.Descends != rpc.DescendGrid:
		a.drawNode(a.cctx, n, x, y, w, h, selected, fam, tileBorderPx, dashed)
		return
	}
	// One level: drawChildPreview paints its children through the flat drawNode.
	child, haveChild := nav.PaintRead(func() (*cache.Grid, bool) { return a.c.Grid(n.ChildGridId) }, func() {
		if writable, _ := a.gridWritable(n.GridId); door.PreviewAsked(n, writable) {
			a.fetchGridFor(n.ChildGridId, true)
		}
	})
	fillRectC(a.cctx, x, y, w, h, a.pal.Bg)

	// previewCell is parentCell times the door's intrinsic ratio, so the path
	// swap at Overtake_now is continuous.
	wl := zoomtrans.DoorOf(n)
	previewCell := parentCellSize * wl.Ratio()
	showPreview := haveChild && previewCell >= 0.5

	if rpc.IsDoorToOtherNamespace(n) && !showPreview {
		a.drawSourceGlyph(a.sourceGlyph(n.ChildGridId), x, y, w, h, a.pal.Family(fam).Line)
	} else {
		withClip(a.cctx, x, y, w, h, func() {
			// Aligned so the child point the door's framing centers on lands at the
			// door's center, where the descent viewport puts it.
			viewCenterX, viewCenterY := wl.Center()
			doorCenterX := x + w/2
			doorCenterY := y + h/2
			originX := doorCenterX - viewCenterX*previewCell
			originY := doorCenterY - viewCenterY*previewCell
			drawGridLinesIn(a.cctx, a.pal.GridLineInterior, x, y, w, h, previewCell, originX, originY)

			if showPreview {
				var hide dragdrop.Carry
				if a.ghost != nil && a.ghost.hiddenPaneID == paintPaneID {
					hide = a.ghost.hidden
				}
				a.drawChildPreview(child, viewCenterX, viewCenterY,
					doorCenterX, doorCenterY, previewCell, x, y, w, h, hide)
			}
		})
	}

	// The dash means a link.
	a.strokeTileFrame(a.cctx, x, y, w, h, a.pal.Family(fam).Line, dashed, selected)
	a.drawTileBannerLabel(n, x, y, w, h, fam)
}

// tileReadOnly is textedit.ReadOnly over the row whose content n presents and
// that row's cached grid. Until a link's target is read, or while it is held
// off its grid, the link's own grid answers beside the target's read_only,
// and the node refuses a write the target does not take.
func (a *App) tileReadOnly(n *gridwellv1.Tile) bool {
	row := a.presentedRow(n)
	writable, known := a.gridWritable(row.GridId)
	if !known {
		writable, _ = a.gridWritable(n.GridId)
	}
	return textedit.ReadOnly(row, writable)
}

// presentedRow is the row whose content facts n presents, its picture
// included, and whose framing a pane in it writes, its scroll, mode and
// content zoom: a leaf link's target once read, n itself until then.
func (a *App) presentedRow(n *gridwellv1.Tile) *gridwellv1.Tile {
	if row, s := a.askContentRow(n); s == contentrow.Ready {
		return row
	}
	return n
}

// isLinkTile reports a link: trashing one unlinks it. Link is the
// one signal; a uuid comparison would miss a same-source link door.
func isLinkTile(n *gridwellv1.Tile) bool {
	return n.Link
}

func setTileDash(c js.Value)   { c.Call("setLineDash", jsArray(5, 3)) }
func clearTileDash(c js.Value) { c.Call("setLineDash", jsArray()) }

const bannerFontFamily = `ui-sans-serif, system-ui, -apple-system, sans-serif`

// drawTileBannerLabel letters the name in the family's line, so label and
// frame read as one.
func (a *App) drawTileBannerLabel(n *gridwellv1.Tile, x, y, w, h float64, fam theme.Family) {
	a.drawTileBannerLabelIn(n, x, y, w, h, a.pal.Family(fam).Line)
}

// drawTileBannerLabelIn takes the text color, so a dead link's grey label
// shares the one banner geometry.
func (a *App) drawTileBannerLabelIn(n *gridwellv1.Tile, x, y, w, h float64, textColor string) {
	text := n.GetAltText()
	if text == "" {
		return
	}
	ix := x + tileBorderPx
	iy := y + tileBorderPx
	iw := w - 2*tileBorderPx
	ih := h - 2*tileBorderPx
	if iw <= 0 || ih <= 0 {
		return
	}
	fontPx, bannerH, shown := markdown.BannerGeom(h, ih)
	if !shown {
		return
	}
	withClip(a.cctx, ix, iy, iw, ih, func() {
		fillRectC(a.cctx, ix, iy, iw, bannerH, a.pal.SourceLabelBg)
		drawLabel(a.cctx, text, ix+4, iy+bannerH/2, labelOpts{
			font: fontSpec(fontPx, bannerFontFamily, true), fill: textColor, baseline: "middle",
		})
	})
}

// fetchTileContent asks for a body, never doubling an in-flight fetch, or a
// stale reply could land after a fresher one, nor asking for bytes this
// client's own write is about to file.
func (a *App) fetchTileContent(tileID string) {
	if !namesRow(tileID) || a.c.Writing(tileID) {
		return
	}
	// A leaf link in an undeclared namespace is not asked; see fetchGrid.
	if a.deadNamespace(tileID) {
		return
	}
	ctx, done, ok := a.fetch.contents.Ask(tileID)
	if !ok {
		return
	}
	a.readBodies(a.fetch.bodies.Add(bodyAsk{id: tileID, ctx: ctx, done: done}))
}

// bodyAsk is one claimed body read, held until the paint that asked ends.
type bodyAsk struct {
	id   string
	ctx  context.Context
	done func() bool
}

// readBodies reads the bodies a paint asked for as one list read
// (inflight.Batch). Each id lands as a read of it alone would, an id whose
// claim was cancelled lands as abandoned, and the list asks one redraw. The
// list is cancelled once every claim in it is done or cancelled.
func (a *App) readBodies(asks []bodyAsk) {
	if len(asks) == 0 {
		return
	}
	go func() {
		ctx, cancel := a.fetch.contents.Context()
		defer cancel()
		ids := make([]string, len(asks))
		byID := make(map[string]bodyAsk, len(asks))
		asked := make(map[string]cache.RowBasis, len(asks))
		var left atomic.Int32
		left.Store(int32(len(asks)))
		for i, ask := range asks {
			ids[i], byID[ask.id], asked[ask.id] = ask.id, ask, a.c.AskContent(ask.id)
			context.AfterFunc(ask.ctx, func() {
				if left.Add(-1) == 0 {
					cancel()
				}
			})
		}
		landed := false
		a.cl.ReadContents(ctx, ids, func(id string, data []byte, _ string, basis rpc.ContentBasis, err error) {
			ask := byID[id]
			err = cmp.Or(ask.ctx.Err(), err)
			a.emit(traceevent.BodyRead(id, err))
			landed = a.landBody(id, data, basis, asked[id], err) == nil || landed
			ask.done()
		})
		if landed {
			a.refreshFileOverlay()
			a.scheduleDraw(traceevent.WhyContent)
		}
	}()
}

// loadTileContent reads one body alone, for a caller waiting on it. It
// returns the error as well as surfacing it, because that caller has a
// continuation.
func (a *App) loadTileContent(ctx context.Context, tileID string, then func()) error {
	asked := a.c.AskContent(tileID)
	data, _, basis, err := a.cl.ReadContent(ctx, tileID)
	if err := a.landBody(tileID, data, basis, asked, err); err != nil {
		return err
	}
	a.refreshFileOverlay()
	then()
	return nil
}

// landBody is the one landing of a body read, alone or in a list: the
// failure latches and surfaces as clientsync.ReactRead says, the bytes go to
// the cache.
func (a *App) landBody(tileID string, data []byte, basis rpc.ContentBasis, asked cache.RowBasis, err error) error {
	o := clientsync.Of(err)
	a.fetch.contents.Settle(tileID, clientsync.ReactRead(o))
	if err != nil {
		a.surfaceReadError("ReadContent", err)
		return err
	}
	a.c.PutFetchedContent(tileID, data, basis, asked)
	return nil
}

// tileBody reads through ReadContent, keyed by ContentID, so a leaf link
// renders the one shared copy of its target's bytes.
func (a *App) tileBody(n *gridwellv1.Tile) ([]byte, bool) {
	id := rpc.ContentID(n)
	return nav.PaintRead(func() ([]byte, bool) { return a.c.TileContent(id) }, func() { a.fetchTileContent(id) })
}

// bodyHeld is cache.Body for the body n presents, a leaf link's target's.
func (a *App) bodyHeld(n *gridwellv1.Tile) cache.Held {
	return a.c.Body(rpc.ContentID(n), rpc.LeafLink(n) && a.deadLink(n))
}

// darkMarkPx is the most the dark mark spans, so a pane shows it at the size
// a tile does rather than across the screen.
const darkMarkPx = 96.0

// drawDarkMark draws the dark mark centred in a box filled bg, over pane p's
// content tile, or with p nil on the tile tileID, and records it there.
func (a *App) drawDarkMark(p *pane.Pane, tileID string, x, y, w, h float64, bg string) {
	s := min(w, h, darkMarkPx)
	drawDarkGlyph(a.cctx, x+(w-s)/2, y+(h-s)/2, s, s, a.pal.Muted, bg)
	key := tileID
	if p != nil {
		key = "pane:" + p.ID
		a.sight.Dark(p.ID, "")
	} else {
		a.sight.Dark("", tileID)
	}
	a.see(func(e *e2e) { e.paintedText[key] = darkMarkPainted })
}

// darkMarkPainted is what the e2e hook says a box holding the dark mark
// painted.
const darkMarkPainted = "dark mark"

// drawChildPreview paints the cached child grid at previewCell px. Child
// doors render flat: the one-level rule.
func (a *App) drawChildPreview(child *cache.Grid,
	centerCellX, centerCellY, centerScreenX, centerScreenY, previewCell float64,
	clipX, clipY, clipW, clipH float64,
	hidden dragdrop.Carry,
) {
	c := a.cctx
	borderPx := previewBorderPxFor(previewCell)
	for _, n := range child.Drawn() {
		if hidden.Has(n.Id) {
			continue
		}
		nodeScreenX := centerScreenX + (float64(n.X)-centerCellX)*previewCell
		nodeScreenY := centerScreenY + (float64(n.Y)-centerCellY)*previewCell
		nodeScreenW := float64(n.W) * previewCell
		nodeScreenH := float64(n.H) * previewCell
		if nodeScreenX+nodeScreenW < clipX || nodeScreenY+nodeScreenH < clipY ||
			nodeScreenX > clipX+clipW || nodeScreenY > clipY+clipH {
			continue
		}
		// url and shell children skip their JPEGs, so a door's interior reads uniformly.
		switch door.ChildPaintOf(min(nodeScreenW, nodeScreenH)) {
		case door.ChildFill:
			fillRectC(c, nodeScreenX, nodeScreenY, nodeScreenW, nodeScreenH, a.pal.Family(pane.TileFamily(n)).Fill)
		case door.ChildFramed:
			a.drawNode(c, n, nodeScreenX, nodeScreenY, nodeScreenW, nodeScreenH, false, pane.TileFamily(n), borderPx, false)
		}
	}
}

// drawNode is the flat renderer, for nested previews and non-door tiles.
func (a *App) drawNode(c js.Value, n *gridwellv1.Tile, x, y, w, h float64, selected bool, fam theme.Family, borderPx float64, dashed bool) {
	if dashed {
		setTileDash(c)
		defer clearTileDash(c)
	}
	fc := a.pal.Family(fam)
	fillRectC(c, x, y, w, h, fc.Fill)
	strokeTileBorder(c, x, y, w, h, fc.Line, borderPx)
	if selected {
		a.drawFocusedTileOutline(c, x, y, w, h)
	}
}

// drawGhost paints the drag's ghost once, over every pane and the bar,
// because it follows the cursor wherever it goes; every live surface is
// parked while it does (pane.ParkSurface).
func (a *App) drawGhost() {
	gh := a.ghost
	if gh == nil {
		return
	}
	c := carryOf(gh.carried)
	for i := range max(len(gh.carried), 1) {
		n, dx, dy := gh.tile, int64(0), int64(0)
		if i > 0 {
			n = gh.carried[i]
			dx, dy = c.Offset(i)
		}
		x, y, cell := gh.X+float64(dx)*gh.displayedCellSize, gh.Y+float64(dy)*gh.displayedCellSize, gh.displayedCellSize
		if b, back := gh.Returning(i); back {
			x, y, cell = b.X, b.Y, b.Cell
		}
		a.drawGhostTile(n, x, y, cell, gh.displayedFragmentation)
	}
}

// drawGhostTile is drawNodeWithPreview at near-zero fragmentation; over a
// black hole it cross-fades into a trashcan. n is drawn at its own size in
// cells of parentCellSize.
func (a *App) drawGhostTile(n *gridwellv1.Tile, x, y, parentCellSize float64, frag float64) {
	w, h := float64(n.W)*parentCellSize, float64(n.H)*parentCellSize
	a.see(func(e *e2e) {
		e.ghostPainted = append(e.ghostPainted, map[string]any{"id": n.Id, "x": x, "y": y, "w": w, "h": h})
	})
	fam := pane.TileFamily(n)
	// Dashed means this is, or becomes, a link: it shows mid-drag which
	// right-button mode is armed.
	dashed := isLinkTile(n) || (a.ghost != nil && a.ghost.link)
	if frag < 0.02 {
		if a.ghost != nil && a.ghost.copySwatch {
			a.drawCopySwatch(x, y, w, h)
		} else {
			a.drawNodeWithPreview(n, x, y, w, h, parentCellSize, false, fam, dashed, "")
		}
		if a.ghost != nil {
			if a.ghost.forbidden {
				a.drawGhostNoEntryBadge(a.cctx, x+w/2, y+h/2, min(w, h))
				if a.ghost.why != "" {
					drawLabel(a.cctx, a.ghost.why, x+w/2, y+h+4, labelOpts{font: barFont, fill: a.pal.NoEntryStroke,
						align: "center", baseline: "top"})
				}
			} else if a.ghost.link {
				a.drawGhostLinkBadge(a.cctx, x+w/2, y+h/2, min(w, h))
			}
		}
		return
	}
	if frag > 1 {
		frag = 1
	}
	if frag < 0.98 {
		a.cctx.Set("globalAlpha", 1.0-frag)
		a.drawNodeWithPreview(n, x, y, w, h, parentCellSize, false, fam, dashed, "")
		a.cctx.Set("globalAlpha", 1.0)
	}
	a.cctx.Set("globalAlpha", frag)
	a.drawTrashcanIcon(a.cctx, x, y, w, h)
	a.cctx.Set("globalAlpha", 1.0)
}

// paneBorderColorFor is the pane's family's line, faded when it has no focus.
func (a *App) paneBorderColorFor(p *pane.Pane, focused bool) string {
	c := a.pal.Family(pane.FamilyOf(a.borderInputFor(p, focused)))
	if focused {
		return c.Line
	}
	return c.LineFaded
}

// borderInputFor is shared with the bottom bar, so frame and band agree.
func (a *App) borderInputFor(p *pane.Pane, focused bool) pane.BorderInput {
	in := pane.BorderInput{
		HasTextFocus: p.ContentID() != "",
		DescentDepth: len(p.Path()),
		Focused:      focused,
		URLLive:      a.urlViewFor(p.ID) != nil,
	}
	if p.ContentID() != "" {
		// descendedTile, so an ephemeral descent resolves too, gray because ascent
		// deletes it.
		if tile, ok := a.descendedTile(p); ok {
			in.Tile = tile
			in.Ephemeral = a.certainlyEphemeral(p, tile)
		}
	} else {
		in.Ephemeral = a.enteredVisit(p) != nil
	}
	if g, ok := a.c.Grid(a.gridIDForPane(p)); ok && g.Directory() {
		in.InDirectory = true
	}
	return in
}

// drawEdgeIndicators marks every tile outside the viewport on the ray from
// the viewport center.
func (a *App) drawEdgeIndicators(nodes map[string]*gridwellv1.Tile, ps dragdrop.Pane, r pane.Rect) {
	cellSize := ps.Cell()
	const inset = 12.0
	innerL := r.X + inset
	innerR := r.X + r.W - inset
	innerT := r.Y + inset
	innerB := r.Y + r.H - inset
	cx := r.X + r.W/2
	cy := r.Y + r.H/2

	a.cctx.Set("fillStyle", a.pal.EdgeDot)
	for _, n := range nodes {
		sx, sy := ps.CellToScreen(float64(n.X), float64(n.Y))
		w := float64(n.W) * cellSize
		h := float64(n.H) * cellSize
		if sx+w > r.X && sx < r.X+r.W && sy+h > r.Y && sy < r.Y+r.H {
			continue
		}
		nx := sx + w/2
		ny := sy + h/2
		dx := nx - cx
		dy := ny - cy
		if dx == 0 && dy == 0 {
			continue
		}
		tMax := math.MaxFloat64
		if dx > 0 {
			tMax = math.Min(tMax, (innerR-cx)/dx)
		} else if dx < 0 {
			tMax = math.Min(tMax, (innerL-cx)/dx)
		}
		if dy > 0 {
			tMax = math.Min(tMax, (innerB-cy)/dy)
		} else if dy < 0 {
			tMax = math.Min(tMax, (innerT-cy)/dy)
		}
		if tMax <= 0 || math.IsInf(tMax, 0) {
			continue
		}
		mx := cx + tMax*dx
		my := cy + tMax*dy
		ang := math.Atan2(dy, dx)
		drawTriangle(a.cctx, mx, my, ang, 6)
	}
}

// drawTriangle is every arrowhead in the renderer; size is center to tip.
func drawTriangle(c js.Value, cx, cy, angle, size float64) {
	tipX := cx + math.Cos(angle)*size
	tipY := cy + math.Sin(angle)*size
	leftX := cx + math.Cos(angle+2.5)*size
	leftY := cy + math.Sin(angle+2.5)*size
	rightX := cx + math.Cos(angle-2.5)*size
	rightY := cy + math.Sin(angle-2.5)*size
	c.Call("beginPath")
	c.Call("moveTo", tipX, tipY)
	c.Call("lineTo", leftX, leftY)
	c.Call("lineTo", rightX, rightY)
	c.Call("closePath")
	c.Call("fill")
}

// drawGridNotice paints a status line in a pane whose grid is not cached;
// pane.GridNotice words it. A far grid falls back to the id; see
// client/scratch.
func (a *App) drawGridNotice(r pane.Rect, gid string) {
	if r.W < 80 || r.H < 40 {
		return
	}
	name := gid
	if l := door.RowLabel(gid, a.allSources()); l != "" {
		name = l
	}
	label := pane.GridNotice(name, a.fetch.grids.Failed(gid))
	drawLabel(a.cctx, label, r.X+r.W/2, r.Y+r.H/2, labelOpts{
		font: "13px system-ui, sans-serif", fill: a.pal.Muted,
		align: "center", baseline: "middle", maxW: r.W - 16,
	})
}
