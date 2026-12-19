package mcpapi

// write: the one content write, a text's body, a url's address or a
// workspace tile's layout, each only on the kind that holds it.

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/urlnorm"
)

// writeDoc is write's description, which docs/mcp.md says word for word.
const writeDoc = `Write tiles' content, a list of items applied in order, a verdict per item. An item with id names exactly one of body, address and layout and replaces it whole (through a link, its target's), claiming the version you read or, with none, the one on disk now: a body only on a text, an address only on a url that is no page the node serves, a layout only on a workspace tile, in the shape read_tiles answers it, each place read through the node and refused, with that pane's reason, where the node owning the workspace tile cannot name it. An item with grid and no id creates a 1×1 text tile there, born with its body, its name the body's first line, at the first free cell or at or below the cell named in near.`

type writeItem struct {
	ID      string  `json:"id,omitempty" jsonschema:"the tile whose content to replace, or a link to one; empty creates a text in grid"`
	Grid    string  `json:"grid,omitempty" jsonschema:"with no id, the grid to create a text tile in"`
	Body    *string `json:"body,omitempty" jsonschema:"a text's whole body, markdown; its first line is the tile's name"`
	Address *string `json:"address,omitempty" jsonschema:"a url's address: http or https, a bare host taken as https"`
	Layout  *Layout `json:"layout,omitempty" jsonschema:"a workspace tile's whole layout, in the shape read_tiles answers it"`
	Version *int64  `json:"version,omitempty" jsonschema:"with id, the version you read (a body's body_version, a layout's version); omitted claims the version on disk now"`
	Stamp   string  `json:"stamp,omitempty" jsonschema:"with id, for a file's text, the body_stamp read_tiles gave, in place of a version"`
	Near    *Cell   `json:"near,omitempty" jsonschema:"with no id, a cell to land at, or below it in its column when taken"`
}

type writeIn struct {
	Items []writeItem `json:"items" jsonschema:"the writes, applied in order"`
}

func (d *toolset) write(ctx context.Context, _ *mcp.CallToolRequest, in writeIn) (*mcp.CallToolResult, WriteOut, error) {
	return each(in.Items, func(it writeItem) (Verdict, error) {
		fields := 0
		for _, set := range []bool{it.Body != nil, it.Address != nil, it.Layout != nil} {
			if set {
				fields++
			}
		}
		switch {
		case it.ID == "":
			return d.createText(ctx, it)
		case it.Grid != "" || it.Near != nil:
			return Verdict{}, errors.New("refused: an item names either id, to replace its content, or grid and near, to create a text, not both")
		case fields != 1:
			return Verdict{}, errors.New("refused: an item with id names exactly one of body, address and layout")
		}
		row, err := d.tile(ctx, it.ID)
		if err != nil {
			return Verdict{}, err
		}
		// A link owns no content; the write goes to the content it names, as
		// the editor's does, and the target's kind says what it holds.
		target := row
		if rpc.LeafLink(row) {
			if target, err = d.tile(ctx, rpc.ContentID(row)); err != nil {
				return Verdict{}, err
			}
		}
		data, err := d.contentOf(ctx, target, it)
		if err != nil {
			return Verdict{}, err
		}
		claim := rpc.ContentBasis{Stamp: it.Stamp}
		switch {
		case it.Version != nil:
			claim.Version = *it.Version
		case it.Layout != nil && it.Layout.Version != 0:
			claim.Version = it.Layout.Version
		case it.Stamp == "":
			if _, claim, err = d.readBody(ctx, target.GetId()); err != nil {
				return Verdict{}, refusal(err)
			}
		}
		return d.landed(d.rt.WriteContent(ctx, chunks(target.GetId(), claim, data)))
	})
}

// contentOf is the bytes it writes to t, refused where t's kind holds
// another content: a body on a text, an address on a url whose page is no
// file the node serves, a layout on a workspace tile.
func (d *toolset) contentOf(ctx context.Context, t *pb.Tile, it writeItem) ([]byte, error) {
	wrong := func(what, whose string) error {
		return fmt.Errorf("refused: %s is a %s tile, and %s is a %s's", t.GetId(), t.GetKind(), what, whose)
	}
	switch {
	case it.Body != nil:
		if !rpc.TextDocument(t) {
			return nil, wrong("a body", rpc.KindText)
		}
		return []byte(*it.Body), nil
	case it.Address != nil:
		if !rpc.WebContent(t) {
			return nil, wrong("an address", rpc.KindURL)
		}
		if t.GetServesPage() {
			return nil, fmt.Errorf("refused: %s is a page the node serves from a file, which has no address of its own", t.GetId())
		}
		u, err := urlnorm.Normalize(*it.Address)
		if err != nil {
			return nil, errors.New("refused: " + err.Error())
		}
		return []byte(u), nil
	}
	if !rpc.IsWorkspaceKind(t.GetKind()) {
		return nil, wrong("a layout", rpc.KindWorkspace+" tile")
	}
	return d.encodeLayout(ctx, t.GetId(), *it.Layout)
}

func (d *toolset) createText(ctx context.Context, it writeItem) (Verdict, error) {
	switch {
	case it.Grid == "":
		return Verdict{}, errors.New("refused: an item names id, to replace its content, or grid, to create a text")
	case it.Address != nil || it.Layout != nil || it.Body == nil:
		return Verdict{}, errors.New("refused: write creates a text, born with its body; create makes a url or a workspace tile")
	case it.Version != nil || it.Stamp != "":
		return Verdict{}, errors.New("refused: a new tile has nothing to claim; version and stamp go with id")
	}
	return d.createTile(ctx, createItem{Kind: rpc.KindText, Grid: it.Grid, Near: it.Near, Body: *it.Body})
}
