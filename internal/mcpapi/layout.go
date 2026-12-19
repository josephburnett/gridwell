package mcpapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/panelayout"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/pane"
)

// Layout is a workspace tile's content as the MCP API answers and writes it:
// the whole pane tree, ids spelled as the tile's own, and the version it was
// read at, the claim a write of it makes. Root is a Node, typed any because a
// tree is recursive and a tool's schema cannot be; nil is a tile never
// arranged.
type Layout struct {
	Version int64  `json:"version,omitempty" jsonschema:"the version the layout was read at, the claim write takes"`
	Root    any    `json:"root,omitempty" jsonschema:"the pane tree: a node is {split: {dir: h or v, ratio from 0 to 1, a, b}} or {pane: {id, place, frames, text}}; absent on a workspace tile never arranged"`
	Focus   string `json:"focus,omitempty" jsonschema:"the id of the pane the workspace tile reopens on"`
	Zoomed  string `json:"zoomed,omitempty" jsonschema:"the id of the pane zoomed to the whole window, if one is"`
}

// Node is one node of a layout's tree: a split or a pane.
type Node struct {
	Split *Split    `json:"split,omitempty"`
	Pane  *PaneSpec `json:"pane,omitempty"`
}

// Split divides its rect between a (top or left) and b: dir h stacks them,
// v sets them side by side, and ratio is a's share.
type Split struct {
	Dir   string  `json:"dir"`
	Ratio float64 `json:"ratio"`
	A     Node    `json:"a"`
	B     Node    `json:"b"`
}

// PaneSpec is one pane: its place, as a reference path and frame by frame,
// and a text tile's scroll when the pane is inside one.
type PaneSpec struct {
	ID     string  `json:"id,omitempty"`
	Place  string  `json:"place,omitempty"`
	Frames []Frame `json:"frames,omitempty"`
	Text   *Scroll `json:"text,omitempty"`
}

// Frame is one level of a pane's place, outermost first: the first names its
// grid, each after it the door descended through (its grid named too where
// it crosses into another namespace) or, last, the content tile the pane is
// inside. View is where the pane left that grid; none shows the door's own
// framing.
type Frame struct {
	Grid    string `json:"grid,omitempty"`
	Door    string `json:"door,omitempty"`
	Content bool   `json:"content,omitempty"`
	View    *View  `json:"view,omitempty"`
}

// View is a grid's framing: the centre in its cells and the zoom.
type View struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
}

// Scroll is a text's scroll offset in document pixels.
type Scroll struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// layoutOf decodes the layout of workspace tile tileID with the client's own
// decoder (pane.DecodeLayout), spelling its ids as the tile's are: the blob
// holds them in the owning node's frame.
func layoutOf(tileID string, data []byte, version int64) (*Layout, error) {
	out := &Layout{Version: version}
	if len(data) == 0 {
		return out, nil
	}
	prefix := pane.ChainPrefix(tileID)
	tree, err := pane.DecodeLayout(data, func(id string) string { return prefix + id }, "")
	if err != nil {
		return nil, fmt.Errorf("refused: workspace tile %s's layout could not be read: %v", tileID, err)
	}
	dto, err := panelayout.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("refused: workspace tile %s's layout could not be read: %v", tileID, err)
	}
	// A text scroll's ownership is the blob's (pane.encodeText), so it is
	// read from there.
	texts := map[string]*panelayout.LayoutText{}
	var walk func(n panelayout.LayoutNode)
	walk = func(n panelayout.LayoutNode) {
		if n.Pane != nil {
			texts[n.Pane.ID] = n.Pane.Text
		}
		if n.Split != nil {
			walk(n.Split.A)
			walk(n.Split.B)
		}
	}
	walk(dto.Root)
	root := nodeOf(tree.Root, texts)
	out.Root, out.Focus, out.Zoomed = &root, tree.Focus, tree.Zoomed
	return out, nil
}

func nodeOf(n pane.TreeNode, texts map[string]*panelayout.LayoutText) Node {
	if n.IsLeaf() {
		p := n.Pane
		spec := &PaneSpec{ID: p.ID, Place: placeOf(&p.Stack)}
		for _, f := range p.Frames() {
			fr := Frame{Grid: f.GridID, Door: f.Door, Content: f.Content}
			if v, ok := f.Live(); ok && f.HasView() && !f.Content {
				fr.View = &View{X: v.Cx(), Y: v.Cy(), Zoom: v.Zoom()}
			}
			spec.Frames = append(spec.Frames, fr)
		}
		if t := texts[p.ID]; t != nil {
			spec.Text = &Scroll{X: t.X, Y: t.Y}
		}
		return Node{Pane: spec}
	}
	s := n.Split
	return Node{Split: &Split{Dir: string(s.Dir), Ratio: s.Ratio, A: nodeOf(s.A, texts), B: nodeOf(s.B, texts)}}
}

// placeOf is the reference path of a pane's place as of its innermost
// namespace level, as the app's address bar spells it with no framing.
func placeOf(s *pane.Stack) string {
	anchor, path := s.AnchorPathAt(s.Depth() - 1)
	ids := append([]string(nil), path...)
	if c := s.ContentID(); c != "" {
		ids = append(ids, c)
	}
	return pane.EncodeURL(pane.URLState{Anchor: anchor, TileIDs: ids})
}

// rootNode is l's tree as a Node, whatever decoded it.
func (l Layout) rootNode() (*Node, error) {
	if n, ok := l.Root.(*Node); ok {
		return n, nil
	}
	raw, err := json.Marshal(l.Root)
	if err != nil {
		return nil, err
	}
	var n Node
	if err := json.Unmarshal(raw, &n); err != nil {
		return nil, fmt.Errorf("refused: a layout's root is a split or a pane: %v", err)
	}
	return &n, nil
}

// encodeLayout is l as the blob the client would write for workspace tile
// tileID: the tree built in the client's own layout types, every place read
// through the node, encoded in the owning node's frame (pane.EncodeLayout,
// pane.OwnerFrame) and decoded back (pane.DecodeLayout) to show nothing
// was lost. A pane whose place that node cannot name is refused with its
// reason, where the encoder would write it as home.
func (d *toolset) encodeLayout(ctx context.Context, tileID string, l Layout) ([]byte, error) {
	if l.Root == nil {
		return nil, errors.New("refused: a layout names its root, a split or a pane")
	}
	root, err := l.rootNode()
	if err != nil {
		return nil, err
	}
	b := layoutBuild{d: d, ctx: ctx, taken: map[string]bool{}}
	b.ids(*root)
	dto := panelayout.LayoutV1{V: panelayout.Version, Focus: l.Focus, Zoomed: l.Zoomed}
	if dto.Root, err = b.node(*root); err != nil {
		return nil, err
	}
	for _, named := range []struct{ what, id string }{{"focus", l.Focus}, {"zoomed", l.Zoomed}} {
		if named.id != "" && !b.taken[named.id] {
			return nil, fmt.Errorf("refused: %s names %q, which is no pane of the layout", named.what, named.id)
		}
	}
	asked, err := json.Marshal(dto)
	if err != nil {
		return nil, err
	}
	tree, err := pane.DecodeLayout(asked, nil, "")
	if err != nil {
		return nil, fmt.Errorf("refused: %v", err)
	}
	data, skipped, err := pane.EncodeLayout(tree, pane.OwnerFrame(tileID))
	if err != nil {
		return nil, fmt.Errorf("refused: %v", err)
	}
	if len(skipped) > 0 {
		return nil, b.unnamed(tileID, skipped[0])
	}
	want := nodeOf(tree.Root, b.texts)
	back, err := layoutOf(tileID, data, 0)
	if err != nil {
		return nil, err
	}
	if got := back.Root.(*Node); !sameJSON(*got, want) {
		return nil, b.unnamed(tileID, firstDiffering(*got, want))
	}
	return data, nil
}

// layoutBuild is one layout write's walk: the pane ids it holds, minted
// where the agent named none, and each pane's text scroll.
type layoutBuild struct {
	d     *toolset
	ctx   context.Context
	taken map[string]bool
	texts map[string]*panelayout.LayoutText
	next  int
}

func (b *layoutBuild) ids(n Node) {
	if n.Pane != nil && n.Pane.ID != "" {
		b.taken[n.Pane.ID] = true
	}
	if n.Split != nil {
		b.ids(n.Split.A)
		b.ids(n.Split.B)
	}
}

// mint is the lowest p<N> no pane holds, as the client mints them.
func (b *layoutBuild) mint() string {
	for {
		b.next++
		if id := "p" + strconv.Itoa(b.next); !b.taken[id] {
			b.taken[id] = true
			return id
		}
	}
}

func (b *layoutBuild) node(n Node) (panelayout.LayoutNode, error) {
	switch {
	case (n.Pane == nil) == (n.Split == nil):
		return panelayout.LayoutNode{}, errors.New("refused: a layout node is a split or a pane, one of them")
	case n.Split != nil:
		s := n.Split
		if s.Dir != string(pane.Horizontal) && s.Dir != string(pane.Vertical) {
			return panelayout.LayoutNode{}, fmt.Errorf("refused: a split's dir is h or v, not %q", s.Dir)
		}
		if !(s.Ratio >= 0 && s.Ratio <= 1) {
			return panelayout.LayoutNode{}, fmt.Errorf("refused: a split's ratio is from 0 to 1, not %g", s.Ratio)
		}
		a, err := b.node(s.A)
		if err != nil {
			return panelayout.LayoutNode{}, err
		}
		c, err := b.node(s.B)
		if err != nil {
			return panelayout.LayoutNode{}, err
		}
		return panelayout.LayoutNode{Split: &panelayout.LayoutSplit{Dir: s.Dir, Ratio: s.Ratio, A: a, B: c}}, nil
	}
	p, err := b.pane(*n.Pane)
	return panelayout.LayoutNode{Pane: p}, err
}

// pane is one pane's place, frame by frame, each read through the node.
func (b *layoutBuild) pane(spec PaneSpec) (*panelayout.LayoutPane, error) {
	id := spec.ID
	if id == "" {
		id = b.mint()
	}
	refuse := func(why string, args ...any) error {
		return fmt.Errorf("refused: pane %s: %s", id, fmt.Sprintf(why, args...))
	}
	frames := spec.Frames
	if spec.Place != "" {
		placed, err := b.placeFrames(spec.Place)
		if err != nil {
			return nil, within("pane "+id, err)
		}
		if len(frames) == 0 {
			frames = placed
		} else if s1, s2 := stackOf(frames), stackOf(placed); placeOf(&s1) != placeOf(&s2) {
			return nil, refuse("its place %s is not where its frames lead, %s", placeOf(&s2), placeOf(&s1))
		}
	}
	if len(frames) == 0 {
		return nil, refuse("it names no place: a reference path or its frames")
	}
	lp := &panelayout.LayoutPane{ID: id}
	views := make([]*panelayout.LayoutView, len(frames))
	viewed := false
	var grid string
	var top *pb.Tile
	for i, f := range frames {
		switch {
		case i == 0 && (f.Grid == "" || f.Door != "" || f.Content):
			return nil, refuse("its first frame names a grid and nothing else")
		case i == 0:
			if _, err := b.d.rt.GetGrid(b.ctx, &pb.GetGridRequest{GridId: f.Grid}); err != nil {
				return nil, within("pane "+id+": grid "+f.Grid, refusal(err))
			}
			grid = f.Grid
		case f.Door == "":
			return nil, refuse("frame %d names no door", i)
		default:
			t, err := b.d.tile(b.ctx, f.Door)
			if err != nil {
				return nil, within("pane "+id+": "+f.Door, err)
			}
			if t.GetGridId() != grid {
				return nil, refuse("%s is not on grid %s, where frame %d is", f.Door, grid, i-1)
			}
			switch {
			case f.Content && (i != len(frames)-1 || !rpc.IsContentDescentKind(t.GetKind()) || f.Grid != ""):
				return nil, refuse("a content frame is the last, of a text, url or shell, and names no grid; %s is a %s", f.Door, t.GetKind())
			case !f.Content && !rpc.IsDoorKind(t.GetKind()):
				return nil, refuse("%s is a %s tile, and a frame that is no content frame descends through a door", f.Door, t.GetKind())
			case !f.Content && f.Grid != "" && f.Grid != t.GetChildGridId():
				return nil, refuse("frame %d names grid %s, and its door %s opens %s", i, f.Grid, f.Door, t.GetChildGridId())
			}
			grid, top = t.GetChildGridId(), t
		}
		if v := f.View; v != nil {
			if f.Content {
				return nil, refuse("a content frame has no view: its scroll is text")
			}
			if _, err := rpc.NewFraming(v.X, v.Y, v.Zoom); err != nil {
				return nil, refuse("frame %d's view: %v", i, err)
			}
			views[i], viewed = &panelayout.LayoutView{Cx: v.X, Cy: v.Y, Zoom: v.Zoom}, true
		}
		lp.Place = append(lp.Place, panelayout.LayoutFrame{GridID: f.Grid, Door: f.Door, Content: f.Content})
	}
	if viewed {
		lp.Views = views
	}
	if spec.Text != nil {
		if last := frames[len(frames)-1]; !last.Content || !rpc.TextDocument(top) {
			return nil, refuse("a text scroll is a pane's inside a text tile")
		}
		lp.Text = &panelayout.LayoutText{X: spec.Text.X, Y: spec.Text.Y}
	}
	if b.texts == nil {
		b.texts = map[string]*panelayout.LayoutText{}
	}
	b.texts[id] = lp.Text
	return lp, nil
}

// placeFrames is the frames a reference path names (pane.DecodeURL): its
// anchor, home's root grid when it names none, each tile after it a door, and
// the last a content frame when it is a content tile; a view in its query is
// the top grid frame's.
func (b *layoutBuild) placeFrames(place string) ([]Frame, error) {
	if u, err := url.Parse(place); err == nil && u.Scheme != "" {
		place = u.RequestURI()
	}
	st, err := pane.DecodeURL(place)
	switch {
	case err != nil:
		return nil, fmt.Errorf("its place %q is no reference path: %v", place, err)
	case st.Workspace != "":
		return nil, errors.New("refused: its place is a grid or a content tile, never a workspace tile")
	}
	anchor := st.Anchor
	if anchor == "" {
		hs, err := b.d.rt.Handshake(b.ctx, &pb.HandshakeRequest{})
		if err != nil {
			return nil, refusal(err)
		}
		anchor = hs.GetHomeGridId()
	}
	frames := []Frame{{Grid: anchor}}
	for i, seg := range st.TileIDs {
		id := rpc.QualifyID(rpc.NamespaceOf(anchor), seg)
		f := Frame{Door: id}
		if i == len(st.TileIDs)-1 {
			t, err := b.d.tile(b.ctx, id)
			if err != nil {
				return nil, err
			}
			f.Content = rpc.IsContentDescentKind(t.GetKind())
		}
		frames = append(frames, f)
	}
	if top := &frames[len(frames)-1]; !top.Content && (st.X != 0 || st.Y != 0 || st.HasZoom) {
		top.View = &View{X: st.X, Y: st.Y, Zoom: cmp.Or(st.Zoom, pane.URLDefaultZoom)}
	}
	return frames, nil
}

// within is err, a verdict leading with its kind, said of where.
func within(where string, err error) error {
	kind, why, _ := strings.Cut(err.Error(), ": ")
	return worded{fmt.Errorf("%s: %s: %s", kind, where, why), errors.Unwrap(err)}
}

// unnamed is the refusal of pane paneID, whose place the node owning
// workspace tile tileID cannot name.
func (b *layoutBuild) unnamed(tileID, paneID string) error {
	return fmt.Errorf("refused: pane %s: its place passes through a grid or a door the node owning workspace tile %s cannot name; a layout names only what that node reaches", paneID, tileID)
}

func stackOf(frames []Frame) pane.Stack {
	fs := make([]pane.Frame, len(frames))
	for i, f := range frames {
		fs[i] = pane.Frame{GridID: f.Grid, Door: f.Door, Content: f.Content}
	}
	return pane.StackOf(fs)
}

func sameJSON(a, b any) bool {
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(x) == string(y)
}

// firstDiffering is the first pane of want that got does not hold the same.
func firstDiffering(got, want Node) string {
	var gs, ws []*PaneSpec
	collect(got, &gs)
	collect(want, &ws)
	for i, w := range ws {
		if i >= len(gs) || !sameJSON(gs[i], w) {
			return w.ID
		}
	}
	return "?"
}

func collect(n Node, out *[]*PaneSpec) {
	if n.Pane != nil {
		*out = append(*out, n.Pane)
	}
	if n.Split != nil {
		collect(n.Split.A, out)
		collect(n.Split.B, out)
	}
}
