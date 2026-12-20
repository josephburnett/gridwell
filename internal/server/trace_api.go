package server

// The /trace API: the node's diagnostic ring, on the gated browser mux
// beside /shell. A client posts its own records as JSON lines and a dump
// writes the whole ring, then the node's stats and server.yaml, to ~/.gridwell/dumps. Nothing here
// is a node fact — the ring answers no read, survives no restart, and dumping
// does not clear it.

import (
	"encoding/json"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"time"

	"github.com/josephburnett/gridwell/api/tracewire"
	"github.com/josephburnett/gridwell/internal/config"
	"github.com/josephburnett/gridwell/internal/trace"
)

// traceAPI ingests JSON lines from the client. A malformed line is a 400
// naming its line number, and every good line before it is already in the
// ring: a sender that garbles one record still gets the rest of its gesture.
func (s *Server) traceAPI() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			refusedWeb(tracewire.Path, http.StatusMethodNotAllowed, "method "+r.Method, nil)
			http.Error(w, "trace: POST only", http.StatusMethodNotAllowed)
			return
		}
		var sent int64
		if h := r.Header.Get(tracewire.ClockHeader); h != "" {
			var err error
			if sent, err = strconv.ParseInt(h, 10, 64); err != nil {
				refusedWeb(tracewire.Path, http.StatusBadRequest, tracewire.ClockHeader+": "+err.Error(), nil)
				http.Error(w, "trace: "+tracewire.ClockHeader+": "+err.Error(), http.StatusBadRequest)
				return
			}
		}
		// A batch cut at a bad line loses the lines after it, so the refusal
		// counts what did land.
		if n, err := trace.Default().Ingest(r.Body, sent); err != nil {
			refusedWeb(tracewire.Path, http.StatusBadRequest, err.Error(), map[string]string{"ingested": strconv.Itoa(n)})
			http.Error(w, "trace: "+err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// traceDumpAPI writes the ring out, then the node's stats record and
// server.yaml as it is on disk, and answers where it went.
func (s *Server) traceDumpAPI() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "trace: POST only", http.StatusMethodNotAllowed)
			return
		}
		if s.cfg.Dir == "" {
			http.Error(w, "trace: this server was built with no directory to dump into", http.StatusInternalServerError)
			return
		}
		path, n, err := trace.Default().Dump(config.DumpsDir(s.cfg.Dir), time.Now(), s.dumpTail()...)
		if err != nil {
			http.Error(w, "trace: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(tracewire.DumpResponse{Path: path, Records: n}); err != nil {
			// The dump is already on disk; the reply is what broke.
			http.Error(w, "trace: "+err.Error(), http.StatusInternalServerError)
		}
	})
}

// dumpTail is what a dump writes after the ring: the node's stats, then its
// server.yaml as it is on disk, none for a node with no directory.
func (s *Server) dumpTail() []tracewire.Record {
	tail := []tracewire.Record{s.nodeStats()}
	if s.cfg.Dir != "" {
		tail = append(tail, trace.ConfigRecords(config.File(s.cfg.Dir))...)
	}
	return tail
}

// nodeStats is what the node holds now, read at the dump's moment.
func (s *Server) nodeStats() tracewire.Record {
	st := trace.NodeStats{Goroutines: runtime.NumGoroutine(), Files: map[string]int64{}}
	runtime.ReadMemStats(&st.Mem)
	db := config.DBFile(s.cfg.Dir)
	for name, path := range map[string]string{"db": db, "wal": db + "-wal", "cache": config.CacheFile(s.cfg.Dir)} {
		if fi, err := os.Stat(path); err == nil {
			st.Files[name] = fi.Size()
		} else {
			st.Files[name] = 0
		}
	}
	st.Streams, st.Sessions = s.subscription.Streams()
	return st.Record()
}
