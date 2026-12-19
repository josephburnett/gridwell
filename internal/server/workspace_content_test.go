package server

import (
	"context"
	"io"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/pane"
)

// A workspace tile's content is a layout: a write or a create of bytes that
// are not one is refused with the reason, by the store that holds the tile,
// home's and a far node's, so no API, the web API's included, can leave a
// workspace tile its client cannot read. The bytes and the version on disk
// stand.
func TestAWorkspaceTakesOnlyALayout(t *testing.T) {
	f := newShellAPIFixture(t, Config{})
	n := newMCPNode(t)
	ctx := context.Background()
	layout, _, err := pane.EncodeLayout(pane.TreeAtPlace("", f.root, nil, rpc.ViewOf(0, 0, 1)), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []struct {
		name  string
		grid  string
		write func(id string, claim int64, data []byte) error
		make  func(grid string, data []byte) (*gridwellv1.Tile, error)
	}{
		{"the web API", f.root,
			func(id string, claim int64, data []byte) error {
				_, err := f.cl.WriteContent(ctx, id, rpc.ContentBasis{Version: claim}, data)
				return err
			},
			func(grid string, data []byte) (*gridwellv1.Tile, error) {
				return f.cl.CreateTile(ctx, &gridwellv1.CreateTileRequest{GridId: grid, Content: data,
					Tile: &gridwellv1.Tile{Kind: rpc.KindWorkspace, X: 0, Y: int64(len(data)), W: 1, H: 1}})
			}},
		{"a far node", n.feedRoot,
			func(id string, claim int64, data []byte) error {
				_, err := newRouter(n.srv).WriteContent(ctx, chunksOf(id, claim, data))
				return err
			},
			func(grid string, data []byte) (*gridwellv1.Tile, error) {
				r, err := newRouter(n.srv).CreateTile(ctx, &gridwellv1.CreateTileRequest{GridId: grid, Content: data,
					Tile: &gridwellv1.Tile{Kind: rpc.KindWorkspace, X: 0, Y: int64(len(data)), W: 1, H: 1}})
				return r.GetTile(), err
			}},
	} {
		ws, err := at.make(at.grid, layout)
		if err != nil {
			t.Fatalf("%s: a workspace born with a layout: %v", at.name, err)
		}
		for _, bad := range []string{"# plan\nfirst", "{}", `{"v":1,"root":{}}`, `[1,2]`} {
			err := at.write(ws.GetId(), ws.GetVersion(), []byte(bad))
			if !invalidArgument(err) || !strings.Contains(err.Error(), "not a workspace layout") {
				t.Errorf("%s: writing %q to a workspace = %v, want refused as not a workspace layout", at.name, bad, err)
			}
			if _, err := at.make(at.grid, []byte(bad)); !invalidArgument(err) {
				t.Errorf("%s: a workspace born with %q = %v, want refused", at.name, bad, err)
			}
		}
		if err := at.write(ws.GetId(), ws.GetVersion(), []byte(`{"v":2,"root":{"pane":{"id":"p1"}}}`)); err != nil {
			t.Errorf("%s: a newer build's layout = %v, want it kept for that build", at.name, err)
		}
	}
}

// invalidArgument is err as the router or the web API spells InvalidArgument.
func invalidArgument(err error) bool {
	return status.Code(err) == codes.InvalidArgument || connect.CodeOf(err) == connect.CodeInvalidArgument
}

// chunksOf is one WriteContent message of data claiming claim.
func chunksOf(id string, claim int64, data []byte) func() (*gridwellv1.WriteContentRequest, error) {
	sent := false
	return func() (*gridwellv1.WriteContentRequest, error) {
		if sent {
			return nil, io.EOF
		}
		sent = true
		return &gridwellv1.WriteContentRequest{TileId: id, Version: claim, Data: data}, nil
	}
}
