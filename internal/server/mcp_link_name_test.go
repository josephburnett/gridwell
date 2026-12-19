package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/internal/mcpapi"
)

// An agent reads a link's name as its target's, as a screen shows it, from
// read_tiles, read_grid and find alike, and a dead link's as the last name
// it had (Joe, 2026-12-19: "fix 1, 3, 4-7").
func TestTheMCPAPIAnswersALinksNameAsItsTargets(t *testing.T) {
	n := newMCPNode(t)
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	rt := newRouter(n.srv)
	ctx := context.Background()
	links := map[string]string{} // link id -> the name it must answer
	for _, grid := range []string{n.root, n.feedRoot} {
		url := landed(t, items(t, s, "create", map[string]any{"kind": "url", "grid": grid, "address": "https://example.com/"})[0])
		link := landed(t, items(t, s, "copy", map[string]any{"id": url.ID, "grid": n.root, "link": true})[0])
		// Renamed with no stream open: a far name only read is never the
		// link's stored label, so the answer must resolve it.
		if _, err := rt.SetTile(ctx, &gridwellv1.SetTileRequest{TileId: url.ID, Version: url.Version, Rename: "target of " + link.ID}); err != nil {
			t.Fatal(err)
		}
		links[link.ID] = "target of " + link.ID
	}
	page := filepath.Join(n.dir, "page.pdf")
	if err := os.WriteFile(page, []byte("%PDF-1.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dead := landed(t, items(t, s, "copy", map[string]any{"id": rpc.QualifyID(rpc.UUIDOf(n.root), rpc.KeyTileID(page)), "grid": n.root, "link": true})[0])
	landed(t, items(t, s, "rename", map[string]any{"id": dead.ID, "name": "last name"})[0])
	if err := os.Remove(page); err != nil {
		t.Fatal(err)
	}
	links[dead.ID] = "last name"

	var grid mcpapi.GridOut
	call(t, s, "read_grid", map[string]any{"id": n.root}, &grid)
	for _, tl := range grid.Tiles {
		if want, ok := links[tl.ID]; ok && tl.Name != want {
			t.Errorf("read_grid: link %s named %q, want %q", tl.ID, tl.Name, want)
		}
	}
	for id, want := range links {
		if r := readTiles(t, s, id)[0]; r.Tile.Name != want {
			t.Errorf("read_tiles: link %s named %q (%s), want %q", id, r.Tile.Name, r.Verdict, want)
		}
		var found mcpapi.FindOut
		call(t, s, "find", map[string]any{"query": "id:" + id}, &found)
		if len(found.Hits) != 1 || found.Hits[0].Tile.Name != want {
			t.Errorf("find id:%s = %+v, want one hit named %q", id, found.Hits, want)
		}
	}
	var found mcpapi.FindOut
	call(t, s, "find", map[string]any{"query": "last name"}, &found)
	if !slices.ContainsFunc(found.Hits, func(h mcpapi.Hit) bool { return h.Tile.ID == dead.ID }) {
		t.Errorf("find by a dead link's last name = %+v, want the link", found.Hits)
	}
}
