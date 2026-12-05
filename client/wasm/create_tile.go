//go:build js && wasm

package main

import (
	"context"
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/client/traceevent"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/cache"
	"github.com/josephburnett/gridwell/client/dragdrop"
	"github.com/josephburnett/gridwell/client/menu"
	"github.com/josephburnett/gridwell/client/pane"
)

// The create RPCs, one per primitive, each placing a 1x1 tile. Nothing
// decides anything here: a create takes the grid and cell the drop verdict
// already allowed. openConfigureURL rides along because a bare url tile's
// address is asked for on its first descent, not at create.

// createTile is the one create call. Every primitive and link lands its row
// through here, drawn from the gesture as dragdrop.CreateDrawn says, so the
// label the outbox keys on and the continuation the row feeds are one shape
// rather than a copy per caller.
func (a *App) createTile(label, gid string, req *gridwellv1.CreateTileRequest,
	onSuccess func(*gridwellv1.Tile)) {
	a.postTileMutate(label, gid, dragdrop.CreateDrawn(req), func(ctx context.Context) (*gridwellv1.Tile, error) {
		return a.cl.CreateTile(ctx, req)
	}, onSuccess)
}

// createAt is the create of every primitive but markdown: an empty tile of
// kind at a cell, none of them descending: a door is unnamed and named from inside,
// through the bar title; a url has no address, which its first descent
// prompts for; a shell's first descent creates its private tmux, and
// re-descending reattaches to it; a workspace has no layout blob, so it is
// never-arranged and its first descent installs the default single pane.
func createAt(label, kind string) func(a *App, gid string, cellX, cellY int64) {
	return func(a *App, gid string, cellX, cellY int64) {
		a.createTile(label, gid, &gridwellv1.CreateTileRequest{GridId: gid,
			Tile: &gridwellv1.Tile{Kind: kind, X: cellX, Y: cellY, W: 1, H: 1}}, nil)
	}
}

// createOnDisk is the file and directory swatches' create: the name modal
// titled title, then the request menu.DiskCreate builds of kind, an empty
// name making nothing.
func createOnDisk(label, title, kind string) func(a *App, gid string, cellX, cellY int64) {
	return func(a *App, gid string, cellX, cellY int64) {
		a.openEntryModal(nameEntry(title), func(name string) {
			if req, ok := menu.DiskCreate(gid, kind, name, cellX, cellY); ok {
				a.createTile(label, gid, req, nil)
			}
		}, nil)
	}
}

func (a *App) createTextAtCell(gid string, data []byte, cellX, cellY int64) {
	req := &gridwellv1.CreateTileRequest{GridId: gid,
		Tile: &gridwellv1.Tile{Kind: rpc.KindText, X: cellX, Y: cellY, W: 1, H: 1}}
	a.postTileMutate("CreateText", gid, dragdrop.CreateDrawn(req), func(ctx context.Context) (*gridwellv1.Tile, error) {
		return a.cl.CreateWithContent(ctx, req, data)
	}, nil)
}

// openConfigureURL prompts for a bare url tile's address on its first
// descent. Submitting writes the address as content, versioned and bumping,
// and then descends, so the fill-in flows straight into the page.
func (a *App) openConfigureURL(p *pane.Pane, t *gridwellv1.Tile) {
	gid := a.gridIDForPane(p)
	paneID, id := p.ID, t.Id
	// The address is content, so the write claims the row's basis as the
	// descent saw it.
	claim := rpc.BasisOf(t)
	candidates := a.urlSuggestCandidates(rpc.UUIDOf(gid))
	a.openURLModal(candidates, func(url string) {
		go func() {
			// The plain dispatcher, not postWriteContent: the typed url has
			// no cache entry behind it, so the content path's rule that the
			// dirty entry is the record cannot cover it. The dispatcher
			// parks this closure instead.
			var tile *gridwellv1.Tile
			err := a.do(write{
				label: "ConfigureURL", gid: gid, id: id,
				source: "url", failText: "url save failed",
				call: func(ctx context.Context) error {
					t, werr := a.cl.WriteContent(ctx, id, claim, []byte(url))
					if werr == nil {
						tile = t
					}
					return werr
				},
			})
			if err != nil {
				return
			}
			a.c.PutWriteResponse(tile.GridId, tile, cache.WroteAddress)
			fp := a.tree.FindPane(paneID)
			if fp == nil || fp.ContentID() != "" {
				return
			}
			a.descend(fp, tile)
			a.draw(traceevent.WhyMenu)
		}()
	}, func() {
		a.draw(traceevent.WhyMenu)
	})
}
