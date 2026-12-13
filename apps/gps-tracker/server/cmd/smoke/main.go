// Command smoke checks that a running gps-tracker deployment works end to
// end: admin login, a position POSTed for a throwaway tracker, and that same
// position read back over REST and over the WebSocket. It exits non-zero on
// the first failure.
//
// Unlike cmd/preflight it creates no game and changes no setup, so it is
// safe against a deployment that is in use. The throwaway tracker
// ("smoke-<unix time>") belongs to no team, so no player sees it; admins see
// its pin until PIN_TTL expires it.
//
// Credentials come from the environment, never from argv (anyone on the
// host can read argv):
//
//	SMOKE_ADMIN_PASSWORD  required
//	SMOKE_INGEST_TOKEN    the server's INGEST_TOKEN, if it has one
//
// Usage: go run ./cmd/smoke -base-url https://gps.home.example.com
// (or BASE_URL in the environment; `make smoke BASE_URL=…` passes it).
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

type position struct {
	TrackerID string  `json:"trackerId"`
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
}

func main() {
	baseURL := flag.String("base-url", os.Getenv("BASE_URL"), "deployment base URL, e.g. https://gps.home.example.com (default $BASE_URL)")
	timeout := flag.Duration("timeout", 10*time.Second, "timeout for each step")
	flag.Parse()

	adminPassword := os.Getenv("SMOKE_ADMIN_PASSWORD")
	if *baseURL == "" || adminPassword == "" {
		fmt.Fprintln(os.Stderr, "smoke: set -base-url (or BASE_URL) and SMOKE_ADMIN_PASSWORD")
		os.Exit(2)
	}
	s := &smoke{
		base:        strings.TrimRight(*baseURL, "/"),
		client:      &http.Client{Timeout: *timeout},
		timeout:     *timeout,
		ingestToken: os.Getenv("SMOKE_INGEST_TOKEN"),
	}
	if err := s.run(adminPassword); err != nil {
		fmt.Fprintf(os.Stderr, "FAIL %v\n", err)
		os.Exit(1)
	}
	fmt.Println("smoke: all checks passed")
}

type smoke struct {
	base        string
	client      *http.Client
	timeout     time.Duration
	ingestToken string
}

func (s *smoke) run(adminPassword string) error {
	var login struct {
		Token string `json:"token"`
	}
	if err := s.call("POST", "/api/v1/admin/login", "", map[string]string{"password": adminPassword}, http.StatusOK, &login); err != nil {
		return fmt.Errorf("admin login: %w", err)
	}
	if login.Token == "" {
		return fmt.Errorf("admin login: no token in the response")
	}
	pass("admin login")

	// Subscribe before posting, so the broadcast can't be missed.
	ws, err := s.dialWS(login.Token)
	if err != nil {
		return fmt.Errorf("websocket: %w", err)
	}
	defer ws.Close()
	pass("websocket connected")

	want := position{
		TrackerID: fmt.Sprintf("smoke-%d", time.Now().Unix()),
		// Null Island plus a little: obviously not a real tracker.
		Lat: 0.001 * float64(time.Now().Unix()%1000),
		Lon: 0.002,
	}
	if err := s.call("POST", "/api/v1/trackers/"+want.TrackerID+"/location", s.ingestToken,
		map[string]float64{"lat": want.Lat, "lon": want.Lon}, http.StatusAccepted, nil); err != nil {
		return fmt.Errorf("post position: %w", err)
	}
	pass("position posted for " + want.TrackerID)

	var got position
	if err := s.call("GET", "/api/v1/trackers/"+want.TrackerID, login.Token, nil, http.StatusOK, &got); err != nil {
		return fmt.Errorf("read back over REST: %w", err)
	}
	if !same(got, want) {
		return fmt.Errorf("read back over REST: got %+v, want %+v", got, want)
	}
	pass("position read back over REST")

	if err := s.awaitPosition(ws, want); err != nil {
		return fmt.Errorf("read back over websocket: %w", err)
	}
	pass("position received over websocket")
	return nil
}

func (s *smoke) call(method, path, token string, body any, wantStatus int, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, s.base+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != wantStatus {
		return fmt.Errorf("%s %s: status %d, want %d: %s", method, path, resp.StatusCode, wantStatus, strings.TrimSpace(string(data)))
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("%s %s: decode: %w", method, path, err)
		}
	}
	return nil
}

func (s *smoke) dialWS(token string) (*websocket.Conn, error) {
	u, err := url.Parse(s.base)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	default:
		return nil, fmt.Errorf("base URL scheme %q is not http or https", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/ws"
	u.RawQuery = url.Values{"token": {token}}.Encode()
	d := websocket.Dialer{HandshakeTimeout: s.timeout}
	c, resp, err := d.Dial(u.String(), nil)
	if err != nil {
		if resp != nil {
			return nil, fmt.Errorf("status %d: %w", resp.StatusCode, err)
		}
		return nil, err
	}
	return c, nil
}

// awaitPosition reads messages until a "position" for want.TrackerID
// arrives, skipping every other message, or the timeout passes.
func (s *smoke) awaitPosition(c *websocket.Conn, want position) error {
	if err := c.SetReadDeadline(time.Now().Add(s.timeout)); err != nil {
		return err
	}
	for {
		var msg struct {
			Type string   `json:"type"`
			Data position `json:"data"`
		}
		if err := c.ReadJSON(&msg); err != nil {
			return fmt.Errorf("no position for %s: %w", want.TrackerID, err)
		}
		if msg.Type != "position" || msg.Data.TrackerID != want.TrackerID {
			continue
		}
		if !same(msg.Data, want) {
			return fmt.Errorf("got %+v, want %+v", msg.Data, want)
		}
		return nil
	}
}

func same(a, b position) bool {
	return a.TrackerID == b.TrackerID && math.Abs(a.Lat-b.Lat) < 1e-9 && math.Abs(a.Lon-b.Lon) < 1e-9
}

func pass(step string) { fmt.Println("ok  ", step) }
