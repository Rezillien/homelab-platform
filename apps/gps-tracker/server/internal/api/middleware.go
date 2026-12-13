package api

import (
	"context"
	"net/http"
	"strings"

	"gps-tracker-server/internal/game"
)

type ctxKey int

const teamClaimsKey ctxKey = iota

// bearerToken extracts a session token from the Authorization header,
// falling back to a ?token= query param -- browser JS can't set custom
// headers on a WebSocket upgrade request, so /ws relies on the query
// param instead.
func bearerToken(r *http.Request) string {
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimPrefix(auth, "Bearer ")
	}
	return r.URL.Query().Get("token")
}

// requireAdmin wraps next so it only runs for requests carrying a valid
// admin session token.
func requireAdmin(signer *game.Signer, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := signer.VerifyAdmin(bearerToken(r)); err != nil {
			writeError(w, http.StatusUnauthorized, "admin session required")
			return
		}
		next(w, r)
	}
}

// requireTeamSession wraps next so it only runs for requests carrying a
// valid team session token, stashing the claims on the request context for
// handlers to read via teamFromContext.
func requireTeamSession(signer *game.Signer, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, err := signer.VerifyTeam(bearerToken(r))
		if err != nil {
			writeError(w, http.StatusUnauthorized, "team session required")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), teamClaimsKey, claims)))
	}
}

// requireAnySession wraps next so it only runs for an admin or a team
// session -- for endpoints any logged-in participant may read (e.g. the
// fog grid), as opposed to admin-only or team-only ones.
func requireAnySession(signer *game.Signer, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if signer.VerifyAdmin(token) == nil {
			next(w, r)
			return
		}
		if claims, err := signer.VerifyTeam(token); err == nil {
			next(w, r.WithContext(context.WithValue(r.Context(), teamClaimsKey, claims)))
			return
		}
		writeError(w, http.StatusUnauthorized, "session required")
	}
}

// requireTrackerAccess wraps next so it only runs for an admin session, or
// a team session whose team owns the tracker named by the request's {id}
// path value -- e.g. so a seeker's session can't toggle a hider's fog
// drawing mode or trigger its buzzer.
func requireTrackerAccess(signer *game.Signer, games *game.Store, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if signer.VerifyAdmin(token) == nil {
			next(w, r)
			return
		}
		claims, err := signer.VerifyTeam(token)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "admin or team session required")
			return
		}
		trackerID := r.PathValue("id")
		owner, ok := games.FindTeamByTracker(trackerID)
		if !ok || owner.ID != claims.TeamID {
			writeError(w, http.StatusForbidden, "tracker does not belong to your team")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), teamClaimsKey, claims)))
	}
}

func teamFromContext(r *http.Request) (game.TeamClaims, bool) {
	c, ok := r.Context().Value(teamClaimsKey).(game.TeamClaims)
	return c, ok
}
