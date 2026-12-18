//go:build js && wasm

package main

import (
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/cache"
	"github.com/josephburnett/gridwell/client/contentrow"
	"github.com/josephburnett/gridwell/client/nav"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/client/textedit"
)

// Tile-by-id resolution: an ephemeral url visit focuses a tile off the pane's
// grid, so the renderer, the url stream and the ascent need a cache-wide
// walk.

// forEachCachedGrid is the one cache-wide sweep, in no defined order; f
// returns false to stop it. By-id lookup, the nav-event url rewrite and the
// url autocomplete all ask what this client knows the same way.
func (a *App) forEachCachedGrid(f func(gid string, g *cache.Grid) bool) {
	for _, gid := range a.c.KnownGridIDs() {
		g, ok := a.c.Grid(gid)
		if !ok {
			continue
		}
		if !f(gid, g) {
			return
		}
	}
}

// cachedTileByID is findTileByID without the miss-side fetch, so the flush
// path stays read-only on the cache.
func (a *App) cachedTileByID(id string) *gridwellv1.Tile {
	var found *gridwellv1.Tile
	a.forEachCachedGrid(func(_ string, g *cache.Grid) bool {
		t, ok := g.Tiles[id]
		if !ok {
			return true
		}
		found = t
		return false
	})
	return found
}

// findTileByID reads the row by id on a miss (nav.PaintRead), since the id
// may name a tile whose grid was never visited, so a later draw resolves.
func (a *App) findTileByID(id string) *gridwellv1.Tile {
	t, _ := nav.PaintRead(func() (*gridwellv1.Tile, bool) {
		t := a.cachedTileByID(id)
		return t, t != nil
	}, func() { a.fetchTileByID(id) })
	return t
}

// contentRow is the row whose content facts t presents (contentrow.Of), from
// the cache alone.
func (a *App) contentRow(t *gridwellv1.Tile) (*gridwellv1.Tile, contentrow.State) {
	dead := t != nil && rpc.LeafLink(t) && a.deadLink(t)
	return contentrow.Of(t, a.cachedTileByID, dead)
}

// askContentRow is contentRow for a descent or a gesture that needs the
// facts: a link whose target is in no cached grid reads it through the by-id
// read, and the draw its grid lands in decides again. A grid preview never
// asks, or a box of links would read every target behind it.
func (a *App) askContentRow(t *gridwellv1.Tile) (*gridwellv1.Tile, contentrow.State) {
	row, s := a.contentRow(t)
	a.fetchLinkTarget(contentrow.Ask(t, s))
	return row, s
}

// tileForPane resolves a tile a pane names. The fallback by-id walk is for a
// tile off the pane's grid: an ephemeral url visit focuses one in the scratch
// grid, and a delete moves a descended row to the trash, neither of which
// re-anchors the pane. False when the tile is not cached yet.
func (a *App) tileForPane(p *pane.Pane, tileID string) (*gridwellv1.Tile, bool) {
	if tileID == "" {
		return nil, false
	}
	if g, ok := a.c.Grid(a.gridIDForPane(p)); ok {
		if t, ok := g.Tiles[tileID]; ok {
			return t, true
		}
	}
	if t := a.findTileByID(tileID); t != nil {
		return t, true
	}
	return nil, false
}

// descendedTile resolves the tile a pane is descended into, false when it is
// not descended.
func (a *App) descendedTile(p *pane.Pane) (*gridwellv1.Tile, bool) {
	return a.tileForPane(p, p.ContentID())
}

// focusedTextDescent is the one read behind every text overlay: the focused
// pane, its descended row (nil until the row lands), the box the pane
// occupies, and textedit.DecideDescent's verdict on what shows. A pane whose
// view is pending shows no overlay, since one would open on the placeholder's
// mode and scroll.
func (a *App) focusedTextDescent() (*pane.Pane, *gridwellv1.Tile, pane.Rect, textedit.Descent) {
	p := a.tree.FocusedPane()
	if p == nil || p.ContentID() == "" || p.ViewPending {
		return nil, nil, pane.Rect{}, textedit.Descent{}
	}
	t, _, _, d := a.textDescentOf(p)
	return p, t, a.paneRect(p.ID), d
}

// textDescentOf is what pane p, descended, shows of its row t: shown, the
// row whose content it presents, nil until it lands, whether that takes no
// edits, and textedit.DecideDescent's verdict.
func (a *App) textDescentOf(p *pane.Pane) (t, shown *gridwellv1.Tile, readOnly bool, d textedit.Descent) {
	t, _ = a.descendedTile(p)
	if t != nil {
		readOnly = a.tileReadOnly(t)
	}
	shown = t
	if t != nil && rpc.TextDocument(t) {
		// A link's presentation is its target's, so a target not read yet
		// is a row that has not landed.
		shown, _ = a.askContentRow(t)
	}
	return t, shown, readOnly, textedit.DecideDescent(shown, readOnly, p.TextMode)
}

// descentKind classifies what the pane is descended into, off the one
// resolver, so the url arm and the shell arm cannot disagree about an
// ephemeral visit. rpc.DescentOf owns the classification.
func (a *App) descentKind(p *pane.Pane) rpc.Descent {
	if p == nil {
		return rpc.DescentNone
	}
	t, ok := a.descendedTile(p)
	if !ok {
		return rpc.DescentNone
	}
	return rpc.DescentOf(t)
}
