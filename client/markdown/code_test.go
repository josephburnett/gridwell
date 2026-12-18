package markdown

import (
	"html"
	"strings"
	"testing"
)

// fakeHL colours "func" as a keyword in go, escaping the rest as
// highlight.js does, and knows no other language. It counts its calls.
type fakeHL struct{ calls int }

func (f *fakeHL) hl(lang, src string) (string, bool) {
	if lang != "go" {
		return "", false
	}
	f.calls++
	return strings.ReplaceAll(html.EscapeString(src), "func", `<span class="hljs-keyword">func</span>`), true
}

const keyword = `<span class="hljs-keyword">func</span>`

// A fenced block that names its language is coloured, in a code element that
// says the language; one that names none, or one the highlighter does not
// know, is the escaped source.
func TestRenderHTMLColoursFencesThatNameTheirLanguage(t *testing.T) {
	f := &fakeHL{}
	got := RenderHTML([]byte("```go\nfunc main() {}\n```\n\n```\nfunc plain\n```\n\n```zig\nfunc z\n```\n"), false, f.hl)
	if !strings.Contains(got, `<code class="language-go">`+keyword+` main() {}`) {
		t.Errorf("the go block is not coloured:\n%s", got)
	}
	if !strings.Contains(got, "<code>func plain") || !strings.Contains(got, `<code class="language-zig">func z`) {
		t.Errorf("a block with no language, or an unknown one, is not its escaped source:\n%s", got)
	}
	if f.calls != 1 {
		t.Errorf("the highlighter ran %d times, want once", f.calls)
	}
}

// An org source block is coloured as a markdown fence is.
func TestRenderHTMLColoursOrgSourceBlocks(t *testing.T) {
	f := &fakeHL{}
	got := RenderHTML([]byte("* Head\n\n#+begin_src go\nfunc main() {}\n#+end_src\n"), true, f.hl)
	if !strings.Contains(got, keyword) {
		t.Errorf("the org source block is not coloured:\n%s", got)
	}
}

// A code file is one block, coloured by the language its name says; with no
// language it is the source verbatim.
func TestRenderCodeHTML(t *testing.T) {
	f := &fakeHL{}
	if got := RenderCodeHTML([]byte("func main() {}\n"), "go", f.hl); !strings.Contains(got, `<pre class="gw-plain"`) ||
		!strings.Contains(got, keyword+" main() {}") {
		t.Errorf("RenderCodeHTML(go) = %s", got)
	}
	if got := RenderCodeHTML([]byte("func main() {}\n"), "", f.hl); strings.Contains(got, "hljs") || f.calls != 1 {
		t.Errorf("RenderCodeHTML with no language = %s after %d calls", got, f.calls)
	}
}

// HighlightMax is spent in document order: a block past what is left shows
// uncoloured, one that fits after it is still coloured, and a file past it
// is uncoloured whole.
func TestHighlightMaxBoundsADocument(t *testing.T) {
	f := &fakeHL{}
	big := "func " + strings.Repeat("x", HighlightMax/2)
	small := "func small"
	got := RenderHTML([]byte("```go\n"+big+"\n```\n\n```go\n"+big+"\n```\n\n```go\n"+small+"\n```\n"), false, f.hl)
	if n := strings.Count(got, keyword); n != 2 || !strings.Contains(got, keyword+" small") {
		t.Errorf("%d blocks coloured, want the first and the small last:\n%.300s", n, got)
	}
	f.calls = 0
	at := "func" + strings.Repeat(" ", HighlightMax-4)
	if got := RenderCodeHTML([]byte(at), "go", f.hl); f.calls != 1 || !strings.Contains(got, keyword) {
		t.Errorf("a file of exactly HighlightMax bytes is not coloured")
	}
	if got := RenderCodeHTML([]byte(at+"x"), "go", f.hl); f.calls != 1 || strings.Contains(got, "hljs") {
		t.Errorf("a file past HighlightMax is coloured")
	}
	// Joe, 2026-12-18, of colouring past 64 KB up to 128 KB: "go ahead and
	// raise it".
	f.calls = 0
	if got := RenderCodeHTML([]byte("func"+strings.Repeat(" ", 100<<10)), "go", f.hl); f.calls != 1 || !strings.Contains(got, keyword) {
		t.Errorf("a 100 KiB file is not coloured")
	}
}

// Code holding markup is inert text, and a highlighter's output holding
// anything but escaped text and classed spans is refused whole, the source
// shown uncoloured: no script, no handler, no style.
func TestCodeIsInert(t *testing.T) {
	f := &fakeHL{}
	src := "func x() { s := \"<script>alert(1)</script><img src=x onerror=alert(2)>\" }\n"
	for name, got := range map[string]string{
		"fence": RenderHTML([]byte("```go\n"+src+"```\n"), false, f.hl),
		"file":  RenderCodeHTML([]byte(src), "go", f.hl),
	} {
		if strings.Contains(got, "<script") || strings.Contains(got, "<img") || !strings.Contains(got, "&lt;script&gt;") {
			t.Errorf("%s: markup in code is not inert text:\n%s", name, got)
		}
		if !strings.Contains(got, keyword) {
			t.Errorf("%s: not coloured:\n%s", name, got)
		}
	}
	for _, out := range []string{
		`<script>alert(1)</script>`,
		`<span class="hljs-string" onclick="alert(2)">s</span>`,
		`<span class="hljs-string" style="color:red">s</span>`,
		`<span class="x"><img src=x onerror=alert(3)></span>`,
		`<span class="a"b">s</span>`,
		`<span class="hljs-string">s</span>>`,
		`<span class="hljs-string">s`,
	} {
		hostile := func(string, string) (string, bool) { return out, true }
		for name, got := range map[string]string{
			"fence": RenderHTML([]byte("```go\nx<y\n```\n"), false, hostile),
			"file":  RenderCodeHTML([]byte("x<y"), "go", hostile),
		} {
			if strings.Contains(got, "<span") || !strings.Contains(got, "x&lt;y") {
				t.Errorf("%s: %s was not refused for the source:\n%s", name, out, got)
			}
		}
	}
	kept := `<span class="hljs-title function_">f</span> &amp;&lt; <span class="hljs-string">"s"</span>`
	if got := RenderCodeHTML([]byte("x"), "go", func(string, string) (string, bool) { return kept, true }); !strings.Contains(got, kept) {
		t.Errorf("escaped text and classed spans are not kept: %s", got)
	}
}

// A held block lands where its fence was, in a list as at the top level,
// and the document around it is still sanitized; a mark the user writes is
// their text, and one org's raw export forges stands for nothing new.
func TestHeldBlocksLandAndMarksAreNotForged(t *testing.T) {
	f := &fakeHL{}
	got := RenderHTML([]byte("- item\n\n  ```go\n  func a\n  ```\n- <!--gw-code-0--> <script>x</script>\n\n```go\nfunc b\n```\n"), false, f.hl)
	if !strings.Contains(got, `<li>`) || strings.Count(got, keyword) != 2 || !strings.Contains(got, keyword+" b") {
		t.Errorf("the blocks did not land in place:\n%s", got)
	}
	if strings.Contains(got, "<script") || strings.Contains(got, "gw-code") {
		t.Errorf("the document around the blocks is not sanitized, or a mark survived:\n%s", got)
	}
	org := RenderHTML([]byte("#+begin_export html\n<!--gw-code-7--><!--gw-code-0-->\n#+end_export\n\n#+begin_src go\nfunc c\n#+end_src\n"), true, f.hl)
	if strings.Count(org, keyword) > 2 || strings.Contains(org, "gw-code") {
		t.Errorf("a forged mark did more than repeat a checked block:\n%s", org)
	}
}
