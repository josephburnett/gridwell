package boundary

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// lostReleaseSurfaces are the functions of client/wasm that hear the pointer
// from one surface each, and so must hand what they hear to App.pointerAt.
var lostReleaseSurfaces = map[string]string{
	"onMouseMove":             "the canvas's move",
	"onForwardedRightDown":    "the pointer a live view's forwarded drag begins at",
	"installWebviewListeners": "a live view's pointer (the onPointer listener)",
}

// A gesture's release can be lost, so whatever surface next hears the pointer
// with the gesture's own button up ends it, through gesture.RecoverReport
// (whose test names every arm) and App.finishRelease. App.pointerAt is the
// one caller of RecoverReport, every surface reaches it, and a function that
// asks gesture.Press of the armed state asks gesture.RecoverPress first, so a
// press of a gesture's own button is not eaten by the gesture whose release it
// proves lost. A finger's press asks Press of nothing armed and is exempt.
func TestEverySurfaceEndsALostRelease(t *testing.T) {
	root := repoRoot(t)
	dir := filepath.Join(root, "client", "wasm")
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	type facts struct {
		recoverRelease, recoverPress, armedPress, pointerAt, onPointer bool
		at                                                             string
	}
	funcs := map[string]*facts{}
	for _, e := range ents {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			ff := &facts{at: fset.Position(fd.Pos()).String()}
			funcs[fd.Name.Name] = ff
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.BasicLit:
					if s, err := strconv.Unquote(n.Value); err == nil && s == "onPointer" {
						ff.onPointer = true
					}
				case *ast.CallExpr:
					sel, ok := n.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					x, _ := sel.X.(*ast.Ident)
					switch {
					case x != nil && x.Name == "gesture" && sel.Sel.Name == "RecoverReport":
						ff.recoverRelease = true
					case x != nil && x.Name == "gesture" && sel.Sel.Name == "RecoverRelease":
						t.Errorf("%s: %s asks gesture.RecoverRelease, which cannot hear unknown: ask RecoverReport through App.pointerAt", fset.Position(n.Pos()), fd.Name.Name)
					case x != nil && x.Name == "gesture" && sel.Sel.Name == "RecoverPress":
						ff.recoverPress = true
					case x != nil && x.Name == "gesture" && sel.Sel.Name == "Press" && len(n.Args) == 2:
						if _, lit := n.Args[1].(*ast.CompositeLit); !lit {
							ff.armedPress = true
						}
					case sel.Sel.Name == "pointerAt":
						ff.pointerAt = true
					}
				}
				return true
			})
		}
	}
	if funcs["pointerAt"] == nil || !funcs["pointerAt"].recoverRelease {
		t.Fatal("App.pointerAt is gone or no longer asks gesture.RecoverReport: the walker no longer sees the owner")
	}
	armedPresses := 0
	for name, f := range funcs {
		if f.recoverRelease && name != "pointerAt" {
			t.Errorf("%s: %s asks gesture.RecoverReport: hand the report to App.pointerAt", f.at, name)
		}
		if f.armedPress {
			armedPresses++
			if !f.recoverPress && !f.pointerAt {
				t.Errorf("%s: %s asks gesture.Press of the armed state without gesture.RecoverPress first", f.at, name)
			}
		}
	}
	if armedPresses == 0 {
		t.Error("no function asks gesture.Press of the armed state: the walker no longer sees the presses")
	}
	for name, what := range lostReleaseSurfaces {
		f := funcs[name]
		switch {
		case f == nil:
			t.Errorf("%s, which hears %s, is gone: name the function that hears it now", name, what)
		case !f.pointerAt:
			t.Errorf("%s: %s hears %s and does not hand it to App.pointerAt", f.at, name, what)
		}
	}
	if f := funcs["installWebviewListeners"]; f != nil && !f.onPointer {
		t.Errorf("%s: installWebviewListeners subscribes no onPointer listener, so a live view's pointer ends no gesture", f.at)
	}
}
