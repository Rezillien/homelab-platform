// Package history persists tracker activity to disk so it can be analyzed
// after the fact — e.g. reviewing how stable a batch of trackers was over a
// multi-hour test — outliving the in-memory tracker.Store, which only ever
// knows the latest position.
package history

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"

	"gps-tracker-server/internal/fog"
	"gps-tracker-server/internal/locatoon"
	"gps-tracker-server/internal/tracker"
)

// Source identifies which ingest path a position report came in on.
type Source string

const (
	SourceHTTP Source = "http"
	SourceMQTT Source = "mqtt"
)

// Event is a transition in a tracker's reachability.
type Event string

const (
	EventOnline  Event = "online"
	EventOffline Event = "offline"
)

// PositionRecord is one logged position report, timestamped by both the
// tracker itself (Reported) and by this server on receipt (ReceivedAt) — the
// gap between successive ReceivedAt values is what reveals dropouts and
// jitter in the report cadence.
type PositionRecord struct {
	TrackerID  string    `json:"trackerId"`
	Lat        float64   `json:"lat"`
	Lon        float64   `json:"lon"`
	Alt        float64   `json:"alt,omitempty"`
	Speed      float64   `json:"speed,omitempty"`
	Heading    float64   `json:"heading,omitempty"`
	Reported   time.Time `json:"reported"`
	ReceivedAt time.Time `json:"receivedAt"`
	Source     Source    `json:"source"`
}

// StatusRecord is one online/offline transition for a tracker.
type StatusRecord struct {
	TrackerID string    `json:"trackerId"`
	Event     Event     `json:"event"`
	At        time.Time `json:"at"`
}

// ShotRecord is one "tracker got shot" event.
type ShotRecord struct {
	TrackerID string    `json:"trackerId"` // the victim
	ShooterID string    `json:"shooterId"`
	At        time.Time `json:"at"`
}

// stamp is how every timestamp is stored and compared: UTC with exactly nine
// fractional digits, so SQLite's text order is time order.
// RFC3339Nano drops trailing zeros ("…:05Z" vs "…:05.1Z"), which sorted
// "…:05.1Z" before "…:05Z" and made a bound at a whole second skip later
// reports in that second. The stored text is still RFC 3339, so it parses
// with time.RFC3339Nano and the API's JSON is unchanged.
const stamp = "2006-01-02T15:04:05.000000000Z07:00"

func ts(t time.Time) string { return t.UTC().Format(stamp) }

// schemaVersion is PRAGMA user_version once every stored timestamp is in
// the stamp format (migrateStamps).
const schemaVersion = 1

// DB persists position reports and online/offline transitions to a SQLite
// file. All methods are safe for concurrent use.
type DB struct {
	sql *sql.DB
	now func() time.Time // the receive clock; tests set it
}

// Open creates (if needed) and opens the SQLite database at path, creating
// its parent directory too if that doesn't exist yet.
func Open(path string) (*DB, error) {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create history db dir: %w", err)
		}
	}

	sqlDB, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open history db: %w", err)
	}
	// SQLite only tolerates one writer at a time; the driver otherwise
	// surfaces concurrent writes as "database is locked" errors.
	sqlDB.SetMaxOpenConns(1)

	if _, err := sqlDB.Exec(schema); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("create history schema: %w", err)
	}
	if err := migrateStamps(sqlDB); err != nil {
		sqlDB.Close()
		return nil, err
	}
	return &DB{sql: sqlDB, now: time.Now}, nil
}

// stampColumns are the timestamp columns migrateStamps rewrites.
var stampColumns = []struct{ table, column string }{
	{"positions", "reported_at"},
	{"positions", "received_at"},
	{"status_events", "at"},
	{"shot_events", "at"},
	{"drawn_cells", "at"},
	{"trap_events", "at"},
	{"locatoon_cells", "at"},
}

// migrateBatch is how many rows migrateStamps reads and rewrites at a time,
// so its memory stays flat however large the history file is.
var migrateBatch = 1000

// migrateStamps rewrites timestamps stored before a planned change (variable-width
// RFC3339Nano) into the fixed-width stamp format, in one transaction, and
// records it in PRAGMA user_version so it runs once. It walks each table in
// primary-key batches of migrateBatch rows, so a large history doesn't sit
// in memory (the server's limit is 256 MiB). A value that doesn't parse is
// left as it is.
func migrateStamps(db *sql.DB) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("read history schema version: %w", err)
	}
	if version >= schemaVersion {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("migrate history timestamps: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	for _, c := range stampColumns {
		if err := migrateColumn(tx, c.table, c.column); err != nil {
			return fmt.Errorf("migrate %s.%s: %w", c.table, c.column, err)
		}
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
		return fmt.Errorf("migrate history timestamps: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migrate history timestamps: %w", err)
	}
	return nil
}

// migrateColumn rewrites one column, migrateBatch rows at a time.
func migrateColumn(tx *sql.Tx, table, column string) error {
	type change struct {
		id  int64
		val string
	}
	query := fmt.Sprintf(`SELECT id, %s FROM %s WHERE id > ? ORDER BY id LIMIT ?`, column, table)
	update := fmt.Sprintf(`UPDATE %s SET %s = ? WHERE id = ?`, table, column)
	changes := make([]change, 0, migrateBatch)
	var last int64
	for {
		rows, err := tx.Query(query, last, migrateBatch)
		if err != nil {
			return err
		}
		n := 0
		changes = changes[:0]
		for rows.Next() {
			var old string
			if err := rows.Scan(&last, &old); err != nil {
				rows.Close()
				return err
			}
			n++
			t, err := time.Parse(time.RFC3339Nano, old)
			if err != nil {
				continue
			}
			if v := ts(t); v != old {
				changes = append(changes, change{last, v})
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, ch := range changes {
			if _, err := tx.Exec(update, ch.val, ch.id); err != nil {
				return err
			}
		}
		if n < migrateBatch {
			return nil
		}
	}
}

const schema = `
CREATE TABLE IF NOT EXISTS positions (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	tracker_id  TEXT NOT NULL,
	lat         REAL NOT NULL,
	lon         REAL NOT NULL,
	alt         REAL NOT NULL DEFAULT 0,
	speed       REAL NOT NULL DEFAULT 0,
	heading     REAL NOT NULL DEFAULT 0,
	reported_at TEXT NOT NULL,
	received_at TEXT NOT NULL,
	source      TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_positions_tracker_time ON positions(tracker_id, received_at);

CREATE TABLE IF NOT EXISTS status_events (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	tracker_id  TEXT NOT NULL,
	event       TEXT NOT NULL,
	at          TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_status_tracker_time ON status_events(tracker_id, at);

CREATE TABLE IF NOT EXISTS shot_events (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	tracker_id  TEXT NOT NULL,
	shooter_id  TEXT NOT NULL,
	at          TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_shots_tracker_time ON shot_events(tracker_id, at);

CREATE TABLE IF NOT EXISTS drawn_cells (
	id                INTEGER PRIMARY KEY AUTOINCREMENT,
	row               INTEGER NOT NULL,
	col               INTEGER NOT NULL,
	owner_tracker_id  TEXT NOT NULL,
	at                TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS trap_events (
	id                INTEGER PRIMARY KEY AUTOINCREMENT,
	tracker_id        TEXT NOT NULL,
	owner_tracker_id  TEXT NOT NULL,
	row               INTEGER NOT NULL,
	col               INTEGER NOT NULL,
	at                TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_traps_tracker_time ON trap_events(tracker_id, at);

CREATE TABLE IF NOT EXISTS locatoon_cells (
	id                INTEGER PRIMARY KEY AUTOINCREMENT,
	row               INTEGER NOT NULL,
	col               INTEGER NOT NULL,
	owner_tracker_id  TEXT NOT NULL,
	at                TEXT NOT NULL
);
`

// RecordPosition logs a single position report.
func (db *DB) RecordPosition(p tracker.Position, source Source) error {
	_, err := db.sql.Exec(
		`INSERT INTO positions (tracker_id, lat, lon, alt, speed, heading, reported_at, received_at, source)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.TrackerID, p.Lat, p.Lon, p.Alt, p.Speed, p.Heading,
		ts(p.Timestamp), ts(db.now()), source,
	)
	if err != nil {
		return fmt.Errorf("record position: %w", err)
	}
	return nil
}

// RecordStatus logs an online/offline transition for a tracker.
func (db *DB) RecordStatus(trackerID string, event Event, at time.Time) error {
	_, err := db.sql.Exec(
		`INSERT INTO status_events (tracker_id, event, at) VALUES (?, ?, ?)`,
		trackerID, event, ts(at),
	)
	if err != nil {
		return fmt.Errorf("record status event: %w", err)
	}
	return nil
}

// RecordShot logs one "tracker got shot" event.
func (db *DB) RecordShot(trackerID string, shot tracker.ShotInfo) error {
	_, err := db.sql.Exec(
		`INSERT INTO shot_events (tracker_id, shooter_id, at) VALUES (?, ?, ?)`,
		trackerID, shot.ShooterID, ts(shot.At),
	)
	if err != nil {
		return fmt.Errorf("record shot: %w", err)
	}
	return nil
}

// Shots returns logged shot events for a tracker (as the victim), oldest
// first, optionally limited to those at or after since.
func (db *DB) Shots(trackerID string, since time.Time) ([]ShotRecord, error) {
	rows, err := db.sql.Query(
		`SELECT tracker_id, shooter_id, at FROM shot_events
		 WHERE tracker_id = ? AND at >= ? ORDER BY at ASC, id ASC`,
		trackerID, ts(since),
	)
	if err != nil {
		return nil, fmt.Errorf("query shots: %w", err)
	}
	defer rows.Close()

	var out []ShotRecord
	for rows.Next() {
		var r ShotRecord
		var at string
		if err := rows.Scan(&r.TrackerID, &r.ShooterID, &at); err != nil {
			return nil, fmt.Errorf("scan shot: %w", err)
		}
		r.At, _ = time.Parse(time.RFC3339Nano, at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// RecordCellDrawn logs one "tracker claimed a fog-of-war cell" event.
func (db *DB) RecordCellDrawn(draw fog.DrawEvent) error {
	_, err := db.sql.Exec(
		`INSERT INTO drawn_cells (row, col, owner_tracker_id, at) VALUES (?, ?, ?, ?)`,
		draw.Row, draw.Col, draw.OwnerID, ts(draw.At),
	)
	if err != nil {
		return fmt.Errorf("record drawn cell: %w", err)
	}
	return nil
}

// RecordTrap logs one "tracker stepped into someone else's claimed cell"
// event.
func (db *DB) RecordTrap(trap fog.TrapEvent) error {
	_, err := db.sql.Exec(
		`INSERT INTO trap_events (tracker_id, owner_tracker_id, row, col, at) VALUES (?, ?, ?, ?, ?)`,
		trap.TrackerID, trap.OwnerID, trap.Row, trap.Col, ts(trap.At),
	)
	if err != nil {
		return fmt.Errorf("record trap: %w", err)
	}
	return nil
}

// RecordLocatoonCellDrawn logs one "team claimed a locatoon cell" event --
// same shape as RecordCellDrawn, kept in its own table since it's a
// different game mode's claims, not fog's.
func (db *DB) RecordLocatoonCellDrawn(draw locatoon.DrawEvent) error {
	_, err := db.sql.Exec(
		`INSERT INTO locatoon_cells (row, col, owner_tracker_id, at) VALUES (?, ?, ?, ?)`,
		draw.Row, draw.Col, draw.OwnerID, ts(draw.At),
	)
	if err != nil {
		return fmt.Errorf("record locatoon cell: %w", err)
	}
	return nil
}

// Positions returns logged position reports for a tracker, oldest first,
// optionally limited to those received at or after since. limit <= 0 means
// no limit.
func (db *DB) Positions(trackerID string, since time.Time, limit int) ([]PositionRecord, error) {
	query := `SELECT tracker_id, lat, lon, alt, speed, heading, reported_at, received_at, source
	          FROM positions WHERE tracker_id = ? AND received_at >= ? ORDER BY received_at ASC, id ASC`
	args := []any{trackerID, ts(since)}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}

	rows, err := db.sql.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query positions: %w", err)
	}
	defer rows.Close()

	var out []PositionRecord
	for rows.Next() {
		var r PositionRecord
		var reported, received string
		if err := rows.Scan(&r.TrackerID, &r.Lat, &r.Lon, &r.Alt, &r.Speed, &r.Heading, &reported, &received, &r.Source); err != nil {
			return nil, fmt.Errorf("scan position: %w", err)
		}
		r.Reported, _ = time.Parse(time.RFC3339Nano, reported)
		r.ReceivedAt, _ = time.Parse(time.RFC3339Nano, received)
		out = append(out, r)
	}
	return out, rows.Err()
}

// StatusEvents returns logged online/offline transitions for a tracker,
// oldest first, optionally limited to those at or after since.
func (db *DB) StatusEvents(trackerID string, since time.Time) ([]StatusRecord, error) {
	rows, err := db.sql.Query(
		`SELECT tracker_id, event, at FROM status_events
		 WHERE tracker_id = ? AND at >= ? ORDER BY at ASC, id ASC`,
		trackerID, ts(since),
	)
	if err != nil {
		return nil, fmt.Errorf("query status events: %w", err)
	}
	defer rows.Close()

	var out []StatusRecord
	for rows.Next() {
		var r StatusRecord
		var at string
		if err := rows.Scan(&r.TrackerID, &r.Event, &at); err != nil {
			return nil, fmt.Errorf("scan status event: %w", err)
		}
		r.At, _ = time.Parse(time.RFC3339Nano, at)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (db *DB) Close() error {
	return db.sql.Close()
}
