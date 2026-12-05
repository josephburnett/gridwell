//go:build js && wasm

package main

import (
	"github.com/josephburnett/gridwell/client/traceevent"
	"strconv"
	"syscall/js"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/cadence"
	"github.com/josephburnett/gridwell/client/errsurface"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/client/panebox"
	"github.com/josephburnett/gridwell/client/textedit"
)

// pxf is the one place the overlay code turns a float coordinate into a CSS
// style value.
func pxf(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) + "px" }

// element makes a DOM element with its id, none for "", and inline style.
func (a *App) element(tag, id string, style map[string]string) js.Value {
	e := a.doc.Call("createElement", tag)
	if id != "" {
		e.Set("id", id)
	}
	st := e.Get("style")
	for k, v := range style {
		st.Set(k, v)
	}
	return e
}

func setBoundsPx(style js.Value, left, top, width, height float64) {
	style.Set("left", pxf(left))
	style.Set("top", pxf(top))
	style.Set("width", pxf(width))
	style.Set("height", pxf(height))
}

// scheduleFileSave no-ops when a save is already pending, so every keystroke
// can call it.
func (a *App) scheduleFileSave() {
	a.persist.sched.textSave.Arm(cadence.TextSaveMs)
}

// textFitZoom returns the parent zoom at which the text tile's cell footprint
// exactly fits pane rect r's inner box. It fits by the min of the dimension
// ratios, not the max, because the binding dimension is what limits live
// content, so preview text fills the tile at the same fraction.
func textFitZoom(r pane.Rect, fileW, fileH int64) float64 {
	return panebox.FitZoom(r, fileW, fileH, textSideInset, cellPx)
}

// textInnerBox returns the screen rectangle of a text-focused pane's inner
// reading area. The painter, the markdown renderer, the textarea positioner
// and the click hit-test all use it, so "inside" means the same to all of
// them. URL tiles use paneContentBox instead.
func textInnerBox(r pane.Rect) (x, y, w, h float64) {
	b := panebox.InnerBox(r, textSideInset)
	return b.X, b.Y, b.W, b.H
}

// paneContentBox returns the rectangle a live surface, and its parked fallback
// capture, occupies in pane rect r: the pane minus the outline. The one bar sits
// below every pane, so web content fills this edge to edge.
func paneContentBox(r pane.Rect) (x, y, w, h float64) {
	b := panebox.ContentBox(r, paneBorderPx)
	return b.X, b.Y, b.W, b.H
}

func pointInPaneContent(r pane.Rect, sx, sy float64) bool {
	return panebox.PointInContent(r, paneBorderPx, sx, sy)
}

func pointInFileInner(r pane.Rect, sx, sy float64) bool {
	return panebox.PointInInner(r, textSideInset, sx, sy)
}

// claimTextPress is installOverlayMouse's claim for the overlays over a text
// descent: the editor, the rendered view and the file view. The left button
// is the overlay's, for the caret, a selection, a link or a checkbox, except
// at the edge, where the pane has no margin left to click and the press
// ascends.
func (a *App) claimTextPress(ev js.Value, sx, sy float64) bool {
	if ev.Get("button").Int() != 0 {
		return false
	}
	p := a.tree.FocusedPane()
	if p == nil || p.ContentID() == "" {
		return true
	}
	if !pointInFileInner(a.paneRect(p.ID), sx, sy) {
		ev.Call("preventDefault")
		a.ascend(p, 1, true)
	}
	return true
}

// liveViewOwnsPoint is the one decision behind handing a pointer event to the
// native view instead of acting on it. It supplies the two facts the shim
// owns, so no handler re-derives either.
func (a *App) liveViewOwnsPoint(p *pane.Pane, r pane.Rect, sx, sy float64) bool {
	if p == nil {
		return false
	}
	return panebox.LiveViewOwnsPoint(pane.CanvasOwnsPointer(a.canvasGesture()),
		a.urlViewFor(p.ID) != nil, r, paneBorderPx, sx, sy)
}

// hasTextarea reports whether the singleton text-overlay element exists yet: a
// draw, a URL read, or a mode toggle can arrive before ensureFileTextarea.
func (a *App) hasTextarea() bool {
	return !a.overlays.textTextarea.IsUndefined() && !a.overlays.textTextarea.IsNull()
}

// ensureFileTextarea creates, once, the shared <textarea> overlay for markdown
// text-mode editing. It lives in document.body and is shown only by
// refreshFileOverlay.
func (a *App) ensureFileTextarea() {
	if a.hasTextarea() {
		return
	}
	// Metrics mirror drawMarkdownText exactly so raw text does not reflow when
	// focus enters or leaves the pane. The painter replicates this line box's
	// baseline, not the other way round, so the inset here stays uniform.
	mst := a.defaultMarkdownStyle()
	// The id is a stable hook for e2e (wrap parity, #216).
	ta := a.element("textarea", "gw-text-editor", map[string]string{"position": "absolute", "display": "none",
		"background": a.pal.FileInnerBg, "color": a.pal.TextFg, "border": "0", "outline": "none",
		// border-box so the padding fits inside the width and height
		// textTextareaBox returns; content-box would overhang the pane's right
		// and bottom border strokes.
		"boxSizing": "border-box",
		"padding":   strconv.FormatFloat(mst.pad, 'f', 3, 64) + "px", "margin": "0", "resize": "none",
		"fontFamily": mst.monospace, "fontSize": pxf(mst.codePx),
		"lineHeight": strconv.FormatFloat(rawTextLineHeight, 'f', 2, 64), "zIndex": "5", "caretColor": a.pal.TextFg})
	ta.Set("spellcheck", false)
	ta.Set("autocapitalize", "off")
	ta.Set("autocorrect", "off")

	a.overlays.textTextareaInputCb = js.FuncOf(func(this js.Value, args []js.Value) any {
		// Mirror the keystroke into the cache under the tile the textarea is
		// bound to, the one owner of unsaved text. The DOM value is a view;
		// nothing persists from it directly.
		a.overlays.textareaReady = true
		if a.overlays.lastTextareaTileID == "" {
			// An unbound textarea is hidden, so this should be unreachable.
			// Surface it rather than let the typing vanish silently.
			a.reportErr(errsurface.Error, "textedit",
				"typing arrived with no bound tile — this edit cannot be saved")
			return nil
		}
		// Keyed by contentKey: a leaf link's edits accumulate under its
		// target's id, the one shared content fact; see text_flush.go.
		a.putEditedContent(a.contentKey(a.overlays.lastTextareaTileID), []byte(a.overlays.textTextarea.Get("value").String()))
		a.scheduleFileSave()
		a.draw(traceevent.WhyInput)
		a.scheduleURLUpdate()
		return nil
	})
	ta.Call("addEventListener", "input", a.overlays.textTextareaInputCb)

	// Enter on a list line continues the list; see textedit.ContinueList.
	ta.Call("addEventListener", "keydown", js.FuncOf(func(this js.Value, args []js.Value) any {
		ev := args[0]
		if ev.Get("key").String() != "Enter" {
			return nil
		}
		e, ok := textedit.ContinueList(textedit.ListEnter{
			Text:      ta.Get("value").String(),
			SelStart:  ta.Get("selectionStart").Int(),
			SelEnd:    ta.Get("selectionEnd").Int(),
			Shift:     ev.Get("shiftKey").Truthy(),
			OtherMod:  ev.Get("ctrlKey").Truthy() || ev.Get("altKey").Truthy() || ev.Get("metaKey").Truthy(),
			Composing: ev.Get("isComposing").Truthy(),
		})
		if ok && a.applyTextareaEdit(ta, e) {
			ev.Call("preventDefault")
		}
		return nil
	}))

	// Cursor moves without text changes also refresh the URL; input handles
	// typed changes.
	cursorCb := js.FuncOf(func(this js.Value, args []js.Value) any {
		a.scheduleURLUpdate()
		return nil
	})
	ta.Call("addEventListener", "keyup", cursorCb)
	ta.Call("addEventListener", "mouseup", cursorCb)
	ta.Call("addEventListener", "select", cursorCb)

	a.overlays.textTextareaScrollCb = js.FuncOf(func(this js.Value, args []js.Value) any {
		// Only while the textarea is bound to the focused pane's tile: a stale
		// binding would land tile A's scroll offset on tile B's text_y.
		p := a.tree.FocusedPane()
		if p == nil || p.ContentID() == "" || p.ContentID() != a.overlays.lastTextareaTileID {
			return nil
		}
		a.scrollText(p, p.TextScrollX, a.overlays.textTextarea.Get("scrollTop").Float()/a.textScaleFor(p))
		return nil
	})
	ta.Call("addEventListener", "scroll", a.overlays.textTextareaScrollCb)

	// No wheel listener: text mode uses the textarea's native scroll, and
	// TextZoom is fixed for the visit.

	// The textarea lives for the session, so nothing releases its js.Funcs.
	a.installOverlayMouse(ta, a.claimTextPress)

	// Multi-finger touches forward into the touch gesture machine, the analogue
	// of the mouse forwarding above. Single-finger touches keep native textarea
	// behavior: caret, selection, the OS keyboard.
	a.installTextareaTouch(ta)

	a.doc.Get("body").Call("appendChild", ta)
	a.overlays.textTextarea = ta
}

// ensureFileToggle creates, once, the floating rendered/raw toggle button.
func (a *App) ensureFileToggle() {
	if !a.overlays.textToggleBtn.IsUndefined() && !a.overlays.textToggleBtn.IsNull() {
		return
	}
	btn := a.newBarButton("gw-text-toggle", "a", "18px", func() {
		if p := a.tree.FocusedPane(); p != nil && p.ContentID() != "" {
			a.onToggleFileMode(p)
		}
	})
	a.overlays.textToggleBtn = btn
}

// refreshFileToggle shows the toggle for a markdown descent in either mode and
// hides it otherwise. A url tile uses a canvas back button instead, and a page
// tile has no document body to show a second mode of.
func (a *App) refreshFileToggle() {
	a.ensureFileToggle()
	style := a.overlays.textToggleBtn.Get("style")
	hide := func() { style.Set("display", "none") }

	_, _, r, d := a.focusedTextDescent()
	if !d.Toggle || r.W <= 0 || r.H <= 0 {
		hide()
		return
	}
	placeBarButton(a, style, 1)
	// The glyph names the target mode: an italic serif "a" renders, a
	// monospace "a" edits the source.
	if d.Mode == rpc.TextModeRendered {
		style.Set("fontFamily", `ui-monospace, "SF Mono", Menlo, Consolas, monospace`)
		style.Set("fontStyle", "normal")
	} else {
		style.Set("fontFamily", `ui-serif, "Times New Roman", Georgia, serif`)
		style.Set("fontStyle", "italic")
	}
	style.Set("display", "flex")
}

// placeBarButton puts a DOM button in the bar, its left edge left radii left
// of the + button's center, in the family shades and rim of the canvas slot
// buttons.
func placeBarButton(a *App, style js.Value, left float64) {
	cx, cy := a.plusButtonCenter()
	style.Set("left", pxf(cx-left*plusButtonRadius))
	style.Set("top", pxf(cy-plusButtonRadius))
	band, button := a.barTheme()
	style.Set("border", "1px solid "+a.pal.CircleRim)
	style.Set("background", button)
	style.Set("color", band)
}

// refreshFileOverlay shows or hides the textarea for the focused pane,
// whenever pane state changes: a descent, a mode toggle, an ascent, a fetch.
// It never moves the keyboard; see applyKeyboard.
func (a *App) refreshFileOverlay() {
	a.refreshFileToggle()
	a.refreshRenderedOverlay()
	a.refreshFileView()
	a.ensureFileTextarea()
	ta := a.overlays.textTextarea

	p, file, r, d := a.focusedTextDescent()
	if d.Mode != rpc.TextModeText {
		ta.Get("style").Set("display", "none")
		return
	}
	if r.W <= 0 || r.H <= 0 {
		ta.Get("style").Set("display", "none")
		return
	}
	style := ta.Get("style")
	left, top, width, height, fontPx := a.textTextareaBox(p, r)

	setBoundsPx(style, left, top, width, height)
	style.Set("clipPath", a.overlayClip(p))
	style.Set("fontSize", pxf(fontPx))
	style.Set("display", "block")

	// Sync the textarea singleton to the focused tile; textedit.DecideTextareaSync
	// owns the decision. On a tile switch it clears immediately, before the
	// blob loads, so the previous tile's buffer never appears as the new
	// tile's default; the fetch's onComplete calls back here with it.
	_, pendingEdit := a.c.DirtyContent(a.contentKey(a.overlays.lastTextareaTileID))
	in := textedit.TextareaSyncInput{
		FocusedTileID: p.ContentID(),
		LastTileID:    a.overlays.lastTextareaTileID,
		CurrentValue:  ta.Get("value").String(),
		PendingEdit:   pendingEdit,
	}
	if file != nil {
		if body, ok := a.tileBody(file); ok {
			in.BlobCached = true
			in.BlobContent = string(body)
		}
	}
	// A rebind rescues nothing and discards nothing: the old tile's typing
	// lives in its own cache entry, and the dirty sweep posts it.
	dec := textedit.DecideTextareaSync(in)
	if dec.SetValue {
		start, end, top := ta.Get("selectionStart"), ta.Get("selectionEnd"), ta.Get("scrollTop")
		ta.Set("value", dec.Value)
		if dec.KeepView {
			ta.Call("setSelectionRange", start, end)
			ta.Set("scrollTop", top)
		} else {
			ta.Call("setSelectionRange", 0, 0)
			ta.Set("scrollTop", 0)
		}
		// For textedit.CanvasHiddenByOverlay: false means the textarea was
		// cleared on a tile switch, or the blob has not arrived, and the
		// canvas keeps painting through the loading race.
		a.overlays.textareaReady = dec.Value != ""
	}
	a.overlays.lastTextareaTileID = dec.NewLastTileID
	// Reflect saved scroll in; on later calls the user's own scroll wins.
	if ta.Get("scrollTop").Float() == 0 && p.TextScrollY > 0 {
		ta.Set("scrollTop", p.TextScrollY*a.textScaleFor(p))
	}
}

// syncTextOverlayPosition repositions an already-shown textarea every draw so
// it tracks the focused pane, and rebinds it when the focused pane's raw text
// is not the tile it holds: pane focus moved under it, as a crush moves it.
func (a *App) syncTextOverlayPosition() {
	a.refreshFileToggle()
	if !a.hasTextarea() {
		return
	}
	p, _, r, d := a.focusedTextDescent()
	shown := a.overlays.textTextarea.Get("style").Get("display").String() != "none"
	if d.Mode == rpc.TextModeText && p.ContentID() != a.overlays.lastTextareaTileID {
		a.refreshFileOverlay()
		return
	}
	if !shown {
		return
	}
	if d.Mode != rpc.TextModeText {
		a.overlays.textTextarea.Get("style").Set("display", "none")
		return
	}
	if r.W <= 0 || r.H <= 0 {
		return
	}
	left, top, width, height, fontPx := a.textTextareaBox(p, r)
	style := a.overlays.textTextarea.Get("style")
	setBoundsPx(style, left, top, width, height)
	style.Set("fontSize", pxf(fontPx))
	style.Set("clipPath", a.overlayClip(p))
}

func (a *App) textTextareaBox(p *pane.Pane, r pane.Rect) (left, top, width, height, fontPx float64) {
	// The font size is the canvas painter's codePx at the pane's live scale,
	// so focused and blurred raw text are the same size. See drawMarkdownText.
	b, fp := panebox.TextareaBox(r, textSideInset, a.defaultMarkdownStyle().codePx, a.textScaleFor(p))
	return b.X, b.Y, b.W, b.H, fp
}

// textSideInset is the reading margin between the pane edge and the text. It
// is fixed, independent of paneBorderPx, so thinning the colored border does
// not cram text against the edge.
const textSideInset = 6.0

// onToggleFileMode saves the current buffer before switching to rendered.
func (a *App) onToggleFileMode(p *pane.Pane) {
	// A tile with one mode has no other to flip to.
	if _, _, _, d := a.focusedTextDescent(); !d.Toggle {
		return
	}
	if p.TextMode == rpc.TextModeText {
		// Flush pending typing from the cache, where the keystrokes live,
		// never from the DOM.
		a.flushTileContent(p.ContentID())
		p.TextMode = rpc.TextModeRendered
	} else {
		p.TextMode = rpc.TextModeText
		// Cleared so refreshFileOverlay picks up the freshest cached blob.
		if a.hasTextarea() {
			a.overlays.textTextarea.Set("value", "")
			a.overlays.textareaReady = false
		}
	}
	// The mode persists to the tile on ascent, in saveTextBeforeAscent; while
	// descended the focused pane's live TextMode drives the preview.
	a.refreshFileOverlay()
	a.draw(traceevent.WhyInput)
	a.scheduleURLUpdate()
}

// applyTextareaEdit makes e through execCommand, so it is one native undo step
// and fires the input event the save chain reads; false, with the selection
// restored, when the browser refuses it.
func (a *App) applyTextareaEdit(ta js.Value, e textedit.ListEdit) bool {
	s0, s1 := ta.Get("selectionStart"), ta.Get("selectionEnd")
	ta.Call("setSelectionRange", e.Start, e.End)
	cmd, arg := "insertText", e.Insert
	if arg == "" {
		cmd = "delete"
	}
	if !a.doc.Call("execCommand", cmd, false, arg).Truthy() {
		ta.Call("setSelectionRange", s0, s1)
		return false
	}
	ta.Call("setSelectionRange", e.Caret, e.Caret)
	return true
}

// ensureInfoToggle creates the floating "i" button beside the rendered/raw
// toggle, which opens a file's file information and closes it.
func (a *App) ensureInfoToggle() js.Value {
	btn := a.newBarButton("gw-info-toggle", "i", "16px", a.onInfoToggle)
	btn.Get("style").Set("fontFamily", bannerFontFamily)
	return btn
}

// newBarButton makes a round DOM button for the bar, hidden until placed. A
// left press or a tap runs onLeft; a right press does nothing and pops no
// menu. Its zIndex 6 layers it above the text overlays' 5. The rim, background
// and color come from the palette on every placeBarButton, so there is no
// second, frozen copy of the theme fact.
func (a *App) newBarButton(id, glyph, fontSize string, onLeft func()) js.Value {
	btn := a.element("div", id, map[string]string{"position": "absolute", "display": "none", "boxSizing": "border-box",
		"borderRadius": "50%", "cursor": "pointer", "alignItems": "center", "justifyContent": "center",
		"zIndex": "6", "userSelect": "none", "fontSize": fontSize,
		"width": pxf(2 * plusButtonRadius), "height": pxf(2 * plusButtonRadius)})
	btn.Set("textContent", glyph)
	btn.Call("addEventListener", "mousedown", js.FuncOf(func(_ js.Value, args []js.Value) any {
		ev := args[0]
		ev.Call("preventDefault")
		ev.Call("stopPropagation")
		if ev.Get("button").Int() == 0 {
			onLeft()
		}
		return nil
	}))
	btn.Call("addEventListener", "contextmenu", js.FuncOf(func(_ js.Value, args []js.Value) any {
		args[0].Call("preventDefault")
		return nil
	}))
	// The shared translation routes a tap here as a left mousedown.
	a.installOverlayTouch(btn, nil)
	a.doc.Get("body").Call("appendChild", btn)
	return btn
}

// refreshInfoToggle shows the "i" button for a descent that offers it
// (textedit.Descent.Info), left of the rendered/raw toggle.
func (a *App) refreshInfoToggle(v *fileView) {
	style := v.toggle.Get("style")
	_, _, r, d := a.focusedTextDescent()
	if !d.Info || r.W <= 0 || r.H <= 0 {
		style.Set("display", "none")
		return
	}
	placeBarButton(a, style, 3.5)
	style.Set("display", "flex")
}

// onInfoToggle opens the focused file's file information, its typing saved
// first, or closes it onto the rendered document.
func (a *App) onInfoToggle() {
	p, _, _, d := a.focusedTextDescent()
	if p == nil || !d.Info {
		return
	}
	switch {
	case textedit.FileView(d.Mode):
		p.TextMode = rpc.TextModeRendered
	case p.TextMode == rpc.TextModeText:
		a.flushTileContent(p.ContentID())
		fallthrough
	default:
		p.TextMode = rpc.TextModeInfo
	}
	a.refreshFileOverlay()
	a.draw(traceevent.WhyInput)
	a.scheduleURLUpdate()
}
