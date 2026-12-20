package nav

import (
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/client/pane"
)

// A change to the open level's workspace tile that another writer made
// replaces the open tree with the arrangement on disk, with no gesture; the
// level's own writes, landed or on its save chain, replace nothing.
func TestAnotherWritersLayoutIsAdoptedWithNoGesture(t *testing.T) {
	m := New()
	w := openLevelWorld("pt1", 1) // basis 4
	plan := m.Do(Gesture{Kind: GestureAdoptLevel, Door: &gridwellv1.Tile{Id: "pt1", Version: 5}}, w)
	await := only(t, plan, EffAwait)
	if await.Request.Kind != RequestReadLayout || await.Request.ID != "pt1" {
		t.Fatalf("await = %+v, want the layout on disk read, as a reconcile reads it", await.Request)
	}

	for name, g := range map[string]Gesture{
		"the level's own version": {Kind: GestureAdoptLevel, Door: &gridwellv1.Tile{Id: "pt1", Version: 4}},
		"another tile":            {Kind: GestureAdoptLevel, Door: &gridwellv1.Tile{Id: "pt9", Version: 9}},
		"no row":                  {Kind: GestureAdoptLevel},
	} {
		if plan := m.Do(g, w); len(plan.Effects) != 0 || plan.Next != nil {
			t.Errorf("%s: adopted %v", name, kinds(plan))
		}
	}
	if plan := m.Do(Gesture{Kind: GestureAdoptLevel, Door: &gridwellv1.Tile{Id: "pt1", Version: 5}}, baseWorld(gridPane("p1", "g1"))); len(plan.Effects) != 0 {
		t.Errorf("adopted with no level open: %v", kinds(plan))
	}

	// While the level's own write is on its chain the row may be its own: it
	// is judged again once the chain has drained.
	w.LevelSaving = true
	row := &gridwellv1.Tile{Id: "pt1", Version: 5}
	e := only(t, m.Do(Gesture{Kind: GestureAdoptLevel, Door: row}, w), EffAdoptAfterSaves)
	if e.TileID != "pt1" || e.Tile != row {
		t.Fatalf("after saves = %+v, want the tile and its row carried", e)
	}

	// With no row told, the cache's is read.
	w.LevelSaving, w.LevelRow = false, &gridwellv1.Tile{Id: "pt1", Version: 6}
	only(t, m.Do(Gesture{Kind: GestureAdoptLevel}, w), EffAwait)
}

// A row past the basis whose layout is the bytes the level already holds,
// a rename's from another window, moves only the basis: the tree and its live
// surfaces stand.
func TestAdoptingTheSameArrangementKeepsTheTree(t *testing.T) {
	m := New()
	w := openLevelWorld("pt1", 1)
	disk := layoutBytes(t)
	pane.MarkSaved(w.LevelTop, disk)
	await := only(t, m.Do(Gesture{Kind: GestureAdoptLevel, Door: &gridwellv1.Tile{Id: "pt1", Version: 5}}, w), EffAwait)
	plan := m.Resume(await.Token, Result{OK: true, Data: disk, Version: 5}, w)
	e := only(t, plan, EffReplaceLevel)
	if e.Tree != nil || e.Level.Basis != 5 || len(plan.Effects) != 1 || plan.Next != nil {
		t.Fatalf("plan = %v (replace %+v), want the basis moved to 5 and nothing else", kinds(plan), e)
	}
}

// A leave's last landing judges the level it shows again, which may have
// been written while it was parked.
func TestALevelShownAgainIsJudgedForAdoption(t *testing.T) {
	m := New()
	plan := m.Do(Gesture{Kind: GestureLandLevel, Count: 0}, openLevelWorld("pt1", 1))
	if plan.Next == nil || plan.Next.Kind != GestureAdoptLevel {
		t.Fatalf("next = %+v, want the level shown again judged", plan.Next)
	}
}
