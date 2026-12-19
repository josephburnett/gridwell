package server

import (
	"strings"
	"testing"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/internal/mcpapi"
)

// disable switches a connection off as the health notice's Disable button
// does: it reads as disabled and dark, and a write to it is refused. Home and
// the files are never disabled, each refused with the reason, as is a
// source the node does not declare.
func TestMCPDisableSwitchesAConnectionOff(t *testing.T) {
	n := newMCPNode(t)
	s, err := n.agent(t, bearer(testPassword))
	if err != nil {
		t.Fatal(err)
	}
	node := rpc.UUIDOf(n.root)
	got := items(t, s, "disable",
		map[string]any{"source": node},
		map[string]any{"source": rpc.FilesOwner(node)},
		map[string]any{"source": node + "/nowhere"},
		map[string]any{"source": n.feedNS})
	verdicts(t, "disable", got, "refused:", "refused:", "refused:", "ok")
	if !strings.Contains(got[0].Verdict, "home is never disabled") || !strings.Contains(got[1].Verdict, "the files are never disabled") {
		t.Errorf("home's and the files' refusals = %q, %q, want each saying it is never disabled", got[0].Verdict, got[1].Verdict)
	}

	var out mcpapi.SourcesOut
	call(t, s, "sources", map[string]any{}, &out)
	for _, src := range out.Sources {
		if src.Disabled != (src.ID == n.feedNS) {
			t.Errorf("source %s disabled = %v, want only %s", src.ID, src.Disabled, n.feedNS)
		}
	}
	verdicts(t, "write", items(t, s, "write", map[string]any{"grid": n.feedRoot, "body": "lost"}), "disabled:")
}
