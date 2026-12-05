//go:build js && wasm

package main

import (
	"math"
	"slices"
	"strconv"
	"syscall/js"

	"github.com/josephburnett/gridwell/client/shellconn"
	"github.com/josephburnett/gridwell/client/traceevent"
)

// localEchoTerm is a live terminal as shellconn.LocalEcho reads it: the
// guesses' row is an xterm marker, which follows the row through a scroll.
type localEchoTerm struct{ conn *shellStreamConn }

func (t localEchoTerm) Cols() int { return t.conn.term.Get("cols").Int() }

func (t localEchoTerm) Cursor() (int, bool) {
	buf := t.conn.term.Get("buffer").Get("active")
	line, ok := t.row()
	return buf.Get("cursorX").Int(), ok && line == buf.Get("baseY").Int()+buf.Get("cursorY").Int()
}

func (t localEchoTerm) Cell(col int) (string, bool) {
	n, ok := t.row()
	if !ok {
		return "", false
	}
	line := t.conn.term.Get("buffer").Get("active").Call("getLine", n)
	if !line.Truthy() {
		return "", false
	}
	if cell := line.Call("getCell", col); cell.Truthy() {
		return cell.Call("getChars").String(), true
	}
	return "", true
}

func (t localEchoTerm) row() (int, bool) {
	m := t.conn.echoRow
	if !m.Truthy() || m.Get("isDisposed").Bool() {
		return 0, false
	}
	return m.Get("line").Int(), true
}

// openLocalEcho gives a terminal its overlay, a canvas inside xterm's screen
// so it scrolls and hides with it, and never xterm's own canvas, which a
// capture reads.
func (a *App) openLocalEcho(conn *shellStreamConn) {
	conn.echo = shellconn.NewLocalEcho()
	conn.echoNode = a.element("canvas", "", map[string]string{"position": "absolute", "left": "0", "top": "0",
		"display": "none", "pointerEvents": "none", "zIndex": "6"})
	conn.echoNode.Set("className", "gw-local-echo")
	opaque := js.Global().Get("Object").New()
	opaque.Set("alpha", false)
	opaque.Set("willReadFrequently", true)
	conn.echoInk = a.doc.Call("createElement", "canvas").Call("getContext", "2d", opaque)
	if screen := conn.container.Call("querySelector", ".xterm-screen"); screen.Truthy() {
		screen.Call("appendChild", conn.echoNode)
	}
	conn.onParsed = js.FuncOf(func(js.Value, []js.Value) any {
		conn.echo.Output(nowMs(), localEchoTerm{conn})
		a.drawLocalEcho(conn)
		return nil
	})
	conn.term.Call("onWriteParsed", conn.onParsed)
}

func (a *App) localEchoKey(conn *shellStreamConn, data string) {
	if conn.echo.Pending() == 0 {
		if conn.echoRow.Truthy() {
			conn.echoRow.Call("dispose")
		}
		conn.echoRow = conn.term.Call("registerMarker", 0)
	}
	conn.echo.Key(data, nowMs(), localEchoTerm{conn})
	a.drawLocalEcho(conn)
}

// resetLocalEcho drops every guess: see shellconn.LocalEcho.Reset.
func (a *App) resetLocalEcho(conn *shellStreamConn) {
	if conn.echo != nil {
		conn.echo.Reset()
		a.drawLocalEcho(conn)
	}
}

// drawLocalEcho draws what the guesses say now, traces what they owe and
// arms their next deadline.
func (a *App) drawLocalEcho(conn *shellStreamConn) {
	now := nowMs()
	if flip, summary := conn.echo.Owed(); flip || summary {
		a.emit(traceevent.LocalEcho(conn.paneID, conn.tileID, conn.echo.Stats(), flip))
	}
	if due, ok := conn.echo.Next(now); ok && (conn.echoDue == 0 || due < conn.echoDue) {
		conn.echoDue = due
		setTimeoutMs(int(due-now)+1, func() {
			if conn.closed || conn.echoDue != due {
				return
			}
			conn.echoDue = 0
			conn.echo.Tick(nowMs())
			a.drawLocalEcho(conn)
		})
	}
	ov := conn.echo.Overlay(now)
	if slices.Equal(ov.Cells, conn.echoShown.Cells) && ov.Cursor == conn.echoShown.Cursor {
		return
	}
	conn.echoShown = ov
	if len(ov.Cells) > 0 {
		a.see(func(e *e2e) { e.localEchoDraws++ })
	}
	a.placeLocalEcho(conn)
}

// placeLocalEcho paints the guesses as xterm's WebGL renderer paints a cell
// into its glyph atlas: on an opaque software canvas, where Chromium may use
// subpixel antialiasing as the host's fontconfig says and a transparent one
// never does, the cell's background, then the character in the terminal's
// font at its device size, its ideographic baseline on the cell's bottom
// edge. That edge is the glyph box's because the terminal's lineHeight and
// letterSpacing are left at 1 and 0. The inked cells are then copied onto
// the overlay, a canvas of the terminal canvas's device pixels.
func (a *App) placeLocalEcho(conn *shellStreamConn) {
	cv, ov := conn.echoNode, conn.echoShown
	line, ok := localEchoTerm{conn}.row()
	screen := cv.Get("parentNode")
	style := cv.Get("style")
	if len(ov.Cells) == 0 || !ok || !screen.Truthy() {
		style.Set("display", "none")
		return
	}
	dpr := js.Global().Get("devicePixelRatio").Float()
	w, h := math.Round(screen.Get("clientWidth").Float()*dpr), math.Round(screen.Get("clientHeight").Float()*dpr)
	cssW, cssH := pxf(w/dpr), pxf(h/dpr)
	if term := screen.Call("querySelector", "canvas:not(.gw-local-echo)"); term.Truthy() {
		w, h = term.Get("width").Float(), term.Get("height").Float()
		cssW, cssH = term.Get("style").Get("width").String(), term.Get("style").Get("height").String()
	}
	if cv.Get("width").Float() != w || cv.Get("height").Float() != h {
		cv.Set("width", w)
		cv.Set("height", h)
	}
	style.Set("width", cssW)
	style.Set("height", cssH)
	cw, ch := w/conn.term.Get("cols").Float(), h/conn.term.Get("rows").Float()
	y := float64(line-conn.term.Get("buffer").Get("active").Get("viewportY").Int()) * ch
	opts := conn.term.Get("options")
	size := opts.Get("fontSize").Float() * dpr
	ink := conn.echoInk
	if c := ink.Get("canvas"); c.Get("width").Float() != w || c.Get("height").Float() != math.Ceil(ch) {
		c.Set("width", w)
		c.Set("height", math.Ceil(ch))
	}
	ink.Set("fillStyle", a.pal.Bg)
	ink.Call("fillRect", 0, 0, w, ch)
	ink.Set("font", opts.Get("fontWeight").String()+" "+strconv.FormatFloat(size, 'f', -1, 64)+"px "+opts.Get("fontFamily").String())
	ink.Set("textBaseline", "ideographic")
	// The cells are clipped, then inked: a glyph overhangs its cell, the
	// terminal's left neighbour's into the first.
	ink.Call("save")
	ink.Call("beginPath")
	first := ov.Cells[0].Col
	for _, c := range ov.Cells {
		ink.Call("rect", float64(c.Col)*cw, 0, cw, ch)
		first = min(first, c.Col)
	}
	ink.Call("clip")
	ink.Set("fillStyle", a.pal.TextFg)
	if left, _ := (localEchoTerm{conn}).Cell(first - 1); first > 0 {
		ink.Call("fillText", left, float64(first-1)*cw, ch)
	}
	for _, c := range ov.Cells {
		x := float64(c.Col) * cw
		ink.Call("fillText", c.Text, x, ch)
		if c.Underline {
			lw := max(1, math.Floor(size/15))
			ink.Call("fillRect", x, ch-lw, cw, lw)
		}
	}
	ink.Call("restore")
	g := cv.Call("getContext", "2d")
	g.Call("clearRect", 0, 0, w, h)
	for _, c := range ov.Cells {
		x := float64(c.Col) * cw
		g.Call("drawImage", ink.Get("canvas"), x, 0, cw, ch, x, y, cw, ch)
	}
	if !slices.ContainsFunc(ov.Cells, func(c shellconn.LocalEchoCell) bool { return c.Col == ov.Cursor }) {
		g.Set("fillStyle", a.pal.ShellCursor)
		g.Call("fillRect", float64(ov.Cursor)*cw, y, cw, ch)
	}
	style.Set("display", "block")
}

// closeLocalEcho traces the attachment's summary; the overlay goes with the
// terminal's element.
func (a *App) closeLocalEcho(conn *shellStreamConn) {
	if conn.echo != nil && conn.echo.Stats().Made > 0 {
		a.emit(traceevent.LocalEcho(conn.paneID, conn.tileID, conn.echo.Stats(), false))
	}
}
