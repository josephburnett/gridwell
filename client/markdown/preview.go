package markdown

// The scale, scroll and baseline math for a markdown tile's preview and its
// raw-text mode. It is outside the canvas painter so go test executes it, and
// so preview, descent and the editing <textarea> place lines identically.

import (
	"math"
	"strings"
)

// PreviewFrame is a markdown preview's scale and scroll offset.
type PreviewFrame struct {
	Scale            float64
	ScrollX, ScrollY float64
	// ContentW is the tile's inner width over Scale, so the painter only
	// scales the ops back up.
	ContentW float64
}

// PreviewBodyLinePx is 14px body times 1.35 line spacing, rounded up.
const PreviewBodyLinePx = 19.0

// PreviewFrameOf keeps the type size constant, so the font never follows
// grid zoom and the tile reveals more of the doc as it grows. content_zoom
// is the one owner of making text bigger.
func PreviewFrameOf(innerW, fixedScale, contentZoom float64, storedX, storedY int64) PreviewFrame {
	s := fixedScale * contentZoom
	if s <= 0 {
		s = fixedScale
	}
	return PreviewFrame{
		Scale:    s,
		ScrollX:  float64(storedX),
		ScrollY:  float64(storedY),
		ContentW: innerW / s,
	}
}

// RasterDraw is one drawImage call: a source rect in the raster's own px and
// the dest rect on canvas.
type RasterDraw struct {
	SX, SY, SW, SH float64
	DX, DY, DW, DH float64
}

// PreviewRasterDraw crops a raster of rasterW by rasterH logical px, made at
// rasterScale px per logical px (see PreviewSVG), into the box below
// topInset, at frame.Scale and never at the box's width over the raster's, so
// the letters keep their size whatever width the raster was made at: the box
// clips a wider raster and leaves a margin beside a narrower one. False means
// the scroll is past the raster.
func PreviewRasterDraw(frame PreviewFrame, rasterW, rasterH, rasterScale, x, y, w, h, topInset float64) (RasterDraw, bool) {
	s := frame.Scale
	sx, sy := frame.ScrollX, frame.ScrollY
	if s <= 0 || sx < 0 || sy < 0 || sx >= rasterW || sy >= rasterH {
		return RasterDraw{}, false
	}
	sw := math.Min(w/s, rasterW-sx)
	sh := math.Min((h-topInset)/s, rasterH-sy)
	if sw <= 0 || sh <= 0 {
		return RasterDraw{}, false
	}
	return RasterDraw{
		SX: sx * rasterScale, SY: sy * rasterScale, SW: sw * rasterScale, SH: sh * rasterScale,
		DX: x, DY: y + topInset, DW: sw * s, DH: sh * s,
	}, true
}

// Crop is a region of a raster in its px.
type Crop struct{ X, Y, W, H float64 }

// bitmapGrowth is how much more than its box shows a bitmap holds, so the
// box growing in a zoom, to the next width bucket's ninth and past, keeps
// drawing from it.
const bitmapGrowth = 1.5

// BitmapRows is how many rows of a raster made at rasterScale a box boxH px
// tall (below its inset) shows under frame, and the growth.
func BitmapRows(frame PreviewFrame, boxH, rasterScale float64) float64 {
	if frame.Scale <= 0 {
		return 0
	}
	return (frame.ScrollY + boxH/frame.Scale*bitmapGrowth) * rasterScale
}

// BitmapCrop is the region of a raster naturalW by naturalH px a bitmap is
// made of when it loads: its width, and its rows from the top, as many as
// its box shows (BitmapRows).
func BitmapCrop(naturalW, naturalH, rows float64) Crop {
	return Crop{0, 0, naturalW, math.Min(naturalH, math.Ceil(rows))}
}

// CropFor is the region of a raster naturalW by naturalH px a bitmap for d
// is made of when the one it has does not hold d's source: its width, and
// d's rows and the growth, whole px.
func (d RasterDraw) CropFor(naturalW, naturalH float64) Crop {
	y := math.Floor(d.SY)
	return Crop{0, y, naturalW, math.Min(math.Ceil(d.SY+d.SH*bitmapGrowth), naturalH) - y}
}

// From is d drawn from a bitmap of the region c, false when d's source is
// not wholly in c. A draw one to one at dpr device px a raster px lands on
// whole device px, where the bitmap's px are the screen's, as the image's
// would be, rather than resampled half a px over.
func (d RasterDraw) From(c Crop, dpr float64) (RasterDraw, bool) {
	if c.W <= 0 || c.H <= 0 || d.SX < c.X || d.SY < c.Y || d.SX+d.SW > c.X+c.W || d.SY+d.SH > c.Y+c.H {
		return d, false
	}
	d.SX, d.SY = d.SX-c.X, d.SY-c.Y
	if dpr > 0 && math.Abs(d.SW-d.DW*dpr) < 1e-6 && math.Abs(d.SH-d.DH*dpr) < 1e-6 {
		d.DX, d.DY = math.Round(d.DX*dpr)/dpr, math.Round(d.DY*dpr)/dpr
	}
	return d, true
}

// Within is the part of d whose source lies in c, drawn from a bitmap of c
// where it falls: what a raster that kept only its bitmap draws while it is
// made again. False when c holds none of it.
func (d RasterDraw) Within(c Crop) (RasterDraw, bool) {
	x0, y0 := math.Max(d.SX, c.X), math.Max(d.SY, c.Y)
	x1, y1 := math.Min(d.SX+d.SW, c.X+c.W), math.Min(d.SY+d.SH, c.Y+c.H)
	if x1 <= x0 || y1 <= y0 || d.SW <= 0 || d.SH <= 0 {
		return d, false
	}
	kx, ky := d.DW/d.SW, d.DH/d.SH
	return RasterDraw{SX: x0 - c.X, SY: y0 - c.Y, SW: x1 - x0, SH: y1 - y0,
		DX: d.DX + (x0-d.SX)*kx, DY: d.DY + (y0-d.SY)*ky, DW: (x1 - x0) * kx, DH: (y1 - y0) * ky}, true
}

// ToScreen is where the raster px (rx, ry) lands on screen under d.
func (d RasterDraw) ToScreen(rx, ry float64) (float64, float64) {
	return d.DX + (rx-d.SX)*d.DW/d.SW, d.DY + (ry-d.SY)*d.DH/d.SH
}

// RenderedLink is one line box of a link in a rendered document's raster, in
// the raster's px, and the address it names.
type RenderedLink struct {
	X, Y, W, H float64
	Href       string
}

// RenderedLinkAt is the address a press at the screen point (px, py) opens,
// on a link in what d drew: false outside the crop, beside every link, or on
// one no click opens.
func RenderedLinkAt(d RasterDraw, links []RenderedLink, px, py float64) (string, bool) {
	if d.DW <= 0 || d.DH <= 0 || px < d.DX || py < d.DY || px >= d.DX+d.DW || py >= d.DY+d.DH {
		return "", false
	}
	rx, ry := d.SX+(px-d.DX)*d.SW/d.DW, d.SY+(py-d.DY)*d.SH/d.DH
	for _, l := range links {
		if rx >= l.X && rx < l.X+l.W && ry >= l.Y && ry < l.Y+l.H && OpensBelow(l.Href) {
			return l.Href, true
		}
	}
	return "", false
}

// OpensBelow is whether a click on a rendered link opens its address below:
// an http or https one does, and every other is inert, since the app page is
// never navigated.
func OpensBelow(href string) bool {
	return strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://")
}

// bannerMaxFontPx is the largest a name's banner letters; the band is 4 px
// taller.
const bannerMaxFontPx = 16.0

// BannerGeom clamps a tile's banner font to 9 to 16 screen px for a tile h
// tall with ih inside its border; the text preview reads the same formula.
func BannerGeom(h, ih float64) (fontPx, bannerH float64, shown bool) {
	fontPx = min(max(h*0.14, 9), bannerMaxFontPx)
	if fontPx*1.4 > ih {
		return fontPx, 0, false
	}
	return fontPx, fontPx + 4, true
}

// PreviewBodyShown is whether a text preview h px tall shows a body line under
// whatever banner it wears, so its paint reads the body: known from the size
// alone, before the banner is laid out.
func PreviewBodyShown(h, scale float64) bool {
	return PreviewContentVisible(h-bannerMaxFontPx-4, scale)
}

// PreviewContentVisible drops to the alt-text banner alone below one body line
// of space, mirroring the door's previewCell >= 0.5 gate. availH is the inner
// height minus the banner.
func PreviewContentVisible(availH, scale float64) bool {
	return availH >= PreviewBodyLinePx*scale
}

// RawTextSlot matches the editing <textarea>'s CSS line boxes to the pixel.
type RawTextSlot struct {
	Slot     float64 // line advance, in scaled px
	Baseline float64 // alphabetic-baseline offset from a slot's top
	Top0     float64 // top of the first line's slot, in scaled px
}

// RawTextLineSlot follows CSS: a line box is fontPx × lineHeightMul tall, the
// font's content area is centered in it, and the alphabetic baseline sits one
// ascent below that area's top.
func RawTextLineSlot(fontPx, lineHeightMul, scale, pad, scrollY, asc, desc float64) RawTextSlot {
	slot := fontPx * lineHeightMul * scale
	return RawTextSlot{
		Slot:     slot,
		Baseline: (slot-(asc+desc))/2 + asc,
		Top0:     (pad - scrollY) * scale,
	}
}

// RawTextLineVisible takes slotTop in pane-local px, y down, against the
// visible band [0, h).
func RawTextLineVisible(slotTop, slot, h float64) bool {
	return slotTop+slot > 0 && slotTop < h
}
