// Package dragdrop turns cursor positions into grid cell coordinates and
// decides what a drag release does. DecideDrop is the one verdict both the
// in-flight preview and the commit obey.
package dragdrop

import (
	"math"

	"google.golang.org/protobuf/proto"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
)

// Pane is one pane laid out on screen showing a grid at a live view. NewPane
// is its one constructor, so a cell is a finite size above zero and every
// conversion between screen and cells is finite: no draw loop or drop can
// divide by a zoom of zero.
type Pane struct {
	x, y, w, h float64 // the pane's screen rectangle
	view       rpc.Framing
	cellPx     float64
}

// NewPane refuses a rectangle with no area or a cell size that is not one.
func NewPane(x, y, w, h float64, view rpc.Framing, cellPx float64) (Pane, bool) {
	if !rpc.Finite(x) || !rpc.Finite(y) || !rpc.Finite(w) || !rpc.Finite(h) || w <= 0 || h <= 0 ||
		!rpc.Finite(cellPx) || cellPx <= 0 {
		return Pane{}, false
	}
	return Pane{x, y, w, h, view, cellPx}, true
}

// View is the live view the pane shows.
func (p Pane) View() rpc.Framing { return p.view }

// Cell is one cell's size on screen in pixels.
func (p Pane) Cell() float64 { return p.cellPx * p.view.Zoom() }

// ScreenToCell returns floating-point cells; the caller floors or rounds.
func (p Pane) ScreenToCell(sx, sy float64) (float64, float64) {
	cellSize := p.Cell()
	cx := p.view.Cx() + (sx-(p.x+p.w/2))/cellSize
	cy := p.view.Cy() + (sy-(p.y+p.h/2))/cellSize
	return cx, cy
}

func (p Pane) CellToScreen(cx, cy float64) (float64, float64) {
	cellSize := p.Cell()
	sx := p.x + p.w/2 + (cx-p.view.Cx())*cellSize
	sy := p.y + p.h/2 + (cy-p.view.Cy())*cellSize
	return sx, sy
}

// Shows reports whether the cell box at (x, y), w by h, reaches into the pane:
// the one cull, so what is drawn and what is said to be shown agree.
func (p Pane) Shows(x, y, w, h float64) bool {
	left, top := p.CellToScreen(x, y)
	cellSize := p.Cell()
	return left+w*cellSize >= p.x && top+h*cellSize >= p.y &&
		left <= p.x+p.w && top <= p.y+p.h
}

// CellAt floors; see FloorCellAt.
func (p Pane) CellAt(sx, sy float64) (int64, int64) {
	cx, cy := p.ScreenToCell(sx, sy)
	return int64(math.Floor(cx)), int64(math.Floor(cy))
}

// SnapToCell rounds halves away from zero, so the snap is symmetric about
// zero. It is where a dragged tile comes to rest; FloorCellAt is which cell
// the cursor is inside.
func SnapToCell(c float64) int64 {
	if c >= 0 {
		return int64(c + 0.5)
	}
	return int64(c - 0.5)
}

// FloorCellAt reports N for every interior point of cell N, which is what a
// hit-test needs; SnapToCell would miss the lower-right half of every cell.
func FloorCellAt(originX, originY, cellSize, sx, sy float64) (int64, int64) {
	return int64(math.Floor((sx - originX) / cellSize)),
		int64(math.Floor((sy - originY) / cellSize))
}

// HiddenMatch reports whether a tile is skipped during render because a move
// carries it. It matches by tile id: matching on anything a copy shares with
// its source would make every copy vanish during the drag.
func HiddenMatch(hidden Carry, hiddenPaneID, currentPaneID string, tileID string) bool {
	return hiddenPaneID == currentPaneID && hidden.Has(tileID)
}

// ChildPreview's Origin is the screen coordinate of child cell (0, 0).
type ChildPreview struct {
	OriginX, OriginY float64
	CellPx           float64
}

// ChildPreviewFor takes previewRatio, child cells per parent cell, from the
// caller's zoomtrans.Door.Ratio. The result is independent of pane size.
func ChildPreviewFor(parent Pane, door struct {
	X, Y, W, H     int64
	ViewCx, ViewCy float64
}, previewRatio float64) ChildPreview {
	parentCell := parent.Cell()
	previewCell := parentCell * previewRatio
	doorLeft, doorTop := parent.CellToScreen(float64(door.X), float64(door.Y))
	doorCenterX := doorLeft + float64(door.W)*parentCell/2
	doorCenterY := doorTop + float64(door.H)*parentCell/2
	return ChildPreview{
		OriginX: doorCenterX - door.ViewCx*previewCell,
		OriginY: doorCenterY - door.ViewCy*previewCell,
		CellPx:  previewCell,
	}
}

func (cp ChildPreview) ChildCellAtScreen(sx, sy float64) (float64, float64) {
	return (sx - cp.OriginX) / cp.CellPx, (sy - cp.OriginY) / cp.CellPx
}

func (cp ChildPreview) CellToScreen(cx, cy float64) (float64, float64) {
	return cp.OriginX + cx*cp.CellPx, cp.OriginY + cy*cp.CellPx
}

func TileContainsCell(x, y, w, h, cx, cy int64) bool {
	return cx >= x && cx < x+w && cy >= y && cy < y+h
}

// RectsOverlap is the predicate the server's overlap check applies, so the
// drop preflight and MoveTile cannot disagree about a collision.
func RectsOverlap(ax, ay, aw, ah, bx, by, bw, bh int64) bool {
	return ax < bx+bw && bx < ax+aw && ay < by+bh && by < ay+ah
}

// InTileCenter scales with the tile, so the copy and link handle feels the
// same at every zoom and on a 1x1 tile.
func InTileCenter(x, y, w, h int64, cellX, cellY float64) bool {
	xf, yf := float64(x), float64(y)
	wf, hf := float64(w), float64(h)
	return cellX >= xf+wf/3 && cellX <= xf+2*wf/3 &&
		cellY >= yf+hf/3 && cellY <= yf+2*hf/3
}

// ResizeAnchors is captured when a right-button tile resize starts. Pin is the
// corner opposite the click quadrant and ClickCell the cursor's rounded cell,
// so a delta translates cell for cell.
type ResizeAnchors struct {
	PinX, PinY               int64
	OrigMovingX, OrigMovingY int64
	ClickCellX, ClickCellY   int64
}

func ResizeAnchorsFor(x, y, w, h int64, cellXf, cellYf float64) ResizeAnchors {
	var a ResizeAnchors
	midX := float64(x) + float64(w)/2
	midY := float64(y) + float64(h)/2
	if cellXf >= midX {
		a.PinX = x
		a.OrigMovingX = x + w
	} else {
		a.PinX = x + w
		a.OrigMovingX = x
	}
	if cellYf >= midY {
		a.PinY = y
		a.OrigMovingY = y + h
	} else {
		a.PinY = y + h
		a.OrigMovingY = y
	}
	a.ClickCellX = int64(math.Round(cellXf))
	a.ClickCellY = int64(math.Round(cellYf))
	return a
}

// ResizeFromCursor keeps each side at least 1.
func ResizeFromCursor(a ResizeAnchors, curCellX, curCellY int64) (int64, int64, int64, int64) {
	movX := a.OrigMovingX + (curCellX - a.ClickCellX)
	movY := a.OrigMovingY + (curCellY - a.ClickCellY)
	x, w := RangeFromAnchors(a.PinX, movX, a.OrigMovingX > a.PinX)
	y, h := RangeFromAnchors(a.PinY, movY, a.OrigMovingY > a.PinY)
	return x, y, w, h
}

// RangeFromAnchors puts the range on the side first clicked when the anchors
// meet, so the rectangle keeps its identity across the crossover.
func RangeFromAnchors(pin, moving int64, origRight bool) (start, length int64) {
	if moving == pin {
		if origRight {
			return pin, 1
		}
		return pin - 1, 1
	}
	if moving > pin {
		return pin, moving - pin
	}
	return moving, pin - moving
}

// MoveForbidden reports whether the server would reject a left-drag that
// moves to another grid: either end is known not to move its tiles
// (Grid.moves). An end not yet read is left to the server, and a left-drag
// that links is no move.
func MoveForbidden(sameGrid, movesAsLink, srcMoves, srcKnown, dstMoves, dstKnown bool) bool {
	if sameGrid || movesAsLink {
		return false
	}
	return srcKnown && !srcMoves || dstKnown && !dstMoves
}

// Intent is fixed by the press that arms the drag and never re-derived, so the
// preview and the commit cannot disagree with the gesture the user started.
type Intent int

const (
	// IntentMove is a left-drag, and the zero value a menu drag
	// leaves unset.
	IntentMove Intent = iota
	IntentCopy        // a right-drag
	IntentLink        // ctrl with a right-drag
)

// Creates: a copy and a link both do, so the source stays put and is a
// neighbor the drop must not land on, and MoveForbidden does not apply.
func (i Intent) Creates() bool { return i != IntentMove }

// DropAction is the verdict for a release and its preview. The commit and the
// ghost both route through DecideDrop, so they cannot drift apart.
type DropAction int

const (
	// DropNavigate is a bare click in any pane: descend, ascend or select,
	// placing nothing.
	DropNavigate      DropAction = iota
	DropNavigateSplit            // that click asking for a split at press
	DropFromMenu
	DropPanEnd   // an empty-space drag, which persists the viewport
	DropDelete   // a release over the source pane's trashcan button
	DropRejected // snaps back
	DropMove
	DropCopy
	// DropLink creates a link, a door to another namespace for a grid and a leaf link
	// otherwise. The source is untouched and identity never migrates.
	DropLink
	// DropPaste pastes what the carry names (paste.Text) into the shell or
	// the raw text under the cursor; nothing moves.
	DropPaste
	// DropTemplate copies the tile under the copy swatch's release into the
	// templates grid.
	DropTemplate
	// DropReorder moves a template to the strip slot under the release,
	// the templates between sliding over (menu.Reorder).
	DropReorder
)

// DropInput is every world-read a drop decision needs, gathered once before
// any teardown clears the drag state. It holds no App fields and no js.Value,
// so a cleared field can never be read late. The grabbed tile stands for
// everything the drag carries; Occupied is Carry.Occupied's verdict for all.
type DropInput struct {
	Started bool
	// SplitNav is gesture.SplitNav at left-press time, fixed there so letting
	// the key go mid-click cannot change the verdict.
	SplitNav   bool
	FromMenu   bool
	Intent     Intent
	TileID     string // "" for a pan or empty-space drag
	OverDelete bool
	HasTarget  bool
	// OverContent is a release with no target over a pane descended into a
	// tile that takes no drop: a live page, a rendered, info or hex text.
	OverContent bool
	Forbidden   bool
	// TargetRefusesTiles is a destination known not to accept tiles
	// (Grid.accepts_tiles), which rejects an arrival before the RPC. A
	// left-drag that moves is not creation, and is exempt; Forbidden gates it.
	TargetRefusesTiles bool
	SameGrid           bool
	SameCell           bool
	Occupied           bool
	// MovesAsLink is CarryMovesAsLink over what the drag carries: a left-drag
	// links.
	MovesAsLink bool
	// CopiesAsLink is CarryCopiesAsLink over what the drag carries: a
	// right-drag links.
	CopiesAsLink bool
	// PasteTarget is a release over a shell, its tile on a grid or its live
	// pane, or over a pane descended into a text in raw mode or one that
	// takes no edits: a right-drop pastes, refused for PasteRefusal
	// (paste.Refusal, paste.TextRefusal) when it is not "", and a left-drop
	// is refused (PasteNeedsRight).
	PasteTarget  bool
	PasteRefusal string
	// CopySwatch is a drag of the + menu's copy swatch, and OverTile a tile
	// under its release, one on a grid or the one a pane is descended into.
	CopySwatch, OverTile bool
	// Device made the press, fixed at the press; CarriesFile, a carried row
	// is a file or a directory (rpc.OnDisk). A finger's carry of one is
	// refused a move to another grid and a delete (FingerNoFile), and an
	// agent's paste into a shell is refused (AgentNoShell).
	Device      Device
	CarriesFile bool
	// PasteShell is a PasteTarget that is a shell, its tile or its live pane.
	PasteShell bool
	// CarriesEphemeral is a carried row on the scratch grid (rpc.Ephemeral):
	// a visit's crumb, whose right-drag moves it (KeepsVisit).
	CarriesEphemeral bool
	// FromCrumb is a drag from a crumb (wsbar.ActionCrumbDrag), whose
	// trashcan is refused (CrumbNoDelete).
	FromCrumb bool
	// MenuRefusal is menu.DropOn's reason a + menu swatch's release is
	// refused, "" when it lands or says nothing.
	MenuRefusal string
	// OverStrip is a template's left-drag over a slot of the open menu's
	// templates, which reorders them (Joe, 2026-12-02).
	OverStrip bool
}

// Device is what made a press: the mouse, a finger, or an agent acting on a
// screen it was handed (client/sight), whose pointer is the mouse's own
// events dispatched by the page.
type Device int

const (
	Mouse Device = iota
	Touch
	Agent
)

// AgentNoShell is why an agent's right-drop onto a shell is refused: shells
// are not reachable by an agent (Joe, 2026-12-19: "let's lift all but
// shells. for both sets.").
const AgentNoShell = "an agent does not paste into a shell: shells are not reachable by an agent"

// PadRefusal is why a press on a live shell's key pad, or on the button that
// opens it, does nothing, "" for the user's: shells are out as in AgentNoShell.
func PadRefusal(d Device) string {
	if d == Agent {
		return "an agent sends no keys to a shell: shells are not reachable by an agent"
	}
	return ""
}

// FingerNoFile is why a finger's drag of a file or a directory onto another
// directory's grid or the trashcan is refused: those are the disk's
// destructive gestures, a mouse's alone. Placing a file within its grid,
// copying it and every gesture on a Gridwell tile stay a finger's too.
const FingerNoFile = "a finger does not move or delete a file; use a mouse"

// EphemeralNoFarMove is why a visit's crumb dropped on a far node's grid is
// refused: the drop is the visit's move (KeepsVisit), and nothing moves
// across a connection.
const EphemeralNoFarMove = "an ephemeral visit does not move across a connection"

// PasteNeedsRight is why a left-drop onto a paste target is refused: a
// paste leaves the tile where it is, as a copy does, and a left-drag moves
// (Joe, 2026-11-16).
const PasteNeedsRight = "only a right-drag pastes; a left-drag moves"

// CrumbNoDelete is why a crumb's drag released on the trashcan is refused:
// nothing is deleted from the bar (Joe, 2026-11-19).
const CrumbNoDelete = "a crumb's drag copies; it does not delete"

// Why a drop is refused, told (Joe, 2026-11-19); the last three, its own
// cell, no pane and the copy swatch over no tile, are decided silent.
const (
	CellTaken, TakesNoTiles    = "that cell is taken", "this grid takes no new tiles"
	MovesNoTiles, TakesNoDrop  = "this grid does not move tiles", "nothing here takes a drop"
	sameCell, noTarget, noTile = "same cell", "no target", "no tile"
)

// Told is the reason a refused drop tells the user, "" when it says nothing.
func Told(in DropInput) string {
	if why := WhyRejected(in); why != sameCell && why != noTarget && why != noTile {
		return why
	}
	return ""
}

// NoEntry is whether the ghost wears the no-entry badge: a move the server
// would refuse, or a refusal the user is told.
func NoEntry(in DropInput) bool {
	return in.Forbidden || in.PasteRefusal != "" || Told(in) != ""
}

// CarryCopiesAsLink: rpc.CopyOf makes a link of every row copied onto dest,
// the node's verdict read on this side, accepts being Grid.accepts_tiles of
// the grid the rows sit on. A carry with any row that copies is a copy, and
// the server decides each row; a door on a grid not yet read copies.
func CarryCopiesAsLink(rows []*gridwellv1.Tile, dest string, accepts, known bool) bool {
	if len(rows) == 0 {
		return false
	}
	for _, r := range rows {
		as, _ := rpc.CopyOf(r, dest, rpc.SameNode(r.GetId(), dest), func() bool { return accepts || !known })
		if as != rpc.CopyLinkGrid && as != rpc.CopyLinkTile {
			return false
		}
	}
	return true
}

// CopyDrawn is the row a copy of row onto dest at (x, y) is drawn as until
// the node answers, what rpc.CopyOf makes of it as the ghost promised: a link
// to what it names, dashed, or row's kind, name and size, without the bytes,
// preview or grid the node mints. Nil for a copy the node would refuse.
// readsBytes is whether the copy reads row's content from the node, a leaf's
// or a file's, so the content this client still owes row has to land before
// the copy is sent. accepts and known are CarryCopiesAsLink's.
func CopyDrawn(row *gridwellv1.Tile, dest string, accepts, known bool, x, y int64) (drawn *gridwellv1.Tile, readsBytes bool) {
	as, target := rpc.CopyOf(row, dest, rpc.SameNode(row.GetId(), dest), func() bool { return accepts || !known })
	n := &gridwellv1.Tile{Kind: row.Kind, AltText: row.AltText, Named: row.Named}
	switch as {
	case rpc.CopyRefused:
		return nil, false
	case rpc.CopyLinkTile:
		n.LinkTargetId, n.Link = target, true
	case rpc.CopyLinkGrid:
		n.Kind, n.ChildGridId, n.Link = rpc.KindDoor, target, true
	}
	n.GridId, n.X, n.Y, n.W, n.H = dest, x, y, row.W, row.H
	return n, as == rpc.CopyLeaf || as == rpc.CopyFile
}

// CreateDrawn is the row a CreateTile of req is drawn as until the node
// answers: the asked row on its grid, dashed when it names a target, since a
// create that names one makes a link. Nil for a file or a directory, whose
// row the files make on disk under its path.
func CreateDrawn(req *gridwellv1.CreateTileRequest) *gridwellv1.Tile {
	if req.GetFile() || req.GetTile() == nil {
		return nil
	}
	n := proto.CloneOf(req.Tile)
	n.GridId = req.GridId
	n.Link = rpc.LeafLink(n) || n.ChildGridId != ""
	return n
}

// CarryMovesAsLink: rpc.MoveRefusal refuses a row of the carry onto dest, so
// the left-drag links the whole carry rather than moving some of it. The
// Gridwell layer is one space over home and every directory of a node, so a
// Gridwell row moves between them; a file onto a Gridwell grid, or anything
// across a connection, links.
func CarryMovesAsLink(rows []*gridwellv1.Tile, dest string) bool {
	for _, r := range rows {
		if rpc.MoveRefusal(&gridwellv1.MoveTileRequest{TileId: r.GetId(), GridId: dest}) != "" {
			return true
		}
	}
	return false
}

// KeepsVisit is a visit's crumb right-dragged to a release that is no paste:
// the drop moves the visit's row, so what was ephemeral is kept, where any
// other crumb's right-drag copies (Joe, 2026-11-19). A move is no creation,
// so its world-reads are a move's (Forbidden, a vacated cell), not a copy's.
func KeepsVisit(in DropInput) bool {
	return in.CarriesEphemeral && in.FromCrumb && in.Intent == IntentCopy && !in.PasteTarget
}

// Moves is whether the drop would move the rows it carries rather than make
// new ones: a left-drag, or a visit kept (KeepsVisit).
func Moves(in DropInput) bool { return !in.Intent.Creates() || KeepsVisit(in) }

// DecideDrop's branch order is the decision: an earlier arm wins. HasTarget
// sits above every arm that lands something in a grid, so none commits against
// a destination the target resolution refused; only the pan and the trashcan,
// which land in no grid, stand above it.
func DecideDrop(in DropInput) DropAction {
	v, _ := decideDrop(in)
	return v
}

// WhyRejected is the arm that made DecideDrop answer DropRejected, "" for any
// other verdict.
func WhyRejected(in DropInput) string {
	_, why := decideDrop(in)
	return why
}

func decideDrop(in DropInput) (DropAction, string) {
	switch {
	case !in.Started && in.SplitNav:
		return DropNavigateSplit, ""
	case !in.Started:
		return DropNavigate, ""
	case in.CopySwatch && in.OverTile:
		return DropTemplate, ""
	case in.CopySwatch:
		return DropRejected, noTile
	case in.TileID == "" && !in.FromMenu:
		return DropPanEnd, ""
	case in.OverDelete && in.Device == Touch && in.CarriesFile:
		return DropRejected, FingerNoFile
	case in.OverDelete && in.FromCrumb:
		return DropRejected, CrumbNoDelete
	case in.OverDelete:
		return DropDelete, ""
	case in.OverStrip:
		return DropReorder, ""
	case !in.HasTarget && in.OverContent:
		return DropRejected, TakesNoDrop
	case !in.HasTarget:
		return DropRejected, noTarget
	case in.FromMenu && in.MenuRefusal != "":
		return DropRejected, in.MenuRefusal
	case in.FromMenu:
		return DropFromMenu, ""
	case in.PasteTarget && in.Intent == IntentMove:
		return DropRejected, PasteNeedsRight
	case in.PasteTarget && in.PasteShell && in.Device == Agent:
		return DropRejected, AgentNoShell
	case in.PasteTarget && in.PasteRefusal != "":
		return DropRejected, in.PasteRefusal
	case in.PasteTarget:
		return DropPaste, ""
	case in.Device == Touch && in.CarriesFile && in.Intent == IntentMove && !in.SameGrid && !in.MovesAsLink:
		return DropRejected, FingerNoFile
	case KeepsVisit(in) && in.MovesAsLink:
		return DropRejected, EphemeralNoFarMove
	case in.Forbidden:
		return DropRejected, MovesNoTiles
	case in.TargetRefusesTiles && (!Moves(in) || in.MovesAsLink):
		return DropRejected, TakesNoTiles
	case in.SameCell:
		return DropRejected, sameCell
	case in.Occupied:
		return DropRejected, CellTaken
	case KeepsVisit(in):
		return DropMove, ""
	case in.Intent == IntentCopy && !in.CopiesAsLink:
		return DropCopy, ""
	case in.Intent != IntentMove || in.MovesAsLink:
		return DropLink, ""
	default:
		return DropMove, ""
	}
}

// GhostPlan is how the in-flight drag ghost renders for a drop verdict.
type GhostPlan struct {
	TargetCellSize float64 // size the ghost lerps toward
	Fragmentation  float64 // 1 shatters into the trashcan
	Forbidden      bool    // draw the no-entry badge
	// Link draws the dashed ghost and chain badge. Without it a left-drag that
	// links would look like a move and the survivor read as a duplicate.
	Link   bool
	Cursor string // CSS cursor: "" or "not-allowed"
	// Outline outlines the tile the drop acts on, as the trashcan is lit: the
	// shell or the text a paste lands in, the tile the copy swatch copies.
	Outline bool
	// Why is written under the no-entry badge: the reason a refusal is told
	// (Told).
	Why string
}

// GhostPlanForDrop takes both cell sizes because the ghost takes a different
// one per verdict, and the input the verdict was decided on. The preview
// gathers no placement, so its ghost never wears a taken cell: the commit
// does the overlap check and tells it.
func GhostPlanForDrop(action DropAction, in DropInput, srcCellSize, targetCellSize float64) GhostPlan {
	forbidden := NoEntry(in)
	switch action {
	case DropDelete:
		return GhostPlan{TargetCellSize: srcCellSize * 0.2, Fragmentation: 1.0}
	case DropLink:
		return GhostPlan{TargetCellSize: targetCellSize, Link: true}
	case DropPaste:
		return GhostPlan{TargetCellSize: targetCellSize, Outline: true}
	case DropTemplate:
		return GhostPlan{TargetCellSize: srcCellSize, Link: in.CopiesAsLink, Outline: true}
	case DropReorder:
		return GhostPlan{TargetCellSize: srcCellSize}
	case DropRejected:
		if forbidden {
			return GhostPlan{TargetCellSize: srcCellSize,
				Forbidden: true, Cursor: "not-allowed", Why: Told(in)}
		}
		return GhostPlan{TargetCellSize: srcCellSize}
	default: // DropMove / DropCopy
		return GhostPlan{TargetCellSize: targetCellSize}
	}
}

// DropsIntoDoor: a drop over an open door lands in its grid, unless the
// door is carried, since one dropped into its own subtree is a cycle the
// server rejects. isDoor is rpc.IsDoorKind's, keeping api/rpc out of here.
func DropsIntoDoor(isDoor bool, childGridID, tileID string, carried Carry) bool {
	return isDoor && childGridID != "" && !carried.Has(tileID)
}
