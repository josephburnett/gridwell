package sight

import "github.com/josephburnett/gridwell/api/rpc"

// Hold is the page's copy of its control state, as the last Control event
// told it: what the popup and the box show.
type Hold struct {
	State string // rpc.ControlFree, ControlAsked or ControlTaken; "" is free
	Name  string // the agent asking or holding
	Ask   string // the ask the popup answers
	Shell string // the shell the agent runs in, when the node knows it
}

// Asked is a popup on screen.
func (h Hold) Asked() bool { return h.State == rpc.ControlAsked }

// Taken is the box on screen.
func (h Hold) Taken() bool { return h.State == rpc.ControlTaken }

// AskText is the popup's question.
func (h Hold) AskText() string {
	s := h.Name + " wants to take over this screen."
	if h.Shell != "" {
		s += " It runs in the shell " + h.Shell + "."
	}
	return s
}

// Label is the box's label, a press on which takes the screen back.
func (h Hold) Label() string { return h.Name + " has control. Tap to take back" }

// TakesBack is whether an input ends the take: the user's own press or key
// while it is held, which then acts as it always does; the agent's input,
// which the page dispatches itself, never does.
func (h Hold) TakesBack(real bool) bool { return h.Taken() && real }

// HearsPointer is whether the page hears a pointer report: the user's own
// moves while the agent's button is held are not its drag's, so they are not
// heard; the user's press takes the screen back first (TakesBack).
func HearsPointer(real, agentDown bool) bool { return !real || !agentDown }

// Seen is the hold as the sight says it.
func (h Hold) Seen() Control {
	if h.State == "" {
		return Control{State: rpc.ControlFree}
	}
	return Control{State: h.State, Name: h.Name}
}
