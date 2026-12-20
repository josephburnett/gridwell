package subscription

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/client/sight"
)

// held is a screen "a" taken by Claude under the lease it answers, its
// stream's events on ch.
func held(t *testing.T, b *Book) (ch <-chan *pb.Event, lease string, end func()) {
	t.Helper()
	showing(b, "a")
	ch, end = b.OpenStream("a")
	got := asking(b, context.Background(), "a", "Claude")
	if err := b.SetControl("a", controlOf(t, ch).GetAskId(), true, false); err != nil {
		t.Fatal(err)
	}
	r := <-got
	controlOf(t, ch)
	return ch, r.lease, end
}

func commandOf(t *testing.T, ch <-chan *pb.Event) *pb.Command {
	t.Helper()
	select {
	case ev := <-ch:
		if c := ev.GetCommand(); c != nil {
			return c
		}
		t.Fatalf("event = %v, want a Command", ev)
	case <-time.After(3 * time.Second):
		t.Fatal("no Command event")
	}
	return nil
}

type acted struct {
	a   Answer
	err error
}

func acting(b *Book, ctx context.Context, lease, kind string) chan acted {
	out := make(chan acted, 1)
	go func() {
		a, err := b.Act(ctx, "a", lease, kind, []byte(`{}`))
		out <- acted{a, err}
	}()
	return out
}

// An acting command needs the lease, runs one at a time in order, and is
// answered by the page.
func TestActNeedsTheLeaseAndRunsOneAtATime(t *testing.T) {
	b := New(nil)
	ch, lease, end := held(t, b)
	defer end()
	if _, err := b.Act(context.Background(), "a", "guess", sight.Press, nil); !errors.Is(err, ErrNotHanded) {
		t.Fatalf("a wrong lease's act = %v", err)
	}
	first := acting(b, context.Background(), lease, sight.Press)
	c1 := commandOf(t, ch)
	second := acting(b, context.Background(), lease, sight.Key)
	select {
	case ev := <-ch:
		t.Fatalf("a second command was sent while the first was in flight: %v", ev)
	case <-time.After(100 * time.Millisecond):
	}
	if err := b.Answer("a", c1.GetId(), Answer{Verdict: "ok"}); err != nil {
		t.Fatal(err)
	}
	if r := <-first; r.err != nil || r.a.Verdict != "ok" {
		t.Fatalf("first = %+v", r)
	}
	c2 := commandOf(t, ch)
	if c2.GetKind() != sight.Key {
		t.Fatalf("second = %v", c2)
	}
	_ = b.Answer("a", c2.GetId(), Answer{Verdict: "ok"})
	<-second
}

// The take ending mid-command answers it with how it ended, and the agent's
// call ending first tells the page to cancel it.
func TestActEndsWithTheTake(t *testing.T) {
	b := New(nil)
	ch, lease, end := held(t, b)
	defer end()
	got := acting(b, context.Background(), lease, sight.Press)
	commandOf(t, ch)
	_ = b.SetControl("a", "", false, true)
	if r := <-got; r.err == nil || !strings.HasPrefix(r.err.Error(), "taken back") {
		t.Fatalf("a command whose take was taken back = %+v", r)
	}
	if c := controlOf(t, ch); c.GetState() != Free {
		t.Fatalf("taken back = %v", c)
	}

	b2 := New(nil)
	ch2, lease2, end2 := held(t, b2)
	defer end2()
	ctx, cancel := context.WithCancel(context.Background())
	got = acting(b2, ctx, lease2, sight.Press)
	c := commandOf(t, ch2)
	cancel()
	<-got
	if x := commandOf(t, ch2); x.GetKind() != sight.Cancel || x.GetArgs() != c.GetId() {
		t.Fatalf("after the agent left the page was sent %v", x)
	}
}
