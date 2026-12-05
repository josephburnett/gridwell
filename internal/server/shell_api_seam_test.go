package server

// The shell API, crossed for real: the client stack the wasm client runs
// (client/shellstream, client/shellws) dials WebHandler behind the auth cookie
// and the bytes come back through the whole chain to the PTY. Everything that
// could drift — the address, the frame kinds, the exit verdict — has one owner
// in client/shellwire, and this proves both ends read it the same way.

import (
	"bytes"
	"context"
	"errors"
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/idshape"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/coder/websocket"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/shellstream"
	"github.com/josephburnett/gridwell/client/shellwire"
	"github.com/josephburnett/gridwell/client/shellws"
	"github.com/josephburnett/gridwell/internal/claimtest"
	"github.com/josephburnett/gridwell/internal/local"
	"github.com/josephburnett/gridwell/internal/local/shelldriver"
	"github.com/josephburnett/gridwell/internal/local/shellsvc"
	"github.com/josephburnett/gridwell/internal/local/shellsvc/shellsvctest"
	"github.com/josephburnett/gridwell/internal/local/store"
	"github.com/josephburnett/gridwell/internal/local/tmux"
	"github.com/josephburnett/gridwell/internal/trace"
)

// shellAPIFixture stands up the real web API over a home namespace
// whose PTY backend is the fake echoing streamer.
type shellAPIFixture struct {
	hs   *httptest.Server
	cl   *rpc.Client
	fake *shellsvctest.FakeStreamer
	root string
	uuid string
}

func newShellAPIFixture(t *testing.T, cfg Config, tweak ...func(*Server)) *shellAPIFixture {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if cfg.ID == "" {
		cfg.ID = idshape.NewShortID()
	}
	st.SetNodeID(cfg.ID)
	uuid := cfg.ID
	fake := shellsvctest.New()
	client := local.New(st, shellsvc.NewManager(fake))
	reg := &Sources{}
	reg.Home = client
	bareRoot, err := st.RootGridID(context.Background())
	if err != nil {
		t.Fatalf("root grid: %v", err)
	}
	srv := mustNew(t, reg, cfg)
	for _, fn := range tweak {
		fn(srv)
	}
	hs := serveWeb(t, srv)
	return &shellAPIFixture{
		hs:   hs,
		cl:   rpc.NewClient(hs.Client(), hs.URL, connect.WithProtoJSON()),
		fake: fake,
		root: uuid + "/" + bareRoot,
		uuid: uuid,
	}
}

func (f *shellAPIFixture) createShell(t *testing.T, x, y int64) *gridwellv1.Tile {
	t.Helper()
	tile, err := f.cl.CreateTile(context.Background(), &gridwellv1.CreateTileRequest{GridId: f.root, Tile: &gridwellv1.Tile{Kind: rpc.KindShell, X: x, Y: y, W: 1, H: 1}})
	if err != nil {
		t.Fatalf("CreateShell: %v", err)
	}
	return tile
}

// clientStack is the wasm client's own transport, wired to channels a test
// can read: the lifecycle registry over the WebSocket dialer.
type clientStack struct {
	reg  *shellstream.Registry
	out  chan []byte
	exit chan shellstream.Exit
}

func (f *shellAPIFixture) clientStack() *clientStack {
	cs := &clientStack{out: make(chan []byte, 64), exit: make(chan shellstream.Exit, 4)}
	dial := shellws.Dialer(shellws.Options{
		Origin: f.hs.URL,
		// A browser supplies the page's own cookie; off-browser the test
		// must (helpers_test.serveWeb seeded the jar).
		HTTPClient: f.hs.Client(),
	})
	cs.reg = shellstream.New(dial,
		func(_ string, b []byte) { cs.out <- append([]byte(nil), b...) },
		func(e shellstream.Exit) { cs.exit <- e })
	return cs
}

func waitAttachment(t *testing.T, fake *shellsvctest.FakeStreamer) *shellsvctest.FakeAttachment {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if s := fake.LastAttachment(); s != nil {
			return s
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no PTY opened within 3s")
	return nil
}

// The end-to-end proof: a keystroke typed into the client stack reaches the
// PTY and its echo comes back as terminal output.
func TestShellAPIRoundTripsBytes(t *testing.T) {
	f := newShellAPIFixture(t, Config{})
	tile := f.createShell(t, 0, 0)
	cs := f.clientStack()
	cs.reg.Open(tile.Id, tile.Id, 100, 40)
	t.Cleanup(func() { cs.reg.Close(tile.Id) })

	att := waitAttachment(t, f.fake)
	if att.OpenMode != tmux.ModeCreate {
		t.Errorf("a fresh tile opened in %v, want ModeCreate", att.OpenMode)
	}
	// The bind's size rides the handshake, not a later frame.
	if att.InitialCols != 100 || att.InitialRows != 40 {
		t.Errorf("PTY opened at %dx%d, want 100x40", att.InitialCols, att.InitialRows)
	}

	cs.reg.Write(tile.Id, []byte("echo me"))
	select {
	case got := <-cs.out:
		if string(got) != "echo me" {
			t.Errorf("round trip = %q, want %q", got, "echo me")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no PTY output within 3s")
	}
}

// A resize is a TEXT control frame in one direction only; it must reach the
// PTY unclamped by the API (shellsvc.ClampSize owns the bounds).
func TestShellAPIForwardsResize(t *testing.T) {
	f := newShellAPIFixture(t, Config{})
	tile := f.createShell(t, 0, 0)
	cs := f.clientStack()
	cs.reg.Open(tile.Id, tile.Id, 80, 24)
	t.Cleanup(func() { cs.reg.Close(tile.Id) })
	att := waitAttachment(t, f.fake)

	cs.reg.Resize(tile.Id, 120, 50)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if rs := att.Resizes(); len(rs) > 0 {
			if rs[len(rs)-1] != [2]uint16{120, 50} {
				t.Fatalf("resize = %v, want [120 50]", rs[len(rs)-1])
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("resize never reached the PTY")
}

// Two tiles naming one tmux, a shell and its copy, attached from two
// clients: the second takes the tmux over, so the first viewer's stream
// ends clean, and the one PTY is reused rather than a second tmux client
// attached.
func TestShellAPIAttachesTwoTilesOnOneTmuxOnce(t *testing.T) {
	f := newShellAPIFixture(t, Config{})
	a := f.createShell(t, 0, 0)
	b, err := f.cl.CopyTile(context.Background(), &gridwellv1.CopyTileRequest{TileId: a.Id, DestGridId: f.root, X: 2})
	if err != nil {
		t.Fatal(err)
	}
	if rpc.ShellTmux(b) != a.Id {
		t.Fatalf("the copy names tmux %q, want %q", rpc.ShellTmux(b), a.Id)
	}
	first, second := f.clientStack(), f.clientStack()
	first.reg.Open(a.Id, a.Id, 80, 24)
	t.Cleanup(func() { first.reg.Close(a.Id) })
	waitAttachment(t, f.fake)
	second.reg.Open(a.Id, b.Id, 100, 40)
	t.Cleanup(func() { second.reg.Close(a.Id) })

	select {
	case e := <-first.exit:
		if e.TmuxGone || e.Message != "" {
			t.Errorf("the evicted viewer ended with %+v, want a clean end", e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the first viewer was never evicted")
	}
	second.reg.Write(a.Id, []byte("one tmux"))
	select {
	case got := <-second.out:
		if string(got) != "one tmux" {
			t.Errorf("round trip = %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no output on the second tile within 3s")
	}
	if n := f.fake.AttachmentCount(); n != 1 {
		t.Errorf("opened %d PTYs, want 1: one attached client per tmux", n)
	}
}

// The verdict crosses the seam: a snapshotted tile whose tmux is gone
// must reach the client as tmuxGone, the fact the refresh affordance reads
// through shellconn.DecideShellRefreshVisible. It rides the API's exit frame,
// and shellEndVerdict is the one owner of the classification.
func TestShellAPIReportsTmuxGone(t *testing.T) {
	f := newShellAPIFixture(t, Config{})
	tile := f.createShell(t, 0, 0)
	// A frozen snapshot means "do not fabricate a new bash behind the
	// JPEG"; with no live tmux, the attach is refused.
	if _, err := f.cl.SetTile(context.Background(), &gridwellv1.SetTileRequest{TileId: tile.Id, Tile: &gridwellv1.Tile{Kind: rpc.KindShell}, Preview: []byte("jpegbytes")}); err != nil {
		t.Fatalf("SetShellPreview: %v", err)
	}
	cs := f.clientStack()
	cs.reg.Open(tile.Id, tile.Id, 80, 24)
	select {
	case e := <-cs.exit:
		if !e.TmuxGone {
			t.Fatalf("exit = %+v, want TmuxGone", e)
		}
		if e.TileID != tile.Id || e.Message == "" {
			t.Fatalf("exit = %+v, want the tile and a reason", e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no exit reported within 3s")
	}
	if f.fake.AttachmentCount() != 0 {
		t.Errorf("a dead snapshotted tmux must not spawn a fresh PTY")
	}
}

// An end the node gives its reason for is said, a takeover by another screen
// among them; a socket that breaks under the attachment is not, and only that
// one is a drop a live pane rejoins (shellconn.DecideEnd).
func TestShellAPIEndsSayWhetherTheNodeSaidThem(t *testing.T) {
	f := newShellAPIFixture(t, Config{})
	tile := f.createShell(t, 0, 0)
	exitOf := func(cs *clientStack) shellstream.Exit {
		t.Helper()
		select {
		case e := <-cs.exit:
			return e
		case <-time.After(3 * time.Second):
			t.Fatal("no exit reported within 3s")
		}
		return shellstream.Exit{}
	}

	first := f.clientStack()
	first.reg.Open(tile.Id, tile.Id, 80, 24)
	waitAttachment(t, f.fake)
	// The taking attachment rides a socket the test can break, as a sleep
	// breaks one.
	var mu sync.Mutex
	var conns []net.Conn
	var d net.Dialer
	breakable := &http.Client{Jar: f.hs.Client().Jar, Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := d.DialContext(ctx, network, addr)
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
			return c, err
		}}}
	second := &clientStack{out: make(chan []byte, 64), exit: make(chan shellstream.Exit, 4)}
	second.reg = shellstream.New(shellws.Dialer(shellws.Options{Origin: f.hs.URL, HTTPClient: breakable}),
		func(_ string, b []byte) { second.out <- b }, func(e shellstream.Exit) { second.exit <- e })
	second.reg.Open(tile.Id, tile.Id, 80, 24)
	t.Cleanup(func() { second.reg.Close(tile.Id) })
	if e := exitOf(first); !e.Said || e.TmuxGone {
		t.Errorf("a takeover's end = %+v, want said, the tmux not gone", e)
	}

	second.reg.Write(tile.Id, []byte("up"))
	select {
	case <-second.out:
	case <-time.After(3 * time.Second):
		t.Fatal("the taking attachment never echoed")
	}
	mu.Lock()
	for _, c := range conns {
		_ = c.Close()
	}
	mu.Unlock()
	if e := exitOf(second); e.Said || e.TmuxGone {
		t.Errorf("a broken socket's end = %+v, want unsaid", e)
	}
}

// A platform with no PTY refuses at the driver, and that refusal reaches the
// user as an exit frame carrying the reason: shelldriver returns
// ErrShellsUnavailable, shellsvc hands it up, and the API turns it into the
// client's exit message. A refusal that only logged would look like the shell
// silently vanished. Not TmuxGone: nothing went away, the node simply
// cannot host one.
func TestShellAPISurfacesADriverThatCannotOpen(t *testing.T) {
	f := newShellAPIFixture(t, Config{})
	f.fake.OpenErr = shelldriver.ErrShellsUnavailable
	tile := f.createShell(t, 0, 0)
	cs := f.clientStack()
	cs.reg.Open(tile.Id, tile.Id, 80, 24)
	select {
	case e := <-cs.exit:
		if e.TileID != tile.Id {
			t.Fatalf("exit = %+v, want it addressed to the opened tile", e)
		}
		if !strings.Contains(e.Message, "unavailable") {
			t.Fatalf("exit message = %q; want the driver's reason carried to the user", e.Message)
		}
		if e.TmuxGone {
			t.Errorf("exit = %+v; a node that cannot host a PTY is not a tmux that went away", e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a driver that cannot open must surface, not hang")
	}
}

// An attach to an id no namespace owns fails on the HANDSHAKE — the client
// sees a failed dial, not a socket that opens and dies.
func TestShellAPIRefusesUnknownTile(t *testing.T) {
	f := newShellAPIFixture(t, Config{})
	cs := f.clientStack()
	cs.reg.Open("nosuch1/9", "nosuch1/9", 80, 24)
	select {
	case e := <-cs.exit:
		if e.TmuxGone || e.Message == "" {
			t.Fatalf("exit = %+v, want a plain failure with a reason", e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("an unroutable attach must surface, not hang")
	}
}

// The API is the SAME gate as every other page request: no cookie, no PTY.
// (The /content/ API is the one cookie-exempt path; the shell API is not
// it — a leaked content token must never reach a shell.)
func TestShellAPIRequiresTheAuthCookie(t *testing.T) {
	f := newShellAPIFixture(t, Config{})
	tile := f.createShell(t, 0, 0)
	addr, err := shellwire.AttachURL(f.hs.URL, "", "", tile.Id, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// A bare client: no cookie jar.
	conn, resp, err := websocket.Dial(ctx, addr, &websocket.DialOptions{HTTPClient: &http.Client{}})
	if err == nil {
		conn.Close(websocket.StatusNormalClosure, "")
		t.Fatal("the shell API opened without the auth cookie")
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated dial: want 401, got %v", resp)
	}
	if f.fake.AttachmentCount() != 0 {
		t.Error("an unauthenticated dial must not touch the PTY")
	}
}

// Same-origin: another page on the machine must not be able to open a
// socket to the user's shell on the strength of the browser's cookie.
func TestShellAPIRefusesCrossOrigin(t *testing.T) {
	f := newShellAPIFixture(t, Config{})
	tile := f.createShell(t, 0, 0)
	addr, err := shellwire.AttachURL(f.hs.URL, "", "", tile.Id, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, addr, &websocket.DialOptions{
		HTTPClient: f.hs.Client(), // authenticated, as a browser would be
		HTTPHeader: http.Header{"Origin": []string{"http://evil.example.com"}},
	})
	if err == nil {
		conn.Close(websocket.StatusNormalClosure, "")
		t.Fatal("a cross-origin page opened the shell API")
	}
	if f.fake.AttachmentCount() != 0 {
		t.Error("a cross-origin dial must not touch the PTY")
	}
}

// disable_shells closes THIS API too — the node-wide refusal lives on the
// one shared shell route, so neither API can be the exception.
func TestShellAPIRefusedWhenShellsDisabled(t *testing.T) {
	off := newShellAPIFixture(t, Config{DisableShells: true})
	// Any shell id at all: the refusal precedes resolution, exactly as it
	// does on the node export, so it cannot depend on the tile existing.
	addr, err := shellwire.AttachURL(off.hs.URL, "", "", off.uuid+"/1", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, addr, &websocket.DialOptions{HTTPClient: off.hs.Client()})
	if err == nil {
		conn.Close(websocket.StatusNormalClosure, "")
		t.Fatal("the shell API opened on a shells-disabled node")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("shells-disabled dial: want 403, got %v", resp)
	}
}

// tinyReadBuffer shrinks a connection's receive buffer. A peer that stops
// reading then wedges the writer after kilobytes, rather than after however
// much the kernel decides to buffer, which is what makes the two tests below
// about the timeout instead of about autotuning.
func tinyReadBuffer(c net.Conn) net.Conn {
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetReadBuffer(4096)
	}
	return c
}

// deafClient carries hs's auth cookie on a socket that fills fast.
func deafClient(hs *httptest.Server) *http.Client {
	var d net.Dialer
	return &http.Client{
		Jar: hs.Client().Jar,
		Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := d.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return tinyReadBuffer(c), nil
		}},
	}
}

// deafListener accepts and never reads what arrives.
type deafListener struct{ net.Listener }

func (l deafListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return tinyReadBuffer(c), nil
}

// A viewer that stops draining its socket must not pin the PTY reader: the
// API bounds one output frame by the server's shell write timeout and the
// attachment ends with the PTY released. Without the bound the writer parks
// forever and the tile stays held by a viewer that is no longer listening.
// The bound is the server's own, because 30 seconds is not a test and a
// package-wide one would be lowered under APIs already serving.
func TestShellAPIReleasesThePTYWhenTheViewerStopsDraining(t *testing.T) {
	const bound = 250 * time.Millisecond
	f := newShellAPIFixture(t, Config{}, func(s *Server) { s.shellWriteTimeout = bound })
	tile := f.createShell(t, 0, 0)
	addr, err := shellwire.AttachURL(f.hs.URL, "", "", tile.Id, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, addr, &websocket.DialOptions{HTTPClient: deafClient(f.hs)})
	if err != nil {
		t.Fatalf("dial the shell API: %v", err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	att := waitAttachment(t, f.fake)

	// Keystrokes the fake PTY echoes back, at a volume no socket buffer
	// holds, to a client that never reads a frame.
	blob := bytes.Repeat([]byte("x"), 1<<20)
	for i := 0; i < 4; i++ {
		if err := conn.Write(ctx, websocket.MessageBinary, blob); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
	}

	deadline := time.Now().Add(20 * bound)
	for !att.IsClosed() {
		if time.Now().After(deadline) {
			t.Fatalf("the PTY was still held %v after the viewer stopped draining; the write bound is %v", 20*bound, bound)
		}
		time.Sleep(bound / 10)
	}
}

// The client's half of the same bound: keystrokes must not park in a wedged
// socket. client/shellws has no tests of its own, so its write bound is bound
// here, where the client stack is already dialed for real. The far end is a
// socket that accepts the upgrade and reads nothing — the shape a hung host
// presents; the API itself never stops reading, so it cannot play that part.
func TestShellClientSurfacesAWedgedSocket(t *testing.T) {
	const bound = 250 * time.Millisecond

	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	deaf := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		<-stop
		conn.CloseNow()
	}))
	deaf.Listener = deafListener{deaf.Listener}
	deaf.Start()

	exit := make(chan shellstream.Exit, 4)
	reg := shellstream.New(shellws.Dialer(shellws.Options{Origin: deaf.URL, HTTPClient: deaf.Client(), WriteTimeout: bound}),
		func(string, []byte) {}, func(e shellstream.Exit) { exit <- e })
	reg.Open("wedged1/9", "wedged1/9", 80, 24)
	t.Cleanup(func() { reg.Close("wedged1/9") })

	// More keystrokes than any socket buffer holds, at a far end that reads
	// none of them.
	blob := bytes.Repeat([]byte("x"), 1<<20)
	for i := 0; i < 4; i++ {
		reg.Write("wedged1/9", blob)
	}

	select {
	case e := <-exit:
		// The timed-out write tears the socket down, so the read loop may
		// reach the end first; either way the viewer is told, with a reason.
		if e.Message == "" || e.TmuxGone {
			t.Fatalf("exit = %+v, want the wedged socket reported with a reason and no claim the tmux died", e)
		}
	case <-time.After(20 * bound):
		t.Fatalf("a wedged socket parked the terminal for %v; the write bound is %v", 20*bound, bound)
	}
}

// Both wedge tests above run at a bound of their own, so neither would notice
// the declared values drifting, and the API reads the Server's field rather
// than the constant. Thirty seconds is the budget a briefly stalled peer gets
// before its socket counts as gone: long enough that a paused viewer or a slow
// hop is not killed, short enough that nothing holds a PTY for a minute.
func TestShellWriteBoundsAreTheDeclaredOnes(t *testing.T) {
	if defaultShellWriteTimeout != 30*time.Second {
		t.Errorf("the API bounds a PTY-output frame write at %v, want 30s", defaultShellWriteTimeout)
	}
	if shellws.DefaultWriteTimeout != 30*time.Second {
		t.Errorf("the client bounds a keystroke frame write at %v, want 30s", shellws.DefaultWriteTimeout)
	}
	srv := mustNew(t, &Sources{}, Config{})
	if srv.shellWriteTimeout != defaultShellWriteTimeout {
		t.Errorf("New built a server bounding writes at %v, want defaultShellWriteTimeout (%v)", srv.shellWriteTimeout, defaultShellWriteTimeout)
	}
}

// A shell attachment that opens and closes is a PTY's whole life on this
// node, and the ring is where it is written down: the tile, the open, and how
// the attachment ended, with the bytes it carried each way.
func TestTheShellAPITracesAnAttachment(t *testing.T) {
	f := newShellAPIFixture(t, Config{})
	tile := f.createShell(t, 6, 6)
	cs := f.clientStack()
	cs.reg.Open(tile.Id, tile.Id, 20, 10)
	waitAttachment(t, f.fake)
	cs.reg.Write(tile.Id, []byte("echo me"))
	select {
	case <-cs.out:
	case <-time.After(3 * time.Second):
		t.Fatal("no PTY output within 3s")
	}
	cs.reg.Close(tile.Id)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var opened, closed bool
		for _, rec := range trace.Default().Snapshot() {
			if rec.Src != "shellapi" || rec.KV["tile"] != tile.Id {
				continue
			}
			opened = opened || rec.Msg == "open"
			if strings.HasPrefix(rec.Msg, "close") {
				closed = true
				if rec.KV["in_bytes"] != "7" || rec.KV["out_bytes"] != "7" {
					t.Errorf("the close carried in %s and out %s bytes, want 7 each way", rec.KV["in_bytes"], rec.KV["out_bytes"])
				}
			}
		}
		if opened && closed {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("the attachment left no open and close records")
}

// A refused attach never touches a PTY, and that refusal is the record.
func TestTheShellAPITracesARefusal(t *testing.T) {
	f := newShellAPIFixture(t, Config{DisableShells: true})
	res, err := f.hs.Client().Get(f.hs.URL + shellwire.Path + "?" + shellwire.QueryTileID + "=" + f.uuid + "/1")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	for _, rec := range trace.Default().Snapshot() {
		if rec.Src == "shellapi" && rec.KV["tile"] == f.uuid+"/1" && strings.HasPrefix(rec.Msg, "refused:") {
			return
		}
	}
	t.Error("a refused attach left no record")
}

// A delete the user asked for lands even when the tmux it ends will not
// stop, and the answer at the API says so instead of a log line.
func TestADeleteThatLeavesTheTmuxRunningSaysSo(t *testing.T) {
	ctx := context.Background()
	f := newShellAPIFixture(t, Config{ID: "lnode1"})
	sh := f.createShell(t, 0, 0)
	f.fake.KillErr = errors.New("tmux: server exited unexpectedly")
	if resp, err := f.cl.DeleteTile(ctx, claimtest.Claimed(t, f.cl, &gridwellv1.DeleteTileRequest{TileId: sh.Id})); err != nil || resp.TmuxLeft != "" {
		t.Fatalf("to the trash = (%v, %v), want a clean delete: the trash keeps the tmux", resp, err)
	}
	resp, err := f.cl.DeleteTile(ctx, claimtest.Claimed(t, f.cl, &gridwellv1.DeleteTileRequest{TileId: sh.Id}))
	if err != nil {
		t.Fatalf("destroy = %v, want it to land", err)
	}
	if !strings.Contains(resp.TmuxLeft, "server exited unexpectedly") {
		t.Fatalf("tmux_left = %q, want the reason the tmux is still running", resp.TmuxLeft)
	}
	if _, err := f.cl.GetTile(ctx, sh.Id); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("the row after the destroy: %v, want NotFound", err)
	}
}
