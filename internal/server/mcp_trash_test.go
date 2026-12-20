package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/internal/mcpapi"
)

// trashed is a tile an agent put in the trash through the MCP API, and the
// ids that must still read once every MCP tool has been run against it: the
// tile, and for a door every tile on its grid.
type trashed struct {
	name string
	id   string
	held []string
}

// trashAll makes one of each kind of tile that can sit in the trash, here
// and on the far node, and deletes each through the MCP API once, which
// moves it to the trash's month grid.
func trashAll(t *testing.T, n *mcpNode) (map[string]*trashed, []string) {
	t.Helper()
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*trashed{}
	add := func(name string, tile mcpapi.Tile, held ...string) {
		out[name] = &trashed{name: name, id: tile.ID, held: append([]string{tile.ID}, held...)}
	}
	for _, side := range []struct{ prefix, grid string }{{"", n.root}, {"far ", n.feedRoot}} {
		text := mkText(t, s, side.grid, "# "+side.prefix+"note\nbody")
		door := landed(t, items(t, s, "create", map[string]any{"kind": "door", "grid": side.grid, "name": side.prefix + "box"})[0])
		inside := mkText(t, s, door.ChildGrid, "inside")
		inner := landed(t, items(t, s, "create", map[string]any{"kind": "door", "grid": door.ChildGrid, "name": "inner"})[0])
		deep := mkText(t, s, inner.ChildGrid, "deep")
		target := mkText(t, s, side.grid, "target")
		link := landed(t, items(t, s, "copy", map[string]any{"id": target.ID, "grid": side.grid, "link": true})[0])
		work := landed(t, items(t, s, "create", map[string]any{"kind": "workspace", "grid": side.grid, "name": side.prefix + "work"})[0])
		for _, v := range items(t, s, "delete", map[string]any{"id": text.ID}, map[string]any{"id": door.ID},
			map[string]any{"id": link.ID}, map[string]any{"id": work.ID}) {
			if v.Verdict != "ok" {
				t.Fatalf("%sfirst delete = %+v, want it moved to the trash", side.prefix, v)
			}
		}
		add(side.prefix+"text", text)
		add(side.prefix+"door", door, inside.ID, inner.ID, deep.ID)
		add(side.prefix+"nested door", inner, deep.ID)
		add(side.prefix+"nested text", inside)
		add(side.prefix+"link", link, target.ID)
		add(side.prefix+"workspace", work)
	}
	month := readOne(t, s, out["text"].id).Tile.Grid
	trash, err := n.home.TrashGridID(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var tg mcpapi.GridOut
	call(t, s, "read_grid", map[string]any{"id": rpc.QualifyID(rpc.UUIDOf(n.root), trash)}, &tg)
	for _, d := range tg.Tiles {
		if d.ChildGrid == month {
			out["month door"] = &trashed{name: "month door", id: d.ID, held: []string{d.ID, out["text"].id, out["door"].id}}
		}
	}
	if out["month door"] == nil {
		t.Fatalf("the trash grid holds %+v, want the month door onto %s", tg.Tiles, month)
	}
	var every []string
	for _, tr := range out {
		every = append(every, tr.held...)
	}
	return out, every
}

// gone reports whether the router finds no row for id, as a destroy leaves it.
func gone(t *testing.T, n *mcpNode, id string) bool {
	t.Helper()
	_, err := newRouter(n.srv).GetTile(context.Background(), &gridwellv1.GetTileRequest{TileId: id})
	return err != nil
}

// stillThere fails unless every id has its row.
func stillThere(t *testing.T, n *mcpNode, after string, ids []string) {
	t.Helper()
	for _, id := range ids {
		if gone(t, n, id) {
			t.Errorf("after %s, %s is destroyed, want it still there", after, id)
		}
	}
}

// An MCP delete of a tile already in the trash, here or on a far node,
// nested under a trashed door or the month's door itself, is refused with
// the reason unless it says destroy, and the row, its content and its grid
// stay; with destroy it is the trashcan's destroy, a door's grid and
// everything on it included. destroy of a tile outside the trash is refused.
// The trashcan, which says neither, destroys as it always has.
func TestAnMCPDeleteDestroysATrashedTileOnlyWhenItSaysSo(t *testing.T) {
	n := newMCPNode(t)
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	all, every := trashAll(t, n)
	for name, tr := range all {
		v := items(t, s, "delete", map[string]any{"id": tr.id})[0]
		if !strings.HasPrefix(v.Verdict, "refused:") || !strings.Contains(v.Verdict, "already in the trash; a delete with destroy destroys it") {
			t.Errorf("%s: a second MCP delete = %q, want it refused as already in the trash", name, v.Verdict)
		}
	}
	stillThere(t, n, "a second MCP delete", every)
	if body := readOne(t, s, all["far text"].id).Body; body == nil || *body != "# far note\nbody" {
		t.Fatalf("the far text's body = %v, want it as written", body)
	}

	for _, grid := range []string{n.root, n.feedRoot} {
		live := mkText(t, s, grid, "live")
		v := items(t, s, "delete", map[string]any{"id": live.ID, "destroy": true})[0]
		if !strings.HasPrefix(v.Verdict, "refused:") || !strings.Contains(v.Verdict, "only a tile in the trash is destroyed; delete moves it there first") {
			t.Errorf("destroy of a live tile on %s = %q, want it refused", grid, v.Verdict)
		}
		if gone(t, n, live.ID) || readOne(t, s, live.ID).Tile.Grid != grid {
			t.Errorf("a refused destroy moved or destroyed %s", live.ID)
		}
	}

	targets := []string{all["link"].held[1], all["far link"].held[1]}
	for _, name := range []string{"nested text", "far nested door", "door", "far door", "link", "far link", "far workspace"} {
		tr := all[name]
		v := items(t, s, "delete", map[string]any{"id": tr.id, "destroy": true})[0]
		if v.Verdict != "ok" || v.Deleted != tr.id {
			t.Fatalf("%s: destroy = %+v, want it destroyed", name, v)
		}
		for _, id := range tr.held {
			if !slices.Contains(targets, id) && !gone(t, n, id) {
				t.Errorf("%s: after its destroy %s is still there", name, id)
			}
		}
	}
	stillThere(t, n, "destroying the links", targets)

	text := readOne(t, s, all["text"].id).Tile
	if _, err := newRouter(n.srv).DeleteTile(context.Background(), &gridwellv1.DeleteTileRequest{TileId: text.ID, ClaimVersion: text.Version,
		Claim: &gridwellv1.Placement{GridId: text.Grid, X: text.X, Y: text.Y, W: text.W, H: text.H}}); err != nil {
		t.Fatalf("the trashcan's delete of a trashed tile = %v, want it destroyed", err)
	}
	if !gone(t, n, text.ID) {
		t.Fatalf("after the trashcan's delete the text is still there")
	}
}

// No MCP tool destroys a tile it does not name with destroy: every tool the
// API lists, run against every kind of tile in the trash, leaves each of them
// and everything on their grids there. A tool this table does not run fails
// it, so a new one is held too.
func TestNoMCPToolDestroysATileUnasked(t *testing.T) {
	n := newMCPNode(t)
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	all, every := trashAll(t, n)
	at := func(tr *trashed) mcpapi.Tile { return readOne(t, s, tr.id).Tile }
	tools := map[string]func(*trashed) map[string]any{
		"sessions":   func(*trashed) map[string]any { return map[string]any{} },
		"read_grid":  func(tr *trashed) map[string]any { return map[string]any{"id": at(tr).Grid} },
		"read_tiles": func(tr *trashed) map[string]any { return map[string]any{"ids": []string{tr.id}} },
		"find":       func(tr *trashed) map[string]any { return map[string]any{"query": "id:" + tr.id} },
		"select": func(tr *trashed) map[string]any {
			return map[string]any{"grid": at(tr).Grid, "add": []string{tr.id}}
		},
		"rename": func(tr *trashed) map[string]any {
			return map[string]any{"items": []any{map[string]any{"id": tr.id, "name": "renamed"}}}
		},
		"write": func(tr *trashed) map[string]any {
			return map[string]any{"items": []any{map[string]any{"id": tr.id, "body": "rewritten"}, map[string]any{"grid": at(tr).Grid, "body": "new"}}}
		},
		"create": func(tr *trashed) map[string]any {
			return map[string]any{"items": []any{map[string]any{"kind": "door", "grid": at(tr).Grid}}}
		},
		"copy": func(tr *trashed) map[string]any {
			return map[string]any{"items": []any{map[string]any{"id": tr.id}, map[string]any{"id": tr.id, "link": true}}}
		},
		"delete": func(tr *trashed) map[string]any {
			return map[string]any{"items": []any{map[string]any{"id": tr.id}, map[string]any{"id": tr.id}}}
		},
		"set": func(tr *trashed) map[string]any {
			return map[string]any{"items": []any{
				map[string]any{"id": tr.id, "framing": map[string]any{"x": 1, "y": 1, "zoom": 1}},
				map[string]any{"id": tr.id, "text": map[string]any{"y": 5}},
				map[string]any{"id": tr.id, "content_zoom": 1.5},
				map[string]any{"id": tr.id, "frozen": true}}}
		},
		"sources": func(*trashed) map[string]any { return map[string]any{} },
		"disable": func(*trashed) map[string]any {
			return map[string]any{"items": []any{map[string]any{"source": "nowhere"}}}
		},
		"dump":    func(*trashed) map[string]any { return map[string]any{"limit": 1} },
		"look":    func(*trashed) map[string]any { return map[string]any{"session": "nowhere"} },
		"take":    func(*trashed) map[string]any { return map[string]any{"session": "nowhere", "name": "trash test"} },
		"release": func(*trashed) map[string]any { return map[string]any{"session": "nowhere", "lease": "none"} },
		// An acting tool is the user's own input on a screen the user handed
		// over, so it reaches a destroy only as the user's trashcan does, under
		// an approved take (Joe, 2026-12-19: "let's lift all but shells. for
		// both sets."); with no take it reaches nothing (TestMCPPressReachesThePageUnderTheLease).
		"press": func(*trashed) map[string]any {
			return map[string]any{"session": "nowhere", "lease": "none", "at": map[string]any{"pane": "p1"}}
		},
		"wheel": func(*trashed) map[string]any {
			return map[string]any{"session": "nowhere", "lease": "none", "at": map[string]any{"pane": "p1"}, "dy": 1}
		},
		"type": func(*trashed) map[string]any {
			return map[string]any{"session": "nowhere", "lease": "none", "text": "x"}
		},
		"key": func(*trashed) map[string]any {
			return map[string]any{"session": "nowhere", "lease": "none", "keys": []string{"Enter"}}
		},
		"move": func(tr *trashed) map[string]any {
			return map[string]any{"items": []any{map[string]any{"id": tr.id, "x": 40, "y": 40}}}
		},
	}
	listed, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range listed.Tools {
		if tools[tl.Name] == nil {
			t.Fatalf("the MCP tool %s is not run against the trash here: add it", tl.Name)
		}
		names = append(names, tl.Name)
	}
	// move last: it takes a tile out of the trash.
	names = append(slices.DeleteFunc(names, func(name string) bool { return name == "move" }), "move")
	for _, tool := range names {
		for _, tr := range all {
			res := callRaw(t, s, tool, tools[tool](tr))
			t.Logf("%s on the trashed %s: error=%v %.160s", tool, tr.name, res.IsError, toolText(res))
		}
		stillThere(t, n, tool, every)
	}
}

// A directory deleted through the MCP API goes to the OS trash and the
// Gridwell tile over it to Gridwell's; deleting its path again, with
// destroy or without, is refused as dead, and neither trash loses anything.
// destroy of a file or a directory on disk is refused: nothing here empties
// the OS trash.
func TestASecondMCPDeleteOfADirectoryDestroysNothing(t *testing.T) {
	osTrash := t.TempDir()
	n := newMCPNodeTrashing(t, func(d *os.File, name string) error {
		return os.Rename(filepath.Join(d.Name(), name), filepath.Join(osTrash, name))
	})
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(n.dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	dirID := rpc.QualifyID(rpc.UUIDOf(n.root), rpc.KeyTileID(sub))
	over := mkText(t, s, dirID, "over the directory")
	v := items(t, s, "delete", map[string]any{"id": dirID, "destroy": true})[0]
	if !strings.Contains(v.Verdict, "not in Gridwell's trash, so it is not destroyed") {
		t.Fatalf("destroy of a directory = %q, want it refused", v.Verdict)
	}
	if _, err := os.Stat(sub); err != nil {
		t.Fatalf("a refused destroy moved the directory: %v", err)
	}
	verdicts(t, "delete", items(t, s, "delete", map[string]any{"id": dirID}), "ok")
	trashedOver := readOne(t, s, over.ID).Tile
	verdicts(t, "delete", items(t, s, "delete", map[string]any{"id": dirID}, map[string]any{"id": dirID, "destroy": true}), "dead link:", "dead link:")
	if got := readOne(t, s, over.ID).Tile; got.Grid != trashedOver.Grid || got.Version != trashedOver.Version {
		t.Fatalf("the tile over the directory = %+v after a second delete, want it in the trash as it was, %+v", got, trashedOver)
	}
	if _, err := os.Stat(filepath.Join(osTrash, "sub")); err != nil {
		t.Fatalf("the directory is not in the OS trash: %v", err)
	}
}
