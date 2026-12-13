package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"infinimap/internal/play"
	"infinimap/internal/settings"
	"infinimap/internal/world"
)

type model struct{ block chan struct{} }

func (m *model) Options(ctx context.Context, _ string) ([]world.Option, error) {
	if m.block != nil {
		select {
		case <-m.block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return []world.Option{{Name: "Old Mill", Emoji: "🌾", Color: "wood", Weight: 3},
		{Name: "Pond", Emoji: "🦆", Color: "water", Weight: 1}}, nil
}

func setup(t *testing.T, m *model) (*httptest.Server, *play.Game) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	g := &play.Game{World: world.New("Medieval", 1000), Queue: play.NewQueue(30), Hub: play.NewHub(10),
		Model: m, Log: log, Timeout: 5 * time.Second, Rand: rand.New(rand.NewPCG(1, 1))}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go g.Run(ctx)
	s := &Server{Game: g, Static: fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}}, Log: log}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts, g
}

func do(t *testing.T, method, url, body, client string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if client != "" {
		req.Header.Set("X-Client-Id", client)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var v map[string]any
	json.NewDecoder(resp.Body).Decode(&v)
	return resp.StatusCode, v
}

func waitCell(t *testing.T, url string) map[string]any {
	t.Helper()
	for range 100 {
		if code, v := do(t, "GET", url, "", ""); code == 200 {
			return v
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no cell at %s", url)
	return nil
}

// chooseFirst waits until the client's choice on the cell is open, then
// picks option 0.
func chooseFirst(t *testing.T, base, path string, x, y int, client string) {
	t.Helper()
	for range 200 {
		_, m := do(t, "GET", base+"/api/map?path="+path+"&x=-20&y=-20&w=40&h=40", "", client)
		for _, c := range m["choosing"].([]any) {
			c := c.(map[string]any)
			if int(c["x"].(float64)) == x && int(c["y"].(float64)) == y && c["options"] != nil {
				body := fmt.Sprintf(`{"path":%q,"x":%d,"y":%d,"index":0}`, path, x, y)
				if code, v := do(t, "POST", base+"/api/choose", body, client); code != 200 {
					t.Fatalf("choose: %d %v", code, v)
				}
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no choice opened at %s %d:%d", path, x, y)
}

func TestClickFlow(t *testing.T) {
	ts, _ := setup(t, &model{})

	code, v := do(t, "POST", ts.URL+"/api/click", `{"path":"","x":2,"y":-1,"hint":"a mill","nick":"ana"}`, "client-0001")
	if code != 202 {
		t.Fatalf("click: %d %v", code, v)
	}
	// Another browser sees the cell being chosen, without the options, and
	// can't choose for the clicker.
	for range 200 {
		_, m := do(t, "GET", ts.URL+"/api/map?path=&x=0&y=-5&w=10&h=10", "", "client-0009")
		if ch := m["choosing"].([]any); len(ch) == 1 {
			if ch[0].(map[string]any)["options"] != nil {
				t.Error("others must not get the options")
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code, _ := do(t, "POST", ts.URL+"/api/choose", `{"path":"","x":2,"y":-1,"index":0}`, "client-0009"); code != 403 {
		t.Errorf("choosing someone else's cell: %d", code)
	}
	chooseFirst(t, ts.URL, "", 2, -1, "client-0001")
	c := waitCell(t, ts.URL+"/api/cell?path=&x=2&y=-1")
	cell := c["cell"].(map[string]any)
	if cell["by"] != "ana" || c["can_open"] != true || c["inner_path"] != "2,-1" {
		t.Errorf("cell %v", c)
	}

	code, v = do(t, "GET", ts.URL+"/api/map?path=&x=0&y=-5&w=10&h=10", "", "")
	if code != 200 || len(v["cells"].([]any)) != 1 || v["opened"] != true {
		t.Errorf("map: %d %v", code, v)
	}

	// The inner map opens; its theme can be set once.
	if code, v := do(t, "POST", ts.URL+"/api/theme", `{"path":"2,-1","theme":"windmills","nick":"bo"}`, ""); code != 200 {
		t.Errorf("theme: %d %v", code, v)
	}
	if code, _ := do(t, "POST", ts.URL+"/api/theme", `{"path":"2,-1","theme":"other"}`, ""); code != 409 {
		t.Errorf("second theme: %d", code)
	}
	code, v = do(t, "GET", ts.URL+"/api/map?path=2,-1", "", "")
	if code != 200 || v["theme"] != "windmills" || v["opened"] != true {
		t.Errorf("inner map: %v", v)
	}
	trail := v["trail"].([]any)
	if len(trail) != 1 || trail[0].(map[string]any)["name"] == "" {
		t.Errorf("trail %v", trail)
	}
	if code, _ := do(t, "POST", ts.URL+"/api/click", `{"path":"2,-1","x":9,"y":9}`, "client-0001"); code != 202 {
		t.Errorf("inner click: %d", code)
	}
	chooseFirst(t, ts.URL, "2,-1", 9, 9, "client-0001")
	waitCell(t, ts.URL+"/api/cell?path=2,-1&x=9&y=9")
}

func TestClickRefusals(t *testing.T) {
	m := &model{block: make(chan struct{})}
	ts, _ := setup(t, m)
	defer close(m.block)

	for body, want := range map[string]int{
		`{"path":"9,9","x":0,"y":0}`:                                       409, // unopened inner map
		`{"path":"","x":0,"y":0,"hint":"` + strings.Repeat("h", 61) + `"}`: 400,
		`{"path":"x","x":0,"y":0}`:                                         400,
		`{"path":"1,1/2,2/3,3/4,4/5,5","x":0,"y":0}`:                       400,
		`{"path":"","x":0,"y":0,"extra":1}`:                                400,
	} {
		if code, v := do(t, "POST", ts.URL+"/api/click", body, "client-0002"); code != want {
			t.Errorf("%s: %d %v, want %d", body, code, v, want)
		}
	}

	// Two pending per browser; the third is refused, another browser may go on.
	for i, want := range []int{202, 202, 429} {
		body := `{"path":"","x":` + string(rune('0'+i)) + `,"y":0}`
		if code, v := do(t, "POST", ts.URL+"/api/click", body, "client-0003"); code != want {
			t.Errorf("click %d: %d %v", i, code, v)
		}
	}
	code, v := do(t, "POST", ts.URL+"/api/click", `{"path":"","x":0,"y":0}`, "client-0004")
	if code != 202 || v["joined"] != true {
		t.Errorf("same cell from another browser joins: %d %v", code, v)
	}
	code, v = do(t, "GET", ts.URL+"/api/map?path=&x=0&y=0&w=5&h=5", "", "")
	if q := v["queue"].([]any); len(q) != 2 {
		t.Errorf("queue %v", q)
	}
	if code, _ := do(t, "GET", ts.URL+"/api/map?path=&x=0&y=0&w=100&h=100", "", ""); code != 400 {
		t.Errorf("too large: %d", code)
	}
}

func TestUserInputOff(t *testing.T) {
	defer settings.Use(settings.Default)
	s := settings.Default
	s.UserInput = false
	settings.Use(s)
	ts, _ := setup(t, &model{})
	if code, _ := do(t, "POST", ts.URL+"/api/click", `{"path":"","x":0,"y":0,"hint":"a castle"}`, "client-0010"); code != 400 {
		t.Errorf("hint with user input off: %d", code)
	}
	if code, _ := do(t, "POST", ts.URL+"/api/click", `{"path":"","x":0,"y":0,"nick":"ana"}`, "client-0010"); code != 202 {
		t.Fatalf("click without a hint: %d", code)
	}
	chooseFirst(t, ts.URL, "", 0, 0, "client-0010")
	c := waitCell(t, ts.URL+"/api/cell?path=&x=0&y=0")
	if c["cell"].(map[string]any)["by"] != nil {
		t.Errorf("the nickname must be dropped: %v", c)
	}
	// Region themes have their own switch: on, a theme is taken even with
	// user input off (the nickname is still dropped).
	if code, _ := do(t, "POST", ts.URL+"/api/theme", `{"path":"0,0","theme":"smugglers","nick":"ana"}`, ""); code != 200 {
		t.Errorf("theme with user input off, themes on: %d", code)
	}
	if _, c := do(t, "GET", ts.URL+"/api/cell?path=&x=0&y=0", "", ""); c["inner_theme"] != "smugglers" || c["inner_theme_by"] != "" {
		t.Errorf("theme or its nickname: %v", c)
	}
	_, cfg := do(t, "GET", ts.URL+"/api/config", "", "")
	if cfg["user_input"] != false || cfg["region_themes"] != true {
		t.Errorf("config: %v", cfg)
	}
}

func TestRegionThemesOff(t *testing.T) {
	defer settings.Use(settings.Default)
	s := settings.Default
	s.RegionThemes = false
	settings.Use(s)
	ts, _ := setup(t, &model{})
	do(t, "POST", ts.URL+"/api/click", `{"path":"","x":0,"y":0}`, "client-0011")
	chooseFirst(t, ts.URL, "", 0, 0, "client-0011")
	waitCell(t, ts.URL+"/api/cell?path=&x=0&y=0")
	if code, _ := do(t, "POST", ts.URL+"/api/theme", `{"path":"0,0","theme":"x"}`, ""); code != 403 {
		t.Errorf("theme with region themes off: %d", code)
	}
	if _, cfg := do(t, "GET", ts.URL+"/api/config", "", ""); cfg["region_themes"] != false {
		t.Errorf("config: %v", cfg)
	}
}

func TestEvents(t *testing.T) {
	ts, _ := setup(t, &model{})
	resp, err := http.Get(ts.URL + "/api/events?path=")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	lines := make(chan string, 100)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	expect := func(prefix string) string {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case l := <-lines:
				if strings.HasPrefix(l, prefix) {
					return l
				}
			case <-deadline:
				t.Fatalf("no line starting %q", prefix)
			}
		}
	}
	expect("event: queue") // the snapshot on connect
	do(t, "POST", ts.URL+"/api/click", `{"path":"","x":7,"y":7}`, "client-0005")
	expect("event: choosing")
	do(t, "POST", ts.URL+"/api/choose", `{"path":"","x":7,"y":7,"index":0}`, "client-0005")
	expect("event: cell")
	if d := expect("data: "); !strings.Contains(d, `"x":7`) {
		t.Errorf("cell data %s", d)
	}
}

func TestConfigAndHeaders(t *testing.T) {
	ts, _ := setup(t, &model{})
	resp, err := http.Get(ts.URL + "/api/config")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var c map[string]any
	json.NewDecoder(resp.Body).Decode(&c)
	if c["world_theme"] != "Medieval" || len(c["palette"].([]any)) != 16 || c["inner_size"].(float64) != 10 {
		t.Errorf("config %v", c)
	}
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Error("no CSP")
	}
	// The portfolio reads the config cross-origin; nothing else opens up.
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("config CORS %q", got)
	}
	r2, err := http.Get(ts.URL + "/api/map?path=&x=0&y=0&w=1&h=1")
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	if got := r2.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("map CORS %q", got)
	}
}

func TestClean(t *testing.T) {
	if s, ok := clean("  a\x00b\nc  ", 10); s != "abc" || !ok {
		t.Errorf("clean = %q %v", s, ok)
	}
	if _, ok := clean(strings.Repeat("é", 61), 60); ok {
		t.Error("61 characters must be too long")
	}
}
