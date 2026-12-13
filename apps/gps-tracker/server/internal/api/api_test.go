package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"gps-tracker-server/internal/fog"
	"gps-tracker-server/internal/game"
	"gps-tracker-server/internal/history"
	"gps-tracker-server/internal/locatoon"
	"gps-tracker-server/internal/thermo"
	"gps-tracker-server/internal/tracker"
)

const (
	teamA    = "czerwony"
	teamB    = "zielony"
	trackerA = "tracker-a"
	trackerB = "tracker-b"
)

// fixture is a full server with one game: trackerA on teamA, trackerB on
// teamB. Team roles stay RoleDisabled, so locatoon never claims cells.
type fixture struct {
	srv       *Server
	hub       *Hub
	games     *game.Store
	adminTok  string
	teamATok  string
	teamBTok  string
	handler   http.Handler
	ingestTok string
}

func newFixture(t *testing.T, ingestToken string) *fixture {
	t.Helper()
	dir := t.TempDir()
	hist, err := history.Open(filepath.Join(dir, "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { hist.Close() })
	games, err := game.Open(filepath.Join(dir, "game.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { games.Close() })

	g, err := games.CreateGame("test", game.ModeHotCold, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := games.AssignTracker(teamA, trackerA); err != nil {
		t.Fatal(err)
	}
	if _, err := games.AssignTracker(teamB, trackerB); err != nil {
		t.Fatal(err)
	}

	signer := game.NewSigner("test-secret")
	hub := NewHub(games, signer)
	go hub.Run()
	srv := NewServer(tracker.NewStore(0), hub, hist, fog.NewStore(), thermo.NewStore(), locatoon.NewStore(), games, signer)
	srv.AdminPassword = "admin-pw"

	f := &fixture{srv: srv, hub: hub, games: games, handler: NewRouter(srv, ingestToken), ingestTok: ingestToken}
	if f.adminTok, err = signer.IssueAdmin(); err != nil {
		t.Fatal(err)
	}
	if f.teamATok, err = signer.IssueTeam(g.ID, teamA, game.RoleSeeker); err != nil {
		t.Fatal(err)
	}
	if f.teamBTok, err = signer.IssueTeam(g.ID, teamB, game.RoleSeeker); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) do(t *testing.T, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

// ingest posts a position for id straight into the server, bypassing the
// router (and so INGEST_TOKEN).
func (f *fixture) ingest(t *testing.T, id string, lat, lon float64) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/trackers/"+id+"/location",
		strings.NewReader(`{"lat":`+ftoa(lat)+`,"lon":`+ftoa(lon)+`}`))
	req.SetPathValue("id", id)
	rec := httptest.NewRecorder()
	f.srv.handleIngest(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("ingest %s: %d %s", id, rec.Code, rec.Body)
	}
}

func ftoa(v float64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// adminRoutes is every route wrapped in requireAdmin (router.go). Keep it in
// step with the router: a new admin route belongs here too.
var adminRoutes = []struct{ method, path string }{
	{"GET", "/api/v1/trackers"},
	{"GET", "/api/v1/trackers/x"},
	{"GET", "/api/v1/trackers/x/history"},
	{"GET", "/api/v1/trackers/x/status-events"},
	{"GET", "/api/v1/trackers/x/shots"},
	{"POST", "/api/v1/admin/trackers/reset"},
	{"POST", "/api/v1/admin/trackers/auto-assign"},
	{"POST", "/api/v1/trackers/x/draw/start"},
	{"POST", "/api/v1/trackers/x/draw/stop"},
	{"POST", "/api/v1/grid/reset"},
	{"POST", "/api/v1/locatoon/reset"},
	{"GET", "/api/v1/admin/locatoon/status"},
	{"POST", "/api/v1/admin/games"},
	{"GET", "/api/v1/admin/games/current"},
	{"PUT", "/api/v1/admin/games/current"},
	{"POST", "/api/v1/admin/games/current/start"},
	{"POST", "/api/v1/admin/games/current/end"},
	{"POST", "/api/v1/admin/games/current/restart"},
	{"PUT", "/api/v1/admin/games/current/teams/czerwony"},
	{"POST", "/api/v1/admin/games/current/teams/czerwony/trackers"},
	{"DELETE", "/api/v1/admin/games/current/teams/czerwony/trackers/tracker-a"},
}

func TestAdminRoutesRequireAdmin(t *testing.T) {
	f := newFixture(t, "")
	for _, r := range adminRoutes {
		for _, c := range []struct{ name, token string }{
			{"no token", ""},
			{"team token", f.teamATok},
			{"garbage", "not-a-token"},
		} {
			t.Run(r.method+" "+r.path+"/"+c.name, func(t *testing.T) {
				rec := f.do(t, r.method, r.path, c.token, "{}")
				if rec.Code != http.StatusUnauthorized {
					t.Fatalf("status %d, want 401", rec.Code)
				}
			})
		}
	}
	// And the admin token gets through the middleware (anything but 401).
	rec := f.do(t, "GET", "/api/v1/trackers", f.adminTok, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("admin GET /api/v1/trackers: %d", rec.Code)
	}
}

func TestAdminLogin(t *testing.T) {
	f := newFixture(t, "")
	if rec := f.do(t, "POST", "/api/v1/admin/login", "", `{"password":"wrong"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", rec.Code)
	}
	rec := f.do(t, "POST", "/api/v1/admin/login", "", `{"password":"admin-pw"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("right password: %d %s", rec.Code, rec.Body)
	}
	var body struct{ Token string }
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Signer.VerifyAdmin(body.Token); err != nil {
		t.Fatalf("issued token isn't an admin token: %v", err)
	}
}

func TestIngest(t *testing.T) {
	const path = "/api/v1/trackers/t1/location"
	const body = `{"lat":52.2,"lon":21.0}`
	tests := []struct {
		name        string
		ingestToken string
		auth        string
		body        string
		want        int
	}{
		{"open, no auth", "", "", body, http.StatusAccepted},
		{"token set, no auth", "s3cret", "", body, http.StatusUnauthorized},
		{"token set, wrong", "s3cret", "nope", body, http.StatusUnauthorized},
		{"token set, admin session is not the ingest token", "s3cret", "ADMIN", body, http.StatusUnauthorized},
		{"token set, right", "s3cret", "s3cret", body, http.StatusAccepted},
		{"bad json", "", "", `{`, http.StatusBadRequest},
		{"lat out of range", "", "", `{"lat":91,"lon":0}`, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, tt.ingestToken)
			auth := tt.auth
			if auth == "ADMIN" {
				auth = f.adminTok
			}
			rec := f.do(t, "POST", path, auth, tt.body)
			if rec.Code != tt.want {
				t.Fatalf("status %d, want %d (%s)", rec.Code, tt.want, rec.Body)
			}
			_, stored := f.srv.Store.Get("t1")
			if stored != (tt.want == http.StatusAccepted) {
				t.Fatalf("stored = %v after status %d", stored, rec.Code)
			}
		})
	}
}

func TestIngestRecordsHistory(t *testing.T) {
	f := newFixture(t, "")
	f.ingest(t, trackerA, 52.2, 21.0)
	f.ingest(t, trackerA, 52.3, 21.0)
	recs, err := f.srv.History.Positions(trackerA, time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 || recs[0].Source != history.SourceHTTP {
		t.Fatalf("history = %+v", recs)
	}
	events, err := f.srv.History.StatusEvents(trackerA, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Event != history.EventOnline {
		t.Fatalf("status events = %+v, want one online", events)
	}
}

func TestGameStateOnlyOwnTeam(t *testing.T) {
	f := newFixture(t, "")
	f.ingest(t, trackerA, 52.2, 21.0)
	f.ingest(t, trackerB, 52.3, 21.1)
	f.ingest(t, "unassigned", 52.4, 21.2)

	if rec := f.do(t, "GET", "/api/v1/game/state", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", rec.Code)
	}
	if rec := f.do(t, "GET", "/api/v1/game/state", f.adminTok, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("admin token on a team route: %d", rec.Code)
	}

	for _, c := range []struct{ token, want string }{{f.teamATok, trackerA}, {f.teamBTok, trackerB}} {
		rec := f.do(t, "GET", "/api/v1/game/state", c.token, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		var st gameStateResponse
		if err := json.NewDecoder(rec.Body).Decode(&st); err != nil {
			t.Fatal(err)
		}
		if len(st.Trackers) != 1 || st.Trackers[0].TrackerID != c.want {
			t.Fatalf("trackers = %+v, want only %s", st.Trackers, c.want)
		}
	}
}

func TestVisible(t *testing.T) {
	f := newFixture(t, "")
	admin := &client{kind: "admin"}
	a := &client{kind: "team", teamID: teamA}
	b := &client{kind: "team", teamID: teamB}
	posA := WSMessage{Type: "position", Data: tracker.Position{TrackerID: trackerA}}
	posUnassigned := WSMessage{Type: "position", Data: tracker.Position{TrackerID: "nobody"}}
	removed := WSMessage{Type: "removed", Data: removedData{TrackerID: trackerA}}

	tests := []struct {
		name string
		c    *client
		msg  WSMessage
		want bool
	}{
		{"admin sees team A", admin, posA, true},
		{"admin sees unassigned", admin, posUnassigned, true},
		{"team A sees its own", a, posA, true},
		{"team B never sees team A", b, posA, false},
		{"team position requires known payload type", a, WSMessage{Type: "position", Data: &tracker.Position{TrackerID: trackerA}}, false},
		{"teams never see unassigned", a, posUnassigned, false},
		{"non-position messages go to everyone", b, removed, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := f.hub.visible(tt.c, tt.msg); got != tt.want {
				t.Fatalf("visible = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestWebSocketTeamIsolation is end to end: a position for team A's
// tracker reaches team A and admin, never team B.
func TestWebSocketTeamIsolation(t *testing.T) {
	f := newFixture(t, "")
	ts := httptest.NewServer(f.handler)
	defer ts.Close()
	wsBase := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws?token="

	if _, resp, err := websocket.DefaultDialer.Dial(wsBase+"bad", nil); err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad token: err=%v resp=%v, want 401", err, resp)
	}

	dial := func(tok string) *websocket.Conn {
		c, _, err := websocket.DefaultDialer.Dial(wsBase+tok, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	admin, a, b := dial(f.adminTok), dial(f.teamATok), dial(f.teamBTok)

	// ServeWS registers a client after the handshake returns; wait for all three.
	deadline := time.Now().Add(2 * time.Second)
	for {
		f.hub.mu.RLock()
		n := len(f.hub.clients)
		f.hub.mu.RUnlock()
		if n == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d clients registered", n)
		}
		time.Sleep(5 * time.Millisecond)
	}

	f.ingest(t, trackerA, 52.2, 21.0)
	if got := nextPosition(t, admin); got != trackerA {
		t.Fatalf("admin got %q, want %s", got, trackerA)
	}
	if got := nextPosition(t, a); got != trackerA {
		t.Fatalf("team A got %q, want %s", got, trackerA)
	}

	// Team B's first position must be its own tracker's, not team A's. The
	// hub handles messages in order, so if A's had leaked it would come first.
	f.ingest(t, trackerB, 52.3, 21.1)
	if got := nextPosition(t, b); got != trackerB {
		t.Fatalf("team B got %q first, want %s (team A's position leaked)", got, trackerB)
	}
	if got := nextPosition(t, a); got == trackerB {
		t.Fatal("team A received team B's position")
	}
}

// nextPosition returns the tracker ID of the next "position" message on c,
// skipping other message types, or "" if none arrives within a short wait.
func nextPosition(t *testing.T, c *websocket.Conn) string {
	t.Helper()
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		c.SetReadDeadline(deadline)
		var msg struct {
			Type string           `json:"type"`
			Data tracker.Position `json:"data"`
		}
		if err := c.ReadJSON(&msg); err != nil {
			return ""
		}
		if msg.Type == "position" {
			return msg.Data.TrackerID
		}
	}
}

// Admin reads encode the game while other requests edit rosters.
// Run under `go test -race` (CI's go job): the store must hand out detached
// copies, or the encoder races the edit.
func TestConcurrentGameReadsAndRosterEdits(t *testing.T) {
	f := newFixture(t, "")
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(2)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				id := fmt.Sprintf("t-%d-%d", w, i)
				if rec := f.do(t, http.MethodPost, "/api/v1/admin/games/current/teams/"+teamA+"/trackers", f.adminTok,
					`{"trackerId":"`+id+`"}`); rec.Code != http.StatusOK {
					t.Errorf("assign: %d %s", rec.Code, rec.Body)
					return
				}
				if rec := f.do(t, http.MethodDelete, "/api/v1/admin/games/current/teams/"+teamA+"/trackers/"+id, f.adminTok, ""); rec.Code != http.StatusOK {
					t.Errorf("unassign: %d %s", rec.Code, rec.Body)
					return
				}
			}
		}(w)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				rec := f.do(t, http.MethodGet, "/api/v1/admin/games/current", f.adminTok, "")
				if rec.Code != http.StatusOK {
					t.Errorf("read: %d %s", rec.Code, rec.Body)
					return
				}
				var g game.Game
				if err := json.Unmarshal(rec.Body.Bytes(), &g); err != nil {
					t.Errorf("read: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
	g, _ := f.games.CurrentGame()
	for _, tm := range g.Teams {
		if tm.ID == teamA && (len(tm.TrackerIDs) != 1 || tm.TrackerIDs[0] != trackerA) {
			t.Fatalf("team A roster after the churn = %v, want [%s]", tm.TrackerIDs, trackerA)
		}
	}
}

// After an admin moves a tracker, the REST snapshot and the live
// WebSocket feed agree on its one owner.
func TestMovedTrackerRESTAndWebSocketAgree(t *testing.T) {
	f := newFixture(t, "")
	if rec := f.do(t, http.MethodPost, "/api/v1/admin/games/current/teams/"+teamB+"/trackers", f.adminTok,
		`{"trackerId":"`+trackerA+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("move: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(t, http.MethodPost, "/api/v1/admin/games/current/teams/"+teamB+"/trackers", f.adminTok,
		`{"trackerId":"  "}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("blank tracker ID: %d, want 400", rec.Code)
	}
	f.ingest(t, trackerA, 52.2, 21.0)

	restHas := func(tok string) bool {
		rec := f.do(t, "GET", "/api/v1/game/state", tok, "")
		var st gameStateResponse
		if err := json.NewDecoder(rec.Body).Decode(&st); err != nil {
			t.Fatal(err)
		}
		for _, p := range st.Trackers {
			if p.TrackerID == trackerA {
				return true
			}
		}
		return false
	}
	wsSees := func(team string) bool {
		return f.hub.visible(&client{kind: "team", teamID: team},
			WSMessage{Type: "position", Data: tracker.Position{TrackerID: trackerA}})
	}
	for _, c := range []struct {
		team, tok string
		want      bool
	}{{teamA, f.teamATok, false}, {teamB, f.teamBTok, true}} {
		if got := restHas(c.tok); got != c.want {
			t.Fatalf("REST: team %s sees %s = %v, want %v", c.team, trackerA, got, c.want)
		}
		if got := wsSees(c.team); got != c.want {
			t.Fatalf("WebSocket: team %s sees %s = %v, want %v", c.team, trackerA, got, c.want)
		}
	}
}

// A new game's teams have empty rosters, and the admin page iterates them:
// every game response must carry "trackerIds": [], never null.
func TestNewGameRostersAreEmptyArrays(t *testing.T) {
	f := newFixture(t, "")
	for _, req := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/admin/games", `{"name":"fresh","mode":"` + game.ModeHotCold + `"}`},
		{http.MethodGet, "/api/v1/admin/games/current", ""},
	} {
		rec := f.do(t, req.method, req.path, f.adminTok, req.body)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: status %d: %s", req.method, req.path, rec.Code, rec.Body)
		}
		var g struct {
			Teams []struct {
				TrackerIDs json.RawMessage `json:"trackerIds"`
			} `json:"teams"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &g); err != nil {
			t.Fatal(err)
		}
		if len(g.Teams) == 0 {
			t.Fatalf("%s %s: no teams in %s", req.method, req.path, rec.Body)
		}
		for i, tm := range g.Teams {
			if string(tm.TrackerIDs) != "[]" {
				t.Fatalf("%s %s: team %d trackerIds = %s, want []", req.method, req.path, i, tm.TrackerIDs)
			}
		}
	}
}
