package subscription

// Whether a live tile's preview is needed: the one owner of that fact (Joe,
// 2026-12-20, "Only while someone needs it"). A screen holding a tile live
// writes its preview only while another screen shows it, so the book derives,
// from the views it already holds, which of each session's live tiles another
// counted session shows, and tells the holding session the set whenever it
// changes.

import (
	"slices"
	"strings"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/internal/trace"
)

// needOf is, by session, the tiles it holds live (ViewPane.live_tile_id)
// that another of views draws the preview of: on a grid it previews, a
// pane's or a door's child one level deep, or as a link's target it lists,
// a far node's share among them. A crumb's grid draws no tile of it, so a
// screen anywhere under a grid does not need that grid's live tiles. A grid
// is listed whether or not
// the tile is scrolled into view, as pane.Mirrored counts it, so a pan never
// starts or stops a need. views holds the counted sessions only: an away one
// watches nothing and needs nothing. Two screens can hold one url tile live,
// each its own page, and one writes: of the holders it is needed of, the
// first in newest, the counted sessions newest view first.
func needOf(views map[string]*pb.SetViewRequest, newest []string) map[string][]string {
	out := map[string][]string{}
	writer := map[string]bool{} // tiles a newer holder already writes
	for _, id := range newest {
		v, ok := views[id]
		if !ok {
			continue
		}
		var need []string
		for _, p := range v.GetPanes() {
			t, g := p.GetLiveTileId(), p.GetLiveGridId()
			if t == "" {
				continue
			}
			if !writer[t] && shownBy(views, id, t, g) != "" {
				need = append(need, t)
			}
		}
		for _, t := range need {
			writer[t] = true
		}
		if len(need) > 0 {
			slices.Sort(need)
			out[id] = slices.Compact(need)
		}
	}
	return out
}

// shownBy is the first session of views other than holder that shows tile
// t on grid g, "" for none.
func shownBy(views map[string]*pb.SetViewRequest, holder, t, g string) string {
	others := make([]string, 0, len(views))
	for id := range views {
		if id != holder {
			others = append(others, id)
		}
	}
	slices.Sort(others)
	for _, id := range others {
		o := views[id]
		if g != "" && slices.Contains(o.GetPreviewedGridIds(), g) || slices.Contains(o.GetShownTileIds(), t) {
			return id
		}
	}
	return ""
}

// tellNeedLocked brings every session's told need up to date: a set that
// changed is recorded tile by tile and told on the session's newest stream,
// as is the standing set to a stream that opened since it was last told.
func (b *Book) tellNeedLocked(counted map[string]*pb.SetViewRequest) {
	need := needOf(counted, b.newestLocked(counted))
	for id, s := range b.sessions {
		n := need[id]
		changed := !slices.Equal(n, s.needed)
		if changed {
			traceNeed(id, s.needed, n, func(t string) string {
				for _, p := range s.view.GetPanes() {
					if p.GetLiveTileId() == t {
						return shownBy(counted, id, t, p.GetLiveGridId())
					}
				}
				return ""
			})
			s.needed = n
		}
		if len(s.open) == 0 {
			s.toldOn = nil
			continue
		}
		newest := s.open[len(s.open)-1]
		if !changed && (newest == s.toldOn || len(n) == 0) {
			continue
		}
		select {
		case newest.commands <- &pb.Event{Payload: &pb.Event_Needed{Needed: &pb.Needed{TileIds: slices.Clone(n)}}}:
			s.toldOn = newest
		default:
			// A stream whose queue is full has stopped reading; the next
			// stream is told afresh.
			s.toldOn = nil
		}
	}
}

// traceNeed records each tile whose need started, with the session by whose
// view, or stopped.
func traceNeed(session string, was, now []string, by func(tile string) string) {
	for _, t := range now {
		if !slices.Contains(was, t) {
			trace.Emit("preview", "need", "start", map[string]string{"session": session, "tile": t, "by": by(t)})
		}
	}
	for _, t := range was {
		if !slices.Contains(now, t) {
			trace.Emit("preview", "need", "stop", map[string]string{"session": session, "tile": t})
		}
	}
}

// newestLocked is counted's sessions, the latest changed view first, then
// by id.
func (b *Book) newestLocked(counted map[string]*pb.SetViewRequest) []string {
	ids := make([]string, 0, len(counted))
	for id := range counted {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(x, y string) int {
		if c := b.sessions[y].changed.Compare(b.sessions[x].changed); c != 0 {
			return c
		}
		return strings.Compare(x, y)
	})
	return ids
}
