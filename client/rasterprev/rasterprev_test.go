package rasterprev

import "testing"

type fakeRaster struct {
	svg     string
	revoked bool
	shed    bool
}

func (r *fakeRaster) Truthy() bool { return !r.revoked }
func (r *fakeRaster) Revoke()      { r.revoked = true }
func (r *fakeRaster) Shed()        { r.shed = true }
func (r *fakeRaster) Bytes() int {
	if r.shed {
		return 1
	}
	return len(r.svg)
}

// fakeRasterizer queues calls so a test resolves them in any order. A
// synchronous one would always resolve in call order and hide the superseded
// case.
type fakeRasterizer struct {
	pending []pending
	calls   int
}

type pending struct {
	svg     string
	onReady func(Raster)
	onError func()
}

func (f *fakeRasterizer) Rasterize(svg string, onReady func(Raster), onError func()) {
	f.calls++
	f.pending = append(f.pending, pending{svg, onReady, onError})
}

func (f *fakeRasterizer) resolve(i int) *fakeRaster {
	p := f.pending[i]
	f.pending = append(f.pending[:i], f.pending[i+1:]...)
	r := &fakeRaster{svg: p.svg}
	p.onReady(r)
	return r
}

func (f *fakeRasterizer) fail(i int) {
	p := f.pending[i]
	f.pending = append(f.pending[:i], f.pending[i+1:]...)
	p.onError()
}

func svgOK(s string) func() (string, bool) {
	return func() (string, bool) { return s, true }
}

func key(bytes uint64, bucket float64) Key {
	return Key{TileID: "t1", Bytes: bytes, Bucket: bucket}
}

// A bucket rounds down, so a raster drawn at the text's scale is never wider
// than the box that asked for it, and never narrower by a step or more.
func TestBucketQuantizes(t *testing.T) {
	for _, c := range []struct{ in, want float64 }{{0, 64}, {10, 64}, {64, 64}, {71.9, 64}, {72, 72}, {100, 91}, {1e9, 72277}} {
		if got := Bucket(c.in); got != c.want {
			t.Errorf("Bucket(%v) = %v, want %v", c.in, got, c.want)
		}
	}
	steps := map[float64]bool{}
	for w := 64.0; w < 4000; w += 0.5 {
		b := Bucket(w)
		if b > w || b*9/8 <= w {
			t.Fatalf("Bucket(%v) = %v: outside (w*8/9, w]", w, b)
		}
		steps[b] = true
	}
	if len(steps) > 40 {
		t.Errorf("%d buckets between 64 and 4000 px: a zoom would re-rasterize too often", len(steps))
	}
}

func TestFailureReportsOncePerKeyAndNeverRetries(t *testing.T) {
	ras := &fakeRasterizer{}
	var reports []string
	c := NewCache(ras, func(id string) { reports = append(reports, id) })

	if _, _, ok := c.Ensure(key(1, 64), svgOK("<svg/>"), nil); ok {
		t.Fatal("a pending raster must not report ready")
	}
	ras.fail(0)
	if len(reports) != 1 {
		t.Fatalf("reports after failure = %v, want one", reports)
	}
	// Later draws re-ask for the same key.
	for i := 0; i < 5; i++ {
		if _, _, ok := c.Ensure(key(1, 64), svgOK("<svg/>"), nil); ok {
			t.Fatal("a failed key must stay not-ready")
		}
	}
	if len(reports) != 1 {
		t.Errorf("reports after 5 more draws = %v, want the one", reports)
	}
	if ras.calls != 1 {
		t.Errorf("Rasterize calls = %d, want 1: a failed key must not retry-loop", ras.calls)
	}
	if st := c.States()["t1"]; !st.Failed || st.Ready {
		t.Errorf("States()[t1] = %+v, want failed and not ready", st)
	}
}

func TestNewBytesClearFailedState(t *testing.T) {
	ras := &fakeRasterizer{}
	var reports []string
	c := NewCache(ras, func(id string) { reports = append(reports, id) })

	c.Ensure(key(1, 64), svgOK("v1"), nil)
	ras.fail(0)

	var readies int
	if _, _, ok := c.Ensure(key(2, 64), svgOK("v2"), func() { readies++ }); ok {
		t.Fatal("the new bytes' raster is not loaded yet")
	}
	if ras.calls != 2 {
		t.Fatalf("Rasterize calls = %d, want 2: new bytes re-rasterize", ras.calls)
	}
	ras.resolve(0)
	if readies != 1 {
		t.Errorf("onReady fired %d times, want 1", readies)
	}
	r, _, ok := c.Ensure(key(2, 64), svgOK("v2"), nil)
	if !ok || r.(*fakeRaster).svg != "v2" {
		t.Fatalf("Ensure after resolve = %v, %v; want the v2 raster", r, ok)
	}
	if st := c.States()["t1"]; st.Failed || !st.Ready {
		t.Errorf("States()[t1] = %+v, want ready and not failed", st)
	}
	if len(reports) != 1 {
		t.Errorf("reports = %v, want only the v1 failure", reports)
	}
}

func TestSupersededFailureIsNotReported(t *testing.T) {
	ras := &fakeRasterizer{}
	var reports []string
	c := NewCache(ras, func(id string) { reports = append(reports, id) })

	c.Ensure(key(1, 64), svgOK("v1"), nil)
	c.Ensure(key(2, 64), svgOK("v2"), nil)
	ras.fail(0) // v1's late verdict, after v2 took the slot
	if len(reports) != 0 {
		t.Errorf("reports = %v, want none: the newer rasterization owns the answer", reports)
	}
	if st := c.States()["t1"]; st.Failed {
		t.Errorf("States()[t1] = %+v, want the superseded failure ignored", st)
	}
}

func TestOtherBucketsSurviveTheSameBytesAndSweepOnNewOnes(t *testing.T) {
	ras := &fakeRasterizer{}
	c := NewCache(ras, nil)

	c.Ensure(key(1, 64), svgOK("a"), nil)
	c.Ensure(key(1, 128), svgOK("b"), nil)
	wide := ras.resolve(1)
	narrow := ras.resolve(0)
	if _, _, ok := c.Ensure(key(1, 64), svgOK("a"), nil); !ok {
		t.Fatal("the 64 bucket must survive a draw at 128")
	}
	if narrow.revoked || wide.revoked {
		t.Fatal("two buckets of one body must not revoke each other")
	}

	// New bytes at one bucket retire the other bucket's picture.
	c.Ensure(key(2, 64), svgOK("a2"), nil)
	if !wide.revoked {
		t.Error("a bucket whose bytes moved on must be swept and revoked")
	}
	ras.resolve(0)
	if !narrow.revoked {
		t.Error("the replaced same-bucket raster must be revoked once its successor lands")
	}
	if _, ok := c.States()["t1"]; !ok {
		t.Error("the tile keeps its new pending entry")
	}
}

func TestBuildMissCachesNothing(t *testing.T) {
	ras := &fakeRasterizer{}
	c := NewCache(ras, nil)
	if _, _, ok := c.Ensure(key(1, 64), func() (string, bool) { return "", false }, nil); ok {
		t.Fatal("a tile whose bytes are not loaded has no raster")
	}
	if ras.calls != 0 {
		t.Fatalf("Rasterize calls = %d, want 0", ras.calls)
	}
	if len(c.States()) != 0 {
		t.Errorf("States() = %v, want empty", c.States())
	}
}

func TestDropRevokesEveryBucket(t *testing.T) {
	ras := &fakeRasterizer{}
	c := NewCache(ras, nil)
	c.Ensure(key(1, 64), svgOK("a"), nil)
	c.Ensure(key(1, 128), svgOK("b"), nil)
	c.Ensure(Key{TileID: "t2", Bytes: 1, Bucket: 64}, svgOK("c"), nil)
	a := ras.resolve(0)
	b := ras.resolve(0)
	other := ras.resolve(0)

	c.Drop("t1")
	if !a.revoked || !b.revoked {
		t.Error("Drop must revoke every bucket of the dropped tile")
	}
	if other.revoked {
		t.Error("Drop must leave another tile's raster alone")
	}
	if _, ok := c.States()["t1"]; ok {
		t.Errorf("States() = %v, want t1 gone", c.States())
	}
	c.Drop("t1") // idempotent
}

func TestLateResultAfterDropIsRevoked(t *testing.T) {
	ras := &fakeRasterizer{}
	c := NewCache(ras, nil)
	c.Ensure(key(1, 64), svgOK("a"), nil)
	c.Drop("t1")
	r := ras.resolve(0)
	if !r.revoked {
		t.Error("a raster landing after Drop must be revoked, not leaked")
	}
	if len(c.States()) != 0 {
		t.Errorf("States() = %v, want empty", c.States())
	}
}

// A zoom that crosses into a bucket with no raster yet keeps drawing the
// document from the nearest ready bucket of the same bytes, never raw
// source and never other bytes' picture.
func TestStandInAcrossBucketsNeverAcrossBytes(t *testing.T) {
	ras := &fakeRasterizer{}
	c := NewCache(ras, nil)
	c.Ensure(key(1, 128), svgOK("v1@128"), nil)
	c.Ensure(key(1, 320), svgOK("v1@320"), nil)
	ras.resolve(0)
	ras.resolve(0)

	r, w, ok := c.Ensure(key(1, 192), svgOK("v1@192"), nil)
	if !ok || r.(*fakeRaster).svg != "v1@128" || w.Bucket != 128 {
		t.Fatalf("in flight at 192: %v %v %v, want the nearest ready bucket, 128", r, w, ok)
	}
	if r, w, ok := c.Ensure(key(1, 192), svgOK("v1@192"), nil); !ok || w.Bucket != 128 || r.(*fakeRaster).svg != "v1@128" {
		t.Fatalf("second draw in flight: %v %v %v, want the stand-in again", r, w, ok)
	}
	if ras.calls != 3 {
		t.Errorf("Rasterize calls = %d, want 3: a stand-in does not re-ask", ras.calls)
	}
	ras.resolve(0)
	if r, w, ok := c.Ensure(key(1, 192), svgOK("v1@192"), nil); !ok || w.Bucket != 192 || r.(*fakeRaster).svg != "v1@192" {
		t.Fatalf("landed: %v %v %v, want 192's own raster", r, w, ok)
	}

	// New bytes: the old bytes' buckets are no stand-in.
	if r, _, ok := c.Ensure(key(2, 256), svgOK("v2@256"), nil); ok {
		t.Fatalf("v2 in flight served %v: a stand-in crosses bytes only in its own slot", r.(*fakeRaster).svg)
	}
	ras.resolve(0)
	if r, w, ok := c.Ensure(key(2, 128), svgOK("v2@128"), nil); !ok || w.Bucket != 256 || r.(*fakeRaster).svg != "v2@256" {
		t.Fatalf("v2 at 128 in flight: %v %v %v, want v2's 256", r, w, ok)
	}

	// A theme change is a different picture too.
	other := key(2, 128)
	other.Theme = "light"
	if _, _, ok := c.Ensure(other, svgOK("light"), nil); ok {
		t.Error("a stand-in must never cross themes")
	}
}

// A content zoom keeps drawing the document from the scale it was made at
// until the new scale's raster lands, which then answers alone.
func TestStandInAcrossScales(t *testing.T) {
	ras := &fakeRasterizer{}
	c := NewCache(ras, nil)
	c.Ensure(key(1, 128), svgOK("x1"), nil)
	ras.resolve(0)
	zoomed := key(1, 128)
	zoomed.Scale = 1.21
	if r, made, ok := c.Ensure(zoomed, svgOK("x1.21"), nil); !ok || made != key(1, 128) || r.(*fakeRaster).svg != "x1" {
		t.Fatalf("in flight at 1.21: %v %+v %v, want the first scale's raster standing in", r, made, ok)
	}
	ras.resolve(0)
	if r, made, ok := c.Ensure(zoomed, svgOK("x1.21"), nil); !ok || made != zoomed || r.(*fakeRaster).svg != "x1.21" {
		t.Fatalf("landed: %v %+v %v, want 1.21's own raster", r, made, ok)
	}
}

// A failed key paints raw source and says so; it does not hide behind a
// neighbouring bucket.
func TestFailedKeyGetsNoStandIn(t *testing.T) {
	ras := &fakeRasterizer{}
	c := NewCache(ras, nil)
	c.Ensure(key(1, 128), svgOK("a"), nil)
	ras.resolve(0)
	c.Ensure(key(1, 192), svgOK("b"), nil)
	ras.fail(0)
	if _, _, ok := c.Ensure(key(1, 192), svgOK("b"), nil); ok {
		t.Error("a failed key answered with a stand-in")
	}
}

func TestStandInTieGoesToTheNarrower(t *testing.T) {
	ras := &fakeRasterizer{}
	c := NewCache(ras, nil)
	c.Ensure(key(1, 128), svgOK("128"), nil)
	c.Ensure(key(1, 256), svgOK("256"), nil)
	ras.resolve(0)
	ras.resolve(0)
	if _, w, ok := c.Ensure(key(1, 192), svgOK("192"), nil); !ok || w.Bucket != 128 {
		t.Errorf("tie: width %v ok %v, want 128, which cannot clip", w, ok)
	}
}

// Typing moves the bytes on every keystroke, so a preview rasterizes again for
// each. Until the new picture lands, the slot's last picture stands in, and
// never longer: the landing or the failure retires it. Without it, a preview of a
// document being typed elsewhere would flash raw source per keystroke.
func TestASlotsLastPictureStandsInOnlyWhileItsSuccessorIsInFlight(t *testing.T) {
	ras := &fakeRasterizer{}
	c := NewCache(ras, nil)
	c.Ensure(key(1, 128), svgOK("v1"), nil)
	v1 := ras.resolve(0)

	if r, w, ok := c.Ensure(key(2, 128), svgOK("v2"), nil); !ok || w.Bucket != 128 || r != v1 {
		t.Fatalf("v2 in flight: %v %v %v, want v1 standing in", r, w, ok)
	}
	// A third edit before the second lands keeps the last landed picture.
	if r, _, ok := c.Ensure(key(3, 128), svgOK("v3"), nil); !ok || r != v1 {
		t.Fatalf("v3 in flight over v2 in flight: %v %v, want v1 still", r, ok)
	}
	if v1.revoked {
		t.Fatal("the standing-in picture was revoked while it stands in")
	}
	ras.resolve(0) // v2 lands late: superseded
	if r, _, ok := c.Ensure(key(3, 128), svgOK("v3"), nil); !ok || r != v1 {
		t.Fatalf("after the superseded v2 landed: %v %v, want v1 until v3 lands", r, ok)
	}
	v3 := ras.resolve(0)
	if r, _, ok := c.Ensure(key(3, 128), svgOK("v3"), nil); !ok || r != v3 {
		t.Fatalf("v3 landed: %v %v, want v3", r, ok)
	}
	if !v1.revoked {
		t.Error("the stand-in outlived its successor's landing")
	}

	// A failure retires the stand-in too: the preview says raw, not old bytes.
	c.Ensure(key(4, 128), svgOK("v4"), nil)
	ras.fail(0)
	if r, _, ok := c.Ensure(key(4, 128), svgOK("v4"), nil); ok {
		t.Fatalf("v4 failed and %v stood in", r.(*fakeRaster).svg)
	}
	if !v3.revoked {
		t.Error("the stand-in outlived its successor's failure")
	}

	// Another theme is another picture, never a stand-in.
	c.Ensure(key(5, 128), svgOK("v5"), nil)
	ras.resolve(0)
	other := key(6, 128)
	other.Theme = "light"
	if _, _, ok := c.Ensure(other, svgOK("light"), nil); ok {
		t.Error("a stand-in crossed themes")
	}
}

// Held counts the rasters loaded now and their bytes; a dropped tile holds
// none.
func TestHeldCountsLoadedRasters(t *testing.T) {
	ras := &fakeRasterizer{}
	c := NewCache(ras, nil)
	c.Ensure(key(1, 64), svgOK("<svg/>"), nil)
	if n, _ := c.Held(); n != 0 {
		t.Errorf("before a raster, held %d", n)
	}
	ras.resolve(0)
	if n, b := c.Held(); n != 1 || b != len("<svg/>") {
		t.Errorf("held %d rasters of %d bytes, want 1 of %d", n, b, len("<svg/>"))
	}
	c.Drop("t1")
	if n, b := c.Held(); n != 0 || b != 0 {
		t.Errorf("after a drop, held %d rasters of %d bytes", n, b)
	}
}

// paintOf is one paint that draws each key, then ends.
func paintOf(c *Cache, keys ...Key) {
	for _, k := range keys {
		c.Ensure(k, svgOK(k.TileID+"-"+string(rune('a'+int(k.Bucket)%26))), nil)
	}
	c.EndPaint()
}

func tileKey(id string, bucket float64) Key { return Key{TileID: id, Bytes: 1, Bucket: bucket} }

// A paint keeps the pictures it drew, and of the rest the most recently
// drawn while their bytes fit the allowance; a dropped one is revoked and
// made again from the text when its tile is next drawn (Joe, 2026-12-18:
// "why wouldn't we just cache the *contents* and render on demand?").
func TestAPaintKeepsWhatItDrewAndTheAllowance(t *testing.T) {
	ras := &fakeRasterizer{}
	c := NewCache(ras, nil)
	c.allow = 2 // two shed pictures' bytes (fakeRaster.Bytes)
	a, b, d, e := tileKey("tA", 64), tileKey("tB", 64), tileKey("tD", 64), tileKey("tE", 64)
	paintOf(c, a)
	paintOf(c, b)
	paintOf(c, d)
	got := map[string]*fakeRaster{}
	for len(ras.pending) > 0 {
		r := ras.resolve(0)
		got[r.svg[:2]] = r
	}
	// e alone is drawn now: of a, b and d the two most recent stay.
	paintOf(c, e)
	if !got["tA"].revoked {
		t.Error("the least recently drawn picture past the allowance is kept")
	}
	if got["tB"].revoked || got["tD"].revoked {
		t.Error("a picture within the allowance was dropped")
	}
	if st := c.States(); st["tA"].Ready || !st["tB"].Ready || !st["tD"].Ready {
		t.Errorf("states after the paint: %+v", st)
	}
	calls := ras.calls
	paintOf(c, a)
	if ras.calls != calls+1 {
		t.Error("a dropped picture is not made again when its tile is drawn")
	}
	// What a paint draws is kept whatever the allowance.
	c.allow = 0
	ras.resolve(len(ras.pending) - 1)
	paintOf(c, a, b)
	if st := c.States(); !st["tA"].Ready || !st["tB"].Ready || st["tD"].Ready {
		t.Errorf("with no allowance a paint keeps only what it drew: %+v", st)
	}
}

// A tile's other width buckets are the first to go once the bucket it is
// drawn at is ready, before a less recently drawn tile, and not before it is
// ready: until then the nearest one stands in, so a zoom across a bucket
// never shows raw source. A tile drawn at two widths in one paint, in two
// panes, keeps both.
func TestOtherBucketsGoOnceTheCurrentIsReady(t *testing.T) {
	ras := &fakeRasterizer{}
	c := NewCache(ras, nil)
	c.allow = 1 // one shed picture's bytes
	paintOf(c, tileKey("tB", 64))
	other := ras.resolve(0)
	paintOf(c, tileKey("tA", 64))
	old := ras.resolve(0)
	r, made, ok := c.Ensure(tileKey("tA", 72), svgOK("tA-72"), nil)
	c.EndPaint()
	if !ok || r != Raster(old) || made.Bucket != 64 || old.revoked {
		t.Fatal("the drawn bucket's stand-in was dropped while its successor rasterizes")
	}
	ras.resolve(0)
	paintOf(c, tileKey("tA", 72))
	if !old.revoked || other.revoked {
		t.Error("another bucket of a tile on screen outlived a less recent tile")
	}
	if n, _ := c.Held(); n != 2 {
		t.Errorf("held %d rasters, want the drawn bucket's and the other tile's", n)
	}
	c.allow = 0
	paintOf(c, tileKey("tA", 72), tileKey("tA", 91))
	ras.resolve(0)
	paintOf(c, tileKey("tA", 72), tileKey("tA", 91))
	if n, _ := c.Held(); n != 2 {
		t.Errorf("a tile drawn at two widths in one paint holds %d rasters, want 2", n)
	}
}

// A raster the paint did not draw sheds all but what draws it where it was
// drawn, so the allowance holds many; one asked to draw what it no longer
// holds is made again, standing in until its successor lands.
func TestARasterOffScreenShedsAndIsRemadeWhenItNoLongerFits(t *testing.T) {
	ras := &fakeRasterizer{}
	c := NewCache(ras, nil)
	a, b := tileKey("tA", 64), tileKey("tB", 64)
	paintOf(c, a, b)
	ra, rb := ras.resolve(0), ras.resolve(0)
	paintOf(c, a, b)
	paintOf(c, a)
	if ra.shed || !rb.shed || rb.revoked {
		t.Fatalf("after a paint drew a alone: a shed %v, b shed %v, b revoked %v", ra.shed, rb.shed, rb.revoked)
	}
	if r, _, ok := c.Ensure(b, svgOK("tB-m"), nil); !ok || r != Raster(rb) {
		t.Fatal("a shed raster within the allowance is not drawn again")
	}
	calls := ras.calls
	c.Remake(b)
	c.EndPaint()
	r, made, ok := c.Ensure(b, svgOK("tB-m"), nil)
	if ras.calls != calls+1 || !ok || r != Raster(rb) || made != b {
		t.Fatalf("a remade raster: %d calls, stand-in %v %v %+v", ras.calls-calls, r == Raster(rb), ok, made)
	}
	c.Remake(b) // the stand-in asked again while its successor runs starts nothing
	if r, _, _ := c.Ensure(b, svgOK("tB-m"), nil); ras.calls != calls+1 || r != Raster(rb) {
		t.Error("a raster being remade was remade again")
	}
	fresh := ras.resolve(0)
	if r, _, _ := c.Ensure(b, svgOK("tB-m"), nil); r != Raster(fresh) || !rb.revoked {
		t.Error("the remade raster did not replace the shed one")
	}
}

// A paint builds pictures until the budget is spent; a miss past it stands
// in, the paint ends owing a paint, and the next one builds it. An edited
// tile whose build waits keeps showing its last picture.
func TestABuildPastTheBudgetWaitsForALaterPaint(t *testing.T) {
	ras := &fakeRasterizer{}
	c := NewCache(ras, nil)
	now := 0.0
	c.SetBuildBudget(func() float64 { return now }, 5)
	build := func(s string) func() (string, bool) {
		return func() (string, bool) { now += 3; return s, true }
	}
	c.Ensure(tileKey("tA", 64), build("a"), nil)
	c.Ensure(tileKey("tB", 64), build("b"), nil)
	if _, _, ok := c.Ensure(tileKey("tC", 64), build("c"), nil); ok || ras.calls != 2 {
		t.Fatalf("%d builds in a paint whose budget two spent, stand-in %v", ras.calls, ok)
	}
	if !c.EndPaint() {
		t.Fatal("a paint that left a build waiting does not ask for another")
	}
	c.Ensure(tileKey("tC", 64), build("c"), nil)
	if ras.calls != 3 {
		t.Fatalf("the next paint built %d, want the one left waiting", ras.calls-2)
	}
	if c.EndPaint() {
		t.Error("a paint that built everything it asked for asks for another")
	}
	ra := ras.resolve(0)
	edited := tileKey("tA", 64)
	edited.Bytes = 2
	c.Ensure(tileKey("tX", 64), build("x"), nil)
	c.Ensure(tileKey("tY", 64), build("y"), nil)
	if r, _, ok := c.Ensure(edited, build("a2"), nil); !ok || r != Raster(ra) {
		t.Error("an edited tile whose build waits does not show its last picture")
	}
}
