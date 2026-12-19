package store

import (
	"context"
	"database/sql"
	"fmt"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
)

// The user's standing freeze, one fact over every kind that can go live and
// every namespace that holds such a row.

// SetFrozen persists the standing freeze on a url or shell tile: descending
// must not auto-go-live until the reconnect gesture clears it. It claims the
// value the writer saw (setFrozenTx) and bumps no version. The column and the
// wire field are named url_frozen, from before a shell could be frozen;
// neither can be renamed.
func (s *Store) SetFrozen(ctx context.Context, tileIDStr string, frozen bool, claim *bool) (*gridwellv1.Tile, error) {
	return s.tileWrite(ctx, "SetFrozen", tileIDStr, func(tx *sql.Tx, tileID int64, _ *[]*gridwellv1.Event) error {
		return s.setFrozenTx(ctx, tx, home, tileID, frozen, claim)
	})
}

// SetFrozen is the standing freeze on a file's tile, the write home's rows
// take.
func (n *FileRows) SetFrozen(tileID int64, frozen bool, claim *bool) (changed bool, err error) {
	return n.rowWrite("SetFrozen", "tiles", tileID, tileRow(tileID), func(ctx context.Context, tx *sql.Tx) error {
		return n.s.setFrozenTx(ctx, tx, files, tileID, frozen, claim)
	})
}

// setFrozenTx is the one standing-freeze write. It is refused for a kind with
// nothing to go live to. claim is the value the writer saw, nil for the node's
// own write; a write landing where the row already is loses nothing, so only
// a freeze that moved under a writer asking to move it is refused.
func (s *Store) setFrozenTx(ctx context.Context, tx *sql.Tx, on side, tileID int64, frozen bool, claim *bool) error {
	var kind string
	var cur bool
	if err := liveRow(ctx, tx, on, tileID, "kind, url_frozen", &kind, &cur); err != nil {
		return err
	}
	if !rpc.KindOf(kind).Freezes() {
		return fmt.Errorf("%w: url_frozen only applies to url and shell tiles", ErrInvalidArgument)
	}
	if cur == frozen {
		return nil
	}
	if claim != nil && *claim != cur {
		return fmt.Errorf("%w: tile %d's freeze moved since the writer saw it", ErrVersionConflict, tileID)
	}
	_, err := tx.ExecContext(ctx, `UPDATE tiles SET url_frozen = ?, updated_at = ? WHERE id = ?`,
		boolToInt(frozen), s.now().Unix(), tileID)
	return err
}

// liveRow scans cols of a live row within one namespace into dests:
// ErrNotFound for a row that is retired or another namespace's.
func liveRow(ctx context.Context, q gridReader, on side, tileID int64, cols string, dests ...any) error {
	return notFound(q.QueryRowContext(ctx, `SELECT `+cols+` FROM tiles WHERE id = ? AND `+on.of("key")+` AND tombstoned = 0`, tileID).Scan(dests...))
}
