package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/gwerr"
	"github.com/josephburnett/gridwell/api/rpc"
)

// A rename of a link renames its target on every API, here and across a
// connection, a link held by the far node included, claiming the target's
// version; one whose target is gone refuses with the reason (Joe,
// 2026-12-19: "fix 1, 3, 4-7").
func TestARenameOfALinkRenamesItsTargetOnEveryAPI(t *testing.T) {
	n := newMCPNode(t)
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, targetGrid, linkGrid string }{
		{"home", n.root, n.root},
		{"far target", n.feedRoot, n.root},
		{"far link", n.feedRoot, n.feedRoot},
	} {
		url := landed(t, items(t, s, "create", map[string]any{"kind": "url", "grid": c.targetGrid, "address": "https://example.com/"})[0])
		link := landed(t, items(t, s, "copy", map[string]any{"id": url.ID, "grid": c.linkGrid, "link": true})[0])
		url = landed(t, items(t, s, "rename", map[string]any{"id": url.ID, "name": "first"})[0])
		got := landed(t, items(t, s, "rename", map[string]any{"id": link.ID, "name": "agent " + c.name})[0])
		if got.ID != url.ID || got.Name != "agent "+c.name {
			t.Fatalf("%s: rename of the link = %+v, want the target %s renamed", c.name, got, url.ID)
		}
		verdicts(t, "rename", items(t, s, "rename", map[string]any{"id": link.ID, "name": "late", "version": url.Version}), "conflict:")

		// The web and connection APIs decode onto the same router.
		resp, err := newRouter(n.srv).SetTile(context.Background(), &gridwellv1.SetTileRequest{TileId: link.ID, Version: got.Version, Rename: "web " + c.name})
		if err != nil || resp.GetTile().GetId() != url.ID {
			t.Fatalf("%s: SetTile rename of the link = %v, %v, want the target renamed", c.name, resp, err)
		}
		if r := readOne(t, s, url.ID); r.Tile.Name != "web "+c.name {
			t.Fatalf("%s: the target is named %q, want %q", c.name, r.Tile.Name, "web "+c.name)
		}
	}

	file := filepath.Join(n.dir, "gone.txt")
	if err := os.WriteFile(file, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := landed(t, items(t, s, "copy", map[string]any{"id": rpc.QualifyID(rpc.UUIDOf(n.root), rpc.KeyTileID(file)), "grid": n.root, "link": true})[0])
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	verdicts(t, "rename", items(t, s, "rename", map[string]any{"id": link.ID, "name": "x"}), "dead link:")
	if _, err := newRouter(n.srv).SetTile(context.Background(), &gridwellv1.SetTileRequest{TileId: link.ID, Version: 1, Rename: "x"}); !gwerr.IsDeadLink(err) {
		t.Fatalf("SetTile rename of a dead link = %v, want the dead verdict", err)
	}
}

// A link to a file keeps the name the file's row last had as its label, so
// once the file goes the dead link reads that name, here and after a
// reload, since the label is a stored fact (Joe, 2026-12-19).
func TestALinkToAFileKeepsItsLastNameWhenTheFileGoes(t *testing.T) {
	n := newMCPNode(t)
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(n.dir, "page.pdf")
	if err := os.WriteFile(page, []byte("%PDF-1.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := landed(t, items(t, s, "copy", map[string]any{"id": rpc.QualifyID(rpc.UUIDOf(n.root), rpc.KeyTileID(page)), "grid": n.root, "link": true})[0])
	landed(t, items(t, s, "rename", map[string]any{"id": link.ID, "name": "the report"})[0])
	if err := os.Remove(page); err != nil {
		t.Fatal(err)
	}
	r, err := newRouter(n.srv).GetTile(context.Background(), &gridwellv1.GetTileRequest{TileId: link.ID})
	if err != nil || r.GetTile().GetAltText() != "the report" {
		t.Fatalf("the link's label = %q, %v, want the file's last name", r.GetTile().GetAltText(), err)
	}
}
