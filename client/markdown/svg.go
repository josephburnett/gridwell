package markdown

import (
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/josephburnett/gridwell/client/theme"
)

// renderedCSSRules is the one reading stylesheet for rendered text. The
// focused overlay div and the rasterized grid preview both wear it, so a
// preview cannot drift from the descent. Sizes are em-relative. Colors are
// substituted rather than named as custom properties, because the preview
// raster is an SVG document of its own and inherits none from the page. The
// task box is drawn here for the overlay's input and the picture's stand-in
// alike (see PictureXHTML). geometricPrecision keeps glyph metrics unrounded,
// which the page and the raster's image would round apart.
const renderedCSSRules = `
@SCOPE@ { color: @FG@; font-family: ui-sans-serif, system-ui, -apple-system, sans-serif; line-height: 1.5; text-rendering: geometricPrecision; }
@SCOPE@ h1 { font-size: 1.7em; margin: 0.6em 0 0.4em; }
@SCOPE@ h2 { font-size: 1.35em; margin: 0.6em 0 0.35em; }
@SCOPE@ h3, @SCOPE@ h4 { font-size: 1.15em; margin: 0.5em 0 0.3em; }
@SCOPE@ p, @SCOPE@ ul, @SCOPE@ ol, @SCOPE@ blockquote, @SCOPE@ table, @SCOPE@ pre { margin: 0.35em 0 0.6em; }
@SCOPE@ ul, @SCOPE@ ol { padding-left: 1.6em; }
@SCOPE@ a { color: @LINK@; text-decoration: underline; cursor: pointer; }
@SCOPE@ code { font-family: ui-monospace, "SF Mono", Menlo, Consolas, monospace; font-size: 0.92em; background: @CODEBG@; padding: 0.08em 0.3em; border-radius: 3px; }
@SCOPE@ pre { background: @CODEBG@; padding: 0.6em 0.8em; border-radius: 4px; overflow-x: auto; }
@SCOPE@ pre code { background: none; padding: 0; }
@SCOPE@ blockquote { border-left: 3px solid @QUOTEBAR@; padding-left: 0.8em; color: @QUOTEFG@; }
@SCOPE@ table { border-collapse: collapse; }
@SCOPE@ th, @SCOPE@ td { border: 1px solid @RULE@; padding: 0.25em 0.6em; }
@SCOPE@ img { max-width: 100%; }
@SCOPE@ hr { border: 0; border-top: 1px solid @RULE@; }
@SCOPE@ input[type=checkbox], @SCOPE@ .gw-task { -webkit-appearance: none; appearance: none; display: inline-block; position: relative; box-sizing: border-box; width: 1em; height: 1em; margin: 0 0.4em 0 0; padding: 0; vertical-align: middle; border: 0.1em solid @FG@; border-radius: 0.2em; background: transparent; font: inherit; color: inherit; cursor: pointer; }
@SCOPE@ input[type=checkbox]:checked, @SCOPE@ .gw-task.gw-task-done { background: @LINK@; border-color: @LINK@; }
@SCOPE@ input[type=checkbox]:checked::after, @SCOPE@ .gw-task.gw-task-done::after { content: ""; position: absolute; left: 0.28em; top: 0.08em; width: 0.25em; height: 0.5em; border: solid @BG@; border-width: 0 0.12em 0.12em 0; transform: rotate(45deg); }
`

// RenderedCSS returns the rendered-view stylesheet scoped under sel, in p's
// colors.
func RenderedCSS(sel string, p theme.Palette) string {
	r := strings.NewReplacer(
		"@SCOPE@", sel,
		"@FG@", p.DocFg,
		"@LINK@", p.DocLink,
		"@CODEBG@", p.DocCodeBg,
		"@QUOTEBAR@", p.DocQuoteBar,
		"@QUOTEFG@", p.DocQuoteFg,
		"@RULE@", p.DocRule,
		"@BG@", p.FileInnerBg,
	)
	var b strings.Builder
	b.WriteString(r.Replace(renderedCSSRules))
	for _, t := range codeTokens {
		for i, c := range strings.Fields(t.classes) {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(sel + " .hljs-" + c)
		}
		b.WriteString(" { color: " + t.colour(p) + "; }\n")
	}
	return b.String()
}

// codeTokens colours highlight.js's token classes, which a Highlighter's
// spans carry: one palette role per row, the overlay and the picture alike.
var codeTokens = []struct {
	classes string
	colour  func(theme.Palette) string
}{
	{"keyword selector-tag doctag deletion", func(p theme.Palette) string { return p.CodeKeyword }},
	{"string regexp char addition", func(p theme.Palette) string { return p.CodeString }},
	{"comment quote", func(p theme.Palette) string { return p.CodeComment }},
	{"number literal symbol bullet", func(p theme.Palette) string { return p.CodeNumber }},
	{"title section selector-id selector-class", func(p theme.Palette) string { return p.CodeTitle }},
	{"type built_in meta", func(p theme.Palette) string { return p.CodeType }},
	{"attr attribute property name variable template-variable", func(p theme.Palette) string { return p.CodeAttr }},
}

// RenderedPadX and RenderedPadY are the rendered document's inset at scale 1,
// in px, in the overlay and the raster alike.
const RenderedPadX, RenderedPadY = 10.0, 6.0

// RenderedInset is the rendered overlay's padding in px at scale, for a box
// boxW px wide whose document lays out at layoutW logical px, the width its
// raster is made at: the inset scaled, and on the right whatever of the box
// is wider than the layout, so a pane wraps the same lines focused or not.
func RenderedInset(boxW, layoutW, scale float64) (top, right, bottom, left float64) {
	top, bottom, left = RenderedPadY*scale, RenderedPadY*scale, RenderedPadX*scale
	right = math.Max(left, boxW-(layoutW-RenderedPadX)*scale)
	return top, right, bottom, left
}

// RenderedBox is the rendered document's CSS padding and font-size at scale,
// in a box boxW px wide laid out at layoutW logical px. The overlay and the
// raster both set these strings: text stretched or rounded lays out elsewhere.
func RenderedBox(boxW, layoutW, scale float64) (padding, fontSize string) {
	top, right, bottom, left := RenderedInset(boxW, layoutW, scale)
	return fmt.Sprintf("%gpx %gpx %gpx %gpx", top, right, bottom, left), fmt.Sprintf("%gpx", 14*scale)
}

// PreviewSVG wraps a rendered body in an SVG foreignObject, which rasterizes
// styled HTML without a second layout engine, so RenderHTML stays the one
// renderer. xhtml must be well-formed XML, goldmark's HTML5 output leaving
// <br> and <img> unclosed, so the wasm caller serializes through
// XMLSerializer. The image is w by h logical px at scale px each: the text
// scale times the device pixel ratio, because the page lays the overlay out
// in device px and a raster laid out in fewer sets its lines elsewhere. It is
// made in the theme on screen, so switching theme re-rasterizes rather than
// leaving a dark document on a pale grid; rasterprev.Key carries the theme
// that decides. The body passes through PictureXHTML first.
func PreviewSVG(xhtml string, w, h, scale float64, p theme.Palette) string {
	padding, fontSize := RenderedBox(w*scale, w, scale)
	return fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="%.0f" height="%.0f">`+
			`<foreignObject width="100%%" height="100%%">`+
			`<div xmlns="http://www.w3.org/1999/xhtml" class="gw-md-root" `+
			`style="width:%gpx;box-sizing:border-box;padding:%s;font-size:%s;background:%s">`+
			`<style>%s</style>%s</div></foreignObject></svg>`,
		math.Ceil(w*scale), math.Ceil(h*scale), w*scale, padding, fontSize,
		p.FileInnerBg, RenderedCSS(".gw-md-root", p), PictureXHTML(xhtml))
}

var (
	inputTag     = regexp.MustCompile(`(?i)<input\b[^>]*>`)
	checkboxAttr = regexp.MustCompile(`(?i)\stype\s*=\s*["']?checkbox\b`)
	checkedAttr  = regexp.MustCompile(`(?i)\schecked\b`)
)

// PictureXHTML strips every form control from a rendered body bound for a
// picture, because iOS WebKit paints an SVG image whose foreignObject holds
// one as nothing while the load succeeds. A task checkbox becomes a
// span.gw-task (plus gw-task-done when checked), which RenderedCSS draws as
// it draws the overlay's input; any other input is dropped, the sanitizer
// letting no other control through.
func PictureXHTML(xhtml string) string {
	if !hasInput(xhtml) {
		return xhtml
	}
	return inputTag.ReplaceAllStringFunc(xhtml, func(tag string) string {
		switch {
		case !checkboxAttr.MatchString(tag):
			return ""
		case checkedAttr.MatchString(tag):
			return `<span class="gw-task gw-task-done"></span>`
		default:
			return `<span class="gw-task"></span>`
		}
	})
}

// hasInput is whether s holds "<input" in any case: a scan a grid's every
// raster can afford, where inputTag's case-blind match walks a coloured
// document's every byte.
func hasInput(s string) bool {
	for i := strings.IndexByte(s, '<'); i >= 0; {
		if len(s)-i > 6 && strings.EqualFold(s[i+1:i+6], "input") {
			return true
		}
		j := strings.IndexByte(s[i+1:], '<')
		if j < 0 {
			return false
		}
		i += j + 1
	}
	return false
}
