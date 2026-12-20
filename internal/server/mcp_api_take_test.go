package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/internal/mcpapi"
)

func nextControl(t *testing.T, sc *screen) *gridwellv1.Control {
	t.Helper()
	select {
	case c := <-sc.ctl:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("the screen was told no control state")
	}
	return nil
}

// take asks the screen, the page's approval through the web API hands it
// over under a lease, and release gives it back; the page is told each state.
func TestMCPTakeIsHandedOverByThePagesApproval(t *testing.T) {
	var srv *Server
	f := newShellAPIFixture(t, Config{}, func(s *Server) { srv = s })
	s := agentAt(t, f.hs, map[string]string{mcpapi.ShellHeader: "k9"})
	sc := openScreen(t, f.hs, f.root, nil)
	waitOpen(t, srv, sc.cl.Session())

	done := make(chan mcpapi.TakeOut, 1)
	go func() {
		var out mcpapi.TakeOut
		call(t, s, "take", map[string]any{"session": sc.cl.Session(), "name": "Claude"}, &out)
		done <- out
	}()
	ask := nextControl(t, sc)
	if ask.GetState() != "asked" || ask.GetName() != "Claude" || ask.GetShell() != "k9" {
		t.Fatalf("ask = %v", ask)
	}
	// An agent holding the web password as a bearer cannot answer the ask.
	agentWeb := rpc.NewClient(f.hs.Client(), f.hs.URL, connect.WithProtoJSON(), connect.WithInterceptors(withHeader("Authorization", "Bearer "+testPassword)))
	if err := agentWeb.SetControl(context.Background(), ask.GetAskId(), true, false); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("a bearer's SetControl = %v, want permission denied", err)
	}
	if err := sc.cl.SetControl(context.Background(), ask.GetAskId(), true, false); err != nil {
		t.Fatal(err)
	}
	out := <-done
	if out.Lease == "" {
		t.Fatal("approved take answered no lease")
	}
	if c := nextControl(t, sc); c.GetState() != "taken" {
		t.Fatalf("after approval the page was told %v", c)
	}
	res := callRaw(t, s, "take", map[string]any{"session": sc.cl.Session(), "name": "Other"})
	if !res.IsError || !strings.Contains(toolText(res), "Claude holds") {
		t.Errorf("a second take = %s", toolText(res))
	}
	if res := callRaw(t, s, "release", map[string]any{"session": sc.cl.Session(), "lease": "guess"}); !res.IsError {
		t.Error("a wrong lease released the screen")
	}
	var rel mcpapi.ReleaseOut
	call(t, s, "release", map[string]any{"session": sc.cl.Session(), "lease": out.Lease}, &rel)
	if c := nextControl(t, sc); !rel.Released || c.GetState() != "free" {
		t.Fatalf("release = %+v, page told %v", rel, c)
	}
}

// Deny is the take's refusal, and a screen closing while asked ends it.
func TestMCPTakeDeniedOrScreenGone(t *testing.T) {
	var srv *Server
	f := newShellAPIFixture(t, Config{}, func(s *Server) { srv = s })
	s := agentAt(t, f.hs, nil)
	sc := openScreen(t, f.hs, f.root, nil)
	waitOpen(t, srv, sc.cl.Session())

	refused := func() chan string {
		out := make(chan string, 1)
		go func() {
			out <- toolText(callRaw(t, s, "take", map[string]any{"session": sc.cl.Session(), "name": "Claude"}))
		}()
		return out
	}
	got := refused()
	_ = sc.cl.SetControl(context.Background(), nextControl(t, sc).GetAskId(), false, false)
	if why := <-got; !strings.HasPrefix(why, "denied") {
		t.Errorf("denied take = %q", why)
	}
	nextControl(t, sc)
	got = refused()
	nextControl(t, sc)
	sc.cancel()
	if why := <-got; !strings.Contains(why, "went away") {
		t.Errorf("a take whose screen closed = %q", why)
	}
}

// withHeader sets one request header on every call, as an agent's client does.
func withHeader(k, v string) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			req.Header().Set(k, v)
			return next(ctx, req)
		}
	}
}

// An agent that hangs up withdraws its ask: the tool call ends with the HTTP
// request that carried it, as an agent speaking the protocol's plain JSON-RPC
// over a POST, with no session, ends one by closing it.
func TestMCPTakeEndsWithItsRequest(t *testing.T) {
	var srv *Server
	f := newShellAPIFixture(t, Config{}, func(s *Server) { srv = s })
	sc := openScreen(t, f.hs, f.root, nil)
	waitOpen(t, srv, sc.cl.Session())
	ctx, cancel := context.WithCancel(context.Background())
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"take","arguments":{"session":"` +
		sc.cl.Session() + `","name":"Claude"}}}`
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, f.hs.URL+mcpapi.Path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testPassword)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	done := make(chan struct{})
	go func() {
		if res, err := f.hs.Client().Do(req); err == nil {
			res.Body.Close()
		}
		close(done)
	}()
	if c := nextControl(t, sc); c.GetState() != "asked" {
		t.Fatalf("the page was told %v", c)
	}
	cancel()
	<-done
	if c := nextControl(t, sc); c.GetState() != "free" {
		t.Fatalf("after the agent hung up the page was told %v, want free", c)
	}
}
