package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/client/sight"
	"github.com/josephburnett/gridwell/internal/mcpapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// heldScreen is a screen the agent s took, its page approving, and the lease.
func heldScreen(t *testing.T, s *mcp.ClientSession, sc *screen) string {
	t.Helper()
	done := make(chan mcpapi.TakeOut, 1)
	go func() {
		var out mcpapi.TakeOut
		call(t, s, "take", map[string]any{"session": sc.cl.Session(), "name": "Claude"}, &out)
		done <- out
	}()
	if err := sc.cl.SetControl(context.Background(), nextControl(t, sc).GetAskId(), true, false); err != nil {
		t.Fatal(err)
	}
	out := <-done
	nextControl(t, sc)
	return out.Lease
}

// press needs the lease, reaches the page as its arguments, and answers the
// sight the page answers; a bad target is refused before anything is sent.
func TestMCPPressReachesThePageUnderTheLease(t *testing.T) {
	var srv *Server
	f := newShellAPIFixture(t, Config{}, func(s *Server) { srv = s })
	s := agentAt(t, f.hs, nil)
	sc := openScreen(t, f.hs, f.root, answerSight(f.root))
	waitOpen(t, srv, sc.cl.Session())
	at := map[string]any{"pane": "p1", "tile": "n/5"}

	if res := callRaw(t, s, "press", map[string]any{"session": sc.cl.Session(), "lease": "guess", "at": at}); !res.IsError || !strings.Contains(toolText(res), "not handed") {
		t.Fatalf("a press without the lease = %s", toolText(res))
	}
	lease := heldScreen(t, s, sc)
	if res := callRaw(t, s, "press", map[string]any{"session": sc.cl.Session(), "lease": lease, "at": map[string]any{}}); !res.IsError || !strings.Contains(toolText(res), "names nothing") {
		t.Fatalf("a press at nothing = %s", toolText(res))
	}
	var out sight.Sight
	call(t, s, "press", map[string]any{"session": sc.cl.Session(), "lease": lease, "at": at, "button": "right",
		"modifiers": []string{"ctrl"}, "to": map[string]any{"pane": "p1", "cell": map[string]any{"x": 3, "y": 4}}}, &out)
	if len(out.Panes) != 1 {
		t.Fatalf("press answered %+v", out)
	}
	c := <-sc.got
	var args sight.PressArgs
	if err := json.Unmarshal([]byte(c.GetArgs()), &args); err != nil || c.GetKind() != sight.Press {
		t.Fatalf("the page was sent %v (%v)", c, err)
	}
	if args.At.Tile != "n/5" || args.Button != "right" || args.Modifiers[0] != "ctrl" || args.To.Cell.X != 3 {
		t.Errorf("the page was sent %+v", args)
	}
	var w sight.Sight
	call(t, s, "wheel", map[string]any{"session": sc.cl.Session(), "lease": lease, "at": at, "dy": -100}, &w)
	if c := <-sc.got; c.GetKind() != sight.Wheel {
		t.Errorf("wheel sent %v", c)
	}
}

// The user taking the screen back while a command is in flight answers it
// "taken back"; the page's refusal is the tool's.
func TestMCPPressTakenBackOrRefused(t *testing.T) {
	var srv *Server
	f := newShellAPIFixture(t, Config{}, func(s *Server) { srv = s })
	s := agentAt(t, f.hs, nil)
	var answer func(c *gridwellv1.Command) string
	sc := openScreen(t, f.hs, f.root, nil)
	waitOpen(t, srv, sc.cl.Session())
	lease := heldScreen(t, s, sc)
	press := map[string]any{"session": sc.cl.Session(), "lease": lease, "at": map[string]any{"pane": "p1"}}

	done := make(chan string, 1)
	go func() { done <- toolText(callRaw(t, s, "press", press)) }()
	<-sc.got
	if err := sc.cl.SetControl(context.Background(), "", false, true); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if !strings.HasPrefix(got, "taken back") {
			t.Errorf("a press taken back answered %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the press outlived the take")
	}
	nextControl(t, sc)

	lease = heldScreen(t, s, sc)
	press["lease"] = lease
	answer = func(*gridwellv1.Command) string { return "refused: " + "that cell is taken" }
	go func() {
		c := <-sc.got
		_ = sc.cl.Answer(context.Background(), c.GetId(), answer(c), nil, nil)
	}()
	if res := callRaw(t, s, "press", press); !res.IsError || toolText(res) != "refused: that cell is taken" {
		t.Errorf("a refused drop = %s", toolText(res))
	}
}

// type and key reach the page under the lease; a key no keyboard has, or no
// text, is refused before anything is sent.
func TestMCPTypeAndKeyReachThePage(t *testing.T) {
	var srv *Server
	f := newShellAPIFixture(t, Config{}, func(s *Server) { srv = s })
	s := agentAt(t, f.hs, nil)
	sc := openScreen(t, f.hs, f.root, answerSight(f.root))
	waitOpen(t, srv, sc.cl.Session())
	lease := heldScreen(t, s, sc)
	with := func(k string, v any) map[string]any {
		return map[string]any{"session": sc.cl.Session(), "lease": lease, k: v}
	}
	for _, bad := range []struct {
		tool string
		args map[string]any
	}{{"key", with("keys", []string{"Hyper+q"})}, {"key", with("keys", []string{})}, {"type", with("text", "")}} {
		if res := callRaw(t, s, bad.tool, bad.args); !res.IsError || !strings.HasPrefix(toolText(res), "refused: ") {
			t.Errorf("%s %v = %s", bad.tool, bad.args, toolText(res))
		}
	}
	var out sight.Sight
	call(t, s, "type", with("text", "hello"), &out)
	if c := <-sc.got; c.GetKind() != sight.Type || !strings.Contains(c.GetArgs(), "hello") {
		t.Errorf("type sent %v", c)
	}
	call(t, s, "key", with("keys", []string{"ctrl+=", "Enter"}), &out)
	if c := <-sc.got; c.GetKind() != sight.Key || !strings.Contains(c.GetArgs(), "ctrl+=") {
		t.Errorf("key sent %v", c)
	}
}
