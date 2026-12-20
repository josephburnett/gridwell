package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/sight"
	"github.com/josephburnett/gridwell/internal/mcpapi"
	"github.com/josephburnett/gridwell/internal/namespace"
)

// screen is a page showing the node whose commands answer reaches: its
// stream open, its view said, every command it reads handed to answer, which
// answers it through the web API as the page does, or not at all.
type screen struct {
	cl     *rpc.Client
	cancel context.CancelFunc
	got    chan *gridwellv1.Command
	ctl    chan *gridwellv1.Control
}

func openScreen(t *testing.T, hs *httptest.Server, grid string, answer func(*rpc.Client, *gridwellv1.Command)) *screen {
	t.Helper()
	cl := rpc.NewClient(hs.Client(), hs.URL, connect.WithProtoJSON())
	ctx, cancel := context.WithCancel(context.Background())
	stream, err := cl.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sc := &screen{cl: cl, cancel: cancel, got: make(chan *gridwellv1.Command, 8), ctl: make(chan *gridwellv1.Control, 8)}
	t.Cleanup(func() { cancel(); _ = stream.Close() })
	go func() {
		for {
			ev, ok, _ := stream.Recv()
			if !ok {
				return
			}
			if c := ev.GetControl(); c != nil {
				sc.ctl <- c
			}
			if c := ev.GetCommand(); c != nil {
				sc.got <- c
				if answer != nil {
					answer(cl, c)
				}
			}
		}
	}()
	say(t, cl, "desktop", focusedOn(grid))
	return sc
}

// answerSight answers every command ok with a sight of one pane on grid.
func answerSight(grid string) func(*rpc.Client, *gridwellv1.Command) {
	return func(cl *rpc.Client, c *gridwellv1.Command) {
		b, _ := json.Marshal(sight.Sight{Width: 800, Height: 600, Panes: []sight.Pane{{ID: "p1", Grid: grid, Focused: true,
			Tiles: []sight.Tile{{ID: "n/5", Kind: "text", Rect: sight.Rect{X: 10, Y: 10, W: 40, H: 40}}}}},
			Keyboard: sight.Keyboard{Owner: "canvas", Pane: "p1"}, Control: sight.Control{State: "free"}})
		_ = cl.Answer(context.Background(), c.GetId(), "ok", b)
	}
}

// look sends a command on the screen's stream and answers the sight its page
// answered through the web API.
func TestMCPLookAnswersWhatThePageAnswers(t *testing.T) {
	var srv *Server
	f := newShellAPIFixture(t, Config{}, func(s *Server) { srv = s })
	s := agentAt(t, f.hs, nil)
	sc := openScreen(t, f.hs, f.root, answerSight(f.root))
	waitOpen(t, srv, sc.cl.Session())

	var out sight.Sight
	call(t, s, "look", map[string]any{"session": sc.cl.Session()}, &out)
	if len(out.Panes) != 1 || out.Panes[0].Grid != f.root || len(out.Panes[0].Tiles) != 1 || out.Keyboard.Owner != "canvas" {
		t.Fatalf("look = %+v", out)
	}
	if c := <-sc.got; c.GetKind() != sight.Look {
		t.Errorf("command = %v, want look", c)
	}
}

// A refusal, a session not showing, an away one, and a stream closing while
// the command waits are each the tool's error with its reason.
func TestMCPLookFailures(t *testing.T) {
	var srv *Server
	f := newShellAPIFixture(t, Config{}, func(s *Server) { srv = s })
	s := agentAt(t, f.hs, nil)
	refuse := openScreen(t, f.hs, f.root, func(cl *rpc.Client, c *gridwellv1.Command) {
		_ = cl.Answer(context.Background(), c.GetId(), "refused: not on screen", nil)
	})
	silent := openScreen(t, f.hs, f.root, nil)
	waitOpen(t, srv, refuse.cl.Session())
	waitOpen(t, srv, silent.cl.Session())

	refusedWith := func(session, want string) {
		t.Helper()
		res := callRaw(t, s, "look", map[string]any{"session": session})
		if !res.IsError || !strings.Contains(toolText(res), want) {
			t.Errorf("look %s = %s, want refused with %q", session, toolText(res), want)
		}
	}
	refusedWith(refuse.cl.Session(), "refused: not on screen")
	refusedWith("nobody", "no screen")

	done := make(chan string, 1)
	go func() {
		res := callRaw(t, s, "look", map[string]any{"session": silent.cl.Session()})
		done <- toolText(res)
	}()
	<-silent.got
	silent.cancel()
	select {
	case got := <-done:
		if !strings.Contains(got, "went away") {
			t.Errorf("a stream closing mid-command answered %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the command outlived its screen's stream")
	}
	deadline := time.Now().Add(3 * time.Second)
	for sessionOpen(srv, silent.cl.Session()) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	refusedWith(silent.cl.Session(), "away")
}

// The connection API has no Answer: it serves namespace.Namespace, which
// does not carry the verb, so only the web API reaches the router's.
func TestAnswerIsTheWebAPIsAlone(t *testing.T) {
	for _, verb := range pageVerbs {
		if _, ok := reflect.TypeFor[namespace.Namespace]().MethodByName(verb); ok {
			t.Errorf("namespace.Namespace carries %s, so the connection API serves it", verb)
		}
		// The MCP API reaches the node through its router and mcpapi.Screens.
		if _, ok := reflect.TypeFor[mcpapi.Screens]().MethodByName(verb); ok {
			t.Errorf("mcpapi.Screens carries %s, so an agent's tool can call it", verb)
		}
	}
	var srv *Server
	newShellAPIFixture(t, Config{}, func(s *Server) { srv = s })
	if _, err := (&router{srv: srv}).Answer(context.Background(), &gridwellv1.AnswerRequest{Session: "x", Id: "1"}); err == nil {
		t.Error("an answer nobody waits for was taken")
	}
}

// pageVerbs are the verbs only a page on the web API may call.
var pageVerbs = []string{"Answer", "SetControl"}

func sessionOpen(srv *Server, id string) bool {
	for _, x := range srv.Sessions() {
		if x.ID == id && x.Open {
			return true
		}
	}
	return false
}

func waitOpen(t *testing.T, srv *Server, id string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !sessionOpen(srv, id) {
		if time.Now().After(deadline) {
			t.Fatalf("session %s never opened", id)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
