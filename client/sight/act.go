package sight

// An agent acting on a screen it was handed: the commands it sends, where a
// target it names from the sight lands on screen (Aim), the pointer events a
// press is played as (Steps), and when the page has settled after it. The
// page dispatches what these decide into its own handlers, as the mouse's
// events reach them.

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/josephburnett/gridwell/client/gesture"
	"github.com/josephburnett/gridwell/client/pane"
)

// The acting commands; each needs the screen taken under the agent's lease.
// Cancel is the node's word that the agent's call ended, its args the id of
// the command it cancels.
const (
	Press  = "press"
	Wheel  = "wheel"
	Type   = "type"
	Key    = "key"
	Cancel = "cancel"
)

// Point is a point on screen, in CSS pixels from the page's top left.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Cell is a cell of a pane's grid.
type Cell struct {
	X int64 `json:"x"`
	Y int64 `json:"y"`
}

// Target is one thing the sight drew, or a point: exactly one of its forms.
type Target struct {
	Pane    string   `json:"pane,omitempty" jsonschema:"a pane's id: with tile, that tile as drawn in it; with cell, its grid at that cell; with edge, the edge a right-drag splits from; alone, its middle"`
	Tile    string   `json:"tile,omitempty" jsonschema:"a tile drawn in pane"`
	Cell    *Cell    `json:"cell,omitempty" jsonschema:"a cell of pane's grid; as a drag's to with a tile carried, the cell the tile's top left lands on"`
	Edge    string   `json:"edge,omitempty" jsonschema:"top, bottom, left or right of pane"`
	Divider []string `json:"divider,omitempty" jsonschema:"two pane ids: the boundary between them, which a left-drag resizes"`
	Crumb   *int     `json:"crumb,omitempty" jsonschema:"a crumb of the bar or a level's band, by its index"`
	Title   bool     `json:"title,omitempty" jsonschema:"the bar's title, whose right press renames"`
	Circle  bool     `json:"circle,omitempty" jsonschema:"the bar's circle: the + while it is one, which opens the + menu"`
	Beside  bool     `json:"beside,omitempty" jsonschema:"the button beside the circle: a file's information"`
	Menu    *int     `json:"menu,omitempty" jsonschema:"an item of the open + menu, by its index"`
	Notice  *int     `json:"notice,omitempty" jsonschema:"a notice, by its index"`
	Button  bool     `json:"button,omitempty" jsonschema:"with notice, its button"`
	Choice  string   `json:"choice,omitempty" jsonschema:"a row of the open circle menu, by its id"`
	Input   bool     `json:"input,omitempty" jsonschema:"the open input"`
	Point   *Point   `json:"point,omitempty" jsonschema:"a point on screen"`
}

// PressArgs is a press: at a target, with a button and the modifiers held,
// and with To a drag to another.
type PressArgs struct {
	At        Target   `json:"at"`
	Button    string   `json:"button,omitempty"`
	Modifiers []string `json:"modifiers,omitempty"`
	To        *Target  `json:"to,omitempty"`
}

// WheelArgs is a wheel at a target.
type WheelArgs struct {
	At        Target   `json:"at"`
	DX        float64  `json:"dx,omitempty"`
	DY        float64  `json:"dy"`
	Modifiers []string `json:"modifiers,omitempty"`
}

// TypeArgs is text typed into the keyboard's owner.
type TypeArgs struct {
	Text string `json:"text"`
}

// KeyArgs is keys pressed in turn on the keyboard's owner.
type KeyArgs struct {
	Keys []string `json:"keys"`
}

// Mods is the modifier keys held through a press, a wheel or a key.
type Mods struct{ Shift, Ctrl, Alt, Meta bool }

// Names is m as the names ParseMods reads, in a fixed order.
func (m Mods) Names() []string {
	out := []string{}
	for _, n := range []struct {
		on   bool
		name string
	}{{m.Shift, "shift"}, {m.Ctrl, "ctrl"}, {m.Alt, "alt"}, {m.Meta, "meta"}} {
		if n.on {
			out = append(out, n.name)
		}
	}
	return out
}

// ParseMods reads the modifier names an agent gives.
func ParseMods(names []string) (Mods, error) {
	var m Mods
	for _, n := range names {
		switch strings.ToLower(n) {
		case "shift":
			m.Shift = true
		case "ctrl", "control":
			m.Ctrl = true
		case "alt", "option":
			m.Alt = true
		case "meta", "cmd", "command":
			m.Meta = true
		default:
			return Mods{}, fmt.Errorf("refused: no modifier %q; shift, ctrl, alt or meta", n)
		}
	}
	return m, nil
}

// ParseButton is the MouseEvent.button of a button's name, left when none.
func ParseButton(name string) (int, error) {
	switch strings.ToLower(name) {
	case "", "left":
		return 0, nil
	case "middle":
		return 1, nil
	case "right":
		return 2, nil
	}
	return 0, fmt.Errorf("refused: no button %q; left, middle or right", name)
}

// Check is a press's refusal before anything is sent: a button or a
// modifier no mouse has, or a target named in no form or in two.
func (p PressArgs) Check() error {
	if _, err := ParseButton(p.Button); err != nil {
		return err
	}
	if _, err := ParseMods(p.Modifiers); err != nil {
		return err
	}
	if err := p.At.check(); err != nil {
		return err
	}
	if p.To != nil {
		return p.To.check()
	}
	return nil
}

// Check is a wheel's refusal before anything is sent.
func (w WheelArgs) Check() error {
	if _, err := ParseMods(w.Modifiers); err != nil {
		return err
	}
	if w.DX == 0 && w.DY == 0 {
		return errors.New("refused: a wheel needs dx or dy")
	}
	return w.At.check()
}

func (t Target) check() error {
	forms := 0
	for _, set := range []bool{t.Tile != "", t.Cell != nil, t.Edge != "", t.Divider != nil, t.Crumb != nil,
		t.Title, t.Circle, t.Beside, t.Menu != nil, t.Notice != nil, t.Choice != "", t.Input, t.Point != nil} {
		if set {
			forms++
		}
	}
	switch {
	case forms == 0 && t.Pane == "":
		return errors.New("refused: the target names nothing; name a tile, a cell, an edge, a divider, a crumb, the title, the circle, a menu item, a notice, a choice, the input, a pane or a point")
	case forms > 1:
		return errors.New("refused: the target names two things; name one")
	case (t.Tile != "" || t.Cell != nil || t.Edge != "") && t.Pane == "":
		return errors.New("refused: a tile, a cell or an edge is named with its pane")
	case t.Button && t.Notice == nil:
		return errors.New("refused: button is a notice's; name the notice")
	case t.Divider != nil && len(t.Divider) != 2:
		return errors.New("refused: a divider is named by the two panes it is between")
	}
	return nil
}

// Aim is where a press at t lands in s, the screen as last painted, or why
// t is not on screen. Every point is inside what t names as the paint drew
// it, so the page's own hit-tests find t there.
func Aim(s Sight, t Target) (Point, error) {
	if err := t.check(); err != nil {
		return Point{}, err
	}
	switch {
	case t.Point != nil:
		if t.Point.X < 0 || t.Point.Y < 0 || t.Point.X >= s.Width || t.Point.Y >= s.Height {
			return Point{}, fmt.Errorf("refused: the point %v,%v is off the screen", t.Point.X, t.Point.Y)
		}
		return *t.Point, nil
	case t.Divider != nil:
		return aimDivider(s, t.Divider[0], t.Divider[1])
	case t.Crumb != nil:
		if s.Bar == nil {
			return Point{}, errors.New("refused: no bar is drawn")
		}
		for _, c := range s.Bar.Crumbs {
			if c.Index == *t.Crumb {
				return middle(c.Rect), nil
			}
		}
		return Point{}, fmt.Errorf("refused: the bar draws no crumb %d", *t.Crumb)
	case t.Title:
		if s.Bar == nil || s.Bar.Title == nil {
			return Point{}, errors.New("refused: the bar draws no title")
		}
		return middle(s.Bar.Title.Rect), nil
	case t.Circle:
		if s.Bar == nil || s.Bar.Circle == nil {
			return Point{}, errors.New("refused: the bar draws no circle")
		}
		return middle(*s.Bar.Circle), nil
	case t.Beside:
		if s.Bar == nil || s.Bar.Beside == nil {
			return Point{}, errors.New("refused: the bar draws no button beside the circle")
		}
		return middle(s.Bar.Beside.Rect), nil
	case t.Menu != nil:
		if s.Menu == nil {
			return Point{}, errors.New("refused: the + menu is not open")
		}
		for _, m := range s.Menu.Items {
			if m.Index == *t.Menu {
				return middle(m.Rect), nil
			}
		}
		return Point{}, fmt.Errorf("refused: the + menu draws no item %d", *t.Menu)
	case t.Notice != nil:
		if *t.Notice < 0 || *t.Notice >= len(s.Notices) {
			return Point{}, fmt.Errorf("refused: no notice %d is shown", *t.Notice)
		}
		n := s.Notices[*t.Notice]
		if !t.Button {
			// Left of any button, where the row's own press dismisses it.
			return Point{X: n.Rect.X + 12, Y: n.Rect.Y + n.Rect.H/2}, nil
		}
		if n.Button == nil {
			return Point{}, fmt.Errorf("refused: notice %d has no button", *t.Notice)
		}
		return middle(n.Button.Rect), nil
	case t.Choice != "":
		for _, c := range s.Choices {
			if c.ID == t.Choice {
				return middle(c.Rect), nil
			}
		}
		return Point{}, fmt.Errorf("refused: the circle menu shows no row %q", t.Choice)
	case t.Input:
		if s.Input == nil {
			return Point{}, errors.New("refused: no input is open")
		}
		return middle(s.Input.Rect), nil
	}
	p, ok := s.pane(t.Pane)
	if !ok {
		return Point{}, fmt.Errorf("refused: no pane %q is drawn", t.Pane)
	}
	switch {
	case t.Tile != "":
		for _, tl := range p.Tiles {
			if tl.ID == t.Tile {
				if r, ok := clip(tl.Rect, p.Rect); ok {
					return middle(r), nil
				}
			}
		}
		return Point{}, fmt.Errorf("refused: pane %s draws no tile %s", t.Pane, t.Tile)
	case t.Cell != nil:
		return aimCell(p, float64(t.Cell.X)+0.5, float64(t.Cell.Y)+0.5)
	case t.Edge != "":
		return aimEdge(p.Rect, t.Edge)
	}
	return middle(p.Rect), nil
}

// AimDrop is where a drag pressed at from, the point Aim gave it, is
// released to land on to. With a tile carried and a cell named, the release
// keeps the grab's offset in the tile, so the tile's top left lands on the
// cell as the page snaps it (dragdrop.SnapToCell); an item of the + menu is
// grabbed at its middle cell.
func AimDrop(s Sight, from Target, at Point, to Target) (Point, error) {
	if to.Cell == nil {
		return Aim(s, to)
	}
	dst, ok := s.pane(to.Pane)
	if !ok {
		return Point{}, fmt.Errorf("refused: no pane %q is drawn", to.Pane)
	}
	ox, oy := 0.5, 0.5
	if src, ok := s.pane(from.Pane); ok && from.Tile != "" && src.Cells != nil {
		for _, tl := range src.Tiles {
			if tl.ID == from.Tile {
				ox = (at.X-src.Cells.X)/src.Cells.Size - float64(tl.X)
				oy = (at.Y-src.Cells.Y)/src.Cells.Size - float64(tl.Y)
			}
		}
	}
	return aimCell(dst, float64(to.Cell.X)+ox, float64(to.Cell.Y)+oy)
}

func aimCell(p Pane, cx, cy float64) (Point, error) {
	if p.Cells == nil {
		return Point{}, fmt.Errorf("refused: pane %s shows no grid", p.ID)
	}
	pt := Point{X: p.Cells.X + cx*p.Cells.Size, Y: p.Cells.Y + cy*p.Cells.Size}
	if !inside(pt, p.Rect) {
		return Point{}, fmt.Errorf("refused: cell %v,%v is not in view in pane %s; pan or zoom first", math.Floor(cx), math.Floor(cy), p.ID)
	}
	return pt, nil
}

// aimEdge is the point a right press splits pane r from on side
// (pane.ClassifyRegion): past the resize band, nearer side than any other
// edge, and outside the middle third, which swaps.
func aimEdge(r Rect, side string) (Point, error) {
	d := math.Max(pane.ResizeBandPx+2, math.Min(r.H, r.W)/8)
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	var pt Point
	switch side {
	case "top":
		pt = Point{X: cx, Y: r.Y + d}
	case "bottom":
		pt = Point{X: cx, Y: r.Y + r.H - d}
	case "left":
		pt = Point{X: r.X + d, Y: cy}
	case "right":
		pt = Point{X: r.X + r.W - d, Y: cy}
	default:
		return Point{}, fmt.Errorf("refused: no edge %q; top, bottom, left or right", side)
	}
	want := map[string]pane.Region{"top": pane.RegionSplitTop, "bottom": pane.RegionSplitBottom,
		"left": pane.RegionSplitLeft, "right": pane.RegionSplitRight}[side]
	if pane.ClassifyRegion(pane.Rect(r), pane.ResizeBandPx, pt.X, pt.Y) != want {
		return Point{}, fmt.Errorf("refused: the pane is too small to split from its %s edge", side)
	}
	return pt, nil
}

// aimDivider is a point on the boundary between panes a and b, inside a by
// a pixel and in the resize band of both.
func aimDivider(s Sight, a, b string) (Point, error) {
	pa, ok := s.pane(a)
	pb, ok2 := s.pane(b)
	if !ok || !ok2 {
		return Point{}, fmt.Errorf("refused: panes %q and %q are not both drawn", a, b)
	}
	ra, rb := pa.Rect, pb.Rect
	near := func(x, y float64) bool { return math.Abs(x-y) < 1 }
	overlap := func(a0, a1, b0, b1 float64) (float64, bool) {
		lo, hi := math.Max(a0, b0), math.Min(a1, b1)
		return (lo + hi) / 2, hi > lo
	}
	if my, ok := overlap(ra.Y, ra.Y+ra.H, rb.Y, rb.Y+rb.H); ok {
		switch {
		case near(ra.X+ra.W, rb.X):
			return Point{X: ra.X + ra.W - 1, Y: my}, nil
		case near(rb.X+rb.W, ra.X):
			return Point{X: ra.X + 1, Y: my}, nil
		}
	}
	if mx, ok := overlap(ra.X, ra.X+ra.W, rb.X, rb.X+rb.W); ok {
		switch {
		case near(ra.Y+ra.H, rb.Y):
			return Point{X: mx, Y: ra.Y + ra.H - 1}, nil
		case near(rb.Y+rb.H, ra.Y):
			return Point{X: mx, Y: ra.Y + 1}, nil
		}
	}
	return Point{}, fmt.Errorf("refused: panes %s and %s share no boundary", a, b)
}

// PageAt is the pane whose live page is on screen under p: a press or a
// wheel there is the page's, as a hand's is, and its moves and release stay
// the page's wherever they go.
func PageAt(s Sight, p Point) (string, bool) {
	for _, pn := range s.Panes {
		if l := pn.Live; l != nil && l.Kind == LivePage && !l.Parked && inside(p, l.Rect) {
			return pn.ID, true
		}
	}
	return "", false
}

func (s Sight) pane(id string) (Pane, bool) {
	i := slices.IndexFunc(s.Panes, func(p Pane) bool { return p.ID == id })
	if i < 0 {
		return Pane{}, false
	}
	return s.Panes[i], true
}

func middle(r Rect) Point { return Point{X: r.X + r.W/2, Y: r.Y + r.H/2} }

func inside(p Point, r Rect) bool { return p.X >= r.X && p.X < r.X+r.W && p.Y >= r.Y && p.Y < r.Y+r.H }

func clip(r, to Rect) (Rect, bool) {
	x0, y0 := math.Max(r.X, to.X), math.Max(r.Y, to.Y)
	x1, y1 := math.Min(r.X+r.W, to.X+to.W), math.Min(r.Y+r.H, to.Y+to.H)
	return Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, x1 > x0 && y1 > y0
}

// StepKind is one pointer event the page dispatches.
type StepKind int

const (
	Down StepKind = iota
	Move
	Up
)

// Step is one pointer event of a press: where, which button changed, and the
// buttons held after it, as a MouseEvent carries them.
type Step struct {
	Kind    StepKind
	At      Point
	Button  int
	Buttons int
}

// dragStepPx is how far apart a drag's moves are: a real drag reports many
// moves, and a ghost's flight and the drop verdict follow each.
const dragStepPx = 24.0

// Steps is the pointer events a press of button at from plays as: down and
// up in place, or with a drag, a move just past the drag threshold, moves
// every dragStepPx to, and the release there.
func Steps(from Point, to *Point, button int) []Step {
	held := gesture.ButtonsOf(button)
	out := []Step{{Kind: Down, At: from, Button: button, Buttons: held}}
	if to != nil {
		dx, dy := to.X-from.X, to.Y-from.Y
		dist := math.Hypot(dx, dy)
		if dist > 0 {
			first := math.Min(dist, gesture.DragThreshold+2)
			n := int(math.Ceil((dist - first) / dragStepPx))
			for i := 0; i <= n; i++ {
				f := first / dist
				if n > 0 {
					f += (1 - first/dist) * float64(i) / float64(n)
				}
				out = append(out, Step{Kind: Move, At: Point{X: from.X + dx*f, Y: from.Y + dy*f}, Button: button, Buttons: held})
			}
		}
		from = *to
	}
	return append(out, Step{Kind: Up, At: from, Button: button})
}

// Busy is what the page has in flight after an agent's input: a gesture
// armed, a ghost's flight to its landing or back home, a transition
// animating, a paint the input asked for, a write not yet answered, a
// workspace level waiting, or a read the gesture started.
type Busy struct {
	Handshake, Gesture, Flight, Transition, Draw, Writes, Level, Reads bool
}

// Settled is no part busy: the page answers an agent's command then, with
// the sight of the paint after.
func (b Busy) Settled() bool { return b == Busy{} }

// Words names what is still busy, for an answer sent before it settled.
func (b Busy) Words() []string {
	var out []string
	for _, w := range []struct {
		on   bool
		word string
	}{{b.Handshake, "handshake"}, {b.Gesture, "gesture"}, {b.Flight, "flight"}, {b.Transition, "transition"}, {b.Draw, "draw"},
		{b.Writes, "writes"}, {b.Level, "level"}, {b.Reads, "reads"}} {
		if w.on {
			out = append(out, w.word)
		}
	}
	return out
}
