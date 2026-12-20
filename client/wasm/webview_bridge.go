//go:build js && wasm

package main

import (
	"encoding/base64"
	"syscall/js"

	"github.com/josephburnett/gridwell/client/cadence"
	"github.com/josephburnett/gridwell/client/caps"
	"github.com/josephburnett/gridwell/client/errsurface"
	"github.com/josephburnett/gridwell/client/gesture"
	"github.com/josephburnett/gridwell/client/traceevent"
	"github.com/josephburnett/gridwell/client/urlview"
)

// The wasm-side way to the Electron main process's native URL-tile
// machinery, exposed by the preload as window.gridwell. In a plain browser it
// is absent and URL tiles show their frozen preview.

// bridge returns the window.gridwell object, not Truthy on a non-Electron
// host.
func bridge() js.Value { return js.Global().Get("gridwell") }

// bridgeCaps reads the host's own declaration of which bridge halves it
// implements. A missing bridge, or one declaring nothing, is a plain browser.
// Shells are not on the list: the PTY rides the web API.
func bridgeCaps() caps.Bridge {
	g := bridge()
	if !g.Truthy() {
		return caps.NoBridge()
	}
	c := g.Get("caps")
	if !c.Truthy() {
		return caps.NoBridge()
	}
	return caps.Bridge{
		LiveURL:    c.Get("liveUrl").Truthy(),
		ChoiceMenu: c.Get("choiceMenu").Truthy(),
		Trace:      c.Get("trace").Truthy(),
	}
}

// coarsePointer is caps.Caps.Coarse, read from the page.
func coarsePointer() bool {
	mq := js.Global().Get("matchMedia")
	return mq.Truthy() && js.Global().Call("matchMedia", "(pointer: coarse)").Get("matches").Truthy()
}

// viewBounds is a content-box rectangle in CSS px, what panebox.ContentBox
// produces and WebContentsView.setBounds consumes.
type viewBounds struct {
	X, Y, W, H float64
}

func (b viewBounds) toJS() js.Value {
	o := js.Global().Get("Object").New()
	o.Set("x", b.X)
	o.Set("y", b.Y)
	o.Set("width", b.W)
	o.Set("height", b.H)
	return o
}

// bridgeCall invokes one bridge verb and routes what the promise says. Every
// verb goes through here because every one can reject, and a bare g.Call
// would drop that while the wasm went on believing the pane is live. onFail
// runs after the notice, for a caller that must undo its own optimism.
func (a *App) bridgeCall(g js.Value, method string, args js.Value, onOK func(js.Value), onFail func()) {
	promise := g.Call(method, args)
	if promise.Type() != js.TypeObject || promise.Get("then").Type() != js.TypeFunction {
		// A bridge half that returns nothing has no verdict to wait for.
		if onOK != nil {
			onOK(js.Undefined())
		}
		return
	}
	settle(promise, func(res js.Value) {
		if onOK != nil {
			onOK(res)
		}
	}, func(reason string) {
		// The same source main's own failures report under, so a native
		// failure reads the same whichever side noticed it.
		a.reportErr(errsurface.Error, "electron:webview", method+" failed: "+reason)
		if onFail != nil {
			onFail()
		}
	})
}

// settle runs ok with what promise resolves to, or fail with why it rejected.
// The two-argument then(onFulfilled, onRejected) is what makes exactly one arm
// fire; chained .then(a).catch(b) would run the catch arm after a throw in
// the fulfilled one, releasing twice.
func settle(promise js.Value, ok func(js.Value), fail func(reason string)) {
	var then, catch js.Func
	release := func() { then.Release(); catch.Release() }
	then = js.FuncOf(func(_ js.Value, p []js.Value) any {
		defer release()
		res := js.Undefined()
		if len(p) > 0 {
			res = p[0]
		}
		ok(res)
		return nil
	})
	catch = js.FuncOf(func(_ js.Value, p []js.Value) any {
		defer release()
		reason := "rejected"
		if len(p) > 0 {
			reason = rejectionText(p[0])
		}
		fail(reason)
		return nil
	})
	promise.Call("then", then, catch)
}

// bridgeRightForwardEnded tells main the gesture forward id armed is over, so
// it stops following the view; see rightDragState.forward.
func (a *App) bridgeRightForwardEnded(id int) {
	a.bridgeVerb("rightForwardEnded", map[string]any{"id": id}, nil, nil)
}

// bridgeVerb is the one call shape: the fields become the verb's single
// argument object, and false says there is no bridge, which a caller whose
// promise carries a payload must answer for itself.
func (a *App) bridgeVerb(method string, fields map[string]any,
	onOK func(js.Value), onFail func()) bool {
	g := bridge()
	if !g.Truthy() {
		return false
	}
	args := js.Global().Get("Object").New()
	for k, v := range fields {
		args.Set(k, v)
	}
	a.bridgeCall(g, method, args, onOK, onFail)
	return true
}

// rejectionText renders a promise rejection reason for the notice row.
func rejectionText(v js.Value) string {
	if v.Type() == js.TypeObject {
		if m := v.Get("message"); m.Type() == js.TypeString {
			return m.String()
		}
	}
	if v.Type() == js.TypeString {
		return v.String()
	}
	return js.Global().Get("String").Invoke(v).String()
}

// bridgePlace asks main to create or attach a WebContentsView for paneID, on
// the one host-local session. onFail runs when main refuses: no view exists,
// so the caller's live handle must go.
func (a *App) bridgePlace(paneID, tileID string, gen urlview.Gen, url string, b viewBounds, contentZoom float64, history string, hidden bool, onFail func()) {
	a.bridgeVerb("placeWebview", map[string]any{
		"paneId":      paneID,
		"tileId":      tileID,
		"url":         url,
		"bounds":      b.toJS(),
		"contentZoom": contentZoom,
		"history":     history,
		"gen":         float64(gen),
		// This draw's gesture-hide verdict, so a view placed mid-drag or
		// under the + menu starts parked. The registry never guesses.
		"hidden": hidden,
	}, nil, onFail)
}

// bridgeMove hands the view on fromID to toID with its page: no reload. A nil
// b keeps the view's own bounds, for a pane not laid out yet. onFail runs when
// main has no view on fromID, so the caller's handle must go.
func (a *App) bridgeMove(fromID, toID string, b *viewBounds, hidden bool, onFail func()) {
	fields := map[string]any{
		"fromPaneId": fromID,
		"toPaneId":   toID,
		"hidden":     hidden,
	}
	if b != nil {
		fields["bounds"] = b.toJS()
	}
	a.bridgeVerb("moveWebview", fields, nil, onFail)
}

func (a *App) bridgeSetBounds(paneID string, b viewBounds) {
	a.bridgeVerb("setBounds", map[string]any{"paneId": paneID, "bounds": b.toJS()}, nil, nil)
}

// bridgeSetHidden parks and unparks the view so canvas overlays can paint
// where the native view would occlude.
func (a *App) bridgeSetHidden(paneID string, hidden bool) {
	a.bridgeVerb("setHidden", map[string]any{"paneId": paneID, "hidden": hidden}, nil, nil)
}

// bridgeSetKeyboard tells main the keyboard's owner: the pane whose live
// view's page it is, "" for the root. Main makes it true in the OS.
func (a *App) bridgeSetKeyboard(paneID string) {
	a.bridgeVerb("setKeyboard", map[string]any{"paneId": paneID}, nil, nil)
}

// bridgeSetZoom sets the tile's content_zoom on the live view. Main composes
// it with the min-width layout zoom by multiplying, so neither overwrites the
// other.
func (a *App) bridgeSetZoom(paneID string, zoom float64) {
	a.bridgeVerb("setZoom", map[string]any{"paneId": paneID, "zoom": zoom}, nil, nil)
}

// bridgeCapture asks main for the page on paneID, its frame, address, title
// and trail, tearing the view down when remove holds and keeping it live
// otherwise. got runs once, with nothing when main has no view or refuses, so
// an empty capture overwrites no good preview.
func (a *App) bridgeCapture(paneID string, remove bool, got func(jpeg []byte, url, title, history string)) {
	unreadable := "the capture of " + paneID + " for its copy was unreadable — the copy keeps the tile's old preview"
	if remove {
		unreadable = "the final capture of " + paneID + " was unreadable — the tile keeps its old preview"
	}
	args := map[string]any{"paneId": paneID}
	onOK := func(res js.Value) {
		jpeg, ok := decodeBase64(res.Get("jpegBase64"))
		if !ok {
			a.reportErr(errsurface.Error, "electron:webview", unreadable)
		}
		got(jpeg, jsString(res.Get("url")), jsString(res.Get("title")), jsString(res.Get("history")))
	}
	onFail := func() { got(nil, "", "", "") }
	// Each verb is spelled whole for webview-vocabulary.test.ts.
	ok := false
	if remove {
		ok = a.bridgeVerb("removeWebview", args, onOK, onFail)
	} else {
		ok = a.bridgeVerb("snapshotWebview", args, onOK, onFail)
	}
	if !ok {
		onFail()
	}
}

// bridgeSetMirrored replaces the set of live panes main's mirror pump
// captures; empty stops it.
func (a *App) bridgeSetMirrored(paneIDs []string) {
	ids := make([]any, len(paneIDs))
	for i, id := range paneIDs {
		ids[i] = id
	}
	a.bridgeVerb("setMirrored", map[string]any{"paneIds": js.ValueOf(ids)}, nil, nil)
}

// bridgeGoBack is the bar slot's back button.
func (a *App) bridgeGoBack(paneID string) {
	a.bridgeVerb("goBack", map[string]any{"paneId": paneID}, nil, nil)
}

// bridgeReload loads addr in the pane's live view.
func (a *App) bridgeReload(paneID, addr string) {
	a.bridgeVerb("reload", map[string]any{"paneId": paneID, "url": addr}, nil, nil)
}

// bridgeShowMenu pops the live view's pane menu from the bar circle's
// right-click, the one way to it: a right-click on the page is the page's.
func (a *App) bridgeShowMenu(paneID string) {
	a.bridgeVerb("showMenu", map[string]any{"paneId": paneID}, nil, nil)
}

// installWebviewListeners registers the main-to-renderer push handlers.
// Frames update the per-tile preview cache, so every other pane showing the
// tile reflects live navigation.
func (a *App) installWebviewListeners() {
	g := bridge()
	if !g.Truthy() {
		return
	}
	for _, l := range []struct {
		name string
		fn   func(ev js.Value)
	}{
		{"onFrame", func(ev js.Value) {
			// An unreadable preview frame is the same as none: the next one
			// replaces it, and the tile keeps the preview it had until then.
			if jpeg, _ := decodeBase64(ev.Get("jpegBase64")); len(jpeg) > 0 {
				a.totals.URLMirror.Add(ev.Get("ms").Float(), len(jpeg))
				a.views.urlPreview.PutWildcard(jsString(ev.Get("tileId")), jpeg, func() { a.scheduleDraw(traceevent.WhyMirror) })
			}
		}},
		{"onChanged", func(ev js.Value) {
			if v := a.urlViewFor(jsString(ev.Get("paneId"))); v != nil {
				v.fresh.Change()
				a.freshenURL(v)
			}
		}},
		{"onNav", func(ev js.Value) {
			tileID := jsString(ev.Get("tileId"))
			url := jsString(ev.Get("url"))
			title := jsString(ev.Get("title"))
			if url == "" {
				return
			}
			// The unload beacon reads navDirty and lastTitle, because it
			// cannot wait for the bridge's freeze reply.
			for _, pl := range a.locals {
				if pl.urlView != nil && pl.urlView.tileID == tileID {
					pl.urlView.navDirty = true
					pl.urlView.lastTitle = title
					a.noteLandedAddress(pl.urlView, url)
				}
			}
			// A redirect chain or a burst of in-page hops writes where it
			// settles, once.
			a.persist.sched.urlAddress.Arm(cadence.URLAddressMs)
			a.draw(traceevent.WhyLive)
		}},
		// The native view owns every press over it, so main names its pane
		// and its point in canvas coords.
		{"onPress", func(ev js.Value) {
			// A hand's press on a view takes the screen back as one on the
			// page does; one main injected for an agent is the agent's.
			agent := ev.Get("agent").Truthy()
			if a.hold.TakesBack(!agent) {
				a.takeBack("view press")
			}
			a.asAgent(agent, func() {
				a.onViewPress(viewPress{paneID: jsString(ev.Get("paneId")), pointerReport: jsPointer(ev), agent: agent}, ev.Get("button").Int())
			})
		}},
		// The view says its last right press became a drag.
		{"onRightForward", func(ev js.Value) {
			a.onForwardedRightDown(ev.Get("id").Int(), jsPointer(ev))
		}},
		// A live view heard the pointer while a gesture is in flight
		// (tellGesture), as the canvas's own mousemove does.
		{"onPointer", func(ev js.Value) {
			if r := jsPointer(ev); r.at && a.hearsPointer(!ev.Get("agent").Truthy()) {
				a.pointerAt(r.sx, r.sy, r.held, "live view")
			}
		}},
		// The rest of that drag, which the view keeps; a canvas duplicate is harmless.
		{"onRightMoveForward", func(ev js.Value) {
			a.moveTo(ev.Get("x").Float(), ev.Get("y").Float())
		}},
		{"onRightUpForward", func(ev js.Value) {
			a.finishRelease(gesture.FinishRightDrag, ev.Get("x").Float(), ev.Get("y").Float())
		}},
		// The page tried to open a new window. Main denies the popup and
		// forwards the url, and the link opens as an ephemeral visit below.
		{"onOpenBelow", func(ev js.Value) {
			a.openLinkBelow(jsString(ev.Get("paneId")), jsString(ev.Get("url")))
		}},
		// "Freeze Page" in the circle's menu over a live view.
		{"onFreezeURL", func(ev js.Value) {
			a.freezeURLPaneByIntent(jsString(ev.Get("paneId")))
		}},
		// The window-level keydown never fires while a live view owns OS
		// keyboard focus, so main relays the chord keyed by pane.
		{"onZoomKey", func(ev js.Value) {
			a.see(func(e *e2e) { e.zoomKeyRelays++ })
			a.contentZoomKeyFromView(jsString(ev.Get("paneId")), jsString(ev.Get("key")))
		}},
		// Esc while a parked view holds OS keyboard focus; see cancelGesture.
		{"onEscapeKey", func(ev js.Value) {
			if a.hold.TakesBack(true) {
				a.takeBack("view key")
			}
			a.cancelGesture(true, false)
		}},
		// A view that ended in main with no remove: a page that closed
		// itself or a renderer that died. Nothing is left to capture; main's
		// notice says why.
		{"onViewGone", func(ev js.Value) {
			if v := a.urlViewFor(jsString(ev.Get("paneId"))); v != nil && urlview.GoneEnds(v.gen, jsGen(ev.Get("gen"))) {
				a.dropURLView(v.paneID, v)
			}
		}},
		// Main reports every webview, session and sidecar failure over this
		// one channel, into the same error surface every other failure path
		// uses.
		{"onError", func(ev js.Value) {
			a.reportErr(noticeSeverity(ev.Get("severity")), jsString(ev.Get("source")), jsString(ev.Get("message")))
		}},
	} {
		fn := l.fn
		// Listeners live for the lifetime of the app, so no Release.
		g.Call(l.name, js.FuncOf(func(_ js.Value, p []js.Value) any {
			fn(p[0])
			return nil
		}))
	}
}

// noticeSeverity reads main's own verdict on a notice. ipc.ts NoticeSeverity
// owns the spelling; anything else is an error, so no notice can be quieted by
// a name this binary does not know.
func noticeSeverity(v js.Value) errsurface.Severity {
	if jsString(v) == "info" {
		return errsurface.Info
	}
	return errsurface.Error
}

// decodeBase64 reads a bridge frame. ok is false only for bytes that are
// not base64: an absent frame is nil and ok, since the bridge sends none for
// a page that never painted.
func decodeBase64(v js.Value) ([]byte, bool) {
	s := jsString(v)
	if s == "" {
		return nil, true
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, false
	}
	return b, true
}

// jsGen reads a urlview.Gen off the bridge; anything but a number is the zero
// Gen, which names no view.
func jsGen(v js.Value) urlview.Gen {
	if v.Type() != js.TypeNumber {
		return 0
	}
	return urlview.Gen(v.Float())
}

// jsPointer reads a PointerReport off the bridge: what is held is known only
// when it carries buttons.
func jsPointer(ev js.Value) pointerReport {
	x, y, b := ev.Get("x"), ev.Get("y"), ev.Get("buttons")
	if x.Type() != js.TypeNumber || y.Type() != js.TypeNumber {
		return pointerReport{}
	}
	r := pointerReport{sx: x.Float(), sy: y.Float(), at: true}
	if b.Type() == js.TypeNumber {
		r.held = gesture.Report{Buttons: b.Int(), Known: true}
	}
	return r
}

func jsString(v js.Value) string {
	if v.Type() != js.TypeString {
		return ""
	}
	return v.String()
}
