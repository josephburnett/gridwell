package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/protobuf/proto"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/internal/mcpapi"
)

// read_tiles answers the whole row a client draws from: a door's framing, a
// text's scroll and mode, the content zoom, the freeze and the typed name,
// here and on a far node alike, and read_grid's rows carry the same.
func TestMCPReadTilesAnswersTheWholeRow(t *testing.T) {
	n := newMCPNode(t)
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	rt := newRouter(n.srv)
	for _, grid := range []string{n.root, n.feedRoot} {
		mk := func(tile *gridwellv1.Tile) *gridwellv1.Tile {
			t.Helper()
			tile.W, tile.H = 1, 1
			r, err := rt.CreateTile(ctx, &gridwellv1.CreateTileRequest{GridId: grid, Tile: tile})
			if err != nil {
				t.Fatal(err)
			}
			return r.GetTile()
		}
		set := func(req *gridwellv1.SetTileRequest) {
			t.Helper()
			if _, err := rt.SetTile(ctx, req); err != nil {
				t.Fatal(err)
			}
		}
		door := mk(&gridwellv1.Tile{Kind: rpc.KindDoor, X: 0, Y: 0, AltText: "inbox", Named: true})
		if _, err := rt.SetFraming(ctx, &gridwellv1.SetFramingRequest{TileId: door.Id, Cx: 3, Cy: -2, Zoom: 0.5}); err != nil {
			t.Fatal(err)
		}
		text := mk(&gridwellv1.Tile{Kind: rpc.KindText, X: 1, Y: 0})
		set(&gridwellv1.SetTileRequest{TileId: text.Id, Tile: &gridwellv1.Tile{Kind: rpc.KindText, TextX: 4, TextY: 80, TextMode: "text"}})
		set(&gridwellv1.SetTileRequest{TileId: text.Id, ContentZoom: proto.Float64(1.25)})
		page := mk(&gridwellv1.Tile{Kind: rpc.KindURL, X: 2, Y: 0, UrlString: "https://example.com/"})
		set(&gridwellv1.SetTileRequest{TileId: page.Id, UrlFrozen: proto.Bool(true), ClaimFrozen: proto.Bool(false)})

		got := readTiles(t, s, door.Id, text.Id, page.Id)
		if d := got[0].Tile; d.Framing == nil || *d.Framing != (mcpapi.View{X: 3, Y: -2, Zoom: 0.5}) || !d.Named || d.Text != nil {
			t.Errorf("%s: door = %+v, want framed at (3,-2) zoom 0.5 and named", grid, d)
		}
		if x := got[1].Tile; x.Text == nil || *x.Text != (mcpapi.Text{X: 4, Y: 80, Mode: "text"}) || x.ContentZoom != 1.25 || x.Framing != nil {
			t.Errorf("%s: text = %+v (scroll %+v), want scrolled to (4,80) raw at content zoom 1.25", grid, x, x.Text)
		}
		if u := got[2].Tile; !u.Frozen || u.Text != nil {
			t.Errorf("%s: url = %+v, want frozen", grid, u)
		}
		var g mcpapi.GridOut
		call(t, s, "read_grid", map[string]any{"id": grid}, &g)
		for _, row := range g.Tiles {
			if row.ID == text.Id && (row.Text == nil || row.Text.Y != 80 || row.ContentZoom != 1.25) {
				t.Errorf("%s: read_grid's row = %+v, want the same scroll and zoom", grid, row)
			}
		}
	}
}

// read_tiles with info, preview and bytes answers what the i button, a
// tile's picture and the hex view read: a file's information, the preview as
// an image after the answer, and a range of the bytes, bounded at one page;
// what a tile does not have is that id's refusal.
func TestMCPReadTilesAnswersInfoPreviewAndBytes(t *testing.T) {
	n := newMCPNode(t)
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	node := rpc.UUIDOf(n.root)
	notes := filepath.Join(n.dir, "notes.md")
	if err := os.WriteFile(notes, []byte("# notes\nhello"), 0o644); err != nil {
		t.Fatal(err)
	}
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(n.dir, "dot.png"), pic.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	notesID, picID := rpc.QualifyID(node, rpc.KeyTileID(notes)), rpc.QualifyID(node, rpc.KeyTileID(filepath.Join(n.dir, "dot.png")))
	home := mkText(t, s, n.root, "home")

	var out mcpapi.ReadTilesOut
	res := callRaw(t, s, "read_tiles", map[string]any{"ids": []string{notesID, picID, home.ID}, "info": true,
		"bytes": map[string]any{"length": 5}})
	if res.IsError {
		t.Fatal(toolText(res))
	}
	decode(t, res, &out)
	if r := out.Tiles[0]; r.Verdict != "ok" || r.Info == nil || r.Info.GetPath() != notes || r.Info.GetSize() != 13 ||
		r.Bytes == nil || r.Bytes.Text != "# not" || r.Bytes.Offset != 0 || r.Bytes.Size != 13 || r.Tile.Presentation == "" || r.Tile.Stamp == "" {
		t.Errorf("the file = %+v (info %v, bytes %+v), want its information and its first 5 bytes", r.Tile, r.Info, r.Bytes)
	}
	if r := out.Tiles[1]; r.Verdict != "ok" || r.Bytes == nil || r.Bytes.Text != "" || r.Bytes.Base64 != base64.StdEncoding.EncodeToString(pic.Bytes()[:5]) || r.Bytes.Size != int64(pic.Len()) {
		t.Errorf("the picture = %+v, want 5 bytes as base64", r.Bytes)
	}
	if r := out.Tiles[2]; !strings.HasPrefix(r.Verdict, "refused:") || r.Info != nil {
		t.Errorf("a home text with info = %+v, want refused: only a file has file information", r)
	}

	res = callRaw(t, s, "read_tiles", map[string]any{"ids": []string{picID, home.ID}, "preview": true})
	decode(t, res, &out)
	if r := out.Tiles[0]; r.Verdict != "ok" || r.PreviewBytes == 0 || !r.Tile.Preview || r.PreviewWidth != 4 || r.PreviewHeight != 4 {
		t.Fatalf("the picture's preview = %+v, want one 4×4", r)
	}
	var images int
	for i, c := range res.Content {
		if img, ok := c.(*mcp.ImageContent); ok {
			images++
			if img.MIMEType != "image/jpeg" || len(img.Data) != out.Tiles[0].PreviewBytes {
				t.Errorf("image = %s %d bytes, want the jpeg", img.MIMEType, len(img.Data))
			}
			if label, ok := res.Content[i-1].(*mcp.TextContent); !ok || label.Text != "preview of "+picID {
				t.Errorf("the image is not labelled with its id: %+v", res.Content[i-1])
			}
		}
	}
	if images != 1 || out.Tiles[1].Verdict != "ok" || out.Tiles[1].PreviewBytes != 0 {
		t.Errorf("%d images, home text %+v; want the one picture and no preview for a text never captured", images, out.Tiles[1])
	}

	refusedWith(t, callRaw(t, s, "read_tiles", map[string]any{"ids": []string{notesID}, "bytes": map[string]any{"length": 70000}}), "refused:")
	if r := readTilesWith(t, s, map[string]any{"ids": []string{home.ID}, "bytes": map[string]any{}}); !strings.HasPrefix(r[0].Verdict, "not supported here:") {
		t.Errorf("bytes of a home text = %q, want not supported here", r[0].Verdict)
	}
}

func readTilesWith(t *testing.T, s *mcp.ClientSession, args map[string]any) []mcpapi.TileRead {
	t.Helper()
	var out mcpapi.ReadTilesOut
	call(t, s, "read_tiles", args, &out)
	return out.Tiles
}

// decode is a tool answer's structured content in out.
func decode(t *testing.T, res *mcp.CallToolResult, out any) {
	t.Helper()
	if res.IsError {
		t.Fatal(toolText(res))
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		t.Fatal(err)
	}
}

// rootOf is a layout's tree as a Node.
func rootOf(l *mcpapi.Layout) (*mcpapi.Node, error) {
	raw, err := json.Marshal(l.Root)
	if err != nil {
		return nil, err
	}
	var n mcpapi.Node
	return &n, json.Unmarshal(raw, &n)
}
