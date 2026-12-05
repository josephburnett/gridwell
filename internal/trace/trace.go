// Package trace is the node's always-on diagnostic sink: a fixed ring of
// records in memory, one total order, written out on request. The record and
// the API's shape are api/tracewire, which both ends read.
//
// It holds no node fact — nothing reads it back, deleting it loses nothing the
// user owns — which is why Default is a package-level ring the way log's
// output is: every layer of the node emits, and plumbing a handle through them
// all would buy nothing but the plumbing. A test that needs its own order
// calls New.
package trace

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/api/tracewire"
)

// NodeCapacity is about 40 minutes of a busy session, one record per draw.
// The slots are 5.6 MB from boot; each points at a msg capped at MaxMsg and a
// small kv, typically a few hundred bytes, so a full ring is tens of MB and
// at most about 75 MB.
const NodeCapacity = 50000

// Ring is a fixed-size circular buffer of records. Emit overwrites the oldest.
type Ring struct {
	mu   sync.Mutex
	buf  []tracewire.Record
	next int    // where the next record lands
	n    int    // records held, up to len(buf)
	seq  uint64 // the one total order
	now  func() time.Time
	held map[serial]bool // the sent records the ring holds
}

// serial names a sent record (tracewire.Record.CS) across its sender's posts.
type serial struct {
	cid string
	cs  uint64
}

// New returns a ring of capacity records. A capacity below one holds one.
func New(capacity int) *Ring {
	if capacity < 1 {
		capacity = 1
	}
	return &Ring{buf: make([]tracewire.Record, capacity), now: time.Now, held: map[serial]bool{}}
}

// def is the node's ring; see the package comment.
var def = New(NodeCapacity)

// Emit stamps a node record onto the default ring.
func Emit(src, kind, msg string, kv map[string]string) {
	def.Emit(tracewire.Record{Origin: tracewire.OriginNode, Src: src, Kind: kind, Msg: msg, KV: kv})
}

type requestKey struct{}

// WithRequest is ctx carrying the request id of the call it serves
// (tracewire.RequestHeader), which a connection's call forwards (dial).
func WithRequest(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestKey{}, id)
}

// RequestOf is the request id ctx carries, "" for none.
func RequestOf(ctx context.Context) string {
	id, _ := ctx.Value(requestKey{}).(string)
	return id
}

// Default is the node's one ring: what the API dumps and every Emit above
// lands in.
func Default() *Ring { return def }

// Emit stamps seq and t onto rec and appends it. It takes a mutex and writes a
// slot: nothing here may block a caller on the node's write path.
func (r *Ring) Emit(rec tracewire.Record) {
	rec.T = r.now().UTC().UnixMilli()
	r.put(rec)
}

// put stamps seq onto rec, whose T is already set, and appends it, unless
// the ring already holds it under its sender's serial.
func (r *Ring) put(rec tracewire.Record) bool {
	if rec.Origin == "" {
		rec.Origin = tracewire.OriginNode
	}
	rec = scrub(rec)
	rec.Msg = capMsg(rec.Msg)
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := (serial{rec.CID, rec.CS}); rec.CS > 0 {
		if r.held[s] {
			return false
		}
		r.held[s] = true
	}
	delete(r.held, serial{r.buf[r.next].CID, r.buf[r.next].CS})
	r.seq++
	rec.Seq = r.seq
	r.buf[r.next] = rec
	r.next = (r.next + 1) % len(r.buf)
	if r.n < len(r.buf) {
		r.n++
	}
	return true
}

// Snapshot is every record the ring still holds, oldest seq first.
func (r *Ring) Snapshot() []tracewire.Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]tracewire.Record, 0, r.n)
	start := (r.next - r.n + len(r.buf)) % len(r.buf)
	for i := 0; i < r.n; i++ {
		out = append(out, r.buf[(start+i)%len(r.buf)])
	}
	return out
}

// Ingest reads JSON lines — records without seq or t — and appends each one
// the ring does not already hold (tracewire.Record.CS); n counts those.
// sent is the sender's clock at the post (tracewire.ClockHeader), zero when it
// named none. A record's t is its CT moved by receipt minus sent; without a
// sent or a CT, it is receipt time. A malformed line stops the read
// with its line number, and every good line before it is already in the
// ring: a sender that garbles one record still gets the rest of its gesture
// traced.
func (r *Ring) Ingest(in io.Reader, sent int64) (n int, err error) {
	received := r.now().UTC().UnixMilli()
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if text == "" {
			continue
		}
		var rec tracewire.Record
		if err := json.Unmarshal([]byte(text), &rec); err != nil {
			return n, fmt.Errorf("line %d: %w", line, err)
		}
		rec.Origin = senderOrigin(rec.Origin)
		rec.T = received
		if sent > 0 && rec.CT > 0 {
			rec.T = rec.CT + received - sent
		}
		if r.put(rec) {
			n++
		}
	}
	if err := sc.Err(); err != nil {
		return n, err
	}
	return n, nil
}

// senderOrigin is what a sender may call itself. Anything else, "node"
// included, reads as the client: a record that came through the API did not
// come from the node.
func senderOrigin(origin string) string {
	if origin == tracewire.OriginElectron {
		return tracewire.OriginElectron
	}
	return tracewire.OriginClient
}

// DumpName is the file a dump lands in: the time, then the build that wrote
// the ring, so a dump names its version before it is opened. No stamp, no
// suffix.
func DumpName(now time.Time, commit string) string {
	name := "trace-" + now.UTC().Format("20060102-150405")
	if short := tracewire.ShortCommit(commit); short != "" {
		name += "-" + short
	}
	return name + ".jsonl"
}

// Dump writes the ring to <dir>/DumpName in seq order, then tail stamped now,
// and returns the absolute path. The ring is not cleared: a dump is a reading,
// not a handover. tail is not the ring's, so it has no seq: one past the
// ring's last would also name the ring's next record.
func (r *Ring) Dump(dir string, now time.Time, tail ...tracewire.Record) (path string, n int, err error) {
	if dir == "" {
		return "", 0, fmt.Errorf("trace: no dump directory")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, err
	}
	path, err = filepath.Abs(filepath.Join(dir, DumpName(now, tracewire.BuildCommit())))
	if err != nil {
		return "", 0, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", 0, err
	}
	w := bufio.NewWriter(f)
	records := r.Snapshot()
	for _, rec := range tail {
		rec.T = now.UTC().UnixMilli()
		records = append(records, rec)
	}
	for _, rec := range records {
		blob, err := json.Marshal(rec)
		if err != nil {
			f.Close()
			return "", 0, err
		}
		w.Write(blob)
		w.WriteByte('\n')
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return "", 0, err
	}
	if err := f.Close(); err != nil {
		return "", 0, err
	}
	return path, len(records), nil
}

// ConfigRecords is the file at path as tracewire.SrcConfig records: its
// bytes in chunks of at most MaxMsg, or the one reason it could not be read.
func ConfigRecords(path string) []tracewire.Record {
	rec := tracewire.Record{Origin: tracewire.OriginNode, Src: tracewire.SrcConfig, Kind: tracewire.KindConfigUnread}
	blob, err := os.ReadFile(path)
	if err == nil && !utf8.Valid(blob) {
		// A msg is a JSON string, which cannot carry a byte that is not UTF-8.
		err = fmt.Errorf("%s: not UTF-8", path)
	}
	if err != nil {
		rec.Msg = capMsg(err.Error())
		return []tracewire.Record{rec}
	}
	rec.Kind = tracewire.KindConfigChunk
	var out []tracewire.Record
	for rest := string(blob); len(out) == 0 || rest != ""; rest = rest[len(rec.Msg):] {
		rec.Msg, rec.KV = capMsg(rest), map[string]string{"i": strconv.Itoa(len(out))}
		out = append(out, rec)
	}
	return out
}

// contentToken reads any file on the host and a dump is handed to others, so
// put cuts it from every page url (rpc.PageURL), whoever spelled the record.
var contentToken = regexp.MustCompile(regexp.QuoteMeta(rpc.ContentPath) + `[0-9a-f]{64}/`)

func scrub(rec tracewire.Record) tracewire.Record {
	rec.Msg = contentToken.ReplaceAllLiteralString(rec.Msg, rpc.ContentPath)
	// The emitter's map is its own, so a change goes on a copy.
	var kv map[string]string
	for k, v := range rec.KV {
		if cut := contentToken.ReplaceAllLiteralString(v, rpc.ContentPath); cut != v {
			if kv == nil {
				kv = maps.Clone(rec.KV)
			}
			kv[k] = cut
		}
	}
	if kv != nil {
		rec.KV = kv
	}
	return rec
}

// capMsg truncates to tracewire.MaxMsg, dropping a rune the cut split so the
// line stays valid UTF-8.
func capMsg(msg string) string {
	if len(msg) <= tracewire.MaxMsg {
		return msg
	}
	msg = msg[:tracewire.MaxMsg]
	for len(msg) > 0 && !utf8.ValidString(msg) {
		msg = msg[:len(msg)-1]
	}
	return msg
}

// LogWriter turns each line written to it into a node record, so every
// log.Printf on the node lands in the ring without a second spelling at the
// call site.
func LogWriter(r *Ring) io.Writer { return lineWriter{r, tracewire.OriginNode, "log"} }

type lineWriter struct {
	r      *Ring
	origin string
	src    string
}

func (w lineWriter) Write(p []byte) (int, error) {
	for _, line := range strings.Split(string(p), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			w.r.Emit(tracewire.Record{Origin: w.origin, Src: w.src, Kind: "log", Msg: line})
		}
	}
	return len(p), nil
}

// NodeStats is what the node holds at a dump: its goroutines and heap, the
// sizes of its files by name, and the event streams and sessions open.
type NodeStats struct {
	Goroutines        int
	Mem               runtime.MemStats
	Files             map[string]int64
	Streams, Sessions int
}

// Record is the node's stats record, node/stats, appended after the ring's as
// server.yaml is; a file's size is <name>_bytes, 0 when it is absent.
func (s NodeStats) Record() tracewire.Record {
	i := func(v int64) string { return strconv.FormatInt(v, 10) }
	kv := map[string]string{"goroutines": strconv.Itoa(s.Goroutines),
		"heap_alloc": strconv.FormatUint(s.Mem.HeapAlloc, 10), "heap_sys": strconv.FormatUint(s.Mem.HeapSys, 10),
		"gc": i(int64(s.Mem.NumGC)), "streams": strconv.Itoa(s.Streams), "sessions": strconv.Itoa(s.Sessions)}
	for name, size := range s.Files {
		kv[name+"_bytes"] = i(size)
	}
	return tracewire.Record{Origin: tracewire.OriginNode, Src: "node", Kind: "stats", Msg: "what the node holds at dump", KV: kv}
}
