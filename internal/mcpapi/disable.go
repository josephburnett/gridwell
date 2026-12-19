package mcpapi

// disable: the health notice's Disable button.

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
)

// disableDoc is disable's description, which docs/mcp.md says word for word.
const disableDoc = `Switch connections off until the node restarts, as the Disable button on a connection's health notice does, a list of items applied in order, a verdict per item: each names a source by the id sources gives. A disabled connection reads as dark, nothing tries it again, and every write to it is refused; nothing is stored, so a restart turns it on again. Home and the files are never disabled, and are refused with the reason.`

// switches is the router's own verb the Disable button sends, which no
// namespace answers.
type switches interface {
	DisableSource(ctx context.Context, req *pb.DisableSourceRequest) (*pb.DisableSourceResponse, error)
}

type disableItem struct {
	Source string `json:"source" jsonschema:"the connection's id, as sources names it"`
}

type disableIn struct {
	Items []disableItem `json:"items" jsonschema:"the sources to switch off, in order"`
}

func (d *toolset) disable(ctx context.Context, _ *mcp.CallToolRequest, in disableIn) (*mcp.CallToolResult, WriteOut, error) {
	return each(in.Items, func(it disableItem) (Verdict, error) {
		sw, ok := d.router.(switches)
		if !ok {
			return Verdict{}, errors.New("not supported here: this router switches nothing off")
		}
		if _, err := sw.DisableSource(ctx, &pb.DisableSourceRequest{Namespace: it.Source}); err != nil {
			return Verdict{}, refusal(err)
		}
		return Verdict{}, nil
	})
}
