package api

import (
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"gps-tracker-server/internal/fog"
	"gps-tracker-server/internal/game"
	"gps-tracker-server/internal/locatoon"
	"gps-tracker-server/internal/tracker"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	// Allow all origins; restrict in production via CheckOrigin.
	CheckOrigin: func(r *http.Request) bool { return true },
}

// WSMessage is the envelope sent to every connected game client. Data is
// tracker.Position for a "position" message, removedData for a "removed"
// one, or shotData for a "shot" one.
type WSMessage struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// removedData is the payload of a "removed" message: a tracker whose pin
// should be dropped, typically because it expired.
type removedData struct {
	TrackerID string `json:"trackerId"`
}

// shotData is the payload of a "shot" message. TrackerID is the victim --
// tracker.ShotInfo itself doesn't carry it, since it's normally the map key
// it's stored under (see tracker.Position.LastShot).
type shotData struct {
	TrackerID string    `json:"trackerId"`
	ShooterID string    `json:"shooterId"`
	At        time.Time `json:"at"`
}

// cellDrawnData is the payload of a "cell-drawn" message: a tracker in
// drawing mode just claimed a new fog-of-war cell.
type cellDrawnData struct {
	Row     int       `json:"row"`
	Col     int       `json:"col"`
	OwnerID string    `json:"ownerId"`
	At      time.Time `json:"at"`
}

// trappedData is the payload of a "trapped" message: TrackerID just
// stepped into a cell OwnerID previously drew.
type trappedData struct {
	TrackerID string    `json:"trackerId"`
	OwnerID   string    `json:"ownerId"`
	Row       int       `json:"row"`
	Col       int       `json:"col"`
	At        time.Time `json:"at"`
}

// drawModeData is the payload of a "draw-mode" message: TrackerID just
// started or stopped drawing.
type drawModeData struct {
	TrackerID string `json:"trackerId"`
	Drawing   bool   `json:"drawing"`
}

// locatoonCellDrawnData is the payload of a "locatoon-cell-drawn" message:
// a team just claimed a new locatoon territory cell. Same shape as
// cellDrawnData -- kept as its own type since it's filled from a
// locatoon.DrawEvent, not a fog.DrawEvent.
type locatoonCellDrawnData struct {
	Row     int       `json:"row"`
	Col     int       `json:"col"`
	OwnerID string    `json:"ownerId"`
	At      time.Time `json:"at"`
}

type client struct {
	conn *websocket.Conn
	send chan []byte
	// kind is "admin" or "team" -- every connection now requires a valid
	// session (see ServeWS); there's no more anonymous/spectator client.
	kind string
	// teamID is set only when kind == "team"; used by visible() to filter
	// "position" broadcasts down to the client's own team.
	teamID string
}

// Hub fans out position updates to every connected WebSocket client,
// filtered per-client by team membership (see visible()).
type Hub struct {
	mu         sync.RWMutex
	clients    map[*client]bool
	broadcast  chan WSMessage
	register   chan *client
	unregister chan *client
	games      *game.Store
	signer     *game.Signer
}

func NewHub(games *game.Store, signer *game.Signer) *Hub {
	return &Hub{
		clients:    make(map[*client]bool),
		broadcast:  make(chan WSMessage, 512),
		register:   make(chan *client),
		unregister: make(chan *client),
		games:      games,
		signer:     signer,
	}
}

// Run drives the hub event loop; call it in a goroutine.
func (h *Hub) Run() {
	for {
		select {
		case c := <-h.register:
			h.mu.Lock()
			h.clients[c] = true
			h.mu.Unlock()

		case c := <-h.unregister:
			h.mu.Lock()
			if _, ok := h.clients[c]; ok {
				delete(h.clients, c)
				close(c.send)
			}
			h.mu.Unlock()

		case msg := <-h.broadcast:
			data, err := json.Marshal(msg)
			if err != nil {
				log.Printf("ws marshal error: %v", err)
				continue
			}
			h.mu.RLock()
			for c := range h.clients {
				if !h.visible(c, msg) {
					continue
				}
				select {
				case c.send <- data:
				default:
					// Slow client: drop rather than block the hub.
				}
			}
			h.mu.RUnlock()
		}
	}
}

// visible reports whether msg should be sent to c. Only "position" is
// filtered: it's the one message type that carries a tracker's raw
// lat/lon, which a non-owning team must never see (that's the whole point
// of hot/cold over just showing a map). Every other type either carries no
// coordinates (removed/shot/draw-mode/grid-reset) or only an intentionally
// coarse one (cell-drawn/trapped are bucketed to ~20m cells by
// internal/fog) -- those stay broadcast to everyone in the game, same as
// before this feature existed.
func (h *Hub) visible(c *client, msg WSMessage) bool {
	if c.kind == "admin" || msg.Type != "position" {
		return true
	}
	pos, ok := msg.Data.(tracker.Position)
	if !ok {
		return false
	}
	owner, ok := h.games.FindTeamByTracker(pos.TrackerID)
	return ok && owner.ID == c.teamID
}

// BroadcastPosition enqueues a position update for fan-out. Non-blocking.
func (h *Hub) BroadcastPosition(p tracker.Position) {
	select {
	case h.broadcast <- WSMessage{Type: "position", Data: p}:
	default:
		log.Println("ws: broadcast channel full, message dropped")
	}
}

// BroadcastRemoved tells connected clients to drop a tracker's pin, e.g.
// because it expired without a recent report. Non-blocking.
func (h *Hub) BroadcastRemoved(trackerID string) {
	select {
	case h.broadcast <- WSMessage{Type: "removed", Data: removedData{TrackerID: trackerID}}:
	default:
		log.Println("ws: broadcast channel full, message dropped")
	}
}

// BroadcastShot tells connected clients that trackerID was just shot.
// Separate from BroadcastPosition because a shot doesn't necessarily come
// with (or change) a position -- clients that want the merged view can read
// tracker.Position.LastShot instead, which Store.SetShot() keeps in sync.
// Non-blocking.
func (h *Hub) BroadcastShot(trackerID string, shot tracker.ShotInfo) {
	select {
	case h.broadcast <- WSMessage{Type: "shot", Data: shotData{TrackerID: trackerID, ShooterID: shot.ShooterID, At: shot.At}}:
	default:
		log.Println("ws: broadcast channel full, message dropped")
	}
}

// BroadcastCellDrawn tells connected clients a fog-of-war cell was just
// claimed. Non-blocking.
func (h *Hub) BroadcastCellDrawn(draw fog.DrawEvent) {
	select {
	case h.broadcast <- WSMessage{Type: "cell-drawn", Data: cellDrawnData{Row: draw.Row, Col: draw.Col, OwnerID: draw.OwnerID, At: draw.At}}:
	default:
		log.Println("ws: broadcast channel full, message dropped")
	}
}

// BroadcastTrapped tells connected clients a tracker just stepped into
// someone else's claimed cell. Non-blocking.
func (h *Hub) BroadcastTrapped(trap fog.TrapEvent) {
	select {
	case h.broadcast <- WSMessage{Type: "trapped", Data: trappedData{TrackerID: trap.TrackerID, OwnerID: trap.OwnerID, Row: trap.Row, Col: trap.Col, At: trap.At}}:
	default:
		log.Println("ws: broadcast channel full, message dropped")
	}
}

// BroadcastDrawMode tells connected clients a tracker just started or
// stopped drawing. Non-blocking.
func (h *Hub) BroadcastDrawMode(trackerID string, drawing bool) {
	select {
	case h.broadcast <- WSMessage{Type: "draw-mode", Data: drawModeData{TrackerID: trackerID, Drawing: drawing}}:
	default:
		log.Println("ws: broadcast channel full, message dropped")
	}
}

// BroadcastGridReset tells connected clients every claimed fog-of-war cell
// was just cleared. Non-blocking.
func (h *Hub) BroadcastGridReset() {
	select {
	case h.broadcast <- WSMessage{Type: "grid-reset", Data: struct{}{}}:
	default:
		log.Println("ws: broadcast channel full, message dropped")
	}
}

// BroadcastLocatoonCellDrawn tells connected clients a team just claimed a
// new locatoon territory cell. Non-blocking.
func (h *Hub) BroadcastLocatoonCellDrawn(draw locatoon.DrawEvent) {
	select {
	case h.broadcast <- WSMessage{Type: "locatoon-cell-drawn", Data: locatoonCellDrawnData{Row: draw.Row, Col: draw.Col, OwnerID: draw.OwnerID, At: draw.At}}:
	default:
		log.Println("ws: broadcast channel full, message dropped")
	}
}

// BroadcastLocatoonReset tells connected clients every claimed locatoon
// cell was just cleared. Non-blocking.
func (h *Hub) BroadcastLocatoonReset() {
	select {
	case h.broadcast <- WSMessage{Type: "locatoon-reset", Data: struct{}{}}:
	default:
		log.Println("ws: broadcast channel full, message dropped")
	}
}

// ServeWS upgrades an HTTP connection to a WebSocket and registers the
// client -- requires a valid admin or team session token (as ?token=,
// since a WS upgrade request can't carry a custom Authorization header
// from browser JS); there's no more anonymous connection.
func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	var kind, teamID string
	if err := h.signer.VerifyAdmin(token); err == nil {
		kind = "admin"
	} else if claims, err := h.signer.VerifyTeam(token); err == nil {
		kind, teamID = "team", claims.TeamID
	} else {
		http.Error(w, "admin or team session required", http.StatusUnauthorized)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("ws upgrade error: %v", err)
		return
	}
	// Clients only consume events. Bound unexpected inbound messages.
	conn.SetReadLimit(1024)
	c := &client{conn: conn, send: make(chan []byte, 64), kind: kind, teamID: teamID}
	h.register <- c
	go c.writePump()
	go c.readPump(h)
}

const (
	pongWait     = 90 * time.Second
	pingInterval = 30 * time.Second
	writeWait    = 10 * time.Second
)

func (c *client) writePump() {
	defer c.conn.Close()
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	for {
		select {
		case msg, ok := <-c.send:
			if !ok {
				return
			}
			if err := c.conn.SetWriteDeadline(time.Now().Add(writeWait)); err != nil {
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			if err := c.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeWait)); err != nil {
				return
			}
		}
	}
}

func (c *client) readPump(h *Hub) {
	defer func() {
		h.unregister <- c
		c.conn.Close()
	}()
	refreshDeadline := func(string) error { return c.conn.SetReadDeadline(time.Now().Add(pongWait)) }
	if err := refreshDeadline(""); err != nil {
		return
	}
	c.conn.SetPongHandler(refreshDeadline)
	for {
		// Clients don't send us anything; just drain to detect disconnects.
		if _, _, err := c.conn.ReadMessage(); err != nil {
			break
		}
	}
}
