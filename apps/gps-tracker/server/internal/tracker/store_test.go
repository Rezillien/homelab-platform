package tracker

import (
	"sort"
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		p       Position
		wantErr bool
	}{
		{"ok", Position{TrackerID: "a", Lat: 52.2, Lon: 21.0}, false},
		{"bounds inclusive", Position{TrackerID: "a", Lat: -90, Lon: 180}, false},
		{"other bounds", Position{TrackerID: "a", Lat: 90, Lon: -180}, false},
		{"missing id", Position{Lat: 1, Lon: 1}, true},
		{"lat too high", Position{TrackerID: "a", Lat: 90.0001}, true},
		{"lat too low", Position{TrackerID: "a", Lat: -91}, true},
		{"lon too high", Position{TrackerID: "a", Lon: 180.5}, true},
		{"lon too low", Position{TrackerID: "a", Lon: -181}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.p.Validate(); (err != nil) != tt.wantErr {
				t.Fatalf("Validate() = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestSetWentOnline(t *testing.T) {
	s := NewStore(0)
	if !s.Set(Position{TrackerID: "a", Lat: 1}) {
		t.Fatal("first report should go online")
	}
	if s.Set(Position{TrackerID: "a", Lat: 2}) {
		t.Fatal("second report should continue the streak")
	}
	if !s.Set(Position{TrackerID: "b"}) {
		t.Fatal("another tracker's first report should go online")
	}
	got, ok := s.Get("a")
	if !ok || got.Lat != 2 {
		t.Fatalf("Get(a) = %+v, %v; want the latest report", got, ok)
	}
}

func TestTTLExpiry(t *testing.T) {
	const ttl = 30 * time.Millisecond
	s := NewStore(ttl)
	s.Set(Position{TrackerID: "old"})
	time.Sleep(2 * ttl)
	s.Set(Position{TrackerID: "fresh"})

	if _, ok := s.Get("old"); ok {
		t.Fatal("expired tracker still returned by Get")
	}
	if all := s.All(); len(all) != 1 || all[0].TrackerID != "fresh" {
		t.Fatalf("All() = %+v, want only fresh", all)
	}
	if removed := s.Expire(); len(removed) != 1 || removed[0] != "old" {
		t.Fatalf("Expire() = %v, want [old]", removed)
	}
	if !s.Set(Position{TrackerID: "old"}) {
		t.Fatal("a report after expiry should go online again")
	}
}

func TestExpiredButNotPurgedGoesOnline(t *testing.T) {
	const ttl = 20 * time.Millisecond
	s := NewStore(ttl)
	s.Set(Position{TrackerID: "a"})
	time.Sleep(2 * ttl)
	// Expire() hasn't run yet: the entry is still in the map, but stale.
	if !s.Set(Position{TrackerID: "a"}) {
		t.Fatal("a report after the TTL should go online even before Expire runs")
	}
}

func TestZeroTTLNeverExpires(t *testing.T) {
	s := NewStore(0)
	s.Set(Position{TrackerID: "a"})
	if removed := s.Expire(); len(removed) != 0 {
		t.Fatalf("Expire() with ttl 0 removed %v", removed)
	}
}

func TestReset(t *testing.T) {
	s := NewStore(0)
	s.Set(Position{TrackerID: "a"})
	s.Set(Position{TrackerID: "b"})
	ids := s.Reset()
	sort.Strings(ids)
	if len(ids) != 2 || ids[0] != "a" || ids[1] != "b" {
		t.Fatalf("Reset() = %v", ids)
	}
	if len(s.All()) != 0 {
		t.Fatal("store not empty after Reset")
	}
}
