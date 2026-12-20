package mcpapi

import (
	"os"
	"strings"
	"testing"
)

// The instructions' sections are the ones docs/mcp.md gives under the same
// headings, and the descriptions of create, read_tiles, write and set their rows, word for word but for the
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
	for tool, desc := range map[string]string{"create": createDoc, "read_tiles": readTilesDoc, "write": writeDoc, "set": setDoc, "sources": sourcesDoc, "disable": disableDoc, "dump": dumpDoc, "look": lookDoc, "take": takeDoc, "release": releaseDoc, "press": pressDoc, "wheel": wheelDoc, "type": typeDoc, "key": keyDoc} {
		if !strings.Contains(words(string(doc)), words(desc)) {
			t.Errorf("docs/mcp.md's %s row does not say %s's description:\n%s", tool, tool, desc)
		}
	}
}
