package sight

import (
	"math"
	"testing"
)

// A picture keeps the screen's device pixels until its longest side passes
// the bound, and its scale maps a picture pixel back to the point press
// aims at.
func TestFitBoundsThePictureAndSaysItsScale(t *testing.T) {
	for _, c := range []struct {
		w, h, dpr float64
		pw, ph    int
		scale     float64
	}{
		{800, 600, 1, 800, 600, 1},
		{800, 600, 2, 1568, 1176, 1.96},
		{1280, 800, 2, 1568, 980, 1.225},
		{600, 1400, 1.5, 672, 1568, 1.12},
		{600, 1400, 1, 600, 1400, 1},
		{1568, 900, 1, 1568, 900, 1},
	} {
		pw, ph, scale := Fit(c.w, c.h, c.dpr)
		if pw != c.pw || ph != c.ph || math.Abs(scale-c.scale) > 1e-9 {
			t.Errorf("Fit(%v, %v, %v) = %d, %d, %v; want %d, %d, %v", c.w, c.h, c.dpr, pw, ph, scale, c.pw, c.ph, c.scale)
		}
		if max(pw, ph) > PictureMaxSide {
			t.Errorf("Fit(%v, %v, %v) passes the bound: %d×%d", c.w, c.h, c.dpr, pw, ph)
		}
		// A button the agent sees at the middle of the picture is pressed
		// at the middle of the screen.
		if x, y := float64(pw)/2/scale, float64(ph)/2/scale; math.Abs(x-c.w/2) > 1 || math.Abs(y-c.h/2) > 1 {
			t.Errorf("Fit(%v, %v, %v): the picture's middle maps to %v,%v", c.w, c.h, c.dpr, x, y)
		}
	}
}

// Every live terminal is a hole and a mask, whatever the host pictures; a
// live page is a hole only when its view gave no picture; a parked surface is
// off the screen; each overlay the host could not read is a hole.
func TestHolesSayWhatThePictureDoesNotShow(t *testing.T) {
	term := Rect{X: 10, Y: 10, W: 100, H: 50}
	page := Rect{X: 200, Y: 10, W: 100, H: 50}
	s := Sight{Panes: []Pane{
		{ID: "a", Live: &Live{Kind: LiveTerminal, Rect: term}},
		{ID: "b", Live: &Live{Kind: LivePage, Rect: page}},
		{ID: "c", Live: &Live{Kind: LiveTerminal, Rect: page, Parked: true}},
		{ID: "d"},
	}}
	got := Holes(s, nil, nil)
	if len(got) != 1 || got[0].Rect != term || got[0].Why != WhyTerminal {
		t.Errorf("a whole picture's holes = %+v, want the live terminal alone", got)
	}
	if m := Masks(s); len(m) != 1 || m[0] != term {
		t.Errorf("masks = %+v, want the live terminal", m)
	}
	got = Holes(s, []Overlay{{What: "the editor", Rect: page}}, map[string]string{"b": "it did not answer"})
	if len(got) != 3 || got[1].Rect != page || got[1].Why != WhyUnpainted+"it did not answer" || got[2].Why != WhyOverlay {
		t.Errorf("holes = %+v", got)
	}
}
