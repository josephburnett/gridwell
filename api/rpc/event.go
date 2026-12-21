package rpc

import (
	"slices"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
)

// HealthEvent is the one shape a namespace's reachability takes on the wire.
// An empty uuid means "the namespace this rode in from", which the fan-in
// fills (QualifyEventIDs), so a layer that does not know the uuid the registry
// gave it still reports.
func HealthEvent(uuid string, healthy bool, detail string) *pb.Event {
	return &pb.Event{Payload: &pb.Event_SourceHealth{SourceHealth: &pb.EventSourceHealth{
		Uuid: uuid, Healthy: healthy, Detail: detail,
	}}}
}

// DisabledDetail is the reason a disabled source gives wherever a down
// source gives one.
const DisabledDetail = "disabled until the node restarts"

// DisabledReason is what a disabled source's rows say and its writes are
// refused with, naming the source by its label.
func DisabledReason(label string) string { return label + " is " + DisabledDetail }

// DisabledEvent is the health a source the user switched off reports for the
// rest of the node's life.
func DisabledEvent(uuid string) *pb.Event {
	ev := HealthEvent(uuid, false, DisabledDetail)
	ev.GetSourceHealth().Disabled = true
	return ev
}

// FramingEvent is the one shape a root grid's framing write takes on the
// wire, from the store and the files alike.
func FramingEvent(gridID string, f Framing) *pb.Event {
	return &pb.Event{Payload: &pb.Event_GridFramingChanged{GridFramingChanged: &pb.GridFramingChanged{
		GridId: gridID, ViewCx: f.cx, ViewCy: f.cy, ViewZoom: f.zoom,
	}}}
}

// SelectionEvent is the one shape a grid's new selection takes on the wire,
// the whole set, from the store and the files alike.
func SelectionEvent(gridID string, tileIDs []string) *pb.Event {
	return &pb.Event{Payload: &pb.Event_SelectionChanged{SelectionChanged: &pb.SelectionChanged{
		GridId: gridID, TileIds: tileIDs,
	}}}
}

// ApplySelect is set after a select: add put in, then remove taken out, so a
// tile in both ends out. It is sorted with each id once, nil when empty.
func ApplySelect(set, add, remove []string) []string {
	out := append(slices.Clone(set), add...)
	out = slices.DeleteFunc(out, func(id string) bool { return slices.Contains(remove, id) })
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// SelectRefusal is why req is not a select, "" when it is: recurse only with
// clear, and all only with clear and nothing else. The store and the router
// both refuse what it names.
func SelectRefusal(req *pb.SetSelectionRequest) string {
	switch {
	case req.All && (!req.Clear || req.GridId != "" || len(req.Add) > 0 || len(req.Remove) > 0 || req.Recurse):
		return "all is a clear of every grid and names nothing else"
	case req.All:
		return ""
	case req.GridId == "":
		return "a select names its grid"
	case req.Recurse && !req.Clear:
		return "recurse is only for a clear"
	}
	return ""
}

// EventKey names the entity a wire event is about, so internal/eventhub can
// replace an older undelivered event for the same entity and drop no distinct
// one. "" is unkeyable and never coalesces. It is one arm set for every hub:
// a publisher that emits no health event is unaffected by the health arm,
// while two hubs disagreeing would coalesce the same wire event two ways.
func EventKey(ev *pb.Event) string {
	switch p := ev.GetPayload().(type) {
	case *pb.Event_GridChanged:
		return "g/" + p.GridChanged.GetGridId()
	case *pb.Event_GridFramingChanged:
		return "f/" + p.GridFramingChanged.GetGridId()
	case *pb.Event_SelectionChanged:
		// The event carries the whole set, so a newer one replaces it whole.
		return "s/" + p.SelectionChanged.GetGridId()
	case *pb.Event_TileChanged:
		// A content change is keyed apart, so a framing event on the same row
		// behind it cannot replace the news that its bytes moved.
		if p.TileChanged.GetContentChanged() {
			return "c/" + p.TileChanged.GetTile().GetId()
		}
		return "t/" + p.TileChanged.GetTile().GetId()
	case *pb.Event_TileRemoved:
		// Keyed apart from TileChanged, and by grid: a cross-grid move emits
		// TileRemoved for the source then TileChanged for the destination,
		// for the same tile id, and both must reach the consumer.
		return "r/" + p.TileRemoved.GetGridId() + "/" + p.TileRemoved.GetTileId()
	case *pb.Event_SourceHealth:
		return "h/" + p.SourceHealth.GetUuid()
	case *pb.Event_Command:
		// Every command waits on its own answer, so none replaces another.
		return "k/" + p.Command.GetId()
	case *pb.Event_Control:
		// The screen's whole state, so a newer one replaces it whole.
		return "x/control"
	case *pb.Event_Needed:
		// The session's whole set, so a newer one replaces it whole.
		return "n/needed"
	}
	return ""
}
