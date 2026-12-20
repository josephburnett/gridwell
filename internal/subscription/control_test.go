package subscription

import (
	"context"
	"strings"
	"testing"
	"time"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
)

// controlOf reads the next Control event off a stream.
func controlOf(t *testing.T, ch <-chan *pb.Event) *pb.Control {
	t.Helper()
	select {
	case ev := <-ch:
		if c := ev.GetControl(); c != nil {
			return c
		}
		t.Fatalf("event = %v, want a Control", ev)
	case <-time.After(3 * time.Second):
		t.Fatal("no Control event")
	}
	return nil
}

type taken struct {
	lease string
	err   error
}

func asking(b *Book, ctx context.Context, session, name string) chan taken {
	out := make(chan taken, 1)
	go func() {
		lease, err := b.Take(ctx, session, name, "k1")
		out <- taken{lease, err}
	}()
	return out
}

// A take asks the page, and only the user's approval of that ask hands the
// screen over, under a lease the agent alone is given; release frees it.
func TestTakeIsHandedOverOnlyByTheApproval(t *testing.T) {
	b := New(nil)
	showing(b, "a")
	ch, end := b.OpenStream("a")
	defer end()
	got := asking(b, context.Background(), "a", "Claude")
	ask := controlOf(t, ch)
	if ask.GetState() != Asked || ask.GetName() != "Claude" || ask.GetShell() != "k1" || ask.GetAskId() == "" {
		t.Fatalf("ask = %v", ask)
	}
	if _, err := b.Take(context.Background(), "a", "Other", ""); err == nil || !strings.Contains(err.Error(), "Claude is asking") {
		t.Errorf("a second agent's take = %v, want refused", err)
	}
	if err := b.SetControl("a", "nope", true, false); err == nil {
		t.Error("an approval of another ask was taken")
	}
	if err := b.SetControl("a", ask.GetAskId(), true, false); err != nil {
		t.Fatal(err)
	}
	r := <-got
	if r.err != nil || r.lease == "" {
		t.Fatalf("take = %+v", r)
	}
	if c := controlOf(t, ch); c.GetState() != Taken || c.GetName() != "Claude" || c.GetAskId() != "" {
		t.Fatalf("taken = %v", c)
	}
	if err := b.Held("a", r.lease); err != nil {
		t.Error(err)
	}
	if err := b.Held("a", "guess"); err == nil {
		t.Error("a wrong lease holds the screen")
	}
	if _, err := b.Take(context.Background(), "a", "Other", ""); err == nil || !strings.Contains(err.Error(), "Claude holds") {
		t.Errorf("a take of a held screen = %v, want refused", err)
	}
	if err := b.Release("a", r.lease); err != nil {
		t.Fatal(err)
	}
	if c := controlOf(t, ch); c.GetState() != Free {
		t.Fatalf("released = %v", c)
	}
	if err := b.Held("a", r.lease); err == nil {
		t.Error("a released lease still holds")
	}
}

// Denied, withdrawn by the agent leaving, taken back by the user, or the
// screen's last stream closing: each ends the take, the page told it is free.
func TestTakeEndings(t *testing.T) {
	b := New(nil)
	showing(b, "a")
	ch, end := b.OpenStream("a")

	got := asking(b, context.Background(), "a", "Claude")
	_ = b.SetControl("a", controlOf(t, ch).GetAskId(), false, false)
	if r := <-got; r.err == nil || !strings.HasPrefix(r.err.Error(), "denied") {
		t.Errorf("denied take = %+v", r)
	}
	controlOf(t, ch)

	ctx, cancel := context.WithCancel(context.Background())
	got = asking(b, ctx, "a", "Claude")
	controlOf(t, ch)
	cancel()
	<-got
	if c := controlOf(t, ch); c.GetState() != Free {
		t.Errorf("withdrawn = %v", c)
	}

	got = asking(b, context.Background(), "a", "Claude")
	_ = b.SetControl("a", controlOf(t, ch).GetAskId(), true, false)
	lease := (<-got).lease
	controlOf(t, ch)
	_ = b.SetControl("a", "", false, true)
	if c := controlOf(t, ch); c.GetState() != Free {
		t.Errorf("taken back = %v", c)
	}
	if err := b.Held("a", lease); err == nil {
		t.Error("a taken-back lease still holds")
	}

	got = asking(b, context.Background(), "a", "Claude")
	controlOf(t, ch)
	end()
	if r := <-got; r.err == nil || !strings.Contains(r.err.Error(), "went away") {
		t.Errorf("a take whose screen closed = %+v", r)
	}
	if _, err := b.Take(context.Background(), "a", "Claude", ""); err == nil || !strings.Contains(err.Error(), "away") {
		t.Errorf("a take of an away screen = %v", err)
	}
}

// A stream that opens under a held screen is told what holds it.
func TestAReopenedStreamIsToldTheControl(t *testing.T) {
	b := New(nil)
	showing(b, "a")
	ch, end := b.OpenStream("a")
	defer end()
	got := asking(b, context.Background(), "a", "Claude")
	_ = b.SetControl("a", controlOf(t, ch).GetAskId(), true, false)
	<-got
	controlOf(t, ch)
	again, end2 := b.OpenStream("a")
	defer end2()
	if c := controlOf(t, again); c.GetState() != Taken {
		t.Errorf("reopened = %v", c)
	}
}
