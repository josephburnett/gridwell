package store

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/api/tracewire"
	"github.com/josephburnett/gridwell/internal/trace"
)

// find is the newest record whose msg is exactly want.
func find(records []tracewire.Record, want string) (tracewire.Record, bool) {
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].Msg == want {
			return records[i], true
		}
	}
	return tracewire.Record{}, false
}

// Every store write says what it did, from the one funnel it already goes
// through: what it touched is read off the events it is about to publish, so a
// new mutating method is traced without a line of its own.
func TestAStoreWriteSaysWhatItTouched(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	root, err := s.RootGridID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tile, err := s.CreateText(ctx, root, 0, 0, 2, 2, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	rec, ok := find(trace.Default().Snapshot(), "CreateTile")
	if !ok {
		t.Fatal("a create left no record")
	}
	if rec.Src != "store" || rec.Kind != "write" {
		t.Errorf("record = %+v, want the store's write", rec)
	}
	if !strings.Contains(rec.KV["keys"], tile.Id) {
		t.Errorf("keys %q does not name the created tile %s", rec.KV["keys"], tile.Id)
	}
	if rec.KV["kind"] != tile.Kind || rec.KV["v"] != strconv.FormatInt(tile.Version, 10) {
		t.Errorf("record kv = %v, want the tile's kind %q at version %d", rec.KV, tile.Kind, tile.Version)
	}
	// How long its transaction took, so a slow write is read off the dump.
	if ms, err := strconv.ParseFloat(rec.KV["ms"], 64); err != nil || ms < 0 {
		t.Errorf("record ms %q is not a duration", rec.KV["ms"])
	}
}

// A write that rolls back is the interesting one: nothing changed, and the
// record is the only thing that says the user asked.
func TestARefusedStoreWriteSaysSo(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	root, err := s.RootGridID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateText(ctx, root, 0, 0, 2, 2, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateText(ctx, root, 0, 0, 2, 2, []byte("overlapping")); err == nil {
		t.Fatal("an overlapping create was accepted")
	}
	for _, rec := range trace.Default().Snapshot() {
		if rec.Src == "store" && strings.HasPrefix(rec.Msg, "CreateTile error:") {
			return
		}
	}
	t.Error("a refused write left no record")
}

// A file row's write goes through the same funnel as home's, so it leaves
// the same record. It publishes no event to read its row off, so it names
// the row itself, qualified by its namespace.
func TestAFileRowWriteSaysWhatItTouched(t *testing.T) {
	_, d := openExt(t)
	gid, err := d.GridOf("inbox")
	if err != nil {
		t.Fatal(err)
	}
	gs := strconv.FormatInt(gid, 10)
	id, err := d.Mint(gid, Entry{Key: "a", Kind: "text", Label: "a"}, 0, 0, 0, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	ts := strconv.FormatInt(id, 10)
	f, err := rpc.NewFraming(1, 2, 1.5)
	if err != nil {
		t.Fatal(err)
	}
	z, err := rpc.NewContentZoom(1.25)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []struct {
		verb, keys string
		write      func() error
	}{
		{"MoveTile", "~:t/" + ts, func() error { _, err := d.Move(id, 0, "", 3, 3, 1, 1, nil); return err }},
		{"SetFraming", "~:t/" + ts, func() error { _, err := d.SetFraming(id, 0, f); return err }},
		{"SetFraming", "~:f/" + gs, func() error { _, err := d.SetFraming(0, gid, f); return err }},
		{"SetTextScroll", "~:t/" + ts, func() error { _, err := d.SetTextScroll(id, 0, 0, 4, 4, ""); return err }},
		{"SetContentZoom", "~:t/" + ts, func() error { _, err := d.SetContentZoom(id, z); return err }},
		{"Mint", "~:g/" + gs + "/b", func() error {
			_, err := d.Mint(gid, Entry{Key: "b", Kind: "text", Label: "b"}, 0, 5, 5, 1, 1)
			return err
		}},
		{"GridOf", "~:c/sent", func() error { _, err := d.GridOf("sent"); return err }},
	} {
		if err := w.write(); err != nil {
			t.Fatalf("%s: %v", w.verb, err)
		}
		rec, ok := find(trace.Default().Snapshot(), w.verb)
		if !ok {
			t.Errorf("%s on a file row left no record", w.verb)
			continue
		}
		if rec.Src != "store" || rec.Kind != "write" || rec.KV["keys"] != w.keys {
			t.Errorf("%s record = %+v, want the store's write naming %q", w.verb, rec, w.keys)
		}
	}
}

// A refused file-row write says so, as a refused home write does.
func TestARefusedFileRowWriteSaysSo(t *testing.T) {
	_, d := openExt(t)
	if _, err := d.Move(999999, 0, "", 0, 0, 1, 1, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Move on no row = %v, want ErrNotFound", err)
	}
	for _, rec := range trace.Default().Snapshot() {
		if rec.Src == "store" && strings.HasPrefix(rec.Msg, "MoveTile error:") && rec.KV["keys"] == "~:t/999999" {
			return
		}
	}
	t.Error("a refused file-row write left no record naming its row")
}

// A file-row write that lands where the row already is says so, naming the
// row, so a dump tells which write was a no-op.
func TestAnUnchangedFileRowWriteNamesItsRow(t *testing.T) {
	_, d := openExt(t)
	gid, err := d.GridOf("inbox")
	if err != nil {
		t.Fatal(err)
	}
	id, err := d.Mint(gid, Entry{Key: "same", Kind: "text", Label: "same"}, 0, 2, 2, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Move(id, 0, "", 2, 2, 1, 1, nil); err != nil {
		t.Fatal(err)
	}
	rec, ok := find(trace.Default().Snapshot(), "MoveTile unchanged")
	if want := "~:t/" + strconv.FormatInt(id, 10); !ok || rec.KV["keys"] != want {
		t.Errorf("unchanged record = %+v, want keys %s", rec, want)
	}
}
