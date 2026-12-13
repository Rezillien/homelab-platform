// Package thermo implements the "range/thermometer" game mode: like
// hot/cold (internal/api's handleHotCold), it never reveals an opponent's
// actual position -- only derived signals. "Range" answers yes/no whether
// the nearest opponent is within a distance the team picks. "Thermometer"
// records the nearest-opponent distance when started, then compares it to
// the distance when stopped, answering only "closer" or "further" (see
// StopThermo). Every completed query -- a range check, or a finished
// thermometer round -- costs the team search time: 30s for the first,
// 60s for the second, 90s for the third, and so on (see ElapsedSeconds).
// A team's clock itself doesn't start ticking until its first query --
// see markStarted.
package thermo

import (
	"fmt"
	"sync"
	"time"
)

// PenaltyStepSeconds is how much more each successive query costs than
// the last.
const PenaltyStepSeconds = 30

// teamState is one team's live query history: how many it's used so far
// (drives the escalating penalty, see penaltyForQueries), if a
// thermometer round is in progress, the distance recorded when it
// started, and when the team's clock began (see markStarted).
type teamState struct {
	queries      int
	thermoActive bool
	startDist    float64
	startedAt    time.Time // zero until the team's first query; see markStarted
}

// markStarted records now as teamID's clock start, if it hasn't already --
// a team's timer begins at its first thermometer/radar use, not when the
// game does. Callers must hold s.mu.
func (t *teamState) markStarted() {
	if t.startedAt.IsZero() {
		t.startedAt = time.Now()
	}
}

// Store holds every team's query count and in-progress thermometer round.
// Pure in-memory, like fog.Store -- this is live gameplay state derived
// from actions taken during a session, not operator-authored config, so
// it doesn't need to survive a restart. Safe for concurrent use.
type Store struct {
	mu    sync.Mutex
	teams map[string]*teamState
}

func NewStore() *Store {
	return &Store{teams: make(map[string]*teamState)}
}

// team returns teamID's state, creating a zeroed one on first use --
// callers must hold s.mu.
func (s *Store) team(teamID string) *teamState {
	t, ok := s.teams[teamID]
	if !ok {
		t = &teamState{}
		s.teams[teamID] = t
	}
	return t
}

// penaltyForQueries is the total accumulated cost of n completed queries:
// 30 + 60 + ... + 30n = 30 * n(n+1)/2.
func penaltyForQueries(n int) int {
	return PenaltyStepSeconds * n * (n + 1) / 2
}

// ElapsedSeconds returns teamID's clock: real time since its first query
// (0 if it hasn't made one yet -- see markStarted) plus its accumulated
// penalty. Each team's clock is global to that team (one server-side
// value all of its members' devices read, not something any one device
// counts on its own) and starts at that team's own first
// thermometer/radar use, not when the game starts.
func (s *Store) ElapsedSeconds(teamID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.team(teamID)
	base := 0
	if !t.startedAt.IsZero() {
		base = int(time.Since(t.startedAt).Seconds())
	}
	return base + penaltyForQueries(t.queries)
}

// RecordQuery charges teamID for one more completed query (a range check;
// a thermometer round is charged by StopThermo instead, since Start alone
// doesn't reveal anything).
func (s *Store) RecordQuery(teamID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.team(teamID)
	t.markStarted()
	t.queries++
}

// StartThermo records distanceMeters as teamID's thermometer baseline.
// Free -- only Stop reveals an answer and gets charged. Overwrites any
// previous unfinished round for the same team.
func (s *Store) StartThermo(teamID string, distanceMeters float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.team(teamID)
	t.markStarted()
	t.thermoActive = true
	t.startDist = distanceMeters
}

// StopThermo compares distanceMeters to teamID's recorded baseline,
// charges the escalating penalty, and reports whether the team is now
// closer to the nearest opponent than when it started. Errors if
// StartThermo was never called (or was already consumed by an earlier
// StopThermo).
func (s *Store) StopThermo(teamID string, distanceMeters float64) (closer bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.team(teamID)
	if !t.thermoActive {
		return false, fmt.Errorf("no thermometer round in progress")
	}
	t.thermoActive = false
	t.queries++
	return distanceMeters < t.startDist, nil
}

// ThermoActive reports whether teamID has an unfinished thermometer round
// -- so a page reload can restore the right button state ("Stop
// thermometer") instead of always starting from "Start thermometer".
func (s *Store) ThermoActive(teamID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.team(teamID).thermoActive
}
