package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/internal/mcpapi"
)

// write writes the content a tile's kind holds and refuses any other with
// the reason, through a link by its target's kind, here and on a far node:
// a body only on a text, an address only on a url that is no page the node
// serves, a layout only on a workspace tile. What was refused stands.
func TestMCPWriteRefusesContentOfAnotherKind(t *testing.T) {
	n := newMCPNode(t)
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(n.dir, "dot.png"), pic.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	page := rpc.QualifyID(rpc.UUIDOf(n.root), rpc.KeyTileID(filepath.Join(n.dir, "dot.png")))
	verdicts(t, "write", items(t, s, "write", map[string]any{"id": page, "address": "https://example.com"}), "refused:")

	for _, grid := range []string{n.root, n.feedRoot} {
		made := items(t, s, "create",
			map[string]any{"kind": "text", "grid": grid, "body": "# plan"},
			map[string]any{"kind": "url", "grid": grid, "address": "https://example.com/"},
			map[string]any{"kind": "workspace", "grid": grid})
		text, site, ws := landed(t, made[0]), landed(t, made[1]), landed(t, made[2])
		link := landed(t, items(t, s, "copy", map[string]any{"id": ws.ID, "link": true})[0])
		layout := map[string]any{"root": map[string]any{"pane": map[string]any{"place": "/" + grid}}}

		verdicts(t, "write", items(t, s, "write",
			map[string]any{"id": ws.ID, "body": "# not a layout"},
			map[string]any{"id": link.ID, "body": "# not a layout"},
			map[string]any{"id": site.ID, "body": "https://example.org/"},
			map[string]any{"id": text.ID, "address": "https://example.org/"},
			map[string]any{"id": ws.ID, "address": "https://example.org/"},
			map[string]any{"id": text.ID, "layout": layout},
			map[string]any{"id": site.ID, "layout": layout},
			map[string]any{"id": text.ID, "body": "# two", "address": "https://example.org/"},
			map[string]any{"id": text.ID},
			map[string]any{"grid": grid, "address": "https://example.org/"},
		), "refused:", "refused:", "refused:", "refused:", "refused:", "refused:", "refused:", "refused:", "refused:", "refused:")
		if r := readOne(t, s, ws.ID); r.Layout == nil || r.Layout.Root != nil || r.Layout.Version != ws.Version {
			t.Fatalf("%s: the workspace after the refusals = %+v, want it never arranged and unwritten", grid, r.Layout)
		}
		if r := readOne(t, s, text.ID); *r.Body != "# plan" {
			t.Fatalf("%s: the text after the refusals = %q", grid, *r.Body)
		}

		verdicts(t, "write", items(t, s, "write",
			map[string]any{"id": text.ID, "body": "# plan\nsecond"},
			map[string]any{"id": site.ID, "address": "example.org/b"},
			map[string]any{"id": link.ID, "layout": layout},
		), "ok", "ok", "ok")
		if r := readOne(t, s, site.ID); r.URL != "https://example.org/b" {
			t.Errorf("%s: the url's address = %q, want https://example.org/b", grid, r.URL)
		}
		if r := readOne(t, s, ws.ID); r.Layout == nil || r.Layout.Root == nil || r.Layout.Version != ws.Version+1 {
			t.Errorf("%s: the workspace written through its link = %+v, want a tree at version %d", grid, r.Layout, ws.Version+1)
		}
	}
}

// A layout the client wrote reads back in the shape write takes, and that
// read written back is the same bytes: nothing changes, not the version.
// The tree has a split, views on outer and inner frames, a pane inside a
// text scrolled, a pane crossing into a far node through a link door, a
// focused and a zoomed pane.
func TestMCPWriteOfALayoutAsReadChangesNothing(t *testing.T) {
	n := newMCPNode(t)
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	rt := newRouter(n.srv)
	mk := func(grid string, tile *gridwellv1.Tile) *gridwellv1.Tile {
		t.Helper()
		tile.W, tile.H = 1, 1
		r, err := rt.CreateTile(ctx, &gridwellv1.CreateTileRequest{GridId: grid, Tile: tile})
		if err != nil {
			t.Fatal(err)
		}
		return r.GetTile()
	}
	door := mk(n.root, &gridwellv1.Tile{Kind: rpc.KindDoor, X: 0, Y: 0})
	note := mkText(t, s, door.ChildGridId, "# note\n"+strings.Repeat("line\n", 50))
	far := mk(n.root, &gridwellv1.Tile{Kind: rpc.KindDoor, X: 1, Y: 0, ChildGridId: n.feedRoot})
	farText := mkText(t, s, n.feedRoot, "far")
	ws := mk(n.root, &gridwellv1.Tile{Kind: rpc.KindWorkspace, X: 2, Y: 0})

	tr := pane.TreeAtPlace("", n.root, nil, rpc.ViewOf(2, 3, 1.5))
	inside, err := tr.Split(pane.Vertical)
	if err != nil {
		t.Fatal(err)
	}
	inside.Push(pane.Frame{Door: door.Id})
	inside.SetView(4, 5, 0.75)
	inside.Push(pane.ContentFrame(note.ID, pane.Footprint{W: 1, H: 1}, 1, "rendered", 0, 0))
	inside.ScrollText(0, 120)
	across, err := tr.Split(pane.Horizontal)
	if err != nil {
		t.Fatal(err)
	}
	across.Reset(pane.Frame{GridID: n.root})
	across.Push(pane.Frame{Door: far.Id, GridID: n.feedRoot})
	across.SetView(-1, 2, 2)
	across.Push(pane.Frame{Door: farText.ID, Content: true})
	if err := tr.SetFocus(inside.ID); err != nil {
		t.Fatal(err)
	}
	tr.ToggleZoom(across.ID)
	data, skipped, err := pane.EncodeLayout(tr, pane.OwnerFrame(ws.Id))
	if err != nil || len(skipped) > 0 {
		t.Fatal(err, skipped)
	}
	wrote, err := rt.WriteContent(ctx, chunksOf(ws.Id, ws.Version, data))
	if err != nil {
		t.Fatal(err)
	}

	read := readOne(t, s, ws.Id)
	raw, err := json.Marshal(read.Layout)
	if err != nil {
		t.Fatal(err)
	}
	var layout map[string]any
	if err := json.Unmarshal(raw, &layout); err != nil {
		t.Fatal(err)
	}
	v := items(t, s, "write", map[string]any{"id": ws.Id, "layout": layout})[0]
	if got := landed(t, v); got.Version != wrote.GetTile().GetVersion() {
		t.Fatalf("writing the layout as read moved the version %d to %d", wrote.GetTile().GetVersion(), got.Version)
	}
	var on bytes.Buffer
	if err := rt.ReadContent(ctx, &gridwellv1.ReadContentRequest{TileId: ws.Id}, func(c *gridwellv1.ContentChunk) error {
		on.Write(c.GetData())
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if on.String() != string(data) {
		t.Fatalf("the layout as read, written back, is\n%s\nwant the client's bytes\n%s", on.String(), data)
	}
}

// A layout named by places: each a reference path, a view in its query the
// grid's, read through the node as written. A place the node cannot read, a
// door off the grid before it, a focus naming no pane, a stale claim and a
// workspace on a far node naming this node's grid are refused with the
// pane's reason, and the layout on disk stands.
func TestMCPWriteALayoutByPlace(t *testing.T) {
	n := newMCPNode(t)
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	door := landed(t, items(t, s, "create", map[string]any{"kind": "door", "grid": n.root})[0])
	note := mkText(t, s, door.ChildGrid, "# note")
	stray := mkText(t, s, n.root, "stray")
	ws := landed(t, items(t, s, "create", map[string]any{"kind": "workspace", "grid": n.root})[0])
	inNote := "/" + n.root + "/" + rpc.LocalOf(door.ID) + "/" + rpc.LocalOf(note.ID)
	two := map[string]any{
		"root": map[string]any{"split": map[string]any{"dir": "h", "ratio": 0.3,
			"a": map[string]any{"pane": map[string]any{"place": "/?x=3&y=4&z=2"}},
			"b": map[string]any{"pane": map[string]any{"id": "p7", "place": "https://anywhere.example" + inNote, "text": map[string]any{"x": 0, "y": 30}}}}},
		"focus": "p7"}
	landed(t, items(t, s, "write", map[string]any{"id": ws.ID, "layout": two, "version": ws.Version})[0])

	r := readOne(t, s, ws.ID)
	root, err := rootOf(r.Layout)
	if err != nil || root.Split == nil || root.Split.Dir != "h" || root.Split.Ratio != 0.3 || r.Layout.Focus != "p7" {
		t.Fatalf("read = %+v (%v), want the h split at 0.3 focused on p7", r.Layout, err)
	}
	a, b := root.Split.A.Pane, root.Split.B.Pane
	if a.ID != "p1" || a.Place != "/"+n.root || len(a.Frames) != 1 || a.Frames[0].View == nil || *a.Frames[0].View != (mcpapi.View{X: 3, Y: 4, Zoom: 2}) {
		t.Errorf("pane a = %+v, want p1 minted on home's root at (3,4) zoom 2", a)
	}
	if b.Place != inNote || len(b.Frames) != 3 || !b.Frames[2].Content || b.Text == nil || b.Text.Y != 30 {
		t.Errorf("pane b = %+v, want inside the note at %s scrolled to 30", b, inNote)
	}

	at := func(place string) map[string]any {
		return map[string]any{"root": map[string]any{"pane": map[string]any{"place": place}}}
	}
	verdicts(t, "write", items(t, s, "write",
		map[string]any{"id": ws.ID, "layout": at("/" + n.root + "/" + rpc.LocalOf(note.ID))},
		map[string]any{"id": ws.ID, "layout": at("/" + rpc.UUIDOf(n.root) + "/999999")},
		map[string]any{"id": ws.ID, "layout": map[string]any{"root": map[string]any{"pane": map[string]any{"place": "/"}}, "focus": "p9"}},
		map[string]any{"id": ws.ID, "layout": at("/?w=" + ws.ID)},
		map[string]any{"id": ws.ID, "layout": map[string]any{"root": map[string]any{"pane": map[string]any{"place": "/" + n.root + "/" + rpc.LocalOf(stray.ID)}, "split": map[string]any{}}}},
		map[string]any{"id": ws.ID, "layout": at("/"), "version": ws.Version},
	), "refused:", "dead link:", "refused:", "refused:", "refused:", "conflict:")
	if again := readOne(t, s, ws.ID); again.Layout.Version != r.Layout.Version {
		t.Fatalf("a refused write moved the layout to version %d", again.Layout.Version)
	}

	farWS := landed(t, items(t, s, "create", map[string]any{"kind": "workspace", "grid": n.feedRoot})[0])
	v := items(t, s, "write", map[string]any{"id": farWS.ID, "layout": at("/" + n.root)})[0]
	if !strings.HasPrefix(v.Verdict, "refused:") || !strings.Contains(v.Verdict, "cannot name") {
		t.Errorf("a far workspace naming this node's grid = %q, want refused: the far node cannot name it", v.Verdict)
	}
	landed(t, items(t, s, "write", map[string]any{"id": farWS.ID, "layout": at("/" + n.feedRoot)})[0])
}

// create makes a workspace tile born with its layout, validated as write's,
// here and on a far node: one the owning node cannot name, a layout on
// another kind and a place that does not read are refused, and nothing is
// made for them.
func TestMCPCreateAWorkspaceBornWithItsLayout(t *testing.T) {
	n := newMCPNode(t)
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	at := func(place string) map[string]any {
		return map[string]any{"root": map[string]any{"split": map[string]any{"dir": "v", "ratio": 0.5,
			"a": map[string]any{"pane": map[string]any{"place": place}},
			"b": map[string]any{"pane": map[string]any{"place": place + "?z=0.5"}}}}, "focus": "p2"}
	}
	for _, grid := range []string{n.root, n.feedRoot} {
		ws := landed(t, items(t, s, "create", map[string]any{"kind": "workspace", "grid": grid, "name": "desk", "layout": at("/" + grid)})[0])
		r := readOne(t, s, ws.ID)
		root, err := rootOf(r.Layout)
		if err != nil || root.Split == nil || root.Split.B.Pane == nil || root.Split.B.Pane.ID != "p2" || r.Layout.Focus != "p2" ||
			root.Split.B.Pane.Frames[0].View == nil || root.Split.B.Pane.Frames[0].View.Zoom != 0.5 || r.Tile.Name != "desk" {
			t.Fatalf("%s: the workspace born with a layout = %+v (root %+v, %v)", grid, r, root, err)
		}
	}
	var before mcpapi.GridOut
	call(t, s, "read_grid", map[string]any{"id": n.feedRoot}, &before)
	verdicts(t, "create", items(t, s, "create",
		map[string]any{"kind": "workspace", "grid": n.feedRoot, "layout": at("/" + n.root)},
		map[string]any{"kind": "door", "grid": n.root, "layout": at("/" + n.root)},
		map[string]any{"kind": "workspace", "grid": n.feedRoot, "layout": at("/" + rpc.UUIDOf(n.root) + "/999999")},
	), "refused:", "refused:", "dead link:")
	var after mcpapi.GridOut
	call(t, s, "read_grid", map[string]any{"id": n.feedRoot}, &after)
	if len(after.Tiles) != len(before.Tiles) {
		t.Fatalf("a refused create made a tile: %d tiles, then %d", len(before.Tiles), len(after.Tiles))
	}
}
