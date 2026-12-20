package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/api/tracewire"
	"github.com/josephburnett/gridwell/internal/config"
	"github.com/josephburnett/gridwell/internal/mcpapi"
	"github.com/josephburnett/gridwell/internal/trace"
)

// dump answers the records a Dump logs writes, the ring's then the node's
// stats and server.yaml, filtered and bounded, and no secret: not the web
// password, its cookie or the content token, even where a record spelled
// one, and not the password file beside server.yaml.
func TestMCPDumpAnswersTheTraceWithNoSecret(t *testing.T) {
	n := newMCPNode(t)
	dir := t.TempDir()
	n.srv.cfg.Dir = dir
	yaml := "id: " + rpc.UUIDOf(n.root) + "\nweb:\n  bind: 127.0.0.1:0\n"
	if err := os.WriteFile(config.File(dir), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "web-password"), []byte(testPassword), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	hs, err := newRouter(n.srv).Handshake(context.Background(), &gridwellv1.HandshakeRequest{})
	if err != nil {
		t.Fatal(err)
	}
	trace.Default().Emit(tracewire.Record{Origin: tracewire.OriginNode, Src: "dumptest", Kind: "leak",
		Msg: "a careless line: " + testPassword + " " + rpc.ContentPath + hs.GetContentToken() + "/x",
		KV:  map[string]string{"cookie": AuthToken(testPassword)}})

	res := callRaw(t, s, "dump", map[string]any{})
	for _, secret := range []string{testPassword, AuthToken(testPassword), hs.GetContentToken()} {
		if strings.Contains(toolText(res), secret) {
			t.Fatalf("the dump carries a secret %q", secret)
		}
	}
	var all mcpapi.DumpOut
	decode(t, res, &all)
	if all.Held < all.Matched || all.Matched < len(all.Records) || len(all.Records) == 0 {
		t.Fatalf("dump = %d records of %d matched of %d held", len(all.Records), all.Matched, all.Held)
	}
	last := all.Records[len(all.Records)-1]
	if last.Src != tracewire.SrcConfig || !strings.Contains(last.Msg, "bind: 127.0.0.1:0") {
		t.Errorf("the dump ends with %+v, want server.yaml as it is on disk", last)
	}

	var leak mcpapi.DumpOut
	call(t, s, "dump", map[string]any{"src": "dumptest", "kind": "leak", "origin": "node"}, &leak)
	if len(leak.Records) != 1 || !strings.HasPrefix(leak.Records[0].Msg, "a careless line: ") || leak.Records[0].KV["cookie"] == "" {
		t.Fatalf("the record that spelled the secrets = %+v, want it with them cut", leak.Records)
	}
	var one mcpapi.DumpOut
	call(t, s, "dump", map[string]any{"limit": 1}, &one)
	if len(one.Records) != 1 || one.Matched < all.Matched || one.Records[0].Src != tracewire.SrcConfig {
		t.Errorf("limit 1 = %+v of %d matched, want the newest, the config's last, of at least %d", one.Records, one.Matched, all.Matched)
	}
	var none mcpapi.DumpOut
	call(t, s, "dump", map[string]any{"since": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}, &none)
	if len(none.Records) != 0 {
		t.Errorf("since an hour from now = %d records, want none", len(none.Records))
	}
	refusedWith(t, callRaw(t, s, "dump", map[string]any{"limit": 5000}), "refused:")
	refusedWith(t, callRaw(t, s, "dump", map[string]any{"since": "yesterday"}), "refused:")
}

// A take's lease acts on the screen, so it leaves the node by neither dump
// nor sources while it stands, even where a record spells it.
func TestMCPDumpAndSourcesCarryNoLease(t *testing.T) {
	var srv *Server
	f := newShellAPIFixture(t, Config{}, func(s *Server) { srv = s })
	s := agentAt(t, f.hs, nil)
	sc := openScreen(t, f.hs, f.root, nil)
	waitOpen(t, srv, sc.cl.Session())
	leaks := func(secret string) {
		t.Helper()
		trace.Default().Emit(tracewire.Record{Origin: tracewire.OriginClient, Src: "control", Kind: "state",
			Msg: "control taken " + secret, KV: map[string]string{"id": secret}})
		for _, tool := range []string{"dump", "sources"} {
			if text := toolText(callRaw(t, s, tool, map[string]any{})); strings.Contains(text, secret) {
				t.Errorf("%s carries the take's secret %q", tool, secret)
			}
		}
	}

	done := make(chan mcpapi.TakeOut, 1)
	go func() {
		var out mcpapi.TakeOut
		call(t, s, "take", map[string]any{"session": sc.cl.Session(), "name": "Claude"}, &out)
		done <- out
	}()
	ask := nextControl(t, sc).GetAskId()
	if err := sc.cl.SetControl(context.Background(), ask, true, false); err != nil {
		t.Fatal(err)
	}
	lease := (<-done).Lease
	nextControl(t, sc)
	leaks(lease)
	var rel mcpapi.ReleaseOut
	call(t, s, "release", map[string]any{"session": sc.cl.Session(), "lease": lease}, &rel)
}
