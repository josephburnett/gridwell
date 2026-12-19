// Package sourcecache is the node's one cache of what a connection last
// answered: a read-through layer over ~/.gridwell/cache.db in front of the
// transport, holding marshaled protos keyed by id. A grid read serves first
// and refreshes behind (GetGrid); every other read falls back to the
// cached answer only when the far node went unheard (gwerr.IsUnheard), so
// anything it answered, "gone" or Unavailable, is never masked.
package sourcecache

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strconv"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/gwerr"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/internal/dbformat"
	"github.com/josephburnett/gridwell/internal/eventhub"
	"github.com/josephburnett/gridwell/internal/namespace"
	"github.com/josephburnett/gridwell/internal/trace"
	_ "modernc.org/sqlite"
)

// cacheApplicationID stamps a source-cache file as ours, so a foreign SQLite
// file at the cache path is refused rather than overwritten. The bytes are
// frozen: re-stamping would refuse every existing cache.db for nothing.
const cacheApplicationID int64 = 0x67776d63

// cacheSchemaVersion is the current cache generation. The file is disposable,
// but versioning still refuses newer files and migrates older ones.
const cacheSchemaVersion = 3

// cacheMigrations is the chain EnsureVersion runs over an older file.
var cacheMigrations = []dbformat.Migration{
	// v2: a far node spells the door kind and glyph 'door'. A cached answer
	// holds the old spelling, so every cached answer goes and the cache
	// rewarms from the next read.
	{To: 2, Run: emptyCache},
	// v3: the same for the workspace kind, which a far node spells
	// 'workspace'.
	{To: 3, Run: emptyCache},
}

// emptyCache deletes every cached answer, keeping the tables.
func emptyCache(ctx context.Context, tx *sql.Tx) error {
	for _, table := range []string{"sourcelists", "grids", "tiles", "content", "contentstamps", "previews", "previewkeys", "servecontent"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table); err != nil {
			return fmt.Errorf("empty %s: %w", table, err)
		}
	}
	return nil
}

const schemaDDL = `
DROP TABLE IF EXISTS info;
DROP TABLE IF EXISTS pluginlists;
CREATE TABLE IF NOT EXISTS sourcelists (
    ns    TEXT PRIMARY KEY,
    proto BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS grids (
    id         TEXT PRIMARY KEY,
    proto      BLOB NOT NULL,
    fetched_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS tiles (
    id         TEXT PRIMARY KEY,
    grid_id    TEXT NOT NULL,
    proto      BLOB NOT NULL,
    fetched_at INTEGER NOT NULL
);
DROP INDEX IF EXISTS idx_mountcache_tiles_grid;
CREATE INDEX IF NOT EXISTS idx_sourcecache_tiles_grid ON tiles(grid_id);
CREATE TABLE IF NOT EXISTS content (
    tile_id    TEXT PRIMARY KEY,
    media_type TEXT NOT NULL,
    version    INTEGER NOT NULL,
    data       BLOB NOT NULL,
    fetched_at INTEGER NOT NULL
);
-- A cached body's source stamp (ContentChunk.content_stamp), beside
-- its row in content. Additive, like servecontent.
CREATE TABLE IF NOT EXISTS contentstamps (
    tile_id TEXT PRIMARY KEY,
    stamp   TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS previews (
    tile_id    TEXT PRIMARY KEY,
    jpeg       BLOB NOT NULL,
    fetched_at INTEGER NOT NULL
);
-- The key (Tile.preview_blob_id) a cached preview was asked under, beside
-- its row in previews. Additive, like contentstamps.
CREATE TABLE IF NOT EXISTS previewkeys (
    tile_id TEXT PRIMARY KEY,
    blob_id INTEGER NOT NULL
);
-- The /content/ API's bounded body cache. Added without a version bump:
-- schemaDDL runs at every Open and the table is additive, which is the
-- liberty the disposable, non-frozen format buys.
CREATE TABLE IF NOT EXISTS servecontent (
    tile_id    TEXT NOT NULL,
    subpath    TEXT NOT NULL,
    status     INTEGER NOT NULL,
    media_type TEXT NOT NULL,
    data       BLOB NOT NULL,
    fetched_at INTEGER NOT NULL,
    PRIMARY KEY (tile_id, subpath)
);
`

// freshWindow is how long a cached grid answers without a revalidation. It
// also keeps refresh from feeding on itself: the client's refetch lands inside
// the window of the revalidation that caused it.
const freshWindow = 30 * time.Second

// Options is the per-seam policy over the one engine: how eagerly it warms.
type Options struct {
	// Prefetch warms what nobody has opened yet (prefetch.go); off by default.
	Prefetch bool
	// FreshWindow overrides freshWindow. Zero takes the default.
	FreshWindow time.Duration
}

// window is this layer's serve-first horizon.
func (c *Layer) window() time.Duration {
	if c.opts.FreshWindow > 0 {
		return c.opts.FreshWindow
	}
	return freshWindow
}

// Layer is the cache in front of one namespace. Every method not overridden
// here passes through the embedded Namespace untouched.
type Layer struct {
	namespace.Namespace
	db   *sql.DB
	opts Options
	pf   prefetcher

	// revalidations in flight, one per grid id, on pf.ctx so Close cancels
	// them; revalWG lets Close wait, so nothing writes into a closed DB.
	revalMu       sync.Mutex
	revalInflight map[string]bool
	revalWG       sync.WaitGroup

	// hub fans this layer's own stream out, fed by revalidations that changed
	// or evicted a grid and by cache-store health transitions.
	hub *eventhub.Hub[*pb.Event]

	// cacheDown records that stores are failing, so the transition, not
	// every failure, surfaces as this namespace's health.
	healthMu  sync.Mutex
	cacheDown bool

	// dark is reachability per connection segment ("" for unchained ids).
	// setDark is the one writer.
	darkMu sync.Mutex
	dark   map[string]bool

	// streams is how many subscriptions this layer folds events from, and
	// untold the sources whose last health said their changes are not told
	// (EventSourceHealth.told); see told.
	toldMu  sync.Mutex
	streams int
	untold  map[string]bool

	order foldOrder
}

// sourceOfNS names the source a namespace chain belongs to. A namespace is
// the chain, so a single segment names the connection rather than nothing.
func sourceOfNS(ns string) string { return cmp.Or(rpc.UUIDOf(ns), ns) }

// setDark is the one writer of c.dark, for a failed call and the source's own
// health alike; reason says why it is dark, and announce is whether the client
// must be told. The transition back to light is the prefetch walk's second
// trigger.
func (c *Layer) setDark(source string, dark bool, reason string, announce bool, grid func() string) {
	c.darkMu.Lock()
	changed := c.dark[source] != dark
	c.dark[source] = dark
	c.darkMu.Unlock()
	if !changed {
		return
	}
	msg := "source light"
	if dark {
		msg = "source dark"
	} else {
		reason = ""
	}
	trace.Emit("sourcecache", "dark", msg, map[string]string{
		"source": source, "dark": strconv.FormatBool(dark), "reason": reason})
	if !dark {
		c.kickPrefetch(source)
	}
	if !announce || grid == nil {
		return
	}
	if id := grid(); id != "" {
		c.emitGridChanged(id)
	}
}

func (c *Layer) isDark(source string) bool {
	c.darkMu.Lock()
	defer c.darkMu.Unlock()
	return c.dark[source]
}

// noteReach records one pass-through outcome as this layer's reachability of
// the source the call named. Any error the far node answered is an answer, so
// only an unheard call is darkness, and an abandoned call is nothing. It
// announces, because nobody else watched the call.
func (c *Layer) noteReach(ctx context.Context, err error, source string, grid func() string) {
	if gwerr.IsAbandoned(ctx, err) {
		return
	}
	dark := err != nil && gwerr.IsUnheard(err)
	reason := ""
	if dark {
		reason = err.Error()
	}
	c.setDark(source, dark, reason, true, grid)
}

// noteReachGrid and noteReachTile are noteReach for the two shapes of call.
// The tile's grid is looked up only on the transition, hence the closure.
func (c *Layer) noteReachGrid(ctx context.Context, err error, gridID string) {
	c.noteReach(ctx, err, rpc.UUIDOf(gridID), func() string { return gridID })
}

func (c *Layer) noteReachTile(ctx context.Context, err error, tileID string) {
	c.noteReach(ctx, err, rpc.UUIDOf(tileID), func() string {
		var gridID string
		if qerr := c.db.QueryRowContext(ctx, `SELECT grid_id FROM tiles WHERE id = ?`, tileID).Scan(&gridID); qerr != nil {
			return "" // nothing cached names this tile: no grid to re-read
		}
		return gridID
	})
}

// The cache is a namespace in front of a namespace.
var _ namespace.Namespace = (*Layer)(nil)

// Store is the one cache file, shared by every layer over it. SQLite is
// single-writer per file, so a handle per namespace would only put each
// layer's write behind another handle's busy timeout.
type Store struct {
	db *sql.DB
	// down is why this store has no file at all, empty when it has one.
	down   string
	mu     sync.Mutex
	closed bool
	layers []*Layer
}

// Unavailable is the store for a node whose cache file could not be opened: it
// passes through and reports the missing cache as the namespace's health,
// since a degradation that only logged would look healthy for hours.
func Unavailable(detail string) *Store { return &Store{down: detail} }

// Open opens (or creates) the node's cache DB at dbPath.
func Open(dbPath string) (*Store, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("sourcecache open %s: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000;`); err != nil {
		db.Close()
		return nil, fmt.Errorf("sourcecache pragmas: %w", err)
	}
	if _, err := db.Exec(schemaDDL); err != nil {
		db.Close()
		return nil, fmt.Errorf("sourcecache schema: %w", err)
	}
	if err := dbformat.EnsureVersion(context.Background(), db, cacheApplicationID, cacheSchemaVersion, cacheMigrations); err != nil {
		db.Close()
		return nil, fmt.Errorf("sourcecache %s: %w", dbPath, err)
	}
	return &Store{db: db}, nil
}

// Front puts the cache in front of one namespace under the given policy: a
// Layer over an open file, and the pass-through below over a store with none.
// The store owns what it returns and shuts it down before the file goes away.
func (s *Store) Front(far namespace.Namespace, opts Options) namespace.Namespace {
	if s.down != "" {
		return &missing{Namespace: far, detail: s.down}
	}
	return s.front(far, opts)
}

// missing is the front over a store with no file. Every call passes through;
// the stream tells the health once per subscriber, right after the far node's
// header, because a cache that never opened has no transition to announce and
// an event ahead of the header would establish a stream not yet listening.
type missing struct {
	namespace.Namespace
	detail string
}

func (m *missing) Subscribe(ctx context.Context, in *pb.SubscribeRequest, send func(*pb.Event) error) error {
	told := false
	return m.Namespace.Subscribe(ctx, in, func(ev *pb.Event) error {
		if !told {
			told = true
			if ev == nil {
				if err := send(nil); err != nil {
					return err
				}
			}
			if err := send(rpc.HealthEvent("", false, m.detail)); err != nil {
				return err
			}
			if ev == nil {
				return nil
			}
		}
		return send(ev)
	})
}

func (s *Store) front(far namespace.Namespace, opts Options) *Layer {
	c := &Layer{Namespace: far, db: s.db, opts: opts,
		revalInflight: map[string]bool{}, hub: eventhub.New(rpc.EventKey), dark: map[string]bool{}}
	c.pf.running = map[string]bool{}
	c.pf.ctx, c.pf.cancel = context.WithCancel(context.Background())
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed { // opened after the store closed: this layer never warms
		c.stopWalks()
		return c
	}
	s.layers = append(s.layers, c)
	return c
}

// Close stops every layer's walk and closes the file. Idempotent.
func (s *Store) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	layers := s.layers
	s.layers = nil
	s.mu.Unlock()
	for _, c := range layers {
		c.stopWalks()    // the walk is out before its DB goes away
		c.revalWG.Wait() // and so is every in-flight revalidation
	}
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

// logErr is the log line for a cache-side failure. A broken cache never fails
// a live request, but under serve-first it is the read path, so failing to
// cache is user-visible degradation; noteCache surfaces it.
func logErr(op string, err error) {
	if err != nil {
		log.Printf("gridwell: sourcecache %s: %v (answers are not being cached)", op, err)
	}
}

// noteCache records one cache-write outcome and surfaces the transitions as
// this namespace's health, never once per failure. A server log is not where
// the user looks.
func (c *Layer) noteCache(op string, err error) {
	logErr(op, err)
	c.healthMu.Lock()
	transition := (err != nil) != c.cacheDown
	c.cacheDown = err != nil
	c.healthMu.Unlock()
	if !transition {
		return
	}
	if err != nil {
		c.emitHealth(false, "the cache cannot store answers ("+op+": "+err.Error()+"); every read now pays the source's full latency")
		return
	}
	c.emitHealth(true, "")
}

// emitHealth announces a health transition to the synthetic stream's
// subscribers.
func (c *Layer) emitHealth(healthy bool, detail string) {
	c.hub.Publish(rpc.HealthEvent("", healthy, detail))
}

func now() int64 { return time.Now().Unix() }

// Handshake forwards the routed source list and caches it per namespace. A
// door answered with no framing keeps the cached one (keepFraming).
func (c *Layer) Handshake(ctx context.Context, in *pb.HandshakeRequest) (*pb.HandshakeResponse, error) {
	r := c.order.begin()
	defer r.end()
	resp, err := c.Namespace.Handshake(ctx, in)
	c.noteReach(ctx, err, sourceOfNS(in.GetNamespace()), nil)
	if err == nil {
		r.install(doorGrids(resp), func() {
			if old, ok := c.loadSourceList(ctx, in.GetNamespace()); ok {
				keepFraming(resp, old)
			}
			if b, merr := proto.Marshal(resp); merr == nil {
				_, werr := c.db.ExecContext(ctx, `INSERT INTO sourcelists (ns, proto) VALUES (?, ?)
					ON CONFLICT(ns) DO UPDATE SET proto=excluded.proto`, in.GetNamespace(), b)
				c.noteCache("store sourcelist", werr)
			}
		})
		return resp, nil
	}
	if !gwerr.IsUnheard(err) {
		return nil, err
	}
	cached, ok := c.loadSourceList(ctx, in.GetNamespace())
	if !ok {
		return nil, err
	}
	return cached, nil
}

func (c *Layer) loadSourceList(ctx context.Context, ns string) (*pb.HandshakeResponse, bool) {
	var b []byte
	if err := c.db.QueryRowContext(ctx, `SELECT proto FROM sourcelists WHERE ns = ?`, ns).Scan(&b); err != nil {
		return nil, false
	}
	l := &pb.HandshakeResponse{}
	if err := proto.Unmarshal(b, l); err != nil {
		return nil, false
	}
	return l, true
}

// doorGrids is every grid a source list frames: the keys reframe folds under.
func doorGrids(l *pb.HandshakeResponse) []string {
	var ids []string
	for _, pl := range l.GetSources() {
		ids = append(ids, pl.GetRootGridId())
		for _, e := range pl.GetSourceGrids() {
			ids = append(ids, e.GetGridId())
		}
	}
	return ids
}

// keepFraming gives every door of fresh that answers no framing (an
// rpc.View with none) the framing old holds for the same grid.
func keepFraming(fresh, old *pb.HandshakeResponse) {
	known := map[string]rpc.View{}
	keep := func(gridID string, v rpc.View) {
		if _, ok := v.Framing(); ok {
			known[gridID] = v
		}
	}
	for _, pl := range old.GetSources() {
		keep(pl.GetRootGridId(), rpc.ViewOf(pl.GetRootViewCx(), pl.GetRootViewCy(), pl.GetRootViewZoom()))
		for _, e := range pl.GetSourceGrids() {
			keep(e.GetGridId(), rpc.ViewOf(e.GetViewCx(), e.GetViewCy(), e.GetViewZoom()))
		}
	}
	unset := func(cx, cy, zoom float64) bool { return rpc.ViewOf(cx, cy, zoom).SameAs(rpc.View{}) }
	for _, pl := range fresh.GetSources() {
		if v, ok := known[pl.GetRootGridId()]; ok && unset(pl.GetRootViewCx(), pl.GetRootViewCy(), pl.GetRootViewZoom()) {
			pl.RootViewCx, pl.RootViewCy, pl.RootViewZoom = v.Wire()
		}
		for _, e := range pl.GetSourceGrids() {
			if v, ok := known[e.GetGridId()]; ok && unset(e.GetViewCx(), e.GetViewCy(), e.GetViewZoom()) {
				e.ViewCx, e.ViewCy, e.ViewZoom = v.Wire()
			}
		}
	}
}

// GetGrid serves first and refreshes behind: past freshWindow or with the
// connection dark, one background revalidation runs and announces a change.
// Only a miss waits on the source.
func (c *Layer) GetGrid(ctx context.Context, in *pb.GetGridRequest) (*pb.GetGridResponse, error) {
	if cached, fetchedAt, hit := c.loadGrid(ctx, in.GridId); hit {
		how := "hit"
		if time.Since(time.Unix(fetchedAt, 0)) >= c.window() || c.isDark(rpc.UUIDOf(in.GridId)) {
			how = "cached"
			c.revalidateGrid(in.GridId)
		}
		traceGrid("serve", how, in.GridId)
		return cached, nil
	}
	// A miss has nothing better than the source's word.
	traceGrid("serve", "miss", in.GridId)
	resp, _, err := c.getGridLive(ctx, in.GridId)
	return resp, err
}

// traceGrid records how this layer answered or refreshed one grid: a serve's
// how is hit (fresh), cached (stale or dark, refreshing behind) or miss (the
// source's word); a revalidation's verdict is changed, same, overtaken or
// evicted.
func traceGrid(kind, verdict, gridID string) {
	key := "how"
	if kind == "revalidate" {
		key = "verdict"
	}
	trace.Emit("sourcecache", kind, kind+" "+verdict, map[string]string{
		"source": rpc.UUIDOf(gridID), "grid": gridID, key: verdict})
}

// getGridLive reads one grid from the source and caches the answer unless a
// fold overtook it (foldOrder); installed says which. It is the miss path, the
// revalidation, and the prefetch walk, which must never be answered by the
// rows it is warming.
func (c *Layer) getGridLive(ctx context.Context, gridID string) (resp *pb.GetGridResponse, installed bool, err error) {
	r := c.order.begin()
	defer r.end()
	resp, err = c.Namespace.GetGrid(ctx, &pb.GetGridRequest{GridId: gridID})
	c.noteReachGrid(ctx, err, gridID)
	if err != nil {
		return nil, false, err
	}
	keys := []string{gridID}
	for _, t := range resp.GetTiles() {
		keys = append(keys, t.GetId())
	}
	installed = r.install(keys, func() { c.storeGrid(ctx, gridID, resp) })
	return resp, installed, nil
}

// revalidateGrid refreshes one cached grid in the background, single-flight
// per grid id on the layer's context. A change is stored and announced; an
// answer a fold overtook, or an unheard call, changes nothing; an answered
// error evicts.
func (c *Layer) revalidateGrid(gridID string) {
	c.revalMu.Lock()
	if c.revalInflight[gridID] {
		c.revalMu.Unlock()
		return
	}
	c.revalInflight[gridID] = true
	c.revalMu.Unlock()
	c.revalWG.Add(1)
	go func() {
		defer func() {
			c.revalMu.Lock()
			delete(c.revalInflight, gridID)
			c.revalMu.Unlock()
			c.revalWG.Done()
		}()
		ctx := c.pf.ctx
		old, _, hit := c.loadGrid(ctx, gridID)
		resp, installed, err := c.getGridLive(ctx, gridID)
		switch {
		case err == nil && !installed:
			traceGrid("revalidate", "overtaken", gridID)
		case err == nil:
			if !hit || !gridRespEqual(old, resp) {
				traceGrid("revalidate", "changed", gridID)
				c.emitGridChanged(gridID)
			} else {
				traceGrid("revalidate", "same", gridID)
			}
		case !gwerr.IsAbandoned(ctx, err) && !gwerr.IsUnheard(err):
			// An answered error is an answer: the cached grid must not
			// outlive the source's verdict.
			traceGrid("revalidate", "evicted", gridID)
			c.evictGrid(ctx, gridID)
			c.emitGridChanged(gridID)
		}
	}()
}

// gridRespEqual compares two grid answers, tiles by id. The grid's version is
// left out: no reader acts on it alone.
func gridRespEqual(a, b *pb.GetGridResponse) bool {
	if !proto.Equal(unversioned(a.GetGrid()), unversioned(b.GetGrid())) || len(a.GetTiles()) != len(b.GetTiles()) {
		return false
	}
	byID := make(map[string]*pb.Tile, len(a.GetTiles()))
	for _, t := range a.GetTiles() {
		byID[t.GetId()] = t
	}
	for _, t := range b.GetTiles() {
		if !proto.Equal(byID[t.GetId()], t) {
			return false
		}
	}
	return true
}

func unversioned(g *pb.Grid) *pb.Grid {
	g = proto.CloneOf(g)
	if g != nil {
		g.Version = 0
	}
	return g
}

// evictGrid forgets a grid, its tile rows, and what was kept under each.
func (c *Layer) evictGrid(ctx context.Context, gridID string) {
	c.inTx(ctx, "evict grid", func(tx *sql.Tx) error {
		gone, err := gridTileIDs(ctx, tx, gridID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tiles WHERE grid_id = ?`, gridID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM grids WHERE id = ?`, gridID); err != nil {
			return err
		}
		return forgetUnnamed(ctx, tx, gone)
	})
}

func (c *Layer) inTx(ctx context.Context, op string, f func(*sql.Tx) error) {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		c.noteCache(op, err)
		return
	}
	if err := f(tx); err != nil {
		c.noteCache(op, err)
		_ = tx.Rollback()
		return
	}
	c.noteCache(op, tx.Commit())
}

func gridTileIDs(ctx context.Context, tx *sql.Tx, gridID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM tiles WHERE grid_id = ?`, gridID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// tileKeyed is every table that keeps something under a tile id beside its
// tiles row. Each is keyed by the id alone, so no body is shared between tiles.
var tileKeyed = []string{"content", "contentstamps", "previews", "previewkeys", "servecontent"}

// forgetUnnamed drops everything in tileKeyed under each id no tiles row names.
// Every writer that removes tile rows calls it in the same transaction, after
// the removal, because a tile gone while blind gets no TileRemoved to free its
// body; an id the new rows name again (a tile that moved grids) keeps its own.
func forgetUnnamed(ctx context.Context, tx *sql.Tx, ids []string) error {
	for _, id := range ids {
		for _, table := range tileKeyed {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE tile_id = ?
				AND NOT EXISTS (SELECT 1 FROM tiles WHERE id = ?)`, id, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// storeGrid replaces the grid row and its whole tile set in one transaction. A
// live GetGrid is the complete list, so this is also how deletions made while
// dark reconcile.
func (c *Layer) storeGrid(ctx context.Context, gridID string, resp *pb.GetGridResponse) {
	gb, err := proto.Marshal(resp.GetGrid())
	if err != nil {
		c.noteCache("marshal grid", err)
		return
	}
	c.inTx(ctx, "store grid", func(tx *sql.Tx) error {
		ts := now()
		if _, err := tx.ExecContext(ctx, `INSERT INTO grids (id, proto, fetched_at) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET proto=excluded.proto, fetched_at=excluded.fetched_at`, gridID, gb, ts); err != nil {
			return err
		}
		was, err := gridTileIDs(ctx, tx, gridID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tiles WHERE grid_id = ?`, gridID); err != nil {
			return err
		}
		for _, t := range resp.GetTiles() {
			tb, err := proto.Marshal(t)
			if err != nil {
				return err
			}
			// Upsert, never a plain insert: after an id migration the same grid
			// answers under two keys and its tiles keep their ids, so a row may
			// already exist under the old grid key. The upsert moves it here.
			if _, err := tx.ExecContext(ctx, `INSERT INTO tiles (id, grid_id, proto, fetched_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET grid_id=excluded.grid_id, proto=excluded.proto, fetched_at=excluded.fetched_at`,
				t.GetId(), gridID, tb, ts); err != nil {
				return err
			}
		}
		return forgetUnnamed(ctx, tx, was)
	})
}

func (c *Layer) loadGrid(ctx context.Context, gridID string) (resp *pb.GetGridResponse, fetchedAt int64, ok bool) {
	var gb []byte
	if err := c.db.QueryRowContext(ctx, `SELECT proto, fetched_at FROM grids WHERE id = ?`, gridID).Scan(&gb, &fetchedAt); err != nil {
		return nil, 0, false
	}
	g := &pb.Grid{}
	if err := proto.Unmarshal(gb, g); err != nil {
		return nil, 0, false
	}
	rows, err := c.db.QueryContext(ctx, `SELECT proto FROM tiles WHERE grid_id = ?`, gridID)
	if err != nil {
		return nil, 0, false
	}
	defer rows.Close()
	resp = &pb.GetGridResponse{Grid: g}
	for rows.Next() {
		var tb []byte
		if err := rows.Scan(&tb); err != nil {
			return nil, 0, false
		}
		t := &pb.Tile{}
		if err := proto.Unmarshal(tb, t); err != nil {
			return nil, 0, false
		}
		resp.Tiles = append(resp.Tiles, t)
	}
	return resp, fetchedAt, rows.Err() == nil
}

func (c *Layer) GetTile(ctx context.Context, in *pb.GetTileRequest) (*pb.TileResponse, error) {
	r := c.order.begin()
	defer r.end()
	resp, err := c.Namespace.GetTile(ctx, in)
	c.noteReachTile(ctx, err, in.TileId)
	if err == nil {
		t := resp.GetTile()
		r.install([]string{in.TileId, t.GetId()}, func() { c.upsertTile(ctx, t) })
		return resp, nil
	}
	if !gwerr.IsUnheard(err) {
		return nil, err
	}
	if t := c.cachedTile(ctx, in.TileId); t != nil {
		return &pb.TileResponse{Tile: t}, nil
	}
	return nil, err
}

// cachedTile is the row of tileID this layer holds, nil for none.
func (c *Layer) cachedTile(ctx context.Context, tileID string) *pb.Tile {
	var tb []byte
	t := &pb.Tile{}
	if c.db.QueryRowContext(ctx, `SELECT proto FROM tiles WHERE id = ?`, tileID).Scan(&tb) != nil || proto.Unmarshal(tb, t) != nil {
		return nil
	}
	return t
}

func (c *Layer) upsertTile(ctx context.Context, t *pb.Tile) {
	if t == nil || t.GetId() == "" {
		return
	}
	tb, err := proto.Marshal(t)
	if err != nil {
		c.noteCache("marshal tile", err)
		return
	}
	_, werr := c.db.ExecContext(ctx, `INSERT INTO tiles (id, grid_id, proto, fetched_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET grid_id=excluded.grid_id, proto=excluded.proto, fetched_at=excluded.fetched_at`,
		t.GetId(), t.GetGridId(), tb, now())
	c.noteCache("upsert tile", werr)
}

// foldTile is the fold of one tile the source vouched for, by event or by a
// write's answer; upsertTile is the bare row write.
func (c *Layer) foldTile(ctx context.Context, t *pb.Tile) {
	c.order.fold([]string{t.GetId(), t.GetGridId()}, func() { c.upsertTile(ctx, t) })
}

func (c *Layer) deleteTile(ctx context.Context, tileID string) {
	c.order.fold([]string{tileID}, func() {
		c.inTx(ctx, "delete tile", func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `DELETE FROM tiles WHERE id = ?`, tileID); err != nil {
				return err
			}
			return forgetUnnamed(ctx, tx, []string{tileID})
		})
	})
}

// GetTilePreview serves the preview the cached row names when this layer
// holds it under that key and the row is kept current, since a key names one
// set of bytes (Tile.preview_blob_id); anything else asks the source.
func (c *Layer) GetTilePreview(ctx context.Context, in *pb.GetTilePreviewRequest) (*pb.GetTilePreviewResponse, error) {
	resp, held, err := c.preview(ctx, in)
	how := "asked"
	if held {
		how = "held"
	}
	trace.Emit("sourcecache", "preview", "preview "+how, map[string]string{"id": in.TileId, "how": how})
	return resp, err
}

// preview is GetTilePreview without its trace record, which the prefetch walk
// leaves to its own.
func (c *Layer) preview(ctx context.Context, in *pb.GetTilePreviewRequest) (resp *pb.GetTilePreviewResponse, held bool, err error) {
	key := c.cachedTile(ctx, in.TileId).GetPreviewBlobId()
	if key != 0 && c.told(rpc.UUIDOf(in.TileId)) {
		var jpeg []byte
		if c.db.QueryRowContext(ctx, `SELECT p.jpeg FROM previews p JOIN previewkeys k ON k.tile_id = p.tile_id
			WHERE p.tile_id = ? AND k.blob_id = ?`, in.TileId, key).Scan(&jpeg) == nil {
			return &pb.GetTilePreviewResponse{Jpeg: jpeg}, true, nil
		}
	}
	r := c.order.begin()
	defer r.end()
	resp, err = c.Namespace.GetTilePreview(ctx, in)
	c.noteReachTile(ctx, err, in.TileId)
	if err == nil {
		if jpeg := resp.GetJpeg(); len(jpeg) > 0 {
			r.install([]string{in.TileId}, func() {
				_, werr := c.db.ExecContext(ctx, `INSERT INTO previews (tile_id, jpeg, fetched_at) VALUES (?, ?, ?)
					ON CONFLICT(tile_id) DO UPDATE SET jpeg=excluded.jpeg, fetched_at=excluded.fetched_at`,
					in.TileId, jpeg, now())
				c.noteCache("store preview", werr)
				// Keyed as the row read before the ask: an answer newer than
				// the row is stored under the older key, which the row moves
				// past when it is told, so it is asked again.
				_, werr = c.db.ExecContext(ctx, `INSERT INTO previewkeys (tile_id, blob_id) VALUES (?, ?)
					ON CONFLICT(tile_id) DO UPDATE SET blob_id=excluded.blob_id`, in.TileId, key)
				c.noteCache("store preview key", werr)
			})
		}
		return resp, false, nil
	}
	if !gwerr.IsUnheard(err) {
		return nil, false, err
	}
	var jpeg []byte
	if serr := c.db.QueryRowContext(ctx, `SELECT jpeg FROM previews WHERE tile_id = ?`, in.TileId).Scan(&jpeg); serr != nil {
		return nil, false, err
	}
	return &pb.GetTilePreviewResponse{Jpeg: jpeg}, false, nil
}

// told is whether this layer's rows of source are kept current: a stream it
// folds is open, the source answers, and its last health did not say its
// changes go untold.
func (c *Layer) told(source string) bool {
	c.toldMu.Lock()
	ok := c.streams > 0 && !c.untold[source]
	c.toldMu.Unlock()
	return ok && !c.isDark(source)
}

// noteTold applies one health event's told, and openStream and closeStream
// count the streams folded; with none, nothing keeps a row current.
func (c *Layer) noteTold(h *pb.EventSourceHealth) {
	if h.Told == nil && h.GetHealthy() {
		return
	}
	c.toldMu.Lock()
	defer c.toldMu.Unlock()
	if h.GetHealthy() && h.GetTold() {
		delete(c.untold, h.GetUuid())
		return
	}
	if c.untold == nil {
		c.untold = map[string]bool{}
	}
	c.untold[h.GetUuid()] = true
}

func (c *Layer) openStream() {
	c.toldMu.Lock()
	c.streams++
	c.toldMu.Unlock()
}

func (c *Layer) closeStream() {
	c.toldMu.Lock()
	if c.streams--; c.streams == 0 {
		clear(c.untold)
	}
	c.toldMu.Unlock()
}

// ReadContent tees the live stream, storing only at a clean end. An unheard
// call falls back to the cached body only before any chunk has flowed.
func (c *Layer) ReadContent(ctx context.Context, in *pb.ReadContentRequest, send func(*pb.ContentChunk) error) error {
	if in.Info {
		// A file's information is read when it is opened, and not kept.
		err := c.Namespace.ReadContent(ctx, in, send)
		c.noteReachTile(ctx, err, in.TileId)
		return err
	}
	r := c.order.begin()
	defer r.end()
	first, data, flowed, fits, err := tee(func(f func(*pb.ContentChunk) error) error { return c.Namespace.ReadContent(ctx, in, f) }, send, rpc.MaxContentBytes)
	c.noteReachTile(ctx, err, in.TileId)
	if err == nil {
		if fits {
			r.install([]string{in.TileId}, func() {
				c.storeContent(ctx, in.TileId, first.GetMediaType(), first.GetVersion(), first.GetContentStamp(), data)
			})
		}
		return nil
	}
	if !flowed && gwerr.IsUnheard(err) {
		if mt, ver, st, cached, ok := c.loadContent(ctx, in.TileId); ok {
			return namespace.SendChunks(cached, &pb.ContentChunk{MediaType: mt, Version: ver, ContentStamp: st}, send)
		}
	}
	return err
}

// tee relays a live body into send, keeping chunk 1, which alone carries the
// metadata, and the bytes while they fit limit. flowed is whether any chunk did.
func tee[C interface{ GetData() []byte }](read func(func(C) error) error, send func(C) error, limit int) (first C, data []byte, flowed, fits bool, err error) {
	fits = true
	err = read(func(ch C) error {
		if !flowed {
			first, flowed = ch, true
		}
		if fits {
			data = append(data, ch.GetData()...)
			if fits = len(data) <= limit; !fits {
				data = nil
			}
		}
		return send(ch)
	})
	return first, data, flowed, fits, err
}

func (c *Layer) loadContent(ctx context.Context, tileID string) (mediaType string, version int64, stamp string, data []byte, ok bool) {
	if err := c.db.QueryRowContext(ctx, `SELECT c.media_type, c.version, COALESCE(s.stamp, ''), c.data
		FROM content c LEFT JOIN contentstamps s ON s.tile_id = c.tile_id WHERE c.tile_id = ?`, tileID).
		Scan(&mediaType, &version, &stamp, &data); err != nil {
		return "", 0, "", nil, false
	}
	return mediaType, version, stamp, data, true
}

func (c *Layer) storeContent(ctx context.Context, tileID, mediaType string, version int64, stamp string, data []byte) {
	_, err := c.db.ExecContext(ctx, `INSERT INTO content (tile_id, media_type, version, data, fetched_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(tile_id) DO UPDATE SET media_type=excluded.media_type, version=excluded.version, data=excluded.data, fetched_at=excluded.fetched_at`,
		tileID, mediaType, version, blob(data), now())
	c.noteCache("store content", err)
	_, err = c.db.ExecContext(ctx, `INSERT INTO contentstamps (tile_id, stamp) VALUES (?, ?)
		ON CONFLICT(tile_id) DO UPDATE SET stamp=excluded.stamp`, tileID, stamp)
	c.noteCache("store content stamp", err)
}

func (c *Layer) dropContent(ctx context.Context, tileID, what string) {
	_, err := c.db.ExecContext(ctx, `DELETE FROM content WHERE tile_id = ?`, tileID)
	c.noteCache(what, err)
	_, err = c.db.ExecContext(ctx, `DELETE FROM contentstamps WHERE tile_id = ?`, tileID)
	c.noteCache(what, err)
}

// blob binds a body for one of the NOT NULL blob columns. A nil []byte would
// bind as SQL NULL, and an empty answer is an answer the cache must keep.
// Both body writers go through here, because the fault is the binding.
func blob(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return b
}

// Subscribe serves the far node's stream, teed into the cache, and the
// layer's own, which closes the serve-first loop.
func (c *Layer) Subscribe(ctx context.Context, in *pb.SubscribeRequest, send func(*pb.Event) error) error {
	// Every (re)subscription warms every source; one connection coming back
	// is setDark's trigger instead.
	c.kickPrefetch("")
	c.openStream()
	defer c.closeStream()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Two goroutines relay the two streams; the caller's send is not
	// concurrent.
	var sendMu sync.Mutex
	emit := func(ev *pb.Event) error {
		sendMu.Lock()
		defer sendMu.Unlock()
		return send(ev)
	}
	ch, detach := c.hub.Subscribe()
	defer detach()
	var ownErr error
	own := make(chan struct{})
	go func() {
		defer close(own)
		if ownErr = namespace.Relay(ctx, ch, emit); ownErr != nil {
			cancel()
		}
	}()
	// The far node's header is ours: this layer's own stream is attached.
	err := c.Namespace.Subscribe(ctx, in, func(ev *pb.Event) error {
		if ev != nil {
			c.applyEvent(ctx, ev)
		}
		return emit(ev)
	})
	if status.Code(err) == codes.Unimplemented {
		// A far node with no stream of its own: ours stands alone until the
		// subscriber goes away.
		if err = emit(nil); err == nil {
			<-ctx.Done()
		}
	}
	cancel()
	<-own
	if err != nil {
		return err
	}
	return ownErr
}

// HealthNow is the standing health of the source this layer fronts
// (namespace.Standing): a cache tells no health of its own.
func (c *Layer) HealthNow() []*pb.Event {
	if h, ok := c.Namespace.(namespace.Standing); ok {
		return h.HealthNow()
	}
	return nil
}

// emitGridChanged announces one changed or evicted grid to the synthetic
// stream's subscribers, under this layer's local id.
func (c *Layer) emitGridChanged(gridID string) {
	c.hub.Publish(&pb.Event{Payload: &pb.Event_GridChanged{GridChanged: &pb.GridChanged{GridId: gridID}}})
}

// applyEvent folds one event into the cache. GridChanged carries only an id,
// so there is nothing to apply and the next GetGrid refreshes.
func (c *Layer) applyEvent(ctx context.Context, ev *pb.Event) {
	switch p := ev.GetPayload().(type) {
	case *pb.Event_TileChanged:
		c.foldTile(ctx, p.TileChanged.GetTile())
	case *pb.Event_TileRemoved:
		c.deleteTile(ctx, p.TileRemoved.GetTileId())
	case *pb.Event_GridFramingChanged:
		fc := p.GridFramingChanged
		if f, ok := rpc.ViewOf(fc.GetViewCx(), fc.GetViewCy(), fc.GetViewZoom()).Framing(); ok {
			c.reframe(ctx, fc.GetGridId(), f)
		}
	case *pb.Event_SelectionChanged:
		ids := p.SelectionChanged.GetTileIds()
		c.reselect(ctx, p.SelectionChanged.GetGridId(), func([]string) []string { return ids })
	case *pb.Event_SourceHealth:
		// The source says whether it can be reached. A key deeper than a
		// connection segment is a far node's source, not the machine. No
		// announce: the event itself is relayed onward.
		c.setDark(p.SourceHealth.GetUuid(), !p.SourceHealth.GetHealthy(), p.SourceHealth.GetDetail(), false, nil)
		c.noteTold(p.SourceHealth)
	}
}

// Writes pass through untouched, so the source stays the one owner of its
// rows, and a successful response updates the cached rows by the same
// fold the event tee applies, which keeps a moved tile from snapping back.

// foldWrite folds one in-place write's answer into the cached rows,
// dropping the row under the requested id when the answer renamed it.
func (c *Layer) foldWrite(ctx context.Context, reqTileID string, t *pb.Tile) {
	if t.GetId() != "" && reqTileID != "" && reqTileID != t.GetId() {
		c.deleteTile(ctx, reqTileID)
	}
	c.foldTile(ctx, t)
}

func (c *Layer) CreateTile(ctx context.Context, in *pb.CreateTileRequest) (*pb.TileResponse, error) {
	resp, err := c.Namespace.CreateTile(ctx, in)
	c.noteReachGrid(ctx, err, in.GridId)
	if err == nil {
		c.foldTile(ctx, resp.GetTile())
	}
	return resp, err
}

func (c *Layer) SetTile(ctx context.Context, in *pb.SetTileRequest) (*pb.TileResponse, error) {
	resp, err := c.Namespace.SetTile(ctx, in)
	c.noteReachTile(ctx, err, in.TileId)
	if err == nil {
		c.foldWrite(ctx, in.TileId, resp.GetTile())
	}
	return resp, err
}

func (c *Layer) MoveTile(ctx context.Context, in *pb.MoveTileRequest) (*pb.TileResponse, error) {
	resp, err := c.Namespace.MoveTile(ctx, in)
	c.noteReachTile(ctx, err, in.TileId)
	if err == nil {
		c.foldWrite(ctx, in.TileId, resp.GetTile())
	}
	return resp, err
}

func (c *Layer) CopyTile(ctx context.Context, in *pb.CopyTileRequest) (*pb.TileResponse, error) {
	resp, err := c.Namespace.CopyTile(ctx, in)
	c.noteReachTile(ctx, err, in.TileId)
	if err == nil {
		c.foldTile(ctx, resp.GetTile()) // the request names the source, which stays
	}
	return resp, err
}

func (c *Layer) SetFraming(ctx context.Context, in *pb.SetFramingRequest) (*pb.SetFramingResponse, error) {
	resp, err := c.Namespace.SetFraming(ctx, in)
	if in.RootGridId != "" {
		c.noteReachGrid(ctx, err, in.RootGridId)
	} else {
		c.noteReachTile(ctx, err, in.TileId)
	}
	switch {
	case err != nil:
	case in.RootGridId != "":
		// The source accepted it, so it decodes.
		if f, ferr := rpc.FramingOf(in); ferr == nil {
			c.reframe(ctx, in.RootGridId, f)
		}
	default:
		c.foldWrite(ctx, in.TileId, resp.GetTile())
	}
	return resp, err
}

// SetSelection passes through, and a select the source accepted is applied to
// the cached set of the grid it names; the source's whole sets, told
// after, replace it and tell the grids a recursive clear reached.
func (c *Layer) SetSelection(ctx context.Context, in *pb.SetSelectionRequest) (*pb.SetSelectionResponse, error) {
	resp, err := c.Namespace.SetSelection(ctx, in)
	if in.All {
		// It names no grid; each far grid's set comes back as its event.
		return resp, err
	}
	c.noteReachGrid(ctx, err, in.GridId)
	if err == nil {
		c.reselect(ctx, in.GridId, func(cur []string) []string {
			if in.Clear {
				cur = nil
			}
			return rpc.ApplySelect(cur, in.Add, in.Remove)
		})
	}
	return resp, err
}

// reselect is the one writer of a cached grid's selection, from the
// source's event and an accepted write alike, so a dark read answers with the
// set the source last held.
func (c *Layer) reselect(ctx context.Context, gridID string, next func(cur []string) []string) {
	c.order.fold([]string{gridID}, func() {
		c.inTx(ctx, "reselect", func(tx *sql.Tx) error {
			var gb []byte
			err := tx.QueryRowContext(ctx, `SELECT proto FROM grids WHERE id = ?`, gridID).Scan(&gb)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			g := &pb.Grid{}
			if err := proto.Unmarshal(gb, g); err != nil {
				return err
			}
			g.Selection = next(g.Selection)
			if gb, err = proto.Marshal(g); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `UPDATE grids SET proto = ? WHERE id = ?`, gb, gridID)
			return err
		})
	})
}

// reframe is the one writer of a root grid's cached framing: it lands on
// every cached door rooted there (rpc.Reframe), from the source's event
// and from a write the source accepted alike, which carry the same numbers.
func (c *Layer) reframe(ctx context.Context, gridID string, f rpc.Framing) {
	c.order.fold([]string{gridID}, func() { c.reframeRows(ctx, gridID, f) })
}

func (c *Layer) reframeRows(ctx context.Context, gridID string, f rpc.Framing) {
	rows, err := c.db.QueryContext(ctx, `SELECT ns, proto FROM sourcelists`)
	if err != nil {
		c.noteCache("load sourcelists", err)
		return
	}
	moved := map[string][]byte{}
	for rows.Next() {
		var ns string
		var b []byte
		if err := rows.Scan(&ns, &b); err != nil {
			_ = rows.Close()
			c.noteCache("load sourcelists", err)
			return
		}
		l := &pb.HandshakeResponse{}
		if proto.Unmarshal(b, l) != nil || !rpc.Reframe(gridID, f, l.Sources) {
			continue
		}
		if nb, merr := proto.Marshal(l); merr == nil {
			moved[ns] = nb
		}
	}
	_ = rows.Close()
	for ns, b := range moved {
		_, werr := c.db.ExecContext(ctx, `UPDATE sourcelists SET proto = ? WHERE ns = ?`, b, ns)
		c.noteCache("reframe sourcelist", werr)
	}
}

func (c *Layer) DeleteTile(ctx context.Context, in *pb.DeleteTileRequest) (*pb.DeleteTileResponse, error) {
	resp, err := c.Namespace.DeleteTile(ctx, in)
	c.noteReachTile(ctx, err, in.TileId)
	if err == nil {
		c.deleteTile(ctx, in.TileId)
	}
	return resp, err
}

// WriteContent forwards the stream and, on the commit, drops the cached
// body rather than guessing at it: a cached body must be one the source
// vouched for whole. The tile row is updated because the version moved.
func (c *Layer) WriteContent(ctx context.Context, recv func() (*pb.WriteContentRequest, error)) (*pb.TileResponse, error) {
	var tileID string
	resp, err := c.Namespace.WriteContent(ctx, func() (*pb.WriteContentRequest, error) {
		req, rerr := recv()
		if rerr == nil && tileID == "" {
			tileID = req.GetTileId()
		}
		return req, rerr
	})
	c.noteReachTile(ctx, err, tileID)
	if err == nil {
		if tileID != "" {
			c.order.fold([]string{tileID}, func() { c.dropContent(ctx, tileID, "drop written content") })
		}
		c.foldWrite(ctx, tileID, resp.GetTile())
	}
	return resp, err
}
