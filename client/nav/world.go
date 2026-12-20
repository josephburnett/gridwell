package nav

import (
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/caps"
	"github.com/josephburnett/gridwell/client/errsurface"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/client/scratch"
)

// The world snapshot: gather then execute. Every impure read is resolved up
// front, so this package holds no App field and no js.Value. What the machine
// can derive it projects rather than receives, since a snapshot field would be
// a copy. Three-valued facts stay three-valued: not known yet is not no.

// PaneView is one pane as navigation reads it.
type PaneView struct {
	ID string
	// Stack is a copy: the machine reads it and returns a new one, holding no
	// place of its own between calls.
	Stack pane.Stack
	// View is the live viewport, the transition's scratch values
	// mid-animation; none when the pane shows no view.
	View rpc.View
	Rect pane.Rect
	// GridID is the grid the place names, resolved by the gatherer because the
	// walk reads the cache and kicks its own fetches.
	GridID string
	// Scratch rides the pane rather than each verb's own half, so the ascent's
	// ephemeral delete and the restore's heal cannot disagree.
	Scratch scratch.Grid
}

// Notice is a resolved errsurface report, carried by value so the machine
// never asks the health classifier itself.
type Notice struct {
	Severity errsurface.Severity
	Source   string
	Message  string
}

// DoorWorld is what only the shim can resolve about the door row.
type DoorWorld struct {
	DeadLink bool // deadlink.DeadTile
	IsLink   bool // isLinkTile, the row's link declaration
	// Health is sourcehealth.ClickNotice for a link with no child grid, nil
	// when there is none or the question does not arise.
	Health   *Notice
	ReadOnly bool // tileReadOnly for the door row
	BodyHeld bool // the cache holds the door row's body
	// Child is the grid the door opens as the cache holds it, nil when not
	// held.
	Child *GridRows
}

// LeaveWorld is the frame being left, resolved against the row that owns it.
type LeaveWorld struct {
	// DescendedTile is the cache-wide walk that finds an off-grid ephemeral
	// visit, nil when the row vanished or was never cached.
	DescendedTile  *gridwellv1.Tile
	DoorGridID     string // the grid the door row lives in, one level out
	DoorGridCached bool
	// DoorTile is the door row, nil when the grid holds none, as for a +
	// menu portal.
	DoorTile *gridwellv1.Tile
	// DoorRow is the frame's door row wherever the cache holds it, an
	// ephemeral door's on the scratch grid included; nil when not cached.
	DoorRow *gridwellv1.Tile
	// LandingView is persistedGridView for the grid being landed on, nil when
	// nothing is persisted or the owning row is not cached.
	LandingView *rpc.Framing
	// LandingGridID is the grid the popped place names, "" when the walk to it
	// missed.
	LandingGridID string
}

// EngageWorld is the content row a re-engage reads.
type EngageWorld struct {
	// Tile is the row as the cache holds it, nil when no cached grid holds it.
	Tile *gridwellv1.Tile
}

func (ew *EngageWorld) tile() *gridwellv1.Tile {
	if ew == nil {
		return nil
	}
	return ew.Tile
}

// LevelWorld is a workspace tile's row as the cache holds it: what a level landing
// zooms out onto, and what entering one opens off when its grid is current.
// nil, or a nil Tile, means it is not cached.
type LevelWorld struct {
	Tile *gridwellv1.Tile
}

func (lw *LevelWorld) tile() *gridwellv1.Tile {
	if lw == nil {
		return nil
	}
	return lw.Tile
}

// RestoreTile is one cached row as the URL restore reads it.
type RestoreTile struct {
	ChildGridID string
	IsDoor      bool
	IsContent   bool

	// The leaf's half. Only the trailing id can be a content leaf, but only
	// the walk knows which that is, so every row carries it.
	TextDocument bool
	ReadOnly     bool
	TextY        int64
	TextMode     string
	// Unread is a leaf link's target while the cache does not hold its row;
	// once it does, the leaf's half is the target's (contentrow.Shown).
	Unread string
}

// RestoreWorld is the cache as the URL walk reads it. The whole cached set is
// projected because which grids a path reaches is what the walk decides, and
// gather-then-execute admits no callback across the seam.
type RestoreWorld struct {
	Grids map[string]map[string]RestoreTile
	// Failed is the grid-load latch: a grid the server already refused is not
	// asked again, and the walk stops there rather than suspending.
	Failed map[string]bool
	// RootViews is persistedGridView's root arm against the focused pane's
	// rect, keyed by grid id because which one the address names is the
	// machine's to decode.
	RootViews map[string]rpc.Framing
}

func (rw *RestoreWorld) rows(gridID string) (map[string]RestoreTile, bool) {
	if rw == nil {
		return nil, false
	}
	g, ok := rw.Grids[gridID]
	return g, ok
}

func (rw *RestoreWorld) failed(gridID string) bool {
	return rw != nil && rw.Failed[gridID]
}

func (rw *RestoreWorld) rootView(gridID string) rpc.View {
	if rw == nil {
		return rpc.View{}
	}
	if f, ok := rw.RootViews[gridID]; ok {
		return rpc.Saved(f)
	}
	return rpc.View{}
}

// World is one navigation snapshot.
type World struct {
	Focus string
	Panes []PaneView
	// Parked is the place of every pane in the levels the window is inside
	// (pane.Levels.Parked): they hold a visit as a pane on screen does.
	Parked []pane.Stack
	Home   string

	// The renderer's constants, bound here rather than duplicated: cell size
	// at zoom 1, the length of a descent, the log-zoom-to-pixel weighting of
	// the duration split, and the inner-box inset a content descent
	// calibrates against.
	CellPx         float64
	TransitionMs   float64
	ZoomDistFactor float64
	TextSideInset  float64
	// TextScale is a text preview's scale before its content zoom.
	TextScale float64

	Animating  map[string]bool // trans.Active per pane
	MenuOpenOn string          // the pane the + menu is open on, "" for none
	Caps       caps.Caps
	LevelDepth int
	LevelTop   *pane.Level
	// LevelRow is the top level's workspace tile as the cache holds it, and
	// LevelScratch the scratch rule of the pane it was entered from: an
	// ephemeral one is retired on leaving.
	LevelRow     *gridwellv1.Tile
	LevelScratch scratch.Grid
	// LevelSaving is a write of the top level's tile on its save chain, in
	// flight or waiting: a row the chain's own write moved is not another
	// writer's.
	LevelSaving bool

	// The cached liveness probe results, keyed by tmux (shellconn.TmuxKey).
	// Known is separate because not probed yet is not dead.
	ShellAlive      map[string]bool
	ShellAliveKnown map[string]bool

	// Current is every grid the cache holds current (cache.Current). The
	// event stream keeps those true, so a plan never asks for one again.
	Current map[string]bool

	// One per verb: a descent, an ascent hop, a restore and every step of its
	// walk, a workspace tile landing, a re-engage.
	Door    *DoorWorld
	Leave   *LeaveWorld
	Restore *RestoreWorld
	Level   *LevelWorld
	Engage  *EngageWorld
}

func (w World) Pane(id string) (PaneView, bool) {
	for _, p := range w.Panes {
		if p.ID == id {
			return p, true
		}
	}
	return PaneView{}, false
}

// current reports that the cache holds gridID current; "" is a grid only the
// executor can resolve, which is never known current.
func (w World) current(gridID string) bool {
	return gridID != "" && w.Current[gridID]
}

// otherPaneHolds reports that a pane other than paneID, on screen or parked,
// has tileID in its place, descended into it or inside it through a door, so
// leaving does not delete it: a split or a workspace tile's capture copies the
// place, and the copy's ascent must not delete the row the source still shows.
func (w World) otherPaneHolds(paneID, tileID string) bool {
	for _, p := range w.Panes {
		if _, ok := p.Stack.LevelOf(tileID); ok && p.ID != paneID {
			return true
		}
	}
	for _, st := range w.Parked {
		if _, ok := st.LevelOf(tileID); ok {
			return true
		}
	}
	return false
}
