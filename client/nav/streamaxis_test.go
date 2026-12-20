package nav

// The stream axis: every read the client decides, run with this client's
// event stream open and with it down. A held grid is current only while the
// stream tells its changes (CLAUDE.md, Decisions: "Navigation asks for a grid
// or a row only when the cache does not hold it current"), so with the stream
// open a read of a held grid asks nothing and with it down it asks again. A
// read inside a paint is decided otherwise (paintReads). The count is the
// read decisions found in the code that no row runs and no decision enters,
// which test/boundary's TestStreamAxisIsZero holds at zero off
// TestStreamAxis/count.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/cache"
	"github.com/josephburnett/gridwell/client/scratch"
)

// streamRow is one read decision: fn is the planner function that makes it,
// hold fills the cache as the read finds it, and asked reports that the plan
// asks the node.
type streamRow struct {
	name  string
	fn    string
	hold  func(c *cache.Cache)
	plan  func(t *testing.T, current map[string]bool) Plan
	asked func(Plan) bool
}

func holdGrids(ids ...string) func(*cache.Cache) {
	return func(c *cache.Cache) {
		for _, id := range ids {
			c.PutGrid(&gridwellv1.Grid{Id: id}, nil)
		}
	}
}

func awaits(kind RequestKind) func(Plan) bool {
	return func(p Plan) bool {
		return slices.ContainsFunc(p.Effects, func(e Effect) bool { return e.Kind == EffAwait && e.Request.Kind == kind })
	}
}

func asksGrid(p Plan) bool { return gridFetches(p) > 0 }

func readsBody(p Plan) bool {
	return slices.ContainsFunc(p.Effects, func(e Effect) bool { return e.Kind == EffFetchTileContent })
}

var landingText = &gridwellv1.Tile{Id: "t2", Kind: rpc.KindText, GridId: "g2", W: 2, H: 2}

func streamAxis() []streamRow {
	var rows []streamRow
	for _, c := range currencyCases {
		rows = append(rows, streamRow{name: c.name, fn: c.fn, hold: holdGrids(c.grid), plan: c.plan, asked: asksGrid})
	}
	level := arranged(workspace())
	return append(rows, streamRow{
		name: "descending into a held body",
		fn:   "descendContent",
		hold: func(c *cache.Cache) {
			c.PutGrid(&gridwellv1.Grid{Id: "g1"}, []*gridwellv1.Tile{currencyText})
			c.PutFetchedContent("t1", []byte("held"), rpc.ContentBasis{}, c.AskContent("t1"))
		},
		plan: func(t *testing.T, current map[string]bool) Plan {
			w := baseWorld(gridPane("pane1", "g1"))
			w.Door = &DoorWorld{BodyHeld: true}
			w.Current = current
			return New().Do(descendGesture("pane1", currencyText), w)
		},
		asked: readsBody,
	}, streamRow{
		name: "descending into a held read-only body",
		fn:   "descendContent",
		hold: func(c *cache.Cache) {
			c.PutGrid(&gridwellv1.Grid{Id: "g1"}, []*gridwellv1.Tile{currencyText})
			c.PutFetchedContent("t1", []byte("held"), rpc.ContentBasis{}, c.AskContent("t1"))
		},
		plan: func(t *testing.T, current map[string]bool) Plan {
			w := baseWorld(gridPane("pane1", "g1"))
			w.Door = &DoorWorld{ReadOnly: true, BodyHeld: true}
			w.Current = current
			return New().Do(descendGesture("pane1", currencyText), w)
		},
		asked: readsBody,
	}, streamRow{
		name: "re-engaging a held row",
		fn:   "reEngage",
		hold: holdGrids("g1"),
		plan: func(t *testing.T, current map[string]bool) Plan {
			w := baseWorld(engagedPane("pane1"))
			w.Engage = &EngageWorld{Tile: urlRowIn("g1")}
			w.Current = current
			return New().Do(reEngageGesture("pane1", "r1"), w)
		},
		asked: awaits(RequestGetTile),
	}, streamRow{
		name: "entering a held workspace tile",
		fn:   "enterLevel",
		hold: holdGrids("g1"),
		plan: func(t *testing.T, current map[string]bool) Plan {
			w := baseWorld(gridPane("pane1", "g1"))
			w.Level = &LevelWorld{Tile: level}
			w.Current = current
			return New().Do(enterGesture("pane1", level), w)
		},
		asked: awaits(RequestGetTile),
	}, streamRow{
		name: "descending into a held grid: its landing read from the rows held",
		fn:   "readLanding",
		hold: holdGrids("g2"),
		plan: func(t *testing.T, current map[string]bool) Plan {
			door, body := descentDoor(t)
			w := landingWorld()
			w.Door = &DoorWorld{Child: &GridRows{Tiles: []*gridwellv1.Tile{body}}}
			w.Current = current
			return New().Do(descendGesture("pane1", door), w)
		},
		asked: awaits(RequestGetGrid),
	}, streamRow{
		name: "descending into a visit on its held scratch grid",
		fn:   "descend",
		hold: holdGrids("sg"),
		plan: func(t *testing.T, current map[string]bool) Plan {
			p := gridPane("pane1", "g1")
			p.Scratch = scratch.Grid{Cached: true, ScratchGridID: "sg"}
			w := baseWorld(p)
			w.Door = &DoorWorld{}
			w.Current = current
			visit := &gridwellv1.Tile{Id: "v1", Kind: rpc.KindURL, GridId: "sg", W: 1, H: 1, UrlString: "https://example.test/"}
			return New().Do(descendGesture("pane1", visit), w)
		},
		asked: func(p Plan) bool {
			return slices.ContainsFunc(p.Effects, func(e Effect) bool { return e.Kind == EffFetchGrid && e.GridID == "sg" })
		},
	}, streamRow{
		name: "a transition landing on a held grid",
		fn:   "ReadGrid",
		hold: holdGrids("g1"),
		plan: func(t *testing.T, current map[string]bool) Plan {
			return ReadGrid("g1", World{Current: current})
		},
		asked: asksGrid,
	}, streamRow{
		name: "a landing's text showing a held body",
		fn:   "fetchBody",
		hold: func(c *cache.Cache) {
			c.PutGrid(&gridwellv1.Grid{Id: "g2"}, []*gridwellv1.Tile{landingText})
			c.PutFetchedContent("t2", []byte("held"), rpc.ContentBasis{}, c.AskContent("t2"))
		},
		plan: func(t *testing.T, current map[string]bool) Plan {
			w := landingWorld()
			w.Current = current
			var pl planner
			pl.landingReads(w, &GridRows{Tiles: []*gridwellv1.Tile{landingText}, Bodies: map[string]bool{"t2": true}}, atOrigin(t))
			return pl.plan()
		},
		asked: readsBody,
	}, streamRow{
		name: "a landing's door previewing a held grid",
		fn:   "landingReads",
		hold: holdGrids("g3"),
		plan: func(t *testing.T, current map[string]bool) Plan {
			d := &gridwellv1.Tile{Id: "d1", Kind: rpc.KindDoor, GridId: "g2", W: 2, H: 2, ChildGridId: "g3"}
			w := landingWorld()
			w.Current = current
			var pl planner
			pl.landingReads(w, &GridRows{Tiles: []*gridwellv1.Tile{d}}, atOrigin(t))
			return pl.plan()
		},
		asked: asksGrid,
	})
}

// shimExecutors run a plan's effects, so the verdict their reads carry is
// the planner's (CLAUDE.md: "The planner decides, never the executor").
var shimExecutors = []string{"runNavEffect", "navAwait"}

// shimReads are the shim's read entry points: each asks the node.
var shimReads = []string{"fetchGrid", "fetchGridFor", "refetchGrid", "fetchTileContent", "fetchTileByID", "fetchLinkTarget", "readTileByID", "fetchURLPreview"}

// shimHeld are the shim's lookups of one held grid, row or body.
var shimHeld = []string{"Grid", "TileContent", "cachedTileByID"}

// paintRead is a decided read a paint makes of what it shows: what it reads,
// whether that is a grid, a row or a body, and the decision that enters it.
type paintRead struct {
	what, kind, decision string
}

// paintReadsDecided is option 1 as put to Joe on the factory tile "Ratchet:
// reads inside a paint", and his answer.
const paintReadsDecided = `"A paint reads only when it holds nothing. Record that as the rule. No behaviour change." (Joe, 2026-12-18: "I think I'll just go with your recommendation. 👍")`

// paintReads are the functions of client/wasm that read inside a paint, each
// through nav.PaintRead: the held copy served whether or not it is current,
// the node asked only on a miss, and a gap caught up by the reconnect's
// re-read (cache.Resync). TestPaintReads runs each one's open and gap cells,
// and unrunReads counts a paint read this table does not name, one it names
// that no function makes, and a serve-or-ask outside nav.PaintRead.
var paintReads = map[string]paintRead{
	"chainCrumbTile":      {"a tile crumb's parent grid", "grid", paintReadsDecided},
	"gridIDForPathFrom":   {"a grid on the walk of a place", "grid", paintReadsDecided},
	"doorFind":            {"the parent grid of the bar's door", "grid", paintReadsDecided},
	"drawNodeWithPreview": {"a door's preview grid", "grid", paintReadsDecided},
	"findTileByID":        {"a row by id, from every held grid", "row", paintReadsDecided},
	"shownRow":            {"a link's target row, which the link is drawn from", "row", paintReadsDecided},
	"tileBody":            {"a text's body, a link target's included", "body", paintReadsDecided},
	"workspaceLayout":     {"a workspace tile's layout", "layout", paintReadsDecided},
}

// unrunReads are the read decisions no row runs: a planner function that
// asks for a grid, a row or a body by the currency predicate with no row, a
// read of World.Current outside World.current, and a function of client/wasm
// that looks up what the cache holds and asks the node, deciding between
// serving one and asking with a verdict of its own that no pure test can run.
func unrunReads(t *testing.T, rows []streamRow) []string {
	t.Helper()
	covered := map[string]bool{}
	for _, r := range rows {
		covered[r.fn] = true
	}
	var out []string
	eachFunc(t, ".", func(at string, fd *ast.FuncDecl) {
		decides, indexes := false, false
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				if sel, ok := n.Fun.(*ast.SelectorExpr); ok && slices.Contains([]string{"current", "fetchGrid", "fetchPaneGrid"}, sel.Sel.Name) {
					decides = true
				}
			case *ast.SelectorExpr:
				indexes = indexes || n.Sel.Name == "Current"
			}
			return true
		})
		switch {
		case slices.Contains([]string{"current", "fetchGrid", "fetchPaneGrid"}, fd.Name.Name):
		case indexes:
			out = append(out, at+": reads World.Current outside World.current")
		case decides && !covered[fd.Name.Name]:
			out = append(out, at+": a planner read with no row")
		}
	})
	painting := map[string]bool{}
	catchUp := false
	eachFunc(t, filepath.Join("..", "wasm"), func(at string, fd *ast.FuncDecl) {
		if slices.Contains(shimExecutors, fd.Name.Name) {
			return
		}
		asks, held, paints, resyncs := slices.Contains(shimReads, fd.Name.Name), false, false, false
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if sel.Sel.Name == "PaintRead" {
				paints = true
				if len(call.Args) != 2 || calls(call.Args[0], shimReads) {
					out = append(out, at+": a paint read whose held side asks")
				}
				return false
			}
			asks = asks || slices.Contains(shimReads, sel.Sel.Name)
			held = held || slices.Contains(shimHeld, sel.Sel.Name)
			resyncs = resyncs || sel.Sel.Name == "Resync"
			return true
		})
		catchUp = catchUp || resyncs && asks
		switch {
		case asks && held:
			out = append(out, at+": the shim decides between a held copy and asking")
		case paints && paintReads[fd.Name.Name].what == "":
			out = append(out, at+": a paint read the decided table does not name")
		case paints:
			painting[fd.Name.Name] = true
		}
	})
	for fn := range paintReads {
		if !painting[fn] {
			out = append(out, "client/wasm "+fn+": a decided paint read no function makes through nav.PaintRead")
		}
	}
	if !catchUp {
		out = append(out, "client/wasm: no function reads again the grids cache.Resync names, so no paint read's gap is caught up")
	}
	sort.Strings(out)
	return out
}

// calls reports whether n calls a method or function named one of names.
func calls(n ast.Node, names []string) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && slices.Contains(names, sel.Sel.Name) {
				found = true
			}
		}
		return !found
	})
	return found
}

// paintWorld is what a paint reads, held at version v: a grid holding a text,
// a workspace tile and a link to a target on a grid the cache never read,
// with the layout's and the target's bodies.
const (
	paintGrid   = "n1abcde/7"
	paintText   = "n1abcde/11"
	paintLayout = "n1abcde/12"
	paintTarget = "n1abcde/40"
)

func paintRows(v int64) []*gridwellv1.Tile {
	return []*gridwellv1.Tile{
		{Id: paintText, GridId: paintGrid, Kind: rpc.KindText, Version: v},
		{Id: paintLayout, GridId: paintGrid, Kind: rpc.KindWorkspace, Version: v},
		{Id: "n1abcde/13", GridId: paintGrid, Kind: rpc.KindText, LinkTargetId: paintTarget, Link: true},
	}
}

// paintHeld is the shim's lookup for a paint read of kind, from c alone, and
// the version of the copy it serves.
func paintHeld(c *cache.Cache, kind string) func() (int64, bool) {
	body := func(id string) func() (int64, bool) {
		return func() (int64, bool) { _, ok := c.TileContent(id); return 1, ok }
	}
	switch kind {
	case "grid":
		return func() (int64, bool) {
			g, ok := c.Grid(paintGrid)
			if !ok {
				return 0, false
			}
			return g.Tiles[paintText].GetVersion(), true
		}
	case "row":
		return func() (int64, bool) {
			for _, gid := range c.KnownGridIDs() {
				if g, ok := c.Grid(gid); ok && g.Tiles[paintText] != nil {
					return g.Tiles[paintText].Version, true
				}
			}
			return 0, false
		}
	case "body":
		return body(paintTarget)
	case "layout":
		return body(paintLayout)
	}
	return nil
}

// TestPaintReads runs each decided paint read through nav.PaintRead: with the
// stream open and in a gap a held copy is served and nothing is asked, a miss
// asks once, and once the stream is back the catch-up (cache.Resync, the
// grids it names read again) leaves the paint serving what the node holds
// now or asking for it.
func TestPaintReads(t *testing.T) {
	hold := func() *cache.Cache {
		c := cache.New()
		c.PutGrid(&gridwellv1.Grid{Id: paintGrid}, paintRows(1))
		for _, id := range []string{paintLayout, paintTarget} {
			c.PutFetchedContent(id, []byte("v1"), rpc.ContentBasis{Version: 1}, c.AskContent(id))
		}
		return c
	}
	for fn, r := range paintReads {
		if r.decision == "" || paintHeld(cache.New(), r.kind) == nil {
			t.Errorf("%s: no decision or no kind a paint reads", fn)
			continue
		}
		for _, open := range []bool{true, false} {
			state := map[bool]string{true: "open", false: "gap"}[open]
			t.Run(fn+": held, "+state, func(t *testing.T) {
				c := hold()
				c.NoteStream(open)
				asked := 0
				if _, ok := PaintRead(paintHeld(c, r.kind), func() { asked++ }); !ok || asked != 0 {
					t.Errorf("%s with the stream %s: served = %v, asked %d times; a held copy is served and nothing asked (%s)", r.what, state, ok, asked, r.decision)
				}
			})
			t.Run(fn+": miss, "+state, func(t *testing.T) {
				c := cache.New()
				c.NoteStream(open)
				asked := 0
				if _, ok := PaintRead(paintHeld(c, r.kind), func() { asked++ }); ok || asked != 1 {
					t.Errorf("%s missing with the stream %s: served = %v, asked %d times; want asked once", r.what, state, ok, asked)
				}
			})
		}
		t.Run(fn+": after a gap", func(t *testing.T) {
			c := hold()
			c.NoteStream(true)
			c.NoteStream(false)
			c.NoteStream(true)
			reread := c.Resync(cache.EverySource)
			if !slices.Equal(reread, []string{paintGrid}) {
				t.Fatalf("the catch-up reads %v again, want the held grid %s", reread, paintGrid)
			}
			c.PutGrid(&gridwellv1.Grid{Id: paintGrid}, paintRows(2))
			asked := 0
			v, ok := PaintRead(paintHeld(c, r.kind), func() { asked++ })
			if ok && (r.kind == "body" || r.kind == "layout" || v != 2) {
				t.Errorf("%s after the gap's catch-up serves the copy from before it", r.what)
			}
			if !ok && asked != 1 {
				t.Errorf("%s after the gap's catch-up missed and asked %d times, want once", r.what, asked)
			}
		})
	}
}

// eachFunc visits every function of the package in dir's non-test files.
func eachFunc(t *testing.T, dir string, visit func(at string, fd *ast.FuncDecl)) {
	t.Helper()
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(abs, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				visit(fmt.Sprintf("client/%s/%s:%d %s", filepath.Base(abs), filepath.Base(path), fset.Position(fd.Pos()).Line, fd.Name.Name), fd)
			}
		}
	}
}

// TestStreamAxis runs each read with the stream open, where a held grid is
// current and nothing is asked, and with it down, where it is asked again.
func TestStreamAxis(t *testing.T) {
	rows := streamAxis()
	t.Run("count", func(t *testing.T) {
		unrun := unrunReads(t, rows)
		for _, at := range unrun {
			t.Log(at)
		}
		t.Logf("stream axis count: %d", len(unrun))
	})
	for _, r := range rows {
		for _, open := range []bool{true, false} {
			state := map[bool]string{true: "open", false: "gap"}[open]
			t.Run(r.name+": "+state, func(t *testing.T) {
				c := cache.New()
				r.hold(c)
				c.NoteStream(open)
				if got := r.asked(r.plan(t, c.Current())); got == open {
					t.Fatalf("%s with the stream %s: asked = %v, want %v", r.fn, state, got, !open)
				}
			})
		}
	}
}
