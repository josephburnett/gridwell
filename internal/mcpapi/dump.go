package mcpapi

// dump: the trace a Dump logs writes, read by an agent, bounded.

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/josephburnett/gridwell/api/tracewire"
)

// dumpDoc is dump's description, which docs/mcp.md says word for word.
const dumpDoc = `Read the node's trace as the circle menu's Dump logs writes it: the ring's records, the node's, its clients' and the desktop app's, oldest first, then the node's stats and its server.yaml as config chunk records. origin, src, kind and since (an RFC 3339 time) keep only the records that match; the answer is the newest that match, at most limit (200 unless it says, never more than 2000) and at most 512 KiB, with how many matched and how many the ring holds. No record carries the web password, its cookie, the content token or a standing take's lease: each is cut where a record spells it.`

// Dump bounds: the records an answer carries, by count unless the agent
// names fewer, and by bytes whatever it names.
const (
	dumpDefault  = 200
	dumpMost     = 2000
	dumpMaxBytes = 512 << 10
)

type dumpIn struct {
	Origin string `json:"origin,omitempty" jsonschema:"keep only this origin's records: node, client or electron"`
	Src    string `json:"src,omitempty" jsonschema:"keep only the records of this src, such as router, mcp or config"`
	Kind   string `json:"kind,omitempty" jsonschema:"keep only the records of this kind, such as rpc, item or health"`
	Since  string `json:"since,omitempty" jsonschema:"keep only the records at or after this RFC 3339 time"`
	Limit  int    `json:"limit,omitempty" jsonschema:"the most records answered, the newest that match; 0 is 200, at most 2000"`
}

// DumpOut answers dump.
type DumpOut struct {
	Records []tracewire.Record `json:"records" jsonschema:"the newest records that match, oldest first"`
	Matched int                `json:"matched" jsonschema:"how many records matched, of which the newest are answered"`
	Held    int                `json:"held" jsonschema:"how many records the dump holds, the ring's and the stats and config after them"`
}

func (d *toolset) dump(_ context.Context, _ *mcp.CallToolRequest, in dumpIn) (*mcp.CallToolResult, DumpOut, error) {
	limit := in.Limit
	switch {
	case limit < 0 || limit > dumpMost:
		return nil, DumpOut{}, fmt.Errorf("refused: limit is from 1 to %d, or 0 for %d", dumpMost, dumpDefault)
	case limit == 0:
		limit = dumpDefault
	}
	var since int64
	if in.Since != "" {
		t, err := time.Parse(time.RFC3339, in.Since)
		if err != nil {
			return nil, DumpOut{}, fmt.Errorf("refused: since %q is not an RFC 3339 time such as 2026-12-19T09:00:00Z", in.Since)
		}
		since = t.UnixMilli()
	}
	all := d.host.DumpRecords()
	var kept []tracewire.Record
	for _, r := range all {
		if (in.Origin == "" || r.Origin == in.Origin) && (in.Src == "" || r.Src == in.Src) &&
			(in.Kind == "" || r.Kind == in.Kind) && r.T >= since {
			kept = append(kept, r)
		}
	}
	out := DumpOut{Matched: len(kept), Held: len(all), Records: []tracewire.Record{}}
	size := 0
	first := len(kept)
	for first > 0 && len(kept)-first < limit {
		b, err := json.Marshal(kept[first-1])
		if err != nil || size+len(b) > dumpMaxBytes {
			break
		}
		size += len(b)
		first--
	}
	out.Records = append(out.Records, kept[first:]...)
	return nil, out, nil
}
