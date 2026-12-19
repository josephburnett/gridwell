package subscription

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
)

func showing(b *Book, id string) {
	b.Set(id, &pb.SetViewRequest{Session: id, Panes: []*pb.ViewPane{{Id: "p1"}}})
}

// A command goes to the session's newest stream and returns the answer its
// page gives under the command's id.
func TestCommandIsAnsweredOnTheNewestStream(t *testing.T) {
	b := New(nil)
	showing(b, "a")
	old, endOld := b.OpenStream("a")
	defer endOld()
	newest, end := b.OpenStream("a")
	defer end()
	done := make(chan Answer, 1)
	go func() {
		a, err := b.Command(context.Background(), "a", "look", []byte(`{}`))
		if err != nil {
			t.Error(err)
		}
		done <- a
	}()
	ev := <-newest
	c := ev.GetCommand()
	if c.GetKind() != "look" || c.GetArgs() != "{}" {
		t.Fatalf("command = %v", c)
	}
	select {
	case <-old:
		t.Fatal("the older stream got the command too")
	default:
	}
	if err := b.Answer("b", c.GetId(), Answer{Verdict: "ok"}); err == nil {
		t.Error("another session answered the command")
	}
	if err := b.Answer("a", c.GetId(), Answer{Verdict: "ok", Sight: []byte(`{"panes":[]}`)}); err != nil {
		t.Fatal(err)
	}
	if a := <-done; a.Verdict != "ok" || string(a.Sight) != `{"panes":[]}` {
		t.Errorf("answer = %+v", a)
	}
	if err := b.Answer("a", c.GetId(), Answer{Verdict: "ok"}); err == nil {
		t.Error("a command was answered twice")
	}
}

// The stream closing while the command waits is the screen going away.
func TestCommandEndsWhenItsStreamCloses(t *testing.T) {
	b := New(nil)
	showing(b, "a")
	cmds, end := b.OpenStream("a")
	errc := make(chan error, 1)
	go func() {
		_, err := b.Command(context.Background(), "a", "look", nil)
		errc <- err
	}()
	<-cmds
	end()
	select {
	case err := <-errc:
		if !errors.Is(err, ErrScreenGone) {
			t.Errorf("err = %v, want the screen gone", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the command outlived its stream")
	}
}

// A session that is away, or not known, is refused before anything is sent.
func TestCommandRefusesAnAwayOrUnknownSession(t *testing.T) {
	b := New(nil)
	showing(b, "a")
	_, end := b.OpenStream("a")
	end()
	if _, err := b.Command(context.Background(), "a", "look", nil); err == nil || !strings.Contains(err.Error(), "away") {
		t.Errorf("away: err = %v", err)
	}
	if _, err := b.Command(context.Background(), "nobody", "look", nil); err == nil || !strings.Contains(err.Error(), "no screen") {
		t.Errorf("unknown: err = %v", err)
	}
}

// A caller that leaves ends its wait, and a late answer is refused.
func TestCommandEndsWithItsCaller(t *testing.T) {
	b := New(nil)
	showing(b, "a")
	cmds, end := b.OpenStream("a")
	defer end()
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := b.Command(ctx, "a", "look", nil)
		errc <- err
	}()
	id := (<-cmds).GetCommand().GetId()
	cancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if err := b.Answer("a", id, Answer{Verdict: "ok"}); err == nil {
		t.Error("an answer nobody waits for was taken")
	}
}
