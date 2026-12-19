package cache

import (
	"slices"
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
)

// A link's target sits on a grid this client does not hold. Its row, read by
// id, is held off any grid and kept by the events that name it, as a grid's
// row is: a change folds in and is a change to paint, an older row is
// refused, and a read of its grid takes it into that grid, one holder.
func TestATargetRowIsHeldAndKeptByEvents(t *testing.T) {
	c := New()
	c.PutTarget(&gridwellv1.Tile{Id: "far/7", GridId: "far/3", Kind: rpc.KindURL, Version: 2, AltText: "before"})
	if r := c.Row("far/7"); r.GetAltText() != "before" {
		t.Fatalf("Row = %v, want the target read", r)
	}
	if !c.Apply(changedEvent(&gridwellv1.Tile{Id: "far/7", GridId: "far/3", Kind: rpc.KindURL, Version: 3, AltText: "after"})) {
		t.Error("a change to a held target reported no change")
	}
	if r := c.Row("far/7"); r.GetAltText() != "after" {
		t.Errorf("Row after its change = %v", r)
	}
	if c.Apply(changedEvent(&gridwellv1.Tile{Id: "far/7", GridId: "far/3", Kind: rpc.KindURL, Version: 1, AltText: "older"})) || c.Row("far/7").GetAltText() != "after" {
		t.Error("an older row replaced the held target")
	}
	c.PutTarget(&gridwellv1.Tile{Id: "far/7", GridId: "far/3", Kind: rpc.KindURL, Version: 1, AltText: "older"})
	if c.Row("far/7").GetAltText() != "after" {
		t.Error("an older read replaced the held target")
	}
	c.PutGrid(&gridwellv1.Grid{Id: "far/3"}, []*gridwellv1.Tile{{Id: "far/7", GridId: "far/3", Kind: rpc.KindURL, Version: 4, AltText: "on its grid"}})
	if c.Row("far/7").GetAltText() != "on its grid" || len(c.targets) != 0 {
		t.Errorf("a read of the target's grid left a second holder: %v", c.targets)
	}
	if c.Apply(changedEvent(&gridwellv1.Tile{Id: "far/8", GridId: "far/9", Kind: rpc.KindText, Version: 1})) || c.Row("far/8") != nil {
		t.Error("an event for a row nothing holds stored it")
	}
}

// A target's grid changing is how the files tell a name left; the rows held
// on it are each read again, and one removed from its grid is too.
func TestTargetsToldNamesTheRowsAGridChangeMayHaveTaken(t *testing.T) {
	c := New()
	c.PutTarget(&gridwellv1.Tile{Id: "n/~a", GridId: "n/~d", Kind: rpc.KindText})
	c.PutTarget(&gridwellv1.Tile{Id: "n/~b", GridId: "n/~d", Kind: rpc.KindText})
	c.PutTarget(&gridwellv1.Tile{Id: "n/5", GridId: "n/2", Kind: rpc.KindText})
	grid := &gridwellv1.Event{Payload: &gridwellv1.Event_GridChanged{GridChanged: &gridwellv1.GridChanged{GridId: "n/~d"}}}
	if got := c.TargetsTold(grid); !slices.Equal(got, []string{"n/~a", "n/~b"}) {
		t.Errorf("TargetsTold(GridChanged) = %v", got)
	}
	removed := &gridwellv1.Event{Payload: &gridwellv1.Event_TileRemoved{TileRemoved: &gridwellv1.TileRemoved{GridId: "n/2", TileId: "n/5"}}}
	if got := c.TargetsTold(removed); !slices.Equal(got, []string{"n/5"}) {
		t.Errorf("TargetsTold(TileRemoved) = %v", got)
	}
	elsewhere := &gridwellv1.Event{Payload: &gridwellv1.Event_TileRemoved{TileRemoved: &gridwellv1.TileRemoved{GridId: "n/4", TileId: "n/5"}}}
	if got := c.TargetsTold(elsewhere); len(got) != 0 {
		t.Errorf("a removal from another grid named %v", got)
	}
}

// After a gap no answer can age a target row, so once its source answers it
// goes and the next paint reads it; a dark source's stays.
func TestResyncDropsATargetRowItsSourceCanAnswer(t *testing.T) {
	c := New()
	c.PutTarget(&gridwellv1.Tile{Id: "n1abcde/conn/far/7", GridId: "n1abcde/conn/far/3", Kind: rpc.KindText})
	c.PutTarget(&gridwellv1.Tile{Id: "n1abcde/5", GridId: "n1abcde/2", Kind: rpc.KindText})
	c.NoteHealth("n1abcde/conn", false)
	c.Resync(EverySource)
	if c.Row("n1abcde/5") != nil {
		t.Error("a target row an answering source serves survived the gap")
	}
	if c.Row("n1abcde/conn/far/7") == nil {
		t.Error("a dark source's target row was dropped")
	}
}
