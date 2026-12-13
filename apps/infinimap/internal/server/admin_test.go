package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"infinimap/internal/play"
	"infinimap/internal/world"
)

// The operator API clears a theme or removes a cell, tells open
// pages, and saves the snapshot right away.
func TestAdminRemovesAThemeAndACell(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	w := world.New("Medieval", 100)
	g := &play.Game{World: w, Hub: play.NewHub(10), Log: log}
	set := func(path string, x, y int) {
		p, _ := world.ParsePath(path)
		if err := w.Set(p, world.Coord{X: x, Y: y}, world.Cell{Name: "Mill", By: "nick"}); err != nil {
			t.Fatal(err)
		}
	}
	set("", 1, 1)
	set("1,1", 0, 0)
	set("1,1/0,0", 2, 2)
	inner, _ := world.ParsePath("1,1")
	if err := w.SetTheme(inner, "Rude words", "nick"); err != nil {
		t.Fatal(err)
	}
	saves := 0
	admin := &Admin{Game: g, Log: log, Save: func() error { saves++; return nil }}
	ts := httptest.NewServer(admin.Handler())
	defer ts.Close()

	worldEvents, stopW, _ := g.Hub.Subscribe("")
	defer stopW()
	innerEvents, stopI, _ := g.Hub.Subscribe("1,1")
	defer stopI()
	deepEvents, stopD, _ := g.Hub.Subscribe("1,1/0,0")
	defer stopD()

	call := func(method, query string) (int, map[string]any) {
		req, _ := http.NewRequest(method, ts.URL+query, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return resp.StatusCode, body
	}

	if code, b := call("GET", "/admin/map?path=1,1"); code != 200 || b["theme"] != "Rude words" || b["cells"] != float64(1) {
		t.Fatalf("GET map: %d %v", code, b)
	}
	if code, _ := call("DELETE", "/admin/theme?path="); code != http.StatusBadRequest {
		t.Fatalf("the world's theme: %d, want 400", code)
	}
	if code, b := call("DELETE", "/admin/theme?path=1,1"); code != 200 || b["cleared"] != "Rude words" || b["saved"] != true {
		t.Fatalf("clear theme: %d %v", code, b)
	}
	if ev := next(t, innerEvents); ev.Type != "theme" {
		t.Fatalf("inner map watchers got %+v, want a theme event", ev)
	}
	if code, _ := call("DELETE", "/admin/theme?path=1,1"); code != http.StatusNotFound {
		t.Fatalf("clearing again: %d, want 404", code)
	}

	if code, _ := call("DELETE", "/admin/cell?path=&x=a&y=1"); code != http.StatusBadRequest {
		t.Fatalf("bad x: %d", code)
	}
	if code, _ := call("DELETE", "/admin/cell?path=1,1&x=11&y=0"); code != http.StatusBadRequest {
		t.Fatalf("outside an inner map: %d", code)
	}
	if code, b := call("DELETE", "/admin/cell?path=&x=1&y=1"); code != 200 || b["removed"] != float64(3) || b["name"] != "Mill" {
		t.Fatalf("remove cell: %d %v", code, b)
	}
	if ev := next(t, worldEvents); ev.Type != "removed" {
		t.Fatalf("world watchers got %+v, want removed", ev)
	}
	for name, ch := range map[string]<-chan play.Event{"1,1": innerEvents, "1,1/0,0": deepEvents} {
		if ev := next(t, ch); ev.Type != "reset" {
			t.Fatalf("watchers of %s got %+v, want reset", name, ev)
		}
	}
	if code, _ := call("DELETE", "/admin/cell?path=&x=1&y=1"); code != http.StatusNotFound {
		t.Fatalf("removing again: %d, want 404", code)
	}
	if w.Count() != 0 || saves != 2 {
		t.Fatalf("count %d, saves %d", w.Count(), saves)
	}
}

// next returns the next event that isn't the initial queue snapshot.
func next(t *testing.T, ch <-chan play.Event) play.Event {
	t.Helper()
	timeout := time.After(time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Type == "queue" {
				continue
			}
			return ev
		case <-timeout:
			t.Fatal("no event")
		}
	}
}
