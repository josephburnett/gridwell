package markdown

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"github.com/niklasfasching/go-org/org"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"github.com/josephburnett/gridwell/internal/doctype"
)

// The read-only rendered view: source bytes to sanitized HTML for the wasm
// overlay's DOM div. goldmark does markdown, go-org does org files, and
// bluemonday sanitizes both as defense in depth, goldmark already omitting raw
// HTML by default.

// gmRenderer is the one GFM configuration, so the overlay's render and
// tasklist.go's marker scan read the same dialect.
var gmRenderer = goldmark.New(
	goldmark.WithExtensions(extension.NewLinkify(extension.WithLinkifyURLRegexp(bareURL)),
		extension.Table, extension.Strikethrough, extension.TaskList),
	goldmark.WithRendererOptions(renderer.WithNodeRenderers(
		util.Prioritized(nodeRenderers{}, 100),
	)),
)

// bareURL is goldmark's bare-URL pattern with an IPv4 or localhost host too, so
// a reference to a node reached at 127.0.0.1 is a link as one at its name is.
var bareURL = regexp.MustCompile(`^(?:http|https|ftp)://(?:[-a-zA-Z0-9@:%._\+~#=]{1,256}\.[a-z]+|localhost|[0-9]{1,3}(?:\.[0-9]{1,3}){3})` +
	`(?::\d+)?(?:[/#?][-a-zA-Z0-9@:%_+.~#$!?&/=\(\);,'">\^{}\[\]` + "`" + `]*)?`)

// nodeRenderers are the rendered view's own: a task checkbox without
// `disabled`, since task-list checkboxes are the one interactive control in
// the read-only rendered view and a disabled input swallows clicks, and a
// fenced block coloured (renderFence).
type nodeRenderers struct{}

func (nodeRenderers) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(east.KindTaskCheckBox, renderTaskCheckbox)
	reg.Register(ast.KindFencedCodeBlock, renderFence)
}

func renderTaskCheckbox(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	if node.(*east.TaskCheckBox).IsChecked {
		_, _ = w.WriteString(`<input checked="" type="checkbox"> `)
	} else {
		_, _ = w.WriteString(`<input type="checkbox"> `)
	}
	return ast.WalkContinue, nil
}

// htmlPolicy is bluemonday's UGC policy plus the class and id attributes
// go-org leans on, and goldmark's task-list checkboxes.
var htmlPolicy = func() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowAttrs("class", "id").Globally()
	p.AllowAttrs("type", "checked", "disabled").OnElements("input")
	return p
}()

// IsOrg reads the tile's user-visible name: a tile has no filename, so the
// name carries the type.
func IsOrg(name string) bool { return doctype.IsOrg(name) }

// Renderable and IsOrg re-export internal/doctype, the neutral home both sides
// of the source seam import, so classification and the render pipeline cannot
// disagree.
func Renderable(name string) bool { return doctype.Renderable(name) }

// RenderHTML renders source bytes to sanitized HTML; isOrg selects the org
// renderer, and hl colours each code block that names its language, within
// HighlightMax. Errors degrade to an escaped <pre>, because a document must
// never render as nothing.
func RenderHTML(src []byte, isOrg bool, hl Highlighter) string {
	h := newHighlights(hl)
	var out string
	if isOrg {
		w := org.NewHTMLWriter()
		w.HighlightCodeBlock = func(source, lang string, inline bool, _ map[string]string) string {
			class := "highlight"
			if inline {
				class = "highlight-inline"
			}
			return `<div class="` + class + `"><pre>` + h.code(lang, source) + "</pre></div>"
		}
		doc := org.New().Parse(bytes.NewReader(src), "")
		s, err := doc.Write(w)
		if err != nil {
			return renderFallback(src)
		}
		out = s
	} else {
		var buf bytes.Buffer
		doc := gmRenderer.Parser().Parse(text.NewReader(src))
		colourFences(doc, src, h)
		if err := gmRenderer.Renderer().Render(&buf, src, doc); err != nil {
			return renderFallback(src)
		}
		out = buf.String()
	}
	return htmlPolicy.Sanitize(out)
}

func renderFallback(src []byte) string {
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return "<pre>" + esc.Replace(string(src)) + "</pre>"
}
