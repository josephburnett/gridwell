//go:build js && wasm

package main

import (
	"syscall/js"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/errsurface"
	"github.com/josephburnett/gridwell/client/inflight"
	"github.com/josephburnett/gridwell/client/sight"
	"github.com/josephburnett/gridwell/client/traceevent"
)

// The screen's control state on the page: the take-over popup while an agent
// asks, and the orange box round the whole screen while one holds it. Both
// follow the Control event (sight.Hold decides), applied in one place,
// applyControl, as applyKeyboard is the one place that focuses.

const (
	controlAskID   = "gw-control-ask"
	controlBoxID   = "gw-control-box"
	controlLabelID = "gw-control-label"
	controlBorder  = 4.0
)

// onControl takes the node's word of this screen's control state.
func (a *App) onControl(c *gridwellv1.Control) {
	a.hold = sight.Hold{State: c.GetState(), Name: c.GetName(), Ask: c.GetAskId(), Shell: c.GetShell()}
	a.emit(traceevent.Control(a.hold.State, a.hold.Name, "told"))
	if !a.hold.Taken() {
		a.endActing("the take ended: " + a.hold.State)
	}
	a.applyControl()
	a.draw(traceevent.WhyInput)
}

// applyControl makes the popup and the box what the hold says.
func (a *App) applyControl() {
	ask := a.doc.Call("getElementById", controlAskID)
	if a.hold.Asked() != ask.Truthy() || a.hold.Asked() && ask.Get("dataset").Get("ask").String() != a.hold.Ask {
		if ask.Truthy() {
			ask.Call("remove")
		}
		if a.hold.Asked() {
			a.openControlAsk()
		}
	}
	box := a.doc.Call("getElementById", controlBoxID)
	if box.Truthy() && !a.hold.Taken() {
		box.Call("remove")
	}
	if !box.Truthy() && a.hold.Taken() {
		a.openControlBox()
	}
	color := ""
	if a.hold.Taken() {
		color = a.pal.AgentControl
	}
	// Live url views are native views over the page, so main draws the
	// box's edges over them too.
	a.bridgeVerb("setAgentBox", map[string]any{"color": color, "width": controlBorder}, nil, nil)
}

// openControlAsk is the popup, centred on the active pane: who asks, and
// Approve or Deny, which only this press on this screen answers.
func (a *App) openControlAsk() {
	h := a.hold
	card := a.element("div", controlAskID, map[string]string{"position": "absolute", "zIndex": "30",
		"width": "300px", "padding": "16px", "borderRadius": "10px", "background": a.pal.MenuBg,
		"border": "2px solid " + a.pal.AgentControl, "boxShadow": "0 8px 32px " + a.pal.CardShadow,
		"color": a.pal.SubtleText, "fontSize": "14px", "fontFamily": "system-ui, sans-serif"})
	card.Get("dataset").Set("ask", h.Ask)
	text := a.element("div", "", map[string]string{"marginBottom": "12px"})
	text.Set("textContent", h.AskText())
	card.Call("appendChild", text)
	for _, b := range []struct {
		id, label string
		approve   bool
	}{{"gw-control-approve", "Approve", true}, {"gw-control-deny", "Deny", false}} {
		btn := a.element("button", b.id, map[string]string{"marginRight": "8px", "fontSize": "14px", "padding": "6px 14px"})
		btn.Set("textContent", b.label)
		approve := b.approve
		// A pointer press, the one event a finger and a mouse both send.
		btn.Call("addEventListener", "pointerdown", js.FuncOf(func(_ js.Value, args []js.Value) any {
			// Only the user's own press answers: the page's dispatch of an
			// agent's input is not trusted.
			if args[0].Get("isTrusted").Bool() {
				a.answerAsk(h.Ask, approve)
			}
			return nil
		}))
		card.Call("appendChild", btn)
	}
	a.doc.Get("body").Call("appendChild", card)
	x, y, w, hh := 0.0, 0.0, a.width, a.paneAreaH()
	if p, r, ok := a.focusedPaneRect(); ok && p != nil {
		x, y, w, hh = r.X, r.Y, r.W, r.H
	}
	st := card.Get("style")
	st.Set("left", pxf(x+(w-card.Get("offsetWidth").Float())/2))
	st.Set("top", pxf(y+(hh-card.Get("offsetHeight").Float())/2))
}

// openControlBox is the orange box round the whole screen, pointer-
// transparent but for its label, a press on which takes the screen back.
func (a *App) openControlBox() {
	box := a.element("div", controlBoxID, map[string]string{"position": "fixed", "left": "0", "top": "0",
		"right": "0", "bottom": "0", "zIndex": "40", "pointerEvents": "none", "boxSizing": "border-box",
		"border": pxf(controlBorder) + " solid " + a.pal.AgentControl})
	label := a.element("div", controlLabelID, map[string]string{"position": "absolute", "top": "0", "left": "50%",
		"transform": "translateX(-50%)", "pointerEvents": "auto", "cursor": "pointer", "padding": "3px 12px",
		"borderRadius": "0 0 8px 8px", "background": a.pal.AgentControl, "color": "#000",
		"fontSize": "12px", "fontFamily": "system-ui, sans-serif", "whiteSpace": "nowrap"})
	label.Set("textContent", a.hold.Label())
	label.Call("addEventListener", "pointerdown", js.FuncOf(func(_ js.Value, args []js.Value) any {
		// The user's own press; an agent's takes nothing back.
		if args[0].Get("isTrusted").Bool() {
			a.takeBack("label")
		}
		return nil
	}))
	box.Call("appendChild", label)
	a.doc.Get("body").Call("appendChild", box)
}

// answerAsk is the user's Approve or Deny; the node's Control event, not
// this call, takes the popup down.
func (a *App) answerAsk(ask string, approve bool) {
	a.emit(traceevent.Control(a.hold.State, a.hold.Name, map[bool]string{true: "approve", false: "deny"}[approve]))
	go a.setControl(ask, approve, false)
}

// takeBack ends what an agent holds of this screen, at once on the page and
// then on the node.
func (a *App) takeBack(why string) {
	if !a.hold.Taken() {
		return
	}
	a.emit(traceevent.Control(rpc.ControlFree, a.hold.Name, "taken back: "+why))
	a.hold = sight.Hold{}
	a.endActing("taken back: the user took the screen back")
	a.applyControl()
	a.scheduleDraw(traceevent.WhyInput)
	go a.setControl("", false, true)
}

func (a *App) setControl(ask string, approve, takeBack bool) {
	ctx, cancel := inflight.Bounded()
	defer cancel()
	if err := a.cl.SetControl(ctx, ask, approve, takeBack); err != nil {
		a.reportErr(errsurface.Error, "rpc:SetControl", "the take-over answer did not reach the node: "+rpcErrText(err))
		a.scheduleDraw(traceevent.WhyNotice)
	}
}

// installControl hears every press and key of the user's own, at the
// window before anything else: while an agent holds the screen it takes it
// back, and the press or key then acts as it always does. The page's own
// dispatch of an agent's input is not trusted, so it never takes back.
func (a *App) installControl() {
	capture := js.ValueOf(true)
	real := func(why string) js.Func {
		return js.FuncOf(func(_ js.Value, args []js.Value) any {
			if a.hold.TakesBack(args[0].Get("isTrusted").Bool()) {
				a.takeBack(why)
			}
			return nil
		})
	}
	a.win.Call("addEventListener", "pointerdown", real("press"), capture)
	a.win.Call("addEventListener", "keydown", real("key"), capture)
}
