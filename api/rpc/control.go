package rpc

// The control states a Control event names: a screen no agent asks for or
// holds, one an agent asks for, and one an agent holds.
const (
	ControlFree  = "free"
	ControlAsked = "asked"
	ControlTaken = "taken"
)
