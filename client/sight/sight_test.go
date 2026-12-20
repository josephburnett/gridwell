package sight

import (
	"encoding/json"
	"testing"

	"github.com/josephburnett/gridwell/client/gesture"
	"github.com/josephburnett/gridwell/client/theme"
)

// A paint's records are the sight once it ends, panes in id order with the
// tiles drawn in each, and the paint in progress never shows.
func TestRecorderIsTheLastFinishedPaint(t *testing.T) {
	var r Recorder
	r.Begin(800, 600)
	r.Pane(Pane{ID: "p2", Anchor: "n/1"})
	r.Pane(Pane{ID: "p1", Anchor: "n/1", Focused: true})
	r.Tile("p1", Tile{ID: "n/5", Kind: "text", Rect: Rect{10, 20, 30, 30}})
	r.Tile("nope", Tile{ID: "n/6"})
	r.Bar(Bar{Rect: Rect{0, 570, 800, 30}})
	r.Crumb(Crumb{Index: 0, Tile: "n/1"})
	r.State(nil, Keyboard{Owner: "canvas", Pane: "p1"}, Control{State: "free"})
	if got := r.Last(); len(got.Panes) != 0 {
		t.Fatalf("a paint in progress shows: %+v", got)
	}
	r.End()
	got := r.Last()
	if len(got.Panes) != 2 || got.Panes[0].ID != "p1" || len(got.Panes[0].Tiles) != 1 || len(got.Panes[1].Tiles) != 0 {
		t.Fatalf("panes = %+v", got.Panes)
	}
	if got.Bar == nil || len(got.Bar.Crumbs) != 1 || got.Keyboard.Pane != "p1" {
		t.Fatalf("sight = %+v", got)
	}
	// The next paint starts empty and does not reach the sight handed out.
	r.Begin(800, 600)
	r.Pane(Pane{ID: "p1"})
	r.End()
	if again := r.Last(); len(again.Panes) != 1 || again.Bar != nil || len(again.Panes[0].Tiles) != 0 {
		t.Fatalf("a paint kept the last one's records: %+v", again)
	}
	if len(got.Panes) != 2 || got.Panes[0].Tiles[0].ID != "n/5" {
		t.Fatalf("a later paint changed a sight handed out: %+v", got.Panes)
	}
}

// The dark mark is in the sight where the paint drew it: over a pane, or on
// the tile drawn next, and no paint after keeps it.
func TestTheDarkMarkIsWhereItWasDrawn(t *testing.T) {
	var r Recorder
	r.Begin(800, 600)
	r.Pane(Pane{ID: "p1"})
	r.Pane(Pane{ID: "p2"})
	r.Dark("p2", "")
	r.Dark("", "n/5")
	r.Tile("p1", Tile{ID: "n/5"})
	r.Tile("p1", Tile{ID: "n/6"})
	r.End()
	got := r.Last()
	if got.Panes[0].Dark || !got.Panes[1].Dark {
		t.Errorf("pane dark = %v, %v, want only p2", got.Panes[0].Dark, got.Panes[1].Dark)
	}
	if !got.Panes[0].Tiles[0].Dark || got.Panes[0].Tiles[1].Dark {
		t.Errorf("tiles = %+v, want only n/5 dark", got.Panes[0].Tiles)
	}
	r.Begin(800, 600)
	r.Dark("", "n/6")
	r.Begin(800, 600)
	r.Pane(Pane{ID: "p1"})
	r.Tile("p1", Tile{ID: "n/6"})
	r.End()
	if r.Last().Panes[0].Tiles[0].Dark {
		t.Error("a paint begun again kept the last one's dark mark")
	}
}

// Every owner and family has its word, and the JSON is the shape look answers.
func TestWords(t *testing.T) {
	for k := gesture.OwnerCanvas; k <= gesture.OwnerPage; k++ {
		if k.String() == "" {
			t.Errorf("owner %d has no word", k)
		}
	}
	for f := theme.FamilyGrid; f <= theme.FamilyMuted; f++ {
		if FamilyWord(f) == "" {
			t.Errorf("family %d has no word", f)
		}
	}
	var r Recorder
	r.Begin(1, 1)
	r.End()
	b, err := json.Marshal(r.Last())
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"width", "height", "panes", "keyboard", "control"} {
		if _, ok := back[k]; !ok {
			t.Errorf("the sight's JSON has no %s: %s", k, b)
		}
	}
}
