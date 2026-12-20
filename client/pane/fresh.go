package pane

import gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"

// Fresh decides when one live surface writes its preview to the node while
// another screen needs it (gridwellv1.Needed): on a change, at most every
// floor ms, and never with nothing changed, so an idle page writes nothing
// however long it is needed. A surface starts changed, since its stored
// preview predates the descent, and one that is not needed is not watched,
// so it is taken as changed once the need stops.
type Fresh struct {
	unchanged bool    // nothing changed since the last capture was taken
	took      float64 // when the last capture was taken, ms
	ever      bool    // one was taken
	busy      bool    // a capture is in flight
	needed    bool
}

// Need records whether another screen needs the preview now.
func (f *Fresh) Need(needed bool) {
	if f.needed && !needed {
		f.unchanged = false
	}
	f.needed = needed
}

// Change records a change signal: a page presented a new frame, a terminal
// rendered output.
func (f *Fresh) Change() { f.unchanged = false }

// Changed is whether the surface may show other than its stored preview.
func (f *Fresh) Changed() bool { return !f.unchanged }

// Due is what the surface does at now: capture, or wait until at and ask
// again, or nothing (at 0) until a change or the need.
func (f *Fresh) Due(now, floor float64) (capture bool, at float64) {
	if !f.needed || f.unchanged || f.busy {
		return false, 0
	}
	if !f.ever || now-f.took >= floor {
		return true, 0
	}
	return false, f.took + floor
}

// Took records a capture taken at now, in flight until Done. Only a watched
// surface can later say it is unchanged.
func (f *Fresh) Took(now float64) {
	f.unchanged, f.took, f.ever, f.busy = f.needed, now, true, true
}

// Done records the capture's write ended; a change during it stays.
func (f *Fresh) Done() { f.busy = false }

// MarkLive fills each pane's live_tile_id and live_grid_id in v from the
// surfaces the client holds: the tile each live surface shows (a link's
// target) and the grid that tile sits on, gridOf answering "" when its row is
// not cached, when the pane's own grid stands for it.
func MarkLive(v *gridwellv1.SetViewRequest, live []Holder, gridOf func(tile string) string) {
	for _, p := range v.GetPanes() {
		for _, h := range live {
			if h.PaneID != p.GetId() {
				continue
			}
			p.LiveTileId = h.TileID
			if p.LiveGridId = gridOf(h.TileID); p.LiveGridId == "" {
				p.LiveGridId = p.GetGridId()
			}
		}
	}
}
