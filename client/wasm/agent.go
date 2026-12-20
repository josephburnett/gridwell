//go:build js && wasm

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"syscall/js"
	"time"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/client/dragdrop"
	"github.com/josephburnett/gridwell/client/sight"
	"github.com/josephburnett/gridwell/client/traceevent"
)

// An agent's input on a screen the user handed it: each command, one at a
// time in the order the node sends them, aimed by client/sight at what the
// last paint drew and dispatched as the mouse's and the keyboard's events
// into the page's own handlers, the same entry a hand's events reach. The
// press made of them is the agent's (pressDevice), and nothing here reads a
// test hook: test/boundary holds that.

// agentFrame is the time between two of an agent's events, a frame's, so
// the paints and flights between a hand's events happen between its own.
const agentFrame = 16 * time.Millisecond

// settleWait bounds the wait for the page to settle after an agent's input;
// an answer sent at the bound names what is still in flight.
const settleWait = 10 * time.Second

// actRun is the acting command in flight.
type actRun struct {
	id string
	// ended is why it ended before it was done: taken back, or the agent's
	// call ending; "" while it runs.
	ended string
	// down is the agent's button held, told the reason a drop it made was
	// refused (dragdrop.Told).
	down bool
	told string
	// page is the pane whose live page the press plays into, "" for the
	// canvas's.
	page string
}

// pressDevice is what made the press being dispatched now
// (dragdrop.DropInput.Device).
func (a *App) pressDevice() dragdrop.Device {
	switch {
	case a.fingerPress:
		return dragdrop.Touch
	case a.agentPress:
		return dragdrop.Agent
	}
	return dragdrop.Mouse
}

// startActing runs the acting commands the node sends, one at a time.
func (a *App) startActing() {
	a.actQueue = make(chan *gridwellv1.Command, 16)
	go func() {
		for c := range a.actQueue {
			v, busy := a.act(c)
			a.answer(c, v, busy)
		}
	}()
}

// queueAct takes an acting command off the stream; a cancel is heard at once.
func (a *App) queueAct(c *gridwellv1.Command) {
	if c.GetKind() == sight.Cancel {
		// One not started yet is not started at all.
		a.actCancelled = c.GetArgs()
		if r := a.acting; r != nil && r.id == c.GetArgs() {
			a.endActing("cancelled: the agent's request ended")
		}
		return
	}
	select {
	case a.actQueue <- c:
	default:
		go a.answer(c, "refused: this screen has too many commands waiting", nil)
	}
}

// endActing ends the command in flight, why saying how, by the Esc path, so
// a half-done drag snaps back.
func (a *App) endActing(why string) {
	r := a.acting
	if r == nil || r.ended != "" {
		return
	}
	r.ended = why
	a.cancelGesture(false, false)
	if !r.down {
		return
	}
	r.down = false
	if r.page != "" {
		// Main lets go of the press where it is, unless a hand's press on the
		// page has taken its button since.
		go a.pagePointer(map[string]any{"paneId": r.page, "kind": "cancel"})
		return
	}
	a.win.Call("dispatchEvent", js.Global().Get("PointerEvent").New("pointercancel", map[string]any{"bubbles": true}))
}

// act plays one command and waits for the page to settle: its verdict, and
// what was still busy if it did not.
func (a *App) act(c *gridwellv1.Command) (string, []string) {
	switch {
	case !a.hold.Taken():
		return "refused: not handed to you: this screen is not taken", nil
	case c.GetId() == a.actCancelled:
		return "cancelled: the agent's request ended", nil
	}
	// It starts where the last one, or anything else, has settled: a drag it
	// cancelled may still be flying home.
	a.settle(&actRun{})
	r := &actRun{id: c.GetId()}
	a.acting = r
	defer func() { a.acting = nil }()
	var err error
	switch c.GetKind() {
	case sight.Press:
		err = a.agentPressCmd(r, c.GetArgs())
	case sight.Wheel:
		err = a.agentWheelCmd(r, c.GetArgs())
	case sight.Type:
		err = a.agentTypeCmd(r, c.GetArgs())
	case sight.Key:
		err = a.agentKeyCmd(r, c.GetArgs())
	default:
		err = fmt.Errorf("refused: this page does not know the command %s", c.GetKind())
	}
	if err != nil {
		return err.Error(), nil
	}
	busy := a.settle(r)
	switch {
	case r.ended != "":
		return r.ended, nil
	case r.told != "":
		return "refused: " + r.told, nil
	}
	return "ok", busy
}

// settle waits for the page to have nothing in flight, the agent's command
// ending, or settleWait, and paints; what is still busy, if anything.
func (a *App) settle(r *actRun) []string {
	deadline := time.Now().Add(settleWait)
	quiet := 0
	for r.ended == "" && quiet < 2 && time.Now().Before(deadline) {
		time.Sleep(agentFrame)
		if a.busy().Settled() {
			quiet++
		} else {
			quiet = 0
		}
	}
	a.draw(traceevent.WhyCommand)
	if b := a.busy(); !b.Settled() && r.ended == "" {
		return b.Words()
	}
	return nil
}

// busy is what the page has in flight (sight.Busy).
func (a *App) busy() sight.Busy {
	return sight.Busy{
		Handshake:  a.home == "",
		Gesture:    a.dragging != nil,
		Flight:     a.ghost != nil && a.dragging == nil,
		Transition: a.trans.Any(),
		Draw:       a.persist.sched.drawAsks.InputAsked(),
		Writes:     a.writes.Any(),
		Level:      a.nav.LevelPending(),
		Reads: len(a.fetch.grids.InFlight())+len(a.fetch.tiles.InFlight())+
			len(a.fetch.menus.InFlight()) > 0,
	}
}

// agentPressCmd plays a press: its target aimed on the last paint, then the
// pointer's events a frame apart.
func (a *App) agentPressCmd(r *actRun, raw string) error {
	var args sight.PressArgs
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return fmt.Errorf("refused: the press's arguments: %v", err)
	}
	if err := args.Check(); err != nil {
		return err
	}
	button, _ := sight.ParseButton(args.Button)
	mods, _ := sight.ParseMods(args.Modifiers)
	s := a.sight.Last()
	at, err := sight.Aim(s, args.At)
	if err != nil {
		return err
	}
	var to *sight.Point
	if args.To != nil {
		p, err := sight.AimDrop(s, args.At, at, *args.To)
		if err != nil {
			return err
		}
		to = &p
	}
	end := pointOr(to, at)
	if pane, ok := sight.PageAt(s, at); ok && a.caps.LiveURL {
		a.emit(traceevent.AgentInput(r.id, sight.Press, at.X, at.Y, end.X, end.Y, fmt.Sprint("button ", button, " into the page of ", pane)))
		return a.agentPagePress(r, pane, at, to, button, mods)
	}
	a.emit(traceevent.AgentInput(r.id, sight.Press, at.X, at.Y, end.X, end.Y, fmt.Sprint("button ", button)))
	var down js.Value
	for _, st := range sight.Steps(at, to, button) {
		if r.ended != "" {
			return nil
		}
		switch st.Kind {
		case sight.Down:
			r.down = true
			var taken bool
			down, taken = a.agentPointer(st, mods, "pointerdown", "mousedown")
			if !taken && button == 0 {
				a.agentCaret(down, st.At)
			}
			if button == 2 {
				a.agentEvent(down, "MouseEvent", "contextmenu", st, mods)
			}
		case sight.Move:
			a.agentPointer(st, mods, "pointermove", "mousemove")
		case sight.Up:
			r.down = false
			up, _ := a.agentPointer(st, mods, "pointerup", "mouseup")
			if button == 0 && up.Equal(down) {
				a.agentEvent(up, "MouseEvent", "click", st, mods)
			}
		}
		time.Sleep(agentFrame)
	}
	return nil
}

// agentPagePress plays a press that starts on a live page into the page:
// main injects each event into the view (CH.agentPointer), which keeps its
// moves and release wherever they go, as it keeps a hand's, and hears each as
// the agent's, so it moves pane focus as any press does and takes nothing
// back.
func (a *App) agentPagePress(r *actRun, pane string, at sight.Point, to *sight.Point, button int, mods sight.Mods) error {
	for _, st := range sight.Steps(at, to, button) {
		if r.ended != "" {
			return nil
		}
		kind := map[sight.StepKind]string{sight.Down: "down", sight.Move: "move", sight.Up: "up"}[st.Kind]
		if err := a.pagePointer(pointerFields(pane, kind, st, mods)); err != nil {
			return err
		}
		switch st.Kind {
		case sight.Down:
			r.down, r.page = true, pane
		case sight.Up:
			r.down = false
		}
		time.Sleep(agentFrame)
	}
	return nil
}

// pointerFields is one of an agent's pointer events for a live page, as
// CH.agentPointer takes it.
func pointerFields(pane, kind string, st sight.Step, mods sight.Mods) map[string]any {
	names := []any{}
	for _, n := range mods.Names() {
		names = append(names, n)
	}
	return map[string]any{"paneId": pane, "kind": kind, "x": st.At.X, "y": st.At.Y,
		"button": st.Button, "buttons": st.Buttons, "modifiers": names}
}

// pagePointer sends an agent's pointer event to main for a live page
// (CH.agentPointer) and waits for its verdict.
func (a *App) pagePointer(fields map[string]any) error {
	return toPage(func(ok func(js.Value), fail func()) bool { return a.bridgeVerb("agentPointer", fields, ok, fail) })
}

// pageKeys sends an agent's keys to main for a live page (CH.agentKeys) and
// waits for its verdict.
func (a *App) pageKeys(fields map[string]any) error {
	return toPage(func(ok func(js.Value), fail func()) bool { return a.bridgeVerb("agentKeys", fields, ok, fail) })
}

// toPage is the verdict main answers an agent's input for a live page: nil
// taken, or why not.
func toPage(send func(ok func(js.Value), fail func()) bool) error {
	done := make(chan string, 1)
	if !send(func(res js.Value) { done <- jsString(res) }, func() { done <- "refused: main did not take the input" }) {
		return errors.New("refused: this client shows no live page")
	}
	if v := <-done; v != "" {
		return errors.New(v)
	}
	return nil
}

func pointOr(p *sight.Point, or sight.Point) sight.Point {
	if p != nil {
		return *p
	}
	return or
}

// agentWheelCmd plays a wheel at its target.
func (a *App) agentWheelCmd(r *actRun, raw string) error {
	var args sight.WheelArgs
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return fmt.Errorf("refused: the wheel's arguments: %v", err)
	}
	if err := args.Check(); err != nil {
		return err
	}
	mods, _ := sight.ParseMods(args.Modifiers)
	s := a.sight.Last()
	at, err := sight.Aim(s, args.At)
	if err != nil {
		return err
	}
	if pane, ok := sight.PageAt(s, at); ok && a.caps.LiveURL {
		a.emit(traceevent.AgentInput(r.id, sight.Wheel, at.X, at.Y, at.X, at.Y, fmt.Sprintf("dx %v dy %v into the page of %s", args.DX, args.DY, pane)))
		f := pointerFields(pane, "wheel", sight.Step{At: at}, mods)
		f["dx"], f["dy"] = args.DX, args.DY
		return a.pagePointer(f)
	}
	a.emit(traceevent.AgentInput(r.id, sight.Wheel, at.X, at.Y, at.X, at.Y, fmt.Sprintf("dx %v dy %v", args.DX, args.DY)))
	st := sight.Step{At: at}
	a.agentPress = true
	defer func() { a.agentPress = false }()
	init := a.eventInit(st, mods)
	init.Set("deltaX", args.DX)
	init.Set("deltaY", args.DY)
	a.agentTarget(at).Call("dispatchEvent", js.Global().Get("WheelEvent").New("wheel", init))
	return nil
}

// agentPointer dispatches a pointer event and the mouse event a browser
// retells it as, unless the pointer event was cancelled, at the element under
// the step's point: the element it went to, and whether a handler took it.
func (a *App) agentPointer(st sight.Step, mods sight.Mods, pointer, mouse string) (js.Value, bool) {
	el := a.agentTarget(st.At)
	if !a.agentEvent(el, "PointerEvent", pointer, st, mods) {
		return el, true
	}
	return el, !a.agentEvent(el, "MouseEvent", mouse, st, mods)
}

// agentCaret puts the caret where an agent's press on a text field lands,
// as the browser does for a hand's press and never for one the page
// dispatches.
func (a *App) agentCaret(el js.Value, p sight.Point) {
	if tag := el.Get("tagName").String(); (tag != "TEXTAREA" && tag != "INPUT") ||
		a.doc.Get("caretPositionFromPoint").Type() != js.TypeFunction {
		return
	}
	if pos := a.doc.Call("caretPositionFromPoint", p.X, p.Y); pos.Truthy() && pos.Get("offsetNode").Equal(el) {
		el.Call("setSelectionRange", pos.Get("offset"), pos.Get("offset"))
	}
}

// agentEvent dispatches one event of the agent's at el, the press it makes
// marked the agent's while its handlers run; false when a handler
// cancelled it.
func (a *App) agentEvent(el js.Value, class, typ string, st sight.Step, mods sight.Mods) bool {
	init := a.eventInit(st, mods)
	if class == "PointerEvent" {
		init.Set("pointerId", 1)
		init.Set("pointerType", "mouse")
		init.Set("isPrimary", true)
	}
	a.agentPress = true
	defer func() { a.agentPress = false }()
	return el.Call("dispatchEvent", js.Global().Get(class).New(typ, init)).Bool()
}

func (a *App) eventInit(st sight.Step, mods sight.Mods) js.Value {
	init := js.Global().Get("Object").New()
	init.Set("clientX", st.At.X)
	init.Set("clientY", st.At.Y)
	init.Set("button", st.Button)
	init.Set("buttons", st.Buttons)
	init.Set("shiftKey", mods.Shift)
	init.Set("ctrlKey", mods.Ctrl)
	init.Set("altKey", mods.Alt)
	init.Set("metaKey", mods.Meta)
	init.Set("bubbles", true)
	init.Set("cancelable", true)
	init.Set("composed", true)
	init.Set("view", a.win)
	return init
}

// agentTarget is the element an event at p goes to, as a hand's would: the
// topmost under it, but a live terminal's host for any element inside it,
// so the press reaches Gridwell's own handling of the pane and never the
// terminal, since shells are not an agent's.
func (a *App) agentTarget(p sight.Point) js.Value {
	el := a.doc.Call("elementFromPoint", p.X, p.Y)
	if !el.Truthy() {
		return a.canvas
	}
	for _, pl := range a.locals {
		if c := pl.shellConn; c != nil && c.container.Truthy() && c.container.Call("contains", el).Bool() {
			return c.container
		}
	}
	return el
}

// asAgent runs fn with the press it handles the agent's when agent is.
func (a *App) asAgent(agent bool, fn func()) {
	if agent {
		a.agentPress = true
		defer func() { a.agentPress = false }()
	}
	fn()
}

// hearsPointer is sight.HearsPointer for a pointer report, real when the
// user's own hand made it.
func (a *App) hearsPointer(real bool) bool {
	return sight.HearsPointer(real, a.acting != nil && a.acting.down)
}

// agentTold records a refused drop's told reason as the agent's command's
// refusal.
func (a *App) agentTold(why string) {
	if r := a.acting; r != nil {
		r.told = why
	}
}
