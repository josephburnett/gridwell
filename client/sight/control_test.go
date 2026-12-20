package sight

import (
	"strings"
	"testing"

	"github.com/josephburnett/gridwell/api/rpc"
)

// The popup shows only while asked and names the agent; the box only while
// taken; and only the user's own input takes the screen back.
func TestHold(t *testing.T) {
	free, asked := Hold{}, Hold{State: rpc.ControlAsked, Name: "Claude", Ask: "3", Shell: "k1"}
	taken := Hold{State: rpc.ControlTaken, Name: "Claude"}
	if free.Asked() || free.Taken() || !asked.Asked() || asked.Taken() || taken.Asked() || !taken.Taken() {
		t.Fatal("asked and taken are the states")
	}
	if q := asked.AskText(); !strings.HasPrefix(q, "Claude wants to take over this screen.") || !strings.Contains(q, "k1") {
		t.Errorf("popup = %q", q)
	}
	if l := taken.Label(); l != "Claude has control. Tap to take back" {
		t.Errorf("label = %q", l)
	}
	for _, c := range []struct {
		h    Hold
		real bool
		want bool
	}{{taken, true, true}, {taken, false, false}, {asked, true, false}, {free, true, false}} {
		if got := c.h.TakesBack(c.real); got != c.want {
			t.Errorf("%+v TakesBack(%v) = %v", c.h, c.real, got)
		}
	}
	if free.Seen().State != rpc.ControlFree || taken.Seen() != (Control{State: rpc.ControlTaken, Name: "Claude"}) {
		t.Errorf("seen = %+v %+v", free.Seen(), taken.Seen())
	}
}
