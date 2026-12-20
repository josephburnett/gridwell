package traceevent

import (
	"testing"

	"github.com/josephburnett/gridwell/client/trace"
)

// The totals keep the slowest paint with its reason, and every paint is still
// its own record.
func TestTotalsKeepTheSlowestPaintAndItsReason(t *testing.T) {
	var tot Totals
	first := tot.Paint(DrawNow(WhyPress), 4, 812)
	var f DrawAsks
	f.Ask(WhyWheel)
	e := tot.Paint(f.Take(), 9.5, 900)
	tot.Paint(DrawNow(WhyDrop), 2, 950)
	if e.Kind != "draw" || e.Msg != WhyWheel {
		t.Errorf("the paint's record reads %+v", e)
	}
	if first.KV["first_ms"] != "812" || e.KV["first_ms"] != "" || tot.FirstPaintMs != 812 {
		t.Errorf("the first paint reads %v and the second %v", first.KV, e.KV)
	}
	if tot.Paints != 3 || tot.PaintMs != 15.5 || tot.SlowestMs != 9.5 || tot.SlowestWhy != WhyWheel {
		t.Errorf("totals %+v, want 3 paints of 15.5 ms, the slowest the wheel's 9.5", tot)
	}
}

// The stats record carries every number under its own key, a cache's under
// its name, zeros included, so a reader can tell none from unknown.
func TestStatsRecordNamesEveryNumber(t *testing.T) {
	s := Stats{WasmBytes: 1 << 20, OneShots: 3,
		Held:   map[string]Held{"bodies": {N: 2, Bytes: 40}, "grids": {N: 1}},
		Calls:  trace.Totals{Calls: 9, Open: 1, PeakOpen: 4},
		Totals: Totals{Paints: 5, SlowestWhy: WhyPress, SlowestMs: 12}}
	s.Mem.HeapAlloc, s.Mem.PauseTotalNs = 2048, 1.5e6
	e := s.Record("dump")
	if e.Src != "client" || e.Kind != "stats" {
		t.Fatalf("the record is %s/%s", e.Src, e.Kind)
	}
	for k, want := range map[string]string{"at": "dump", "wasm_bytes": "1048576", "heap_alloc": "2048",
		"gc_pause_ms": "1.5", "oneshots": "3", "url_views": "0", "calls": "9", "calls_open": "1",
		"calls_peak": "4", "paints": "5", "slowest_ms": "12.0", "slowest_why": WhyPress,
		"bodies_n": "2", "bodies_bytes": "40", "grids_n": "1", "grids_bytes": "0", "longtasks": "0"} {
		if e.KV[k] != want {
			t.Errorf("kv %s = %q, want %q", k, e.KV[k], want)
		}
	}
}

// A long task is its own record and counts in the totals.
func TestALongTaskIsRecordedAndCounted(t *testing.T) {
	var tot Totals
	tot.LongTask(60, "render/draw")
	e := tot.LongTask(1200, "")
	if e.Src != "perf" || e.Kind != "longtask" || e.KV["ms"] != "1200" {
		t.Errorf("the record reads %+v", e)
	}
	if _, ok := e.KV["during"]; ok {
		t.Error("a task with no record before it names one")
	}
	if tot.LongTasks != 2 || tot.LongTaskMs != 1260 {
		t.Errorf("totals %+v, want 2 tasks of 1260 ms", tot)
	}
}

// A terminal's mirror frames are tallied on its end record and in the page's
// totals, under their own keys.
func TestMirrorFramesAreTallied(t *testing.T) {
	var m Mirror
	m.Add(3, 1000)
	m.Add(7.5, 2000)
	e := ShellClose("p1", "t7abcde", false, ShellWork{Mirror: m, Written: 512})
	for k, want := range map[string]string{"written_bytes": "512", "mirror_frames": "2", "mirror_ms": "10.5", "mirror_max_ms": "7.5", "mirror_bytes": "3000"} {
		if e.KV[k] != want {
			t.Errorf("close kv %s = %q, want %q", k, e.KV[k], want)
		}
	}
	s := Stats{Totals: Totals{ShellMirror: m}}.Record("dump")
	if s.KV["shell_mirror_frames"] != "2" || s.KV["url_mirror_frames"] != "0" || s.KV["shell_mirror_bytes"] != "3000" {
		t.Errorf("stats kv %v", s.KV)
	}
}

// A capture for a row's preview is one record naming why it was taken, its
// ms and bytes, and whether it was posted, and the stats count both kinds.
func TestACaptureIsRecordedAndCounted(t *testing.T) {
	var tot Totals
	e := tot.Capture("p1", "n/5", CaptureAscent, 12.34, 2048, true)
	if e.Src != SrcPreview || e.Kind != "capture" || e.KV["why"] != "ascent" || e.KV["ms"] != "12.3" || e.KV["bytes"] != "2048" || e.KV["tile"] != "n/5" {
		t.Errorf("posted = %+v", e)
	}
	e = tot.Capture("p1", "n/6", CaptureUnload, 0, 0, true)
	if e.Kind != "skip" || e.Msg != SkipNoFrame || e.KV["bytes"] != "0" {
		t.Errorf("no frame = %+v", e)
	}
	if e = tot.Capture("p1", "n/7", CaptureAscent, 1, 10, false); e.Kind != "skip" || e.Msg != SkipNotKept {
		t.Errorf("not kept = %+v", e)
	}
	s := Stats{Totals: tot}.Record("dump")
	if s.KV["preview_posts"] != "1" || s.KV["preview_skips"] != "2" {
		t.Errorf("stats kv %v", s.KV)
	}
}
