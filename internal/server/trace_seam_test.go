package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/grpc/metadata"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/gen/gridwell/v1/gridwellv1connect"
	"github.com/josephburnett/gridwell/api/gwerr"
	"github.com/josephburnett/gridwell/api/tracewire"
	clienttrace "github.com/josephburnett/gridwell/client/trace"
	"github.com/josephburnett/gridwell/internal/connection/dial"
	"github.com/josephburnett/gridwell/internal/trace"
)

// The whole seam in one file: the client's own records come in the API, an
// rpc crosses the router carrying the same request id, and the dump holds all
// three in one seq order. A unit test on either side of that API would pass
// with the request id dropped in the middle.
func TestADumpHoldsTheClientsRecordAndTheRPCItCaused(t *testing.T) {
	dir := t.TempDir()
	hs := serveWeb(t, mustNew(t, &Sources{}, Config{Dir: dir}))
	const reqID = "k3f9x2a"
	marker := "gesture " + reqID

	body := `{"origin":"client","src":"nav","kind":"nav","msg":"` + marker +
		`","kv":{"req":"` + reqID + `"},"cid":"c1","ct":11}` + "\n"
	res, err := hs.Client().Post(hs.URL+tracewire.Path, "application/x-ndjson", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /trace = %d, want 204", res.StatusCode)
	}

	cl := gridwellv1connect.NewGridwellClient(hs.Client(), hs.URL)
	req := connect.NewRequest(&pb.HandshakeRequest{})
	req.Header().Set(tracewire.RequestHeader, reqID)
	if _, err := cl.Handshake(context.Background(), req); err != nil {
		t.Fatalf("Handshake: %v", err)
	}

	res, err = hs.Client().Post(hs.URL+tracewire.DumpPath, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}

	var client, start, end tracewire.Record
	var lastSeq uint64
	for _, rec := range readDump(t, out.Path) {
		if rec.Seq == 0 {
			continue // the node's stats and server.yaml, after the ring
		}
		if rec.Seq <= lastSeq {
			t.Fatalf("the dump is out of order: seq %d after %d", rec.Seq, lastSeq)
		}
		lastSeq = rec.Seq
		switch {
		case rec.Msg == marker:
			client = rec
		case rec.Src == "router" && rec.KV["req"] == reqID && rec.Msg == "Handshake start":
			start = rec
		case rec.Src == "router" && rec.KV["req"] == reqID && strings.HasPrefix(rec.Msg, "Handshake ok"):
			end = rec
		}
	}
	if client.Seq == 0 {
		t.Error("the client's record is not in the dump")
	}
	if start.Seq == 0 || end.Seq == 0 {
		t.Fatalf("the router's rpc records are not both in the dump under req %q (start=%+v end=%+v)", reqID, start, end)
	}
	if client.Origin != tracewire.OriginClient || client.CID != "c1" || client.CT != 11 {
		t.Errorf("the client's record came back as %+v", client)
	}
	if start.Kind != "rpc" || end.Kind != "rpc" {
		t.Errorf("the rpc records are kinds %q and %q, want rpc", start.Kind, end.Kind)
	}
	if client.Seq >= start.Seq || start.Seq >= end.Seq {
		t.Errorf("seq is the one total order, and it does not hold: client %d, start %d, end %d",
			client.Seq, start.Seq, end.Seq)
	}
	if _, ok := end.KV["ms"]; !ok {
		t.Errorf("the exit record carries no duration: %+v", end)
	}
	if end.Origin != tracewire.OriginNode || start.Origin != tracewire.OriginNode {
		t.Errorf("an rpc record is not the node's: %+v %+v", start, end)
	}
}

// An rpc nobody tagged still says what it did; the join key is simply empty.
func TestAnRPCWithoutARequestIDIsStillTraced(t *testing.T) {
	hs := serveWeb(t, mustNew(t, &Sources{}, Config{Dir: t.TempDir()}))
	cl := gridwellv1connect.NewGridwellClient(hs.Client(), hs.URL)
	if _, err := cl.GetGrid(context.Background(), connect.NewRequest(&pb.GetGridRequest{GridId: "1"})); err == nil {
		t.Fatal("GetGrid on an unqualified id answered")
	}
	var errored bool
	for _, rec := range trace.Default().Snapshot() {
		if rec.Src == "router" && strings.HasPrefix(rec.Msg, "GetGrid error:") && rec.KV["code"] != "" {
			errored = true
		}
	}
	if !errored {
		t.Error("a failed rpc left no record carrying its code")
	}
}

// A read of a namespace this node does not declare is answered with the dead
// verdict, and its span says dead, never error, on both APIs: a dead link is
// a state. Each span names the API that served it, so a far node's call
// tells apart from this node's own in a dump.
func TestADeadAnswerIsTracedAsDead(t *testing.T) {
	srv := mustNew(t, &Sources{}, Config{Dir: t.TempDir()})
	hs := serveWeb(t, srv)
	req := connect.NewRequest(&pb.GetGridRequest{GridId: "afxl3c7/~Ym94OmltYm94"})
	req.Header().Set(tracewire.RequestHeader, "dead-web")
	gridwellv1connect.NewGridwellClient(hs.Client(), hs.URL).GetGrid(context.Background(), req)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	connAPI := ConnectionAPIServer(srv.ConnectionHandler())
	go connAPI.Serve(ln)
	t.Cleanup(func() { connAPI.Close() })
	conn, err := dial.ClientConn(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := metadata.AppendToOutgoingContext(context.Background(), tracewire.RequestHeader, "dead-conn")
	if _, err := pb.NewGridwellClient(conn).GetGrid(ctx, &pb.GetGridRequest{GridId: "afxl3c7/~Ym94OmltYm94"}); !gwerr.IsDeadLink(err) {
		t.Fatalf("GetGrid of an undeclared namespace = %v, want the dead verdict", err)
	}
	for want, api := range map[string]string{"dead-web": "web", "dead-conn": "connection"} {
		var end tracewire.Record
		for _, rec := range trace.Default().Snapshot() {
			if rec.Src == "router" && rec.KV["req"] == want && rec.Msg != "GetGrid start" {
				end = rec
			}
		}
		if end.Msg != "GetGrid dead" || end.KV["code"] != "" {
			t.Errorf("req %s ended %q code %q, want \"GetGrid dead\" with no code", want, end.Msg, end.KV["code"])
		}
		if end.KV["api"] != api {
			t.Errorf("req %s was served by api %q, want %q", want, end.KV["api"], api)
		}
	}
}

// A streaming verb is one span around the whole stream, not none.
func TestAStreamingRPCGetsBothRecords(t *testing.T) {
	hs := serveWeb(t, mustNew(t, &Sources{}, Config{Dir: t.TempDir()}))
	cl := gridwellv1connect.NewGridwellClient(hs.Client(), hs.URL)
	const reqID = "stream-req"
	req := connect.NewRequest(&pb.ReadContentRequest{TileId: "1"})
	req.Header().Set(tracewire.RequestHeader, reqID)
	stream, err := cl.ReadContent(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	for stream.Receive() {
	}
	if stream.Err() == nil {
		t.Fatal("ReadContent on an unqualified id answered")
	}
	var started, ended bool
	for _, rec := range trace.Default().Snapshot() {
		if rec.Src != "router" || rec.KV["req"] != reqID {
			continue
		}
		started = started || rec.Msg == "ReadContent start"
		ended = ended || strings.HasPrefix(rec.Msg, "ReadContent error:")
	}
	if !started || !ended {
		t.Errorf("the stream left start=%v end=%v; a streaming verb gets both", started, ended)
	}
}

// The connection API is the other API that decodes onto the same router, and it
// traces too: a node debugging a federated gesture has the far hop in its own
// ring.
func TestTheConnectionAPITracesItsRPCs(t *testing.T) {
	srv := mustNew(t, &Sources{}, Config{Dir: t.TempDir()})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hs := ConnectionAPIServer(srv.ConnectionHandler())
	go hs.Serve(ln)
	t.Cleanup(func() { hs.Close() })

	conn, err := dial.ClientConn(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	const reqID = "conn-api-req"
	ctx := metadata.AppendToOutgoingContext(context.Background(), tracewire.RequestHeader, reqID)
	if _, err := pb.NewGridwellClient(conn).Info(ctx, &pb.InfoRequest{}); err != nil {
		t.Fatalf("Info on the connection API: %v", err)
	}
	var started, ended bool
	for _, rec := range trace.Default().Snapshot() {
		if rec.Src != "router" || rec.KV["req"] != reqID {
			continue
		}
		started = started || rec.Msg == "Info start"
		ended = ended || rec.Msg == "Info ok"
	}
	if !started || !ended {
		t.Errorf("the connection API left start=%v end=%v under req %q", started, ended, reqID)
	}
}

// A span names the entity its request is about, at its start and its end, so
// a dump joins the node's work on a grid to the client's records about that
// grid without the request id. Unary and streaming, on both APIs.
func TestAnRPCSpanNamesItsRequestsEntity(t *testing.T) {
	hs := serveWeb(t, mustNew(t, &Sources{}, Config{Dir: t.TempDir()}))
	cl := gridwellv1connect.NewGridwellClient(hs.Client(), hs.URL)
	const unaryReq, streamReq = "entity-unary", "entity-stream"
	req := connect.NewRequest(&pb.GetGridRequest{GridId: "nope/g7abcde"})
	req.Header().Set(tracewire.RequestHeader, unaryReq)
	cl.GetGrid(context.Background(), req)
	sreq := connect.NewRequest(&pb.ReadContentRequest{TileId: "nope/t7abcde"})
	sreq.Header().Set(tracewire.RequestHeader, streamReq)
	if stream, err := cl.ReadContent(context.Background(), sreq); err == nil {
		for stream.Receive() {
		}
	}

	srv := mustNew(t, &Sources{}, Config{Dir: t.TempDir()})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	connAPI := ConnectionAPIServer(srv.ConnectionHandler())
	go connAPI.Serve(ln)
	t.Cleanup(func() { connAPI.Close() })
	conn, err := dial.ClientConn(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	const grpcReq = "entity-grpc"
	ctx := metadata.AppendToOutgoingContext(context.Background(), tracewire.RequestHeader, grpcReq)
	pb.NewGridwellClient(conn).GetTile(ctx, &pb.GetTileRequest{TileId: "nope/t1abcde"})

	want := map[string]string{unaryReq: "nope/g7abcde", streamReq: "nope/t7abcde", grpcReq: "nope/t1abcde"}
	starts, ends := map[string]tracewire.Record{}, map[string]tracewire.Record{}
	for _, rec := range trace.Default().Snapshot() {
		if _, ok := want[rec.KV["req"]]; !ok || rec.Src != "router" {
			continue
		}
		if strings.HasSuffix(rec.Msg, " start") {
			starts[rec.KV["req"]] = rec
		} else {
			ends[rec.KV["req"]] = rec
		}
	}
	for req, id := range want {
		for what, rec := range map[string]tracewire.Record{"start": starts[req], "end": ends[req]} {
			if got := rec.KV["id"]; got != id {
				t.Errorf("the span's %s under req %q names entity %q, want %q: %+v", what, req, got, id, rec)
			}
		}
	}
}

// The client's half of the clock: the batch client/trace builds, posted under
// the header it names, lands at the moment the client emitted each record on
// the node's clock, however slow the client's clock and however long the
// batch waited.
func TestAClientBatchLandsAtItsEmitTimeOnTheNodesClock(t *testing.T) {
	hs := serveWeb(t, mustNew(t, &Sources{}, Config{Dir: t.TempDir()}))
	skew := -time.Hour // the client's clock runs an hour slow
	c := clienttrace.New(8, "c7clock")
	emitted := time.Now().Add(skew)
	c.Emit("nav", "push", "clock-seam", nil, emitted)
	batch, _ := c.PendingBatch()
	sentAt := emitted.Add(900 * time.Millisecond) // the batch waited out its window
	req, _ := http.NewRequest(http.MethodPost, hs.URL+tracewire.Path, bytes.NewReader(batch))
	req.Header.Set(tracewire.ClockHeader, clienttrace.SendClock(sentAt))
	before := time.Now().UnixMilli()
	res, err := hs.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	after := time.Now().UnixMilli()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /trace = %d, want 204", res.StatusCode)
	}
	var rec tracewire.Record
	for _, r := range trace.Default().Snapshot() {
		if r.CID == "c7clock" {
			rec = r
		}
	}
	if rec.T < before-900 || rec.T > after-900 {
		t.Errorf("the record is stamped %d, want 900ms before receipt, in [%d, %d]", rec.T, before-900, after-900)
	}
}

// A post the node kept but whose answer the page never heard leaves its
// records owed, and the next post carries them again: the dump holds each
// record once.
func TestABatchSentAgainAfterALostAnswerIsKeptOnce(t *testing.T) {
	hs := serveWeb(t, mustNew(t, &Sources{}, Config{Dir: t.TempDir()}))
	post := func(batch []byte) {
		t.Helper()
		res, err := hs.Client().Post(hs.URL+tracewire.Path, "application/x-ndjson", bytes.NewReader(batch))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNoContent {
			t.Fatalf("POST /trace = %d, want 204", res.StatusCode)
		}
	}
	c := clienttrace.New(8, "c7resend")
	now := time.Now()
	c.Emit("drag", "drop", "delete", nil, now)
	c.Emit("rpc", "rpc", "DeleteTile start", nil, now)
	lost, _ := c.PendingBatch()
	post(lost) // the node keeps it; the ack never runs
	c.Emit("rpc", "rpc", "DeleteTile ok", nil, now)
	again, _ := c.PendingBatch()
	post(again)
	held := map[string]int{}
	for _, r := range trace.Default().Snapshot() {
		if r.CID == "c7resend" {
			held[r.Msg]++
		}
	}
	for _, msg := range []string{"delete", "DeleteTile start", "DeleteTile ok"} {
		if held[msg] != 1 {
			t.Errorf("the dump holds %q %d times, want once: %v", msg, held[msg], held)
		}
	}
}

// A list read's span says how many ids it named, on the client's half and
// the node's, so a dump reads one paint's bodies as one call of n.
func TestAListReadSpanCarriesItsCount(t *testing.T) {
	hs := serveWeb(t, mustNew(t, &Sources{}, Config{Dir: t.TempDir()}))
	c := clienttrace.New(16, "c7list")
	cl := gridwellv1connect.NewGridwellClient(hs.Client(), hs.URL,
		connect.WithInterceptors(clienttrace.Interceptor(c, time.Now)))
	stream, err := cl.ReadContent(context.Background(), connect.NewRequest(&pb.ReadContentRequest{TileIds: []string{"nope/t7abcde", "nope/t8abcde"}}))
	if err != nil {
		t.Fatal(err)
	}
	for stream.Receive() {
	}
	stream.Close()
	var req string
	var client []tracewire.Record
	for _, line := range bytes.Split(c.UnsentBatch(), []byte("\n")) {
		var rec tracewire.Record
		if json.Unmarshal(line, &rec) == nil && strings.HasPrefix(rec.Msg, "ReadContent") {
			client = append(client, rec)
			req = rec.KV["req"]
		}
	}
	var node []tracewire.Record
	for _, rec := range trace.Default().Snapshot() {
		if rec.Src == "router" && rec.KV["req"] == req {
			node = append(node, rec)
		}
	}
	if len(client) != 2 || len(node) != 2 {
		t.Fatalf("a list read left %d client and %d node records, want a start and an end each", len(client), len(node))
	}
	for _, rec := range append(client, node...) {
		if rec.KV["n"] != "2" {
			t.Errorf("%s %q carries n=%q, want 2", rec.Origin, rec.Msg, rec.KV["n"])
		}
	}
}
