package play

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"infinimap/internal/gen"
	"infinimap/internal/settings"
	"infinimap/internal/world"
)

// Asker is what the game needs from the model.
type Asker interface {
	Options(ctx context.Context, user string) ([]world.Option, error)
}

// Game ties the world, the queue, the model and the hub together.
type Game struct {
	World   *world.World
	Queue   *Queue
	Hub     *Hub
	Model   Asker
	Log     *slog.Logger
	Timeout time.Duration // per generation
	Rand    *rand.Rand
	// Prefetch turns on pre-generation while the GPU is idle (prefetch.go).
	Prefetch bool
	// Budget counts model calls against settings.CellsPerHour (limits.go).
	Budget Budget
	// Clicks counts each IP's clicks against settings.PerIP.ClicksPerMinute.
	Clicks Window

	// admitMu makes each step that changes what a cell is waiting for one
	// atomic step against Click's checks: a Click (its checks and its
	// reservation), the worker's queued -> choice (offer and Queue.Done),
	// and choice -> cell (Choose, expire). Taken before chMu.
	admitMu    sync.Mutex
	qmu        sync.Mutex
	lastQueued map[string]bool // maps told about queued cells last time
	randMu     sync.Mutex      // Rand is used by the worker and by instant clicks
	pfOnce     sync.Once
	pfState    *prefetchState
	chMu       sync.Mutex
	choices    map[string]*Choice // open choices, by key(path, cell)
}

// ClickResult says what happened to a click.
type ClickResult struct {
	Pos     int  `json:"pos"`     // queue position; 0 is "generating now"
	Joined  bool `json:"joined"`  // someone had already queued this cell
	Instant bool `json:"instant"` // options ready at once (pre-generated)
	// With Instant: the options to choose from, and the seconds to do it.
	Options []OptionView `json:"options,omitempty"`
	Seconds int          `json:"seconds,omitempty"`
}

// CellEvent is sent when a cell is generated.
type CellEvent struct {
	X    int        `json:"x"`
	Y    int        `json:"y"`
	Cell world.Cell `json:"cell"`
}

// FailedEvent is sent when a generation fails; the cell is free again.
type FailedEvent struct {
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Reason string `json:"reason"`
}

// Click validates a click and either opens a choice at once (a
// pre-generated answer, no hint) or queues it; the worker opens the choice
// when the model has answered.
func (g *Game) Click(j *Job) (ClickResult, error) {
	// Without this, two simultaneous clicks could both pass the cap and
	// per-client checks below before either is queued, and a click could
	// see the cell as queued while the worker moves it on to a choice.
	g.admitMu.Lock()
	defer g.admitMu.Unlock()
	if err := world.CheckCell(j.Path, j.At); err != nil {
		return ClickResult{}, err
	}
	if !g.World.Opened(j.Path) {
		return ClickResult{}, world.ErrNoParent
	}
	if g.World.Get(j.Path, j.At) != nil {
		return ClickResult{}, world.ErrExists
	}
	path := j.Path.String()
	if g.choosing(path, j.At) {
		return ClickResult{}, ErrChoosing
	}
	// Joining a queued cell takes no new slot, so only a new cell is checked
	// against the cap.
	queued := g.Queue.Queued(path, j.At)
	if !queued && g.World.Count()+g.Queue.Len()+g.openChoices() >= g.World.MaxCells {
		return ClickResult{}, world.ErrFull
	}
	set := settings.Get()
	if !queued && g.Queue.ClientCount(j.who())+g.choicesFor(j.who()) >= set.PerIP.Pending {
		return ClickResult{}, ErrClientLimit
	}
	if !g.Clicks.Allow(j.who(), set.PerIP.ClicksPerMinute, time.Minute) {
		return ClickResult{}, ErrClickRate
	}
	if g.Prefetch && j.Hint == "" && !queued {
		if opts := g.takePrefetched(j.Path, j.At, g.World.ContextFor(j.Path, j.At)); opts != nil {
			ev := g.offer(j, opts)
			return ClickResult{Instant: true, Options: ev.Options, Seconds: ev.Seconds}, nil
		}
	}
	// A new cell for the queue needs a model call: is there budget left?
	// (Joining a queued cell costs nothing.)
	if !queued {
		if wait := g.Resting(); wait > 0 {
			return ClickResult{}, &RestingError{Wait: wait}
		}
	}
	afterAdmitChecks(j)
	pos, joined, err := g.Queue.Add(j)
	if err == nil && !joined {
		g.publishQueues()
	}
	return ClickResult{Pos: pos, Joined: joined}, err
}

// Run fills queued cells one at a time until ctx ends. With nothing queued
// it pre-generates (prefetch.go), and a new click cancels that.
func (g *Game) Run(ctx context.Context) {
	for {
		arrived := g.Queue.Arrived()
		if j := g.Queue.TryNext(); j != nil {
			g.publishQueues() // position 0: "generating now"
			opts := g.fill(ctx, j)
			// Opening the choice and leaving the queue are one step: a click
			// in between would see neither and queue the cell again.
			g.admitMu.Lock()
			if opts != nil {
				g.offer(j, opts)
			}
			g.Queue.Done(j)
			g.admitMu.Unlock()
			g.publishQueues()
			continue
		}
		if g.Prefetch && g.prefetchAllowed() && g.prefetchOne(ctx, arrived) {
			continue
		}
		// Idle: wait for a click, or look again for something to
		// pre-generate (new watchers, new cells).
		select {
		case <-ctx.Done():
			return
		case <-arrived:
		case <-time.After(2 * time.Second):
		}
	}
}

// put stores a cell and tells the watchers. how is "chosen" or "timed out".
func (g *Game) put(p world.Path, at world.Coord, chosen world.Option, rest []world.Option, nick, how string) error {
	cell := world.Cell{Name: chosen.Name, Emoji: chosen.Emoji, Color: chosen.Color,
		Alts: rest, By: nick, At: time.Now().UTC()}
	if err := g.World.Set(p, at, cell); err != nil {
		return err
	}
	path := p.String()
	g.discovered(p, at)
	g.Log.Info("cell", "path", path, "x", at.X, "y", at.Y, "name", cell.Name, "how", how)
	g.Hub.Publish(path, "cell", CellEvent{X: at.X, Y: at.Y, Cell: cell})
	return nil
}

// afterAdmitChecks runs in Click between its checks and the reservation
// (tests only).
var afterAdmitChecks = func(*Job) {}

// fill asks the model for j's options; nil when that failed (the watchers
// are told). Run opens the choice.
func (g *Game) fill(ctx context.Context, j *Job) []world.Option {
	path := j.Path.String()
	fail := func(reason string, err error) {
		g.Log.Warn("generation failed", "path", path, "x", j.At.X, "y", j.At.Y, "err", err)
		g.Hub.Publish(path, "failed", FailedEvent{X: j.At.X, Y: j.At.Y, Reason: reason})
	}

	prompt := gen.Prompt(g.World.ContextFor(j.Path, j.At), j.Hint)
	cctx, cancel := context.WithTimeout(ctx, g.Timeout)
	defer cancel()
	start := time.Now()
	g.Budget.Spend()
	opts, err := g.Model.Options(cctx, prompt)
	if err != nil {
		if errors.Is(cctx.Err(), context.DeadlineExceeded) {
			fail("the model took too long", err)
		} else {
			fail("the model failed; try again", err)
		}
		return nil
	}
	g.Log.Info("options", "path", path, "x", j.At.X, "y", j.At.Y, "options", len(opts),
		"ms", time.Since(start).Milliseconds())
	return opts
}

// publishQueues sends every map with queued cells its new positions, and
// an empty list to maps whose queue just emptied.
func (g *Game) publishQueues() {
	paths := g.Queue.Paths()
	for _, p := range paths {
		g.Hub.Publish(p, "queue", g.Queue.Snapshot(p))
	}
	g.qmu.Lock()
	defer g.qmu.Unlock()
	now := map[string]bool{}
	for _, p := range paths {
		now[p] = true
	}
	for p := range g.lastQueued {
		if !now[p] {
			g.Hub.Publish(p, "queue", []Pending{})
		}
	}
	g.lastQueued = now
}
