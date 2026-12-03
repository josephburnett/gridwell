package menu

import (
	"reflect"
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/cache"
)

func at(id string, s int) *gridwellv1.Tile {
	x, y := rpc.TemplateCell(s)
	return &gridwellv1.Tile{Id: id, X: x, Y: y, W: 1, H: 1}
}

// TestTemplatesAreInSlotOrder pins the strip's order: by slot, the
// template's own cell, never by when it was made.
func TestTemplatesAreInSlotOrder(t *testing.T) {
	got := Templates([]*gridwellv1.Tile{at("n/2", 6), at("n/9", 0), at("n/10", 3)})
	var ids []string
	for _, n := range got {
		ids = append(ids, n.Id)
	}
	if want := []string{"n/9", "n/10", "n/2"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("Templates = %v, want %v", ids, want)
	}
	if len(Templates(nil)) != 0 {
		t.Error("an unread grid has templates")
	}
}

// replay applies shifts to held, failing where a move lands on a held slot,
// as the node's overlap check would refuse it.
func replay(t *testing.T, held map[int]string, shifts []Shift) map[int]string {
	t.Helper()
	cur := map[int]string{}
	for s, id := range held {
		cur[s] = id
	}
	for _, sh := range shifts {
		if cur[sh.Slot] != "" {
			t.Fatalf("%s lands on slot %d, held by %s: the node refuses it", sh.ID, sh.Slot, cur[sh.Slot])
		}
		for s, id := range cur {
			if id == sh.ID {
				delete(cur, s)
			}
		}
		cur[sh.Slot] = sh.ID
	}
	return cur
}

// TestReorderSlidesTheTemplatesBetween pins the insertion: a drop on a held
// slot slides the templates between it and the dragged one's old slot one
// over, each move landing on a slot already left.
func TestReorderSlidesTheTemplatesBetween(t *testing.T) {
	held := map[int]string{0: "a", 1: "b", 2: "c", 3: "d"}
	for _, tc := range []struct {
		name string
		id   string
		to   int
		want map[int]string
	}{
		{"down the row", "d", 1, map[int]string{0: "a", 1: "d", 2: "b", 3: "c"}},
		{"up the row", "a", 2, map[int]string{0: "b", 1: "c", 2: "a", 3: "d"}},
		{"a swap with a neighbour", "b", 0, map[int]string{0: "b", 1: "a", 2: "c", 3: "d"}},
		{"onto an empty slot", "b", 7, map[int]string{0: "a", 2: "c", 3: "d", 7: "b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := replay(t, held, Reorder(held, tc.id, tc.to)); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("after the reorder = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestReorderStopsAtAHole pins that the slide ends at the first empty slot,
// so a template past it stays where it was left.
func TestReorderStopsAtAHole(t *testing.T) {
	held := map[int]string{0: "a", 1: "b", 3: "d", 4: "e"}
	shifts := Reorder(held, "e", 0)
	want := map[int]string{0: "e", 1: "a", 2: "b", 3: "d"}
	if got := replay(t, held, shifts); !reflect.DeepEqual(got, want) {
		t.Errorf("after the reorder = %v, want %v", got, want)
	}
	for _, s := range shifts {
		if s.ID == "d" {
			t.Errorf("d, past the hole at 2, moved: %v", shifts)
		}
	}
}

// TestReorderOntoItsOwnSlotMovesNothing pins the drop back home.
func TestReorderOntoItsOwnSlotMovesNothing(t *testing.T) {
	if s := Reorder(map[int]string{0: "a", 1: "b"}, "b", 1); s != nil {
		t.Errorf("Reorder onto its own slot = %v, want nothing", s)
	}
}

// TestLandedIsEachTemplatesLastSlot pins what the hover draws: a template
// stepping aside is drawn where it ends.
func TestLandedIsEachTemplatesLastSlot(t *testing.T) {
	held := map[int]string{0: "a", 1: "b"}
	if got, want := Landed(Reorder(held, "b", 0)), map[string]int{"a": 1, "b": 0}; !reflect.DeepEqual(got, want) {
		t.Errorf("Landed = %v, want %v", got, want)
	}
}

// TestReorderLeavesAPendingTemplate pins that a slide never names a row the
// node has not minted: its move would carry an id the node does not hold.
func TestReorderLeavesAPendingTemplate(t *testing.T) {
	const pending = "pending-1"
	if !cache.Provisional(pending) {
		t.Fatal("the test's id is not a pending one")
	}
	if s := Reorder(map[int]string{0: "a", 1: pending, 2: "c"}, "c", 0); s != nil {
		t.Errorf("Reorder through a pending template = %v, want nothing", s)
	}
}
