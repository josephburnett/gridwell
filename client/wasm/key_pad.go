//go:build js && wasm

package main

import (
	"syscall/js"

	"github.com/josephburnett/gridwell/client/barslot"
	"github.com/josephburnett/gridwell/client/dragdrop"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/client/shellconn"
	"github.com/josephburnett/gridwell/client/traceevent"
)

// keyPad is the open key pad (shellconn.Pad), over the shell it was opened
// for. It stays until its button's next press (Joe, 2027-01-01: "open until i
// close it") or until the button is another's or gone.
type keyPad struct {
	conn *shellStreamConn
	el   js.Value
	off  []func()
}

// toggleKeyPad opens or closes the pad on p's live shell.
func (a *App) toggleKeyPad(p *pane.Pane) {
	if why := dragdrop.PadRefusal(a.pressDevice()); why != "" {
		a.agentTold(why)
		return
	}
	if a.overlays.keyPad != nil {
		a.closeKeyPad()
	} else {
		a.openKeyPad(a.shellConnFor(p.ID))
	}
	a.draw(traceevent.WhyPress)
}

func (a *App) openKeyPad(conn *shellStreamConn) {
	// Over the terminal and its echo, under the rename input and every modal.
	el := a.element("div", "gw-key-pad", map[string]string{"position": "absolute", "zIndex": "7",
		"width": pxf(shellconn.PadW), "height": pxf(shellconn.PadH), "borderRadius": "8px", "background": a.pal.MenuBg,
		"boxShadow":   "0 0 0 1px " + a.pal.Border + ", 0 8px 32px " + a.pal.CardShadow,
		"touchAction": "none", "userSelect": "none", "webkitUserSelect": "none"})
	// Uncancelled, a press takes the focus from the terminal and the phone
	// drops its keyboard.
	pad := &keyPad{conn: conn, el: el, off: []func(){listen(el, "mousedown", func(ev js.Value) { ev.Call("preventDefault") })}}
	for y, row := range shellconn.Pad {
		for x, k := range row {
			if k.ID == "" {
				continue
			}
			at := func(i int) string {
				return pxf(shellconn.PadGapPx + float64(i)*(shellconn.PadKeyPx+shellconn.PadGapPx))
			}
			key := a.element("div", "", map[string]string{"position": "absolute", "left": at(x), "top": at(y),
				"width": pxf(shellconn.PadKeyPx), "height": pxf(shellconn.PadKeyPx), "lineHeight": pxf(shellconn.PadKeyPx),
				"textAlign": "center", "borderRadius": "6px", "background": a.pal.Border, "color": a.pal.MenuItemHi,
				"fontSize": "15px", "fontFamily": "system-ui, sans-serif", "cursor": "pointer"})
			key.Get("dataset").Set("gwChoice", k.ID)
			key.Set("textContent", k.Label)
			pad.off = append(pad.off, listen(key, "pointerdown", func(js.Value) { a.pressPadKey(k) }))
			el.Call("appendChild", key)
		}
	}
	a.doc.Get("body").Call("appendChild", el)
	a.overlays.keyPad = pad
}

// pressPadKey types k into the pad's terminal as its keyboard would, through
// xterm's own input and so onData, or zooms its tile.
func (a *App) pressPadKey(k shellconn.PadKey) {
	if why := dragdrop.PadRefusal(a.pressDevice()); why != "" {
		a.agentTold(why)
		return
	}
	// The shell it was opened for, or none.
	a.syncKeyPad()
	if a.overlays.keyPad == nil {
		return
	}
	conn := a.overlays.keyPad.conn
	if k.Zoom != "" {
		a.contentZoomKeyIn(conn.paneID, k.Zoom)
		return
	}
	conn.term.Call("input", k.Data(conn.term.Get("modes").Get("applicationCursorKeysMode").Bool()), true)
}

// syncKeyPad places the open pad above its button, or closes it once the
// button is not its shell's. Every draw runs it, so the pad follows the bar a
// phone's keyboard moves.
func (a *App) syncKeyPad() {
	pad := a.overlays.keyPad
	if pad == nil {
		return
	}
	b, cx, cy := a.besideButton()
	if b != barslot.BesideKeys || a.shellConnFor(a.tree.FocusedPane().ID) != pad.conn {
		a.closeKeyPad()
		return
	}
	x, y := shellconn.PadAt(cx+plusButtonRadius, cy-plusButtonRadius, a.width)
	pad.el.Get("style").Set("left", pxf(x))
	pad.el.Get("style").Set("top", pxf(y))
}

func (a *App) closeKeyPad() {
	for _, off := range a.overlays.keyPad.off {
		off()
	}
	a.overlays.keyPad.el.Call("remove")
	a.overlays.keyPad = nil
}
