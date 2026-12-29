package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
)

// TestTemplatesGridHoldsOneCellTilesInTheStrip pins rpc.TemplatePlacement at
// the node, for every way a tile reaches the templates grid: a create, a
// copy and a move entering land one cell whatever their shape; a resize
// there and a cell off the strip are refused with the reason.
func TestTemplatesGridHoldsOneCellTilesInTheStrip(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	root, err := s.RootGridID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	templates, err := s.TemplatesGridID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	one := func(t *testing.T, n *gridwellv1.Tile, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if n.W != 1 || n.H != 1 {
			t.Errorf("landed %dx%d, want 1x1", n.W, n.H)
		}
	}
	refused := func(t *testing.T, err error, why string) {
		t.Helper()
		if !errors.Is(err, ErrInvalidArgument) || !strings.Contains(err.Error(), why) {
			t.Errorf("err = %v, want refused with %q", err, why)
		}
	}

	created, err := s.CreateText(ctx, templates, 4, 0, 3, 2, []byte("a"))
	one(t, created, err)

	big, err := s.CreateText(ctx, root, 10, 10, 3, 2, []byte("b"))
	if err != nil {
		t.Fatal(err)
	}
	copied, err := s.CopyTile(ctx, &gridwellv1.CopyTileRequest{TileId: big.Id, DestGridId: templates, X: 3, Y: 0})
	one(t, copied, err)
	if src, _ := s.GetTile(ctx, big.Id); src.W != 3 || src.H != 2 {
		t.Errorf("the source is %dx%d after the copy, want 3x2 untouched", src.W, src.H)
	}

	moved, err := s.MoveTile(ctx, &gridwellv1.MoveTileRequest{TileId: big.Id, GridId: templates, X: 2, Y: 0, W: 3, H: 2,
		Claim: rpc.PlacementOf(big)})
	one(t, moved, err)

	_, err = s.MoveTile(ctx, &gridwellv1.MoveTileRequest{TileId: moved.Id, GridId: templates, X: 2, Y: 0, W: 2, H: 1,
		Claim: rpc.PlacementOf(moved)})
	refused(t, err, rpc.TemplateNoResize)

	_, err = s.MoveTile(ctx, &gridwellv1.MoveTileRequest{TileId: moved.Id, GridId: templates, X: 5, Y: 0, W: 1, H: 1,
		Claim: rpc.PlacementOf(moved)})
	refused(t, err, rpc.TemplateOffStrip)
	_, err = s.CopyTile(ctx, &gridwellv1.CopyTileRequest{TileId: created.Id, DestGridId: templates, X: 4, Y: -1})
	refused(t, err, rpc.TemplateOffStrip)
	_, err = s.CreateText(ctx, templates, 0, 0, 1, 1, []byte("under the copy swatch"))
	refused(t, err, rpc.TemplateOffStrip)

	out, err := s.MoveTile(ctx, &gridwellv1.MoveTileRequest{TileId: moved.Id, GridId: root, X: 0, Y: 0, W: 1, H: 1,
		Claim: rpc.PlacementOf(moved)})
	one(t, out, err)
}
