package subscription

// A screen's control state: free, asked by an agent, or taken by it. The
// node holds it in memory beside the view, never stored, so a restart frees
// every screen; it is told to the page as a Control event on the session's
// newest stream. Only the user's press on that screen hands it over
// (SetControl); an agent asks (Take) and gives it back (Release).

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/internal/trace"
)

// The control states, as the Control event names them.
const (
	Free  = rpc.ControlFree
	Asked = rpc.ControlAsked
	Taken = rpc.ControlTaken
)

// ErrNotHanded is an acting call that holds no lease on the screen.
var ErrNotHanded = errors.New("not handed to you: this screen is not taken under that lease; take asks for it")

// control is one agent's ask or take of a screen; a free screen has none.
type control struct {
	state, name, shell, ask, lease string
	// approved closes when the user hands the screen over, and done when the
	// ask or the take ends, why saying how.
	approved, done chan struct{}
	why            string
	// turn is held by the one acting command the screen runs at a time.
	turn chan struct{}
}

func eventOf(c *control) *pb.Event {
	ev := &pb.Control{State: Free}
	if c != nil {
		ev = &pb.Control{State: c.state, Name: c.name, AskId: c.ask, Shell: c.shell}
	}
	return &pb.Event{Payload: &pb.Event_Control{Control: ev}}
}

// tellLocked hands the session's newest stream its control state; the caller
// holds the lock, and a stream whose queue is full has stopped reading.
func (s *session) tellLocked() {
	if len(s.open) == 0 {
		return
	}
	select {
	case s.open[len(s.open)-1].commands <- eventOf(s.ctl):
	default:
	}
}

// freeLocked ends whatever an agent asks or holds, why saying how.
func (b *Book) freeLocked(id string, s *session, why string) {
	c := s.ctl
	if c == nil {
		return
	}
	c.why = why
	close(c.done)
	s.ctl = nil
	s.tellLocked()
	traceControl(id, Free, c.name, why)
}

// Take asks for session's screen on behalf of the agent name, and waits for
// the user's press on its popup: approved, it is the lease every acting call
// carries; denied or ended otherwise, the error says how. The agent leaving
// first withdraws the ask. One agent asks or holds a screen at a time, and an
// away or unknown one is refused.
func (b *Book) Take(ctx context.Context, session, name, shell string) (string, error) {
	if name == "" {
		return "", errors.New("refused: name yourself; the popup says who wants the screen")
	}
	b.mu.Lock()
	s, err := b.openLocked(session)
	if err == nil && s.ctl != nil {
		err = fmt.Errorf("refused: %s %s this screen", s.ctl.name, map[string]string{Asked: "is asking for", Taken: "holds"}[s.ctl.state])
	}
	if err != nil {
		b.mu.Unlock()
		return "", err
	}
	b.seq++
	c := &control{state: Asked, name: name, shell: shell, ask: strconv.FormatUint(b.seq, 10),
		approved: make(chan struct{}), done: make(chan struct{}), turn: make(chan struct{}, 1)}
	s.ctl = c
	s.tellLocked()
	traceControl(session, Asked, name, "take")
	b.mu.Unlock()

	select {
	case <-c.approved:
	case <-c.done:
	case <-ctx.Done():
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case s.ctl == c && c.state == Taken:
		return c.lease, nil
	case s.ctl == c:
		b.freeLocked(session, s, "withdrawn: the agent's request ended")
		return "", ctx.Err()
	}
	return "", errors.New(c.why)
}

// SetControl is the user's press on the screen: approve or deny the ask
// ask names, or with takeBack end what an agent asks or holds.
func (b *Book) SetControl(session, ask string, approve, takeBack bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.sessions[session]
	if !ok {
		return fmt.Errorf("no screen %q", session)
	}
	if takeBack {
		b.freeLocked(session, s, "taken back: the user took the screen back")
		return nil
	}
	c := s.ctl
	if c == nil || c.state != Asked || c.ask != ask {
		return fmt.Errorf("no ask %s is pending on this screen", ask)
	}
	if !approve {
		b.freeLocked(session, s, "denied: the user denied the take-over on the screen")
		return nil
	}
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	c.state, c.lease, c.ask = Taken, hex.EncodeToString(raw[:]), ""
	s.tellLocked()
	traceControl(session, Taken, c.name, "approved")
	close(c.approved)
	return nil
}

// Release gives the screen back: the agent holding lease ends its take.
func (b *Book) Release(session, lease string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.heldLocked(session, lease); err != nil {
		return err
	}
	b.freeLocked(session, b.sessions[session], "released")
	return nil
}

// Leases is every lease standing now: whoever holds one acts on a screen, so
// a dump carries none. An ask id is a count, no secret: only a page answers
// an ask (SetControl).
func (b *Book) Leases() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, s := range b.sessions {
		if c := s.ctl; c != nil && c.lease != "" {
			out = append(out, c.lease)
		}
	}
	return out
}

// Held is nil while session is taken under lease.
func (b *Book) Held(session, lease string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.heldLocked(session, lease)
}

func (b *Book) heldLocked(session, lease string) error {
	s, ok := b.sessions[session]
	if !ok || s.ctl == nil || s.ctl.state != Taken || lease == "" || s.ctl.lease != lease {
		return ErrNotHanded
	}
	return nil
}

// openLocked is session when one of its streams is open.
func (b *Book) openLocked(session string) (*session, error) {
	s, ok := b.sessions[session]
	if !ok || s.view == nil {
		return nil, fmt.Errorf("no screen %q is showing this node: sessions lists the screens", session)
	}
	if len(s.open) == 0 {
		return nil, fmt.Errorf("screen %q is away: its stream is closed, as a phone's browser in the background", session)
	}
	return s, nil
}

func traceControl(session, state, name, why string) {
	trace.Emit("control", "state", state+" "+why, map[string]string{
		"session": session, "state": state, "name": name, "why": why})
}
