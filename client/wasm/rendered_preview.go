//go:build js && wasm

package main

import (
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"syscall/js"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/errsurface"
	"github.com/josephburnett/gridwell/client/markdown"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/client/preview"
	"github.com/josephburnett/gridwell/client/rasterprev"
	"github.com/josephburnett/gridwell/client/traceevent"
)

// Rendered grid previews: a text tile whose stored text_mode is "rendered"
// previews as the rendered document, so how you leave a tile is how it
// presents from outside. textedit.RenderedHTML holds the one rendering, and this
// rasterizes its output through an SVG foreignObject image, which holds no
// form control (markdown.PictureXHTML). Rasterization is async, so raw source
// paints until the tile's first image decodes. rasterprev.Cache owns every
// caching decision, and preview.LoadImage the image load.

// renderedPreviewMaxH caps the rasterized document height in CSS px. Beyond
// it a preview falls back to raw source: previews are a glance, not a
// reader.
const renderedPreviewMaxH = 4000.0

// rasterBuildMs is what one paint spends making rendered previews' pictures
// (rasterprev.Cache.SetBuildBudget), a third of a frame.
const rasterBuildMs = 6.0

// xhtmlOf is html written as XML through the DOM: the SVG foreignObject is
// an XML context, and goldmark's HTML5 output is not well-formed XML.
func xhtmlOf(html string) string {
	div := js.Global().Get("document").Call("createElement", "div")
	div.Set("innerHTML", html)
	return js.Global().Get("XMLSerializer").New().Call("serializeToString", div).String()
}

// svgRasterizer is rasterprev.Rasterizer's only implementation. rows is how
// many rows of the next raster its box can show, which its bitmap holds.
type svgRasterizer struct{ rows float64 }

// Rasterize loads svg through preview.LoadImage and makes its bitmap, of
// the rows its box shows (rows), before the raster is ready.
func (s *svgRasterizer) Rasterize(svg string, onReady func(rasterprev.Raster), onError func()) {
	blob := js.Global().Get("Blob").New(js.ValueOf([]any{svg}), js.ValueOf(map[string]any{"type": "image/svg+xml"}))
	rows := s.rows
	preview.LoadImage(blob, func(img *preview.JSImage) {
		r := &svgRaster{JSImage: img, svg: svg, bitmap: js.Undefined()}
		r.makeBitmap(markdown.BitmapCrop(img.Val().Get("naturalWidth").Float(), img.Val().Get("naturalHeight").Float(), rows))
		onReady(r)
	}, onError)
}

// svgRaster is a loaded SVG image and the svg it was made of, for
// paintedText and its links, and a bitmap of the rows its box shows, which
// every draw it holds draws (markdown.RasterDraw.From): a canvas lays an SVG
// image's document out again and rasterizes it for each new image and each
// size it is drawn at, every paint of a zoom. The bitmap is a canvas, not an
// ImageBitmap, which drops subpixel text.
type svgRaster struct {
	*preview.JSImage
	svg    string
	links  []markdown.RenderedLink // nil until measured
	bitmap js.Value                // a canvas of crop, or undefined
	crop   markdown.Crop
}

// svgImageHeld is what a loaded SVG image of a rendered document holds in
// the renderer, whatever its width: 120 of them, 64 or 512 px wide and 4000
// tall, held 260 to 313 MB in the e2e gate's Chromium (2026-12-18), where
// their pixels would be 123 MB or 983 MB.
const svgImageHeld = 2 << 20

// Bytes is the svg, the image loaded from it until it is shed, and the
// bitmap.
func (r *svgRaster) Bytes() int {
	n := len(r.svg) + int(r.crop.W*r.crop.H)*4
	if r.JSImage.Truthy() {
		n += svgImageHeld
	}
	return n
}

// Truthy is whether r draws: its image, or once shed its bitmap.
func (r *svgRaster) Truthy() bool { return r.JSImage.Truthy() || r.bitmap.Truthy() }

// Shed lets the image go and keeps the bitmap (rasterprev.Shedder).
func (r *svgRaster) Shed() { r.JSImage.Revoke() }

// Revoke closes the bitmap with the image.
func (r *svgRaster) Revoke() {
	r.setBitmap(js.Undefined(), markdown.Crop{})
	r.JSImage.Revoke()
}

func (r *svgRaster) setBitmap(bm js.Value, c markdown.Crop) {
	if r.bitmap.Truthy() {
		r.bitmap.Set("width", 0)
		r.bitmap.Set("height", 0)
	}
	r.bitmap, r.crop = bm, c
}

// makeBitmap draws c of r's image once into a canvas of its own, r's
// bitmap from then on.
func (r *svgRaster) makeBitmap(c markdown.Crop) {
	bm := js.Global().Get("document").Call("createElement", "canvas")
	bm.Set("width", c.W)
	bm.Set("height", c.H)
	bm.Call("getContext", "2d").Call("drawImage", r.Val(), c.X, c.Y, c.W, c.H, 0, 0, c.W, c.H)
	r.setBitmap(bm, c)
}

// drawRaster draws d of r on ctx from its bitmap when that holds d's
// source, else from the image, and makes the bitmap d's rows. A shed r
// draws the rows its bitmap holds and reports false: it is to be made again.
func drawRaster(ctx js.Value, r *svgRaster, d markdown.RasterDraw, dpr float64) bool {
	if bd, ok := d.From(r.crop, dpr); ok && r.bitmap.Truthy() {
		ctx.Call("drawImage", r.bitmap, bd.SX, bd.SY, bd.SW, bd.SH, bd.DX, bd.DY, bd.DW, bd.DH)
		return true
	}
	if !r.JSImage.Truthy() {
		if bd, ok := d.Within(r.crop); ok && r.bitmap.Truthy() {
			ctx.Call("drawImage", r.bitmap, bd.SX, bd.SY, bd.SW, bd.SH, bd.DX, bd.DY, bd.DW, bd.DH)
		}
		return false
	}
	ctx.Call("drawImage", r.Val(), d.SX, d.SY, d.SW, d.SH, d.DX, d.DY, d.DW, d.DH)
	if c := d.CropFor(r.Val().Get("naturalWidth").Float(), r.Val().Get("naturalHeight").Float()); c.W > 0 && c.H > 0 {
		r.makeBitmap(c)
	}
	return true
}

// renderedLinks are the line boxes of the raster's links, in its px: the svg
// laid out once more, inline and hidden, by the engine that rasterized it,
// on the first press that asks, since an image tells nothing of its layout.
func (r *svgRaster) renderedLinks(doc js.Value) []markdown.RenderedLink {
	if r.links != nil {
		return r.links
	}
	r.links = []markdown.RenderedLink{}
	host := doc.Call("createElement", "div")
	host.Call("setAttribute", "style", "position:fixed;left:0;top:0;width:0;height:0;overflow:hidden;visibility:hidden")
	host.Set("innerHTML", r.svg)
	doc.Get("body").Call("appendChild", host)
	defer host.Call("remove")
	origin := host.Get("firstElementChild").Call("getBoundingClientRect")
	ox, oy := origin.Get("left").Float(), origin.Get("top").Float()
	anchors := host.Call("querySelectorAll", "a")
	for i := 0; i < anchors.Length(); i++ {
		el := anchors.Index(i)
		href := el.Get("href").String()
		boxes := el.Call("getClientRects")
		for j := 0; j < boxes.Length(); j++ {
			b := boxes.Index(j)
			r.links = append(r.links, markdown.RenderedLink{
				X: b.Get("left").Float() - ox, Y: b.Get("top").Float() - oy,
				W: b.Get("width").Float(), H: b.Get("height").Float(), Href: href,
			})
		}
	}
	return r.links
}

// previewDraw is what a paint drew of a text's rendered preview on a pane's
// grid: the raster and its crop, which a press on the tile reads for the
// link under it.
type previewDraw struct {
	raster *svgRaster
	draw   markdown.RasterDraw
}

// previewDrawKey keys a.views.previewDraws: a tile on a pane's grid.
func previewDrawKey(paneID, tileID string) string { return paneID + "\x00" + tileID }

// renderedLinkAt is the address of the link the last paint drew under (sx,
// sy) in tile n's preview on pane p's grid; false on none.
func (a *App) renderedLinkAt(p *pane.Pane, n *gridwellv1.Tile, sx, sy float64) (string, bool) {
	pd, ok := a.views.previewDraws[previewDrawKey(p.ID, n.Id)]
	if !ok {
		return "", false
	}
	return markdown.RenderedLinkAt(pd.draw, pd.raster.renderedLinks(a.doc), sx, sy)
}

// drawRenderedPreview crops tile n's raster into the box (see
// markdown.PreviewRasterDraw), kicking an async rasterization on a miss. The
// raster is made in the device px the frame draws it in. While it runs,
// rasterprev.Cache answers with a neighbouring width's raster; nil means it
// has none, and the caller paints raw source.
func (a *App) drawRenderedPreview(n *gridwellv1.Tile, frame markdown.PreviewFrame,
	x, y, w, h, topInset float64) *previewDraw {
	bucket := rasterprev.Bucket(frame.ContentW)
	k := rasterprev.Key{
		TileID: n.Id,
		Bytes:  a.c.BodyGen(rpc.ContentID(n)),
		Bucket: bucket,
		Scale:  frame.Scale * a.win.Get("devicePixelRatio").Float(),
		Org:    markdown.IsOrg(n.AltText),
		Theme:  a.themeName.String(),
	}
	a.views.rasterizer.rows = markdown.BitmapRows(frame, h-topInset, k.Scale)
	r, made, _ := a.views.renderedPrev.Ensure(k, func() (string, bool) {
		body, ok := a.tileBody(n)
		if !ok {
			return "", false // blob fetch in flight; the raw path warms it too
		}
		return markdown.PreviewSVG(a.views.renderedHTML.Picture(n, k.Bytes, body), bucket, renderedPreviewMaxH, k.Scale, a.pal), true
	}, func() { a.scheduleDraw(traceevent.WhyRaster) })
	sr, ok := r.(*svgRaster)
	if !ok {
		return nil
	}
	a.see(func(e *e2e) { e.lastRasterSVG = sr.svg })
	d, ok := markdown.PreviewRasterDraw(frame, made.Bucket, renderedPreviewMaxH, made.Scale, x, y, w, h, topInset)
	if !ok {
		return nil
	}
	if !drawRaster(a.cctx, sr, d, a.win.Get("devicePixelRatio").Float()) && made == k {
		a.views.renderedPrev.Remake(k)
	}
	a.noteTextPreview(n.Id, &d, made.Bucket)
	return &previewDraw{sr, d}
}

// textPreview is e2e attribution, read by the textPreviews testhook: the last preview
// a text tile painted, and how often raw source painted after a raster had.
type textPreview struct {
	draw           *markdown.RasterDraw // nil for raw source
	rasterW        float64
	sawRaster      bool
	rawAfterRaster int
}

func (a *App) noteTextPreview(tileID string, d *markdown.RasterDraw, rasterW float64) {
	a.see(func(e *e2e) {
		f := e.textPreviews[tileID]
		f.draw, f.rasterW = d, rasterW
		if d != nil {
			f.sawRaster = true
		} else if f.sawRaster {
			f.rawAfterRaster++
		}
		e.textPreviews[tileID] = f
	})
}

// renderedRasterFailed is rasterprev.Cache's verdict on a document that never
// became a picture. The cache settles that key, so this fires once per
// (tile, version, width bucket) rather than once per draw.
func (a *App) renderedRasterFailed(tileID string) {
	a.reportErr(errsurface.Error, "rendered-preview:"+tileID,
		"rendered preview could not be drawn — showing source")
}
