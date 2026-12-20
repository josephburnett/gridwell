package cache

import (
	"testing"

	"github.com/josephburnett/gridwell/api/rpc"
)

// What a tile's content draws as is one verdict over three facts the client
// already holds: the bytes, its source's health and the link's dead verdict.
// An empty body held is a body, a body not held from a source that answers is
// loading, and only one not held from a dark or disabled source is the dark
// mark (Joe, 2026-12-20: "how about a generic offline icon instead").
func TestHeldOfIsTheFourStates(t *testing.T) {
	for _, tc := range []struct {
		held, dark, dead bool
		want             Held
	}{
		{held: true, want: HeldBytes},
		{held: true, dark: true, want: HeldBytes},
		{held: true, dead: true, want: HeldBytes},
		{want: HeldLoading},
		{dark: true, want: HeldDark},
		{dead: true, want: HeldDead},
		{dark: true, dead: true, want: HeldDead},
	} {
		if got := HeldOf(tc.held, tc.dark, tc.dead); got != tc.want {
			t.Errorf("HeldOf(held %v, dark %v, dead %v) = %v, want %v", tc.held, tc.dark, tc.dead, got, tc.want)
		}
	}
}

// The raw editor is not offered over a body this client does not hold from a
// source that is not answering; it is over a held body, an empty one
// included, and while a read of an answering source is in flight.
func TestTheEditorIsNeverOfferedOverTheDarkMark(t *testing.T) {
	for h, want := range map[Held]bool{HeldBytes: true, HeldLoading: true, HeldDark: false, HeldDead: true} {
		if got := h.Editable(); got != want {
			t.Errorf("%v.Editable() = %v, want %v", h, got, want)
		}
	}
}

// A far body never read is loading while its connection answers, the dark
// mark once the connection goes dark, an empty body once one is read, and the
// dark mark goes again by itself when the connection comes back.
func TestABodyNotHeldFromADarkSourceIsTheDarkMark(t *testing.T) {
	c := seedSources(t)
	far, home := farHome+"/9", node+"/9"
	if got := c.Body(far, false); got != HeldLoading {
		t.Fatalf("a far body not read from an answering source = %v, want loading", got)
	}
	c.NoteHealth(conn, false)
	if got := c.Body(far, false); got != HeldDark {
		t.Errorf("a far body not held from a dark connection = %v, want dark", got)
	}
	if got := c.Body(home, false); got != HeldLoading {
		t.Errorf("a home body is not dark when a connection is = %v, want loading", got)
	}
	c.PutFetchedContent(far, nil, rpc.ContentBasis{Version: 1}, c.AskContent(far))
	if got := c.Body(far, false); got != HeldBytes {
		t.Errorf("an empty far body held = %v, want held: an empty note looks empty", got)
	}
	c.DropTileContent(far)
	c.NoteHealth(conn, true)
	if got := c.Body(far, false); got != HeldLoading {
		t.Errorf("after the connection came back = %v, want loading", got)
	}
}
