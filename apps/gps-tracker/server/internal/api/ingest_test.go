package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// Both transports share one path. These are the payloads both
// must reject with no side effects; ingest_test in internal/mqtt runs the
// same list through the MQTT handler.
var badReports = map[string]string{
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

func TestHTTPIngestRejectsBadReportsWithoutSideEffects(t *testing.T) {
	f := newFixture(t, "")
	for name, body := range badReports {
		id := "bad-" + strings.ReplaceAll(name, " ", "-")
		rec := f.do(t, http.MethodPost, "/api/v1/trackers/"+id+"/location", "",
			strings.Replace(body, "{", `{"team":"`+teamB+`",`, 1))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400", name, rec.Code)
		}
		if _, ok := f.srv.Store.Get(id); ok {
			t.Fatalf("%s: stored", name)
		}
		if hist, _ := f.srv.History.Positions(id, time.Time{}, 0); len(hist) != 0 {
			t.Fatalf("%s: logged to history", name)
		}
		if _, ok := f.games.FindTeamByTracker(id); ok {
			t.Fatalf("%s: the team hint was applied", name)
		}
	}
	if n := f.games.AutoAssignAll(); n != 0 {
		t.Fatalf("rejected reports left %d hints behind", n)
	}
}

// A body over the cap is refused whole: a valid report followed by padding
// and garbage past 64 KiB must not be accepted as its prefix.
func TestHTTPIngestRejectsOversizeBody(t *testing.T) {
	f := newFixture(t, "")
	body := `{"lat":52,"lon":21}` + strings.Repeat(" ", MaxReportBytes) + "garbage"
	rec := f.do(t, http.MethodPost, "/api/v1/trackers/big/location", "", body)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d, want 413", rec.Code)
	}
	if _, ok := f.srv.Store.Get("big"); ok {
		t.Fatal("stored")
	}
}

func TestHTTPIngestAcceptsZeroCoordinates(t *testing.T) {
	f := newFixture(t, "")
	rec := f.do(t, http.MethodPost, "/api/v1/trackers/null-island/location", "", `{"lat":0,"lon":0}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if p, ok := f.srv.Store.Get("null-island"); !ok || p.Lat != 0 || p.Lon != 0 {
		t.Fatalf("stored = %+v, %v", p, ok)
	}
}

// The first report of a new device carries its team hint; that very first
// position must reach the team, so the hint is applied before the broadcast.
func TestFirstHintedReportReachesItsTeam(t *testing.T) {
	f := newFixture(t, "")
	ts := httptest.NewServer(f.handler)
	defer ts.Close()
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/ws?token="+f.teamBTok, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	waitClients(t, f, 1)

	for i := 0; i < 20; i++ {
		id := "new-device-" + string(rune('a'+i))
		rec := f.do(t, http.MethodPost, "/api/v1/trackers/"+id+"/location", "",
			`{"lat":52.1,"lon":21.1,"team":"`+teamB+`"}`)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("status %d", rec.Code)
		}
		if got := nextPosition(t, c); got != id {
			t.Fatalf("team B's first position for %s: got %q", id, got)
		}
	}
}

func waitClients(t *testing.T, f *fixture, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		f.hub.mu.RLock()
		got := len(f.hub.clients)
		f.hub.mu.RUnlock()
		if got == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d clients registered, want %d", got, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
