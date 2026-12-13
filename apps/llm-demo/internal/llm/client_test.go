package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// rawBody is the last chat request's body as sent.
var rawBody string

// A stand-in for llama-server's streaming /v1/chat/completions.
func fakeServer(t *testing.T, got *map[string]any) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.Write([]byte(`{"status":"ok"}`))
		case "/props":
			w.Write([]byte(`{"model_alias":"qwen3.5-9b","model_path":"/models/Qwen3.5-9B-Q4_K_M.gguf","default_generation_settings":{"n_ctx":16384}}`))
		case "/v1/chat/completions":
			b, _ := io.ReadAll(r.Body)
			rawBody = string(b)
			json.Unmarshal(b, got)
			w.Header().Set("Content-Type", "text/event-stream")
			for _, part := range []string{`{\"a\"`, `: 1}`} {
				fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"%s\"},\"finish_reason\":null}]}\n\n", part)
			}
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],"+
				"\"timings\":{\"prompt_n\":12,\"prompt_ms\":30.5,\"predicted_n\":5,\"predicted_ms\":100,\"predicted_per_second\":50}}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestStream(t *testing.T) {
	var got map[string]any
	ts := fakeServer(t, &got)
	defer ts.Close()
	c := &Client{BaseURL: ts.URL + "/"}

	var tokens []string
	text, stats, err := c.Stream(context.Background(), Request{
		System: "sys", User: "hi", MaxTokens: 50,
		Schema: json.RawMessage(`{"type":"object","z":1,"a":2}`),
	}, func(s string) error { tokens = append(tokens, s); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if text != `{"a": 1}` || len(tokens) != 2 {
		t.Errorf("text %q, tokens %q", text, tokens)
	}
	if stats.PromptTokens != 12 || stats.GeneratedTokens != 5 || stats.TokensPerSecond != 50 ||
		stats.FinishReason != "stop" || stats.FirstTokenMS <= 0 || stats.TotalMS <= 0 {
		t.Errorf("stats = %+v", stats)
	}

	if !strings.Contains(rawBody, `"schema":{"type":"object","z":1,"a":2}`) {
		t.Errorf("schema must pass through unchanged, body: %s", rawBody)
	}
	rf, _ := got["response_format"].(map[string]any)
	js, _ := rf["json_schema"].(map[string]any)
	if rf["type"] != "json_schema" || js["schema"] == nil {
		t.Errorf("response_format = %v", got["response_format"])
	}
	if kw, _ := got["chat_template_kwargs"].(map[string]any); kw["enable_thinking"] != false {
		t.Errorf("thinking should be off: %v", got["chat_template_kwargs"])
	}
}

func TestStreamUnconstrained(t *testing.T) {
	var got map[string]any
	ts := fakeServer(t, &got)
	defer ts.Close()
	c := &Client{BaseURL: ts.URL}
	if _, _, err := c.Stream(context.Background(), Request{User: "hi"}, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["response_format"]; ok {
		t.Error("no schema: no response_format")
	}
}

func TestStreamHTTPError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"failed to parse grammar"}`, http.StatusBadRequest)
	}))
	defer ts.Close()
	_, _, err := (&Client{BaseURL: ts.URL}).Stream(context.Background(), Request{}, func(string) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "failed to parse grammar") {
		t.Errorf("err = %v", err)
	}
}

func TestStatus(t *testing.T) {
	var got map[string]any
	ts := fakeServer(t, &got)
	defer ts.Close()
	info := (&Client{BaseURL: ts.URL}).Status(context.Background())
	if !info.Ready || info.Model != "qwen3.5-9b" || info.Context != 16384 {
		t.Errorf("info = %+v", info)
	}
	ts.Close()
	if info := (&Client{BaseURL: ts.URL}).Status(context.Background()); info.Ready || info.Error == "" {
		t.Errorf("closed server: %+v", info)
	}
}

func TestStreamCutShortIsAnError(t *testing.T) {
	for name, body := range map[string]string{
		"no terminator": "data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"a\\\":1}\"},\"finish_reason\":null}]}\n\n",
		"error frame":   "data: {\"choices\":[{\"delta\":{\"content\":\"{}\"}}]}\n\ndata: {\"error\":{\"message\":\"out of memory\"}}\n\n",
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, body)
		}))
		c := &Client{BaseURL: srv.URL}
		text, _, err := c.Stream(context.Background(), Request{System: "s", User: "u"}, func(string) error { return nil })
		srv.Close()
		if err == nil {
			t.Errorf("%s: no error for a stream that never finished (text %q)", name, text)
		}
	}
}
