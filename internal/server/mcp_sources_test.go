package server

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/internal/mcpapi"
)

// sources answers the roster a client builds its + menu from and the health
// its notices show: home, the files with each root, each connection with its
// label and whether it is dark, disabled, told, waiting or broken, the
// templates grid and whether shells are off; and no secret, not the content
// token the handshake carries, nor the password or its cookie.
func TestMCPSourcesAnswersTheRosterAndItsHealth(t *testing.T) {
	n := newMCPNode(t)
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	hs, err := newRouter(n.srv).Handshake(ctx, &gridwellv1.HandshakeRequest{})
	if err != nil {
		t.Fatal(err)
	}
	read := func() mcpapi.SourcesOut {
		t.Helper()
		res := callRaw(t, s, "sources", map[string]any{})
		for _, secret := range []string{hs.GetContentToken(), testPassword, AuthToken(testPassword)} {
			if secret != "" && strings.Contains(toolText(res), secret) {
				t.Fatalf("sources carries a secret: %s", toolText(res))
			}
		}
		var out mcpapi.SourcesOut
		decode(t, res, &out)
		return out
	}
	byKind := func(out mcpapi.SourcesOut, kind string) mcpapi.Source {
		t.Helper()
		for _, src := range out.Sources {
			if src.Kind == kind {
				return src
			}
		}
		t.Fatalf("no %s source in %+v", kind, out.Sources)
		return mcpapi.Source{}
	}

	out := read()
	if out.Home != n.root || out.Templates != hs.GetTemplatesGridId() || out.ShellsDisabled || len(out.Sources) != 3 || out.Sources[0].Kind != "home" {
		t.Fatalf("sources = %+v, want home first, landing on %s, the templates grid named", out, n.root)
	}
	if home := byKind(out, "home"); home.Root != n.root || home.Dark || !home.Told {
		t.Errorf("home = %+v, want rooted at %s, answering and told", home, n.root)
	}
	files := byKind(out, "files")
	if files.ID != rpc.FilesOwner(rpc.UUIDOf(n.root)) || len(files.Grids) != 1 || files.Grids[0].Grid != n.dirGrid || files.Dark || !files.Told {
		t.Errorf("files = %+v, want the one root %s, answering and told", files, n.dirGrid)
	}
	feed := byKind(out, "connection")
	if feed.ID != n.feedNS || feed.Label != "feed" || feed.Root != n.feedRoot || feed.Dark || feed.Disabled || !feed.Told || feed.Waiting || feed.Broken != "" {
		t.Errorf("the connection = %+v, want feed rooted at %s, answering and told", feed, n.feedRoot)
	}

	if _, err := newRouter(n.srv).DisableSource(ctx, &gridwellv1.DisableSourceRequest{Namespace: n.feedNS}); err != nil {
		t.Fatal(err)
	}
	if feed := byKind(read(), "connection"); !feed.Disabled || !feed.Dark || feed.Told {
		t.Errorf("the disabled connection = %+v, want disabled, read as dark, not told", feed)
	}
	// A root a screen shows that cannot be read right now is dark, and says
	// why.
	if _, err := n.reg.Files.SetView(ctx, &gridwellv1.SetViewRequest{ShownGridIds: []string{rpc.LocalOf(n.dirGrid)}}); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(n.dir); err != nil {
		t.Fatal(err)
	}
	_ = callRaw(t, s, "read_grid", map[string]any{"id": n.dirGrid})
	if files := byKind(read(), "files"); !files.Dark || files.Detail == "" || files.Disabled {
		t.Errorf("the files with their root gone = %+v, want dark with the reason", files)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "token") {
		t.Errorf("sources names a token: %s", raw)
	}
}
