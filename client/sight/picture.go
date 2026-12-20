package sight

// A look's picture: the screen as the user sees it, bounded in size, with
// the scale that maps a point in it back to the screen point a press aims
// at, and what it does not show and why.

import "math"

// LookArgs is a look's arguments.
type LookArgs struct {
	Picture bool `json:"picture,omitempty"`
}

// PictureMaxSide bounds a picture's longest side, in its own pixels.
const PictureMaxSide = 1568

// PictureQuality is a picture's JPEG quality, out of 100.
const PictureQuality = 80

// PictureMask is the fill over a part of the screen no agent may see.
const PictureMask = "#000000"

// Picture is how a look's picture maps to the screen.
type Picture struct {
	Width  int     `json:"width"`
	Height int     `json:"height"`
	Scale  float64 `json:"scale" jsonschema:"picture pixels per CSS pixel: picture pixel x, y is the screen point x/scale, y/scale, which press takes as a point"`
	Holes  []Hole  `json:"holes,omitempty" jsonschema:"each part of the screen the picture does not show, and why"`
}

// Hole is a part of the screen a picture does not show.
type Hole struct {
	What string `json:"what"`
	Rect Rect   `json:"rect"`
	Why  string `json:"why"`
}

// Fit is the size of the picture of a w×h screen drawn at dpr device pixels
// per CSS pixel, and its scale: the device pixels, its longest side brought
// down to PictureMaxSide.
func Fit(w, h, dpr float64) (pw, ph int, scale float64) {
	if w <= 0 || h <= 0 {
		return 0, 0, 0
	}
	scale = math.Max(dpr, 0.01)
	if long := math.Max(w, h) * scale; long > PictureMaxSide {
		scale = PictureMaxSide / math.Max(w, h)
	}
	return max(1, int(math.Round(w*scale))), max(1, int(math.Round(h*scale))), scale
}

// Overlay is something drawn over the canvas by the page's HTML, which a
// picture read from the canvas alone does not hold.
type Overlay struct {
	What string
	Rect Rect
}

// The reasons a part of the screen is not pictured.
const (
	WhyTerminal  = "a live terminal is a shell's, and shells are not reachable by an agent"
	WhyOverlay   = "drawn by the page's HTML over its canvas, which a browser does not let a page read back as a picture"
	WhyUnpainted = "the live page did not give its picture: "
)

// Holes is what a picture of s does not show: every live terminal, masked,
// since shells are not reachable by an agent (Joe, 2026-12-19: "let's lift
// all but shells. for both sets."); each overlay the picture could not read,
// none where the host pictured the page whole; and each live page whose view
// gave no picture, by its pane, with why.
func Holes(s Sight, overlays []Overlay, unpainted map[string]string) []Hole {
	var out []Hole
	for _, p := range s.Panes {
		l := p.Live
		if l == nil || l.Parked {
			continue
		}
		switch {
		case l.Kind == LiveTerminal:
			out = append(out, Hole{What: "terminal in pane " + p.ID, Rect: l.Rect, Why: WhyTerminal})
		case unpainted[p.ID] != "":
			out = append(out, Hole{What: "page in pane " + p.ID, Rect: l.Rect, Why: WhyUnpainted + unpainted[p.ID]})
		}
	}
	for _, o := range overlays {
		out = append(out, Hole{What: o.What, Rect: o.Rect, Why: WhyOverlay})
	}
	return out
}

// Masks is the rects a picture is painted over before it leaves the page:
// the holes no agent may see, each live terminal.
func Masks(s Sight) []Rect {
	var out []Rect
	for _, h := range Holes(s, nil, nil) {
		if h.Why == WhyTerminal {
			out = append(out, h.Rect)
		}
	}
	return out
}
