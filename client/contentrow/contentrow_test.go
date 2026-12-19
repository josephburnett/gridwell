package contentrow

import (
	"testing"

	"google.golang.org/protobuf/proto"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
)

func TestOf(t *testing.T) {
	// A hey box's link to a thread in everything: the link row carries the
	// kind and the name, the target the page.
	link := &gridwellv1.Tile{Id: "uh1/~box", Kind: rpc.KindURL, AltText: "Wren: Kite day",
		Link: true, LinkTargetId: "uh1/~thread"}
	target := &gridwellv1.Tile{Id: "uh1/~thread", Kind: rpc.KindURL, ServesPage: true}
	home := &gridwellv1.Tile{Id: "5", Kind: rpc.KindURL, UrlString: "https://example.com"}
	none := func(string) *gridwellv1.Tile { return nil }
	holds := func(id string) *gridwellv1.Tile {
		if id == target.Id {
			return target
		}
		return nil
	}

	for _, c := range []struct {
		name   string
		t      *gridwellv1.Tile
		cached func(string) *gridwellv1.Tile
		dead   bool
		row    *gridwellv1.Tile
		state  State
		ask    string
	}{
		{"a content row is its own", home, none, false, home, Ready, ""},
		{"a link with its target cached reads the target", link, holds, false, target, Ready, ""},
		{"a link with its target uncached asks for it", link, none, false, nil, Pending, "uh1/~thread"},
		{"a dead link has nothing to read and asks nothing", link, holds, true, nil, Dead, ""},
		{"a row that has not landed is pending, with nothing to ask", nil, holds, false, nil, Pending, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			row, s := Of(c.t, c.cached, c.dead)
			if row != c.row || s != c.state {
				t.Errorf("Of = %v, %v; want %v, %v", row, s, c.row, c.state)
			}
			if got := Ask(c.t, s); got != c.ask {
				t.Errorf("Ask = %q, want %q", got, c.ask)
			}
		})
	}
}

// A link is drawn as its target with its own place: Joe, 2026-12-18, "a
// link should appear and behave just like the real thing (except the dashed
// link and behaviors that are necessary by its nature)".
func TestShown(t *testing.T) {
	link := &gridwellv1.Tile{Id: "n1abcde/9", Version: 1, GridId: "n1abcde/2", X: 3, Y: 4, W: 2, H: 2,
		Kind: rpc.KindURL, AltText: "made as", Link: true, LinkTargetId: "n1abcde/7"}
	target := &gridwellv1.Tile{Id: "n1abcde/7", Version: 6, GridId: "n1abcde/5", X: 9, Y: 9, W: 4, H: 3,
		Kind: rpc.KindURL, AltText: "renamed", Named: true, PreviewBlobId: 12, UrlFrozen: true,
		TextMode: rpc.TextModeText, TextY: 80, ContentZoom: 1.5, ReadOnly: "a file the node cannot write"}
	got := Shown(link, target)
	want := &gridwellv1.Tile{Id: "n1abcde/9", Version: 1, GridId: "n1abcde/2", X: 3, Y: 4, W: 2, H: 2,
		Kind: rpc.KindURL, AltText: "renamed", Named: true, PreviewBlobId: 12, UrlFrozen: true,
		TextMode: rpc.TextModeText, TextY: 80, ContentZoom: 1.5, ReadOnly: "a file the node cannot write",
		Link: true, LinkTargetId: "n1abcde/7"}
	if !proto.Equal(got, want) {
		t.Errorf("Shown = %v\nwant %v", got, want)
	}
	if target.Id != "n1abcde/7" || link.AltText != "made as" {
		t.Error("Shown changed a held row")
	}
	if Shown(link, nil) != link {
		t.Error("a link whose target has not landed is not its own stand-in")
	}
	if own := (&gridwellv1.Tile{Id: "n1abcde/7", Kind: rpc.KindText}); Shown(own, target) != own {
		t.Error("a content row is not its own")
	}
	symlink := &gridwellv1.Tile{Id: "n1abcde/" + rpc.KeyTileID("/d/latest"), Kind: rpc.KindText, AltText: "latest",
		Link: true, LinkTargetId: "n1abcde/" + rpc.KeyTileID("/d/v2.txt")}
	if got := Shown(symlink, &gridwellv1.Tile{Id: symlink.LinkTargetId, Kind: rpc.KindText, AltText: "v2.txt"}); got.AltText != "latest" {
		t.Errorf("a symlink shows %q, want its own file name", got.AltText)
	}
	if Named(link, target) != target || Named(link, nil) != link || Named(symlink, target) != symlink {
		t.Error("a link's rename is not its target's, or a symlink's not its own")
	}
}
