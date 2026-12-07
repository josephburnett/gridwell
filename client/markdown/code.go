package markdown

import (
	"html"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/util"
)

// Highlighter colours src, written in lang, as HTML whose spans carry the
// classes codeTokens colours; ok is false for a language it does not know.
// client/wasm binds it to the page's highlight.js.
type Highlighter func(lang, src string) (html string, ok bool)

// HighlightMax is the most bytes of code one document colours, in its
// order, and a block past what is left shows uncoloured: a highlight runs on
// the page's one thread, about 1.3 µs a byte on a slow machine, so a bigger
// document would stall the page.
const HighlightMax = 64 << 10

// highlights colours one document's code blocks until HighlightMax bytes
// are spent.
type highlights struct {
	hl   Highlighter
	left int
}

func newHighlights(hl Highlighter) *highlights { return &highlights{hl: hl, left: HighlightMax} }

// tokenPolicy keeps of a highlighter's output its text and the classed spans
// the sheet colours, and nothing else.
var tokenPolicy = func() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowAttrs("class").OnElements("span")
	return p
}()

// code is src as the inside of a code element: coloured as lang, or escaped.
func (h *highlights) code(lang, src string) string {
	lang = strings.ToLower(lang)
	if h.hl != nil && lang != "" && len(src) <= h.left {
		if out, ok := h.hl(lang, src); ok {
			h.left -= len(src)
			return tokenPolicy.Sanitize(out)
		}
	}
	return html.EscapeString(src)
}

// codeAttr carries a fenced block's coloured HTML from colourFences to
// renderFence, since goldmark's renderer is shared and holds no document's
// state.
var codeAttr = []byte("gw-code")

// colourFences colours each fenced block of doc that names its language.
func colourFences(doc ast.Node, src []byte, h *highlights) {
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		f, ok := n.(*ast.FencedCodeBlock)
		if !entering || !ok || f.Language(src) == nil {
			return ast.WalkContinue, nil
		}
		var b strings.Builder
		for i := 0; i < f.Lines().Len(); i++ {
			seg := f.Lines().At(i)
			b.Write(seg.Value(src))
		}
		f.SetAttribute(codeAttr, h.code(string(f.Language(src)), b.String()))
		return ast.WalkSkipChildren, nil
	})
}

// renderFence writes a fenced block as goldmark does, its inside the
// coloured HTML colourFences left on it when there is one.
func renderFence(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	f := node.(*ast.FencedCodeBlock)
	_, _ = w.WriteString("<pre><code")
	if lang := f.Language(src); lang != nil {
		_, _ = w.WriteString(` class="language-`)
		_, _ = w.Write(util.EscapeHTML(lang))
		_ = w.WriteByte('"')
	}
	_ = w.WriteByte('>')
	if v, ok := f.Attribute(codeAttr); ok {
		_, _ = w.WriteString(v.(string))
	} else {
		for i := 0; i < f.Lines().Len(); i++ {
			seg := f.Lines().At(i)
			_, _ = w.Write(util.EscapeHTML(seg.Value(src)))
		}
	}
	_, _ = w.WriteString("</code></pre>\n")
	return ast.WalkSkipChildren, nil
}

// codePre is text_presentation plain's and code's block: monospace, wrapped,
// nothing interpreted as markdown.
const codePre = `<pre class="gw-plain" style="margin:0;white-space:pre-wrap;word-break:break-word;font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:0.9em;">`

// RenderCodeHTML serves text_presentation plain and code: the source as one
// block, coloured as lang within HighlightMax, or with no lang verbatim. So a
// shell comment cannot become a heading, and the source is inert HTML.
func RenderCodeHTML(src []byte, lang string, hl Highlighter) string {
	return codePre + newHighlights(hl).code(lang, string(src)) + `</pre>`
}
