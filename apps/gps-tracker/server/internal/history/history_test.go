package history

import (
	"path/filepath"
	"testing"
	"time"

	"gps-tracker-server/internal/tracker"
)

func openTemp(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "sub", "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestPositionsRoundTrip(t *testing.T) {
	db := openTemp(t)
	reported := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for i, lat := range []float64{52.1, 52.2, 52.3} {
		p := tracker.Position{TrackerID: "a", Lat: lat, Lon: 21, Alt: 100, Speed: 1.5, Heading: 90,
			Timestamp: reported.Add(time.Duration(i) * time.Second)}
		if err := db.RecordPosition(p, SourceMQTT); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.RecordPosition(tracker.Position{TrackerID: "b", Lat: 1}, SourceHTTP); err != nil {
		t.Fatal(err)
	}

	got, err := db.Positions("a", time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d records, want 3 (only tracker a)", len(got))
	}
	first := got[0]
	if first.TrackerID != "a" || first.Lat != 52.1 || first.Lon != 21 || first.Alt != 100 ||
		first.Speed != 1.5 || first.Heading != 90 || first.Source != SourceMQTT {
		t.Fatalf("first record = %+v", first)
	}
	if !first.Reported.Equal(reported) {
		t.Fatalf("Reported = %v, want %v", first.Reported, reported)
	}
	if first.ReceivedAt.IsZero() {
		t.Fatal("ReceivedAt not set")
	}
	if got[2].Lat != 52.3 {
		t.Fatalf("records not oldest first: %+v", got)
	}

	limited, err := db.Positions("a", time.Time{}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(limited) != 2 {
		t.Fatalf("limit 2 returned %d", len(limited))
	}

	future, err := db.Positions("a", time.Now().Add(time.Hour), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(future) != 0 {
		t.Fatalf("since in the future returned %d records", len(future))
	}
}

func TestStatusEventsRoundTrip(t *testing.T) {
	db := openTemp(t)
	t0 := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	if err := db.RecordStatus("a", EventOnline, t0); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordStatus("a", EventOffline, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordStatus("b", EventOnline, t0); err != nil {
		t.Fatal(err)
	}

	got, err := db.StatusEvents("a", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Event != EventOnline || got[1].Event != EventOffline {
		t.Fatalf("StatusEvents(a) = %+v", got)
	}
	if !got[0].At.Equal(t0) {
		t.Fatalf("At = %v, want %v", got[0].At, t0)
	}

	later, err := db.StatusEvents("a", t0.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(later) != 1 || later[0].Event != EventOffline {
		t.Fatalf("StatusEvents(a, since) = %+v", later)
	}
}

func TestReopenKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.RecordPosition(tracker.Position{TrackerID: "a", Lat: 1}, SourceHTTP); err != nil {
		t.Fatal(err)
	}
	db.Close()

	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := db.Positions("a", time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("after reopen got %d records, want 1", len(got))
	}
}
