package cache

import (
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
