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
	"github.com/josephburnett/gridwell/internal/subscription"
)

// lookDoc is look's description, which docs/mcp.md says word for word.
const lookDoc = `What one screen showing this node draws now, as data: each pane's rect, place and focus, the live page or terminal over it and the tiles drawn in it (id, kind, name, rect, family, selected, link, dead, dark), a pane or a tile dark where its content is drawn as the struck cloud, nothing here holding it and its source dark or disabled, the bar's crumbs and title, the notices with their buttons, the + menu while open, the drag in flight and its verdict, the open input, the keyboard's owner and whether an agent holds the screen. Rects are the page's CSS pixels from its top left. It answers no picture: what a tile looks like is its preview, which read_tiles answers (see Screens). Looking needs no permission and shows nothing on the screen; session is an id sessions lists, and a screen that is away cannot answer.`

// screensDoc is the section docs/mcp.md says word for word under "Screens".
const screensDoc = `look answers what one screen showing this node draws now,
as data: its panes with their rects, places and the tiles drawn in each, the
bar, the notices, the + menu, the drag in flight, the open input, the
keyboard's owner and whether an agent holds the screen. It answers no
picture: what a tile looks like is its preview, which read_tiles with
preview answers as an image, with its size, preview_width by
preview_height. Point px, py of a live page's preview is the screen point
x + px * w / preview_width, y + py * h / preview_height of the live rect
look gives its pane, while the two have one shape. A tile live on a screen
writes its preview when it changes, at most every 5 s, while another screen
shows it, and nothing otherwise; read_tiles with preview asks the screen
holding it live for one capture of what it shows now, waiting at most 3 s,
and its preview_from says whether the picture is that capture or the stored
preview and why. Looking needs no
permission and shows nothing on the screen. Name a screen sessions lists;
one that is away cannot answer. Rects are the page's CSS pixels from its top
left. take asks the user for a screen, to act on it as they would: a popup
on it names you, and only their press on Approve hands it over, under a
lease; an orange box goes round the whole screen while you hold it. press,
wheel, type and key then act on it as the user's mouse and keys do, aimed
at targets look drew, and each answers the sight once the screen has
settled. One
agent holds a screen at a time, and no timer ends a hold: release does, the
screen closing does, and the user takes it back with Esc, Take back on the
circle's menu, a press on the box's label, or any press or key of their
own, which then acts as it always does.`

// takeDoc is take's description, which docs/mcp.md says word for word.
const takeDoc = `Ask the user for one screen, to act on it as they would. The screen shows a popup, "<name> wants to take over this screen", with Approve and Deny, and the call waits for their press: approved, it answers the lease every acting call carries, and an orange box goes round the whole screen while you hold it; denied, it is refused. Ending the call withdraws the ask. One agent holds a screen at a time. The user takes it back whenever they like: Esc, Take back on the circle's menu, a press on the box's label, or any press or key of their own, which then acts as it always does.`

// releaseDoc is release's description, which docs/mcp.md says word for word.
const releaseDoc = `Give a screen back: the take its lease names ends, and the orange box goes.`

func addSessionTools(s *mcp.Server, d *toolset) {
	mcp.AddTool(s, &mcp.Tool{Name: "look", Description: lookDoc}, d.look)
	mcp.AddTool(s, &mcp.Tool{Name: "take", Description: takeDoc}, d.take)
	mcp.AddTool(s, &mcp.Tool{Name: "release", Description: releaseDoc}, d.release)
	addActTools(s, d)
	addKeyTools(s, d)
}

type takeIn struct {
	Session string `json:"session" jsonschema:"the screen, an id sessions lists"`
	Name    string `json:"name" jsonschema:"who you are, as the popup names you to the user"`
}

// TakeOut answers take.
type TakeOut struct {
	Lease string `json:"lease" jsonschema:"what every acting call on this screen carries, and release takes"`
}

func (d *toolset) take(ctx context.Context, req *mcp.CallToolRequest, in takeIn) (*mcp.CallToolResult, TakeOut, error) {
	lease, err := d.screens.Take(ctx, in.Session, in.Name, shellOf(req))
	return nil, TakeOut{Lease: lease}, err
}

type releaseIn struct {
	Session string `json:"session" jsonschema:"the screen"`
	Lease   string `json:"lease" jsonschema:"the lease take answered"`
}

// ReleaseOut answers release.
type ReleaseOut struct {
	Released bool `json:"released"`
}

func (d *toolset) release(_ context.Context, _ *mcp.CallToolRequest, in releaseIn) (*mcp.CallToolResult, ReleaseOut, error) {
	err := d.screens.Release(in.Session, in.Lease)
	return nil, ReleaseOut{Released: err == nil}, err
}

type lookIn struct {
	Session string `json:"session" jsonschema:"the screen, an id sessions lists"`
}

func (d *toolset) look(ctx context.Context, _ *mcp.CallToolRequest, in lookIn) (*mcp.CallToolResult, sight.Sight, error) {
	out, err := d.command(in.Session, nil, func(raw []byte) (subscription.Answer, error) {
		return d.screens.Command(ctx, in.Session, sight.Look, raw)
	})
	return nil, out, err
}

// act sends the acting command kind to session's screen under lease; see
// command.
func (d *toolset) act(ctx context.Context, session, lease, kind string, args any) (sight.Sight, error) {
	return d.command(session, args, func(raw []byte) (subscription.Answer, error) {
		return d.screens.Act(ctx, session, lease, kind, raw)
	})
}

// command sends args to session's screen by send and is the sight its page
// answered, or the page's refusal as the tool's error.
func (d *toolset) command(session string, args any, send func([]byte) (subscription.Answer, error)) (sight.Sight, error) {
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
	a, err := send(raw)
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
