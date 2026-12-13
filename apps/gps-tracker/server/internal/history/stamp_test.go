package history

import (
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"gps-tracker-server/internal/tracker"
)

// Timestamps inside one second, some at the whole second, must
// come back in time order and must not fall out of an inclusive bound.
var base = time.Date(2026, 11, 30, 12, 0, 5, 0, time.UTC)

func at(ms int) time.Time { return base.Add(time.Duration(ms) * time.Millisecond) }

func TestSubsecondOrderAndBounds(t *testing.T) {
	db := openTemp(t)
	// Received out of order on purpose: .11 s, then the whole second, .1 s,
	// then 0.9 s before it.
	for _, ms := range []int{110, 0, 100, -900} {
		recv := at(ms)
		db.now = func() time.Time { return recv }
		if err := db.RecordPosition(tracker.Position{TrackerID: "a", Lat: float64(ms), Timestamp: recv}, SourceHTTP); err != nil {
			t.Fatal(err)
		}
		if err := db.RecordStatus("a", EventOnline, recv); err != nil {
			t.Fatal(err)
		}
	}

	// Everything, in order.
	got, err := db.Positions("a", time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertLats(t, "all", got, -900, 0, 100, 110)

	// Inclusive bound at the whole second keeps .1 and .11 in that second.
	got, err = db.Positions("a", base, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertLats(t, "since the whole second", got, 0, 100, 110)

	// A bound at .1 s keeps .1 itself and .11.
	got, err = db.Positions("a", at(100), 0)
	if err != nil {
		t.Fatal(err)
	}
	assertLats(t, "since .1 s", got, 100, 110)

	// The limit takes the oldest ones from the bound on.
	got, err = db.Positions("a", base, 2)
	if err != nil {
		t.Fatal(err)
	}
	assertLats(t, "limit 2", got, 0, 100)

	// The same for status events, which compare the at column.
	events, err := db.StatusEvents("a", base)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || !events[0].At.Equal(at(0)) || !events[1].At.Equal(at(100)) || !events[2].At.Equal(at(110)) {
		t.Fatalf("status events since the whole second = %+v", events)
	}
}

// API compatibility: what comes back is the same instant that went in.
func TestStampRoundTripsAsRFC3339(t *testing.T) {
	for _, in := range []time.Time{base, at(100), at(110), base.Add(123456789)} {
		out, err := time.Parse(time.RFC3339Nano, ts(in))
		if err != nil || !out.Equal(in) {
			t.Fatalf("ts(%v) = %q, parsed back as %v, %v", in, ts(in), out, err)
		}
		if len(ts(in)) != len(ts(base)) {
			t.Fatalf("ts(%v) = %q is not fixed width", in, ts(in))
		}
	}
}

// A database written before a planned change (variable-width RFC3339Nano text) is
// migrated on Open: order and bounds work afterwards, and reopening again
// changes nothing.
func TestMigratesLegacyTimestamps(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Back to "before": legacy text and user_version 0.
	for _, ms := range []int{110, 0, 100} {
		legacy := at(ms).Format(time.RFC3339Nano) // "…:05Z", "…:05.1Z", "…:05.11Z"
		if _, err := db.sql.Exec(`INSERT INTO positions (tracker_id, lat, lon, reported_at, received_at, source)
			VALUES ('a', ?, 0, ?, ?, 'http')`, float64(ms), legacy, legacy); err != nil {
			t.Fatal(err)
		}
		if _, err := db.sql.Exec(`INSERT INTO status_events (tracker_id, event, at) VALUES ('a', 'online', ?)`, legacy); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.sql.Exec(`INSERT INTO status_events (tracker_id, event, at) VALUES ('b', 'online', 'not a time')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.sql.Exec(`PRAGMA user_version = 0`); err != nil {
		t.Fatal(err)
	}
	// Legacy text sorts wrong: that's the bug being migrated away.
	var first string
	if err := db.sql.QueryRow(`SELECT received_at FROM positions ORDER BY received_at LIMIT 1`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	if first == at(0).Format(time.RFC3339Nano) {
		t.Fatal("test setup: legacy text already sorts right")
	}
	db.Close()

	for round := 1; round <= 2; round++ {
		db, err := Open(path)
		if err != nil {
			t.Fatalf("open %d: %v", round, err)
		}
		got, err := db.Positions("a", base, 0)
		if err != nil {
			t.Fatal(err)
		}
		assertLats(t, "migrated", got, 0, 100, 110)
		if !got[0].Reported.Equal(at(0)) || !got[2].ReceivedAt.Equal(at(110)) {
			t.Fatalf("migrated times = %+v", got)
		}
		var version int
		if err := db.sql.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != schemaVersion {
			t.Fatalf("user_version = %d, %v", version, err)
		}
		var odd string
		if err := db.sql.QueryRow(`SELECT at FROM status_events WHERE tracker_id = 'b'`).Scan(&odd); err != nil || odd != "not a time" {
			t.Fatalf("an unparseable value should be left alone, got %q, %v", odd, err)
		}
		db.Close()
	}
}

// The migration is one transaction: if it fails part way, nothing changes.
func TestMigrationIsAtomic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	legacy := at(0).Format(time.RFC3339Nano)
	if _, err := db.sql.Exec(`INSERT INTO positions (tracker_id, lat, lon, reported_at, received_at, source)
		VALUES ('a', 0, 0, ?, ?, 'http')`, legacy, legacy); err != nil {
		t.Fatal(err)
	}
	// A later table the migration needs is gone, so it fails after it has
	// already rewritten positions.
	if _, err := db.sql.Exec(`DROP TABLE locatoon_cells; PRAGMA user_version = 0`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if err := migrateStamps(raw); err == nil {
		t.Fatal("migration without locatoon_cells should fail")
	}
	var got string
	if err := raw.QueryRow(`SELECT received_at FROM positions`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != legacy {
		t.Fatalf("a failed migration changed positions: %q, want %q", got, legacy)
	}
}

// The migration walks each table in batches: rows across several batches,
// with gaps in the ids, all get rewritten.
func TestMigrationInBatches(t *testing.T) {
	defer func(n int) { migrateBatch = n }(migrateBatch)
	migrateBatch = 2
	path := filepath.Join(t.TempDir(), "history.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for ms := 0; ms < 7; ms++ {
		legacy := at(ms * 10).Format(time.RFC3339Nano)
		if _, err := db.sql.Exec(`INSERT INTO positions (tracker_id, lat, lon, reported_at, received_at, source)
			VALUES ('a', ?, 0, ?, ?, 'http')`, float64(ms), legacy, legacy); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.sql.Exec(`DELETE FROM positions WHERE id IN (2, 5); PRAGMA user_version = 0`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if db, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.sql.Query(`SELECT received_at FROM positions ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		if p, err := time.Parse(time.RFC3339Nano, v); err != nil || ts(p) != v {
			t.Fatalf("row %d not migrated: %q", n, v)
		}
		n++
	}
	if n != 5 {
		t.Fatalf("%d rows, want 5", n)
	}
}

// HISTORY_MIGRATE_ROWS=N go test -run MigrationMemory -v ./internal/history
// times the migration of N legacy positions and reports the peak heap. Not
// run by default: it writes a large file.
func TestMigrationMemory(t *testing.T) {
	rowsWanted, _ := strconv.Atoi(os.Getenv("HISTORY_MIGRATE_ROWS"))
	if rowsWanted <= 0 {
		t.Skip("set HISTORY_MIGRATE_ROWS to measure")
	}
	path := filepath.Join(t.TempDir(), "history.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	tx, _ := db.sql.Begin()
	stmt, _ := tx.Prepare(`INSERT INTO positions (tracker_id, lat, lon, reported_at, received_at, source)
		VALUES ('a', 52, 21, ?, ?, 'mqtt')`)
	for i := 0; i < rowsWanted; i++ {
		legacy := base.Add(time.Duration(i) * 1100 * time.Millisecond).Format(time.RFC3339Nano)
		if _, err := stmt.Exec(legacy, legacy); err != nil {
			t.Fatal(err)
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	db.sql.Exec(`PRAGMA user_version = 0`)
	db.Close()
	if info, err := os.Stat(path); err == nil {
		t.Logf("history file: %d rows, %d MiB", rowsWanted, info.Size()>>20)
	}

	runtime.GC()
	// Linux: reset the peak RSS, so VmHWM afterwards is the migration's own
	// (SQLite's page cache doesn't show in the Go heap).
	os.WriteFile("/proc/self/clear_refs", []byte("5"), 0)
	var peak uint64
	done := make(chan struct{})
	go func() {
		var m runtime.MemStats
		for {
			runtime.ReadMemStats(&m)
			if m.HeapInuse > peak {
				peak = m.HeapInuse
			}
			select {
			case <-done:
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()
	start := time.Now()
	db, err = Open(path)
	close(done)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	t.Logf("migration: %v, peak Go heap %d MiB", time.Since(start).Round(time.Millisecond), peak>>20)
	if status, err := os.ReadFile("/proc/self/status"); err == nil {
		for _, line := range strings.Split(string(status), "\n") {
			if strings.HasPrefix(line, "VmHWM:") {
				t.Logf("peak RSS of the process: %s", strings.TrimSpace(line[len("VmHWM:"):]))
			}
		}
	}
}

func assertLats(t *testing.T, what string, got []PositionRecord, want ...float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: got %d records %+v, want lats %v", what, len(got), got, want)
	}
	for i := range want {
		if got[i].Lat != want[i] {
			t.Fatalf("%s: record %d has lat %v, want %v (all: %+v)", what, i, got[i].Lat, want[i], got)
		}
	}
}
