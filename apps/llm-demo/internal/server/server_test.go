package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"llm-demo/internal/llm"
)

type fakeLLM struct {
	reply  string
	got    llm.Request
	block  chan struct{} // if set, Stream waits on it
	called chan struct{}
}

func (f *fakeLLM) Stream(ctx context.Context, r llm.Request, onToken func(string) error) (string, llm.Stats, error) {
	f.got = r
	if f.called != nil {
		f.called <- struct{}{}
	}
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return "", llm.Stats{}, ctx.Err()
		}
	}
	for _, part := range strings.SplitAfter(f.reply, ",") {
		if err := onToken(part); err != nil {
			return "", llm.Stats{}, err
		}
	}
	return f.reply, llm.Stats{GeneratedTokens: 7, TokensPerSecond: 50, FinishReason: "stop"}, nil
}

func (f *fakeLLM) Status(context.Context) llm.Info { return llm.Info{Ready: true, Model: "m.gguf"} }

func newTest(f *fakeLLM) *httptest.Server {
	static := fstest.MapFS{"index.html": {Data: []byte("<!doctype html>hi")}}
	s := New(f, static, 1, 100, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return httptest.NewServer(s.Handler())
}

// events splits an SSE body into (event, data) pairs.
func events(t *testing.T, body string) [][2]string {
	t.Helper()
	var out [][2]string
	for _, block := range strings.Split(strings.TrimSpace(body), "\n\n") {
		var ev, data string
		for _, line := range strings.Split(block, "\n") {
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				ev = v
			}
			if v, ok := strings.CutPrefix(line, "data: "); ok {
				data = v
			}
		}
		out = append(out, [2]string{ev, data})
	}
	return out
}

func post(t *testing.T, url, body string) (*http.Response, string) {
	t.Helper()
	resp, err := http.Post(url+"/api/generate", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func lastDone(t *testing.T, body string) Done {
	t.Helper()
	ev := events(t, body)
	last := ev[len(ev)-1]
	if last[0] != "done" {
		t.Fatalf("last event = %v, want done; body:\n%s", last, body)
	}
	var d Done
	if err := json.Unmarshal([]byte(last[1]), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestGeneratePresetValid(t *testing.T) {
	f := &fakeLLM{reply: `{"events":[{"title":"Book club","emoji":"📚","date":"2026-12-03","time":"19:00","place":"Ania's"}]}`}
	ts := newTest(f)
	defer ts.Close()

	resp, body := post(t, ts.URL, `{"preset":"extract","input":"book club thursday","constrained":true}`)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status %d, type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if n := len(events(t, body)); n < 3 {
		t.Errorf("want several token events then done, got %d events", n)
	}
	d := lastDone(t, body)
	if !d.Valid || len(d.Errors) != 0 || d.Stats.GeneratedTokens != 7 {
		t.Errorf("done = %+v", d)
	}
	if f.got.Schema == nil || !strings.Contains(f.got.System, `"events"`) {
		t.Errorf("constrained request should carry the schema in both places: %+v", f.got)
	}
}

func TestGenerateUnconstrainedInvalid(t *testing.T) {
	f := &fakeLLM{reply: `{"events":[{"title":"Book club","date":"thursday"}]}`}
	ts := newTest(f)
	defer ts.Close()

	_, body := post(t, ts.URL, `{"preset":"extract","input":"x","constrained":false}`)
	if f.got.Schema != nil {
		t.Error("unconstrained request must not send a grammar")
	}
	d := lastDone(t, body)
	if d.Valid || len(d.Errors) == 0 {
		t.Errorf("want schema errors, got %+v", d)
	}
}

func TestGenerateNotJSON(t *testing.T) {
	ts := newTest(&fakeLLM{reply: "Sure! Here is your JSON: {"})
	defer ts.Close()
	_, body := post(t, ts.URL, `{"preset":"quest","input":"x","constrained":false}`)
	if d := lastDone(t, body); d.ParseError == "" || d.Valid {
		t.Errorf("want a parse error, got %+v", d)
	}
}

func TestGenerateRejects(t *testing.T) {
	ts := newTest(&fakeLLM{reply: "{}"})
	defer ts.Close()
	long := strings.Repeat("a", MaxInputRunes+1)
	for name, body := range map[string]string{
		"empty input":       `{"preset":"quest","input":"  "}`,
		"long input":        `{"preset":"quest","input":"` + long + `"}`,
		"unknown preset":    `{"preset":"nope","input":"x"}`,
		"preset + schema":   `{"preset":"quest","input":"x","schema":{"type":"string"}}`,
		"custom, no schema": `{"preset":"custom","input":"x"}`,
		"custom, bad kw":    `{"preset":"custom","input":"x","schema":{"type":"object","oneOf":[]}}`,
		"second object":     `{"preset":"quest","input":"x"} {}`,
		"trailing junk":     `{"preset":"quest","input":"x"}x`,
		"oversized padding": `{"preset":"quest","input":"x"}` + strings.Repeat(" ", MaxBodyBytes),
		"unknown field":     `{"preset":"quest","input":"x","model":"gpt"}`,
		"not json":          `hello`,
	} {
		resp, b := post(t, ts.URL, body)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(b, `"error"`) {
			t.Errorf("%s: status %d, body %s", name, resp.StatusCode, b)
		}
	}
}

func TestGenerateCustom(t *testing.T) {
	f := &fakeLLM{reply: `{"n":3}`}
	ts := newTest(f)
	defer ts.Close()
	_, body := post(t, ts.URL, `{"preset":"custom","input":"x","constrained":true,
	  "schema":{"type":"object","required":["n"],"properties":{"n":{"type":"integer","maximum":2}}}}`)
	d := lastDone(t, body)
	if d.Valid || len(d.Errors) != 1 || !strings.Contains(d.Errors[0], "maximum") {
		t.Errorf("done = %+v", d)
	}
}

func TestBusy(t *testing.T) {
	f := &fakeLLM{reply: "{}", block: make(chan struct{}), called: make(chan struct{}, 1)}
	ts := newTest(f)
	defer ts.Close()

	go func() {
		resp, err := http.Post(ts.URL+"/api/generate", "application/json", strings.NewReader(`{"preset":"quest","input":"first"}`))
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}()
	select {
	case <-f.called:
	case <-time.After(5 * time.Second):
		t.Fatal("first request never reached the model")
	}

	var s struct{ Busy bool }
	resp, err := http.Get(ts.URL + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	json.NewDecoder(resp.Body).Decode(&s)
	resp.Body.Close()
	if !s.Busy {
		t.Error("status should say busy while the only slot is taken")
	}
	close(f.block)
}

func TestStaticAndHeaders(t *testing.T) {
	ts := newTest(&fakeLLM{})
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Errorf("status %d, CSP %q", resp.StatusCode, resp.Header.Get("Content-Security-Policy"))
	}
	resp, err = http.Get(ts.URL + "/api/presets")
	if err != nil {
		t.Fatal(err)
	}
	var ps []map[string]any
	json.NewDecoder(resp.Body).Decode(&ps)
	resp.Body.Close()
	if len(ps) < 4 || ps[0]["schema"] == nil || ps[0]["System"] != nil {
		t.Errorf("presets = %v", ps)
	}
}

func TestValueKeepsKeyOrder(t *testing.T) {
	ts := newTest(&fakeLLM{reply: `{"z":1,"a":2}`})
	defer ts.Close()
	_, body := post(t, ts.URL, `{"preset":"custom","input":"x","schema":{"type":"object"}}`)
	if d := lastDone(t, body); string(d.Value) != `{"z":1,"a":2}` {
		t.Errorf("value = %s, want the model's own order", d.Value)
	}
}
