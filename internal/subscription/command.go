package subscription

// A command is an agent's word to one screen: sent on the newest open stream
// of its session and answered by the page under the command's id. The book
// owns which stream a session has open, so it owns the delivery and the wait.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/internal/trace"
)

// Answer is a page's answer to one command.
type Answer struct {
	Verdict string // "ok", or the page's refusal
	Sight   []byte // client/sight's JSON, the screen once settled
	Picture []byte // a look's picture, a JPEG, when it asked for one
}

// ErrScreenGone is a command whose screen's stream closed before it answered.
var ErrScreenGone = errors.New("the screen went away: its event stream closed before it answered")

// inbox is how many commands wait on a stream the router has not read yet.
const inbox = 8

// stream is one open event stream of a session: its commands, and closed
// once it ends.
type stream struct {
	commands chan *pb.Event
	gone     chan struct{}
}

type pending struct {
	session string
	on      *stream
	answer  chan Answer
}

// OpenStream counts one event stream under id, as Open does, and is the
// channel its commands arrive on while it is the session's newest.
func (b *Book) OpenStream(id string) (commands <-chan *pb.Event, end func()) {
	st := &stream{commands: make(chan *pb.Event, inbox), gone: make(chan struct{})}
	b.mu.Lock()
	s := b.at(id)
	s.open = append(s.open, st)
	if s.ctl != nil {
		// A stream that reopens under a held screen is told what holds it.
		s.tellLocked()
	}
	b.mu.Unlock()
	counted := b.Open(id)
	return st.commands, func() {
		b.mu.Lock()
		if s, ok := b.sessions[id]; ok {
			s.open = slices.DeleteFunc(s.open, func(x *stream) bool { return x == st })
			if len(s.open) == 0 {
				b.freeLocked(id, s, ErrScreenGone.Error())
			}
		}
		b.mu.Unlock()
		counted()
		select {
		case <-st.gone:
		default:
			close(st.gone)
		}
	}
}

// Command sends kind and args to session's newest open stream and waits for
// its page's answer, the stream closing, or ctx. A session listed away, or
// not at all, is refused before anything is sent.
func (b *Book) Command(ctx context.Context, session, kind string, args []byte) (Answer, error) {
	b.mu.Lock()
	s, ok := b.sessions[session]
	if !ok || s.view == nil {
		b.mu.Unlock()
		return Answer{}, fmt.Errorf("no screen %q is showing this node: sessions lists the screens", session)
	}
	if len(s.open) == 0 {
		b.mu.Unlock()
		return Answer{}, fmt.Errorf("screen %q is away: its stream is closed, as a phone's browser in the background", session)
	}
	id, p := b.pendLocked(session, s)
	b.mu.Unlock()
	defer b.unpend(id)
	a, err := p.wait(ctx, commandEvent(id, kind, args), nil)
	traceCommand(session, id, kind, a.Verdict, err)
	return a, err
}

// pendLocked mints a command id waiting on session's newest stream.
func (b *Book) pendLocked(session string, s *session) (string, pending) {
	b.seq++
	id := strconv.FormatUint(b.seq, 10)
	p := pending{session: session, on: s.open[len(s.open)-1], answer: make(chan Answer, 1)}
	if b.pending == nil {
		b.pending = map[string]pending{}
	}
	b.pending[id] = p
	return id, p
}

func (b *Book) unpend(id string) {
	b.mu.Lock()
	delete(b.pending, id)
	b.mu.Unlock()
}

func commandEvent(id, kind string, args []byte) *pb.Event {
	return &pb.Event{Payload: &pb.Event_Command{Command: &pb.Command{Id: id, Kind: kind, Args: string(args)}}}
}

func traceCommand(session, id, kind, verdict string, err error) {
	if err != nil {
		verdict = err.Error()
	}
	trace.Emit("control", "command", kind+" "+verdict, map[string]string{
		"session": session, "id": id, "kind": kind, "verdict": verdict})
}

// errEnded is a wait whose ended closed first.
var errEnded = errors.New("ended")

// wait sends ev on the pending stream and waits for its answer; the stream
// closing, ctx, or ended, closed when the take an acting command needs ends,
// stop it first.
func (p pending) wait(ctx context.Context, ev *pb.Event, ended <-chan struct{}) (Answer, error) {
	select {
	case p.on.commands <- ev:
	case <-p.on.gone:
		return Answer{}, ErrScreenGone
	case <-ended:
		return Answer{}, errEnded
	case <-ctx.Done():
		return Answer{}, ctx.Err()
	}
	select {
	case a := <-p.answer:
		return a, nil
	case <-p.on.gone:
		return Answer{}, ErrScreenGone
	case <-ended:
		return Answer{}, errEnded
	case <-ctx.Done():
		return Answer{}, ctx.Err()
	}
}

// Answer hands a page's answer to the command id waiting on it. One no
// command of session's is waiting for is refused: it was answered, or its
// caller left.
func (b *Book) Answer(session, id string, a Answer) error {
	b.mu.Lock()
	p, ok := b.pending[id]
	if ok && p.session == session {
		delete(b.pending, id)
	}
	b.mu.Unlock()
	if !ok || p.session != session {
		return fmt.Errorf("no command %s of session %q is waiting for an answer", id, session)
	}
	p.answer <- a
	return nil
}
