package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/modelcontextprotocol/go-sdk/mcp"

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
		_ = cl.Answer(context.Background(), c.GetId(), "ok", b, nil)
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

// look with picture asks the page for one and answers it as image content
// after the sight, whose picture field says how it maps to the screen; the
// trace a dump reads carries none of its bytes.
func TestMCPLookAnswersThePicture(t *testing.T) {
	var srv *Server
	f := newShellAPIFixture(t, Config{}, func(s *Server) { srv = s })
	s := agentAt(t, f.hs, nil)
	jpeg := append([]byte{0xff, 0xd8, 0xff}, []byte("a picture of the screen, not for any dump")...)
	sc := openScreen(t, f.hs, f.root, func(cl *rpc.Client, c *gridwellv1.Command) {
		var args sight.LookArgs
		_ = json.Unmarshal([]byte(c.GetArgs()), &args)
		seen := sight.Sight{Width: 800, Height: 600, Keyboard: sight.Keyboard{Owner: "canvas"}, Control: sight.Control{State: "free"}}
		var pic []byte
		if args.Picture {
			seen.Picture, pic = &sight.Picture{Width: 800, Height: 600, Scale: 1}, jpeg
		}
		b, _ := json.Marshal(seen)
		_ = cl.Answer(context.Background(), c.GetId(), "ok", b, pic)
	})
	waitOpen(t, srv, sc.cl.Session())

	res := callRaw(t, s, "look", map[string]any{"session": sc.cl.Session(), "picture": true})
	if res.IsError || len(res.Content) != 2 {
		t.Fatalf("look with picture = %+v", res.Content)
	}
	img, ok := res.Content[1].(*mcp.ImageContent)
	if !ok || img.MIMEType != "image/jpeg" || !bytes.Equal(img.Data, jpeg) {
		t.Fatalf("the second content = %#v, want the page's JPEG", res.Content[1])
	}
	var out sight.Sight
	if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &out); err != nil || out.Picture == nil || out.Picture.Scale != 1 {
		t.Fatalf("the sight beside the picture = %+v (%v)", out, err)
	}
	if res := callRaw(t, s, "look", map[string]any{"session": sc.cl.Session()}); len(res.Content) != 1 {
		t.Errorf("look without picture answered %d contents, want the sight alone", len(res.Content))
	}
	dump := toolText(callRaw(t, s, "dump", map[string]any{"limit": 2000}))
	if strings.Contains(dump, "not for any dump") || strings.Contains(dump, base64.StdEncoding.EncodeToString(jpeg[:12])) {
		t.Error("the dump carries the picture's bytes")
	}
}

// A refusal, a session not showing, an away one, and a stream closing while
// the command waits are each the tool's error with its reason.
func TestMCPLookFailures(t *testing.T) {
	var srv *Server
	f := newShellAPIFixture(t, Config{}, func(s *Server) { srv = s })
	s := agentAt(t, f.hs, nil)
	refuse := openScreen(t, f.hs, f.root, func(cl *rpc.Client, c *gridwellv1.Command) {
		_ = cl.Answer(context.Background(), c.GetId(), "refused: not on screen", nil, nil)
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
