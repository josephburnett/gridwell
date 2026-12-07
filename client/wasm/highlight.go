//go:build js && wasm

package main

import "syscall/js"

// hljsHighlight is markdown.Highlighter over the page's highlight.js
// (web/vendor/highlight). A language it does not know, or a throw, is
// uncoloured, which the rendered view shows as the source's own text.
func hljsHighlight(lang, src string) (out string, ok bool) {
	hljs := js.Global().Get("hljs")
	if !hljs.Truthy() || !hljs.Call("getLanguage", lang).Truthy() {
		return "", false
	}
	defer func() {
		if recover() != nil {
			out, ok = "", false
		}
	}()
	res := hljs.Call("highlight", src, map[string]any{"language": lang, "ignoreIllegals": true})
	return res.Get("value").String(), true
}
