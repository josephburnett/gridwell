//go:build connections

package connections_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	gwrpc "github.com/josephburnett/gridwell/api/rpc"
)

// A link shows its target as the target itself (Joe, 2026-12-18: "a link
// should appear and behave just like the real thing"), so a client showing a
// link to a file two connections away makes that file's node watch the
// directory holding it, and a change on that disk reaches the client as the
// file's own TileChanged, through both hops, while nothing shows the
// directory. A view that stops showing the target stops the telling.
func TestALinkTargetTwoHopsAwayIsTold(t *testing.T) {
	bin := filepath.Join(repoRoot(t), "gridwell")
	if _, err := os.Stat(bin); err != nil {
		t.Fatalf("gridwell binary not built (run `make build`): %v", err)
	}
	disk := t.TempDir()
	dir := filepath.Join(disk, "unshown")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "far.txt")
	if err := os.WriteFile(file, []byte("before"), 0o644); err != nil {
		t.Fatal(err)
	}

	cDir := t.TempDir()
	freshDir(t, cDir)
	appendConnectionsYAML(t, cDir, fmt.Sprintf("files:\n    - root: %q\n      label: disk\n", disk))
	_, cSock := startServe(t, bin, cDir, "127.0.0.1:0")

	bDir := t.TempDir()
	freshDir(t, bDir)
	appendConnectionsYAML(t, bDir, fmt.Sprintf("connections:\n    - name: cconn\n      addr: %s\n", cSock))
	bOrigin, bSock := startServe(t, bin, bDir, "127.0.0.1:0")
	cRootAtB := awaitConnRoot(t, bOrigin, "cconn") // <B>/cconn/<C>/<root>

	aDir := t.TempDir()
	freshDir(t, aDir)
	appendConnectionsYAML(t, aDir, fmt.Sprintf("connections:\n    - name: bconn\n      addr: %s\n", bSock))
	aOrigin, _ := startServe(t, bin, aDir, "127.0.0.1:0")
	bRootAtA := awaitConnRoot(t, aOrigin, "bconn") // <A>/bconn/<B>/<root>

	a := strings.SplitN(bRootAtA, "/", 2)[0]
	c := strings.TrimSuffix(cRootAtB, "/"+cRootAtB[strings.LastIndex(cRootAtB, "/")+1:])
	target := a + "/bconn/" + c + "/" + gwrpc.KeyTileID(file)

	cl := clientFor(aOrigin)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := cl.GetTile(ctx, target); err != nil {
		t.Fatalf("the target two hops away does not read: %v", err)
	}
	es, err := cl.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer es.Close()
	events := make(chan *gridwellv1.Event, 256)
	go func() {
		for {
			ev, ok, err := es.Recv()
			if err != nil || !ok {
				close(events)
				return
			}
			events <- ev
		}
	}()
	told := func(within time.Duration) bool {
		deadline := time.After(within)
		for {
			select {
			case ev, ok := <-events:
				if !ok {
					t.Fatal("the stream ended")
				}
				if ev.GetTileChanged().GetTile().GetId() == target {
					return true
				}
			case <-deadline:
				return false
			}
		}
	}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := cl.SetView(ctx, &gridwellv1.SetViewRequest{ShownTileIds: []string{target}}); err != nil {
		t.Fatal(err)
	}
	// The share crosses two hops before the far watch takes it; a write
	// before then is told by nothing, so the write is repeated until one is.
	deadline := time.Now().Add(20 * time.Second)
	for i := 0; ; i++ {
		write(fmt.Sprintf("after %d", i))
		if told(time.Second) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a change to the shown link target two hops away never reached the client")
		}
	}

	if err := cl.SetView(ctx, &gridwellv1.SetViewRequest{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second) // the empty share crosses both hops
	for len(events) > 0 {
		<-events
	}
	write("unshown")
	if told(2 * time.Second) {
		t.Error("a target no view shows is still told")
	}
}
