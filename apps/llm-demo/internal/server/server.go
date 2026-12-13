// Package server is the demo's HTTP API and static UI.
//
//	GET  /               the page (embedded)
//	GET  /api/presets    the ready-made tasks
//	GET  /api/status     is the model loaded, which one
//	POST /api/generate   run one task; Server-Sent Events: token*, then done or error
//	GET  /healthz        liveness (the demo itself, not the model)
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"llm-demo/internal/llm"
	"llm-demo/internal/presets"
	"llm-demo/internal/schema"
)

// Limits keep one request from holding the GPU for long.
const (
	MaxBodyBytes   = 64 << 10
	MaxInputRunes  = 4000
	MaxSchemaBytes = 16 << 10
	QueueWait      = 20 * time.Second
	GenerateLimit  = 3 * time.Minute
)

// Generator is what the server needs from the model client.
type Generator interface {
	Stream(ctx context.Context, r llm.Request, onToken func(string) error) (string, llm.Stats, error)
	Status(ctx context.Context) llm.Info
}

// Server holds the handlers' dependencies.
type Server struct {
	LLM       Generator
	Static    fs.FS
	MaxTokens int
	Log       *slog.Logger

	slots chan struct{}
}

// New returns a server that runs at most `parallel` generations at once,
// matching llama-server's --parallel.
func New(g Generator, static fs.FS, parallel, maxTokens int, log *slog.Logger) *Server {
	return &Server{LLM: g, Static: static, MaxTokens: maxTokens, Log: log,
		slots: make(chan struct{}, max(parallel, 1))}
}

// Handler returns the routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/presets", s.presets)
	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("POST /api/generate", s.generate)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("ok\n"))
	})
	mux.Handle("GET /", http.FileServerFS(s.Static))
	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) presets(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, presets.All())
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	info := s.LLM.Status(ctx)
	writeJSON(w, http.StatusOK, struct {
		llm.Info
		Busy bool `json:"busy"`
	}{info, len(s.slots) == cap(s.slots)})
}

// GenerateRequest is the body of POST /api/generate. Preset picks a
// ready-made task; with Preset "custom", Schema is the user's own.
type GenerateRequest struct {
	Preset      string          `json:"preset"`
	Input       string          `json:"input"`
	Schema      json.RawMessage `json:"schema,omitempty"`
	Constrained bool            `json:"constrained"`
}

// Done is the last event of a successful run. Value is the reply exactly as
// the model wrote it (re-encoding a decoded map would sort the keys, and the
// page renders fields in the model's order).
type Done struct {
	Valid      bool            `json:"valid"`
	ParseError string          `json:"parse_error,omitempty"`
	Errors     []string        `json:"errors,omitempty"`
	Value      json.RawMessage `json:"value,omitempty"`
	Stats      llm.Stats       `json:"stats"`
}

func (s *Server) generate(w http.ResponseWriter, r *http.Request) {
	var req GenerateRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body")
		return
	}
	// Consume the whole bounded body before reserving a model slot.
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		writeError(w, http.StatusBadRequest, "unexpected data after request")
		return
	}
	system, rawSchema, sch, problem := resolve(req)
	if problem != "" {
		writeError(w, http.StatusBadRequest, problem)
		return
	}

	// One GPU: wait a little for a free slot, then give up.
	wait, cancelWait := context.WithTimeout(r.Context(), QueueWait)
	select {
	case s.slots <- struct{}{}:
		cancelWait()
	case <-wait.Done():
		cancelWait()
		writeError(w, http.StatusTooManyRequests, llm.ErrBusy.Error()+"; try again in a moment")
		return
	}
	defer func() { <-s.slots }()

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ctx, cancel := context.WithTimeout(r.Context(), GenerateLimit)
	defer cancel()

	llmReq := llm.Request{
		System:    system + "\n\nReply with JSON only, matching this JSON Schema:\n" + string(rawSchema),
		User:      req.Input,
		MaxTokens: s.MaxTokens,
	}
	if req.Constrained {
		llmReq.Schema = rawSchema
	}
	text, stats, err := s.LLM.Stream(ctx, llmReq, func(t string) error {
		if err := sendEvent(w, "token", map[string]string{"t": t}); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	})
	if err != nil {
		if !errors.Is(r.Context().Err(), context.Canceled) {
			s.Log.Warn("generate failed", "preset", req.Preset, "err", err)
			sendEvent(w, "error", map[string]string{"message": userError(err, ctx)})
			flusher.Flush()
		}
		return
	}

	done := Done{Stats: stats}
	var v any
	reply := []byte(strings.TrimSpace(text))
	if err := json.Unmarshal(reply, &v); err != nil {
		done.ParseError = err.Error()
		if stats.FinishReason == "length" {
			done.ParseError += fmt.Sprintf(" (the reply hit the %d-token limit)", s.MaxTokens)
		}
	} else {
		done.Value = reply
		done.Errors = schema.Validate(sch, v)
		done.Valid = len(done.Errors) == 0
	}
	s.Log.Info("generated", "preset", req.Preset, "constrained", req.Constrained,
		"valid", done.Valid, "tokens", stats.GeneratedTokens, "tok_s", stats.TokensPerSecond)
	sendEvent(w, "done", done)
	flusher.Flush()
}

// resolve turns a request into the system prompt and schema to use, or a
// message saying what's wrong with it.
func resolve(req GenerateRequest) (system string, raw json.RawMessage, sch map[string]any, problem string) {
	if strings.TrimSpace(req.Input) == "" {
		return "", nil, nil, "the input is empty"
	}
	if utf8.RuneCountInString(req.Input) > MaxInputRunes {
		return "", nil, nil, fmt.Sprintf("the input is longer than %d characters", MaxInputRunes)
	}
	if req.Preset == "custom" {
		if len(req.Schema) == 0 {
			return "", nil, nil, "a custom task needs a schema"
		}
		if len(req.Schema) > MaxSchemaBytes {
			return "", nil, nil, fmt.Sprintf("the schema is larger than %d KB", MaxSchemaBytes>>10)
		}
		if err := json.Unmarshal(req.Schema, &sch); err != nil {
			return "", nil, nil, "the schema isn't a JSON object: " + err.Error()
		}
		if p := schema.Check(sch); len(p) > 0 {
			return "", nil, nil, "the schema uses something this demo can't check: " + strings.Join(p, "; ")
		}
		return presets.CustomSystem, req.Schema, sch, ""
	}
	p, ok := presets.Get(req.Preset)
	if !ok {
		return "", nil, nil, "unknown preset"
	}
	if len(req.Schema) > 0 {
		return "", nil, nil, "a preset's schema can't be changed; use the custom task"
	}
	json.Unmarshal(p.Schema, &sch) // checked in presets' init
	return p.System, p.Schema, sch, ""
}

func userError(err error, ctx context.Context) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Sprintf("the model took longer than %s", GenerateLimit)
	}
	if strings.Contains(err.Error(), "unreachable") || strings.Contains(err.Error(), "connection refused") {
		return "the model server is unreachable"
	}
	return "the model server failed: " + err.Error()
}

func sendEvent(w http.ResponseWriter, event string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
	return err
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
