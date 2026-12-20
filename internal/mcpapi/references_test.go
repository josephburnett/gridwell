package mcpapi

import (
	"os"
	"strings"
	"testing"
)

// The instructions' sections are the ones docs/mcp.md gives under the same
// headings, and create's description its row, word for word but for the
// page's code marks.
func TestDocsSayTheInstructionsSections(t *testing.T) {
	doc, err := os.ReadFile("../../docs/mcp.md")
	if err != nil {
		t.Fatal(err)
	}
	words := func(s string) string { return strings.Join(strings.Fields(strings.ReplaceAll(s, "`", "")), " ") }
	for heading, want := range map[string]string{"Gridwell references": references, "Templates": templates, "Screens": screensDoc} {
		_, section, ok := strings.Cut(string(doc), "\n## "+heading+"\n")
		if !ok {
			t.Errorf("docs/mcp.md has no %s section", heading)
			continue
		}
		section, _, _ = strings.Cut(section, "\n## ")
		if got := words(section); got != words(want) {
			t.Errorf("docs/mcp.md says\n%s\nthe instructions say\n%s", got, want)
		}
		if !strings.Contains(instructions, want) {
			t.Errorf("the instructions do not carry the %s section", heading)
		}
	}
	for _, d := range []string{takeDoc, releaseDoc} {
		if !strings.Contains(words(string(doc)), words(d)) {
			t.Errorf("docs/mcp.md does not say a session tool's description:\n%s", d)
		}
	}
	if !strings.Contains(words(string(doc)), words(lookDoc)) {
		t.Errorf("docs/mcp.md's look row does not say look's description:\n%s", lookDoc)
	}
	if !strings.Contains(words(string(doc)), words(createDoc)) {
		t.Errorf("docs/mcp.md's create row does not say create's description:\n%s", createDoc)
	}
}
