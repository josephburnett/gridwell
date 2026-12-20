package boundary

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

// An agent's commands are played into the page's own handlers and answered
// from the page's own records, never through the e2e hooks, which exist only
// on a page opened with ?e2e=1: nothing the agent's files (agent*.go, sight.go
// and control.go) call, to any depth within client/wasm, is a hook (a th
// function of testhook.go), and none of them names the hook's global.
func TestAgentInputCallsNoTestHook(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "client", "wasm")
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	decls := map[string]*ast.FuncDecl{}
	fileOf := map[string]string{}
	var starts []string
	agentFile := func(name string) bool {
		return strings.HasPrefix(name, "agent") || name == "sight.go" || name == "control.go"
	}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		if agentFile(e.Name()) {
			src, _ := os.ReadFile(path)
			if strings.Contains(string(src), "__gridwellTest") {
				t.Errorf("client/wasm/%s names the e2e hook's global", e.Name())
			}
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			decls[fd.Name.Name], fileOf[fd.Name.Name] = fd, e.Name()
			if agentFile(e.Name()) {
				starts = append(starts, fd.Name.Name)
			}
		}
	}
	for _, f := range []string{"agent.go", "sight.go", "control.go"} {
		if !containsValue(fileOf, f) {
			t.Fatalf("client/wasm/%s declares nothing; the agent's files moved", f)
		}
	}
	hook := func(name string) bool {
		r := []rune(name)
		return fileOf[name] == "testhook.go" && len(r) > 2 && r[0] == 't' && r[1] == 'h' && unicode.IsUpper(r[2])
	}
	from := map[string]string{}
	seen := map[string]bool{}
	queue := append([]string{}, starts...)
	for _, s := range starts {
		seen[s] = true
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if hook(name) {
			chain := []string{name}
			for at := from[name]; at != ""; at = from[at] {
				chain = append([]string{at}, chain...)
			}
			t.Errorf("an agent's input reaches the e2e hook %s: %s", name, strings.Join(chain, " -> "))
			continue
		}
		ast.Inspect(decls[name], func(n ast.Node) bool {
			var callee string
			switch x := n.(type) {
			case *ast.SelectorExpr:
				callee = x.Sel.Name
			case *ast.Ident:
				callee = x.Name
			default:
				return true
			}
			if _, ok := decls[callee]; ok && !seen[callee] {
				seen[callee], from[callee] = true, name
				queue = append(queue, callee)
			}
			return true
		})
	}
}

func containsValue(m map[string]string, v string) bool {
	for _, x := range m {
		if x == v {
			return true
		}
	}
	return false
}
