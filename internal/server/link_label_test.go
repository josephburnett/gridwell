package server

import (
	"context"
	"testing"
	"time"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
)

// A link to a far row takes the name the far node tells for it while a
// stream is open, so it too keeps the last name it was told (Joe,
// 2026-12-19: "fix 1, 3, 4-7"). Nothing read is recorded.
func TestALinkToAFarRowKeepsTheNameItWasTold(t *testing.T) {
	n := newMCPNode(t)
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	url := landed(t, items(t, s, "create", map[string]any{"kind": "url", "grid": n.feedRoot, "address": "https://example.com/"})[0])
	link := landed(t, items(t, s, "copy", map[string]any{"id": url.ID, "grid": n.root, "link": true})[0])
	label := func() string {
		r, err := newRouter(n.srv).GetTile(context.Background(), &gridwellv1.GetTileRequest{TileId: link.ID})
		if err != nil {
			t.Fatal(err)
		}
		return r.GetTile().GetAltText()
	}
	landed(t, items(t, s, "rename", map[string]any{"id": url.ID, "name": "read, not told"})[0])
	if label() == "read, not told" {
		t.Fatal("a rename no stream told reached the link's label")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	listening := make(chan struct{})
	go func() {
		_ = newRouter(n.srv).Subscribe(ctx, &gridwellv1.SubscribeRequest{}, func(ev *gridwellv1.Event) error {
			if ev == nil {
				close(listening)
			}
			return nil
		})
	}()
	<-listening
	landed(t, items(t, s, "rename", map[string]any{"id": url.ID, "name": "told far"})[0])
	for deadline := time.Now().Add(5 * time.Second); label() != "told far"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the link's label = %q, want the name the far node told", label())
		}
	}
}
