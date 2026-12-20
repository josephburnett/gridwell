package mcpapi

// sources: the node's roster as the + menu builds from it, and each source's
// health as the bar's chip and the notices show it.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/api/tracewire"
)

// Host is what the node knows of itself past the router.
type Host interface {
	// Health is each source's standing health, as a stream opened now is
	// first told it.
	Health() []*pb.EventSourceHealth
	// DumpRecords is what a dump writes, with no secret in it.
	DumpRecords() []tracewire.Record
}

// sourcesDoc is sources' description, which docs/mcp.md says word for word.
const sourcesDoc = `The node's sources, as the + menu and the bar show them: home, the files and each connection, each with its id, label, root grid and the grids its + menu row offers (the files' roots, home's trash), and whether it is dark (declared, not answering now), disabled (switched off until the node restarts), told (its changes reach the node as they happen), waiting (a connection asked and not answered yet) or broken (its door will not open, and why); and home's grid, the templates grid and whether shells are off.`

// SourcesOut answers sources.
type SourcesOut struct {
	Home           string   `json:"home" jsonschema:"home's root grid, where a client lands"`
	Templates      string   `json:"templates" jsonschema:"home's templates grid, the + menu's templates"`
	ShellsDisabled bool     `json:"shells_disabled,omitempty" jsonschema:"this node refuses shell tiles"`
	Sources        []Source `json:"sources" jsonschema:"home, the files, then each connection"`
}

// Source is one row of the roster with its health.
type Source struct {
	ID             string       `json:"id" jsonschema:"the source's owner id, the namespace disable names"`
	Kind           string       `json:"kind" jsonschema:"home, files or connection"`
	Label          string       `json:"label,omitempty"`
	Root           string       `json:"root,omitempty" jsonschema:"the grid a click on its swatch enters"`
	Framing        *View        `json:"framing,omitempty" jsonschema:"the root grid's framing, absent until it is framed"`
	Grids          []SourceGrid `json:"grids,omitempty" jsonschema:"the grids its + menu row offers"`
	Dark           bool         `json:"dark,omitempty" jsonschema:"declared and not answering now: its grids serve what the node holds"`
	Detail         string       `json:"detail,omitempty" jsonschema:"why it is dark"`
	Disabled       bool         `json:"disabled,omitempty" jsonschema:"switched off until the node restarts; it reads as dark and takes no write"`
	Told           bool         `json:"told" jsonschema:"its changes reach the node as they happen; one not told is read on every move"`
	LiveUpdatesOff string       `json:"live_updates_off,omitempty" jsonschema:"why its changes are not told"`
	Waiting        bool         `json:"waiting,omitempty" jsonschema:"a connection asked and not answered yet"`
	Broken         string       `json:"broken,omitempty" jsonschema:"why its door will not open"`
}

// SourceGrid is one grid a source's + menu row offers.
type SourceGrid struct {
	Grid    string `json:"grid"`
	Label   string `json:"label,omitempty"`
	Framing *View  `json:"framing,omitempty"`
}

type sourcesIn struct{}

func (d *toolset) sources(ctx context.Context, _ *mcp.CallToolRequest, _ sourcesIn) (*mcp.CallToolResult, SourcesOut, error) {
	hs, err := d.rt.Handshake(ctx, &pb.HandshakeRequest{})
	if err != nil {
		return nil, SourcesOut{}, refusal(err)
	}
	health := map[string]*pb.EventSourceHealth{}
	for _, h := range d.host.Health() {
		// A disabled source's word is its last, whatever its layers say.
		if prev := health[h.GetUuid()]; prev == nil || !prev.GetDisabled() {
			health[h.GetUuid()] = h
		}
	}
	out := SourcesOut{Home: hs.GetHomeGridId(), Templates: hs.GetTemplatesGridId(), ShellsDisabled: hs.GetShellsDisabled(), Sources: []Source{}}
	for _, row := range hs.GetSources() {
		src := Source{ID: row.GetUuid(), Label: row.GetLabel(), Root: row.GetRootGridId(), Told: true,
			Framing: framingOf(row.GetRootViewCx(), row.GetRootViewCy(), row.GetRootViewZoom()), Broken: row.GetInfoError()}
		switch {
		case rpc.IsConnectionRow(row):
			src.Kind, src.Waiting = "connection", src.Root == "" && src.Broken == ""
		case row.GetUuid() == rpc.FilesOwner(d.node):
			src.Kind = "files"
		default:
			src.Kind = "home"
		}
		for _, g := range row.GetSourceGrids() {
			src.Grids = append(src.Grids, SourceGrid{Grid: g.GetGridId(), Label: g.GetLabel(), Framing: framingOf(g.GetViewCx(), g.GetViewCy(), g.GetViewZoom())})
		}
		if h := health[row.GetUuid()]; h != nil {
			src.Dark, src.Detail, src.Disabled = !h.GetHealthy(), h.GetDetail(), h.GetDisabled()
			src.Told, src.LiveUpdatesOff = h.GetHealthy() && (h.Told == nil || h.GetTold()), h.GetLiveUpdatesOff()
		}
		out.Sources = append(out.Sources, src)
	}
	return nil, out, nil
}

// framingOf is a saved framing's three numbers as a View, nil for none.
func framingOf(cx, cy, zoom float64) *View {
	f, ok := rpc.ViewOf(cx, cy, zoom).Framing()
	if !ok {
		return nil
	}
	return &View{X: f.Cx(), Y: f.Cy(), Zoom: f.Zoom()}
}
