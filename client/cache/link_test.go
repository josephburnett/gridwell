package cache

import (
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
)

// A link shows its target's body by the target's id, read from no grid this
// client holds, so the event that ages that body changes no held grid: the
// body it drops is the change, and Apply says so, or the link keeps its old
// paint until something else draws. An event that drops nothing changes
// nothing.
func TestApplyReportsABodyItAged(t *testing.T) {
	c := New()
	c.PutFetchedContent("far/7", []byte("before"), vb(1), c.AskContent("far/7"))
	target := &gridwellv1.Tile{Id: "far/7", GridId: "far/3", Kind: rpc.KindText, Version: 2}
	ev := &gridwellv1.Event{Payload: &gridwellv1.Event_TileChanged{TileChanged: &gridwellv1.TileChanged{Tile: target, ContentChanged: true}}}
	if !c.Apply(ev) {
		t.Error("the event that aged a body shown through a link reported no change")
	}
	if _, ok := c.TileContent("far/7"); ok {
		t.Error("the aged body survived")
	}
	if c.Apply(ev) {
		t.Error("the same event again, with nothing left to age, reported a change")
	}
	if c.Apply(changedEvent(&gridwellv1.Tile{Id: "far/8", GridId: "far/3", Kind: rpc.KindText, Version: 2})) {
		t.Error("an event for a row nothing holds reported a change")
	}
}
