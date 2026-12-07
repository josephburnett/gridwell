package gesture

import "testing"

// Every surface a content descent can show, with the press inside and outside
// the text box: what the surface would have done with the press had it been
// there to take it.
func TestLand(t *testing.T) {
	tests := []struct {
		s      Surface
		inText bool
		want   Landing
	}{
		{SurfaceRawText, true, LandCaret},
		{SurfaceRawText, false, LandAscend},
		{SurfaceRendered, true, LandElement},
		{SurfaceRendered, false, LandPane},
		{SurfaceShell, true, LandPane},
		{SurfaceShell, false, LandPane},
		{SurfaceURL, true, LandPane},
		{SurfaceURL, false, LandPane},
		{SurfaceFace, true, LandPane},
		{SurfaceFace, false, LandPane},
	}
	for _, c := range tests {
		if got := Land(c.s, c.inText); got != c.want {
			t.Errorf("Land(%v, %v) = %v, want %v", c.s, c.inText, got, c.want)
		}
	}
}

// Every button over a text overlay, inside the text and at its edge, with and
// without a focused descent.
func TestClaimTextPress(t *testing.T) {
	tests := []struct {
		button          int
		content, inText bool
		want            TextPress
	}{
		{0, true, true, TextPressKeep},
		{0, true, false, TextPressAscend},
		{0, false, false, TextPressKeep},
		{1, true, true, TextPressCanvas},
		{1, true, false, TextPressCanvas},
		{1, false, false, TextPressCanvas},
		{2, true, true, TextPressCanvas},
	}
	for _, c := range tests {
		if got := ClaimTextPress(c.button, c.content, c.inText); got != c.want {
			t.Errorf("ClaimTextPress(%d, %v, %v) = %v, want %v", c.button, c.content, c.inText, got, c.want)
		}
	}
}

func TestPressStartsGestureOnlyAtRest(t *testing.T) {
	if !PressStartsGesture(false) || PressStartsGesture(true) {
		t.Error("a press starts its gesture at rest and only its focus during a transition")
	}
}
