package play

import (
	"context"
	"sync"

	"infinimap/internal/gen"
	"infinimap/internal/world"
)

// Pre-generation: while no click is waiting, the worker asks the model
// about empty cells next to discovered ones, on maps someone is watching,
// starting around the newest cells (where the next click usually lands).
// A later click on such a cell, without a hint, shows it at once.
//
// A stored answer goes stale when the cell's surroundings change. Players
// click next to their last cell, which changes exactly the cells they click
// next, so an answer missing one new neighbour is still used (it fits the
// theme and the other seven); anything more is asked again.

const (
	// MaxPrefetched caps the stored answers (a few hundred bytes each).
	MaxPrefetched = 10_000
	// scanLimit bounds the work of finding one candidate on a big map.
	scanLimit = 500
)

type prefetched struct {
	ctx     world.Context
	version uint64 // gen.Version() when it was made
	opts    []world.Option
}

// recentPerMap is how many of a map's newest cells are refreshed first.
const recentPerMap = 8

type prefetchState struct {
	mu       sync.Mutex
	store    map[string]prefetched           // key(path, cell)
	frontier map[string]map[world.Coord]bool // path -> empty cells next to discovered ones
	recent   map[string][]world.Coord        // path -> newest discovered cells, newest last
}

// usable says whether an answer made for old still fits now: the same
// themes and ancestors, and at most one neighbour added since (none
// changed or removed).
func usable(old, now world.Context) bool {
	if old.WorldTheme != now.WorldTheme || old.MapTheme != now.MapTheme || len(old.Ancestors) != len(now.Ancestors) {
		return false
	}
	for i := range old.Ancestors {
		if old.Ancestors[i] != now.Ancestors[i] {
			return false
		}
	}
	added := 0
	for y := range 3 {
		for x := range 3 {
			o, n := old.Neighbours[y][x], now.Neighbours[y][x]
			switch {
			case o == nil && n == nil:
			case o == nil:
				added++
			case n == nil || *o != *n:
				return false
			}
		}
	}
	return added <= 1
}

// current says whether an answer was made for exactly this context.
func current(old, now world.Context) bool {
	return usable(old, now) && usable(now, old)
}

func (g *Game) pf() *prefetchState {
	g.pfOnce.Do(func() {
		g.pfState = &prefetchState{store: map[string]prefetched{},
			frontier: map[string]map[world.Coord]bool{}, recent: map[string][]world.Coord{}}
	})
	return g.pfState
}

// discovered updates the frontier after a cell was set, and drops what was
// stored for it.
func (g *Game) discovered(p world.Path, c world.Coord) {
	s := g.pf()
	s.mu.Lock()
	defer s.mu.Unlock()
	path := p.String()
	delete(s.store, key(path, c))
	f := s.frontier[path]
	if f == nil {
		f = map[world.Coord]bool{}
		s.frontier[path] = f
	}
	delete(f, c)
	r := append(s.recent[path], c)
	if len(r) > recentPerMap {
		r = r[len(r)-recentPerMap:]
	}
	s.recent[path] = r
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			n := world.Coord{X: c.X + dx, Y: c.Y + dy}
			if (dx != 0 || dy != 0) && world.CheckCell(p, n) == nil && g.World.Get(p, n) == nil {
				f[n] = true
			}
		}
	}
}

// takePrefetched returns the stored options for an empty cell if they
// still fit its context (see usable), and forgets them.
func (g *Game) takePrefetched(p world.Path, c world.Coord, now world.Context) []world.Option {
	s := g.pf()
	s.mu.Lock()
	defer s.mu.Unlock()
	k := key(p.String(), c)
	e, ok := s.store[k]
	if !ok || e.version != gen.Version() || !usable(e.ctx, now) {
		return nil
	}
	delete(s.store, k)
	return e.opts
}

// candidate finds an empty cell worth asking about: on a watched map, next
// to a discovered cell, not queued, without an answer made for its current
// context. The neighbours of the newest cells come first.
func (g *Game) candidate() (world.Path, world.Coord, world.Context, bool) {
	s := g.pf()
	for _, path := range g.Hub.Paths() {
		p, err := world.ParsePath(path)
		if err != nil {
			continue
		}
		s.mu.Lock()
		if len(s.store) >= MaxPrefetched {
			s.mu.Unlock()
			return world.Path{}, world.Coord{}, world.Context{}, false
		}
		var cells []world.Coord
		recent := s.recent[path]
		for i := len(recent) - 1; i >= 0; i-- {
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					n := world.Coord{X: recent[i].X + dx, Y: recent[i].Y + dy}
					if s.frontier[path][n] {
						cells = append(cells, n)
					}
				}
			}
		}
		for c := range s.frontier[path] { // map order varies, so a big frontier is sampled
			if len(cells) >= scanLimit {
				break
			}
			cells = append(cells, c)
		}
		s.mu.Unlock()
		for _, c := range cells {
			if g.World.Get(p, c) != nil || g.Queue.Queued(path, c) || g.choosing(path, c) {
				continue
			}
			now := g.World.ContextFor(p, c)
			s.mu.Lock()
			e, ok := s.store[key(path, c)]
			s.mu.Unlock()
			if !ok || e.version != gen.Version() || !current(e.ctx, now) {
				return p, c, now, true
			}
		}
	}
	return world.Path{}, world.Coord{}, world.Context{}, false
}

// prefetchOne asks the model about one candidate. It returns false when
// there was nothing to do or the model failed, so the worker idles. A click
// arriving meanwhile cancels the request.
func (g *Game) prefetchOne(ctx context.Context, arrived <-chan struct{}) bool {
	p, c, cctx, ok := g.candidate()
	if !ok {
		return false
	}
	version := gen.Version()
	prompt := gen.Prompt(cctx, "")
	pctx, cancel := context.WithTimeout(ctx, g.Timeout)
	defer cancel()
	go func() {
		select {
		case <-arrived:
			cancel()
		case <-pctx.Done():
		}
	}()
	g.Budget.Spend()
	opts, err := g.Model.Options(pctx, prompt)
	if err != nil {
		if pctx.Err() == context.Canceled {
			return true // a click came in: serve it
		}
		g.Log.Warn("pre-generation failed", "path", p.String(), "x", c.X, "y", c.Y, "err", err)
		return false
	}
	s := g.pf()
	s.mu.Lock()
	s.store[key(p.String(), c)] = prefetched{ctx: cctx, version: version, opts: opts}
	s.mu.Unlock()
	return true
}

// Prefetched is the number of stored answers.
func (g *Game) Prefetched() int {
	s := g.pf()
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.store)
}
