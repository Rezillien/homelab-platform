package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"time"

	"gps-tracker-server/internal/fog"
	"gps-tracker-server/internal/game"
	"gps-tracker-server/internal/history"
	"gps-tracker-server/internal/locatoon"
	"gps-tracker-server/internal/thermo"
	"gps-tracker-server/internal/tracker"
)

// TriggerShotFunc asks trackerID to fire its own shot right now, over LoRa
// -- for on-demand range testing from the game client. Defined here rather
// than depending on internal/mqtt/paho directly, so this package doesn't
// need to know how the command is actually delivered; main.go wires the
// real implementation (a closure over an MQTT publish) when MQTT is
// configured.
type TriggerShotFunc func(trackerID string) error

// TriggerBuzzFunc asks trackerID to sound its onboard buzzer right now --
// unrelated to gameplay, just a physical "ping this device" for locating a
// tracker or getting its holder's attention. Same indirection reasoning as
// TriggerShotFunc above.
type TriggerBuzzFunc func(trackerID string) error

// Server wires the tracker store and hub to HTTP handlers.
type Server struct {
	Store       *tracker.Store
	Hub         *Hub
	History     *history.DB
	TriggerShot TriggerShotFunc // nil if no command channel is configured (MQTT disabled)
	TriggerBuzz TriggerBuzzFunc // nil if no command channel is configured (MQTT disabled)

	// Fog holds fog-of-war "trap the path" game state. Unlike
	// TriggerShot/TriggerBuzz, this is never nil: drawing mode is pure
	// server-side state applied to a tracker's ordinary position reports
	// (see applyFog), it doesn't need MQTT or any other channel to reach
	// the physical device.
	Fog *fog.Store

	// Thermo holds "range/thermometer" mode's per-team query counts and
	// in-progress thermometer rounds -- see internal/thermo and
	// game_handlers.go's handleThermoRange/Start/Stop. Never nil, same
	// reasoning as Fog above: it's pure server-side state, no MQTT needed.
	Thermo *thermo.Store

	// Locatoon holds the free-for-all territory game's claimed cells and
	// per-team power cooldowns -- see internal/locatoon and
	// locatoon_handlers.go. Never nil, same reasoning as Fog above.
	Locatoon *locatoon.Store

	// Games holds the current game/teams config, and Signer issues and
	// verifies the session tokens that gate admin and team-scoped
	// endpoints -- see internal/game and middleware.go.
	Games  *game.Store
	Signer *game.Signer
	// AdminPassword gates POST /api/v1/admin/login (exchanged for an admin
	// session token from Signer; not itself a bearer token).
	AdminPassword string
}

func NewServer(store *tracker.Store, hub *Hub, hist *history.DB, fogStore *fog.Store, thermoStore *thermo.Store, locatoonStore *locatoon.Store, games *game.Store, signer *game.Signer) *Server {
	return &Server{Store: store, Hub: hub, History: hist, Fog: fogStore, Thermo: thermoStore, Locatoon: locatoonStore, Games: games, Signer: signer}
}

func (s *Server) handleIngest(w http.ResponseWriter, r *http.Request) {
	// One byte over the cap is enough to know the body is too large; it is
	// rejected, not truncated into a prefix that might parse.
	data, err := io.ReadAll(io.LimitReader(r.Body, MaxReportBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	report, err := DecodeReport(data)
	if errors.Is(err, ErrReportTooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	pos, err := s.Ingest(r.PathValue("id"), report, history.SourceHTTP)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(pos)
}

// applyFog runs pos through the fog-of-war "trap the path" game (see
// internal/fog): resolves pos's tracker to its team and role first (a
// hider auto-claims, everyone else can be trapped -- see fog.Store.Apply's
// isHider param), then claims whatever new cells it crossed (ordinarily
// just the one cell pos itself landed in, but possibly several if it's
// catching up on a gap since its last report -- see fog.Store.Apply's
// doc), or springs a trap for each already-claimed cell it crossed.
// Broadcasts and logs each, same "record errors don't fail the request"
// reasoning as record() above. Both transports reach it through Ingest.
func (s *Server) applyFog(pos tracker.Position) {
	var teamID string
	var isHider bool
	if team, ok := s.Games.FindTeamByTracker(pos.TrackerID); ok {
		teamID = team.ID
		isHider = team.Role == game.RoleHider
	}
	draws, traps := s.Fog.Apply(pos.TrackerID, teamID, isHider, pos.Lat, pos.Lon, pos.Timestamp)
	for _, draw := range draws {
		s.Hub.BroadcastCellDrawn(draw)
		if s.History != nil {
			if err := s.History.RecordCellDrawn(draw); err != nil {
				log.Printf("history: %v", err)
			}
		}
	}
	for _, trap := range traps {
		s.Store.SetTrap(trap.TrackerID, tracker.TrapInfo{OwnerID: trap.OwnerID, Row: trap.Row, Col: trap.Col, At: trap.At})
		s.Hub.BroadcastTrapped(trap)
		if s.History != nil {
			if err := s.History.RecordTrap(trap); err != nil {
				log.Printf("history: %v", err)
			}
		}
	}
}

// applyLocatoon runs pos through the locatoon free-for-all territory game
// (see internal/locatoon), same "always runs, regardless of the active
// game mode" reasoning as applyFog above -- resolves pos's tracker to its
// team first, and skips claiming entirely for a RoleDisabled team (sitting
// out this round, same reuse of the role as fog's -- see
// game.RoleDisabled's doc), then claims whatever new cells it crossed.
func (s *Server) applyLocatoon(pos tracker.Position) {
	team, ok := s.Games.FindTeamByTracker(pos.TrackerID)
	if !ok || team.Role == game.RoleDisabled {
		return
	}
	draws := s.Locatoon.Apply(pos.TrackerID, team.ID, pos.Lat, pos.Lon, pos.Timestamp)
	for _, draw := range draws {
		s.Hub.BroadcastLocatoonCellDrawn(draw)
		if s.History != nil {
			if err := s.History.RecordLocatoonCellDrawn(draw); err != nil {
				log.Printf("history: %v", err)
			}
		}
	}
}

// record persists an ingested position and, if it marks the start of a new
// online streak, the transition itself. Logging errors don't fail the
// request — history is for later analysis, not the ingest path's
// correctness.
func (s *Server) record(pos tracker.Position, source history.Source, wentOnline bool) {
	if s.History == nil {
		return
	}
	if err := s.History.RecordPosition(pos, source); err != nil {
		log.Printf("history: %v", err)
	}
	if wentOnline {
		if err := s.History.RecordStatus(pos.TrackerID, history.EventOnline, time.Now()); err != nil {
			log.Printf("history: %v", err)
		}
	}
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	all := s.Store.All()
	sort.Slice(all, func(i, j int) bool { return all[i].TrackerID < all[j].TrackerID })
	json.NewEncoder(w).Encode(all)
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	pos, ok := s.Store.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown tracker: "+id)
		return
	}
	json.NewEncoder(w).Encode(pos)
}

// handleHistory returns logged position reports for a tracker, oldest
// first — the raw data for stability analysis: gaps between received_at
// timestamps reveal dropouts, and comparing reported vs received_at reveals
// clock drift or delivery lag.
func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	if s.History == nil {
		writeError(w, http.StatusServiceUnavailable, "history is not enabled")
		return
	}
	id := r.PathValue("id")

	since, err := parseSince(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	limit := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		limit, err = strconv.Atoi(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid limit: "+err.Error())
			return
		}
	}

	records, err := s.History.Positions(id, since, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	json.NewEncoder(w).Encode(records)
}

// handleStatusEvents returns logged online/offline transitions for a
// tracker, oldest first.
func (s *Server) handleStatusEvents(w http.ResponseWriter, r *http.Request) {
	if s.History == nil {
		writeError(w, http.StatusServiceUnavailable, "history is not enabled")
		return
	}
	id := r.PathValue("id")

	since, err := parseSince(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	events, err := s.History.StatusEvents(id, since)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	json.NewEncoder(w).Encode(events)
}

// handleShots returns logged shot events for a tracker (as the victim),
// oldest first -- the same "current state is on Position.LastShot, full
// history is here" split as positions/status-events.
func (s *Server) handleShots(w http.ResponseWriter, r *http.Request) {
	if s.History == nil {
		writeError(w, http.StatusServiceUnavailable, "history is not enabled")
		return
	}
	id := r.PathValue("id")

	since, err := parseSince(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	records, err := s.History.Shots(id, since)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	json.NewEncoder(w).Encode(records)
}

// handleTriggerShot asks a tracker to fire its own shot right now, over
// LoRa -- for range testing (click a pin on the map), not part of normal
// gameplay. Fire-and-forget: success here means the MQTT command was
// published, nothing more -- it doesn't touch Store/Hub/History, since we
// don't know whether the tracker received the command or whether its LoRa
// broadcast reached anyone. That only shows up later, if at all, as an
// ordinary "shot" event from whichever device actually heard it.
func (s *Server) handleTriggerShot(w http.ResponseWriter, r *http.Request) {
	if s.TriggerShot == nil {
		writeError(w, http.StatusServiceUnavailable, "no command channel configured (MQTT_BROKER_URL not set)")
		return
	}
	id := r.PathValue("id")

	if err := s.TriggerShot(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// handleTriggerBuzz asks a tracker to sound its onboard buzzer right now --
// for locating a tracker or getting its holder's attention, not part of
// gameplay. Fire-and-forget, same shape as handleTriggerShot: success here
// only means the MQTT command was published, not that the tracker received
// it or actually buzzed.
func (s *Server) handleTriggerBuzz(w http.ResponseWriter, r *http.Request) {
	if s.TriggerBuzz == nil {
		writeError(w, http.StatusServiceUnavailable, "no command channel configured (MQTT_BROKER_URL not set)")
		return
	}
	id := r.PathValue("id")

	if err := s.TriggerBuzz(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// handleDrawStart puts a tracker into fog-of-war drawing mode: its future
// position reports will claim whatever new cells it moves through (see
// applyFog/internal/fog.Store.Apply). Unlike trigger-shot/trigger-buzz this
// never needs MQTT -- it's pure server-side state -- so there's no nil
// check or 503 here.
func (s *Server) handleDrawStart(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.Fog.StartDrawing(id)
	s.Hub.BroadcastDrawMode(id, true)
	w.WriteHeader(http.StatusAccepted)
}

// handleDrawStop takes a tracker out of drawing mode. Cells it already
// claimed are unaffected.
func (s *Server) handleDrawStop(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.Fog.StopDrawing(id)
	s.Hub.BroadcastDrawMode(id, false)
	w.WriteHeader(http.StatusAccepted)
}

// gridCellsResponse is the JSON body for handleGridCells.
type gridCellsResponse struct {
	Cells   []fog.CellEntry `json:"cells"`
	Drawers []string        `json:"drawers"`
}

// handleGridCells returns every currently-claimed fog-of-war cell and
// every tracker currently in drawing mode -- the initial-load counterpart
// to the live "cell-drawn"/"draw-mode" WebSocket events, same relationship
// as handleList is to the "position" event.
func (s *Server) handleGridCells(w http.ResponseWriter, r *http.Request) {
	json.NewEncoder(w).Encode(gridCellsResponse{Cells: s.Fog.Cells(), Drawers: s.Fog.Drawers()})
}

// handleGridReset clears every claimed fog-of-war cell -- a fresh board,
// e.g. for a new round. Drawing-mode flags are left alone (see
// fog.Store.Reset's doc).
func (s *Server) handleGridReset(w http.ResponseWriter, r *http.Request) {
	s.Fog.Reset()
	s.Hub.BroadcastGridReset()
	w.WriteHeader(http.StatusAccepted)
}

// parseSince reads the optional ?since=RFC3339 query param, defaulting to
// the zero time (i.e. no lower bound).
func parseSince(r *http.Request) (time.Time, error) {
	v := r.URL.Query().Get("since")
	if v == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid since (want RFC3339): %w", err)
	}
	return t, nil
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
