// Package fog implements the "trap the path" game mode: a hider-role
// tracker claims grid cells as it physically moves through them
// (automatically -- see Apply's isHider param), and any non-hider tracker
// that later steps into a cell claimed by a different team springs a trap.
// The grid is unbounded and anchored to nothing -- a cell's
// identity comes directly from its own lat/lon via fixed-size degree
// steps, not from an offset relative to some configured center point, so
// the game works at any location with no setup. Store only ever holds
// cells that were actually claimed (a sparse map), never a pre-filled
// board. The cell math itself lives in internal/grid, shared with
// internal/locatoon's different claiming rules over the same grid.
package fog

import (
	"fmt"
	"sync"
	"time"

	"gps-tracker-server/internal/grid"
)

// CellEntry is one claimed cell. OwnerID is a *team* ID, not a tracker ID
// -- claims are attributed to whichever team the drawing tracker belonged
// to at claim time (see Apply's teamID param), so every cell a team's
// hider(s) draw renders the same color regardless of which of the team's
// trackers actually walked through it.
type CellEntry struct {
	Row     int       `json:"row"`
	Col     int       `json:"col"`
	OwnerID string    `json:"ownerId"`
	At      time.Time `json:"at"`
}

// DrawEvent is returned from Apply when a position report claims a new
// cell. OwnerID is a team ID, same as CellEntry.OwnerID.
type DrawEvent struct {
	Row, Col int
	OwnerID  string
	At       time.Time
}

// TrapEvent is returned from Apply when a position report lands on a cell
// someone else already claimed.
type TrapEvent struct {
	TrackerID string // who got trapped
	OwnerID   string // which team drew the cell (see CellEntry.OwnerID)
	Row, Col  int
	At        time.Time
}

type latLon struct{ lat, lon float64 }

// Store holds every claimed cell, which trackers are currently in drawing
// mode, each tracker's last-seen cell (for edge-triggered Apply), and each
// tracker's last raw lat/lon (so Apply has a start point to interpolate
// a path from). Safe for concurrent use.
type Store struct {
	mu       sync.RWMutex
	cells    map[string]CellEntry
	drawing  map[string]bool
	lastCell map[string]string
	lastPos  map[string]latLon
}

func NewStore() *Store {
	return &Store{
		cells:    make(map[string]CellEntry),
		drawing:  make(map[string]bool),
		lastCell: make(map[string]string),
		lastPos:  make(map[string]latLon),
	}
}

// StartDrawing puts trackerID into drawing mode: its future position
// reports will claim whatever new cells it moves through. Only matters for
// non-hider trackers -- a hider claims cells automatically regardless of
// this flag (see Apply's isHider param). Admin-only now (see router.go);
// kept as a manual override, e.g. for testing or an edge case a role can't
// cover.
func (s *Store) StartDrawing(trackerID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drawing[trackerID] = true
}

// StopDrawing takes trackerID out of drawing mode. Cells it already
// claimed are unaffected. No effect on a hider tracker, which draws
// automatically regardless of this flag.
func (s *Store) StopDrawing(trackerID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.drawing, trackerID)
}

// Cells returns every currently-claimed cell, in no particular order.
func (s *Store) Cells() []CellEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]CellEntry, 0, len(s.cells))
	for _, c := range s.cells {
		out = append(out, c)
	}
	return out
}

// Drawers returns the IDs of every tracker currently in drawing mode, in
// no particular order.
func (s *Store) Drawers() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.drawing))
	for id := range s.drawing {
		out = append(out, id)
	}
	return out
}

// Reset clears every claimed cell and every tracker's last-seen cell, so
// the very next position report from anyone re-evaluates fresh instead of
// being skipped as "no cell change" -- without also clearing lastCell, a
// tracker standing still in a spot that just got wiped wouldn't redraw or
// re-trigger anything until it physically left and came back. Drawing-mode
// flags are left alone: whoever was drawing keeps drawing on the new board.
func (s *Store) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cells = make(map[string]CellEntry)
	s.lastCell = make(map[string]string)
}

// Apply processes one ingested position report, returning every cell it
// newly claimed and every trap it sprung along the way -- ordinarily at
// most one cell (the one the report landed in), but see
// grid.InterpolatePath's doc: when this tracker's previous report is far
// enough away to have plausibly crossed several cells (a dropped
// connection, a slow report interval) rather than jumped implausibly far
// (a GPS glitch, the tracker being carried), every cell the straight line
// between the two crosses is walked in order, so neither a drawn trail nor
// trap detection has a hole in it just because a report in between never
// arrived. All events from one call share `at`, since intermediate cells
// along an interpolated path have no real timestamp of their own to give
// them.
//
// teamID/isHider come from the caller's own game.Store.FindTeamByTracker
// lookup (fog has no knowledge of teams/roles itself -- see
// internal/api/handlers.go's applyFog and internal/mqtt/subscriber.go,
// which both do this lookup right before calling Apply). isHider grants
// two things regardless of the stored per-tracker drawing flag: automatic
// claiming of any unclaimed cell the tracker crosses (players can no
// longer toggle StartDrawing/StopDrawing themselves -- see router.go),
// and full trap immunity, even walking through a cell some other team's
// hider claimed. Everyone else (in practice, seekers) never auto-draws and
// springs a trap on any cell claimed by a different team than teamID.
//
// Edge-triggered overall: cells already accounted for as of the tracker's
// last report (tracked via lastCell, across calls) are skipped, so
// lingering inside a cell doesn't repeat draw/trap events.
func (s *Store) Apply(trackerID, teamID string, isHider bool, lat, lon float64, at time.Time) (draws []DrawEvent, traps []TrapEvent) {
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

	lastKey := s.lastCell[trackerID] // dedupe against the cell already accounted for as of the previous call, not just within this path
	for _, c := range path {
		key := fmt.Sprintf("%d_%d", c.Row, c.Col)
		if key == lastKey {
			continue
		}
		lastKey = key

		existing, claimed := s.cells[key]
		switch {
		case !claimed:
			if !s.drawing[trackerID] && !isHider {
				continue
			}
			s.cells[key] = CellEntry{Row: c.Row, Col: c.Col, OwnerID: teamID, At: at}
			draws = append(draws, DrawEvent{Row: c.Row, Col: c.Col, OwnerID: teamID, At: at})

		case existing.OwnerID == teamID:
			// your own team already claimed it -- passing back through a
			// teammate's trail (not just your own) is safe

		case isHider:
			// hiders are immune to traps regardless of whose cell this is,
			// even another team's -- only non-hiders can be trapped

		default:
			// Someone else's team claimed this cell -- springs a trap.
			// Deliberately doesn't overwrite ownership even if trackerID is
			// drawing: walking through an opponent's claimed cell doesn't
			// repaint it, only unclaimed cells can be newly claimed.
			traps = append(traps, TrapEvent{TrackerID: trackerID, OwnerID: existing.OwnerID, Row: c.Row, Col: c.Col, At: at})
		}
	}
	s.lastCell[trackerID] = lastKey

	return draws, traps
}
