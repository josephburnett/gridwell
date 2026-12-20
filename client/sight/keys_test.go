package sight

import (
	"strings"
	"testing"

	"github.com/josephburnett/gridwell/client/gesture"
)

// A chord is read as the KeyboardEvent a hand's key makes.
func TestParseKeyIsTheHandsEvent(t *testing.T) {
	for chord, want := range map[string]KeyStroke{
		"Enter":     {Key: "Enter", Code: "Enter"},
		"esc":       {Key: "Escape", Code: "Escape"},
		"shift+Tab": {Key: "Tab", Code: "Tab", Mods: Mods{Shift: true}},
		"ctrl+=":    {Key: "=", Code: "Equal", Mods: Mods{Ctrl: true}},
		"ctrl++":    {Key: "+", Code: "Equal", Mods: Mods{Ctrl: true}},
		"cmd+0":     {Key: "0", Code: "Digit0", Mods: Mods{Meta: true}},
		"shift+a":   {Key: "A", Code: "KeyA", Mods: Mods{Shift: true}},
		"x":         {Key: "x", Code: "KeyX"},
		"Space":     {Key: " ", Code: "Space"},
		"ArrowLeft": {Key: "ArrowLeft", Code: "ArrowLeft"},
	} {
		got, err := ParseKey(chord)
		if err != nil || got != want {
			t.Errorf("%q = %+v %v, want %+v", chord, got, err, want)
		}
	}
	for _, bad := range []string{"", "Hyper+a", "F13", "ab"} {
		if _, err := ParseKey(bad); err == nil || !strings.HasPrefix(err.Error(), "refused: ") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if err := CheckKeys(nil); err == nil {
		t.Error("no keys was taken")
	}
}

// Shells stay out: an agent's keys to a live terminal are refused on every
// client; a live page takes them where the client can reach into it, the
// desktop app's main, and nowhere else; every other owner takes them.
func TestKeysRefusal(t *testing.T) {
	for _, pageKeys := range []bool{true, false} {
		page := ""
		if !pageKeys {
			page = "this client cannot reach into a live page"
		}
		for o, refused := range map[gesture.OwnerKind]string{
			gesture.OwnerTerminal: "shells are not reachable",
			gesture.OwnerPage:     page,
			gesture.OwnerCanvas:   "", gesture.OwnerInput: "", gesture.OwnerEditor: "",
		} {
			got := KeysRefusal(o, pageKeys)
			if refused == "" && got != "" || refused != "" && !strings.Contains(got, refused) {
				t.Errorf("%v, page keys %v: %q", o, pageKeys, got)
			}
		}
	}
}

// What the browser does for a hand's key in an input or the editor, done for
// an agent's; nothing on the canvas, whose keys are its handlers'.
func TestDefaultEdit(t *testing.T) {
	k := func(chord string) KeyStroke { s, _ := ParseKey(chord); return s }
	for _, c := range []struct {
		key   string
		owner gesture.OwnerKind
		form  bool
		want  Edit
	}{
		{"Backspace", gesture.OwnerInput, false, EditBackspace},
		{"Delete", gesture.OwnerEditor, false, EditDelete},
		{"Enter", gesture.OwnerEditor, false, EditNewline},
		{"Enter", gesture.OwnerInput, true, EditSubmit},
		{"Enter", gesture.OwnerInput, false, EditNone},
		{"ctrl+a", gesture.OwnerEditor, false, EditSelectAll},
		{"ArrowLeft", gesture.OwnerInput, false, EditLeft},
		{"Backspace", gesture.OwnerCanvas, false, EditNone},
		{"ctrl+=", gesture.OwnerEditor, false, EditNone},
	} {
		if got := DefaultEdit(k(c.key), c.owner, c.form); got != c.want {
			t.Errorf("%s in %v: %v, want %v", c.key, c.owner, got, c.want)
		}
	}
	if k("x").Printable() != "x" || k("ctrl+x").Printable() != "" || k("Enter").Printable() != "" {
		t.Error("Printable")
	}
}
