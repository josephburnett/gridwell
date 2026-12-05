package boundary

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The e2e attribution a spec reads is written only through App.see, which
// writes nothing on a page without the hook, so a production page holds no
// copy of what it painted. testhook.go, the hook itself, reads it directly.
func TestE2EIsWrittenOnlyThroughSee(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "client", "wasm")
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	needles := []string{"a.e2e" + ".", "app.e2e" + "."}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || e.Name() == "testhook.go" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			for _, n := range needles {
				if strings.Contains(line, n) {
					t.Errorf("client/wasm/%s:%s touches e2e outside App.see: %s", e.Name(), strconv.Itoa(i+1), strings.TrimSpace(line))
				}
			}
		}
	}
}
