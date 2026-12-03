package menu

import (
	"reflect"
	"testing"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
)

func at(id string, s int) *gridwellv1.Tile {
	x, y := rpc.TemplateCell(s)
	return &gridwellv1.Tile{Id: id, X: x, Y: y, W: 1, H: 1}
}

// TestTemplatesAreInSlotOrder pins the strip's order: by slot, the
// template's own cell, never by when it was made.
func TestTemplatesAreInSlotOrder(t *testing.T) {
	got := Templates([]*gridwellv1.Tile{at("n/2", 6), at("n/9", 0), at("n/10", 3)})
	var ids []string
	for _, n := range got {
		ids = append(ids, n.Id)
	}
	if want := []string{"n/9", "n/10", "n/2"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("Templates = %v, want %v", ids, want)
	}
	if len(Templates(nil)) != 0 {
		t.Error("an unread grid has templates")
	}
}
