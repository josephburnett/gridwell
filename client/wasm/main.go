//go:build js && wasm

// Package main is the WASM entry point for the Gridwell client: glue over
// syscall/js. Every decision belongs in a pure, tested client/* package.
package main

import (
	"context"
	"fmt"
	"runtime"
	"strconv"
	"syscall/js"
	"time"

	"connectrpc.com/connect"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/api/tracewire"
	"github.com/josephburnett/gridwell/client/anim"
	"github.com/josephburnett/gridwell/client/cache"
	"github.com/josephburnett/gridwell/client/cadence"
	"github.com/josephburnett/gridwell/client/caps"
	"github.com/josephburnett/gridwell/client/clientsync"
	"github.com/josephburnett/gridwell/client/debounce"
	"github.com/josephburnett/gridwell/client/dragdrop"
	"github.com/josephburnett/gridwell/client/errsurface"
	"github.com/josephburnett/gridwell/client/events"
	"github.com/josephburnett/gridwell/client/inflight"
	"github.com/josephburnett/gridwell/client/menu"
	"github.com/josephburnett/gridwell/client/nav"
	"github.com/josephburnett/gridwell/client/nodebuild"
	"github.com/josephburnett/gridwell/client/outbox"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/client/panepreview"
	"github.com/josephburnett/gridwell/client/preview"
	"github.com/josephburnett/gridwell/client/rasterprev"
	"github.com/josephburnett/gridwell/client/retry"
	"github.com/josephburnett/gridwell/client/shellstream"
	"github.com/josephburnett/gridwell/client/shellws"
	"github.com/josephburnett/gridwell/client/sight"
	"github.com/josephburnett/gridwell/client/sourcehealth"
	"github.com/josephburnett/gridwell/client/subscription"
	"github.com/josephburnett/gridwell/client/textedit"
	"github.com/josephburnett/gridwell/client/theme"
	"github.com/josephburnett/gridwell/client/touchgest"
	"github.com/josephburnett/gridwell/client/trace"
	"github.com/josephburnett/gridwell/client/traceevent"
	"github.com/josephburnett/gridwell/client/transition"
	"github.com/josephburnett/gridwell/client/urlview"
	"github.com/josephburnett/gridwell/client/wsbar"
)

const (
	cellPx = pane.CellPx
	// zoomMin is the grid zoom floor for every gesture and client: cells at 2px,
	// below the line where drawGridLinesIn stops painting.
	zoomMin    = 0.03125
	zoomMax    = 8.0
	zoomFactor = 1.1

	// doorZoomRatio* clamp the hover-wheel door zoom in intrinsic-ratio units;
	// the min keeps the preview above the renderer's 0.5px floor.
	doorZoomRatioMin = 1.0 / 64.0
	doorZoomRatioMax = 1.0

	// textFixedScale renders text at one scale, so grid zoom reveals more lines
	// instead of magnifying the type.
	textFixedScale = 1.0
)

// app is package-level so JS callbacks reach it without closures.
var app *App

type App struct {
	doc, win js.Value
	canvas   js.Value
	cctx     js.Value // 2d context

	cl *rpc.Client

	// sources is the Handshake's menu-row list, in config order.
	sources []*gridwellv1.SourceInfo

	// home is the qualified grid id "/" means; every "empty anchor" reader
	// resolves through it.
	home string
	// templates is home's templates grid, the strip's tiles; boot-time.
	templates string

	tree *pane.Tree
	c    *cache.Cache

	persist persistState

	width, height float64

	dragging *dragState

	// locals is the per-pane session-local state; a.forgetPane removes an entry.
	locals map[string]*paneLocal

	// menu is the single owner of the + menu's open state, pane and hover; never
	// assign its fields directly. It survives a descent on Frame.MenuOpen.
	menu menu.State

	// errs is the single owner of user-visible failure notices; every failure
	// reports through a.reportErr or a.resolveErr.
	errs *errsurface.Surface

	// tr is this client's trace ring and flush the loop that posts it.
	tr *trace.Client
	// totals is what the page did since boot, for its stats record.
	totals traceevent.Totals
	flush  *trace.Flusher

	views viewCaches

	// ws is the window's level stack: which workspace tile the user is inside and
	// what outer tree each descent restores. a.tree displays its top.
	ws pane.Levels

	// caps is derived once at boot; nothing else asks the bridge for a decision.
	caps caps.Caps

	// pal is the colors every paint reads and themeName is which palette that
	// is. a.setTheme is the one writer: it restyles the DOM and redraws, so no
	// surface can be left wearing the palette before it.
	pal       theme.Palette
	themeName theme.Theme

	// origin is the serving origin and contentToken the /content/ API's path
	// capability; a served page's address is derived at use, never persisted.
	origin       string
	contentToken string

	// unloading switches framing writes to sendBeacon; see unload.go.
	unloading bool
	// beacons counts the beacons sent, for the unload record.
	beacons int

	// gate names this page's build on every call and hears the API refuse
	// it; buildVerdict is the verdict last acted on (build.go).
	gate         *nodebuild.Gate
	buildVerdict *nodebuild.Verdict

	// touch is made with the App, as the first draw makes elements a finger
	// reaches (installOverlayTouch); touchDownTarget is where synthetic MouseDowns
	// route; fingerPress marks a press a finger made. All owned by touch.go.
	touch           *touchgest.Machine
	touchTimerCb    js.Func
	touchDownTarget js.Value
	fingerPress     bool

	fetch fetchState

	// ghost renders a dragged tile at sub-cell screen precision.
	ghost *ghost

	// trans holds at most one zoom animation per pane. One displaced or cleared
	// lands on its destination, so a descent is never voided after animating.
	trans *transition.Set

	// nav is every descent and ascent decision, as data. nav.go gathers the
	// world it plans against; nav_exec.go runs the effects it returns.
	nav *nav.Machine

	rightDrag *rightDragState
	// viewRight is the last right press over a live url view, which arms a
	// drag only once the view says it became one; see onViewPress.
	viewRight *viewPress

	// leftResize clamps to the pane minimum; the release decides a close.
	leftResize *leftResizeState

	// band is a shift + left-drag sweep in flight; see selection.go.
	band *bandState
	// stripScroll is the pointer's last y while a press drags the + menu's
	// strip (gesture.Armed.StripScroll), nil otherwise.
	stripScroll *float64
	// gestureTold is whether main was last told a gesture is in flight; see
	// tellGesture.
	gestureTold bool

	// shellAlive caches the ShellTmuxAlive probe by tmux (missing: unknown);
	// shellAliveProbing single-flights it.
	shellAlive        map[string]bool
	shellAliveProbing map[string][]func(alive bool)

	shells *shellstream.Registry

	// mirrors is what each mirror was last told; see syncMirrors.
	mirrors mirrorState
	// fresh is what another screen needs of this one's live tiles; see
	// syncFresh.
	fresh freshState

	// subscription is what the node was told this client shows; see syncView.
	subscription     subscription.Tracker
	subscriptionKick chan struct{}

	// traces holds the per-pane ascent-trace highlight, session-ephemeral.
	traces map[string]traceState

	overlays overlayState
	kb       keyboardState

	urlGens urlview.Gens

	// writes counts dispatched mutations that have not settled.
	writes inflight.Writes

	e2e *e2e
	// sight is what the last paint drew, which an agent's look reads.
	sight sight.Recorder
	// hold is this screen's control state as the node last told it.
	hold sight.Hold
	// actQueue is the acting commands waiting, acting the one in flight, and
	// agentPress marks an event the page dispatches for it (agent.go).
	actQueue     chan *gridwellv1.Command
	acting       *actRun
	actCancelled string
	agentPress   bool

	// backstop is the outbox re-post cadence, retry.Backstop until the e2e
	// lowers it to bound one.
	backstop *retry.Interval
}

// overlayState holds the DOM singletons layered over the canvas, created
// lazily and reused for the life of the page.
type overlayState struct {
	// textTextarea shows only over a focused pane in TextMode "text".
	textTextarea         js.Value
	textTextareaInputCb  js.Func
	textTextareaScrollCb js.Func

	// rename is the open inline rename input, nil when none is.
	rename *renameInput

	// renderedReady mirrors textareaReady for rendered mode; lastRenderedKey
	// caches the render, so scrolling never re-renders.
	renderedView js.Value
	// renderedStyle is the overlay's scoped stylesheet element, kept so a
	// theme switch rewrites it in place rather than stacking a second sheet.
	renderedStyle   js.Value
	renderedReady   bool
	lastRenderedKey string
	// renderedGutter is the px the overlay's scrollbar keeps, measured once.
	renderedGutter float64

	// choiceMenu is the DOM popover the circle's right-click opens on a host
	// with no native menu; choiceMenuCbs are its listener removers.
	choiceMenu    js.Value
	choiceMenuCbs []func()

	// keyPad is the open key pad, nil when none is.
	keyPad *keyPad

	wsExpand *wsExpandState

	// fileView is the file information view and its "i" button.
	fileView *fileView

	urlModalOpen bool

	// lastTextareaTileID is what the textarea is bound to: the same tile on a
	// refresh preserves typing, a different one is re-seeded.
	lastTextareaTileID string

	// textareaReady says the textarea holds the focused tile's content, so the
	// canvas paints through the loading race.
	textareaReady bool
}

// viewCaches holds derived views, never facts: every one is recomputable, so
// the group may be dropped wholesale without losing anything the user made.
type viewCaches struct {
	urlPreview *preview.Cache

	wrapCache map[string][]string

	// renderedPrev caches rasterized rendered-mode previews by version and
	// width, made by rasterizer.
	renderedPrev *rasterprev.Cache
	rasterizer   *svgRasterizer

	// renderedHTML is every rendered view's HTML, the overlay's and each raster's.
	renderedHTML *textedit.RenderedHTML

	// previewDraws is what the last paint drew of each rendered preview on a
	// pane's grid, by previewDrawKey.
	previewDraws map[string]previewDraw

	// paneLayouts memoizes the decode, keyed by cache.BodyGen.
	paneLayouts *panepreview.Layouts

	// menuCtxs is keyed by the grid-stamped node_ns; "" is a.sources, a.caps.
	menuCtxs map[string]*menuContext
}

func newViewCaches(onPreviewDecodeErr, onRasterErr func(tileID string), onLayoutErr func(tileID string, err error)) viewCaches {
	ras := &svgRasterizer{}
	rasters := rasterprev.NewCache(ras, onRasterErr)
	perf := js.Global().Get("performance")
	rasters.SetBuildBudget(func() float64 { return perf.Call("now").Float() }, rasterBuildMs)
	return viewCaches{
		rasterizer:   ras,
		urlPreview:   preview.NewCache(preview.NewJSDecoder(), onPreviewDecodeErr),
		wrapCache:    map[string][]string{},
		renderedPrev: rasters,
		renderedHTML: textedit.NewRenderedHTML(hljsHighlight, xhtmlOf),
		previewDraws: map[string]previewDraw{},
		paneLayouts:  panepreview.NewLayouts(onLayoutErr),
		menuCtxs:     map[string]*menuContext{},
	}
}

// fetchState owns whether a read is outstanding or has failed. A claim kept
// elsewhere is how a swallowed request holds a key for the life of the page.
type fetchState struct {
	// grids, tiles, contents, previews and menus are the reads every draw fires
	// on a miss; inflight.Reads owns why each failure latches and what clears it.
	grids    *inflight.Reads
	tiles    *inflight.Reads
	contents *inflight.Reads
	previews *inflight.Reads
	menus    *inflight.Reads
	// bodies holds the content reads a paint asks for until it ends.
	bodies *inflight.Batch[bodyAsk]
}

func newFetchState() fetchState {
	return fetchState{
		grids:    inflight.NewReads(),
		tiles:    inflight.NewReads(),
		contents: inflight.NewReads(),
		previews: inflight.NewReads(),
		menus:    inflight.NewReads(),
		bodies:   &inflight.Batch[bodyAsk]{},
	}
}

// oneShotsLive says no js.Func outlives its call: the stats record and the
// e2e hook read it.
var oneShotsLive int

// oneShot hands the host a callback it calls once. An unreleased js.Func
// stays in syscall/js's funcs map for the life of the page.
func oneShot(fn func()) js.Func {
	app.see(func(e *e2e) { e.oneShotsArmed++ })
	oneShotsLive++
	var cb js.Func
	cb = js.FuncOf(func(js.Value, []js.Value) any {
		oneShotsLive--
		cb.Release()
		fn()
		return nil
	})
	return cb
}

// listen adds a DOM listener and returns the remover, which also releases the
// js.Func: a surface opened and closed repeatedly must not leak one per open.
func listen(target js.Value, event string, fn func(js.Value)) func() {
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		ev := js.Undefined()
		if len(args) > 0 {
			ev = args[0]
		}
		fn(ev)
		return nil
	})
	target.Call("addEventListener", event, cb)
	return func() {
		target.Call("removeEventListener", event, cb)
		cb.Release()
	}
}

// setTimeoutMs is the shim's debounce.Schedule. A debounce coalesces, so at
// most one is alive per settle window.
func setTimeoutMs(ms int, fire func()) {
	js.Global().Call("setTimeout", oneShot(fire), ms)
}

// persistState executes the navigation machine's Flush* effects.
type persistState struct {
	sched scheduler

	// contentSaves chains content writes per key instead of racing them: see
	// outbox.SaveQueue.
	contentSaves *outbox.SaveQueue

	// doorWheelPending batches a scroll burst into one SetFraming per tile.
	doorWheelPending map[string]doorWheelDrift

	// out records unacknowledged writes in order; retryKick and unload drain it.
	out *outbox.Outbox
}

// newPersistState takes the App because a debounce holds its body from
// construction; see client/debounce.
func newPersistState(a *App) persistState {
	return persistState{
		sched:            newScheduler(a),
		contentSaves:     outbox.NewSaveQueue(),
		doorWheelPending: map[string]doorWheelDrift{},
		out:              outbox.New(),
	}
}

type scheduler struct {
	drawAsks traceevent.DrawAsks

	wsSave *debounce.Debounce

	urlUpdate *debounce.Debounce

	framingSave *debounce.Debounce

	textSave *debounce.Debounce

	// urlAddress posts a live page's landed address once it rests, through the
	// content sweep.
	urlAddress *debounce.Debounce

	errExpire *debounce.Debounce

	healthResync *events.Resyncs
}

// newScheduler binds every settle timer before the App can draw: draw() arms
// two of them, and a timer bound later would never fire. Modes come from
// client/cadence.
func newScheduler(a *App) scheduler {
	return scheduler{
		wsSave:       debounce.New(setTimeoutMs, nowMs, cadence.WorkspaceSaveMode, func() { a.flushWorkspaceSave(nil) }),
		urlUpdate:    debounce.New(setTimeoutMs, nowMs, cadence.URLUpdateMode, a.writeURLNow),
		framingSave:  debounce.New(setTimeoutMs, nowMs, cadence.FramingSaveMode, a.flushFramingSave),
		textSave:     debounce.New(setTimeoutMs, nowMs, cadence.TextSaveMode, a.flushDirtyText),
		urlAddress:   debounce.New(setTimeoutMs, nowMs, cadence.URLAddressMode, a.flushDirtyText),
		healthResync: events.NewResyncs(setTimeoutMs, nowMs, func(source string) { a.retryKick(true, source) }),
		// A notice's own deadline, and a throttle: a settle would push the window
		// out on every new notice.
		errExpire: debounce.New(setTimeoutMs, nowMs, debounce.Throttle, func() {
			if gone := a.errs.Expire(time.Now()); len(gone) > 0 {
				for _, source := range gone {
					a.emit(traceevent.NoticeClear(source, traceevent.ClearExpire))
				}
				a.scheduleDraw(traceevent.WhyNotice) // notice row shrank; panes reclaim the height on redraw
			}
			a.scheduleErrExpiry()
		}),
	}
}

// doorWheelDrift is one door's not-yet-persisted hover-wheel view. The flush
// never re-reads the cache row, which a refetch would have replaced.
type doorWheelDrift struct {
	gridID  string
	cx, cy  float64
	ratio   float64
	version int64
}

// paneLocal is the single owner of one pane's session-local state.
type paneLocal struct {
	pane.SessionState
	urlView   *urlView
	shellConn *shellStreamConn
	// shellDropped is the descent whose shell stream dropped, which rejoins
	// when the node's event stream opens (rejoinShells).
	shellDropped string
}

func (a *App) shellConnFor(paneID string) *shellStreamConn {
	if pl, ok := a.localIf(paneID); ok {
		return pl.shellConn
	}
	return nil
}

func (a *App) urlViewFor(paneID string) *urlView {
	if pl, ok := a.localIf(paneID); ok {
		return pl.urlView
	}
	return nil
}

// local materializes an entry; a read that must not uses localIf.
func (a *App) local(paneID string) *paneLocal {
	pl := a.locals[paneID]
	if pl == nil {
		pl = &paneLocal{SessionState: pane.NewSessionState()}
		a.locals[paneID] = pl
	}
	return pl
}

func (a *App) localIf(paneID string) (*paneLocal, bool) {
	pl, ok := a.locals[paneID]
	return pl, ok
}

// forgetPane is the single cleanup point on pane drop.
func (a *App) forgetPane(paneID string) {
	a.closeURLStream(paneID, true, traceevent.CapturePaneGone)
	a.closeShellStream(paneID, true, traceevent.CapturePaneGone)
	delete(a.locals, paneID)
	// Level-scoped pane ids recur across descents, so every pane-keyed map
	// clears here.
	delete(a.traces, paneID)
	// A dropped pane is the one case a transition is cancelled, not landed: no
	// pane is left to install a place on.
	a.trans.Drop(paneID)
	// The drop means no landing will ever retire its continuations.
	a.nav.Forget(paneID)
}

// selectedFor never materializes state.
func (a *App) selectedFor(paneID string) string {
	if pl, ok := a.localIf(paneID); ok {
		return pl.Selected
	}
	return ""
}

func (a *App) clearSelected(paneID string) {
	if pl, ok := a.localIf(paneID); ok {
		pl.Selected = ""
	}
}

// The transition's shape lives in client/transition; zoomtrans calibrates it.

// traceState is one armed ascent-trace highlight, held per pane in App.traces.
type traceState struct {
	tileID  string
	startMs float64
}

// ghost is a transient floating render of the carried tiles over the window;
// its Formation is their screen position and landing, and each one's flight
// home when its write is refused. displayedCellSize lerps toward
// targetCellSize each frame.
type ghost struct {
	anim.Formation
	tile              *gridwellv1.Tile
	displayedCellSize float64
	targetCellSize    float64

	// carried is every row the drag carries, tile first, each drawn at its
	// offset from it (dragdrop.Carry.Offset).
	carried []*gridwellv1.Tile

	// hidden and hiddenPaneID hide a move's source tiles while the ghost
	// stands in; the hide outlasts a.dragging.
	hidden       dragdrop.Carry
	hiddenPaneID string

	displayedFragmentation float64
	targetFragmentation    float64

	// forbidden is set over a drop target the server would reject, and mouseup
	// then snaps back with no RPC.
	forbidden bool

	// link is set while a drag hovers where it links (dragdrop.DecideDrop): the drop
	// links and the source stays.
	link bool

	// copySwatch draws the ghost as the + menu's copy swatch.
	copySwatch bool

	// why is a refused paste's reason, drawn under the no-entry badge.
	why string
	// outlinePane and outlineTile are the tile the drop acts on, outlined (a
	// shell a paste lands in, a tile the copy swatch copies): its tile on the
	// pane's grid, or the pane itself when it is descended into it.
	outlinePane, outlineTile string
}

// dragState tracks an in-progress drag; started is false until the cursor
// leaves gesture.DragThreshold.
type dragState struct {
	// menuNS is the node whose menu offered the item: primitives create there.
	menuNS       string
	originPaneID string
	// splitNav is gesture.SplitNav at left-press: a bare click descends in a new split.
	splitNav bool
	// device is App.pressDevice at the press (dragdrop.DropInput.Device).
	device       dragdrop.Device
	tileID       string
	cellOffsetX  float64
	cellOffsetY  float64
	startScreenX float64
	startScreenY float64
	curScreenX   float64
	curScreenY   float64
	started      bool
	// intent is fixed by the press. A creating drag commits only through the
	// right-button release.
	intent dragdrop.Intent
	// snapshotTile is never nil: a press that grabbed no tile carries an empty row.
	snapshotTile *gridwellv1.Tile
	// carried is every row the drag acts on as the press saw it, snapshotTile
	// first: its grid's selection when that holds it (App.carryRows).
	carried       []*gridwellv1.Tile
	originScreenX float64
	originScreenY float64

	// item is a menu drag's grabbed entry: a primitive to create or a source
	// to link as a door to another namespace, which fromMenu marks, or a
	// template, a tile drag. menuPress is any press on a menu item, whose
	// bare release is the item's click (clickMenuItem).
	fromMenu  bool
	menuPress bool
	item      menuItem
	// copySwatch is a drag of the copy swatch, whose drop copies the tile
	// under it into the templates grid.
	copySwatch bool
	// crumb is the bar's crumb the drag was armed from, and crumbBare the
	// crumb's click a release with no drag is (startCrumbDrag).
	crumb     *pane.NavCrumb
	crumbBare wsbar.Action

	// The source grid, set at mousedown, for when source and dest differ in a pane.
	srcGridID   string
	srcCellSize float64

	// The origin pane's viewport at the press, which a cancelled pan restores.
	pressView rpc.View
}

// at starts d at the press point, with the cursor there.
func (d *dragState) at(sx, sy float64) *dragState {
	d.startScreenX, d.startScreenY, d.curScreenX, d.curScreenY = sx, sy, sx, sy
	return d
}

func main() {
	origin := js.Global().Get("location").Get("origin").String()
	// Before the App: the rpc client's interceptor records into it. The ring
	// stamps the session the client names itself by, so a dump joins this
	// page's records to the view the node files under it.
	session := rpc.NewSession()
	tr := trace.New(trace.DefaultCapacity, session)
	gate := nodebuild.New(tracewire.BuildCommit(), func(node string) { app.otherBuild(node) })
	app = &App{
		doc:               js.Global().Get("document"),
		win:               js.Global().Get("window"),
		origin:            origin,
		cl:                rpc.NewDefaultClient(origin, session, connect.WithInterceptors(trace.Interceptor(tr, time.Now), gate.Interceptor())),
		gate:              gate,
		c:                 cache.New(),
		subscriptionKick:  make(chan struct{}, 1),
		locals:            map[string]*paneLocal{},
		menu:              menu.New(),
		touch:             touchgest.New(),
		errs:              errsurface.New(),
		tr:                tr,
		caps:              caps.Derive(bridgeCaps(), coarsePointer(), false),
		fetch:             newFetchState(),
		shellAlive:        map[string]bool{},
		shellAliveProbing: map[string][]func(bool){},
		traces:            map[string]traceState{},
		e2e:               newE2E(),
		backstop:          retry.NewInterval(retry.Backstop),
	}
	// Before anything can draw: the settle timers close over the App.
	app.persist = newPersistState(app)
	// The interceptor has been recording into the ring since it was built;
	// from here the flush loop posts it.
	app.flush = trace.NewFlusher(tr, time.Now, setTimeoutMs, app.postTraceBatch)
	app.emit(traceevent.Boot(gate.Build(), runtime.Version(),
		jsString(js.Global().Get("navigator").Get("userAgent")), startup()))
	app.views = newViewCaches(app.previewDecodeFailed, app.renderedRasterFailed, app.paneLayoutUnreadable)
	app.trans = transition.New(app.enterSegment, app.landTransition)
	app.nav = nav.New()
	app.canvas = app.doc.Call("getElementById", "canvas")
	app.cctx = app.canvas.Call("getContext", "2d")
	app.tree = pane.NewTree()
	// After the canvas and the tree, because applying a palette redraws.
	app.applyTheme(app.storedTheme())
	app.resize()

	onResize := js.FuncOf(func(this js.Value, args []js.Value) any {
		app.resize()
		app.draw(traceevent.WhyResize)
		return nil
	})
	app.win.Call("addEventListener", "resize", onResize)
	// Mobile browsers resize the visual viewport without a layout resize.
	if vv := app.win.Get("visualViewport"); vv.Truthy() {
		vv.Call("addEventListener", "resize", onResize)
	}

	// Close every URL stream so the server's final preview write is not missed.
	app.win.Call("addEventListener", "beforeunload", js.FuncOf(func(this js.Value, args []js.Value) any {
		// Everything durable rides beacons (unload.go), so it survives the
		// dying page. An animating transition lands on its destination first.
		app.flushOnUnload()
		app.urlSurface().closeAll()
		app.shellSurface().closeAll()
		return nil
	}))

	// The restore marks the URL its own, so a pending debounced write does not
	// clobber it.
	app.win.Call("addEventListener", "popstate", js.FuncOf(func(this js.Value, args []js.Value) any {
		app.runGesture(nav.Gesture{Kind: nav.GestureRestoreFromHistory, Raw: locationPath()})
		return nil
	}))

	// PTY bytes ride the /shell WebSocket on this page's origin and cookie.
	app.shells = shellstream.New(
		shellws.Dialer(shellws.Options{Origin: origin, Build: gate.Build(), OnOtherBuild: gate.OtherBuild, Session: app.cl.Session()}),
		func(key string, data []byte) { app.onShellData(key, data) },
		app.onShellExit,
	)

	app.installCanvasInput()
	app.installWebviewListeners()
	app.installControl()
	app.startActing()
	app.installTestHook() // read-only window.__gridwellTest, only under ?e2e=1
	app.observeLongTasks()

	go app.bootstrap()

	select {}
}

// takeMenu keeps what a handshake of this node says of its sources.
func (a *App) takeMenu(h *gridwellv1.HandshakeResponse) {
	a.sources = h.Sources
}

// bootstrap loads the source list, then starts the rest of the client.
func (a *App) bootstrap() {
	// The handshake retries until it lands, or one blip empties the page.
	backoff := retry.Backoff{First: retry.HandshakeFirst, Max: retry.HandshakeMax}
	var sources *gridwellv1.HandshakeResponse
	for {
		// Bounded: an unbounded handshake the network swallows never returns.
		err := func() error {
			ctx, cancel := inflight.Bounded()
			defer cancel()
			var err error
			sources, err = a.cl.Handshake(ctx)
			return err
		}()
		if err == nil {
			a.resolveErr("rpc:Handshake")
			break
		}
		// Say why, or an empty landing page reads as "my sources vanished".
		a.reportErr(errsurface.Error, "rpc:Handshake", "source list failed — retrying: "+rpcErrText(err))
		a.draw(traceevent.WhyNotice)
		time.Sleep(backoff.Next())
	}
	a.emit(traceevent.NodeBuild(sources.Build))
	a.takeMenu(sources)
	// shells_disabled folds into caps at boot, the one owner of what this client
	// can do.
	a.caps = caps.Derive(bridgeCaps(), coarsePointer(), sources.ShellsDisabled)
	// Boot-time, immutable, read only by webAddress.
	a.contentToken = sources.ContentToken
	a.home = rpc.HomeGrid(sources)
	a.templates = sources.TemplatesGridId
	a.afterBootstrap()
}

func (a *App) afterBootstrap() {
	p := a.tree.FocusedPane()
	// Land at home; applyURLOnBoot may restore a place over it.
	p.Reset(pane.Frame{GridID: a.home, View: p.View})
	if a.home != "" {
		a.fetchGrid(a.home)
	}

	go a.sendView()
	go a.startSSE()
	// The slow retry net behind the reconnect kick.
	go a.retryBackstop()
	go a.applyURLOnBoot()
}

func (a *App) resize() {
	dpr := a.win.Get("devicePixelRatio").Float()
	if dpr <= 0 {
		dpr = 1
	}
	w := a.win.Get("innerWidth").Float()
	h := a.win.Get("innerHeight").Float()
	a.width = w
	a.height = h
	a.canvas.Set("width", int(w*dpr))
	a.canvas.Set("height", int(h*dpr))
	a.canvas.Get("style").Set("width", strconv.Itoa(int(w))+"px")
	a.canvas.Get("style").Set("height", strconv.Itoa(int(h))+"px")
	a.cctx.Call("setTransform", dpr, 0, 0, dpr, 0, 0)
}

// loadGrid is the one GetGrid-to-cache hop: the renderer's fetchGrid and the
// restore walk's awaited read both come here.
func (a *App) loadGrid(ctx context.Context, id string, preview bool) error {
	resp, err := a.cl.GetGrid(ctx, id)
	// clientsync.ReactGridRead is the one table; this runs its arms.
	o := clientsync.Of(err)
	r := clientsync.ReactGridRead(id, resp.GetGrid().GetId(), o, preview)
	a.fetch.grids.Settle(id, r.Latch)
	switch {
	case r.Surface:
		a.reportErr(errsurface.Error, "grid:"+id, "grid unavailable: "+rpcErrText(err))
	case r.Renamed:
		a.reportErr(errsurface.Error, "grid:"+id,
			"asked for grid "+id+", was answered "+resp.Grid.Id+" — the view of "+id+" cannot load")
	case r.Resolve:
		a.resolveErr("grid:" + id)
	}
	if r.Store {
		a.c.PutGrid(resp.Grid, resp.Tiles)
	}
	return err
}

// fetchGrid loads a grid in the background, deduped per id, since the
// renderer fires it every draw on a miss. It returns the end of the read
// that answers id, or nil when id is not asked for.
func (a *App) fetchGrid(id string) <-chan struct{} { return a.fetchGridFor(id, false) }

// fetchGridFor is fetchGrid, for a door's preview when preview is set.
func (a *App) fetchGridFor(id string, preview bool) <-chan struct{} {
	if !namesRow(id) {
		return nil
	}
	// An undeclared namespace is never asked: the latch stands in for the answer.
	if a.deadNamespace(id) {
		a.fetch.grids.Settle(id, inflight.Refused)
		return nil
	}
	ctx, done, end, ok := a.fetch.grids.Join(id)
	if !ok {
		return end
	}
	go func() {
		err := a.loadGrid(ctx, id, preview)
		// see inflight.Reads.Change
		owed := done()
		if err != nil {
			a.draw(traceevent.WhyNotice)
		} else {
			// Coalesced: completions land in bursts.
			a.scheduleDraw(traceevent.WhyGridLoaded)
		}
		if owed {
			a.fetchGridFor(id, preview)
		}
	}()
	return end
}

// refetchGrid is fetchGrid for a caller that knows id changed, so a read
// already in flight is owed a re-ask rather than refused.
func (a *App) refetchGrid(id string) {
	a.fetch.grids.Change(id)
	a.fetchGrid(id)
}

// fetchTileByID resolves a routable tile id whose grid is not cached: a place
// a pane stands in, whose refusal is said (clientsync.PlaceReadSurfaces).
func (a *App) fetchTileByID(tileID string) {
	a.readTileByID(tileID, clientsync.PlaceReadSurfaces, true)
}

// fetchLinkTarget is fetchTileByID for a link's target, which draws dead
// rather than say so (clientsync.TargetReadSurfaces), and whose row alone is
// held (cache.PutTarget), not its grid.
func (a *App) fetchLinkTarget(tileID string) {
	a.readTileByID(tileID, clientsync.TargetReadSurfaces, false)
}

func (a *App) readTileByID(tileID string, surfaces func(clientsync.Outcome) bool, grid bool) {
	if !namesRow(tileID) {
		return
	}
	// An undeclared namespace is not asked; see fetchGrid.
	if a.deadNamespace(tileID) {
		a.fetch.tiles.Settle(tileID, inflight.Refused)
		return
	}
	ctx, done, ok := a.fetch.tiles.Ask(tileID)
	if !ok {
		return
	}
	go func() {
		defer done()
		tile, err := a.cl.GetTile(ctx, tileID)
		o := clientsync.Of(err)
		if err == nil && tile == nil {
			o = clientsync.OutcomeRejected // an empty answer is the server's no
		}
		// clientsync.ReactRead owns the latch; an outage is said once, under "grid:".
		v := clientsync.ReactRead(o)
		a.fetch.tiles.Settle(tileID, v)
		switch {
		case surfaces(o):
			// The asker is a crumb, a descent or a link's target, which would
			// otherwise say nothing.
			detail := "the row is gone"
			if err != nil {
				detail = rpcErrText(err)
			}
			a.reportErr(errsurface.Error, "tile:"+tileID, "tile unavailable: "+detail)
		case v == inflight.Answered:
			a.resolveErr("tile:" + tileID)
			a.c.PutTarget(tile)
			a.scheduleDraw(traceevent.WhyGridLoaded)
			if grid {
				a.fetchGrid(tile.GridId)
			}
		}
	}()
}

func nowMs() float64 {
	return js.Global().Get("Date").Call("now").Float()
}

// consoleLog prefixes every message with tag, which log readers and the e2e
// suite grep for.
func consoleLog(tag string) func(format string, args ...any) {
	return func(format string, args ...any) {
		js.Global().Get("console").Call("log", tag+" "+fmt.Sprintf(format, args...))
	}
}

// taggedLog is consoleLog plus a record. A site with its own record uses
// consoleLog, so one operation leaves one record.
func taggedLog(tag string) func(format string, args ...any) {
	console := consoleLog(tag)
	return func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		console("%s", msg)
		app.emit(traceevent.Log(tag, msg))
	}
}

// scheduleDraw asks for one paint under why; see traceevent.DrawAsks.
func (a *App) scheduleDraw(why string) {
	if !a.persist.sched.drawAsks.Ask(why) {
		return
	}
	a.see(func(e *e2e) { e.drawsArmed++ })
	js.Global().Call("requestAnimationFrame", oneShot(func() {
		a.onDraw(a.persist.sched.drawAsks.Take())
	}))
}

// draw paints now, inside the handler that asked; see traceevent.DrawNow.
func (a *App) draw(why string) { a.paint(traceevent.DrawNow(why)) }

// paint is every paint, timed and recorded under its reason: paintFrame has
// no other caller (test/boundary TestEveryPaintIsRecorded).
func (a *App) paint(asks traceevent.DrawAsks) {
	perf := js.Global().Get("performance")
	start := perf.Call("now").Float()
	a.paintFrame()
	end := perf.Call("now").Float()
	a.emit(a.totals.Paint(asks, end-start, end))
}

func (a *App) onDraw(asks traceevent.DrawAsks) {
	now := nowMs()
	if a.ghost != nil {
		if landing, done := a.ghost.Step(now); done {
			// The render hides live on the ghost and die with it, so the cache
			// is what draws again.
			a.ghost = nil
		} else if landing {
			a.scheduleDraw(traceevent.WhyAnimation)
		}
	}
	for _, tr := range a.trans.List() {
		seg := tr.Segment()
		t := anim.Progress(now, tr.StartMs(), seg.DurationMs)
		eased := anim.EaseOutCubic(t)
		if p := a.tree.FindPane(tr.PaneID); p != nil {
			p.SetView(anim.Lerp(seg.FromCx, seg.ToCx, eased), anim.Lerp(seg.FromCy, seg.ToCy, eased),
				anim.LerpExp(seg.FromZoom, seg.ToZoom, eased))
		}
		if t >= 1 {
			a.trans.Advance(tr.PaneID, now)
		}
		if a.trans.Active(tr.PaneID) {
			a.scheduleDraw(traceevent.WhyTransition)
		}
	}
	if a.pruneTraces(now) {
		a.scheduleDraw(traceevent.WhyTraceFade)
	}
	a.paint(asks)
}

func (a *App) pruneTraces(now float64) bool {
	alive := false
	for paneID, tr := range a.traces {
		if anim.FadeAlpha(now, tr.startMs, cadence.TraceFadeMs) <= 0 {
			delete(a.traces, paneID)
			continue
		}
		alive = true
	}
	return alive
}

// startTransition lands, rather than voids, whatever that pane was animating.
func (a *App) startTransition(t *transition.Transition) {
	a.trans.Start(t, nowMs())
	a.scheduleDraw(traceevent.WhyTransition)
}

// enterSegment is the one writer of the scratch viewport an animation drives.
func (a *App) enterSegment(paneID string, seg transition.Segment) {
	p := a.tree.FindPane(paneID)
	if p == nil {
		return
	}
	if seg.Place != nil {
		p.Stack = seg.Place.Copy()
	}
	p.SetView(seg.FromCx, seg.FromCy, seg.FromZoom)
}

// landTransition is what arriving means; a content descent pushes its frame
// there.
func (a *App) landTransition(tr *transition.Transition) {
	p := a.tree.FindPane(tr.PaneID)
	if p == nil {
		return
	}
	a.clearSelected(p.ID)
	a.fetch.grids.Reset()
	a.fetch.contents.Reset()
	a.fetch.previews.Reset()
	a.fetch.menus.Reset()
	if tr.TraceTileID != "" {
		a.traces[p.ID] = traceState{tileID: tr.TraceTileID, startMs: nowMs()}
		a.scheduleDraw(traceevent.WhyTraceFade)
	}
	// Its plan draws the landing, and OnComplete's draws what it changed.
	a.runNavEffects(nav.ReadGrid(a.gridIDForPane(p), a.navWorldCommon()))
	if tr.OnComplete != nil {
		tr.OnComplete()
	}
	a.scheduleURLUpdate()
}

// The render hide lives on the ghost: one owner, one lifecycle. The grabbed
// tile is the one named.
func (a *App) ghostHiddenTile() string {
	if a.ghost == nil || len(a.ghost.hidden) == 0 {
		return ""
	}
	return a.ghost.hidden[0].ID
}

func (a *App) ghostHidden() dragdrop.Carry {
	if a.ghost == nil {
		return nil
	}
	return a.ghost.hidden
}

func (a *App) ghostHiddenPane() string {
	if a.ghost == nil {
		return ""
	}
	return a.ghost.hiddenPaneID
}

// startSSE keeps one event stream open for the life of the page;
// retry.Events decides the waits and when a stream owes the resync.
func (a *App) startSSE() {
	sse := retry.Events{
		Subscribe: func(ctx context.Context) (retry.Stream, error) {
			// The node forgets this session's view when its stream closes.
			a.subscription.Reopened()
			a.kickSubscription()
			s, err := a.cl.Subscribe(ctx)
			if err != nil {
				return nil, err
			}
			return s, nil
		},
		Opened: func(resync bool) {
			a.emit(traceevent.EventsOpen(resync))
			// Before the cache counts as told again, so the rejoin reads each
			// row afresh rather than what a gap may have left stale.
			a.rejoinShells()
			a.c.NoteStream(true)
			a.resolveErr(errsurface.EventsSource)
			if resync {
				// The gap swallowed events without saying whose, so nothing scopes,
				// and any socket may have died with it.
				a.strand(cache.EverySource)
				a.retryKick(true, cache.EverySource)
			}
		},
		Ended: func(err error) {
			a.emit(traceevent.EventsEnd(err))
			a.c.NoteStream(false)
		},
		Broken: func() {
			a.reportErr(errsurface.Error, errsurface.EventsSource, "live updates disconnected — retrying")
		},
		Event: func(ev *gridwellv1.Event) {
			a.emit(traceevent.EventRecv(ev))
			if c := ev.GetCommand(); c != nil {
				a.onCommand(c)
				return
			}
			if c := ev.GetControl(); c != nil {
				a.onControl(c)
				return
			}
			if n := ev.GetNeeded(); n != nil {
				a.onNeeded(n)
				return
			}
			if a.c.Apply(ev) {
				a.emit(traceevent.EventApplied(ev))
				a.scheduleDraw(traceevent.WhyEvent)
			}
			if t := ev.GetTileChanged().GetTile(); t != nil {
				if top := a.ws.Top(); top != nil && top.TileID == t.GetId() {
					a.runGesture(nav.Gesture{Kind: nav.GestureAdoptLevel, Door: t})
				}
			}
			for _, id := range a.c.TargetsTold(ev) {
				a.fetch.tiles.Change(id)
				a.fetchLinkTarget(id)
			}
			// events.Route and events.Owe are the tables; this runs their arms.
			if g := events.Owe(ev); g != "" {
				a.fetch.grids.Change(g)
			}
			plan := events.Route(ev)
			if plan.DropPreviews != "" {
				a.views.urlPreview.Drop(plan.DropPreviews)
				a.views.renderedPrev.Drop(plan.DropPreviews)
			}
			if plan.Reload != "" {
				a.owePageReload(plan.Reload)
			}
			if plan.ClearLatch != "" {
				a.fetch.grids.Change(plan.ClearLatch)
			}
			if plan.ClearContent != "" {
				a.fetch.contents.Change(plan.ClearContent)
				a.fetch.previews.Change(plan.ClearContent)
			}
			if plan.Revive != "" {
				served := func(id string) bool { return cache.ServedBy(id, plan.Revive) }
				a.reask(nil, a.fetch.tiles.ReviveIf(served), a.fetch.contents.ReviveIf(served),
					a.fetch.previews.ReviveIf(served))
			}
			if plan.Fetch != "" {
				a.emit(traceevent.EventRefetch(plan.Fetch))
				a.fetchGrid(plan.Fetch)
			}
			if f := plan.Reframe; f != nil {
				fr, ok := rpc.ViewOf(f.GetViewCx(), f.GetViewCy(), f.GetViewZoom()).Framing()
				if ok && a.cacheDoorFraming(f.GetGridId(), fr) {
					a.emit(traceevent.EventApplied(ev))
					a.scheduleDraw(traceevent.WhyEvent)
				}
			}
			if plan.Health != nil {
				a.reportSourceHealth(plan.Health)
			}
		},
	}
	sse.Run(context.Background())
}

// disableSource is errsurface.Disable: the node switches the source off, and
// its health event, not this call, takes the notice down.
func (a *App) disableSource(source string) {
	uuid, ok := errsurface.HealthUUID(source)
	if !ok {
		return
	}
	ctx, cancel := inflight.Bounded()
	defer cancel()
	if err := a.cl.DisableSource(ctx, uuid); err != nil {
		a.reportErr(errsurface.Error, "rpc:DisableSource", "disable failed: "+rpcErrText(err))
	}
}

// retryKick drains what a transport gap or a settled health transition
// (events.Resyncs) left behind. cache.ServedBy owns what a scope covers; the
// outbox drain is never scoped, because a parked write is the user's bytes.
func (a *App) retryKick(resync bool, source string) {
	if resync {
		// Unconditional: what the source missed telling is unknown, so no
		// "the cache already holds it" check may skip a grid here.
		served, reaches := lostWith(source)
		// Failure latches are gap state, asked again by name.
		latched := a.fetch.grids.ClearIf(served)
		a.reask(latched, a.fetch.tiles.ClearIf(served),
			a.fetch.contents.ClearIf(served), a.fetch.previews.ClearIf(served),
			a.fetch.menus.ClearIf(reaches))
		// A request stranded by its link may never return, and its claim would
		// block every retry; re-ask the grids by name. A cancelled read says
		// nothing (clientsync.OutcomeAbandoned).
		stuck := a.fetch.grids.CancelIf(served)
		a.fetch.tiles.CancelIf(served)
		a.fetch.contents.CancelIf(served)
		a.fetch.previews.CancelIf(served)
		a.fetch.menus.CancelIf(reaches)
		held := append(stuck, a.c.Resync(source)...)
		a.emit(traceevent.EventsResync(source, len(latched)+len(held)))
		for _, gid := range held {
			a.fetchGrid(gid)
		}
		a.refetchMenus()
	}
	a.syncContentOutbox()
	a.drainOutbox()
}

// lostWith is which reads a source's link carries: the ids it serves, and
// for the menus cache.Reaches, since a connection's flap covers the nodes
// behind it. cache.EverySource is the client's own stream.
func lostWith(source string) (served, reaches func(string) bool) {
	return func(id string) bool { return cache.ServedBy(id, source) },
		func(ns string) bool { return cache.Reaches(ns, source) }
}

// strand marks the reads in flight over source's link as stranded, so the
// resync after ends them and keeps every read asked since.
func (a *App) strand(source string) {
	served, reaches := lostWith(source)
	for _, r := range []*inflight.Reads{a.fetch.grids, a.fetch.tiles, a.fetch.contents, a.fetch.previews} {
		r.Strand(served)
	}
	a.fetch.menus.Strand(reaches)
}

// reask asks again for reads whose latches were just cleared; previews and
// menus are asked by the draw.
func (a *App) reask(grids, tiles, contents []string, drawn ...[]string) {
	for _, keys := range drawn {
		if len(keys) > 0 {
			a.scheduleDraw(traceevent.WhyReask)
			break
		}
	}
	for _, id := range grids {
		a.fetchGrid(id)
	}
	// A dead verdict asked again is not said again: it was once.
	for _, id := range tiles {
		a.readTileByID(id, clientsync.TargetReadSurfaces, true)
	}
	for _, id := range contents {
		a.fetchTileContent(id)
	}
}

// drainOutbox re-posts everything owed, in parked order. Unload takes it too,
// so quit and reconnect treat what is owed the same.
func (a *App) drainOutbox() {
	owed := a.persist.out.Drain()
	if len(owed) == 0 {
		return
	}
	a.emit(traceevent.OutboxDrain(len(owed)))
	for _, resend := range owed {
		resend()
	}
}

// retryBackstop re-posts the outbox without waiting for a reconnect: the
// stream survives blips a unary write does not.
func (a *App) retryBackstop() {
	for {
		a.backstop.Wait()
		// An unreachable source is asked again once per tick, never per draw.
		a.reask(a.fetch.grids.Backstop(), a.fetch.tiles.Backstop(),
			a.fetch.contents.Backstop(), a.fetch.previews.Backstop(), a.fetch.menus.Backstop())
		a.syncContentOutbox()
		if a.persist.out.Len() > 0 {
			a.retryKick(false, cache.EverySource)
		}
	}
}

// Session-local state: the URL captures only the focused pane's place, so a
// restored pane ascends onto persisted framing.

// gridIDForPane walks the pane's anchor down its door path; "" when blank.
func (a *App) gridIDForPane(p *pane.Pane) string {
	return a.gridIDForPathFrom(p.Anchor(), p.Path())
}

// gridIDForPathFrom walks path from anchor to the leaf grid id: anchor for an
// empty or stale path.
func (a *App) gridIDForPathFrom(anchor string, p []string) string {
	return pane.ResolveLeafGrid(anchor, p,
		func(gid, doorID string) (string, bool, bool) {
			g, ok := nav.PaintRead(func() (*cache.Grid, bool) { return a.c.Grid(gid) }, func() { a.fetchGrid(gid) })
			if !ok {
				return "", false, false
			}
			w, ok := g.Tiles[doorID]
			if !ok {
				return "", true, false
			}
			return w.ChildGridId, true, true
		})
}

// reconcileGrid re-reads the grid a verdict moved, saying so when it replaces
// the user's change (clientsync.Notices.Reloaded).
func (a *App) reconcileGrid(gridID, where string, r clientsync.Reaction, n clientsync.Notices) {
	if n.Reloaded {
		a.reportErr(errsurface.Info, "conflict:"+where, where+": changed elsewhere — reloaded")
	}
	if r.Refetch {
		a.refetchGrid(gridID)
	}
}

// reportErr is the one wasm entry into the error surface; it also logs.
func (a *App) reportErr(sev errsurface.Severity, source, message string) {
	a.logNotice(sev, source, message)
	a.errs.Report(sev, source, message, time.Now())
	a.noticed()
}

// offerErr is reportErr with the button its reporter decided (errsurface.Offer).
func (a *App) offerErr(sev errsurface.Severity, source, message string, act errsurface.Action) {
	a.logNotice(sev, source, message)
	a.errs.Offer(sev, source, message, act, time.Now())
	a.noticed()
}

func (a *App) logNotice(sev errsurface.Severity, source, message string) {
	method := "error"
	if sev == errsurface.Info {
		method = "warn"
	}
	js.Global().Get("console").Call(method, "gridwell: ["+source+"] "+message)
	a.emit(traceevent.Notice(sev, source, message))
}

// noticed arms the expiry and the repaint a changed notice row owes.
func (a *App) noticed() {
	a.scheduleErrExpiry()
	a.scheduleDraw(traceevent.WhyNotice)
}

// scheduleErrExpiry arms one timer for the soonest deadline.
func (a *App) scheduleErrExpiry() {
	if a.persist.sched.errExpire.Pending() {
		return
	}
	d, ok := a.errs.NextDeadline(time.Now())
	if !ok {
		return
	}
	ms := int(d/time.Millisecond) + 1
	if ms < 1 {
		ms = 1
	}
	a.persist.sched.errExpire.Arm(ms)
}

// resolveErr clears a source's notice when its condition heals; the repaint
// rides the surface's verdict.
func (a *App) resolveErr(source string) {
	if a.errs.Resolve(source) {
		a.emit(traceevent.NoticeClear(source, traceevent.ClearResolve))
		a.scheduleDraw(traceevent.WhyNotice)
	}
}

// reportSourceHealth runs events.ReactHealth's plan for a health event: the
// notices at once, the resync once the health holds.
func (a *App) reportSourceHealth(h *gridwellv1.EventSourceHealth) {
	label := h.Uuid
	if pl, ok := a.sourceByUUID(h.Uuid); ok && pl.Label != "" {
		label = pl.Label
	}
	// The client's one copy of which sources are not answering or not told.
	wasDark := a.c.NoteHealth(h.Uuid, h.Healthy)
	a.c.NoteTold(h)
	r := events.ReactHealth(h, label, wasDark, sourcehealth.Disableable(a.sources, h.Uuid))
	for _, n := range []events.StickyNotice{r.Dark, r.LiveOff} {
		if n.Message == "" {
			a.resolveErr(n.Source)
		} else {
			a.offerErr(errsurface.Error, n.Source, n.Message, n.Action)
		}
	}
	if r.Strand != "" {
		a.strand(r.Strand)
	}
	if r.Resync != "" {
		a.persist.sched.healthResync.Transition(r.Resync)
	}
}

// startup is web/index.html's marks of the module's load, read once at boot;
// a page that made none reads zeros.
func startup() traceevent.Startup {
	s := traceevent.Startup{GoMs: js.Global().Get("performance").Call("now").Float()}
	if m := js.Global().Get("gridwellBoot"); m.Truthy() {
		s.FetchMs, s.ReadyMs, s.Bytes = m.Get("fetch").Float(), m.Get("ready").Float(), m.Get("bytes").Int()
	}
	return s
}
