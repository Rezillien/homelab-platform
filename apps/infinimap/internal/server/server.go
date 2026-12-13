// Package server is Infinimap's HTTP API and embedded page.
//
//	GET  /api/config                     world theme, palette, sizes, limits
//	GET  /api/map?path=&x=&y=&w=&h=      cells and queued cells of a map
//	GET  /api/cell?path=&x=&y=           one cell with its alternatives
//	POST /api/click                      {path, x, y, hint?, nick?}
//	POST /api/choose                     {path, x, y, index}: the clicker picks an option
//	POST /api/theme                      {path, theme, nick?}
//	GET  /api/events?path=               SSE: cell, queue, choosing, failed, theme
//
// Typed text (themes, hints, nicknames) goes through moderate's word list.
// With settings.UserInput off, hints are refused and nicknames dropped.
// Typed region themes have their own switch, settings.RegionThemes.
//
//	GET  /healthz
//
// Clients send a random id in X-Client-Id: it says whose choice is whose.
// The limits count by the client's address (clientIP, TrustedHops).
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"infinimap/internal/gen"
	"infinimap/internal/moderate"
	"infinimap/internal/play"
	"infinimap/internal/settings"
	"infinimap/internal/world"
)

const (
	MaxHint    = 60
	MaxTheme   = 60
	MaxNick    = 24
	keepAlive  = 25 * time.Second
	maxBodyLen = 4 << 10
)

// Server serves the game.
type Server struct {
	Game   *play.Game
	Static fs.FS
	Log    *slog.Logger
	// TrustedHops is how many proxies in front of the app add to
	// X-Forwarded-For (clientIP); 0 uses the connection's address.
	TrustedHops int
}

// Handler returns the routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	// Readable from other sites (kazior.dev shows the map's status and cell
	// count): public, read-only, no credentials.
	mux.HandleFunc("GET /api/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		s.config(w, r)
	})
	mux.HandleFunc("GET /api/map", s.getMap)
	mux.HandleFunc("GET /api/cell", s.getCell)
	mux.HandleFunc("POST /api/click", s.click)
	mux.HandleFunc("POST /api/choose", s.choose)
	mux.HandleFunc("POST /api/theme", s.theme)
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	mux.Handle("GET /", http.FileServerFS(s.Static))
	return headers(mux)
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) config(w http.ResponseWriter, _ *http.Request) {
	g := s.Game
	writeJSON(w, http.StatusOK, map[string]any{
		"world_theme":   g.World.Theme,
		"palette":       gen.Palette,
		"inner_size":    world.InnerSize,
		"max_depth":     world.MaxDepth,
		"max_area":      world.MaxArea,
		"max_hint":      MaxHint,
		"max_theme":     MaxTheme,
		"max_nick":      MaxNick,
		"per_client":    settings.Get().PerIP.Pending,
		"user_input":    settings.Get().UserInput,
		"region_themes": settings.Get().RegionThemes,
		"choice_s":      settings.Get().ChoiceSeconds,
		"queue_max":     g.Queue.MaxTotal,
		"cells":         g.World.Count(),
		"max_cells":     g.World.MaxCells,
		"queue_len":     g.Queue.Len(),
		"prefetched":    g.Prefetched(),
		// The GPU budget: seconds until a click can reach the model (0: now).
		"resting_s":      restingSeconds(g.Resting()),
		"cells_per_hour": settings.Get().CellsPerHour,
	})
}

func (s *Server) getMap(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p, err := world.ParsePath(q.Get("path"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	x, y, wd, ht, fixed := world.Bounds(p)
	if !fixed {
		var bad bool
		x, bad = intParam(q, "x", bad)
		y, bad = intParam(q, "y", bad)
		wd, bad = intParam(q, "w", bad)
		ht, bad = intParam(q, "h", bad)
		if bad {
			writeErr(w, http.StatusBadRequest, errors.New("x, y, w and h must be integers"))
			return
		}
	}
	cells, err := s.Game.World.Rect(p, x, y, wd, ht)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	theme, themeBy := s.Game.World.MapTheme(p)
	resp := map[string]any{
		"path":     p.String(),
		"depth":    p.Depth(),
		"opened":   s.Game.World.Opened(p),
		"theme":    theme,
		"theme_by": themeBy,
		"cells":    cells,
		"queue":    s.Game.Queue.Snapshot(p.String()),
		"choosing": s.Game.ChoosingOn(p.String(), s.clientID(r)),
	}
	if p.Depth() > 0 {
		resp["trail"] = s.trail(p)
	}
	writeJSON(w, http.StatusOK, resp)
}

// trail is the breadcrumb: the cell opened at each level.
func (s *Server) trail(p world.Path) []map[string]any {
	var out []map[string]any
	for i, c := range p.Parts {
		holder := world.Path{Parts: p.Parts[:i]}
		entry := map[string]any{"path": holder.Child(c).String(), "x": c.X, "y": c.Y}
		if cell := s.Game.World.Get(holder, c); cell != nil {
			entry["name"], entry["emoji"], entry["color"] = cell.Name, cell.Emoji, cell.Color
		}
		out = append(out, entry)
	}
	return out
}

func (s *Server) getCell(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p, c, err := cellParams(q.Get("path"), q.Get("x"), q.Get("y"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	cell := s.Game.World.Get(p, c)
	if cell == nil {
		writeErr(w, http.StatusNotFound, world.ErrNotInMap)
		return
	}
	inner := p.Child(c)
	theme, themeBy := s.Game.World.MapTheme(inner)
	writeJSON(w, http.StatusOK, map[string]any{
		"x": c.X, "y": c.Y, "cell": cell,
		"can_open":    p.Depth() < world.MaxDepth,
		"inner_path":  inner.String(),
		"inner_theme": theme, "inner_theme_by": themeBy,
	})
}

type clickReq struct {
	Path string `json:"path"`
	X    int    `json:"x"`
	Y    int    `json:"y"`
	Hint string `json:"hint"`
	Nick string `json:"nick"`
}

func (s *Server) click(w http.ResponseWriter, r *http.Request) {
	var req clickReq
	if !decode(w, r, &req) {
		return
	}
	p, err := world.ParsePath(req.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	hint, ok := clean(req.Hint, MaxHint)
	if !ok {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("the hint is longer than %d characters", MaxHint))
		return
	}
	nick, ok := clean(req.Nick, MaxNick)
	if !ok {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("the nickname is longer than %d characters", MaxNick))
		return
	}
	if !settings.Get().UserInput {
		if hint != "" {
			writeErr(w, http.StatusBadRequest, errors.New("hints are turned off here"))
			return
		}
		nick = ""
	}
	if !moderate.Allowed(hint) || !moderate.Allowed(nick) {
		s.refused("click")
		writeErr(w, http.StatusBadRequest, moderate.ErrBlocked)
		return
	}
	job := &play.Job{Path: p, At: world.Coord{X: req.X, Y: req.Y}, Hint: hint, Nick: nick,
		Client: s.clientID(r), IP: s.clientIP(r)}
	res, err := s.Game.Click(job)
	var resting *play.RestingError
	if errors.As(err, &resting) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": err.Error(),
			"resting_s": restingSeconds(resting.Wait)})
		return
	}
	if err != nil {
		writeErr(w, clickStatus(err), err)
		return
	}
	code := http.StatusAccepted
	if res.Instant {
		code = http.StatusOK
	}
	writeJSON(w, code, res)
}

type chooseReq struct {
	Path  string `json:"path"`
	X     int    `json:"x"`
	Y     int    `json:"y"`
	Index int    `json:"index"`
}

func (s *Server) choose(w http.ResponseWriter, r *http.Request) {
	var req chooseReq
	if !decode(w, r, &req) {
		return
	}
	p, c, err := cellParams(req.Path, strconv.Itoa(req.X), strconv.Itoa(req.Y))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.Game.Choose(p, c, s.clientID(r), req.Index); err != nil {
		code := http.StatusBadRequest
		switch {
		case errors.Is(err, play.ErrNoChoice):
			code = http.StatusNotFound
		case errors.Is(err, play.ErrNotYours):
			code = http.StatusForbidden
		case errors.Is(err, world.ErrExists):
			code = http.StatusConflict
		}
		writeErr(w, code, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func clickStatus(err error) int {
	switch {
	case errors.Is(err, world.ErrExists), errors.Is(err, world.ErrNoParent), errors.Is(err, play.ErrChoosing):
		return http.StatusConflict
	case errors.Is(err, play.ErrClientLimit), errors.Is(err, play.ErrQueueFull), errors.Is(err, play.ErrClickRate):
		return http.StatusTooManyRequests
	case errors.Is(err, world.ErrFull):
		return http.StatusInsufficientStorage
	}
	return http.StatusBadRequest
}

type themeReq struct {
	Path  string `json:"path"`
	Theme string `json:"theme"`
	Nick  string `json:"nick"`
}

func (s *Server) theme(w http.ResponseWriter, r *http.Request) {
	var req themeReq
	if !decode(w, r, &req) {
		return
	}
	if !settings.Get().RegionThemes {
		writeErr(w, http.StatusForbidden, errors.New("typed themes are turned off here"))
		return
	}
	p, err := world.ParsePath(req.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	theme, ok := clean(req.Theme, MaxTheme)
	if !ok || theme == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("a theme is 1 to %d characters", MaxTheme))
		return
	}
	nick, _ := clean(req.Nick, MaxNick)
	if !settings.Get().UserInput {
		nick = ""
	}
	if !moderate.Allowed(theme) || !moderate.Allowed(nick) {
		s.refused("theme")
		writeErr(w, http.StatusBadRequest, moderate.ErrBlocked)
		return
	}
	if err := s.Game.World.SetTheme(p, theme, nick); err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, world.ErrThemeSet) || errors.Is(err, world.ErrNoParent) {
			code = http.StatusConflict
		}
		writeErr(w, code, err)
		return
	}
	s.Game.Hub.Publish(p.String(), "theme", map[string]string{"theme": theme, "by": nick})
	writeJSON(w, http.StatusOK, map[string]string{"theme": theme})
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	p, err := world.ParsePath(r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, errors.New("streaming unsupported"))
		return
	}
	ch, stop, err := s.Game.Hub.SubscribeFrom(p.String(), s.clientIP(r), settings.Get().PerIP.Streams)
	if errors.Is(err, play.ErrTooManyStreams) {
		writeErr(w, http.StatusTooManyRequests, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	defer stop()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	// The current queue first, so a new viewer sees the spinners.
	b, _ := json.Marshal(s.Game.Queue.Snapshot(p.String()))
	fmt.Fprintf(w, "event: queue\ndata: %s\n\n", b)
	flusher.Flush()

	tick := time.NewTicker(keepAlive)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			// A comment line keeps proxies from closing an idle stream.
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case ev := <-ch:
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, ev.Data); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// ---- helpers ---------------------------------------------------------------

var clientIDRE = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

// clientID is the browser's id, or its address when it sends none.
func (s *Server) clientID(r *http.Request) string {
	if id := r.Header.Get("X-Client-Id"); clientIDRE.MatchString(id) {
		return "id:" + id
	}
	return "ip:" + s.clientIP(r)
}

// clientIP is the address the per-IP limits count by. Behind proxies, each
// one appends the address it got the request from to X-Forwarded-For, and
// Traefik drops what an untrusted sender put there; so with TrustedHops
// proxies the client is the TrustedHops-th entry from the right. On a path
// with fewer proxies (the LAN ingress has one, the public path two: the
// edge and the cluster's Traefik) the header is shorter, and its first
// entry, written by the first proxy, is the client.
func (s *Server) clientIP(r *http.Request) string {
	if s.TrustedHops > 0 {
		var hops []string
		for _, h := range r.Header.Values("X-Forwarded-For") {
			for _, a := range strings.Split(h, ",") {
				if a = strings.TrimSpace(a); a != "" {
					hops = append(hops, a)
				}
			}
		}
		if len(hops) > 0 {
			i := max(len(hops)-s.TrustedHops, 0)
			if ip := net.ParseIP(hops[i]); ip != nil {
				return ip.String()
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return host
}

// refused logs a blocked word, without the text (it's not kept).
func (s *Server) refused(what string) {
	if s.Log != nil {
		s.Log.Info("blocked word", "what", what)
	}
}

func restingSeconds(d time.Duration) int {
	return int((d + time.Second - 1) / time.Second)
}

// clean trims s, drops control characters and checks its length in
// characters; ok is false when it's too long.
func clean(s string, max int) (string, bool) {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	return s, utf8.RuneCountInString(s) <= max
}

func cellParams(path, xs, ys string) (world.Path, world.Coord, error) {
	p, err := world.ParsePath(path)
	if err != nil {
		return p, world.Coord{}, err
	}
	x, err1 := strconv.Atoi(xs)
	y, err2 := strconv.Atoi(ys)
	if err1 != nil || err2 != nil {
		return p, world.Coord{}, errors.New("x and y must be integers")
	}
	c := world.Coord{X: x, Y: y}
	return p, c, world.CheckCell(p, c)
}

func intParam(q map[string][]string, k string, bad bool) (int, bool) {
	v := ""
	if l := q[k]; len(l) > 0 {
		v = l[0]
	}
	n, err := strconv.Atoi(v)
	return n, bad || err != nil
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyLen))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("bad request body"))
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}
