package markdown

import (
	"math"
	"testing"
)

func almost(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// A text preview renders at a constant scale, so the type size never follows
// grid zoom or the stored framing and the tile reveals more of the doc as
// it grows.
func TestPreviewFrameOf(t *testing.T) {
	const fixed = 1.0

	// The scale is footprint-independent: zoom changes the tile px, not the
	// type size.
	for _, innerW := range []float64{40, 160, 640} {
		f := PreviewFrameOf(innerW, fixed, 1.0, 0, 0)
		if !almost(f.Scale, fixed) {
			t.Errorf("innerW %v: Scale = %v, want the constant %v", innerW, f.Scale, fixed)
		}
		// Layout width is the inner width at scale 1, so a bigger tile shows
		// more at the same type size.
		if !almost(f.ContentW, innerW/fixed) {
			t.Errorf("innerW %v: ContentW = %v, want %v (wrap to the tile)", innerW, f.ContentW, innerW/fixed)
		}
	}

	// content_zoom scales the type and narrows the wrap width to match.
	f := PreviewFrameOf(200, fixed, 2.0, 0, 0)
	if !almost(f.Scale, 2.0) || !almost(f.ContentW, 100) {
		t.Errorf("contentZoom 2: frame = %+v, want scale 2 contentW 100", f)
	}

	// The stored scroll places the crop.
	f = PreviewFrameOf(200, fixed, 1.0, 3, 47)
	if f.ScrollX != 3 || f.ScrollY != 47 {
		t.Errorf("scroll = (%v, %v), want (3, 47)", f.ScrollX, f.ScrollY)
	}

	// A degenerate content zoom can't zero the scale.
	f = PreviewFrameOf(200, fixed, 0, 0, 0)
	if !almost(f.Scale, fixed) {
		t.Errorf("zero zoom: Scale = %v, want fallback %v", f.Scale, fixed)
	}
}

// With the type size constant, content paints only when at least one body
// line fits; a smaller tile shows the alt-text banner alone.
func TestPreviewContentVisible(t *testing.T) {
	if PreviewContentVisible(PreviewBodyLinePx-1, 1.0) {
		t.Error("below one line: content must not paint")
	}
	if !PreviewContentVisible(PreviewBodyLinePx, 1.0) {
		t.Error("exactly one line: content paints")
	}
	// The gate scales with content zoom: bigger type needs more space.
	if PreviewContentVisible(PreviewBodyLinePx, 2.0) {
		t.Error("zoomed type in one un-zoomed line of space: must not paint")
	}
}

// The preview frame is a pure function of the tile's own facts, so a sibling
// pane's width cannot leak into a preview and re-wrap it.
func TestPreviewFrameHasNoCrossPaneInputs(t *testing.T) {
	// The same tile facts give the same frame.
	a := PreviewFrameOf(160, 1.0, 1.5, 2, 9)
	b := PreviewFrameOf(160, 1.0, 1.5, 2, 9)
	if a != b {
		t.Errorf("frame is not a pure function of the tile's facts: %+v vs %+v", a, b)
	}
}

func TestRawTextLineSlot(t *testing.T) {
	// fontPx 13, mul 1.35, scale 1, pad 8, scrollY 0, asc 12, desc 4.
	// slot = 13*1.35 = 17.55; baseline = (17.55-16)/2 + 12 = 12.775; top0 = 8.
	s := RawTextLineSlot(13, 1.35, 1, 8, 0, 12, 4)
	if !almost(s.Slot, 17.55) || !almost(s.Baseline, 12.775) || !almost(s.Top0, 8) {
		t.Errorf("slot = %+v", s)
	}
	// scale 2 doubles slot and top; scrollY shifts top0 up.
	s = RawTextLineSlot(13, 1.35, 2, 8, 3, 24, 8)
	if !almost(s.Slot, 35.1) || !almost(s.Top0, (8-3)*2) {
		t.Errorf("scaled slot = %+v, want Slot 35.1 Top0 10", s)
	}
}

func TestRawTextLineVisible(t *testing.T) {
	cases := []struct {
		name             string
		slotTop, slot, h float64
		want             bool
	}{
		{"fully visible", 10, 17, 100, true},
		{"just above top (bottom edge >0)", -10, 17, 100, true},
		{"fully above", -20, 17, 100, false},
		{"at bottom edge", 99, 17, 100, true},
		{"fully below", 100, 17, 100, false},
	}
	for _, c := range cases {
		if got := RawTextLineVisible(c.slotTop, c.slot, c.h); got != c.want {
			t.Errorf("%s: RawTextLineVisible(%v,%v,%v)=%v want %v", c.name, c.slotTop, c.slot, c.h, got, c.want)
		}
	}
}

// A raster's bitmap is made at load of its width and as many rows as a
// screen shows; a draw whose source it holds draws from it, one to one on
// whole device px, scaled mid-zoom; a draw past it asks for its own rows.
func TestARasterDrawsFromTheBitmapThatHoldsIt(t *testing.T) {
	frame0 := PreviewFrame{Scale: 1.5, ScrollY: 10}
	if got := BitmapRows(frame0, 90, 3); got != (10+90/1.5*1.5)*3 {
		t.Errorf("rows a box shows = %v", got)
	}
	c := BitmapCrop(600, 12000, 1440)
	if c != (Crop{0, 0, 600, 1440}) {
		t.Fatalf("crop at load = %+v", c)
	}
	if got := BitmapCrop(600, 900, 1440); got.H != 900 {
		t.Errorf("a crop runs past the raster: %+v", got)
	}
	frame := PreviewFrame{Scale: 1.5, ScrollY: 10.3}
	rest, _ := PreviewRasterDraw(frame, 200, 4000, 3, 575.5, 0.25, 120, 90, 6)
	bd, ok := rest.From(c, 2)
	if !ok || bd.SY != rest.SY || bd.DX != 575.5 || bd.DY != 6.5 || bd.DW != rest.DW {
		t.Errorf("a draw at rest = %+v, %v: want it on whole device px", bd, ok)
	}
	one, _ := PreviewRasterDraw(frame, 200, 4000, 1.5, 575.5, 0.25, 120, 90, 6)
	if bd, _ := one.From(c, 1); bd.DX != 576 || bd.DY != 6 {
		t.Errorf("at one px a raster px: %+v", bd)
	}
	mid := rest
	mid.DW, mid.DH, mid.DX = rest.DW*1.2, rest.DH*1.2, 575.3
	if bd, ok := mid.From(c, 2); !ok || bd.DX != 575.3 {
		t.Errorf("a draw mid-zoom = %+v, %v: want it scaled where it falls", bd, ok)
	}
	low := RasterDraw{SY: 1400, SH: 100, SW: 600, DW: 300, DH: 50}
	if _, ok := low.From(c, 2); ok {
		t.Error("a draw past the bitmap's rows is served from it")
	}
	if got := low.CropFor(600, 12000); got != (Crop{0, 1400, 600, 150}) {
		t.Errorf("the crop asked for = %+v", got)
	}
	// A raster that kept only its bitmap draws the rows it holds, where
	// they fall, while it is made again.
	part := RasterDraw{SY: 1400, SH: 100, SW: 600, DY: 20, DW: 300, DH: 50}
	if got, ok := part.Within(Crop{0, 0, 600, 1440}); !ok || got != (RasterDraw{SX: 0, SY: 1400, SW: 600, SH: 40, DX: 0, DY: 20, DW: 300, DH: 20}) {
		t.Errorf("the rows a bitmap holds = %+v, %v", got, ok)
	}
	if _, ok := low.Within(Crop{0, 0, 600, 1000}); ok {
		t.Error("a bitmap holding none of a draw's rows draws them")
	}
}
