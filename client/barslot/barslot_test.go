package barslot

import (
	"testing"

	"github.com/josephburnett/gridwell/api/rpc"
)

// The drawer and the click dispatcher read the same answer, so a row here pins
// the drawn affordance and the click verdict together.
func TestDecide(t *testing.T) {
	cases := []struct {
		name string
		in   Input
		want Mode
	}{
		{
			"a grid is the + menu",
			Input{},
			ModePlus,
		},
		{
			"a grid on a browser host is still the + menu",
			Input{CanLiveURL: false},
			ModePlus,
		},
		{
			"a live url descent goes back",
			Input{Descent: true, Content: rpc.DescentURL, URLLive: true, CanLiveURL: true},
			ModeURLBack,
		},
		{
			"a live url descent goes back even where the host says it cannot go live",
			Input{Descent: true, Content: rpc.DescentURL, URLLive: true},
			ModeURLBack,
		},
		{
			"a frozen url descent on a live-capable host goes live",
			Input{Descent: true, Content: rpc.DescentURL, CanLiveURL: true},
			ModeGoLive,
		},
		{
			"a frozen url descent on a browser host opens a new tab",
			Input{Descent: true, Content: rpc.DescentURL},
			ModeURLOpenTab,
		},
		{
			// A link's address is its target's; until that row is read the
			// tab has nothing to open, and a tap would only say so.
			"a browser-host url link whose target is not read yet offers no tab",
			Input{Descent: true, Content: rpc.DescentURL, ContentPending: true},
			ModeNothing,
		},
		{
			// Going live reads the target itself (nav.followLink).
			"a url link whose target is not read yet still goes live on a live host",
			Input{Descent: true, Content: rpc.DescentURL, CanLiveURL: true, ContentPending: true},
			ModeGoLive,
		},
		{
			"a frozen shell whose refresh shows goes live",
			Input{Descent: true, Content: rpc.DescentShell, ShellRefreshVisible: true},
			ModeGoLive,
		},
		{
			"a frozen shell whose tmux is gone shows nothing",
			Input{Descent: true, Content: rpc.DescentShell},
			ModeNothing,
		},
		{
			// An ephemeral visit's row takes a freeze like a placed tile's.
			"a live shell freezes, wherever its row is",
			Input{Descent: true, Content: rpc.DescentShell, ShellLive: true},
			ModeFreeze,
		},
		{
			"a text with one mode shows nothing",
			Input{Descent: true},
			ModeNothing,
		},
		{
			"a text with two modes toggles them",
			Input{Descent: true, TextToggle: true},
			ModeTextToggle,
		},
		{
			// A url's or a shell's own button wins over a fact left below.
			"a frozen url descent on a browser host opens a tab, whatever the text says",
			Input{Descent: true, Content: rpc.DescentURL, TextToggle: true},
			ModeURLOpenTab,
		},
		{
			"a descent is never the + menu, whatever else is false",
			Input{Descent: true, CanLiveURL: true},
			ModeNothing,
		},
		{
			// The family is the gate, so a surface left live below cannot
			// hand a markdown descent a url or a shell button.
			"a markdown descent ignores every live fact",
			Input{Descent: true, URLLive: true, ShellLive: true,
				ShellRefreshVisible: true, CanLiveURL: true},
			ModeNothing,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Decide(c.in); got != c.want {
				t.Fatalf("Decide(%+v) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}

// Descent is the outer gate, so a leftover fact from the level below cannot
// turn a grid's slot into a url button.
func TestDecideGridIgnoresDescentFacts(t *testing.T) {
	in := Input{
		Content:             rpc.DescentURL,
		URLLive:             true,
		ShellLive:           true,
		ShellRefreshVisible: true,
		CanLiveURL:          true,
	}
	if got := Decide(in); got != ModePlus {
		t.Fatalf("Decide(no descent) = %v, want %v", got, ModePlus)
	}
}

// The e2e asserts the circle by name, so a mode with no name of its own would
// read there as another mode's affordance.
func TestModeNames(t *testing.T) {
	seen := map[string]bool{}
	for m := ModeNothing; m <= ModeTextToggle; m++ {
		name := m.String()
		if name == "" || (name == "nothing" && m != ModeNothing) {
			t.Errorf("mode %d has no name of its own (%q)", int(m), name)
		}
		if seen[name] {
			t.Errorf("mode %d repeats the name %q", int(m), name)
		}
		seen[name] = true
	}
}

// A tile's drag turns a grid's + into the trashcan; a crumb's does not, since
// nothing is deleted from the bar (Joe, 2026-11-19), and a content descent's
// slot is its own affordance whatever is dragged.
func TestDecideTrashcan(t *testing.T) {
	for _, c := range []struct {
		name string
		in   Input
		want Mode
	}{
		{"a tile's drag over a grid", Input{TileDrag: true}, ModeTrashcan},
		{"a crumb's drag over a grid", Input{TileDrag: true, FromCrumb: true}, ModePlus},
		{"no drag", Input{}, ModePlus},
		{"a tile's drag in a live url descent", Input{TileDrag: true, Descent: true, Content: rpc.DescentURL, URLLive: true}, ModeURLBack},
	} {
		if got := Decide(c.in); got != c.want {
			t.Errorf("%s: Decide = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDecideBeside(t *testing.T) {
	for _, c := range []struct {
		name string
		in   BesideInput
		want Beside
	}{
		{"a live shell on a phone has the key pad's", BesideInput{Content: rpc.DescentShell, ShellLive: true, Coarse: true}, BesideKeys},
		{"a live shell with a mouse has none", BesideInput{Content: rpc.DescentShell, ShellLive: true}, BesideNothing},
		{"a frozen shell on a phone has none", BesideInput{Content: rpc.DescentShell, Coarse: true}, BesideNothing},
		{"a file has its information's, whatever the pointer", BesideInput{Info: true}, BesideInfo},
		{"a file on a phone", BesideInput{Info: true, Coarse: true}, BesideInfo},
		{"a grid has none, whatever shell is left below", BesideInput{ShellLive: true, Coarse: true}, BesideNothing},
		{"a url has none", BesideInput{Content: rpc.DescentURL, ShellLive: true, Coarse: true}, BesideNothing},
	} {
		if got := DecideBeside(c.in); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
