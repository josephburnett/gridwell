package mcpapi

// set: the writes a tile's presentation takes, framing, a text's scroll and
// mode, the content zoom and the freeze, each one operation as the client
// sends it.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/protobuf/proto"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/textedit"
)

// setDoc is set's description, which docs/mcp.md says word for word.
const setDoc = `Set how tiles show, a list of items applied in order, a verdict per item, each one operation: framing, a door's view of the grid it opens (with grid in place of id, a root grid's own), {x, y, zoom}; text, a text tile's scroll and mode, {x, y, mode}; content_zoom, the scale of the text, terminal or page inside a tile; or frozen, a url or shell kept at its preview, or not. frozen claims the freeze read_tiles gave, or with none the one it has now; the others claim nothing and the last write wins, as the client's do. Through a link, text, content_zoom and frozen are its target's, and framing the link door's own.`

type setItem struct {
	ID          string   `json:"id,omitempty" jsonschema:"the tile"`
	Grid        string   `json:"grid,omitempty" jsonschema:"with framing and no id, a root grid, which has no door to carry its framing"`
	Framing     *View    `json:"framing,omitempty" jsonschema:"a door's view of the grid it opens, or a root grid's: the centre and the zoom above zero"`
	Text        *Text    `json:"text,omitempty" jsonschema:"a text tile's scroll in document pixels and its mode: rendered or text, and for a file info or hex"`
	ContentZoom *float64 `json:"content_zoom,omitempty" jsonschema:"the scale of the text, terminal or page inside a text, url or shell tile"`
	Frozen      *bool    `json:"frozen,omitempty" jsonschema:"true keeps a url or shell at its preview until the reconnect, false reconnects it"`
	Claim       *bool    `json:"claim,omitempty" jsonschema:"with frozen, the frozen read_tiles gave; omitted claims the freeze the tile has now"`
}

type setIn struct {
	Items []setItem `json:"items" jsonschema:"the writes, applied in order"`
}

func (d *toolset) set(ctx context.Context, _ *mcp.CallToolRequest, in setIn) (*mcp.CallToolResult, WriteOut, error) {
	return each(in.Items, func(it setItem) (Verdict, error) { return d.setOne(ctx, it) })
}

func (d *toolset) setOne(ctx context.Context, it setItem) (Verdict, error) {
	ops := slices.DeleteFunc([]bool{it.Framing != nil, it.Text != nil, it.ContentZoom != nil, it.Frozen != nil}, func(set bool) bool { return !set })
	switch {
	case len(ops) != 1:
		return Verdict{}, errors.New("refused: an item sets one of framing, text, content_zoom and frozen")
	case it.Claim != nil && it.Frozen == nil:
		return Verdict{}, errors.New("refused: claim goes with frozen, the one write here that claims")
	case it.Grid != "" && (it.Framing == nil || it.ID != ""):
		return Verdict{}, errors.New("refused: grid names a root grid for its framing, in place of id")
	case it.Grid != "":
		return d.rootFraming(ctx, it.Grid, *it.Framing)
	}
	row, err := d.tile(ctx, it.ID)
	if err != nil {
		return Verdict{}, err
	}
	if it.Framing != nil {
		f := it.Framing
		resp, err := d.rt.SetFraming(ctx, &pb.SetFramingRequest{TileId: row.GetId(), Cx: f.X, Cy: f.Y, Zoom: f.Zoom})
		if err != nil {
			return Verdict{}, refusal(err)
		}
		return d.landed(&pb.TileResponse{Tile: resp.GetTile()}, nil)
	}
	// A link shows its target's scroll, zoom and freeze, so a write of them
	// is the target's, as a pane in a link writes them.
	target := row
	if rpc.LeafLink(row) {
		if target, err = d.tile(ctx, rpc.ContentID(row)); err != nil {
			return Verdict{}, err
		}
	}
	req := &pb.SetTileRequest{TileId: target.GetId()}
	switch {
	case it.Text != nil:
		mode := cmp.Or(it.Text.Mode, target.GetTextMode())
		if !rpc.TextDocument(target) {
			return Verdict{}, fmt.Errorf("refused: %s is a %s tile; a scroll and a mode are a text's", target.GetId(), target.GetKind())
		}
		known := []string{rpc.TextModeRendered, rpc.TextModeText, rpc.TextModeInfo, rpc.TextModeHex}
		if mode != "" && (!slices.Contains(known, mode) || textedit.DecideDescent(target, false, mode).Mode != mode) {
			return Verdict{}, fmt.Errorf("refused: %s does not show mode %q: a text shows rendered or text, a file info and hex too, and an info file info or hex", target.GetId(), mode)
		}
		req.Tile = &pb.Tile{Kind: target.GetKind(), TextX: it.Text.X, TextY: it.Text.Y, TextMode: mode}
	case it.ContentZoom != nil:
		req.ContentZoom = it.ContentZoom
	default:
		claim := target.GetUrlFrozen()
		if it.Claim != nil {
			claim = *it.Claim
		}
		req.UrlFrozen, req.ClaimFrozen = it.Frozen, proto.Bool(claim)
	}
	return d.landed(d.rt.SetTile(ctx, req))
}

// rootFraming writes a root grid's framing, refused for a grid that is no
// root: any other grid's lives on the door that opens it.
func (d *toolset) rootFraming(ctx context.Context, grid string, f View) (Verdict, error) {
	hs, err := d.rt.Handshake(ctx, &pb.HandshakeRequest{})
	if err != nil {
		return Verdict{}, refusal(err)
	}
	if !slices.Contains(roots(hs), grid) {
		return Verdict{}, fmt.Errorf("refused: %s is no root grid; a grid's framing is on the door that opens it", grid)
	}
	if _, err := d.rt.SetFraming(ctx, &pb.SetFramingRequest{RootGridId: grid, Cx: f.X, Cy: f.Y, Zoom: f.Zoom}); err != nil {
		return Verdict{}, refusal(err)
	}
	return Verdict{}, nil
}

// roots are the grids the roster roots: each source's root and each grid
// its + menu row offers.
func roots(hs *pb.HandshakeResponse) []string {
	var out []string
	for _, s := range hs.GetSources() {
		if s.GetRootGridId() != "" {
			out = append(out, s.GetRootGridId())
		}
		for _, g := range s.GetSourceGrids() {
			out = append(out, g.GetGridId())
		}
	}
	return out
}
