// Package tracker holds the in-memory model of tracker positions.
package tracker

import (
	"fmt"
	"sync"
	"time"
)

// Position is a single location report from a tracker.
type Position struct {
	TrackerID string    `json:"trackerId"`
	Label     string    `json:"label,omitempty"`
	Lat       float64   `json:"lat"`
	Lon       float64   `json:"lon"`
	Alt       float64   `json:"alt,omitempty"`
	Speed     float64   `json:"speed,omitempty"`
	Heading   float64   `json:"heading,omitempty"`
	Timestamp time.Time `json:"timestamp"`
	// LastShot is who most recently shot this tracker and when, or nil if it
	// never has been. Denormalized onto Position (rather than queried
	// separately) so every place that already returns "current state of a
	// tracker" -- the REST list/get endpoints and the "position" WebSocket
	// broadcast -- carries it for free. A location report ingested over
	// HTTP/MQTT never sets this itself (see Store.Set()'s doc for how it's
	// preserved across those).
	LastShot *ShotInfo `json:"lastShot,omitempty"`
	// LastTrap is who most recently trapped this tracker (by drawing the
	// cell it stepped into) and when, or nil if it never has been. Same
	// denormalization reasoning as LastShot above.
	LastTrap *TrapInfo `json:"lastTrap,omitempty"`
}

// ShotInfo records who last shot a tracker and when.
type ShotInfo struct {
	ShooterID string    `json:"shooterId"`
	At        time.Time `json:"at"`
}

// TrapInfo records who last trapped a tracker, where, and when.
type TrapInfo struct {
	OwnerID string    `json:"ownerId"` // who drew the cell that was stepped into
	Row     int       `json:"row"`
	Col     int       `json:"col"`
	At      time.Time `json:"at"`
}

// Validate checks that a Position has sane coordinates.
func (p Position) Validate() error {
	if p.TrackerID == "" {
		return fmt.Errorf("trackerId is required")
	}
	if p.Lat < -90 || p.Lat > 90 {
		return fmt.Errorf("lat %v out of range [-90, 90]", p.Lat)
	}
	if p.Lon < -180 || p.Lon > 180 {
		return fmt.Errorf("lon %v out of range [-180, 180]", p.Lon)
	}
	return nil
}

type entry struct {
	pos      Position
	lastSeen time.Time
}

// Store holds the latest known position of every tracker in memory. A
// tracker is forgotten once it hasn't reported for longer than ttl — Get and
// All stop returning it, and Expire actually removes it. A zero ttl disables
// expiry.
type Store struct {
	mu   sync.RWMutex
	data map[string]entry
	ttl  time.Duration
}

func NewStore(ttl time.Duration) *Store {
	return &Store{data: make(map[string]entry), ttl: ttl}
}

// Set records the latest position for a tracker, overwriting any previous
// one and resetting its expiry clock. It reports wentOnline=true if the
// tracker was previously unknown or had expired — i.e. this report marks the
// start of a new "online" streak rather than a continuation of one.
//
// A location report never carries its own LastShot (see Position's doc), so
// if p.LastShot is nil and we already had one recorded, it's carried
// forward rather than wiped out by this otherwise-unrelated update.
func (s *Store) Set(p Position) (wentOnline bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev, existed := s.data[p.TrackerID]
	wentOnline = !existed || s.expired(prev)
	if p.LastShot == nil && existed {
		p.LastShot = prev.pos.LastShot
	}
	if p.LastTrap == nil && existed {
		p.LastTrap = prev.pos.LastTrap
	}
	s.data[p.TrackerID] = entry{pos: p, lastSeen: time.Now()}
	return wentOnline
}

// SetShot records who last shot a tracker and when, without disturbing its
// position. If the tracker hasn't reported a position yet, this still
// creates an entry for it (zero position) rather than dropping the shot --
// unusual (a shot report arriving before any location report), but
// shouldn't silently vanish. Counts as activity for expiry purposes, same
// as a location report.
func (s *Store) SetShot(trackerID string, shot ShotInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.data[trackerID] // zero value if this tracker is unknown, which is fine here
	e.pos.TrackerID = trackerID
	e.pos.LastShot = &shot
	e.lastSeen = time.Now()
	s.data[trackerID] = e
}

// SetTrap records who last trapped a tracker, where, and when, without
// disturbing its position. Same shape and reasoning as SetShot above,
// including creating a zero-position entry if the tracker is otherwise
// unknown.
func (s *Store) SetTrap(trackerID string, trap TrapInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.data[trackerID]
	e.pos.TrackerID = trackerID
	e.pos.LastTrap = &trap
	e.lastSeen = time.Now()
	s.data[trackerID] = e
}

// Get returns the latest known position for a tracker, unless it has expired.
func (s *Store) Get(id string) (Position, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.data[id]
	if !ok || s.expired(e) {
		return Position{}, false
	}
	return e.pos, true
}

// All returns the latest position of every known, non-expired tracker.
func (s *Store) All() []Position {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Position, 0, len(s.data))
	for _, e := range s.data {
		if s.expired(e) {
			continue
		}
		out = append(out, e.pos)
	}
	return out
}

// Reset forgets every tracker's last-known position and returns their IDs,
// so the caller can notify connected clients to drop those pins -- same
// shape as Expire, just immediate and unconditional rather than
// ttl-driven. For an admin-triggered cleanup (e.g. clearing the fake
// trackers a preflight run leaves behind, see cmd/preflight, without
// waiting out PIN_TTL or restarting the process), not something that runs
// on its own.
func (s *Store) Reset() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.data))
	for id := range s.data {
		ids = append(ids, id)
	}
	s.data = make(map[string]entry)
	return ids
}

// Expire deletes trackers that haven't reported within ttl and returns their
// IDs, so the caller can notify connected clients to drop those pins.
func (s *Store) Expire() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var removed []string
	for id, e := range s.data {
		if s.expired(e) {
			delete(s.data, id)
			removed = append(removed, id)
		}
	}
	return removed
}

func (s *Store) expired(e entry) bool {
	return s.ttl > 0 && time.Since(e.lastSeen) > s.ttl
}
