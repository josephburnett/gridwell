package pane

import (
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
)

// A needed surface captures on a change, at most every floor; any of told,
// changed or the floor missing is nothing, and an idle surface writes nothing
// however long it is needed.
func TestFreshCapturesOnAChangeAtMostEveryFloor(t *testing.T) {
	const floor = 5000
	var f Fresh
	if c, at := f.Due(0, floor); c || at != 0 {
		t.Fatalf("unneeded: capture %v at %v", c, at)
	}
	f.Need(true)
	if c, _ := f.Due(100, floor); !c {
		t.Fatal("the need's start did not capture a surface whose stored preview predates it")
	}
	f.Took(100)
	if c, at := f.Due(150, floor); c || at != 0 {
		t.Fatalf("in flight: capture %v at %v", c, at)
	}
	f.Done()
	if c, at := f.Due(9000, floor); c || at != 0 {
		t.Fatalf("idle: capture %v at %v", c, at)
	}
	f.Change()
	if c, at := f.Due(2000, floor); c || at != 5100 {
		t.Fatalf("a change inside the floor: capture %v at %v, want at 5100", c, at)
	}
	if c, _ := f.Due(5100, floor); !c {
		t.Fatal("the floor elapsed with a change pending and nothing captured")
	}
	f.Took(5100)
	f.Change() // during the capture: kept for the next
	f.Done()
	if c, at := f.Due(6000, floor); c || at != 10100 {
		t.Fatalf("a change during a capture: capture %v at %v", c, at)
	}
	f.Need(false)
	if c, at := f.Due(20000, floor); c || at != 0 {
		t.Fatalf("need stopped: capture %v at %v", c, at)
	}
}

// Once nothing watches it, a surface cannot say it is unchanged.
func TestFreshUnwatchedIsChanged(t *testing.T) {
	var f Fresh
	f.Need(true)
	f.Took(1)
	f.Done()
	if f.Changed() {
		t.Fatal("changed straight after a capture")
	}
	f.Need(false)
	if !f.Changed() {
		t.Fatal("unchanged while nothing watched it")
	}
	f.Took(2) // an agent's read while unneeded
	f.Done()
	if !f.Changed() {
		t.Fatal("unchanged after a capture nothing watches past")
	}
}

// A pane holding a live surface names its tile and the grid that tile sits
// on, a link's target's own grid when it is cached.
func TestMarkLiveNamesTheTileAndItsGrid(t *testing.T) {
	v := &gridwellv1.SetViewRequest{Panes: []*gridwellv1.ViewPane{
		{Id: "p1", GridId: "n/1", ContentId: "n/5"},
		{Id: "p2", GridId: "n/1", ContentId: "n/7"},
		{Id: "p3", GridId: "n/1"},
	}}
	MarkLive(v, []Holder{{PaneID: "p1", TileID: "n/5"}, {PaneID: "p2", TileID: "n/9"}}, func(tile string) string {
		if tile == "n/9" {
			return "n/3"
		}
		return ""
	})
	for _, c := range []struct{ tile, grid string }{{"n/5", "n/1"}, {"n/9", "n/3"}, {"", ""}} {
		p := v.Panes[0]
		v.Panes = v.Panes[1:]
		if p.LiveTileId != c.tile || p.LiveGridId != c.grid {
			t.Errorf("%s: live %q on %q, want %q on %q", p.Id, p.LiveTileId, p.LiveGridId, c.tile, c.grid)
		}
	}
}
