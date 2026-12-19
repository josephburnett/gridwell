package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
)

// CreateLeafLink creates a leaf tile that is a link to another tile.
// link_target_id holds the qualified "<uuid>/<tile-id>" link verbatim, on
// the same contract as the child_grid_id of a door to another namespace: the
// qualification is what
// makes the link unambiguous, not the crossing, so a same-namespace
// target is an ordinary link. The row carries no content, readers resolving
// bytes and tmux through the target, so deleting it only unlinks.
func (s *Store) CreateLeafLink(ctx context.Context, gridID string, x, y, w, h int64, kind, linkTargetID, alt string, named bool) (*gridwellv1.Tile, error) {
	// A door's link variant is the door to another namespace, a qualified
	// child_grid_id; the CHECK's link branch holds every other kind.
	if d := rpc.KindOf(kind).Descends; d == rpc.DescendNone || d == rpc.DescendGrid {
		return nil, fmt.Errorf("%w: kind %q has no leaf-link variant", ErrInvalidArgument, kind)
	}
	if !strings.Contains(linkTargetID, "/") {
		// The target must be a qualified tile id: a bare integer is ambiguous
		// to a client that does not know which namespace allocated it. Every
		// id a client holds is already qualified, home's included, which is
		// why a same-namespace link needs no special case.
		return nil, fmt.Errorf("%w: link_target_id %q is not a qualified <uuid>/<tile-id> link", ErrInvalidArgument, linkTargetID)
	}
	return s.createTile(ctx, gridID, x, y, w, h, named,
		func(tx *sql.Tx, gid, now int64) (int64, error) {
			return insertTile(ctx, tx, "leaf link", gid, kind, x, y, w, h, now, "link_target_id, alt_text", linkTargetID, alt)
		})
}

// labelLinksTx writes the name tileID shows now onto every home link to it,
// in the transaction of the write that changed it, so a link whose target
// goes keeps the last name it had, on every screen and after a restart. A
// store with no node id spells no link to its rows.
func (s *Store) labelLinksTx(ctx context.Context, tx *sql.Tx, tileID int64, events *[]*gridwellv1.Event) error {
	if s.nodeID == "" {
		return nil
	}
	var key, name string
	if err := tx.QueryRowContext(ctx, `SELECT key, alt_text FROM tiles WHERE id = ?`, tileID).Scan(&key, &name); err != nil {
		return err
	}
	target := rpc.QualifyID(s.nodeID, strconv.FormatInt(tileID, 10))
	if key != "" {
		target = rpc.QualifyID(s.nodeID, rpc.KeyTileID(key))
	}
	return s.relabelTx(ctx, tx, target, name, events)
}

// LabelLinks records name, told by a far node as its row target's, onto the
// home links to target, as labelLinksTx does for this node's rows. A name
// only read is never recorded, and one every link already wears writes
// nothing.
func (s *Store) LabelLinks(ctx context.Context, target, name string) error {
	if ids, err := s.unlabelled(ctx, s.db, target, name); err != nil || len(ids) == 0 {
		return err
	}
	return s.withMutation(ctx, "LabelLinks", func(tx *sql.Tx, events *[]*gridwellv1.Event) error {
		return s.relabelTx(ctx, tx, target, name, events)
	})
}

// relabelTx is the one writer of a link's label: name, on every home link to
// target wearing another. The label is the target's, a fact the link only
// holds, so the link's version does not move.
func (s *Store) relabelTx(ctx context.Context, tx *sql.Tx, target, name string, events *[]*gridwellv1.Event) error {
	ids, err := s.unlabelled(ctx, tx, target, name)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE tiles SET alt_text = ?, updated_at = ? WHERE id = ?`, name, s.now().Unix(), id); err != nil {
			return err
		}
		if _, err := s.emitTileChanged(ctx, tx, id, events); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) unlabelled(ctx context.Context, q gridReader, target, name string) ([]int64, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM tiles WHERE link_target_id = ? AND key = '' AND alt_text != ?`, target, name)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(rows *sql.Rows) (id int64, err error) { return id, rows.Scan(&id) })
}
