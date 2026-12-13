// Command preflight exercises a local gps-tracker stack (`make start`, then
// `make preflight`) end to end -- admin login, game/team setup, tracker
// ingest, fog-of-war auto-draw/trap, hot/cold distance, the public join
// flow, and the live WebSocket feed -- and reports pass/fail for each step.
//
// Local fixtures only: it refuses any server that isn't on
// loopback, because it replaces the current game. A deployment that is in
// use is checked with `make smoke` (cmd/smoke), which changes no game.
//
// It creates a real, temporary game (named "Preflight Check <time>") to do
// this -- there's no dry-run mode in the API to check against instead, and
// CreateGame already fully replaces whatever game existed before, the same
// as clicking "Set up a new game" in the admin UI. That's the point: this
// tool leaves the stack in exactly the state a fresh "Set up a new game"
// would, just already proven to work. It does NOT create another game
// afterward -- the operator still names and starts the real one themselves
// (see the reminder printed at the end).
package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

func main() {
	server := flag.String("server", "http://localhost:8081", "the local stack's base URL, through nginx (loopback only: http://localhost:8081 for docker-compose)")
	adminPassword := flag.String("admin-password", "", "admin password (required)")
	webUser := flag.String("web-user", "", "site Basic Auth username, prod only -- leave empty to skip that check")
	webPass := flag.String("web-pass", "", "site Basic Auth password, prod only")
	ingestToken := flag.String("ingest-token", "", "bearer token for POST .../location, required if the server has INGEST_TOKEN set (prod) -- leave empty for local, which doesn't")
	skipWS := flag.Bool("skip-ws", false, "skip the live WebSocket check")
	timeout := flag.Duration("timeout", 15*time.Second, "per-request timeout")
	flag.Parse()

	if *adminPassword == "" {
		fmt.Fprintln(os.Stderr, "preflight: -admin-password is required")
		os.Exit(2)
	}
	if err := requireLoopback(*server); err != nil {
		fmt.Fprintf(os.Stderr, "preflight: %v\n", err)
		os.Exit(2)
	}

	p := &preflight{
		base:             strings.TrimRight(*server, "/"),
		client:           newClient(*timeout),
		webUser:          *webUser,
		webPass:          *webPass,
		ingestToken:      *ingestToken,
		adminPasswordArg: *adminPassword,
		suffix:           fmt.Sprintf("%d", time.Now().Unix()),
	}

	fmt.Printf("preflight: checking %s\n\n", p.base)

	p.softCheck("site is served over TLS with a valid, non-expiring-soon cert", p.checkTLS)
	p.softCheck("operator pages are gated by site Basic Auth", p.checkSiteBasicAuth)

	p.hardCheck("admin login", p.checkAdminLogin)
	p.hardCheck("create game seeds the 4 preset teams", p.checkCreateGame)
	p.hardCheck("assign roles (hider/seeker)", p.checkAssignRoles)
	p.hardCheck("assign test trackers to teams", p.checkAssignTrackers)
	p.hardCheck("HTTP ingest accepts a position report", p.checkIngest)
	p.hardCheck("hider auto-claims a fog cell without a manual draw toggle", p.checkAutoDraw)
	p.hardCheck("seeker springs a trap stepping into the hider's cell", p.checkTrap)
	p.hardCheck("draw/start is rejected without an admin session", p.checkDrawAdminOnly)
	p.hardCheck("public join info + passwordless join", p.checkJoin)
	p.hardCheck("team session reads its own scoped game state", p.checkGameState)
	p.hardCheck("hot/cold mode reports a plausible distance", p.checkHotCold)
	p.hardCheck("thermo mode: range/thermometer queries and escalating cost", p.checkThermo)
	p.hardCheck("locatoon mode: territory claiming, powers, and shared cooldown", p.checkLocatoon)
	if !*skipWS {
		p.hardCheck("live WebSocket feed delivers a position update", p.checkWebSocket)
	}

	p.summary()
}

type preflight struct {
	base             string
	client           *http.Client
	webUser          string
	webPass          string
	ingestToken      string // auth for POST .../location, mirrors the server's INGEST_TOKEN
	adminPasswordArg string
	suffix           string // uniquifies this run's game name + tracker IDs

	adminToken string
	teamToken  string // czerwony's, set by checkJoin

	passed, failed int
}

// Both check runners print the name up front, before fn() runs, so any
// notes fn() prints (e.g. a "skipped" line) are unambiguously grouped
// under the check that printed them rather than trailing the previous
// one.
func (p *preflight) hardCheck(name string, fn func() error) {
	fmt.Printf("- %s\n", name)
	if err := fn(); err != nil {
		fmt.Printf("  ✗ %v\n", err)
		p.failed++
		p.summary()
		os.Exit(1)
	}
	fmt.Println("  ✓ ok")
	p.passed++
}

// softCheck reports failure but doesn't abort the run -- for checks whose
// failure doesn't block the rest of the pipeline (the site-level Basic
// Auth gate and TLS cert are independent of whether the API itself works).
func (p *preflight) softCheck(name string, fn func() error) {
	fmt.Printf("- %s\n", name)
	if err := fn(); err != nil {
		fmt.Printf("  ✗ %v\n", err)
		p.failed++
		return
	}
	fmt.Println("  ✓ ok")
	p.passed++
}

func (p *preflight) summary() {
	fmt.Printf("\n%d passed, %d failed\n", p.passed, p.failed)
	if p.failed == 0 {
		fmt.Println(strings.Repeat("=", 60))
		fmt.Printf("PREFLIGHT PASSED. A temporary game (%q) is currently\n"+
			"active, with test trackers assigned. Go to /admin and click\n"+
			"\"Set up a new game\" before real players join.\n", "Preflight Check "+p.suffix)
		fmt.Println(strings.Repeat("=", 60))
	}
}

// --- HTTP helpers ---

func (p *preflight) do(method, path string, token string, body any) (*http.Response, []byte, error) {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, nil, fmt.Errorf("encode request body: %w", err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, p.base+path, reader)
	if err != nil {
		return nil, nil, fmt.Errorf("build request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp, nil, fmt.Errorf("read response body: %w", err)
	}
	return resp, data, nil
}

// expectStatus does the request and fails unless the response status
// matches want, decoding the JSON body into out (if non-nil) on success.
func (p *preflight) expectStatus(method, path string, token string, body any, want int, out any) error {
	resp, data, err := p.do(method, path, token, body)
	if err != nil {
		return err
	}
	if resp.StatusCode != want {
		return fmt.Errorf("%s %s: got %d, want %d (body: %s)", method, path, resp.StatusCode, want, truncate(data, 300))
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("%s %s: decode response: %w (body: %s)", method, path, err, truncate(data, 300))
		}
	}
	return nil
}

func truncate(b []byte, n int) string {
	s := string(b)
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// --- Checks ---

func (p *preflight) checkTLS() error {
	u, err := url.Parse(p.base)
	if err != nil {
		return err
	}
	if u.Scheme != "https" {
		// Not a failure: local dev is plain http by design (see
		// docker-compose.yml/nginx.conf). Only prod, served over https
		// through nginx.prod.conf, should ever hit this branch.
		fmt.Println("  (skipped: server URL is http, not https -- expected for local dev)")
		return nil
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":443"
	}
	conn, err := tls.Dial("tcp", host, &tls.Config{})
	if err != nil {
		return fmt.Errorf("TLS handshake: %w", err)
	}
	defer conn.Close()
	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return fmt.Errorf("no certificate presented")
	}
	expiry := certs[0].NotAfter
	remaining := time.Until(expiry)
	if remaining < 7*24*time.Hour {
		return fmt.Errorf("certificate expires %s (in %s) -- renew before the game", expiry.Format(time.RFC3339), remaining.Round(time.Hour))
	}
	return nil
}

// checkSiteBasicAuth confirms the operator-facing pages (map/board/fog/
// admin) are still gated by nginx's Basic Auth -- unauthenticated should
// 401, and the real web-user/web-pass should get through. Skipped
// (reported as a pass with a note) if -web-user isn't set, since that's
// the normal case for local dev, which has no Basic Auth at all.
func (p *preflight) checkSiteBasicAuth() error {
	if p.webUser == "" {
		fmt.Println("  (skipped: -web-user not set)")
		return nil
	}
	req, _ := http.NewRequest("GET", p.base+"/admin", nil)
	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("GET /admin: %w", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		return fmt.Errorf("GET /admin without credentials: got %d, want 401 -- Basic Auth may be misconfigured or disabled", resp.StatusCode)
	}

	req, _ = http.NewRequest("GET", p.base+"/admin", nil)
	req.SetBasicAuth(p.webUser, p.webPass)
	resp, err = p.client.Do(req)
	if err != nil {
		return fmt.Errorf("GET /admin with credentials: %w", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET /admin with credentials: got %d, want 200 -- check web_username/web_password in ansible/vars.yml", resp.StatusCode)
	}
	return nil
}

func (p *preflight) checkAdminLogin() error {
	var out struct {
		Token string `json:"token"`
	}
	if err := p.expectStatus("POST", "/api/v1/admin/login", "", map[string]string{"password": p.adminPasswordArg}, http.StatusOK, &out); err != nil {
		return err
	}
	if out.Token == "" {
		return fmt.Errorf("login succeeded but returned no token")
	}
	p.adminToken = out.Token
	return nil
}

// checkCreateGame creates the temporary preflight game and verifies it
// seeds exactly the four preset teams with the expected ids/names/colors
// (see internal/game/game.go's presetTeams) -- catches a deploy that's
// missing this session's team-registration changes entirely.
func (p *preflight) checkCreateGame() error {
	name := "Preflight Check " + p.suffix
	var g struct {
		Mode  string `json:"mode"`
		Teams []struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Color string `json:"color"`
			Role  string `json:"role"`
		} `json:"teams"`
	}
	if err := p.expectStatus("POST", "/api/v1/admin/games", p.adminToken, map[string]string{"name": name, "mode": "fog"}, http.StatusOK, &g); err != nil {
		return err
	}
	want := map[string]struct{ name, color string }{
		"czerwony":  {"Czerwony", "#dc2626"},
		"zielony":   {"Zielony", "#16a34a"},
		"niebieski": {"Niebieski", "#2563eb"},
		"zolty":     {"Żółty", "#eab308"},
	}
	if len(g.Teams) != len(want) {
		return fmt.Errorf("got %d preset teams, want %d", len(g.Teams), len(want))
	}
	for _, t := range g.Teams {
		w, ok := want[t.ID]
		if !ok {
			return fmt.Errorf("unexpected team id %q", t.ID)
		}
		if t.Name != w.name || t.Color != w.color {
			return fmt.Errorf("team %q: got name=%q color=%q, want name=%q color=%q", t.ID, t.Name, t.Color, w.name, w.color)
		}
		if t.Role != "disabled" {
			return fmt.Errorf("team %q: got role %q, want the default \"disabled\"", t.ID, t.Role)
		}
	}
	return nil
}

// hiderTrackerID/seekerTrackerID are unique per run so this never collides
// with a real tracker currently reporting.
func (p *preflight) hiderTrackerID() string  { return "preflight-hider-" + p.suffix }
func (p *preflight) seekerTrackerID() string { return "preflight-seeker-" + p.suffix }

func (p *preflight) checkAssignRoles() error {
	var czerwony struct {
		Role string `json:"role"`
	}
	if err := p.expectStatus("PUT", "/api/v1/admin/games/current/teams/czerwony", p.adminToken, map[string]string{"role": "hider"}, http.StatusOK, &czerwony); err != nil {
		return err
	}
	if czerwony.Role != "hider" {
		return fmt.Errorf("czerwony: got role %q after setting hider", czerwony.Role)
	}
	var zielony struct {
		Role string `json:"role"`
	}
	if err := p.expectStatus("PUT", "/api/v1/admin/games/current/teams/zielony", p.adminToken, map[string]string{"role": "seeker"}, http.StatusOK, &zielony); err != nil {
		return err
	}
	if zielony.Role != "seeker" {
		return fmt.Errorf("zielony: got role %q after setting seeker", zielony.Role)
	}
	// Bonus assertion: an invalid role must be rejected -- confirms
	// ValidRole is actually wired up, not just the happy path above.
	resp, _, err := p.do("PUT", "/api/v1/admin/games/current/teams/zolty", p.adminToken, map[string]string{"role": "bogus-role"})
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusBadRequest {
		return fmt.Errorf("PUT role=bogus-role: got %d, want 400 (role validation may be broken)", resp.StatusCode)
	}
	return nil
}

func (p *preflight) checkAssignTrackers() error {
	if err := p.expectStatus("POST", "/api/v1/admin/games/current/teams/czerwony/trackers", p.adminToken,
		map[string]string{"trackerId": p.hiderTrackerID()}, http.StatusOK, nil); err != nil {
		return err
	}
	if err := p.expectStatus("POST", "/api/v1/admin/games/current/teams/zielony/trackers", p.adminToken,
		map[string]string{"trackerId": p.seekerTrackerID()}, http.StatusOK, nil); err != nil {
		return err
	}
	return nil
}

// preflightLat/preflightLon is an arbitrary point -- the fog grid is
// unbounded and anchored to nothing (see fog.go), so any coordinate works
// equally well for this test.
const preflightLat, preflightLon = 52.2297, 21.0122

func (p *preflight) checkIngest() error {
	return p.expectStatus("POST", "/api/v1/trackers/"+p.hiderTrackerID()+"/location", p.ingestToken,
		map[string]float64{"lat": preflightLat, "lon": preflightLon}, http.StatusAccepted, nil)
}

func (p *preflight) checkAutoDraw() error {
	var out struct {
		Cells []struct {
			OwnerID string `json:"ownerId"`
		} `json:"cells"`
	}
	if err := p.expectStatus("GET", "/api/v1/grid/cells", p.adminToken, nil, http.StatusOK, &out); err != nil {
		return err
	}
	for _, c := range out.Cells {
		if c.OwnerID == "czerwony" {
			return nil
		}
	}
	return fmt.Errorf("no cell claimed by czerwony -- hider auto-draw (fog.Store.Apply's isHider) may be broken; sent no draw/start, expected the position report alone to claim a cell")
}

func (p *preflight) checkTrap() error {
	if err := p.expectStatus("POST", "/api/v1/trackers/"+p.seekerTrackerID()+"/location", p.ingestToken,
		map[string]float64{"lat": preflightLat, "lon": preflightLon}, http.StatusAccepted, nil); err != nil {
		return err
	}
	var out struct {
		LastTrap *struct {
			OwnerID string `json:"ownerId"`
		} `json:"lastTrap"`
	}
	if err := p.expectStatus("GET", "/api/v1/trackers/"+p.seekerTrackerID(), p.adminToken, nil, http.StatusOK, &out); err != nil {
		return err
	}
	if out.LastTrap == nil {
		return fmt.Errorf("seeker walked onto czerwony's claimed cell but lastTrap is unset")
	}
	if out.LastTrap.OwnerID != "czerwony" {
		return fmt.Errorf("lastTrap.ownerId = %q, want \"czerwony\"", out.LastTrap.OwnerID)
	}
	return nil
}

// checkDrawAdminOnly confirms players can no longer toggle drawing
// themselves (see router.go: draw/start,stop moved to requireAdmin).
func (p *preflight) checkDrawAdminOnly() error {
	resp, _, err := p.do("POST", "/api/v1/trackers/"+p.hiderTrackerID()+"/draw/start", "", nil)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusUnauthorized {
		return fmt.Errorf("draw/start with no session: got %d, want 401 -- players may still be able to toggle drawing", resp.StatusCode)
	}
	return nil
}

func (p *preflight) checkJoin() error {
	var info struct {
		TeamName string `json:"teamName"`
		Color    string `json:"color"`
	}
	if err := p.expectStatus("GET", "/api/v1/game/join/czerwony", "", nil, http.StatusOK, &info); err != nil {
		return err
	}
	if info.TeamName != "Czerwony" || info.Color != "#dc2626" {
		return fmt.Errorf("join info: got teamName=%q color=%q, want Czerwony/#dc2626", info.TeamName, info.Color)
	}

	var joined struct {
		Token string `json:"token"`
	}
	if err := p.expectStatus("POST", "/api/v1/game/join", "",
		map[string]string{"teamId": "czerwony", "password": ""}, http.StatusOK, &joined); err != nil {
		return fmt.Errorf("passwordless join failed: %w", err)
	}
	if joined.Token == "" {
		return fmt.Errorf("join succeeded but returned no token")
	}
	p.teamToken = joined.Token
	return nil
}

func (p *preflight) checkGameState() error {
	var state struct {
		Mode     string `json:"mode"`
		TeamName string `json:"teamName"`
		Trackers []struct {
			TrackerID string `json:"trackerId"`
		} `json:"trackers"`
	}
	if err := p.expectStatus("GET", "/api/v1/game/state", p.teamToken, nil, http.StatusOK, &state); err != nil {
		return err
	}
	if state.Mode != "fog" || state.TeamName != "Czerwony" {
		return fmt.Errorf("got mode=%q teamName=%q, want fog/Czerwony", state.Mode, state.TeamName)
	}
	for _, t := range state.Trackers {
		if t.TrackerID == p.hiderTrackerID() {
			return nil
		}
	}
	return fmt.Errorf("team's own tracker %q missing from /game/state", p.hiderTrackerID())
}

// checkHotCold replaces the fog-mode preflight game with a hotcold one
// (CreateGame always fully replaces -- there's no way to run both modes
// in one game) and checks the distance calculation is in the right
// ballpark. ~0.0004 degrees of latitude is about 44m at this latitude;
// haversine plus the equirectangular approximation elsewhere in this
// codebase are both accurate well within 20% at this range, so a wide
// [10, 100]m band avoids a flaky assertion while still catching a
// fundamentally broken calculation (e.g. reporting kilometers, or 0).
func (p *preflight) checkHotCold() error {
	name := "Preflight Check " + p.suffix + " (hotcold)"
	if err := p.expectStatus("POST", "/api/v1/admin/games", p.adminToken, map[string]string{"name": name, "mode": "hotcold"}, http.StatusOK, nil); err != nil {
		return err
	}
	if err := p.expectStatus("POST", "/api/v1/admin/games/current/teams/czerwony/trackers", p.adminToken,
		map[string]string{"trackerId": p.hiderTrackerID()}, http.StatusOK, nil); err != nil {
		return err
	}
	if err := p.expectStatus("POST", "/api/v1/admin/games/current/teams/zielony/trackers", p.adminToken,
		map[string]string{"trackerId": p.seekerTrackerID()}, http.StatusOK, nil); err != nil {
		return err
	}
	if err := p.expectStatus("POST", "/api/v1/trackers/"+p.hiderTrackerID()+"/location", p.ingestToken,
		map[string]float64{"lat": preflightLat, "lon": preflightLon}, http.StatusAccepted, nil); err != nil {
		return err
	}
	if err := p.expectStatus("POST", "/api/v1/trackers/"+p.seekerTrackerID()+"/location", p.ingestToken,
		map[string]float64{"lat": preflightLat + 0.0004, "lon": preflightLon}, http.StatusAccepted, nil); err != nil {
		return err
	}

	// Re-join czerwony: the earlier team token was issued against the fog
	// game, which no longer exists now that hotcold replaced it (IssueTeam
	// binds a token to a game ID -- see game.Signer).
	var joined struct {
		Token string `json:"token"`
	}
	if err := p.expectStatus("POST", "/api/v1/game/join", "",
		map[string]string{"teamId": "czerwony", "password": ""}, http.StatusOK, &joined); err != nil {
		return err
	}

	var hc struct {
		HasSignal      bool    `json:"hasSignal"`
		DistanceMeters float64 `json:"distanceMeters"`
	}
	if err := p.expectStatus("GET", "/api/v1/game/hotcold", joined.Token, nil, http.StatusOK, &hc); err != nil {
		return err
	}
	if !hc.HasSignal {
		return fmt.Errorf("hasSignal=false, want true (both teams have a reporting tracker)")
	}
	if hc.DistanceMeters < 10 || hc.DistanceMeters > 100 {
		return fmt.Errorf("distanceMeters=%.1f, want roughly 44m (~0.0004° latitude apart)", hc.DistanceMeters)
	}
	return nil
}

// checkThermo replaces the preflight game with a thermo one (same
// full-replace reasoning as checkHotCold) and exercises all three
// actions: a range check that should miss, one that should hit, and a
// thermometer round that moves the hunting tracker closer and should
// report "closer". Also checks the escalating penalty (30s, 60s, 90s --
// see thermo.PenaltyStepSeconds) actually accumulates across the three
// queries, and that Stop without a preceding Start is rejected.
func (p *preflight) checkThermo() error {
	name := "Preflight Check " + p.suffix + " (thermo)"
	if err := p.expectStatus("POST", "/api/v1/admin/games", p.adminToken, map[string]string{"name": name, "mode": "thermo"}, http.StatusOK, nil); err != nil {
		return err
	}
	if err := p.expectStatus("POST", "/api/v1/admin/games/current/start", p.adminToken, nil, http.StatusAccepted, nil); err != nil {
		return err
	}
	// czerwony is the seeker (calls the endpoints below); zielony is the
	// hider (the target). Thermo is role-gated -- see requireSeeker in
	// game_handlers.go -- not "any other team" the way hot/cold is.
	if err := p.expectStatus("PUT", "/api/v1/admin/games/current/teams/czerwony", p.adminToken, map[string]string{"role": "seeker"}, http.StatusOK, nil); err != nil {
		return err
	}
	if err := p.expectStatus("PUT", "/api/v1/admin/games/current/teams/zielony", p.adminToken, map[string]string{"role": "hider"}, http.StatusOK, nil); err != nil {
		return err
	}
	if err := p.expectStatus("POST", "/api/v1/admin/games/current/teams/czerwony/trackers", p.adminToken,
		map[string]string{"trackerId": p.seekerTrackerID()}, http.StatusOK, nil); err != nil {
		return err
	}
	if err := p.expectStatus("POST", "/api/v1/admin/games/current/teams/zielony/trackers", p.adminToken,
		map[string]string{"trackerId": p.hiderTrackerID()}, http.StatusOK, nil); err != nil {
		return err
	}
	if err := p.expectStatus("POST", "/api/v1/trackers/"+p.seekerTrackerID()+"/location", p.ingestToken,
		map[string]float64{"lat": preflightLat, "lon": preflightLon}, http.StatusAccepted, nil); err != nil {
		return err
	}
	if err := p.expectStatus("POST", "/api/v1/trackers/"+p.hiderTrackerID()+"/location", p.ingestToken,
		map[string]float64{"lat": preflightLat + 0.0004, "lon": preflightLon}, http.StatusAccepted, nil); err != nil {
		return err
	}

	var joined struct {
		Token string `json:"token"`
	}
	if err := p.expectStatus("POST", "/api/v1/game/join", "",
		map[string]string{"teamId": "czerwony", "password": ""}, http.StatusOK, &joined); err != nil {
		return err
	}
	teamToken := joined.Token

	// A hider's own session must not be able to use these endpoints.
	var hiderJoined struct {
		Token string `json:"token"`
	}
	if err := p.expectStatus("POST", "/api/v1/game/join", "",
		map[string]string{"teamId": "zielony", "password": ""}, http.StatusOK, &hiderJoined); err != nil {
		return err
	}
	resp, _, err := p.do("POST", "/api/v1/game/thermo/range", hiderJoined.Token, map[string]float64{"rangeMeters": 1000})
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusForbidden {
		return fmt.Errorf("range check as a hider: got %d, want 403 -- role gating may be broken", resp.StatusCode)
	}

	// Query 1 (30s): a range too tight to hit (~44m apart, checking 10m).
	var miss struct {
		InRange        bool `json:"inRange"`
		ElapsedSeconds int  `json:"elapsedSeconds"`
	}
	if err := p.expectStatus("POST", "/api/v1/game/thermo/range", teamToken, map[string]float64{"rangeMeters": 10}, http.StatusOK, &miss); err != nil {
		return err
	}
	if miss.InRange {
		return fmt.Errorf("range check at 10m: got inRange=true, want false (~44m apart)")
	}
	if miss.ElapsedSeconds < 30 {
		return fmt.Errorf("elapsedSeconds=%d after 1 query, want >= 30 (first query's penalty)", miss.ElapsedSeconds)
	}

	// Query 2 (60s more, 90s total): a range wide enough to hit.
	var hit struct {
		InRange        bool `json:"inRange"`
		ElapsedSeconds int  `json:"elapsedSeconds"`
	}
	if err := p.expectStatus("POST", "/api/v1/game/thermo/range", teamToken, map[string]float64{"rangeMeters": 100}, http.StatusOK, &hit); err != nil {
		return err
	}
	if !hit.InRange {
		return fmt.Errorf("range check at 100m: got inRange=false, want true (~44m apart)")
	}
	if hit.ElapsedSeconds < miss.ElapsedSeconds+60 {
		return fmt.Errorf("elapsedSeconds=%d after 2 queries, want >= %d (30s + 60s penalty)", hit.ElapsedSeconds, miss.ElapsedSeconds+60)
	}

	// Stop with no Start must be rejected.
	resp, _, err = p.do("POST", "/api/v1/game/thermo/stop", teamToken, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusBadRequest {
		return fmt.Errorf("stop with no start: got %d, want 400", resp.StatusCode)
	}

	// Thermometer round (start is free, stop is query 3: 90s more, 180s
	// total) -- move the hunter closer, then confirm "closer".
	var started struct {
		ElapsedSeconds int `json:"elapsedSeconds"`
	}
	if err := p.expectStatus("POST", "/api/v1/game/thermo/start", teamToken, nil, http.StatusOK, &started); err != nil {
		return err
	}
	if err := p.expectStatus("POST", "/api/v1/trackers/"+p.hiderTrackerID()+"/location", p.ingestToken,
		map[string]float64{"lat": preflightLat + 0.0002, "lon": preflightLon}, http.StatusAccepted, nil); err != nil {
		return err
	}
	var stopped struct {
		Closer         bool `json:"closer"`
		ElapsedSeconds int  `json:"elapsedSeconds"`
	}
	if err := p.expectStatus("POST", "/api/v1/game/thermo/stop", teamToken, nil, http.StatusOK, &stopped); err != nil {
		return err
	}
	if !stopped.Closer {
		return fmt.Errorf("thermometer stop: got closer=false, want true (hunter moved halfway to the target)")
	}
	if stopped.ElapsedSeconds < hit.ElapsedSeconds+90 {
		return fmt.Errorf("elapsedSeconds=%d after 3 queries, want >= %d (30+60+90s penalty)", stopped.ElapsedSeconds, hit.ElapsedSeconds+90)
	}
	return nil
}

// checkLocatoon replaces the preflight game with a locatoon one (same
// full-replace reasoning as checkHotCold/checkThermo, with a short 5s
// power cooldown so this check doesn't need to sleep) and exercises:
// ordinary movement auto-claiming the cell a tracker is standing in, the
// "claim everything nearby" power claiming a burst of cells around a
// team's position, the laser power (fired by a second, independent team,
// so it isn't blocked by the first team's cooldown) claiming a line of
// cells, the shared cooldown rejecting an immediate second power use from
// the team that just used one, and a RoleDisabled team being denied a
// power outright.
func (p *preflight) checkLocatoon() error {
	name := "Preflight Check " + p.suffix + " (locatoon)"
	if err := p.expectStatus("POST", "/api/v1/admin/games", p.adminToken,
		map[string]any{"name": name, "mode": "locatoon", "powerCooldownSeconds": 5}, http.StatusOK, nil); err != nil {
		return err
	}
	if err := p.expectStatus("PUT", "/api/v1/admin/games/current/teams/czerwony", p.adminToken, map[string]string{"role": "seeker"}, http.StatusOK, nil); err != nil {
		return err
	}
	if err := p.expectStatus("PUT", "/api/v1/admin/games/current/teams/zielony", p.adminToken, map[string]string{"role": "seeker"}, http.StatusOK, nil); err != nil {
		return err
	}
	if err := p.expectStatus("POST", "/api/v1/admin/games/current/teams/czerwony/trackers", p.adminToken,
		map[string]string{"trackerId": p.seekerTrackerID()}, http.StatusOK, nil); err != nil {
		return err
	}
	if err := p.expectStatus("POST", "/api/v1/admin/games/current/teams/zielony/trackers", p.adminToken,
		map[string]string{"trackerId": p.hiderTrackerID()}, http.StatusOK, nil); err != nil {
		return err
	}
	if err := p.expectStatus("POST", "/api/v1/trackers/"+p.seekerTrackerID()+"/location", p.ingestToken,
		map[string]float64{"lat": preflightLat, "lon": preflightLon}, http.StatusAccepted, nil); err != nil {
		return err
	}
	// Far enough from czerwony's tracker that the two teams' claims never
	// overlap (which would otherwise just make claimed counts ambiguous,
	// not wrong -- claimUnclaimed already forbids overwriting either way).
	if err := p.expectStatus("POST", "/api/v1/trackers/"+p.hiderTrackerID()+"/location", p.ingestToken,
		map[string]float64{"lat": preflightLat + 0.01, "lon": preflightLon}, http.StatusAccepted, nil); err != nil {
		return err
	}

	var czerwonyJoined, zielonyJoined struct {
		Token string `json:"token"`
	}
	if err := p.expectStatus("POST", "/api/v1/game/join", "",
		map[string]string{"teamId": "czerwony", "password": ""}, http.StatusOK, &czerwonyJoined); err != nil {
		return err
	}
	if err := p.expectStatus("POST", "/api/v1/game/join", "",
		map[string]string{"teamId": "zielony", "password": ""}, http.StatusOK, &zielonyJoined); err != nil {
		return err
	}

	// Ordinary movement auto-claims the cell each tracker is standing in.
	var cells struct {
		Cells []struct {
			Row     int    `json:"row"`
			Col     int    `json:"col"`
			OwnerID string `json:"ownerId"`
		} `json:"cells"`
	}
	if err := p.expectStatus("GET", "/api/v1/locatoon/cells", czerwonyJoined.Token, nil, http.StatusOK, &cells); err != nil {
		return err
	}
	if len(cells.Cells) < 2 {
		return fmt.Errorf("locatoon cells after movement: got %d, want at least 2 (each tracker's own cell should auto-claim)", len(cells.Cells))
	}

	// Claim-area power: a 20m-radius disc is roughly a dozen 10m cells,
	// not just the one the tracker's standing on (see
	// locatoon.PowerRadiusMeters).
	var areaResult struct {
		Claimed               int `json:"claimed"`
		PowerRemainingSeconds int `json:"powerRemainingSeconds"`
	}
	if err := p.expectStatus("POST", "/api/v1/game/locatoon/claim-area", czerwonyJoined.Token, nil, http.StatusOK, &areaResult); err != nil {
		return err
	}
	if areaResult.Claimed < 5 {
		return fmt.Errorf("claim-area power claimed %d cells, want at least 5 (a 20m-radius disc)", areaResult.Claimed)
	}
	if areaResult.PowerRemainingSeconds <= 0 {
		return fmt.Errorf("claim-area power: powerRemainingSeconds=%d, want > 0 (just used, 5s cooldown)", areaResult.PowerRemainingSeconds)
	}

	// Laser power, from the independent zielony team (unaffected by
	// czerwony's cooldown): a 126m line is also roughly a dozen 10m cells
	// (see locatoon.LaserLengthMeters).
	var laserResult struct {
		Claimed               int `json:"claimed"`
		PowerRemainingSeconds int `json:"powerRemainingSeconds"`
	}
	if err := p.expectStatus("POST", "/api/v1/game/locatoon/laser", zielonyJoined.Token,
		map[string]float64{"targetLat": preflightLat + 0.02, "targetLon": preflightLon}, http.StatusOK, &laserResult); err != nil {
		return err
	}
	if laserResult.Claimed < 5 {
		return fmt.Errorf("laser power claimed %d cells, want at least 5 (a 126m line)", laserResult.Claimed)
	}

	// Shared cooldown: czerwony just used claim-area, so laser should be
	// rejected too, immediately.
	resp, _, err := p.do("POST", "/api/v1/game/locatoon/laser", czerwonyJoined.Token,
		map[string]float64{"targetLat": preflightLat + 0.001, "targetLon": preflightLon})
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusTooManyRequests {
		return fmt.Errorf("laser immediately after claim-area: got %d, want 429 -- shared cooldown may be broken", resp.StatusCode)
	}

	// A RoleDisabled team gets no powers either, tracker or not.
	if err := p.expectStatus("PUT", "/api/v1/admin/games/current/teams/niebieski", p.adminToken, map[string]string{"role": "disabled"}, http.StatusOK, nil); err != nil {
		return err
	}
	var niebieskiJoined struct {
		Token string `json:"token"`
	}
	if err := p.expectStatus("POST", "/api/v1/game/join", "",
		map[string]string{"teamId": "niebieski", "password": ""}, http.StatusOK, &niebieskiJoined); err != nil {
		return err
	}
	resp, _, err = p.do("POST", "/api/v1/game/locatoon/claim-area", niebieskiJoined.Token, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusForbidden {
		return fmt.Errorf("claim-area as a disabled team: got %d, want 403 -- role gating may be broken", resp.StatusCode)
	}

	// Admin status should reflect both teams' activity: czerwony used the
	// area power, zielony used the laser -- both should show their claimed
	// cells and the right power kind.
	var adminStatus []struct {
		TeamID        string `json:"teamId"`
		ClaimedCells  int    `json:"claimedCells"`
		LastPowerKind string `json:"lastPowerKind"`
	}
	if err := p.expectStatus("GET", "/api/v1/admin/locatoon/status", p.adminToken, nil, http.StatusOK, &adminStatus); err != nil {
		return err
	}
	byTeam := make(map[string]string)
	claimedCells := make(map[string]int)
	for _, ts := range adminStatus {
		byTeam[ts.TeamID] = ts.LastPowerKind
		claimedCells[ts.TeamID] = ts.ClaimedCells
	}
	if byTeam["czerwony"] != "area" {
		return fmt.Errorf("admin locatoon status: czerwony's lastPowerKind=%q, want \"area\"", byTeam["czerwony"])
	}
	if byTeam["zielony"] != "laser" {
		return fmt.Errorf("admin locatoon status: zielony's lastPowerKind=%q, want \"laser\"", byTeam["zielony"])
	}
	if claimedCells["czerwony"] < 5 || claimedCells["zielony"] < 5 {
		return fmt.Errorf("admin locatoon status: claimedCells czerwony=%d zielony=%d, want both >= 5", claimedCells["czerwony"], claimedCells["zielony"])
	}

	return nil
}

// checkWebSocket dials /ws with the admin token, sends a fresh position
// report, and confirms a matching "position" broadcast arrives -- proves
// the live feed players and the operator dashboard depend on actually
// works end to end through nginx's proxy_pass /ws config, not just that
// the REST API responds.
func (p *preflight) checkWebSocket() error {
	wsURL := strings.Replace(strings.Replace(p.base, "https://", "wss://", 1), "http://", "ws://", 1) +
		"/ws?token=" + url.QueryEscape(p.adminToken)

	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		return fmt.Errorf("dial %s: %w", wsURL, err)
	}
	defer conn.Close()

	msgs := make(chan wsMessage, 8)
	go func() {
		for {
			var m wsMessage
			if err := conn.ReadJSON(&m); err != nil {
				close(msgs)
				return
			}
			msgs <- m
		}
	}()

	// Give the read loop a moment to be registered before triggering the
	// broadcast this check is waiting for.
	time.Sleep(200 * time.Millisecond)
	wsTrackerID := "preflight-ws-" + p.suffix
	if err := p.expectStatus("POST", "/api/v1/trackers/"+wsTrackerID+"/location", p.ingestToken,
		map[string]float64{"lat": preflightLat, "lon": preflightLon}, http.StatusAccepted, nil); err != nil {
		return err
	}

	deadline := time.After(5 * time.Second)
	for {
		select {
		case m, ok := <-msgs:
			if !ok {
				return fmt.Errorf("websocket closed before a matching position update arrived")
			}
			if m.Type != "position" {
				continue
			}
			var data struct {
				TrackerID string `json:"trackerId"`
			}
			if err := json.Unmarshal(m.Data, &data); err == nil && data.TrackerID == wsTrackerID {
				return nil
			}
		case <-deadline:
			return fmt.Errorf("no \"position\" broadcast for %s within 5s", wsTrackerID)
		}
	}
}

type wsMessage struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// requireLoopback refuses a server that isn't on this machine:
// preflight replaces the current game, so pointing it at a deployment in
// use would wipe the live roster. `make smoke` is the deployed check.
// newClient never follows a redirect: requireLoopback vets only the starting
// URL, and a method-preserving redirect (307/308) would carry this
// destructive check's POSTs to wherever it points. A 3xx comes back as the
// response instead, and the check that got it fails.
func newClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func requireLoopback(server string) error {
	u, err := url.Parse(server)
	if err != nil || u.Hostname() == "" {
		return fmt.Errorf("-server %q is not a URL", server)
	}
	host := u.Hostname()
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("-server %s is not on loopback: preflight replaces the current game, so it only runs "+
		"against a local stack. Check a deployment with `make smoke BASE_URL=%s` instead", host, server)
}
