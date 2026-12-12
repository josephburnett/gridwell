package gesture

import (
	"reflect"
	"testing"
)

// String names the verdicts in failure messages; production code switches on
// them and never prints one.
func (r Recovery) String() string {
	switch r {
	case FinishLeftResize:
		return "FinishLeftResize"
	case FinishRightDrag:
		return "FinishRightDrag"
	case FinishLeftDrag:
		return "FinishLeftDrag"
	}
	return "FinishNothing"
}

func TestRecoverRelease(t *testing.T) {
	const (
		both = ButtonsLeft | ButtonsRight
		none = 0
	)
	tests := []struct {
		name    string
		buttons int
		armed   Armed
		want    Recovery
	}{
		{"nothing armed", none, Armed{}, FinishNothing},
		{"left resize, left still held", ButtonsLeft, Armed{LeftResize: true}, FinishNothing},
		{"left resize, left up", none, Armed{LeftResize: true}, FinishLeftResize},
		{"left resize, only right held", ButtonsRight, Armed{LeftResize: true}, FinishLeftResize},
		{"right drag, right still held", ButtonsRight, Armed{RightDrag: true}, FinishNothing},
		{"right drag, right up", none, Armed{RightDrag: true}, FinishRightDrag},
		{"right drag, only left held", ButtonsLeft, Armed{RightDrag: true}, FinishRightDrag},
		{"left drag, left still held", ButtonsLeft, Armed{Drag: true}, FinishNothing},
		{"left drag, left up", none, Armed{Drag: true}, FinishLeftDrag},
		{"left drag, only right held", ButtonsRight, Armed{Drag: true}, FinishLeftDrag},
		{"band, left still held", ButtonsLeft, Armed{Band: true}, FinishNothing},
		{"band, left up", none, Armed{Band: true}, FinishBand},
		{"strip scroll, left still held", ButtonsLeft, Armed{StripScroll: true}, FinishNothing},
		{"strip scroll, left up", none, Armed{StripScroll: true}, FinishStripScroll},
		{
			name:    "resize outranks a right drag armed with it",
			buttons: none,
			armed:   Armed{LeftResize: true, RightDrag: true},
			want:    FinishLeftResize,
		},
		{
			name:    "resize outranks a left drag armed with it",
			buttons: none,
			armed:   Armed{LeftResize: true, Drag: true},
			want:    FinishLeftResize,
		},
		{
			name:    "a right drag outranks a left drag armed with it",
			buttons: none,
			armed:   Armed{RightDrag: true, Drag: true},
			want:    FinishRightDrag,
		},
		{
			name:    "a held right button leaves the left drag to finish",
			buttons: ButtonsRight,
			armed:   Armed{RightDrag: true, Drag: true},
			want:    FinishLeftDrag,
		},
		{
			// The copy and link drag is armed by the right button, so the
			// left button's release is not its release.
			name:    "a creating drag stays armed when the left button comes up",
			buttons: ButtonsRight,
			armed:   Armed{RightDrag: true, Drag: true, DragCreates: true},
			want:    FinishNothing,
		},
		{
			name:    "a creating drag finishes as the right drag it is",
			buttons: none,
			armed:   Armed{RightDrag: true, Drag: true, DragCreates: true},
			want:    FinishRightDrag,
		},
		{
			name:    "a creating drag with no right gesture armed is left alone",
			buttons: none,
			armed:   Armed{Drag: true, DragCreates: true},
			want:    FinishNothing,
		},
		{"every button held, everything armed", both, Armed{LeftResize: true, RightDrag: true, Drag: true}, FinishNothing},
	}
	for _, c := range tests {
		t.Run(c.name, func(t *testing.T) {
			if got := RecoverRelease(c.buttons, c.armed); got != c.want {
				t.Errorf("RecoverRelease(%d, %+v) = %v, want %v", c.buttons, c.armed, got, c.want)
			}
		})
	}
}

// A release that was lost, the pointer coming back with no button held, finishes
// every gesture through the same commit path its own button's mouseup does, so
// the two land alike (App.finishRelease).
func TestLostReleaseFinishesAsTheRelease(t *testing.T) {
	kinds := []struct {
		name   string
		button int
		armed  Armed
	}{
		{"left drag", 0, Armed{Drag: true}},
		{"pan", 0, Armed{Drag: true, Pan: true}},
		{"right copy", 2, Armed{RightDrag: true, Drag: true, DragCreates: true}},
		{"right pane or tile drag", 2, Armed{RightDrag: true}},
		{"left resize", 0, Armed{LeftResize: true}},
		{"band", 0, Armed{Band: true}},
		{"strip scroll", 0, Armed{StripScroll: true}},
	}
	for _, k := range kinds {
		want := Release(k.button, k.armed)
		if want == FinishNothing {
			t.Errorf("%s: its own button's release finishes nothing", k.name)
		}
		if got := RecoverRelease(0, k.armed); got != want {
			t.Errorf("%s: a lost release = %v, its mouseup = %v", k.name, got, want)
		}
	}
}

// A gesture owns the pointer from its press: a press of any button during it
// does nothing, from a mouse or a finger, and only a press at rest starts one.
func TestPress(t *testing.T) {
	armed := map[string]Armed{
		"left drag":       {Drag: true},
		"pan":             {Drag: true, Pan: true},
		"right copy":      {RightDrag: true, Drag: true, DragCreates: true},
		"right pane drag": {RightDrag: true},
		"left resize":     {LeftResize: true},
		"band":            {Band: true},
		"strip scroll":    {StripScroll: true},
	}
	for name, a := range armed {
		for _, transitioning := range []bool{false, true} {
			if got := Press(transitioning, a); got != PressNothing {
				t.Errorf("a press during a %s (transitioning %v) = %v, want PressNothing", name, transitioning, got)
			}
		}
	}
	if got := Press(false, Armed{}); got != PressStarts {
		t.Errorf("a press at rest = %v, want PressStarts", got)
	}
	if got := Press(true, Armed{}); got != PressFocuses {
		t.Errorf("a press during a transition = %v, want PressFocuses", got)
	}
}

// The strip's scroll is the left button's, as a pan is.
func TestReleaseEndsAStripScroll(t *testing.T) {
	if got := Release(0, Armed{StripScroll: true}); got != FinishStripScroll {
		t.Errorf("Release(left) = %v, want FinishStripScroll", got)
	}
	if got := Release(2, Armed{StripScroll: true}); got != FinishNothing {
		t.Errorf("Release(right) = %v, want FinishNothing", got)
	}
}

func TestArmedHeldNamesEachArm(t *testing.T) {
	if got := (Armed{}).Held(); got != "" {
		t.Errorf("nothing armed reads %q", got)
	}
	if got := (Armed{LeftResize: true, RightDrag: true, Drag: true, DragCreates: true, Band: true, StripScroll: true}).Held(); got != "left-resize+right-drag+drag+band+strip-scroll" {
		t.Errorf("every arm reads %q", got)
	}
}

// A press of a gesture's own button says its release was lost; a press of
// another button says only what that report holds.
func TestRecoverPress(t *testing.T) {
	tests := []struct {
		name            string
		button, buttons int
		armed           Armed
		want            Recovery
	}{
		{"nothing armed", 0, ButtonsLeft, Armed{}, FinishNothing},
		{"left press, right drag, right up", 0, ButtonsLeft, Armed{RightDrag: true}, FinishRightDrag},
		{"left press, right drag, right held", 0, ButtonsLeft | ButtonsRight, Armed{RightDrag: true}, FinishNothing},
		{"left press during a left drag", 0, ButtonsLeft, Armed{Drag: true}, FinishLeftDrag},
		{"right press during a right copy", 2, ButtonsRight, Armed{RightDrag: true, Drag: true, DragCreates: true}, FinishRightDrag},
		{"middle press, left drag, left held", 1, ButtonsLeft | ButtonsMiddle, Armed{Drag: true}, FinishNothing},
		{"middle press, band, left up", 1, ButtonsMiddle, Armed{Band: true}, FinishBand},
		{"a fourth button holds nothing back", 3, ButtonsLeft, Armed{LeftResize: true}, FinishNothing},
	}
	for _, c := range tests {
		t.Run(c.name, func(t *testing.T) {
			if got := RecoverPress(c.button, Report{c.buttons, true}, c.armed); got != c.want {
				t.Errorf("RecoverPress(%d, %d, %+v) = %v, want %v", c.button, c.buttons, c.armed, got, c.want)
			}
		})
	}
}

// Every gesture Armed can hold ends when any surface that hears the pointer,
// the canvas or a live view, reports its own button up, a move or a press of
// that button, through the commit path its own release takes. A field added
// to Armed that puts a gesture in flight fails here until its release and its
// late release are named.
func TestEveryArmEndsOnAReportOfItsButtonUp(t *testing.T) {
	typ := reflect.TypeOf(Armed{})
	arms := 0
	for i := 0; i < typ.NumField(); i++ {
		var a Armed
		f := reflect.ValueOf(&a).Elem().Field(i)
		if f.Kind() != reflect.Bool {
			t.Fatalf("Armed.%s is not a bool: say how a lost release ends it", typ.Field(i).Name)
		}
		f.SetBool(true)
		if !a.InFlight() {
			continue // a modifier of another arm: DragCreates, Pan
		}
		arms++
		name := typ.Field(i).Name
		own := -1
		for b := 0; b <= 2; b++ {
			if Release(b, a) != FinishNothing {
				own = b
			}
		}
		if own < 0 {
			t.Errorf("%s: no button's release finishes it", name)
			continue
		}
		want := Release(own, a)
		if got := RecoverRelease(0, a); got != want {
			t.Errorf("%s: a report with no button held = %v, its release = %v", name, got, want)
		}
		if got := RecoverPress(own, Report{ButtonsOf(own), true}, a); got != want {
			t.Errorf("%s: a press of its own button = %v, its release = %v", name, got, want)
		}
		if got := RecoverRelease(ButtonsOf(own), a); got != FinishNothing {
			t.Errorf("%s: a report with its button still held = %v", name, got)
		}
		if got := RecoverReport(Report{}, a); got != FinishNothing {
			t.Errorf("%s: a report that says nothing of the buttons = %v", name, got)
		}
	}
	if arms == 0 {
		t.Fatal("no field of Armed puts a gesture in flight")
	}
}

// A surface can report the pointer without saying what is held: a live
// view's event that names no button. Unknown is not no: such a report, or a
// press that says nothing of the other buttons, ends no gesture.
func TestUnknownIsNotNo(t *testing.T) {
	every := Armed{LeftResize: true, RightDrag: true, Drag: true, Band: true, StripScroll: true}
	if got := RecoverReport(Report{}, every); got != FinishNothing {
		t.Errorf("an unknown report = %v", got)
	}
	if got := RecoverPress(0, Report{}, Armed{Drag: true}); got != FinishNothing {
		t.Errorf("a press that says nothing = %v", got)
	}
	if got := RecoverReport(Report{0, true}, Armed{Band: true}); got != FinishBand {
		t.Errorf("a report of nothing held = %v, want FinishBand", got)
	}
}
