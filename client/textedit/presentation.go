package textedit

import (
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/markdown"
)

// ReadOnly holds for a text tile whose body takes no edits: its grid's bodies
// take none (gridWritable, false for an unknown grid), or its source says
// this one takes none (Tile.read_only).
func ReadOnly(t *gridwellv1.Tile, gridWritable bool) bool {
	return rpc.TextDocument(t) && (!gridWritable || t.ReadOnly != "")
}

// ToggleVisible decides whether the rendered/raw toggle exists for a text
// tile. A declared text_presentation is the authority. Undeclared, a writable
// doc always toggles and a read-only tile toggles only when its name is
// renderable, since a metadata summary has nothing to flip.
func ToggleVisible(file *gridwellv1.Tile, readOnly bool) bool {
	switch file.TextPresentation {
	case rpc.TextPresentationBoth, rpc.TextPresentationCode:
		return true
	case rpc.TextPresentationPlain:
		return false
	}
	return !readOnly || markdown.Renderable(file.AltText)
}

// PresentationHTML routes a text body to its declared renderer, hl colouring
// its code. It is the one router for both the descent overlay and the grid
// preview rasterizer, so the overlay and the preview of a tile cannot
// disagree.
func PresentationHTML(t *gridwellv1.Tile, body []byte, hl markdown.Highlighter) string {
	switch t.TextPresentation {
	case rpc.TextPresentationPlain:
		return markdown.RenderCodeHTML(body, "", nil)
	case rpc.TextPresentationCode:
		return markdown.RenderCodeHTML(body, rpc.CodeLanguage(t.AltText), hl)
	}
	return markdown.RenderHTML(body, markdown.IsOrg(t.AltText), hl)
}

// RenderedHTML keeps each document's PresentationHTML for the bytes it was
// made of (cache.BodyGen), so a document is rendered, and its code
// coloured, once per change to its bytes, not once per picture of it at each
// width, scale and theme.
type RenderedHTML struct {
	hl      markdown.Highlighter
	xml     func(html string) string
	entries map[renderedDoc]renderedHTML
}

// renderedDoc is one document as one renderer reads it.
type renderedDoc struct{ id, presentation, name string }

type renderedHTML struct {
	gen         uint64
	html, xhtml string
}

// renderedKept bounds the documents kept, past which the cache starts over.
const renderedKept = 256

// NewRenderedHTML colours code with hl and writes a rendering as XML with
// xml, for a picture (markdown.PreviewSVG).
func NewRenderedHTML(hl markdown.Highlighter, xml func(html string) string) *RenderedHTML {
	return &RenderedHTML{hl: hl, xml: xml, entries: map[renderedDoc]renderedHTML{}}
}

// Of is t's PresentationHTML of body, the bytes gen names.
func (c *RenderedHTML) Of(t *gridwellv1.Tile, gen uint64, body []byte) string {
	return c.entry(t, gen, body).html
}

// Picture is Of written as XML, once per change to the bytes too, since a
// grid's every raster at each width would write it again.
func (c *RenderedHTML) Picture(t *gridwellv1.Tile, gen uint64, body []byte) string {
	e := c.entry(t, gen, body)
	if e.xhtml == "" {
		e.xhtml = c.xml(e.html)
		c.entries[renderedDoc{rpc.ContentID(t), t.TextPresentation, t.AltText}] = *e
	}
	return e.xhtml
}

func (c *RenderedHTML) entry(t *gridwellv1.Tile, gen uint64, body []byte) *renderedHTML {
	k := renderedDoc{rpc.ContentID(t), t.TextPresentation, t.AltText}
	if e, ok := c.entries[k]; ok && e.gen == gen {
		return &e
	}
	if len(c.entries) >= renderedKept {
		clear(c.entries)
	}
	e := renderedHTML{gen: gen, html: PresentationHTML(t, body, c.hl)}
	c.entries[k] = e
	return &e
}

// CheckboxClick is what a click on a rendered task-list checkbox does, the
// one interactive control in the read-only rendered view.
type CheckboxClick int

const (
	// CheckboxRevert lets the native flip revert and says nothing.
	CheckboxRevert CheckboxClick = iota
	// CheckboxReadOnly reverts and says so.
	CheckboxReadOnly
	// CheckboxToggle flips the source marker through the edit path.
	CheckboxToggle
)

// DecideCheckboxClick reads the refusals before the edit. Read-only is the one
// refusal worth a word.
func DecideCheckboxClick(textDocument, org, readOnly, bodyCached bool) CheckboxClick {
	switch {
	case !textDocument || org:
		return CheckboxRevert
	case readOnly:
		return CheckboxReadOnly
	case !bodyCached:
		return CheckboxRevert
	}
	return CheckboxToggle
}

// Descent is what a focused text descent shows: the mode, whether the
// raw/rendered toggle rides with it, and whether the file information toggle
// does.
type Descent struct {
	Mode   string // "" when nothing text-shaped is descended
	Toggle bool
	Info   bool
}

// FileView is a mode that shows a file's file information: alone, or with
// its bytes beneath in the hex view.
func FileView(mode string) bool { return mode == rpc.TextModeInfo || mode == rpc.TextModeHex }

// DecideDescent is the one verdict behind the textarea, the rendered view and
// the file toggle. A nil tile is a row that has not landed: the descent's mode
// stands until it does.
func DecideDescent(tile *gridwellv1.Tile, readOnly bool, paneMode string) Descent {
	if tile == nil {
		return Descent{Mode: ShownMode(paneMode, false)}
	}
	if !rpc.TextDocument(tile) {
		return Descent{}
	}
	file, infoOnly := rpc.IsFilesID(tile.Id), tile.TextPresentation == rpc.TextPresentationInfo
	mode := ShownMode(paneMode, readOnly)
	switch {
	case infoOnly && paneMode != rpc.TextModeHex:
		mode = rpc.TextModeInfo
	case file && FileView(paneMode):
		mode = paneMode
	case FileView(mode):
		mode = rpc.TextModeRendered
	}
	return Descent{
		Mode:   mode,
		Toggle: !FileView(mode) && ToggleVisible(tile, readOnly),
		Info:   file && !infoOnly,
	}
}
