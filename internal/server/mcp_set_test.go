package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/internal/mcpapi"
)

// set writes how a tile shows, one operation per item as the client sends
// it, here and on a far node: a door's framing, a text's scroll and mode,
// the content zoom and the freeze, which claims the freeze it read. Through
// a link the scroll, zoom and freeze are the target's and the framing the
// link door's own. What a kind does not take is refused with the reason.
func TestMCPSetWritesFramingScrollZoomAndFreeze(t *testing.T) {
	n := newMCPNode(t)
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	for _, grid := range []string{n.root, n.feedRoot} {
		made := items(t, s, "create",
			map[string]any{"kind": "door", "grid": grid},
			map[string]any{"kind": "text", "grid": grid, "body": "# plan"},
			map[string]any{"kind": "url", "grid": grid, "address": "https://example.com/"},
			map[string]any{"kind": "workspace", "grid": grid})
		door, text, site, ws := landed(t, made[0]), landed(t, made[1]), landed(t, made[2]), landed(t, made[3])
		links := items(t, s, "copy", map[string]any{"id": text.ID, "link": true}, map[string]any{"id": door.ID, "link": true})
		textLink, doorLink := landed(t, links[0]), landed(t, links[1])

		verdicts(t, "set", items(t, s, "set",
			map[string]any{"id": door.ID, "framing": map[string]any{"x": 3, "y": -2, "zoom": 0.5}},
			map[string]any{"id": textLink.ID, "text": map[string]any{"x": 0, "y": 90, "mode": "text"}},
			map[string]any{"id": textLink.ID, "content_zoom": 1.5},
			map[string]any{"id": site.ID, "frozen": true, "claim": false},
			map[string]any{"id": doorLink.ID, "framing": map[string]any{"x": 1, "y": 1, "zoom": 2}},
		), "ok", "ok", "ok", "ok", "ok")
		got := readTiles(t, s, door.ID, text.ID, site.ID, doorLink.ID)
		if f := got[0].Tile.Framing; f == nil || *f != (mcpapi.View{X: 3, Y: -2, Zoom: 0.5}) {
			t.Errorf("%s: the door's framing = %+v", grid, f)
		}
		if x := got[1].Tile; x.Text == nil || x.Text.Y != 90 || x.Text.Mode != "text" || x.ContentZoom != 1.5 {
			t.Errorf("%s: the text through its link = %+v (%+v), want scrolled to 90 raw at zoom 1.5", grid, x, x.Text)
		}
		if !got[2].Tile.Frozen {
			t.Errorf("%s: the url = %+v, want frozen", grid, got[2].Tile)
		}
		if f := got[3].Tile.Framing; f == nil || f.Zoom != 2 {
			t.Errorf("%s: the link door's own framing = %+v, want zoom 2", grid, f)
		}

		verdicts(t, "set", items(t, s, "set",
			map[string]any{"id": site.ID, "frozen": false, "claim": false},
			map[string]any{"id": site.ID, "frozen": false},
			map[string]any{"id": text.ID, "frozen": true},
			map[string]any{"id": text.ID, "framing": map[string]any{"x": 0, "y": 0, "zoom": 1}},
			map[string]any{"id": door.ID, "text": map[string]any{"y": 4}},
			map[string]any{"id": text.ID, "text": map[string]any{"mode": "hex"}},
			map[string]any{"id": text.ID, "content_zoom": 99},
			map[string]any{"id": door.ID, "content_zoom": 1.2},
			map[string]any{"id": door.ID, "framing": map[string]any{"x": 0, "y": 0, "zoom": 0}},
			map[string]any{"id": ws.ID, "text": map[string]any{"y": 1}},
			map[string]any{"id": text.ID, "content_zoom": 1.2, "text": map[string]any{"y": 1}},
			map[string]any{"id": text.ID},
		), "conflict:", "ok", "refused:", "refused:", "refused:", "refused:", "refused:", "refused:", "refused:", "refused:", "refused:", "refused:")
	}

	// A root grid's framing rides grid in place of id; a grid that is no root
	// keeps its framing on the door that opens it.
	door := landed(t, items(t, s, "create", map[string]any{"kind": "door", "grid": n.root})[0])
	verdicts(t, "set", items(t, s, "set",
		map[string]any{"grid": n.root, "framing": map[string]any{"x": 5, "y": 6, "zoom": 1.25}},
		map[string]any{"grid": door.ChildGrid, "framing": map[string]any{"x": 5, "y": 6, "zoom": 1.25}},
	), "ok", "refused:")

	// A file takes its information modes, an info-only file those alone.
	notes := filepath.Join(n.dir, "notes.md")
	if err := os.WriteFile(notes, []byte("# notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	file := rpc.QualifyID(rpc.UUIDOf(n.root), rpc.KeyTileID(notes))
	verdicts(t, "set", items(t, s, "set",
		map[string]any{"id": file, "text": map[string]any{"mode": "hex"}},
		map[string]any{"id": file, "text": map[string]any{"mode": "rendered", "y": 10}},
	), "ok", "ok")
	if r := readOne(t, s, file); r.Tile.Text == nil || r.Tile.Text.Mode != "rendered" || r.Tile.Text.Y != 10 {
		t.Errorf("the file = %+v, want rendered at 10", r.Tile.Text)
	}
	if v := items(t, s, "set", map[string]any{"id": file, "text": map[string]any{"mode": "sideways"}})[0]; !strings.Contains(v.Verdict, "sideways") {
		t.Errorf("an unknown mode = %q, want refused naming it", v.Verdict)
	}
}
