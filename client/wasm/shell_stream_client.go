//go:build js && wasm

package main

import (
	"context"
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"slices"
	"syscall/js"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/cadence"
	"github.com/josephburnett/gridwell/client/caps"
	"github.com/josephburnett/gridwell/client/contentzoom"
	"github.com/josephburnett/gridwell/client/debounce"
	"github.com/josephburnett/gridwell/client/errsurface"
	"github.com/josephburnett/gridwell/client/inflight"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/client/shellconn"
	"github.com/josephburnett/gridwell/client/shellstream"
	"github.com/josephburnett/gridwell/client/sight"
	"github.com/josephburnett/gridwell/client/traceevent"
	"github.com/josephburnett/gridwell/client/urlnorm"
)

// shellStreamConn is one live shell attachment: the pane's slot on the /shell
// WebSocket plus its xterm.js host. Its js.Func handlers are Released on close.
type shellStreamConn struct {
	term         js.Value // xterm.Terminal
	fitAddon     js.Value // FitAddon — proposeDimensions + fit
	renderAddon  js.Value // renderer addon: WebglAddon, or zero (DOM fallback)
	rendererKind string   // "webgl" or "dom", whichever attached
	container    js.Value // host <div> in the DOM

	// tileID is the content tile the socket is bound to, whose preview and title
	// the server writes; key is the tmux it attaches (rpc.ShellTmux).
	tileID, key string
	paneID      string
	// descentID is the pane frame this stream was opened for: for a shell link,
	// the link row, not tileID, or a link's overlay parks forever.
	descentID string
	// anchor and path locate the grid holding this shell tile, as urlView's do.
	anchor string
	path   []string
	// work is what this terminal did, for its end record.
	work traceevent.ShellWork

	onData         js.Func
	onResize       js.Func
	onMouse        js.Func   // the release and click tail of a link press
	mouseFns       []js.Func // from installOverlayMouse
	onLinkProvide  js.Func   // xterm link provider: scans lines for http(s) urls
	onLinkActivate js.Func   // a link click opens an ephemeral url descent
	onLinkHover    js.Func
	onLinkLeave    js.Func
	onOSCURL       js.Func   // OSC 5522 from the gridwell-open shim
	touchFns       []js.Func // from installOverlayTouch

	// hoveredURL is the link under the pointer, "" for none, published by xterm's
	// linkifier exactly when a click would activate it.
	hoveredURL string
	// pendingLink is the url of a press this overlay took from xterm, held until
	// its click.
	pendingLink string

	closed bool

	// mirror throttles the snapshots a repaint arms while another pane shows
	// this terminal; see syncMirrors.
	mirror   *debounce.Debounce
	onRender js.Func
	// fresh is when its preview is written while another screen needs it;
	// output is its change, written once rendered.
	fresh pane.Fresh
	// encoded is the JPEG of the frame on the canvas, nil until it is encoded
	// and again at every render, so a frame is encoded at most once.
	encoded []byte
	// frame counts renders and snaps the snapshots begun, so an encode that
	// lands late knows whether its frame is still the canvas's and whether a
	// newer snapshot overtook it.
	frame, snaps int
	// shown is whether the overlay was on screen last draw, so a park snapshots
	// the preview its pane is about to draw.
	shown bool

	lastCols, lastRows uint16

	// echo is this attachment's local echo: echoRow the guesses' row's
	// marker, echoNode the canvas drawing echoShown, echoInk the opaque
	// canvas its glyphs are inked on, echoDue the deadline a timer is armed
	// for.
	echo      *shellconn.LocalEcho
	echoRow   js.Value
	echoNode  js.Value
	echoInk   js.Value
	echoShown shellconn.LocalEchoOverlay
	echoDue   float64
	onParsed  js.Func

	// lastFit* are the last fit()'s inputs, box and font size: fitting every draw
	// lets box wobble churn resizes, each a SIGWINCH.
	lastFitW, lastFitH float64
	lastFitFont        int
}

var (
	shellLog = taggedLog("[" + traceevent.SrcShell + "]")
	// The state changes carry their own record; see taggedLog.
	shellConsole = consoleLog("[" + traceevent.SrcShell + "]")
)

// isShellDescent reads descentKind, as isURLDescent does, so an ephemeral
// shell visit counts.
func (a *App) isShellDescent(p *pane.Pane) bool {
	return a.descentKind(p) == rpc.DescentShell
}

func (a *App) hasShellStream(paneID string) bool {
	return a.shellConnFor(paneID) != nil
}

// shellRefreshButtonVisible runs shellconn.DecideShellRefreshVisible, probing
// ShellTmuxAlive when the answer is not cached.
func (a *App) shellRefreshButtonVisible(tile *gridwellv1.Tile) bool {
	if tile == nil {
		return false
	}
	// Until a link's target is read there is no tmux to ask about, and the
	// read askContentRow kicks redraws.
	key, ok := a.shellKey(tile, true)
	if !ok {
		return false
	}
	row, _ := a.contentRow(tile)
	alive, known := a.shellAlive[key]
	v := shellconn.DecideShellRefreshVisible(
		rpc.KindOf(tile.Kind).Tmux, row.PreviewBlobId != 0, known, alive)
	if v.Probe {
		a.probeShellTmuxAlive(key, rpc.ContentID(tile), nil)
	}
	return v.Show
}

// probeShellTmuxAlive asks the node about tileID and caches the verdict
// under its tmux key, then calls then, unless the probe failed.
func (a *App) probeShellTmuxAlive(key, tileID string, then func(alive bool)) {
	// Single-flight never drops a callback, or a restore's attach is lost when the
	// badge probe fired first.
	if waiters, inflight := a.shellAliveProbing[key]; inflight {
		if then != nil {
			a.shellAliveProbing[key] = append(waiters, then)
		}
		return
	}
	waiters := []func(bool){}
	if then != nil {
		waiters = append(waiters, then)
	}
	a.shellAliveProbing[key] = waiters
	go func() {
		// Bounded: a probe the network swallowed would dedupe every later one away.
		ctx, cancel := inflight.Bounded()
		defer cancel()
		alive, err := a.cl.ShellTmuxAlive(ctx, tileID)
		done := a.shellAliveProbing[key]
		delete(a.shellAliveProbing, key)
		if err != nil {
			shellLog("ShellTmuxAlive tile=%s err=%v", tileID, err)
			a.reportErr(errsurface.Error, "shell", "shell's tmux probe failed: "+rpcErrText(err))
			return
		}
		a.shellAlive[key] = alive
		for _, fn := range done {
			fn(alive)
		}
		a.draw(traceevent.WhyLive)
	}()
}

// setShellAlive overrides the cached probe with onShellExit's firsthand verdict.
func (a *App) setShellAlive(key string, alive bool) {
	cur, ok := a.shellAlive[key]
	a.shellAlive[key] = alive
	if !ok || cur != alive {
		a.draw(traceevent.WhyLive)
	}
}

// shellKey is shellconn.TmuxKey over row's content row, read through
// contentRow, or askContentRow when ask holds.
func (a *App) shellKey(row *gridwellv1.Tile, ask bool) (string, bool) {
	resolve := a.contentRow
	if ask {
		resolve = a.askContentRow
	}
	target, _ := resolve(row)
	return shellconn.TmuxKey(row, target)
}

// forgetShellAlive drops the cached verdict for the tmux tileID names, so
// whatever still names it probes again.
func (a *App) forgetShellAlive(tileID string) {
	key := tileID
	if t := a.cachedTileByID(tileID); t != nil {
		if k, ok := a.shellKey(t, false); ok {
			key = k
		}
	}
	delete(a.shellAlive, key)
	delete(a.shellAliveProbing, key)
}

// openShellStream puts the tile's shell live in pane p: keep, move another
// pane's terminal, or mount xterm.js on a new PTY, closing any other tile's
// terminal on the same tmux first. key is the tmux tileID resolves to
// (shellconn.TmuxKey). disable_shells refuses.
func (a *App) openShellStream(p *pane.Pane, tileID, key string) {
	row := a.findTileByID(tileID)
	frozen := row != nil && row.UrlFrozen
	// Attaching clears the standing freeze, as the url side does. A shell link
	// never follows its target, so the link row holds and clears the freeze.
	plan, ok := shellconn.DecideGoLive(a.caps.Shells, frozen, false)
	if !ok {
		a.reportErr(caps.ShellNotice())
		return
	}
	if plan.Unfreeze {
		a.postFrozen(row, false, nil)
	}
	tileID = a.contentKey(tileID)
	if !a.engage(a.shellSurface(), p, key, tileID) {
		return
	}

	// Off-screen until placed, so no 0x0 terminal flashes during the transition.
	container := a.element("div", "", map[string]string{"position": "absolute", "display": "block",
		"background": a.pal.Bg, "zIndex": "5", "overflow": "hidden",
		"left": "-9999px", "top": "-9999px", "width": "300px", "height": "200px"})
	container.Set("className", "gw-shell-host")
	a.doc.Get("body").Call("appendChild", container)

	// The handlers read the pane off conn, since a takeover moves it.
	conn := &shellStreamConn{tileID: tileID, key: key}
	conn.placeIn(p)

	// installOverlayMouse hands back pane focus and link presses. Every other
	// press stays the terminal's: on Linux the middle one pastes the primary
	// selection, so it cannot be the canvas's ascent.
	mouseFns := a.installOverlayMouse(container, func(ev js.Value, _, _ float64) bool {
		// A press on a link is Gridwell's alone, or xterm and the application would
		// both open it.
		conn.pendingLink = ""
		if ev.Get("button").Int() == 0 && shellconn.DecideLinkPress(
			conn.hoveredURL, mouseTrackingMode(conn.term), modifierHeld(ev)) {
			conn.pendingLink = conn.hoveredURL
			ev.Call("preventDefault")
			ev.Call("stopPropagation")
		}
		// Pane focus still follows: the overlay swallows the mousedown.
		if cur := a.tree.FindPane(conn.paneID); cur != nil {
			a.focusToPane(cur)
		}
		return true
	})

	onMouse := js.FuncOf(func(_ js.Value, args []js.Value) any {
		ev := args[0]
		if conn.pendingLink == "" {
			return nil
		}
		ev.Call("preventDefault")
		ev.Call("stopPropagation")
		if ev.Get("type").String() == "click" {
			url := conn.pendingLink
			conn.pendingLink = ""
			a.shellURLActivate(conn.paneID, url)
		}
		return nil
	})
	container.Call("addEventListener", "mouseup", onMouse, true)
	container.Call("addEventListener", "click", onMouse, true)

	Terminal := js.Global().Get("Terminal")
	if !Terminal.Truthy() {
		shellLog("xterm.Terminal not loaded; index.html missing script tag?")
		a.reportErr(errsurface.Error, "shell", "terminal engine unavailable on this host (xterm not loaded)")
		a.doc.Get("body").Call("removeChild", container)
		return
	}
	opts := js.Global().Get("Object").New()
	// xterm 6 gates registerOscHandler and unicode.activeVersion behind this
	// flag; without it they panic the wasm.
	opts.Set("allowProposedApi", true)
	opts.Set("fontFamily", `ui-monospace, "SF Mono", Menlo, Consolas, monospace`)
	// Scaled by the tile's persisted content zoom.
	zoom := 1.0
	if t := a.findTileByID(tileID); t != nil {
		zoom = contentzoom.Of(t.GetContentZoom())
	}
	opts.Set("fontSize", contentzoom.ShellFontPx(zoom))
	// No convertEol: the PTY's ONLCR already delivers CRLF, and a bare LF would
	// snap to column 0.
	opts.Set("cursorBlink", true)
	opts.Set("theme", a.termTheme())
	term := Terminal.New(opts)

	// Unicode 11 widths, loaded before open so the first paint measures right.
	if u11 := js.Global().Get("Unicode11Addon"); u11.Truthy() {
		term.Call("loadAddon", u11.Get("Unicode11Addon").New())
		term.Get("unicode").Set("activeVersion", "11")
	}

	fitAddon := js.Global().Get("FitAddon").Get("FitAddon").New()
	term.Call("loadAddon", fitAddon)
	term.Call("open", container)
	// The hidden field xterm types through; its letters are never seen.
	a.typingFont(term.Get("textarea"), 13)
	renderAddon, rendererKind := attachShellRenderer(term)

	touchFns := a.installOverlayTouch(container, overlayTouchClaim)

	cols := term.Get("cols").Int()
	rows := term.Get("rows").Int()
	a.emit(traceevent.ShellOpen(p.ID, tileID))
	shellConsole("open pane=%s tile=%s cols=%d rows=%d", p.ID, tileID, cols, rows)

	conn.term, conn.fitAddon, conn.container = term, fitAddon, container
	conn.renderAddon, conn.rendererKind = renderAddon, rendererKind
	conn.onMouse, conn.mouseFns, conn.touchFns = onMouse, mouseFns, touchFns
	conn.lastCols, conn.lastRows = uint16(cols), uint16(rows)
	a.openLocalEcho(conn)

	conn.onLinkActivate = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) >= 2 && args[1].Type() == js.TypeString {
			a.shellURLActivate(conn.paneID, args[1].String())
		}
		return nil
	})
	// xterm's linkifier is the one owner of which link the pointer is on.
	conn.onLinkHover = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) >= 2 && args[1].Type() == js.TypeString {
			conn.hoveredURL = args[1].String()
		}
		return nil
	})
	conn.onLinkLeave = js.FuncOf(func(_ js.Value, args []js.Value) any {
		conn.hoveredURL = ""
		return nil
	})
	// A program's OSC 8 hyperlink bypasses the link provider; linkHandler routes
	// it to the same owner instead of xterm's confirm() and window.open.
	linkHandler := js.Global().Get("Object").New()
	linkHandler.Set("activate", conn.onLinkActivate)
	linkHandler.Set("hover", conn.onLinkHover)
	linkHandler.Set("leave", conn.onLinkLeave)
	term.Get("options").Set("linkHandler", linkHandler)
	conn.onLinkProvide = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) < 2 {
			return nil
		}
		lineNo, cb := args[0].Int(), args[1]
		line := term.Get("buffer").Get("active").Call("getLine", lineNo-1)
		if !line.Truthy() {
			cb.Invoke(js.Undefined())
			return nil
		}
		spans := urlnorm.FindURLs(line.Call("translateToString", true).String())
		if len(spans) == 0 {
			cb.Invoke(js.Undefined())
			return nil
		}
		links := js.Global().Get("Array").New()
		for _, s := range spans {
			start := js.Global().Get("Object").New()
			start.Set("x", s.Col0)
			start.Set("y", lineNo)
			end := js.Global().Get("Object").New()
			end.Set("x", s.Col1)
			end.Set("y", lineNo)
			rng := js.Global().Get("Object").New()
			rng.Set("start", start)
			rng.Set("end", end)
			link := js.Global().Get("Object").New()
			link.Set("range", rng)
			link.Set("text", s.URL)
			link.Set("activate", conn.onLinkActivate)
			link.Set("hover", conn.onLinkHover)
			link.Set("leave", conn.onLinkLeave)
			links.Call("push", link)
		}
		cb.Invoke(links)
		return nil
	})
	links := js.Global().Get("Object").New()
	links.Set("provideLinks", conn.onLinkProvide)
	term.Call("registerLinkProvider", links)

	// OSC 5522: the gridwell-open shim ($BROWSER, see internal/local/tmux) hands
	// back a url a terminal app opened, to descend here. It rides the PTY stream,
	// so remote shells work unchanged.
	conn.onOSCURL = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 && args[0].Type() == js.TypeString {
			a.shellURLActivate(conn.paneID, args[0].String())
		}
		return true // consumed
	})
	term.Get("parser").Call("registerOscHandler", 5522, conn.onOSCURL)

	conn.onData = js.FuncOf(func(_ js.Value, args []js.Value) any {
		a.shells.Write(conn.key, []byte(args[0].String()))
		a.localEchoKey(conn, args[0].String())
		return nil
	})
	term.Call("onData", conn.onData)

	conn.onResize = js.FuncOf(func(_ js.Value, args []js.Value) any {
		sz := args[0]
		cols := uint16(sz.Get("cols").Int())
		rows := uint16(sz.Get("rows").Int())
		if cols == conn.lastCols && rows == conn.lastRows {
			return nil
		}
		conn.lastCols, conn.lastRows = cols, rows
		a.shells.Resize(conn.key, int(cols), int(rows))
		a.resetLocalEcho(conn)
		return nil
	})
	term.Call("onResize", conn.onResize)

	conn.mirror = debounce.New(setTimeoutMs, nowMs, cadence.ShellMirrorMode, func() { a.mirrorShell(conn, false) })
	conn.onRender = js.FuncOf(func(js.Value, []js.Value) any {
		conn.encoded = nil
		conn.frame++
		// A render after output is when the canvas shows it.
		a.freshenShell(conn)
		if slices.Contains(a.mirrors.shell, conn.paneID) {
			conn.mirror.Arm(cadence.ShellMirrorMs)
		}
		a.placeLocalEcho(conn)
		return nil
	})
	term.Call("onRender", conn.onRender)

	// The pane owns the conn before the dial: an instant failure reports through
	// onShellExit, which finds it among the panes'.
	a.local(p.ID).shellConn = conn
	a.local(p.ID).shellDropped = ""
	a.shells.Open(key, tileID, int(cols), int(rows))
	// Shown, its pane's terminal is the keyboard's owner if the pane is still
	// focused; the draw applies it.
	a.syncShellOverlayPosition()
	a.draw(traceevent.WhyLive)
}

// attachShellRenderer gives the terminal the WebGL addon, falling back to
// xterm's DOM renderer.
func attachShellRenderer(term js.Value) (js.Value, string) {
	if addon, ok := tryWebglAddon(term); ok {
		return addon, "webgl"
	}
	// The kind is e2e-asserted, so a downgrade is never silent.
	shellLog("shell renderer: DOM FALLBACK (webgl unavailable)")
	return js.Value{}, "dom"
}

// tryWebglAddon reports ok=false when the addon is missing or throws.
// preserveDrawingBuffer so the freeze capture reads real pixels.
func tryWebglAddon(term js.Value) (addon js.Value, ok bool) {
	defer func() {
		if recover() != nil { // loadAddon throws when WebGL2 is unavailable
			shellLog("webgl renderer unavailable; using the DOM renderer")
			addon, ok = js.Value{}, false
		}
	}()
	ns := js.Global().Get("WebglAddon")
	if !ns.Truthy() {
		return js.Value{}, false
	}
	a := ns.Get("WebglAddon").New(true) // preserveDrawingBuffer
	term.Call("loadAddon", a)
	// A lost GPU context disposes the addon; xterm continues on DOM.
	var lossCb js.Func
	lossCb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		shellLog("webgl context lost; falling back to the DOM renderer")
		a.Call("dispose")
		lossCb.Release()
		return nil
	})
	a.Call("onContextLoss", lossCb)
	return a, true
}

// shellContentCanvas returns the canvas terminal content is painted on, the
// WebGL main canvas, the one with no class: its link layer comes first and
// captures all black.
func shellContentCanvas(container js.Value) js.Value {
	if c := container.Call("querySelector", `canvas:not([class]), canvas[class=""]`); c.Truthy() {
		return c
	}
	return container.Call("querySelector", "canvas")
}

// moveShellStream hands the terminal to pane to, socket and all: no close, no
// freeze, no reattach.
func (a *App) moveShellStream(fromID string, to *pane.Pane) {
	from, ok := a.localIf(fromID)
	if !ok || from.shellConn == nil {
		return
	}
	conn := from.shellConn
	from.shellConn = nil
	conn.placeIn(to)
	a.local(to.ID).shellConn = conn
	a.resetLocalEcho(conn)
	a.emit(traceevent.ShellMove(fromID, to.ID, conn.tileID))
	shellConsole("move pane=%s→%s tile=%s", fromID, to.ID, conn.tileID)
	a.syncShellOverlayPosition()
	a.draw(traceevent.WhyLive)
}

func (conn *shellStreamConn) placeIn(p *pane.Pane) {
	conn.paneID, conn.descentID = p.ID, p.ContentID()
	conn.anchor, conn.path = p.Anchor(), slices.Clone(p.Path())
}

func (a *App) shellConnOfTmux(key string) *shellStreamConn {
	for _, pl := range a.locals {
		if pl.shellConn != nil && pl.shellConn.key == key {
			return pl.shellConn
		}
	}
	return nil
}

// onShellData routes PTY output to the tmux's terminal as a Uint8Array.
func (a *App) onShellData(key string, data []byte) {
	conn := a.shellConnOfTmux(key)
	if shellHold.on {
		shellHold.out = append(shellHold.out, heldOutput{key, slices.Clone(data)})
		return
	}
	if conn == nil || conn.closed {
		return
	}
	conn.work.Written += len(data)
	conn.fresh.Change()
	u8 := js.Global().Get("Uint8Array").New(len(data))
	js.CopyBytesToJS(u8, data)
	conn.term.Call("write", u8)
}

// onShellExit handles an unexpected stream end; see shellconn.DecideEnd. The
// verdict keys by tmux, so one exit reaches every tile naming it.
func (a *App) onShellExit(e shellstream.Exit) {
	conn := a.shellConnOfTmux(e.Key)
	if conn == nil {
		return
	}
	v := shellconn.DecideEnd(e.TmuxGone, e.Said)
	a.emit(traceevent.ShellExit(conn.paneID, conn.tileID, e.Message, e.TmuxGone, v.Rejoin, conn.work))
	shellConsole("exit pane=%s tile=%s gone=%v said=%v msg=%q", conn.paneID, conn.tileID, e.TmuxGone, e.Said, e.Message)
	if v.Dead {
		a.setShellAlive(e.Key, false)
	} else {
		delete(a.shellAlive, e.Key)
	}
	if e.Message != "" {
		a.reportErr(errsurface.Error, "shell", "shell stream ended: "+e.Message)
	}
	if v.Rejoin {
		a.local(conn.paneID).shellDropped = conn.descentID
	}
	// The pane draws the preview cache once the terminal goes, so it keeps the
	// last frame as a park does; nothing is posted, an end is not a capture.
	a.parkShellOverlay(conn)
	conn.closed = true
	a.releaseShellStream(conn.paneID, conn)
	a.draw(traceevent.WhyLive)
}

// rejoinShells re-engages every pane whose shell dropped: the node is back when
// its event stream opens, never by a clock or the shell socket's own redial.
func (a *App) rejoinShells() {
	dropped := map[string]string{}
	for paneID, pl := range a.locals {
		if pl.shellDropped != "" {
			dropped[paneID] = pl.shellDropped
			pl.shellDropped = ""
		}
	}
	for paneID, descentID := range dropped {
		a.emit(traceevent.ShellRejoin(paneID, descentID))
		a.navReEngage(paneID, descentID)
	}
}

// mirrorShell snapshots a live terminal into the tile's preview cache. A
// park's is synchronous, since its own pane draws the preview at once; a
// repaint's is canvas.toBlob's, which encodes off the main thread.
func (a *App) mirrorShell(conn *shellStreamConn, now bool) {
	if conn.closed {
		return
	}
	a.see(func(e *e2e) { e.shellMirrorPasses++ })
	if conn.encoded == nil && !now {
		a.encodeShellLater(conn)
		return
	}
	conn.snaps++
	if jpeg := a.snapshotShell(conn); jpeg != nil {
		a.views.urlPreview.PutWildcard(conn.tileID, jpeg, func() { a.scheduleDraw(traceevent.WhyMirror) })
	}
}

// encodeShellLater mirrors the frame on the canvas through toBlob. The JPEG
// lands unless the terminal closed or a newer snapshot began meanwhile, and
// the stats count the main thread's share: the calls, not the encode.
func (a *App) encodeShellLater(conn *shellStreamConn) {
	canvas := shellContentCanvas(conn.container)
	if !canvas.Truthy() {
		return
	}
	a.see(func(e *e2e) { e.shellEncodes++ })
	conn.snaps++
	snap, frame := conn.snaps, conn.frame
	perf := js.Global().Get("performance")
	var spent float64
	timed := func(f func()) {
		start := perf.Call("now").Float()
		f()
		spent += perf.Call("now").Float() - start
	}
	fail := func(reason string) { a.reportErr(errsurface.Error, "shell", "shell preview encode failed: "+reason) }
	var onBlob js.Func
	onBlob = js.FuncOf(func(_ js.Value, args []js.Value) any {
		onBlob.Release()
		if len(args) == 0 || !args[0].Truthy() {
			fail("no image")
			return nil
		}
		var buf js.Value
		timed(func() { buf = args[0].Call("arrayBuffer") })
		settle(buf, func(ab js.Value) {
			var jpeg []byte
			timed(func() {
				u8 := js.Global().Get("Uint8Array").New(ab)
				jpeg = make([]byte, u8.Get("length").Int())
				js.CopyBytesToGo(jpeg, u8)
			})
			conn.work.Mirror.Add(spent, len(jpeg))
			a.totals.ShellMirror.Add(spent, len(jpeg))
			if conn.closed || snap != conn.snaps {
				return
			}
			if frame == conn.frame {
				conn.encoded = jpeg
			}
			a.views.urlPreview.PutWildcard(conn.tileID, jpeg, func() { a.scheduleDraw(traceevent.WhyMirror) })
		}, fail)
		return nil
	})
	timed(func() { canvas.Call("toBlob", onBlob, "image/jpeg", 0.85) })
}

// parkShellOverlay takes the overlay off screen, snapshotting the preview first.
func (a *App) parkShellOverlay(conn *shellStreamConn) {
	if conn.shown {
		a.mirrorShell(conn, true)
	}
	conn.shown = false
	conn.container.Get("style").Set("display", "none")
	a.resetLocalEcho(conn)
}

// termTheme is xterm's palette, the canvas's three roles. A frozen preview
// keeps the theme it was captured in: rewriting a stored blob for a view
// preference would change bytes the user did not touch.
func (a *App) termTheme() js.Value {
	th := js.Global().Get("Object").New()
	th.Set("background", a.pal.Bg)
	th.Set("foreground", a.pal.TextFg)
	th.Set("cursor", a.pal.ShellCursor)
	return th
}

// closeShellStream is the freeze path: capture, post, detach the tmux client.
// The capture is recorded under why (traceevent.Capture*).
func (a *App) closeShellStream(paneID string, freeze bool, why string) {
	conn := a.shellConnFor(paneID)
	if conn == nil {
		return
	}
	conn.closed = true
	a.emit(traceevent.ShellClose(paneID, conn.tileID, freeze, conn.work))
	start := nowMs()
	jpegBytes := a.snapshotShell(conn)
	a.emit(a.totals.Capture(paneID, conn.tileID, why, nowMs()-start, len(jpegBytes), freeze))
	if freeze && jpegBytes != nil {
		tileID := conn.tileID
		// A wildcard: the blob id is unknown until SetShellPreview returns.
		a.views.urlPreview.PutWildcard(tileID, jpegBytes, func() { a.scheduleDraw(traceevent.WhyMirror) })
		a.postShellPreview(tileID, conn.anchor, slices.Clone(conn.path), jpegBytes, nil, nil)
	}
	a.shells.Close(conn.key)
	a.releaseShellStream(paneID, conn)
}

// freezeShellPaneByIntent runs the bar circle's freeze on a live shell. The
// tmux keeps running: a freeze is a screenshot, not a kill.
func (a *App) freezeShellPaneByIntent(p *pane.Pane) {
	t, ok := a.descendedTile(p)
	if !ok || rpc.DescentOf(t) != rpc.DescentShell {
		return
	}
	a.postFrozen(t, true, func() {
		// A freeze still owed is the outbox's business.
		a.closeShellStream(p.ID, true, traceevent.CaptureFreeze)
		a.draw(traceevent.WhyLive)
	})
}

// mouseTrackingMode reads xterm's mouse tracking mode: "none" for none, ""
// when the terminal cannot answer.
func mouseTrackingMode(term js.Value) string {
	if !term.Truthy() {
		return ""
	}
	modes := term.Get("modes")
	if !modes.Truthy() {
		return ""
	}
	m := modes.Get("mouseTrackingMode")
	if m.Type() != js.TypeString {
		return ""
	}
	return m.String()
}

// modifierHeld reports a modifier on a mouse event: the escape hatch from a
// mouse-tracking application.
func modifierHeld(ev js.Value) bool {
	return ev.Get("altKey").Truthy() || ev.Get("shiftKey").Truthy() ||
		ev.Get("ctrlKey").Truthy() || ev.Get("metaKey").Truthy()
}

// releaseAll releases installed handlers; one never given is the zero
// js.Func and must not be released.
func releaseAll(fns ...js.Func) {
	for _, f := range fns {
		if f.Truthy() {
			f.Release()
		}
	}
}

func (a *App) releaseShellStream(paneID string, conn *shellStreamConn) {
	if pl, ok := a.localIf(paneID); ok && pl.shellConn == conn {
		pl.shellConn = nil
	}
	a.closeLocalEcho(conn)
	// Dispose first, so xterm's listeners do not fire on a removed element.
	releaseAll(conn.onData, conn.onResize, conn.onMouse, conn.onLinkProvide,
		conn.onLinkActivate, conn.onLinkHover, conn.onLinkLeave, conn.onOSCURL,
		conn.onRender, conn.onParsed)
	releaseAll(conn.mouseFns...)
	releaseAll(conn.touchFns...)
	if a.touchDownTarget.Truthy() && a.touchDownTarget.Equal(conn.container) {
		a.touchDownTarget = js.Value{}
	}
	if conn.term.Truthy() {
		conn.term.Call("dispose")
	}
	if conn.container.Truthy() {
		if parent := conn.container.Get("parentNode"); parent.Truthy() {
			parent.Call("removeChild", conn.container)
		}
	}
}

// syncShellOverlayPosition tracks every live shell overlay to its pane rect.
func (a *App) syncShellOverlayPosition() {
	// The xterm div swallows input over its rect like a native url view, so it
	// parks by the same per-pane verdict.
	g := a.canvasGesture()
	rects := a.layoutPanes()
	for paneID, pl := range a.locals {
		conn := pl.shellConn
		if conn == nil {
			continue
		}
		if pane.ParkSurface(g, paneID) {
			a.parkShellOverlay(conn)
			continue
		}
		r, ok := rects[paneID]
		p := a.tree.FindPane(paneID)
		var contentID string
		if p != nil {
			contentID = p.ContentID()
		}
		// Park when the pane is not laid out, or is out of this stream's descent;
		// the stream stays alive.
		if pane.SurfaceOf(ok, contentID, conn.descentID) != pane.SurfaceShow {
			a.parkShellOverlay(conn)
			continue
		}
		cx, cy, cw, ch := paneContentBox(r)
		cb := pane.Rect{X: cx, Y: cy, W: cw, H: ch}
		if cb.W < 1 || cb.H < 1 {
			a.parkShellOverlay(conn)
			continue
		}
		style := conn.container.Get("style")
		style.Set("display", "block")
		conn.shown = true
		setBoundsPx(style, cb.X, cb.Y, cb.W, cb.H)
		a.sight.Live(paneID, sight.Live{Kind: sight.LiveTerminal, Rect: sight.Rect(cb)})
		// Re-fit only when an input changed; see lastFit*.
		fontPx := 0
		if fs := conn.term.Get("options").Get("fontSize"); fs.Truthy() {
			fontPx = fs.Int()
		}
		if conn.fitAddon.Truthy() &&
			(cb.W != conn.lastFitW || cb.H != conn.lastFitH || fontPx != conn.lastFitFont) {
			conn.lastFitW, conn.lastFitH, conn.lastFitFont = cb.W, cb.H, fontPx
			conn.fitAddon.Call("fit")
		}
	}
}

func (a *App) snapshotShell(conn *shellStreamConn) []byte {
	if conn.encoded != nil {
		return conn.encoded
	}
	a.see(func(e *e2e) { e.shellEncodes++; e.shellSyncEncodes++ })
	perf := js.Global().Get("performance")
	start := perf.Call("now").Float()
	conn.encoded = snapshotShellCanvas(conn.container)
	if conn.encoded != nil {
		ms := perf.Call("now").Float() - start
		conn.work.Mirror.Add(ms, len(conn.encoded))
		a.totals.ShellMirror.Add(ms, len(conn.encoded))
	}
	return conn.encoded
}

func snapshotShellCanvas(container js.Value) []byte {
	if !container.Truthy() {
		return nil
	}
	canvas := shellContentCanvas(container)
	if !canvas.Truthy() {
		return nil
	}
	dataURL := canvas.Call("toDataURL", "image/jpeg", 0.85)
	if !dataURL.Truthy() {
		return nil
	}
	// Decoded in Go; see shellconn.DecodeJPEGDataURL.
	out, ok := shellconn.DecodeJPEGDataURL(dataURL.String())
	if !ok {
		return nil
	}
	return out
}

// postShellPreview sends the captured JPEG to the tile's leaf grid; then and
// done are write's.
func (a *App) postShellPreview(tileID, anchor string, path []string, jpeg []byte, then, done func()) {
	// A capture is no claim and bumps no version, so a racing close cannot
	// refuse it. It rides the row's chain, so an ephemeral visit's delete
	// follows it.
	req := &gridwellv1.SetTileRequest{TileId: tileID,
		Tile: &gridwellv1.Tile{Kind: rpc.KindShell}, Preview: jpeg}
	a.post(write{
		label: "SetShellPreview", gid: a.gridIDForPathFrom(anchor, path), id: tileID, chain: tileID,
		source: "shell", failText: "shell preview save failed",
		call: func(ctx context.Context) error {
			_, err := a.cl.SetTile(ctx, req)
			if err != nil {
				shellLog("SetShellPreview tile=%s err=%v", tileID, err)
			}
			return err
		},
		then: then,
		done: done,
	})
}

// deleteCall is DeleteTile as a write's call. A tmux the delete left
// running is told, though the delete itself landed.
func (a *App) deleteCall(req *gridwellv1.DeleteTileRequest) func(context.Context) error {
	return func(ctx context.Context) error {
		resp, err := a.cl.DeleteTile(ctx, req)
		if left := resp.GetTmuxLeft(); left != "" {
			a.reportErr(errsurface.Error, "shell", "deleted, but "+left)
		}
		return err
	}
}
