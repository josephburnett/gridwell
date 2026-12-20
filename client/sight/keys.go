package sight

// An agent's keys: the chords it names, read as the KeyboardEvents a hand's
// keys are, where they may go (the keyboard's owner, gesture.Keyboard), and
// what a key does in an input or the editor that the browser does for a
// hand's key and never for one the page dispatches.

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/josephburnett/gridwell/client/gesture"
)

// KeyStroke is one key as a KeyboardEvent carries it.
type KeyStroke struct {
	Key, Code string
	Mods
}

// namedKeys are the keys an agent names by word, each with its KeyboardEvent
// key and code.
var namedKeys = map[string][2]string{
	"enter": {"Enter", "Enter"}, "return": {"Enter", "Enter"},
	"escape": {"Escape", "Escape"}, "esc": {"Escape", "Escape"},
	"tab": {"Tab", "Tab"}, "backspace": {"Backspace", "Backspace"}, "delete": {"Delete", "Delete"},
	"space": {" ", "Space"}, "home": {"Home", "Home"}, "end": {"End", "End"},
	"pageup": {"PageUp", "PageUp"}, "pagedown": {"PageDown", "PageDown"},
	"arrowup": {"ArrowUp", "ArrowUp"}, "arrowdown": {"ArrowDown", "ArrowDown"},
	"arrowleft": {"ArrowLeft", "ArrowLeft"}, "arrowright": {"ArrowRight", "ArrowRight"},
	"up": {"ArrowUp", "ArrowUp"}, "down": {"ArrowDown", "ArrowDown"},
	"left": {"ArrowLeft", "ArrowLeft"}, "right": {"ArrowRight", "ArrowRight"},
}

// punctuation is the code of each key a US keyboard types a symbol on.
var punctuation = map[rune]string{'=': "Equal", '+': "Equal", '-': "Minus", '_': "Minus", '[': "BracketLeft",
	']': "BracketRight", ';': "Semicolon", '\'': "Quote", ',': "Comma", '.': "Period", '/': "Slash",
	'\\': "Backslash", '`': "Backquote"}

// ParseKey reads one chord: a key, named (Enter, Esc, Tab, Backspace,
// Delete, an arrow, Home, End, PageUp, PageDown, Space) or one character,
// after any modifiers joined by "+", as ctrl+= or shift+Tab.
func ParseKey(chord string) (KeyStroke, error) {
	parts := strings.Split(chord, "+")
	if strings.HasSuffix(chord, "++") || chord == "+" {
		// ctrl++ is ctrl and the + key.
		parts = append(strings.Split(strings.TrimSuffix(chord, "++"), "+"), "+")
		if chord == "+" {
			parts = []string{"+"}
		}
	}
	name := parts[len(parts)-1]
	mods, err := ParseMods(parts[:len(parts)-1])
	if err != nil {
		return KeyStroke{}, err
	}
	k := KeyStroke{Mods: mods}
	if kc, ok := namedKeys[strings.ToLower(name)]; ok {
		k.Key, k.Code = kc[0], kc[1]
		return k, nil
	}
	r, size := utf8.DecodeRuneInString(name)
	if name == "" || size != len(name) {
		return KeyStroke{}, fmt.Errorf("refused: no key %q; a named key (Enter, Esc, Tab, Backspace, Delete, an arrow, Home, End, PageUp, PageDown, Space) or one character, after modifiers joined by +", chord)
	}
	k.Key, k.Code = name, CodeOf(r)
	if mods.Shift && unicode.IsLetter(r) {
		k.Key = strings.ToUpper(name)
	}
	return k, nil
}

// CodeOf is the KeyboardEvent code of the key a character is typed on, ""
// for one a US keyboard has no key for.
func CodeOf(r rune) string {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		return "Key" + strings.ToUpper(string(r))
	case r >= '0' && r <= '9':
		return "Digit" + string(r)
	case r == ' ':
		return "Space"
	}
	return punctuation[r]
}

// CheckKeys is keys' refusal before anything is sent.
func CheckKeys(keys []string) error {
	if len(keys) == 0 {
		return fmt.Errorf("refused: name a key")
	}
	for _, k := range keys {
		if _, err := ParseKey(k); err != nil {
			return err
		}
	}
	return nil
}

// KeysRefusal is why the keyboard's owner takes no agent's keys, "" where it
// takes them: a live terminal is a shell's, and an agent reaches no shell
// (Joe, 2026-12-19: "let's lift all but shells. for both sets."); a live
// page takes them only where the client can reach into it, pageKeys, as the
// desktop app's main injects them into the view.
func KeysRefusal(owner gesture.OwnerKind, pageKeys bool) string {
	switch {
	case owner == gesture.OwnerTerminal:
		return "refused: a live terminal holds the keyboard, and shells are not reachable by an agent"
	case owner == gesture.OwnerPage && !pageKeys:
		return "refused: a live page holds the keyboard, and this client cannot reach into a live page"
	}
	return ""
}

// Edit is what a key does to the text of an input or the editor.
type Edit int

const (
	EditNone Edit = iota
	EditBackspace
	EditDelete
	EditLeft
	EditRight
	EditHome
	EditEnd
	EditNewline
	EditSubmit
	EditSelectAll
)

// DefaultEdit is what k does in owner when no handler of the page took it:
// what the browser does for a hand's key and not for one the page
// dispatches. form is an input inside a form, whose Enter submits it.
func DefaultEdit(k KeyStroke, owner gesture.OwnerKind, form bool) Edit {
	if owner != gesture.OwnerInput && owner != gesture.OwnerEditor {
		return EditNone
	}
	if (k.Ctrl || k.Meta) && strings.EqualFold(k.Key, "a") {
		return EditSelectAll
	}
	if k.Ctrl || k.Meta || k.Alt {
		return EditNone
	}
	switch k.Key {
	case "Backspace":
		return EditBackspace
	case "Delete":
		return EditDelete
	case "ArrowLeft":
		return EditLeft
	case "ArrowRight":
		return EditRight
	case "Home":
		return EditHome
	case "End":
		return EditEnd
	case "Enter":
		switch {
		case owner == gesture.OwnerEditor:
			return EditNewline
		case form:
			return EditSubmit
		}
	}
	return EditNone
}

// Printable is the text a key types where it is typed into, "" for a key
// that types nothing.
func (k KeyStroke) Printable() string {
	if k.Ctrl || k.Meta || k.Alt || utf8.RuneCountInString(k.Key) != 1 {
		return ""
	}
	return k.Key
}
