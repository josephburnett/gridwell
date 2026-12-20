//go:build js && wasm

package main

import (
	"context"
	"encoding/json"
	"slices"
	"syscall/js"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/cadence"
	"github.com/josephburnett/gridwell/client/debounce"
	"github.com/josephburnett/gridwell/client/inflight"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/client/sight"
	"github.com/josephburnett/gridwell/client/traceevent"
	"github.com/josephburnett/gridwell/client/urlview"
)

// freshState is what the node last told this screen another screen needs
// (gridwellv1.Needed) and what main was last told of it.
type freshState struct {
	needed  []string
	urls    []string // the url panes main watches; see bridgeSetNeeded
	urlSent bool
	// due paces each live tile's next write, by tile id.
	due map[string]*debounce.Debounce
}

// onNeeded takes the node's word of which live tiles another screen needs.
func (a *App) onNeeded(n *gridwellv1.Needed) {
	a.fresh.needed = slices.Clone(n.GetTileIds())
	a.syncFresh()
}

// syncFresh runs every draw, as syncMirrors does, and on every word from the
// node: each live surface hears whether it is needed, main watches the
// needed pages before any is captured, so no change after a capture goes
// unseen, and each does what pane.Fresh says.
func (a *App) syncFresh() {
	var urls []string
	for paneID, pl := range a.locals {
		if v := pl.urlView; v != nil {
			needed := slices.Contains(a.fresh.needed, v.tileID)
			if needed {
				urls = append(urls, paneID)
			}
			v.fresh.Need(needed)
		}
		if conn := pl.shellConn; conn != nil && !conn.closed {
			conn.fresh.Need(slices.Contains(a.fresh.needed, conn.tileID))
		}
	}
	slices.Sort(urls)
	if !a.fresh.urlSent || !slices.Equal(urls, a.fresh.urls) {
		a.fresh.urls, a.fresh.urlSent = urls, true
		a.bridgeSetNeeded(urls)
	}
	for _, pl := range a.locals {
		if v := pl.urlView; v != nil {
			a.freshenURL(v)
		}
		if conn := pl.shellConn; conn != nil && !conn.closed {
			a.freshenShell(conn)
		}
	}
}

// freshDue arms tile's next look at its surface for at.
func (a *App) freshDue(tile string, at float64) {
	if a.fresh.due == nil {
		a.fresh.due = map[string]*debounce.Debounce{}
	}
	d := a.fresh.due[tile]
	if d == nil {
		d = debounce.New(setTimeoutMs, nowMs, cadence.PreviewNeededMode, a.syncFresh)
		a.fresh.due[tile] = d
	}
	d.Arm(int(at-nowMs()) + 1)
}

func (a *App) freshenURL(v *urlView) {
	capture, at := v.fresh.Due(nowMs(), cadence.PreviewNeededMs)
	switch {
	case capture:
		a.captureFreshURL(v, traceevent.CaptureNeeded, nil)
	case at > 0:
		a.freshDue(v.tileID, at)
	}
}

func (a *App) freshenShell(conn *shellStreamConn) {
	capture, at := conn.fresh.Due(nowMs(), cadence.PreviewNeededMs)
	switch {
	case capture:
		a.captureFreshShell(conn, traceevent.CaptureNeeded, nil)
	case at > 0:
		a.freshDue(conn.tileID, at)
	}
}

// captureFreshURL writes the page v shows as its row's preview, its title
// and trail with it, the view kept live and its address untouched, which
// the live view writes as it lands (urlview.WriteAddress). landed hears
// whether the node took it.
func (a *App) captureFreshURL(v *urlView, why string, landed func(ok bool)) {
	v.fresh.Took(nowMs())
	start := nowMs()
	a.bridgeFresh(v.paneID, func(jpeg []byte, title, history string) {
		a.emit(a.totals.Capture(v.paneID, v.tileID, why, nowMs()-start, len(jpeg), true))
		c, ok := urlview.Writeback(true, v.owns, urlview.Capture{JPEG: jpeg, Title: title, History: history})
		if !ok || len(c.JPEG) == 0 {
			// A page still loading gives none: it is still owed.
			v.fresh.Change()
			a.freshEnded(v.fresh, landed, false)
			return
		}
		a.views.urlPreview.PutWildcard(v.tileID, jpeg, func() { a.scheduleDraw(traceevent.WhyMirror) })
		tileID := v.tileID
		req := &gridwellv1.SetTileRequest{TileId: tileID,
			Tile:    &gridwellv1.Tile{Kind: rpc.KindURL, AltText: c.Title, UrlHistory: c.History},
			Preview: c.JPEG}
		var took bool
		a.post(write{
			label: "SetURLState", gid: a.gridIDForPathFrom(v.anchor, v.path), id: tileID, chain: tileID,
			source: "urlfreeze", failText: "page preview save failed",
			call: func(ctx context.Context) error {
				_, err := a.cl.SetTile(ctx, req)
				return err
			},
			then: func() { took = true },
			done: func() { a.freshEnded(v.fresh, landed, took) },
		})
	})
}

// captureFreshShell writes the terminal conn shows as its row's preview: the
// frame encoded since its last render, so the mirror and this share one.
func (a *App) captureFreshShell(conn *shellStreamConn, why string, landed func(ok bool)) {
	conn.fresh.Took(nowMs())
	start := nowMs()
	jpeg := a.snapshotShell(conn)
	a.emit(a.totals.Capture(conn.paneID, conn.tileID, why, nowMs()-start, len(jpeg), true))
	if jpeg == nil {
		conn.fresh.Change()
		a.freshEnded(&conn.fresh, landed, false)
		return
	}
	a.views.urlPreview.PutWildcard(conn.tileID, jpeg, func() { a.scheduleDraw(traceevent.WhyMirror) })
	var took bool
	a.postShellPreview(conn.tileID, conn.anchor, slices.Clone(conn.path), jpeg,
		func() { took = true }, func() { a.freshEnded(&conn.fresh, landed, took) })
}

// freshEnded closes a capture's write: a change during it is looked at now.
func (a *App) freshEnded(f *pane.Fresh, landed func(ok bool), ok bool) {
	f.Done()
	if landed != nil {
		landed(ok)
	}
	a.syncFresh()
}

// onCaptureCommand answers an agent's read of a tile this screen holds live
// (sight.Capture): one capture, written and then answered, whatever the need
// and the floor, or CaptureUnchanged when the stored preview is what it shows.
func (a *App) onCaptureCommand(c *gridwellv1.Command) {
	var args sight.CaptureArgs
	_ = json.Unmarshal([]byte(c.GetArgs()), &args)
	reply := func(verdict string) { go a.answerVerdict(c, verdict) }
	landed := func(ok bool) {
		if ok {
			reply("ok")
		} else {
			reply("the capture was not written")
		}
	}
	for _, pl := range a.locals {
		switch v, conn := pl.urlView, pl.shellConn; {
		case v != nil && v.tileID == args.Tile:
			if !v.fresh.Changed() {
				reply(sight.CaptureUnchanged)
				return
			}
			a.captureFreshURL(v, traceevent.CaptureAsked, landed)
			return
		case conn != nil && !conn.closed && conn.tileID == args.Tile:
			if !conn.fresh.Changed() {
				reply(sight.CaptureUnchanged)
				return
			}
			a.captureFreshShell(conn, traceevent.CaptureAsked, landed)
			return
		}
	}
	reply("this screen does not hold " + args.Tile + " live")
}

// answerVerdict answers a command with its verdict alone, no sight.
func (a *App) answerVerdict(c *gridwellv1.Command, verdict string) {
	a.emit(traceevent.Command(c.GetId(), c.GetKind(), verdict))
	ctx, cancel := inflight.Bounded()
	defer cancel()
	if err := a.cl.Answer(ctx, c.GetId(), verdict, nil); err != nil {
		a.emit(traceevent.Command(c.GetId(), c.GetKind(), "unheard: "+rpcErrText(err)))
	}
}

// bridgeFresh asks main for the page on paneID as snapshotWebview does, for
// a capture another screen needs; got runs once, with nothing when main has
// no view.
func (a *App) bridgeFresh(paneID string, got func(jpeg []byte, title, history string)) {
	onOK := func(res js.Value) {
		jpeg, _ := decodeBase64(res.Get("jpegBase64"))
		got(jpeg, jsString(res.Get("title")), jsString(res.Get("history")))
	}
	onFail := func() { got(nil, "", "") }
	if !a.bridgeVerb("freshWebview", map[string]any{"paneId": paneID}, onOK, onFail) {
		onFail()
	}
}

// bridgeSetNeeded names the url panes main watches for a change.
func (a *App) bridgeSetNeeded(paneIDs []string) {
	ids := make([]any, len(paneIDs))
	for i, id := range paneIDs {
		ids[i] = id
	}
	a.bridgeVerb("setNeeded", map[string]any{"paneIds": js.ValueOf(ids)}, nil, nil)
}
