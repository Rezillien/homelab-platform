package api

import (
	"encoding/json"
	"log"
	"net/http"
	"time"

	"gps-tracker-server/internal/game"
	"gps-tracker-server/internal/locatoon"
	"gps-tracker-server/internal/tracker"
)

// --- Locatoon mode: a Splatoon-style free-for-all territory game over the
// fog grid (see internal/locatoon). Every team's tracker(s) auto-claim
// cells as they move -- no seeker/hider split, everyone claims for
// themselves simultaneously (see applyLocatoon in handlers.go) -- plus two
// once-per-cooldown powers a team triggers from its own team page: an
// instant area claim around its current position, and a laser aimed at a
// point tapped on the map. Both share one cooldown per team, admin-
// configured per game (game.Game.PowerCooldownSeconds).

// requireLocatoonTeam is the shared gate for the three team-scoped
// locatoon handlers: confirms locatoon is the active mode, fetches the
// caller's team, and rejects a RoleDisabled one -- sitting out this round
// (see game.RoleDisabled's doc) means no powers either, not just no
// auto-claiming.
func (s *Server) requireLocatoonTeam(w http.ResponseWriter, teamID string) (game.Team, game.Game, bool) {
	g, ok := s.Games.CurrentGame()
	if !ok || g.Mode != game.ModeLocatoon {
		writeError(w, http.StatusServiceUnavailable, "locatoon is not the active game mode")
		return game.Team{}, game.Game{}, false
	}
	team, ok := s.Games.Team(teamID)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown team")
		return game.Team{}, game.Game{}, false
	}
	if team.Role == game.RoleDisabled {
		writeError(w, http.StatusForbidden, "this team is sitting out the current round")
		return game.Team{}, game.Game{}, false
	}
	return team, g, true
}

// locatoonTeamPosition returns the position of the first of team's
// trackers that currently has a known location -- the origin every
// locatoon power fires from. A team typically carries one tracker; if it
// carries more, a power always acts from whichever comes first in
// TrackerIDs order (deterministic, not "most recently seen"), unlike
// hot/cold's nearestOpponentDistance, which doesn't have to pick just one
// since it aggregates over every one of a team's trackers instead.
func (s *Server) locatoonTeamPosition(team game.Team) (tracker.Position, bool) {
	for _, id := range team.TrackerIDs {
		if pos, ok := s.Store.Get(id); ok {
			return pos, true
		}
	}
	return tracker.Position{}, false
}

// broadcastLocatoonDraws fans out and logs every cell a power just
// claimed -- shared by handleLocatoonClaimArea and handleLocatoonLaser.
func (s *Server) broadcastLocatoonDraws(draws []locatoon.DrawEvent) {
	for _, draw := range draws {
		s.Hub.BroadcastLocatoonCellDrawn(draw)
		if s.History != nil {
			if err := s.History.RecordLocatoonCellDrawn(draw); err != nil {
				log.Printf("history: %v", err)
			}
		}
	}
}

// locatoonCellsResponse is the JSON body for handleLocatoonCells.
type locatoonCellsResponse struct {
	Cells []locatoon.CellEntry `json:"cells"`
}

// handleLocatoonCells returns every currently-claimed locatoon cell -- the
// initial-load counterpart to the live "locatoon-cell-drawn" WebSocket
// event, same relationship as handleGridCells is to "cell-drawn". Any
// logged-in participant can read it, same reasoning as handleGridCells:
// the claimed map is meant to be visible to the whole game.
func (s *Server) handleLocatoonCells(w http.ResponseWriter, r *http.Request) {
	json.NewEncoder(w).Encode(locatoonCellsResponse{Cells: s.Locatoon.Cells()})
}

// handleLocatoonReset clears every claimed locatoon cell -- a fresh board,
// e.g. for a new round. Admin-only, same as handleGridReset; power
// cooldowns are untouched (see locatoon.Store.Reset's doc).
func (s *Server) handleLocatoonReset(w http.ResponseWriter, r *http.Request) {
	s.Locatoon.Reset()
	s.Hub.BroadcastLocatoonReset()
	w.WriteHeader(http.StatusAccepted)
}

// locatoonStateResponse is the JSON body for handleLocatoonState.
type locatoonStateResponse struct {
	PowerCooldownSeconds  int  `json:"powerCooldownSeconds"`
	PowerReady            bool `json:"powerReady"`
	PowerRemainingSeconds int  `json:"powerRemainingSeconds"`
}

// handleLocatoonState returns the caller's team's power-cooldown status --
// the initial-load counterpart to what claim-area/laser return live, so a
// page reload restores the right button state. Team-scoped, like every
// other locatoon action endpoint.
func (s *Server) handleLocatoonState(w http.ResponseWriter, r *http.Request) {
	claims, _ := teamFromContext(r)
	_, g, ok := s.requireLocatoonTeam(w, claims.TeamID)
	if !ok {
		return
	}
	ready, remaining := s.Locatoon.PowerReady(claims.TeamID, g.PowerCooldownSeconds, time.Now())
	json.NewEncoder(w).Encode(locatoonStateResponse{
		PowerCooldownSeconds:  g.PowerCooldownSeconds,
		PowerReady:            ready,
		PowerRemainingSeconds: remaining,
	})
}

// locatoonPowerResponse is the JSON body for both power endpoints.
type locatoonPowerResponse struct {
	Claimed               int `json:"claimed"` // how many new cells this power claimed
	PowerRemainingSeconds int `json:"powerRemainingSeconds"`
}

// handleLocatoonClaimArea is the "claim everything nearby" power: an
// instant claim of every unclaimed cell within locatoon.PowerRadiusMeters
// of the team's current tracker position, gated by its shared power
// cooldown.
func (s *Server) handleLocatoonClaimArea(w http.ResponseWriter, r *http.Request) {
	claims, _ := teamFromContext(r)
	team, g, ok := s.requireLocatoonTeam(w, claims.TeamID)
	if !ok {
		return
	}
	pos, ok := s.locatoonTeamPosition(team)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "no tracker reporting yet")
		return
	}
	now := time.Now()
	draws, err := s.Locatoon.ClaimArea(claims.TeamID, pos.Lat, pos.Lon, g.PowerCooldownSeconds, now)
	if err != nil {
		writeError(w, http.StatusTooManyRequests, err.Error())
		return
	}
	s.broadcastLocatoonDraws(draws)
	_, remaining := s.Locatoon.PowerReady(claims.TeamID, g.PowerCooldownSeconds, now)
	json.NewEncoder(w).Encode(locatoonPowerResponse{Claimed: len(draws), PowerRemainingSeconds: remaining})
}

// laserBody is the request body for handleLocatoonLaser: the point the
// player tapped on the map. Only its bearing from the team's current
// position matters, not its distance -- see locatoon.Store.FireLaser's doc.
type laserBody struct {
	TargetLat float64 `json:"targetLat"`
	TargetLon float64 `json:"targetLon"`
}

// handleLocatoonLaser is the "laser" power: claims a
// locatoon.LaserLengthMeters-long line from the team's current tracker
// position toward body.TargetLat/TargetLon, gated by its shared power
// cooldown.
func (s *Server) handleLocatoonLaser(w http.ResponseWriter, r *http.Request) {
	claims, _ := teamFromContext(r)
	team, g, ok := s.requireLocatoonTeam(w, claims.TeamID)
	if !ok {
		return
	}
	var body laserBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	pos, ok := s.locatoonTeamPosition(team)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "no tracker reporting yet")
		return
	}
	if body.TargetLat == pos.Lat && body.TargetLon == pos.Lon {
		writeError(w, http.StatusBadRequest, "aim point must differ from current position")
		return
	}
	now := time.Now()
	draws, err := s.Locatoon.FireLaser(claims.TeamID, pos.Lat, pos.Lon, body.TargetLat, body.TargetLon, g.PowerCooldownSeconds, now)
	if err != nil {
		writeError(w, http.StatusTooManyRequests, err.Error())
		return
	}
	s.broadcastLocatoonDraws(draws)
	_, remaining := s.Locatoon.PowerReady(claims.TeamID, g.PowerCooldownSeconds, now)
	json.NewEncoder(w).Encode(locatoonPowerResponse{Claimed: len(draws), PowerRemainingSeconds: remaining})
}

// handleAdminLocatoonStatus returns every team's locatoon standing --
// claimed cells and when/which power it last used (see
// locatoon.Store.AdminStatus's doc) -- for the admin dashboard's map/board
// panels, which need to see every team at once rather than just their
// own. Admin-only, unlike every other locatoon read above (those are
// team-scoped or "any session"): per-team power activity isn't something
// one team should see about another. Works regardless of the active game
// mode or whether a game is configured at all, same as every other
// locatoon read -- claimed cells and cooldowns aren't reset by a mode
// switch (see locatoon.Store.Reset's doc), so there's nothing to gate on.
func (s *Server) handleAdminLocatoonStatus(w http.ResponseWriter, r *http.Request) {
	g, _ := s.Games.CurrentGame() // g.PowerCooldownSeconds defaults to 0 (always-ready) if there's no game configured yet
	json.NewEncoder(w).Encode(s.Locatoon.AdminStatus(g.PowerCooldownSeconds, time.Now()))
}
