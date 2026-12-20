//go:build js && wasm

package main

import (
	"fmt"
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"math"
	"strconv"
	"strings"
	"syscall/js"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/cache"
	"github.com/josephburnett/gridwell/client/contentrow"
	"github.com/josephburnett/gridwell/client/contentzoom"
	"github.com/josephburnett/gridwell/client/fileinfo"
	"github.com/josephburnett/gridwell/client/markdown"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/client/textedit"
	"github.com/josephburnett/gridwell/client/theme"
)

// Paints text tiles on the canvas: the raw monospace source, soft-wrapped
// like the editing textarea. The styled rendered view is a sanitized-HTML
// overlay div, in rendered_overlay.go.

// textContentWidth is the logical width raw text wraps at for pane
// p. The pane's own width is what reflows the doc to it; a fixed width would
// lay it out wider than a split pane. The painter and the textarea sizing
// both read this one width, so an unfocused raw pane is a scaled copy rather
// than a re-wrap; a rendered one reads renderedContentWidth.
func (a *App) textContentWidth(p *pane.Pane) float64 {
	_, _, w, _ := textInnerBox(a.paneRect(p.ID))
	// The wrap width the layout runs at, which textScaleFor blows back up, so
	// zooming re-wraps lines to keep filling the pane.
	return w / a.textScaleFor(p)
}

// renderedContentWidth is textContentWidth less the rendered overlay's
// scrollbar gutter: the width a pane's rendered document lays out at, its
// raster's and its overlay's alike.
func (a *App) renderedContentWidth(p *pane.Pane) float64 {
	a.ensureRenderedView() // measures the gutter
	_, _, w, _ := textInnerBox(a.paneRect(p.ID))
	return (w - a.overlays.renderedGutter) / a.textScaleFor(p)
}

// drawMarkdownInPane renders a text document in the pane descended into it,
// on that pane's own TextScroll so split panes scroll independently. The
// focused pane is covered by its overlay once the overlay has content; every
// other descended pane paints on canvas, because HTML cannot be painted
// here.
func (a *App) drawMarkdownInPane(p *pane.Pane, n *gridwellv1.Tile, x, y, w, h float64) {
	scale := a.textScaleFor(p)
	originX := x - p.TextScrollX*scale
	originY := y - p.TextScrollY*scale

	withClip(a.cctx, x, y, w, h, func() {
		row, s := a.contentRow(n)
		if s != contentrow.Ready {
			row = n
		}
		mode := textedit.DecideDescent(row, a.tileReadOnly(n), p.TextMode).Mode
		if textedit.FileView(mode) {
			// The view is the focused pane's overlay; any other pane shows
			// the file's preview, which reads nothing.
			if p.ID == a.tree.Focus && a.fileInfoHeld(n) == cache.HeldDark {
				a.drawDarkMark(p, n.Id, x, y, w, h, a.pal.FileInnerBg)
				return
			}
			lines := a.drawMarkdownText(a.cctx, filePreview(row), x, y, a.textContentWidth(p), h, scale, 0, markdown.WrapRawText)
			a.see(func(e *e2e) { e.paintedText["pane:"+p.ID] = strings.Join(lines, "\n") })
			return
		}
		// Neither overlay is shown over the dark mark, focused or not.
		if a.bodyHeld(n) == cache.HeldDark {
			a.drawDarkMark(p, n.Id, x, y, w, h, a.pal.FileInnerBg)
			return
		}
		ready := a.overlays.textareaReady
		if mode == rpc.TextModeRendered {
			ready = a.overlays.renderedReady
		}
		// textedit.CanvasHiddenByOverlay is the one owner of "canvas paints
		// or overlay covers", and the ready guard keeps the canvas painting
		// through the loading race.
		if !textedit.CanvasHiddenByOverlay(p.ID == a.tree.Focus, ready, a.overlayParked(p)) {
			// A rendered-mode pane the overlay is not covering paints the
			// rendered raster: the pane must not flip to raw source just
			// because focus moved. Raw is only the raster's loading frame.
			if mode == rpc.TextModeRendered {
				frame := markdown.PreviewFrame{
					Scale:    scale,
					ScrollX:  p.TextScrollX,
					ScrollY:  p.TextScrollY,
					ContentW: a.renderedContentWidth(p),
				}
				if a.drawRenderedPreview(n, frame, x, y, w, h, 0) != nil {
					a.see(func(e *e2e) {
						e.renderedPanePaints[n.Id]++
						e.paintedText["pane:"+p.ID] = "raster:" + e.lastRasterSVG
					})
					return
				}
			}
			if body, ok := a.tileBody(n); ok {
				lines := a.drawMarkdownText(a.cctx, string(body), originX, originY,
					a.textContentWidth(p), h+p.TextScrollY*scale, scale, 0, a.memoWrap(n))
				a.noteTextPreview(n.Id, nil, 0)
				a.see(func(e *e2e) { e.paintedText["pane:"+p.ID] = strings.Join(lines, "\n") })
			}
		} else {
			a.tileBody(n) // warm the cache so the overlay has content when shown
		}
	})
}

// drawMarkdownNode renders a text tile as a grid preview at constant
// scale, so the type size never follows grid zoom, the doc wraps to the
// tile's width, and the stored TextX/TextY are its scroll. The preview
// follows the tile's stored text_mode, and raw source covers the async gap
// before its first raster. It answers the raster it drew, nil for none.
func (a *App) drawMarkdownNode(n *gridwellv1.Tile, x, y, w, h float64, selected bool, fam theme.Family, dashed bool) *previewDraw {
	var drawn *previewDraw
	frame := markdown.PreviewFrameOf(w, textFixedScale, contentzoom.Of(n.GetContentZoom()), n.TextX, n.TextY)
	scale, scrollX, scrollY := frame.Scale, frame.ScrollX, frame.ScrollY

	withClip(a.cctx, x, y, w, h, func() {
		fillRectC(a.cctx, x, y, w, h, a.pal.FileInnerBg)

		// Content starts below the banner band, on markdown.BannerGeom's shared
		// formula, so the alt text never overprints the first line.
		topInset := 0.0
		if n.GetAltText() != "" {
			if _, bannerH, shown := markdown.BannerGeom(h, h-2*tileBorderPx); shown {
				topInset = bannerH
			}
		}
		if row, _ := a.contentRow(n); row.GetTextPresentation() == rpc.TextPresentationInfo {
			// A file that renders as nothing has no body to read: its preview is
			// what its row says.
			lines := a.drawMarkdownText(a.cctx, fileinfo.Preview(row), x, y+topInset,
				frame.ContentW, h-topInset, scale, 0, markdown.WrapRawText)
			a.see(func(e *e2e) { e.paintedText[n.Id] = strings.Join(lines, "\n") })
		} else if markdown.PreviewContentVisible(h-topInset, scale) {
			if n.TextMode == rpc.TextModeRendered {
				drawn = a.drawRenderedPreview(n, frame, x, y, w, h, topInset)
				if drawn != nil {
					a.see(func(e *e2e) { e.paintedText[n.Id] = "raster:" + e.lastRasterSVG })
				}
			}
			if drawn == nil {
				if body, ok := a.tileBody(n); ok {
					lines := a.drawMarkdownText(a.cctx, string(body),
						x-scrollX*scale, y+topInset-scrollY*scale,
						frame.ContentW, h-topInset+scrollY*scale, scale, 0, a.memoWrap(n))
					a.noteTextPreview(n.Id, nil, 0)
					a.see(func(e *e2e) { e.paintedText[n.Id] = strings.Join(lines, "\n") })
				} else if a.bodyHeld(n) == cache.HeldDark {
					a.drawDarkMark(nil, n.Id, x, y+topInset, w, h-topInset, a.pal.FileInnerBg)
				}
			}
		}
	})

	a.strokeTileFrame(a.cctx, x, y, w, h, a.pal.Family(fam).Line, dashed, selected)
	return drawn
}

// filePreview is a file's name over its preview (fileinfo.Preview).
func filePreview(row *gridwellv1.Tile) string { return row.GetAltText() + "\n" + fileinfo.Preview(row) }

// markdownStyle is the raw-text painter's font, spacing and color in logical
// pixels, before scale. The soft-wrap painter and the textarea sizing read
// it.
type markdownStyle struct {
	codePx    float64
	pad       float64
	monospace string
	textColor string
}

func (a *App) defaultMarkdownStyle() markdownStyle {
	return markdownStyle{
		codePx:    13,
		pad:       6,
		monospace: `ui-monospace, "SF Mono", Menlo, Consolas, monospace`,
		textColor: a.pal.TextFg,
	}
}

func setFont(c js.Value, sizePx float64, family string, bold bool) {
	c.Set("font", canvasStr(fontSpec(sizePx, family, bold)))
}

// fontSpec is the one canvas font string, so a measured font and the drawn
// one cannot drift apart.
func fontSpec(sizePx float64, family string, bold bool) string {
	weight := "normal"
	if bold {
		weight = "bold"
	}
	return fmt.Sprintf("normal %s %.2fpx %s", weight, max(sizePx, 1), family)
}

// rawTextLineHeight is the line-advance multiple for raw monospace source,
// shared by the canvas painter and the editing textarea so the two render
// line-for-line identically whether or not the pane has focus.
const rawTextLineHeight = 1.35

// drawMarkdownText paints src as raw monospace text at the given scale. It
// soft-wraps to the same columns the editing textarea shows: the font is
// monospace, so the budget is a pure column count and the text cannot reflow
// when focus moves.
func (a *App) drawMarkdownText(c js.Value, src string, x, y, w, h, scale, scrollY float64,
	wrap func(src string, cols, rows int) []string) []string {
	// One font for the whole document: the wrap measure and every line share
	// it, and the bracket keeps it from outliving the paint.
	c.Call("save")
	defer c.Call("restore")
	st := a.defaultMarkdownStyle()
	fontPx := st.codePx
	setFont(c, fontPx*scale, st.monospace, false)
	c.Set("fillStyle", canvasStr(st.textColor))
	// Each line's baseline goes exactly where a CSS line box would put it, so
	// this matches the editing textarea to the pixel and the raw text does
	// not shift when focus enters or leaves the pane.
	c.Set("textBaseline", canvasStr("alphabetic"))
	m := c.Call("measureText", canvasStr("M"))
	asc := m.Get("fontBoundingBoxAscent").Float()
	desc := m.Get("fontBoundingBoxDescent").Float()
	// markdown.RawTextLineSlot is the pixel-match-the-textarea contract. asc
	// and desc come from the scaled canvas font above.
	slotted := markdown.RawTextLineSlot(fontPx, rawTextLineHeight, scale, st.pad, scrollY, asc, desc)
	slotTop := slotted.Top0
	lines := wrap(src, rawWrapCols(m, w, scale, st.pad), max(1, int(math.Ceil((h-slotTop)/slotted.Slot))))
	for _, ln := range lines {
		if slotTop >= h {
			break // nothing below the bottom edge is visible
		}
		if markdown.RawTextLineVisible(slotTop, slotted.Slot, h) {
			c.Call("fillText", ln, x+st.pad*scale, y+slotTop+slotted.Baseline)
		}
		slotTop += slotted.Slot
	}
	return lines
}

// memoWrap caches the wrap, because re-wrapping every visible document each
// draw costs O(doc x tiles). Keyed by content id, the bytes' generation
// (cache.BodyGen), columns and a row bound rounded up to a power of two, so a
// box growing under a zoom re-wraps at doublings. Bounded by wholesale reset,
// since it is derived and never a fact.
func (a *App) memoWrap(n *gridwellv1.Tile) func(string, int, int) []string {
	return func(src string, cols, rows int) []string {
		bound := 32
		for bound < rows {
			bound *= 2
		}
		key := rpc.ContentID(n) + "\x00" + strconv.FormatUint(a.c.BodyGen(rpc.ContentID(n)), 10) + "\x00" +
			strconv.Itoa(cols) + "\x00" + strconv.Itoa(bound)
		if lines, ok := a.views.wrapCache[key]; ok {
			return lines
		}
		lines := markdown.WrapRawText(src, cols, bound)
		if len(a.views.wrapCache) >= 512 {
			a.views.wrapCache = map[string][]string{}
		}
		a.views.wrapCache[key] = lines
		return lines
	}
}

// rawWrapCols is the soft-wrap column budget for raw text in a box w logical
// units wide: the pixel content width less the painter's pad, over one
// monospace advance. m is the painter's already-scaled measureText result.
func rawWrapCols(m js.Value, w, scale, pad float64) int {
	adv := m.Get("width").Float()
	if adv <= 0 {
		return 0
	}
	return int(((w - 2*pad) * scale) / adv)
}
