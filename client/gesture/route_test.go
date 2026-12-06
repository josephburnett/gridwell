package gesture

import (
	"testing"

	"github.com/josephburnett/gridwell/client/wsbar"
)

func TestRoutePress(t *testing.T) {
	grid := PressInput{OverPane: true, Shown: true}
	with := func(in PressInput, f func(*PressInput)) PressInput { f(&in); return in }
	tests := []struct {
		name string
		in   PressInput
		want Route
	}{
		{"a gesture owns the pointer", with(grid, func(in *PressInput) { in.Act = PressNothing }), RouteNothing},
		{"mid-transition", with(grid, func(in *PressInput) { in.Act = PressFocuses }), RouteFocus},
		// A right press on a workspace tile's outline is the pane it borders
		// (pane.GutterPane), and a press's focus lands while a transition
		// animates, only its gesture waiting.
		{"mid-transition, right on the outline", PressInput{Act: PressFocuses, Button: 2, OverPane: true}, RouteFocus},
		{"notice, left", PressInput{OverNotices: true, OverPane: true}, RouteNotice},
		{"notice, right", PressInput{OverNotices: true, Button: 2}, RouteNoticeDismiss},
		{"bar", PressInput{Bar: wsbar.ZoneBar, OverPane: true}, RouteBar},
		{"band beside the bar", PressInput{Bar: wsbar.ZoneBand}, RouteBar},
		{"template, right", PressInput{InMenu: true, OverTemplate: true, OverSwatch: true, Button: 2, OverPane: true}, RouteTemplate},
		{"swatch, right", PressInput{InMenu: true, OverSwatch: true, Button: 2, OverPane: true}, RouteRight},
		{"menu toggle", PressInput{InMenu: true, OverMenuToggle: true, OverStrip: true}, RouteMenuToggle},
		{"swatch", PressInput{InMenu: true, OverSwatch: true, OverStrip: true}, RouteMenuSwatch},
		{"swatch, shift", PressInput{InMenu: true, OverSwatch: true, Shift: true}, RouteMenuSwatch},
		{"strip", PressInput{InMenu: true, OverStrip: true}, RouteMenuStrip},
		{"popover", PressInput{InMenu: true, OverPane: true}, RouteMenuSwallow},
		{"no pane", PressInput{}, RouteNothing},
		{"right", with(grid, func(in *PressInput) { in.Button = 2 }), RouteRight},
		{"middle", with(grid, func(in *PressInput) { in.Button = 1 }), RouteAscend},
		{"back button", with(grid, func(in *PressInput) { in.Button = 3 }), RouteFocus},
		{"divider", with(grid, func(in *PressInput) { in.OnDivider, in.OverTile = true, true }), RouteLeftResize},
		{"content", PressInput{OverPane: true, Content: true}, RouteLand},
		{"shows nothing", PressInput{OverPane: true}, RouteFocus},
		{"tile, shift", with(grid, func(in *PressInput) { in.OverTile, in.Shift = true, true }), RouteSelectToggle},
		{"background, shift", with(grid, func(in *PressInput) { in.Shift = true }), RouteSelectBand},
		{"tile, shift + ctrl", with(grid, func(in *PressInput) { in.OverTile, in.Shift, in.Ctrl = true, true, true }), RouteDrag},
		{"tile", with(grid, func(in *PressInput) { in.OverTile = true }), RouteDrag},
		{"background", grid, RouteDrag},
	}
	for _, tt := range tests {
		if got := RoutePress(tt.in); got != tt.want {
			t.Errorf("%s: RoutePress = %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestLiftSelects(t *testing.T) {
	for r := RouteNothing; r <= RouteDrag; r++ {
		want := RouteNothing
		if r == RouteBar || r == RouteSelectToggle {
			want = r
		}
		if got := LiftSelects(r); got != want {
			t.Errorf("LiftSelects(%d) = %d, want %d", r, got, want)
		}
	}
}
