package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"gps-tracker-server/internal/game"
	"gps-tracker-server/internal/history"
)

type adminLoginBody struct {
	Password string `json:"password"`
}

// handleAdminLogin exchanges s.AdminPassword for a signed admin session
// token -- the same shape as a team's join password/token exchange
// (handleJoin), just for the operator role instead of a team.
func (s *Server) handleAdminLogin(w http.ResponseWriter, r *http.Request) {
	var body adminLoginBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if subtle.ConstantTimeCompare([]byte(body.Password), []byte(s.AdminPassword)) != 1 {
		writeError(w, http.StatusUnauthorized, "invalid password")
		return
	}
	token, err := s.Signer.IssueAdmin()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	json.NewEncoder(w).Encode(map[string]string{"token": token})
}

type createGameBody struct {
	Name string `json:"name"`
	Mode string `json:"mode"`
	// PowerCooldownSeconds only matters for locatoon mode (see
	// internal/locatoon) -- omit it (or pass 0) for every other mode, or
	// to accept game.DefaultPowerCooldownSeconds.
	PowerCooldownSeconds int `json:"powerCooldownSeconds,omitempty"`
}

// handleAdminCreateGame starts a brand new game (replacing whatever
// existed before, if anything) in "setup" status with no teams yet.
func (s *Server) handleAdminCreateGame(w http.ResponseWriter, r *http.Request) {
	var body createGameBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	g, err := s.Games.CreateGame(body.Name, body.Mode, body.PowerCooldownSeconds)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	json.NewEncoder(w).Encode(g)
}

func (s *Server) handleAdminGame(w http.ResponseWriter, r *http.Request) {
	g, ok := s.Games.CurrentGame()
	if !ok {
		writeError(w, http.StatusNotFound, "no game configured")
		return
	}
	json.NewEncoder(w).Encode(g)
}

func (s *Server) handleAdminStartGame(w http.ResponseWriter, r *http.Request) {
	if err := s.Games.Start(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleAdminEndGame(w http.ResponseWriter, r *http.Request) {
	if err := s.Games.End(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// handleAdminRestartGame puts the current game back into "setup" (clearing
// its start/end timestamps) without touching its teams -- for rerunning the
// same session. Use POST /api/v1/admin/games to wipe teams and start over
// instead.
func (s *Server) handleAdminRestartGame(w http.ResponseWriter, r *http.Request) {
	if err := s.Games.Restart(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// handleAdminUpdateGame renames the current game and/or switches its mode
// in place, leaving its teams untouched.
func (s *Server) handleAdminUpdateGame(w http.ResponseWriter, r *http.Request) {
	var body createGameBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	g, err := s.Games.UpdateGame(body.Name, body.Mode, body.PowerCooldownSeconds)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	json.NewEncoder(w).Encode(g)
}

type teamBody struct {
	Role string `json:"role"`
}

// handleAdminUpdateTeam sets a preset team's role -- the only thing about a
// team an operator can edit now that the roster is fixed (see
// game.presetTeams): name/color are assigned at build time, and there's no
// per-team password to set (see game.Team.Password's doc).
func (s *Server) handleAdminUpdateTeam(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body teamBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if body.Role != "" && !game.ValidRole(body.Role) {
		writeError(w, http.StatusBadRequest, "invalid role: "+body.Role)
		return
	}
	team, err := s.Games.UpdateTeam(id, func(t *game.Team) {
		if body.Role != "" {
			t.Role = body.Role
		}
	})
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	json.NewEncoder(w).Encode(team)
}

// rosterStatus maps a roster change's error to a status: a missing ID is
// the request's fault, an unknown team or no game is "not found", and
// anything else (a failed save) is the server's.
func rosterStatus(err error) int {
	switch {
	case errors.Is(err, game.ErrEmptyID):
		return http.StatusBadRequest
	case errors.Is(err, game.ErrUnknownTeam), errors.Is(err, game.ErrNoGame):
		return http.StatusNotFound
	default:
		return http.StatusInternalServerError
	}
}

type assignTrackerBody struct {
	TrackerID string `json:"trackerId"`
}

func (s *Server) handleAdminAssignTracker(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body assignTrackerBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	team, err := s.Games.AssignTracker(id, strings.TrimSpace(body.TrackerID))
	if err != nil {
		writeError(w, rosterStatus(err), err.Error())
		return
	}
	json.NewEncoder(w).Encode(team)
}

func (s *Server) handleAdminUnassignTracker(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	trackerID := r.PathValue("trackerId")
	team, err := s.Games.UnassignTracker(id, trackerID)
	if err != nil {
		writeError(w, rosterStatus(err), err.Error())
		return
	}
	json.NewEncoder(w).Encode(team)
}

// resetTrackersResponse is the JSON body for handleAdminResetTrackers.
type resetTrackersResponse struct {
	Removed int `json:"removed"`
}

// handleAdminResetTrackers forgets every tracker's last-known position --
// e.g. to clear the fake trackers a preflight run leaves behind (see
// cmd/preflight) before a real session starts, without waiting out
// PIN_TTL or restarting the process. Broadcasts "removed" and logs an
// offline transition for each, same as natural expiry (see expireLoop in
// cmd/server/main.go) -- team/game config (who's assigned to what) is
// untouched, only live position state.
func (s *Server) handleAdminResetTrackers(w http.ResponseWriter, r *http.Request) {
	ids := s.Store.Reset()
	for _, id := range ids {
		s.Hub.BroadcastRemoved(id)
		if s.History != nil {
			if err := s.History.RecordStatus(id, history.EventOffline, time.Now()); err != nil {
				log.Printf("history: %v", err)
			}
		}
	}
	json.NewEncoder(w).Encode(resetTrackersResponse{Removed: len(ids)})
}

// autoAssignResponse is the JSON body for handleAdminAutoAssign.
type autoAssignResponse struct {
	Assigned int `json:"assigned"`
}

// handleAdminAutoAssign bulk-applies every remembered device-reported team
// hint (see game.Store.AutoAssignIfUnassigned's doc) to any tracker that
// hasn't been placed on a team yet -- the on-demand counterpart to the
// automatic per-report version, for trackers that already reported (and
// so had their hint remembered) before the operator got around to
// assigning them by hand.
func (s *Server) handleAdminAutoAssign(w http.ResponseWriter, r *http.Request) {
	json.NewEncoder(w).Encode(autoAssignResponse{Assigned: s.Games.AutoAssignAll()})
}
