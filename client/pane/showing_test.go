package pane

import (
	"reflect"
	"strings"
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
)

// fakeLeaf resolves a place the way the cache would: each door id names the
// grid behind it, and "?" is a door whose grid is not cached yet.
func fakeLeaf(anchor string, path []string) string {
	g := anchor
	for _, w := range path {
		if w == "?" {
			return g
		}
		g = "g-" + w
	}
	return g
}

func TestShowing(t *testing.T) {
	cases := []struct {
		name  string
		build func() (*Tree, map[string]Rect)
		want  []string
	}{
		{"a pane in a grid", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "p/1", nil, rpc.ViewOf(0, 0, 1))
			return tr, allLaidOut(tr)
		}, []string{"p/1"}},
		{"a pane through a door shows the door's grid, and the grid its crumb sits on", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "p/1", []string{"w5"}, rpc.ViewOf(0, 0, 1))
			return tr, allLaidOut(tr)
		}, []string{"g-w5", "p/1"}},
		{"a pane in a content tile shows the grid the tile sits in", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "p/1", []string{"w5"}, rpc.ViewOf(0, 0, 1))
			tr.FocusedPane().Push(ContentFrame("f9", Footprint{W: 1, H: 1}, 1, "", 0, 0))
			return tr, allLaidOut(tr)
		}, []string{"g-w5", "p/1"}},
		{"the focused pane's crumbs show their grids at every depth, and only its", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "p/1", []string{"w5", "w6"}, rpc.ViewOf(0, 0, 1))
			second, _ := tr.Split(Vertical)
			second.Stack = StackAt("q/1", []string{"w7"}, "")
			return tr, allLaidOut(tr)
		}, []string{"g-w5", "g-w6", "g-w7", "p/1"}},
		{"two panes on one grid are one entry", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "p/1", nil, rpc.ViewOf(0, 0, 1))
			second, _ := tr.Split(Vertical)
			second.Stack = StackAt("p/1", nil, "t3")
			return tr, allLaidOut(tr)
		}, []string{"p/1"}},
		{"two panes on two grids, sorted", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "q/1", nil, rpc.ViewOf(0, 0, 1))
			second, _ := tr.Split(Vertical)
			second.Stack = StackAt("n/1", []string{"w2"}, "")
			return tr, allLaidOut(tr)
		}, []string{"g-w2", "q/1"}},
		{"a pane the layout hides is not shown", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "q/1", nil, rpc.ViewOf(0, 0, 1))
			second, _ := tr.Split(Vertical)
			second.Stack = StackAt("n/1", nil, "")
			return tr, map[string]Rect{second.ID: {W: 1, H: 1}}
		}, []string{"n/1"}},
		{"a door not yet fetched shows as deep as it resolves", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "p/1", []string{"w5", "?"}, rpc.ViewOf(0, 0, 1))
			return tr, allLaidOut(tr)
		}, []string{"g-w5", "p/1"}},
		{"a pane with no place shows nothing", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "", nil, rpc.ViewOf(0, 0, 1))
			return tr, allLaidOut(tr)
		}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr, laid := c.build()
			if got, _, _ := Showing(tr, &Levels{}, laid, fakeLeaf, noTiles, ""); !reflect.DeepEqual(got, c.want) {
				t.Errorf("Showing = %v, want %v", got, c.want)
			}
		})
	}
}

// Inside a workspace tile the window shows that level's tree; the tree it parked
// is off screen, so its grids are not shown. The bar's workspace crumb shows
// the grid the workspace tile sits on.
func TestShowingALevelShowsOnlyItsOwnTree(t *testing.T) {
	outer := TreeAtPlace("w0:", "outer/1", []string{"w3"}, rpc.ViewOf(0, 0, 1))
	var lv Levels
	lv.Push(Level{OuterTree: outer, OriginPane: outer.Focus, TileID: "pt/4", GridID: "outer/1"})
	inner := TreeAtPlace("w1:", "inner/1", nil, rpc.ViewOf(0, 0, 1))
	got, _, _ := Showing(inner, &lv, allLaidOut(inner), fakeLeaf, noTiles, "")
	if !reflect.DeepEqual(got, []string{"inner/1", "outer/1"}) || strings.Contains(strings.Join(got, ","), "g-w3") {
		t.Errorf("Showing = %v, want the level in front and the workspace tile's grid", got)
	}
}

// Every place a link is drawn from its target lists the target: a crumb in
// the bar standing for one, a level's band among them, and a template in the
// open strip; a closed strip lists nothing (Joe, 2026-12-19).
func TestShowingListsEveryDrawnLink(t *testing.T) {
	grids := map[string]map[string]*gridwellv1.Tile{
		"outer/1": {"wl": {Id: "wl", Kind: rpc.KindWorkspace, Link: true, LinkTargetId: "far/w"}},
		"tpl/1": {
			"t1": {Id: "t1", Kind: rpc.KindText, Link: true, LinkTargetId: "far/t"},
			"t2": {Id: "t2", Kind: rpc.KindText},
		},
	}
	tiles := func(g string) map[string]*gridwellv1.Tile { return grids[g] }
	outer := TreeAtPlace("w0:", "outer/1", nil, rpc.ViewOf(0, 0, 1))
	var lv Levels
	lv.Push(Level{OuterTree: outer, OriginPane: outer.Focus, TileID: "wl", GridID: "outer/1"})
	inner := TreeAtPlace("w1:", "inner/1", nil, rpc.ViewOf(0, 0, 1))
	if _, got, _ := Showing(inner, &lv, allLaidOut(inner), fakeLeaf, tiles, ""); !reflect.DeepEqual(got, []string{"far/w"}) {
		t.Errorf("a level entered through a link: targets %v, want its target", got)
	}
	grids2, got, _ := Showing(inner, &lv, allLaidOut(inner), fakeLeaf, tiles, "tpl/1")
	if !reflect.DeepEqual(got, []string{"far/t", "far/w"}) || !reflect.DeepEqual(grids2, []string{"inner/1", "outer/1", "tpl/1"}) {
		t.Errorf("an open strip: grids %v targets %v, want the strip's grid and its link's target", grids2, got)
	}
}

func noTiles(string) map[string]*gridwellv1.Tile { return nil }

func door(id string, x, y int64, child string) *gridwellv1.Tile {
	return &gridwellv1.Tile{Id: id, Kind: rpc.KindDoor, X: x, Y: y, W: 2, H: 2, ChildGridId: child}
}

// A door on screen draws its child grid as a preview, so that grid is shown
// too; one level deep, as the renderer draws it.
func TestShowingDoorPreviews(t *testing.T) {
	grids := map[string]map[string]*gridwellv1.Tile{
		"p/1": {
			"w1":   door("w1", 1, 1, "c/1"),
			"link": {Id: "link", Kind: rpc.KindDoor, Link: true, X: -3, Y: -3, W: 2, H: 2, ChildGridId: "far/c"},
			"far":  door("far", 100, 100, "c/off"),
			"text": {Id: "text", Kind: rpc.KindText, X: 0, Y: 0, W: 1, H: 1},
		},
		"c/1": {"deep": door("deep", 0, 0, "c/2")},
	}
	tiles := func(g string) map[string]*gridwellv1.Tile { return grids[g] }
	cases := []struct {
		name  string
		build func() (*Tree, map[string]Rect)
		want  []string
	}{
		{"a door and a link on screen show their grids, one level deep", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "p/1", nil, rpc.ViewOf(0, 0, 1))
			return tr, allLaidOut(tr)
		}, []string{"c/1", "far/c", "p/1"}},
		{"a door scrolled into view is shown", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "p/1", nil, rpc.ViewOf(100, 100, 1))
			return tr, allLaidOut(tr)
		}, []string{"c/off", "p/1"}},
		{"a pane in a content tile draws no previews", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "p/1", nil, rpc.ViewOf(0, 0, 1))
			tr.FocusedPane().Push(ContentFrame("text", Footprint{W: 1, H: 1}, 1, "", 0, 0))
			return tr, allLaidOut(tr)
		}, []string{"p/1"}},
		{"a hidden pane's previews are not shown", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "q/1", nil, rpc.ViewOf(0, 0, 1))
			first := tr.FocusedPane()
			second, _ := tr.Split(Vertical)
			second.Stack = StackAt("p/1", nil, "")
			return tr, map[string]Rect{first.ID: {W: 800, H: 600}}
		}, []string{"q/1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr, laid := c.build()
			if got, _, _ := Showing(tr, &Levels{}, laid, fakeLeaf, tiles, ""); !reflect.DeepEqual(got, c.want) {
				t.Errorf("Showing = %v, want %v", got, c.want)
			}
		})
	}
}

// A leaf link on screen draws its target's content, so its target is shown
// while the link is, and stops being shown when the link leaves the screen;
// the link a pane stands in is shown the same way. A door link shows its
// grid, not a target.
func TestShowingLinkTargets(t *testing.T) {
	grids := map[string]map[string]*gridwellv1.Tile{
		"p/1": {
			"text": {Id: "text", Kind: rpc.KindText, X: 0, Y: 0, W: 1, H: 1},
			"l1":   {Id: "l1", Kind: rpc.KindText, Link: true, X: 1, Y: 1, W: 2, H: 2, LinkTargetId: "far/~L2EvYg"},
			"l2":   {Id: "l2", Kind: rpc.KindURL, Link: true, X: -2, Y: 0, W: 1, H: 1, LinkTargetId: "far/7"},
			"off":  {Id: "off", Kind: rpc.KindText, Link: true, X: 100, Y: 100, W: 1, H: 1, LinkTargetId: "far/9"},
			"door": {Id: "door", Kind: rpc.KindDoor, Link: true, X: 2, Y: -2, W: 1, H: 1, ChildGridId: "far/c"},
		},
	}
	tiles := func(g string) map[string]*gridwellv1.Tile { return grids[g] }
	cases := []struct {
		name  string
		build func() (*Tree, map[string]Rect)
		want  []string
	}{
		{"the links on screen show their targets", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "p/1", nil, rpc.ViewOf(0, 0, 1))
			return tr, allLaidOut(tr)
		}, []string{"far/7", "far/~L2EvYg"}},
		{"a link scrolled off screen shows nothing, one scrolled on shows its target", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "p/1", nil, rpc.ViewOf(100, 100, 1))
			return tr, allLaidOut(tr)
		}, []string{"far/9"}},
		{"a pane standing in a link shows its target", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "p/1", nil, rpc.ViewOf(0, 0, 1))
			tr.FocusedPane().Push(ContentFrame("l1", Footprint{W: 2, H: 2}, 1, "", 0, 0))
			return tr, allLaidOut(tr)
		}, []string{"far/~L2EvYg"}},
		{"a hidden pane's links show nothing", func() (*Tree, map[string]Rect) {
			tr := TreeAtPlace("", "q/1", nil, rpc.ViewOf(0, 0, 1))
			first := tr.FocusedPane()
			second, _ := tr.Split(Vertical)
			second.Stack = StackAt("p/1", nil, "")
			return tr, map[string]Rect{first.ID: {W: 800, H: 600}}
		}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr, laid := c.build()
			if _, got, _ := Showing(tr, &Levels{}, laid, fakeLeaf, tiles, ""); !reflect.DeepEqual(got, c.want) {
				t.Errorf("Showing targets = %v, want %v", got, c.want)
			}
		})
	}
}

func allLaidOut(t *Tree) map[string]Rect {
	return Layout(t, Rect{W: 800, H: 600})
}
