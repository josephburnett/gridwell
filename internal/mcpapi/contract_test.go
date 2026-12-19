package mcpapi

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// registered is every tool New registers, as an agent lists them.
func registered(t *testing.T) []*mcp.Tool {
	t.Helper()
	ctx := context.Background()
	srvT, cliT := mcp.NewInMemoryTransports()
	if _, err := New(nil, "n", "v", nil, nil).Connect(ctx, srvT, nil); err != nil {
		t.Fatal(err)
	}
	s, err := mcp.NewClient(&mcp.Implementation{Name: "contract"}, nil).Connect(ctx, cliT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	res, err := s.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	return res.Tools
}

// arguments is every argument name a tool's input takes, an item's included.
func arguments(t *testing.T, tool *mcp.Tool) []string {
	t.Helper()
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	type schema struct {
		Properties map[string]struct {
			Items *struct {
				Properties map[string]any `json:"properties"`
			} `json:"items"`
		} `json:"properties"`
	}
	var s schema
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	var out []string
	for name, p := range s.Properties {
		out = append(out, name)
		if p.Items != nil {
			for inner := range p.Items.Properties {
				out = append(out, inner)
			}
		}
	}
	return out
}

// docs/mcp.md is the contract: its Tools table has one row per tool the API
// lists and no other, and each row names every argument the tool takes.
func TestDocsHaveARowPerToolNamingItsArguments(t *testing.T) {
	doc, err := os.ReadFile("../../docs/mcp.md")
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]string{}
	for line := range strings.SplitSeq(string(doc), "\n") {
		if m := regexp.MustCompile("^\\| `([a-z_]+)` \\|").FindStringSubmatch(line); m != nil {
			rows[m[1]] = line
		}
	}
	tools := registered(t)
	var names []string
	for _, tool := range tools {
		names = append(names, tool.Name)
		row, ok := rows[tool.Name]
		if !ok {
			t.Errorf("docs/mcp.md has no row for the tool %s", tool.Name)
			continue
		}
		for _, arg := range arguments(t, tool) {
			if !strings.Contains(row, "`"+arg+"`") {
				t.Errorf("docs/mcp.md's %s row does not name its argument `%s`", tool.Name, arg)
			}
		}
	}
	for name := range rows {
		if !slices.Contains(names, name) {
			t.Errorf("docs/mcp.md has a row for %s, which the API does not list", name)
		}
	}
}

// fields gathers every property name a schema names, at any depth.
func fields(t *testing.T, schema any, into map[string]bool) {
	t.Helper()
	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if props, ok := v["properties"].(map[string]any); ok {
				for name := range props {
					into[name] = true
				}
			}
			for _, inner := range v {
				walk(inner)
			}
		case []any:
			for _, inner := range v {
				walk(inner)
			}
		}
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	walk(v)
}

// The instructions name no tool that does not exist: every snake_case word
// in them is a tool, or a field a tool takes or answers.
func TestTheInstructionsNameOnlyWhatExists(t *testing.T) {
	known := map[string]bool{}
	for _, tool := range registered(t) {
		known[tool.Name] = true
		fields(t, tool.InputSchema, known)
		fields(t, tool.OutputSchema, known)
	}
	for _, word := range regexp.MustCompile(`\b[a-z]+(?:_[a-z]+)+\b`).FindAllString(instructions, -1) {
		if !known[word] {
			t.Errorf("the instructions name %q, which is no tool and no field of one", word)
		}
	}
}
