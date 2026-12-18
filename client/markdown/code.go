package markdown

import (
	"html"
	"strconv"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/util"
)

// Highlighter colours src, written in lang, as HTML whose spans carry the
// classes codeTokens colours; ok is false for a language it does not know.
// client/wasm binds it to the page's highlight.js.
type Highlighter func(lang, src string) (html string, ok bool)

// HighlightMax is the most bytes of code one document colours, in its
// order, and a block past what is left shows uncoloured: a highlight runs on
// the page's one thread, a 127 KiB Go file in about 40 ms in the gate's
// page, and a bigger document would stall the page longer.
const HighlightMax = 128 << 10

// highlights colours one document's code blocks until HighlightMax bytes
// are spent, holding each block a document marks aside from its sanitizer.
type highlights struct {
	hl    Highlighter
	left  int
	parts []string
}

func newHighlights(hl Highlighter) *highlights { return &highlights{hl: hl, left: HighlightMax} }

// code is src as the inside of a code element: coloured as lang, or escaped.
func (h *highlights) code(lang, src string) string {
	lang = strings.ToLower(lang)
	if h.hl != nil && lang != "" && len(src) <= h.left {
		if out, ok := h.hl(lang, src); ok && onlyTokens(out) {
			h.left -= len(src)
			return out
		}
	}
	return html.EscapeString(src)
}

// codeMark opens the comment that stands for a held block in a rendered
// document. Neither renderer writes a comment of the user's, and a forged
// one can only repeat a block already checked.
const codeMark = "<!--gw-code-"

// mark is code(lang, src) held aside, and the comment that stands for it.
func (h *highlights) mark(lang, src string) string {
	h.parts = append(h.parts, h.code(lang, src))
	return codeMark + strconv.Itoa(len(h.parts)-1) + "-->"
}

// sanitize is doc through the sanitizer with each mark replaced by the block
// it holds, which the sanitizer never reads: a block is escaped text or
// checked spans already, and parsing a coloured document's thousands of
// spans held the page.
func (h *highlights) sanitize(doc string) string {
	var b strings.Builder
	for {
		before, after, found := strings.Cut(doc, codeMark)
		b.WriteString(htmlPolicy.Sanitize(before))
		if !found {
			return b.String()
		}
		num, rest, _ := strings.Cut(after, "-->")
		if n, err := strconv.Atoi(num); err == nil && n >= 0 && n < len(h.parts) {
			b.WriteString(h.parts[n])
		}
		doc = rest
	}
}

// onlyTokens holds for a highlighter's output that is escaped text and
// balanced classed spans, the only markup the sheet colours. Anything else
// refuses the colouring rather than repairing it, and the scan is linear.
func onlyTokens(s string) bool {
	open := 0
	for {
		i := strings.IndexAny(s, "<>")
		if i < 0 {
			return open == 0
		}
		s = s[i:]
		switch {
		case strings.HasPrefix(s, "</span>") && open > 0:
			s, open = s[len("</span>"):], open-1
		case strings.HasPrefix(s, `<span class="`):
			s = s[len(`<span class="`):]
			end := strings.Index(s, `">`)
			if end < 0 || strings.Trim(s[:end], "abcdefghijklmnopqrstuvwxyz0123456789_- ") != "" {
				return false
			}
			s, open = s[end+2:], open+1
		default:
			return false
		}
	}
}

// codeAttr carries a fenced block's mark from colourFences to renderFence,
// since goldmark's renderer is shared and holds no document's state.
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
		f.SetAttribute(codeAttr, h.mark(string(f.Language(src)), b.String()))
		return ast.WalkSkipChildren, nil
	})
}

// renderFence writes a fenced block as goldmark does, its inside the mark
// colourFences left on it when there is one.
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
