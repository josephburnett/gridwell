package mcpapi

// The session tools: an agent looking over the user's shoulder at one screen.
// Each sends the screen a command on its event stream and answers what its
// page answers (subscription.Book.Command); the sight is client/sight's.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/josephburnett/gridwell/client/sight"
)

// lookDoc is look's description, which docs/mcp.md says word for word.
const lookDoc = `What one screen showing this node draws now, as data: each pane's rect, place and focus and the tiles drawn in it (id, kind, name, rect, family, selected, link, dead), the bar's crumbs and title, the notices with their buttons, the + menu while open, the drag in flight and its verdict, the open input, the keyboard's owner and whether an agent holds the screen. Rects are the page's CSS pixels from its top left. Looking needs no permission and shows nothing on the screen; session is an id sessions lists, and a screen that is away cannot answer.`

// screensDoc is the section docs/mcp.md says word for word under "Screens".
const screensDoc = `look answers what one screen showing this node draws now,
as data: its panes with their rects, places and the tiles drawn in each, the
bar, the notices, the + menu, the drag in flight, the open input, the
keyboard's owner and whether an agent holds the screen. Looking needs no
permission and shows nothing on the screen. Name a screen sessions lists;
one that is away cannot answer. Rects are the page's CSS pixels from its top
left.`

func addSessionTools(s *mcp.Server, d *toolset) {
	mcp.AddTool(s, &mcp.Tool{Name: "look", Description: lookDoc}, d.look)
}

type lookIn struct {
	Session string `json:"session" jsonschema:"the screen, an id sessions lists"`
}

func (d *toolset) look(ctx context.Context, _ *mcp.CallToolRequest, in lookIn) (*mcp.CallToolResult, sight.Sight, error) {
	out, err := d.command(ctx, in.Session, sight.Look, nil)
	return nil, out, err
}

// command sends kind to session's screen and is the sight its page answered,
// or the page's refusal as the tool's error.
func (d *toolset) command(ctx context.Context, session, kind string, args any) (sight.Sight, error) {
	if session == "" {
		return sight.Sight{}, errors.New("refused: name the session, an id sessions lists")
	}
	var raw []byte
	if args != nil {
		var err error
		if raw, err = json.Marshal(args); err != nil {
			return sight.Sight{}, err
		}
	}
	a, err := d.screens.Command(ctx, session, kind, raw)
	if err != nil {
		return sight.Sight{}, err
	}
	var out sight.Sight
	if len(a.Sight) > 0 {
		if err := json.Unmarshal(a.Sight, &out); err != nil {
			return sight.Sight{}, fmt.Errorf("the screen answered a sight this node cannot read: %v", err)
		}
	}
	if a.Verdict != "ok" {
		return out, errors.New(a.Verdict)
	}
	return out, nil
}
