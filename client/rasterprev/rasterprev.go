// Package rasterprev holds the rendered-text preview cache: one rasterized
// document per (tile, bytes, width), superseded when the tile's bytes or its
// layout width move, and held only while a paint draws it or within the
// allowance (EndPaint). Rasterizing is JS-only, so it sits behind the
// Rasterizer interface and tests inject a fake.
package rasterprev

import (
	"math"
	"sort"

	"github.com/josephburnett/gridwell/client/resload"
)

// buckets quantize the layout width so continuous grid zoom re-rasterizes at
// steps, not per draw. They are geometric, each 1/8 wider than the last, so
// the margin a bucket leaves is under a ninth of the box at every width.
var buckets = func() []float64 {
	out := []float64{64}
	for b := 64.0; b < 1<<16; {
		b = math.Floor(b * 9 / 8)
		out = append(out, b)
	}
	return out
}()

// Bucket rounds a logical content width down to the width a raster is made
// at. The raster is drawn at the text's scale, not stretched to the box, so
// rounding down leaves a margin in the tile's own background where rounding
// up would clip the ends of lines.
func Bucket(contentW float64) float64 {
	i := sort.SearchFloat64s(buckets, contentW)
	if i < len(buckets) && buckets[i] == contentW {
		return contentW
	}
	return buckets[max(i-1, 0)]
}

// Key identifies one raster. Bytes is the generation of the body it is made from
// (cache.BodyGen), so new bytes, a source's or an edit's, are never taken for
// the old picture's; Scale is its px per logical px (markdown.PreviewSVG);
// Org is part of the identity because it picks the renderer, and Theme
// because the document is rasterized in the colors on screen.
type Key struct {
	TileID string
	Bytes  uint64
	Bucket float64
	Scale  float64
	Org    bool
	Theme  string
}

// Raster is the loaded image handle the renderer draws.
type Raster = resload.Resource

// Shedder is a raster that can let go of all but what draws it where it was
// last drawn, as one the paint did not draw does (Cache.EndPaint); asked to
// draw more, it is made again (Cache.Remake).
type Shedder interface{ Shed() }

// Rasterizer turns an SVG document into a Raster. The wasm rasterizer is
// asynchronous; the test fake resolves on demand.
type Rasterizer interface {
	Rasterize(svg string, onReady func(Raster), onError func())
}

// Cache is not safe for concurrent use, the wasm client being single-threaded.
type Cache struct {
	ras     Rasterizer
	onErr   func(tileID string)
	entries map[slot]*entry
	paint   uint64
	allow   int
	// clock and budget bound what one paint spends building (SetBuildBudget);
	// owed says a miss past it waits for the next paint.
	clock         func() float64
	budget, spent float64
	owed          bool
}

// entry is one slot's raster and, while its successor rasterizes, the
// picture it replaces.
type entry struct {
	resload.Entry[Key]
	prev    Raster
	prevKey Key
	// asked and drawn are the paints that last asked for the slot and drew
	// its picture, which differ while a neighbour stands in.
	asked, drawn uint64
	// stale is a raster Remake asked to be made again.
	stale bool
}

func (e *entry) dropPrev() {
	if e.prev != nil {
		e.prev.Revoke()
	}
	e.prev = nil
}

func (e *entry) release() {
	e.Release()
	e.dropPrev()
}

// standsInFor reports that a pictures b's document in one renderer and theme
// at one width, of other bytes or at another scale.
func standsInFor(a, b Key) bool {
	a.Bytes, a.Scale = b.Bytes, b.Scale
	return a == b
}

// slot is the map key: a tile at one width bucket. Two consumers at different
// widths would otherwise replace one entry every draw, each revoking the
// other's loading raster.
type slot struct {
	tileID string
	bucket float64
}

// NewCache requires a non-nil ras. onErr fires once per failed key with the
// tile id, so a document that never becomes a picture reaches the user instead
// of silently falling back to raw source; nil silences it.
func NewCache(ras Rasterizer, onErr func(tileID string)) *Cache {
	return &Cache{ras: ras, onErr: onErr, entries: map[slot]*entry{}, paint: 1, allow: Allowance}
}

// Ensure returns k's raster and the key it was made for, starting a
// rasterization on a miss. While k's is in flight it answers with the nearest
// ready bucket of the same tile, bytes, renderer and theme at any scale, so a
// zoom that crosses a bucket keeps showing the document, or else with the
// picture k's slot held before, so an edit does not flash raw source; with
// neither, and once k failed, ok is false and the caller paints raw source. build supplies the SVG and
// reports false when the tile's bytes have not loaded yet, which caches
// nothing. onReady may be nil and fires when a raster lands.
func (c *Cache) Ensure(k Key, build func() (string, bool), onReady func()) (Raster, Key, bool) {
	s := slot{tileID: k.TileID, bucket: k.Bucket}
	defer func() {
		if e, ok := c.entries[s]; ok {
			e.asked = c.paint
		}
	}()
	if e, ok := c.entries[s]; ok && e.Ident == k && !e.stale {
		if e.Ready() {
			e.drawn = c.paint
			return e.Res, k, true
		}
		if e.Failed && e.FailIdent == k {
			return nil, Key{}, false
		}
		return c.standIn(k)
	}
	if c.clock != nil && c.spent >= c.budget {
		c.owed = true
		return c.standIn(k)
	}
	if c.clock != nil {
		defer func(t0 float64) { c.spent += c.clock() - t0 }(c.clock())
	}
	svg, ok := build()
	if !ok {
		return c.standIn(k)
	}
	// Other buckets whose bytes moved on re-rasterize on next use; keeping
	// one would draw the previous bytes at the next zoom step.
	for os, old := range c.entries {
		if os != s && os.tileID == k.TileID && old.Ident.Bytes != k.Bytes {
			old.release()
			delete(c.entries, os)
		}
	}
	e, ok := c.entries[s]
	if !ok {
		e = &entry{}
		c.entries[s] = e
	}
	// The slot's last picture of this document stands in until k lands or
	// fails, and no longer.
	switch {
	case e.Ready() && standsInFor(e.Ident, k):
		e.dropPrev()
		e.prev, e.prevKey, e.Res = e.Res, e.Ident, nil
	case e.prev != nil && standsInFor(e.prevKey, k):
	default:
		e.dropPrev()
	}
	// The slot answers for the key it is rasterizing, so it asks for no
	// second rasterization of the same document.
	e.Adopt(k)
	e.stale = false
	gen := e.Begin(k)

	c.ras.Rasterize(svg,
		func(r Raster) {
			cur := c.current(s)
			if resload.Take(cur, gen, k, r) {
				c.entries[s].dropPrev()
				if onReady != nil {
					onReady()
				}
			}
		},
		func() {
			if resload.Miss(c.current(s), gen, k) {
				c.entries[s].dropPrev()
				if c.onErr != nil {
					c.onErr(k.TileID)
				}
			}
		},
	)
	return c.standIn(k)
}

// current is slot s's entry, nil once it was dropped.
func (c *Cache) current(s slot) *resload.Entry[Key] {
	if e, ok := c.entries[s]; ok {
		return &e.Entry
	}
	return nil
}

// standIn is the ready raster nearest k's bucket among those identical to k
// in all but bucket and scale, the narrower winning a tie because it cannot
// clip, or else the picture k's own slot held before k.
func (c *Cache) standIn(k Key) (Raster, Key, bool) {
	var best *entry
	for _, e := range c.entries {
		id := e.Ident
		id.Bucket, id.Scale = k.Bucket, k.Scale
		if id != k || !e.Ready() {
			continue
		}
		if best == nil || closer(e.Ident.Bucket, best.Ident.Bucket, k.Bucket) {
			best = e
		}
	}
	if best != nil {
		best.drawn = c.paint
		return best.Res, best.Ident, true
	}
	if e, ok := c.entries[slot{tileID: k.TileID, bucket: k.Bucket}]; ok && e.prev != nil && e.Loading(k) {
		e.drawn = c.paint
		return e.prev, e.prevKey, true
	} else if ok && e.Ready() && standsInFor(e.Ident, k) {
		e.drawn = c.paint // its successor's build waits for a later paint
		return e.Res, e.Ident, true
	}
	return nil, Key{}, false
}

func closer(a, b, want float64) bool {
	da, db := math.Abs(a-want), math.Abs(b-want)
	return da < db || (da == db && a < b)
}

// SetBuildBudget bounds the time one paint spends building pictures, by
// clock in ms: a miss past it stands in and is built by a later paint, which
// EndPaint asks for. A build lays out a document's XML on the page's thread,
// about 0.8 ms for a note of coloured code, so a grid's worth in one paint
// held it past 100 ms.
func (c *Cache) SetBuildBudget(clock func() float64, ms float64) {
	c.clock, c.budget = clock, ms
}

// Remake makes k's raster again on its next Ensure, the raster standing in
// until its successor lands: a shed raster asked to draw what it no longer
// holds. One already being made is left to land.
func (c *Cache) Remake(k Key) {
	if e, ok := c.entries[slot{tileID: k.TileID, bucket: k.Bucket}]; ok && e.Ident == k && e.Ready() {
		e.stale = true
	}
}

// Drop releases a tile's rasters. It is idempotent and runs on tile delete.
func (c *Cache) Drop(tileID string) {
	for s, e := range c.entries {
		if s.tileID == tileID {
			e.release()
			delete(c.entries, s)
		}
	}
}

// State is one tile's raster state across its buckets.
type State struct {
	Ready  bool
	Failed bool
}

// States aggregates per tile id, ready when any bucket decoded. The e2e
// testhook is its only reader.
func (c *Cache) States() map[string]State {
	out := map[string]State{}
	for s, e := range c.entries {
		st := out[s.tileID]
		st.Ready = st.Ready || e.Ready()
		st.Failed = st.Failed || e.Failed
		out[s.tileID] = st
	}
	return out
}

// Held is how many rasters the cache holds and their bytes, a stand-in
// waiting on its successor included.
func (c *Cache) Held() (n, bytes int) {
	for _, e := range c.entries {
		k, b := e.held()
		n, bytes = n+k, bytes+b
	}
	return n, bytes
}

func (e *entry) held() (n, bytes int) {
	n, bytes = e.Held()
	if s, ok := e.prev.(resload.Sized); ok && e.prev.Truthy() {
		n, bytes = n+1, bytes+s.Bytes()
	}
	return n, bytes
}

// Allowance is the bytes of rasters the cache keeps of what the last paint
// did not draw, shed to their bitmaps, so a short pan or zoom back finds
// them drawn (Joe, 2026-12-18: "why wouldn't we just cache the *contents*
// and render on demand?"): 64 MiB let a zoom across 120 notes of coloured
// code drop pictures a pan back then made again.
const Allowance = 128 << 20

// EndPaint sheds what the paint that ends did not draw (Shedder) and drops
// it past the allowance, the most recently drawn kept first and a tile's
// other buckets last once the bucket the paint asked for is ready. A dropped
// slot is made again when it is next asked for. owed is a build the budget
// left for the next paint.
func (c *Cache) EndPaint() bool {
	owed := c.owed
	c.owed, c.spent = false, 0
	ready := map[string]bool{}
	for s, e := range c.entries {
		if e.asked == c.paint && e.Ready() {
			ready[s.tileID] = true
		}
	}
	type off struct {
		s            slot
		paint        uint64
		bytes        int
		otherBuckets bool
	}
	var rest []off
	sum := 0
	for s, e := range c.entries {
		recent := max(e.asked, e.drawn)
		if sh, ok := e.Res.(Shedder); ok && recent != c.paint && e.Ready() {
			sh.Shed()
		}
		n, b := e.held()
		if recent == c.paint || n == 0 && !e.Loading(e.Ident) {
			continue // drawn now, or a settled miss, which holds nothing and keeps its verdict
		}
		rest = append(rest, off{s, recent, b, ready[s.tileID]})
		sum += b
	}
	c.paint++
	if sum <= c.allow {
		return owed
	}
	sort.Slice(rest, func(i, j int) bool {
		a, b := rest[i], rest[j]
		return !a.otherBuckets && b.otherBuckets || a.otherBuckets == b.otherBuckets && a.paint > b.paint
	})
	sum = 0
	for _, o := range rest {
		if sum += o.bytes; sum > c.allow {
			c.entries[o.s].release()
			delete(c.entries, o.s)
		}
	}
	return owed
}
