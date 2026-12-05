package boundary

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Every paint is recorded: the page paints only through App.paint, which
// times the paint and emits its render/draw record under a reason, so a
// paint asked for at once (App.draw) is as visible to the perf budget and
// the far gate as a scheduled one. paintFrame, the paint itself, has that
// one caller (Joe, 2026-12-04: "how much work is happening client side?").
func TestEveryPaintIsRecorded(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "client", "wasm")
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	needle := ".paint" + "Frame()"
	var sites []string
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, needle) && !strings.HasPrefix(line, "func ") {
				sites = append(sites, e.Name()+":"+strconv.Itoa(i+1)+": "+strings.TrimSpace(line))
			}
		}
	}
	if len(sites) != 1 || !strings.HasSuffix(sites[0], "a"+needle) {
		t.Errorf("paintFrame is called from %v, want only App.paint, which records the paint", sites)
	}
}
