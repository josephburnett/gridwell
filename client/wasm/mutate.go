//go:build js && wasm

package main

import (
	"context"
	"errors"
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"

	"connectrpc.com/connect"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/client/cache"
	"github.com/josephburnett/gridwell/client/clientsync"
	"github.com/josephburnett/gridwell/client/errsurface"
	"github.com/josephburnett/gridwell/client/inflight"
	"github.com/josephburnett/gridwell/client/outbox"
	"github.com/josephburnett/gridwell/client/textedit"
	"github.com/josephburnett/gridwell/client/traceevent"
)

// Mutation dispatch. do and post carry no version claim; postWriteContent is
// the one write that claims one, because content bytes are what version
// means. Local state is dropped only on a server verdict, never on a
// transport failure. A landed write reads nothing back: the event it caused
// (TileChanged, TileRemoved, or GridChanged where a listing changed)
// reconciles every open view, this one included.

// tileCall is the closure shape a tile-producing mutation takes, so the
// dispatcher does not need to know the request type.
type tileCall func(ctx context.Context) (*gridwellv1.Tile, error)

// write is one non-content mutation. Policy lives in `do`; `then` and `undo`
// are the caller's.
type write struct {
	// label names the op in the notice row and the outbox key.
	label string
	// gid is the grid whose cache reconciles on a server verdict.
	gid string
	// id keys the outbox entry: a tile id, or a grid id for a root framing
	// write. Empty parks nothing, allowed only when the failure notice is the
	// reconcile.
	id string
	// optimistic marks a caller that patched the cache before the RPC, so a
	// verdict rolls it back.
	optimistic bool
	call       func(ctx context.Context) error
	// then runs after a successful call.
	then func()
	// done runs once the write has finished, landed, failed or parked,
	// whatever then or undo did.
	done func()
	// undo is the visible reconcile for a failure, such as a drag ghost
	// snapping back. It is the alternative to parking, so `undo` and `id` are
	// never both set.
	undo func()
	// source and failText name the domain notice for a failure the user must
	// see in its own words. Empty means the generic rpc: notice alone.
	source, failText string
	// beacon is this write's sendBeacon form, consulted only during
	// beforeunload. A write with none is fired and hoped for, never waited
	// on.
	beacon func() (path string, body []byte, contentType string)
	// chain is the outbox.SaveQueue key a content write rides through post,
	// its retry included. Empty runs it on its own goroutine.
	chain string
	// afterHolds joins the chain only once every outbox.SaveQueue.Hold on it
	// is released.
	afterHolds bool
}

// surfaceReadError is a failed read's one way onto the notice row: only what
// clientsync.ReadSurfaces says is told.
func (a *App) surfaceReadError(label string, err error) {
	if clientsync.ReadSurfaces(clientsync.Of(err)) {
		a.surfaceRPCError(label, err)
	}
}

// surfaceRPCError puts a failed RPC on the notice row; a read's goes through
// surfaceReadError. clientsync's tables never route a conflict here.
func (a *App) surfaceRPCError(label string, err error) {
	if err == nil {
		return
	}
	a.reportErr(errsurface.Error, "rpc:"+label, label+" failed: "+rpcErrText(err))
}

// rpcErrText strips the Connect wire prefix down to readable failure text.
func rpcErrText(err error) string {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce.Message()
	}
	return err.Error()
}

// do runs one non-content mutation and blocks; `post` is the goroutine form.
// Both count the write in flight before they hand it on, so a spec's idle
// wait covers every gesture's write and not only the ones whose call site
// did not forget to.
func (a *App) do(w write) error {
	a.writes.Start()
	return a.dispatch(w)
}

// dispatch is the counted body: park the write in the outbox, react per
// clientsync's table, surface what failed, run then/undo. Bounded, so a
// request the network swallows cannot leave a write parked with no verdict.
func (a *App) dispatch(w write) error {
	defer a.writes.Done()
	if w.done != nil {
		defer w.done()
	}
	if a.unloading {
		return a.doOnUnload(w)
	}
	var err error
	// Once the gesture is over this closure holds the only copy of the
	// payload.
	var retry func()
	if w.id != "" {
		retry = func() { a.post(w) }
	}
	key := outbox.Key{Op: w.label, ID: w.id}
	o := a.persist.out.Send(key, retry, func() clientsync.Outcome {
		ctx, cancel := inflight.Bounded()
		defer cancel()
		err = w.call(ctx)
		return clientsync.Of(err)
	})
	// Read from the outbox rather than re-derived from the outcome: what is
	// still owed is its fact.
	if w.id != "" && a.persist.out.Has(key) {
		a.emit(traceevent.OutboxPark(w.label, w.id))
	}

	r := clientsync.React(o)
	if w.optimistic {
		r = clientsync.ReactOptimistic(o)
	}
	n := clientsync.NoticesFor(r, o, w.source != "")
	a.reconcileGrid(w.gid, w.label, r, n)
	if n.Generic {
		a.surfaceRPCError(w.label, err)
	}
	switch n.Own {
	case clientsync.OwnRetry:
		a.reportErr(errsurface.Info, w.source, w.failText+": server unreachable — will retry")
	case clientsync.OwnFailed:
		a.reportErr(errsurface.Error, w.source, w.failText+": "+rpcErrText(err))
	}
	if err != nil {
		if w.undo != nil {
			a.emit(traceevent.OutboxRollback(w.label, w.id, w.gid, o))
			w.undo()
		}
		return err
	}
	if w.then != nil {
		w.then()
	}
	return nil
}

// post runs the write in a goroutine, or on its chain, except during
// beforeunload, where a goroutine would never be scheduled before the page
// dies. The count rises before the goroutine, so the gesture's own turn
// cannot read as idle.
func (a *App) post(w write) {
	a.writes.Start()
	if a.unloading {
		a.dispatch(w)
		return
	}
	if w.chain != "" {
		task := func() bool { return a.dispatch(w) == nil }
		if w.afterHolds {
			a.persist.contentSaves.EnqueueAfterHolds(w.chain, task)
		} else {
			a.persist.contentSaves.Enqueue(w.chain, task)
		}
		return
	}
	go a.dispatch(w)
}

// postInOrder runs the writes one after another, each sent after the last
// has its verdict, whatever that was. Every one is counted at once, so the
// gesture never reads as idle between them.
func (a *App) postInOrder(ws []write) {
	for range ws {
		a.writes.Start()
	}
	run := func() {
		for _, w := range ws {
			a.dispatch(w)
		}
	}
	if a.unloading {
		run()
		return
	}
	go run()
}

// doOnUnload is `do` during beforeunload. The reply can never arrive and the
// outbox dies with the page, so the beacon form is what survives. A write
// without one is fired and never waited on: blocking the unload handler turns
// a quit into a hang.
func (a *App) doOnUnload(w write) error {
	if w.beacon != nil {
		if path, body, ct := w.beacon(); body != nil && a.sendBeacon(path, body, ct) {
			if w.then != nil {
				w.then()
			}
			return nil
		}
	}
	go func() {
		ctx, cancel := inflight.Bounded()
		defer cancel()
		w.call(ctx)
	}()
	return nil
}

// postTileMutate is the adapter for the plain single-grid tile mutations: no
// claim and no parked value. drawn is the row the gesture draws ahead of the
// answer (pendWrite), nil for none.
func (a *App) postTileMutate(label string, gid string, drawn *gridwellv1.Tile, call tileCall, onSuccess func(*gridwellv1.Tile)) {
	a.post(a.pendWrite(label, gid, drawn, call, onSuccess, nil))
}

// pendWrite is the write of a row the node mints. drawn is shown from now
// (cache.Pend) as a move is (placementWrite): the answer files the node's row
// in its place, and a failure takes it away, runs undo and redraws, the
// dispatcher telling why.
func (a *App) pendWrite(label, gid string, drawn *gridwellv1.Tile, call tileCall, onSuccess func(*gridwellv1.Tile), undo func()) write {
	pl := a.c.Pend(drawn)
	var tile *gridwellv1.Tile
	w := write{
		label: label, gid: gid, optimistic: pl != nil,
		call: func(ctx context.Context) error {
			var err error
			tile, err = call(ctx)
			return err
		},
		then: func() {
			pl.Landed(tile)
			if onSuccess == nil || tile == nil {
				return
			}
			// The continuation shows the row, and an event for a grid this
			// client holds nothing of lands nowhere: an ephemeral visit's
			// scratch grid is read once, before the descent needs it.
			if _, held := a.c.Grid(tile.GridId); !held {
				a.fetchGrid(tile.GridId)
			}
			onSuccess(tile)
		},
	}
	if pl != nil || undo != nil {
		w.undo = func() {
			pl.Failed()
			if undo != nil {
				undo()
			}
			a.scheduleDraw(traceevent.WhyDrag)
		}
	}
	return w
}

// jsonBeacon wraps a *Beacon builder as a dispatcher beacon. Every beacon the
// client sends is JSON, so no caller names the content type.
func jsonBeacon(build func() (string, []byte)) func() (string, []byte, string) {
	return func() (string, []byte, string) {
		path, body := build()
		return path, body, rpc.BeaconJSONType
	}
}

// postFramingPersist dispatches a settle-persister framing write. Its id is
// the door tile's id, or the root grid's id when the framing lives on a grid
// row. beacon is nil only for content zoom, which has no *Beacon builder.
// chain is the write's save chain: a content tile's row id, so an ephemeral
// visit's retire follows it (see deleteEphemeralTile), or empty.
func (a *App) postFramingPersist(w write) {
	a.see(func(e *e2e) { e.persistPosts[w.label]++ })
	w.optimistic = true
	a.post(w)
}

// recordContent and syncContentOutbox read dirtiness from the cache and hand
// client/outbox the retry thunk. Every path that can change dirtiness calls
// recordContent, so none knows which outcome happened.
func (a *App) recordContent(cid string) {
	_, dirty := a.c.DirtyContent(cid)
	a.persist.out.RecordContent(cid, dirty, a.flushContent(cid))
}

func (a *App) syncContentOutbox() {
	a.persist.out.SyncContent(a.c.DirtyTileIDs(), a.flushContent)
}

// flushContent is one tile's retry thunk. The outbox holds order and retry,
// never a copy of the user's words.
func (a *App) flushContent(cid string) func() {
	return func() { a.flushTileContent(cid) }
}

// putEditedContent is the one way in for an optimistic local edit. Splitting
// the store from the outbox record would give an edit typed during an outage
// its own retry rule.
func (a *App) putEditedContent(cid string, data []byte) {
	a.c.PutEditedContent(cid, data)
	a.recordContent(cid)
}

// postWriteContent fires the one claimed write and on success replaces the
// cached body. Its outbox bookkeeping is recordContent's: the entry's
// dirtiness is whether the write is still owed. Bounded, doubly so because
// saves for one document run on a serial queue.
func (a *App) postWriteContent(gid, tileID string, claim rpc.ContentBasis, newContent []byte) (*gridwellv1.Tile, bool) {
	ctx, cancel := inflight.Bounded()
	defer cancel()
	defer a.c.BeginWrite(tileID)()
	tile, err := a.cl.WriteContent(ctx, tileID, claim, newContent)
	if err != nil {
		o := clientsync.Of(err)
		r := clientsync.ReactSave(o)
		if r.Log {
			a.surfaceRPCError("WriteContent", err)
		}
		if r.DropLocal {
			// The server refused these bytes, and a grid refetch alone
			// never evicts content, so the rejected edit would linger
			// looking saved.
			a.c.DropTileContent(tileID)
			a.reconcileGrid(gid, "WriteContent", r, clientsync.NoticesFor(r, o, false))
			a.refreshFileOverlay()
			a.scheduleDraw(traceevent.WhyContent)
		} else {
			// The server never spoke, so the entry stays dirty and the
			// flush sweep re-posts it. It is the only copy of the user's
			// unsaved words.
			a.emit(traceevent.OutboxPark(outbox.OpContent, tileID))
			a.reportErr(errsurface.Info, "textsave",
				"unsaved changes kept — server unreachable, will retry")
		}
		a.recordContent(tileID)
		return nil, false
	}
	// Advance the save basis now, not on the event echo, because pipelined
	// saves claim it at send time. The tile is cached under the response
	// row's own grid, so a save through a leaf link cannot plant a foreign
	// row in the wrong grid map.
	a.c.PutWriteResponse(tile.GridId, tile, cache.WroteBody)
	a.c.PutSavedContent(tile, newContent)
	a.recordContent(tile.Id)
	return tile, true
}

// enqueueTextSave posts a content write through the document's serial queue,
// named by textedit.SaveQueueKey.
func (a *App) enqueueTextSave(gid, tileID, cid string, size int) {
	a.emit(traceevent.TextSave(tileID, cid, size))
	a.persist.contentSaves.Enqueue(textedit.SaveQueueKey(tileID, cid), func() bool {
		return a.saveQueuedContent(gid, cid)
	})
}

// saveQueuedContent posts what a queued text save owes when its turn comes,
// which is textedit.SaveNow's. Every text write on a chain reaches it, so no
// path can spell the bytes or the claim differently.
func (a *App) saveQueuedContent(gid, cid string) bool {
	data, claim, send := textedit.SaveNow(a.c, cid)
	if !send {
		return true
	}
	_, ok := a.postWriteContent(gid, cid, claim, data)
	return ok
}
