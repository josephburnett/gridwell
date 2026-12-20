package traceevent

import (
	"runtime"
	"sort"
	"strconv"

	"github.com/josephburnett/gridwell/client/trace"
)

// Totals is what the page did since boot, kept where each thing happens so
// the stats record reads it without a walk.
type Totals struct {
	Paints     int
	PaintMs    float64
	SlowestMs  float64
	SlowestWhy string
	LongTasks  int
	LongTaskMs float64
	// FirstPaintMs is when the first paint ended, in ms since the page's
	// time origin, the end of the startup Boot begins.
	FirstPaintMs float64
	// ShellMirror is the page's own encodes; URLMirror is main's, told with
	// each frame it sends.
	ShellMirror, URLMirror Mirror
	// PreviewPosts and PreviewSkips are the captures for a row's preview,
	// posted to the node and not; see Capture.
	PreviewPosts, PreviewSkips int
}

// Capture tallies one capture of a live surface for its row's preview and
// answers its record: why it was taken, its ms and JPEG bytes, and whether
// it was posted, which it is when the close keeps it and it has a frame. A
// posted one lands as the node's SetTile span carrying preview.
func (t *Totals) Capture(paneID, tileID, why string, ms float64, bytes int, kept bool) Event {
	kind, msg := "capture", "posted to the node"
	skipped := map[bool]string{true: SkipNoFrame, false: SkipNotKept}[kept]
	if kept && bytes > 0 {
		skipped = ""
	}
	if skipped != "" {
		t.PreviewSkips++
		kind, msg = "skip", skipped
	} else {
		t.PreviewPosts++
	}
	return Event{Src: SrcPreview, Kind: kind, Msg: msg, KV: kv("pane", paneID, "tile", tileID, "why", why,
		"ms", strconv.FormatFloat(ms, 'f', 1, 64), "bytes", strconv.Itoa(bytes))}
}

// Mirror is a mirror's frames: how many, their ms, the longest and their
// JPEG bytes, per live surface and in the page's totals.
type Mirror struct {
	Frames    int
	Ms, MaxMs float64
	Bytes     int
}

// Add tallies one frame.
func (m *Mirror) Add(ms float64, bytes int) {
	m.Frames++
	m.Ms += ms
	m.MaxMs = max(m.MaxMs, ms)
	m.Bytes += bytes
}

// pairs is the mirror's keys, each under prefix.
func (m Mirror) pairs(prefix string) []string {
	ms := func(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }
	return []string{prefix + "frames", strconv.Itoa(m.Frames), prefix + "ms", ms(m.Ms),
		prefix + "max_ms", ms(m.MaxMs), prefix + "bytes", strconv.Itoa(m.Bytes)}
}

// Paint tallies one paint, ended at at, and answers its record
// (DrawAsks.Drawn); the first's carries first_ms, when it ended.
func (t *Totals) Paint(f DrawAsks, ms, at float64) Event {
	t.Paints++
	t.PaintMs += ms
	if ms > t.SlowestMs {
		t.SlowestMs, t.SlowestWhy = ms, f.why
	}
	e := f.Drawn(ms)
	if t.Paints == 1 {
		t.FirstPaintMs = at
		e.KV["first_ms"] = strconv.FormatFloat(at, 'f', 0, 64)
	}
	return e
}

// LongTask tallies one task the browser says blocked the page past 50 ms and
// answers its record, perf/longtask: its ms, and during, the record the page
// had made by the time it ended (trace.Client.KindAt).
func (t *Totals) LongTask(ms float64, during string) Event {
	t.LongTasks++
	t.LongTaskMs += ms
	return Event{Src: "perf", Kind: "longtask", Msg: "a task blocked the page",
		KV: kv("ms", strconv.FormatFloat(ms, 'f', 0, 64), "during", during)}
}

// Held is one cache's entries and the bytes they hold.
type Held struct{ N, Bytes int }

// Stats is what the page holds and has done since boot, taken at a moment the
// page is told of (a dump's hand-over, the page unloading), never on a clock.
type Stats struct {
	WasmBytes  int
	Mem        runtime.MemStats
	Held       map[string]Held
	OneShots   int
	URLViews   int
	ShellViews int
	Calls      trace.Totals
	Totals     Totals
}

// Record is the stats record, kind stats: one key per number, a cache's
// as <name>_n and <name>_bytes.
func (s Stats) Record(why string) Event {
	i := strconv.Itoa
	u := func(v uint64) string { return strconv.FormatUint(v, 10) }
	ms := func(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }
	pairs := []string{"at", why, "wasm_bytes", i(s.WasmBytes),
		"heap_alloc", u(s.Mem.HeapAlloc), "heap_sys", u(s.Mem.HeapSys),
		"gc", u(uint64(s.Mem.NumGC)), "gc_pause_ms", ms(float64(s.Mem.PauseTotalNs) / 1e6),
		"oneshots", i(s.OneShots), "url_views", i(s.URLViews), "shell_views", i(s.ShellViews),
		"calls", i(s.Calls.Calls), "calls_open", i(s.Calls.Open), "calls_peak", i(s.Calls.PeakOpen),
		"dropped", i(s.Calls.Dropped), "paints", i(s.Totals.Paints), "paint_ms", ms(s.Totals.PaintMs),
		"slowest_ms", ms(s.Totals.SlowestMs), "slowest_why", s.Totals.SlowestWhy,
		"longtasks", i(s.Totals.LongTasks), "longtask_ms", ms(s.Totals.LongTaskMs),
		"first_paint_ms", ms(s.Totals.FirstPaintMs),
		"preview_posts", i(s.Totals.PreviewPosts), "preview_skips", i(s.Totals.PreviewSkips)}
	pairs = append(pairs, s.Totals.ShellMirror.pairs("shell_mirror_")...)
	pairs = append(pairs, s.Totals.URLMirror.pairs("url_mirror_")...)
	names := make([]string, 0, len(s.Held))
	for n := range s.Held {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		pairs = append(pairs, n+"_n", i(s.Held[n].N), n+"_bytes", i(s.Held[n].Bytes))
	}
	return Event{Src: "client", Kind: "stats", Msg: "what the page holds at " + why, KV: kv(pairs...)}
}
