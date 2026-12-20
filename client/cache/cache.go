// Package cache holds the client's per-grid tile cache and the reconciliation
// that applies Subscribe events to it.
package cache

import (
	"bytes"
	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"maps"
	"sort"
	"sync"

	"google.golang.org/protobuf/proto"

	"github.com/josephburnett/gridwell/api/rpc"
)

// Cache stores grids and their tiles keyed by grid id, concurrency-safe. An
// event for an unknown grid is dropped; the client fetches it on descent.
type Cache struct {
	mu    sync.Mutex
	grids map[string]*Grid
	// dark is the sources whose latest health event said they are not
	// answering, keyed by that event's uuid.
	dark map[string]bool
	// untold is the sources whose latest word on it said their changes are
	// not told (EventSourceHealth.told), keyed the same way.
	untold map[string]bool
	told   bool // this client's event stream is established; see NoteStream
	// content is the one body store, keyed by tile id because blob ids are
	// not routable and editing one copy must leave a sibling alone.
	content map[string]*contentEntry
	gens    uint64
	// holds is the facts written ahead of their echo; see Hold.
	holds map[holdKey]*hold
	// writing is the content writes in flight, by tile id; see BeginWrite.
	writing map[string]*ownWrite
	// sel is each grid's selection ahead of the node's word; see Select.
	sel map[string]*selHold
	// targets is the rows read by id that no held grid holds: a link's
	// target, read for the link that shows it (PutTarget).
	targets map[string]*gridwellv1.Tile
	seq     uint64
}

// contentEntry is a body, the basis and row it derives from, and whether it
// carries unsaved edits reconciliation must not discard. base is also what a
// save claims.
type contentEntry struct {
	data  []byte
	base  rpc.ContentBasis
	row   RowBasis
	dirty bool
	// gen names data; see BodyGen.
	gen uint64
}

// RowBasis is the row a body is filed under: for a fetch, the row's blob and
// stamp taken before the read; for a save, those its response row names.
type RowBasis struct {
	blob  int64
	stamp string
	known bool
}

// rowBasis is the RowBasis row n names.
func rowBasis(n *gridwellv1.Tile) RowBasis {
	return RowBasis{blob: n.BlobId, stamp: n.ContentStamp, known: true}
}

// differs reports that row n may name other bytes than the row the body was
// filed under. An unknown basis vouches only for a row with no blob and no
// stamp.
func (b RowBasis) differs(n *gridwellv1.Tile) bool {
	return b.blobDiffers(n.BlobId) || n.ContentStamp != b.stamp
}

func (b RowBasis) blobDiffers(blob int64) bool {
	if !b.known {
		return blob != 0
	}
	return blob != b.blob
}

// behind reports that row n names bytes the entry does not hold. Version
// orders content edits, a pane layout's among them; within one version the
// blob decides. A row with no claim has no fact that
// orders its bytes: where its source names them (Tile.content_stamp) the
// stamp decides, so the echo of the entry's own save is not news; where it
// names none, told, the event saying they changed
// (TileChanged.content_changed), is the change. Dirty bytes are never behind:
// their save reconciles them.
func (e *contentEntry) behind(n *gridwellv1.Tile, told bool) bool {
	switch {
	case e.dirty || n.Version < e.base.Version:
		return false
	case n.Version > e.base.Version:
		return true
	case n.ContentStamp != "":
		return n.ContentStamp != e.base.Stamp
	case told:
		return true
	}
	return e.row.blobDiffers(n.BlobId)
}

// Grid is a cached grid plus its tiles indexed by id, and the rows drawn
// ahead of the creates that mint them, by provisional id (Pend).
type Grid struct {
	Meta    *gridwellv1.Grid
	Tiles   map[string]*gridwellv1.Tile
	Pending map[string]*gridwellv1.Tile
}

// Directory reports that the grid is a directory, told by its id
// (rpc.IsFilesID), so its rows draw in the outside-Gridwell treatment.
func (g *Grid) Directory() bool { return g != nil && rpc.IsFilesID(g.Meta.GetId()) }

// New returns an empty cache.
func New() *Cache {
	return &Cache{grids: map[string]*Grid{}, content: map[string]*contentEntry{},
		dark: map[string]bool{}, untold: map[string]bool{}, holds: map[holdKey]*hold{}, writing: map[string]*ownWrite{},
		sel: map[string]*selHold{}, targets: map[string]*gridwellv1.Tile{}}
}

// AskContent is the basis a content read is filed under, taken before the
// read is sent and handed back to PutFetchedContent.
func (c *Cache) AskContent(tileID string) RowBasis {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n := c.rowLocked(tileID); n != nil {
		return rowBasis(n)
	}
	return RowBasis{}
}

// PutFetchedContent stores a body read from the server under the basis it was
// read at and the row it was asked against. It never replaces a dirty entry
// or regresses the version (that manufactures a 409). A reply whose row moved
// blob or stamp mid-flight is not stored; only the row is compared, because a
// basis the read disagrees with would ask forever.
func (c *Cache) PutFetchedContent(tileID string, data []byte, base rpc.ContentBasis, asked RowBasis) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.content[tileID]; ok && (e.dirty || base.Version < e.base.Version) {
		return
	}
	if n := c.rowLocked(tileID); n != nil && asked.differs(n) {
		return
	}
	c.content[tileID] = &contentEntry{data: copyBytes(data), base: base, row: asked, gen: c.nextGenLocked()}
}

func (c *Cache) nextGenLocked() uint64 {
	c.gens++
	return c.gens
}

// BodyGen is the generation of the bytes cached for a tile, 0 when none are:
// what every picture or wrap of the body is keyed by, so it moves whenever the
// bytes do, an unsaved edit included. A row's version cannot serve: a source
// row's never moves, and an edit moves no one's.
func (c *Cache) BodyGen(tileID string) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.content[tileID]; ok {
		return e.gen
	}
	return 0
}

// PutEditedContent stores an optimistic, not-yet-saved edit, keeping the
// entry's base. With no prior entry the base is zero, so the save fails the
// version or stamp check and reconciles visibly rather than overwriting.
func (c *Cache) PutEditedContent(tileID string, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.content[tileID]
	if e == nil {
		e = &contentEntry{}
		c.content[tileID] = e
	}
	e.data = copyBytes(data)
	e.dirty = true
	e.gen = c.nextGenLocked()
}

// PutSavedContent stores the body a content write confirmed, filed under the
// response row. When newer edits landed mid-flight only the basis advances:
// the cache entry is the one owner of unsaved typing.
func (c *Cache) PutSavedContent(row *gridwellv1.Tile, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	base, filed := rpc.BasisOf(row), rowBasis(row)
	e, ok := c.content[row.Id]
	if ok && e.dirty && !bytes.Equal(e.data, data) {
		e.base, e.row = base, filed
		return
	}
	gen := c.nextGenLocked()
	if ok && bytes.Equal(e.data, data) {
		gen = e.gen
	}
	c.content[row.Id] = &contentEntry{data: copyBytes(data), base: base, row: filed, gen: gen}
}

// SaveBasis returns the basis a content write must claim. Only fetches and
// save responses advance it, never a foreign writer's event, so a save on
// unrefreshed bytes is rejected rather than overwriting.
func (c *Cache) SaveBasis(tileID string) (rpc.ContentBasis, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.content[tileID]
	if !ok {
		return rpc.ContentBasis{}, false
	}
	return e.base, true
}

// DirtyContent returns a copy of the tile's body when it carries an unsaved
// edit.
func (c *Cache) DirtyContent(tileID string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.content[tileID]
	if !ok || !e.dirty {
		return nil, false
	}
	return copyBytes(e.data), true
}

// DirtyTileIDs returns the ids of every tile with an unsaved edit.
func (c *Cache) DirtyTileIDs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for id, e := range c.content {
		if e.dirty {
			out = append(out, id)
		}
	}
	return out
}

func copyBytes(b []byte) []byte {
	cp := make([]byte, len(b))
	copy(cp, b)
	return cp
}

// DropTileContent forgets a tile's cached body so the next read refetches it.
func (c *Cache) DropTileContent(tileID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.content, tileID)
}

// TileContent returns the cached body by reference; treat it as read-only.
func (c *Cache) TileContent(tileID string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.content[tileID]
	if !ok {
		return nil, false
	}
	return e.data, true
}

// Held is what this client can show of a tile's content.
type Held int

const (
	// HeldBytes: the bytes are held, empty or not.
	HeldBytes Held = iota
	// HeldLoading: not held, and the source serving them answers, so the
	// read brings them.
	HeldLoading
	// HeldDark: not held, and the source serving them is dark or disabled,
	// so nothing will bring them until it answers; the dark mark is drawn.
	HeldDark
	// HeldDead: not held, and the link that names them is dead, which the
	// dead look says alone.
	HeldDead
)

// HeldOf is the one verdict over held, the source being dark (SourceDark)
// and the link being dead (deadlink.DeadTile).
func HeldOf(held, dark, dead bool) Held {
	switch {
	case held:
		return HeldBytes
	case dead:
		return HeldDead
	case dark:
		return HeldDark
	}
	return HeldLoading
}

// Editable reports whether the raw editor is offered over the body. Never
// over the dark mark: what it would hold is not the body, and its save would
// write over bytes it never read once the source answers.
func (h Held) Editable() bool { return h != HeldDark }

// Body is HeldOf for the body cached under contentID.
func (c *Cache) Body(contentID string, dead bool) Held {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, held := c.content[contentID]
	return HeldOf(held, c.darkLocked(contentID), dead)
}

// PutGrid replaces a grid's metadata and tile set after a fresh GetGrid,
// aging and sweeping bodies exactly as events would.
func (c *Cache) PutGrid(g *gridwellv1.Grid, tiles []*gridwellv1.Tile) {
	c.mu.Lock()
	defer c.mu.Unlock()
	gr := &Grid{Meta: g, Tiles: map[string]*gridwellv1.Tile{}}
	var away []*gridwellv1.Tile
	for _, n := range tiles {
		if n = c.admitLocked(n, byRead); n == nil {
			continue
		} else if n.GridId != g.Id {
			away = append(away, n)
			continue
		}
		c.ageContentLocked(n, false)
		c.evictElsewhereLocked(n.Id, g.Id)
		gr.Tiles[n.Id] = n
	}
	c.keepHeldLocked(gr)
	if was, ok := c.grids[g.Id]; ok {
		gr.Pending = was.Pending
		for id := range was.Tiles {
			if _, kept := gr.Tiles[id]; !kept {
				c.dropCleanLocked(id)
			}
		}
	}
	c.grids[g.Id] = gr
	c.selectLocked(g.Id, g.GetSelection())
	for _, n := range away {
		c.storeLocked(n, false)
	}
}

// evictElsewhereLocked gives a row one home: the grid that last answered for
// it. A move leaves the old grid's copy behind until that grid is read
// again, and a version cannot order the two, because a move claims none.
// Callers hold c.mu.
func (c *Cache) evictElsewhereLocked(tileID, home string) {
	delete(c.targets, tileID)
	for id, g := range c.grids {
		if id != home {
			delete(g.Tiles, tileID)
		}
	}
}

// dropCleanLocked sweeps the body of a tile that left a grid, but a dirty one:
// a move leaves before it lands, and the flush sweep surfaces an orphan.
func (c *Cache) dropCleanLocked(tileID string) {
	if e, ok := c.content[tileID]; ok && !e.dirty {
		delete(c.content, tileID)
	}
}

// ageContentLocked drops a clean body row n has moved past, or that an event
// told has changed (see contentEntry.behind), whether or not its grid is
// cached. A tile with a write in flight is aged when the write ends. Callers
// hold c.mu.
func (c *Cache) ageContentLocked(n *gridwellv1.Tile, told bool) {
	if w, ok := c.writing[n.Id]; ok {
		w.told, w.last = w.told || told, n
		return
	}
	if e, ok := c.content[n.Id]; ok && e.behind(n, told) {
		delete(c.content, n.Id)
	}
}

// ownWrite counts one tile's content writes in flight, and keeps the last row
// and whether an event said the content changed meanwhile.
type ownWrite struct {
	n    int
	told bool
	last *gridwellv1.Tile
}

// BeginWrite marks a content write to a tile in flight until end, which is
// idempotent. Its echo can overtake its response, and until the response files
// the bytes no row can tell the echo from a foreign change, so no row ages the
// body meanwhile; the last end ages it against the row the cache then holds.
// A caller files the response's bytes before it calls end.
func (c *Cache) BeginWrite(tileID string) (end func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	w := c.writing[tileID]
	if w == nil {
		w = &ownWrite{}
		c.writing[tileID] = w
	}
	w.n++
	var once sync.Once
	return func() { once.Do(func() { c.endWrite(tileID, w) }) }
}

// Writing reports a content write to the tile in flight: its response files
// the bytes a read would ask for.
func (c *Cache) Writing(tileID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.writing[tileID]
	return ok
}

func (c *Cache) endWrite(tileID string, w *ownWrite) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if w.n--; w.n > 0 {
		return
	}
	delete(c.writing, tileID)
	n := c.rowLocked(tileID)
	if n == nil {
		n = w.last
	}
	if n != nil {
		c.ageContentLocked(n, w.told)
	}
}

// rowLocked is the cached row for a tile id; evictElsewhereLocked keeps it
// in one grid. Callers hold c.mu.
func (c *Cache) rowLocked(tileID string) *gridwellv1.Tile {
	for _, g := range c.grids {
		if n, ok := g.Tiles[tileID]; ok {
			return n
		}
	}
	return c.targets[tileID]
}

// Held is what the cache holds, for a page's stats record: its grids and
// their rows, and its bodies and their bytes.
func (c *Cache) Held() (grids, tiles, bodies, bodyBytes int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, g := range c.grids {
		grids, tiles = grids+1, tiles+len(g.Tiles)
	}
	tiles += len(c.targets)
	for _, e := range c.content {
		bodies, bodyBytes = bodies+1, bodyBytes+len(e.data)
	}
	return grids, tiles, bodies, bodyBytes
}

// Grid returns a snapshot: the map is a copy, the rows are the cached rows.
// A caller changing one copies it and hands it back through Apply or
// UpdateTile, so the version interlock still decides.
func (c *Cache) Grid(id string) (*Grid, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	g, ok := c.grids[id]
	if !ok {
		return nil, false
	}
	out := &Grid{Meta: g.Meta, Tiles: make(map[string]*gridwellv1.Tile, len(g.Tiles))}
	maps.Copy(out.Tiles, g.Tiles)
	if len(g.Pending) > 0 {
		out.Pending = maps.Clone(g.Pending)
	}
	return out, true
}

// EverySource names no source and so names them all. Subscribe has no cursor,
// so a stream gap says nothing about whose events it swallowed.
const EverySource = ""

// ServedBy reports whether a cached id is served through source, the
// namespace chain a health event names; rpc.ChainedThrough owns the rule.
func ServedBy(id, source string) bool {
	return source == EverySource || rpc.ChainedThrough(id, source)
}

// Reaches reports whether the namespace ns is source itself or lies behind
// it.
func Reaches(ns, source string) bool {
	return source == EverySource || ns == source || rpc.ChainedThrough(ns, source)
}

// NoteHealth folds one health event in and reports whether the source was dark
// before it. The empty uuid names no source and is dropped rather than read as
// EverySource, which would call every grid in the client a cache.
func (c *Cache) NoteHealth(uuid string, healthy bool) (wasDark bool) {
	if uuid == EverySource {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	wasDark = c.dark[uuid]
	if healthy {
		delete(c.dark, uuid)
		return wasDark
	}
	c.dark[uuid] = true
	return wasDark
}

// NoteTold folds in whether a health event's source tells its changes
// (EventSourceHealth.told); an event that does not say changes nothing.
func (c *Cache) NoteTold(h *gridwellv1.EventSourceHealth) {
	uuid := h.GetUuid()
	if uuid == EverySource || h.Told == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if h.GetTold() {
		delete(c.untold, uuid)
		return
	}
	c.untold[uuid] = true
}

// SourceDark reports that the source serving gridID, or any id, is not
// answering, so this grid is served from cache, not answered live. Derived,
// never stored.
func (c *Cache) SourceDark(gridID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.darkLocked(gridID)
}

func (c *Cache) darkLocked(gridID string) bool {
	return servedByAny(gridID, c.dark)
}

func servedByAny(gridID string, sources map[string]bool) bool {
	for src := range sources {
		if ServedBy(gridID, src) {
			return true
		}
	}
	return false
}

// NoteStream folds in whether this client's event stream is established, from
// its header (retry.Events.Opened) until it ends: only then is a change told.
func (c *Cache) NoteStream(open bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.told = open
}

// Current is every held grid whose source is answering and whose changes are
// told, so none while this client's stream is down. The event stream keeps
// those true, so a reader asking for one again asks what it was told.
func (c *Cache) Current() map[string]bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]bool, len(c.grids))
	for id := range c.grids {
		if c.told && !c.darkLocked(id) && !servedByAny(id, c.untold) {
			out[id] = true
		}
	}
	return out
}

// ResyncSet is every cached grid served through source, sorted: one owner for
// both directions of a health transition.
func (c *Cache) ResyncSet(source string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.grids))
	for id := range c.grids {
		if ServedBy(id, source) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// Resync is the catch-up of a gap in what source told: the grids to read
// again (ResyncSet), whose answers age each held row's body as events would
// (PutGrid). A clean body served through source whose row no held grid
// holds, a link target's, no answer can age, so once its source answers it is
// dropped and its next read asks, and so is a target row; while the source is
// dark each stays, the last answer it gave.
func (c *Cache) Resync(source string) []string {
	c.mu.Lock()
	for id := range c.targets {
		if ServedBy(id, source) && !c.darkLocked(id) {
			delete(c.targets, id)
		}
	}
	for id := range c.content {
		if ServedBy(id, source) && !c.darkLocked(id) && c.rowLocked(id) == nil {
			c.dropCleanLocked(id)
		}
	}
	c.mu.Unlock()
	return c.ResyncSet(source)
}

// KnownGridIDs returns the set of grid ids the cache currently holds.
func (c *Cache) KnownGridIDs() []string { return c.ResyncSet(EverySource) }

// putTileLocked is the one way into a grid's tile map. A row strictly older
// than the cached one is refused; a same-version row applies, because framing
// never bumps version. told is ageContentLocked's. Callers hold c.mu.
func (c *Cache) putTileLocked(g *Grid, n *gridwellv1.Tile, told bool) bool {
	cur, exists := g.Tiles[n.Id]
	if exists && n.Version < cur.Version {
		return false
	}
	c.ageContentLocked(n, told)
	c.evictElsewhereLocked(n.Id, g.Meta.GetId())
	g.Tiles[n.Id] = n
	return true
}

// UpdateTile folds one row read outside the Subscribe stream into the named
// grid. It never inserts, so a response routed through a leaf link cannot
// plant a foreign tile. A write's response goes through PutWriteResponse.
func (c *Cache) UpdateTile(gridID string, t *gridwellv1.Tile) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.cachedRowLocked(gridID, t); ok {
		c.storeLocked(c.admitLocked(t, byRead), false)
	}
}

// cachedRowLocked is the grid holding t's row, or false after aging t's body,
// so a row this cache does not hold is never inserted. Callers hold c.mu.
func (c *Cache) cachedRowLocked(gridID string, t *gridwellv1.Tile) (*Grid, bool) {
	if g, ok := c.grids[gridID]; ok {
		if _, ok := g.Tiles[t.Id]; ok {
			return g, true
		}
	}
	c.ageContentLocked(t, false)
	return nil, false
}

// Wrote names what one write set, which is all its response may contribute:
// the rest of the response row is a snapshot an echo may already have
// overtaken at the same version, since framing claims none, and folding it
// in would put back a scroll the user has moved away from.
type Wrote int

const (
	// WroteBody is a content write's bytes: the blob or the source's stamp,
	// and the name a text tile derives from its first line.
	WroteBody Wrote = iota + 1
	// WroteAddress is a url's address.
	WroteAddress
	// WroteName is a typed name.
	WroteName
	// WroteFrozen is the standing freeze, a framing write: no version.
	WroteFrozen
	// WrotePlacement is a tile's grid and footprint, layout: no version.
	WrotePlacement
	// WroteZoom is the content zoom, framing: no version.
	WroteZoom
)

func (w Wrote) claimsVersion() bool { return w < WroteFrozen }

// same says a and b agree on the fact w names, for the facts a hold carries.
func (w Wrote) same(a, b *gridwellv1.Tile) bool {
	switch w {
	case WrotePlacement:
		return PlacementOf(a) == PlacementOf(b)
	case WroteName:
		return a.GetAltText() == b.GetAltText() && a.GetNamed() == b.GetNamed()
	}
	return a.GetContentZoom() == b.GetContentZoom()
}

func (w Wrote) copy(dst, src *gridwellv1.Tile) {
	switch w {
	case WroteBody:
		dst.BlobId, dst.AltText, dst.ContentStamp = src.BlobId, src.AltText, src.ContentStamp
	case WroteAddress:
		dst.UrlString = src.UrlString
	case WroteName:
		dst.AltText, dst.Named = src.AltText, src.Named
	case WroteFrozen:
		dst.UrlFrozen = src.UrlFrozen
	case WrotePlacement:
		PlacementOf(src).set(dst)
	case WroteZoom:
		dst.ContentZoom = src.ContentZoom
	}
}

// PutWriteResponse folds the row a write answered with into the named grid,
// taking only what w names and, for a content write, the version it claimed.
// A content response older than the cached row says nothing new. Like
// UpdateTile it never inserts.
func (c *Cache) PutWriteResponse(gridID string, resp *gridwellv1.Tile, w Wrote) {
	c.mu.Lock()
	defer c.mu.Unlock()
	g, ok := c.cachedRowLocked(gridID, resp)
	if !ok {
		return
	}
	cur := g.Tiles[resp.Id]
	n := proto.CloneOf(cur)
	if w.claimsVersion() {
		if resp.Version < cur.Version {
			return
		}
		n.Version = resp.Version
	}
	w.copy(n, resp)
	if n = c.admitLocked(n, byRead); n == nil {
		return
	} else if n.GridId != g.Meta.GetId() {
		c.storeLocked(n, false)
		return
	}
	c.putTileLocked(g, n, false)
}

// storeLocked puts n in its grid through putTileLocked, or, for a grid this
// cache does not hold, only ages and evicts; a nil n, a row admitLocked
// holds out, stores nothing. told is putTileLocked's. Callers hold c.mu.
func (c *Cache) storeLocked(n *gridwellv1.Tile, told bool) bool {
	if n == nil {
		return false
	}
	g, ok := c.grids[n.GridId]
	if !ok {
		c.ageContentLocked(n, told)
		cur, target := c.targets[n.Id]
		c.evictElsewhereLocked(n.Id, n.GridId)
		if !target {
			return false
		}
		if n.Version < cur.Version {
			n = cur
		}
		c.targets[n.Id] = n
		return n != cur
	}
	return c.putTileLocked(g, n, told)
}

// PatchTile folds an optimistic local change to one row in, ending no hold,
// and reports whether it landed. edit sees a copy.
func (c *Cache) PatchTile(t *gridwellv1.Tile, edit func(*gridwellv1.Tile)) bool {
	if t == nil {
		return false
	}
	patched := proto.CloneOf(t)
	edit(patched)
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.storeLocked(c.admitLocked(patched, byPatch), false)
}

// Apply consumes a Subscribe event, returning whether visible state changed.
// It never auto-fetches an unknown grid; that is the renderer's policy.
func (c *Cache) Apply(ev *gridwellv1.Event) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch p := ev.Payload.(type) {
	case *gridwellv1.Event_TileChanged:
		n := p.TileChanged.GetTile()
		if n == nil {
			return false
		}
		// A body a link shows is held by its target's id on no held grid,
		// so the body this ages is a change no grid shows.
		_, held := c.content[n.Id]
		stored := c.storeLocked(c.admitLocked(n, byStream), p.TileChanged.GetContentChanged())
		_, kept := c.content[n.Id]
		return stored || held && !kept
	case *gridwellv1.Event_TileRemoved:
		r := p.TileRemoved
		if r == nil {
			return false
		}
		g, ok := c.grids[r.GridId]
		if !ok {
			return false
		}
		// The held placement put it here after this removal.
		if h, ok := c.holds[holdKey{r.TileId, WrotePlacement}]; ok && h.row.GridId == r.GridId {
			return false
		}
		// A delete's own echo: what the stream says of the row from here on
		// is newer.
		if h, ok := c.holds[holdKey{r.TileId, wroteGone}]; ok && h.row.GridId == r.GridId {
			delete(c.holds, holdKey{r.TileId, wroteGone})
		}
		_, present := g.Tiles[r.TileId]
		c.dropCleanLocked(r.TileId)
		delete(g.Tiles, r.TileId)
		return present
	case *gridwellv1.Event_GridChanged:
		return p.GridChanged != nil
	case *gridwellv1.Event_SelectionChanged:
		return c.selectLocked(p.SelectionChanged.GetGridId(), p.SelectionChanged.GetTileIds())
	}
	return false
}
