package main

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gps-tracker-server/internal/api"
	"gps-tracker-server/internal/fog"
	"gps-tracker-server/internal/game"
	"gps-tracker-server/internal/history"
	"gps-tracker-server/internal/locatoon"
	"gps-tracker-server/internal/thermo"
	"gps-tracker-server/internal/tracker"
)

// TestSmokeLeavesAnActiveGameAlone is the plan's guarantee: `make smoke`
// replaced the destructive preflight-prod as the check for a deployment in
// use, so it must not touch the game. A started fixture game with roles and
// tracker rosters must keep its ID, lifecycle, roles and assignments, in
// memory and on disk, and the smoke tracker must end up on no team.
func TestSmokeLeavesAnActiveGameAlone(t *testing.T) {
	dir := t.TempDir()
	hist, err := history.Open(filepath.Join(dir, "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer hist.Close()
	gamePath := filepath.Join(dir, "game.db")
	games, err := game.Open(gamePath)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := games.CreateGame("live session", game.ModeHotCold, 0); err != nil {
		t.Fatal(err)
	}
	for team, role := range map[string]string{"czerwony": game.RoleSeeker, "zielony": game.RoleHider} {
		if _, err := games.UpdateTeam(team, func(tm *game.Team) { tm.Role = role }); err != nil {
			t.Fatal(err)
		}
	}
	for team, trk := range map[string]string{"czerwony": "tbeam-1", "zielony": "tbeam-2"} {
		if _, err := games.AssignTracker(team, trk); err != nil {
			t.Fatal(err)
		}
	}
	if err := games.Start(); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, games)

	signer := game.NewSigner("test-secret")
	hub := api.NewHub(games, signer)
	go hub.Run()
	srv := api.NewServer(tracker.NewStore(time.Hour), hub, hist, fog.NewStore(), thermo.NewStore(),
		locatoon.NewStore(), games, signer)
	srv.AdminPassword = "admin-pw"
	ts := httptest.NewServer(api.NewRouter(srv, "ingest-token"))
	defer ts.Close()

	s := &smoke{base: ts.URL, client: ts.Client(), timeout: 5 * time.Second, ingestToken: "ingest-token"}
	if err := s.run("admin-pw"); err != nil {
		t.Fatalf("smoke against a healthy server: %v", err)
	}

	if after := snapshot(t, games); after != before {
		t.Fatalf("smoke changed the game in memory:\nbefore %s\nafter  %s", before, after)
	}
	cur, _ := games.CurrentGame()
	for _, tm := range cur.Teams {
		for _, id := range tm.TrackerIDs {
			if strings.HasPrefix(id, "smoke-") {
				t.Fatalf("smoke tracker %s landed on team %s", id, tm.ID)
			}
		}
	}

	// And on disk: reopen the database the server wrote.
	if err := games.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := game.Open(gamePath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if after := snapshot(t, reopened); after != before {
		t.Fatalf("smoke changed the stored game:\nbefore %s\nafter  %s", before, after)
	}
}

// snapshot is what says must not change: the game's ID, status and
// lifecycle times, and each team's role and tracker roster.
func snapshot(t *testing.T, games *game.Store) string {
	t.Helper()
	g, ok := games.CurrentGame()
	if !ok {
		t.Fatal("no current game")
	}
	type team struct {
		ID, Role string
		Trackers []string
	}
	s := struct {
		ID, Status     string
		Created        time.Time
		Started, Ended *time.Time
		Teams          []team
	}{ID: g.ID, Status: g.Status, Created: g.CreatedAt, Started: g.StartedAt, Ended: g.EndedAt}
	for _, tm := range g.Teams {
		s.Teams = append(s.Teams, team{tm.ID, tm.Role, append([]string(nil), tm.TrackerIDs...)})
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
