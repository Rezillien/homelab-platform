package api

import (
	"net/http"
)

// NewRouter builds the HTTP mux. If ingestToken is non-empty, the ingest
// endpoint requires "Authorization: Bearer <ingestToken>" — trackers posting
// over the open internet should set this.
func NewRouter(s *Server, ingestToken string) http.Handler {
	mux := http.NewServeMux()

	ingest := http.HandlerFunc(s.handleIngest)
	if ingestToken != "" {
		ingest = requireToken(ingestToken, ingest)
	}
	mux.Handle("POST /api/v1/trackers/{id}/location", withJSON(ingest))

	// Admin-only: raw, unscoped tracker state -- the same information a
	// team session must never get for another team's trackers (see
	// hub.go's visible()), so these can't be left open once teams exist.
	mux.Handle("GET /api/v1/trackers", withJSON(requireAdmin(s.Signer, s.handleList)))
	mux.Handle("GET /api/v1/trackers/{id}", withJSON(requireAdmin(s.Signer, s.handleGet)))
	mux.Handle("GET /api/v1/trackers/{id}/history", withJSON(requireAdmin(s.Signer, s.handleHistory)))
	mux.Handle("GET /api/v1/trackers/{id}/status-events", withJSON(requireAdmin(s.Signer, s.handleStatusEvents)))
	mux.Handle("GET /api/v1/trackers/{id}/shots", withJSON(requireAdmin(s.Signer, s.handleShots)))

	// Bulk tracker housekeeping for the admin dashboard: clearing fake
	// trackers a preflight run leaves behind, and catching up team
	// assignment for any tracker that already reported its device-side
	// team hint before an operator got to assigning it by hand.
	mux.Handle("POST /api/v1/admin/trackers/reset", withJSON(requireAdmin(s.Signer, s.handleAdminResetTrackers)))
	mux.Handle("POST /api/v1/admin/trackers/auto-assign", withJSON(requireAdmin(s.Signer, s.handleAdminAutoAssign)))

	// Action endpoints: admin, or the team that owns the tracker in the URL.
	mux.Handle("POST /api/v1/trackers/{id}/trigger-shot", withJSON(requireTrackerAccess(s.Signer, s.Games, s.handleTriggerShot)))
	mux.Handle("POST /api/v1/trackers/{id}/trigger-buzz", withJSON(requireTrackerAccess(s.Signer, s.Games, s.handleTriggerBuzz)))

	// Admin-only, unlike trigger-shot/trigger-buzz above: drawing mode is
	// now role-driven (hiders draw automatically, seekers never do -- see
	// fog.Store.Apply's isHider param), so players no longer get to toggle
	// it themselves. Left as an admin override for edge cases/testing.
	mux.Handle("POST /api/v1/trackers/{id}/draw/start", withJSON(requireAdmin(s.Signer, s.handleDrawStart)))
	mux.Handle("POST /api/v1/trackers/{id}/draw/stop", withJSON(requireAdmin(s.Signer, s.handleDrawStop)))

	// Any logged-in participant can read the fog grid (it's meant to be
	// visible to the whole game); only admin can reset it.
	mux.Handle("GET /api/v1/grid/cells", withJSON(requireAnySession(s.Signer, s.handleGridCells)))
	mux.Handle("POST /api/v1/grid/reset", withJSON(requireAdmin(s.Signer, s.handleGridReset)))

	// Same visibility split as the fog grid above, for locatoon mode's
	// claimed territory.
	mux.Handle("GET /api/v1/locatoon/cells", withJSON(requireAnySession(s.Signer, s.handleLocatoonCells)))
	mux.Handle("POST /api/v1/locatoon/reset", withJSON(requireAdmin(s.Signer, s.handleLocatoonReset)))

	// Admin-only: every team's claimed-cell count and power activity at
	// once, for the admin dashboard's map/board panels.
	mux.Handle("GET /api/v1/admin/locatoon/status", withJSON(requireAdmin(s.Signer, s.handleAdminLocatoonStatus)))

	// Admin: game/team setup.
	mux.Handle("POST /api/v1/admin/login", withJSON(http.HandlerFunc(s.handleAdminLogin)))
	mux.Handle("POST /api/v1/admin/games", withJSON(requireAdmin(s.Signer, s.handleAdminCreateGame)))
	mux.Handle("GET /api/v1/admin/games/current", withJSON(requireAdmin(s.Signer, s.handleAdminGame)))
	mux.Handle("PUT /api/v1/admin/games/current", withJSON(requireAdmin(s.Signer, s.handleAdminUpdateGame)))
	mux.Handle("POST /api/v1/admin/games/current/start", withJSON(requireAdmin(s.Signer, s.handleAdminStartGame)))
	mux.Handle("POST /api/v1/admin/games/current/end", withJSON(requireAdmin(s.Signer, s.handleAdminEndGame)))
	mux.Handle("POST /api/v1/admin/games/current/restart", withJSON(requireAdmin(s.Signer, s.handleAdminRestartGame)))
	mux.Handle("PUT /api/v1/admin/games/current/teams/{id}", withJSON(requireAdmin(s.Signer, s.handleAdminUpdateTeam)))
	mux.Handle("POST /api/v1/admin/games/current/teams/{id}/trackers", withJSON(requireAdmin(s.Signer, s.handleAdminAssignTracker)))
	mux.Handle("DELETE /api/v1/admin/games/current/teams/{id}/trackers/{trackerId}", withJSON(requireAdmin(s.Signer, s.handleAdminUnassignTracker)))

	// Public join flow (password itself is the gate, not a session) +
	// team-scoped gameplay reads.
	mux.Handle("GET /api/v1/game/join/{id}", withJSON(http.HandlerFunc(s.handleJoinInfo)))
	mux.Handle("POST /api/v1/game/join", withJSON(http.HandlerFunc(s.handleJoin)))
	mux.Handle("GET /api/v1/game/state", withJSON(requireTeamSession(s.Signer, s.handleGameState)))
	mux.Handle("GET /api/v1/game/hotcold", withJSON(requireTeamSession(s.Signer, s.handleHotCold)))
	mux.Handle("GET /api/v1/game/thermo/state", withJSON(requireTeamSession(s.Signer, s.handleThermoState)))
	mux.Handle("POST /api/v1/game/thermo/range", withJSON(requireTeamSession(s.Signer, s.handleThermoRange)))
	mux.Handle("POST /api/v1/game/thermo/start", withJSON(requireTeamSession(s.Signer, s.handleThermoStart)))
	mux.Handle("POST /api/v1/game/thermo/stop", withJSON(requireTeamSession(s.Signer, s.handleThermoStop)))
	mux.Handle("GET /api/v1/game/locatoon/state", withJSON(requireTeamSession(s.Signer, s.handleLocatoonState)))
	mux.Handle("POST /api/v1/game/locatoon/claim-area", withJSON(requireTeamSession(s.Signer, s.handleLocatoonClaimArea)))
	mux.Handle("POST /api/v1/game/locatoon/laser", withJSON(requireTeamSession(s.Signer, s.handleLocatoonLaser)))

	mux.HandleFunc("GET /ws", s.Hub.ServeWS)

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})

	return mux
}

func withJSON(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		next(w, r)
	}
}

func requireToken(token string, next http.HandlerFunc) http.HandlerFunc {
	want := "Bearer " + token
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != want {
			writeError(w, http.StatusUnauthorized, "missing or invalid bearer token")
			return
		}
		next(w, r)
	}
}
