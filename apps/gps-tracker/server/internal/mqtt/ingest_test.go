package mqtt

import (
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

// The MQTT handler goes through api.Server.Ingest, like HTTP.
func newServer(t *testing.T) *api.Server {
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
	if _, err := games.CreateGame("g", game.ModeHotCold, 0); err != nil {
		t.Fatal(err)
	}
	signer := game.NewSigner("s")
	hub := api.NewHub(games, signer)
	go hub.Run()
	return api.NewServer(tracker.NewStore(0), hub, hist, fog.NewStore(), thermo.NewStore(), locatoon.NewStore(), games, signer)
}

var badPayloads = map[string]string{
	"missing lat":   `{"lon":21}`,
	"missing lon":   `{"lat":52}`,
	"null lat":      `{"lat":null,"lon":21}`,
	"null lon":      `{"lat":52,"lon":null}`,
	"lat too big":   `{"lat":90.5,"lon":21}`,
	"lon too small": `{"lat":52,"lon":-180.5}`,
	"string lat":    `{"lat":"52","lon":21}`,
	"not json":      `lat=52`,
	"two objects":   `{"lat":1,"lon":1}{"lat":2,"lon":2}`,
	"trailing ]":    `{"lat":1,"lon":1}]`,
	"trailing text": `{"lat":1,"lon":1} x`,
}

func TestMQTTRejectsBadReportsWithoutSideEffects(t *testing.T) {
	srv := newServer(t)
	for name, body := range badPayloads {
		id := "bad-" + strings.ReplaceAll(name, " ", "-")
		handleLocation(srv, "trackers/"+id+"/location", []byte(strings.Replace(body, "{", `{"team":"zielony",`, 1)))
		if _, ok := srv.Store.Get(id); ok {
			t.Fatalf("%s: stored", name)
		}
		if hist, _ := srv.History.Positions(id, time.Time{}, 0); len(hist) != 0 {
			t.Fatalf("%s: logged", name)
		}
		if _, ok := srv.Games.FindTeamByTracker(id); ok {
			t.Fatalf("%s: hint applied", name)
		}
	}
	if n := srv.Games.AutoAssignAll(); n != 0 {
		t.Fatalf("rejected reports left %d hints", n)
	}
}

func TestMQTTRejectsOversizePayload(t *testing.T) {
	srv := newServer(t)
	body := `{"lat":52,"lon":21}` + strings.Repeat(" ", api.MaxReportBytes)
	handleLocation(srv, "trackers/big/location", []byte(body))
	if _, ok := srv.Store.Get("big"); ok {
		t.Fatal("stored a report over the cap")
	}
}

func TestMQTTAcceptsZeroAndAppliesTheHint(t *testing.T) {
	srv := newServer(t)
	handleLocation(srv, "trackers/tbeam-1/location", []byte(`{"lat":0,"lon":0,"team":"zielony"}`))
	p, ok := srv.Store.Get("tbeam-1")
	if !ok || p.Lat != 0 || p.Lon != 0 {
		t.Fatalf("stored = %+v, %v", p, ok)
	}
	if team, ok := srv.Games.FindTeamByTracker("tbeam-1"); !ok || team.ID != "zielony" {
		t.Fatalf("owner = %+v, %v", team, ok)
	}
	if hist, _ := srv.History.Positions("tbeam-1", time.Time{}, 0); len(hist) != 1 || hist[0].Source != history.SourceMQTT {
		t.Fatalf("history = %+v", hist)
	}
}
