package gen

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"infinimap/internal/world"
)

func TestSchemaIsJSON(t *testing.T) {
	var v map[string]any
	if err := json.Unmarshal(Schema(), &v); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(Schema()), `"royal"`) {
		t.Error("palette missing from the schema")
	}
}

func TestPrompt(t *testing.T) {
	ctx := world.Context{
		WorldTheme: "Medieval",
		Ancestors:  []world.Ancestor{{Name: "Oakford", Emoji: "🏘️"}},
		MapTheme:   "busy river port",
	}
	ctx.Neighbours[0][2] = &world.Placed{Name: "Dock", Emoji: "🛶"}
	ctx.Neighbours[1][0] = &world.Placed{Name: "Rope Maker", Emoji: "🪢"}
	got := Prompt(ctx, "something smelly")
	for _, want := range []string{
		"World theme: Medieval",
		"Where: World › Oakford 🏘️",
		"Region theme: busy river port",
		"inside of Oakford: a 10×10 map",
		"  . | . | Dock 🛶\n",
		"  Rope Maker 🪢 | N | .\n",
		"  . | . | .\n",
		`Player's hint: "something smelly"`,
		"inside of one world cell: one cell is a place",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}

	world0 := Prompt(world.Context{WorldTheme: "Medieval"}, "")
	if sys := SystemMessage(); !strings.Contains(world0, "This is the world map") ||
		!strings.Contains(sys, "fire: forges") || strings.Contains(sys, "{{PALETTE}}") ||
		!strings.HasSuffix(sys, compactRule) {
		t.Errorf("scale, palette or compact rule missing:\n%s\n%s", world0, sys)
	}
	if strings.Contains(world0, "Where:") || strings.Contains(world0, "hint") || !strings.Contains(world0, "  . | N | .\n") {
		t.Errorf("world-level prompt:\n%s", world0)
	}
}

func TestParse(t *testing.T) {
	opts, err := Parse(`{"options":[
	  {"name":"Mill","emoji":"🌾","color":"wood","weight":6},
	  {"name":"Mill","emoji":"🌾","color":"wood","weight":2},
	  {"name":"Old Mill","emoji":"🌾","color":"wood","weight":5},
	  {"name":"Gilded-Grove","emoji":"🌳","color":"forest","weight":5},
	  {"name":"GildedGrove","emoji":"🌳","color":"forest","weight":5},
	  {"name":"mill","emoji":"🌾","color":"wood","weight":5},
	  {"name":"Bog","emoji":"","color":"earth","weight":3},
	  {"name":"Ford","emoji":"🌊","color":"blue","weight":3},
	  {"name":"Shrine","emoji":"⛩️","color":"gold","weight":11},
	  {"name":"Ferry,Dock","emoji":"⛴️","color":"water","weight":3},
	  {"name":"Fox's","emoji":"🦊","color":"forest","weight":4}]}`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, o := range opts {
		names = append(names, o.Name)
	}
	if strings.Join(names, ",") != "Mill,Fox's" {
		t.Errorf("kept %v; want only valid, one-word, non-duplicate names", names)
	}
	if _, err := Parse(`{"options":[]}`); err == nil {
		t.Error("no options must be an error")
	}
	if _, err := Parse(`not json`); err == nil {
		t.Error("bad JSON must be an error")
	}
}

func TestPick(t *testing.T) {
	opts := []world.Option{{Name: "A", Weight: 1}, {Name: "B", Weight: 3}, {Name: "C", Weight: 6}}
	r := rand.New(rand.NewPCG(1, 2))
	count := map[string]int{}
	for range 10000 {
		chosen, rest := Pick(opts, r)
		count[chosen.Name]++
		if len(rest) != 2 {
			t.Fatalf("rest = %v", rest)
		}
		for _, o := range rest {
			if o.Name == chosen.Name {
				t.Fatal("the chosen option is in the rest")
			}
		}
	}
	// Expect about 1000/3000/6000.
	for name, want := range map[string]int{"A": 1000, "B": 3000, "C": 6000} {
		if got := count[name]; got < want*85/100 || got > want*115/100 {
			t.Errorf("%s picked %d times, want about %d", name, got, want)
		}
	}
}

func TestClient(t *testing.T) {
	var got map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"choices":[{"message":{"content":"{\"options\":[{\"name\":\"Well\",\"emoji\":\"🪣\",\"color\":\"stone\",\"weight\":5}]}"}}]}`))
	}))
	defer ts.Close()
	opts, err := (&Client{BaseURL: ts.URL}).Options(context.Background(), "hi")
	if err != nil || len(opts) != 1 || opts[0].Name != "Well" {
		t.Fatalf("opts %v, err %v", opts, err)
	}
	rf := got["response_format"].(map[string]any)
	if rf["type"] != "json_schema" {
		t.Errorf("response_format = %v", rf)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "loading model", http.StatusServiceUnavailable)
	}))
	defer bad.Close()
	if _, err := (&Client{BaseURL: bad.URL}).Options(context.Background(), "hi"); err == nil ||
		!strings.Contains(err.Error(), "loading model") {
		t.Errorf("err = %v", err)
	}
}
