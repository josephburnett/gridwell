package server

// What the MCP API reads of the node past the router (mcpapi.Host): each
// source's standing health and the trace a dump writes.

import (
	"maps"
	"strings"
	"time"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/api/tracewire"
	"github.com/josephburnett/gridwell/internal/namespace"
	"github.com/josephburnett/gridwell/internal/trace"
)

// Health is each source's standing health as a stream opened now is first
// told it: what each source tells a new subscriber (namespace.Standing),
// qualified as watchSource qualifies its events, and a disabled source told
// disabled, as Subscribe tells it, before the rest.
func (s *Server) Health() []*pb.EventSourceHealth {
	var out []*pb.EventSourceHealth
	for _, ns := range s.disabledNow() {
		out = append(out, rpc.DisabledEvent(ns).GetSourceHealth())
	}
	for _, n := range s.namespaces() {
		st, ok := n.NS.(namespace.Standing)
		if !ok {
			continue
		}
		for _, ev := range st.HealthNow() {
			out = append(out, s.asSwitched(qualifyEvent(n.prefix(), n.Transit, ev)).GetSourceHealth())
		}
	}
	return out
}

// DumpRecords is what a dump writes, the ring then dumpTail stamped now,
// with the web password, its cookie and every standing take's lease
// (subscription.Book.Leases) cut from every record where one spelled it; the ring cuts the content token as it takes each record. A
// dump read through the MCP API carries no secret.
func (s *Server) DumpRecords() []tracewire.Record {
	recs := trace.Default().Snapshot()
	now := time.Now().UTC().UnixMilli()
	for _, r := range s.dumpTail() {
		r.T = now
		recs = append(recs, r)
	}
	pairs := []string{s.cfg.Password, "<web password>", AuthToken(s.cfg.Password), "<web cookie>"}
	for _, v := range s.subscription.Leases() {
		pairs = append(pairs, v, "<lease>")
	}
	cut := strings.NewReplacer(pairs...)
	for i, r := range recs {
		r.Msg = cut.Replace(r.Msg)
		if len(r.KV) > 0 {
			kv := maps.Clone(r.KV)
			for k, v := range kv {
				kv[k] = cut.Replace(v)
			}
			r.KV = kv
		}
		recs[i] = r
	}
	return recs
}
