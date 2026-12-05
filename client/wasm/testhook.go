//go:build js && wasm

package main

import (
	"encoding/base64"
	"fmt"
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"slices"
	"sort"
	"strings"
	"syscall/js"
	"time"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/anim"
	"github.com/josephburnett/gridwell/client/cadence"
	"github.com/josephburnett/gridwell/client/door"
	"github.com/josephburnett/gridwell/client/dragdrop"
	"github.com/josephburnett/gridwell/client/errsurface"
	"github.com/josephburnett/gridwell/client/markdown"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/client/shellconn"
	"github.com/josephburnett/gridwell/client/sourcehealth"
	"github.com/josephburnett/gridwell/client/wsbar"
)

// e2e is what a spec reads to attribute a behaviour to its stage, and this
// file is its only reader: the shim writes it through App.see and decides
// nothing from it.
type e2e struct {
	shellMirrorPasses  int
	shellEncodes       int            // every JPEG a live shell's canvas was encoded to
	zoomKeyRelays      int            // brackets the IPC hop a zoom chord takes
	renderedPanePaints map[string]int // an unfocused pane painting its raster
	textPreviews       map[string]textPreview
	// paintedText is what a text preview last painted, by tile id for a grid
	// preview and "pane:"+id for a descent: the wrapped source lines, or
	// "raster:" and the rasterized document.
	paintedText   map[string]string
	lastRasterSVG string
	// selectionPainted is the tiles each pane last drew with the selection border.
	selectionPainted map[string][]string
	// crumbsSelected is the tiles whose bar crumbs last drew with it.
	crumbsSelected []string
	// ghostPainted is each ghost tile the last draw painted, in screen px.
	ghostPainted []any
	// oneShotsArmed against oneShotsLive is the evidence that no js.Func
	// outlives its call; drawsArmed separates draws, whose count is the
	// host's to decide.
	oneShotsArmed, drawsArmed int
	persistPosts              map[string]int
	framingFlushes            int
	// localEchoDraws is how many times a local echo overlay was drawn with a
	// guess in it.
	localEchoDraws int
}

// newE2E is nil on a page without ?e2e=1, so a production page keeps none
// of the attribution (test/boundary TestE2EIsWrittenOnlyThroughSee).
func newE2E() *e2e {
	if !strings.Contains(js.Global().Get("location").Get("search").String(), "e2e=1") {
		return nil
	}
	return &e2e{renderedPanePaints: map[string]int{}, textPreviews: map[string]textPreview{},
		paintedText: map[string]string{}, selectionPainted: map[string][]string{}, persistPosts: map[string]int{}}
}

// see is the one writer of e2e: f runs only when the hook is installed.
func (a *App) see(f func(*e2e)) {
	if a.e2e != nil {
		f(a.e2e)
	}
}

// shellHold holds the node's shell output back until a spec releases it, the
// slow link a local echo spec needs.
var shellHold struct {
	on  bool
	out []heldOutput
}

type heldOutput struct {
	key  string
	data []byte
}

// window.__gridwellTest, a read-only introspection surface for the Electron
// e2e tests (apps/desktop/e2e). It is compiled into the normal wasm binary
// but installs nothing unless the page carries ?e2e=1. Accessors read
// through the same geometry helpers the input handlers hit-test against, so
// a spec learns where to click while the server's GetGrid stays the
// independent oracle for what was created. shellVisitURL, the set* hooks and
// the shell output hold mutate, and panic ends the program.
func (a *App) installTestHook() {
	if a.e2e == nil {
		return
	}
	js.Global().Set("__gridwellTest", js.ValueOf(map[string]any{
		"idle":          js.FuncOf(a.thIdle),
		"idleDetail":    js.FuncOf(a.thIdleDetail),
		"origin":        js.FuncOf(a.thOrigin),
		"panes":         js.FuncOf(a.thPanes),
		"previewSigs":   js.FuncOf(a.thPreviewSigs),
		"gridSigs":      js.FuncOf(a.thGridSigs),
		"deadLinks":     js.FuncOf(a.thDeadLinks),
		"transitioning": js.FuncOf(a.thTransitioning),
		"setTransitionMs": js.FuncOf(func(_ js.Value, args []js.Value) any {
			// Stretches the transition clock so a spec can land an event
			// mid-flight.
			if len(args) == 1 {
				totalTransitionMs = args[0].Float()
			}
			return nil
		}),
		"setSnapMs": js.FuncOf(func(_ js.Value, args []js.Value) any {
			// Stretches a drop's landing so a spec can press during it.
			if len(args) == 1 {
				snapMs = args[0].Float()
			}
			return nil
		}),
		// A Go panic in an event handler: the death web/index.html reports.
		"panic": js.FuncOf(func(js.Value, []js.Value) any { panic("e2e panic hook") }),
		"setBackstopMs": js.FuncOf(func(_ js.Value, args []js.Value) any {
			// Retunes the outbox re-post cadence, restarting the wait in
			// flight, so a spec can bound the backstop from both sides
			// without sitting out retry.Backstop.
			if len(args) == 1 {
				a.backstop.Set(time.Duration(args[0].Float()) * time.Millisecond)
			}
			return float64(a.backstop.Duration().Milliseconds())
		}),
		// The client's named waits, in ms, so a spec derives its own from the
		// value instead of restating it; see client/cadence.
		"cadences": js.FuncOf(func(js.Value, []js.Value) any {
			return map[string]any{
				"textSaveMs":      cadence.TextSaveMs,
				"urlAddressMs":    cadence.URLAddressMs,
				"urlUpdateMs":     cadence.URLUpdateMs,
				"framingSaveMs":   cadence.FramingSaveMs,
				"workspaceSaveMs": cadence.WorkspaceSaveMs,
				"shellMirrorMs":   cadence.ShellMirrorMs,
				"healthSettleMs":  cadence.HealthSettleMs,
				"traceFadeMs":     cadence.TraceFadeMs,
				"snapBackMs":      snapBackMs,
			}
		}),
		// Shell mirror snapshots taken since boot; the snapshot itself lands in
		// a cache nothing else reports.
		"shellMirrors": js.FuncOf(func(js.Value, []js.Value) any { return a.e2e.shellMirrorPasses }),
		"shellEncodes": js.FuncOf(func(js.Value, []js.Value) any { return a.e2e.shellEncodes }),
		"workspace":    js.FuncOf(a.thWorkspace),
		"bar":          js.FuncOf(a.thBar),
		// What the bar circle is offering the focused pane, by name, so a spec
		// clicks it knowing which of the slot's verdicts it is about to run.
		"barSlot": js.FuncOf(func(js.Value, []js.Value) any {
			p := a.tree.FocusedPane()
			if p == nil {
				return ""
			}
			return a.barSlotMode(p).String()
		}),
		// Which palette is on screen, by client/theme's own spelling. It is
		// the one observable of a view preference whose only other evidence
		// is canvas pixels.
		"theme":         js.FuncOf(func(js.Value, []js.Value) any { return a.themeName.String() }),
		"sources":       js.FuncOf(a.thSources),
		"menu":          js.FuncOf(a.thMenu),
		"ghost":         js.FuncOf(a.thGhost),
		"cellCenter":    js.FuncOf(a.thCellCenter),
		"tileAt":        js.FuncOf(a.thTileAt),
		"drawnAt":       js.FuncOf(a.thDrawnAt),
		"shellVisitURL": js.FuncOf(a.thShellVisitURL),
		"localPaneIds":  js.FuncOf(a.thLocalPaneIds),
		"urlViews":      js.FuncOf(a.thURLViews),
		"shellViews":    js.FuncOf(a.thShellViews),
		"textInnerBox":  js.FuncOf(a.thTextInnerBox),
		"textareaInfo":  js.FuncOf(a.thTextareaInfo),
		"keyboard":      js.FuncOf(a.thKeyboard),
		"errors":        js.FuncOf(a.thErrors),
		// The trace's identity and backlog: the cid every record this client
		// makes carries, and how many the node has not answered for.
		"trace": js.FuncOf(func(js.Value, []js.Value) any {
			return map[string]any{"cid": a.tr.CID(), "pending": a.tr.PendingCount()}
		}),
		// A spec's dump read through the API stands for the page's own dump,
		// so it asks for the stats record the hand-over would write.
		"stats":         js.FuncOf(func(js.Value, []js.Value) any { a.emit(a.stats("e2e")); return nil }),
		"traces":        js.FuncOf(a.thTraces),
		"shellRenderer": js.FuncOf(a.thShellRenderer),
		"localEcho":     js.FuncOf(a.thLocalEcho),
		"shellRow":      js.FuncOf(a.thShellRow),
		"shellCapture":  js.FuncOf(a.thShellCapture),
		// Mutate: holdShellOutput keeps every shell's output from its
		// terminal, and releaseShellOutput writes what was held, in order.
		"holdShellOutput": js.FuncOf(func(js.Value, []js.Value) any {
			shellHold.on = true
			return nil
		}),
		"releaseShellOutput": js.FuncOf(func(js.Value, []js.Value) any {
			held := shellHold.out
			shellHold.on, shellHold.out = false, nil
			for _, h := range held {
				a.onShellData(h.key, h.data)
			}
			return len(held)
		}),
		"zoomKeyRelays": js.FuncOf(func(js.Value, []js.Value) any { return a.e2e.zoomKeyRelays }),
		// Whether a left border-drag resize is armed, polled instead of
		// sleeping between the forwarded press and the canvas half of the
		// drag. Arming is also what parks the live view.
		"leftResizeArmed": js.FuncOf(func(js.Value, []js.Value) any { return a.leftResize != nil }),
		// How many dividers the press grabbed: 1 on a divider's length, 2 at
		// a corner.
		"leftResizeAxes": js.FuncOf(func(js.Value, []js.Value) any {
			if a.leftResize == nil {
				return 0
			}
			return len(a.leftResize.axes)
		}),
		// The armed right-button gesture and the point its preview is drawn
		// at, null for none.
		"rightDrag": js.FuncOf(func(js.Value, []js.Value) any {
			if rd := a.rightDrag; rd != nil {
				return map[string]any{"kind": fmt.Sprint(rd.kind), "x": rd.curX, "y": rd.curY}
			}
			return nil
		}),
		// Settle-persist counters: flush passes plus optimistic-persist
		// dispatches by label, so a spec names which stage went quiet
		// instead of timing out on the far-end effect.
		"persistPosts": js.FuncOf(func(js.Value, []js.Value) any {
			out := map[string]any{"framingFlushes": a.e2e.framingFlushes}
			for label, n := range a.e2e.persistPosts {
				out[label] = n
			}
			return out
		}),
		// The build this page names on its calls (nodebuild.Gate).
		"build": js.FuncOf(func(js.Value, []js.Value) any { return a.gate.Build() }),
		// The writes the server has not acknowledged, in drain order, as
		// "<op>:<id>".
		"outbox": js.FuncOf(func(js.Value, []js.Value) any {
			out := []any{}
			for _, k := range a.persist.out.Keys() {
				out = append(out, k.Op+":"+k.ID)
			}
			return out
		}),
		// Host callbacks armed since boot and those still unfired. An
		// animation arms one per draw, so "armed grew and live came back to
		// zero" is the assertion; see oneShot.
		"oneShots": js.FuncOf(func(js.Value, []js.Value) any {
			return map[string]any{"armed": a.e2e.oneShotsArmed, "live": oneShotsLive, "draws": a.e2e.drawsArmed}
		}),
		// The two layout persisters' settle windows, pending or not. A live
		// mirror arms timers of its own, so oneShots cannot single them out.
		"settlesPending": js.FuncOf(func(js.Value, []js.Value) any {
			return map[string]any{
				"workspace": a.persist.sched.wsSave.Pending(),
				"framing":   a.persist.sched.framingSave.Pending(),
			}
		}),
		"shellStandin": js.FuncOf(a.thShellStandin),
		"shellText":    js.FuncOf(a.thShellText),
		"shellFeed":    js.FuncOf(a.thShellFeed),
		"shellBuffer":  js.FuncOf(a.thShellBuffer),
		"rawRows":      js.FuncOf(a.thRawRows),
		"shellCellPx": js.FuncOf(func(_ js.Value, args []js.Value) any {
			// Screen center of terminal cell (col, row), 0-based, so a spec
			// can click rendered terminal content at real pixels.
			if len(args) < 2 {
				return nil
			}
			conn := a.shellConnFor(a.tree.Focus)
			if conn == nil || !conn.container.Truthy() {
				return nil
			}
			r := conn.container.Call("getBoundingClientRect")
			cols := conn.term.Get("cols").Float()
			rows := conn.term.Get("rows").Float()
			if cols <= 0 || rows <= 0 {
				return nil
			}
			cw := r.Get("width").Float() / cols
			ch := r.Get("height").Float() / rows
			return map[string]any{
				"x": r.Get("left").Float() + (args[0].Float()+0.5)*cw,
				"y": r.Get("top").Float() + (args[1].Float()+0.5)*ch,
			}
		}),
		// The last preview each text tile painted: kind "raster" with the
		// drawImage rects, or "raw" source, plus the raw paints that followed
		// a raster.
		"textPreviews": js.FuncOf(func(js.Value, []js.Value) any {
			out := map[string]any{}
			for id, f := range a.e2e.textPreviews {
				preview := map[string]any{"kind": "raw", "rawAfterRaster": f.rawAfterRaster}
				if d := f.draw; d != nil {
					preview["kind"] = "raster"
					preview["scale"] = d.DH / d.SH
					preview["rasterW"] = f.rasterW
					preview["src"] = []any{d.SX, d.SY, d.SW, d.SH}
					preview["dest"] = []any{d.DX, d.DY, d.DW, d.DH}
				}
				out[id] = preview
			}
			return out
		}),
		// The links each rendered preview on a pane's grid last drew, in
		// screen px, by pane id and tile id, through the rects a press reads.
		"renderedLinks": js.FuncOf(func(_ js.Value, args []js.Value) any {
			pd, ok := a.views.previewDraws[previewDrawKey(args[0].String(), args[1].String())]
			if !ok {
				return nil
			}
			out := []any{}
			for _, l := range pd.raster.renderedLinks(a.doc) {
				x0, y0 := pd.draw.ToScreen(l.X, l.Y)
				x1, y1 := pd.draw.ToScreen(l.X+l.W, l.Y+l.H)
				out = append(out, map[string]any{"x": x0, "y": y0, "w": x1 - x0, "h": y1 - y0, "href": l.Href})
			}
			return out
		}),
		// What each text preview last painted; see e2e.paintedText.
		"paintedText": js.FuncOf(func(js.Value, []js.Value) any {
			out := map[string]any{}
			for k, v := range a.e2e.paintedText {
				out[k] = v
			}
			return out
		}),
		// The tiles each pane last drew with the selection border.
		"selectionPainted": js.FuncOf(func(js.Value, []js.Value) any {
			out := map[string]any{}
			for paneID, ids := range a.e2e.selectionPainted {
				list := make([]any, len(ids))
				for i, id := range ids {
					list[i] = id
				}
				out[paneID] = list
			}
			return out
		}),
		"renderedPreviews": js.FuncOf(func(js.Value, []js.Value) any {
			// The rendered-raster cache: tile id to decode state.
			out := map[string]any{}
			for id, st := range a.views.renderedPrev.States() {
				out[id] = map[string]any{
					"ready":      st.Ready,
					"failed":     st.Failed,
					"panePaints": a.e2e.renderedPanePaints[id],
				}
			}
			return out
		}),
	}))
}

// thShellText returns the focused pane's live terminal buffer as text, "" for
// no live shell. The WebGL renderer paints to a canvas and the DOM carries no
// terminal text, so a spec asserting PTY state has to read the buffer API.
func (a *App) thShellText(js.Value, []js.Value) any {
	conn := a.shellConnFor(a.tree.Focus)
	if conn == nil || !conn.term.Truthy() {
		return ""
	}
	buf := conn.term.Get("buffer").Get("active")
	n := buf.Get("length").Int()
	out := ""
	for i := 0; i < n; i++ {
		line := buf.Call("getLine", i)
		if !line.Truthy() {
			continue
		}
		out += line.Call("translateToString", true).String() + "\n"
	}
	return out
}

// thShellBuffer returns which of the focused terminal's two buffers is active
// and where its cursor and scrollback stand, so a spec that cannot find its
// text says whether the row was erased, scrolled away, or written to the
// buffer the other one hid. null for no live shell.
func (a *App) thShellBuffer(js.Value, []js.Value) any {
	conn := a.shellConnFor(a.tree.Focus)
	if conn == nil || !conn.term.Truthy() {
		return nil
	}
	buf := conn.term.Get("buffer").Get("active")
	return map[string]any{
		"type":     buf.Get("type").String(),
		"length":   buf.Get("length").Int(),
		"baseY":    buf.Get("baseY").Int(),
		"cursorX":  buf.Get("cursorX").Int(),
		"cursorY":  buf.Get("cursorY").Int(),
		"cols":     conn.term.Get("cols").Int(),
		"rows":     conn.term.Get("rows").Int(),
		"renderer": conn.rendererKind,
		"closed":   conn.closed,
	}
}

// thShellFeed writes a raw string into the focused pane's terminal directly,
// not through the PTY. It pins contracts the PTY path re-encodes away: tmux
// paints with a bare LF meaning keep the column, which no shell command can
// deliver, because the inner PTY's ONLCR rewrites LF to CRLF first.
func (a *App) thShellFeed(_ js.Value, args []js.Value) any {
	conn := a.shellConnFor(a.tree.Focus)
	if conn == nil || !conn.term.Truthy() {
		return false
	}
	conn.term.Call("write", args[0].String())
	return true
}

// thShellRow is buffer line n of the focused terminal as a frame shows it,
// the local echo's drawn cells over the terminal's own, and which cells are
// the overlay's, as a string of "g" (a guess) and "t" (the terminal).
func (a *App) thShellRow(_ js.Value, args []js.Value) any {
	conn := a.shellConnFor(a.tree.Focus)
	if conn == nil || !conn.term.Truthy() || len(args) < 1 {
		return nil
	}
	buf := conn.term.Get("buffer").Get("active")
	line := buf.Call("getLine", args[0].Int())
	if !line.Truthy() {
		return nil
	}
	cells := []rune(line.Call("translateToString", false).String())
	from := []rune(strings.Repeat("t", len(cells)))
	if row, ok := (localEchoTerm{conn}).row(); ok && row == args[0].Int() &&
		conn.echoNode.Get("style").Get("display").String() != "none" {
		for _, c := range conn.echoShown.Cells {
			if c.Col < len(cells) {
				cells[c.Col], from[c.Col] = ' ', 'g'
				if r := []rune(c.Text); len(r) == 1 {
					cells[c.Col] = r[0]
				}
			}
		}
	}
	return map[string]any{"text": string(cells), "from": string(from),
		"cursorLine": buf.Get("baseY").Int() + buf.Get("cursorY").Int(), "cursorX": buf.Get("cursorX").Int()}
}

// thLocalEcho is the focused shell's local echo: its stats, the text its
// overlay draws now, and the draws with a guess since boot. null for no live
// shell.
func (a *App) thLocalEcho(js.Value, []js.Value) any {
	conn := a.shellConnFor(a.tree.Focus)
	if conn == nil || conn.echo == nil {
		return nil
	}
	s := conn.echo.Stats()
	drawn := ""
	if conn.echoNode.Get("style").Get("display").String() != "none" {
		for _, c := range conn.echoShown.Cells {
			drawn += c.Text
		}
	}
	keys := map[string]any{}
	for k, n := range s.Keys {
		keys[shellconn.LocalEchoKeyNames[k]] = n
	}
	return map[string]any{"showing": s.Showing, "delayMs": s.DelayMs, "made": s.Made,
		"confirmed": s.Confirmed, "wrong": s.Wrong, "pending": conn.echo.Pending(),
		"keys": keys, "untyped": s.Untyped,
		"drawn": drawn, "draws": a.e2e.localEchoDraws,
		"inScreen": conn.echoNode.Get("parentNode").Get("className").String()}
}

// thShellCapture is what a capture of the focused shell reads, the same
// snapshotShellCanvas a freeze and a mirror take, as a data URL.
func (a *App) thShellCapture(js.Value, []js.Value) any {
	conn := a.shellConnFor(a.tree.Focus)
	if conn == nil {
		return nil
	}
	jpeg := snapshotShellCanvas(conn.container)
	if jpeg == nil {
		return nil
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpeg)
}

// thShellRenderer returns the focused shell's renderer kind, "" for none. The
// e2e asserts "webgl" so a platform change cannot silently downgrade the
// terminal to the slower DOM fallback.
func (a *App) thShellRenderer(js.Value, []js.Value) any {
	if conn := a.shellConnFor(a.tree.Focus); conn != nil {
		return conn.rendererKind
	}
	return ""
}

// thShellStandin returns the rect a pane's shell snapshot would draw at, the
// same shellStandinRect the renderer uses, or null when nothing is cached.
// args[0] names the pane, defaulting to the focused one.
func (a *App) thShellStandin(_ js.Value, args []js.Value) any {
	p := a.tree.FocusedPane()
	if len(args) > 0 && args[0].Truthy() {
		p = a.tree.FindPane(args[0].String())
	}
	if p == nil || p.ContentID() == "" {
		return nil
	}
	file, ok := a.descendedTile(p)
	if !ok || rpc.DescentOf(file) != rpc.DescentShell {
		return nil
	}
	// The same box the in-pane draw uses; see render.go's DescentShell arm.
	r := a.paneRect(p.ID)
	x, y, _, _ := paneContentBox(r)
	cached, ok := a.views.urlPreview.Get(rpc.ContentID(file), file.PreviewBlobId)
	if !ok {
		return nil
	}
	img, ok := previewImage(cached)
	if !ok {
		return nil
	}
	dx, dy, dw, dh, ok := a.shellStandinRect(img, x, y)
	if !ok {
		return nil
	}
	return map[string]any{"x": dx, "y": dy, "w": dw, "h": dh}
}

// thTraces returns the armed ascent-trace highlights as
// [{paneId, tileId, alpha}], alpha from the same anim.FadeAlpha the renderer
// uses.
func (a *App) thTraces(_ js.Value, _ []js.Value) any {
	now := nowMs()
	out := js.Global().Get("Array").New()
	for paneID, tr := range a.traces {
		o := js.Global().Get("Object").New()
		o.Set("paneId", paneID)
		o.Set("tileId", tr.tileID)
		o.Set("alpha", anim.FadeAlpha(now, tr.startMs, cadence.TraceFadeMs))
		out.Call("push", o)
	}
	return out
}

// thTextareaInfo returns the textarea overlay's binding: the pane it covers
// with that pane's inner box, the tile, and whether it has content. nil when
// no pane is in raw-text mode. The split-pane e2e asserts the overlay covers
// only the focused descended pane.
func (a *App) thTextareaInfo(js.Value, []js.Value) any {
	p := a.tree.FocusedPane()
	if p == nil || p.ContentID() == "" || p.TextMode != rpc.TextModeText {
		return nil
	}
	r := a.paneRect(p.ID)
	return map[string]any{
		"paneID":     p.ID,
		"tileID":     p.ContentID(),
		"hasContent": a.overlays.textareaReady,
		"x":          r.X,
		"y":          r.Y,
		"w":          r.W,
		"h":          r.H,
	}
}

// thErrors returns the errsurface notice queue, newest first, plus the
// notice row's screen geometry and each button's, so a spec can click a row to
// dismiss it or press its button. It is what makes "and no errors surfaced"
// assertable.
func (a *App) thErrors(js.Value, []js.Value) any {
	notices := a.errs.Notices()
	noticesH := errsurface.NoticesHeight(len(notices))
	buttons := map[int]any{}
	for _, r := range errsurface.Rows(notices, a.height-noticesH) {
		if x, y, w, h, ok := errsurface.ButtonRect(r, a.width); ok {
			buttons[r.Notice.ID] = map[string]any{"x": x, "y": y, "w": w, "h": h}
		}
	}
	rows := make([]any, 0, len(notices))
	for _, n := range notices {
		sev := "error"
		if n.Severity == errsurface.Info {
			sev = "info"
		}
		rows = append(rows, map[string]any{
			"source":   n.Source,
			"message":  n.Message,
			"severity": sev,
			"count":    n.Count,
			"button":   buttons[n.ID],
		})
	}
	return map[string]any{
		"notices":    rows,
		"noticesTop": a.height - noticesH,
		"noticesH":   noticesH,
	}
}

// thTextInnerBox returns the focused pane's inner reading box, the same
// textInnerBox the painter lays rendered markdown out to. Empty unless the
// pane is descended into a text tile.
func (a *App) thTextInnerBox(js.Value, []js.Value) any {
	p, r, ok := a.focusedPaneRect()
	if !ok || p.ContentID() == "" {
		return nil
	}
	x, y, w, h := textInnerBox(r)
	return map[string]any{"x": x, "y": y, "w": w, "h": h}
}

// thLocalPaneIds returns the pane ids holding per-pane state, so a spec can
// prove forgetPane tore a collapsed pane's state down rather than orphaning
// it.
func (a *App) thLocalPaneIds(js.Value, []js.Value) any {
	ids := make([]any, 0, len(a.locals))
	for id := range a.locals {
		ids = append(ids, id)
	}
	return ids
}

// thURLViews maps each pane holding a live url handle to its tile, the
// renderer's half of what main's registry holds.
func (a *App) thURLViews(js.Value, []js.Value) any {
	out := map[string]any{}
	for _, h := range a.urlSurfaces() {
		out[h.PaneID] = h.TileID
	}
	return out
}

// thShellViews maps each pane holding a live terminal to its tmux's tile.
func (a *App) thShellViews(js.Value, []js.Value) any {
	out := map[string]any{}
	for _, h := range a.shellSurfaces() {
		out[h.PaneID] = h.TileID
	}
	return out
}

// thShellVisitURL fires the focused shell's url-click path, what xterm's link
// source activate callback does, because a terminal cell cannot be hit-tested
// from the canvas. Mutates state.
func (a *App) thShellVisitURL(_ js.Value, args []js.Value) any {
	if len(args) >= 1 && args[0].Type() == js.TypeString {
		a.shellURLActivate(a.tree.Focus, args[0].String())
	}
	return nil
}

// thIdle reports that no transition, drag, fetch, write or input-asked paint is in flight. Specs poll it instead of sleeping, so they never race the zoom
// animation, the create-then-refetch, a descent waiting on a row the server
// has not made yet, or a far node's + menu whose primitives its policy has not
// settled.
func (a *App) thIdle(js.Value, []js.Value) any {
	return !a.trans.Any() &&
		!a.persist.sched.drawAsks.InputAsked() &&
		!a.writes.Any() &&
		!a.nav.LevelPending() &&
		a.dragging == nil &&
		len(a.fetch.grids.InFlight()) == 0 &&
		len(a.fetch.tiles.InFlight()) == 0 &&
		len(a.fetch.menus.InFlight()) == 0
}

// thIdleDetail names each thIdle component so a stalled wait reports which
// state is stuck instead of timing out bare.
func (a *App) thIdleDetail(js.Value, []js.Value) any {
	var grids, tiles []any
	for _, id := range a.fetch.grids.InFlight() {
		grids = append(grids, id)
	}
	for _, id := range a.fetch.tiles.InFlight() {
		tiles = append(tiles, id)
	}
	return map[string]any{
		"transition":   a.trans.Any(),
		"draw":         a.persist.sched.drawAsks.InputAsked(),
		"writes":       a.writes.Len(),
		"levelPending": a.nav.LevelPending(),
		// All three armed gesture states, not just the one thIdle gates on:
		// a spec that sees no ghost needs to know which took the press.
		"dragging":     a.dragging != nil,
		"leftResize":   a.leftResize != nil,
		"rightDrag":    a.rightDrag != nil,
		"band":         a.band != nil,
		"gridInflight": grids,
		"tileInflight": tiles,
		"menuInflight": len(a.fetch.menus.InFlight()),
	}
}

// thOrigin returns the loopback origin the window is served from, so the test
// can reach the same server's Connect-RPC endpoint (the GetGrid oracle).
func (a *App) thOrigin(js.Value, []js.Value) any {
	return js.Global().Get("location").Get("origin").String()
}

// thTransitioning reports whether a pane transition is in flight.
func (a *App) thTransitioning(js.Value, []js.Value) any {
	return a.trans.Any()
}

// thPreviewSigs returns, for the focused pane's leaf grid, a per-tile
// signature of everything the preview renderer reads, including a cached
// door's child grid rows. It reads the cache render reads, so two equal
// captures mean the preview is byte-identical.
func (a *App) thPreviewSigs(js.Value, []js.Value) any {
	p := a.tree.FocusedPane()
	if p == nil {
		return map[string]any{}
	}
	return a.gridSigs(a.gridIDForPane(p))
}

// thGridSigs is thPreviewSigs for an explicit grid id, with no gesture.
// Observing the cache through clicks is self-defeating, because a focus click
// refetches the grid it lands on and heals the divergence a spec wants to
// see.
func (a *App) thGridSigs(_ js.Value, args []js.Value) any {
	if len(args) != 1 {
		return map[string]any{}
	}
	return a.gridSigs(args[0].String())
}

func (a *App) gridSigs(gridID string) map[string]any {
	out := map[string]any{}
	if g, ok := a.c.Grid(gridID); ok {
		for id, t := range g.Tiles {
			out[id] = tileSig(t) + a.childSig(t.ChildGridId)
		}
	}
	return out
}

// thDeadLinks reports which of a grid's tiles the client draws dead, links
// broken at any hop; see client/deadlink. It is the
// one observable of the state, because the preview is canvas pixels and the
// absence of an RPC is an absence.
func (a *App) thDeadLinks(_ js.Value, args []js.Value) any {
	if len(args) != 1 {
		return []any{}
	}
	g, ok := a.c.Grid(args[0].String())
	if !ok {
		return []any{}
	}
	ids := []string{}
	for id, t := range g.Tiles {
		tile := t
		if a.deadLink(tile) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

// tileSig flattens one tile row's render-relevant fields.
func tileSig(t *gridwellv1.Tile) string {
	return fmt.Sprintf("v%d k%s @%d,%d %dx%d view%g,%g,%g text%d,%d,%d,%d,%s blob%d prev%d url%q alt%q ref%v",
		t.Version, t.Kind, t.X, t.Y, t.W, t.H,
		t.ViewCx, t.ViewCy, t.ViewZoom,
		t.TextX, t.TextY, t.TextW, t.TextH, t.TextMode,
		t.BlobId, t.PreviewBlobId, t.UrlString, t.AltText, t.Link)
}

// childSig digests a door's cached child grid, one level, sorted for
// stability. Empty when uncached or not a door.
func (a *App) childSig(childGridID string) string {
	if childGridID == "" {
		return ""
	}
	g, ok := a.c.Grid(childGridID)
	if !ok {
		return "|child:uncached"
	}
	ids := make([]string, 0, len(g.Tiles))
	for id := range g.Tiles {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var b strings.Builder
	for _, id := range ids {
		t := g.Tiles[id]
		b.WriteString("|")
		b.WriteString(id)
		b.WriteString(":")
		b.WriteString(tileSig(t))
	}
	return b.String()
}

// thPanes returns one descriptor per live pane.
func (a *App) thPanes(js.Value, []js.Value) any {
	rects := a.layoutPanes()
	out := make([]any, 0, len(rects))
	for id, r := range rects {
		p := a.tree.FindPane(id)
		if p == nil {
			continue
		}
		cx, cy, zoom := p.View.Wire()
		out = append(out, map[string]any{
			"id":      id,
			"x":       r.X,
			"y":       r.Y,
			"w":       r.W,
			"h":       r.H,
			"focused": id == a.tree.Focus,
			"gridID":  a.gridIDForPane(p),
			"anchor":  p.Anchor(),
			"path":    stringsToAny(p.Path()),
			// The tile this pane is descended into, "" when on a grid.
			"textFocus": p.ContentID(),
			"textMode":  p.TextMode,
			// What the bar's offline chip reads: the source serving this
			// grid is dark, so it is served from cache.
			"cached": a.c.SourceDark(a.gridIDForPane(p)),
			// Viewport center in grid cells plus zoom, so a spec can drop on
			// a cell it knows is on-screen whatever the stored framing.
			"cx":   cx,
			"cy":   cy,
			"zoom": zoom,
			// Doors deep: one number, because there is one place stack.
			"placeDepth": p.Depth() - 1,
			"tileIds":    a.workspaceIDs(p),
			// The grid's selection as the client's cache holds it.
			"selection": a.paneSelection(p),
		})
	}
	return out
}

// workspaceIDs returns the ids of the tiles this pane renders, the cache
// contents render.go iterates. A tile in the GetGrid oracle but absent here is
// the "created, never rendered" bug. Order is unspecified.
func (a *App) workspaceIDs(p *pane.Pane) []any {
	g, ok := a.c.Grid(a.gridIDForPane(p))
	if !ok {
		return []any{}
	}
	ids := make([]any, 0, len(g.Tiles))
	for id := range g.Tiles {
		ids = append(ids, id)
	}
	return ids
}

func (a *App) paneSelection(p *pane.Pane) []any {
	g, ok := a.c.Grid(a.gridIDForPane(p))
	if !ok {
		return []any{}
	}
	return stringsToAny(g.Meta.GetSelection())
}

// thSources returns the configured menu rows: identity, the row's own grid
// where it has one, declared grids, sourcehealth class. Empty until
// Handshake lands; the driver polls. A source names no grid of its own, so
// rootGridID is empty for one and its grids are where a spec finds a
// grid. scratchGridID is the root grid's stamp, empty until that grid is
// cached, as scratch.For reads it.
func (a *App) thSources(js.Value, []js.Value) any {
	out := make([]any, 0, len(a.sources))
	for i, pl := range a.sources {
		scratchGridID := ""
		if g, ok := a.c.Grid(pl.RootGridId); ok {
			scratchGridID = g.Meta.ScratchGridId
		}
		entries := make([]any, 0, len(pl.SourceGrids))
		for _, e := range pl.SourceGrids {
			entries = append(entries, map[string]any{
				"id":       e.Id,
				"label":    door.GridName(pl.Label, e.Label),
				"gridID":   e.GridId,
				"viewCx":   e.ViewCx,
				"viewCy":   e.ViewCy,
				"viewZoom": e.ViewZoom,
			})
		}
		out = append(out, map[string]any{
			"index":         i,
			"connection":    rpc.IsConnectionRow(pl),
			"label":         pl.Label,
			"uuid":          pl.Uuid,
			"rootGridID":    pl.RootGridId,
			"sourceGrids":   entries,
			"scratchGridID": scratchGridID,
			"infoError":     pl.InfoError,
			"status":        sourceStatusName(pl),
			"rootViewCx":    pl.RootViewCx,
			"rootViewCy":    pl.RootViewCy,
			"rootViewZoom":  pl.RootViewZoom,
		})
	}
	return out
}

// sourceStatusName is the stable string for a row's sourcehealth class,
// shared by thSources/thMenu; "" for a row sourcehealth does not classify.
func sourceStatusName(pl *gridwellv1.SourceInfo) string {
	st, classified := sourcehealth.Classify(pl)
	if !classified {
		return ""
	}
	switch st {
	case sourcehealth.Broken:
		return "broken"
	case sourcehealth.Waiting:
		return "waiting"
	}
	return "enterable"
}

// thMenu returns the + menu for the focused pane. The rects are
// the ones menuTileIndexAt hit-tests, so a click at an item's center lands
// on that swatch.
func (a *App) thMenu(js.Value, []js.Value) any {
	p, _, ok := a.focusedPaneRect()
	if !ok {
		return map[string]any{"open": false}
	}
	px, py := a.plusButtonCenter()
	l, show := a.menuLayoutAndShow(p)
	items := a.menuItems(p)
	shown := a.reorderShown(p)
	entries := make([]any, 0, len(items))
	for i, item := range items {
		tx, ty, tw, th := a.menuTileRect(p, i)
		e := map[string]any{
			"index":    i,
			"isSwatch": item.isSwatch,
			"strip":    item.inStrip(),
			"x":        tx,
			"y":        ty,
			"w":        tw,
			"h":        th,
		}
		switch {
		case item.copySwatch:
			e["copySwatch"] = true
		case item.template != nil:
			e["template"] = item.template.Id
			e["templateKind"] = item.template.Kind
			e["slot"], _ = rpc.TemplateSlot(item.template.X, item.template.Y)
			if s, ok := shown[item.template.Id]; ok {
				r := l.SlotRect(s)
				e["shownSlot"], e["x"], e["y"], e["w"], e["h"] = s, r.X, r.Y, r.W, r.H
			}
		case item.isSwatch:
			e["connection"] = rpc.IsConnectionRow(item.source)
			e["label"] = item.source.Label
			e["uuid"] = item.source.Uuid
			e["rootGridID"] = item.source.RootGridId
			e["status"] = sourceStatusName(item.source)
			// The exact selector drawMenuItem renders.
			e["glyph"] = door.RowGlyph(item.source)
		default:
			e["kind"] = primitiveName(item.primitive)
		}
		// A declared grid reports its identity, but the label stays
		// door.GridName's, the one the banner draws: a second name for
		// one door would let a spec pin the wrong one.
		if item.grid != nil {
			e["sourceGrid"] = item.grid.Id
		}
		entries = append(entries, e)
	}
	tr := l.ToggleRect()
	sr := l.StripRect()
	// The templates' grid and each of its slots, by slot, the cells
	// menu.Layout.SlotAt hit-tests.
	gr, slots := l.TemplatesRect(), []any{}
	if gr.W > 0 {
		for s := range l.TemplateRows() * rpc.TemplateCols {
			r := l.SlotRect(s)
			slots = append(slots, map[string]any{"slot": s, "x": r.X, "y": r.Y, "w": r.W, "h": r.H})
		}
	}
	return map[string]any{
		"open": a.menu.OpenOn(p.ID),
		// The strip's visible band, which an item is hit only inside.
		"strip":     map[string]any{"x": sr.X, "y": sr.Y, "w": sr.W, "h": sr.H, "scroll": a.menu.StripScroll()},
		"templates": map[string]any{"x": gr.X, "y": gr.Y, "w": gr.W, "h": gr.H, "slots": slots},
		"plusX":     px,
		"plusY":     py,
		"items":     entries,
		// The source section's chevron strip. The rect is the one
		// pointInMenuToggle hit-tests, so a click at its center works the
		// control.
		"toggle": map[string]any{
			"present":  show.Toggle,
			"chevron":  show.Chevron.String(),
			"expanded": show.Strip,
			"x":        tr.X,
			"y":        tr.Y,
			"w":        tr.W,
			"h":        tr.H,
		},
		// The hovered swatch index, -1 for none, straight off client/menu.
		"hover": a.menu.Hover(),
	}
}

// thGhost reports the drag ghost the renderer would paint and the source
// tiles it hides, the facts the tile loop reads at its hide check, every
// tile it draws, and those flying home alone.
func (a *App) thGhost(js.Value, []js.Value) any {
	carried, returning, why := []any{}, []any{}, ""
	if a.ghost != nil {
		why = a.ghost.why
		for i, n := range a.ghost.carried {
			carried = append(carried, n.Id)
			if _, back := a.ghost.Returning(i); back {
				returning = append(returning, n.Id)
			}
		}
	}
	return map[string]any{
		"active":       a.ghost != nil,
		"hiddenTileID": a.ghostHiddenTile(),
		"hidden":       stringsToAny(a.ghostHidden().IDs()),
		"hiddenPaneID": a.ghostHiddenPane(),
		"carried":      carried,
		"returning":    returning,
		"why":          why,
		"painted":      append([]any{}, a.e2e.ghostPainted...),
	}
}

// thCellCenter maps a grid cell (cx, cy) in the named pane to its screen-space
// center, so a test can target a drop on an exact cell. args: paneID, cx, cy.
func (a *App) thCellCenter(_ js.Value, args []js.Value) any {
	if len(args) < 3 {
		return nil
	}
	p := a.tree.FindPane(args[0].String())
	rects := a.layoutPanes()
	r, ok := rects[args[0].String()]
	if p == nil || !ok {
		return nil
	}
	cx, cy := args[1].Float(), args[2].Float()
	ps, ok := p.Screen(r)
	if !ok {
		return nil
	}
	sx, sy := ps.CellToScreen(cx+0.5, cy+0.5)
	return map[string]any{"x": sx, "y": sy}
}

// thTileAt is the id of the tile a press on cell (cx, cy) of the pane hits:
// the client's cache, which trails the server oracle by an echo.
func (a *App) thTileAt(_ js.Value, args []js.Value) any {
	if len(args) < 3 {
		return ""
	}
	p := a.tree.FindPane(args[0].String())
	if p == nil {
		return ""
	}
	if n := a.tileAtCell(p, int64(args[1].Int()), int64(args[2].Int())); n != nil {
		return n.Id
	}
	return ""
}

// thDrawnAt is thTileAt over what the pane draws at the cell, a row still
// pending (cache.Pend) among it, so a spec times a create to its paint.
func (a *App) thDrawnAt(_ js.Value, args []js.Value) any {
	if len(args) < 3 {
		return ""
	}
	p := a.tree.FindPane(args[0].String())
	if p == nil {
		return ""
	}
	g, ok := a.c.Grid(a.gridIDForPane(p))
	if !ok {
		return ""
	}
	for _, n := range g.Drawn() {
		if dragdrop.TileContainsCell(n.X, n.Y, n.W, n.H, int64(args[1].Int()), int64(args[2].Int())) {
			return n.Id
		}
	}
	return ""
}

func (a *App) focusedPaneRect() (*pane.Pane, pane.Rect, bool) {
	p := a.tree.FindPane(a.tree.Focus)
	if p == nil {
		return nil, pane.Rect{}, false
	}
	r, ok := a.layoutPanes()[a.tree.Focus]
	return p, r, ok
}

// primitiveName reads the primitives table, so the name a spec picks a
// swatch by cannot drift from the swatch.
func primitiveName(k primitiveKind) string {
	if pr, ok := primitiveFor(k); ok {
		return pr.name
	}
	return ""
}

// stringsToAny lifts a []string to the []any js.ValueOf needs for a JS array.
func stringsToAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// thBar exposes the one bottom bar: its rectangle, whose left and width are
// the focused pane's span because the bar rides it, and every segment's rect
// and identity. Read-only over the layout drawBottomBar renders and
// bottomBarClick hit-tests, so a spec's click at a segment center is the click
// the user would make.
func (a *App) thBar(js.Value, []js.Value) any {
	bx, top, bw, ok := a.bottomBarRect()
	if !ok {
		return map[string]any{"top": 0.0, "height": wsbar.RowH, "segments": []any{}}
	}
	chain := a.navChain()
	segs := a.bottomBarSegments(chain)
	out := make([]any, 0, len(segs))
	for _, s := range segs {
		// X is absolute so specs click hook coordinates verbatim. Index
		// addresses the full chain, which left-truncation may not all show.
		e := map[string]any{
			"x": bx + s.X, "w": s.W, "index": s.Index,
		}
		nc := chain[s.Index]
		id, _, _, tile := nc.SelectTarget()
		e["selected"] = tile && slices.Contains(a.e2e.crumbsSelected, id)
		if nc.Workspace {
			e["kind"] = "workspace"
			e["level"] = nc.WsLevel
			e["tileID"] = nc.TileID
		} else {
			e["kind"] = "chain"
			e["level"] = a.ws.Depth() // chain crumbs are the live tree's
			e["anchor"] = nc.Crumb.Anchor
			e["tileID"] = nc.Crumb.TileID
			e["text"] = nc.Crumb.Text
			// The leading close-all crumb stands for the levels, not the
			// pane's own chain.
			e["closeOnly"] = nc.CloseOnly
			if nc.Crumb.Anchor != "" {
				// The exact selector drawChainCrumb renders.
				e["glyph"] = a.sourceGlyph(nc.Crumb.Anchor)
			}
		}
		out = append(out, e)
	}
	band, button := a.barTheme()
	res := map[string]any{
		"top":      top,
		"left":     bx,
		"width":    bw,
		"height":   wsbar.RowH,
		"band":     band,
		"button":   button,
		"segments": out,
	}
	// The centered title: the rect drawBarTitle renders and a right press
	// renames on; a left press zooms anywhere past the crumbs (wsbar.RouteClick).
	if x, w, _, label, editable, muted, ok := a.barTitleGeom(); ok {
		res["title"] = map[string]any{
			"x": x, "w": w, "label": label, "editable": editable, "muted": muted,
		}
	}
	return res
}

// thRawRows returns how many visual rows the canvas painter would produce for
// the focused text descent's textarea content: the wrap-parity oracle a spec
// compares against the textarea's own scrollHeight-derived row count.
func (a *App) thRawRows(js.Value, []js.Value) any {
	p := a.tree.FocusedPane()
	if p == nil || p.ContentID() == "" || !a.overlays.textTextarea.Truthy() {
		return -1
	}
	src := a.overlays.textTextarea.Get("value").String()
	st := a.defaultMarkdownStyle()
	scale := a.textScaleFor(p)
	setFont(a.cctx, st.codePx*scale, st.monospace, false)
	m := a.cctx.Call("measureText", "M")
	w := a.textContentWidth(p)
	return len(markdown.WrapRawText(src, rawWrapCols(m, w, scale, st.pad), 0))
}

// thWorkspace exposes the workspace stack: depth, crumb names, and the
// current workspace tile's id. Read-only over the state the bar renders.
func (a *App) thWorkspace(js.Value, []js.Value) any {
	names := a.ws.Names()
	out := map[string]any{
		"depth": a.ws.Depth(),
		"names": stringsToAny(names),
	}
	if top := a.ws.Top(); top != nil {
		out["tileID"] = top.TileID
		out["readOnly"] = top.ReadOnly
	}
	return out
}

// thKeyboard answers the keyboard's owner derived from live state beside what
// the page holds, for the invariant every spec ends on: holds is whether the
// focused element is the owner's, settled whether nothing is mid-gesture.
func (a *App) thKeyboard(js.Value, []js.Value) any {
	o := a.keyboardOwner()
	active := a.doc.Get("activeElement")
	return map[string]any{
		"owner":   ownerNames[o.Kind],
		"pane":    o.Pane,
		"holds":   holdsKeyboard(a.keyboardElement(o), active),
		"active":  a.focusName(active),
		"settled": !a.gestureInFlight() && !a.trans.Any() && a.ghost == nil && !a.kb.pressing,
	}
}
