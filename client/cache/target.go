package cache

import (
	"slices"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
)

// PutTarget holds a row read by id for the link that shows it: in its grid
// when the cache holds that grid, else off any grid, kept by the events
// that name it as a grid's row is. A row older than the one held is refused.
func (c *Cache) PutTarget(t *gridwellv1.Tile) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.admitLocked(t, byRead)
	if n == nil {
		return
	}
	if _, held := c.grids[n.GridId]; !held {
		if _, ok := c.targets[n.Id]; !ok {
			c.targets[n.Id] = n
		}
	}
	c.storeLocked(n, false)
}

// Row is the row held for id, from its grid or as a link's target; nil when
// none is.
func (c *Cache) Row(id string) *gridwellv1.Tile {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rowLocked(id)
}

// TargetsTold is the target rows ev may have changed without naming them as
// a changed row, sorted: each held on a grid it says changed, which is how the
// files tell that a name left, and one it says left its grid. Each is read
// again.
func (c *Cache) TargetsTold(ev *gridwellv1.Event) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	switch p := ev.GetPayload().(type) {
	case *gridwellv1.Event_GridChanged:
		for id, n := range c.targets {
			if n.GridId == p.GridChanged.GetGridId() {
				out = append(out, id)
			}
		}
	case *gridwellv1.Event_TileRemoved:
		if n, ok := c.targets[p.TileRemoved.GetTileId()]; ok && n.GridId == p.TileRemoved.GetGridId() {
			out = append(out, n.Id)
		}
	}
	slices.Sort(out)
	return out
}
