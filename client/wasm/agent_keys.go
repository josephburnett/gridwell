//go:build js && wasm

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"syscall/js"
	"time"
	"unicode/utf16"

	"github.com/josephburnett/gridwell/client/gesture"
	"github.com/josephburnett/gridwell/client/sight"
	"github.com/josephburnett/gridwell/client/textedit"
	"github.com/josephburnett/gridwell/client/traceevent"
)

// An agent's keys and typing, which go to the keyboard's owner
// (gesture.Keyboard) through that owner's own input path: the open input's
// text, the raw editor's edit, the canvas's key handlers, or a live page's,
// which main injects into its view. A live terminal takes none of them
// (sight.KeysRefusal).

// keysOwner is the keyboard's owner an agent's keys go to and its element,
// holding the focus, or why they are refused.
func (a *App) keysOwner() (gesture.Owner, js.Value, error) {
	o := a.keyboardOwner()
	if why := sight.KeysRefusal(o.Kind, a.caps.LiveURL); why != "" {
		return o, js.Value{}, errors.New(why)
	}
	a.applyKeyboard(false)
	if o.Kind == gesture.OwnerPage {
		// Main holds the page's focus (WebviewRegistry.applyKeyboard).
		return o, js.Value{}, nil
	}
	el := a.keyboardElement(o)
	if o.Kind != gesture.OwnerCanvas && !holdsKeyboard(el, a.doc.Get("activeElement")) {
		return o, el, fmt.Errorf("refused: the %s does not hold the focus", o.Kind)
	}
	return o, el, nil
}

// agentTypeCmd types text: into an input or the editor as one insertion,
// the editor's through its own edit so it is one undo step its save claims,
// and on the canvas as a key per character.
func (a *App) agentTypeCmd(r *actRun, raw string) error {
	var args sight.TypeArgs
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return fmt.Errorf("refused: the typing's arguments: %v", err)
	}
	if args.Text == "" {
		return errors.New("refused: type needs text")
	}
	o, el, err := a.keysOwner()
	if err != nil {
		return err
	}
	a.emit(traceevent.AgentInput(r.id, sight.Type, 0, 0, 0, 0, fmt.Sprint(len([]rune(args.Text)), " characters into the ", o.Kind)))
	switch o.Kind {
	case gesture.OwnerPage:
		for _, ch := range args.Text {
			if r.ended != "" {
				return nil
			}
			if err := a.pageKey(o, sight.KeyStroke{Key: string(ch), Code: sight.CodeOf(ch)}); err != nil {
				return err
			}
		}
	case gesture.OwnerEditor:
		start := el.Get("selectionStart").Int()
		if !a.applyTextareaEdit(el, textedit.ListEdit{Start: start, End: el.Get("selectionEnd").Int(), Insert: args.Text,
			Caret: start + len(utf16.Encode([]rune(args.Text)))}) {
			return errors.New("refused: the editor refused the text")
		}
	case gesture.OwnerInput:
		a.agentPress = true
		ok := a.doc.Call("execCommand", "insertText", false, args.Text).Truthy()
		a.agentPress = false
		if !ok {
			return errors.New("refused: the input refused the text")
		}
	default:
		for _, ch := range args.Text {
			if r.ended != "" {
				return nil
			}
			a.agentKey(o, el, sight.KeyStroke{Key: string(ch), Code: sight.CodeOf(ch)})
		}
	}
	return nil
}

// agentKeyCmd presses keys in turn on the keyboard's owner.
func (a *App) agentKeyCmd(r *actRun, raw string) error {
	var args sight.KeyArgs
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return fmt.Errorf("refused: the keys' arguments: %v", err)
	}
	if err := sight.CheckKeys(args.Keys); err != nil {
		return err
	}
	for _, chord := range args.Keys {
		if r.ended != "" {
			return nil
		}
		o, el, err := a.keysOwner()
		if err != nil {
			return err
		}
		k, _ := sight.ParseKey(chord)
		// A dump names a named key, never a character typed, as typing's
		// record counts its characters.
		named := chord
		if k.Printable() != "" {
			named = "a character"
		}
		a.emit(traceevent.AgentInput(r.id, sight.Key, 0, 0, 0, 0, named+" to the "+o.Kind.String()))
		if o.Kind == gesture.OwnerPage {
			if err := a.pageKey(o, k); err != nil {
				return err
			}
			continue
		}
		a.agentKey(o, el, k)
	}
	return nil
}

// pageKey presses one key on the live page holding the keyboard, as main
// injects it into the view (CH.agentKeys), a frame before the next.
func (a *App) pageKey(o gesture.Owner, k sight.KeyStroke) error {
	names := []any{}
	for _, n := range k.Mods.Names() {
		names = append(names, n)
	}
	key := map[string]any{"key": k.Key, "modifiers": names, "typed": k.Printable()}
	err := a.pageKeys(map[string]any{"paneId": o.Pane, "keys": []any{key}})
	time.Sleep(agentFrame)
	return err
}

// agentKey dispatches one key at el, and does what the browser does for a
// hand's key when no handler took it (sight.DefaultEdit).
func (a *App) agentKey(o gesture.Owner, el js.Value, k sight.KeyStroke) {
	init := js.Global().Get("Object").New()
	init.Set("key", k.Key)
	init.Set("code", k.Code)
	init.Set("shiftKey", k.Shift)
	init.Set("ctrlKey", k.Ctrl)
	init.Set("altKey", k.Alt)
	init.Set("metaKey", k.Meta)
	init.Set("bubbles", true)
	init.Set("cancelable", true)
	init.Set("composed", true)
	ev := js.Global().Get("KeyboardEvent")
	a.agentPress = true
	taken := !el.Call("dispatchEvent", ev.New("keydown", init)).Bool()
	a.agentPress = false
	if !taken {
		a.agentEdit(o, el, k)
	}
	a.agentPress = true
	el.Call("dispatchEvent", ev.New("keyup", init))
	a.agentPress = false
	time.Sleep(agentFrame)
}

// agentEdit is a key's default in an input or the editor: its text, or the
// edit sight.DefaultEdit names.
func (a *App) agentEdit(o gesture.Owner, el js.Value, k sight.KeyStroke) {
	form := el.Get("form")
	edit := sight.DefaultEdit(k, o.Kind, form.Truthy())
	if edit == sight.EditNone {
		if text := k.Printable(); text != "" && (o.Kind == gesture.OwnerInput || o.Kind == gesture.OwnerEditor) {
			a.doc.Call("execCommand", "insertText", false, text)
		}
		return
	}
	s0, s1 := el.Get("selectionStart").Int(), el.Get("selectionEnd").Int()
	n := len(utf16.Encode([]rune(el.Get("value").String())))
	caret := func(at int) { at = max(0, min(n, at)); el.Call("setSelectionRange", at, at) }
	switch edit {
	case sight.EditBackspace:
		a.doc.Call("execCommand", "delete")
	case sight.EditDelete:
		a.doc.Call("execCommand", "forwardDelete")
	case sight.EditLeft:
		caret(map[bool]int{true: s0 - 1, false: s0}[s0 == s1])
	case sight.EditRight:
		caret(map[bool]int{true: s1 + 1, false: s1}[s0 == s1])
	case sight.EditHome:
		caret(0)
	case sight.EditEnd:
		caret(n)
	case sight.EditNewline:
		a.applyTextareaEdit(el, textedit.ListEdit{Start: s0, End: s1, Insert: "\n", Caret: s0 + 1})
	case sight.EditSubmit:
		form.Call("requestSubmit")
	case sight.EditSelectAll:
		el.Call("select")
	}
}
