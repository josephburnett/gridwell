package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/internal/doctype"
)

// MaxBlobBytes caps a single uploaded text-tile blob size; see
// rpc.MaxContentBytes.
const MaxBlobBytes = rpc.MaxContentBytes

// claimContentVersion runs write as one mutation named verb on row tileID,
// handed the row its content claim holds for (ClaimVersion), and answers the
// tile write returns. Its callers are home's content writes: WriteContent's
// text, url and workspace arms, and RenameTile.
func (s *Store) claimContentVersion(ctx context.Context, verb string, tileID, claimed int64,
	write func(tx *sql.Tx, t *gridwellv1.Tile, events *[]*gridwellv1.Event) (*gridwellv1.Tile, error)) (*gridwellv1.Tile, error) {
	var out *gridwellv1.Tile
	err := s.withMutation(ctx, verb, func(tx *sql.Tx, events *[]*gridwellv1.Event) error {
		t, err := s.loadTile(ctx, tx, tileID)
		if err == nil {
			err = ClaimVersion(t, claimed)
		}
		if err == nil {
			out, err = write(tx, t, events)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteClaim verifies a delete's claims against row t, its version and its
// placement (withGrid is ClaimPlacement's), so a delete takes only what the
// user was looking at; one with no placement claim is the node's own, a reap.
func DeleteClaim(t *gridwellv1.Tile, req *gridwellv1.DeleteTileRequest, withGrid bool) error {
	if req.GetClaim() == nil {
		return nil
	}
	if err := ClaimVersion(t, req.ClaimVersion); err != nil {
		return err
	}
	return ClaimPlacement(t, req.Claim, withGrid)
}

// loadForWrite is the shared preamble for an unclaimed single-tile mutation:
// load the row and, unless wantKind is "", guard its kind. No version is
// consulted, because these writes are last-writer-wins.
func (s *Store) loadForWrite(ctx context.Context, tx *sql.Tx, tileID int64, wantKind string, wrongKindErr error) (*gridwellv1.Tile, error) {
	n, err := s.loadTile(ctx, tx, tileID)
	if err != nil {
		return nil, err
	}
	if wantKind != "" && n.Kind != wantKind {
		return nil, wrongKindErr
	}
	return n, nil
}

// emitTileChanged reloads tileID and appends a TileChanged event for it. It is
// the tail of every write that is not a content edit, since none of those may
// bump the version; the event still carries the whole tile, so a capture
// reaches every client as last-writer-wins state. Content writers go through
// finishContentEdit.
func (s *Store) emitTileChanged(ctx context.Context, tx *sql.Tx, tileID int64, events *[]*gridwellv1.Event) (*gridwellv1.Tile, error) {
	out, err := s.loadTile(ctx, tx, tileID)
	if err != nil {
		return nil, err
	}
	*events = append(*events, &gridwellv1.Event{Payload: &gridwellv1.Event_TileChanged{TileChanged: &gridwellv1.TileChanged{Tile: out}}})
	return out, nil
}

// finishContentEdit is the coda for a user content mutation: bump the version,
// then publish through emitTileChanged. Two named helpers rather than a
// per-method open-coded bump is what keeps "a content edit bumps, everything
// else does not" from drifting; version_rule_test.go pins the table.
func (s *Store) finishContentEdit(ctx context.Context, tx *sql.Tx, tileID int64, events *[]*gridwellv1.Event) (*gridwellv1.Tile, error) {
	if err := s.bumpTileVersion(ctx, tx, tileID); err != nil {
		return nil, err
	}
	return s.emitTileChanged(ctx, tx, tileID, events)
}

// createTile is the shared scaffolding for the Create* methods. The insert
// closure receives the canonical gridID and the current timestamp, inserts the
// row and returns its id. named latches the row's name as typed, the one place
// a create sets alt_user.
func (s *Store) createTile(
	ctx context.Context,
	gridIDStr string, x, y, w, h int64, named bool,
	insert func(tx *sql.Tx, gridID, now int64) (tileID int64, err error),
) (*gridwellv1.Tile, error) {
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("%w: w and h must be positive", ErrInvalidArgument)
	}
	var out *gridwellv1.Tile
	err := s.withMutation(ctx, "CreateTile", func(tx *sql.Tx, events *[]*gridwellv1.Event) error {
		// grid_id is authoritative; no descent path is on the wire.
		gid, err := s.destGrid(ctx, tx, gridIDStr)
		if err != nil {
			return err
		}
		pw, ph, err := templatePlacement(ctx, tx, gid, true, x, y, w, h)
		if err != nil {
			return err
		}

		over, err := overlapsExisting(ctx, tx, gid, x, y, pw, ph)
		if err != nil {
			return err
		}
		if over {
			return ErrOverlap
		}

		tileID, err := insert(tx, gid, s.now().Unix())
		if err != nil {
			return err
		}
		if pw != w || ph != h {
			if _, err := tx.ExecContext(ctx, `UPDATE tiles SET w = ?, h = ? WHERE id = ?`, pw, ph, tileID); err != nil {
				return err
			}
		}
		if named {
			if _, err := tx.ExecContext(ctx, `UPDATE tiles SET alt_user = 1 WHERE id = ?`, tileID); err != nil {
				return err
			}
		}
		if err := s.bumpGridVersion(ctx, tx, events, gid); err != nil {
			return err
		}
		out, err = s.emitTileChanged(ctx, tx, tileID, events)
		return err
	})
	return out, err
}

// CreateDoor creates a door owning a fresh empty child grid, never visited.
// Label is stored as alt_text; a door has no content
// to derive an alt from, so this is that column's only writer for doors.
func (s *Store) CreateDoor(ctx context.Context, gridID string, x, y, w, h int64, label string, named bool) (*gridwellv1.Tile, error) {
	return s.createTile(ctx, gridID, x, y, w, h, named,
		func(tx *sql.Tx, gid, now int64) (int64, error) {
			childGridID, err := insertGrid(ctx, tx, now)
			if err != nil {
				return 0, fmt.Errorf("insert child grid: %w", err)
			}
			return insertDoorRow(ctx, tx, gid, x, y, w, h, childGridID, label, now)
		})
}

// CreateDoorToOtherNamespace creates a door that is a door onto an existing grid rather
// than the owner of one. It allocates no child grid and holds no refcount: the
// child is owned by whoever created it and named by a qualified "<uuid>/<id>"
// string, so deleting the door removes only the link. view carries the
// source's framing when the door is a cross-namespace copy of a framed one, so
// the link previews and descends where the source did.
func (s *Store) CreateDoorToOtherNamespace(ctx context.Context, gridID string, x, y, w, h int64, childGridID, alt string, named bool, view rpc.View) (*gridwellv1.Tile, error) {
	vcx, vcy, vzoom := viewArgs(view)
	if childGridID == "" {
		return nil, fmt.Errorf("%w: child_grid_id required", ErrInvalidArgument)
	}
	return s.createTile(ctx, gridID, x, y, w, h, named,
		func(tx *sql.Tx, gid, now int64) (int64, error) {
			return insertTile(ctx, tx, "door to another namespace", gid, rpc.KindDoor, x, y, w, h, now,
				"view_cx, view_cy, view_zoom, child_grid_id, alt_text", vcx, vcy, vzoom, childGridID, alt)
		})
}

// CreateText creates a markdown text tile.
func (s *Store) CreateText(ctx context.Context, gridID string, x, y, w, h int64, data []byte) (*gridwellv1.Tile, error) {
	if int64(len(data)) > MaxBlobBytes {
		return nil, fmt.Errorf("%w: text too large", ErrInvalidArgument)
	}
	hash := hashBytes(data)
	alt := doctype.AltFromSource(string(data))
	return s.createTile(ctx, gridID, x, y, w, h, false,
		func(tx *sql.Tx, gid, now int64) (int64, error) {
			blobID, err := s.putBlob(ctx, tx, hash, data, mediaMarkdown)
			if err != nil {
				return 0, err
			}
			tileID, err := insertTile(ctx, tx, "text tile", gid, rpc.KindText, x, y, w, h, now, "blob_id, alt_text", blobID, alt)
			if err != nil {
				return 0, err
			}
			if err := s.incBlobRefcount(ctx, tx, blobID); err != nil {
				return 0, err
			}
			return tileID, nil
		})
}

// insertTile is the one INSERT a create runs: a kind's row at its placement
// and time, with cols set to vals; what names it in an error.
func insertTile(ctx context.Context, tx *sql.Tx, what string, gridID int64, kind string, x, y, w, h, now int64,
	cols string, vals ...any) (int64, error) {
	args := append([]any{gridID, kind, x, y, w, h, now, now}, vals...)
	res, err := tx.ExecContext(ctx, `INSERT INTO tiles (grid_id, kind, x, y, w, h, created_at, updated_at, `+cols+`)
		VALUES (`+placeholders(len(args))+`)`, args...)
	if err != nil {
		return 0, fmt.Errorf("insert %s: %w", what, err)
	}
	return res.LastInsertId()
}

// insertDoorRow is the interior door's INSERT, shared by CreateDoor and the
// trash's month doors.
func insertDoorRow(ctx context.Context, tx *sql.Tx, gridID, x, y, w, h, childGridID int64, label string, now int64) (int64, error) {
	return insertTile(ctx, tx, "interior door", gridID, rpc.KindDoor, x, y, w, h, now, "child_grid_id, alt_text", childGridID, label)
}

// insertURLRow is the url INSERT, shared by CreateURL and CreateScratchURL.
func insertURLRow(ctx context.Context, tx *sql.Tx, gridID, x, y, w, h int64, url, name string, now int64) (int64, error) {
	return insertTile(ctx, tx, "url tile", gridID, rpc.KindURL, x, y, w, h, now, "url_string, alt_text", url, name)
}

// CreateURL creates a url tile. An empty url is the legal unconfigured state:
// drop first, prompt on first descent, and the address arrives later through
// WriteContent's url arm. A name, typed or captured, is the one a copy across
// namespaces carries (CLAUDE.md, 2026-10-20); a new url has none.
func (s *Store) CreateURL(ctx context.Context, gridID string, x, y, w, h int64, url, name string, named bool) (*gridwellv1.Tile, error) {
	urlString := strings.TrimSpace(url)
	if urlString != "" && !rpc.HTTPAddress(urlString) {
		return nil, fmt.Errorf("%w: only http/https URLs allowed", ErrInvalidArgument)
	}
	return s.createTile(ctx, gridID, x, y, w, h, named,
		func(tx *sql.Tx, gid, now int64) (int64, error) {
			return insertURLRow(ctx, tx, gid, x, y, w, h, urlString, name, now)
		})
}

// createScratch is createTile for the scratch grid: the grid comes from
// the scratch singleton rather than the caller, and there is no overlap check because
// the scratch grid is never rendered and two visits may share a cell.
func (s *Store) createScratch(
	ctx context.Context,
	insert func(tx *sql.Tx, gridID, now int64) (tileID int64, err error),
) (*gridwellv1.Tile, error) {
	gridID, err := singletonGrid(ctx, s.db, systemKeyScratchGridID)
	if err != nil {
		return nil, err
	}
	var out *gridwellv1.Tile
	err = s.withMutation(ctx, "CreateScratch", func(tx *sql.Tx, events *[]*gridwellv1.Event) error {
		tileID, err := insert(tx, gridID, s.now().Unix())
		if err != nil {
			return err
		}
		if err := s.bumpGridVersion(ctx, tx, events, gridID); err != nil {
			return err
		}
		out, err = s.emitTileChanged(ctx, tx, tileID, events)
		return err
	})
	return out, err
}

// CreateScratchURL creates a url tile in the scratch grid: descending into a
// url without placing a tile. The tile is otherwise normal and persistent.
// See ScratchGridID.
func (s *Store) CreateScratchURL(ctx context.Context, url string) (*gridwellv1.Tile, error) {
	urlString := strings.TrimSpace(url)
	if !rpc.HTTPAddress(urlString) {
		return nil, fmt.Errorf("%w: only http/https URLs allowed", ErrInvalidArgument)
	}
	return s.createScratch(ctx, func(tx *sql.Tx, gridID, now int64) (int64, error) {
		return insertURLRow(ctx, tx, gridID, 0, 0, 1, 1, urlString, "", now)
	})
}

// CreateScratchShell is CreateScratchURL's shell twin. Its visit closes to
// the trash, and its tmux runs until the row is destroyed there.
func (s *Store) CreateScratchShell(ctx context.Context) (*gridwellv1.Tile, error) {
	return s.createScratch(ctx, func(tx *sql.Tx, gridID, now int64) (int64, error) {
		return insertTile(ctx, tx, "scratch shell tile", gridID, rpc.KindShell, 0, 0, 1, 1, now, "alt_text", shellName)
	})
}

// The columns a text scroll write touches, here and in Namespace.SetTextScroll.
// The mode rides beside the scroll on every row but a link.
const (
	textScrollSet = `text_x = ?, text_y = ?, text_w = ?, text_h = ?`
	textModeSet   = `, text_mode = ?`
)

// SetTextScroll updates a text tile's scroll and its rendered or text
// mode. Like SetFraming this is framing, not content: no claim, no bump.
func (s *Store) SetTextScroll(ctx context.Context, tileIDStr string, textX, textY, textW, textH int64, textMode string) (*gridwellv1.Tile, error) {
	return s.tileWrite(ctx, "SetTextScroll", tileIDStr, func(tx *sql.Tx, tileID int64, _ *[]*gridwellv1.Event) error {
		n, err := s.loadForWrite(ctx, tx, tileID, rpc.KindText, ErrNotTextTile)
		if err != nil {
			return err
		}
		if rpc.LeafLink(n) {
			// A link row persists the scroll only: the CHECK keeps
			// text_mode NULL on a link, because framing is per-link local and
			// the mode is not.
			_, err := tx.ExecContext(ctx,
				`UPDATE tiles SET `+textScrollSet+`, updated_at = ? WHERE id = ?`,
				textX, textY, textW, textH, s.now().Unix(), tileID)
			return err
		}
		var textModeArg any
		if textMode != "" {
			textModeArg = textMode
		}
		_, err = tx.ExecContext(ctx,
			`UPDATE tiles SET `+textScrollSet+textModeSet+`, updated_at = ? WHERE id = ?`,
			textX, textY, textW, textH, textModeArg, s.now().Unix(), tileID)
		return err
	})
}

// destroyRefusal is why a delete naming its stage is refused where the tile
// is: in the trash a delete that does not destroy, outside it one that does.
func destroyRefusal(req *gridwellv1.DeleteTileRequest, inTrash bool) error {
	switch {
	case req.Destroy == nil || req.GetDestroy() == inTrash:
		return nil
	case inTrash:
		return fmt.Errorf("%w: the tile is already in the trash; a delete with destroy destroys it for good", ErrInvalidArgument)
	}
	return fmt.Errorf("%w: only a tile in the trash is destroyed; delete moves it there first", ErrInvalidArgument)
}

// DeleteTile is the user's discard gesture, in two stages. A tile outside the
// trash tree, an ended visit's included, moves into the trashcan's
// current-month subgrid, same id and same row, so links keep resolving; a
// second delete, on a tile already in the trash tree, destroys it and releases
// its blobs and its interior child grid. A request that names its stage
// (destroy) is refused at the other one. A visit a workspace tile's layout
// holds stays for it and the delete answers done: a visit lives while a pane
// or a layout holds it, and the pane that ends it cannot see every layout.
// What a destroy releases is tileRefs's to say.
func (s *Store) DeleteTile(ctx context.Context, req *gridwellv1.DeleteTileRequest) error {
	tileID, err := parseID(req.TileId)
	if err != nil {
		return fmt.Errorf("%w: invalid tile_id", ErrInvalidArgument)
	}
	return s.withMutation(ctx, "DeleteTile", func(tx *sql.Tx, events *[]*gridwellv1.Event) error {
		t, err := s.loadForWrite(ctx, tx, tileID, "", nil)
		if err != nil {
			return err
		}
		if err := DeleteClaim(t, req, true); err != nil {
			return err
		}
		srcGrid, err := gridRow(ctx, tx, t.GridId)
		if err != nil {
			return fmt.Errorf("tile %d: bad grid_id %q: %w", tileID, t.GridId, err)
		}
		if held, err := s.heldByLayout(ctx, tx, srcGrid, tileID); err != nil || held {
			return err
		}
		destroy, err := s.inTrash(ctx, tx, srcGrid)
		if err != nil {
			return err
		}
		if err := destroyRefusal(req, destroy); err != nil {
			return err
		}
		if !destroy {
			return s.moveTileToTrash(ctx, tx, events, t)
		}
		if err := s.destroy(ctx, tx, tileID, t.Kind, t.ChildGridId, t.BlobId, t.PreviewBlobId); err != nil {
			return err
		}
		if err := s.bumpGridVersion(ctx, tx, events, srcGrid); err != nil {
			return err
		}
		return s.tileLeft(ctx, tx, events, srcGrid, tileID)
	})
}
