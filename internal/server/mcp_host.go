package server

// What the MCP API reads of the node past the router (mcpapi.Host): each
// source's standing health and the trace a dump writes.

import (
	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/internal/namespace"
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
