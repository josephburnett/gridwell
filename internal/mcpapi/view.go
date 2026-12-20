package mcpapi

import (
	"errors"

	gcodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/gwerr"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/deadlink"
)

// Tile is a row as the API answers it. ID is the qualified address the
// agent names it back by.
type Tile struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name,omitempty"`
	Grid      string `json:"grid"`
	X         int64  `json:"x"`
	Y         int64  `json:"y"`
	W         int64  `json:"w"`
	H         int64  `json:"h"`
	Version   int64  `json:"version"`
	Link      string `json:"link,omitempty" jsonschema:"the address this link resolves to, when the tile is a link"`
	Dead      bool   `json:"dead,omitempty" jsonschema:"the link's path ends in nothing: greyed, inert, still deletable"`
	ChildGrid string `json:"child_grid,omitempty" jsonschema:"the grid a door holds"`
	ReadOnly  string `json:"read_only,omitempty" jsonschema:"why this tile's body takes no edits"`
	Named     bool   `json:"named,omitempty" jsonschema:"its name was typed by a rename, so no page title or file name replaces it"`
	Framing   *View  `json:"framing,omitempty" jsonschema:"a door's framing of the grid it opens, where a descent lands; absent until it is framed"`
	Text      *Text  `json:"text,omitempty" jsonschema:"a text tile's scroll and mode, where it was left"`
	// ContentZoom is the scale of what a text, url or shell tile shows, 0
	// for unset, which is 1.
	ContentZoom  float64 `json:"content_zoom,omitempty" jsonschema:"the scale of the text, terminal or page inside the tile; absent is 1"`
	Frozen       bool    `json:"frozen,omitempty" jsonschema:"a url or shell kept at its captured preview until the reconnect; the claim set's frozen takes"`
	Preview      bool    `json:"preview,omitempty" jsonschema:"the tile has a preview picture, which read_tiles with preview answers"`
	Presentation string  `json:"presentation,omitempty" jsonschema:"how a file's text presents: plain, code, both (rendered, with the raw source) or info (no body, the file information)"`
	Page         bool    `json:"page,omitempty" jsonschema:"a url whose page is a file the node serves, with no address of its own"`
	Stamp        string  `json:"stamp,omitempty" jsonschema:"a file's name for its bytes, its claim in place of a version"`
	Gone         bool    `json:"gone,omitempty" jsonschema:"a door onto a directory no longer on disk, holding only the Gridwell tiles over it"`
}

// Text is a text tile's scroll offset in document pixels and its mode:
// rendered, text (the raw source), info or hex.
type Text struct {
	X    int64  `json:"x,omitempty"`
	Y    int64  `json:"y,omitempty"`
	Mode string `json:"mode,omitempty"`
}

// GridOut answers read_grid.
type GridOut struct {
	Grid  Grid   `json:"grid"`
	Tiles []Tile `json:"tiles"`
}

// Grid is a grid's own facts.
type Grid struct {
	ID           string   `json:"id"`
	Writable     bool     `json:"writable" jsonschema:"its text bodies take edits"`
	AcceptsTiles bool     `json:"accepts_tiles" jsonschema:"it takes new tiles"`
	Source       string   `json:"source,omitempty" jsonschema:"what its source calls what backs it"`
	Selection    []string `json:"selection" jsonschema:"the tiles the user has in hand on this grid"`
}

// TileOut is a tile read: the row, and the content its kind has.
type TileOut struct {
	Tile        Tile    `json:"tile"`
	Body        *string `json:"body,omitempty"`
	BodyVersion *int64  `json:"body_version,omitempty" jsonschema:"the version the body was read at, the claim write takes"`
	BodyStamp   string  `json:"body_stamp,omitempty" jsonschema:"the files' name for the body's bytes, its claim in place of a version"`
	URL         string  `json:"url,omitempty"`
	ShellTmux   string  `json:"shell_tmux,omitempty"`
	Layout      *Layout `json:"layout,omitempty" jsonschema:"a workspace tile's whole pane tree, in the shape write takes"`
	// Info is a file's information, asked with info.
	Info *pb.FileInfo `json:"info,omitempty" jsonschema:"what the disk says of a file: its inode's facts and its type sniffed from its first bytes"`
	// PreviewBytes is the size of the preview picture, asked with preview,
	// which follows the answer as an image.
	PreviewBytes int `json:"preview_bytes,omitempty" jsonschema:"the size of the preview picture, which follows the answer as an image labelled with the id"`
	// PreviewWidth and PreviewHeight are the preview picture's own pixels,
	// which a point in it is scaled from to the rect look draws it in.
	PreviewWidth  int `json:"preview_width,omitempty" jsonschema:"the preview picture's width in its own pixels"`
	PreviewHeight int `json:"preview_height,omitempty" jsonschema:"the preview picture's height in its own pixels"`
	// PreviewFrom says, of a tile some screen holds live, whether the
	// preview answered is what that screen shows now (toolset.fresh).
	PreviewFrom string `json:"preview_from,omitempty" jsonschema:"for a tile live on a screen: whether the preview is a capture of what it shows now, or the stored one and why"`
	Bytes       *Bytes `json:"bytes,omitempty" jsonschema:"the range of the file's bytes asked with bytes"`
}

// Bytes is a range of a file's bytes as its source serves them.
type Bytes struct {
	Offset    int64  `json:"offset" jsonschema:"the first byte answered"`
	Length    int64  `json:"length" jsonschema:"how many bytes are answered"`
	Size      int64  `json:"size" jsonschema:"the file's whole size"`
	MediaType string `json:"media_type,omitempty"`
	Base64    string `json:"base64,omitempty" jsonschema:"the bytes in standard base64, when they are not UTF-8"`
	Text      string `json:"text,omitempty" jsonschema:"the bytes as text, when they are UTF-8"`
}

// FindOut answers find. Skipped names every namespace that did not answer,
// so a short list never passes for a whole one.
type FindOut struct {
	Hits    []Hit  `json:"hits"`
	Skipped []Skip `json:"skipped,omitempty"`
}

// Hit is one match and the doors it sits inside, outermost first.
type Hit struct {
	Tile    Tile    `json:"tile"`
	Inside  []Crumb `json:"inside,omitempty"`
	Snippet string  `json:"snippet,omitempty"`
}

// Crumb is one door on a hit's path.
type Crumb struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// Skip is a namespace a find went without, and why.
type Skip struct {
	Namespace string `json:"namespace"`
	Reason    string `json:"reason"`
}

// TileRead is one read_tiles answer.
type TileRead struct {
	Verdict string `json:"verdict" jsonschema:"ok, or why this id could not be read"`
	TileOut
}

// ReadTilesOut answers read_tiles, one answer per id in the order named.
type ReadTilesOut struct {
	Tiles []TileRead `json:"tiles"`
}

// Verdict is one write item's answer.
type Verdict struct {
	Verdict  string `json:"verdict" jsonschema:"ok, or the refusal: its kind (conflict:, disabled:, dead link:, ...) then the reason"`
	Tile     *Tile  `json:"tile,omitempty" jsonschema:"the row as the write left it"`
	Deleted  string `json:"deleted,omitempty" jsonschema:"the tile a delete moved to the trash, or with destroy destroyed"`
	TmuxLeft string `json:"tmux_left,omitempty" jsonschema:"why a shell's tmux the delete should have ended is still running"`
}

// WriteOut answers every bulk write: one verdict per item, in order.
type WriteOut struct {
	Items []Verdict `json:"items"`
}

// verdictOf is an item's verdict: ok, or the refusal's text.
func verdictOf(err error) string {
	if err != nil {
		return err.Error()
	}
	return "ok"
}

// tileOf is t as the API answers it. With the handshake roster, a link whose
// first hop this node does not declare reads dead, the verdict the client
// draws (deadlink.DeadTile); a deeper break is the far node's to answer when
// the link is read.
func tileOf(t *pb.Tile, roster []*pb.SourceInfo, node string) Tile {
	out := Tile{ID: t.GetId(), Kind: t.GetKind(), Name: t.GetAltText(), Grid: t.GetGridId(),
		X: t.GetX(), Y: t.GetY(), W: t.GetW(), H: t.GetH(), Version: t.GetVersion(),
		Link: deadlink.TargetID(t), ReadOnly: t.GetReadOnly()}
	if rpc.IsDoorKind(t.GetKind()) && !t.GetLink() {
		out.ChildGrid = t.GetChildGridId()
	}
	out.Named, out.ContentZoom, out.Frozen, out.Preview = t.GetNamed(), t.GetContentZoom(), t.GetUrlFrozen(), t.GetPreviewBlobId() != 0
	out.Presentation, out.Page, out.Stamp, out.Gone = t.GetTextPresentation(), t.GetServesPage(), t.GetContentStamp(), t.GetGone()
	if f, ok := rpc.ViewOf(t.GetViewCx(), t.GetViewCy(), t.GetViewZoom()).Framing(); ok && rpc.IsDoorKind(t.GetKind()) {
		out.Framing = &View{X: f.Cx(), Y: f.Cy(), Zoom: f.Zoom()}
	}
	if rpc.TextDocument(t) {
		out.Text = &Text{X: t.GetTextX(), Y: t.GetTextY(), Mode: t.GetTextMode()}
	}
	out.Dead = roster != nil && deadlink.DeadTile(t, roster, node, nil)
	return out
}

func gridOf(g *pb.Grid) Grid {
	path, _ := rpc.FilePath(g.GetId())
	return Grid{ID: g.GetId(), Writable: g.GetWritable(), AcceptsTiles: g.GetAcceptsTiles(), Source: path,
		Selection: append([]string{}, g.GetSelection()...)}
}

// refusal is a router answer as a tool error: its words over the router's
// status, which status.FromError still reads.
func refusal(err error) error { return worded{refusalWords(err), err} }

type worded struct{ words, router error }

func (w worded) Error() string { return w.words.Error() }
func (w worded) Unwrap() error { return w.router }

// refusalWords is what kind of no err is, one of the verdicts the client
// tells apart (clientsync.Of), then the router's own reason.
func refusalWords(err error) error {
	st := status.Convert(err)
	why := st.Message()
	switch {
	case gwerr.IsSourceDisabled(err):
		return errors.New("disabled: " + why)
	case gwerr.IsDeadLink(err):
		return errors.New("dead link: " + why)
	case gwerr.IsConflict(err):
		return errors.New("conflict: " + why + " (read it again)")
	case gwerr.IsTransport(err):
		return errors.New("unreachable: " + why)
	case st.Code() == gcodes.InvalidArgument:
		return errors.New("refused: " + why)
	case st.Code() == gcodes.NotFound:
		return errors.New("not found: " + why)
	case st.Code() == gcodes.Unimplemented:
		return errors.New("not supported here: " + why)
	}
	return errors.New(st.Code().String() + ": " + why)
}
