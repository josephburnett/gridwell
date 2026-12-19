package mcpapi

import (
	"fmt"

	"github.com/josephburnett/gridwell/api/panelayout"
	"github.com/josephburnett/gridwell/client/pane"
)

// Layout is a workspace tile's content as the MCP API answers and writes it:
// the whole pane tree, ids spelled as the tile's own, and the version it was
// read at, the claim a write of it makes. Root is a Node, typed any because a
// tree is recursive and a tool's schema cannot be; nil is a tile never
// arranged.
type Layout struct {
	Version int64  `json:"version" jsonschema:"the version the layout was read at, the claim write takes"`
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
