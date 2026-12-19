package server_test

// The MCP's create on a directory's grid: a text, url, door or workspace
// tile is home's row over it, and a file or a directory is made on disk as
// the + menu's swatches make them.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/internal/config"
	"github.com/josephburnett/gridwell/internal/mcpapi"
)

// mcpCreate runs create on the MCP API at origin and answers its verdicts.
func mcpCreate(t *testing.T, ctx context.Context, origin string, web *http.Client, its ...map[string]any) []mcpapi.Verdict {
	t.Helper()
	cl := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "0"}, nil)
	s, err := cl.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: origin + mcpapi.Path,
		HTTPClient: web, MaxRetries: -1, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "create", Arguments: map[string]any{"items": its}})
	if err != nil || res.IsError {
		t.Fatalf("create: %v %+v", err, res)
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var out mcpapi.WriteOut
	if err := json.Unmarshal(b, &out); err != nil || len(out.Items) != len(its) {
		t.Fatalf("create answered %s (%v), want %d verdicts", b, err, len(its))
	}
	return out.Items
}

func entries(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	return names
}

// A text, url, door or workspace tile created on a directory's grid is a
// Gridwell tile over it, and nothing on disk; a file or a directory is made
// there, the file empty, each the tile the directory's listing shows.
func TestMCPCreateOnADirectoryMakesGridwellTilesOverItAndFilesOnIt(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "kept.md"), []byte("kept"), 0o644); err != nil {
		t.Fatal(err)
	}
	n := newFilesNode(t, root)
	out := mcpCreate(t, n.ctx, n.url, n.web,
		map[string]any{"kind": "door", "grid": n.roots[0], "name": "plans"},
		map[string]any{"kind": "text", "grid": n.roots[0], "body": "# note"},
		map[string]any{"kind": "url", "grid": n.roots[0], "address": "example.com"},
		map[string]any{"kind": "workspace", "grid": n.roots[0]},
		map[string]any{"kind": "file", "grid": n.roots[0], "name": "a.md"},
		map[string]any{"kind": "directory", "grid": n.roots[0], "name": "sub"},
	)
	for i, v := range out[:4] {
		if v.Verdict != "ok" || v.Tile == nil || v.Tile.Grid != n.roots[0] || !strings.HasPrefix(v.Tile.ID, localNodeID+"/") || strings.Contains(v.Tile.ID, "/~") {
			t.Fatalf("item %d = %+v, want a home row on the directory's grid", i, v)
		}
	}
	if door := out[0].Tile; door.ChildGrid == "" || strings.Contains(door.ChildGrid, "/~") {
		t.Fatalf("the door = %+v, want it holding a Gridwell grid", door)
	}
	file, dir := out[4].Tile, out[5].Tile
	if out[4].Verdict != "ok" || file.ID != rpc.QualifyID(localNodeID, rpc.KeyTileID(filepath.Join(root, "a.md"))) || file.Kind != rpc.KindText {
		t.Fatalf("the file = %+v, want the text tile of %s/a.md", out[4], root)
	}
	if out[5].Verdict != "ok" || dir.ID != rpc.QualifyID(localNodeID, rpc.KeyTileID(filepath.Join(root, "sub"))) || dir.Kind != rpc.KindDoor {
		t.Fatalf("the directory = %+v, want the door of %s/sub", out[5], root)
	}
	if names := entries(t, root); !slices.Equal(names, []string{"a.md", "kept.md", "sub"}) {
		t.Fatalf("the directory holds %v, want a.md, kept.md and sub", names)
	}
	if b, err := os.ReadFile(filepath.Join(root, "a.md")); err != nil || len(b) != 0 {
		t.Fatalf("a.md holds %q (%v), want it empty", b, err)
	}
	if fi, err := os.Stat(filepath.Join(root, "sub")); err != nil || !fi.IsDir() {
		t.Fatalf("sub = %v, %v, want a directory", fi, err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "kept.md")); string(b) != "kept" {
		t.Fatalf("kept.md holds %q, want it untouched", b)
	}
}

// A file or a directory is refused with the reason where the + menu's
// swatch would be: a name already there, a directory that cannot be
// written, a grid that is not a directory's, no name, and a size, a body or
// an address it does not have. A shell stays refused.
func TestMCPCreateOfAFileIsRefusedWhereTheSwatchIs(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "kept.md"), []byte("kept"), 0o644); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(root, "locked")
	if err := os.Mkdir(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	n := newFilesNode(t, root)
	lockedID := rpc.QualifyID(localNodeID, rpc.KeyTileID(locked))
	out := mcpCreate(t, n.ctx, n.url, n.web,
		map[string]any{"kind": "file", "grid": n.roots[0], "name": "kept.md"},
		map[string]any{"kind": "directory", "grid": n.roots[0], "name": "kept.md"},
		map[string]any{"kind": "file", "grid": lockedID, "name": "x"},
		map[string]any{"kind": "file", "grid": n.home, "name": "x"},
		map[string]any{"kind": "directory", "grid": n.home, "name": "x"},
		map[string]any{"kind": "file", "grid": n.roots[0], "name": "  "},
		map[string]any{"kind": "file", "grid": n.roots[0], "name": "big", "w": 2},
		map[string]any{"kind": "file", "grid": n.roots[0], "name": "b.md", "body": "x"},
		map[string]any{"kind": "shell", "grid": n.roots[0]},
	)
	for i, want := range []string{"already", "already", "this directory cannot be written", "a file is made in a directory",
		"a file is made in a directory", "needs its name", "1×1", "is made empty", "shells are not reachable"} {
		if !strings.HasPrefix(out[i].Verdict, "refused:") && !strings.HasPrefix(out[i].Verdict, "conflict:") || !strings.Contains(out[i].Verdict, want) {
			t.Errorf("item %d = %q, want it refused saying %q", i, out[i].Verdict, want)
		}
	}
	if names := entries(t, root); !slices.Equal(names, []string{"kept.md", "locked"}) {
		t.Fatalf("the directory holds %v, want only what it held", names)
	}
	if names := entries(t, locked); len(names) != 0 {
		t.Fatalf("the read-only directory holds %v, want nothing", names)
	}
}

// A far node's directory takes a file and a directory through the
// connection, made on the far node's disk.
func TestMCPCreatesAFileOnAFarDirectory(t *testing.T) {
	dir := t.TempDir()
	h := newTransportHarness(t, []config.ConnectionConfig{{Name: "geneva", Addr: "/s"}}, nil, filesAt(t, "rnode1", dir))
	out := mcpCreate(t, t.Context(), h.localURL, h.localHTTP.Client(),
		map[string]any{"kind": "file", "grid": farFileID(dir), "name": "far.md"},
		map[string]any{"kind": "directory", "grid": farFileID(dir), "name": "farsub"},
		map[string]any{"kind": "file", "grid": farFileID(dir), "name": "far.md"},
	)
	if out[0].Verdict != "ok" || out[0].Tile.ID != farFileID(filepath.Join(dir, "far.md")) {
		t.Fatalf("the far file = %+v, want %s", out[0], farFileID(filepath.Join(dir, "far.md")))
	}
	if out[1].Verdict != "ok" || out[1].Tile.ID != farFileID(filepath.Join(dir, "farsub")) {
		t.Fatalf("the far directory = %+v", out[1])
	}
	if !strings.Contains(out[2].Verdict, "already") {
		t.Fatalf("a far name already there = %q, want it refused", out[2].Verdict)
	}
	if names := entries(t, dir); !slices.Equal(names, []string{"far.md", "farsub"}) {
		t.Fatalf("the far directory holds %v", names)
	}
}
