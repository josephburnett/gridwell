package sight

import (
	"strings"
	"testing"

	"github.com/josephburnett/gridwell/client/gesture"
	"github.com/josephburnett/gridwell/client/pane"
)

func ip(i int) *int { return &i }

// A screen of two panes side by side, each on a grid of 40 px cells, a tile
// at cell 2,1 of the left one, the bar with three crumbs, a notice with a
// button, the + menu and the circle menu open.
var drawn = Sight{Width: 800, Height: 600,
	Panes: []Pane{
		{ID: "p1", Rect: Rect{X: 0, Y: 0, W: 400, H: 560}, Cells: &Cells{X: 0, Y: 0, Size: 40},
			Tiles: []Tile{{ID: "n/5", X: 2, Y: 1, Rect: Rect{X: 80, Y: 40, W: 80, H: 40}},
				{ID: "n/6", X: 9, Y: 0, Rect: Rect{X: 360, Y: 0, W: 80, H: 40}}}},
		{ID: "p2", Rect: Rect{X: 400, Y: 0, W: 400, H: 560}, Cells: &Cells{X: 400, Y: 0, Size: 20}},
	},
	Bar: &Bar{Rect: Rect{X: 0, Y: 560, W: 400, H: 40}, Crumbs: []Crumb{{Index: 1, Rect: Rect{X: 30, Y: 560, W: 40, H: 40}}},
		Title: &Title{Rect: Rect{X: 150, Y: 560, W: 100, H: 40}}, Circle: &Rect{X: 360, Y: 560, W: 40, H: 40}},
	Notices: []Notice{{Text: "n", Rect: Rect{Y: 520, W: 800, H: 40}, Button: &Button{Rect: Rect{X: 700, Y: 525, W: 80, H: 30}}}},
	Menu:    &Menu{Items: []MenuItem{{Index: 0, Rect: Rect{X: 300, Y: 400, W: 50, H: 50}}}},
	Choices: []Choice{{ID: "dump", Rect: Rect{X: 600, Y: 400, W: 100, H: 30}}},
}

// Every target lands inside what it names, as drawn.
func TestAimLandsInsideWhatItNames(t *testing.T) {
	for _, c := range []struct {
		name string
		t    Target
		want Point
	}{
		{"a tile, its middle", Target{Pane: "p1", Tile: "n/5"}, Point{120, 60}},
		{"a tile half off its pane, the middle of what shows", Target{Pane: "p1", Tile: "n/6"}, Point{380, 20}},
		{"a cell, its middle", Target{Pane: "p2", Cell: &Cell{X: 3, Y: 2}}, Point{470, 50}},
		{"a pane, its middle", Target{Pane: "p2"}, Point{600, 280}},
		{"a crumb", Target{Crumb: ip(1)}, Point{50, 580}},
		{"the title", Target{Title: true}, Point{200, 580}},
		{"the circle", Target{Circle: true}, Point{380, 580}},
		{"a menu item", Target{Menu: ip(0)}, Point{325, 425}},
		{"a notice's button", Target{Notice: ip(0), Button: true}, Point{740, 540}},
		{"a notice row, left of its button", Target{Notice: ip(0)}, Point{12, 540}},
		{"a circle menu row", Target{Choice: "dump"}, Point{650, 415}},
		{"a point", Target{Point: &Point{5, 6}}, Point{5, 6}},
		{"the divider, inside the first pane", Target{Divider: []string{"p1", "p2"}}, Point{399, 280}},
		{"the divider named the other way", Target{Divider: []string{"p2", "p1"}}, Point{401, 280}},
	} {
		got, err := Aim(drawn, c.t)
		if err != nil || got != c.want {
			t.Errorf("%s: %v %v, want %v", c.name, got, err, c.want)
		}
	}
}

// An edge's point is the split region of that side, as the right press's
// hit-test classifies it, and a divider's is in the resize band.
func TestAimAnEdgeIsItsSplitRegion(t *testing.T) {
	r := drawn.Panes[0].Rect
	for side, want := range map[string]pane.Region{"top": pane.RegionSplitTop, "bottom": pane.RegionSplitBottom,
		"left": pane.RegionSplitLeft, "right": pane.RegionSplitRight} {
		p, err := Aim(drawn, Target{Pane: "p1", Edge: side})
		if err != nil {
			t.Fatal(err)
		}
		if got := pane.ClassifyRegion(pane.Rect(r), pane.ResizeBandPx, p.X, p.Y); got != want {
			t.Errorf("%s: %v classifies %v", side, p, got)
		}
	}
	p, _ := Aim(drawn, Target{Divider: []string{"p1", "p2"}})
	if got := pane.ClassifyRegion(pane.Rect(r), pane.ResizeBandPx, p.X, p.Y); !got.IsResize() {
		t.Errorf("the divider's point classifies %v", got)
	}
}

// A target that is not on screen, or a target that names nothing or two
// things, is refused with the reason.
func TestAimRefusesWhatIsNotOnScreen(t *testing.T) {
	for _, c := range []struct {
		t    Target
		want string
	}{
		{Target{Pane: "p1", Tile: "n/9"}, "draws no tile n/9"},
		{Target{Pane: "p9"}, "no pane"},
		{Target{Pane: "p1", Cell: &Cell{X: 50}}, "not in view"},
		{Target{Crumb: ip(7)}, "no crumb 7"},
		{Target{Beside: true}, "no button beside"},
		{Target{Input: true}, "no input"},
		{Target{Choice: "light"}, "no row"},
		{Target{Notice: ip(3)}, "no notice 3"},
		{Target{Point: &Point{900, 10}}, "off the screen"},
		{Target{}, "names nothing"},
		{Target{Title: true, Circle: true}, "two things"},
		{Target{Tile: "n/5"}, "with its pane"},
		{Target{Divider: []string{"p1", "p1"}}, "share no boundary"},
		{Target{Pane: "p1", Edge: "middle"}, "no edge"},
	} {
		if _, err := Aim(drawn, c.t); err == nil || !strings.Contains(err.Error(), c.want) || !strings.HasPrefix(err.Error(), "refused: ") {
			t.Errorf("%+v: %v, want refused with %q", c.t, err, c.want)
		}
	}
}

// A drag of a tile to a cell keeps the grab's offset in the tile, so the
// release lands the tile's top left on the cell as the page snaps it, at the
// destination's cell size.
func TestAimDropLandsTheTileOnTheCell(t *testing.T) {
	from := Target{Pane: "p1", Tile: "n/5"}
	at, _ := Aim(drawn, from)
	got, err := AimDrop(drawn, from, at, Target{Pane: "p2", Cell: &Cell{X: 4, Y: 5}})
	if err != nil {
		t.Fatal(err)
	}
	// Grabbed one cell and a half in, half a cell down; 20 px cells there.
	if want := (Point{400 + 5*20, 5.5 * 20}); got != want {
		t.Errorf("release = %v, want %v", got, want)
	}
	if got, _ := AimDrop(drawn, Target{Menu: ip(0)}, Point{325, 425}, Target{Pane: "p1", Cell: &Cell{X: 1, Y: 1}}); got != (Point{60, 60}) {
		t.Errorf("a menu item's release = %v, want the cell's middle", got)
	}
}

// A click is a press and a release in place; a drag moves past the drag
// threshold first, then in steps no farther apart than a real drag's, to
// the release, every move holding the button.
func TestStepsPlayAPressAsTheMouseDoes(t *testing.T) {
	click := Steps(Point{10, 10}, nil, 2)
	if len(click) != 2 || click[0].Kind != Down || click[0].Buttons != gesture.ButtonsRight || click[1].Kind != Up || click[1].Buttons != 0 {
		t.Fatalf("click = %+v", click)
	}
	to := Point{110, 10}
	drag := Steps(Point{10, 10}, &to, 0)
	if drag[1].Kind != Move || drag[1].At.X-10 <= gesture.DragThreshold || drag[1].At.X-10 > gesture.DragThreshold+3 {
		t.Errorf("the first move %v is not just past the threshold", drag[1].At)
	}
	last := drag[len(drag)-1]
	if last.Kind != Up || last.At != to || drag[len(drag)-2].At != to {
		t.Errorf("the drag does not end at %v: %+v", to, drag)
	}
	for i := 1; i < len(drag)-1; i++ {
		if drag[i].Buttons != gesture.ButtonsLeft {
			t.Errorf("move %d holds %d", i, drag[i].Buttons)
		}
		if d := drag[i].At.X - drag[i-1].At.X; d > dragStepPx+0.001 {
			t.Errorf("move %d jumps %v px", i, d)
		}
	}
}

// The page answers once nothing is in flight, and names what is when it
// answers before.
func TestSettledIsNothingInFlight(t *testing.T) {
	if !(Busy{}).Settled() {
		t.Error("an idle page is not settled")
	}
	b := Busy{Transition: true, Reads: true}
	if b.Settled() || strings.Join(b.Words(), ",") != "transition,reads" {
		t.Errorf("%+v: settled %v, words %v", b, b.Settled(), b.Words())
	}
}

// A press's button and modifiers are a mouse's; anything else is refused
// before it is sent.
func TestPressArgsCheck(t *testing.T) {
	ok := PressArgs{At: Target{Pane: "p1"}, Button: "right", Modifiers: []string{"ctrl", "Shift"}}
	if err := ok.Check(); err != nil {
		t.Error(err)
	}
	for _, bad := range []PressArgs{
		{At: Target{Pane: "p1"}, Button: "fourth"},
		{At: Target{Pane: "p1"}, Modifiers: []string{"hyper"}},
		{At: Target{}},
		{At: Target{Pane: "p1"}, To: &Target{Tile: "n/1"}},
	} {
		if err := bad.Check(); err == nil || !strings.HasPrefix(err.Error(), "refused: ") {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if err := (WheelArgs{At: Target{Pane: "p1"}}).Check(); err == nil {
		t.Error("a wheel of nothing was taken")
	}
}

// A point on a live page on screen is the page's; a parked page, a terminal
// and the pane around the page are not.
func TestPageAtIsALivePageOnScreen(t *testing.T) {
	page := Rect{X: 100, Y: 100, W: 200, H: 100}
	s := Sight{Panes: []Pane{
		{ID: "a", Rect: Rect{X: 90, Y: 90, W: 220, H: 120}, Live: &Live{Kind: LivePage, Rect: page}},
		{ID: "b", Live: &Live{Kind: LivePage, Rect: Rect{X: 400, Y: 0, W: 100, H: 100}, Parked: true}},
		{ID: "c", Live: &Live{Kind: LiveTerminal, Rect: Rect{X: 0, Y: 300, W: 100, H: 100}}},
	}}
	for _, c := range []struct {
		at   Point
		pane string
	}{{Point{150, 150}, "a"}, {Point{95, 95}, ""}, {Point{450, 50}, ""}, {Point{50, 350}, ""}} {
		pane, ok := PageAt(s, c.at)
		if pane != c.pane || ok != (c.pane != "") {
			t.Errorf("PageAt(%v) = %q, %v; want %q", c.at, pane, ok, c.pane)
		}
	}
	if got := (Mods{Ctrl: true, Shift: true}).Names(); len(got) != 2 || got[0] != "shift" || got[1] != "ctrl" {
		t.Errorf("Names = %v", got)
	}
}
