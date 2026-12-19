package mcpapi

import (
	"strings"
	"testing"
)

// A workspace tile's layout answers its whole tree, ids spelled as the tile's
// own: a workspace tile behind a connection gets the connection's prefix. Each
// pane answers its place as a reference path and frame by frame, each frame's
// view where the blob keeps one, and a text's scroll.
func TestLayoutOfAnswersTheWholeTreeUnderTheTilesChain(t *testing.T) {
	blob := `{"v":1,"root":{"split":{"dir":"v","ratio":0.25,"a":{"pane":{"id":"p1","anchor":"far/1","views":[{"x":1,"y":2,"z":1.5}]}},` +
		`"b":{"pane":{"id":"p2","anchor":"far/1","path":["far/7"],"text_focus":"far/9","views":[{"x":1,"y":1,"z":1},null,null],"text":{"y":40}}}}},"focus":"p2","zoomed":"p1"}`
	l, err := layoutOf("me/laptop/far/5", []byte(blob), 4)
	if err != nil {
		t.Fatal(err)
	}
	root, err := l.Root.(*Node), error(nil)
	if err != nil || l.Version != 4 || l.Focus != "p2" || l.Zoomed != "p1" || root.Split == nil {
		t.Fatalf("layout = %+v (root %+v, %v), want a split at version 4, focus p2, p1 zoomed", l, root, err)
	}
	if s := root.Split; s.Dir != "v" || s.Ratio != 0.25 {
		t.Errorf("split = %+v, want v at 0.25", s)
	}
	p1, p2 := root.Split.A.Pane, root.Split.B.Pane
	if p1 == nil || p1.ID != "p1" || p1.Place != "/me/laptop/far/1" || len(p1.Frames) != 1 ||
		p1.Frames[0].Grid != "me/laptop/far/1" || p1.Frames[0].View == nil || *p1.Frames[0].View != (View{1, 2, 1.5}) || p1.Text != nil {
		t.Errorf("pane 1 = %+v, want on me/laptop/far/1 at (1,2) zoom 1.5", p1)
	}
	if p2 == nil || p2.ID != "p2" || p2.Place != "/me/laptop/far/1/7/9" || len(p2.Frames) != 3 ||
		p2.Frames[1].Door != "me/laptop/far/7" || p2.Frames[1].View != nil ||
		p2.Frames[2].Door != "me/laptop/far/9" || !p2.Frames[2].Content || p2.Text == nil || p2.Text.Y != 40 {
		t.Errorf("pane 2 = %+v, want inside me/laptop/far/9 through me/laptop/far/7, scrolled to 40", p2)
	}
	if _, err := layoutOf("me/5", []byte(`{"v":99}`), 1); err == nil || !strings.HasPrefix(err.Error(), "refused:") {
		t.Errorf("a newer blob = %v, want refused", err)
	}
}

// A workspace tile never arranged holds no blob: it answers no tree, the
// state its first descent fills with the default single pane.
func TestLayoutOfANeverArrangedWorkspaceIsNoTree(t *testing.T) {
	l, err := layoutOf("me/5", nil, 1)
	if err != nil || l.Version != 1 || l.Root != nil {
		t.Fatalf("no blob = %+v, %v; want no tree at version 1", l, err)
	}
}
