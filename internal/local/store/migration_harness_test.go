package store

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/internal/eventhub"
)

// The migration test harness: it builds genuine old files from the frozen
// tablesV1 text, walks them forward with the production engine, and
// fingerprints schemas so a migrated DB compares to a fresh one. The tests
// that use it live in migrations_test.go.

// ── schema fingerprint (order-insensitive) ───────────────────────────────────
//
// colFP and the column readers are schema_check.go's, so the equivalence tests
// and the startup guard fingerprint columns the same way.

// idxFP is an index's identity: uniqueness + its ordered column list.
type idxFP struct {
	unique bool
	cols   string
}

// tableFP fingerprints one table: columns by name, indexes by name, and the
// foreign-key count, which is enough for additive evolution.
type tableFP struct {
	columns map[string]colFP
	indexes map[string]idxFP
	fkCount int
}

// schemaFingerprint reads every user table through PRAGMA introspection. Never
// raw sqlite_master text, which diverges by construction between inline DDL
// and ADD COLUMN.
func schemaFingerprint(t *testing.T, db *sql.DB) map[string]tableFP {
	t.Helper()
	out := map[string]tableFP{}
	for _, name := range userTables(t, db) {
		out[name] = tableFP{
			columns: tableColumnsFP(t, db, name),
			indexes: tableIndexesFP(t, db, name),
			fkCount: foreignKeyCount(t, db, name),
		}
	}
	return out
}

// userTables and tableColumnsFP wrap the production readers in schema_check.go,
// so the tests and the startup guard read columns the same way.
func userTables(t *testing.T, db *sql.DB) []string {
	t.Helper()
	names, err := userTableNames(context.Background(), db)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	return names
}

func tableColumnsFP(t *testing.T, db *sql.DB, table string) map[string]colFP {
	t.Helper()
	cols, err := tableColumnFPs(context.Background(), db, table)
	if err != nil {
		t.Fatalf("table_info %s: %v", table, err)
	}
	return cols
}

func tableIndexesFP(t *testing.T, db *sql.DB, table string) map[string]idxFP {
	t.Helper()
	rows, err := db.Query("PRAGMA index_list(" + table + ")")
	if err != nil {
		t.Fatalf("index_list %s: %v", table, err)
	}
	type idxRow struct {
		name   string
		unique bool
	}
	var idxs []idxRow
	for rows.Next() {
		var (
			seq     int
			name    string
			unique  int
			origin  string
			partial int
		)
		if err := rows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			rows.Close()
			t.Fatalf("scan index_list: %v", err)
		}
		idxs = append(idxs, idxRow{name: name, unique: unique != 0})
	}
	rows.Close()

	out := map[string]idxFP{}
	for _, ix := range idxs {
		out[ix.name] = idxFP{unique: ix.unique, cols: indexColumns(t, db, ix.name)}
	}
	return out
}

func indexColumns(t *testing.T, db *sql.DB, index string) string {
	t.Helper()
	rows, err := db.Query("PRAGMA index_info(" + index + ")")
	if err != nil {
		t.Fatalf("index_info %s: %v", index, err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var (
			seqno int
			cid   int
			name  sql.NullString
		)
		if err := rows.Scan(&seqno, &cid, &name); err != nil {
			t.Fatalf("scan index_info: %v", err)
		}
		cols = append(cols, name.String) // index_info yields columns in order
	}
	return strings.Join(cols, ",")
}

func foreignKeyCount(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	rows, err := db.Query("PRAGMA foreign_key_list(" + table + ")")
	if err != nil {
		t.Fatalf("foreign_key_list %s: %v", table, err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		n++
	}
	return n
}

// compareFingerprints fails for every divergence between a fresh schema and a
// migrated one, naming the offending table.column.
func compareFingerprints(t *testing.T, want, got map[string]tableFP) {
	t.Helper()
	for name, w := range want {
		g, ok := got[name]
		if !ok {
			t.Errorf("table %q present in fresh schema, missing after migration", name)
			continue
		}
		for col, wc := range w.columns {
			gc, ok := g.columns[col]
			if !ok {
				t.Errorf("%s.%s missing after migration", name, col)
				continue
			}
			if wc != gc {
				t.Errorf("%s.%s differs: fresh=%+v migrated=%+v", name, col, wc, gc)
			}
		}
		for col := range g.columns {
			if _, ok := w.columns[col]; !ok {
				t.Errorf("%s.%s present after migration but absent in fresh schema", name, col)
			}
		}
		if !reflect.DeepEqual(w.indexes, g.indexes) {
			t.Errorf("%s indexes differ: fresh=%v migrated=%v", name, w.indexes, g.indexes)
		}
		if w.fkCount != g.fkCount {
			t.Errorf("%s foreign-key count differs: fresh=%d migrated=%d", name, w.fkCount, g.fkCount)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("table %q present after migration but absent in fresh schema", name)
		}
	}
}

// ── building and migrating old DBs ────────────────────────────────────────────

// storeOver wraps an open *sql.DB in a Store with a deterministic clock, so
// the harness can drive real internal methods against a hand-built file.
func storeOver(db *sql.DB) *Store {
	s := &Store{db: db, hub: eventhub.New(rpc.EventKey)}
	seedDeterministic(s)
	return s
}

// sessionDDLV1 is the frozen `session` table as every pre-v10 binary created
// it. A genuine old file has it, so the harness must build one that does, or
// the v10 drop would be tested against a table that was never there.
const sessionDDLV1 = `
CREATE TABLE IF NOT EXISTS session (
    id   INTEGER PRIMARY KEY CHECK (id = 1),
    data BLOB NOT NULL
);
`

// connectionsDDLAdHoc is the `connections` table exactly as
// internal/connection created it before v13. Frozen for the same reason
// sessionDDLV1 is: built from today's descriptor, the adoption would be tested
// against a table the current shape had just created.
const connectionsDDLAdHoc = `
CREATE TABLE IF NOT EXISTS connections (
  name        TEXT    PRIMARY KEY,
  remote_root TEXT    NOT NULL DEFAULT '',
  deleted     INTEGER NOT NULL DEFAULT 0
);`

// connRow is every column the connections table has, so a row is compared in
// full and not by a sample.
type connRow struct {
	name       string
	remoteRoot string
	deleted    int64
}

// connectionRows reads every connections row, ordered by name.
func connectionRows(t *testing.T, db *sql.DB) []connRow {
	t.Helper()
	rows, err := db.Query(`SELECT name, remote_root, deleted FROM connections ORDER BY name`)
	if err != nil {
		t.Fatalf("read connections: %v", err)
	}
	defer rows.Close()
	var out []connRow
	for rows.Next() {
		var r connRow
		if err := rows.Scan(&r.name, &r.remoteRoot, &r.deleted); err != nil {
			t.Fatalf("scan connection row: %v", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// buildDBAtV1 creates a file DB from the frozen tablesV1 text, never the
// current tablesDDL(), and stamps application_id and user_version=1: a
// faithful DB written by a v1 binary.
func buildDBAtV1(t *testing.T, path string) (*sql.DB, string) {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open v1 db: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	for _, ddl := range []string{pragmas, systemDDL, tablesV1, sessionDDLV1} {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatalf("apply v1 ddl: %v", err)
		}
	}
	// Raw inserts against the v1 columns, not bootstrap: the production
	// bootstrap writes the current grids shape, which does not carry the NOT
	// NULL v1 object_id.
	res, err := db.ExecContext(ctx,
		`INSERT INTO grids (object_id, created_at, updated_at) VALUES ('v1-root', 100, 100)`)
	if err != nil {
		t.Fatalf("seed v1 root grid: %v", err)
	}
	rootRow := mustID(t, res)
	// The root framing keys a v1 binary wrote, as string literals because v11
	// retired the constants. A genuine old file still has them.
	for _, kv := range [][2]string{
		{systemKeyRootGridID, strconv.FormatInt(rootRow, 10)},
		{"root_view_cx", "0"},
		{"root_view_cy", "0"},
		{"root_zoom", "0"},
	} {
		if _, err := db.ExecContext(ctx,
			`INSERT INTO system (key, value) VALUES (?, ?)`, kv[0], kv[1]); err != nil {
			t.Fatalf("seed v1 system key %s: %v", kv[0], err)
		}
	}
	s := storeOver(db)
	if err := s.setPragmaInt(ctx, "application_id", applicationID); err != nil {
		t.Fatalf("stamp application_id: %v", err)
	}
	if err := s.setPragmaInt(ctx, "user_version", 1); err != nil {
		t.Fatalf("stamp user_version: %v", err)
	}
	root, err := singletonGrid(ctx, db, systemKeyRootGridID)
	if err != nil {
		t.Fatalf("root grid id: %v", err)
	}
	return db, strconv.FormatInt(root, 10)
}

// applyMigrationsUpTo runs migrateUp over the canonical list, stopping at n, to
// place a DB at a specific historical version.
func applyMigrationsUpTo(t *testing.T, db *sql.DB, n int) {
	t.Helper()
	if err := storeOver(db).migrateUp(context.Background(), migrations, n); err != nil {
		t.Fatalf("migrate up to v%d: %v", n, err)
	}
}

// assertColumn fails unless table has a column of the given name.
func assertColumn(t *testing.T, db *sql.DB, table, column string) {
	t.Helper()
	if _, ok := tableColumnsFP(t, db, table)[column]; !ok {
		t.Errorf("%s.%s: expected column not present after migration", table, column)
	}
}

// addColumn builds a migration run-func executing a single DDL statement.
func addColumn(ddl string) func(ctx context.Context, tx *sql.Tx) error {
	return func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, ddl)
		return err
	}
}

// ── representative v1 data ────────────────────────────────────────────────────

// v1Seed captures the ids and values seeded into a v1 DB, so a later verify can
// assert they survived byte-for-byte.
type v1Seed struct {
	textTileID  int64
	textBlobID  int64
	textBytes   []byte
	textMedia   string
	urlTileID   int64
	urlString   string
	doorTileID  int64
	childGridID int64
}

// seedV1 inserts one of each data kind the user cares about with raw INSERTs
// against the frozen v1 columns, so it keeps working as the live schema grows.
func seedV1(t *testing.T, db *sql.DB, rootID string) v1Seed {
	t.Helper()
	ctx := context.Background()
	root, err := strconv.ParseInt(rootID, 10, 64)
	if err != nil {
		t.Fatalf("parse root id: %v", err)
	}
	const now = 1735689600 // 2025-01-01, fixed
	fx := v1Seed{
		textBytes: []byte("# seeded markdown"),
		textMedia: "text/markdown",
		urlString: "https://seed.example",
	}

	res, err := db.ExecContext(ctx,
		`INSERT INTO blobs (hash, data, refcount, media_type) VALUES (?, ?, 1, ?)`,
		"seedhash", fx.textBytes, fx.textMedia)
	if err != nil {
		t.Fatalf("seed blob: %v", err)
	}
	fx.textBlobID = mustID(t, res)

	res, err = db.ExecContext(ctx,
		`INSERT INTO tiles (object_id, grid_id, kind, x, y, w, h, blob_id, alt_text, created_at, updated_at)
		 VALUES ('seed-text', ?, 'text', 0, 0, 1, 1, ?, 'seed', ?, ?)`,
		root, fx.textBlobID, now, now)
	if err != nil {
		t.Fatalf("seed text tile: %v", err)
	}
	fx.textTileID = mustID(t, res)

	res, err = db.ExecContext(ctx,
		`INSERT INTO tiles (object_id, grid_id, kind, x, y, w, h, url_string, created_at, updated_at)
		 VALUES ('seed-url', ?, 'url', 2, 0, 1, 1, ?, ?, ?)`,
		root, fx.urlString, now, now)
	if err != nil {
		t.Fatalf("seed url tile: %v", err)
	}
	fx.urlTileID = mustID(t, res)

	res, err = db.ExecContext(ctx,
		`INSERT INTO grids (object_id, created_at, updated_at) VALUES ('seed-child', ?, ?)`,
		now, now)
	if err != nil {
		t.Fatalf("seed child grid: %v", err)
	}
	fx.childGridID = mustID(t, res)

	res, err = db.ExecContext(ctx,
		`INSERT INTO tiles (object_id, grid_id, kind, x, y, w, h, child_grid_id, created_at, updated_at)
		 VALUES ('seed-door', ?, 'well', 4, 0, 1, 1, ?, ?, ?)`,
		root, fx.childGridID, now, now)
	if err != nil {
		t.Fatalf("seed door tile: %v", err)
	}
	fx.doorTileID = mustID(t, res)
	return fx
}

// verifyV1Survived re-reads the seeded rows over the v1 columns, so it works at
// any schema version, and asserts every value is unchanged.
func verifyV1Survived(t *testing.T, db *sql.DB, fx v1Seed) {
	t.Helper()
	ctx := context.Background()

	var (
		data  []byte
		media string
	)
	if err := db.QueryRowContext(ctx,
		`SELECT data, media_type FROM blobs WHERE id = ?`, fx.textBlobID).Scan(&data, &media); err != nil {
		t.Fatalf("read seeded blob: %v", err)
	}
	if string(data) != string(fx.textBytes) || media != fx.textMedia {
		t.Errorf("seeded blob changed: data=%q media=%q", data, media)
	}

	var (
		kind   string
		blobID sql.NullInt64
	)
	if err := db.QueryRowContext(ctx,
		`SELECT kind, blob_id FROM tiles WHERE id = ?`, fx.textTileID).Scan(&kind, &blobID); err != nil {
		t.Fatalf("read seeded text tile: %v", err)
	}
	if kind != "text" || !blobID.Valid || blobID.Int64 != fx.textBlobID {
		t.Errorf("seeded text tile changed: kind=%q blob_id=%v", kind, blobID)
	}

	var urlStr sql.NullString
	if err := db.QueryRowContext(ctx,
		`SELECT kind, url_string FROM tiles WHERE id = ?`, fx.urlTileID).Scan(&kind, &urlStr); err != nil {
		t.Fatalf("read seeded url tile: %v", err)
	}
	if kind != "url" || urlStr.String != fx.urlString {
		t.Errorf("seeded url tile changed: kind=%q url=%q", kind, urlStr.String)
	}

	var child sql.NullInt64
	if err := db.QueryRowContext(ctx,
		`SELECT kind, child_grid_id FROM tiles WHERE id = ?`, fx.doorTileID).Scan(&kind, &child); err != nil {
		t.Fatalf("read seeded door tile: %v", err)
	}
	if respelled(kind) != rpc.KindDoor || !child.Valid || child.Int64 != fx.childGridID {
		t.Errorf("seeded door tile changed: kind=%q child=%v", kind, child)
	}

	var n int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM grids WHERE id = ?`, fx.childGridID).Scan(&n); err != nil {
		t.Fatalf("read seeded child grid: %v", err)
	}
	if n != 1 {
		t.Errorf("seeded child grid missing after migration")
	}
}

func mustID(t *testing.T, res sql.Result) int64 {
	t.Helper()
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("last insert id: %v", err)
	}
	return id
}

// ── per-migration fixtures ────────────────────────────────────────────────────

// migrationFixture pins, for one migration, how to seed rows valid at the
// version before it and how to verify the new schema and their survival after
// it. Exactly one per migration, enforced by TestMigrationsWellFormed, so a new
// migration costs one entry rather than a bespoke test.
type migrationFixture struct {
	version int
	seed    func(t *testing.T, db *sql.DB, rootID string)
	verify  func(t *testing.T, db *sql.DB)
}

var migrationFixtures []migrationFixture

// Fixture handle: rows are found again by alt_text, a column that survives
// every step of the chain.
func init() {
	// v2: alt_user arrives defaulted to 0 and the old row survives.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 2,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			if _, err := db.Exec(`INSERT INTO tiles (object_id, grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES ('fixt-v2', ` + rootID + `, 'shell', 0, 0, 1, 1, 'named-before-v2', 100, 100)`); err != nil {
				t.Fatalf("seed v1 tile: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			var alt string
			var altUser int
			if err := db.QueryRow(`SELECT alt_text, alt_user FROM tiles WHERE alt_text = 'named-before-v2'`).Scan(&alt, &altUser); err != nil {
				t.Fatalf("read migrated tile: %v", err)
			}
			if alt != "named-before-v2" {
				t.Errorf("alt_text = %q, want the pre-migration value", alt)
			}
			if altUser != 0 {
				t.Errorf("alt_user = %d, want default 0", altUser)
			}
		},
	})
	// v3: content_zoom arrives defaulted to 0 and the row survives.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 3,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			if _, err := db.Exec(`INSERT INTO tiles (object_id, grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES ('fixt-v3', ` + rootID + `, 'shell', 2, 2, 1, 1, 'v2-row', 100, 100)`); err != nil {
				t.Fatalf("seed v2 tile: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			var zoom float64
			if err := db.QueryRow(`SELECT content_zoom FROM tiles WHERE alt_text = 'v2-row'`).Scan(&zoom); err != nil {
				t.Fatalf("read migrated tile: %v", err)
			}
			if zoom != 0 {
				t.Errorf("content_zoom = %v, want default 0", zoom)
			}
		},
	})
	// v4: url_history arrives NULL and the row survives.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 4,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			if _, err := db.Exec(`INSERT INTO tiles (object_id, grid_id, kind, x, y, w, h, url_string, alt_text, created_at, updated_at)
				VALUES ('fixt-v4', ` + rootID + `, 'url', 4, 4, 1, 1, 'https://example.com', 'v3-row', 100, 100)`); err != nil {
				t.Fatalf("seed v3 tile: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			var hist sql.NullString
			if err := db.QueryRow(`SELECT url_history FROM tiles WHERE alt_text = 'v3-row'`).Scan(&hist); err != nil {
				t.Fatalf("read migrated tile: %v", err)
			}
			if hist.Valid {
				t.Errorf("url_history = %q, want NULL default", hist.String)
			}
		},
	})
	// v5: the workspace kind, the chain's first table rebuild. It pins the
	// id-reuse trap: DROP TABLE tiles deletes its sqlite_sequence row and the
	// copy re-seeds at the maximum surviving id, so without the save and
	// restore a deleted tile's id would come back, and deep links are keyed
	// by id. The survivor is byte-identical, a fresh insert mints above the
	// deleted id, and the new CHECK accepts 'workspace'.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 5,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			if _, err := db.Exec(`INSERT INTO tiles (object_id, grid_id, kind, x, y, w, h, url_string, alt_text, content_zoom, url_history, created_at, updated_at)
				VALUES ('fixt-v5-survivor', ` + rootID + `, 'url', 6, 6, 2, 1, 'https://survivor.example', 'v5-survivor', 1.5, '{"index":0,"entries":[]}', 100, 100)`); err != nil {
				t.Fatalf("seed survivor tile: %v", err)
			}
			if _, err := db.Exec(`INSERT INTO tiles (object_id, grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES ('fixt-v5-deleted', ` + rootID + `, 'shell', 8, 8, 1, 1, 'v5-doomed', 100, 100)`); err != nil {
				t.Fatalf("seed doomed tile: %v", err)
			}
			if _, err := db.Exec(`DELETE FROM tiles WHERE alt_text = 'v5-doomed'`); err != nil {
				t.Fatalf("delete doomed tile: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			// The survivor crossed the rebuild intact, id included.
			var kind, url, hist string
			var zoom float64
			var survivorID, deletedMax int64
			if err := db.QueryRow(`SELECT id, kind, url_string, content_zoom, url_history
				FROM tiles WHERE alt_text = 'v5-survivor'`).
				Scan(&survivorID, &kind, &url, &zoom, &hist); err != nil {
				t.Fatalf("read survivor: %v", err)
			}
			if kind != "url" || url != "https://survivor.example" || zoom != 1.5 || hist == "" {
				t.Errorf("survivor row damaged by rebuild: kind=%q url=%q zoom=%v hist=%q", kind, url, zoom, hist)
			}
			deletedMax = survivorID + 1 // the doomed tile was minted right after the survivor
			// The id-reuse trap: a fresh insert must mint ABOVE the deleted id.
			var gridID int64
			if err := db.QueryRow(`SELECT grid_id FROM tiles WHERE alt_text = 'v5-survivor'`).Scan(&gridID); err != nil {
				t.Fatalf("read grid id: %v", err)
			}
			res, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES (?, 'workspace', 10, 10, 2, 2, 'workspace', 100, 100)`, gridID)
			if err != nil {
				t.Fatalf("insert workspace tile after rebuild (new CHECK should accept it): %v", err)
			}
			newID, err := res.LastInsertId()
			if err != nil {
				t.Fatalf("new id: %v", err)
			}
			if newID <= deletedMax {
				t.Errorf("id REUSED after rebuild: new id %d <= deleted id %d (sqlite_sequence not restored)", newID, deletedMax)
			}
			// The constraint moved, it did not loosen.
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES (?, 'door', 12, 12, 1, 1, '', 100, 100)`, gridID); err == nil {
				t.Errorf("rebuilt CHECK accepted a door without child_grid_id")
			}
			// The tiles indexes survived the rebuild.
			var nIdx int
			if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master
				WHERE type = 'index' AND tbl_name = 'tiles' AND name LIKE 'idx_tiles_%'`).Scan(&nIdx); err != nil {
				t.Fatalf("count indexes: %v", err)
			}
			if nIdx != 2 {
				t.Errorf("tiles indexes after rebuild = %d, want 2", nIdx)
			}
		},
	})

	// v6: link_target_id, a rebuild because the CHECK gains the link branch. A
	// v5 url tile crosses intact with link_target_id NULL, its old meaning;
	// the new CHECK accepts a url link row, the exact shape v5 forbade, and
	// still rejects a bare url and a link row smuggling content.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 6,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, url_string, alt_text, created_at, updated_at)
				VALUES (` + rootID + `, 'url', 20, 6, 2, 1, 'https://v5.example', 'v5 url', 100, 100)`); err != nil {
				t.Fatalf("seed v5 url tile: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			var url string
			var linkTarget sql.NullString
			var gridID int64
			if err := db.QueryRow(`SELECT grid_id, url_string, link_target_id
				FROM tiles WHERE alt_text = 'v5 url'`).Scan(&gridID, &url, &linkTarget); err != nil {
				t.Fatalf("read v5 url tile: %v", err)
			}
			if url != "https://v5.example" || linkTarget.Valid {
				t.Errorf("v5 row damaged: url=%q link_target=%v (want url intact, link NULL)", url, linkTarget)
			}
			// The link branch: a url LINK row (no url_string) is now legal.
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, link_target_id, alt_text, created_at, updated_at)
				VALUES (?, 'url', 22, 6, 1, 1, 'aabbccddeeff00112233445566778899/7', 'linked url', 100, 100)`, gridID); err != nil {
				t.Errorf("new CHECK rejected a url link row: %v", err)
			}
			// Still rejects a url row with neither url_string nor link.
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES (?, 'url', 24, 6, 1, 1, '', 100, 100)`, gridID); err == nil {
				t.Errorf("CHECK accepted a url row with no url_string and no link_target_id")
			}
			// Rejects a link row smuggling content (url_string on a link).
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, url_string, link_target_id, alt_text, created_at, updated_at)
				VALUES (?, 'url', 26, 6, 1, 1, 'https://smuggled.example', 'aabbccddeeff00112233445566778899/8', '', 100, 100)`, gridID); err == nil {
				t.Errorf("CHECK accepted a link row carrying url_string content")
			}
			// A door links through child_grid_id, never link_target_id.
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, link_target_id, alt_text, created_at, updated_at)
				VALUES (?, 'door', 28, 6, 1, 1, 'aabbccddeeff00112233445566778899/9', '', 100, 100)`, gridID); err == nil {
				t.Errorf("CHECK accepted link_target_id on a door")
			}
		},
	})

	// v7: url_frozen, the user's standing freeze.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 7,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, url_string, alt_text, created_at, updated_at)
				VALUES (` + rootID + `, 'url', 30, 6, 1, 1, 'https://v6.example', 'v6 url', 100, 100)`); err != nil {
				t.Fatalf("seed v6 url tile: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			var frozen int
			var url string
			if err := db.QueryRow(`SELECT url_frozen, url_string
				FROM tiles WHERE alt_text = 'v6 url'`).Scan(&frozen, &url); err != nil {
				t.Fatalf("read v6 url tile: %v", err)
			}
			if frozen != 0 || url != "https://v6.example" {
				t.Errorf("v6 row: frozen=%d url=%q, want an unfrozen row with its url intact", frozen, url)
			}
		},
	})

	// v8 was the configure_plugin_id rebuild, and the column is gone again at
	// v10, so what it pins now is the rebuild's copy list: a v5-era list would
	// silently reset every post-v5 column. A link row and a frozen url are the
	// two post-v5 facts, and both survive.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 8,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, link_target_id, alt_text, created_at, updated_at)
				VALUES (` + rootID + `, 'text', 40, 6, 1, 1, 'aplugin/77', 'v7 link', 100, 100)`); err != nil {
				t.Fatalf("seed v7 link tile: %v", err)
			}
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, url_string, url_frozen, alt_text, created_at, updated_at)
				VALUES (` + rootID + `, 'url', 42, 6, 1, 1, 'https://v7.example', 1, 'v7 frozen', 100, 100)`); err != nil {
				t.Fatalf("seed v7 frozen url tile: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			var target string
			var gridID int64
			if err := db.QueryRow(`SELECT grid_id, link_target_id
				FROM tiles WHERE alt_text = 'v7 link'`).Scan(&gridID, &target); err != nil {
				t.Fatalf("read v7 link tile: %v", err)
			}
			if target != "aplugin/77" {
				t.Errorf("link_target_id = %q, want the v7 link to survive the rebuild", target)
			}
			var frozen int
			if err := db.QueryRow(`SELECT url_frozen
				FROM tiles WHERE alt_text = 'v7 frozen'`).Scan(&frozen); err != nil {
				t.Fatalf("read v7 frozen url tile: %v", err)
			}
			if frozen != 1 {
				t.Errorf("url_frozen = %d, want the v7 standing freeze to survive the rebuild", frozen)
			}
			// A childless door is a CHECK violation again.
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES (?, 'door', 46, 6, 1, 1, '', 100, 100)`, gridID); err == nil {
				t.Error("a childless door must violate the CHECK")
			}
		},
	})
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 9,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES (` + rootID + `, 'text', 50, 6, 1, 1, 'v8 text', 100, 100)`); err != nil {
				t.Fatalf("seed v8 text tile: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			var ns, key string
			var tomb int
			if err := db.QueryRow(`SELECT ns, key, tombstoned FROM tiles WHERE alt_text = 'v8 text'`).Scan(&ns, &key, &tomb); err != nil {
				t.Fatalf("read v8 tile: %v", err)
			}
			if ns != "" || key != "" || tomb != 0 {
				t.Errorf("an old home row must carry the externals' defaults, got ns=%q key=%q tombstoned=%d", ns, key, tomb)
			}
			// An external's grid and row are accepted; a live key
			// is unique per grid; a retired key may be re-minted.
			if _, err := db.Exec(`INSERT INTO grids (object_id, created_at, ns, context_key) VALUES ('fixt-v9-ctx', 100, 'plug1', 'root')`); err != nil {
				t.Fatalf("insert plugin grid post-migration: %v", err)
			}
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at, ns, key)
				SELECT id, 'text', 0, 0, 1, 1, 'a', 100, 100, 'plug1', 'a' FROM grids WHERE object_id = 'fixt-v9-ctx'`); err != nil {
				t.Fatalf("insert external row post-migration: %v", err)
			}
			if _, err := db.Exec(`INSERT INTO listings (grid_id, entries) SELECT id, X'00' FROM grids WHERE object_id = 'fixt-v9-ctx'`); err != nil {
				t.Fatalf("listings table missing post-migration: %v", err)
			}
		},
	})

	// v10 retires the dead storage the chain entry lists. The seed plants one
	// of each thing that goes and one of each that must not, and the verify
	// proves the table and both columns are gone, every surviving row keeps
	// its facts, deleted ids stay dead, and the tightened CHECK holds. The
	// stale-plugin-door arm has its own test.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 10,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			if _, err := db.Exec(`INSERT INTO session (id, data) VALUES (1, X'0102')`); err != nil {
				t.Fatalf("seed session row: %v", err)
			}
			res, err := db.Exec(`INSERT INTO grids (object_id, created_at, updated_at) VALUES ('fixt-v10-child', 100, 100)`)
			if err != nil {
				t.Fatalf("seed child grid: %v", err)
			}
			child := mustID(t, res)
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, child_grid_id, alt_text, created_at, updated_at)
				VALUES (`+rootID+`, 'door', 60, 6, 1, 1, ?, 'v9 door', 100, 100)`, child); err != nil {
				t.Fatalf("seed v9 door: %v", err)
			}
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, url_string, url_frozen, content_zoom, alt_text, created_at, updated_at)
				VALUES (` + rootID + `, 'url', 64, 6, 1, 1, 'https://v9.example', 1, 2.25, 'v9 url', 100, 100)`); err != nil {
				t.Fatalf("seed v9 url: %v", err)
			}
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES (` + rootID + `, 'shell', 66, 6, 1, 1, 'v9 doomed', 100, 100)`); err != nil {
				t.Fatalf("seed doomed tile: %v", err)
			}
			if _, err := db.Exec(`DELETE FROM tiles WHERE alt_text = 'v9 doomed'`); err != nil {
				t.Fatalf("delete doomed tile: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			// The session table is gone.
			var nTab int
			if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'session'`).Scan(&nTab); err != nil {
				t.Fatalf("look for session table: %v", err)
			}
			if nTab != 0 {
				t.Error("the session table survived v10")
			}
			// Both object_id columns and both their indexes are gone.
			for _, tbl := range []string{"grids", "tiles"} {
				if _, ok := tableColumnsFP(t, db, tbl)[objectIDColumn]; ok {
					t.Errorf("%s.object_id survived v10", tbl)
				}
			}
			if _, ok := tableColumnsFP(t, db, "tiles")["configure_plugin_id"]; ok {
				t.Error("tiles.configure_plugin_id survived v10")
			}
			var nIdx int
			if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master
				WHERE type = 'index' AND name LIKE '%object_id%'`).Scan(&nIdx); err != nil {
				t.Fatalf("count object_id indexes: %v", err)
			}
			if nIdx != 0 {
				t.Errorf("%d object_id index(es) survived v10", nIdx)
			}
			// The v9 url row kept every fact the user can see.
			var url string
			var frozen int
			var zoom float64
			if err := db.QueryRow(`SELECT url_string, url_frozen, content_zoom FROM tiles WHERE alt_text = 'v9 url'`).
				Scan(&url, &frozen, &zoom); err != nil {
				t.Fatalf("read v9 url: %v", err)
			}
			if url != "https://v9.example" || frozen != 1 || zoom != 2.25 {
				t.Errorf("v9 url damaged: url=%q frozen=%d zoom=%v", url, frozen, zoom)
			}
			// The ordinary door still points at its child grid, and the
			// child grid row survived the grids DROP COLUMN.
			var doorChild int64
			if err := db.QueryRow(`SELECT child_grid_id FROM tiles WHERE alt_text = 'v9 door'`).Scan(&doorChild); err != nil {
				t.Fatalf("read v9 door: %v", err)
			}
			var nGrid int
			if err := db.QueryRow(`SELECT COUNT(*) FROM grids WHERE id = ?`, doorChild).Scan(&nGrid); err != nil {
				t.Fatalf("read child grid: %v", err)
			}
			if nGrid != 1 {
				t.Error("the door's child grid did not survive the grids column drop")
			}
			// A chain-built v9 file has no configure_plugin_id column, the v5
			// rebuild having materialized the v10 shape, so the stale plugin
			// door is TestMigrateV10OverAGenuineV9File's.
			// The id-reuse trap across the v10 rebuild.
			res, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES (?, 'shell', 68, 6, 1, 1, 'v10 post', 100, 100)`, doorChild)
			if err != nil {
				t.Fatalf("insert after rebuild: %v", err)
			}
			newID := mustID(t, res)
			var maxOld int64
			if err := db.QueryRow(`SELECT MAX(id) FROM tiles WHERE alt_text != 'v10 post'`).Scan(&maxOld); err != nil {
				t.Fatalf("read max surviving id: %v", err)
			}
			if newID <= maxOld+1 {
				t.Errorf("id REUSED after the v10 rebuild: new id %d, deleted id was %d", newID, maxOld+1)
			}
			// The tightened CHECK: no childless door of any kind.
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES (?, 'door', 70, 6, 1, 1, '', 100, 100)`, doorChild); err == nil {
				t.Error("the v10 CHECK accepted a childless door")
			}
			// v9's live-key index came back after DROP TABLE tiles.
			var nLive int
			if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master
				WHERE type = 'index' AND name = 'idx_tiles_live_key'`).Scan(&nLive); err != nil {
				t.Fatalf("look for idx_tiles_live_key: %v", err)
			}
			if nLive != 1 {
				t.Error("idx_tiles_live_key did not survive the v10 rebuild")
			}
		},
	})
}

// v11: one framing shape. A chain-built v10 file already carries the v11 tiles
// columns, so what this fixture reaches is the other three halves: a door's
// framing survives the rebuild untouched, a plugin grid's root converts
// from origin to center, and home's root moves onto its grid row. The view_x
// conversion needs a genuine v10 file, in
// TestMigrateV11OverAGenuineV10File.
func init() {
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 11,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			res, err := db.Exec(`INSERT INTO grids (created_at, updated_at) VALUES (100, 100)`)
			if err != nil {
				t.Fatalf("seed child grid: %v", err)
			}
			child := mustID(t, res)
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, view_cx, view_cy, view_zoom,
				child_grid_id, alt_text, created_at, updated_at)
				VALUES (`+rootID+`, 'door', 80, 8, 2, 2, 4.25, -6.5, 0.375, ?, 'v10 framed door', 100, 100)`, child); err != nil {
				t.Fatalf("seed framed door: %v", err)
			}
			// A plugin grid's root, stored the old way: the origin of the
			// 1×1 synthetic door the client framed it through.
			if _, err := db.Exec(`INSERT INTO grids (created_at, updated_at, ns, context_key, root_cx, root_cy, root_zoom)
				VALUES (100, 100, 'p1', 'root', 3, -2, 0.5)`); err != nil {
				t.Fatalf("seed plugin grid root: %v", err)
			}
			// Home's root framing, in the KV table v11 retires.
			for _, kv := range [][2]string{{"root_view_cx", "10"}, {"root_view_cy", "-4"}, {"root_zoom", "0.25"}} {
				if _, err := db.Exec(`INSERT INTO system (key, value) VALUES (?, ?)
					ON CONFLICT(key) DO UPDATE SET value = excluded.value`, kv[0], kv[1]); err != nil {
					t.Fatalf("seed home root framing key %s: %v", kv[0], err)
				}
			}
			// A tile deleted before the rebuild: its id must stay dead.
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES (` + rootID + `, 'shell', 82, 8, 1, 1, 'v10 doomed', 100, 100)`); err != nil {
				t.Fatalf("seed doomed tile: %v", err)
			}
			if _, err := db.Exec(`DELETE FROM tiles WHERE alt_text = 'v10 doomed'`); err != nil {
				t.Fatalf("delete doomed tile: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			// The retired pair is gone; the surviving door kept its
			// framing to the bit.
			for _, col := range []string{"view_x", "view_y"} {
				if _, ok := tableColumnsFP(t, db, "tiles")[col]; ok {
					t.Errorf("tiles.%s survived v11", col)
				}
			}
			var cx, cy, zoom float64
			if err := db.QueryRow(`SELECT view_cx, view_cy, view_zoom FROM tiles WHERE alt_text = 'v10 framed door'`).
				Scan(&cx, &cy, &zoom); err != nil {
				t.Fatalf("read the framed door: %v", err)
			}
			if cx != 4.25 || cy != -6.5 || zoom != 0.375 {
				t.Errorf("door framing changed across the rebuild: (%v, %v, %v)", cx, cy, zoom)
			}
			// The plugin grid's root converted origin → center.
			if err := db.QueryRow(`SELECT root_cx, root_cy, root_zoom FROM grids WHERE ns = 'p1' AND context_key = 'root'`).
				Scan(&cx, &cy, &zoom); err != nil {
				t.Fatalf("read the plugin grid root: %v", err)
			}
			if cx != 3.5 || cy != -1.5 || zoom != 0.5 {
				t.Errorf("plugin root framing = (%v, %v, %v), want the center (3.5, -1.5, 0.5)", cx, cy, zoom)
			}
			// Home's root moved onto its grid row, converted the same way,
			// and the KV rows are gone.
			var rootID int64
			if err := db.QueryRow(`SELECT value FROM system WHERE key = 'root_grid_id'`).Scan(&rootID); err != nil {
				t.Fatalf("read root grid id: %v", err)
			}
			if err := db.QueryRow(`SELECT root_cx, root_cy, root_zoom FROM grids WHERE id = ? AND ns = ''`, rootID).
				Scan(&cx, &cy, &zoom); err != nil {
				t.Fatalf("read home root framing: %v", err)
			}
			if cx != 10.5 || cy != -3.5 || zoom != 0.25 {
				t.Errorf("home root framing = (%v, %v, %v), want the center (10.5, -3.5, 0.25)", cx, cy, zoom)
			}
			var nKeys int
			if err := db.QueryRow(`SELECT COUNT(*) FROM system
				WHERE key IN ('root_view_cx', 'root_view_cy', 'root_zoom')`).Scan(&nKeys); err != nil {
				t.Fatalf("count retired keys: %v", err)
			}
			if nKeys != 0 {
				t.Errorf("%d retired root-framing key(s) survived v11", nKeys)
			}
			// The id-reuse trap across the v11 rebuild.
			res, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				SELECT id, 'shell', 84, 8, 1, 1, 'v11 post', 100, 100 FROM grids WHERE ns = '' ORDER BY id LIMIT 1`)
			if err != nil {
				t.Fatalf("insert after rebuild: %v", err)
			}
			newID := mustID(t, res)
			var maxOld int64
			if err := db.QueryRow(`SELECT MAX(id) FROM tiles WHERE alt_text != 'v11 post'`).Scan(&maxOld); err != nil {
				t.Fatalf("read max surviving id: %v", err)
			}
			if newID <= maxOld+1 {
				t.Errorf("id REUSED after the v11 rebuild: new id %d, deleted id was %d", newID, maxOld+1)
			}
			// v9's live-key index came back after DROP TABLE tiles.
			var nLive int
			if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master
				WHERE type = 'index' AND name = 'idx_tiles_live_key'`).Scan(&nLive); err != nil {
				t.Fatalf("look for idx_tiles_live_key: %v", err)
			}
			if nLive != 1 {
				t.Error("idx_tiles_live_key did not survive the v11 rebuild")
			}
		},
	})

	// v12 retires the `listings` table. It stood alone, so the step is a plain
	// drop and the record tables come through untouched: the seed plants a
	// listing row and the durable row beside it, and the verify proves the
	// table is gone and the row a dark source reads from survived. This is the
	// genuine-old-file test the drop rule in CLAUDE.md asks for: v9 spells
	// `listings` in a migration literal, so a chain-built v11 file really has
	// the retired shape.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 12,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			res, err := db.Exec(`INSERT INTO grids (created_at, updated_at, ns, context_key) VALUES (100, 100, 'p9', 'root')`)
			if err != nil {
				t.Fatalf("seed plugin grid: %v", err)
			}
			pluginGrid := mustID(t, res)
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at, key)
				VALUES (?, 'text', 12, 34, 2, 3, 'v11 cached', 100, 100, 'notes.md')`, pluginGrid); err != nil {
				t.Fatalf("seed external row: %v", err)
			}
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at, key, tombstoned)
				VALUES (?, 'text', 13, 34, 1, 1, 'v11 gone', 100, 100, 'gone.md', 1)`, pluginGrid); err != nil {
				t.Fatalf("seed retired row: %v", err)
			}
			if _, err := db.Exec(`INSERT INTO listings (grid_id, entries, authoritative) VALUES (?, X'0a04', 1)`, pluginGrid); err != nil {
				t.Fatalf("seed listing blob: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			var n int
			if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'listings'`).Scan(&n); err != nil {
				t.Fatalf("look for the listings table: %v", err)
			}
			if n != 0 {
				t.Error("the listings table survived v12")
			}
			// The dark-source answer comes from the node's own rows now.
			var x, y, w, h, tomb int64
			var label string
			if err := db.QueryRow(`SELECT x, y, w, h, alt_text, tombstoned FROM tiles WHERE key = 'notes.md'`).
				Scan(&x, &y, &w, &h, &label, &tomb); err != nil {
				t.Fatalf("read the external row: %v", err)
			}
			if x != 12 || y != 34 || w != 2 || h != 3 || label != "v11 cached" || tomb != 0 {
				t.Errorf("the external row changed across v12: %d,%d %dx%d %q tomb=%d", x, y, w, h, label, tomb)
			}
			if err := db.QueryRow(`SELECT tombstoned FROM tiles WHERE key = 'gone.md'`).Scan(&tomb); err != nil {
				t.Fatalf("read the retired row: %v", err)
			}
			if tomb != 1 {
				t.Error("a retired key came back live across v12")
			}
		},
	})

	// v13 adopts the `connections` table. This fixture reaches the create arm:
	// a chain-built v12 file has no connections table, only a node that ran a
	// transport ever having had one, and it must still come out of v13 with
	// the table the store materializes. The adopt arm needs a genuine old
	// file, in TestMigrateV13OverAGenuineV12File.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 13,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES (` + rootID + `, 'text', 90, 9, 1, 1, 'v12 text', 100, 100)`); err != nil {
				t.Fatalf("seed v12 tile: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			if got := connectionRows(t, db); len(got) != 0 {
				t.Errorf("a node that never dialled anything has %d connection rows, want none", len(got))
			}
			// The table takes the three writes the transport makes: a fresh
			// declaration, a learned landing, a retirement.
			if _, err := db.Exec(`INSERT OR IGNORE INTO connections (name) VALUES ('rtb')`); err != nil {
				t.Fatalf("the transport cannot declare a connection after v13: %v", err)
			}
			if _, err := db.Exec(`UPDATE connections SET remote_root = 'rnode1/7' WHERE name = 'rtb'`); err != nil {
				t.Fatalf("record a learned landing: %v", err)
			}
			if _, err := db.Exec(`INSERT OR IGNORE INTO connections (name) VALUES ('gone')`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`UPDATE connections SET deleted = 1 WHERE name = 'gone'`); err != nil {
				t.Fatal(err)
			}
			want := []connRow{{"gone", "", 1}, {"rtb", "rnode1/7", 0}}
			if got := connectionRows(t, db); !reflect.DeepEqual(got, want) {
				t.Errorf("connections after v13 = %+v, want %+v", got, want)
			}
			// A name is a primary key, being the namespace segment references
			// are written through.
			if _, err := db.Exec(`INSERT INTO connections (name) VALUES ('rtb')`); err == nil {
				t.Error("the adopted table accepted a duplicate connection name")
			}
			// And the row that was already in the file is untouched.
			var alt string
			if err := db.QueryRow(`SELECT alt_text FROM tiles WHERE alt_text = 'v12 text'`).Scan(&alt); err != nil {
				t.Fatalf("the v12 tile did not survive v13: %v", err)
			}
		},
	})

	// v14: serves_page. A plugin url row with no address is a page and is
	// marked so; an addressed one, a home one and a link are not.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 14,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			for _, q := range []string{
				`INSERT INTO tiles (grid_id, kind, x, y, w, h, url_string, alt_text, created_at, updated_at, key)
					VALUES (` + rootID + `, 'url', 91, 9, 1, 1, '', 'v13 page', 100, 100, 'a.html')`,
				`INSERT INTO tiles (grid_id, kind, x, y, w, h, url_string, alt_text, created_at, updated_at, key)
					VALUES (` + rootID + `, 'url', 92, 9, 1, 1, 'https://v13.example', 'v13 addressed', 100, 100, 'b')`,
				`INSERT INTO tiles (grid_id, kind, x, y, w, h, url_string, alt_text, created_at, updated_at)
					VALUES (` + rootID + `, 'url', 93, 9, 1, 1, '', 'v13 home url', 100, 100)`,
			} {
				if _, err := db.Exec(q); err != nil {
					t.Fatalf("seed v13 url row: %v", err)
				}
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			for alt, want := range map[string]int{"v13 page": 1, "v13 addressed": 0, "v13 home url": 0} {
				var page int
				var url string
				if err := db.QueryRow(`SELECT serves_page, url_string FROM tiles WHERE alt_text = ?`, alt).
					Scan(&page, &url); err != nil {
					t.Fatalf("read %s: %v", alt, err)
				}
				if page != want {
					t.Errorf("%s: serves_page = %d, want %d", alt, page, want)
				}
			}
		},
	})

	// v15: shell_session. An existing shell, and an existing copy of one
	// that never shared, keep naming their own tmuxes: NULL.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 15,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES (` + rootID + `, 'shell', 94, 9, 1, 1, 'v14 shell', 100, 100)`); err != nil {
				t.Fatalf("seed v14 shell row: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			var tmux sql.NullInt64
			if err := db.QueryRow(`SELECT shell_session FROM tiles WHERE alt_text = 'v14 shell'`).
				Scan(&tmux); err != nil {
				t.Fatalf("read v14 shell: %v", err)
			}
			if tmux.Valid {
				t.Errorf("v14 shell: shell_session = %d, want NULL (its own id)", tmux.Int64)
			}
		},
	})

	// v16: never visited is NULL. A framed door and a framed root keep their
	// framing to the bit; a zero zoom, the 2026-10-04 trace's NaN-as-NULL
	// root center and an infinite zoom all read as never visited before and
	// are three NULLs after. Every row survives.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 16,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			for _, w := range []struct{ alt, view string }{
				{"v15 framed door", "4.25, -6.5, 0.375"},
				{"v15 unvisited door", "4.5, 3.5, 0"},
				{"v15 infinite door", "1, 1, 9e999"},
			} {
				res, err := db.Exec(`INSERT INTO grids (created_at, updated_at) VALUES (100, 100)`)
				if err != nil {
					t.Fatalf("seed child grid: %v", err)
				}
				if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, view_cx, view_cy, view_zoom,
					child_grid_id, alt_text, created_at, updated_at)
					VALUES (`+rootID+`, 'door', 95, 9, 1, 1, `+w.view+`, ?, ?, 100, 100)`, mustID(t, res), w.alt); err != nil {
					t.Fatalf("seed %s: %v", w.alt, err)
				}
			}
			for _, g := range []struct{ key, view string }{
				{"v15 framed", "3, -2, 0.5"},
				{"v15 nan", "NULL, NULL, 0.0045"},
				{"v15 zero", "1, 1, 0"},
			} {
				if _, err := db.Exec(`INSERT INTO grids (created_at, updated_at, ns, context_key, root_cx, root_cy, root_zoom)
					VALUES (100, 100, 'p16', ?, `+g.view+`)`, g.key); err != nil {
					t.Fatalf("seed root %s: %v", g.key, err)
				}
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			type view struct{ cx, cy, zoom sql.NullFloat64 }
			framed := func(cx, cy, zoom float64) view {
				return view{sql.NullFloat64{Float64: cx, Valid: true}, sql.NullFloat64{Float64: cy, Valid: true},
					sql.NullFloat64{Float64: zoom, Valid: true}}
			}
			for alt, want := range map[string]view{
				"v15 framed door":    framed(4.25, -6.5, 0.375),
				"v15 unvisited door": {},
				"v15 infinite door":  {},
			} {
				var got view
				if err := db.QueryRow(`SELECT view_cx, view_cy, view_zoom FROM tiles WHERE alt_text = ?`, alt).
					Scan(&got.cx, &got.cy, &got.zoom); err != nil {
					t.Fatalf("%s did not survive v16: %v", alt, err)
				}
				if got != want {
					t.Errorf("%s: framing = %+v, want %+v", alt, got, want)
				}
			}
			for key, want := range map[string]view{
				"v15 framed": framed(3, -2, 0.5),
				"v15 nan":    {},
				"v15 zero":   {},
			} {
				var got view
				if err := db.QueryRow(`SELECT root_cx, root_cy, root_zoom FROM grids WHERE ns = 'p16' AND context_key = ?`, key).
					Scan(&got.cx, &got.cy, &got.zoom); err != nil {
					t.Fatalf("root %s did not survive v16: %v", key, err)
				}
				if got != want {
					t.Errorf("root %s: framing = %+v, want %+v", key, got, want)
				}
			}
			// A door minted after v16 is never visited with nothing written.
			res, err := db.Exec(`INSERT INTO grids (created_at, updated_at) VALUES (100, 100)`)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, child_grid_id, alt_text, created_at, updated_at)
				SELECT grid_id, 'door', 96, 9, 1, 1, ?, 'v16 fresh door', 100, 100 FROM tiles WHERE alt_text = 'v15 framed door'`,
				mustID(t, res)); err != nil {
				t.Fatalf("mint a door after v16: %v", err)
			}
			var zoom sql.NullFloat64
			if err := db.QueryRow(`SELECT view_zoom FROM tiles WHERE alt_text = 'v16 fresh door'`).Scan(&zoom); err != nil || zoom.Valid {
				t.Errorf("a fresh door's view_zoom = %+v (err %v), want NULL", zoom, err)
			}
		},
	})
	// v17: grids.selection. Every grid, home's and a plugin grid's, comes
	// through holding the empty set, and a written set reads back as written.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 17,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			if _, err := db.Exec(`INSERT INTO grids (created_at, updated_at, ns, context_key)
				VALUES (100, 100, 'p17', 'v16 grid')`); err != nil {
				t.Fatalf("seed plugin grid: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			var n int
			if err := db.QueryRow(`SELECT COUNT(*) FROM grids WHERE selection != ''`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != 0 {
				t.Errorf("%d grids came through v17 holding a selection, want none", n)
			}
			if _, err := db.Exec(`UPDATE grids SET selection = '3,12' WHERE ns = 'p17' AND context_key = 'v16 grid'`); err != nil {
				t.Fatalf("write a selection after v17: %v", err)
			}
			var got string
			if err := db.QueryRow(`SELECT selection FROM grids WHERE ns = 'p17'`).Scan(&got); err != nil || got != "3,12" {
				t.Errorf("selection = %q (err %v), want 3,12", got, err)
			}
		},
	})

	// v18: a plugin's rows stamped in nanoseconds read in seconds, to the
	// second; home's second counts are untouched.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 18,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			res, err := db.Exec(`INSERT INTO grids (created_at, updated_at, ns, context_key)
				VALUES (1800000000123456789, 1800000500987654321, 'p18', 'v17 grid')`)
			if err != nil {
				t.Fatalf("seed plugin grid: %v", err)
			}
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at, key)
				VALUES (?, 'text', 0, 0, 1, 1, 'v17 plugin row', 1800000000123456789, 1800000500987654321, 'k')`,
				mustID(t, res)); err != nil {
				t.Fatalf("seed plugin row: %v", err)
			}
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES (` + rootID + `, 'shell', 96, 9, 1, 1, 'v17 home row', 1700000000, 1700000600)`); err != nil {
				t.Fatalf("seed home row: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			for alt, want := range map[string][2]int64{
				"v17 plugin row": {1800000000, 1800000500},
				"v17 home row":   {1700000000, 1700000600},
			} {
				var c, u int64
				if err := db.QueryRow(`SELECT created_at, updated_at FROM tiles WHERE alt_text = ?`, alt).Scan(&c, &u); err != nil {
					t.Fatalf("read %s: %v", alt, err)
				}
				if c != want[0] || u != want[1] {
					t.Errorf("%s: times = %d, %d, want %d, %d", alt, c, u, want[0], want[1])
				}
			}
			var c, u int64
			if err := db.QueryRow(`SELECT created_at, updated_at FROM grids WHERE ns = 'p18'`).Scan(&c, &u); err != nil {
				t.Fatal(err)
			}
			if c != 1800000000 || u != 1800000500 {
				t.Errorf("plugin grid times = %d, %d, want seconds", c, u)
			}
		},
	})

	// v19: content_at. An existing row's content time is its updated_at.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 19,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES (` + rootID + `, 'shell', 97, 9, 1, 1, 'v18 row', 1700000000, 1700000600)`); err != nil {
				t.Fatalf("seed v18 row: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			var at sql.NullInt64
			if err := db.QueryRow(`SELECT content_at FROM tiles WHERE alt_text = 'v18 row'`).Scan(&at); err != nil {
				t.Fatal(err)
			}
			if !at.Valid || at.Int64 != 1700000600 {
				t.Errorf("v18 row: content_at = %v, want its updated_at 1700000600", at)
			}
		},
	})

	// v20: a v19 row of kind 'well' reads back as a door, same id, same child
	// grid, same framing. A chain-built v19 file already has the current
	// CHECK, so the seed suspends it to plant the row a v19 binary wrote.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 20,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			res, err := db.Exec(`INSERT INTO grids (created_at, updated_at) VALUES (100, 100)`)
			if err != nil {
				t.Fatal(err)
			}
			child := mustID(t, res)
			if _, err := db.Exec(`PRAGMA ignore_check_constraints = true`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO tiles
				(grid_id, kind, x, y, w, h, view_cx, view_cy, view_zoom, child_grid_id, alt_text, created_at, updated_at)
				VALUES (`+rootID+`, 'well', 98, 9, 2, 2, 1.5, -2.5, 0.25, ?, 'v19 row', 100, 100)`, child); err != nil {
				t.Fatalf("seed v19 row: %v", err)
			}
			if _, err := db.Exec(`PRAGMA ignore_check_constraints = false`); err != nil {
				t.Fatal(err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			var kind string
			var child sql.NullInt64
			var cx, cy, zoom sql.NullFloat64
			if err := db.QueryRow(`SELECT kind, child_grid_id, view_cx, view_cy, view_zoom
				FROM tiles WHERE alt_text = 'v19 row'`).Scan(&kind, &child, &cx, &cy, &zoom); err != nil {
				t.Fatal(err)
			}
			if kind != rpc.KindDoor || !child.Valid || cx.Float64 != 1.5 || cy.Float64 != -2.5 || zoom.Float64 != 0.25 {
				t.Errorf("v19 row = (%q, %v, %v, %v, %v), want a door keeping its child and framing",
					kind, child, cx, cy, zoom)
			}
		},
	})

	// v21: a v20 row of kind 'pane' reads back as a workspace, same layout
	// blob, the seed suspending the CHECK as v20's does.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 21,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			if _, err := db.Exec(`PRAGMA ignore_check_constraints = true`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES (` + rootID + `, 'pane', 99, 9, 2, 2, 'v20 row', 100, 100)`); err != nil {
				t.Fatalf("seed v20 row: %v", err)
			}
			if _, err := db.Exec(`PRAGMA ignore_check_constraints = false`); err != nil {
				t.Fatal(err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			var kind string
			var w, h int64
			if err := db.QueryRow(`SELECT kind, w, h FROM tiles WHERE alt_text = 'v20 row'`).Scan(&kind, &w, &h); err != nil {
				t.Fatal(err)
			}
			if kind != rpc.KindWorkspace || w != 2 || h != 2 {
				t.Errorf("v20 row = (%q, %d, %d), want a 2x2 workspace", kind, w, h)
			}
		},
	})

	// v22: url_user. An existing plugin url row keeps its address, the
	// listing's, unlatched.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 22,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, url_string, alt_text, created_at, updated_at, key)
				VALUES (` + rootID + `, 'url', 96, 9, 1, 1, 'https://listed.test/', 'v21 row', 100, 100, 'u')`); err != nil {
				t.Fatalf("seed v21 row: %v", err)
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			var addr string
			var user int64
			if err := db.QueryRow(`SELECT url_string, url_user FROM tiles WHERE alt_text = 'v21 row'`).Scan(&addr, &user); err != nil {
				t.Fatal(err)
			}
			if addr != "https://listed.test/" || user != 0 {
				t.Errorf("v21 row = (%q, %d), want its address unlatched", addr, user)
			}
		},
	})

	// v23: the plugin rows go, and the blobs only they held; home's rows stay
	// as they were, and ns retires.
	var homeV22 []string
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 23,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			res, err := db.Exec(`INSERT INTO grids (created_at, updated_at, ns, context_key) VALUES (100, 100, 'p1234567', '.')`)
			if err != nil {
				t.Fatal(err)
			}
			plugin := mustID(t, res)
			child, err := db.Exec(`INSERT INTO grids (created_at, updated_at) VALUES (100, 100)`)
			if err != nil {
				t.Fatal(err)
			}
			for _, q := range []string{
				`INSERT INTO blobs (hash, data, refcount, media_type) VALUES ('v22-own', X'01', 1, 'image/jpeg')`,
				`INSERT INTO blobs (hash, data, refcount, media_type) VALUES ('v22-shared', X'02', 2, 'image/jpeg')`,
				`INSERT INTO tiles (grid_id, kind, x, y, w, h, url_string, alt_text, created_at, updated_at, preview_blob_id)
					VALUES (` + rootID + `, 'url', 97, 9, 1, 1, '', 'v22 home url', 100, 100, (SELECT id FROM blobs WHERE hash = 'v22-shared'))`,
				`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at, child_grid_id)
					VALUES (` + rootID + `, 'door', 98, 9, 1, 1, 'v22 home door', 100, 100, ` + strconv.FormatInt(mustID(t, child), 10) + `)`,
				`INSERT INTO tiles (grid_id, kind, x, y, w, h, url_string, alt_text, created_at, updated_at, key, preview_blob_id)
					VALUES (` + strconv.FormatInt(plugin, 10) + `, 'url', 0, 0, 1, 1, '', 'v22 plugin own', 100, 100, 'a.png', (SELECT id FROM blobs WHERE hash = 'v22-own'))`,
				`INSERT INTO tiles (grid_id, kind, x, y, w, h, url_string, alt_text, created_at, updated_at, key, preview_blob_id)
					VALUES (` + strconv.FormatInt(plugin, 10) + `, 'url', 1, 0, 1, 1, '', 'v22 plugin shared', 100, 100, 'b.png', (SELECT id FROM blobs WHERE hash = 'v22-shared'))`,
			} {
				if _, err := db.Exec(q); err != nil {
					t.Fatalf("seed: %v", err)
				}
			}
			homeV22 = homeRows(t, db)
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			var n int
			if err := db.QueryRow(`SELECT COUNT(*) FROM tiles WHERE alt_text LIKE 'v22 plugin%'`).Scan(&n); err != nil || n != 0 {
				t.Errorf("plugin tiles left: %d (%v)", n, err)
			}
			if err := db.QueryRow(`SELECT COUNT(*) FROM grids WHERE key != ''`).Scan(&n); err != nil || n != 0 {
				t.Errorf("plugin grids left: %d (%v)", n, err)
			}
			var own, shared int
			_ = db.QueryRow(`SELECT COUNT(*) FROM blobs WHERE hash = 'v22-own'`).Scan(&own)
			_ = db.QueryRow(`SELECT refcount FROM blobs WHERE hash = 'v22-shared'`).Scan(&shared)
			if own != 0 || shared != 1 {
				t.Errorf("blobs: the plugin's own %d left, the shared one at refcount %d; want 0 and 1", own, shared)
			}
			for _, tc := range []struct{ table, column string }{{"tiles", "ns"}, {"grids", "ns"}, {"grids", "context_key"}} {
				if _, ok := tableColumnsFP(t, db, tc.table)[tc.column]; ok {
					t.Errorf("%s.%s survived v23", tc.table, tc.column)
				}
			}
			if got := homeRows(t, db); !reflect.DeepEqual(got, homeV22) {
				t.Errorf("home rows changed across v23:\n got %v\nwant %v", got, homeV22)
			}
		},
	})

	// v24: the templates take their slots oldest first, one cell each, and
	// a tile on any other grid keeps its placement.
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 24,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			res, err := db.Exec(`INSERT INTO grids (created_at, updated_at) VALUES (100, 100)`)
			if err != nil {
				t.Fatal(err)
			}
			grid := strconv.FormatInt(mustID(t, res), 10)
			for _, q := range []string{
				`INSERT OR REPLACE INTO system (key, value) VALUES ('` + systemKeyTemplatesGridID + `', ` + grid + `)`,
				`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
					VALUES (` + grid + `, 'text', 0, 0, 1, 1, 'v23 oldest template', 100, 100)`,
				`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
					VALUES (` + grid + `, 'workspace', 0, -2, 3, 2, 'v23 wide template', 100, 100)`,
				`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
					VALUES (` + rootID + `, 'text', 95, 9, 2, 3, 'v23 home tile', 100, 100)`,
			} {
				if _, err := db.Exec(q); err != nil {
					t.Fatalf("seed: %v", err)
				}
			}
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			for name, want := range map[string][4]int64{
				"v23 oldest template": {4, 0, 1, 1},
				"v23 wide template":   {3, 0, 1, 1},
				"v23 home tile":       {95, 9, 2, 3},
			} {
				var got [4]int64
				if err := db.QueryRow(`SELECT x, y, w, h FROM tiles WHERE alt_text = ?`, name).
					Scan(&got[0], &got[1], &got[2], &got[3]); err != nil {
					t.Fatal(err)
				}
				if got != want {
					t.Errorf("%s = %v, want %v", name, got, want)
				}
			}
		},
	})

	// v25: the templates' rows run down from the copy swatch's, each keeping
	// its column, and only the one in the copy swatch's cell takes a slot;
	// every other row stays as it was.
	var homeV24 []string
	migrationFixtures = append(migrationFixtures, migrationFixture{
		version: 25,
		seed: func(t *testing.T, db *sql.DB, rootID string) {
			t.Helper()
			seedTemplates(t, db, [][2]int64{{4, 0}, {2, 0}, {0, 0}, {4, -1}, {0, -1}, {3, -2}})
			if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
				VALUES (?, 'text', 95, -9, 2, 3, 'v24 home tile', 100, 100)`, rootID); err != nil {
				t.Fatal(err)
			}
			homeV24 = homeRows(t, db)
		},
		verify: func(t *testing.T, db *sql.DB) {
			t.Helper()
			want := [][2]int64{{4, 0}, {2, 0}, {3, 0}, {4, 1}, {0, 1}, {3, 2}}
			if got := templateCells(t, db); !reflect.DeepEqual(got, want) {
				t.Errorf("templates = %v, want %v", got, want)
			}
			moved := 0
			for i, row := range homeRows(t, db) {
				if row != homeV24[i] {
					moved++
				}
			}
			if moved != 4 {
				t.Errorf("%d rows changed, want the four templates off the top row or under the copy swatch", moved)
			}
		},
	})
}

// seedTemplates makes a templates grid holding one text at each cell.
func seedTemplates(t *testing.T, db *sql.DB, cells [][2]int64) {
	t.Helper()
	res, err := db.Exec(`INSERT INTO grids (created_at, updated_at) VALUES (100, 100)`)
	if err != nil {
		t.Fatal(err)
	}
	grid := mustID(t, res)
	if _, err := db.Exec(`INSERT OR REPLACE INTO system (key, value) VALUES (?, ?)`, systemKeyTemplatesGridID, grid); err != nil {
		t.Fatal(err)
	}
	for _, c := range cells {
		if _, err := db.Exec(`INSERT INTO tiles (grid_id, kind, x, y, w, h, alt_text, created_at, updated_at)
			VALUES (?, 'text', ?, ?, 1, 1, 'a template', 100, 100)`, grid, c[0], c[1]); err != nil {
			t.Fatal(err)
		}
	}
}

// templateCells is each template's cell, in id order.
func templateCells(t *testing.T, db *sql.DB) [][2]int64 {
	t.Helper()
	rows, err := db.Query(`SELECT x, y FROM tiles WHERE grid_id = (SELECT value FROM system WHERE key = ?) ORDER BY id`, systemKeyTemplatesGridID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out [][2]int64
	for rows.Next() {
		var c [2]int64
		if err := rows.Scan(&c[0], &c[1]); err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

// homeRows is every home tile and grid row as the columns both v22 and v23
// carry read it, in id order.
func homeRows(t *testing.T, db *sql.DB) []string {
	t.Helper()
	var out []string
	for _, q := range []string{
		`SELECT id, grid_id, kind, x, y, w, h, alt_text, child_grid_id, preview_blob_id, created_at, updated_at FROM tiles WHERE key = '' ORDER BY id`,
		`SELECT id, version, created_at, updated_at, root_cx, root_cy, root_zoom, selection FROM grids WHERE ` + homeGrids(t, db) + ` ORDER BY id`,
	} {
		rows, err := db.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprint(vals...))
		}
		rows.Close()
	}
	return out
}

// homeGrids is the predicate that keeps a query to home's grids, before v23
// and after it.
func homeGrids(t *testing.T, db *sql.DB) string {
	if _, ok := tableColumnsFP(t, db, "grids")["ns"]; ok {
		return "ns = ''"
	}
	return "key = ''"
}

// objectIDColumn is spelled once so the v10 fixture's assertions cannot drift.
const objectIDColumn = "object_id"

// respelled is kind as the current binary spells it, so a row seeded at v1
// reads as the same kind before and after the rebuild that respells it.
func respelled(kind string) string {
	for _, r := range respelledKinds {
		if kind == r[0] {
			return r[1]
		}
	}
	return kind
}
