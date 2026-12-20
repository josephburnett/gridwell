//go:build js && wasm

package main

import (
	"context"
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"slices"
	"sync"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/cache"
	"github.com/josephburnett/gridwell/client/contentrow"
	"github.com/josephburnett/gridwell/client/contentzoom"
	"github.com/josephburnett/gridwell/client/nav"
	"github.com/josephburnett/gridwell/client/pane"
	"github.com/josephburnett/gridwell/client/shellconn"
	"github.com/josephburnett/gridwell/client/sight"
	"github.com/josephburnett/gridwell/client/traceevent"
	"github.com/josephburnett/gridwell/client/urlview"
)

// urlView is the renderer-side handle for one live URL tile, a native
// WebContentsView hosted by the Electron main process.
type urlView struct {
	tileID string
	paneID string
	// descentID is the row the pane is descended into: the link row for a
	// url link, not tileID.
	descentID string
	// anchor and path are captured at go-live for the freeze.
	anchor string
	path   []string
	// owns is urlview.Owns for the row: whether its title and trail are the
	// node's to write. page is a served page, which has no address to write.
	owns, page bool
	// navDirty marks a page that navigated since place. The unload beacon
	// reads it, because the teardown's IPC reply never arrives then.
	navDirty bool
	// lastTitle is for the unload beacon, which cannot wait for the bridge.
	lastTitle string
	// gen is main's view behind this handle, minted at place and kept by a
	// move; see urlview.GoneEnds.
	gen urlview.Gen
	// reloadOwed is a page its source changed (urlview.PageMoved), loaded
	// again once the view is on screen.
	reloadOwed bool
	// fresh is when its preview is written while another screen needs it,
	// shared by the copy a move makes, so a capture in flight ends on it.
	fresh *pane.Fresh
}

var (
	urlLog = taggedLog("[" + traceevent.SrcURL + "]")
	// The state changes carry their own record; see taggedLog.
	urlConsole = consoleLog("[" + traceevent.SrcURL + "]")
)

func contentViewBounds(r pane.Rect) viewBounds {
	x, y, w, h := paneContentBox(r)
	return viewBounds{X: x, Y: y, W: w, H: h}
}

// webAddress resolves the address a url tile opens at (urlview.Address),
// read off its content row: "" while a link's target is not read, or dead. A
// served page's content API address is never persisted, because the desktop
// origin is an ephemeral port.
func (a *App) webAddress(t *gridwellv1.Tile) string {
	row, s := a.askContentRow(t)
	if s != contentrow.Ready || !rpc.WebContent(row) {
		return ""
	}
	return urlview.Address(row, rpc.PageURL(a.origin, a.contentToken, row.Id))
}

// openURLStream goes live on row t; what that does to the row is
// shellconn.DecideGoLive's.
func (a *App) openURLStream(p *pane.Pane, t *gridwellv1.Tile) {
	if !rpc.WebContent(t) {
		return
	}
	plan, ok := shellconn.DecideGoLive(a.caps.LiveURL, t.UrlFrozen, rpc.LeafLink(t))
	if !ok {
		urlLog("live URL unavailable on this host (no Electron bridge); tile stays frozen")
		return
	}
	if plan.Unfreeze {
		a.postFrozen(t, false, nil)
	}
	if plan.FollowLink {
		// The target's grid is likely never loaded, so read its row first.
		a.runGesture(nav.Gesture{Kind: nav.GestureFollowLink, PaneID: p.ID, Door: t})
		return
	}
	a.placeURLView(p.ID, t)
}

// placeURLView puts the content-owning row t live in pane paneID; engage
// decides whether to keep, move or place the view.
func (a *App) placeURLView(paneID string, t *gridwellv1.Tile) {
	p := a.tree.FindPane(paneID)
	if p == nil || !a.engage(a.urlSurface(), p, t.Id, t.Id) {
		return
	}
	v := &urlView{tileID: t.Id, owns: a.ownsURLRow(t), page: rpc.PageContent(t), gen: a.urlGens.Next(), fresh: &pane.Fresh{}}
	v.placeIn(p)
	a.local(p.ID).urlView = v
	if !v.page {
		a.seedURLAddress(t)
	}
	addr := a.webAddress(t)
	a.emit(traceevent.URLOpen(p.ID, t.Id, addr))
	urlConsole("place pane=%s tile=%s url=%s", p.ID, t.Id, addr)
	a.bridgePlace(p.ID, t.Id, v.gen, addr, contentViewBounds(a.paneRect(p.ID)), contentzoom.Of(t.GetContentZoom()),
		t.UrlHistory, pane.ParkSurface(a.canvasGesture(), p.ID),
		func() { a.dropURLView(p.ID, v) })
	a.draw(traceevent.WhyLive)
}

// placeIn is the handle's place, as shellStreamConn.placeIn is a terminal's.
func (v *urlView) placeIn(p *pane.Pane) {
	v.paneID, v.descentID = p.ID, p.ContentID()
	v.anchor, v.path = p.Anchor(), slices.Clone(p.Path())
}

// ownsURLRow is urlview.Owns for row t.
func (a *App) ownsURLRow(t *gridwellv1.Tile) bool {
	accepts, known := a.gridAcceptsTiles(t.GridId)
	return urlview.Owns(rpc.PageContent(t), accepts, known)
}

// seedURLAddress files row t's address as its content entry, the basis a
// landed address is compared against, unless one is already held.
func (a *App) seedURLAddress(t *gridwellv1.Tile) {
	if _, ok := a.c.TileContent(t.Id); ok {
		return
	}
	a.c.PutFetchedContent(t.Id, []byte(t.UrlString), rpc.BasisOf(t), a.c.AskContent(t.Id))
}

// noteLandedAddress makes the address v's page landed on (urlview.Landed)
// where the view is now, and its row's pending content when
// urlview.WriteAddress says so, for the content flush to post.
func (a *App) noteLandedAddress(v *urlView, landed string) {
	stored, ok := a.c.TileContent(v.tileID)
	if !ok && !v.page {
		// The entry aged out under a newer row; that row is the basis.
		if t := a.cachedTileByID(v.tileID); t != nil {
			a.seedURLAddress(t)
			stored = []byte(t.UrlString)
		}
	}
	site, ok := urlview.Landed(rpc.PageURL(a.origin, a.contentToken, v.tileID), landed)
	if !ok {
		return
	}
	if urlview.WriteAddress(v.page, site, string(stored)) {
		a.putEditedContent(v.tileID, []byte(site))
	}
}

// moveURLView hands the view fromID holds to pane to, page and all: no close,
// no freeze and no reload.
func (a *App) moveURLView(fromID string, to *pane.Pane) {
	from, ok := a.localIf(fromID)
	if !ok || from.urlView == nil {
		return
	}
	old := from.urlView
	from.urlView = nil
	moved := *old
	v := &moved
	v.placeIn(to)
	a.local(to.ID).urlView = v
	a.emit(traceevent.URLMove(fromID, to.ID, v.tileID))
	urlConsole("move pane=%s→%s tile=%s", fromID, to.ID, v.tileID)
	// A pane not laid out keeps the view's own bounds and stays parked.
	var b *viewBounds
	if r, ok := a.layoutPanes()[to.ID]; ok {
		cb := contentViewBounds(r)
		b = &cb
	}
	hidden := b == nil || pane.ParkSurface(a.canvasGesture(), to.ID)
	a.bridgeMove(fromID, to.ID, b, hidden,
		func() { a.dropURLView(to.ID, v) })
	a.draw(traceevent.WhyLive)
}

// dropURLView takes down a handle main has no view behind, so the pane shows
// the tile's frozen preview rather than looking live over a blank.
// Identity-checked, since a later place may own the pane.
func (a *App) dropURLView(paneID string, v *urlView) {
	pl, ok := a.localIf(paneID)
	if !ok || pl.urlView != v {
		return
	}
	pl.urlView = nil
	a.draw(traceevent.WhyLive)
}

// closeURLStream tears the live view down and, when freeze is true, persists
// the landed address and the capture urlview.Writeback shapes; why is the
// capture's (traceevent.Capture*).
func (a *App) closeURLStream(paneID string, freeze bool, why string) {
	pl, ok := a.localIf(paneID)
	if !ok || pl.urlView == nil {
		return
	}
	v := pl.urlView
	pl.urlView = nil
	a.emit(traceevent.URLClose(paneID, v.tileID, freeze))
	urlConsole("close pane=%s tile=%s", paneID, v.tileID)
	// The row's delete, when the close ends an ephemeral visit, follows the
	// writes the capture posts (see deleteEphemeralTile).
	a.keepURLState(v, true, freeze, why)
}

// snapshotURLView writes the page v shows as its row's, the view kept live:
// a copy of the row waits for those writes (postCopy).
func (a *App) snapshotURLView(v *urlView) { a.keepURLState(v, false, true, traceevent.CaptureCopy) }

// keepURLState asks main for the page v shows, tearing the view down when
// remove holds, and writes what it tells on the row's chain, holding the
// chain until those writes are on it: when keep is true, the landed address
// as content and the frame, title and trail as captures (urlview.Writeback);
// the frame is shown either way. The capture is recorded under why.
func (a *App) keepURLState(v *urlView, remove, keep bool, why string) {
	release := a.persist.contentSaves.Hold(v.tileID)
	start := nowMs()
	a.bridgeCapture(v.paneID, remove, func(jpeg []byte, url, title, history string) {
		defer release()
		a.emit(a.totals.Capture(v.paneID, v.tileID, why, nowMs()-start, len(jpeg), keep))
		a.writeURLState(v, keep, jpeg, url, title, history)
	})
}

func (a *App) writeURLState(v *urlView, keep bool, jpeg []byte, url, title, history string) {
	tileID := v.tileID
	if keep {
		a.noteLandedAddress(v, url)
		a.flushTileContent(tileID)
	}
	if c, ok := urlview.Writeback(keep, v.owns,
		urlview.Capture{JPEG: jpeg, Title: title, History: history}); ok {
		gid := a.gridIDForPathFrom(v.anchor, v.path)
		// No claim and no version bump, so a racing foreign writer cannot
		// refuse it.
		req := &gridwellv1.SetTileRequest{TileId: tileID,
			Tile: &gridwellv1.Tile{Kind: rpc.KindURL,
				AltText: c.Title, UrlHistory: c.History},
			Preview: c.JPEG}
		a.post(write{
			label: "SetURLState", gid: gid, id: tileID, chain: tileID,
			source: "urlfreeze", failText: "page preview save failed",
			call: func(ctx context.Context) error {
				_, err := a.cl.SetTile(ctx, req)
				if err != nil {
					urlLog("SetURLState tile=%s err=%v", tileID, err)
				}
				return err
			},
			beacon: jsonBeacon(func() (string, []byte) { return rpc.SetTileBeacon(req) }),
		})
	}
	if len(jpeg) > 0 {
		// The freeze-frame cache keys by ContentID: a link and its target
		// share one preview.
		previewKey := tileID
		if ct := a.cachedTileByID(tileID); ct != nil {
			previewKey = rpc.ContentID(ct)
		}
		a.views.urlPreview.PutWildcard(previewKey, jpeg, func() { a.scheduleDraw(traceevent.WhyMirror) })
	}
	a.draw(traceevent.WhyLive)
}

// freezeURLPaneByIntent runs the circle menu's "Freeze Page". The intent lands
// on the descended row, the one DecideAutoLive reads.
func (a *App) freezeURLPaneByIntent(paneID string) {
	p := a.tree.FindPane(paneID)
	pl, ok := a.localIf(paneID)
	if p == nil || !ok || pl.urlView == nil || p.ContentID() == "" {
		return
	}
	tile, ok := a.descendedTile(p)
	if !ok || !rpc.WebContent(tile) {
		return
	}
	a.postFrozen(tile, true, func() {
		a.closeURLStream(paneID, true, traceevent.CaptureFreeze)
		a.draw(traceevent.WhyLive)
	})
}

// postFrozen is the one dispatcher for the standing freeze intent, keying one
// outbox entry so the last gesture wins. It claims the freeze of row, the one
// the gesture decided from, so one that moved under it is refused and
// re-read. after runs once, after the first attempt, because the teardown
// must happen exactly once.
func (a *App) postFrozen(row *gridwellv1.Tile, frozen bool, after func()) {
	var tile *gridwellv1.Tile
	var once sync.Once
	tileID, claim := row.Id, row.UrlFrozen
	a.post(write{
		label: "SetFrozen", gid: a.gridIDOfTile(tileID), id: tileID, chain: tileID,
		// Its own source, because the teardown's capture reports under
		// "urlfreeze" on the same gesture and tile.
		source: "frozen", failText: "freeze state save failed",
		call: func(ctx context.Context) error {
			var err error
			tile, err = a.cl.SetFrozen(ctx, tileID, frozen, claim)
			return err
		},
		then: func() {
			if tile != nil {
				a.c.PutWriteResponse(tile.GridId, tile, cache.WroteFrozen)
			}
		},
		done: func() {
			if after != nil {
				once.Do(after)
			}
		},
	})
}

// syncURLViews tracks every live view to its pane's content box each draw,
// parking the ones this draw's gesture is in the way of.
func (a *App) syncURLViews() {
	rects := a.layoutPanes()
	g := a.canvasGesture()
	for paneID, pl := range a.locals {
		v := pl.urlView
		if v == nil {
			continue
		}
		r, ok := rects[paneID]
		p := a.tree.FindPane(paneID)
		var contentID string
		if p != nil {
			contentID = p.ContentID()
		}
		switch pane.SurfaceOf(ok, contentID, v.descentID) {
		case pane.SurfacePark:
			// A stacked level parked behind a workspace tile stays alive.
			a.bridgeSetHidden(paneID, true)
			continue
		case pane.SurfaceOrphan:
			// The pane moved on without this view's teardown; hiding it would
			// keep a Chromium page alive for a descent that ended.
			a.closeURLStream(paneID, true, traceevent.CaptureOrphaned)
			continue
		}
		if v.reloadOwed {
			v.reloadOwed = false
			a.reloadURLView(paneID, v)
		}
		b, parked := contentViewBounds(r), pane.ParkSurface(g, paneID)
		a.bridgeSetBounds(paneID, b)
		a.bridgeSetHidden(paneID, parked)
		a.sight.Live(paneID, sight.Live{Kind: sight.LivePage, Rect: sight.Rect(b), Parked: parked})
	}
}

// owePageReload marks every live view of tileID owed a reload; syncURLViews
// runs it for the ones on screen.
func (a *App) owePageReload(tileID string) {
	owed := false
	for _, pl := range a.locals {
		if v := pl.urlView; v != nil && v.tileID == tileID {
			v.reloadOwed, owed = true, true
		}
	}
	if owed {
		a.draw(traceevent.WhyLive)
	}
}

// reloadURLView loads v's page again at the address the descent opened.
func (a *App) reloadURLView(paneID string, v *urlView) {
	t := a.cachedTileByID(v.tileID)
	if t == nil {
		return
	}
	addr := a.webAddress(t)
	a.emit(traceevent.URLReload(paneID, v.tileID))
	urlConsole("reload pane=%s tile=%s url=%s", paneID, v.tileID, addr)
	a.bridgeReload(paneID, addr)
}

// canvasGesture mirrors this draw's gesture and overlay state for
// pane.ParkSurface and pane.CanvasOwnsPointer.
func (a *App) canvasGesture() pane.CanvasGesture {
	g := pane.CanvasGesture{
		Ghost:      a.ghost != nil,
		PaneResize: a.leftResize != nil,
		MenuOpen:   a.menu.IsOpen(),
		// The take-over popup is a modal too, so no live view covers it.
		ModalOpen: a.overlays.urlModalOpen || a.hold.Asked(),
	}
	if d := a.dragging; d != nil {
		g.DragPane = d.originPaneID
	}
	if rd := a.rightDrag; rd != nil {
		switch rd.kind {
		case rightDragSwap, rightDragSplit:
			g.PaneGesture = true
		case rightDragTileResize:
			g.TileResize = true
		case rightDragTileCenter:
			// The copy drag it becomes is a.dragging; until the ghost, it has
			// grabbed a handle in one pane.
			g.DragPane = rd.originPaneID
		}
	}
	return g
}

// isURLDescent branches input between Gridwell's gestures and native URL
// interaction, ephemeral visits included.
func (a *App) isURLDescent(p *pane.Pane) bool {
	return a.descentKind(p) == rpc.DescentURL
}
