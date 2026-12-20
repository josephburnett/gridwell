//go:build js && wasm

package main

import (
	"encoding/base64"
	"strings"
	"syscall/js"

	"github.com/josephburnett/gridwell/client/sight"
)

// A look's picture of the screen as the user sees it (sight.Picture): in
// the desktop app main's, the page and its live views composed; in a browser
// the canvas, the box's border drawn on it, and every other element of the
// page's HTML over it named as a hole. Every live terminal is masked.

// picture is a picture of the screen the last paint drew, s, and how it maps
// to it; done runs once with nothing when there is none.
func (a *App) picture(s sight.Sight, done func([]byte, *sight.Picture)) {
	pw, ph, scale := sight.Fit(s.Width, s.Height, a.win.Get("devicePixelRatio").Float())
	pic := &sight.Picture{Width: pw, Height: ph, Scale: scale}
	masks := sight.Masks(s)
	if !a.caps.LiveURL {
		jpeg := a.canvasPicture(pw, ph, scale, masks)
		pic.Holes = sight.Holes(s, a.overHTML(), nil)
		done(jpeg, pic)
		return
	}
	rects := js.Global().Get("Array").New()
	for _, m := range masks {
		rects.Call("push", viewBounds(m).toJS())
	}
	called := a.bridgeVerb("pictureScreen", map[string]any{"width": pw, "height": ph,
		"quality": sight.PictureQuality, "masks": rects, "mask": sight.PictureMask}, func(res js.Value) {
		jpeg, _ := decodeBase64(res.Get("jpegBase64"))
		unpainted := map[string]string{}
		if u := res.Get("unpainted"); u.Truthy() {
			for i := 0; i < u.Length(); i++ {
				unpainted[jsString(u.Index(i).Get("paneId"))] = jsString(u.Index(i).Get("why"))
			}
		}
		pic.Holes = sight.Holes(s, nil, unpainted)
		done(jpeg, pic)
	}, func() { done(nil, nil) })
	if !called {
		done(nil, nil)
	}
}

// canvasPicture is the canvas drawn at pw×ph, the box's border over it while
// an agent holds the screen, each mask filled, as a JPEG.
func (a *App) canvasPicture(pw, ph int, scale float64, masks []sight.Rect) []byte {
	c := a.doc.Call("createElement", "canvas")
	c.Set("width", pw)
	c.Set("height", ph)
	ctx := c.Call("getContext", "2d")
	ctx.Call("drawImage", a.canvas, 0, 0, pw, ph)
	if a.hold.Taken() {
		ctx.Set("strokeStyle", a.pal.AgentControl)
		ctx.Set("lineWidth", controlBorder*scale)
		ctx.Call("strokeRect", controlBorder*scale/2, controlBorder*scale/2, float64(pw)-controlBorder*scale, float64(ph)-controlBorder*scale)
	}
	ctx.Set("fillStyle", sight.PictureMask)
	for _, m := range masks {
		ctx.Call("fillRect", m.X*scale, m.Y*scale, m.W*scale, m.H*scale)
	}
	url := c.Call("toDataURL", "image/jpeg", float64(sight.PictureQuality)/100).String()
	_, b64, _ := strings.Cut(url, ",")
	jpeg, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil
	}
	return jpeg
}

// overHTML is every element of the page's HTML drawn over the canvas, which
// a browser does not let the page read back: the box's label in place of the
// box, whose border the picture draws, and no live terminal, which
// sight.Holes names itself.
func (a *App) overHTML() []sight.Overlay {
	var out []sight.Overlay
	add := func(el js.Value) {
		r := elementRect(el)
		if r.W <= 0 || r.H <= 0 || r.X >= a.width || r.Y >= a.height || r.X+r.W <= 0 || r.Y+r.H <= 0 ||
			a.win.Call("getComputedStyle", el).Get("visibility").String() == "hidden" {
			return
		}
		what := el.Get("id").String()
		if what == "" {
			what = strings.ToLower(el.Get("tagName").String())
		}
		out = append(out, sight.Overlay{What: what, Rect: r})
	}
	kids := a.doc.Get("body").Get("children")
	for i := 0; i < kids.Length(); i++ {
		el := kids.Index(i)
		switch {
		case el.Equal(a.canvas), a.terminalHost(el), el.Get("tagName").String() == "SCRIPT":
		case el.Get("id").String() == controlBoxID:
			if l := a.doc.Call("getElementById", controlLabelID); l.Truthy() {
				add(l)
			}
		default:
			add(el)
		}
	}
	return out
}

// terminalHost is whether el is a live terminal's host.
func (a *App) terminalHost(el js.Value) bool {
	for _, pl := range a.locals {
		if c := pl.shellConn; c != nil && c.container.Equal(el) {
			return true
		}
	}
	return false
}
