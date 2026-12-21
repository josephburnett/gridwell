package rpc

import (
	"google.golang.org/protobuf/proto"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
)

// The id codec of a hop: outbound, a hop that fronts a whole namespace prepends
// one segment to ids already qualified from the far side; inbound, it peels
// that segment off every id it forwards. Two layers apply both directions, so
// they live here and the hops cannot disagree about a chain's shape.

// tileIDFields is every id a Tile carries, the one list both directions walk.
// An optional id stays empty rather than qualifying to a bare prefix. A ref
// names something elsewhere, a door's child or a leaf link's target: a leaf
// keeps it qualified, because arriving qualified is
// what makes it a link.
var tileIDFields = []struct {
	field         func(*pb.Tile) *string
	optional, ref bool
}{
	{func(t *pb.Tile) *string { return &t.Id }, false, false},
	{func(t *pb.Tile) *string { return &t.GridId }, false, false},
	{func(t *pb.Tile) *string { return &t.ChildGridId }, true, true},
	{func(t *pb.Tile) *string { return &t.LinkTargetId }, true, true},
	{func(t *pb.Tile) *string { return &t.ShellTmux }, true, false},
}

func qualifyField(prefix string, id *string, optional bool) {
	if *id != "" || !optional {
		*id = QualifyID(prefix, *id)
	}
}

// TransitQualifyTiles prepends prefix to every id in a tile, an
// already-qualified child included. The wire Link bit rides verbatim,
// because the far side already decided what is a link and a far source's
// interior door stays owned though its child id contains "/".
func TransitQualifyTiles(prefix string, tiles []*pb.Tile) []*pb.Tile {
	out := make([]*pb.Tile, len(tiles))
	for i, t := range tiles {
		qt := proto.Clone(t).(*pb.Tile)
		for _, f := range tileIDFields {
			qualifyField(prefix, f.field(qt), f.optional)
		}
		out[i] = qt
	}
	return out
}

// QualifyOwnIDs qualifies, in place, every id in t that names something in
// t's own namespace. The refs are the leaf's to judge, since one that arrives
// qualified is a link.
func QualifyOwnIDs(uuid string, t *pb.Tile) {
	for _, f := range tileIDFields {
		if !f.ref {
			qualifyField(uuid, f.field(t), f.optional)
		}
	}
}

// Hop is one inbound peel, the inverse of the prepend. Seg is the segment the
// hop removes, and only from an id spelled under the namespace chain Via; any
// other id crosses verbatim, to be refused behind the hop rather than
// misresolved. Transit says the namespace behind the hop fronts other nodes'
// chains, where a link is peeled like every id.
type Hop struct {
	Seg, Via string
	Transit  bool
}

// InboundHop is the peel for a request routed on the qualified id routed, at
// the node nodeID. Via is OwnerNamespaceOf's answer, so behind a node a
// link is peeled only when it chains through the same connection as the
// routed id. A connection passes nodeID "": its namespace is the first segment.
func InboundHop(routed, nodeID string, transit bool) Hop {
	return Hop{Seg: UUIDOf(routed), Via: OwnerNamespaceOf(routed, nodeID), Transit: transit}
}

// PeelID removes the hop's segment from an id spelled under Via.
func (h Hop) PeelID(id string) string {
	if h.Seg != "" && underChain(id, h.Via) {
		return id[len(h.Seg)+1:]
	}
	return id
}

// PeelTile returns a copy of t with every id in tileIDFields peeled, a ref
// only at a transit hop.
func (h Hop) PeelTile(t *pb.Tile) *pb.Tile {
	if t == nil {
		return nil
	}
	out := proto.Clone(t).(*pb.Tile)
	for _, f := range tileIDFields {
		if !f.ref || h.Transit {
			id := f.field(out)
			*id = h.PeelID(*id)
		}
	}
	return out
}

// PeelFindQuery peels an id: selector through the one grammar parser.
func (h Hop) PeelFindQuery(query string) string {
	q := ParseFindQuery(query)
	if q.ID == "" {
		return query
	}
	return "id:" + h.PeelID(q.ID)
}

// PeelRequest returns a copy of a request with every id it carries peeled, the
// routed one included. A request carrying one id is its route's alone and
// comes back an unchanged copy.
func PeelRequest[T proto.Message](h Hop, req T) T {
	out := proto.Clone(req).(T)
	switch r := any(out).(type) {
	case *pb.CreateTileRequest:
		r.GridId = h.PeelID(r.GridId)
		r.Tile = h.PeelTile(r.Tile)
	case *pb.MoveTileRequest:
		r.TileId = h.PeelID(r.TileId)
		r.GridId = h.PeelID(r.GridId)
		if r.Claim != nil {
			r.Claim.GridId = h.PeelID(r.Claim.GridId)
		}
	case *pb.DeleteTileRequest:
		r.TileId = h.PeelID(r.TileId)
		if r.Claim != nil {
			r.Claim.GridId = h.PeelID(r.Claim.GridId)
		}
	case *pb.CopyTileRequest:
		r.TileId = h.PeelID(r.TileId)
		r.DestGridId = h.PeelID(r.DestGridId)
	case *pb.SetTileRequest:
		r.TileId = h.PeelID(r.TileId)
		r.Tile = h.PeelTile(r.Tile)
	case *pb.SetFramingRequest:
		r.TileId = h.PeelID(r.TileId)
		r.RootGridId = h.PeelID(r.RootGridId)
	case *pb.FindRequest:
		// scope is consumed by the hop that routes on it.
		r.Query = h.PeelFindQuery(r.Query)
		r.GridId = h.PeelID(r.GridId)
		r.Scope = ""
	case *pb.PasteShellRequest:
		r.TileId = h.PeelID(r.TileId)
		for i, id := range r.TileIds {
			r.TileIds[i] = h.PeelID(id)
		}
	case *pb.SetSelectionRequest:
		r.GridId = h.PeelID(r.GridId)
		for i, id := range r.Add {
			r.Add[i] = h.PeelID(id)
		}
		for i, id := range r.Remove {
			r.Remove[i] = h.PeelID(id)
		}
	}
	return out
}

// TransitQualifyGrid prepends prefix to a Grid's own id, its scratch grid,
// node_ns and its declared grids' targets; everything else rides verbatim,
// because the far node already stamped its sources' facts. A grid with no
// accepts_tiles is from a node whose one writable bit said both facts, and
// this is where that is read for it.
func TransitQualifyGrid(prefix string, g *pb.Grid) *pb.Grid {
	if g == nil {
		return nil
	}
	out := proto.Clone(g).(*pb.Grid)
	if out.AcceptsTiles == nil {
		out.AcceptsTiles = proto.Bool(g.Writable)
	}
	out.Id = QualifyID(prefix, g.Id)
	out.Selection = QualifyIDs(prefix, g.Selection)
	out.ScratchGridId = QualifyOptionalID(prefix, g.ScratchGridId)
	out.NodeNs = QualifyNS(prefix, g.NodeNs)
	out.SourceGrids = QualifySourceGrids(prefix, g.SourceGrids)
	return out
}

// QualifyFindResponse rewrites every id a find answer carries through the
// caller's tile rule, the one place leaf and transit differ, and puts the hop's
// segment, prefix, before every skipped namespace.
func QualifyFindResponse(prefix string, resp *pb.FindResponse, qualifyTiles func([]*pb.Tile) []*pb.Tile) *pb.FindResponse {
	out := &pb.FindResponse{Results: make([]*pb.FindResult, 0, len(resp.Results))}
	for _, s := range resp.Skipped {
		out.Skipped = append(out.Skipped, &pb.FindSkip{Namespace: QualifyNS(prefix, s.Namespace), Reason: s.Reason})
	}
	for _, r := range resp.Results {
		qr := &pb.FindResult{Snippet: r.Snippet, Score: r.Score}
		if r.Tile != nil {
			qr.Tile = qualifyTiles([]*pb.Tile{r.Tile})[0]
		}
		qr.Path = qualifyTiles(r.Path)
		out.Results = append(out.Results, qr)
	}
	return out
}

// QualifyEventIDs prepends prefix to every id in a change event and keeps
// every other field, so a fact an event carries survives each hop. A health
// event's uuid is an id like any other, so a far namespace's health
// stays addressable here.
func QualifyEventIDs(prefix string, ev *pb.Event, qualifyTile func(*pb.Tile) *pb.Tile) *pb.Event {
	switch p := ev.Payload.(type) {
	case *pb.Event_GridChanged:
		g := proto.CloneOf(p.GridChanged)
		g.GridId = QualifyID(prefix, g.GridId)
		return &pb.Event{Payload: &pb.Event_GridChanged{GridChanged: g}}
	case *pb.Event_GridFramingChanged:
		f := proto.CloneOf(p.GridFramingChanged)
		f.GridId = QualifyID(prefix, f.GridId)
		return &pb.Event{Payload: &pb.Event_GridFramingChanged{GridFramingChanged: f}}
	case *pb.Event_SelectionChanged:
		return SelectionEvent(QualifyID(prefix, p.SelectionChanged.GetGridId()),
			QualifyIDs(prefix, p.SelectionChanged.GetTileIds()))
	case *pb.Event_TileChanged:
		t := proto.CloneOf(p.TileChanged)
		t.Tile = qualifyTile(p.TileChanged.Tile)
		return &pb.Event{Payload: &pb.Event_TileChanged{TileChanged: t}}
	case *pb.Event_TileRemoved:
		r := proto.CloneOf(p.TileRemoved)
		r.GridId, r.TileId = QualifyID(prefix, r.GridId), QualifyID(prefix, r.TileId)
		return &pb.Event{Payload: &pb.Event_TileRemoved{TileRemoved: r}}
	case *pb.Event_SourceHealth:
		// An empty uuid means the namespace this event rode in from: the
		// cache layer reports its own store health without knowing the uuid
		// the registry gave it, and the prefix is exactly that uuid.
		h := proto.Clone(p.SourceHealth).(*pb.EventSourceHealth)
		h.Uuid = prefix
		if p.SourceHealth.Uuid != "" {
			h.Uuid = QualifyID(prefix, p.SourceHealth.Uuid)
		}
		return &pb.Event{Payload: &pb.Event_SourceHealth{SourceHealth: h}}
	case *pb.Event_Command:
		// A command names no row: it is one screen's, sent only on that
		// session's own stream, so no hop has an id of it to qualify.
		return &pb.Event{Payload: &pb.Event_Command{Command: proto.CloneOf(p.Command)}}
	case *pb.Event_Control:
		// The screen's own control state, as a command is the screen's.
		return &pb.Event{Payload: &pb.Event_Control{Control: proto.CloneOf(p.Control)}}
	case *pb.Event_Needed:
		// The screen's own, as a command is.
		return &pb.Event{Payload: &pb.Event_Needed{Needed: proto.CloneOf(p.Needed)}}
	}
	return ev
}

// TransitQualifyEvent applies the transit rule to a whole event: ids
// prepended, tiles by TransitQualifyTiles.
func TransitQualifyEvent(prefix string, ev *pb.Event) *pb.Event {
	return QualifyEventIDs(prefix, ev, func(t *pb.Tile) *pb.Tile {
		return TransitQualifyTiles(prefix, []*pb.Tile{t})[0]
	})
}

// TransitQualifySourceList prepends one hop segment to every id a forwarded
// Handshake response carries. The content token and node identity are zeroed,
// being capabilities of the handshake with the node asked directly;
// shells_disabled and each row's InfoError ride verbatim. It is the one reader
// of the retired connections list: a far node built before the fold still
// answers with one, and its rows join the sources here as ConnectionRow's shape.
func TransitQualifySourceList(prefix string, resp *pb.HandshakeResponse) *pb.HandshakeResponse {
	if resp == nil {
		return nil
	}
	out := &pb.HandshakeResponse{ShellsDisabled: resp.ShellsDisabled, HomeGridId: QualifyOptionalID(prefix, resp.HomeGridId)}
	for _, p := range resp.Sources {
		q := proto.CloneOf(p)
		q.Uuid, q.RootGridId = QualifyID(prefix, p.Uuid), QualifyOptionalID(prefix, p.RootGridId)
		q.SourceGrids = QualifySourceGrids(prefix, p.SourceGrids)
		out.Sources = append(out.Sources, q)
	}
	for _, c := range resp.Connections {
		out.Sources = append(out.Sources, ConnectionRow(QualifyID(prefix, c.Uuid), c.Label, QualifyOptionalID(prefix, c.RootGridId),
			c.StatusDetail, ViewOf(c.RootViewCx, c.RootViewCy, c.RootViewZoom)))
	}
	return out
}

// QualifySourceGrids prepends one hop segment to a source's grid
// targets, returning fresh values so a hop never mutates what it forwards.
func QualifySourceGrids(prefix string, in []*pb.SourceGrid) []*pb.SourceGrid {
	if len(in) == 0 {
		return nil
	}
	out := make([]*pb.SourceGrid, len(in))
	for i, e := range in {
		q := proto.CloneOf(e)
		q.GridId = QualifyOptionalID(prefix, q.GridId)
		out[i] = q
	}
	return out
}
