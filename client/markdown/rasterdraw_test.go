package markdown

import "testing"

// A rendered raster is drawn at the frame's scale whatever the box's width, so
// growing the box reveals more instead of stretching the letters; the box
// clips a wider raster and leaves a margin beside a narrower one.
func TestPreviewRasterDrawScaleIsTheFrames(t *testing.T) {
	const rasterW, rasterH = 192.0, 4000.0
	for _, c := range []struct {
		name      string
		w         float64
		wantSW    float64 // raster px shown: the raster clipped to the box
		wantSlack float64 // box px right of the raster: the margin
	}{
		{"narrower box clips", 150, 150, 0},
		{"exact box", 192, 192, 0},
		{"wider box leaves a margin", 250, 192, 58},
	} {
		f := PreviewFrameOf(c.w, 1.0, 1.0, 0, 0)
		d, ok := PreviewRasterDraw(f, rasterW, rasterH, 1, 10, 20, c.w, 100, 8)
		if !ok {
			t.Fatalf("%s: not drawn", c.name)
		}
		if !almost(d.DW/d.SW, 1.0) || !almost(d.DH/d.SH, 1.0) {
			t.Errorf("%s: drawn scale = %v x %v, want the frame's 1", c.name, d.DW/d.SW, d.DH/d.SH)
		}
		if !almost(d.SW, c.wantSW) || !almost(c.w-d.DW, c.wantSlack) {
			t.Errorf("%s: sw %v margin %v, want %v %v", c.name, d.SW, c.w-d.DW, c.wantSW, c.wantSlack)
		}
		// Below the banner, as tall as the box allows.
		if d.SX != 0 || d.SY != 0 || d.DX != 10 || d.DY != 28 || !almost(d.SH, 92) || !almost(d.DH, 92) {
			t.Errorf("%s: draw = %+v, want source (0,0), dest (10, 28), 92 tall", c.name, d)
		}
	}

	// content_zoom stays the owner of bigger letters: scale 2 shows half the
	// raster in the same box, twice the size.
	f := PreviewFrameOf(150, 1.0, 2.0, 0, 0)
	d, _ := PreviewRasterDraw(f, rasterW, rasterH, 1, 0, 0, 150, 100, 0)
	if !almost(d.DW/d.SW, 2) || !almost(d.SW, 75) || !almost(d.SH, 50) {
		t.Errorf("content zoom 2: %+v, want scale 2 over a 75x50 source", d)
	}
}

// The stored TextX/TextY place the scroll on the raster, and a scroll
// past it does not draw.
func TestPreviewRasterDrawHonoursTheStoredScroll(t *testing.T) {
	f := PreviewFrameOf(100, 1.0, 1.0, 4, 30)
	d, ok := PreviewRasterDraw(f, 192, 120, 1, 0, 0, 100, 200, 0)
	if !ok || d.SX != 4 || d.SY != 30 {
		t.Fatalf("scroll: %+v %v, want source from (4, 30)", d, ok)
	}
	if !almost(d.SH, 90) || !almost(d.DH, 90) {
		t.Errorf("a scroll near the raster's bottom draws only what is there: %+v", d)
	}
	for _, sy := range []int64{120, 500, -1} {
		if _, ok := PreviewRasterDraw(PreviewFrameOf(100, 1, 1, 0, sy), 192, 120, 1, 0, 0, 100, 200, 0); ok {
			t.Errorf("scrollY %d: drew a scroll past the raster", sy)
		}
	}
}

// A raster made at the frame's scale is drawn one to one; a stand-in made at
// another scale is drawn at the frame's.
func TestPreviewRasterDrawReadsTheRastersScale(t *testing.T) {
	f := PreviewFrameOf(150, 1.0, 1.5, 0, 6)
	for _, rs := range []float64{1.5, 1} {
		d, ok := PreviewRasterDraw(f, 192, 4000, rs, 0, 0, 150, 90, 0)
		if !ok || !almost(d.SY, 6*rs) || !almost(d.SW, 100*rs) || !almost(d.DW, 150) || !almost(d.DH, 90) {
			t.Errorf("raster at %v: %+v, want 100x60 logical px from y 6 drawn 150x90", rs, d)
		}
	}
}

// A press on a rendered preview opens the link drawn under it: the point maps
// back through the crop the paint drew, so the scroll and the scale move the
// link's rect exactly as they move its letters.
func TestRenderedLinkAt(t *testing.T) {
	links := []RenderedLink{
		{X: 20, Y: 40, W: 60, H: 20, Href: "https://example.com/"},
		{X: 20, Y: 100, W: 60, H: 20, Href: "mailto:a@example.com"},
	}
	// Raster made at 2 px per logical px, shown at scale 2 (so 1:1 on
	// screen), scrolled 10 logical px down, at dest (100, 200).
	d := RasterDraw{SX: 0, SY: 20, SW: 200, SH: 200, DX: 100, DY: 200, DW: 200, DH: 200}
	for _, c := range []struct {
		name   string
		px, py float64
		want   string
		wantOK bool
	}{
		{"on the link", 100 + 30, 200 + 30, "https://example.com/", true},
		{"beside it", 100 + 5, 200 + 30, "", false},
		{"an address no click opens is no link", 100 + 30, 200 + 90, "", false},
		{"outside the crop", 100 + 30, 200 + 250, "", false},
		{"above the crop, where the scroll hid it", 100 + 30, 199, "", false},
	} {
		got, ok := RenderedLinkAt(d, links, c.px, c.py)
		if got != c.want || ok != c.wantOK {
			t.Errorf("%s: RenderedLinkAt = %q %v, want %q %v", c.name, got, ok, c.want, c.wantOK)
		}
	}
	// Drawn at half the size, the same link is half as far in.
	half := RasterDraw{SX: 0, SY: 0, SW: 200, SH: 200, DX: 0, DY: 0, DW: 100, DH: 100}
	if got, ok := RenderedLinkAt(half, links, 25, 25); !ok || got != "https://example.com/" {
		t.Errorf("half scale: %q %v, want the link", got, ok)
	}
	if _, ok := RenderedLinkAt(half, links, 50, 25); ok {
		t.Errorf("half scale: past the link's right edge still hit it")
	}
	// The screen rect a link is drawn in maps back onto it.
	x, y := d.ToScreen(20, 40)
	if x != 100+20 || y != 200+20 {
		t.Errorf("ToScreen = %v,%v, want 120,220", x, y)
	}
}

func TestOpensBelow(t *testing.T) {
	for href, want := range map[string]bool{
		"https://example.com/": true,
		"http://example.com/":  true,
		"mailto:a@example.com": false,
		"javascript:alert(1)":  false,
		"":                     false,
	} {
		if OpensBelow(href) != want {
			t.Errorf("OpensBelow(%q) = %v, want %v", href, !want, want)
		}
	}
}
