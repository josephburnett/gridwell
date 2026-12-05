package server

// Lazy minting through the whole stack: the node's files, the router, the
// web API, and the store's own file. Every assertion here is about the seam,
// because both halves are individually happy with either behavior — the store
// will mint a row whenever asked, and the disk never knows there are rows at
// all. What must be true is the thing only the seam can be wrong about:
// browsing a directory writes nothing, and the first durable touch writes
// exactly one row, at the placement the user was already looking at.

import (
	"context"
	"database/sql"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/api/tracewire"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/internal/claimtest"
	"github.com/josephburnett/gridwell/internal/files"
	"github.com/josephburnett/gridwell/internal/local/store"
	"github.com/josephburnett/gridwell/internal/local/store/storetest"
	"github.com/josephburnett/gridwell/internal/trace"
)

// filesServer is a node with home and the files over one fresh root, both
// namespaces of one store file, served through the real web API.
type filesServer struct {
	cl   *rpc.Client
	hs   *httptest.Server
	db   *sql.DB // a read-only handle on the store's file
	node string  // the node's id, home's
	home string  // home's root grid
	root string  // the files' one root directory
	grid string  // its grid
}

func newFilesServer(t *testing.T) *filesServer {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gridwell.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f := &filesServer{db: storetest.Reader(t, path), root: t.TempDir()}
	reg := &Sources{}
	f.node, f.home = registerPrimaryLocaldb(t, reg, st)
	// The files' rows are a namespace of THIS store: the whole question is
	// what lands in the node's one file.
	src, err := files.New(st.Files(), []files.Root{{Path: f.root}}, func(d *os.File, name string) error {
		return os.RemoveAll(filepath.Join(d.Name(), name))
	})
	if err != nil {
		t.Fatal(err)
	}
	reg.Files = src

	f.hs = serveWeb(t, mustNew(t, reg, Config{ID: f.node}))
	f.cl = rpc.NewClient(f.hs.Client(), f.hs.URL, connect.WithProtoJSON())
	f.grid = rpc.QualifyID(f.node, rpc.KeyTileID(f.root))
	return f
}

// filesRows counts the tile and grid rows the files own. Home's rows have an
// empty key and are not lazy, so they are excluded: this is exactly the number
// browsing must not move.
func filesRows(t *testing.T, st *sql.DB) (tiles, grids int) {
	t.Helper()
	count := func(q string) int {
		var n int
		if err := st.QueryRow(q).Scan(&n); err != nil && err != sql.ErrNoRows {
			t.Fatal(err)
		}
		return n
	}
	return count(`SELECT count(*) FROM tiles WHERE key != ''`), count(`SELECT count(*) FROM grids WHERE key != ''`)
}

// filesGrid seeds n files plus one subdirectory and returns the root's grid
// id, WITHOUT linking it: a door to it is a stored link and would mint the
// root grid's row, which is the very thing being counted.
func filesGrid(t *testing.T, f *filesServer, n int) string {
	t.Helper()
	for i := range n {
		name := "f" + strconv.Itoa(i) + ".txt"
		if err := os.WriteFile(filepath.Join(f.root, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(f.root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root, "sub", "deep.txt"), []byte("deep"), 0o644); err != nil {
		t.Fatal(err)
	}
	return f.grid
}

// Browsing is a read. A hundred entries listed, descended into, and listed
// again leave the file exactly as they found it.
func TestListingAHundredEntriesMintsNothing(t *testing.T) {
	f := newFilesServer(t)
	cl, st := f.cl, f.db
	ctx := context.Background()
	root := filesGrid(t, f, 100)
	tiles0, grids0 := filesRows(t, st)

	g, err := cl.GetGrid(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Tiles) != 101 {
		t.Fatalf("listed %d tiles, want 101", len(g.Tiles))
	}
	var sub *gridwellv1.Tile
	for _, tile := range g.Tiles {
		if tile.AltText == "sub" {
			sub = tile
		}
		if tile.Id == "" {
			t.Fatalf("tile with no id: %+v", tile)
		}
	}
	if sub.ChildGridId == "" {
		t.Fatal("the subdirectory door opens into nothing")
	}
	// Descend, and list both grids again: still a read.
	if _, err := cl.GetGrid(ctx, sub.ChildGridId); err != nil {
		t.Fatalf("descent into an unminted door: %v", err)
	}
	if _, err := cl.GetGrid(ctx, root); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.GetGrid(ctx, sub.ChildGridId); err != nil {
		t.Fatal(err)
	}
	if tiles, grids := filesRows(t, st); tiles != tiles0 || grids != grids0 {
		t.Fatalf("browsing wrote %d tile rows and %d grid rows; a listing must write none",
			tiles-tiles0, grids-grids0)
	}
}

// The derived answer is the arrangement: touching every tile in a fresh grid
// changes nothing the client can see — same ids, keys, kinds, labels,
// placements, in the same order. The row a touch stores is bookkeeping
// underneath the grid the user already sees, and a rename would take the id out
// from under whoever is standing on it.
func TestTouchingEveryTileChangesNothingTheClientCanSee(t *testing.T) {
	f := newFilesServer(t)
	cl := f.cl
	ctx := context.Background()
	root := filesGrid(t, f, 12)

	derived, err := cl.GetGrid(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	// Every tile placed where it already is: the durable touch that mints,
	// with nothing about the arrangement changed.
	for _, tile := range derived.Tiles {
		if _, err := cl.MoveTile(ctx, claimtest.Claimed(t, cl, &gridwellv1.MoveTileRequest{
			TileId: tile.Id, GridId: root, X: tile.X, Y: tile.Y, W: tile.W, H: tile.H,
		})); err != nil {
			t.Fatalf("touch %q: %v", tile.AltText, err)
		}
	}
	minted, err := cl.GetGrid(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(minted.Tiles) != len(derived.Tiles) {
		t.Fatalf("minting changed the tile count: %d != %d", len(minted.Tiles), len(derived.Tiles))
	}
	for i := range derived.Tiles {
		d, m := derived.Tiles[i], minted.Tiles[i]
		if d.AltText != m.AltText || d.Kind != m.Kind ||
			d.X != m.X || d.Y != m.Y || d.W != m.W || d.H != m.H {
			t.Fatalf("tile %d moved when it was minted: %+v != %+v", i, m, d)
		}
		if d.Id != m.Id {
			t.Fatalf("tile %d was renamed by its mint: %q, was %q — everything standing on the old id is now naming a tile the listing does not contain", i, m.Id, d.Id)
		}
	}
}

// One move, one row — and the row is not undone by the next listing.
func TestOneMoveMintsExactlyOneRow(t *testing.T) {
	f := newFilesServer(t)
	cl, st := f.cl, f.db
	ctx := context.Background()
	root := filesGrid(t, f, 8)
	g, err := cl.GetGrid(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	tiles0, grids0 := filesRows(t, st)

	moved, err := cl.MoveTile(ctx, claimtest.Claimed(t, cl, &gridwellv1.MoveTileRequest{
		TileId: g.Tiles[3].Id, GridId: root, X: 9, Y: 4, W: 2, H: 2,
	}))
	if err != nil {
		t.Fatal(err)
	}
	tiles1, grids1 := filesRows(t, st)
	if tiles1 != tiles0+1 {
		t.Fatalf("a move wrote %d tile rows, want exactly 1", tiles1-tiles0)
	}
	if grids1 != grids0+1 {
		t.Fatalf("a move wrote %d grid rows, want exactly the one the tile belongs to", grids1-grids0)
	}
	// Re-listing does not undo it, and does not mint anything else.
	again, err := cl.GetGrid(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, tile := range again.Tiles {
		if tile.Id == moved.Id {
			found = true
			if tile.X != 9 || tile.Y != 4 || tile.W != 2 || tile.H != 2 {
				t.Fatalf("the move did not survive re-listing: %+v", tile)
			}
		}
	}
	if !found {
		t.Fatal("the moved tile is not in the next listing")
	}
	if tiles2, grids2 := filesRows(t, st); tiles2 != tiles1 || grids2 != grids1 {
		t.Fatalf("re-listing after a move wrote %d tile and %d grid rows", tiles2-tiles1, grids2-grids1)
	}
}

// A link stores the address the user dragged, tile and grid alike, and mints
// nothing in the files' namespace: a file's public id is its key-form
// address, so a link at rest already names something that cannot
// reflow, and the address is the same name the listing answers. Storing a row
// id instead would give the same document two names — one reached in place and
// one reached through the link — and the client keys a live surface, and a
// text save queue, by that name (rpc.ContentID).
func TestALinkOntoAnUntouchedEntryStoresItsAddress(t *testing.T) {
	f := newFilesServer(t)
	cl, st := f.cl, f.db
	ctx := context.Background()
	root := filesGrid(t, f, 5)
	lp, err := cl.Handshake(ctx)
	if err != nil {
		t.Fatal(err)
	}
	homeGrid := rpc.HomeGrid(lp)
	g, err := cl.GetGrid(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	var leaf, door *gridwellv1.Tile
	for _, tile := range g.Tiles {
		if tile.AltText == "sub" {
			door = tile
		} else if leaf == nil {
			leaf = tile
		}
	}
	if leaf == nil || door == nil {
		t.Fatalf("need a leaf and a door: %+v", g.Tiles)
	}
	if _, ok := rpc.TileKey(rpc.LocalOf(leaf.Id)); !ok {
		t.Fatalf("the leaf was already minted: %q", leaf.Id)
	}

	// The left-drag onto home: a leaf link at its target, a door to another namespace at the
	// directory's grid. The client sends exactly the ids it was shown.
	link, err := cl.CreateTile(ctx, &gridwellv1.CreateTileRequest{GridId: homeGrid, Tile: &gridwellv1.Tile{Kind: rpc.KindText, X: 0, Y: 4, W: 1, H: 1, LinkTargetId: leaf.Id, AltText: leaf.AltText}})
	if err != nil {
		t.Fatalf("leaf link onto an untouched entry: %v", err)
	}
	farDoor, err := cl.CreateTile(ctx, &gridwellv1.CreateTileRequest{GridId: homeGrid, Tile: &gridwellv1.Tile{Kind: rpc.KindDoor, X: 1, Y: 4, W: 1, H: 1, ChildGridId: door.ChildGridId, AltText: "sub"}})
	if err != nil {
		t.Fatalf("door to another namespace onto an untouched directory: %v", err)
	}

	// What is at rest: the id the user dragged, unchanged. Tile and grid alike
	// answer to their key-form address for good, and the grid key and the
	// entry key are as permanent as the paths, so there is nothing a
	// row would make safer — and a second name is what a row would cost.
	if _, local, ok := rpc.SplitID(link.LinkTargetId); !ok || !rpc.IsFilesID(link.LinkTargetId) || rpc.ShapeOf(local) != rpc.ShapeKey {
		t.Fatalf("link_target_id = %q: a leaf link at rest must name the file's address", link.LinkTargetId)
	}
	if link.LinkTargetId != leaf.Id {
		t.Fatalf("link_target_id = %q, want the id the user dragged, %q", link.LinkTargetId, leaf.Id)
	}
	if farDoor.ChildGridId != door.ChildGridId {
		t.Fatalf("child_grid_id = %q, want the grid the user dragged, %q", farDoor.ChildGridId, door.ChildGridId)
	}
	stored := storedLink(t, st, link.Id)
	if stored != link.LinkTargetId {
		t.Fatalf("the file holds %q, the wire says %q", stored, link.LinkTargetId)
	}
	// The link resolves to the same file it was dropped on.
	body, _, _, err := cl.ReadContent(ctx, link.Id)
	if err != nil {
		t.Fatalf("read through the link: %v", err)
	}
	if string(body) != leaf.AltText {
		t.Fatalf("the link reads %q, want the file %q", body, leaf.AltText)
	}
	// And neither drop wrote a row in the files' namespace: a link is a
	// durable fact about the LINK, which is a home row; the file it names
	// needs nothing stored to keep answering.
	if tiles, _ := filesRows(t, st); tiles != 0 {
		t.Fatalf("the two drops minted %d tile rows, want none: a link names the address", tiles)
	}
}

// storedLink reads a home tile's link_target_id straight out of the file,
// so the assertion is about what is at rest, not about what the wire says.
func storedLink(t *testing.T, st *sql.DB, qualifiedID string) string {
	t.Helper()
	var target sql.NullString
	if err := st.QueryRow(`SELECT link_target_id FROM tiles WHERE id = ? AND key = ''`,
		rpc.LocalOf(qualifiedID)).Scan(&target); err != nil {
		t.Fatal(err)
	}
	return target.String
}

// Every read answers a derived address, all the way out to the web API.
func TestKeyFormReadsRoundTrip(t *testing.T) {
	f := newFilesServer(t)
	cl, st := f.cl, f.db
	ctx := context.Background()
	root := filesGrid(t, f, 3)
	g, err := cl.GetGrid(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	var leaf *gridwellv1.Tile
	for _, tile := range g.Tiles {
		if tile.AltText == "f1.txt" {
			leaf = tile
		}
	}
	if leaf.Id == "" {
		t.Fatalf("no f1.txt among %+v", g.Tiles)
	}

	got, err := cl.GetTile(ctx, leaf.Id)
	if err != nil {
		t.Fatalf("GetTile on a derived address: %v", err)
	}
	if got.Id != leaf.Id || got.AltText != "f1.txt" || got.X != leaf.X || got.Y != leaf.Y {
		t.Fatalf("GetTile answered a different tile: %+v != %+v", got, leaf)
	}
	body, media, _, err := cl.ReadContent(ctx, leaf.Id)
	if err != nil {
		t.Fatalf("ReadContent on a derived address: %v", err)
	}
	if string(body) != "f1.txt" || !strings.HasPrefix(media, "text/plain") {
		t.Fatalf("content = (%q, %q)", body, media)
	}
	if tiles, grids := filesRows(t, st); tiles != 0 || grids != 0 {
		t.Fatalf("reading minted %d tile and %d grid rows", tiles, grids)
	}
}

// A URL naming an untouched leaf resolves through the server, not just through
// the URL codec: decode it, walk the descent the way the client does, and the
// leaf's bytes come back.
func TestURLDescentToAKeyFormLeafResolves(t *testing.T) {
	f := newFilesServer(t)
	cl := f.cl
	ctx := context.Background()
	root := filesGrid(t, f, 3)
	g, err := cl.GetGrid(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	var sub *gridwellv1.Tile
	for _, tile := range g.Tiles {
		if tile.AltText == "sub" {
			sub = tile
		}
	}
	deep, err := cl.GetGrid(ctx, sub.ChildGridId)
	if err != nil {
		t.Fatal(err)
	}
	if len(deep.Tiles) != 1 {
		t.Fatalf("sub/ = %+v", deep.Tiles)
	}
	leafID := deep.Tiles[0].Id

	// What the address bar would hold, projected and read back.
	raw := pane.EncodeURL(pane.URLState{
		Anchor:  sub.ChildGridId,
		TileIDs: []string{rpc.LocalOf(leafID)},
	})
	st, err := pane.DecodeURL(raw)
	if err != nil {
		t.Fatalf("DecodeURL(%q): %v", raw, err)
	}
	if st.Anchor != sub.ChildGridId || len(st.TileIDs) != 1 {
		t.Fatalf("decoded %+v from %q", st, raw)
	}
	// The boot walk: the anchor grid, then the descent segment qualified with
	// the anchor's namespace.
	anchor, err := cl.GetGrid(ctx, st.Anchor)
	if err != nil {
		t.Fatalf("boot: anchor grid %q: %v", st.Anchor, err)
	}
	if anchor.Grid.Id == "" {
		t.Fatal("boot: anchor grid has no id")
	}
	qualified := rpc.QualifyID(rpc.UUIDOf(st.Anchor), st.TileIDs[0])
	tile, err := cl.GetTile(ctx, qualified)
	if err != nil {
		t.Fatalf("boot: descent to %q: %v", qualified, err)
	}
	if tile.AltText != "deep.txt" {
		t.Fatalf("boot landed on %q", tile.AltText)
	}
	body, _, _, err := cl.ReadContent(ctx, tile.Id)
	if err != nil || string(body) != "deep" {
		t.Fatalf("boot read %q (%v)", body, err)
	}
}

// A unary rpc's end record says how big its answer was, and a grid read how
// many tiles it held, so a dump shows what a far read carried.
func TestAnRPCEndSaysHowBigItsAnswerWas(t *testing.T) {
	f := newFilesServer(t)
	pg, err := f.cl.GetGrid(context.Background(), filesGrid(t, f, 3))
	if err != nil {
		t.Fatal(err)
	}
	var end tracewire.Record
	for _, rec := range trace.Default().Snapshot() {
		if rec.Src == "router" && rec.Msg == "GetGrid ok" && rec.KV["id"] == pg.Grid.Id {
			end = rec
		}
	}
	if end.KV["tiles"] != strconv.Itoa(len(pg.Tiles)) || end.KV["bytes"] != strconv.Itoa(proto.Size(pg)) {
		t.Errorf("GetGrid's end record %v, want %d tiles in %d bytes", end.KV, len(pg.Tiles), proto.Size(pg))
	}
}
