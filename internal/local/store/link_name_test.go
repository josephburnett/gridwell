package store

import (
	"context"
	"testing"
	"time"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
)

// A link keeps the name its target last had as its own label, written by the
// write that changed the target's name, in its transaction, so a link whose
// target goes keeps it on every screen and across a restart (Joe,
// 2026-12-19: "fix 1, 3, 4-7"). The link's version does not move.
func TestALinkKeepsItsTargetsLastName(t *testing.T) {
	s := newTestStore(t)
	s.SetNodeID("n1")
	ctx := context.Background()
	root := rootID(t, s)
	url, err := s.CreateURL(ctx, root, 0, 0, 1, 1, "https://example.com", "", false)
	if err != nil {
		t.Fatal(err)
	}
	text, err := s.CreateText(ctx, root, 1, 0, 1, 1, []byte("# first\n"))
	if err != nil {
		t.Fatal(err)
	}
	linkTo := func(target *gridwellv1.Tile, x int64) *gridwellv1.Tile {
		l, err := s.CreateLeafLink(ctx, root, x, 5, 1, 1, target.Kind, "n1/"+target.Id, target.AltText, false)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	urlLink, textLink := linkTo(url, 0), linkTo(text, 1)
	label := func(l *gridwellv1.Tile, want string) {
		t.Helper()
		got, err := s.GetTile(ctx, l.Id)
		if err != nil {
			t.Fatal(err)
		}
		if got.AltText != want || got.Version != l.Version {
			t.Fatalf("link %s: label %q at version %d, want %q at %d", l.Id, got.AltText, got.Version, want, l.Version)
		}
	}

	if _, err := s.SetURLState(ctx, url.Id, nil, "Page Title", ""); err != nil {
		t.Fatal(err)
	}
	label(urlLink, "Page Title")
	events, done := s.SubscribeEvents()
	defer done()
	if _, err := s.RenameTile(ctx, url.Id, url.Version, "Typed"); err != nil {
		t.Fatal(err)
	}
	label(urlLink, "Typed")
	for told := false; !told; {
		select {
		case ev := <-events:
			told = ev.GetTileChanged().GetTile().GetId() == urlLink.Id
		case <-time.After(5 * time.Second):
			t.Fatal("the link's new label was not told")
		}
	}
	if _, err := s.WriteContent(ctx, text.Id, text.Version, []byte("# second\n")); err != nil {
		t.Fatal(err)
	}
	label(textLink, "second")
}
