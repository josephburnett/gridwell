package circlemenu

import (
	"testing"

	"github.com/josephburnett/gridwell/client/barslot"
	"github.com/josephburnett/gridwell/client/theme"
)

// One row per slot verdict, so a mode added to barslot has to say here what
// its right-click does rather than silently falling into a menu.
func TestFor(t *testing.T) {
	cases := []struct {
		name string
		mode barslot.Mode
		want Menu
	}{
		{"a grid's + menu offers the client's own rows", barslot.ModePlus, MenuPlus},
		{"a live url's back button pops the page's own menu", barslot.ModeURLBack, MenuURL},
		{"a frozen url's go-live has no menu", barslot.ModeGoLive, MenuNone},
		{"a browser host's new-tab button has no menu", barslot.ModeURLOpenTab, MenuNone},
		{"a live shell's freeze has no menu", barslot.ModeFreeze, MenuNone},
		{"an empty slot has no menu", barslot.ModeNothing, MenuNone},
	}
	for _, c := range cases {
		if got := For(c.mode); got != c.want {
			t.Errorf("%s: For(%v) = %v, want %v", c.name, c.mode, got, c.want)
		}
	}
}

// The + menu offers every theme and checks exactly the one on screen, so a
// renderer never has to decide what "current" means. Clearing the selection
// and the dump are gestures rather than states, so neither is ever checked,
// and the dump stays the bottom row with the clear just above it.
func TestPlusItems(t *testing.T) {
	for _, cur := range theme.All() {
		items := PlusItems(cur, false)
		if len(items) != len(theme.All())+2 {
			t.Fatalf("PlusItems(%v) has %d rows, want the themes, the clear and the dump", cur, len(items))
		}
		if last := items[len(items)-1]; last.ID != DumpID || last.Label != "Dump logs" || last.State != StateNone {
			t.Errorf("PlusItems(%v) ends with %+v, want a dump row that names no state", cur, last)
		}
		if clr := items[len(items)-2]; clr.ID != ClearSelectionID || clr.Label != "Clear selections" || clr.State != StateNone {
			t.Errorf("PlusItems(%v) has %+v above the dump, want the clear, naming no state", cur, clr)
		}
		checked := 0
		seen := map[string]bool{}
		for _, it := range items {
			if it.Label == "" || it.ID == "" {
				t.Errorf("PlusItems(%v): a row is unnamed: %+v", cur, it)
			}
			if seen[it.ID] {
				t.Errorf("PlusItems(%v) offers %q twice, so a pick is ambiguous", cur, it.ID)
			}
			seen[it.ID] = true
			if it.State == StateOn {
				checked++
				if it.ID != cur.String() {
					t.Errorf("PlusItems(%v) checks %q", cur, it.ID)
				}
			}
			if it.ID != DumpID && it.ID != ClearSelectionID && it.State == StateNone {
				t.Errorf("PlusItems(%v): theme row %q names no state, so it would draw as an action", cur, it.ID)
			}
		}
		if checked != 1 {
			t.Errorf("PlusItems(%v) checks %d rows, want 1", cur, checked)
		}
	}
}

// Every row a renderer can hand back stands for something, so a row cannot be
// offered that the shim then does nothing with.
func TestChooseReadsEveryRowBack(t *testing.T) {
	for _, it := range PlusItems(theme.Default(), false) {
		v := Choose(it.ID)
		switch {
		case it.ID == DumpID:
			if v.Action != ActionDump {
				t.Errorf("Choose(%q) = %+v, want the dump", it.ID, v)
			}
		case it.ID == ClearSelectionID:
			if v.Action != ActionClearSelection {
				t.Errorf("Choose(%q) = %+v, want the clear", it.ID, v)
			}
		default:
			if v.Action != ActionTheme || v.Theme.String() != it.ID {
				t.Errorf("Choose(%q) = %+v, want that theme", it.ID, v)
			}
		}
	}
}

// A dismissal hands back no id, and an id from no row is the same thing: the
// menu changes nothing by itself.
func TestChooseOnAnIDFromNoRow(t *testing.T) {
	for _, id := range []string{"", "dark ", "Dump logs", "theme"} {
		if v := Choose(id); v.Action != ActionNone {
			t.Errorf("Choose(%q) = %+v, want nothing", id, v)
		}
	}
}

// While an agent holds the screen, Take back is the first row, and picking
// it is the take back.
func TestTakeBackRowWhileHeld(t *testing.T) {
	items := PlusItems(theme.Default(), true)
	if items[0].ID != TakeBackID || items[0].State != StateNone || len(items) != len(PlusItems(theme.Default(), false))+1 {
		t.Fatalf("held = %+v", items)
	}
	if Choose(TakeBackID).Action != ActionTakeBack {
		t.Error("the row is not the take back")
	}
}
