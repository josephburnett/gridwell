package pane

import (
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
)

// A level is behind only its own tile's row past the version its tree
// derives from.
func TestALevelIsBehindAnotherWritersVersion(t *testing.T) {
	l := &Level{TileID: "n/5", Basis: 3}
	for _, c := range []struct {
		row  *gridwellv1.Tile
		want bool
	}{
		{&gridwellv1.Tile{Id: "n/5", Version: 4}, true},
		{&gridwellv1.Tile{Id: "n/5", Version: 3}, false},
		{&gridwellv1.Tile{Id: "n/5", Version: 2}, false},
		{&gridwellv1.Tile{Id: "n/6", Version: 9}, false},
		{nil, false},
	} {
		if got := l.Behind(c.row); got != c.want {
			t.Errorf("Behind(%v) = %v, want %v", c.row, got, c.want)
		}
	}
	if (*Level)(nil).Behind(&gridwellv1.Tile{Id: "n/5", Version: 9}) {
		t.Error("no level is behind")
	}
}
