package textedit

import (
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"strings"
	"testing"

	"github.com/josephburnett/gridwell/api/rpc"
)

func TestToggleVisibleTable(t *testing.T) {
	cases := []struct {
		name         string
		presentation string
		readOnly     bool
		altText      string
		want         bool
	}{
		{"undeclared, writable, md", "", false, "notes.md", true},
		{"undeclared, writable, unrenderable name", "", false, "notes.txt", true},
		{"undeclared, writable, no name", "", false, "", true},
		{"undeclared, read-only, md", "", true, "notes.md", true},
		{"undeclared, read-only, org", "", true, "notes.org", true},
		{"undeclared, read-only, unrenderable name", "", true, "status", false},

		{"both, writable", rpc.TextPresentationBoth, false, "notes.md", true},
		// The flip is between rendered and raw source, so raw stays
		// uneditable and "both" keeps the toggle either way.
		{"both, read-only", rpc.TextPresentationBoth, true, "status", true},

		{"plain, writable", rpc.TextPresentationPlain, false, "notes.md", false},
		{"plain, read-only", rpc.TextPresentationPlain, true, "notes.md", false},

		// Code flips between the coloured source and the editor.
		{"code, writable", rpc.TextPresentationCode, false, "main.go", true},
		{"code, read-only", rpc.TextPresentationCode, true, "main.go", true},
	}
	for _, c := range cases {
		tile := &gridwellv1.Tile{Kind: rpc.KindText, TextPresentation: c.presentation, AltText: c.altText}
		if got := ToggleVisible(tile, c.readOnly); got != c.want {
			t.Errorf("%s: ToggleVisible = %v, want %v", c.name, got, c.want)
		}
	}
}

// The declaration picks the renderer; the name only picks the dialect.
func TestPresentationHTMLTable(t *testing.T) {
	body := []byte("* one\n")
	cases := []struct {
		name         string
		presentation string
		altText      string
		wantContains string
		wantAbsent   string
	}{
		{"plain is verbatim", rpc.TextPresentationPlain, "notes.md", "* one", "<h2"},
		{"code is verbatim", rpc.TextPresentationCode, "notes.md", "* one", "<li"},
		{"undeclared markdown name renders a list", "", "notes.md", "<li", "<h2"},
		{"undeclared org name renders a heading", "", "notes.org", "<h2", ""},
		{"both declaration renders too", rpc.TextPresentationBoth, "notes.md", "<li", ""},
	}
	for _, c := range cases {
		tile := &gridwellv1.Tile{Kind: rpc.KindText, TextPresentation: c.presentation, AltText: c.altText}
		got := PresentationHTML(tile, body, nil)
		if !strings.Contains(got, c.wantContains) {
			t.Errorf("%s: PresentationHTML = %q, want it to contain %q", c.name, got, c.wantContains)
		}
		if c.wantAbsent != "" && strings.Contains(got, c.wantAbsent) {
			t.Errorf("%s: PresentationHTML = %q, want it NOT to contain %q", c.name, got, c.wantAbsent)
		}
	}
}

func TestDecideCheckboxClick(t *testing.T) {
	cases := []struct {
		name                                    string
		textDocument, org, readOnly, bodyCached bool
		want                                    CheckboxClick
	}{
		{"an editable markdown document toggles", true, false, false, true, CheckboxToggle},
		{"a page tile reverts silently", false, false, false, true, CheckboxRevert},
		{"an org document reverts silently", true, true, false, true, CheckboxRevert},
		{"a read-only document says so", true, false, true, true, CheckboxReadOnly},
		{"a read-only org document still reverts silently", true, true, true, true, CheckboxRevert},
		{"a body not yet cached reverts silently", true, false, false, false, CheckboxRevert},
	}
	for _, c := range cases {
		if got := DecideCheckboxClick(c.textDocument, c.org, c.readOnly, c.bodyCached); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestReadOnlyTable(t *testing.T) {
	cases := []struct {
		name         string
		kind         string
		gridWritable bool
		readOnly     string
		want         bool
	}{
		{"text in a grid that takes edits", rpc.KindText, true, "", false},
		{"text its source says takes none", rpc.KindText, true, "big.log is larger than a body shows", true},
		{"text in a grid that takes none", rpc.KindText, false, "", true},
		{"text refused by both", rpc.KindText, false, "x", true},
		{"text from a disabled source", rpc.KindText, false, rpc.DisabledReason("rtb"), true},
		{"a url is no read-only text", rpc.KindURL, false, "x", false},
		{"a door is no read-only text", rpc.KindDoor, true, "x", false},
	}
	for _, c := range cases {
		tile := &gridwellv1.Tile{Kind: c.kind, ReadOnly: c.readOnly}
		if got := ReadOnly(tile, c.gridWritable); got != c.want {
			t.Errorf("%s: ReadOnly = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDecideDescentTable(t *testing.T) {
	doc := &gridwellv1.Tile{Kind: rpc.KindText, AltText: "notes.md"}
	url := &gridwellv1.Tile{Kind: rpc.KindURL}
	file := &gridwellv1.Tile{Kind: rpc.KindText, Id: rpc.QualifyID("ahome01", rpc.KeyTileID("/r/main.go")),
		TextPresentation: rpc.TextPresentationPlain}
	blob := &gridwellv1.Tile{Kind: rpc.KindText, Id: rpc.QualifyID("ahome01", rpc.KeyTileID("/r/a.bin")),
		TextPresentation: rpc.TextPresentationInfo}
	cases := []struct {
		name     string
		tile     *gridwellv1.Tile
		readOnly bool
		paneMode string
		want     Descent
	}{
		{"writable doc in text mode", doc, false, rpc.TextModeText,
			Descent{Mode: rpc.TextModeText, Toggle: true}},
		{"writable doc in rendered mode", doc, false, rpc.TextModeRendered,
			Descent{Mode: rpc.TextModeRendered, Toggle: true}},
		// Raw mode never opens over content the server would refuse,
		// whatever mode a restored session left on the pane.
		{"read-only doc a session left in text mode", doc, true, rpc.TextModeText,
			Descent{Mode: rpc.TextModeRendered, Toggle: true}},
		{"a url descent has no text mode", url, false, rpc.TextModeText, Descent{}},
		// The row has not landed: the mode the descent chose stands, so the
		// editor opens on the first draw rather than after the fetch.
		{"row not landed", nil, false, rpc.TextModeText, Descent{Mode: rpc.TextModeText}},
		{"row not landed, no mode", nil, false, "", Descent{Mode: rpc.TextModeRendered}},
		// A file that renders as nothing shows its file information, the hex
		// view only once asked, and has no other mode to flip to.
		{"a file that renders as nothing", blob, true, rpc.TextModeRendered, Descent{Mode: rpc.TextModeInfo}},
		{"its hex view", blob, true, rpc.TextModeHex, Descent{Mode: rpc.TextModeHex}},
		// Any other file reaches its file information by the info toggle.
		{"a text file", file, false, rpc.TextModeText, Descent{Mode: rpc.TextModeText, Info: true}},
		{"a text file's information", file, true, rpc.TextModeInfo, Descent{Mode: rpc.TextModeInfo, Info: true}},
		{"a home text has no file information", doc, false, rpc.TextModeHex,
			Descent{Mode: rpc.TextModeRendered, Toggle: true}},
	}
	code := &gridwellv1.Tile{Kind: rpc.KindText, Id: rpc.QualifyID("ahome01", rpc.KeyTileID("/r/main.go")),
		TextPresentation: rpc.TextPresentationCode}
	cases = append(cases, []struct {
		name     string
		tile     *gridwellv1.Tile
		readOnly bool
		paneMode string
		want     Descent
	}{
		{"a code file raw", code, false, rpc.TextModeText, Descent{Mode: rpc.TextModeText, Toggle: true, Info: true}},
		{"a code file rendered", code, false, rpc.TextModeRendered, Descent{Mode: rpc.TextModeRendered, Toggle: true, Info: true}},
		{"a read-only code file renders", code, true, rpc.TextModeText, Descent{Mode: rpc.TextModeRendered, Toggle: true, Info: true}},
	}...)
	for _, c := range cases {
		if got := DecideDescent(c.tile, c.readOnly, c.paneMode); got != c.want {
			t.Errorf("%s: DecideDescent = %+v, want %+v", c.name, got, c.want)
		}
	}
}

// A document is rendered once per change to its bytes, however many
// pictures ask for it, and each renderer of it keeps its own.
func TestRenderedHTMLRendersOncePerBodyGeneration(t *testing.T) {
	calls := 0
	hl := func(lang, src string) (string, bool) {
		calls++
		return `<span class="hljs-keyword">` + src + `</span>`, true
	}
	writes := 0
	c := NewRenderedHTML(hl, func(h string) string { writes++; return "<x>" + h })
	file := &gridwellv1.Tile{Kind: rpc.KindText, Id: "n/~L3IvbWFpbi5nbw", AltText: "main.go",
		TextPresentation: rpc.TextPresentationCode}
	first := c.Of(file, 1, []byte("func"))
	if c.Of(file, 1, []byte("func")) != first || calls != 1 {
		t.Fatalf("a second picture of the same bytes rendered again: %d calls", calls)
	}
	if !strings.Contains(first, "hljs-keyword") {
		t.Errorf("a code file is not coloured: %s", first)
	}
	if p := c.Picture(file, 1, []byte("func")); p != "<x>"+first || c.Picture(file, 1, []byte("func")) != p || writes != 1 || calls != 1 {
		t.Errorf("a picture of the same bytes was written %d times, rendered %d: %s", writes, calls, p)
	}
	if got := c.Of(file, 2, []byte("var")); !strings.Contains(got, "var") || calls != 2 {
		t.Errorf("new bytes did not render: %s after %d calls", got, calls)
	}
	link := &gridwellv1.Tile{Kind: rpc.KindText, Id: "n/9", LinkTargetId: file.Id, AltText: "main.go"}
	if got := c.Of(link, 2, []byte("var")); strings.Contains(got, "hljs") {
		t.Errorf("a renderer that reads no code coloured it: %s", got)
	}
}
