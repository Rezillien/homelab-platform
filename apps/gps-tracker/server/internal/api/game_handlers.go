package api

import (
	"encoding/json"
	"math"
	"net/http"
	"sort"

	"gps-tracker-server/internal/game"
	"gps-tracker-server/internal/tracker"
)

type joinInfoResponse struct {
	GameName string `json:"gameName"`
	TeamName string `json:"teamName"`
	Color    string `json:"color"`
	Role     string `json:"role"`
}

// handleJoinInfo returns public info about a team -- enough for the join
// page to show "Join <team>" before asking for the password -- without
// requiring the password itself, or any session. Never includes
// team.Password, whether or not one is set.
func (s *Server) handleJoinInfo(w http.ResponseWriter, r *http.Request) {
	g, ok := s.Games.CurrentGame()
	if !ok {
		writeError(w, http.StatusNotFound, "no game configured")
		return
	}
	team, ok := s.Games.Team(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "unknown team")
		return
	}
	json.NewEncoder(w).Encode(joinInfoResponse{GameName: g.Name, TeamName: team.Name, Color: team.Color, Role: team.Role})
}

type joinBody struct {
	TeamID   string `json:"teamId"`
	Password string `json:"password"`
}

type joinResponse struct {
	Token    string `json:"token"`
	TeamID   string `json:"teamId"`
	TeamName string `json:"teamName"`
	Color    string `json:"color"`
	Role     string `json:"role"`
	GameName string `json:"gameName"`
	Mode     string `json:"mode"`
}

// handleJoin exchanges a team ID + its shared password for a signed
// session token -- no accounts, no usernames; whoever knows the password
// is a member of that team for the life of the token.
func (s *Server) handleJoin(w http.ResponseWriter, r *http.Request) {
	var body joinBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	g, ok := s.Games.CurrentGame()
	if !ok {
		writeError(w, http.StatusNotFound, "no game configured")
		return
	}
	team, ok := s.Games.ValidateTeamPassword(body.TeamID, body.Password)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid team or password")
		return
	}
	token, err := s.Signer.IssueTeam(g.ID, team.ID, team.Role)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	json.NewEncoder(w).Encode(joinResponse{
		Token: token, TeamID: team.ID, TeamName: team.Name, Color: team.Color, Role: team.Role,
		GameName: g.Name, Mode: g.Mode,
	})
}

type gameStateResponse struct {
	GameName string             `json:"gameName"`
	Mode     string             `json:"mode"`
	Status   string             `json:"status"`
	TeamName string             `json:"teamName"`
	Color    string             `json:"color"`
	Role     string             `json:"role"`
	Trackers []tracker.Position `json:"trackers"`
}

// handleGameState returns a role-scoped snapshot: the caller's own team's
// live tracker positions plus game metadata. Never another team's
// trackers -- the initial-load counterpart to the boundary the WebSocket
// Hub enforces for live updates (see hub.go's visible()).
func (s *Server) handleGameState(w http.ResponseWriter, r *http.Request) {
	claims, _ := teamFromContext(r)
	g, ok := s.Games.CurrentGame()
	if !ok {
		writeError(w, http.StatusNotFound, "no game configured")
		return
	}
	team, ok := s.Games.Team(claims.TeamID)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown team")
		return
	}

	var positions []tracker.Position
	for _, id := range team.TrackerIDs {
		if pos, ok := s.Store.Get(id); ok {
			positions = append(positions, pos)
		}
	}
	sort.Slice(positions, func(i, j int) bool { return positions[i].TrackerID < positions[j].TrackerID })

	json.NewEncoder(w).Encode(gameStateResponse{
		GameName: g.Name, Mode: g.Mode, Status: g.Status,
		TeamName: team.Name, Color: team.Color, Role: team.Role, Trackers: positions,
	})
}

type hotColdResponse struct {
	HasSignal      bool    `json:"hasSignal"`
	DistanceMeters float64 `json:"distanceMeters,omitempty"`
}

// handleHotCold returns the caller's team's distance to its nearest
// opposing-team tracker -- never the opposing tracker's own coordinates,
// only the derived distance, so a seeker's session can't reconstruct a
// hider's actual position from this endpoint (the whole point of hot/cold
// over just showing a map).
func (s *Server) handleHotCold(w http.ResponseWriter, r *http.Request) {
	claims, _ := teamFromContext(r)
	g, ok := s.Games.CurrentGame()
	if !ok || g.Mode != game.ModeHotCold {
		writeError(w, http.StatusServiceUnavailable, "hot/cold is not the active game mode")
		return
	}
	team, ok := s.Games.Team(claims.TeamID)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown team")
		return
	}
	dist, found := s.nearestOpponentDistance(team)
	if !found {
		json.NewEncoder(w).Encode(hotColdResponse{HasSignal: false})
		return
	}
	json.NewEncoder(w).Encode(hotColdResponse{HasSignal: true, DistanceMeters: math.Round(dist)})
}

// nearestOpponentDistance is the minimum distance from any of team's own
// trackers to any tracker belonging to a different team -- shared by
// hot/cold and thermo mode, neither of which ever needs more than this one
// derived number (see handleHotCold's doc for why that matters).
func (s *Server) nearestOpponentDistance(team game.Team) (meters float64, found bool) {
	var mine []tracker.Position
	for _, id := range team.TrackerIDs {
		if pos, ok := s.Store.Get(id); ok {
			mine = append(mine, pos)
		}
	}
	if len(mine) == 0 {
		return 0, false
	}

	best := math.Inf(1)
	for _, other := range s.Store.All() {
		owner, ok := s.Games.FindTeamByTracker(other.TrackerID)
		if !ok || owner.ID == team.ID {
			continue // unassigned, or a teammate -- not an opponent
		}
		for _, m := range mine {
			if d := haversineMeters(m.Lat, m.Lon, other.Lat, other.Lon); d < best {
				best = d
				found = true
			}
		}
	}
	return best, found
}

// --- Thermo mode: escalating-cost intel queries against the nearest
// hider (see internal/thermo). "Range" answers yes/no whether a hider is
// within a distance the team picks; "thermometer" compares the
// nearest-hider distance at two points in time and answers only
// closer/further, never a number. Every completed query -- a range check,
// or a finished thermometer round -- adds to the team's total elapsed
// search time (see elapsedSeconds), same escalating cost either way.
//
// Unlike hot/cold (any other team counts as an opponent), thermo is
// strictly seeker-vs-hider: only a seeker-role team may call these
// endpoints, and its target is the nearest tracker belonging to *any*
// hider-role team, not just "any other team" -- this is what makes mixed
// compositions (3 seekers hunting 1 hider, or 1 seeker hunting 3 hiders)
// work correctly rather than seekers pinging each other.

// nearestHiderDistance is nearestOpponentDistance narrowed to hider-role
// opponents only.
func (s *Server) nearestHiderDistance(team game.Team) (meters float64, found bool) {
	var mine []tracker.Position
	for _, id := range team.TrackerIDs {
		if pos, ok := s.Store.Get(id); ok {
			mine = append(mine, pos)
		}
	}
	if len(mine) == 0 {
		return 0, false
	}

	best := math.Inf(1)
	for _, other := range s.Store.All() {
		owner, ok := s.Games.FindTeamByTracker(other.TrackerID)
		if !ok || owner.Role != game.RoleHider {
			continue // unassigned, not a hider, or (implicitly) this same team, which can't be both seeker and hider
		}
		for _, m := range mine {
			if d := haversineMeters(m.Lat, m.Lon, other.Lat, other.Lon); d < best {
				best = d
				found = true
			}
		}
	}
	return best, found
}

// requireSeeker is the shared gate for all four thermo handlers: fetches
// the caller's team and rejects anything but a seeker. Every handler needs
// team.TrackerIDs anyway (for nearestHiderDistance), so this returns it
// rather than making each handler look it up twice.
func (s *Server) requireSeeker(w http.ResponseWriter, teamID string) (game.Team, bool) {
	team, ok := s.Games.Team(teamID)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown team")
		return game.Team{}, false
	}
	if team.Role != game.RoleSeeker {
		writeError(w, http.StatusForbidden, "only seekers can use range/thermometer queries")
		return game.Team{}, false
	}
	return team, true
}

// elapsedSeconds is teamID's thermo clock -- real time since that team's
// first thermometer/radar query (0 if it hasn't made one yet) plus its
// accumulated query penalty -- the number thermo mode displays as "how
// long it's taken so far". One authoritative value per team (see
// thermo.Store.ElapsedSeconds), not a per-device clock, so every member's
// device reads the same number.
func (s *Server) elapsedSeconds(teamID string) int {
	return s.Thermo.ElapsedSeconds(teamID)
}

type thermoStateResponse struct {
	ElapsedSeconds int  `json:"elapsedSeconds"`
	ThermoActive   bool `json:"thermoActive"`
}

// handleThermoState returns the caller's team's current elapsed search
// time and whether it has an in-progress thermometer round -- the
// initial-load counterpart to what checkRange/start/stop return live, so
// a page reload restores the right clock and button state. Seeker-only,
// like every other thermo endpoint -- a hider's /team page never calls
// this (see team.ts's mountThermo), but a hider directly hitting the
// route (or a role change mid-game) gets the same 403 either way.
func (s *Server) handleThermoState(w http.ResponseWriter, r *http.Request) {
	claims, _ := teamFromContext(r)
	g, ok := s.Games.CurrentGame()
	if !ok || g.Mode != game.ModeThermo {
		writeError(w, http.StatusServiceUnavailable, "thermo is not the active game mode")
		return
	}
	if _, ok := s.requireSeeker(w, claims.TeamID); !ok {
		return
	}
	json.NewEncoder(w).Encode(thermoStateResponse{
		ElapsedSeconds: s.elapsedSeconds(claims.TeamID),
		ThermoActive:   s.Thermo.ThermoActive(claims.TeamID),
	})
}

type rangeBody struct {
	RangeMeters float64 `json:"rangeMeters"`
}

type rangeResponse struct {
	InRange        bool `json:"inRange"`
	ElapsedSeconds int  `json:"elapsedSeconds"`
}

// handleThermoRange answers whether the nearest hider is within
// body.RangeMeters, then charges the query's penalty immediately -- unlike
// the thermometer, a range check is a single request/response with
// nothing to start beforehand. Seeker-only (see requireSeeker).
func (s *Server) handleThermoRange(w http.ResponseWriter, r *http.Request) {
	claims, _ := teamFromContext(r)
	g, ok := s.Games.CurrentGame()
	if !ok || g.Mode != game.ModeThermo {
		writeError(w, http.StatusServiceUnavailable, "thermo is not the active game mode")
		return
	}
	var body rangeBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if body.RangeMeters <= 0 {
		writeError(w, http.StatusBadRequest, "rangeMeters must be positive")
		return
	}
	team, ok := s.requireSeeker(w, claims.TeamID)
	if !ok {
		return
	}
	dist, found := s.nearestHiderDistance(team)
	inRange := found && dist <= body.RangeMeters
	s.Thermo.RecordQuery(claims.TeamID)
	json.NewEncoder(w).Encode(rangeResponse{InRange: inRange, ElapsedSeconds: s.elapsedSeconds(claims.TeamID)})
}

type elapsedOnlyResponse struct {
	ElapsedSeconds int `json:"elapsedSeconds"`
}

// handleThermoStart records the team's current nearest-hider distance as
// its thermometer baseline. Free -- see internal/thermo's doc for why
// only Stop is charged. Seeker-only (see requireSeeker).
func (s *Server) handleThermoStart(w http.ResponseWriter, r *http.Request) {
	claims, _ := teamFromContext(r)
	g, ok := s.Games.CurrentGame()
	if !ok || g.Mode != game.ModeThermo {
		writeError(w, http.StatusServiceUnavailable, "thermo is not the active game mode")
		return
	}
	team, ok := s.requireSeeker(w, claims.TeamID)
	if !ok {
		return
	}
	dist, found := s.nearestHiderDistance(team)
	if !found {
		writeError(w, http.StatusServiceUnavailable, "no hider tracker reporting yet")
		return
	}
	s.Thermo.StartThermo(claims.TeamID, dist)
	json.NewEncoder(w).Encode(elapsedOnlyResponse{ElapsedSeconds: s.elapsedSeconds(claims.TeamID)})
}

type thermoStopResponse struct {
	Closer         bool `json:"closer"`
	ElapsedSeconds int  `json:"elapsedSeconds"`
}

// handleThermoStop compares the team's current nearest-hider distance to
// the baseline handleThermoStart recorded, charges the query's penalty,
// and reports only closer/further -- never a distance, same "derived
// signal, not a number" reasoning as hot/cold. Seeker-only (see
// requireSeeker).
func (s *Server) handleThermoStop(w http.ResponseWriter, r *http.Request) {
	claims, _ := teamFromContext(r)
	g, ok := s.Games.CurrentGame()
	if !ok || g.Mode != game.ModeThermo {
		writeError(w, http.StatusServiceUnavailable, "thermo is not the active game mode")
		return
	}
	team, ok := s.requireSeeker(w, claims.TeamID)
	if !ok {
		return
	}
	dist, found := s.nearestHiderDistance(team)
	if !found {
		writeError(w, http.StatusServiceUnavailable, "no hider tracker reporting yet")
		return
	}
	closer, err := s.Thermo.StopThermo(claims.TeamID, dist)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	json.NewEncoder(w).Encode(thermoStopResponse{Closer: closer, ElapsedSeconds: s.elapsedSeconds(claims.TeamID)})
}

// haversineMeters is the great-circle distance between two lat/lon points.
// Unlike internal/fog's planar approximation (accurate only at
// tens-to-hundreds of meters, matching that package's cell-sized use
// case), hot/cold distances can span kilometers, where the flat-plane
// shortcut stops being accurate.
func haversineMeters(lat0, lon0, lat1, lon1 float64) float64 {
	const earthRadiusM = 6_371_000.0
	toRad := func(d float64) float64 { return d * math.Pi / 180 }
	dLat := toRad(lat1 - lat0)
	dLon := toRad(lon1 - lon0)
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(toRad(lat0))*math.Cos(toRad(lat1))*math.Sin(dLon/2)*math.Sin(dLon/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return earthRadiusM * c
}
