package gesture

import "github.com/josephburnett/gridwell/client/wsbar"

// Route is which surface a canvas press goes to and what it starts there, of
// any button and from either device: a finger reaches it as the mouse events
// client/touchgest makes of its press.
type Route int

const (
	RouteNothing Route = iota
	// RouteFocus: pane focus follows the press and nothing else.
	RouteFocus
	// RouteNotice is a left press on the notice row, whose button acts;
	// another button's only dismisses (RouteNoticeDismiss).
	RouteNotice
	RouteNoticeDismiss
	RouteBar
	// RouteTemplate is a right press on a + menu template, carrying it as a tile.
	RouteTemplate
	RouteMenuToggle
	RouteMenuSwatch
	RouteMenuStrip
	// RouteMenuSwallow is a left press on none of the popover's items.
	RouteMenuSwallow
	RouteRight
	RouteAscend
	RouteLeftResize
	RouteLand
	RouteSelectToggle
	RouteSelectBand
	// RouteDrag arms a left drag: a tile's move, or a pan.
	RouteDrag
)

// PressInput is the press's facts, resolved by the caller at the point.
type PressInput struct {
	Act               PressAct
	Button            int
	Shift, Ctrl, Meta bool
	OverNotices       bool
	Bar               wsbar.Zone
	// The open + menu's: over its popover, and over which item.
	InMenu, OverTemplate, OverMenuToggle, OverSwatch, OverStrip bool
	// OverPane is a pane under the press, or for the right button the
	// workspace tile outline beside one (pane.GutterPane).
	OverPane, OnDivider bool
	// Content is the pane descended into a content tile; Shown, that it
	// shows anything at its rect.
	Content, Shown, OverTile bool
}

// RoutePress decides it in the order the surfaces lie over each other: the
// notice row and the bar under no pane, the + menu over its pane, the pane.
func RoutePress(in PressInput) Route {
	left := in.Button == 0
	switch {
	case in.Act == PressNothing:
		return RouteNothing
	case in.Act == PressFocuses:
		return RouteFocus
	case in.OverNotices && left:
		return RouteNotice
	case in.OverNotices:
		return RouteNoticeDismiss
	case in.Bar != wsbar.ZoneOutside:
		return RouteBar
	case in.Button == 2 && in.OverTemplate:
		return RouteTemplate
	case in.InMenu && left && in.OverMenuToggle:
		return RouteMenuToggle
	case in.InMenu && left && in.OverSwatch:
		return RouteMenuSwatch
	case in.InMenu && left && in.OverStrip:
		return RouteMenuStrip
	case in.InMenu && left:
		return RouteMenuSwallow
	case !in.OverPane:
		return RouteNothing
	case in.Button == 2:
		return RouteRight
	case in.Button == 1:
		return RouteAscend
	case !left || !in.OnDivider && !in.Content && !in.Shown:
		return RouteFocus
	case in.OnDivider:
		return RouteLeftResize
	case in.Content:
		return RouteLand
	}
	switch ClassifySelect(SelectInput{Shift: in.Shift, Ctrl: in.Ctrl, Meta: in.Meta, GridPlace: true, OverTile: in.OverTile}) {
	case SelectToggle:
		return RouteSelectToggle
	case SelectBand:
		return RouteSelectBand
	}
	return RouteDrag
}

// LiftSelects is what a finger's long-press lifted in place does beside its
// right press (touchgest.Select): the mouse's shift + left press there where
// that press selects, and nothing elsewhere, since the press was the right
// button's ("on touch a long-press lifted in place toggles", 2026-10-15). A
// band pressed and lifted in one cell holds no tile.
func LiftSelects(r Route) Route {
	if r == RouteBar || r == RouteSelectToggle {
		return r
	}
	return RouteNothing
}
