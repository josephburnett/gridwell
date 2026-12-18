package caps

import (
	"strings"
	"testing"

	"github.com/josephburnett/gridwell/client/errsurface"
)

func TestDerive(t *testing.T) {
	urlBridge := Bridge{LiveURL: true}
	if !Derive(urlBridge, false, false).LiveURL {
		t.Errorf("a bridge declaring live url must enable live URL views")
	}
	if Derive(NoBridge(), false, false).LiveURL {
		t.Errorf("no bridge must disable live URL views")
	}
	// A bridge that declares nothing is a plain browser.
	if Derive(Bridge{}, false, false).LiveURL {
		t.Errorf("a bridge declaring nothing must disable live URL views")
	}
	// Each half is declared on its own, so a host with one does not get both.
	if c := Derive(Bridge{LiveURL: true}, false, false); c.ChoiceMenu {
		t.Errorf("live url alone must not imply a native menu, got %+v", c)
	}
	if c := Derive(Bridge{ChoiceMenu: true}, false, false); !c.ChoiceMenu || c.LiveURL {
		t.Errorf("a menu-only bridge: want ChoiceMenu alone, got %+v", c)
	}
	if c := Derive(Bridge{Trace: true}, false, false); !c.HostTrace || c.LiveURL || c.ChoiceMenu {
		t.Errorf("a trace-only bridge: want HostTrace alone, got %+v", c)
	}
	if c := Derive(NoBridge(), false, false); c.HostTrace {
		t.Errorf("a browser has no trace half beside the client's, got %+v", c)
	}
	if c := Derive(urlBridge, false, false); !c.Shells {
		t.Errorf("shells enabled + bridge: want Shells, got %+v", c)
	}
	if c := Derive(urlBridge, false, true); c.Shells {
		t.Errorf("shells_disabled must kill Shells, got %+v", c)
	}
	// The PTY rides the web API, so a browser attaches one too.
	if c := Derive(NoBridge(), false, false); !c.Shells {
		t.Errorf("browser host: shells are live there too, got %+v", c)
	}
	if c := Derive(NoBridge(), false, true); c.Shells {
		t.Errorf("browser host on a shells-disabled node: nothing, got %+v", c)
	}
}

func TestGoLiveNotice(t *testing.T) {
	sev, source, message := GoLiveNotice()
	if sev != errsurface.Info {
		t.Errorf("severity = %v, want Info — a missing capability is expected, not a failure", sev)
	}
	if source == "" {
		t.Fatalf("source must be a stable key so repeated taps coalesce")
	}
	if errsurface.Sticky(source) {
		t.Errorf("notice for source %q must expire like any one-shot, not persist", source)
	}
	if !strings.Contains(message, "desktop") {
		t.Errorf("message %q should point the user at the desktop app", message)
	}
}

// The view's label says which kind of client this is: the desktop app is the
// host that places live url views, and anything else is a browser tab.
func TestLabel(t *testing.T) {
	if got := Derive(Bridge{LiveURL: true, ChoiceMenu: true, Trace: true}, false, false).Label(); got != "desktop" {
		t.Errorf("the desktop bridge labels %q, want desktop", got)
	}
	if got := Derive(NoBridge(), false, false).Label(); got != "browser" {
		t.Errorf("no bridge labels %q, want browser", got)
	}
	if got := Derive(Bridge{ChoiceMenu: true}, false, false).Label(); got != "browser" {
		t.Errorf("a menu-only bridge labels %q, want browser", got)
	}
}

// Under a finger no field the page focuses for typing has a font iOS zooms
// onto; it is drawn at its design size by the scale.
func TestTypingFont(t *testing.T) {
	for _, c := range []struct {
		coarse      bool
		px          float64
		font, scale float64
	}{
		{false, 12, 12, 1},
		{true, 12, 16, 0.75},
		{true, 16, 16, 1},
		{true, 20, 20, 1},
	} {
		font, scale := Derive(NoBridge(), c.coarse, false).TypingFont(c.px)
		if font != c.font || scale != c.scale || font*scale != c.px {
			t.Errorf("coarse %v, %v px: got font %v scale %v, want %v %v", c.coarse, c.px, font, scale, c.font, c.scale)
		}
	}
}
