package boundary

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Where a drag in flight acts, the pane under the pointer or the pane it was
// pressed in, is gesture.Held's. Every arm and every right-drag kind is named
// in App.heldDrag, so a new drag takes a row there, and every drag Held holds
// has its case in held-drags.spec.ts, released over a second pane.
func TestEveryDragIsHeldOrNot(t *testing.T) {
	root := repoRoot(t)
	dir := filepath.Join(root, "client", "wasm")
	fset := token.NewFileSet()
	kinds := map[string]bool{}
	named := map[string]bool{}
	found := false
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.GenDecl:
				for _, s := range d.Specs {
					if vs, ok := s.(*ast.ValueSpec); ok && d.Tok == token.CONST {
						for _, n := range vs.Names {
							if strings.HasPrefix(n.Name, "rightDrag") && n.Name != "rightDragNone" {
								kinds[n.Name] = true
							}
						}
					}
				}
			case *ast.FuncDecl:
				if d.Name.Name != "heldDrag" || d.Body == nil {
					continue
				}
				found = true
				ast.Inspect(d.Body, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.Ident:
						named[n.Name] = true
					case *ast.SelectorExpr:
						named[n.Sel.Name] = true
					}
					return true
				})
			}
		}
	}
	if !found || len(kinds) == 0 {
		t.Fatal("App.heldDrag or the rightDragKind constants are gone: the walker no longer sees them")
	}
	for k := range kinds {
		if !named[k] {
			t.Errorf("right-drag kind %s has no row in App.heldDrag: say whether gesture.Held holds it", k)
		}
	}
	for arm := range gestureArms {
		if !named[arm] {
			t.Errorf("gesture arm %s has no row in App.heldDrag: say whether gesture.Held holds it", arm)
		}
	}
	spec, err := os.ReadFile(filepath.Join(root, "apps", "desktop", "e2e", "held-drags.spec.ts"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := parser.ParseFile(fset, filepath.Join(root, "client", "gesture", "hold.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	heldDrags := 0
	ast.Inspect(f, func(n ast.Node) bool {
		vs, ok := n.(*ast.ValueSpec)
		if !ok || len(vs.Names) != 1 || vs.Names[0].Name != "held" || len(vs.Values) != 1 {
			return true
		}
		for _, el := range vs.Values[0].(*ast.CompositeLit).Elts {
			// DragTileResize is the case tileResize.
			d := strings.TrimPrefix(el.(*ast.KeyValueExpr).Key.(*ast.Ident).Name, "Drag")
			name := strings.ToLower(d[:1]) + d[1:]
			heldDrags++
			if !strings.Contains(string(spec), "\n  "+name+": async") {
				t.Errorf("held drag %s has no case in held-drags.spec.ts", name)
			}
		}
		return false
	})
	if heldDrags == 0 {
		t.Fatal("gesture's held table is gone: the walker no longer sees it")
	}
}
