// Package store is the SQLite-backed persistence layer for Gridwell: one root
// grid, named in the `system` table, over a tree of grids and tiles. Every
// mutating method runs in one transaction, so refcount and tree invariants
// hold under concurrent callers, and publishes events for Subscribe to fan
// out.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	gridwellv1 "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/gwerr"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/internal/eventhub"
	"github.com/josephburnett/gridwell/internal/trace"

	_ "modernc.org/sqlite"
)

// Sentinel errors. api/gwerr owns the vocabulary; these are the store's
// call-site names, with errors.Is identity preserved.
var (
	ErrNotFound        = gwerr.ErrNotFound
	ErrOverlap         = gwerr.ErrOverlap
	ErrInvalidPath     = gwerr.ErrInvalidPath
	ErrInvalidArgument = gwerr.ErrInvalidArgument
	ErrNotURLTile      = gwerr.ErrNotURLTile
	ErrNotTextTile     = gwerr.ErrNotTextTile
	ErrNotDoorTile     = gwerr.ErrNotDoorTile
	ErrNotShellTile    = gwerr.ErrNotShellTile
	ErrNotWorkspace    = gwerr.ErrNotWorkspace
	ErrVersionConflict = gwerr.ErrVersionConflict
)

// notFound is err with a missing row read as ErrNotFound.
func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// Store wraps a SQLite database. It is safe for concurrent use.
type Store struct {
	db    *sql.DB
	now   func() time.Time // overridden in tests
	newID func() string    // overridden in tests
	hub   *eventhub.Hub[*gridwellv1.Event]
	// nodeID is injected by SetNodeID. "" is a bare test store, which
	// knows no id of its own and so holds every visit a layout could name.
	nodeID string
}

const (
	systemKeyRootGridID      = "root_grid_id"
	systemKeyNodeUUID        = "plugin_uuid" // the stored spelling: a key is never renamed
	systemKeyScratchGridID   = "scratch_grid_id"
	systemKeyTemplatesGridID = "templates_grid_id"
)

// Open opens a SQLite database at path, applies the schema, and mints the
// singleton grids. ":memory:" is the in-test store.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	// SQLite is single-writer at the file level; one connection eliminates
	// contention and gives deterministic transaction interleaving.
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(pragmas); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply pragmas: %w", err)
	}
	if _, err := db.Exec(systemDDL); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply system schema: %w", err)
	}
	if _, err := db.Exec(tablesDDL()); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	s := &Store{
		db:    db,
		now:   time.Now,
		newID: newUUID,
		hub:   eventhub.New(rpc.EventKey),
	}
	// Migrate before bootstrapping: bootstrap writes through the current
	// column set, and a v1 file's grids still carries the NOT NULL object_id
	// v10 removed, so a pre-migration insert fails its constraint.
	if err := s.applyMigrations(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply migrations: %w", err)
	}
	if _, err := db.Exec(tilesKeyIndexDDL + gridsKeyIndexDDL); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply the files' indexes: %w", err)
	}
	if err := s.bootstrap(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("bootstrap: %w", err)
	}
	// user_version alone cannot catch an unstamped DB the fast path stamped
	// as v1 without checking columns. Fail here, not at a later insert.
	if err := s.verifySchema(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// systemValue reads one row of the system KV table. ok is false when the key
// is absent, which every caller answers for itself.
func systemValue(ctx context.Context, q gridReader, key string) (string, bool, error) {
	var v string
	err := q.QueryRowContext(ctx, `SELECT value FROM system WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

// singletonGridKeys names every grid the node holds exactly one of. Open mints
// each absent one, so a read only ever finds them.
var singletonGridKeys = []string{systemKeyRootGridID, systemKeyScratchGridID, systemKeyTrashGridID, systemKeyTemplatesGridID}

// singletonGrid returns the grid a system key names. Absent is a store Open
// did not bootstrap, never a cue to mint.
func singletonGrid(ctx context.Context, q gridReader, key string) (int64, error) {
	v, ok, err := systemValue(ctx, q, key)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, fmt.Errorf("store: no %s singleton: %w", key, sql.ErrNoRows)
	}
	return strconv.ParseInt(v, 10, 64)
}

// bootstrap mints, in one transaction, every singleton grid the file lacks,
// keyed by the same system row a read finds it by, so an existing gridwell.db keeps
// its ids. The node uuid mint rides with the root's, never alone; no read
// takes it, since the config id is the node's (SetNodeID). Framing is not seeded: NULL already means never visited.
func (s *Store) bootstrap(ctx context.Context) error {
	var absent []string
	for _, key := range singletonGridKeys {
		_, ok, err := systemValue(ctx, s.db, key)
		if err != nil {
			return err
		}
		if !ok {
			absent = append(absent, key)
		}
	}
	if len(absent) == 0 {
		return nil
	}
	return s.withMutation(ctx, "Bootstrap", func(tx *sql.Tx, _ *[]*gridwellv1.Event) error {
		for _, key := range absent {
			id, err := insertGrid(ctx, tx, s.now().Unix())
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO system (key, value) VALUES (?, ?)`,
				key, strconv.FormatInt(id, 10)); err != nil {
				return err
			}
			if key == systemKeyRootGridID {
				if _, err := tx.ExecContext(ctx, `INSERT INTO system (key, value) VALUES (?, ?)`,
					systemKeyNodeUUID, s.newID()); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// parseID converts a string tile or grid id to int64 for SQL binding. Call
// sites map a garbage id to ErrNotFound on a read, because an id that cannot
// exist behaves like one that does not, and to ErrInvalidArgument on a write,
// because the caller asserted a malformed identity.
func parseID(s string) (int64, error) {
	return strconv.ParseInt(s, 10, 64)
}

// RootGridID returns the current root grid id as a decimal string.
func (s *Store) RootGridID(ctx context.Context) (string, error) {
	return s.singletonID(ctx, systemKeyRootGridID)
}

// singletonID is the singleton grid key names, as a decimal string.
func (s *Store) singletonID(ctx context.Context, key string) (string, error) {
	id, err := singletonGrid(ctx, s.db, key)
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(id, 10), nil
}

// ScratchGridID returns the id of this store's scratch grid. It holds the
// ephemeral visits, tiles opened without placing one on a visible grid. It
// never renders, and a row on it lives while a visit or a workspace tile's
// layout holds it (see heldByLayout).
func (s *Store) ScratchGridID(ctx context.Context) (string, error) {
	return s.singletonID(ctx, systemKeyScratchGridID)
}

// TemplatesGridID returns home's templates grid, an ordinary home grid whose
// tiles the + menu's strip lists.
func (s *Store) TemplatesGridID(ctx context.Context) (string, error) {
	return s.singletonID(ctx, systemKeyTemplatesGridID)
}

// templatePlacement is rpc.TemplatePlacement when grid is the templates
// grid, refused with its reason; on any other grid (w, h) stand.
func templatePlacement(ctx context.Context, q gridReader, grid int64, entering bool, x, y, w, h int64) (int64, int64, error) {
	templates, err := singletonGrid(ctx, q, systemKeyTemplatesGridID)
	if err != nil || grid != templates {
		return w, h, err
	}
	pw, ph, why := rpc.TemplatePlacement(entering, x, y, w, h)
	if why != "" {
		return w, h, fmt.Errorf("%w: %s", ErrInvalidArgument, why)
	}
	return pw, ph, nil
}

// Ephemeral reports that gridID is the scratch grid, so a tile on it is an
// ephemeral visit. An id that is not a home grid's is not.
func (s *Store) Ephemeral(ctx context.Context, gridID string) (bool, error) {
	id, err := parseID(gridID)
	if err != nil {
		return false, nil
	}
	return ephemeralGrid(ctx, s.db, id)
}

func ephemeralGrid(ctx context.Context, q gridReader, grid int64) (bool, error) {
	scratch, err := singletonGrid(ctx, q, systemKeyScratchGridID)
	return err == nil && grid == scratch, err
}

// SetNodeID injects the config id the binary verified against its DB at
// boot. The stored node uuid is a second, independently minted identity
// nothing outside this store sees: qualified links carry the config id,
// so a comparison against the mint could never match.
func (s *Store) SetNodeID(id string) { s.nodeID = id }

// RootFraming returns home's root framing, in the same three columns a
// root of the files keeps.
func (s *Store) RootFraming(ctx context.Context) (rpc.View, error) {
	rootID, err := singletonGrid(ctx, s.db, systemKeyRootGridID)
	if err != nil {
		return rpc.View{}, err
	}
	return s.rootFraming(rootID)
}

// GridFraming is the same fact for any grid of home, by its decimal id. Home
// declares its trashcan as a declared grid, and an entry carries the framing of
// the grid behind it exactly as a root does, so the two read one column set.
func (s *Store) GridFraming(gridID string) (rpc.View, error) {
	id, err := parseID(gridID)
	if err != nil {
		return rpc.View{}, err
	}
	return s.rootFraming(id)
}

// SetFraming is the one framing writer: how this grid looked when the user
// left it through this door, a float center plus the pane-size-independent
// zoom, onto the row that owns it. Exactly one target is set: req.TileID names
// a door tile, a door link included, since framing is per-door;
// req.RootGridID names a root grid, which has no door to carry it. Framing
// is not a content edit: no version claim, no bump.
func (s *Store) SetFraming(ctx context.Context, req *gridwellv1.SetFramingRequest) (*gridwellv1.Tile, error) {
	if req.RootGridId != "" {
		return nil, s.setRootFraming(ctx, req)
	}
	tileID, err := parseID(req.TileId)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid tile_id", ErrInvalidArgument)
	}
	f, err := rpc.FramingOf(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidArgument, err)
	}
	var out *gridwellv1.Tile
	err = s.withTileWrite(ctx, "SetFraming", tileID, func(tx *sql.Tx, events *[]*gridwellv1.Event) error {
		n, err := s.loadForWrite(ctx, tx, tileID, "", nil)
		if err != nil {
			return err
		}
		if !rpc.IsDoorKind(n.Kind) {
			return ErrNotDoorTile
		}
		if _, err := updateFraming(ctx, tx, home, tileID, 0, f, s.now().Unix()); err != nil {
			return err
		}
		out, err = s.emitTileChanged(ctx, tx, tileID, events)
		return err
	})
	return out, err
}

// setRootFraming is SetFraming's root arm: the write lands on the grid row and
// announces the framing itself, because a root has no tile to change and its
// listing did not change.
func (s *Store) setRootFraming(ctx context.Context, req *gridwellv1.SetFramingRequest) error {
	gridID, err := parseID(req.RootGridId)
	if err != nil {
		return fmt.Errorf("%w: invalid root_grid_id", ErrInvalidArgument)
	}
	f, err := rpc.FramingOf(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidArgument, err)
	}
	_, err = s.withRowWrite(ctx, "SetFraming/root", "grids", gridID, func(tx *sql.Tx, events *[]*gridwellv1.Event) error {
		n, err := updateFraming(ctx, tx, home, 0, gridID, f, s.now().Unix())
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		*events = append(*events, rpc.FramingEvent(req.RootGridId, f))
		return nil
	})
	return err
}

// Close releases the underlying database handle.
func (s *Store) Close() error {
	return s.db.Close()
}

// collect runs a query, drains its rows into a slice and closes them before
// returning. Every caller needs that: the store runs on one connection, so a
// cursor still open blocks the queries and writes the collected rows drive.
func collect[T any](ctx context.Context, q gridReader, scan func(*sql.Rows) (T, error), query string, args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func scanID(rows *sql.Rows) (int64, error) {
	var id int64
	err := rows.Scan(&id)
	return id, err
}

// withTx runs fn inside a transaction.
func (s *Store) withTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// readSnapshot is how a read of more than one statement sees one state of the
// database. Outside it, a write can land between a row and the blob it names
// and release that blob, so the read answers NotFound for a tile that exists.
func (s *Store) readSnapshot(ctx context.Context, fn func(*sql.Tx) error) error {
	return s.withTx(ctx, fn)
}

// withMutation runs fn in a transaction and, on commit, publishes the events
// fn appended, in order. Every store write goes through it (test/boundary
// pins it), so it is where a write says it happened: what it touched comes
// from its events, or from rows for a write that has none (Namespace.write).
func (s *Store) withMutation(ctx context.Context, verb string, fn func(tx *sql.Tx, events *[]*gridwellv1.Event) error, rows ...string) error {
	var events []*gridwellv1.Event
	start := time.Now()
	err := s.withTx(ctx, func(tx *sql.Tx) error { return fn(tx, &events) })
	kv := touched(events, rows)
	kv["ms"] = strconv.FormatFloat(float64(time.Since(start).Microseconds())/1000, 'f', 1, 64)
	if errors.Is(err, errUnchanged) {
		trace.Emit("store", "write", verb+" unchanged", kv)
		return nil
	}
	if err != nil {
		trace.Emit("store", "write", verb+" error: "+err.Error(), kv)
		return err
	}
	trace.Emit("store", "write", verb, kv)
	for _, ev := range events {
		s.publish(ev)
	}
	return nil
}

// errUnchanged rolls back a row write that left its row as it found it.
var errUnchanged = errors.New("store: write changed nothing")

// tileWrite is withTileWrite on the tile tileIDStr names, answering its row as
// the write left it: framing, a capture, the freeze.
func (s *Store) tileWrite(ctx context.Context, verb, tileIDStr string, write func(tx *sql.Tx, tileID int64, events *[]*gridwellv1.Event) error) (*gridwellv1.Tile, error) {
	tileID, err := parseID(tileIDStr)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid tile_id", ErrInvalidArgument)
	}
	var out *gridwellv1.Tile
	err = s.withTileWrite(ctx, verb, tileID, func(tx *sql.Tx, events *[]*gridwellv1.Event) error {
		if err := write(tx, tileID, events); err != nil {
			return err
		}
		out, err = s.emitTileChanged(ctx, tx, tileID, events)
		return err
	})
	return out, err
}

// withTileWrite is withRowWrite on one existing tile row: framing, layout, a
// capture.
func (s *Store) withTileWrite(ctx context.Context, verb string, tileID int64, fn func(tx *sql.Tx, events *[]*gridwellv1.Event) error) error {
	_, err := s.withRowWrite(ctx, verb, "tiles", tileID, fn)
	return err
}

// withRowWrite is withMutation for a write without a claim to one existing
// row of table. One that lands where the row already is rolls back, so it
// neither stamps updated_at nor tells a subscriber, because every open view
// would re-read and re-settle against a change that is not one. The row is
// compared whole, columns off the wire included. changed is false for that
// roll-back, so a caller announcing the write itself can stay silent too.
func (s *Store) withRowWrite(ctx context.Context, verb, table string, id int64, fn func(tx *sql.Tx, events *[]*gridwellv1.Event) error, rows ...string) (changed bool, err error) {
	err = s.withMutation(ctx, verb, func(tx *sql.Tx, events *[]*gridwellv1.Event) error {
		changed = false
		before, err := rowImage(ctx, tx, table, id)
		if err != nil {
			return err
		}
		if err := fn(tx, events); err != nil {
			return err
		}
		after, err := rowImage(ctx, tx, table, id)
		if err != nil {
			return err
		}
		if after == before {
			return errUnchanged
		}
		changed = true
		return nil
	}, rows...)
	return changed && err == nil, err
}

// rowImage is a row of table ("tiles" or "grids") as one comparable value,
// every column but updated_at. A missing row is the empty image, so the
// write's own load reports it.
func rowImage(ctx context.Context, tx *sql.Tx, table string, id int64) (string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT * FROM `+table+` WHERE id = ?`, id)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	if !rows.Next() {
		return "", rows.Err()
	}
	cols, err := rows.Columns()
	if err != nil {
		return "", err
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return "", err
	}
	var b strings.Builder
	for i, c := range cols {
		if c != "updated_at" {
			fmt.Fprintf(&b, "%s=%#v;", c, vals[i])
		}
	}
	return b.String(), rows.Err()
}

// touched names the entities a mutation changed, or was asked to change when
// it rolled back, and for a single-tile write its kind and the version it
// left behind.
func touched(events []*gridwellv1.Event, rows []string) map[string]string {
	if len(events) == 0 && len(rows) == 0 {
		return map[string]string{}
	}
	keys := append([]string(nil), rows...)
	for _, ev := range events {
		keys = append(keys, rpc.EventKey(ev))
	}
	kv := map[string]string{"keys": strings.Join(keys, " ")}
	if len(events) == 1 {
		if t := events[0].GetTileChanged().GetTile(); t != nil {
			kv["kind"], kv["v"] = t.Kind, strconv.FormatInt(t.Version, 10)
		}
	}
	return kv
}
