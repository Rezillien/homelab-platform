// Package locatoon implements "Locatoon", a Splatoon-style free-for-all
// territory game over the same grid internal/fog uses (see internal/grid):
// every team's tracker(s) automatically claim grid cells as they physically
// move through them, exactly like a fog hider's auto-draw, except there's
// no hider/seeker split here -- every team claims for itself simultaneously,
// and there's no trap concept, only claiming. Once a cell is claimed it's
// never unclaimed: a report or power that crosses a cell someone else
// already owns just leaves it alone, same "only unclaimed cells can be
// newly claimed" rule fog.Store.Apply already follows.
//
// On top of that base movement-claims-ground mechanic, each team gets two
// once-per-cooldown "powers", triggered from its own team page rather than
// by a tracker's ordinary movement: ClaimArea claims a filled disc of
// radius PowerRadiusMeters around the team's current position, and
// FireLaser claims a LaserLengthMeters-long, one-cell-wide line aimed at a
// point the player taps on the map. Both powers share one cooldown per
// team (using either one starts the same timer for both), whose length is
// an admin-configured game setting (game.Game.PowerCooldownSeconds) rather
// than anything this package stores itself -- every call that needs it
// takes cooldownSeconds as a parameter, so the admin-configured value is
// always the one in effect, never a stale copy.
package locatoon

import (
	"fmt"
	"math"
	"sync"
	"time"

	"gps-tracker-server/internal/grid"
)

// PowerRadiusMeters is the claim radius of the "claim everything nearby"
// power.
const PowerRadiusMeters = 20.0

// LaserLengthMeters is chosen so the laser claims roughly as much ground
// as the area power does: a disc of radius PowerRadiusMeters covers about
// pi*PowerRadiusMeters^2/grid.CellMeters^2 =~ 12.6 grid cells; a
// one-cell-wide line this long covers about the same number
// (LaserLengthMeters/grid.CellMeters =~ 12.6 cells too).
const LaserLengthMeters = 126.0

// CellEntry is one claimed cell. OwnerID is a team ID, same reasoning as
// fog.CellEntry.OwnerID.
type CellEntry struct {
	Row     int       `json:"row"`
	Col     int       `json:"col"`
	OwnerID string    `json:"ownerId"`
	At      time.Time `json:"at"`
}

// DrawEvent is returned when a position report or a power newly claims a
// cell.
type DrawEvent struct {
	Row, Col int
	OwnerID  string
	At       time.Time
}

type latLon struct{ lat, lon float64 }

// teamState is one team's power-cooldown clock: when (and which of the two
// powers, "area" or "laser") it last successfully used -- they share one
// cooldown (see the package doc) but AdminStatus still reports which kind
// actually fired, for the admin dashboard's benefit. Zero/empty if the
// team has never used a power.
type teamState struct {
	lastPower     time.Time
	lastPowerKind string // "area" | "laser"
}

// Store holds every claimed cell, each tracker's last-seen cell (for
// edge-triggered Apply), each tracker's last raw lat/lon (so Apply has a
// start point to interpolate a path from), and each team's power-cooldown
// clock. Safe for concurrent use. Pure in-memory, like fog.Store -- this is
// live gameplay state derived from actions taken during a session, not
// operator-authored config, so it doesn't need to survive a restart.
type Store struct {
	mu       sync.Mutex
	cells    map[string]CellEntry
	lastCell map[string]string
	lastPos  map[string]latLon
	teams    map[string]*teamState
}

func NewStore() *Store {
	return &Store{
		cells:    make(map[string]CellEntry),
		lastCell: make(map[string]string),
		lastPos:  make(map[string]latLon),
		teams:    make(map[string]*teamState),
	}
}

// team returns teamID's cooldown state, creating a zeroed one on first use
// -- callers must hold s.mu.
func (s *Store) team(teamID string) *teamState {
	t, ok := s.teams[teamID]
	if !ok {
		t = &teamState{}
		s.teams[teamID] = t
	}
	return t
}

// Cells returns every currently-claimed cell, in no particular order.
func (s *Store) Cells() []CellEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]CellEntry, 0, len(s.cells))
	for _, c := range s.cells {
		out = append(out, c)
	}
	return out
}

// Reset clears every claimed cell and every tracker's last-seen cell (so
// the next report from anyone re-evaluates fresh, same reasoning as
// fog.Store.Reset), but leaves power cooldowns running -- a board wipe
// isn't a reason to let every team re-fire early.
func (s *Store) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cells = make(map[string]CellEntry)
	s.lastCell = make(map[string]string)
}

// claimUnclaimed claims (row, col) for teamID if nobody's claimed it yet.
// Callers must hold s.mu.
func (s *Store) claimUnclaimed(row, col int, teamID string, at time.Time) (DrawEvent, bool) {
	key := fmt.Sprintf("%d_%d", row, col)
	if _, claimed := s.cells[key]; claimed {
		return DrawEvent{}, false
	}
	s.cells[key] = CellEntry{Row: row, Col: col, OwnerID: teamID, At: at}
	return DrawEvent{Row: row, Col: col, OwnerID: teamID, At: at}, true
}

// Apply processes one ingested position report, auto-claiming every
// unclaimed cell it crosses for teamID -- ordinarily just the one cell the
// report landed in, but possibly several if it's catching up on a gap
// since its last report (see grid.InterpolatePath's doc, same reasoning as
// fog.Store.Apply). Unlike fog, every team auto-claims unconditionally
// (there's no hider/seeker split in a free-for-all) and there's no trap:
// a cell someone else already claimed is simply skipped. Edge-triggered
// like fog.Store.Apply: cells already accounted for as of the tracker's
// last report are skipped, so lingering inside a cell doesn't repeat draw
// events.
func (s *Store) Apply(trackerID, teamID string, lat, lon float64, at time.Time) (draws []DrawEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()

	prevPos, hadPrev := s.lastPos[trackerID]
	s.lastPos[trackerID] = latLon{lat, lon}

	var path []grid.CellCoord
	if hadPrev {
		if dist := grid.PlanarDistanceMeters(prevPos.lat, prevPos.lon, lat, lon); dist > 0 && dist <= grid.MaxGapMeters {
			path = grid.InterpolatePath(prevPos.lat, prevPos.lon, lat, lon)
		}
	}
	if path == nil {
		row, col, _ := grid.CellKey(lat, lon)
		path = []grid.CellCoord{{Row: row, Col: col}}
	}

	lastKey := s.lastCell[trackerID]
	for _, c := range path {
		key := fmt.Sprintf("%d_%d", c.Row, c.Col)
		if key == lastKey {
			continue
		}
		lastKey = key
		if draw, ok := s.claimUnclaimed(c.Row, c.Col, teamID, at); ok {
			draws = append(draws, draw)
		}
	}
	s.lastCell[trackerID] = lastKey

	return draws
}

// PowerReady reports whether teamID's shared power cooldown has elapsed
// (or it's never used a power), and how many seconds remain if not.
func (s *Store) PowerReady(teamID string, cooldownSeconds int, now time.Time) (ready bool, remainingSeconds int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.powerReadyLocked(teamID, cooldownSeconds, now)
}

// powerReadyLocked is PowerReady's body -- split out so ClaimArea/FireLaser
// can check-and-consume the cooldown atomically under the same lock as the
// claim itself, rather than racing a separate PowerReady call against a
// concurrent request from the same team. Callers must hold s.mu.
func (s *Store) powerReadyLocked(teamID string, cooldownSeconds int, now time.Time) (ready bool, remainingSeconds int) {
	t, ok := s.teams[teamID]
	if !ok || t.lastPower.IsZero() || cooldownSeconds <= 0 {
		return true, 0
	}
	remain := time.Duration(cooldownSeconds)*time.Second - now.Sub(t.lastPower)
	if remain <= 0 {
		return true, 0
	}
	return false, int(math.Ceil(remain.Seconds()))
}

// checkAndConsumeCooldownLocked errors if teamID's power cooldown hasn't
// elapsed yet; otherwise it starts a fresh cooldown from now and records
// kind ("area" or "laser") as the power that fired it, for AdminStatus.
// Callers must hold s.mu.
func (s *Store) checkAndConsumeCooldownLocked(teamID, kind string, cooldownSeconds int, now time.Time) error {
	ready, remaining := s.powerReadyLocked(teamID, cooldownSeconds, now)
	if !ready {
		return fmt.Errorf("power on cooldown for another %d seconds", remaining)
	}
	t := s.team(teamID)
	t.lastPower = now
	t.lastPowerKind = kind
	return nil
}

// ClaimArea is the "claim everything nearby" power: claims every unclaimed
// cell whose center falls within PowerRadiusMeters of (lat, lon), charging
// teamID's shared power cooldown. Errors (claiming nothing) if the
// cooldown hasn't elapsed.
func (s *Store) ClaimArea(teamID string, lat, lon float64, cooldownSeconds int, at time.Time) ([]DrawEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAndConsumeCooldownLocked(teamID, "area", cooldownSeconds, at); err != nil {
		return nil, err
	}

	latRadiusDeg := PowerRadiusMeters / grid.MetersPerDegreeLat
	minRow, _, _ := grid.CellKey(lat-latRadiusDeg, lon)
	maxRow, _, _ := grid.CellKey(lat+latRadiusDeg, lon)

	var draws []DrawEvent
	for row := minRow; row <= maxRow; row++ {
		lonStepAtRow := grid.LonStep(row)
		lonRadiusDeg := PowerRadiusMeters / (grid.MetersPerDegreeLat * math.Cos(lat*math.Pi/180))
		colMin := int(math.Floor((lon - lonRadiusDeg) / lonStepAtRow))
		colMax := int(math.Floor((lon + lonRadiusDeg) / lonStepAtRow))
		for col := colMin; col <= colMax; col++ {
			cLat, cLon := grid.CellCenter(row, col)
			if grid.PlanarDistanceMeters(lat, lon, cLat, cLon) > PowerRadiusMeters {
				continue
			}
			if draw, ok := s.claimUnclaimed(row, col, teamID, at); ok {
				draws = append(draws, draw)
			}
		}
	}
	return draws, nil
}

// destinationPoint returns the point LaserLengthMeters from (lat, lon),
// heading toward (targetLat, targetLon) -- only the target's *bearing*
// matters, not its distance, so a tap anywhere on the map picks a
// direction, not an endpoint. Uses the same equirectangular
// (flat-plane, longitude scaled by cos(latitude)) approximation as
// grid.PlanarDistanceMeters, accurate enough at this scale and consistent
// with the rest of the grid math.
func destinationPoint(lat, lon, targetLat, targetLon, distanceMeters float64) (float64, float64) {
	dLatM := (targetLat - lat) * grid.MetersPerDegreeLat
	cosLat := math.Cos(lat * math.Pi / 180)
	dLonM := (targetLon - lon) * grid.MetersPerDegreeLat * cosLat
	mag := math.Hypot(dLatM, dLonM)

	outLat := lat + (dLatM/mag)*distanceMeters/grid.MetersPerDegreeLat
	outLon := lon + (dLonM/mag)*distanceMeters/(grid.MetersPerDegreeLat*cosLat)
	return outLat, outLon
}

// FireLaser is the "laser" power: claims a LaserLengthMeters-long,
// one-cell-wide line of cells starting at (lat, lon) and heading toward
// (targetLat, targetLon) -- the point the player tapped on the map --
// charging teamID's shared power cooldown. Errors (claiming nothing,
// cooldown untouched) if (targetLat, targetLon) equals (lat, lon), since
// that has no bearing to aim along -- callers should validate this
// themselves before calling (it's a client input error, not a game-state
// one, and doesn't need the lock) -- or if the cooldown hasn't elapsed.
func (s *Store) FireLaser(teamID string, lat, lon, targetLat, targetLon float64, cooldownSeconds int, at time.Time) ([]DrawEvent, error) {
	if lat == targetLat && lon == targetLon {
		return nil, fmt.Errorf("aim point must differ from current position")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAndConsumeCooldownLocked(teamID, "laser", cooldownSeconds, at); err != nil {
		return nil, err
	}

	endLat, endLon := destinationPoint(lat, lon, targetLat, targetLon, LaserLengthMeters)
	path := grid.InterpolatePath(lat, lon, endLat, endLon)

	var draws []DrawEvent
	for _, c := range path {
		if draw, ok := s.claimUnclaimed(c.Row, c.Col, teamID, at); ok {
			draws = append(draws, draw)
		}
	}
	return draws, nil
}

// TeamStatus is one team's locatoon standing: how many cells it currently
// owns, and when/which power ("area" or "laser") it last fired, if ever.
// See AdminStatus.
type TeamStatus struct {
	TeamID                string     `json:"teamId"`
	ClaimedCells          int        `json:"claimedCells"`
	LastPowerAt           *time.Time `json:"lastPowerAt,omitempty"`
	LastPowerKind         string     `json:"lastPowerKind,omitempty"` // "area" | "laser", omitted if never used
	PowerReady            bool       `json:"powerReady"`
	PowerRemainingSeconds int        `json:"powerRemainingSeconds"`
}

// AdminStatus returns a TeamStatus for every team with any locatoon
// activity so far -- claimed at least one cell, or fired a power at least
// once. Teams with neither (e.g. never played, or a fresh board) simply
// don't appear; the admin dashboard fills in the rest of the roster with
// zero/never itself (see team.ts's board view, which already does the
// same for the player-facing standings). Unlike a per-team PowerReady
// call, this is one pass over every claimed cell and every team's
// cooldown clock at once, for the admin map/board panels that need to
// show every team simultaneously rather than just the caller's own.
// cooldownSeconds is the game's currently-configured value (see
// game.Game.PowerCooldownSeconds) -- Store itself has no notion of game
// config, same reasoning as ClaimArea/FireLaser/PowerReady taking it too.
func (s *Store) AdminStatus(cooldownSeconds int, now time.Time) []TeamStatus {
	s.mu.Lock()
	defer s.mu.Unlock()

	counts := make(map[string]int)
	for _, c := range s.cells {
		counts[c.OwnerID]++
	}

	seen := make(map[string]bool, len(counts)+len(s.teams))
	var out []TeamStatus
	add := func(teamID string) {
		if seen[teamID] {
			return
		}
		seen[teamID] = true
		ts := TeamStatus{TeamID: teamID, ClaimedCells: counts[teamID]}
		if t, ok := s.teams[teamID]; ok && !t.lastPower.IsZero() {
			at := t.lastPower
			ts.LastPowerAt = &at
			ts.LastPowerKind = t.lastPowerKind
		}
		ts.PowerReady, ts.PowerRemainingSeconds = s.powerReadyLocked(teamID, cooldownSeconds, now)
		out = append(out, ts)
	}
	for teamID := range counts {
		add(teamID)
	}
	for teamID := range s.teams {
		add(teamID)
	}
	return out
}
