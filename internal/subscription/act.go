package subscription

// An agent's input on a screen it holds: one command at a time per screen,
// in the order they come, each answered by the page once it settles, and
// ended at once when the take ends, the user taking it back included.

import (
	"context"
	"errors"

	"github.com/josephburnett/gridwell/client/sight"
)

// Act sends kind and args to session's screen when it is taken under lease,
// after every command the agent sent it before, and waits for the page's
// answer. The take ending first is the error that ended it ("taken back",
// "released", the screen going away); the agent's call ending first tells
// the page to cancel what it has in flight (sight.Cancel), as Esc does.
func (b *Book) Act(ctx context.Context, session, lease, kind string, args []byte) (Answer, error) {
	b.mu.Lock()
	if err := b.heldLocked(session, lease); err != nil {
		b.mu.Unlock()
		return Answer{}, err
	}
	c := b.sessions[session].ctl
	b.mu.Unlock()
	select {
	case c.turn <- struct{}{}:
	case <-c.done:
		return Answer{}, errors.New(c.why)
	case <-ctx.Done():
		return Answer{}, ctx.Err()
	}
	defer func() { <-c.turn }()
	b.mu.Lock()
	s := b.sessions[session]
	if err := b.heldLocked(session, lease); err != nil {
		b.mu.Unlock()
		return Answer{}, err
	}
	id, p := b.pendLocked(session, s)
	b.mu.Unlock()
	defer b.unpend(id)
	a, err := p.wait(ctx, commandEvent(id, kind, args), c.done)
	switch {
	case errors.Is(err, errEnded):
		err = errors.New(c.why)
	case ctx.Err() != nil:
		select {
		case p.on.commands <- commandEvent(id+"-cancel", sight.Cancel, []byte(id)):
		default:
		}
	}
	traceCommand(session, id, kind, a.Verdict, err)
	return a, err
}
