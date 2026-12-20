//go:build js && wasm

package main

import (
	"syscall/js"

	"github.com/josephburnett/gridwell/client/circlemenu"
	"github.com/josephburnett/gridwell/client/pane"
)

// The circle slot's right-click. circlemenu.For says which menu the slot's
// verdict stands for; this dispatches it to one of two renderers. The live
// url view's menu is the host's, because its rows act on the host's view. Everything
// else is a list of declared choices, rendered natively where the host has a
// menu and as a DOM popover where it has not.

// openCircleMenu runs the right-click on the focused pane's slot.
func (a *App) openCircleMenu(p *pane.Pane) {
	switch circlemenu.For(a.barSlotMode(p)) {
	case circlemenu.MenuURL:
		a.bridgeShowMenu(p.ID)
	case circlemenu.MenuPlus:
		agent := a.agentPress
		a.openChoiceMenu(circlemenu.PlusItems(a.themeName, a.hold.Taken()), func(id string) {
			switch v := circlemenu.Choose(id); v.Action {
			case circlemenu.ActionTakeBack:
				// The user's own pick; an agent's takes nothing back.
				if !agent {
					a.takeBack("circle menu")
				}
			case circlemenu.ActionTheme:
				a.setTheme(v.Theme)
			case circlemenu.ActionDump:
				a.dumpTrace()
			case circlemenu.ActionClearSelection:
				a.clearAllSelections()
			}
		})
	}
}

// openChoiceMenu pops items and runs onPick with the chosen id. A dismissal
// picks nothing, so nothing changes.
func (a *App) openChoiceMenu(items []circlemenu.Item, onPick func(string)) {
	// An agent's press pops the page's own menu, the one its sight draws.
	if a.caps.ChoiceMenu && !a.agentPress {
		a.bridgeChoiceMenu(items, onPick)
		return
	}
	a.openDOMChoiceMenu(items, onPick)
}

// bridgeChoiceMenu hands the rows to the host's native menu, which answers
// with the chosen id or null.
func (a *App) bridgeChoiceMenu(items []circlemenu.Item, onPick func(string)) {
	rows := js.Global().Get("Array").New()
	for _, it := range items {
		o := js.Global().Get("Object").New()
		o.Set("id", it.ID)
		o.Set("label", it.Label)
		// A row that names no state sends no checked, and the host draws
		// it as an action; see circlemenu.State.
		if it.State != circlemenu.StateNone {
			o.Set("checked", it.State == circlemenu.StateOn)
		}
		rows.Call("push", o)
	}
	a.bridgeVerb("showChoiceMenu", map[string]any{"items": rows}, func(res js.Value) {
		if res.Type() == js.TypeString {
			onPick(res.String())
		}
	}, nil)
}

// domChoiceMenuID is the popover's element id; a spec and the dismissal
// listener both address it.
const domChoiceMenuID = "gw-circle-menu"

// openDOMChoiceMenu is the browser host's menu: there is no native one, so the
// client draws it, in the palette's own menu colors and anchored over the
// circle it came from. It is session chrome and nothing else knows it exists,
// so it is torn out whole on a pick, a press outside, or Escape.
func (a *App) openDOMChoiceMenu(items []circlemenu.Item, onPick func(string)) {
	a.closeDOMChoiceMenu()

	box := a.element("div", domChoiceMenuID, map[string]string{"position": "absolute", "zIndex": "21",
		"minWidth": "150px", "padding": "4px", "borderRadius": "6px", "background": a.pal.MenuBg,
		"border": "1px solid " + a.pal.Border, "boxShadow": "0 8px 32px " + a.pal.CardShadow,
		"fontSize": "12px", "userSelect": "none"})

	pick := func(id string) {
		a.closeDOMChoiceMenu()
		onPick(id)
	}
	for _, it := range items {
		label, color := it.Label, a.pal.SubtleText
		if it.State == circlemenu.StateOn {
			label, color = "✓ "+label, a.pal.MenuItemHi
		}
		row := a.element("div", "", map[string]string{"padding": "6px 10px", "borderRadius": "4px",
			"cursor": "pointer", "whiteSpace": "nowrap", "color": color})
		row.Call("setAttribute", "data-gw-choice", it.ID)
		row.Set("textContent", label)
		id := it.ID
		a.overlays.choiceMenuCbs = append(a.overlays.choiceMenuCbs,
			listen(row, "mousedown", func(ev js.Value) {
				// mousedown, not click: the window-level dismissal listener
				// below fires first on a click and would tear the row out.
				ev.Call("preventDefault")
				ev.Call("stopPropagation")
				pick(id)
			}))
		box.Call("appendChild", row)
	}

	a.doc.Get("body").Call("appendChild", box)
	a.overlays.choiceMenu = box

	// Anchored over the circle: right edge aligned to it, sitting above the
	// bar, clamped into the window so a narrow phone still shows every row.
	cx, cy := a.plusButtonCenter()
	w := box.Get("offsetWidth").Float()
	h := box.Get("offsetHeight").Float()
	left := cx + plusButtonRadius - w
	if left < 4 {
		left = 4
	}
	top := cy - plusButtonRadius - 6 - h
	if top < 4 {
		top = 4
	}
	st := box.Get("style")
	st.Set("left", pxf(left))
	st.Set("top", pxf(top))

	// One task later: the press that opened the menu is still bubbling, and a
	// window listener added now would be called by it and close the menu at
	// once.
	setTimeoutMs(0, func() {
		if !a.overlays.choiceMenu.Equal(box) {
			return // already dismissed
		}
		a.overlays.choiceMenuCbs = append(a.overlays.choiceMenuCbs,
			listen(a.win, "mousedown", func(js.Value) { a.closeDOMChoiceMenu() }),
			listen(a.win, "keydown", func(ev js.Value) {
				if ev.Get("key").String() == "Escape" {
					a.closeDOMChoiceMenu()
				}
			}))
	})
}

// closeDOMChoiceMenu removes the popover and releases its callbacks. It is
// idempotent, so every dismissal path can call it.
func (a *App) closeDOMChoiceMenu() {
	for _, off := range a.overlays.choiceMenuCbs {
		off()
	}
	a.overlays.choiceMenuCbs = nil
	if a.overlays.choiceMenu.Truthy() {
		a.overlays.choiceMenu.Call("remove")
		a.overlays.choiceMenu = js.Value{}
	}
}

// slotHasMenu is what wsbar.RouteClick reads to send a right press to the
// slot's menu rather than swallowing it.
func (a *App) slotHasMenu(p *pane.Pane) bool {
	return circlemenu.For(a.barSlotMode(p)) != circlemenu.MenuNone
}
