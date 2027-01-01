package mcpapi

// The acting tools: an agent's own input on a screen the user handed it, the
// pointer and the keys, aimed by name at what the sight drew. The page plays
// each as the mouse's and the keyboard's events into its own handlers, and
// answers once it settles (client/sight).

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/josephburnett/gridwell/client/sight"
)

// pressDoc is press's description, which docs/mcp.md says word for word.
const pressDoc = `Press on a screen you hold, as the user's mouse does: at is a target look drew (a tile in a pane, a cell of a pane's grid, a pane's edge, the divider between two panes, a crumb, the bar's title, circle or the button beside it, an item of the + menu, a notice or its button, a row of the circle menu, the open input, a pane, or a point), button left, middle or right, modifiers any of shift, ctrl, alt and meta, held through it. A press that starts on a live page in the desktop app is the page's, as the user's is: the page has its moves and release wherever they go, a right-drag that becomes a drag is the pane's gesture there, and it moves pane focus. With to it is a drag to another target, moving through the drag threshold as a hand does, so the ghost and the drop's verdict are the mouse's; to a cell with a tile carried, the tile's top left lands on that cell. A drop the user would be told is refused is refused with that reason, and a right-drop onto a shell is refused: shells are not reachable here. It answers the sight once the screen has settled, or the refusal: not handed to you, a target not on screen, or taken back, which ends what it had in flight as Esc does.`

// wheelDoc is wheel's description, which docs/mcp.md says word for word.
const wheelDoc = `Turn the wheel on a screen you hold, as the user's mouse does, at a target look drew: dy below zero zooms in where it lands, above zero out; alt over a door zooms the grid inside it; on a live page in the desktop app it scrolls the page. It answers the sight once the screen has settled.`

func addActTools(s *mcp.Server, d *toolset) {
	mcp.AddTool(s, &mcp.Tool{Name: "press", Description: pressDoc}, d.press)
	mcp.AddTool(s, &mcp.Tool{Name: "wheel", Description: wheelDoc}, d.wheel)
}

type pressIn struct {
	Session   string        `json:"session" jsonschema:"the screen, an id sessions lists"`
	Lease     string        `json:"lease" jsonschema:"the lease take answered"`
	At        sight.Target  `json:"at" jsonschema:"where the press lands"`
	Button    string        `json:"button,omitempty" jsonschema:"left, middle or right; left when none"`
	Modifiers []string      `json:"modifiers,omitempty" jsonschema:"shift, ctrl, alt and meta, held through the press"`
	To        *sight.Target `json:"to,omitempty" jsonschema:"where a drag is released"`
}

func (d *toolset) press(ctx context.Context, _ *mcp.CallToolRequest, in pressIn) (*mcp.CallToolResult, sight.Sight, error) {
	args := sight.PressArgs{At: in.At, Button: in.Button, Modifiers: in.Modifiers, To: in.To}
	if err := args.Check(); err != nil {
		return nil, sight.Sight{}, err
	}
	out, err := d.act(ctx, in.Session, in.Lease, sight.Press, args)
	return nil, out, err
}

type wheelIn struct {
	Session   string       `json:"session" jsonschema:"the screen, an id sessions lists"`
	Lease     string       `json:"lease" jsonschema:"the lease take answered"`
	At        sight.Target `json:"at" jsonschema:"where the wheel turns"`
	DX        float64      `json:"dx,omitempty" jsonschema:"horizontal turn, in a wheel's pixels"`
	DY        float64      `json:"dy" jsonschema:"vertical turn, in a wheel's pixels: below zero zooms in"`
	Modifiers []string     `json:"modifiers,omitempty" jsonschema:"shift, ctrl, alt and meta, held through it"`
}

func (d *toolset) wheel(ctx context.Context, _ *mcp.CallToolRequest, in wheelIn) (*mcp.CallToolResult, sight.Sight, error) {
	args := sight.WheelArgs{At: in.At, DX: in.DX, DY: in.DY, Modifiers: in.Modifiers}
	if err := args.Check(); err != nil {
		return nil, sight.Sight{}, err
	}
	out, err := d.act(ctx, in.Session, in.Lease, sight.Wheel, args)
	return nil, out, err
}
