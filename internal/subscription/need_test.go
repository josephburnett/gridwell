package subscription

import (
	"slices"
	"testing"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
)

// holding is a view holding tile live on grid in one pane, and showing grid.
func holding(tile, grid string) *pb.SetViewRequest {
	return &pb.SetViewRequest{ShownGridIds: []string{grid}, PreviewedGridIds: []string{grid},
		Panes: []*pb.ViewPane{{Id: "p1", ContentId: tile, GridId: grid, LiveTileId: tile, LiveGridId: grid}}}
}

func shows(grids, tiles []string) *pb.SetViewRequest {
	return &pb.SetViewRequest{ShownGridIds: grids, PreviewedGridIds: grids, ShownTileIds: tiles}
}

// Whether a live tile's preview is needed is whether another counted session
// shows it, on a grid it lists or as a link target it lists; the holder's own
// panes, which the mirror serves, never count.
func TestNeedIsAnotherScreenShowingTheTile(t *testing.T) {
	for _, c := range []struct {
		name  string
		views map[string]*pb.SetViewRequest
		want  map[string][]string
	}{
		{"alone", map[string]*pb.SetViewRequest{"a": holding("n/5", "n/1")}, map[string][]string{}},
		{"its grid on another screen", map[string]*pb.SetViewRequest{
			"a": holding("n/5", "n/1"), "b": shows([]string{"n/1"}, nil)}, map[string][]string{"a": {"n/5"}}},
		{"another grid on the other screen", map[string]*pb.SetViewRequest{
			"a": holding("n/5", "n/1"), "b": shows([]string{"n/2"}, nil)}, map[string][]string{}},
		{"a link to it on another screen", map[string]*pb.SetViewRequest{
			"a": holding("n/5", "n/1"), "b": shows([]string{"n/2"}, []string{"n/5"})}, map[string][]string{"a": {"n/5"}}},
		{"a far node telling its share", map[string]*pb.SetViewRequest{
			"a": holding("n/5", "n/1"), "conn": {Label: "node", ShownGridIds: []string{"n/1"}, PreviewedGridIds: []string{"n/1"}}}, map[string][]string{"a": {"n/5"}}},
		{"its grid only under another screen's crumb", map[string]*pb.SetViewRequest{
			"a": holding("n/5", "n/1"), "b": {ShownGridIds: []string{"n/1", "n/2"}, PreviewedGridIds: []string{"n/2"}}}, map[string][]string{}},
		{"a pane on a grid holds nothing live", map[string]*pb.SetViewRequest{
			"a": {ShownGridIds: []string{"n/1"}, Panes: []*pb.ViewPane{{Id: "p1", GridId: "n/1"}}},
			"b": shows([]string{"n/1"}, nil)}, map[string][]string{}},
		{"both hold it and each previews its grid: the newest writes", map[string]*pb.SetViewRequest{
			"a": holding("n/5", "n/1"), "b": holding("n/5", "n/1")}, map[string][]string{"a": {"n/5"}}},
		{"a session with no view yet", map[string]*pb.SetViewRequest{
			"a": holding("n/5", "n/1"), "b": nil}, map[string][]string{}},
	} {
		var newest []string
		for id := range c.views {
			newest = append(newest, id)
		}
		slices.Sort(newest) // a is the newest
		got := needOf(c.views, newest)
		if len(got) != len(c.want) {
			t.Errorf("%s: need = %v, want %v", c.name, got, c.want)
			continue
		}
		for id, w := range c.want {
			if !slices.Equal(got[id], w) {
				t.Errorf("%s: need[%s] = %v, want %v", c.name, id, got[id], w)
			}
		}
	}
}

func neededOn(t *testing.T, ch <-chan *pb.Event) []string {
	t.Helper()
	select {
	case ev := <-ch:
		n := ev.GetNeeded()
		if n == nil {
			t.Fatalf("told %v, want Needed", ev)
		}
		return n.GetTileIds()
	default:
		t.Fatal("nothing told")
		return nil
	}
}

func toldNothing(t *testing.T, ch <-chan *pb.Event) {
	t.Helper()
	select {
	case ev := <-ch:
		t.Fatalf("told %v, want nothing", ev)
	default:
	}
}

// The holding session is told when the need starts and when it stops, once
// each, on its newest stream; an away screen needs nothing, and a stream
// that opens later is told the standing set.
func TestTheHolderIsToldWhenTheNeedStartsAndStops(t *testing.T) {
	b := New(nil)
	b.Set("a", holding("n/5", "n/1"))
	a, endA := b.OpenStream("a")
	defer endA()
	toldNothing(t, a)

	b.Set("b", shows([]string{"n/1"}, nil))
	endB := b.Open("b")
	if got := neededOn(t, a); !slices.Equal(got, []string{"n/5"}) {
		t.Fatalf("need started as %v", got)
	}
	b.Set("b", shows([]string{"n/1", "n/9"}, nil))
	toldNothing(t, a)

	a2, endA2 := b.OpenStream("a")
	if got := neededOn(t, a2); !slices.Equal(got, []string{"n/5"}) {
		t.Fatalf("a new stream was told %v", got)
	}
	endA2()
	if got := neededOn(t, a); !slices.Equal(got, []string{"n/5"}) {
		t.Fatalf("the stream newest again was told %v", got)
	}

	endB() // b goes away: it watches nothing, so it needs nothing
	if got := neededOn(t, a); len(got) != 0 {
		t.Fatalf("need after b went away = %v", got)
	}
	toldNothing(t, a)
}

// A stream that drops and reopens under either screen brings the need back
// with no gesture: the shower's reopened stream counts its booked view again,
// and the holder's newest stream is told the standing set.
func TestTheNeedComesBackWhenAStreamReopens(t *testing.T) {
	b := New(nil)
	b.Set("a", holding("n/5", "n/1"))
	a, endA := b.OpenStream("a")
	b.Set("b", shows([]string{"n/1"}, nil))
	endB := b.Open("b")
	if got := neededOn(t, a); !slices.Equal(got, []string{"n/5"}) {
		t.Fatalf("need started as %v", got)
	}
	endB()
	if got := neededOn(t, a); len(got) != 0 {
		t.Fatalf("need after b's stream dropped = %v", got)
	}
	endB = b.Open("b")
	defer endB()
	if got := neededOn(t, a); !slices.Equal(got, []string{"n/5"}) {
		t.Fatalf("need after b's stream reopened = %v", got)
	}
	endA()
	a2, endA2 := b.OpenStream("a")
	defer endA2()
	if got := neededOn(t, a2); !slices.Equal(got, []string{"n/5"}) {
		t.Fatalf("the holder's reopened stream was told %v", got)
	}
}
