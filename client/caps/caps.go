// Package caps owns the client's environment capability set: what the host can
// place over the page — native live URL views and native menus — whether it
// keeps a trace half of its own, and whether this node has shells. It is
// derived once at boot, so no other code tests for the bridge to make a
// feature decision, and, like client/sourcehealth, it holds the errsurface
// report for a missing capability.
package caps

import "github.com/josephburnett/gridwell/client/errsurface"

// Caps is immutable once derived.
type Caps struct {
	LiveURL bool
	// ChoiceMenu is whether the host renders a menu of declared choices for
	// the client. Without it the client draws its own DOM popover.
	ChoiceMenu bool
	// Shells is whether shell tiles exist on this node at all: the + menu
	// offers the primitive, a descent attaches, a create is accepted.
	Shells bool
	// HostTrace is whether the host keeps a trace half of its own, which a
	// dump must have it hand over first.
	HostTrace bool
	// Coarse is whether the page's primary pointer is a finger, which the
	// page reads (pointer: coarse) and no host declares.
	Coarse bool
}

// Bridge is what the native host declares it can do, window.gridwell's caps
// field. Each half is declared on its own, so a host can place live url views
// without the rest of the desktop and a bridge that declares nothing is a
// plain browser. Shells are not on the list: the PTY rides the web API.
type Bridge struct {
	// LiveURL is whether the host implements placeWebview and setBounds.
	LiveURL bool
	// ChoiceMenu is whether the host implements showChoiceMenu.
	ChoiceMenu bool
	// Trace is whether the host implements handOverTrace.
	Trace bool
}

// NoBridge is a plain browser host.
func NoBridge() Bridge { return Bridge{} }

// Derive runs once before the handshake with shellsDisabled unknown and again
// when that fact lands, and not after.
func Derive(bridge Bridge, coarse, shellsDisabled bool) Caps {
	return Caps{
		LiveURL:    bridge.LiveURL,
		ChoiceMenu: bridge.ChoiceMenu,
		Shells:     !shellsDisabled,
		HostTrace:  bridge.Trace,
		Coarse:     coarse,
	}
}

// TypingFloorPx is the least font iOS Safari focuses a field at without
// zooming the page onto it, a zoom it does not undo (Joe, 2026-12-17: "when
// I type text elements end up much larger").
const TypingFloorPx = 16.0

// TypingFont is the font an element the page focuses for typing is given for
// a design size of px, never under TypingFloorPx under a finger, and the
// scale that draws it at px.
func (c Caps) TypingFont(px float64) (font, scale float64) {
	if !c.Coarse || px <= 0 || px >= TypingFloorPx {
		return px, 1
	}
	return TypingFloorPx, px / TypingFloorPx
}

// Label names this kind of client in the view it tells the node (SetView):
// "desktop" for the host that places live url views, else "browser".
func (c Caps) Label() string {
	if c.LiveURL {
		return "desktop"
	}
	return "browser"
}

// GoLiveNotice reports a gesture that asked for a live view without LiveURL. A
// missing capability is expected, so Info, and one source coalesces taps.
func GoLiveNotice() (sev errsurface.Severity, source, message string) {
	return errsurface.Info, "livecap", "live web views need the desktop app — showing the frozen preview"
}

// ShellNotice is GoLiveNotice for a shell tile, on the same source.
func ShellNotice() (sev errsurface.Severity, source, message string) {
	return errsurface.Info, "livecap", "this node has shells turned off — showing the frozen preview"
}
