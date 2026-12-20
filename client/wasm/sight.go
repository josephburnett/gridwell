//go:build js && wasm

package main

import (
	"encoding/json"
	"syscall/js"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/client/inflight"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/client/sight"
	"github.com/josephburnett/gridwell/client/traceevent"
)

// What the paint drew, for an agent's look (client/sight), and the agent's
// commands off the event stream, answered once the page has painted.

// recordState is the window's part of the paint's sight: the levels, the
// keyboard's owner, the + menu, the drag and the open input, read from the
// owners the paint itself drew from.
func (a *App) recordState() {
	o := a.keyboardOwner()
	a.sight.State(a.ws.TileIDs(), sight.Keyboard{Owner: o.Kind.String(), Pane: o.Pane}, a.hold.Seen())
	if p := a.tree.FindPane(a.menu.PaneID()); p != nil && a.menu.OpenOn(p.ID) {
		px, py := a.plusButtonCenter()
		m := sight.Menu{Pane: p.ID, Plus: sight.Rect{X: px - plusButtonRadius, Y: py - plusButtonRadius, W: 2 * plusButtonRadius, H: 2 * plusButtonRadius}}
		for i, item := range a.menuItems(p) {
			x, y, w, h := a.menuTileRect(p, i)
			mi := sight.MenuItem{Index: i, Rect: sight.Rect{X: x, Y: y, W: w, H: h}}
			switch {
			case item.copySwatch:
				mi.Kind = "copy-swatch"
			case item.template != nil:
				mi.Kind, mi.Template, mi.Label = "template", item.template.Id, item.template.AltText
			case item.isSwatch:
				mi.Kind, mi.Label = "swatch", item.source.Label
			default:
				mi.Kind, mi.Label = "primitive", primitiveName(item.primitive)
			}
			m.Items = append(m.Items, mi)
		}
		a.sight.Menu(m)
	}
	if g := a.ghost; g != nil && a.dragging != nil {
		d := sight.Drag{Why: g.why}
		for _, t := range g.carried {
			d.Tiles = append(d.Tiles, t.Id)
		}
		switch {
		case g.forbidden:
			d.Verdict = "refused"
		case g.outlinePane != "" && !g.copySwatch:
			d.Verdict = "paste"
		case g.link:
			d.Verdict = "link"
		case a.dragging.intent.Creates():
			d.Verdict = "copy"
		default:
			d.Verdict = "move"
		}
		a.sight.Drag(d)
	}
	if pop := a.doc.Call("getElementById", domChoiceMenuID); pop.Truthy() {
		rows := pop.Call("querySelectorAll", "[data-gw-choice]")
		for i := 0; i < rows.Length(); i++ {
			row := rows.Index(i)
			a.sight.Choice(sight.Choice{ID: row.Get("dataset").Get("gwChoice").String(),
				Label: row.Get("textContent").String(), Rect: elementRect(row)})
		}
	}
	if r := a.overlays.rename; r != nil {
		a.sight.Input(sight.Input{Kind: "rename", Value: r.el.Get("value").String(), Rect: elementRect(r.el)})
	} else if a.overlays.urlModalOpen {
		in := a.doc.Call("getElementById", "gw-url-input")
		a.sight.Input(sight.Input{Kind: "entry", Value: in.Get("value").String(), Rect: elementRect(in)})
	}
}

// onCommand runs one command off the event stream and answers it: a look at
// once, an agent's input in turn (agent.go).
func (a *App) onCommand(c *gridwellv1.Command) {
	if c.GetKind() != sight.Look {
		a.queueAct(c)
		return
	}
	var args sight.LookArgs
	_ = json.Unmarshal([]byte(c.GetArgs()), &args)
	go func() {
		a.draw(traceevent.WhyCommand)
		if !args.Picture {
			a.answer(c, "ok", nil)
			return
		}
		last := a.sight.Last()
		a.picture(last, func(jpeg []byte, pic *sight.Picture) {
			last.Picture = pic
			go a.send(c, "ok", last, jpeg)
		})
	}()
}

// answer sends the sight of the last paint under the command's id, with
// what was still in flight when it was not settled.
func (a *App) answer(c *gridwellv1.Command, verdict string, unsettled []string) {
	last := a.sight.Last()
	last.Unsettled = unsettled
	a.send(c, verdict, last, nil)
}

// send is the answer to c: its verdict, the sight, and a look's picture.
func (a *App) send(c *gridwellv1.Command, verdict string, seen sight.Sight, picture []byte) {
	a.emit(traceevent.Command(c.GetId(), c.GetKind(), verdict))
	raw, _ := json.Marshal(seen)
	ctx, cancel := inflight.Bounded()
	defer cancel()
	if err := a.cl.Answer(ctx, c.GetId(), verdict, raw, picture); err != nil {
		// The agent's call ended first, or the node restarted: nobody waits.
		a.emit(traceevent.Command(c.GetId(), c.GetKind(), "unheard: "+rpcErrText(err)))
	}
}

// elementRect is an element's box on the page.
func elementRect(el js.Value) sight.Rect {
	r := el.Call("getBoundingClientRect")
	return sight.Rect{X: r.Get("left").Float(), Y: r.Get("top").Float(), W: r.Get("width").Float(), H: r.Get("height").Float()}
}

// levelName is a workspace band's name as drawBoundaryCrumb draws it.
func (a *App) levelName(nc pane.NavCrumb) string {
	if f := a.ws.At(nc.WsLevel); nc.Workspace && f != nil {
		return f.Name
	}
	return ""
}
