package node

// The drain bound, from both sides. Close cancels every request context and
// then waits closeDrainWait for the APIs to empty: a handler that honors the
// cancellation costs the shutdown nothing, and one that does not costs it the
// bound exactly once.

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/josephburnett/gridwell/internal/local/store"
	"github.com/josephburnett/gridwell/internal/server"
	"github.com/josephburnett/gridwell/internal/sourcecache"
)

// setCloseDrainWait rewrites the drain bound for one test and restores it.
func setCloseDrainWait(t *testing.T, d time.Duration) time.Duration {
	t.Helper()
	was := closeDrainWait
	t.Cleanup(func() { closeDrainWait = was })
	closeDrainWait = d
	return closeDrainWait
}

// nodeOn is a node whose web API runs h on a real listener, with the
// production wiring of request contexts: one cancellable base context that
// Close cancels.
func nodeOn(t *testing.T, h http.Handler) *Node {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "gridwell.db"))
	if err != nil {
		t.Fatal(err)
	}
	requestCtx, cancel := context.WithCancel(context.Background())
	// The API's one server shape, so the drain under test is the one the node
	// runs.
	srv := server.WebAPIServer(h)
	srv.BaseContext = func(net.Listener) context.Context { return requestCtx }
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	// A Node always holds a cache store, unavailable or not, as Start builds it.
	return &Node{Ln: ln, st: st, cache: sourcecache.Unavailable("no cache in this test"), webSrv: srv, cancelRequest: cancel}
}

// nodeServing is nodeOn running handle, returned once a request is inside it.
func nodeServing(t *testing.T, handle func(ctx context.Context)) *Node {
	t.Helper()
	in := make(chan struct{})
	var once bool
	n := nodeOn(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !once {
			once = true
			close(in)
		}
		handle(r.Context())
	}))
	go func() {
		res, err := http.Get("http://" + n.Ln.Addr().String() + "/")
		if err == nil {
			res.Body.Close()
		}
	}()
	select {
	case <-in:
	case <-time.After(10 * time.Second):
		t.Fatal("the request never reached the handler")
	}
	return n
}

// A request that ignores its own cancellation — a blocked syscall, a wedged
// disk — must not hold the shutdown open past the bound.
func TestCloseGivesUpOnADrainAtItsBound(t *testing.T) {
	wait := setCloseDrainWait(t, 200*time.Millisecond)
	stuck := make(chan struct{})
	t.Cleanup(func() { close(stuck) })
	n := nodeServing(t, func(context.Context) { <-stuck })

	type outcome struct {
		took time.Duration
		err  error
	}
	done := make(chan outcome, 1)
	start := time.Now()
	go func() {
		err := n.Close()
		done <- outcome{time.Since(start), err}
	}()
	var got outcome
	select {
	case got = <-done:
	case <-time.After(3 * wait / 2):
		t.Fatalf("Close was still draining after %v — the drain must be bounded by closeDrainWait (%v)", 3*wait/2, wait)
	}
	if got.took < wait {
		t.Fatalf("Close returned after %v, before closeDrainWait (%v) — an in-flight request gets the whole drain", got.took, wait)
	}
	if !errors.Is(got.err, context.DeadlineExceeded) {
		t.Fatalf("Close = %v, want the drain's own deadline — an abandoned request is not a silent shutdown", got.err)
	}
}

// The other side of the same bound: the cancellation Close sends first is what
// normally ends a request, so a handler that honors it costs the shutdown none
// of the wait.
func TestCloseReturnsAsSoonAsTheAPIsEmpty(t *testing.T) {
	// Generous, because what is asserted is that none of it is spent: the
	// drain's own poll for an emptied API is the only delay here.
	wait := setCloseDrainWait(t, 2*time.Second)
	n := nodeServing(t, func(ctx context.Context) { <-ctx.Done() })

	start := time.Now()
	if err := n.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if took := time.Since(start); took >= wait {
		t.Fatalf("Close took %v; a request that ends on the cancellation must not wait out closeDrainWait (%v)", took, wait)
	}
}

// A connection that has sent no request has nothing to drain, whoever opened
// it: a client's spare socket, a browser's preconnect. net/http counts one as
// in flight for its first five seconds, so without the API's own close the
// node's shutdown waits on a peer that may never speak.
func TestCloseDoesNotWaitOnAConnectionThatSentNothing(t *testing.T) {
	wait := setCloseDrainWait(t, 3*time.Second)
	n := nodeOn(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	c, err := net.Dial("tcp", n.Ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	// A request on another connection, answered, so the silent one has been
	// accepted before Close runs.
	res, err := http.Get("http://" + n.Ln.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()

	start := time.Now()
	if err := n.Close(); err != nil {
		t.Fatalf("Close = %v after %v, want nil: a connection that sent nothing has nothing in flight", err, time.Since(start))
	}
	if took := time.Since(start); took >= wait/3 {
		t.Fatalf("Close took %v with a silent connection open; it has nothing to drain (closeDrainWait %v)", took, wait)
	}
}
