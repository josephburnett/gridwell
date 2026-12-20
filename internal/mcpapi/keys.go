package mcpapi

// The keys: an agent's typing and key presses on a screen it holds, which go
// to the keyboard's owner through that owner's own input path.

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/josephburnett/gridwell/client/sight"
)

// typeDoc is type's description, which docs/mcp.md says word for word.
const typeDoc = `Type text on a screen you hold, into the keyboard's owner look names, as the user's typing reaches it: the open input (the rename or the entry modal), the editor of a text shown raw, as one edit its save claims, the canvas, a key per character, or a live page in the desktop app, a key per character into its focused field. Refused while a live terminal holds the keyboard, since shells are not reachable here, and on a live page where the client cannot reach into it. It answers the sight once the screen has settled.`

// keyDoc is key's description, which docs/mcp.md says word for word.
const keyDoc = `Press keys in turn on a screen you hold, on the keyboard's owner as the user's keys reach it: each a key named (Enter, Esc, Tab, Backspace, Delete, an arrow, Home, End, PageUp, PageDown, Space) or one character, after any of shift, ctrl, alt and meta joined by +, as ctrl+= zooms a descended tile's content. Enter commits the rename and the entry modal, Esc cancels a drag in flight and closes a menu or an input, and neither ends your hold. Refused as type is, on a live terminal, and on a live page where the client cannot reach into it. It answers the sight once the screen has settled.`

func addKeyTools(s *mcp.Server, d *toolset) {
	mcp.AddTool(s, &mcp.Tool{Name: "type", Description: typeDoc}, d.typeText)
	mcp.AddTool(s, &mcp.Tool{Name: "key", Description: keyDoc}, d.key)
}

type typeIn struct {
	Session string `json:"session" jsonschema:"the screen, an id sessions lists"`
	Lease   string `json:"lease" jsonschema:"the lease take answered"`
	Text    string `json:"text" jsonschema:"what is typed"`
}

func (d *toolset) typeText(ctx context.Context, _ *mcp.CallToolRequest, in typeIn) (*mcp.CallToolResult, sight.Sight, error) {
	if in.Text == "" {
		return nil, sight.Sight{}, errors.New("refused: type needs text")
	}
	out, err := d.act(ctx, in.Session, in.Lease, sight.Type, sight.TypeArgs{Text: in.Text})
	return nil, out, err
}

type keyIn struct {
	Session string   `json:"session" jsonschema:"the screen, an id sessions lists"`
	Lease   string   `json:"lease" jsonschema:"the lease take answered"`
	Keys    []string `json:"keys" jsonschema:"the keys pressed in turn, as Enter or ctrl+="`
}

func (d *toolset) key(ctx context.Context, _ *mcp.CallToolRequest, in keyIn) (*mcp.CallToolResult, sight.Sight, error) {
	if err := sight.CheckKeys(in.Keys); err != nil {
		return nil, sight.Sight{}, err
	}
	out, err := d.act(ctx, in.Session, in.Lease, sight.Key, sight.KeyArgs{Keys: in.Keys})
	return nil, out, err
}
