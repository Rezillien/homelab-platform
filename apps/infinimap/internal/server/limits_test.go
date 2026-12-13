package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"infinimap/internal/settings"
)

func TestClientIP(t *testing.T) {
	for _, tc := range []struct {
		name string
		hops int
		xff  []string
		want string
	}{
		{"no proxies trusted: the connection", 0, []string{"198.51.100.66"}, "10.42.0.9"},
		{"public path: edge, then the cluster Traefik", 2, []string{"203.0.113.7, 10.42.1.5"}, "203.0.113.7"},
		{"a spoofed entry left of the real one is ignored", 2, []string{"198.51.100.66, 203.0.113.7, 10.42.1.5"}, "203.0.113.7"},
		{"LAN path: one proxy wrote the header", 2, []string{"10.20.88.20"}, "10.20.88.20"},
		{"split over two header lines", 2, []string{"203.0.113.7", "10.42.1.5"}, "203.0.113.7"},
		{"one hop", 1, []string{"198.51.100.66, 10.20.88.20"}, "10.20.88.20"},
		{"IPv6", 1, []string{"2001:db8::1"}, "2001:db8::1"},
		{"garbage: the connection", 1, []string{"not-an-ip"}, "10.42.0.9"},
		{"no header: the connection", 2, nil, "10.42.0.9"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = "10.42.0.9:51234"
		for _, v := range tc.xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		if got := (&Server{TrustedHops: tc.hops}).clientIP(r); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestRestingResponse(t *testing.T) {
	defer settings.Use(settings.Default)
	s := settings.Default
	s.CellsPerHour = 1
	settings.Use(s)
	ts, g := setup(t, &model{})
	if code, _ := do(t, "POST", ts.URL+"/api/click", `{"path":"","x":0,"y":0}`, "client-0001"); code != 202 {
		t.Fatalf("first click: %d", code)
	}
	chooseFirst(t, ts.URL, "", 0, 0, "client-0001")
	code, body := do(t, "POST", ts.URL+"/api/click", `{"path":"","x":1,"y":0}`, "client-0002")
	if code != http.StatusTooManyRequests || body["resting_s"].(float64) < 3500 {
		t.Fatalf("click past the budget: %d %v", code, body)
	}
	_, cfg := do(t, "GET", ts.URL+"/api/config", "", "")
	if cfg["resting_s"].(float64) < 3500 || cfg["cells_per_hour"].(float64) != 1 {
		t.Errorf("config: %v", cfg)
	}
	if g.Budget.Used() != 1 {
		t.Errorf("budget used %d", g.Budget.Used())
	}
}

func TestPerIPOverHTTP(t *testing.T) {
	defer settings.Use(settings.Default)
	s := settings.Default
	s.PerIP = settings.PerIP{Pending: 10, ClicksPerMinute: 2, Streams: 1}
	settings.Use(s)
	ts, _ := setup(t, &model{block: make(chan struct{})})
	// Two browsers on one address share its limit.
	for i, client := range []string{"client-0001", "client-0002"} {
		if code, _ := do(t, "POST", ts.URL+"/api/click", `{"path":"","x":`+string(rune('0'+i))+`,"y":0}`, client); code != 202 {
			t.Fatalf("click %d: %d", i, code)
		}
	}
	if code, body := do(t, "POST", ts.URL+"/api/click", `{"path":"","x":5,"y":0}`, "client-0003"); code != 429 {
		t.Errorf("third click in a minute: %d %v", code, body)
	}
	// One stream per address.
	resp, err := http.Get(ts.URL + "/api/events?path=")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if code, _ := do(t, "GET", ts.URL+"/api/events?path=", "", ""); code != 429 {
		t.Errorf("second stream: %d", code)
	}
}

func TestBlockedWords(t *testing.T) {
	ts, _ := setup(t, &model{})
	do(t, "POST", ts.URL+"/api/click", `{"path":"","x":0,"y":0}`, "client-0001")
	chooseFirst(t, ts.URL, "", 0, 0, "client-0001")
	waitCell(t, ts.URL+"/api/cell?path=&x=0&y=0")
	code, body := do(t, "POST", ts.URL+"/api/theme", `{"path":"0,0","theme":"k u r w a land"}`, "")
	if code != 400 || body["error"] == nil {
		t.Errorf("blocked theme: %d %v", code, body)
	}
	if code, _ := do(t, "POST", ts.URL+"/api/theme", `{"path":"0,0","theme":"Scunthorpe docks"}`, ""); code != 200 {
		t.Errorf("an innocent theme: %d", code)
	}
	if code, _ := do(t, "POST", ts.URL+"/api/click", `{"path":"","x":1,"y":0,"hint":"sh1t"}`, "client-0002"); code != 400 {
		t.Errorf("blocked hint: %d", code)
	}
	if code, _ := do(t, "POST", ts.URL+"/api/click", `{"path":"","x":1,"y":0,"nick":"fuuuck"}`, "client-0002"); code != 400 {
		t.Errorf("blocked nickname: %d", code)
	}
}
