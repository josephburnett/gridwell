package store

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/internal/local/store/storetest"
)

// The content-stream suite: WriteContent and ReadContent are the one way
// content bytes move, and the version semantics are kind-determined in the
// store — text bumps, a pane layout never does.

func TestWriteContentTextBumpsAndPairsWithRead(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	root := rootID(t, s)
	tile := textAt(t, s, root, 0, 0)

	got, err := s.WriteContent(ctx, tile.Id, tile.Version, []byte("# New Title\n\nbody"))
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if got.Version <= tile.Version {
		t.Errorf("text content edit must bump version: %d -> %d", tile.Version, got.Version)
	}
	if got.AltText != "New Title" {
		t.Errorf("alt derives from the first line: got %q", got.AltText)
	}

	data, media, version, err := s.ReadContent(ctx, tile.Id)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(data, []byte("# New Title\n\nbody")) {
		t.Errorf("read bytes = %q", data)
	}
	if version != got.Version {
		t.Errorf("bytes paired with version %d, tile is at %d — the save basis must never split", version, got.Version)
	}
	if media == "" {
		t.Error("media type must ride along (blobs are self-describing)")
	}
}

// A workspace tile's layout is the user's bytes: a write claims the version it was
// read at and bumps it, a stale one is refused with the arrangement on disk
// untouched, and identical bytes at the current version write nothing.
func TestWriteContentPaneLayoutClaimsAndBumps(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	root := rootID(t, s)
	pane, err := s.CreateWorkspace(ctx, root, 0, 0, 1, 1, "ws", false, nil)
	if err != nil {
		t.Fatalf("create pane: %v", err)
	}
	first := []byte(`{"v":1,"a":1}`)
	got, err := s.WriteContent(ctx, pane.Id, pane.Version, first)
	if err != nil {
		t.Fatalf("write layout: %v", err)
	}
	if got.Version != pane.Version+1 {
		t.Fatalf("version %d -> %d, want a bump", pane.Version, got.Version)
	}
	if _, err := s.WriteContent(ctx, pane.Id, pane.Version, []byte(`{"v":1,"b":2}`)); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale layout write: got %v, want ErrVersionConflict", err)
	}
	data, _, version, err := s.ReadContent(ctx, pane.Id)
	if err != nil || !bytes.Equal(data, first) || version != got.Version {
		t.Fatalf("after the refusal: %q at %d (%v), want %q at %d", data, version, err, first, got.Version)
	}
	events, cancel := s.SubscribeEvents()
	defer cancel()
	before := storetest.DumpOf(t, s.db)
	if _, err := s.WriteContent(ctx, pane.Id, got.Version, first); err != nil {
		t.Fatalf("identical write: %v", err)
	}
	if ch := storetest.Changed(before, storetest.DumpOf(t, s.db)); len(ch) > 0 {
		t.Fatalf("identical bytes wrote %v", ch)
	}
	select {
	case ev := <-events:
		t.Fatalf("identical bytes told a subscriber: %v", ev)
	default:
	}
}

func TestWriteContentRefusesKindsWithoutContent(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	root := rootID(t, s)
	door := doorAt(t, s, root, 0, 0)

	if _, err := s.WriteContent(ctx, door.Id, door.Version, []byte("x")); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("door: got %v, want ErrInvalidArgument", err)
	}
}

// A url tile's address is its content: the tile is created empty at drop and
// the address arrives as a versioned WriteContent at the first-descent
// prompt. Changing where a tile points is a content edit and bumps.
func TestWriteContentURLSetsAddress(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	root := rootID(t, s)

	// An address-less url tile is the legal unconfigured state.
	url, err := s.CreateURL(ctx, root, 0, 0, 1, 1, "", "", false)
	if err != nil {
		t.Fatalf("create empty url: %v", err)
	}
	if url.UrlString != "" {
		t.Errorf("unconfigured url tile: URLString = %q, want empty", url.UrlString)
	}

	got, err := s.WriteContent(ctx, url.Id, url.Version, []byte("https://example.com"))
	if err != nil {
		t.Fatalf("write address: %v", err)
	}
	if got.Version <= url.Version {
		t.Errorf("the address write is a content edit — version %d must bump past %d", got.Version, url.Version)
	}
	if got.UrlString != "https://example.com" {
		t.Errorf("URLString = %q", got.UrlString)
	}

	// Read pairs the address with the row version (the save-basis contract).
	data, _, version, err := s.ReadContent(ctx, url.Id)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(data) != "https://example.com" || version != got.Version {
		t.Errorf("read = (%q, v%d), want the address at v%d", data, version, got.Version)
	}

	// Garbage refused loudly; the old address stays byte-for-byte intact.
	if _, err := s.WriteContent(ctx, got.Id, got.Version, []byte("javascript:alert(1)")); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("non-http scheme: got %v, want ErrInvalidArgument", err)
	}
	// So is an EMPTY write — configuring must produce a real address.
	if _, err := s.WriteContent(ctx, got.Id, got.Version, nil); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("empty address write: got %v, want ErrInvalidArgument", err)
	}
	// Stale claim refused.
	if _, err := s.WriteContent(ctx, got.Id, got.Version+7, []byte("https://other.example")); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale claim: got %v, want ErrVersionConflict", err)
	}
	after, err := s.GetTile(ctx, got.Id)
	if err != nil {
		t.Fatal(err)
	}
	if after.UrlString != "https://example.com" || after.Version != got.Version {
		t.Errorf("refused writes mutated the row: %q v%d", after.UrlString, after.Version)
	}
}

func TestWriteContentLinkRefused(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	root := rootID(t, s)
	link, err := s.CreateLeafLink(ctx, root, 0, 0, 1, 1,
		rpc.KindText, "aabbccddaabbccddaabbccddaabbccdd/9", "linked", false)
	if err != nil {
		t.Fatalf("create leaf link: %v", err)
	}

	_, err = s.WriteContent(ctx, link.Id, link.Version, []byte("stomp"))
	if !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("a link owns no content — write must be refused, got %v", err)
	}
}

func TestRenameTileVersionedAndLatches(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	root := rootID(t, s)
	url, err := s.CreateURL(ctx, root, 0, 0, 1, 1, "https://example.com", "", false)
	if err != nil {
		t.Fatalf("create url: %v", err)
	}

	// Stale claim refused — the rename is a real user edit now.
	if _, err := s.RenameTile(ctx, url.Id, url.Version+7, "My Page"); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale rename: got %v, want ErrVersionConflict", err)
	}

	renamed, err := s.RenameTile(ctx, url.Id, url.Version, "My Page")
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if renamed.AltText != "My Page" {
		t.Errorf("alt = %q, want My Page", renamed.AltText)
	}

	// A later automatic title capture must defer to the user-owned name.
	after, err := s.SetURLState(ctx, url.Id, nil, "Captured Page Title", "")
	if err != nil {
		t.Fatalf("freeze: %v", err)
	}
	if after.AltText != "My Page" {
		t.Errorf("capture clobbered the user rename: alt = %q", after.AltText)
	}

	// Text tiles derive their name from content; rename is refused.
	text := textAt(t, s, root, 5, 5)
	if _, err := s.RenameTile(ctx, text.Id, text.Version, "nope"); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("text rename: got %v, want ErrInvalidArgument", err)
	}

	// A link shows its target's name and has none of its own to rename
	// (Joe, 2026-12-18).
	link, err := s.CreateLeafLink(ctx, root, 7, 7, 1, 1, rpc.KindURL, "aabbccddaabbccddaabbccddaabbccdd/9", "linked", false)
	if err != nil {
		t.Fatalf("create leaf link: %v", err)
	}
	if _, err := s.RenameTile(ctx, link.Id, link.Version, "nope"); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("link rename: got %v, want ErrInvalidArgument", err)
	}
}
