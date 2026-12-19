// Package mcpapi is the MCP API's tool set: each tool a translation of one
// gesture into the router calls the client makes for it, every write reading
// first and claiming what it read, and every refusal the router answers
// handed back as a tool error with its reason. It decides nothing the router
// does not; docs/mcp.md is the contract.
package mcpapi

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/protobuf/proto"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/gwerr"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/contentrow"
	"github.com/josephburnett/gridwell/client/fileinfo"
	"github.com/josephburnett/gridwell/client/menu"
	"github.com/josephburnett/gridwell/client/urlnorm"
	"github.com/josephburnett/gridwell/internal/local/store"
	"github.com/josephburnett/gridwell/internal/namespace"
)

// Path is where the web API serves the MCP API.
const Path = "/mcp"

const instructions = `Gridwell is a personal space of tiles on infinite grids. Every id is a
qualified address ("<node>/12", "<node>/<connection>/<far-node>/7"); name it
back exactly as a tool answered it. Every write takes a list of items and
answers a verdict per item, in order: "ok", or the refusal. Each item claims
what you read: pass the version read_tiles or read_grid gave you and a write
made since is refused as a conflict, or omit it to claim the row as it stands
now; select claims nothing. delete moves a tile to the trash, and only a
delete that says destroy, of a tile already there, destroys it. Shells are not reachable here. When the user says "here", they
mean the grid of the focused pane, or the workspace tile they are in, on their
screen: sessions lists the screens showing this node, and marks yours, the
one showing the shell you run in. "These" is that grid's selection, from
read_grid. A screen on another node is not listed, so the workspaces used
lately come from find with kind workspace and content_changed {}.

Templates. ` + templates + `

Gridwell references. ` + references + `

Screens. ` + screensDoc

// readTilesDoc is read_tiles' description, which docs/mcp.md says word for
// word.
const readTilesDoc = `Read tiles by id, one answer per id in order: its whole row (placement, version, a door's framing, a text's scroll and mode, the content zoom, the freeze, whether it is a link, dead, read-only and why) and what its kind holds: a text's body (with body_version, the claim write_text takes), a url's address, the tmux a shell names, the grid a door holds, or a workspace tile's whole layout tree, in the shape a write of it takes. A link answers its target's content, or dead. info adds a file's information, preview each tile's preview picture as an image after the answer, labelled with its id, and bytes a range of a file's bytes, at most 65536 at a time. An id that cannot be read, or has none of what was asked, is that answer's refusal, not the call's.`

// createDoc is create's description, which docs/mcp.md says word for word.
const createDoc = `Creates text, url, door and workspace tiles, files and directories, as the + menu makes them, a list of items applied in order, a verdict per item: each a w×h tile in grid, 1×1 unless w and h say, at the cell named in at, or at the first free cell or at or below the cell named in near; the node refuses a tile over another or a size it does not allow, and at with near. A text is born with its body, its name the body's first line; a url needs its address, http or https, a bare host taken as https; a door holds a new grid of its own, its child_grid; a workspace tile has no panes until it is first entered. A url, door or workspace tile given a name has it typed; with none a url follows its page title. On a directory's grid each is a Gridwell tile over it, nothing on disk. A file or a directory, 1×1 with its name, is made on a directory's disk as the + menu's file and directory make it, the file empty: refused on a grid that is not a directory's, on a directory that cannot be written and where the name is taken. A shell is refused.`

// templates is the section docs/mcp.md says word for word under "Templates".
const templates = `The + menu's templates are the tiles of home's templates grid, an
ordinary home grid no gesture navigates to. read_grid with the id templates
reads it, and its answer names the grid's id: copy onto it makes a template,
and move, copy and delete take a template like any tile.
The grid is the menu's strip: five columns of one-cell tiles, slot 0 at x 4,
y 0, the bottom row filling leftwards to x 0 and then the row above, y -1. A
tile lands there one cell whatever its shape, at the cell at or near names,
else at the lowest empty slot; a cell off the five columns or below row 0
is refused, and so is a resize there.`

// references is the section docs/mcp.md says word for word under "Gridwell
// references".
const references = `A Gridwell reference is a URL naming a tile or a grid, such as
https://<host>/<node>/3/12 or https://<host>/?w=<node>%2F40: the address the
app shows for that place, and what a drop onto a shell pastes. To read one
here, turn its path into an id. With w= the id is its value, decoded, a workspace
tile. Otherwise the segments up to and including the first that is all
digits or starts with ~ name the anchor grid, and every segment after it is
a tile, qualified as <the anchor without its last segment>/<segment>; a path
that starts with such a segment has the home grid as its anchor and the
node's id as that qualifier. The last tile is the one named, and with no
tile the anchor grid is. Read a grid with read_grid and a tile with
read_tiles; a door names its grid as child_grid. Anything else reads it with
curl -H 'Authorization: Bearer <the web password>' <url>: a text answers its
body, a url its address, a page its bytes, a door or a grid read_grid's
JSON, and any other tile read_tiles' JSON. With no password it answers 401
and a line naming this API, preferred, then the bearer. A browser opening it shows the
place, or with no password the login page.`

// New is the MCP server over rt, the node's router, which every tool calls as
// the web API does. node is the node's own id, the frame dead links are
// judged in, and screens is what the node knows of the clients showing it.
func New(rt namespace.Namespace, node, version string, screens Screens) *mcp.Server {
	d := &toolset{rt: explicit{rt}, node: node, screens: screens}
	s := mcp.NewServer(&mcp.Implementation{Name: "gridwell", Version: version},
		&mcp.ServerOptions{Instructions: instructions})
	mcp.AddTool(s, &mcp.Tool{Name: "sessions", Description: "Every screen showing this node, the most recently changed first: its id, label, when its view last changed, when it went away (a phone's browser in the background), the workspace tiles it is inside, outermost first, and each pane's place, the grid it shows, the content tile it is inside and whether it has focus. The screen showing the shell this agent runs in is marked yours. An empty list is no screen."}, d.sessions)
	mcp.AddTool(s, &mcp.Tool{Name: "read_grid", Description: "Read a grid: its selection, the tiles the user has in hand, and its rows, each the whole row read_tiles answers: id, kind, name, placement, version, whether it is a link and dead, its framing, scroll, content zoom and freeze. No id reads the node's home grid, and the id templates its templates grid, the + menu's templates."}, d.readGrid)
	mcp.AddTool(s, &mcp.Tool{Name: "read_tiles", Description: readTilesDoc}, d.readTiles)
	mcp.AddTool(s, &mcp.Tool{Name: "find", Description: "Find tiles by name, body or address, everywhere or within one namespace; each hit carries the doors it sits inside. Filters narrow it and combine: grid (with recurse, the grids inside its doors too), created, modified (any write: a move, a framing, content) and content_changed, each a {from, to} range of RFC 3339 times, either end left open,, selected (only tiles in their grid's selection) and kind (text, url, shell, door or workspace). With a filter the query may be empty: it then lists what passes, newest first, by the time filtered on, else when made; kind workspace with content_changed {} lists the workspaces by when their layout last changed."}, d.find)
	mcp.AddTool(s, &mcp.Tool{Name: "write_text", Description: "Write text tiles, a list of items applied in order, a verdict per item. An item with id replaces that text tile's whole body (through a link, its target's), claiming the version you read or, with none, the one on disk now. An item with grid and no id creates a 1x1 text tile there, its name the body's first line, at the first free cell or at or below the cell named in near."}, d.writeText)
	mcp.AddTool(s, &mcp.Tool{Name: "create", Description: createDoc}, d.create)
	mcp.AddTool(s, &mcp.Tool{Name: "rename", Description: "Rename url, shell, door or workspace tiles, a list of items applied in order, a verdict per item. A text tile's name is its first line, so write_text renames it. Renaming a link renames its target, claiming the target's version."}, d.rename)
	mcp.AddTool(s, &mcp.Tool{Name: "move", Description: "Move or resize tiles, within a grid or to another grid of the same node (a Gridwell tile between home and a directory, a file to another directory), a list of items applied in order, a verdict per item; each claims the placement its tile has now."}, d.move)
	mcp.AddTool(s, &mcp.Tool{Name: "copy", Description: "Copy tiles into a grid (the tile's own when none is named), at the cell named or beside the tile, a list of items applied in order, a verdict per item. link false is a deep copy, but a directory's door, or a file copied onto a Gridwell grid, lands as a link, and a file into a directory of its node copies on disk; link true is a link: a dashed tile showing the same content, in this namespace or across one."}, d.copy)
	mcp.AddTool(s, &mcp.Tool{Name: "delete", Description: "Delete tiles, a list of items applied in order, a verdict per item: each moves to the trash, claiming the version and placement it has now (or the version you read). Deleting a link unlinks. A tile already in the trash is refused unless the item says destroy, which destroys it for good, a door with its grid and everything on it; destroy outside the trash is refused. A file or a directory goes to the OS trash, and destroy is refused for it."}, d.delete)
	mcp.AddTool(s, &mcp.Tool{Name: "select", Description: "Clear, add tiles to and take tiles out of a grid's selection, the tiles the user has in hand; clear with recurse also clears every grid inside its doors, and clear with all (no grid) clears every selection the node and its far nodes hold. It claims nothing: the user's own selects meanwhile stand, and the last select of a tile wins. Every pane showing the grid shows it, inside a workspace tile too."}, d.selectTiles)
	addSessionTools(s, d)
	return s
}

// explicit is the router as every tool calls it: a delete through it says
// whether it destroys, so no tool destroys a tile by deleting it twice.
type explicit struct{ namespace.Namespace }

func (e explicit) DeleteTile(ctx context.Context, req *pb.DeleteTileRequest) (*pb.DeleteTileResponse, error) {
	if req.Destroy == nil {
		req = proto.CloneOf(req)
		req.Destroy = proto.Bool(false)
	}
	return e.Namespace.DeleteTile(ctx, req)
}

type toolset struct {
	rt      namespace.Namespace
	node    string
	screens Screens
}

// Reader answers read_grid and read_tiles outside a tool call, so the JSON
// a reference's content GET answers is the tools' own.
type Reader struct{ d *toolset }

// NewReader reads through rt, judging dead links in node's frame.
func NewReader(rt namespace.Namespace, node string) Reader {
	return Reader{&toolset{rt: rt, node: node}}
}

// Grid is read_grid's answer for id, the home grid when id is empty.
func (r Reader) Grid(ctx context.Context, id string) (GridOut, error) { return r.d.grid(ctx, id) }

// Tile is one read_tiles answer.
func (r Reader) Tile(ctx context.Context, id string) (TileOut, error) { return r.d.readTile(ctx, id) }

// Cell is a grid cell.
type Cell struct {
	X int64 `json:"x"`
	Y int64 `json:"y"`
}

func (c *Cell) near() *[2]int64 {
	if c == nil {
		return nil
	}
	return &[2]int64{c.X, c.Y}
}

type gridIn struct {
	ID string `json:"id,omitempty" jsonschema:"the grid's id; empty is the node's home grid, templates its templates grid"`
}

func (d *toolset) readGrid(ctx context.Context, _ *mcp.CallToolRequest, in gridIn) (*mcp.CallToolResult, GridOut, error) {
	out, err := d.grid(ctx, in.ID)
	return nil, out, err
}

// grid is read_grid's answer for id, the home grid when id is empty.
func (d *toolset) grid(ctx context.Context, id string) (GridOut, error) {
	hs, err := d.rt.Handshake(ctx, &pb.HandshakeRequest{})
	if err != nil {
		return GridOut{}, refusal(err)
	}
	if id == "templates" { // see templates
		id = hs.GetTemplatesGridId()
	}
	g, err := d.rt.GetGrid(ctx, &pb.GetGridRequest{GridId: cmp.Or(id, hs.GetHomeGridId())})
	if err != nil {
		return GridOut{}, refusal(err)
	}
	out := GridOut{Grid: gridOf(g.GetGrid()), Tiles: []Tile{}}
	for _, t := range g.GetTiles() {
		out.Tiles = append(out.Tiles, tileOf(d.shown(ctx, t), hs.GetSources(), d.node))
	}
	return out, nil
}

// shown is t as a screen draws it (contentrow.Shown): a link from its
// target's row, read by id, and from its own label, the last name its target
// had, when the target does not answer.
func (d *toolset) shown(ctx context.Context, t *pb.Tile) *pb.Tile {
	if !rpc.LeafLink(t) {
		return t
	}
	r, err := d.rt.GetTile(ctx, &pb.GetTileRequest{TileId: t.LinkTargetId})
	if err != nil {
		return t
	}
	return contentrow.Shown(t, r.GetTile())
}

type readTilesIn struct {
	IDs     []string   `json:"ids" jsonschema:"the tiles to read"`
	Info    bool       `json:"info,omitempty" jsonschema:"also each file's information: what the disk says of it, as the i button shows it"`
	Preview bool       `json:"preview,omitempty" jsonschema:"also each tile's preview picture, as an image after the answer"`
	Bytes   *ByteRange `json:"bytes,omitempty" jsonschema:"also a range of each file's bytes, at most 65536"`
}

// ByteRange is a range of a file's bytes: offset below 0 is the last -offset
// bytes, and length 0 is as many as the bound allows.
type ByteRange struct {
	Offset int64 `json:"offset,omitempty" jsonschema:"the first byte; below 0, the last -offset bytes"`
	Length int64 `json:"length,omitempty" jsonschema:"how many bytes, at most 65536; 0 is 65536"`
}

// maxBytes bounds a bytes read to one page of the hex view, so no answer
// carries a file whole.
const maxBytes = fileinfo.PageBytes

func (d *toolset) readTiles(ctx context.Context, _ *mcp.CallToolRequest, in readTilesIn) (*mcp.CallToolResult, ReadTilesOut, error) {
	if len(in.IDs) == 0 {
		return nil, ReadTilesOut{}, errNoItems
	}
	if r := in.Bytes; r != nil && (r.Length < 0 || r.Length > maxBytes || r.Offset < -maxBytes) {
		return nil, ReadTilesOut{}, fmt.Errorf("refused: bytes reads at most %d bytes at a time, and length is not below 0", maxBytes)
	}
	out := ReadTilesOut{Tiles: make([]TileRead, 0, len(in.IDs))}
	var images []mcp.Content
	for _, id := range in.IDs {
		r, err := d.readTile(ctx, id)
		if err == nil {
			err = d.readExtras(ctx, id, in, &r, &images)
		}
		out.Tiles = append(out.Tiles, TileRead{Verdict: verdictOf(err), TileOut: r})
	}
	if len(images) == 0 {
		return nil, out, nil
	}
	answer, err := json.Marshal(out)
	if err != nil {
		return nil, ReadTilesOut{}, err
	}
	return &mcp.CallToolResult{Content: append([]mcp.Content{&mcp.TextContent{Text: string(answer)}}, images...)}, out, nil
}

// readExtras reads what in asks of id beside its row and content: the file
// information (ReadContent info), the preview (GetTilePreview), each image
// labelled by the id it shows, and a range of the bytes (ServeContent). A
// link answers its target's, as its content.
func (d *toolset) readExtras(ctx context.Context, id string, in readTilesIn, out *TileOut, images *[]mcp.Content) error {
	if in.Info {
		err := d.rt.ReadContent(ctx, &pb.ReadContentRequest{TileId: id, Info: true}, func(c *pb.ContentChunk) error {
			out.Info = cmp.Or(out.Info, c.GetFileInfo())
			return nil
		})
		if err != nil {
			return refusal(err)
		}
		if out.Info == nil {
			return errors.New("refused: only a file has file information")
		}
	}
	if in.Preview {
		p, err := d.rt.GetTilePreview(ctx, &pb.GetTilePreviewRequest{TileId: id})
		if err != nil {
			return refusal(err)
		}
		if out.PreviewBytes = len(p.GetJpeg()); out.PreviewBytes > 0 {
			*images = append(*images, &mcp.TextContent{Text: "preview of " + id}, &mcp.ImageContent{Data: p.GetJpeg(), MIMEType: "image/jpeg"})
		}
	}
	if r := in.Bytes; r != nil {
		b, sized, data := &Bytes{Offset: r.Offset}, false, []byte(nil)
		err := d.rt.ServeContent(ctx, &pb.ServeContentRequest{TileId: id, Offset: r.Offset, Length: cmp.Or(r.Length, maxBytes)}, func(c *pb.ServeContentChunk) error {
			if c.MediaType != "" {
				b.MediaType = c.MediaType
			}
			if c.Size != nil {
				b.Size, sized = c.GetSize(), true
			}
			data = append(data, c.GetData()...)
			return nil
		})
		if err != nil {
			return refusal(err)
		}
		if !sized { // the source answered the whole page
			b.Size = int64(len(data))
			from := r.Offset
			if from < 0 {
				from = max(b.Size+from, 0)
			}
			from = min(from, b.Size)
			data = data[from:min(from+cmp.Or(r.Length, maxBytes), b.Size)]
		}
		if b.Offset < 0 {
			b.Offset = max(b.Size-int64(len(data)), 0)
		}
		b.Length = int64(len(data))
		if utf8.Valid(data) {
			b.Text = string(data)
		} else {
			b.Base64 = base64.StdEncoding.EncodeToString(data)
		}
		out.Bytes = b
	}
	return nil
}

// readTile is one read_tiles answer.
func (d *toolset) readTile(ctx context.Context, id string) (TileOut, error) {
	row, err := d.tile(ctx, id)
	if err != nil {
		return TileOut{}, err
	}
	out := TileOut{Tile: tileOf(row, nil, d.node)}
	content := row
	if rpc.LeafLink(row) {
		// A link shows its target's content, and a target that is gone is
		// the link's dead state, not a failed read.
		tr, err := d.rt.GetTile(ctx, &pb.GetTileRequest{TileId: rpc.ContentID(row)})
		if err != nil {
			if gwerr.IsDeadLink(err) {
				out.Tile.Dead = true
				return out, nil
			}
			return TileOut{}, refusal(err)
		}
		content = tr.GetTile()
		out.Tile = tileOf(contentrow.Shown(row, content), nil, d.node)
	}
	switch k := rpc.KindOf(content.GetKind()); {
	case k.Content == rpc.ContentBody:
		body, basis, err := d.readBody(ctx, row.GetId())
		if err != nil {
			return TileOut{}, refusal(err)
		}
		out.Body, out.BodyVersion, out.BodyStamp = &body, &basis.Version, basis.Stamp
	case k.Content == rpc.ContentAddress:
		out.URL = content.GetUrlString()
	case k.Tmux:
		out.ShellTmux = rpc.ShellTmux(content)
	case k.Content == rpc.ContentLayout:
		data, basis, err := d.readBody(ctx, content.GetId())
		if err != nil {
			return TileOut{}, refusal(err)
		}
		if out.Layout, err = layoutOf(content.GetId(), []byte(data), basis.Version); err != nil {
			return TileOut{}, err
		}
	}
	return out, nil
}

type findIn struct {
	Query          string `json:"query,omitempty" jsonschema:"free text matched against names, bodies and addresses, or id:<tile-id>; may be empty when a filter is given"`
	Scope          string `json:"scope,omitempty" jsonschema:"a namespace or id to find within; empty finds everything this node reaches"`
	Limit          int32  `json:"limit,omitempty" jsonschema:"the most hits each namespace answers; 0 is its default"`
	Grid           string `json:"grid,omitempty" jsonschema:"keep only the tiles on this grid"`
	Recurse        bool   `json:"recurse,omitempty" jsonschema:"with grid, also the tiles on the grids inside its doors, to any depth; a link door is not followed"`
	Created        *Span  `json:"created,omitempty" jsonschema:"keep only the tiles made in this range"`
	Modified       *Span  `json:"modified,omitempty" jsonschema:"keep only the tiles last written by anything (a move, a framing, content) in this range"`
	ContentChanged *Span  `json:"content_changed,omitempty" jsonschema:"keep only the tiles whose content (a body, an address, a name) last changed in this range"`
	Selected       bool   `json:"selected,omitempty" jsonschema:"keep only the tiles in their grid's selection"`
	Kind           string `json:"kind,omitempty" jsonschema:"keep only the tiles of this kind: text, url, shell, door or workspace"`
}

// Span is a time range, each end an RFC 3339 time; an empty end is open.
type Span struct {
	From string `json:"from,omitempty" jsonschema:"the earliest time, RFC 3339, such as 2026-10-17T09:00:00Z; empty is open"`
	To   string `json:"to,omitempty" jsonschema:"the latest time, RFC 3339, inclusive; empty is open"`
}

// rangeOf is s as the wire's unix-second range.
func (s *Span) rangeOf(name string) (*pb.TimeRange, error) {
	if s == nil {
		return nil, nil
	}
	var r pb.TimeRange
	for _, end := range []struct {
		name, at string
		to       *int64
	}{{"from", s.From, &r.From}, {"to", s.To, &r.To}} {
		if end.at == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, end.at)
		if err != nil {
			return nil, fmt.Errorf("refused: %s.%s %q is not an RFC 3339 time such as 2026-10-17T09:00:00Z", name, end.name, end.at)
		}
		*end.to = t.Unix()
	}
	return &r, nil
}

func (d *toolset) find(ctx context.Context, _ *mcp.CallToolRequest, in findIn) (*mcp.CallToolResult, FindOut, error) {
	req := &pb.FindRequest{Query: in.Query, Scope: in.Scope, Limit: in.Limit,
		GridId: in.Grid, Recurse: in.Recurse, Selected: in.Selected, Kind: in.Kind}
	var err error
	if req.Created, err = in.Created.rangeOf("created"); err != nil {
		return nil, FindOut{}, err
	}
	if req.Modified, err = in.Modified.rangeOf("modified"); err != nil {
		return nil, FindOut{}, err
	}
	if req.ContentChanged, err = in.ContentChanged.rangeOf("content_changed"); err != nil {
		return nil, FindOut{}, err
	}
	resp, err := d.rt.Find(ctx, req)
	if err != nil {
		return nil, FindOut{}, refusal(err)
	}
	out := FindOut{Hits: []Hit{}}
	for _, r := range resp.GetResults() {
		h := Hit{Tile: tileOf(d.shown(ctx, r.GetTile()), nil, d.node), Snippet: r.GetSnippet()}
		for _, p := range r.GetPath() {
			h.Inside = append(h.Inside, Crumb{ID: p.GetId(), Name: p.GetAltText()})
		}
		out.Hits = append(out.Hits, h)
	}
	for _, s := range resp.GetSkipped() {
		out.Skipped = append(out.Skipped, Skip{Namespace: s.GetNamespace(), Reason: s.GetReason()})
	}
	return nil, out, nil
}

// errNoItems refuses a call that names nothing to do.
var errNoItems = errors.New("refused: the list is empty; name at least one")

// each applies do to every item in order, one verdict per item: a refused
// item is its verdict and stops nothing after it.
func each[T any](items []T, do func(T) (Verdict, error)) (*mcp.CallToolResult, WriteOut, error) {
	if len(items) == 0 {
		return nil, WriteOut{}, errNoItems
	}
	out := WriteOut{Items: make([]Verdict, 0, len(items))}
	for _, it := range items {
		v, err := do(it)
		if err != nil {
			v = Verdict{}
		}
		v.Verdict = verdictOf(err)
		out.Items = append(out.Items, v)
	}
	return nil, out, nil
}

type writeTextItem struct {
	ID      string `json:"id,omitempty" jsonschema:"the text tile to replace the body of, or a link to one; empty creates a tile in grid"`
	Grid    string `json:"grid,omitempty" jsonschema:"with no id, the grid to create the tile in"`
	Body    string `json:"body" jsonschema:"the whole body, markdown; its first line is the tile's name"`
	Version *int64 `json:"version,omitempty" jsonschema:"with id, the body_version read_tiles gave; omitted claims the version on disk now"`
	Stamp   string `json:"stamp,omitempty" jsonschema:"with id, for a file's text, the body_stamp read_tiles gave, in place of a version"`
	Near    *Cell  `json:"near,omitempty" jsonschema:"with no id, a cell to land at, or below it in its column when taken"`
}

type writeTextIn struct {
	Items []writeTextItem `json:"items" jsonschema:"the bodies to write, applied in order"`
}

func (d *toolset) writeText(ctx context.Context, _ *mcp.CallToolRequest, in writeTextIn) (*mcp.CallToolResult, WriteOut, error) {
	return each(in.Items, func(it writeTextItem) (Verdict, error) {
		if it.ID == "" {
			return d.createText(ctx, it)
		}
		if it.Grid != "" || it.Near != nil {
			return Verdict{}, errors.New("refused: an item names either id, to replace a body, or grid and near, to create a tile, not both")
		}
		row, err := d.tile(ctx, it.ID)
		if err != nil {
			return Verdict{}, err
		}
		// A link owns no bytes; the write goes to the content it names, as the
		// editor's does.
		target := rpc.ContentID(row)
		claim := rpc.ContentBasis{Stamp: it.Stamp}
		if it.Version != nil {
			claim.Version = *it.Version
		} else if it.Stamp == "" {
			if _, claim, err = d.readBody(ctx, target); err != nil {
				return Verdict{}, refusal(err)
			}
		}
		return d.landed(d.rt.WriteContent(ctx, chunks(target, claim, []byte(it.Body))))
	})
}

func (d *toolset) createText(ctx context.Context, it writeTextItem) (Verdict, error) {
	if it.Grid == "" {
		return Verdict{}, errors.New("refused: an item names id, to replace a body, or grid, to create a tile")
	}
	if it.Version != nil || it.Stamp != "" {
		return Verdict{}, errors.New("refused: a new tile has nothing to claim; version and stamp go with id")
	}
	return d.createTile(ctx, createItem{Kind: rpc.KindText, Grid: it.Grid, Near: it.Near, Body: it.Body})
}

type createItem struct {
	Kind    string `json:"kind" jsonschema:"what to make, as the + menu makes it: text, url, door, workspace, file or directory"`
	Grid    string `json:"grid" jsonschema:"the grid to create the tile in"`
	Near    *Cell  `json:"near,omitempty" jsonschema:"a cell to land at, or below it in its column when taken"`
	At      *Cell  `json:"at,omitempty" jsonschema:"the exact cell of its top-left corner, refused by the node over a tile"`
	W       int64  `json:"w,omitempty" jsonschema:"its width in cells; 0 is 1"`
	H       int64  `json:"h,omitempty" jsonschema:"its height in cells; 0 is 1"`
	Name    string `json:"name,omitempty" jsonschema:"a url's, door's or workspace tile's typed name, or a file's or directory's name on disk; a text's is its body's first line"`
	Address string `json:"address,omitempty" jsonschema:"a url's address, which it needs: http or https, a bare host taken as https"`
	Body    string `json:"body,omitempty" jsonschema:"a text's body, markdown; its first line is the tile's name"`
}

type createIn struct {
	Items []createItem `json:"items" jsonschema:"the tiles to create, applied in order"`
}

// diskKinds are the + menu's file and directory swatches, each the tile kind
// its menu.DiskCreate is sent with.
var diskKinds = map[string]string{"file": rpc.KindText, "directory": rpc.KindDoor}

// createOnDisk is the create a file or directory swatch sends once its name
// is typed, refused where the swatch's drop is (menu.DropOn), so the disk
// makes it, O_EXCL or mkdir, and refuses a name already there.
func (d *toolset) createOnDisk(ctx context.Context, it createItem, kind string) (Verdict, error) {
	switch {
	case it.Body != "" || it.Address != "":
		return Verdict{}, errors.New("refused: a file or a directory is made empty; write_text writes a file once it is made")
	case it.W > 1 || it.H > 1:
		return Verdict{}, errors.New("refused: a file or a directory is made 1×1, as the + menu makes it")
	case it.At != nil && it.Near != nil:
		return Verdict{}, errors.New("refused: an item names at, the exact cell, or near, a cell to land at or below, not both")
	}
	r := menu.Release{Target: true, Disk: true, SameNode: true, TilesKnown: true, Directory: rpc.IsFilesID(it.Grid)}
	if r.Directory {
		g, err := d.rt.GetGrid(ctx, &pb.GetGridRequest{GridId: it.Grid})
		if err != nil {
			return Verdict{}, refusal(err)
		}
		r.DiskWritable, r.AcceptsTiles = g.GetGrid().GetAcceptsFiles(), g.GetGrid().GetAcceptsTiles()
	}
	if drop, why := menu.DropOn(r); drop != menu.DropCreate {
		return Verdict{}, errors.New("refused: " + why)
	}
	var x, y int64
	var err error
	if it.At != nil {
		x, y = it.At.X, it.At.Y
	} else if x, y, err = d.slot(ctx, it.Grid, it.Near.near(), nil, 1, 1); err != nil {
		return Verdict{}, err
	}
	req, ok := menu.DiskCreate(it.Grid, kind, it.Name, x, y)
	if !ok {
		return Verdict{}, errors.New("refused: a file or a directory needs its name")
	}
	return d.landed(d.rt.CreateTile(ctx, req))
}

func (d *toolset) create(ctx context.Context, _ *mcp.CallToolRequest, in createIn) (*mcp.CallToolResult, WriteOut, error) {
	return each(in.Items, func(it createItem) (Verdict, error) { return d.createTile(ctx, it) })
}

// createTile is the create the + menu's swatch for it.Kind sends, a w×h tile
// at at, or at the first free cell or at or below near; the node judges the
// placement. A new tile claims nothing.
func (d *toolset) createTile(ctx context.Context, it createItem) (Verdict, error) {
	if kind, ok := diskKinds[it.Kind]; ok {
		return d.createOnDisk(ctx, it, kind)
	}
	k := rpc.KindOf(it.Kind)
	switch {
	case k.Tmux:
		return Verdict{}, errors.New("refused: shells are not reachable through the MCP API")
	case k == (rpc.KindCaps{}):
		return Verdict{}, fmt.Errorf("refused: create makes a text, url, door or workspace tile, not %q", it.Kind)
	case it.Grid == "":
		return Verdict{}, errors.New("refused: an item names the grid to create the tile in")
	case it.Address != "" && k.Content != rpc.ContentAddress:
		return Verdict{}, errors.New("refused: only a url holds an address")
	case it.Body != "" && k.Content != rpc.ContentBody:
		return Verdict{}, errors.New("refused: only a text is born with a body")
	case it.Name != "" && !k.TypedName:
		return Verdict{}, errors.New("refused: a text's name is its body's first line")
	case it.At != nil && it.Near != nil:
		return Verdict{}, errors.New("refused: an item names at, the exact cell, or near, a cell to land at or below, not both")
	}
	t := &pb.Tile{Kind: it.Kind, W: cmp.Or(it.W, 1), H: cmp.Or(it.H, 1), AltText: it.Name, Named: it.Name != ""}
	var err error
	if k.Content == rpc.ContentAddress {
		if t.UrlString, err = urlnorm.Normalize(it.Address); err != nil {
			return Verdict{}, errors.New("refused: " + err.Error())
		}
	}
	if it.At != nil {
		t.X, t.Y = it.At.X, it.At.Y
	} else if t.X, t.Y, err = d.slot(ctx, it.Grid, it.Near.near(), nil, t.W, t.H); err != nil {
		return Verdict{}, err
	}
	return d.landed(d.rt.CreateTile(ctx, &pb.CreateTileRequest{GridId: it.Grid, Tile: t, Content: []byte(it.Body)}))
}

type renameItem struct {
	ID      string `json:"id" jsonschema:"the tile"`
	Name    string `json:"name" jsonschema:"the new name"`
	Version *int64 `json:"version,omitempty" jsonschema:"the version you read; omitted claims the version on disk now"`
}

type renameIn struct {
	Items []renameItem `json:"items" jsonschema:"the renames, applied in order"`
}

func (d *toolset) rename(ctx context.Context, _ *mcp.CallToolRequest, in renameIn) (*mcp.CallToolResult, WriteOut, error) {
	return each(in.Items, func(it renameItem) (Verdict, error) {
		version := it.Version
		if version == nil {
			// The claim is the named row's: a link's is its target's (see
			// router.named), which the rename writes.
			row, err := d.tile(ctx, it.ID)
			if err == nil && rpc.NamedID(row) != row.GetId() {
				row, err = d.tile(ctx, rpc.NamedID(row))
			}
			if err != nil {
				return Verdict{}, err
			}
			version = &row.Version
		}
		return d.landed(d.rt.SetTile(ctx, &pb.SetTileRequest{TileId: it.ID, Version: *version, Rename: it.Name}))
	})
}

type moveItem struct {
	ID   string `json:"id" jsonschema:"the tile"`
	X    int64  `json:"x" jsonschema:"the column of its top-left cell"`
	Y    int64  `json:"y" jsonschema:"the row of its top-left cell"`
	W    int64  `json:"w,omitempty" jsonschema:"its width in cells; 0 keeps it"`
	H    int64  `json:"h,omitempty" jsonschema:"its height in cells; 0 keeps it"`
	Grid string `json:"grid,omitempty" jsonschema:"the grid to move it to, in the same namespace; empty keeps its grid"`
}

type moveIn struct {
	Items []moveItem `json:"items" jsonschema:"the moves, applied in order"`
}

func (d *toolset) move(ctx context.Context, _ *mcp.CallToolRequest, in moveIn) (*mcp.CallToolResult, WriteOut, error) {
	return each(in.Items, func(it moveItem) (Verdict, error) {
		row, err := d.tile(ctx, it.ID)
		if err != nil {
			return Verdict{}, err
		}
		return d.landed(d.rt.MoveTile(ctx, &pb.MoveTileRequest{TileId: row.GetId(),
			GridId: cmp.Or(it.Grid, row.GetGridId()), X: it.X, Y: it.Y,
			W: cmp.Or(it.W, row.GetW()), H: cmp.Or(it.H, row.GetH()), Claim: rpc.PlacementOf(row)}))
	})
}

type copyItem struct {
	ID   string `json:"id" jsonschema:"the tile"`
	Grid string `json:"grid,omitempty" jsonschema:"the grid it lands in; empty is the tile's own grid"`
	At   *Cell  `json:"at,omitempty" jsonschema:"a cell to land at, or below it in its column when taken; empty is beside the tile in its own grid, the first free cell of another"`
	Link bool   `json:"link,omitempty" jsonschema:"false makes a deep copy; true makes a link, a dashed tile showing the same content"`
}

type copyIn struct {
	Items []copyItem `json:"items" jsonschema:"the copies, applied in order"`
}

func (d *toolset) copy(ctx context.Context, _ *mcp.CallToolRequest, in copyIn) (*mcp.CallToolResult, WriteOut, error) {
	return each(in.Items, func(it copyItem) (Verdict, error) {
		src, grid, x, y, err := d.landing(ctx, it)
		if err != nil {
			return Verdict{}, err
		}
		if it.Link {
			return d.landed(d.rt.CreateTile(ctx, &pb.CreateTileRequest{GridId: grid, Tile: rpc.LinkOf(src, x, y)}))
		}
		return d.landed(d.rt.CopyTile(ctx, &pb.CopyTileRequest{TileId: src.GetId(), DestGridId: grid, X: x, Y: y}))
	})
}

type deleteItem struct {
	ID      string `json:"id" jsonschema:"the tile"`
	Version *int64 `json:"version,omitempty" jsonschema:"the version you read; omitted claims the version on disk now"`
	Destroy bool   `json:"destroy,omitempty" jsonschema:"destroy a tile in the trash for good, with its grid and everything on it; refused for a tile outside the trash"`
}

type deleteIn struct {
	Items []deleteItem `json:"items" jsonschema:"the tiles to delete, in order"`
}

func (d *toolset) delete(ctx context.Context, _ *mcp.CallToolRequest, in deleteIn) (*mcp.CallToolResult, WriteOut, error) {
	return each(in.Items, func(it deleteItem) (Verdict, error) {
		row, err := d.tile(ctx, it.ID)
		if err != nil {
			return Verdict{}, err
		}
		req := rpc.DeleteOf(row)
		req.Destroy = proto.Bool(it.Destroy)
		if it.Version != nil {
			req.ClaimVersion = *it.Version
		}
		resp, err := d.rt.DeleteTile(ctx, req)
		if err != nil {
			return Verdict{}, refusal(err)
		}
		return Verdict{Deleted: row.GetId(), TmuxLeft: resp.GetTmuxLeft()}, nil
	})
}

type selectIn struct {
	Grid    string   `json:"grid,omitempty" jsonschema:"the grid; none with all"`
	Add     []string `json:"add,omitempty" jsonschema:"tiles of this grid to put in the selection; one not on the grid is ignored"`
	Remove  []string `json:"remove,omitempty" jsonschema:"tiles to take out of the selection"`
	Clear   bool     `json:"clear,omitempty" jsonschema:"empty the grid's selection first, without naming it"`
	Recurse bool     `json:"recurse,omitempty" jsonschema:"with clear, also empty the selection of every grid inside this grid's doors, to any depth, within its namespace"`
	All     bool     `json:"all,omitempty" jsonschema:"with clear and no grid, empty every selection the node holds, and each connected far node's"`
}

func (d *toolset) selectTiles(ctx context.Context, _ *mcp.CallToolRequest, in selectIn) (*mcp.CallToolResult, GridOut, error) {
	if _, err := d.rt.SetSelection(ctx, &pb.SetSelectionRequest{GridId: in.Grid, Add: in.Add, Remove: in.Remove,
		Clear: in.Clear, Recurse: in.Recurse, All: in.All}); err != nil {
		return nil, GridOut{}, refusal(err)
	}
	out, err := d.grid(ctx, in.Grid)
	return nil, out, err
}

// tile is the row a write reads first, the claim's source.
func (d *toolset) tile(ctx context.Context, id string) (*pb.Tile, error) {
	resp, err := d.rt.GetTile(ctx, &pb.GetTileRequest{TileId: id})
	if err != nil {
		return nil, refusal(err)
	}
	return resp.GetTile(), nil
}

// landing is where a copy or link of in.ID lands: the named grid or the
// tile's own, at the named cell or, unnamed, beside the tile in its own grid
// and at the first free cell of another.
func (d *toolset) landing(ctx context.Context, in copyItem) (src *pb.Tile, grid string, x, y int64, err error) {
	if src, err = d.tile(ctx, in.ID); err != nil {
		return nil, "", 0, 0, err
	}
	grid = cmp.Or(in.Grid, src.GetGridId())
	var beside *[2]int64
	if grid == src.GetGridId() {
		beside = &[2]int64{src.GetX() + src.GetW(), src.GetY()}
	}
	x, y, err = d.slot(ctx, grid, in.At.near(), beside, src.GetW(), src.GetH())
	return src, grid, x, y, err
}

// slot reads the grid and asks where a w×h tile lands in it: on the
// templates grid at near itself, which the node refuses off the strip or
// taken, else the lowest empty slot (rpc.TemplateFreeSlot); on any other
// store.FreeSlot at or below near, else beside.
func (d *toolset) slot(ctx context.Context, grid string, near, beside *[2]int64, w, h int64) (x, y int64, err error) {
	hs, err := d.rt.Handshake(ctx, &pb.HandshakeRequest{})
	if err != nil {
		return 0, 0, refusal(err)
	}
	g, err := d.rt.GetGrid(ctx, &pb.GetGridRequest{GridId: grid})
	if err != nil {
		return 0, 0, refusal(err)
	}
	switch {
	case grid == hs.GetTemplatesGridId() && near != nil:
		return near[0], near[1], nil
	case grid == hs.GetTemplatesGridId():
		x, y = rpc.TemplateCell(rpc.TemplateFreeSlot(g.GetTiles()))
		return x, y, nil
	}
	x, y = store.FreeSlot(g.GetTiles(), cmp.Or(near, beside), w, h)
	return x, y, nil
}

// readBody drains a body and the basis it was read under.
func (d *toolset) readBody(ctx context.Context, id string) (string, rpc.ContentBasis, error) {
	var data []byte
	var basis rpc.ContentBasis
	first := true
	err := d.rt.ReadContent(ctx, &pb.ReadContentRequest{TileId: id}, func(c *pb.ContentChunk) error {
		if first {
			basis, first = rpc.ContentBasis{Version: c.GetVersion(), Stamp: c.GetContentStamp()}, false
		}
		data = append(data, c.GetData()...)
		return nil
	})
	return string(data), basis, err
}

// chunks is a WriteContent stream of data claiming claim, cut where the
// client cuts it.
func chunks(id string, claim rpc.ContentBasis, data []byte) func() (*pb.WriteContentRequest, error) {
	pieces, next := rpc.Chunks(data), &pb.WriteContentRequest{TileId: id, Version: claim.Version, ContentStamp: claim.Stamp}
	return func() (*pb.WriteContentRequest, error) {
		if len(pieces) == 0 {
			return nil, io.EOF
		}
		m := next
		m.Data, pieces, next = pieces[0], pieces[1:], &pb.WriteContentRequest{}
		return m, nil
	}
}

// landed is one write's verdict: the row it wrote, or its refusal.
func (d *toolset) landed(resp *pb.TileResponse, err error) (Verdict, error) {
	if err != nil {
		return Verdict{}, refusal(err)
	}
	t := tileOf(resp.GetTile(), nil, d.node)
	return Verdict{Tile: &t}, nil
}
