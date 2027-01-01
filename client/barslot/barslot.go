// Package barslot owns what the bottom bar's circle slot is for the focused
// pane, and the button beside it (Beside). One verdict names both the affordance drawn and the action a click
// runs, so the button cannot promise one thing and do another. It is js-free;
// the shim keeps the input gathering, the pixels and the effect dispatch.
package barslot

import "github.com/josephburnett/gridwell/api/rpc"

// Mode names both a glyph and an action.
type Mode int

const (
	// ModeNothing leaves the slot empty.
	ModeNothing Mode = iota
	// ModeURLBack runs history.back().
	ModeURLBack
	// ModeGoLive reopens the descended tile — a url view placed, a shell
	// attached. One glyph and one meaning, so the caller dispatches on the
	// tile's kind.
	ModeGoLive
	// ModeURLOpenTab opens the address in a new browser tab; the tile stays
	// frozen.
	ModeURLOpenTab
	// ModeFreeze is the screenshot: it becomes the tile's preview and
	// the standing freeze lands on the row. Only a live shell reaches it — a
	// live url's slot is its back button, so that freeze rides the view's own
	// context menu instead.
	ModeFreeze
	// ModePlus is the + menu toggle.
	ModePlus
	// ModeTrashcan is the + while a tile's drag is in flight: a release over
	// it deletes. A crumb's drag keeps the +, since nothing is deleted from
	// the bar (Joe, 2026-11-19); its release there is still refused
	// (dragdrop.CrumbNoDelete).
	ModeTrashcan
	// ModeTextToggle flips a text descent between raw and rendered; its glyph
	// names the mode a click shows.
	ModeTextToggle
)

// Input is the world state the slot's mode reads. The caller resolves every
// field; nothing here is re-derived.
type Input struct {
	// Descent is pane.ContentID() != "".
	Descent bool
	// Content is rpc.DescentOf for that tile: one classification, so no pane
	// is both a url descent and a shell descent.
	Content   rpc.Descent
	URLLive   bool
	ShellLive bool
	// ContentPending is a link whose target row is not read yet
	// (contentrow.Pending): its address is the target's.
	ContentPending bool
	// CanLiveURL is caps.LiveURL.
	CanLiveURL bool
	// ShellRefreshVisible is shellconn.DecideShellRefreshVisible's Show. The
	// caller must resolve it lazily: resolving it kicks a liveness probe.
	ShellRefreshVisible bool
	// TileDrag is a started drag carrying a tile, FromCrumb one from a
	// crumb in the bar.
	TileDrag, FromCrumb bool
	// TextToggle is textedit.Descent.Toggle for the descent, laid out.
	TextToggle bool
}

var modeNames = [...]string{ModeNothing: "nothing", ModeURLBack: "back", ModeGoLive: "golive",
	ModeURLOpenTab: "opentab", ModeFreeze: "freeze", ModePlus: "plus", ModeTrashcan: "trashcan",
	ModeTextToggle: "texttoggle"}

// String is the mode's name, the one spelling of it outside this package.
func (m Mode) String() string {
	if m < 0 || int(m) >= len(modeNames) {
		return "nothing"
	}
	return modeNames[m]
}

// Decide is the slot's one verdict.
func Decide(in Input) Mode {
	if !in.Descent && in.TileDrag && !in.FromCrumb {
		return ModeTrashcan
	}
	if !in.Descent {
		return ModePlus
	}
	switch in.Content {
	case rpc.DescentURL:
		switch {
		case in.URLLive:
			return ModeURLBack
		case in.CanLiveURL:
			return ModeGoLive
		case !in.ContentPending:
			return ModeURLOpenTab
		}
	case rpc.DescentShell:
		switch {
		case in.ShellLive:
			return ModeFreeze
		case in.ShellRefreshVisible:
			return ModeGoLive
		}
	}
	if in.TextToggle {
		return ModeTextToggle
	}
	return ModeNothing
}

// Beside is the button left of the circle slot. A file's descent and a
// shell's never coincide, so one place serves both.
type Beside int

const (
	BesideNothing Beside = iota
	// BesideInfo opens or closes the file information.
	BesideInfo
	// BesideKeys opens or closes the key pad (shellconn.Pad).
	BesideKeys
)

// String is the button's name, the one spelling of it outside this package.
func (b Beside) String() string {
	return [...]string{BesideNothing: "", BesideInfo: "info", BesideKeys: "keys"}[b]
}

// BesideInput is what the button reads: Info is textedit.Descent.Info for the
// descent, laid out; Coarse is caps.Caps.Coarse.
type BesideInput struct {
	Content                 rpc.Descent
	Info, ShellLive, Coarse bool
}

// DecideBeside is the button's one verdict. The key pad is a phone's (Joe,
// 2027-01-01: "just on phones"), and a frozen shell takes no keys.
func DecideBeside(in BesideInput) Beside {
	switch {
	case in.Info:
		return BesideInfo
	case in.Content == rpc.DescentShell && in.ShellLive && in.Coarse:
		return BesideKeys
	}
	return BesideNothing
}
